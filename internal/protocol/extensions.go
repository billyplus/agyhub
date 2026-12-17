package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
)

// ExtensionSource distinguishes official built-in extensions from future custom user extensions.
type ExtensionSource string

const (
	ExtensionSourceBuiltin ExtensionSource = "builtin"
	ExtensionSourceCustom  ExtensionSource = "custom"
)

// Built-in official plugin IDs shipped with AgyHub v1.
const (
	PluginTheme     = "theme"
	PluginTokenHUD  = "token-hud"
	PluginNodeBadge = "node-badge"
)

// PluginConfig holds the enablement, scope, and plugin-specific options for one extension.
type PluginConfig struct {
	Enabled bool            `json:"enabled"`
	Source  ExtensionSource `json:"source,omitempty"`
	Scope   string          `json:"scope,omitempty"`   // "global" (default) or "nodes" (reserved for Phase 2)
	NodeIDs []string        `json:"nodeIds,omitempty"` // optional node filter when Scope == "nodes"
	Options map[string]any  `json:"options,omitempty"`
}

// ExtensionsConfig is the Server-managed configuration synchronized to all Agents.
type ExtensionsConfig struct {
	Enabled bool                    `json:"enabled"`
	Version string                  `json:"version,omitempty"`
	Plugins map[string]PluginConfig `json:"plugins"`
}

// DefaultExtensionsConfig returns the initial configuration for AgyHub's built-in official plugins.
func DefaultExtensionsConfig() ExtensionsConfig {
	return NormalizeExtensionsConfig(ExtensionsConfig{
		Enabled: true,
		Plugins: map[string]PluginConfig{
			PluginTheme: {
				Enabled: true,
				Source:  ExtensionSourceBuiltin,
				Scope:   "global",
				Options: map[string]any{
					"preset":    "default",
					"fontScale": 100,
				},
			},
			PluginTokenHUD: {
				Enabled: true,
				Source:  ExtensionSourceBuiltin,
				Scope:   "global",
				Options: map[string]any{
					"position":      "docked-top",
					"warnThreshold": 80,
					"compact":       false,
				},
			},
			PluginNodeBadge: {
				Enabled: true,
				Source:  ExtensionSourceBuiltin,
				Scope:   "global",
				Options: map[string]any{
					"position":    "docked-top",
					"updateTitle": true,
					"accentBar":   true,
				},
			},
		},
	})
}

var allowedThemePresets = map[string]bool{
	"default":          true,
	"liquid-glass":     true,
	"midnight":         true,
	"catppuccin-mocha": true,
	"nord":             true,
	"tokyo-night":      true,
	"soft-light":       true,
}

var allowedHUDPositions = map[string]bool{
	"docked-top":   true,
	"top-right":    true,
	"top-center":   true,
	"bottom-right": true,
}

var allowedBadgePositions = map[string]bool{
	"docked-top":  true,
	"top-left":    true,
	"top-right":   true,
	"bottom-left": true,
}

