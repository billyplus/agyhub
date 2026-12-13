package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"agyhub/internal/agent"
	"agyhub/internal/agent/proxy"
	"agyhub/internal/config"
	"agyhub/internal/protocol"
	"agyhub/internal/server"
)

// HubWindowInfo describes an open in-app native Hub window (excluding sensitive URLs).
type HubWindowInfo struct {
	NodeID string `json:"nodeId"`
	Title  string `json:"title"`
}

// DesktopState is exposed to the Web UI via /_desktop/state so the same React
// frontend seamlessly gains desktop mode controls when hosted inside AgyHub Desktop.
type DesktopState struct {
	IsDesktop           bool            `json:"isDesktop"`
	Mode                Mode            `json:"mode"`
	RemoteURL           string          `json:"remoteUrl"`
	RemoteWithAgent     bool            `json:"remoteWithAgent"`
	HasRemoteAgentToken bool            `json:"hasRemoteAgentToken"`
	RemoteAgentStatus   string          `json:"remoteAgentStatus,omitempty"`
	RemoteAgentError    string          `json:"remoteAgentError,omitempty"`
	LocalListen         string          `json:"localListen"`
	LocalActualPort     string          `json:"localActualPort,omitempty"`
	LocalAgentWSURL     string          `json:"localAgentWsUrl,omitempty"`
	LocalWithAgent      bool            `json:"localWithAgent"`
	LocalDataDir        string          `json:"localDataDir"`
	LocalAgentToken     string          `json:"localAgentToken,omitempty"`
	HasLocalPassword    bool            `json:"hasLocalPassword"`
	OpenHubInApp        bool            `json:"openHubInApp"`
	MinimizeToTray      bool            `json:"minimizeToTray"`
	RuntimeError        string          `json:"runtimeError,omitempty"`
	OpenWindows         []HubWindowInfo `json:"openWindows,omitempty"`
}

// Hooks connects Manager runtime events to the Wails v3 application shell.
type Hooks struct {
	OnNodesChanged   func(nodes []protocol.NodeInfo, statusText string)
	OnOpenHub        func(nodeID, nodeName, url string, inApp bool) error
	OnListHubWindows func() []HubWindowInfo
	OnFocusHubWindow func(nodeID string) bool
	OnCloseHubWindow func(nodeID string) bool
	OnQuit           func()
}

// Manager coordinates the Desktop loopback bridge HTTP server, embedded local
// Server/Agent runtime, and remote AgyHub Server proxy/polling.
type Manager struct {
	cfgPath string
	uiFS    fs.FS

	bridgeLn  net.Listener
	bridgeSrv *http.Server
	bridgeURL string

	agentProxyPort int

	mu    sync.RWMutex
	cfg   Config
	hooks Hooks

	// Active runtime state (guarded by mu)
	runtimeCancel context.CancelFunc
	runtimeWG     sync.WaitGroup
	runtimeError  string

	localStore    *server.SQLiteStore
	localHub      *server.Hub
	localHTTP     *http.Server
	localHandler  http.Handler
	localPort     string
	localAgentURL string

	remoteTarget       *url.URL
	remoteProxy        *httputil.ReverseProxy
	remoteJar          *cookiejar.Jar
	remoteNodes        []protocol.NodeInfo
	remoteCtx          context.Context
	remoteWakePoll     chan struct{}
	remoteAgentCancel  context.CancelFunc
	remoteAgentDone    chan struct{}
	remoteAgentStarted bool
	remoteAgentToken   string
	remoteAgentTunnel  bool
	remoteAgentStatus  string
	remoteAgentError   string
	remoteInfoSynced   bool
}

// NewManager initializes the Desktop Manager and starts its loopback bridge server.
func NewManager(baseDir string, uiFS fs.FS) (*Manager, error) {
	cfg, cfgPath, err := LoadOrCreateConfig(baseDir)
	if err != nil {
		return nil, err
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen desktop bridge: %w", err)
	}

	m := &Manager{
		cfgPath:        cfgPath,
		uiFS:           uiFS,
		bridgeLn:       ln,
		bridgeURL:      fmt.Sprintf("http://%s", ln.Addr().String()),
		agentProxyPort: -1,
		cfg:            cfg,
	}

	bridgeHost := ln.Addr().String()
	m.bridgeSrv = &http.Server{
		Handler:           localhostBridgeGuard(bridgeHost, m.buildBridgeHandler()),
		ReadHeaderTimeout: 15 * time.Second,
	}

	go func() {
		if err := m.bridgeSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("[desktop] bridge server error: %v", err)
		}
	}()

	return m, nil
}

