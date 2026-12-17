package protocol

import "testing"

func TestNormalizeExtensionsConfig(t *testing.T) {
	def := DefaultExtensionsConfig()
	if !def.Enabled {
		t.Fatal("expected default extensions config to be enabled")
	}
	if def.Version == "" {
		t.Fatal("expected non-empty deterministic version hash")
	}
	if len(def.Plugins) != 3 {
		t.Fatalf("expected 3 built-in plugins, got %d", len(def.Plugins))
	}
	if got := def.Plugins[PluginTokenHUD].Options["position"]; got != "docked-top" {
		t.Fatalf("expected default token-hud position docked-top, got %v", got)
	}
	if got := def.Plugins[PluginNodeBadge].Options["position"]; got != "docked-top" {
		t.Fatalf("expected default node-badge position docked-top, got %v", got)
	}

	custom := NormalizeExtensionsConfig(ExtensionsConfig{
		Enabled: true,
		Plugins: map[string]PluginConfig{
			PluginTheme: {
				Enabled: true,
				Options: map[string]any{
					"preset":    "invalid-theme",
					"fontScale": 200,
				},
			},
			PluginTokenHUD: {
				Enabled: false,
				Options: map[string]any{
					"position":      "top-center",
					"warnThreshold": 10,
					"compact":       true,
				},
			},
			"unknown-custom": {
				Enabled: true,
				Source:  ExtensionSourceCustom,
			},
		},
	})

	if _, exists := custom.Plugins["unknown-custom"]; exists {
		t.Fatal("expected unknown plugins to be stripped in v1 built-in normalization")
	}
	if got := custom.Plugins[PluginTheme].Options["preset"]; got != "default" {
		t.Fatalf("expected invalid preset to fallback to default, got %v", got)
	}
	if got := custom.Plugins[PluginTheme].Options["fontScale"]; got != 125 {
		t.Fatalf("expected fontScale clamped to 125, got %v", got)
	}
	if got := custom.Plugins[PluginTokenHUD].Options["warnThreshold"]; got != 50 {
		t.Fatalf("expected warnThreshold clamped to 50, got %v", got)
	}
	if got := custom.Plugins[PluginTokenHUD].Enabled; got != false {
		t.Fatalf("expected token-hud disabled, got %v", got)
	}
	if custom.Version == def.Version {
		t.Fatalf("expected version hash to change when config changes: %s", custom.Version)
	}

	cloned := custom.Clone()
	cloned.Plugins[PluginTheme].Options["preset"] = "nord"
	if custom.Plugins[PluginTheme].Options["preset"] == "nord" {
		t.Fatal("Clone() must deep copy plugin options map")
	}

	lg := NormalizeExtensionsConfig(ExtensionsConfig{
		Enabled: true,
		Plugins: map[string]PluginConfig{
			PluginTheme: {
				Enabled: true,
				Options: map[string]any{
					"preset": "liquid-glass",
				},
			},
		},
	})
	if got := lg.Plugins[PluginTheme].Options["preset"]; got != "liquid-glass" {
		t.Fatalf("expected liquid-glass preset to be preserved, got %v", got)
	}
}
