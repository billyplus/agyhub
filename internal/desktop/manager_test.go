package desktop

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"agyhub/internal/protocol"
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
	cfg.LocalListen = "127.0.0.1:0"
	cfg.LocalWithAgent = false
	state, err := mgr.ApplyConfig(cfg)
	if err != nil {
		t.Fatalf("ApplyConfig local failed: %v", err)
	}
	if !state.IsDesktop || state.Mode != ModeLocal || state.LocalActualPort == "" {
		t.Fatalf("unexpected initial local state: %+v", state)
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
	var gotRemoteHost string
	remoteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotRemoteHost = r.Host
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
	if !strings.HasPrefix(openBody.URL, "http://127.0.0.1:19001/#t=secret") || gotRemoteHost == "" {
		t.Fatalf("unexpected open-url %q (remoteHost=%q)", openBody.URL, gotRemoteHost)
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