// SetHooks registers UI/tray/window callbacks from the Wails application layer.
func (m *Manager) SetHooks(hooks Hooks) {
	m.mu.Lock()
	m.hooks = hooks
	m.mu.Unlock()
}

// Start activates the configured runtime (local Server or remote Server proxy).
func (m *Manager) Start() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.startRuntimeLocked()
}

// BridgeURL returns the loopback HTTP URL loaded by the Wails main window.
func (m *Manager) BridgeURL() string {
	return m.bridgeURL
}

// Config returns a snapshot of the current Desktop configuration.
func (m *Manager) Config() Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg
}

// State returns the full DesktopState snapshot.
func (m *Manager) State() DesktopState {
	m.mu.RLock()
	cfg := m.cfg
	port := m.localPort
	wsURL := m.localAgentURL
	rtErr := m.runtimeError
	hooks := m.hooks
	remoteAgentStatus := m.remoteAgentStatus
	remoteAgentError := m.remoteAgentError
	m.mu.RUnlock()

	var wins []HubWindowInfo
	if hooks.OnListHubWindows != nil {
		wins = hooks.OnListHubWindows()
	}

	agentToken := ""
	if cfg.Mode == ModeLocal {
		agentToken = cfg.LocalAgentToken
		remoteAgentStatus = ""
		remoteAgentError = ""
	}

	return DesktopState{
		IsDesktop:           true,
		Mode:                cfg.Mode,
		RemoteURL:           cfg.RemoteURL,
		RemoteWithAgent:     cfg.RemoteWithAgent,
		HasRemoteAgentToken: cfg.RemoteAgentToken != "",
		RemoteAgentStatus:   remoteAgentStatus,
		RemoteAgentError:    remoteAgentError,
		LocalListen:         cfg.LocalListen,
		LocalActualPort:     port,
		LocalAgentWSURL:     wsURL,
		LocalWithAgent:      cfg.LocalWithAgent,
		LocalDataDir:        cfg.LocalDataDir,
		LocalAgentToken:     agentToken,
		HasLocalPassword:    cfg.LocalPassword != "",
		OpenHubInApp:        cfg.OpenHubInApp,
		MinimizeToTray:      cfg.MinimizeToTray,
		RuntimeError:        rtErr,
		OpenWindows:         wins,
	}
}

// CurrentNodes returns the latest known node list for the current mode.
func (m *Manager) CurrentNodes() []protocol.NodeInfo {
	m.mu.RLock()
	mode := m.cfg.Mode
	hub := m.localHub
	remoteNodes := make([]protocol.NodeInfo, len(m.remoteNodes))
	copy(remoteNodes, m.remoteNodes)
	m.mu.RUnlock()

	if mode == ModeLocal && hub != nil {
		return hub.ListNodes()
	}
	return remoteNodes
}

