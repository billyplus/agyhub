package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hashicorp/yamux"

	"agyhub/internal/agent/proxy"
	"agyhub/internal/agent/supervisor"
	"agyhub/internal/config"
	"agyhub/internal/extensions"
	"agyhub/internal/protocol"
	"agyhub/internal/tunnel"
)

// Client connects a local Supervisor and LANProxy to a AgyHub Server over WebSocket.
type Client struct {
	cfg           config.AgentConfig
	overridesPath string
	nodeID        string
	hostname      string
	supervisor    *supervisor.Supervisor
	proxy         *proxy.LANProxy

	mu           sync.RWMutex
	name         string
	proxyHost    string
	accessMode   protocol.AccessMode
	overrides    protocol.NodeConfigPatch
	extCfg       protocol.ExtensionsConfig
	onConnChange func(connected bool, err error)

	writeMu sync.Mutex
	conn    *websocket.Conn
}

// NewClient initializes a AgyHub Agent client for the given AgentConfig.
func NewClient(cfg config.AgentConfig, buildCmd ...supervisor.CommandBuilder) (*Client, error) {
	resolvedDataDir := config.ResolveDataDir(cfg.DataDir)
	cfg.DataDir = resolvedDataDir
	overridesPath := filepath.Join(resolvedDataDir, "agent_overrides.json")
	overrides := loadAgentOverrides(overridesPath)
	applyOverridesToAgentConfig(&cfg, overrides)

	nodeID, err := config.EnsureNodeID(cfg.NodeID, cfg.DataDir)
	if err != nil {
		return nil, fmt.Errorf("ensure node id: %w", err)
	}
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "unknown-host"
	}
	name := strings.TrimSpace(cfg.Name)
	if name == "" {
		name = hostname
	}
	proxyHost := strings.TrimSpace(cfg.ProxyHost)
	if proxyHost == "" {
		proxyHost = proxy.DetectLocalIP()
	}

	var customBuilder supervisor.CommandBuilder
	if len(buildCmd) > 0 {
		customBuilder = buildCmd[0]
	}

	var accessMode protocol.AccessMode
	switch strings.ToLower(strings.TrimSpace(cfg.AccessMode)) {
	case string(protocol.AccessTunnel):
		accessMode = protocol.AccessTunnel
	case string(protocol.AccessDirectLAN):
		accessMode = protocol.AccessDirectLAN
	default:
		if cfg.TunnelEnabled {
			accessMode = protocol.AccessTunnel
		} else {
			accessMode = protocol.AccessDirectLAN
		}
	}

	c := &Client{
		cfg:           cfg,
		overridesPath: overridesPath,
		nodeID:        nodeID,
		hostname:      hostname,
		name:          name,
		proxyHost:     proxyHost,
		accessMode:    accessMode,
		overrides:     overrides,
		extCfg:        protocol.DefaultExtensionsConfig(),
		proxy:         proxy.New(cfg.ProxyBind, cfg.ProxyPort, cfg.HubPort),
	}

	c.supervisor = supervisor.New(supervisor.Options{
		AgyPath:      cfg.AgyPath,
		WorkDir:      cfg.WorkDir,
		HubPort:      cfg.HubPort,
		AutoStart:    cfg.AutoStart,
		AutoRestart:  cfg.AutoRestart,
		BuildCommand: customBuilder,
		OnStateChange: func(snap supervisor.StateSnapshot) {
			c.pushStatus(snap)
		},
		OnLog: func(entry protocol.LogEntry) {
			c.pushLog(entry)
		},
	})

	c.syncProxyMeta()
	return c, nil
}

func (c *Client) syncProxyMeta() {
	c.mu.RLock()
	meta := extensions.NodeMeta{
		ID:         c.nodeID,
		Name:       c.name,
		Hostname:   c.hostname,
		OS:         runtime.GOOS,
		Arch:       runtime.GOARCH,
		AccessMode: string(c.accessMode),
	}
	c.mu.RUnlock()
	c.proxy.SetNodeMeta(meta)
}

// NodeID returns the agent's stable node identifier.
func (c *Client) NodeID() string {
	return c.nodeID
}

// ExtensionsConfig returns the latest extensions configuration synced from the Server.
func (c *Client) ExtensionsConfig() protocol.ExtensionsConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.extCfg.Clone()
}

