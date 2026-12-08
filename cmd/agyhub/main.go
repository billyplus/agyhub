package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"agyhub/internal/agent"
	"agyhub/internal/agent/proxy"
	"agyhub/internal/config"
	"agyhub/internal/server"
	webassets "agyhub/web"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}

	sub := os.Args[1]
	switch sub {
	case "server":
		if err := runServer(os.Args[2:], false); err != nil {
			log.Fatalf("server error: %v", err)
		}
	case "all":
		if err := runServer(os.Args[2:], true); err != nil {
			log.Fatalf("agyhub error: %v", err)
		}
	case "agent":
		if err := runAgent(os.Args[2:]); err != nil {
			log.Fatalf("agent error: %v", err)
		}
	case "version", "--version", "-v":
		fmt.Printf("agyhub %s\n", config.Version)
	case "help", "--help", "-h":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n\n", sub)
		printUsage()
		os.Exit(2)
	}
}

func printUsage() {
	fmt.Printf(`AgyHub (%s) — Antigravity CLI Hub Multi-Host Manager

Usage:
  agyhub <command> [flags]

Commands:
  server    Start the AgyHub Web Server & control plane
  agent     Start the AgyHub node agent (supervises local agy --hub)
  all       Start both AgyHub Server and local Agent in one process
  version   Print version information
  help      Show this help message

Run "agyhub <command> --help" for command-specific flags.
`, config.Version)
}