// ResolveOpenURL resolves a node's browser/webview URL for either local or remote mode.
func (m *Manager) ResolveOpenURL(nodeID string) (string, error) {
	m.mu.RLock()
	mode := m.cfg.Mode
	hub := m.localHub
	port := m.localPort
	remoteTarget := m.remoteTarget
	jar := m.remoteJar
	m.mu.RUnlock()

	if mode == ModeLocal {
		if hub == nil {
			return "", errors.New("local server is not running")
		}
		host := "127.0.0.1"
		if port != "" {
			host = net.JoinHostPort(host, port)
		}
		return hub.GetOpenURL(context.Background(), nodeID, host, "http")
	}

	if remoteTarget == nil {
		return "", errors.New("remote server URL is not configured")
	}
	endpoint := strings.TrimRight(remoteTarget.String(), "/") + "/api/nodes/" + url.PathEscape(nodeID) + "/open-url"
	client := &http.Client{Jar: jar, Timeout: 5 * time.Second}
	resp, err := client.Post(endpoint, "application/json", nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var body struct {
		URL   string `json:"url"`
		Error string `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	if resp.StatusCode != http.StatusOK {
		if body.Error != "" {
			return "", errors.New(body.Error)
		}
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return body.URL, nil
}

// ApplyConfig validates, persists, and hot-switches the Desktop runtime configuration.
func (m *Manager) ApplyConfig(next Config) (DesktopState, error) {
	m.mu.Lock()
	def, err := DefaultConfig("")
	if err != nil {
		m.mu.Unlock()
		return DesktopState{}, err
	}
	if strings.TrimSpace(next.LocalDataDir) == "" {
		next.LocalDataDir = m.cfg.LocalDataDir
	}
	if strings.TrimSpace(next.LocalAgentToken) == "" {
		next.LocalAgentToken = m.cfg.LocalAgentToken
	}
	normalizeConfig(&next, def)

	if next.Mode == ModeLocal && config.IsNonLoopbackListen(next.LocalListen) && strings.TrimSpace(next.LocalPassword) == "" {
		m.mu.Unlock()
		return DesktopState{}, errors.New("本地 Server 监听非回环地址时必须设置访问密码 (localPassword)")
	}
	if next.Mode == ModeRemote {
		if next.RemoteURL == "" {
			m.mu.Unlock()
			return DesktopState{}, errors.New("远程模式必须填写有效的 Server URL")
		}
		if _, err := url.ParseRequestURI(next.RemoteURL); err != nil {
			m.mu.Unlock()
			return DesktopState{}, fmt.Errorf("无效的 Server URL: %w", err)
		}
	}

	if err := SaveConfig(m.cfgPath, next); err != nil {
		m.mu.Unlock()
		return DesktopState{}, err
	}

	prev := m.cfg
	m.cfg = next

	needRestart := prev.Mode != next.Mode ||
		(next.Mode == ModeLocal && (prev.LocalListen != next.LocalListen ||
			prev.LocalWithAgent != next.LocalWithAgent ||
			prev.LocalDataDir != next.LocalDataDir ||
			prev.LocalAgentToken != next.LocalAgentToken ||
			prev.LocalPassword != next.LocalPassword)) ||
		(next.Mode == ModeRemote && (prev.RemoteURL != next.RemoteURL ||
			prev.RemoteWithAgent != next.RemoteWithAgent ||
			prev.RemoteAgentToken != next.RemoteAgentToken ||
			prev.LocalDataDir != next.LocalDataDir))

	if needRestart {
		m.stopRuntimeLocked()
		m.startRuntimeLocked()
	}
	m.mu.Unlock()

	if !needRestart {
		m.notifyTray()
	}
	return m.State(), nil
}

// Shutdown stops the active local/remote runtime and the bridge HTTP server.
func (m *Manager) Shutdown() {
	m.mu.Lock()
	m.stopRuntimeLocked()
	srv := m.bridgeSrv
	m.mu.Unlock()

	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = srv.Shutdown(ctx)
		cancel()
	}
}

func (m *Manager) startRuntimeLocked() {
	ctx, cancel := context.WithCancel(context.Background())
	m.runtimeCancel = cancel
	m.runtimeError = ""
	m.localPort = ""
	m.localAgentURL = ""
	m.remoteNodes = nil
	m.remoteCtx = ctx
	m.remoteWakePoll = nil
	m.remoteAgentCancel = nil
	m.remoteAgentDone = nil
	m.remoteAgentStarted = false
	m.remoteAgentToken = ""
	m.remoteAgentTunnel = false
	m.remoteAgentStatus = ""
	m.remoteAgentError = ""
	m.remoteInfoSynced = false

	if m.cfg.Mode == ModeRemote {
		m.startRemoteLocked(ctx)
	} else {
		m.startLocalLocked(ctx)
	}
}

func (m *Manager) stopRuntimeLocked() {
	m.remoteCtx = nil
	m.remoteWakePoll = nil
	m.remoteAgentCancel = nil
	m.remoteAgentDone = nil
	m.remoteAgentStarted = false
	m.remoteAgentToken = ""
	m.remoteAgentTunnel = false
	m.remoteAgentStatus = ""
	m.remoteAgentError = ""
	m.remoteInfoSynced = false
	if m.runtimeCancel != nil {
		m.runtimeCancel()
		m.runtimeCancel = nil
	}
	if m.localHTTP != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		_ = m.localHTTP.Shutdown(ctx)
		cancel()
		m.localHTTP = nil
	}
	if m.localHub != nil {
		m.localHub.Close()
		m.localHub = nil
	}
	if m.localStore != nil {
		_ = m.localStore.Close()
		m.localStore = nil
	}
	m.localHandler = nil
	m.remoteProxy = nil
	m.remoteTarget = nil
	m.remoteJar = nil
	m.remoteNodes = nil

	// Release lock briefly while waiting for runtime goroutines to exit.
	m.mu.Unlock()
	m.runtimeWG.Wait()
	m.mu.Lock()
}

func (m *Manager) startLocalLocked(ctx context.Context) {
	store, err := server.NewSQLiteStore(m.cfg.LocalDataDir)
	if err != nil {
		m.runtimeError = fmt.Sprintf("初始化本地数据库失败: %v", err)
		log.Printf("[desktop] %s", m.runtimeError)
		m.notifyTrayAsync()
		return
	}

	hub, err := server.NewHub(store, server.TunnelConfig{
		Enabled:   true,
		Bind:      config.ResolveTunnelBind(m.cfg.LocalListen),
		PortStart: 19001,
		PortEnd:   19999,
	})
	if err != nil {
		_ = store.Close()
		m.runtimeError = fmt.Sprintf("初始化本地 Hub 失败: %v", err)
		log.Printf("[desktop] %s", m.runtimeError)
		m.notifyTrayAsync()
		return
	}

	auth := server.NewAuthManager(m.cfg.LocalAgentToken, m.cfg.LocalPassword)
	modeName := "desktop-server"
	if m.cfg.LocalWithAgent {
		modeName = "desktop-all"
	}
	handler := server.NewHandler(hub, auth, server.ServerInfo{
		Version:       config.Version,
		AgentToken:    m.cfg.LocalAgentToken,
		Mode:          modeName,
		TunnelEnabled: true,
	}, m.uiFS)

	ln, err := net.Listen("tcp", m.cfg.LocalListen)
	if err != nil {
		// Keep local UI accessible via bridge while surfacing clear error.
		m.runtimeError = fmt.Sprintf("监听本地端口 %s 失败: %v", m.cfg.LocalListen, err)
		log.Printf("[desktop] %s", m.runtimeError)
		m.localStore = store
		m.localHub = hub
		m.localHandler = handler
		m.notifyTrayAsync()
		return
	}

	_, actualPort, _ := net.SplitHostPort(ln.Addr().String())
	lanIP := proxy.DetectLocalIP()
	agentWSURL := fmt.Sprintf("ws://%s:%s/ws/agent", lanIP, actualPort)

	externalHandler := handler
	if strings.TrimSpace(m.cfg.LocalPassword) == "" {
		externalHandler = agentOnlyServerGuard(handler)
	}
	httpSrv := &http.Server{
		Handler:           externalHandler,
		ReadHeaderTimeout: 15 * time.Second,
	}

	m.localStore = store
	m.localHub = hub
	m.localHandler = handler
	m.localHTTP = httpSrv
	m.localPort = actualPort
	m.localAgentURL = agentWSURL

	m.runtimeWG.Add(1)
	go func() {
		defer m.runtimeWG.Done()
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("[desktop] local server error: %v", err)
		}
	}()

	if m.cfg.LocalWithAgent {
		agentCfg := config.Default().Agent
		agentCfg.ServerURL = fmt.Sprintf("ws://127.0.0.1:%s/ws/agent", actualPort)
		agentCfg.Token = m.cfg.LocalAgentToken
		agentCfg.DataDir = m.cfg.LocalDataDir
		agentCfg.TunnelEnabled = true
		if m.agentProxyPort >= 0 {
			agentCfg.ProxyPort = m.agentProxyPort
		}

		client, err := agent.NewClient(agentCfg)
		if err != nil {
			log.Printf("[desktop] embedded agent init failed: %v", err)
		} else {
			m.runtimeWG.Add(1)
			go func() {
				defer m.runtimeWG.Done()
				if err := client.Run(ctx); err != nil {
					log.Printf("[desktop] embedded agent error: %v", err)
				}
			}()
		}
	}

	// Watch local Hub nodes to refresh the System Tray menu when nodes change.
	m.runtimeWG.Add(1)
	go func() {
		defer m.runtimeWG.Done()
		var lastDigest string
		m.notifyTray()
		ticker := time.NewTicker(1 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				nodes := hub.ListNodes()
				digest := nodesDigest(nodes)
				if digest != lastDigest {
					lastDigest = digest
					m.notifyTrayWithNodes(nodes)
				}
			}
		}
	}()
}

func (m *Manager) startRemoteLocked(ctx context.Context) {
	target, err := url.Parse(m.cfg.RemoteURL)
	if err != nil || target.Host == "" {
		m.runtimeError = "远程 Server URL 无效，请检查配置"
		m.notifyTrayAsync()
		return
	}

	jar, _ := cookiejar.New(nil)
	wakePoll := make(chan struct{}, 1)
	m.remoteWakePoll = wakePoll

	rp := &httputil.ReverseProxy{
		FlushInterval: -1,
		Director: func(req *http.Request) {
			req.URL.Scheme = target.Scheme
			req.URL.Host = target.Host
			req.Host = target.Host
			if origin := req.Header.Get("Origin"); origin != "" {
				req.Header.Set("Origin", target.Scheme+"://"+target.Host)
			}
			// Mirror any WebView-held session cookies into jar so background polling
			// and /api/info token auto-discovery work even when WebView kept a session across restarts.
			if cookies := req.Cookies(); len(cookies) > 0 {
				jar.SetCookies(target, cookies)
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			// Ensure cookies from HTTPS remote servers are usable by the loopback WebView
			// and mirrored into our CookieJar for background System Tray & Agent polling.
			setCookies := resp.Header.Values("Set-Cookie")
			if len(setCookies) > 0 {
				var parsed []*http.Cookie
				for _, raw := range setCookies {
					if c, perr := http.ParseSetCookie(raw); perr == nil {
						parsed = append(parsed, c)
					}
				}
				if len(parsed) > 0 {
					jar.SetCookies(target, parsed)
				}

				resp.Header.Del("Set-Cookie")
				for _, raw := range setCookies {
					cleaned := strings.ReplaceAll(raw, "; Secure", "")
					cleaned = strings.ReplaceAll(cleaned, "; secure", "")
					resp.Header.Add("Set-Cookie", cleaned)
				}
			}
			if resp.StatusCode == http.StatusOK && resp.Request != nil && resp.Request.URL != nil {
				switch resp.Request.URL.Path {
				case "/api/auth/login":
					m.signalRemotePoll()
				case "/api/info":
					if m.needsRemoteInfoSync() {
						m.signalRemotePoll()
					}
				}
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}
			writeDesktopJSON(w, http.StatusBadGateway, map[string]any{
				"error": fmt.Sprintf("无法连接远程 AgyHub Server (%s): %v", target.String(), err),
			})
		},
	}

	m.remoteTarget = target
	m.remoteProxy = rp
	m.remoteJar = jar

	if m.cfg.RemoteWithAgent {
		if m.cfg.RemoteAgentToken != "" {
			m.startRemoteAgentLocked(ctx, target, m.cfg.RemoteAgentToken, true)
		} else {
			m.remoteAgentStatus = "connecting"
		}
	} else {
		m.remoteAgentStatus = "disabled"
	}

	// Poll remote /api/nodes (for System Tray) and /api/info (for local Agent auto-connect).
	m.runtimeWG.Add(1)
	go func() {
		defer m.runtimeWG.Done()
		httpClient := &http.Client{Jar: jar, Timeout: 3 * time.Second}
		var lastDigest string
		m.notifyTray()

		baseURL := strings.TrimRight(target.String(), "/")
		poll := func() {
			if m.needsRemoteInfoSync() {
				req, _ := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/info", nil)
				resp, err := httpClient.Do(req)
				if err != nil {
					m.setRemoteAgentWaitingOrErr(ctx, "error", err.Error())
				} else {
					func() {
						defer resp.Body.Close()
						switch resp.StatusCode {
						case http.StatusOK:
							var info server.ServerInfo
							if json.NewDecoder(resp.Body).Decode(&info) == nil {
								m.handleRemoteServerInfo(ctx, target, info)
							}
						case http.StatusUnauthorized, http.StatusForbidden:
							m.setRemoteAgentWaitingOrErr(ctx, "waiting_auth", "")
						}
					}()
				}
			}

			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/nodes", nil)
			resp, err := httpClient.Do(req)
			if err != nil {
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return
			}
			var body struct {
				Nodes []protocol.NodeInfo `json:"nodes"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				return
			}
			m.mu.Lock()
			m.remoteNodes = body.Nodes
			m.mu.Unlock()

			d := nodesDigest(body.Nodes)
			if d != lastDigest {
				lastDigest = d
				m.notifyTrayWithNodes(body.Nodes)
			}
		}

		poll()
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-wakePoll:
				poll()
			case <-ticker.C:
				poll()
			}
		}
	}()
}