// SetOnConnectionChange registers an optional callback invoked when the agent
// connects (after registering with the server) or disconnects with an error.
func (c *Client) SetOnConnectionChange(fn func(connected bool, err error)) {
	c.mu.Lock()
	c.onConnChange = fn
	c.mu.Unlock()
}

func (c *Client) notifyConnectionChange(connected bool, err error) {
	c.mu.RLock()
	fn := c.onConnChange
	c.mu.RUnlock()
	if fn != nil {
		fn(connected, err)
	}
}

// Run starts the LAN proxy, optionally auto-starts agy --hub, and maintains the
// WebSocket connection to the AgyHub Server until ctx is cancelled.
func (c *Client) Run(ctx context.Context) error {
	if err := c.proxy.Start(); err != nil {
		return err
	}
	log.Printf("[agent] LAN proxy listening on %s:%d -> 127.0.0.1:%d (advertised host: %s)",
		c.cfg.ProxyBind, c.proxy.ListenPort(), c.cfg.HubPort, c.proxyHost)

	if c.cfg.AutoStart {
		go func() {
			startCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			if err := c.supervisor.Start(startCtx); err != nil {
				log.Printf("[agent] auto-start agy failed: %v", err)
			}
		}()
	}

	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_ = c.supervisor.Stop(stopCtx)
		_ = c.proxy.Stop(stopCtx)
	}()

	backoff := 1 * time.Second
	for {
		if ctx.Err() != nil {
			return nil
		}
		connectedAt := time.Now()
		err := c.connectAndServe(ctx)
		if ctx.Err() != nil {
			c.notifyConnectionChange(false, nil)
			return nil
		}
		if err != nil {
			c.notifyConnectionChange(false, err)
		}
		if time.Since(connectedAt) >= 10*time.Second {
			backoff = 1 * time.Second
		}
		if err != nil {
			log.Printf("[agent] server connection ended (%v); reconnecting in %s", err, backoff)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > 15*time.Second {
			backoff = 15 * time.Second
		}
	}
}

func (c *Client) connectAndServe(ctx context.Context) error {
	headers := http.Header{}
	if c.cfg.Token != "" {
		headers.Set("Authorization", "Bearer "+c.cfg.Token)
	}

	dialer := websocket.Dialer{
		HandshakeTimeout: 10 * time.Second,
	}
	conn, _, err := dialer.DialContext(ctx, c.cfg.ServerURL, headers)
	if err != nil {
		return err
	}

	c.setConn(conn)
	defer func() {
		c.clearConn(conn)
		_ = conn.Close()
	}()

	snap := c.supervisor.Snapshot()
	regMsg, err := protocol.EncodeMessage(protocol.MsgRegister, "", protocol.RegisterPayload{
		Node:     c.buildNodeInfo(snap),
		HubToken: snap.HubToken,
	})
	if err != nil {
		return err
	}
	if err := c.sendMessage(regMsg); err != nil {
		return err
	}
	c.notifyConnectionChange(true, nil)
	log.Printf("[agent] registered with server %s as node %s (%s)", c.cfg.ServerURL, c.name, c.nodeID)

	connCtx, cancelConn := context.WithCancel(ctx)
	defer cancelConn()

	// Unblock conn.ReadMessage() immediately when the agent or connection context is cancelled.
	go func() {
		<-connCtx.Done()
		_ = conn.Close()
	}()

	if c.cfg.TunnelEnabled {
		go c.runTunnelLoop(connCtx)
	}

	// Heartbeat loop
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-connCtx.Done():
				return
			case <-ticker.C:
				s := c.supervisor.Snapshot()
				msg, err := protocol.EncodeMessage(protocol.MsgHeartbeat, "", protocol.StatusPayload{
					Node: c.buildNodeInfo(s),
				})
				if err != nil {
					continue
				}
				if err := c.sendMessage(msg); err != nil {
					cancelConn()
					return
				}
			}
		}
	}()

	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		var msg protocol.Message
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		switch msg.Type {
		case protocol.MsgCommand:
			go c.handleCommand(connCtx, msg)
		case protocol.MsgSyncExtensions:
			var extCfg protocol.ExtensionsConfig
			if err := json.Unmarshal(msg.Payload, &extCfg); err == nil {
				normalized := protocol.NormalizeExtensionsConfig(extCfg)
				c.mu.Lock()
				c.extCfg = normalized
				c.mu.Unlock()
				c.proxy.SetExtensionsConfig(normalized)
			}
		}
	}
}