func runServer(args []string, forceWithAgent bool) error {
	fs := flag.NewFlagSet("server", flag.ExitOnError)
	cfgPath := fs.String("config", "agyhub.yaml", "Path to YAML configuration file (optional)")
	listen := fs.String("listen", "", "HTTP listen address (default 127.0.0.1:18300)")
	agentToken := fs.String("agent-token", "", "Shared token required for agents to connect (auto-generated if omitted)")
	password := fs.String("password", "", "Web UI login password (auto-generated if omitted)")
	allowNoAuth := fs.Bool("allow-insecure-no-auth", false, "Allow disabling Web UI password on loopback listen address only")
	dataDir := fs.String("data-dir", "", "Directory for persistent AgyHub state")
	withAgent := fs.Bool("with-agent", forceWithAgent, "Also run a local agent in the same process")
	tunnelEnabled := fs.Bool("tunnel", true, "Enable yamux reverse tunnel gateway on server")
	tunnelBind := fs.String("tunnel-bind", "", "Bind address for reverse tunnel gateway ports (default 127.0.0.1)")
	tunnelHost := fs.String("tunnel-host", "", "Advertised public host/IP for reverse tunnel URLs")
	tunnelScheme := fs.String("tunnel-scheme", "", "URL scheme for reverse tunnel URLs (http or https; auto-detects HTTPS if omitted)")
	tunnelPortStart := fs.Int("tunnel-port-start", 0, "Starting TCP port for per-node reverse tunnels (default 19001)")
	tunnelPortEnd := fs.Int("tunnel-port-end", 0, "Ending TCP port for per-node reverse tunnels (default 19999)")

	// Embedded agent override flags when --with-agent / `agyhub all` is used.
	nodeName := fs.String("name", "", "Display name for local embedded agent")
	agyPath := fs.String("agy-path", "", "Path to agy executable")
	workDir := fs.String("work-dir", "", "Working directory for local agy --hub")
	hubPort := fs.Int("hub-port", 0, "Local agy --hub port (default 18318)")
	proxyBind := fs.String("proxy-bind", "", "Local proxy bind address (default 127.0.0.1)")
	proxyPort := fs.Int("proxy-port", -1, "Local proxy port (default 18319)")
	proxyHost := fs.String("proxy-host", "", "Advertised IP/host for LAN proxy")
	proxyScheme := fs.String("proxy-scheme", "", "URL scheme for LAN proxy URLs (http or https; default http)")
	accessMode := fs.String("access-mode", "", "Preferred Hub access mode (tunnel or lan_proxy, default tunnel)")
	autoStart := fs.Bool("auto-start", false, "Automatically start agy --hub on boot")
	autoRestart := fs.Bool("auto-restart", true, "Auto-restart agy --hub on unexpected exit")

	_ = fs.Parse(args)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	if *listen != "" {
		cfg.Server.Listen = *listen
	}
	if *agentToken != "" {
		cfg.Server.AgentToken = *agentToken
	}
	if *password != "" {
		cfg.Server.Password = *password
	}
	if *dataDir != "" {
		cfg.Server.DataDir = *dataDir
		cfg.Agent.DataDir = *dataDir
	}
	if forceWithAgent || *withAgent {
		cfg.Server.WithAgent = true
	}
	if *tunnelBind != "" {
		cfg.Server.TunnelBind = *tunnelBind
	}
	if *tunnelHost != "" {
		cfg.Server.TunnelHost = *tunnelHost
	}
	if *tunnelScheme != "" {
		cfg.Server.TunnelScheme = strings.ToLower(strings.TrimSpace(*tunnelScheme))
	}
	if *tunnelPortStart > 0 {
		cfg.Server.TunnelPortStart = *tunnelPortStart
	}
	if *tunnelPortEnd > 0 {
		cfg.Server.TunnelPortEnd = *tunnelPortEnd
	}
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "tunnel":
			cfg.Server.TunnelEnabled = *tunnelEnabled
			cfg.Agent.TunnelEnabled = *tunnelEnabled
		case "allow-insecure-no-auth":
			cfg.Server.AllowInsecureNoAuth = *allowNoAuth
		}
	})

	if config.IsPlaceholderSecret(cfg.Server.AgentToken) {
		return errors.New("refusing to start with placeholder server.agent_token; set a strong random token or leave empty to auto-generate")
	}
	if config.IsPlaceholderSecret(cfg.Server.Password) {
		return errors.New("refusing to start with placeholder server.password; set a strong password or leave empty to auto-generate")
	}

	if cfg.Server.AgentToken == "" {
		tok, err := config.RandomHex(16)
		if err != nil {
			return fmt.Errorf("generate agent token: %w", err)
		}
		cfg.Server.AgentToken = tok
	}

	autoGeneratedPassword := false
	if cfg.Server.Password == "" {
		if cfg.Server.AllowInsecureNoAuth {
			if isNonLoopbackListen(cfg.Server.Listen) {
				return errors.New("refusing to disable UI authentication on a non-loopback listen address; set server.password / --password")
			}
		} else {
			pass, err := config.RandomHex(12)
			if err != nil {
				return fmt.Errorf("generate UI password: %w", err)
			}
			cfg.Server.Password = pass
			autoGeneratedPassword = true
		}
	}

	store, err := server.NewSQLiteStore(cfg.Server.DataDir)
	if err != nil {
		return fmt.Errorf("init sqlite store: %w", err)
	}
	defer func() { _ = store.Close() }()

	hub, err := server.NewHub(store, server.TunnelConfig{
		Enabled:      cfg.Server.TunnelEnabled,
		Bind:         cfg.Server.TunnelBind,
		PortStart:    cfg.Server.TunnelPortStart,
		PortEnd:      cfg.Server.TunnelPortEnd,
		PublicHost:   cfg.Server.TunnelHost,
		PublicScheme: cfg.Server.TunnelScheme,
	})
	if err != nil {
		return fmt.Errorf("init hub: %w", err)
	}
	defer hub.Close()

	auth := server.NewAuthManager(cfg.Server.AgentToken, cfg.Server.Password)

	mode := "server"
	if cfg.Server.WithAgent {
		mode = "all"
	}

	handler := server.NewHandler(hub, auth, server.ServerInfo{
		Version:       config.Version,
		AgentToken:    cfg.Server.AgentToken,
		Mode:          mode,
		TunnelEnabled: cfg.Server.TunnelEnabled,
	}, webassets.DistFS())

	ln, err := net.Listen("tcp", cfg.Server.Listen)
	if err != nil {
		return fmt.Errorf("listen %s: %w", cfg.Server.Listen, err)
	}
	actualAddr := ln.Addr().String()
	_, actualPort, _ := net.SplitHostPort(actualAddr)

	httpSrv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 15 * time.Second,
	}

	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	var wg sync.WaitGroup
	errCh := make(chan error, 2)

	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	lanIP := proxy.DetectLocalIP()
	nonLoopback := isNonLoopbackListen(cfg.Server.Listen)
	fmt.Println("============================================================")
	fmt.Printf("  AgyHub Server (%s)\n", config.Version)
	fmt.Printf("  Web UI (local):  http://127.0.0.1:%s/\n", actualPort)
	if nonLoopback && lanIP != "" && lanIP != "127.0.0.1" {
		fmt.Printf("  Web UI (LAN):    http://%s:%s/\n", lanIP, actualPort)
	}
	if nonLoopback && lanIP != "" && lanIP != "127.0.0.1" {
		fmt.Printf("  Agent WS URL:    ws://%s:%s/ws/agent\n", lanIP, actualPort)
	} else {
		fmt.Printf("  Agent WS URL:    ws://127.0.0.1:%s/ws/agent (use wss:// behind TLS reverse proxy for remote nodes)\n", actualPort)
	}
	fmt.Printf("  Agent Token:     %s\n", cfg.Server.AgentToken)
	fmt.Printf("  Database:        %s/agyhub.db (SQLite)\n", cfg.Server.DataDir)
	if cfg.Server.TunnelEnabled {
		fmt.Printf("  Tunnel Gateway:  Enabled (%s:%d-%d)\n", cfg.Server.TunnelBind, cfg.Server.TunnelPortStart, cfg.Server.TunnelPortEnd)
	} else {
		fmt.Println("  Tunnel Gateway:  Disabled")
	}
	if autoGeneratedPassword {
		fmt.Printf("  UI Password:     %s (auto-generated; set --password or server.password to persist)\n", cfg.Server.Password)
	} else if cfg.Server.Password != "" {
		fmt.Println("  UI Auth:         Enabled (password required)")
	} else {
		fmt.Println("  UI Auth:         Disabled (--allow-insecure-no-auth on loopback)")
	}
	fmt.Println("============================================================")
	if nonLoopback && cfg.Server.Password == "" {
		log.Println("[SECURITY WARNING] Web UI authentication (--password) is DISABLED on a non-loopback address!")
	}
	if cfg.Server.TunnelEnabled && isWildcardBind(cfg.Server.TunnelBind) {
		log.Printf("[SECURITY WARNING] Reverse tunnel ports (%d-%d) bind on %s. Always place behind TLS/HTTPS reverse proxy or Tailscale/VPN if reachable remotely.",
			cfg.Server.TunnelPortStart, cfg.Server.TunnelPortEnd, cfg.Server.TunnelBind)
	}

	if cfg.Server.WithAgent {
		applyAgentFlagOverrides(&cfg.Agent, *nodeName, *agyPath, *workDir, *hubPort, *proxyBind, *proxyPort, *proxyHost, *proxyScheme, *accessMode, *autoStart, *autoRestart)
		cfg.Agent.ServerURL = fmt.Sprintf("ws://127.0.0.1:%s/ws/agent", actualPort)
		cfg.Agent.Token = cfg.Server.AgentToken

		client, err := agent.NewClient(cfg.Agent)
		if err != nil {
			_ = httpSrv.Shutdown(context.Background())
			return err
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := client.Run(ctx); err != nil {
				errCh <- err
			}
		}()
	}

	select {
	case <-ctx.Done():
		log.Println("[agyhub] shutting down...")
	case err := <-errCh:
		stopSignals()
		_ = httpSrv.Shutdown(context.Background())
		wg.Wait()
		return err
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	wg.Wait()
	return nil
}