func (m *Manager) signalRemotePoll() {
	m.mu.RLock()
	ch := m.remoteWakePoll
	m.mu.RUnlock()
	if ch == nil {
		return
	}
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (m *Manager) needsRemoteInfoSync() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.cfg.Mode != ModeRemote || !m.cfg.RemoteWithAgent {
		return false
	}
	return !m.remoteInfoSynced || m.remoteAgentStatus == "waiting_auth" || m.remoteAgentStatus == "error"
}

func (m *Manager) setRemoteAgentWaitingOrErr(ctx context.Context, status, errMsg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ctx.Err() != nil || m.remoteCtx != ctx || m.remoteAgentStarted {
		return
	}
	m.remoteAgentStatus = status
	m.remoteAgentError = errMsg
}

func (m *Manager) handleRemoteServerInfo(ctx context.Context, target *url.URL, info server.ServerInfo) {
	m.mu.Lock()
	if ctx.Err() != nil || m.remoteCtx != ctx || m.cfg.Mode != ModeRemote || !m.cfg.RemoteWithAgent {
		m.mu.Unlock()
		return
	}
	m.remoteInfoSynced = true

	token := strings.TrimSpace(info.AgentToken)
	if token != "" && token != m.cfg.RemoteAgentToken {
		next := m.cfg
		next.RemoteAgentToken = token
		if err := SaveConfig(m.cfgPath, next); err != nil {
			log.Printf("[desktop] warning: persist discovered remote agent token failed: %v", err)
		} else {
			m.cfg = next
		}
	}
	effectiveToken := token
	if effectiveToken == "" {
		effectiveToken = m.cfg.RemoteAgentToken
	}
	tunnelEnabled := info.TunnelEnabled

	if m.remoteAgentStarted && m.remoteAgentToken == effectiveToken && m.remoteAgentTunnel == tunnelEnabled {
		m.mu.Unlock()
		return
	}

	if m.remoteAgentStarted {
		cancel := m.remoteAgentCancel
		done := m.remoteAgentDone
		m.remoteAgentCancel = nil
		m.remoteAgentDone = nil
		m.remoteAgentStarted = false
		m.mu.Unlock()

		if cancel != nil {
			cancel()
		}
		if done != nil {
			<-done
		}

		m.mu.Lock()
		if ctx.Err() != nil || m.remoteCtx != ctx || m.cfg.Mode != ModeRemote || !m.cfg.RemoteWithAgent {
			m.mu.Unlock()
			return
		}
	}

	m.startRemoteAgentLocked(ctx, target, effectiveToken, tunnelEnabled)
	m.mu.Unlock()
}