func (c *Client) handleCommand(ctx context.Context, msg protocol.Message) {
	var cmd protocol.CommandPayload
	if err := json.Unmarshal(msg.Payload, &cmd); err != nil {
		c.sendCommandResult(msg.RequestID, protocol.CommandResultPayload{
			OK:    false,
			Error: "invalid command payload: " + err.Error(),
		})
		return
	}

	var res protocol.CommandResultPayload
	switch cmd.Action {
	case protocol.ActionStart:
		opCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		err := c.supervisor.Start(opCtx)
		cancel()
		snap := c.supervisor.Snapshot()
		node := c.buildNodeInfo(snap)
		res = protocol.CommandResultPayload{OK: err == nil, Node: &node, HubToken: snap.HubToken}
		if err != nil {
			res.Error = err.Error()
		}

	case protocol.ActionStop:
		opCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := c.supervisor.Stop(opCtx)
		cancel()
		snap := c.supervisor.Snapshot()
		node := c.buildNodeInfo(snap)
		res = protocol.CommandResultPayload{OK: err == nil, Node: &node, HubToken: snap.HubToken}
		if err != nil {
			res.Error = err.Error()
		}

	case protocol.ActionRestart:
		opCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		err := c.supervisor.Restart(opCtx)
		cancel()
		snap := c.supervisor.Snapshot()
		node := c.buildNodeInfo(snap)
		res = protocol.CommandResultPayload{OK: err == nil, Node: &node, HubToken: snap.HubToken}
		if err != nil {
			res.Error = err.Error()
		}

	case protocol.ActionUpdate:
		opCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		err := c.supervisor.Update(opCtx)
		cancel()
		snap := c.supervisor.Snapshot()
		node := c.buildNodeInfo(snap)
		res = protocol.CommandResultPayload{OK: err == nil, Node: &node, HubToken: snap.HubToken}
		if err != nil {
			res.Error = err.Error()
		}

	case protocol.ActionGetLogs:
		logs := c.supervisor.Logs(500)
		snap := c.supervisor.Snapshot()
		node := c.buildNodeInfo(snap)
		res = protocol.CommandResultPayload{OK: true, Node: &node, Logs: logs}

	case protocol.ActionUpdateConfig:
		if cmd.Config == nil {
			res = protocol.CommandResultPayload{OK: false, Error: "missing config patch"}
			break
		}
		if err := c.applyConfigPatch(ctx, *cmd.Config); err != nil {
			res = protocol.CommandResultPayload{OK: false, Error: err.Error()}
			break
		}
		snap := c.supervisor.Snapshot()
		node := c.buildNodeInfo(snap)
		res = protocol.CommandResultPayload{OK: true, Node: &node, HubToken: snap.HubToken}

	case protocol.ActionIssueProxyTicket:
		ticket, err := c.proxy.IssueTicket()
		if err != nil {
			res = protocol.CommandResultPayload{OK: false, Error: "issue proxy ticket failed: " + err.Error()}
			break
		}
		res = protocol.CommandResultPayload{OK: true, ProxyTicket: ticket}

	default:
		res = protocol.CommandResultPayload{OK: false, Error: "unknown action: " + cmd.Action}
	}

	c.sendCommandResult(msg.RequestID, res)
}

func (c *Client) applyConfigPatch(ctx context.Context, patch protocol.NodeConfigPatch) error {
	c.mu.Lock()
	if patch.Name != nil && strings.TrimSpace(*patch.Name) != "" {
		c.name = strings.TrimSpace(*patch.Name)
	}
	if patch.ProxyHost != nil {
		trimmed := strings.TrimSpace(*patch.ProxyHost)
		if trimmed == "" {
			c.proxyHost = proxy.DetectLocalIP()
		} else {
			c.proxyHost = trimmed
		}
	}
	if patch.AccessMode != nil {
		switch *patch.AccessMode {
		case protocol.AccessTunnel, protocol.AccessDirectLAN:
			c.accessMode = *patch.AccessMode
		}
	}
	c.mu.Unlock()
	c.syncProxyMeta()

	snap := c.supervisor.UpdateConfig(patch)

	newProxyPort := 0
	if patch.ProxyPort != nil && *patch.ProxyPort > 0 {
		newProxyPort = *patch.ProxyPort
	}
	reconfCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := c.proxy.Reconfigure(reconfCtx, newProxyPort, snap.HubPort); err != nil {
		return err
	}

	c.mu.Lock()
	mergeConfigPatch(&c.overrides, patch)
	toSave := cloneConfigPatch(c.overrides)
	savePath := c.overridesPath
	c.mu.Unlock()

	if savePath != "" {
		if err := saveAgentOverrides(savePath, toSave); err != nil {
			log.Printf("[agent] warning: persist runtime config overrides failed: %v", err)
		}
	}

	c.pushStatus(snap)
	return nil
}

