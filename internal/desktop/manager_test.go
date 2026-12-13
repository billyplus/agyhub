package desktop

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"agyhub/internal/protocol"
	"agyhub/internal/server"
)

func TestDesktopManagerLocalAndRemoteModeSwitch(t *testing.T) {
	baseDir := t.TempDir()
	uiFS := fstest.MapFS{
		"index.html": {Data: []byte("<!doctype html><title>AgyHub Desktop UI</title>")},
	}

	mgr, err := NewManager(baseDir, uiFS)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer mgr.Shutdown()

	// Use ephemeral port and disable embedded agent for fast deterministic testing.
	cfg := mgr.Config()
	if cfg.LocalListen != "127.0.0.1:18300" {
		t.Fatalf("expected secure loopback default LocalListen, got %q", cfg.LocalListen)
	}
	nonLoopbackCfg := cfg
	nonLoopbackCfg.LocalListen = "0.0.0.0:18300"
	nonLoopbackCfg.LocalPassword = ""
	if _, err := mgr.ApplyConfig(nonLoopbackCfg); err == nil {
		t.Fatal("expected ApplyConfig to reject non-loopback LocalListen without LocalPassword")
	}

	cfg.LocalListen = "127.0.0.1:0"
	cfg.LocalWithAgent = false
	cfg.RemoteWithAgent = false
	cfg.LocalPassword = "super-secret-ui-password"
	state, err := mgr.ApplyConfig(cfg)
	if err != nil {
		t.Fatalf("ApplyConfig local failed: %v", err)
	}
	if !state.IsDesktop || state.Mode != ModeLocal || state.LocalActualPort == "" || !state.HasLocalPassword {
		t.Fatalf("unexpected initial local state: %+v", state)
	}

	// Verify /_desktop/state never exposes LocalPassword in plaintext, and blocks cross-origin requests.
	stateResp, err := http.Get(mgr.BridgeURL() + "/_desktop/state")
	if err != nil {
		t.Fatalf("bridge state failed: %v", err)
	}
	stateRaw, _ := io.ReadAll(stateResp.Body)
	_ = stateResp.Body.Close()
	if strings.Contains(string(stateRaw), "super-secret-ui-password") {
		t.Fatalf("/_desktop/state leaked plaintext localPassword: %s", string(stateRaw))
	}

	badReq, _ := http.NewRequest(http.MethodGet, mgr.BridgeURL()+"/_desktop/state", nil)
	badReq.Header.Set("Origin", "https://evil.example.com")
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatalf("bridge cross-origin check failed: %v", err)
	}
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin bridge request, got %d", badResp.StatusCode)
	}

	// Clear LocalPassword for the remaining local/remote switch test.
	cfg.LocalPassword = ""
	state, err = mgr.ApplyConfig(cfg)
	if err != nil {
		t.Fatalf("clear LocalPassword failed: %v", err)
	}

	// Verify that when LocalPassword is empty, the external LocalListen port blocks /api/info and /api/nodes
	// while still serving /api/health (and /ws/agent), whereas the Desktop BridgeURL continues working seamlessly.
	extBase := "http://127.0.0.1:" + state.LocalActualPort
	extInfoResp, err := http.Get(extBase + "/api/info")
	if err != nil {
		t.Fatalf("external /api/info request failed: %v", err)
	}
	_ = extInfoResp.Body.Close()
	if extInfoResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on external LocalListen /api/info when LocalPassword is empty, got %d", extInfoResp.StatusCode)
	}
	extHealthResp, err := http.Get(extBase + "/api/health")
	if err != nil {
		t.Fatalf("external /api/health request failed: %v", err)
	}
	_ = extHealthResp.Body.Close()
	if extHealthResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on external LocalListen /api/health, got %d", extHealthResp.StatusCode)
	}
	bridgeInfoResp, err := http.Get(mgr.BridgeURL() + "/api/info")
	if err != nil {
		t.Fatalf("bridge /api/info request failed: %v", err)
	}
	_ = bridgeInfoResp.Body.Close()
	if bridgeInfoResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on Desktop BridgeURL /api/info, got %d", bridgeInfoResp.StatusCode)
	}

	// Verify /_desktop/state and /api/health work through bridge.
	resp, err := http.Get(mgr.BridgeURL() + "/api/health")
	if err != nil {
		t.Fatalf("bridge health failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from local health, got %d", resp.StatusCode)
	}

	// Spin up a mock remote AgyHub server (with Secure cookie + /api/nodes + open-url).
	var gotRemoteHost atomic.Value
	remoteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotRemoteHost.Store(r.Host)
		switch r.URL.Path {
		case "/api/auth/login":
			http.SetCookie(w, &http.Cookie{
				Name:     "agyhub_session",
				Value:    "abc",
				Path:     "/",
				HttpOnly: true,
				Secure:   true,
			})
			_, _ = io.WriteString(w, `{"ok":true}`)
		case "/api/nodes":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"nodes": []protocol.NodeInfo{
					{
						ID:          "remote-1",
						Name:        "Remote-Mac",
						Online:      true,
						Status:      protocol.StatusRunning,
						HasHubToken: true,
						AccessMode:  protocol.AccessTunnel,
						TunnelPort:  19001,
					},
				},
			})
		case "/api/nodes/remote-1/open-url":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"url": "http://" + strings.Split(r.Host, ":")[0] + ":19001/#t=secret",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer remoteSrv.Close()

	// Hot-switch Desktop to ModeRemote.
	cfg.Mode = ModeRemote
	cfg.RemoteURL = remoteSrv.URL
	state, err = mgr.ApplyConfig(cfg)
	if err != nil {
		t.Fatalf("ApplyConfig remote failed: %v", err)
	}
	if state.Mode != ModeRemote || state.RemoteURL != remoteSrv.URL {
		t.Fatalf("unexpected remote state: %+v", state)
	}

	// Verify login Set-Cookie has Secure stripped on loopback bridge.
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	loginResp, err := client.Post(mgr.BridgeURL()+"/api/auth/login", "application/json", bytes.NewBufferString(`{"password":"x"}`))
	if err != nil {
		t.Fatalf("remote login proxy failed: %v", err)
	}
	setCookieHeader := loginResp.Header.Get("Set-Cookie")
	_ = loginResp.Body.Close()
	if strings.Contains(strings.ToLower(setCookieHeader), "secure") {
		t.Fatalf("expected Secure flag stripped on loopback Set-Cookie, got %q", setCookieHeader)
	}

	// Verify /api/nodes/remote-1/open-url receives the remote Host (not loopback bridge port).
	openResp, err := client.Get(mgr.BridgeURL() + "/api/nodes/remote-1/open-url")
	if err != nil {
		t.Fatalf("open-url proxy failed: %v", err)
	}
	var openBody struct {
		URL string `json:"url"`
	}
	_ = json.NewDecoder(openResp.Body).Decode(&openBody)
	_ = openResp.Body.Close()
	hostStr, _ := gotRemoteHost.Load().(string)
	if !strings.HasPrefix(openBody.URL, "http://127.0.0.1:19001/#t=secret") || hostStr == "" {
		t.Fatalf("unexpected open-url %q (remoteHost=%q)", openBody.URL, hostStr)
	}

	// Wait briefly for remote tray poller to pick up the remote node.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(mgr.CurrentNodes()) == 1 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if nodes := mgr.CurrentNodes(); len(nodes) != 1 || nodes[0].ID != "remote-1" {
		t.Fatalf("expected remote node cached by tray poller, got %+v", nodes)
	}

	// Switch back to ModeLocal and confirm local server starts cleanly again.
	cfg.Mode = ModeLocal
	state, err = mgr.ApplyConfig(cfg)
	if err != nil {
		t.Fatalf("switch back to local failed: %v", err)
	}
	if state.Mode != ModeLocal || state.LocalActualPort == "" {
		t.Fatalf("unexpected state after switch back to local: %+v", state)
	}
}