func runAgent(args []string) error {
	fs := flag.NewFlagSet("agent", flag.ExitOnError)
	cfgPath := fs.String("config", "agyhub.yaml", "Path to YAML configuration file (optional)")
	serverURL := fs.String("server", "", "Server WebSocket URL (e.g. ws://192.168.1.10:18300/ws/agent)")
	token := fs.String("token", "", "Agent authentication token matching the server")
	nodeID := fs.String("node-id", "", "Explicit stable node ID (auto-generated if omitted)")
	nodeName := fs.String("name", "", "Display name for this node")
	agyPath := fs.String("agy-path", "", "Path to agy executable")
	workDir := fs.String("work-dir", "", "Working directory for agy --hub")
	hubPort := fs.Int("hub-port", 0, "Local agy --hub port (default 18318)")
	proxyBind := fs.String("proxy-bind", "", "Local proxy bind address (default 127.0.0.1)")
	proxyPort := fs.Int("proxy-port", -1, "Local proxy port (default 18319)")
	proxyHost := fs.String("proxy-host", "", "Advertised IP/host for LAN proxy")
	proxyScheme := fs.String("proxy-scheme", "", "URL scheme for LAN proxy URLs (http or https; default http)")
	accessMode := fs.String("access-mode", "", "Preferred Hub access mode (tunnel or lan_proxy, default tunnel)")
	tunnelEnabled := fs.Bool("tunnel", true, "Connect yamux reverse tunnel to server")
	autoStart := fs.Bool("auto-start", false, "Automatically start agy --hub when agent boots")
	autoRestart := fs.Bool("auto-restart", true, "Auto-restart agy --hub on unexpected exit")
	dataDir := fs.String("data-dir", "", "Directory for persistent node_id")

	_ = fs.Parse(args)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	if *serverURL != "" {
		cfg.Agent.ServerURL = normalizeAgentWSURL(*serverURL)
	}
	if *token != "" {
		cfg.Agent.Token = *token
	}
	if *nodeID != "" {
		cfg.Agent.NodeID = *nodeID
	}
	if *dataDir != "" {
		cfg.Agent.DataDir = *dataDir
	}
	applyAgentFlagOverrides(&cfg.Agent, *nodeName, *agyPath, *workDir, *hubPort, *proxyBind, *proxyPort, *proxyHost, *proxyScheme, *accessMode, *autoStart, *autoRestart)

	if config.IsPlaceholderSecret(cfg.Agent.Token) {
		return errors.New("refusing to start agent with placeholder token; set agent.token / --token to the server's agent_token")
	}

	// Respect explicit --auto-restart=false, --auto-start=true, or --tunnel=false flags when passed.
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "auto-start":
			cfg.Agent.AutoStart = *autoStart
		case "auto-restart":
			cfg.Agent.AutoRestart = *autoRestart
		case "tunnel":
			cfg.Agent.TunnelEnabled = *tunnelEnabled
		}
	})

	client, err := agent.NewClient(cfg.Agent)
	if err != nil {
		return err
	}

	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	log.Printf("[agyhub] starting agent %s (connecting to %s)", client.NodeID(), cfg.Agent.ServerURL)
	return client.Run(ctx)
}

