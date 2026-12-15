package extensions

import (
	"io/fs"
	"strings"
	"testing"

	"agyhub/internal/protocol"
)

func TestInjectHTML(t *testing.T) {
	raw := []byte(`<!doctype html><html><head><title>Antigravity</title></head><body><div id="root"></div></body></html>`)
	meta := NodeMeta{
		ID:       "node-1",
		Name:     `NAS </script><script>alert(1)</script>`,
		Hostname: "nas-box",
		OS:       "linux",
		Arch:     "amd64",
	}

	cfg := protocol.DefaultExtensionsConfig()
	injected := InjectHTML(raw, cfg, meta)
	s := string(injected)

	if !strings.Contains(s, `id="agyhub-ext-bootstrap"`) {
		t.Fatalf("expected bootstrap script tag in injected HTML: %s", s)
	}
	if !strings.Contains(s, `/_agyhub/ext/runtime.js?v=`) {
		t.Fatalf("expected runtime.js script tag in injected HTML: %s", s)
	}
	if strings.Contains(s, `</script><script>alert(1)`) {
		t.Fatalf("expected </script> breakout sequence to be JSON-escaped, got: %s", s)
	}
	// Verify injection occurs before </head>.
	headClose := strings.Index(s, "</head>")
	bootIdx := strings.Index(s, `id="agyhub-ext-bootstrap"`)
	if headClose < 0 || bootIdx < 0 || bootIdx > headClose {
		t.Fatalf("expected injection before </head>, headClose=%d bootIdx=%d", headClose, bootIdx)
	}

	// Idempotent: injecting twice produces identical output.
	again := InjectHTML(injected, cfg, meta)
	if string(again) != s {
		t.Fatal("InjectHTML must be idempotent")
	}

	// Master switch disabled skips injection.
	disabled := cfg.Clone()
	disabled.Enabled = false
	if out := InjectHTML(raw, disabled, meta); string(out) != string(raw) {
		t.Fatalf("expected untouched HTML when extensions disabled, got: %s", string(out))
	}

	// Disabling individual plugins omits their script tags.
	partial := cfg.Clone()
	p := partial.Plugins[protocol.PluginTheme]
	p.Enabled = false
	partial.Plugins[protocol.PluginTheme] = p
	outPartial := string(InjectHTML(raw, partial, meta))
	if strings.Contains(outPartial, `/_agyhub/ext/plugins/theme/`) {
		t.Fatalf("expected disabled theme plugin assets to be omitted, got: %s", outPartial)
	}
	if !strings.Contains(outPartial, `/_agyhub/ext/plugins/token-hud/index.js`) {
		t.Fatalf("expected enabled token-hud plugin asset to remain, got: %s", outPartial)
	}
}

func TestEmbeddedAssetsExist(t *testing.T) {
	fsys := AssetsFS()
	required := []string{
		"runtime.js",
		"plugins/theme/theme.css",
		"plugins/theme/index.js",
		"plugins/token-hud/index.js",
		"plugins/node-badge/index.js",
	}
	for _, p := range required {
		f, err := fsys.Open(p)
		if err != nil {
			t.Fatalf("missing embedded asset %s: %v", p, err)
		}
		info, err := f.Stat()
		_ = f.Close()
		if err != nil || info.Size() == 0 {
			t.Fatalf("embedded asset %s must be non-empty", p)
		}
	}

	for _, p := range []string{"runtime.js", "plugins/theme/index.js", "plugins/theme/theme.css"} {
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			t.Fatalf("failed to read %s: %v", p, err)
		}
		if !strings.Contains(string(data), "liquid-glass") {
			t.Fatalf("expected %s to include liquid-glass preset", p)
		}
	}
}

func TestTokenHUDAssetCapabilities(t *testing.T) {
	fsys := AssetsFS()
	data, err := fs.ReadFile(fsys, "plugins/token-hud/index.js")
	if err != nil {
		t.Fatalf("failed to read plugins/token-hud/index.js: %v", err)
	}
	src := string(data)
	requiredTokens := []string{
		"conversation-view",
		"data-cascade-id",
		"estimatedTokensUsed",
		"maxContextTokens",
		"tokenGroups",
		"onDidChange",
		"detachProviderSubscription",
		"__reactContainer$",
		"cascadeContext",
		"costSummary",
		"stepsInSlice",
		"__AGYHUB_TOKEN_HUD_DEBUG__",
	}
	for _, tok := range requiredTokens {
		if !strings.Contains(src, tok) {
			t.Fatalf("expected token-hud asset to contain %q", tok)
		}
	}
}
