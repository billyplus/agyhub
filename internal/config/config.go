package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Version is set at build time via -ldflags or defaults to dev.
var Version = "0.1.0-dev"

// Config holds the full AgyHub configuration loaded from YAML, env vars, and flags.
type Config struct {
	Server ServerConfig `yaml:"server"`
	Agent  AgentConfig  `yaml:"agent"`
}

// ServerConfig configures the AgyHub control server and embedded Web UI.
type ServerConfig struct {
	Listen              string `yaml:"listen"`
	AgentToken          string `yaml:"agent_token"`
	Password            string `yaml:"password"`
	AllowInsecureNoAuth bool   `yaml:"allow_insecure_no_auth"`
	DataDir             string `yaml:"data_dir"`
	WithAgent           bool   `yaml:"with_agent"`
	TunnelEnabled       bool   `yaml:"tunnel_enabled"`
	TunnelBind          string `yaml:"tunnel_bind"`
	tunnelBindExplicit  bool
	TunnelHost          string `yaml:"tunnel_host"`
	TunnelScheme        string `yaml:"tunnel_scheme"`
	TunnelPortStart     int    `yaml:"tunnel_port_start"`
	TunnelPortEnd       int    `yaml:"tunnel_port_end"`
}

// AgentConfig configures a AgyHub node agent supervising local agy --hub.
type AgentConfig struct {
	ServerURL     string `yaml:"server_url"`
	Token         string `yaml:"token"`
	NodeID        string `yaml:"node_id"`
	Name          string `yaml:"name"`
	AgyPath       string `yaml:"agy_path"`
	WorkDir       string `yaml:"work_dir"`
	HubPort       int    `yaml:"hub_port"`
	ProxyBind     string `yaml:"proxy_bind"`
	ProxyPort     int    `yaml:"proxy_port"`
	ProxyHost     string `yaml:"proxy_host"`
	ProxyScheme   string `yaml:"proxy_scheme"`
	AccessMode    string `yaml:"access_mode"`
	TunnelEnabled bool   `yaml:"tunnel_enabled"`
	AutoStart     bool   `yaml:"auto_start"`
	AutoRestart   bool   `yaml:"auto_restart"`
	DataDir       string `yaml:"data_dir"`
}

// Default returns secure-by-default settings for Server and Agent.
func Default() Config {
	hostname, _ := os.Hostname()
	return Config{
		Server: ServerConfig{
			Listen:          "127.0.0.1:18300",
			DataDir:         "data",
			TunnelEnabled:   true,
			TunnelBind:      "127.0.0.1",
			TunnelPortStart: 19001,
			TunnelPortEnd:   19999,
		},
		Agent: AgentConfig{
			ServerURL:     "ws://127.0.0.1:18300/ws/agent",
			Name:          hostname,
			HubPort:       18318,
			ProxyBind:     "127.0.0.1",
			ProxyPort:     18319,
			AccessMode:    "tunnel",
			TunnelEnabled: true,
			AutoStart:     false,
			AutoRestart:   true,
			DataDir:       "data",
		},
	}
}

// Load reads an optional YAML configuration file and applies AGYHUB_* environment overrides.
func Load(path string) (Config, error) {
	cfg := Default()
	// Clear default TunnelBind before unmarshaling/env so we can distinguish an
	// explicit user setting from automatic resolution based on Server.Listen.
	cfg.Server.TunnelBind = ""

	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return cfg, err
			}
		} else {
			if err := yaml.Unmarshal(b, &cfg); err != nil {
				return cfg, err
			}
		}
	}

	applyEnv(&cfg)
	cfg.Server.TunnelBind = strings.TrimSpace(cfg.Server.TunnelBind)
	cfg.Server.tunnelBindExplicit = cfg.Server.TunnelBind != ""
	normalize(&cfg)
	return cfg, nil
}

