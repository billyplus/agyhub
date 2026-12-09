package extensions

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
	"strings"

	"agyhub/internal/protocol"
)

//go:embed all:assets
var embeddedAssets embed.FS

// NodeMeta describes the node hosting the proxied agy --hub instance.
type NodeMeta struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Hostname   string `json:"hostname"`
	OS         string `json:"os"`
	Arch       string `json:"arch"`
	AccessMode string `json:"accessMode"`
}

// BootstrapPayload is embedded as application/json in the proxied HTML document
// and also served live from /_agyhub/ext/config.json.
type BootstrapPayload struct {
	Config protocol.ExtensionsConfig `json:"config"`
	Node   NodeMeta                  `json:"node"`
}

// AssetsFS returns the sub-filesystem rooted at internal/extensions/assets.
func AssetsFS() fs.FS {
	sub, err := fs.Sub(embeddedAssets, "assets")
	if err != nil {
		return embeddedAssets
	}
	return sub
}

// PluginEnabledForNode reports whether a built-in plugin should run on nodeID.
func PluginEnabledForNode(cfg protocol.ExtensionsConfig, pluginID, nodeID string) bool {
	if !cfg.Enabled {
		return false
	}
	p, ok := cfg.Plugins[pluginID]
	if !ok || !p.Enabled {
		return false
	}
	if p.Scope == "nodes" && len(p.NodeIDs) > 0 && nodeID != "" {
		for _, id := range p.NodeIDs {
			if id == nodeID {
				return true
			}
		}
		return false
	}
	return true
}

// BuildHeadInjection constructs the HTML tags injected right before </head>.
// Returns empty string when extensions are globally disabled or no built-in plugins are active.
func BuildHeadInjection(cfg protocol.ExtensionsConfig, node NodeMeta) string {
	normalized := protocol.NormalizeExtensionsConfig(cfg)
	if !normalized.Enabled {
		return ""
	}

	themeActive := PluginEnabledForNode(normalized, protocol.PluginTheme, node.ID)
	hudActive := PluginEnabledForNode(normalized, protocol.PluginTokenHUD, node.ID)
	badgeActive := PluginEnabledForNode(normalized, protocol.PluginNodeBadge, node.ID)
	if !themeActive && !hudActive && !badgeActive {
		return ""
	}

	payloadJSON, err := json.Marshal(BootstrapPayload{
		Config: normalized,
		Node:   node,
	})
	if err != nil {
		return ""
	}
	ver := url.QueryEscape(normalized.Version)

	var b strings.Builder
	b.WriteString("\n<!-- AgyHub Extensions Start -->\n")
	// Go's json.Marshal escapes <, >, & as \u003c, \u003e, \u0026 so </script> breakout is impossible.
	b.WriteString(`<script id="agyhub-ext-bootstrap" type="application/json">`)
	b.Write(payloadJSON)
	b.WriteString("</script>\n")

	if themeActive {
		b.WriteString(fmt.Sprintf(`<link rel="stylesheet" href="/_agyhub/ext/plugins/theme/theme.css?v=%s" data-agyhub-ext="theme-css" />`, ver))
		b.WriteByte('\n')
	}

	// Load runtime synchronously before /main.js so document-start hooks and theme attributes apply without FOUC.
	b.WriteString(fmt.Sprintf(`<script src="/_agyhub/ext/runtime.js?v=%s" data-agyhub-ext="runtime"></script>`, ver))
	b.WriteByte('\n')

	if themeActive {
		b.WriteString(fmt.Sprintf(`<script defer src="/_agyhub/ext/plugins/theme/index.js?v=%s" data-agyhub-ext="theme"></script>`, ver))
		b.WriteByte('\n')
	}
	if hudActive {
		b.WriteString(fmt.Sprintf(`<script defer src="/_agyhub/ext/plugins/token-hud/index.js?v=%s" data-agyhub-ext="token-hud"></script>`, ver))
		b.WriteByte('\n')
	}
	if badgeActive {
		b.WriteString(fmt.Sprintf(`<script defer src="/_agyhub/ext/plugins/node-badge/index.js?v=%s" data-agyhub-ext="node-badge"></script>`, ver))
		b.WriteByte('\n')
	}

	b.WriteString("<!-- AgyHub Extensions End -->\n")
	return b.String()
}

// InjectHTML injects the AgyHub extensions bootstrap and assets into an HTML document.
// It is idempotent (will not inject twice) and preserves the original document when disabled.
func InjectHTML(html []byte, cfg protocol.ExtensionsConfig, node NodeMeta) []byte {
	if len(html) == 0 || bytes.Contains(html, []byte(`id="agyhub-ext-bootstrap"`)) {
		return html
	}
	snippet := BuildHeadInjection(cfg, node)
	if snippet == "" {
		return html
	}

	lower := bytes.ToLower(html)
	idx := bytes.Index(lower, []byte("</head>"))
	if idx < 0 {
		idx = bytes.Index(lower, []byte("</body>"))
	}
	if idx < 0 {
		out := make([]byte, 0, len(html)+len(snippet))
		out = append(out, html...)
		out = append(out, snippet...)
		return out
	}

	out := make([]byte, 0, len(html)+len(snippet))
	out = append(out, html[:idx]...)
	out = append(out, snippet...)
	out = append(out, html[idx:]...)
	return out
}
