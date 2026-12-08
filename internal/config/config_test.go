package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSecureDefaults(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "nonexistent.yaml"))
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.Server.Listen != "127.0.0.1:18300" {
		t.Fatalf("expected loopback default server.listen, got %q", cfg.Server.Listen)
	}
	if cfg.Server.TunnelBind != "127.0.0.1" {
		t.Fatalf("expected loopback default server.tunnel_bind, got %q", cfg.Server.TunnelBind)
	}
	if cfg.Server.AllowInsecureNoAuth {
		t.Fatal("expected AllowInsecureNoAuth false by default")
	}
	if cfg.Agent.ProxyBind != "127.0.0.1" {
		t.Fatalf("expected loopback default agent.proxy_bind, got %q", cfg.Agent.ProxyBind)
	}
	if cfg.Agent.AccessMode != "tunnel" {
		t.Fatalf("expected default agent.access_mode 'tunnel', got %q", cfg.Agent.AccessMode)
	}
	if !cfg.Agent.TunnelEnabled || !cfg.Server.TunnelEnabled {
		t.Fatal("expected tunnel enabled by default")
	}
}

func TestIsPlaceholderSecret(t *testing.T) {
	for _, weak := range []string{
		"change-me-secret-token",
		"change-me-strong-ui-password",
		"ChangeMe",
		"replace-me",
	} {
		if !IsPlaceholderSecret(weak) {
			t.Fatalf("expected %q to be detected as placeholder secret", weak)
		}
	}
	if IsPlaceholderSecret("f3c9b2e1a4d09876543210fedcba9876") {
		t.Fatal("unexpected placeholder detection on random hex secret")
	}
}

func TestResolveTunnelBind(t *testing.T) {
	cases := []struct {
		listen string
		want   string
	}{
		{"", "127.0.0.1"},
		{"127.0.0.1:18300", "127.0.0.1"},
		{"localhost:18300", "127.0.0.1"},
		{"[::1]:18300", "127.0.0.1"},
		{":18300", "0.0.0.0"},
		{"0.0.0.0:18300", "0.0.0.0"},
		{"[::]:18300", "::"},
		{"192.168.31.17:18300", "192.168.31.17"},
		{"[fd00::1]:18300", "fd00::1"},
		{"myhost:18300", "0.0.0.0"},
	}
	for _, tc := range cases {
		if got := ResolveTunnelBind(tc.listen); got != tc.want {
			t.Errorf("ResolveTunnelBind(%q) = %q, want %q", tc.listen, got, tc.want)
		}
	}
}

func TestTunnelBindFollowsListenUnlessExplicit(t *testing.T) {
	// 1. Example config out of the box stays loopback, and follows --listen :18300.
	examplePath := filepath.Join("..", "..", "agyhub.example.yaml")
	cfg, err := Load(examplePath)
	if err != nil {
		t.Fatalf("Load example config failed: %v", err)
	}
	if cfg.Server.TunnelBind != "127.0.0.1" {
		t.Fatalf("expected example config default tunnel_bind 127.0.0.1, got %q", cfg.Server.TunnelBind)
	}
	cfg.Server.SetListen(":18300")
	if cfg.Server.TunnelBind != "0.0.0.0" {
		t.Fatalf("expected example config with SetListen(':18300') to resolve tunnel_bind 0.0.0.0, got %q", cfg.Server.TunnelBind)
	}

	// 2. YAML with non-loopback listen and empty/omitted tunnel_bind auto-binds.
	yamlPath := filepath.Join(t.TempDir(), "agyhub.yaml")
	if err := os.WriteFile(yamlPath, []byte("server:\n  listen: \":18300\"\n  tunnel_bind: \"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(yamlPath)
	if err != nil {
		t.Fatalf("Load yaml failed: %v", err)
	}
	if cfg.Server.TunnelBind != "0.0.0.0" {
		t.Fatalf("expected auto tunnel_bind 0.0.0.0 for ':18300', got %q", cfg.Server.TunnelBind)
	}

	// 3. Explicit tunnel_bind in YAML is respected even when listen is non-loopback or overridden.
	if err := os.WriteFile(yamlPath, []byte("server:\n  listen: \":18300\"\n  tunnel_bind: \"127.0.0.1\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(yamlPath)
	if err != nil {
		t.Fatalf("Load explicit yaml failed: %v", err)
	}
	if cfg.Server.TunnelBind != "127.0.0.1" {
		t.Fatalf("expected explicit tunnel_bind 127.0.0.1, got %q", cfg.Server.TunnelBind)
	}
	cfg.Server.SetListen("0.0.0.0:18300")
	if cfg.Server.TunnelBind != "127.0.0.1" {
		t.Fatalf("expected explicit tunnel_bind to remain 127.0.0.1 after SetListen, got %q", cfg.Server.TunnelBind)
	}

	// 4. Env overrides work both automatically and explicitly.
	t.Setenv("AGYHUB_SERVER_LISTEN", "192.168.31.17:18300")
	t.Setenv("AGYHUB_TUNNEL_BIND", "")
	cfg, err = Load(filepath.Join(t.TempDir(), "nonexistent.yaml"))
	if err != nil {
		t.Fatalf("Load env failed: %v", err)
	}
	if cfg.Server.TunnelBind != "192.168.31.17" {
		t.Fatalf("expected env auto tunnel_bind 192.168.31.17, got %q", cfg.Server.TunnelBind)
	}

	t.Setenv("AGYHUB_TUNNEL_BIND", "127.0.0.1")
	cfg, err = Load(filepath.Join(t.TempDir(), "nonexistent.yaml"))
	if err != nil {
		t.Fatalf("Load explicit env failed: %v", err)
	}
	if cfg.Server.TunnelBind != "127.0.0.1" {
		t.Fatalf("expected explicit env tunnel_bind 127.0.0.1, got %q", cfg.Server.TunnelBind)
	}

	// 5. CLI SetTunnelBind overrides auto-resolved bind.
	cfg, _ = Load(filepath.Join(t.TempDir(), "nonexistent.yaml"))
	cfg.Server.SetListen(":18300")
	cfg.Server.SetTunnelBind("127.0.0.1")
	if cfg.Server.TunnelBind != "127.0.0.1" {
		t.Fatalf("expected SetTunnelBind to force 127.0.0.1, got %q", cfg.Server.TunnelBind)
	}
}
