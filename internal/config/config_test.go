package config

import (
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