func (m *Manager) startRemoteAgentLocked(ctx context.Context, target *url.URL, token string, tunnelEnabled bool) {
	agentCfg := config.Default().Agent
	agentCfg.ServerURL = remoteAgentWSURL(target)
	agentCfg.Token = token
	agentCfg.DataDir = m.cfg.LocalDataDir
	agentCfg.TunnelEnabled = tunnelEnabled
	if tunnelEnabled {
		agentCfg.AccessMode = string(protocol.AccessTunnel)
	} else {
		agentCfg.AccessMode = string(protocol.AccessDirectLAN)
	}
	if m.agentProxyPort >= 0 {
		agentCfg.ProxyPort = m.agentProxyPort
	}

	client, err := agent.NewClient(agentCfg)
	if err != nil {
		m.remoteAgentStatus = "error"
		m.remoteAgentError = err.Error()
		log.Printf("[desktop] remote embedded agent init failed: %v", err)
		return
	}

	agentCtx, agentCancel := context.WithCancel(ctx)
	done := make(chan struct{})
	m.remoteAgentCancel = agentCancel
	m.remoteAgentDone = done
	m.remoteAgentStarted = true
	m.remoteAgentToken = token
	m.remoteAgentTunnel = tunnelEnabled
	m.remoteAgentStatus = "connecting"
	m.remoteAgentError = ""

	client.SetOnConnectionChange(func(connected bool, connErr error) {
		m.mu.Lock()
		if m.remoteCtx == ctx && m.remoteAgentCancel != nil && m.remoteAgentToken == token {
			if connected {
				m.remoteAgentStatus = "connected"
				m.remoteAgentError = ""
			} else if connErr != nil {
				m.remoteAgentStatus = "error"
				m.remoteAgentError = connErr.Error()
			}
		}
		m.mu.Unlock()
		if connected {
			m.signalRemotePoll()
		}
	})

	m.runtimeWG.Add(1)
	go func() {
		defer m.runtimeWG.Done()
		defer close(done)
		if err := client.Run(agentCtx); err != nil {
			log.Printf("[desktop] remote embedded agent error: %v", err)
			m.mu.Lock()
			if m.remoteCtx == ctx && m.remoteAgentToken == token {
				m.remoteAgentStatus = "error"
				m.remoteAgentError = err.Error()
			}
			m.mu.Unlock()
		}
	}()
}

