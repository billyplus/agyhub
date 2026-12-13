package proxy

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"agyhub/internal/extensions"
	"agyhub/internal/protocol"
)

func TestLANProxyHTTPAndWebSocket(t *testing.T) {
	upgrader := websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return true },
	}

	var gotHost, gotOrigin, gotCookie string
	var upstreamHits int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits++
		gotHost = r.Host
		gotOrigin = r.Header.Get("Origin")
		gotCookie = r.Header.Get("Cookie")
		if r.URL.Path == "/ws" {
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			mt, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			_ = conn.WriteMessage(mt, append([]byte("echo:"), msg...))
			return
		}
		_, _ = io.WriteString(w, "ok-from-hub")
	}))
	defer upstream.Close()

	u, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, portStr, _ := net.SplitHostPort(u.Host)
	hubPort, _ := strconv.Atoi(portStr)

	p := New("127.0.0.1", 0, hubPort)
	if err := p.Start(); err != nil {
		t.Fatalf("proxy Start failed: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = p.Stop(ctx)
	}()

	proxyAddr := fmt.Sprintf("127.0.0.1:%d", p.ListenPort())

	// 0. Unauthenticated direct HTTP & WebSocket requests must be rejected before reaching upstream.
	unauthResp, err := http.Get("http://" + proxyAddr + "/hello")
	if err != nil {
		t.Fatalf("unauthenticated HTTP check failed: %v", err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated HTTP, got %d", unauthResp.StatusCode)
	}
	if _, wsUnauthResp, err := websocket.DefaultDialer.Dial("ws://"+proxyAddr+"/ws", nil); err == nil {
		t.Fatal("expected unauthenticated WS dial to fail")
	} else if wsUnauthResp != nil && wsUnauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated WS, got %d", wsUnauthResp.StatusCode)
	}
	badTicketResp, err := http.Get("http://" + proxyAddr + ProxyAuthPath + "?ticket=bogus")
	if err != nil {
		t.Fatalf("bad ticket check failed: %v", err)
	}
	_ = badTicketResp.Body.Close()
	if badTicketResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for invalid ticket, got %d", badTicketResp.StatusCode)
	}
	if upstreamHits != 0 {
		t.Fatalf("expected 0 upstream hits before auth, got %d", upstreamHits)
	}

	// 0b. Exchange single-use ticket for HttpOnly session cookie, and ensure replay fails.
	ticket, err := p.IssueTicket()
	if err != nil {
		t.Fatalf("IssueTicket failed: %v", err)
	}
	jar, _ := cookiejar.New(nil)
	noRedirectClient := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	authReq, _ := http.NewRequest(http.MethodGet, "http://"+proxyAddr+ProxyAuthPath+"?ticket="+url.QueryEscape(ticket), nil)
	authReq.Host = "192.168.1.50:18319"
	authResp, err := noRedirectClient.Do(authReq)
	if err != nil {
		t.Fatalf("ticket exchange failed: %v", err)
	}
	_ = authResp.Body.Close()
	if authResp.StatusCode != http.StatusFound || authResp.Header.Get("Location") != "/" {
		t.Fatalf("expected 302 redirect to /, got status=%d location=%q", authResp.StatusCode, authResp.Header.Get("Location"))
	}
	proxyURL, _ := url.Parse("http://" + proxyAddr)
	hostURL, _ := url.Parse("http://192.168.1.50:18319")
	jar.SetCookies(proxyURL, authResp.Cookies())
	jar.SetCookies(hostURL, authResp.Cookies())
	if len(jar.Cookies(hostURL)) == 0 {
		t.Fatal("expected session cookie after ticket exchange")
	}

	replayResp, err := noRedirectClient.Get("http://" + proxyAddr + ProxyAuthPath + "?ticket=" + url.QueryEscape(ticket))
	if err != nil {
		t.Fatalf("ticket replay check failed: %v", err)
	}
	_ = replayResp.Body.Close()
	if replayResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 when replaying single-use ticket, got %d", replayResp.StatusCode)
	}

	authedClient := &http.Client{Jar: jar}

	// 1. HTTP forwarding + Host/Origin rewrite + proxy cookie stripping check
	req, _ := http.NewRequest(http.MethodGet, "http://"+proxyAddr+"/hello", nil)
	req.Host = "192.168.1.50:18319"
	req.Header.Set("Origin", "http://192.168.1.50:18319")
	resp, err := authedClient.Do(req)
	if err != nil {
		t.Fatalf("HTTP via proxy failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "ok-from-hub" {
		t.Fatalf("unexpected status=%d body=%q", resp.StatusCode, string(body))
	}
	expectedLocal := fmt.Sprintf("localhost:%d", hubPort)
	if gotHost != expectedLocal {
		t.Fatalf("expected rewritten Host %q, got %q", expectedLocal, gotHost)
	}
	if gotOrigin != "http://"+expectedLocal {
		t.Fatalf("expected rewritten Origin %q, got %q", "http://"+expectedLocal, gotOrigin)
	}
	if strings.Contains(gotCookie, proxySessionCookieName) {
		t.Fatalf("expected proxy session cookie stripped before upstream, got %q", gotCookie)
	}

	// 2. WebSocket forwarding check (matching Origin + session cookie)
	wsDialer := websocket.Dialer{Jar: jar}
	wsConn, _, err := wsDialer.Dial("ws://"+proxyAddr+"/ws", http.Header{
		"Host":   {"192.168.1.50:18319"},
		"Origin": {"http://192.168.1.50:18319"},
	})
	if err != nil {
		t.Fatalf("WebSocket via proxy failed: %v", err)
	}
	defer wsConn.Close()
	if err := wsConn.WriteMessage(websocket.TextMessage, []byte("ping")); err != nil {
		t.Fatal(err)
	}
	_, reply, err := wsConn.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(string(reply), "echo:ping") {
		t.Fatalf("unexpected WS echo %q", string(reply))
	}

	// 3. Cross-origin HTTP & WebSocket requests must be blocked (CSWSH/CSRF protection).
	badReq, _ := http.NewRequest(http.MethodGet, "http://"+proxyAddr+"/hello", nil)
	badReq.Header.Set("Origin", "https://evil.example.com")
	badResp, err := authedClient.Do(badReq)
	if err != nil {
		t.Fatalf("cross-origin request failed unexpectedly: %v", err)
	}
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin HTTP, got %d", badResp.StatusCode)
	}

	if _, wsBadResp, err := wsDialer.Dial("ws://"+proxyAddr+"/ws", http.Header{
		"Origin": {"https://evil.example.com"},
	}); err == nil {
		t.Fatal("expected cross-origin WebSocket dial to fail")
	} else if wsBadResp != nil && wsBadResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin WS, got %d", wsBadResp.StatusCode)
	}

	// 4. Loopback reverse proxy (e.g., tailscale serve) with X-Forwarded-Host is allowed.
	tsReq, _ := http.NewRequest(http.MethodGet, "http://"+proxyAddr+"/hello", nil)
	tsReq.Header.Set("Origin", "https://node.tailnet.ts.net")
	tsReq.Header.Set("X-Forwarded-Host", "node.tailnet.ts.net")
	tsResp, err := authedClient.Do(tsReq)
	if err != nil {
		t.Fatalf("tailscale serve forwarded request failed: %v", err)
	}
	_ = tsResp.Body.Close()
	if tsResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for loopback forwarded host, got %d", tsResp.StatusCode)
	}
}