func applyEnv(cfg *Config) {
	if v := os.Getenv("AGYHUB_SERVER_LISTEN"); v != "" {
		cfg.Server.Listen = v
	}
	if v := os.Getenv("AGYHUB_AGENT_TOKEN"); v != "" {
		cfg.Server.AgentToken = v
		cfg.Agent.Token = v
	}
	if v := os.Getenv("AGYHUB_SERVER_PASSWORD"); v != "" {
		cfg.Server.Password = v
	}
	if v := os.Getenv("AGYHUB_ALLOW_INSECURE_NO_AUTH"); v != "" {
		cfg.Server.AllowInsecureNoAuth = parseBool(v)
	}
	if v := os.Getenv("AGYHUB_DATA_DIR"); v != "" {
		cfg.Server.DataDir = v
		cfg.Agent.DataDir = v
	}
	if v := os.Getenv("AGYHUB_SERVER_URL"); v != "" {
		cfg.Agent.ServerURL = v
	}
	if v := os.Getenv("AGYHUB_TOKEN"); v != "" {
		cfg.Agent.Token = v
	}
	if v := os.Getenv("AGYHUB_NODE_ID"); v != "" {
		cfg.Agent.NodeID = v
	}
	if v := os.Getenv("AGYHUB_NODE_NAME"); v != "" {
		cfg.Agent.Name = v
	}
	if v := os.Getenv("AGYHUB_AGY_PATH"); v != "" {
		cfg.Agent.AgyPath = v
	}
	if v := os.Getenv("AGYHUB_WORK_DIR"); v != "" {
		cfg.Agent.WorkDir = v
	}
	if v := os.Getenv("AGYHUB_HUB_PORT"); v != "" {
		if p, err := strconv.Atoi(v); err == nil && p > 0 {
			cfg.Agent.HubPort = p
		}
	}
	if v := os.Getenv("AGYHUB_PROXY_BIND"); v != "" {
		cfg.Agent.ProxyBind = v
	}
	if v := os.Getenv("AGYHUB_PROXY_PORT"); v != "" {
		if p, err := strconv.Atoi(v); err == nil && p >= 0 {
			cfg.Agent.ProxyPort = p
		}
	}
	if v := os.Getenv("AGYHUB_PROXY_HOST"); v != "" {
		cfg.Agent.ProxyHost = v
	}
	if v := os.Getenv("AGYHUB_PROXY_SCHEME"); v != "" {
		cfg.Agent.ProxyScheme = v
	}
	if v := os.Getenv("AGYHUB_AUTO_START"); v != "" {
		cfg.Agent.AutoStart = parseBool(v)
	}
	if v := os.Getenv("AGYHUB_AUTO_RESTART"); v != "" {
		cfg.Agent.AutoRestart = parseBool(v)
	}
	if v := os.Getenv("AGYHUB_TUNNEL_ENABLED"); v != "" {
		enabled := parseBool(v)
		cfg.Server.TunnelEnabled = enabled
		cfg.Agent.TunnelEnabled = enabled
	}
	if v := os.Getenv("AGYHUB_TUNNEL_BIND"); v != "" {
		cfg.Server.TunnelBind = v
	}
	if v := os.Getenv("AGYHUB_TUNNEL_HOST"); v != "" {
		cfg.Server.TunnelHost = v
	}
	if v := os.Getenv("AGYHUB_TUNNEL_SCHEME"); v != "" {
		cfg.Server.TunnelScheme = v
	}
	if v := os.Getenv("AGYHUB_TUNNEL_PORT_START"); v != "" {
		if p, err := strconv.Atoi(v); err == nil && p > 0 {
			cfg.Server.TunnelPortStart = p
		}
	}
	if v := os.Getenv("AGYHUB_TUNNEL_PORT_END"); v != "" {
		if p, err := strconv.Atoi(v); err == nil && p > 0 {
			cfg.Server.TunnelPortEnd = p
		}
	}
	if v := os.Getenv("AGYHUB_ACCESS_MODE"); v != "" {
		cfg.Agent.AccessMode = v
	}
}

func normalize(cfg *Config) {
	if cfg.Server.Listen == "" {
		cfg.Server.Listen = "127.0.0.1:18300"
	}
	if cfg.Server.DataDir == "" {
		cfg.Server.DataDir = "data"
	}
	if !cfg.Server.tunnelBindExplicit {
		cfg.Server.TunnelBind = ResolveTunnelBind(cfg.Server.Listen)
	}
	cfg.Server.TunnelScheme = strings.ToLower(strings.TrimSpace(cfg.Server.TunnelScheme))
	if cfg.Server.TunnelPortStart <= 0 {
		cfg.Server.TunnelPortStart = 19001
	}
	if cfg.Server.TunnelPortEnd < cfg.Server.TunnelPortStart {
		cfg.Server.TunnelPortEnd = cfg.Server.TunnelPortStart + 998
	}
	if cfg.Agent.DataDir == "" {
		cfg.Agent.DataDir = cfg.Server.DataDir
	}
	if cfg.Agent.HubPort <= 0 {
		cfg.Agent.HubPort = 18318
	}
	if cfg.Agent.ProxyBind == "" {
		cfg.Agent.ProxyBind = "127.0.0.1"
	}
	cfg.Agent.ProxyScheme = strings.ToLower(strings.TrimSpace(cfg.Agent.ProxyScheme))
	if cfg.Agent.ProxyPort < 0 {
		cfg.Agent.ProxyPort = 18319
	}
	if cfg.Agent.AccessMode == "" {
		if cfg.Agent.TunnelEnabled {
			cfg.Agent.AccessMode = "tunnel"
		} else {
			cfg.Agent.AccessMode = "lan_proxy"
		}
	}
	if cfg.Agent.Name == "" {
		if h, err := os.Hostname(); err == nil && h != "" {
			cfg.Agent.Name = h
		} else {
			cfg.Agent.Name = "agyhub-node"
		}
	}
}