func TestDesktopRemoteModeAutoConnectsLocalAgent(t *testing.T) {
	// 1. Start a real remote AgyHub Server with UI password + Agent token + Tunnel enabled.
	remoteStore, err := server.NewSQLiteStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSQLiteStore failed: %v", err)
	}
	defer func() { _ = remoteStore.Close() }()

	remoteHub, err := server.NewHub(remoteStore, server.TunnelConfig{
		Enabled:   true,
		Bind:      "127.0.0.1",
		PortStart: 19200,
		PortEnd:   19299,
	})
	if err != nil {
		t.Fatalf("NewHub failed: %v", err)
	}
	defer remoteHub.Close()

	const (
		remoteAgentToken = "remote-secret-token-123"
		remoteUIPassword = "remote-ui-password-456"
	)
	remoteAuth := server.NewAuthManager(remoteAgentToken, remoteUIPassword)
	remoteSrv := httptest.NewServer(server.NewHandler(remoteHub, remoteAuth, server.ServerInfo{
		Version:       "test",
		AgentToken:    remoteAgentToken,
		Mode:          "server",
		TunnelEnabled: true,
	}, nil))
	defer remoteSrv.Close()

	// 2. Start Desktop Manager in ModeRemote with RemoteWithAgent=true and NO token configured.
	baseDir := t.TempDir()
	uiFS := fstest.MapFS{
		"index.html": {Data: []byte("<!doctype html><title>AgyHub Desktop UI</title>")},
	}
	mgr, err := NewManager(baseDir, uiFS)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	mgr.agentProxyPort = 0
	defer mgr.Shutdown()

	cfg := mgr.Config()
	if !cfg.RemoteWithAgent {
		t.Fatalf("expected RemoteWithAgent default true")
	}
	cfg.Mode = ModeRemote
	cfg.RemoteURL = remoteSrv.URL
	cfg.RemoteWithAgent = true
	cfg.RemoteAgentToken = ""
	cfg.LocalWithAgent = false
	cfg.LocalListen = "127.0.0.1:0"

	if _, err := mgr.ApplyConfig(cfg); err != nil {
		t.Fatalf("ApplyConfig remote failed: %v", err)
	}

	// Before login, /api/info returns 401 so agent waits for authentication.
	waitForCondition(t, 2*time.Second, func() bool {
		return mgr.State().RemoteAgentStatus == "waiting_auth"
	}, "remote agent to enter waiting_auth before login")

	// 3. Log in through the Desktop loopback bridge; manager should auto-discover token and connect local agent.
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	loginResp, err := client.Post(
		mgr.BridgeURL()+"/api/auth/login",
		"application/json",
		bytes.NewBufferString(`{"password":"`+remoteUIPassword+`"}`),
	)
	if err != nil {
		t.Fatalf("login failed: %v", err)
	}
	_ = loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 login, got %d", loginResp.StatusCode)
	}

	waitForCondition(t, 4*time.Second, func() bool {
		st := mgr.State()
		nodes := remoteHub.ListNodes()
		return st.RemoteAgentStatus == "connected" && st.HasRemoteAgentToken &&
			len(nodes) == 1 && nodes[0].Online && nodes[0].TunnelConnected
	}, "local agent to auto-connect to remote server with tunnel")

	// Verify /_desktop/state never leaks RemoteAgentToken in plaintext.
	stateResp, err := http.Get(mgr.BridgeURL() + "/_desktop/state")
	if err != nil {
		t.Fatalf("GET /_desktop/state failed: %v", err)
	}
	stateRaw, _ := io.ReadAll(stateResp.Body)
	_ = stateResp.Body.Close()
	if strings.Contains(string(stateRaw), remoteAgentToken) {
		t.Fatalf("/_desktop/state leaked plaintext remoteAgentToken: %s", string(stateRaw))
	}

	// Verify discovered token was persisted to desktop.json for future restarts.
	persisted, _, err := LoadOrCreateConfig(baseDir)
	if err != nil {
		t.Fatalf("LoadOrCreateConfig failed: %v", err)
	}
	if persisted.RemoteAgentToken != remoteAgentToken {
		t.Fatalf("expected persisted RemoteAgentToken %q, got %q", remoteAgentToken, persisted.RemoteAgentToken)
	}

	// 4. Verify switching back to ModeLocal cleanly disconnects the remote embedded agent.
	cfg = mgr.Config()
	cfg.Mode = ModeLocal
	if _, err := mgr.ApplyConfig(cfg); err != nil {
		t.Fatalf("switch back to local failed: %v", err)
	}
	waitForCondition(t, 3*time.Second, func() bool {
		nodes := remoteHub.ListNodes()
		if len(nodes) != 1 || nodes[0].Online {
			return false
		}
		audits, err := remoteHub.ListAudit(10, nodes[0].ID)
		if err != nil {
			return false
		}
		for _, a := range audits {
			if a.Action == "node.offline" {
				return true
			}
		}
		return false
	}, "remote node to go offline after switching away from ModeRemote")
}