func TestLANProxyExtensionInjectionAndAssets(t *testing.T) {
	const sampleHTML = `<!doctype html><html><head><title>Antigravity</title></head><body><div id="root"></div><script src="/main.js"></script></body></html>`

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, sampleHTML)
		case "/gzipped":
			// Simulate an upstream that always returns gzipped HTML even if Accept-Encoding was stripped.
			var buf bytes.Buffer
			gz := gzip.NewWriter(&buf)
			_, _ = gz.Write([]byte(sampleHTML))
			_ = gz.Close()
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Encoding", "gzip")
			_, _ = w.Write(buf.Bytes())
		case "/api/data":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"ok":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	u, _ := url.Parse(upstream.URL)
	_, portStr, _ := net.SplitHostPort(u.Host)
	hubPort, _ := strconv.Atoi(portStr)

	p := New("127.0.0.1", 0, hubPort)
	p.SetNodeMeta(extensions.NodeMeta{
		ID:       "node-demo",
		Name:     "Workstation-01",
		Hostname: "ws01",
		OS:       "linux",
		Arch:     "amd64",
	})
	if err := p.Start(); err != nil {
		t.Fatalf("proxy Start failed: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = p.Stop(ctx)
	}()

	base := fmt.Sprintf("http://127.0.0.1:%d", p.ListenPort())

	// 1. Unauthenticated access to /_agyhub/ext/* must return 401.
	unauthExt, err := http.Get(base + "/_agyhub/ext/config.json")
	if err != nil {
		t.Fatal(err)
	}
	_ = unauthExt.Body.Close()
	if unauthExt.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated ext config, got %d", unauthExt.StatusCode)
	}

	// Authenticate via one-time ticket.
	ticket, err := p.IssueTicket()
	if err != nil {
		t.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	authResp, err := client.Get(base + ProxyAuthPath + "?ticket=" + url.QueryEscape(ticket))
	if err != nil {
		t.Fatal(err)
	}
	bodyBytes, _ := io.ReadAll(authResp.Body)
	_ = authResp.Body.Close()
	body := string(bodyBytes)

	// 2. Redirect target "/" should be HTML-injected with bootstrap, runtime.js, and node meta.
	if authResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on injected index, got %d", authResp.StatusCode)
	}
	if !strings.Contains(body, `id="agyhub-ext-bootstrap"`) || !strings.Contains(body, "Workstation-01") || !strings.Contains(body, "/_agyhub/ext/runtime.js") {
		t.Fatalf("expected injected extensions in /, got: %s", body)
	}

	// 3. Upstream gzipped HTML must be transparently decompressed & injected.
	gzResp, err := client.Get(base + "/gzipped")
	if err != nil {
		t.Fatal(err)
	}
	gzBodyBytes, _ := io.ReadAll(gzResp.Body)
	_ = gzResp.Body.Close()
	if gzResp.Header.Get("Content-Encoding") != "" {
		t.Fatalf("expected Content-Encoding cleared after HTML injection, got %q", gzResp.Header.Get("Content-Encoding"))
	}
	if !strings.Contains(string(gzBodyBytes), `id="agyhub-ext-bootstrap"`) {
		t.Fatalf("expected injected extensions in gzipped HTML, got: %s", string(gzBodyBytes))
	}

	// 4. Safe mode query parameter must skip HTML injection completely.
	safeResp, err := client.Get(base + "/?agyhub_safe_mode=1")
	if err != nil {
		t.Fatal(err)
	}
	safeBody, _ := io.ReadAll(safeResp.Body)
	_ = safeResp.Body.Close()
	if string(safeBody) != sampleHTML {
		t.Fatalf("expected untouched HTML in safe mode, got: %s", string(safeBody))
	}

	// 5. Non-HTML responses must pass through untouched.
	apiResp, err := client.Get(base + "/api/data")
	if err != nil {
		t.Fatal(err)
	}
	apiBody, _ := io.ReadAll(apiResp.Body)
	_ = apiResp.Body.Close()
	if string(apiBody) != `{"ok":true}` {
		t.Fatalf("expected untouched JSON API response, got: %s", string(apiBody))
	}

	// 6. Authenticated /_agyhub/ext/config.json & runtime.js work; path traversal returns 404.
	cfgResp, err := client.Get(base + "/_agyhub/ext/config.json")
	if err != nil {
		t.Fatal(err)
	}
	var boot extensions.BootstrapPayload
	if err := json.NewDecoder(cfgResp.Body).Decode(&boot); err != nil {
		t.Fatal(err)
	}
	_ = cfgResp.Body.Close()
	if boot.Node.Name != "Workstation-01" || !boot.Config.Enabled {
		t.Fatalf("unexpected ext config payload: %+v", boot)
	}

	rtResp, err := client.Get(base + "/_agyhub/ext/runtime.js")
	if err != nil {
		t.Fatal(err)
	}
	rtBody, _ := io.ReadAll(rtResp.Body)
	_ = rtResp.Body.Close()
	if rtResp.StatusCode != http.StatusOK || !strings.Contains(rtResp.Header.Get("Content-Type"), "javascript") || !strings.Contains(string(rtBody), "__AGYHUB_EXT__") {
		t.Fatalf("unexpected runtime.js response: status=%d ct=%q", rtResp.StatusCode, rtResp.Header.Get("Content-Type"))
	}

	travResp, err := client.Get(base + "/_agyhub/ext/..%2Fembed.go")
	if err != nil {
		t.Fatal(err)
	}
	_ = travResp.Body.Close()
	if travResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for traversal path, got %d", travResp.StatusCode)
	}

	// 7. Disabling extensions skips injection dynamically without restarting proxy.
	disabledCfg := protocol.DefaultExtensionsConfig()
	disabledCfg.Enabled = false
	p.SetExtensionsConfig(disabledCfg)

	offResp, err := client.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	offBody, _ := io.ReadAll(offResp.Body)
	_ = offResp.Body.Close()
	if string(offBody) != sampleHTML {
		t.Fatalf("expected untouched HTML when extensions disabled, got: %s", string(offBody))
	}
}

