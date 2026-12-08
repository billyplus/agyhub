package proxy

import (
	"context"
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