func remoteAgentWSURL(target *url.URL) string {
	u := *target
	if strings.EqualFold(u.Scheme, "https") {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/ws/agent"
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func (m *Manager) buildBridgeHandler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /_desktop/state", func(w http.ResponseWriter, r *http.Request) {
		writeDesktopJSON(w, http.StatusOK, m.State())
	})

	mux.HandleFunc("POST /_desktop/config", func(w http.ResponseWriter, r *http.Request) {
		cur := m.Config()
		var body struct {
			Config
			ClearLocalPassword    bool `json:"clearLocalPassword"`
			ClearRemoteAgentToken bool `json:"clearRemoteAgentToken"`
		}
		body.Config.LocalWithAgent = cur.LocalWithAgent
		body.Config.RemoteWithAgent = cur.RemoteWithAgent
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeDesktopJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
			return
		}
		next := body.Config
		if next.LocalPassword == "" && !body.ClearLocalPassword {
			next.LocalPassword = cur.LocalPassword
		}
		if next.RemoteAgentToken == "" && !body.ClearRemoteAgentToken && normalizeRemoteURL(next.RemoteURL) == cur.RemoteURL {
			next.RemoteAgentToken = cur.RemoteAgentToken
		}
		state, err := m.ApplyConfig(next)
		if err != nil {
			writeDesktopJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeDesktopJSON(w, http.StatusOK, state)
	})

	mux.HandleFunc("POST /_desktop/open-hub", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			NodeID   string `json:"nodeId"`
			NodeName string `json:"nodeName"`
			URL      string `json:"url"`
			InApp    *bool  `json:"inApp,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.NodeID == "" || body.URL == "" {
			writeDesktopJSON(w, http.StatusBadRequest, map[string]any{"error": "nodeId and url are required"})
			return
		}
		m.mu.RLock()
		hooks := m.hooks
		inApp := m.cfg.OpenHubInApp
		m.mu.RUnlock()
		if body.InApp != nil {
			inApp = *body.InApp
		}
		if hooks.OnOpenHub == nil {
			writeDesktopJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "desktop window manager unavailable"})
			return
		}
		if err := hooks.OnOpenHub(body.NodeID, body.NodeName, body.URL, inApp); err != nil {
			writeDesktopJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeDesktopJSON(w, http.StatusOK, map[string]any{"ok": true, "state": m.State()})
	})

	mux.HandleFunc("POST /_desktop/windows/focus", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			NodeID string `json:"nodeId"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		m.mu.RLock()
		fn := m.hooks.OnFocusHubWindow
		m.mu.RUnlock()
		ok := fn != nil && fn(body.NodeID)
		writeDesktopJSON(w, http.StatusOK, map[string]any{"ok": ok})
	})

	mux.HandleFunc("POST /_desktop/windows/close", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			NodeID string `json:"nodeId"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		m.mu.RLock()
		fn := m.hooks.OnCloseHubWindow
		m.mu.RUnlock()
		ok := fn != nil && fn(body.NodeID)
		writeDesktopJSON(w, http.StatusOK, map[string]any{"ok": ok, "state": m.State()})
	})

	mux.HandleFunc("POST /_desktop/quit", func(w http.ResponseWriter, r *http.Request) {
		writeDesktopJSON(w, http.StatusOK, map[string]any{"ok": true})
		m.mu.RLock()
		quitFn := m.hooks.OnQuit
		m.mu.RUnlock()
		if quitFn != nil {
			go quitFn()
		}
	})

	// Fallback static UI handler when local server hasn't started or in remote mode.
	fallbackUI := server.NewHandler(nil, server.NewAuthManager("", ""), server.ServerInfo{
		Version: config.Version,
		Mode:    "desktop-fallback",
	}, m.uiFS)

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		m.mu.RLock()
		mode := m.cfg.Mode
		localHandler := m.localHandler
		localPort := m.localPort
		remoteProxy := m.remoteProxy
		m.mu.RUnlock()

		if mode == ModeRemote {
			if (strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/ws/")) && remoteProxy != nil {
				remoteProxy.ServeHTTP(w, r)
				return
			}
			fallbackUI.ServeHTTP(w, r)
			return
		}

		if localHandler != nil {
			// Rewrite Host and Origin so server.GetOpenURL and UI WS origin checks match the local server port.
			if localPort != "" {
				r.Host = net.JoinHostPort("127.0.0.1", localPort)
				if r.Header.Get("Origin") != "" {
					r.Header.Set("Origin", "http://"+r.Host)
				}
			}
			localHandler.ServeHTTP(w, r)
			return
		}
		fallbackUI.ServeHTTP(w, r)
	})

	return mux
}

func (m *Manager) notifyTrayAsync() {
	go m.notifyTray()
}

func (m *Manager) notifyTray() {
	m.notifyTrayWithNodes(m.CurrentNodes())
}

func (m *Manager) notifyTrayWithNodes(nodes []protocol.NodeInfo) {
	m.mu.RLock()
	fn := m.hooks.OnNodesChanged
	cfg := m.cfg
	port := m.localPort
	m.mu.RUnlock()
	if fn == nil {
		return
	}

	status := "本机 Server"
	if cfg.Mode == ModeRemote {
		status = "远程 " + strings.TrimPrefix(strings.TrimPrefix(cfg.RemoteURL, "https://"), "http://")
	} else if port != "" {
		status = fmt.Sprintf("本机 Server :%s", port)
	}
	fn(nodes, status)
}

func nodesDigest(nodes []protocol.NodeInfo) string {
	h := sha256.New()
	for _, n := range nodes {
		_, _ = fmt.Fprintf(h, "%s|%s|%v|%s|%v|%d|%v|%s\n",
			n.ID, n.Name, n.Online, n.Status, n.HasHubToken, n.TunnelPort, n.TunnelConnected, n.AccessMode)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func writeDesktopJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func agentOnlyServerGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ws/agent", "/ws/tunnel", "/api/health":
			next.ServeHTTP(w, r)
			return
		default:
			writeDesktopJSON(w, http.StatusUnauthorized, map[string]any{
				"error": "external Web UI/API access is disabled until a Web login password is set in AgyHub Desktop settings",
			})
		}
	})
}

func localhostBridgeGuard(bridgeHost string, next http.Handler) http.Handler {
	_, bridgePort, _ := net.SplitHostPort(bridgeHost)
	localhostHost := net.JoinHostPort("localhost", bridgePort)

	isAllowedHost := func(h string) bool {
		return strings.EqualFold(h, bridgeHost) || strings.EqualFold(h, localhostHost)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isAllowedHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site") {
			http.Error(w, "forbidden cross-site request", http.StatusForbidden)
			return
		}
		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
			if strings.EqualFold(origin, "null") {
				http.Error(w, "forbidden origin", http.StatusForbidden)
				return
			}
			u, err := url.Parse(origin)
			if err != nil || !isAllowedHost(u.Host) {
				http.Error(w, "forbidden origin", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
