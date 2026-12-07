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
	t.Cleanup(func() { hub.WaitPersisted() })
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
				reply, _ := protocol.EncodeMessage(protocol.MsgCommandResult, msg.RequestID, protocol.CommandResultPayload{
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
				})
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

	// 6. /api/nodes/{id}/open-url returns the assembled URL with token.
	openResp, err := client.Get(srv.URL + "/api/nodes/node-win-1/open-url")
	if err != nil {
		t.Fatal(err)
	}
	var openBody struct {
		URL string `json:"url"`
	}
	_ = json.NewDecoder(openResp.Body).Decode(&openBody)
	_ = openResp.Body.Close()
	expectedURL := "http://192.168.1.10:18319/#t=" + secretHubToken
	if openBody.URL != expectedURL {
		t.Fatalf("expected open URL %q, got %q", expectedURL, openBody.URL)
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

	// 5. Send HTTP request through Server's tunnel gateway port.
	tunnelAddr := fmt.Sprintf("127.0.0.1:%d", node.TunnelPort)
	req, _ := http.NewRequest(http.MethodGet, "http://"+tunnelAddr+"/index.html", nil)
	req.Header.Set("Origin", "http://example-client.local:19001")
	resp, err := http.DefaultClient.Do(req)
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

	// 6. Send WebSocket traffic through Server's tunnel gateway port.
	wsConn, _, err := websocket.DefaultDialer.Dial("ws://"+tunnelAddr+"/ws", http.Header{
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
