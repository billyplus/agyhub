package agent

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"agyhub/internal/config"
	"agyhub/internal/protocol"
)

func TestClientPersistsConfigPatchAcrossRestart(t *testing.T) {
	dataDir := t.TempDir()
	workDir := t.TempDir()

	baseCfg := config.AgentConfig{
		Name:        "Initial-Node",
		HubPort:     18318,
		ProxyBind:   "127.0.0.1",
		ProxyPort:   0,
		AccessMode:  "tunnel",
		AutoStart:   false,
		AutoRestart: true,
		DataDir:     dataDir,
	}

	c1, err := NewClient(baseCfg)
	if err != nil {
		t.Fatalf("NewClient 1 failed: %v", err)
	}

	newName := "Patched-Workstation"
	newHubPort := 18444
	newProxyHost := "100.64.1.20"
	newMode := protocol.AccessDirectLAN
	newAutoStart := true
	newAutoRestart := false

	err = c1.applyConfigPatch(context.Background(), protocol.NodeConfigPatch{
		Name:        &newName,
		WorkDir:     &workDir,
		HubPort:     &newHubPort,
		ProxyHost:   &newProxyHost,
		AccessMode:  &newMode,
		AutoStart:   &newAutoStart,
		AutoRestart: &newAutoRestart,
	})
	if err != nil {
		t.Fatalf("applyConfigPatch failed: %v", err)
	}

	if runtime.GOOS != "windows" {
		fi, err := os.Stat(filepath.Join(dataDir, "agent_overrides.json"))
		if err != nil {
			t.Fatalf("stat agent_overrides.json failed: %v", err)
		}
		if perm := fi.Mode().Perm(); perm != 0o600 {
			t.Fatalf("expected 0600 permissions on agent_overrides.json, got %04o", perm)
		}
	}

	// Simulate Agent restart with original static config pointing to the same DataDir.
	c2, err := NewClient(baseCfg)
	if err != nil {
		t.Fatalf("NewClient 2 failed: %v", err)
	}
	if c2.NodeID() != c1.NodeID() {
		t.Fatalf("expected stable NodeID across restart: %s vs %s", c1.NodeID(), c2.NodeID())
	}

	info := c2.buildNodeInfo(c2.supervisor.Snapshot())
	if info.Name != newName ||
		info.WorkDir != workDir ||
		info.HubPort != newHubPort ||
		info.ProxyHost != newProxyHost ||
		info.AccessMode != newMode ||
		info.AutoStart != newAutoStart ||
		info.AutoRestart != newAutoRestart {
		t.Fatalf("expected persisted overrides restored after restart, got %+v", info)
	}
}