// SetListen updates ServerConfig.Listen and re-derives TunnelBind from the
// new listen address unless TunnelBind was explicitly configured.
func (s *ServerConfig) SetListen(listen string) {
	if trimmed := strings.TrimSpace(listen); trimmed != "" {
		s.Listen = trimmed
	}
	if !s.tunnelBindExplicit {
		s.TunnelBind = ResolveTunnelBind(s.Listen)
	}
}

// SetTunnelBind explicitly sets ServerConfig.TunnelBind and prevents it from
// being overridden by subsequent Listen changes.
func (s *ServerConfig) SetTunnelBind(bind string) {
	if trimmed := strings.TrimSpace(bind); trimmed != "" {
		s.TunnelBind = trimmed
		s.tunnelBindExplicit = true
	}
}

// ResolveTunnelBind derives the default tunnel gateway bind address from the
// server's HTTP listen address: loopback listens bind "127.0.0.1", wildcard
// listens bind "0.0.0.0" (or "::" for IPv6 wildcard), and specific non-loopback
// IPs bind to that same IP.
func ResolveTunnelBind(listen string) string {
	trimmed := strings.TrimSpace(listen)
	if trimmed == "" {
		return "127.0.0.1"
	}
	host, _, err := net.SplitHostPort(trimmed)
	if err != nil {
		host = strings.Trim(trimmed, "[]")
	}
	if host == "" || host == "0.0.0.0" {
		return "0.0.0.0"
	}
	if host == "::" {
		return "::"
	}
	if strings.EqualFold(host, "localhost") {
		return "127.0.0.1"
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() {
			return "127.0.0.1"
		}
		return ip.String()
	}
	return "0.0.0.0"
}

// IsNonLoopbackListen reports whether addr binds to a non-loopback interface.
func IsNonLoopbackListen(addr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return true
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		return true
	}
	if strings.EqualFold(host, "localhost") {
		return false
	}
	ip := net.ParseIP(host)
	return ip == nil || !ip.IsLoopback()
}

// IsPlaceholderSecret reports whether s is a well-known insecure example/placeholder
// string that must never be used in real deployments.
func IsPlaceholderSecret(s string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(s))
	switch trimmed {
	case "change-me-secret-token",
		"change-me-strong-ui-password",
		"changeme",
		"change-me",
		"your-token",
		"your-password",
		"replace-me":
		return true
	default:
		return false
	}
}

func parseBool(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// ResolveDataDir returns trimmed dataDir if non-empty, or the user's config dir
// (<UserConfigDir>/agyhub), falling back to "data".
func ResolveDataDir(dataDir string) string {
	if trimmed := strings.TrimSpace(dataDir); trimmed != "" {
		return trimmed
	}
	home, err := os.UserConfigDir()
	if err != nil {
		return "data"
	}
	return filepath.Join(home, "agyhub")
}

// EnsureNodeID returns cfg.NodeID if set, or loads/creates a persistent random ID
// stored under dataDir/node_id so agent restarts retain the same node identity.
func EnsureNodeID(configuredID, dataDir string) (string, error) {
	if strings.TrimSpace(configuredID) != "" {
		return strings.TrimSpace(configuredID), nil
	}
	dataDir = ResolveDataDir(dataDir)
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", err
	}
	idPath := filepath.Join(dataDir, "node_id")
	if b, err := os.ReadFile(idPath); err == nil {
		id := strings.TrimSpace(string(b))
		if id != "" {
			return id, nil
		}
	}
	id, err := RandomHex(8)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(idPath, []byte(id+"\n"), 0o600); err != nil {
		return "", err
	}
	return id, nil
}

// RandomHex generates n random bytes encoded as lowercase hex.
func RandomHex(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