func TestDesktopRemoteModeExplicitTokenAndURLSwitch(t *testing.T) {
	remoteStore, err := server.NewSQLiteStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSQLiteStore failed: %v", err)
	}
	defer func() { _ = remoteStore.Close() }()

	remoteHub, err := server.NewHub(remoteStore, server.TunnelConfig{
		Enabled:   true,
		Bind:      "127.0.0.1",
		PortStart: 19300,
		PortEnd:   19399,
	})
	if err != nil {
		t.Fatalf("NewHub failed: %v", err)
	}
	defer remoteHub.Close()

	const (
		remoteAgentToken = "explicit-token-abc"
		remoteUIPassword = "locked-ui-password"
	)
	remoteAuth := server.NewAuthManager(remoteAgentToken, remoteUIPassword)
	remoteSrv := httptest.NewServer(server.NewHandler(remoteHub, remoteAuth, server.ServerInfo{
		Version:       "test",
		AgentToken:    remoteAgentToken,
		Mode:          "server",
		TunnelEnabled: true,
	}, nil))
	defer remoteSrv.Close()

	baseDir := t.TempDir()
	uiFS := fstest.MapFS{
		"index.html": {Data: []byte("<!doctype html><title>AgyHub Desktop UI</title>")},
	}
	mgr, err := NewManager(baseDir, uiFS)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	mgr.agentProxyPort = 0
	defer mgr.Shutdown()

	// With explicit token, local agent should connect immediately without needing UI login.
	cfg := mgr.Config()
	cfg.Mode = ModeRemote
	cfg.RemoteURL = remoteSrv.URL
	cfg.RemoteWithAgent = true
	cfg.RemoteAgentToken = remoteAgentToken
	if _, err := mgr.ApplyConfig(cfg); err != nil {
		t.Fatalf("ApplyConfig failed: %v", err)
	}

	waitForCondition(t, 4*time.Second, func() bool {
		nodes := remoteHub.ListNodes()
		return mgr.State().RemoteAgentStatus == "connected" && len(nodes) == 1 && nodes[0].Online
	}, "local agent with explicit token to connect without UI login")

	// Changing remoteUrl via /_desktop/config without specifying a new token should clear old token.
	payload := `{"mode":"remote","remoteUrl":"http://127.0.0.1:1","remoteWithAgent":false}`
	resp, err := http.Post(mgr.BridgeURL()+"/_desktop/config", "application/json", strings.NewReader(payload))
	if err != nil {
		t.Fatalf("POST /_desktop/config failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from /_desktop/config, got %d", resp.StatusCode)
	}
	if mgr.State().HasRemoteAgentToken {
		t.Fatalf("expected old RemoteAgentToken cleared when switching remoteUrl")
	}
	waitForCondition(t, 3*time.Second, func() bool {
		nodes := remoteHub.ListNodes()
		if len(nodes) != 1 || nodes[0].Online {
			return false
		}
		audits, err := remoteHub.ListAudit(10, nodes[0].ID)
		if err != nil {
			return false
		}
		for _, a := range audits {
			if a.Action == "node.offline" {
				return true
			}
		}
		return false
	}, "remote node to go offline after disabling remote agent")
}

func waitForCondition(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}
