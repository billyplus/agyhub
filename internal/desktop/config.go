package desktop

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"agyhub/internal/config"
)

// Mode selects whether AgyHub Desktop embeds a local control server or
// connects to a remote agyhub server.
type Mode string

const (
	ModeLocal  Mode = "local"
	ModeRemote Mode = "remote"
)

// Config holds persistent AgyHub Desktop preferences.
type Config struct {
	Mode             Mode   `json:"mode"`
	RemoteURL        string `json:"remoteUrl"`
	RemoteWithAgent  bool   `json:"remoteWithAgent"`
	RemoteAgentToken string `json:"remoteAgentToken"`
	LocalListen      string `json:"localListen"`
	LocalWithAgent   bool   `json:"localWithAgent"`
	LocalDataDir     string `json:"localDataDir"`
	LocalAgentToken  string `json:"localAgentToken"`
	LocalPassword    string `json:"localPassword"`
	OpenHubInApp     bool   `json:"openHubInApp"`
	MinimizeToTray   bool   `json:"minimizeToTray"`
}

// DefaultConfig returns sensible initial Desktop settings using UserConfigDir.
func DefaultConfig(baseDir string) (Config, error) {
	if baseDir == "" {
		cfgDir, err := os.UserConfigDir()
		if err != nil {
			baseDir = "data"
		} else {
			baseDir = filepath.Join(cfgDir, "agyhub")
		}
	}
	tok, err := config.RandomHex(16)
	if err != nil {
		return Config{}, err
	}
	return Config{
		Mode:             ModeLocal,
		RemoteURL:        "",
		RemoteWithAgent:  true,
		RemoteAgentToken: "",
		LocalListen:      "127.0.0.1:18300",
		LocalWithAgent:   true,
		LocalDataDir:     filepath.Join(baseDir, "data"),
		LocalAgentToken:  tok,
		LocalPassword:    "",
		OpenHubInApp:     true,
		MinimizeToTray:   true,
	}, nil
}

// LoadOrCreateConfig loads <baseDir>/desktop.json or writes defaults on first run.
func LoadOrCreateConfig(baseDir string) (Config, string, error) {
	if baseDir == "" {
		cfgDir, err := os.UserConfigDir()
		if err != nil {
			baseDir = "data"
		} else {
			baseDir = filepath.Join(cfgDir, "agyhub")
		}
	}
	if err := os.MkdirAll(baseDir, 0o700); err != nil {
		return Config{}, "", err
	}
	cfgPath := filepath.Join(baseDir, "desktop.json")

	def, err := DefaultConfig(baseDir)
	if err != nil {
		return Config{}, "", err
	}

	b, err := os.ReadFile(cfgPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if saveErr := SaveConfig(cfgPath, def); saveErr != nil {
				return Config{}, "", saveErr
			}
			return def, cfgPath, nil
		}
		return Config{}, "", err
	}

	cfg := def
	if err := json.Unmarshal(b, &cfg); err != nil {
		return Config{}, "", err
	}
	normalizeConfig(&cfg, def)
	return cfg, cfgPath, nil
}

// SaveConfig atomically persists Desktop configuration to disk.
func SaveConfig(cfgPath string, cfg Config) error {
	dir := filepath.Dir(cfgPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "desktop.json.*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return os.Rename(tmpPath, cfgPath)
}

func normalizeConfig(cfg *Config, def Config) {
	if cfg.Mode != ModeLocal && cfg.Mode != ModeRemote {
		cfg.Mode = ModeLocal
	}
	if strings.TrimSpace(cfg.LocalListen) == "" {
		cfg.LocalListen = def.LocalListen
	}
	if strings.TrimSpace(cfg.LocalDataDir) == "" {
		cfg.LocalDataDir = def.LocalDataDir
	}
	if strings.TrimSpace(cfg.LocalAgentToken) == "" {
		cfg.LocalAgentToken = def.LocalAgentToken
	}
	cfg.RemoteURL = normalizeRemoteURL(cfg.RemoteURL)
	cfg.RemoteAgentToken = strings.TrimSpace(cfg.RemoteAgentToken)
}

func normalizeRemoteURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if !strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return strings.TrimRight(s, "/")
	}
	u.Path = ""
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/")
}