func TestMultiNodeSameHostCookieIsolationAndStripping(t *testing.T) {
	var lastUpstreamCookie string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastUpstreamCookie = r.Header.Get("Cookie")
		_, _ = io.WriteString(w, "ok")
	}))
	defer upstream.Close()

	u, _ := url.Parse(upstream.URL)
	_, portStr, _ := net.SplitHostPort(u.Host)
	hubPort, _ := strconv.Atoi(portStr)

	pA := New("127.0.0.1", 0, hubPort)
	pA.SetNodeMeta(extensions.NodeMeta{ID: "node-alpha", Name: "Alpha"})
	if err := pA.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = pA.Stop(ctx)
	}()

	pB := New("127.0.0.1", 0, hubPort)
	pB.SetNodeMeta(extensions.NodeMeta{ID: "node-beta", Name: "Beta"})
	if err := pB.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = pB.Stop(ctx)
	}()

	baseA := fmt.Sprintf("http://127.0.0.1:%d", pA.ListenPort())
	baseB := fmt.Sprintf("http://127.0.0.1:%d", pB.ListenPort())

	// Single shared CookieJar across both ports on 127.0.0.1 (RFC 6265 shares cookies across ports).
	jar, _ := cookiejar.New(nil)
	hostURL, _ := url.Parse("http://127.0.0.1/")
	jar.SetCookies(hostURL, []*http.Cookie{
		{Name: "agyhub_session", Value: "master-control-secret-session", Path: "/"},
		{Name: "upstream_pref", Value: "keep-me", Path: "/"},
	})
	client := &http.Client{Jar: jar}

	// 1. Authenticate on Node Alpha.
	ticketA, err := pA.IssueTicket()
	if err != nil {
		t.Fatal(err)
	}
	respA, err := client.Get(baseA + ProxyAuthPath + "?ticket=" + url.QueryEscape(ticketA))
	if err != nil {
		t.Fatal(err)
	}
	_ = respA.Body.Close()
	if respA.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on node A after ticket exchange, got %d", respA.StatusCode)
	}

	// 2. Authenticate on Node Beta on the same host 127.0.0.1.
	ticketB, err := pB.IssueTicket()
	if err != nil {
		t.Fatal(err)
	}
	respB, err := client.Get(baseB + ProxyAuthPath + "?ticket=" + url.QueryEscape(ticketB))
	if err != nil {
		t.Fatal(err)
	}
	_ = respB.Body.Close()
	if respB.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on node B after ticket exchange, got %d", respB.StatusCode)
	}

	// 3. Node Alpha must STILL be authenticated (no cross-port cookie overwrite),
	// and upstream must NOT receive agyhub_session or any agyhub_proxy_session_* cookies.
	recheckA, err := client.Get(baseA + "/check")
	if err != nil {
		t.Fatal(err)
	}
	_ = recheckA.Body.Close()
	if recheckA.StatusCode != http.StatusOK {
		t.Fatalf("expected node A session to remain valid after opening node B, got %d", recheckA.StatusCode)
	}
	if strings.Contains(lastUpstreamCookie, "agyhub_session") || strings.Contains(lastUpstreamCookie, "agyhub_proxy_session") {
		t.Fatalf("expected AgyHub control & proxy cookies stripped before upstream, got %q", lastUpstreamCookie)
	}
	if lastUpstreamCookie != "upstream_pref=keep-me" {
		t.Fatalf("expected unrelated upstream cookie preserved, got %q", lastUpstreamCookie)
	}
}