func applyAgentFlagOverrides(
	ac *config.AgentConfig,
	name, agyPath, workDir string,
	hubPort int,
	proxyBind string,
	proxyPort int,
	proxyHost string,
	proxyScheme string,
	accessMode string,
	autoStart, autoRestart bool,
) {
	if name != "" {
		ac.Name = name
	}
	if agyPath != "" {
		ac.AgyPath = agyPath
	}
	if workDir != "" {
		ac.WorkDir = workDir
	}
	if hubPort > 0 {
		ac.HubPort = hubPort
	}
	if proxyBind != "" {
		ac.ProxyBind = proxyBind
	}
	if proxyPort >= 0 {
		ac.ProxyPort = proxyPort
	}
	if proxyHost != "" {
		ac.ProxyHost = proxyHost
	}
	if proxyScheme != "" {
		ac.ProxyScheme = strings.ToLower(strings.TrimSpace(proxyScheme))
	}
	if accessMode != "" {
		ac.AccessMode = accessMode
	}
	if autoStart {
		ac.AutoStart = true
	}
	if !autoRestart {
		ac.AutoRestart = false
	}
}

func normalizeAgentWSURL(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "http://") {
		s = "ws://" + strings.TrimPrefix(s, "http://")
	} else if strings.HasPrefix(s, "https://") {
		s = "wss://" + strings.TrimPrefix(s, "https://")
	} else if !strings.HasPrefix(s, "ws://") && !strings.HasPrefix(s, "wss://") {
		s = "ws://" + s
	}
	if !strings.HasSuffix(s, "/ws/agent") {
		s = strings.TrimRight(s, "/") + "/ws/agent"
	}
	return s
}

func isNonLoopbackListen(addr string) bool {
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

func isWildcardBind(bind string) bool {
	b := strings.TrimSpace(bind)
	return b == "" || b == "0.0.0.0" || b == "::"
}