func loadAgentOverrides(path string) protocol.NodeConfigPatch {
	if path == "" {
		return protocol.NodeConfigPatch{}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return protocol.NodeConfigPatch{}
	}
	var patch protocol.NodeConfigPatch
	if err := json.Unmarshal(b, &patch); err != nil {
		log.Printf("[agent] warning: parse %s failed: %v", path, err)
		return protocol.NodeConfigPatch{}
	}
	return patch
}

func saveAgentOverrides(path string, patch protocol.NodeConfigPatch) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(patch, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "agent_overrides.json.*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return os.Rename(tmpPath, path)
}

func applyOverridesToAgentConfig(cfg *config.AgentConfig, ov protocol.NodeConfigPatch) {
	if ov.Name != nil && strings.TrimSpace(*ov.Name) != "" {
		cfg.Name = strings.TrimSpace(*ov.Name)
	}
	if ov.WorkDir != nil {
		cfg.WorkDir = strings.TrimSpace(*ov.WorkDir)
	}
	if ov.HubPort != nil && *ov.HubPort > 0 {
		cfg.HubPort = *ov.HubPort
	}
	if ov.ProxyPort != nil && *ov.ProxyPort > 0 {
		cfg.ProxyPort = *ov.ProxyPort
	}
	if ov.ProxyHost != nil {
		cfg.ProxyHost = strings.TrimSpace(*ov.ProxyHost)
	}
	if ov.AutoStart != nil {
		cfg.AutoStart = *ov.AutoStart
	}
	if ov.AutoRestart != nil {
		cfg.AutoRestart = *ov.AutoRestart
	}
	if ov.AccessMode != nil {
		switch *ov.AccessMode {
		case protocol.AccessTunnel, protocol.AccessDirectLAN:
			cfg.AccessMode = string(*ov.AccessMode)
		}
	}
}

func mergeConfigPatch(dst *protocol.NodeConfigPatch, src protocol.NodeConfigPatch) {
	if src.Name != nil && strings.TrimSpace(*src.Name) != "" {
		v := strings.TrimSpace(*src.Name)
		dst.Name = &v
	}
	if src.WorkDir != nil {
		v := strings.TrimSpace(*src.WorkDir)
		dst.WorkDir = &v
	}
	if src.HubPort != nil && *src.HubPort > 0 {
		v := *src.HubPort
		dst.HubPort = &v
	}
	if src.ProxyPort != nil && *src.ProxyPort > 0 {
		v := *src.ProxyPort
		dst.ProxyPort = &v
	}
	if src.ProxyHost != nil {
		v := strings.TrimSpace(*src.ProxyHost)
		dst.ProxyHost = &v
	}
	if src.AutoStart != nil {
		v := *src.AutoStart
		dst.AutoStart = &v
	}
	if src.AutoRestart != nil {
		v := *src.AutoRestart
		dst.AutoRestart = &v
	}
	if src.AccessMode != nil {
		switch *src.AccessMode {
		case protocol.AccessTunnel, protocol.AccessDirectLAN:
			v := *src.AccessMode
			dst.AccessMode = &v
		}
	}
}

func cloneConfigPatch(in protocol.NodeConfigPatch) protocol.NodeConfigPatch {
	var out protocol.NodeConfigPatch
	mergeConfigPatch(&out, in)
	return out
}

func (c *Client) sendCommandResult(requestID string, res protocol.CommandResultPayload) {
	reply, err := protocol.EncodeMessage(protocol.MsgCommandResult, requestID, res)
	if err != nil {
		return
	}
	_ = c.sendMessage(reply)
}