// NormalizeExtensionsConfig validates and fills defaults for all v1 built-in plugins,
// strips unknown custom plugins (Phase 1 is official built-ins only), and computes
// a deterministic content Version hash.
func NormalizeExtensionsConfig(in ExtensionsConfig) ExtensionsConfig {
	out := ExtensionsConfig{
		Enabled: in.Enabled,
		Plugins: make(map[string]PluginConfig, 3),
	}

	// 1. theme
	themeIn, hasTheme := in.Plugins[PluginTheme]
	themePreset := "default"
	fontScale := 100
	themeEnabled := true
	if hasTheme {
		themeEnabled = themeIn.Enabled
		if p := strings.TrimSpace(stringOpt(themeIn.Options, "preset")); allowedThemePresets[p] {
			themePreset = p
		}
		if fs, ok := intOpt(themeIn.Options, "fontScale"); ok {
			if fs < 85 {
				fs = 85
			} else if fs > 125 {
				fs = 125
			}
			fontScale = fs
		}
	}
	out.Plugins[PluginTheme] = PluginConfig{
		Enabled: themeEnabled,
		Source:  ExtensionSourceBuiltin,
		Scope:   normalizeScope(themeIn.Scope),
		NodeIDs: cloneStrings(themeIn.NodeIDs),
		Options: map[string]any{
			"preset":    themePreset,
			"fontScale": fontScale,
		},
	}

	// 2. token-hud
	hudIn, hasHUD := in.Plugins[PluginTokenHUD]
	hudPos := "docked-top"
	warnThreshold := 80
	hudCompact := false
	hudEnabled := true
	if hasHUD {
		hudEnabled = hudIn.Enabled
		if pos := strings.TrimSpace(stringOpt(hudIn.Options, "position")); allowedHUDPositions[pos] {
			hudPos = pos
		}
		if wt, ok := intOpt(hudIn.Options, "warnThreshold"); ok {
			if wt < 50 {
				wt = 50
			} else if wt > 95 {
				wt = 95
			}
			warnThreshold = wt
		}
		if c, ok := boolOpt(hudIn.Options, "compact"); ok {
			hudCompact = c
		}
	}
	out.Plugins[PluginTokenHUD] = PluginConfig{
		Enabled: hudEnabled,
		Source:  ExtensionSourceBuiltin,
		Scope:   normalizeScope(hudIn.Scope),
		NodeIDs: cloneStrings(hudIn.NodeIDs),
		Options: map[string]any{
			"position":      hudPos,
			"warnThreshold": warnThreshold,
			"compact":       hudCompact,
		},
	}

	// 3. node-badge
	badgeIn, hasBadge := in.Plugins[PluginNodeBadge]
	badgePos := "docked-top"
	updateTitle := true
	accentBar := true
	badgeEnabled := true
	if hasBadge {
		badgeEnabled = badgeIn.Enabled
		if pos := strings.TrimSpace(stringOpt(badgeIn.Options, "position")); allowedBadgePositions[pos] {
			badgePos = pos
		}
		if ut, ok := boolOpt(badgeIn.Options, "updateTitle"); ok {
			updateTitle = ut
		}
		if ab, ok := boolOpt(badgeIn.Options, "accentBar"); ok {
			accentBar = ab
		}
	}
	out.Plugins[PluginNodeBadge] = PluginConfig{
		Enabled: badgeEnabled,
		Source:  ExtensionSourceBuiltin,
		Scope:   normalizeScope(badgeIn.Scope),
		NodeIDs: cloneStrings(badgeIn.NodeIDs),
		Options: map[string]any{
			"position":    badgePos,
			"updateTitle": updateTitle,
			"accentBar":   accentBar,
		},
	}

	out.Version = computeExtensionsVersion(out)
	return out
}

// Clone returns a deep copy of ExtensionsConfig safe for concurrent mutation.
func (c ExtensionsConfig) Clone() ExtensionsConfig {
	out := ExtensionsConfig{
		Enabled: c.Enabled,
		Version: c.Version,
		Plugins: make(map[string]PluginConfig, len(c.Plugins)),
	}
	for k, v := range c.Plugins {
		var opts map[string]any
		if v.Options != nil {
			opts = make(map[string]any, len(v.Options))
			for ok, ov := range v.Options {
				opts[ok] = ov
			}
		}
		out.Plugins[k] = PluginConfig{
			Enabled: v.Enabled,
			Source:  v.Source,
			Scope:   v.Scope,
			NodeIDs: cloneStrings(v.NodeIDs),
			Options: opts,
		}
	}
	return out
}

func computeExtensionsVersion(cfg ExtensionsConfig) string {
	copyCfg := cfg
	copyCfg.Version = ""
	b, err := json.Marshal(copyCfg)
	if err != nil {
		return "v1"
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:6])
}

func normalizeScope(scope string) string {
	if strings.EqualFold(strings.TrimSpace(scope), "nodes") {
		return "nodes"
	}
	return "global"
}

func cloneStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func stringOpt(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

func boolOpt(m map[string]any, key string) (bool, bool) {
	if m == nil {
		return false, false
	}
	v, ok := m[key].(bool)
	return v, ok
}

func intOpt(m map[string]any, key string) (int, bool) {
	if m == nil {
		return 0, false
	}
	switch v := m[key].(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	default:
		return 0, false
	}
}
