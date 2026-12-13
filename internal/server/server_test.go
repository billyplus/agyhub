package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gorilla/websocket"

	"agyhub/internal/agent"
	"agyhub/internal/config"
	"agyhub/internal/protocol"
)

func TestServerAgentRPCAuthAndTokenIsolation(t *testing.T) {
	dir := t.TempDir()
	store, err := NewJSONStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	hub, err := NewHub(store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { hub.Close() })
	auth := NewAuthManager("agent-secret", "ui-pass")
	uiFS := fstest.MapFS{
		"index.html": {Data: []byte("<!doctype html><title>AgyHub</title>")},
	}

	srv := httptest.NewServer(NewHandler(hub, auth, ServerInfo{
		Version:    "test",
		AgentToken: "agent-secret",
		Mode:       "server",
	}, uiFS))
	defer srv.Close()

	// 1. Agent without valid token must be rejected.
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/agent"
	if _, resp, err := websocket.DefaultDialer.Dial(wsURL, nil); err == nil {
		t.Fatal("expected unauthenticated agent WS dial to fail")
	} else if resp != nil && resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", resp.StatusCode)
	}

	// 2. Connect authenticated agent and register with a hub token.
	agentConn, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{
		"Authorization": {"Bearer agent-secret"},
	})
	if err != nil {
		t.Fatalf("authenticated agent dial failed: %v", err)
	}
	defer agentConn.Close()

	const secretHubToken = "0123456789abcdef0123456789abcdef"
	regMsg, _ := protocol.EncodeMessage(protocol.MsgRegister, "", protocol.RegisterPayload{
		Node: protocol.NodeInfo{
			ID:        "node-win-1",
			Name:      "Win-Desktop",
			Hostname:  "WIN-PC",
			OS:        "windows",
			Arch:      "amd64",
			Status:    protocol.StatusRunning,
			HubPort:   18318,
			ProxyPort: 18319,
			ProxyHost: "192.168.1.10",
		},
		HubToken: secretHubToken,
	})
	if err := agentConn.WriteJSON(regMsg); err != nil {
		t.Fatal(err)
	}

	// Fake agent command responder loop
	go func() {
		for {
			_, data, err := agentConn.ReadMessage()
			if err != nil {
				return
			}
			var msg protocol.Message
			if err := json.Unmarshal(data, &msg); err != nil {
				continue
			}
			if msg.Type == protocol.MsgCommand {
				var cmd protocol.CommandPayload
				_ = json.Unmarshal(msg.Payload, &cmd)
				payload := protocol.CommandResultPayload{
					OK: true,
					Node: &protocol.NodeInfo{
						ID:        "node-win-1",
						Name:      "Win-Desktop",
						Hostname:  "WIN-PC",
						OS:        "windows",
						Arch:      "amd64",
						Status:    protocol.StatusStopped,
						HubPort:   18318,
						ProxyPort: 18319,
						ProxyHost: "192.168.1.10",
					},
				}
				if cmd.Action == protocol.ActionIssueProxyTicket {
					payload.ProxyTicket = "one-time-ticket-1"
				}
				reply, _ := protocol.EncodeMessage(protocol.MsgCommandResult, msg.RequestID, payload)
				_ = agentConn.WriteJSON(reply)
			}
		}
	}()

	// Wait for registration to settle.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := hub.GetNode("node-win-1"); ok {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	// 3. UI client must be rejected before login.
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	resp, err := client.Get(srv.URL + "/api/nodes")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 before login, got %d", resp.StatusCode)
	}

	// 4. Login with wrong password fails, right password succeeds.
	badResp, _ := client.Post(srv.URL+"/api/auth/login", "application/json", bytes.NewBufferString(`{"password":"wrong"}`))
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong password, got %d", badResp.StatusCode)
	}

	okResp, err := client.Post(srv.URL+"/api/auth/login", "application/json", bytes.NewBufferString(`{"password":"ui-pass"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on login, got %d", okResp.StatusCode)
	}

	// 5. /api/nodes must return node without leaking raw hubToken.
	nodesResp, err := client.Get(srv.URL + "/api/nodes")
	if err != nil {
		t.Fatal(err)
	}
	var nodesBody struct {
		Nodes []protocol.NodeInfo `json:"nodes"`
	}
	if err := json.NewDecoder(nodesResp.Body).Decode(&nodesBody); err != nil {
		t.Fatal(err)
	}
	_ = nodesResp.Body.Close()
	if len(nodesBody.Nodes) != 1 || !nodesBody.Nodes[0].HasHubToken {
		t.Fatalf("unexpected nodes payload: %+v", nodesBody.Nodes)
	}

	// 6. /api/nodes/{id}/open-url returns the assembled URL with token and no-store cache headers.
	openResp, err := client.Post(srv.URL+"/api/nodes/node-win-1/open-url", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	if cc := openResp.Header.Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Fatalf("expected no-store Cache-Control header, got %q", cc)
	}
	var openBody struct {
		URL string `json:"url"`
	}
	_ = json.NewDecoder(openResp.Body).Decode(&openBody)
	_ = openResp.Body.Close()
	expectedURL := "http://192.168.1.10:18319/_agyhub/auth?ticket=one-time-ticket-1#t=" + secretHubToken
	if openBody.URL != expectedURL {
		t.Fatalf("expected open URL %q, got %q", expectedURL, openBody.URL)
	}

	// 6a. Login rate limiting blocks repeated failures from the same IP.
	rlClient := &http.Client{}
	for i := 0; i < 5; i++ {
		r, err := rlClient.Post(srv.URL+"/api/auth/login", "application/json", bytes.NewBufferString(`{"password":"wrong"}`))
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Body.Close()
		if r.StatusCode != http.StatusUnauthorized {
			t.Fatalf("attempt %d: expected 401, got %d", i+1, r.StatusCode)
		}
	}
	blockedResp, err := rlClient.Post(srv.URL+"/api/auth/login", "application/json", bytes.NewBufferString(`{"password":"ui-pass"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = blockedResp.Body.Close()
	if blockedResp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after 5 failed login attempts, got %d", blockedResp.StatusCode)
	}

	// 6b. Authenticated cross-origin /ws/ui connection must still be rejected (CSWSH protection).
	uiWSURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/ui"
	wsDialer := &websocket.Dialer{Jar: jar}
	if _, wsResp, err := wsDialer.Dial(uiWSURL, http.Header{
		"Origin": {"https://evil.example.com"},
	}); err == nil {
		t.Fatal("expected cross-origin /ws/ui dial to fail")
	} else if wsResp != nil && wsResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin /ws/ui, got %d", wsResp.StatusCode)
	}

	// 7. Stop command RPC updates state to stopped.
	stopResp, err := client.Post(srv.URL+"/api/nodes/node-win-1/stop", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	var stopBody struct {
		OK   bool              `json:"ok"`
		Node protocol.NodeInfo `json:"node"`
	}
	_ = json.NewDecoder(stopResp.Body).Decode(&stopBody)
	_ = stopResp.Body.Close()
	if !stopBody.OK || stopBody.Node.Status != protocol.StatusStopped {
		t.Fatalf("unexpected stop response: %+v", stopBody)
	}
}

func TestSQLiteStoreMigrationPersistenceAndAudit(t *testing.T) {
	dir := t.TempDir()
	legacyNodes := []protocol.NodeInfo{
		{
			ID:         "legacy-node-1",
			Name:       "Legacy-Linux",
			Hostname:   "linux-box",
			OS:         "linux",
			Arch:       "amd64",
			Online:     true,
			Status:     protocol.StatusRunning,
			HubPort:    18318,
			ProxyPort:  18319,
			AccessMode: protocol.AccessDirectLAN,
			LastSeen:   time.Now().UTC(),
		},
	}
	raw, _ := json.Marshal(legacyNodes)
	if err := os.WriteFile(filepath.Join(dir, "nodes.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := NewSQLiteStore(dir)
	if err != nil {
		t.Fatalf("NewSQLiteStore failed: %v", err)
	}
	loaded, err := store.LoadAll()
	if err != nil {
		t.Fatalf("LoadAll failed: %v", err)
	}
	if len(loaded) != 1 || loaded[0].ID != "legacy-node-1" {
		t.Fatalf("expected migrated node, got %+v", loaded)
	}
	if loaded[0].Online || loaded[0].Status != protocol.StatusStopped {
		t.Fatalf("expected migrated node reset to offline/stopped on boot, got %+v", loaded[0])
	}

	// Update tunnel port + access mode and verify persistence across reopen.
	loaded[0].TunnelPort = 19005
	loaded[0].AccessMode = protocol.AccessTunnel
	if err := store.SaveAll(loaded); err != nil {
		t.Fatalf("SaveAll failed: %v", err)
	}
	if err := store.AppendAudit(AuditLogEntry{
		Actor:    "ui:127.0.0.1",
		Action:   "node.config",
		NodeID:   "legacy-node-1",
		NodeName: "Legacy-Linux",
		OK:       true,
		Detail:   "switched to tunnel",
	}); err != nil {
		t.Fatalf("AppendAudit failed: %v", err)
	}
	_ = store.Close()

	store2, err := NewSQLiteStore(dir)
	if err != nil {
		t.Fatalf("reopen SQLiteStore failed: %v", err)
	}
	defer store2.Close()

	reloaded, err := store2.LoadAll()
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	if len(reloaded) != 1 || reloaded[0].TunnelPort != 19005 || reloaded[0].AccessMode != protocol.AccessTunnel {
		t.Fatalf("unexpected reloaded node: %+v", reloaded)
	}
	audits, err := store2.ListAudit(10, "legacy-node-1")
	if err != nil {
		t.Fatalf("ListAudit failed: %v", err)
	}
	if len(audits) != 1 || audits[0].Action != "node.config" || !audits[0].OK {
		t.Fatalf("unexpected audits: %+v", audits)
	}
}

func TestReverseTunnelEndToEndHTTPAndWebSocket(t *testing.T) {
	// 1. Fake upstream agy --hub verifying rewritten Host & Origin over tunnel.
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	var gotHost, gotOrigin string
	fakeHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost = r.Host
		gotOrigin = r.Header.Get("Origin")
		if r.URL.Path == "/ws" {
			ws, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer ws.Close()
			mt, msg, err := ws.ReadMessage()
			if err != nil {
				return
			}
			_ = ws.WriteMessage(mt, append([]byte("tunnel-echo:"), msg...))
			return
		}
		_, _ = io.WriteString(w, "hello-via-yamux-tunnel")
	}))
	defer fakeHub.Close()

	u, _ := url.Parse(fakeHub.URL)
	_, portStr, _ := net.SplitHostPort(u.Host)
	hubPort, _ := strconv.Atoi(portStr)

	// 2. Start AgyHub Server with SQLiteStore + TunnelGateway (PortStart: 0 -> ephemeral port).
	serverDir := t.TempDir()
	store, err := NewSQLiteStore(serverDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	hub, err := NewHub(store, TunnelConfig{
		Enabled:   true,
		Bind:      "127.0.0.1",
		PortStart: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()

	auth := NewAuthManager("tunnel-token", "")
	srv := httptest.NewServer(NewHandler(hub, auth, ServerInfo{
		Version:       "test",
		AgentToken:    "tunnel-token",
		Mode:          "server",
		TunnelEnabled: true,
	}, nil))
	defer srv.Close()

	// 3. Start real Agent client connecting to Server with AccessMode=tunnel.
	agentDir := t.TempDir()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/agent"
	client, err := agent.NewClient(config.AgentConfig{
		ServerURL:     wsURL,
		Token:         "tunnel-token",
		NodeID:        "node-tunnel-1",
		Name:          "NAT-Node",
		HubPort:       hubPort,
		ProxyBind:     "127.0.0.1",
		ProxyPort:     0,
		AccessMode:    "tunnel",
		TunnelEnabled: true,
		DataDir:       agentDir,
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agentDone := make(chan error, 1)
	go func() {
		agentDone <- client.Run(ctx)
	}()

	// 4. Wait until node registers AND yamux tunnel connects.
	var node protocol.NodeInfo
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if n, ok := hub.GetNode("node-tunnel-1"); ok && n.Online && n.TunnelConnected && n.TunnelPort > 0 {
			node = n
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !node.TunnelConnected || node.TunnelPort <= 0 {
		t.Fatalf("expected tunnel connected with allocated port, got %+v", node)
	}

	// 5. Direct unauthenticated HTTP/WS request through Server's tunnel gateway must fail with 401.
	tunnelAddr := fmt.Sprintf("127.0.0.1:%d", node.TunnelPort)
	unauthTunnelResp, err := http.Get("http://" + tunnelAddr + "/index.html")
	if err != nil {
		t.Fatalf("unauthenticated HTTP through tunnel failed: %v", err)
	}
	_ = unauthTunnelResp.Body.Close()
	if unauthTunnelResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated tunnel HTTP, got %d", unauthTunnelResp.StatusCode)
	}

	// Provide a hubToken on the node entry so open-url issues a real single-use ticket via the agent RPC.
	hub.mu.Lock()
	hub.nodes["node-tunnel-1"].hubToken = "tunnel-hub-secret"
	hub.mu.Unlock()

	// 5a. Verify HTTPS X-Forwarded-Proto produces an https:// ticket URL.
	httpsOpenReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/nodes/node-tunnel-1/open-url", nil)
	httpsOpenReq.Header.Set("X-Forwarded-Proto", "https")
	httpsOpenResp, err := http.DefaultClient.Do(httpsOpenReq)
	if err != nil {
		t.Fatalf("HTTPS open-url failed: %v", err)
	}
	var httpsOpenBody struct {
		URL string `json:"url"`
	}
	_ = json.NewDecoder(httpsOpenResp.Body).Decode(&httpsOpenBody)
	_ = httpsOpenResp.Body.Close()
	if !strings.HasPrefix(httpsOpenBody.URL, "https://") || !strings.Contains(httpsOpenBody.URL, "/_agyhub/auth?ticket=") {
		t.Fatalf("expected https one-time ticket URL, got %q", httpsOpenBody.URL)
	}

	// 5b. Obtain an HTTP ticket URL, exchange the one-time ticket on the tunnel port, and verify HTTP/WS work.
	openResp, err := http.Post(srv.URL+"/api/nodes/node-tunnel-1/open-url", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	var openBody struct {
		URL string `json:"url"`
	}
	_ = json.NewDecoder(openResp.Body).Decode(&openBody)
	_ = openResp.Body.Close()
	parsedOpen, err := url.Parse(openBody.URL)
	if err != nil || parsedOpen.Query().Get("ticket") == "" {
		t.Fatalf("expected valid ticket URL, got %q (err=%v)", openBody.URL, err)
	}

	tunnelJar, _ := cookiejar.New(nil)
	tunnelClient := &http.Client{Jar: tunnelJar}
	authTunnelReq, _ := http.NewRequest(http.MethodGet, "http://"+tunnelAddr+parsedOpen.RequestURI(), nil)
	authTunnelReq.Host = "example-client.local:19001"
	authTunnelResp, err := tunnelClient.Do(authTunnelReq)
	if err != nil {
		t.Fatalf("tunnel ticket exchange failed: %v", err)
	}
	authBody, _ := io.ReadAll(authTunnelResp.Body)
	_ = authTunnelResp.Body.Close()
	if authTunnelResp.StatusCode != http.StatusOK || string(authBody) != "hello-via-yamux-tunnel" {
		t.Fatalf("expected 200 hello-via-yamux-tunnel after ticket redirect, got status=%d body=%q", authTunnelResp.StatusCode, string(authBody))
	}

	// Replaying the same single-use ticket must fail with 401.
	replayResp, err := http.Get("http://" + tunnelAddr + parsedOpen.RequestURI())
	if err != nil {
		t.Fatalf("tunnel ticket replay check failed: %v", err)
	}
	_ = replayResp.Body.Close()
	if replayResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 when replaying tunnel ticket, got %d", replayResp.StatusCode)
	}

	req, _ := http.NewRequest(http.MethodGet, "http://"+tunnelAddr+"/index.html", nil)
	req.Host = "example-client.local:19001"
	req.Header.Set("Origin", "http://example-client.local:19001")
	resp, err := tunnelClient.Do(req)
	if err != nil {
		t.Fatalf("HTTP through tunnel failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "hello-via-yamux-tunnel" {
		t.Fatalf("unexpected HTTP tunnel response %q", string(body))
	}
	expectedLocal := fmt.Sprintf("localhost:%d", hubPort)
	if gotHost != expectedLocal || gotOrigin != "http://"+expectedLocal {
		t.Fatalf("expected rewritten Host/Origin %s, got host=%q origin=%q", expectedLocal, gotHost, gotOrigin)
	}

	// 6. Send WebSocket traffic through Server's tunnel gateway port using authenticated session cookie.
	tunnelOriginURL, _ := url.Parse("http://example-client.local:19001")
	tunnelWSURL, _ := url.Parse("http://" + tunnelAddr)
	tunnelJar.SetCookies(tunnelWSURL, tunnelJar.Cookies(tunnelOriginURL))
	wsDialer := websocket.Dialer{Jar: tunnelJar}
	wsConn, _, err := wsDialer.Dial("ws://"+tunnelAddr+"/ws", http.Header{
		"Host":   {"example-client.local:19001"},
		"Origin": {"http://example-client.local:19001"},
	})
	if err != nil {
		t.Fatalf("WebSocket through tunnel failed: %v", err)
	}
	if err := wsConn.WriteMessage(websocket.TextMessage, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	_, wsReply, err := wsConn.ReadMessage()
	_ = wsConn.Close()
	if err != nil {
		t.Fatal(err)
	}
	if string(wsReply) != "tunnel-echo:hello" {
		t.Fatalf("unexpected WS tunnel reply %q", string(wsReply))
	}

	// 6b. Cross-origin request over tunnel must be rejected with 403.
	badTunnelReq, _ := http.NewRequest(http.MethodGet, "http://"+tunnelAddr+"/index.html", nil)
	badTunnelReq.Header.Set("Origin", "https://evil.example.com")
	badTunnelResp, err := tunnelClient.Do(badTunnelReq)
	if err != nil {
		t.Fatalf("cross-origin tunnel request failed unexpectedly: %v", err)
	}
	_ = badTunnelResp.Body.Close()
	if badTunnelResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin tunnel request, got %d", badTunnelResp.StatusCode)
	}

	// 7. Verify PATCH /api/nodes/{id}/config can switch accessMode between lan_proxy and tunnel.
	patchReq, _ := http.NewRequest(http.MethodPatch, srv.URL+"/api/nodes/node-tunnel-1/config", bytes.NewBufferString(`{"accessMode":"lan_proxy"}`))
	patchReq.Header.Set("Content-Type", "application/json")
	patchResp, err := http.DefaultClient.Do(patchReq)
	if err != nil {
		t.Fatal(err)
	}
	var patchBody struct {
		OK   bool              `json:"ok"`
		Node protocol.NodeInfo `json:"node"`
	}
	_ = json.NewDecoder(patchResp.Body).Decode(&patchBody)
	_ = patchResp.Body.Close()
	if !patchBody.OK || patchBody.Node.AccessMode != protocol.AccessDirectLAN || patchBody.Node.TunnelPort != node.TunnelPort {
		t.Fatalf("expected switched to lan_proxy while preserving tunnelPort %d, got %+v", node.TunnelPort, patchBody)
	}

	patchReq2, _ := http.NewRequest(http.MethodPatch, srv.URL+"/api/nodes/node-tunnel-1/config", bytes.NewBufferString(`{"accessMode":"tunnel"}`))
	patchReq2.Header.Set("Content-Type", "application/json")
	patchResp2, err := http.DefaultClient.Do(patchReq2)
	if err != nil {
		t.Fatal(err)
	}
	_ = json.NewDecoder(patchResp2.Body).Decode(&patchBody)
	_ = patchResp2.Body.Close()
	if !patchBody.OK || patchBody.Node.AccessMode != protocol.AccessTunnel {
		t.Fatalf("expected switched back to tunnel, got %+v", patchBody)
	}

	// 8. Verify /api/audit contains registration and config events.
	auditResp, err := http.Get(srv.URL + "/api/audit?nodeId=node-tunnel-1")
	if err != nil {
		t.Fatal(err)
	}
	var auditBody struct {
		Logs []AuditLogEntry `json:"logs"`
	}
	_ = json.NewDecoder(auditResp.Body).Decode(&auditBody)
	_ = auditResp.Body.Close()
	if len(auditBody.Logs) < 2 || auditBody.Logs[0].Action != "node.config" {
		t.Fatalf("expected node.config and node.register audit logs, got %+v", auditBody.Logs)
	}

	// 9. Stop agent and verify SQLite retained the allocated tunnel port.
	cancel()
	<-agentDone
	hub.WaitPersisted()

	saved, err := store.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != 1 || saved[0].TunnelPort != node.TunnelPort {
		t.Fatalf("expected persisted tunnelPort %d in SQLite, got %+v", node.TunnelPort, saved)
	}
}

func TestExtensionsConfigPersistenceAndSync(t *testing.T) {
	dir := t.TempDir()
	store, err := NewSQLiteStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	hub, err := NewHub(store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { hub.Close() })

	auth := NewAuthManager("agent-secret", "")
	srv := httptest.NewServer(NewHandler(hub, auth, ServerInfo{Version: "test", Mode: "server"}, nil))
	t.Cleanup(func() { srv.Close() })

	// Connect an agent and verify it receives initial sync_extensions upon register.
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/agent"
	agentConn, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{
		"Authorization": {"Bearer agent-secret"},
	})
	if err != nil {
		t.Fatalf("agent dial failed: %v", err)
	}
	defer agentConn.Close()

	syncedCh := make(chan protocol.ExtensionsConfig, 4)
	go func() {
		for {
			_, data, err := agentConn.ReadMessage()
			if err != nil {
				return
			}
			var msg protocol.Message
			if err := json.Unmarshal(data, &msg); err != nil {
				continue
			}
			if msg.Type == protocol.MsgSyncExtensions {
				var cfg protocol.ExtensionsConfig
				if err := json.Unmarshal(msg.Payload, &cfg); err == nil {
					syncedCh <- cfg
				}
			}
		}
	}()

	regMsg, _ := protocol.EncodeMessage(protocol.MsgRegister, "", protocol.RegisterPayload{
		Node: protocol.NodeInfo{
			ID:       "node-ext-1",
			Name:     "Ext-Node",
			Hostname: "ext-host",
			OS:       "linux",
			Arch:     "amd64",
			Status:   protocol.StatusRunning,
		},
	})
	if err := agentConn.WriteJSON(regMsg); err != nil {
		t.Fatal(err)
	}

	select {
	case initialCfg := <-syncedCh:
		if !initialCfg.Enabled || initialCfg.Plugins[protocol.PluginTheme].Options["preset"] != "default" {
			t.Fatalf("unexpected initial synced extensions config: %+v", initialCfg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial sync_extensions push after register")
	}

	// Update config via PUT /api/extensions and verify agent receives the update and SQLite persists it.
	updatePayload := `{
		"enabled": true,
		"plugins": {
			"theme": {"enabled": true, "options": {"preset": "nord", "fontScale": 105}},
			"token-hud": {"enabled": true, "options": {"position": "top-center", "warnThreshold": 75, "compact": true}},
			"node-badge": {"enabled": false, "options": {"position": "top-left", "updateTitle": false, "accentBar": false}}
		}
	}`
	req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/extensions", bytes.NewBufferString(updatePayload))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var putBody struct {
		OK     bool                      `json:"ok"`
		Config protocol.ExtensionsConfig `json:"config"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&putBody); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !putBody.OK {
		t.Fatalf("expected 200 ok from PUT /api/extensions, got status=%d body=%+v", resp.StatusCode, putBody)
	}
	if putBody.Config.Plugins[protocol.PluginTheme].Options["preset"] != "nord" {
		t.Fatalf("expected theme preset nord, got %+v", putBody.Config)
	}

	select {
	case pushedCfg := <-syncedCh:
		if pushedCfg.Version != putBody.Config.Version || pushedCfg.Plugins[protocol.PluginTheme].Options["preset"] != "nord" {
			t.Fatalf("unexpected pushed config: %+v", pushedCfg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for updated sync_extensions push to agent")
	}

	// Verify GET /api/extensions and SQLite reload after creating a new Hub instance.
	getResp, err := http.Get(srv.URL + "/api/extensions")
	if err != nil {
		t.Fatal(err)
	}
	var getBody struct {
		Config protocol.ExtensionsConfig `json:"config"`
	}
	_ = json.NewDecoder(getResp.Body).Decode(&getBody)
	_ = getResp.Body.Close()
	if getBody.Config.Version != putBody.Config.Version {
		t.Fatalf("GET /api/extensions version mismatch: got %s want %s", getBody.Config.Version, putBody.Config.Version)
	}

	hub2, err := NewHub(store)
	if err != nil {
		t.Fatal(err)
	}
	defer hub2.Close()
	reloaded := hub2.GetExtensionsConfig()
	if reloaded.Version != putBody.Config.Version || reloaded.Plugins[protocol.PluginNodeBadge].Enabled {
		t.Fatalf("expected reloaded extensions config from SQLite to match saved state, got %+v", reloaded)
	}
}

func TestServerSecurityHardeningCSRFRebindingRateLimitAndTunnelAuth(t *testing.T) {
	// 1. Test clientIP & isHTTPSRequest against X-Forwarded-* spoofing.
	directReq := httptest.NewRequest(http.MethodPost, "http://192.168.1.10:18300/api/auth/login", nil)
	directReq.RemoteAddr = "198.51.100.77:54321"
	directReq.Header.Set("X-Forwarded-For", "1.2.3.4")
	directReq.Header.Set("X-Forwarded-Proto", "https")
	if got := clientIP(directReq); got != "198.51.100.77" {
		t.Fatalf("expected direct non-loopback clientIP to ignore X-Forwarded-For, got %q", got)
	}
	if isHTTPSRequest(directReq) {
		t.Fatal("expected non-loopback request to ignore spoofed X-Forwarded-Proto")
	}

	proxiedReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18300/api/auth/login", nil)
	proxiedReq.RemoteAddr = "127.0.0.1:41234"
	proxiedReq.Header.Set("X-Forwarded-For", "10.0.0.1, 10.0.0.2, 203.0.113.88")
	if got := clientIP(proxiedReq); got != "203.0.113.88" {
		t.Fatalf("expected rightmost X-Forwarded-For IP from local proxy, got %q", got)
	}

	// 2. Verify rotating spoofed leftmost X-Forwarded-For behind a local reverse proxy STILL triggers 429 rate limit.
	store, err := NewSQLiteStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	origRegWait := tunnelRegisterWait
	tunnelRegisterWait = 60 * time.Millisecond
	t.Cleanup(func() { tunnelRegisterWait = origRegWait })

	hub, err := NewHub(store, TunnelConfig{
		Enabled:   true,
		Bind:      "127.0.0.1",
		PortStart: 19401,
		PortEnd:   19405,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { hub.Close() })

	auth := NewAuthManager("agent-secret", "strong-ui-pass")
	srv := httptest.NewServer(NewHandler(hub, auth, ServerInfo{
		Version:       "test",
		AgentToken:    "agent-secret",
		Mode:          "server",
		TunnelEnabled: true,
	}, nil))
	t.Cleanup(func() { srv.Close() })

	for i := 0; i < 5; i++ {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/auth/login", bytes.NewBufferString(`{"password":"wrong"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-For", fmt.Sprintf("10.99.0.%d, 203.0.113.99", i+1))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("attempt %d: expected 401, got %d", i+1, resp.StatusCode)
		}
	}
	spoofedAttempt, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/auth/login", bytes.NewBufferString(`{"password":"strong-ui-pass"}`))
	spoofedAttempt.Header.Set("Content-Type", "application/json")
	spoofedAttempt.Header.Set("X-Forwarded-For", "10.99.99.99, 203.0.113.99")
	spoofedResp, err := http.DefaultClient.Do(spoofedAttempt)
	if err != nil {
		t.Fatal(err)
	}
	_ = spoofedResp.Body.Close()
	if spoofedResp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 despite spoofed leftmost X-Forwarded-For, got %d", spoofedResp.StatusCode)
	}

	// 3. Cross-origin and cross-port REST API requests must be blocked with 403 even with a valid session cookie.
	jar, _ := cookiejar.New(nil)
	authedClient := &http.Client{Jar: jar}
	loginReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/auth/login", bytes.NewBufferString(`{"password":"strong-ui-pass"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	loginReq.Header.Set("X-Forwarded-For", "203.0.113.100")
	loginResp, err := authedClient.Do(loginReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 login from fresh IP, got %d", loginResp.StatusCode)
	}

	for _, badHeaders := range []map[string]string{
		{"Origin": "https://evil.example.com"},
		{"Origin": "http://127.0.0.1:9999"},
		{"Origin": "null"},
		{"Sec-Fetch-Site": "cross-site"},
	} {
		csrfReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/nodes/batch", bytes.NewBufferString(`{"action":"stop"}`))
		for k, v := range badHeaders {
			csrfReq.Header.Set(k, v)
		}
		csrfResp, err := authedClient.Do(csrfReq)
		if err != nil {
			t.Fatal(err)
		}
		_ = csrfResp.Body.Close()
		if csrfResp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for headers %v, got %d", badHeaders, csrfResp.StatusCode)
		}
	}

	// 4. Unregistered nodeId on /ws/tunnel must be rejected without allocating a tunnel port.
	tunnelWSURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/tunnel?nodeId=unregistered-ghost"
	_, ghostResp, err := websocket.DefaultDialer.Dial(tunnelWSURL, http.Header{
		"Authorization": {"Bearer agent-secret"},
	})
	if err == nil {
		t.Fatal("expected /ws/tunnel for unregistered nodeId to fail")
	}
	if ghostResp == nil || ghostResp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for unregistered tunnel nodeId, got %v", ghostResp)
	}
	if port, _ := hub.tunnels.GetNodeState("unregistered-ghost"); port != 0 {
		t.Fatalf("expected 0 port allocated for unregistered nodeId, got %d", port)
	}

	// 5. Loopback no-auth server must block DNS rebinding Host headers while allowing localhost / 127.0.0.1.
	noAuthSrv := httptest.NewServer(NewHandler(hub, NewAuthManager("agent-secret", ""), ServerInfo{Version: "test"}, nil))
	t.Cleanup(func() { noAuthSrv.Close() })

	rebindReq, _ := http.NewRequest(http.MethodGet, noAuthSrv.URL+"/api/info", nil)
	rebindReq.Host = "rebind.attacker.example:18300"
	rebindResp, err := http.DefaultClient.Do(rebindReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = rebindResp.Body.Close()
	if rebindResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for DNS rebinding Host header on no-auth server, got %d", rebindResp.StatusCode)
	}

	localReq, _ := http.NewRequest(http.MethodGet, noAuthSrv.URL+"/api/info", nil)
	localReq.Host = "localhost:18300"
	localResp, err := http.DefaultClient.Do(localReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = localResp.Body.Close()
	if localResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for localhost Host header, got %d", localResp.StatusCode)
	}
}

func TestAgentWSReadTimeoutMarksSilentZombieNodeOffline(t *testing.T) {
	origReadTimeout := agentWSReadTimeout
	origPingInterval := agentWSPingInterval
	agentWSReadTimeout = 180 * time.Millisecond
	agentWSPingInterval = 60 * time.Millisecond
	t.Cleanup(func() {
		agentWSReadTimeout = origReadTimeout
		agentWSPingInterval = origPingInterval
	})

	hub, err := NewHub(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { hub.Close() })

	srv := httptest.NewServer(NewHandler(hub, NewAuthManager("tok", ""), ServerInfo{Version: "test"}, nil))
	t.Cleanup(func() { srv.Close() })

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/agent"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{
		"Authorization": {"Bearer tok"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	// Disable automatic Pong replies and stop reading so this connection simulates a dead/frozen peer.
	conn.SetPingHandler(func(string) error { return nil })

	regMsg, _ := protocol.EncodeMessage(protocol.MsgRegister, "", protocol.RegisterPayload{
		Node: protocol.NodeInfo{
			ID:     "zombie-node",
			Name:   "Frozen-Laptop",
			OS:     "linux",
			Arch:   "amd64",
			Status: protocol.StatusRunning,
		},
	})
	if err := conn.WriteJSON(regMsg); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		if n, ok := hub.GetNode("zombie-node"); ok && n.Online {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if n, ok := hub.GetNode("zombie-node"); !ok || !n.Online {
		t.Fatalf("expected zombie-node initially online, got %+v", n)
	}

	// Do not read or send anything; server read deadline must expire and mark node offline.
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if n, ok := hub.GetNode("zombie-node"); ok && !n.Online {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	n, _ := hub.GetNode("zombie-node")
	t.Fatalf("expected silent zombie node marked offline after read deadline, still got %+v", n)
}