func (c *Client) pushStatus(snap supervisor.StateSnapshot) {
	msg, err := protocol.EncodeMessage(protocol.MsgStatus, "", protocol.StatusPayload{
		Node:     c.buildNodeInfo(snap),
		HubToken: snap.HubToken,
	})
	if err != nil {
		return
	}
	_ = c.sendMessage(msg)
}

func (c *Client) pushLog(entry protocol.LogEntry) {
	msg, err := protocol.EncodeMessage(protocol.MsgLog, "", protocol.LogPayload{
		NodeID: c.nodeID,
		Entry:  entry,
	})
	if err != nil {
		return
	}
	_ = c.sendMessage(msg)
}

func (c *Client) buildNodeInfo(snap supervisor.StateSnapshot) protocol.NodeInfo {
	c.mu.RLock()
	name := c.name
	proxyHost := c.proxyHost
	accessMode := c.accessMode
	c.mu.RUnlock()

	return protocol.NodeInfo{
		ID:            c.nodeID,
		Name:          name,
		Hostname:      c.hostname,
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		AgentVersion:  config.Version,
		Online:        true,
		LastSeen:      time.Now().UTC(),
		Status:        snap.Status,
		ServerVersion: snap.ServerVersion,
		CLIVersion:    snap.CLIVersion,
		HubPort:       snap.HubPort,
		ProxyPort:     c.proxy.ListenPort(),
		ProxyHost:     proxyHost,
		ProxyScheme:   strings.ToLower(strings.TrimSpace(c.cfg.ProxyScheme)),
		WorkDir:       snap.WorkDir,
		AutoStart:     snap.AutoStart,
		AutoRestart:   snap.AutoRestart,
		StartedAt:     snap.StartedAt,
		LastError:     snap.LastError,
		HasHubToken:   snap.HubToken != "",
		AccessMode:    accessMode,
	}
}

func (c *Client) runTunnelLoop(ctx context.Context) {
	tunnelURL, err := deriveTunnelWSURL(c.cfg.ServerURL, c.nodeID)
	if err != nil {
		log.Printf("[agent] invalid server URL for tunnel: %v", err)
		return
	}

	backoff := 1 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		connectedAt := time.Now()
		err := c.connectTunnelOnce(ctx, tunnelURL)
		if ctx.Err() != nil {
			return
		}
		if time.Since(connectedAt) >= 10*time.Second {
			backoff = 1 * time.Second
		}
		if err != nil {
			log.Printf("[agent] reverse tunnel ended (%v); reconnecting in %s", err, backoff)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > 10*time.Second {
			backoff = 10 * time.Second
		}
	}
}

func (c *Client) connectTunnelOnce(ctx context.Context, tunnelURL string) error {
	headers := http.Header{}
	if c.cfg.Token != "" {
		headers.Set("Authorization", "Bearer "+c.cfg.Token)
	}
	dialer := websocket.Dialer{
		HandshakeTimeout: 10 * time.Second,
	}
	wsConn, _, err := dialer.DialContext(ctx, tunnelURL, headers)
	if err != nil {
		return err
	}

	sess, err := yamux.Server(tunnel.WrapWSConn(wsConn), tunnel.DefaultYamuxConfig())
	if err != nil {
		_ = wsConn.Close()
		return err
	}
	defer sess.Close()

	log.Printf("[agent] yamux reverse tunnel established (%s)", tunnelURL)
	return c.proxy.ServeListener(ctx, sess)
}

func deriveTunnelWSURL(serverURL, nodeID string) (string, error) {
	u, err := url.Parse(serverURL)
	if err != nil {
		return "", err
	}
	if strings.HasSuffix(u.Path, "/ws/agent") {
		u.Path = strings.TrimSuffix(u.Path, "/ws/agent") + "/ws/tunnel"
	} else {
		u.Path = strings.TrimRight(u.Path, "/") + "/ws/tunnel"
	}
	q := u.Query()
	q.Set("nodeId", nodeID)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func (c *Client) setConn(conn *websocket.Conn) {
	c.writeMu.Lock()
	c.conn = conn
	c.writeMu.Unlock()
}

func (c *Client) clearConn(conn *websocket.Conn) {
	c.writeMu.Lock()
	if c.conn == conn {
		c.conn = nil
	}
	c.writeMu.Unlock()
}

func (c *Client) sendMessage(msg protocol.Message) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.conn == nil {
		return fmt.Errorf("not connected")
	}
	_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return c.conn.WriteJSON(msg)
}
