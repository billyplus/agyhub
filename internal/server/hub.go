package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"agyhub/internal/protocol"
)

var (
	ErrNodeNotFound = errors.New("node not found")
	ErrNodeOffline  = errors.New("node is offline")
	ErrNoHubToken   = errors.New("node hub is not running or has no token yet")

	agentWSReadTimeout  = 35 * time.Second
	agentWSPingInterval = 15 * time.Second
	uiWSReadTimeout     = 60 * time.Second
	uiWSPingInterval    = 25 * time.Second
	tunnelRegisterWait  = 1500 * time.Millisecond
)

const (
	maxAgentWSMessageBytes = 2 << 20  // 2 MiB
	maxUIWSMessageBytes    = 64 << 10 // 64 KiB
)

type nodeEntry struct {
	info     protocol.NodeInfo
	hubToken string
	conn     *agentConn
	logs     []protocol.LogEntry
}

type agentConn struct {
	nodeID  string
	conn    *websocket.Conn
	writeMu sync.Mutex
}

func (ac *agentConn) send(msg protocol.Message) error {
	ac.writeMu.Lock()
	defer ac.writeMu.Unlock()
	_ = ac.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return ac.conn.WriteJSON(msg)
}

func (ac *agentConn) ping() error {
	ac.writeMu.Lock()
	defer ac.writeMu.Unlock()
	return ac.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second))
}

type uiClient struct {
	conn    *websocket.Conn
	writeMu sync.Mutex
}

func (uc *uiClient) send(ev protocol.UIEvent) error {
	uc.writeMu.Lock()
	defer uc.writeMu.Unlock()
	_ = uc.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return uc.conn.WriteJSON(ev)
}

func (uc *uiClient) ping() error {
	uc.writeMu.Lock()
	defer uc.writeMu.Unlock()
	return uc.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second))
}

// Hub tracks all registered Agent nodes, dispatches RPC commands, manages
// reverse tunnels, and broadcasts live state/log events to connected Web UI clients.
type Hub struct {
	mu        sync.RWMutex
	wsClosed  bool
	activeWS  map[*websocket.Conn]struct{}
	wsWG      sync.WaitGroup
	nodes     map[string]*nodeEntry
	pending   map[string]chan protocol.CommandResultPayload
	uiSubs    map[*uiClient]struct{}
	store     NodeStore
	audit     AuditStore
	extStore  ExtensionsStore
	extCfg    protocol.ExtensionsConfig
	tunnels   *TunnelManager
	persistMu sync.Mutex

	persistSchedMu  sync.Mutex
	persistCond     *sync.Cond
	persistInFlight int
}

// NewHub initializes a Hub backed by an optional NodeStore and optional TunnelConfig.
func NewHub(store NodeStore, tunnelCfg ...TunnelConfig) (*Hub, error) {
	h := &Hub{
		activeWS: make(map[*websocket.Conn]struct{}),
		nodes:    make(map[string]*nodeEntry),
		pending:  make(map[string]chan protocol.CommandResultPayload),
		uiSubs:   make(map[*uiClient]struct{}),
		store:    store,
		extCfg:   protocol.DefaultExtensionsConfig(),
	}
	h.persistCond = sync.NewCond(&h.persistSchedMu)
	if as, ok := store.(AuditStore); ok {
		h.audit = as
	}
	if es, ok := store.(ExtensionsStore); ok {
		h.extStore = es
		if loaded, found, err := es.LoadExtensionsConfig(); err != nil {
			log.Printf("[server] warning: load extensions config failed: %v", err)
		} else if found {
			h.extCfg = protocol.NormalizeExtensionsConfig(loaded)
		}
	}
	var saved []protocol.NodeInfo
	if store != nil {
		var err error
		saved, err = store.LoadAll()
		if err != nil {
			return nil, err
		}
		for _, n := range saved {
			h.nodes[n.ID] = &nodeEntry{info: n}
		}
	}
	if len(tunnelCfg) > 0 && tunnelCfg[0].Enabled {
		h.tunnels = NewTunnelManager(tunnelCfg[0], h.handleTunnelState)
		h.tunnels.InitFromNodes(saved)
		// Sync any adjusted tunnel ports back into memory.
		for _, n := range saved {
			if port, connected := h.tunnels.GetNodeState(n.ID); port > 0 {
				if entry, ok := h.nodes[n.ID]; ok {
					entry.info.TunnelPort = port
					entry.info.TunnelConnected = connected
				}
			}
		}
	}
	return h, nil
}

// Close shuts down active WebSocket sessions, reverse tunnel listeners/sessions,
// and waits for all handler goroutines and pending persistence writes to complete.
func (h *Hub) Close() {
	h.mu.Lock()
	h.wsClosed = true
	conns := make([]*websocket.Conn, 0, len(h.activeWS))
	for c := range h.activeWS {
		conns = append(conns, c)
	}
	h.mu.Unlock()

	for _, c := range conns {
		_ = c.Close()
	}
	if h.tunnels != nil {
		h.tunnels.Close()
	}
	h.wsWG.Wait()
	h.WaitPersisted()
}

func (h *Hub) trackWS(conn *websocket.Conn) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.wsClosed {
		return false
	}
	h.activeWS[conn] = struct{}{}
	h.wsWG.Add(1)
	return true
}

func (h *Hub) untrackWS(conn *websocket.Conn) {
	h.mu.Lock()
	delete(h.activeWS, conn)
	h.mu.Unlock()
	h.wsWG.Done()
}

// ListNodes returns a deterministic sorted snapshot of all known nodes (without raw hub tokens).
func (h *Hub) ListNodes() []protocol.NodeInfo {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.listNodesLocked()
}

func (h *Hub) listNodesLocked() []protocol.NodeInfo {
	out := make([]protocol.NodeInfo, 0, len(h.nodes))
	for _, entry := range h.nodes {
		out = append(out, entry.info)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Online != out[j].Online {
			return out[i].Online
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// GetNode returns public NodeInfo for a single node.
func (h *Hub) GetNode(id string) (protocol.NodeInfo, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	entry, ok := h.nodes[id]
	if !ok {
		return protocol.NodeInfo{}, false
	}
	return entry.info, true
}

// GetOpenURL constructs a one-time authenticated browser URL
// (<scheme>://<host>:<port>/_agyhub/auth?ticket=<oneTime>#t=<token>)
// for an online node whose agy --hub is running, supporting both LAN proxy and tunnel modes.
func (h *Hub) GetOpenURL(ctx context.Context, id, requestHost, requestScheme string, modeOverride ...string) (string, error) {
	h.mu.RLock()
	entry, ok := h.nodes[id]
	if !ok {
		h.mu.RUnlock()
		return "", ErrNodeNotFound
	}
	info := entry.info
	token := entry.hubToken
	h.mu.RUnlock()

	if !info.Online {
		return "", ErrNodeOffline
	}
	if token == "" {
		return "", ErrNoHubToken
	}

	mode := info.AccessMode
	if len(modeOverride) > 0 && strings.TrimSpace(modeOverride[0]) != "" {
		mode = protocol.AccessMode(strings.TrimSpace(modeOverride[0]))
	}

	var scheme, host string
	var port int

	if mode == protocol.AccessTunnel {
		if !h.tunnels.Enabled() {
			return "", errors.New("reverse tunnel gateway is disabled on server")
		}
		if info.TunnelPort <= 0 {
			return "", errors.New("node tunnel port is not allocated yet")
		}
		if !info.TunnelConnected {
			return "", errors.New("node reverse tunnel is not connected yet")
		}
		host = strings.TrimSpace(h.tunnels.PublicHost())
		if host == "" {
			host = extractHost(requestHost)
		}
		if !isSafeURLHost(host) {
			return "", errors.New("invalid tunnel host")
		}
		port = info.TunnelPort
		scheme = strings.ToLower(strings.TrimSpace(h.tunnels.PublicScheme()))
		if scheme != "http" && scheme != "https" {
			if strings.EqualFold(strings.TrimSpace(requestScheme), "https") {
				scheme = "https"
			} else {
				scheme = "http"
			}
		}
	} else {
		host = strings.TrimSpace(info.ProxyHost)
		if host == "" || host == "127.0.0.1" {
			host = extractHost(requestHost)
		}
		if !isSafeURLHost(host) {
			return "", errors.New("invalid proxy host")
		}
		port = info.ProxyPort
		if port <= 0 {
			port = info.HubPort
		}
		scheme = strings.ToLower(strings.TrimSpace(info.ProxyScheme))
		if scheme != "http" && scheme != "https" {
			scheme = "http"
		}
	}

	cmdCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	res, err := h.SendCommand(cmdCtx, id, protocol.CommandPayload{Action: protocol.ActionIssueProxyTicket})
	if err != nil {
		return "", fmt.Errorf("issue proxy ticket: %w", err)
	}
	ticket := strings.TrimSpace(res.ProxyTicket)
	if !res.OK || ticket == "" {
		errMsg := res.Error
		if errMsg == "" {
			errMsg = "agent returned empty proxy ticket"
		}
		return "", errors.New(errMsg)
	}

	return fmt.Sprintf(
		"%s://%s/_agyhub/auth?ticket=%s#t=%s",
		scheme,
		net.JoinHostPort(host, fmt.Sprintf("%d", port)),
		url.QueryEscape(ticket),
		token,
	), nil
}

func isSafeURLHost(host string) bool {
	if host == "" {
		return false
	}
	if strings.ContainsAny(host, "/\\?#@ \t\r\n") {
		return false
	}
	return true
}

func extractHost(requestHost string) string {
	if reqHostOnly, _, err := net.SplitHostPort(requestHost); err == nil && reqHostOnly != "" {
		return reqHostOnly
	}
	if requestHost != "" {
		return requestHost
	}
	return "127.0.0.1"
}

// GetCachedLogs returns server-buffered logs for a node (used when offline or as initial slice).
func (h *Hub) GetCachedLogs(id string) ([]protocol.LogEntry, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	entry, ok := h.nodes[id]
	if !ok {
		return nil, false
	}
	out := make([]protocol.LogEntry, len(entry.logs))
	copy(out, entry.logs)
	return out, true
}

// RemoveOfflineNode deletes an offline node record from memory and persistent storage.
func (h *Hub) RemoveOfflineNode(id string) error {
	h.mu.Lock()
	entry, ok := h.nodes[id]
	if !ok {
		h.mu.Unlock()
		return ErrNodeNotFound
	}
	if entry.info.Online {
		h.mu.Unlock()
		return errors.New("cannot delete an online node")
	}
	nodeName := entry.info.Name
	delete(h.nodes, id)
	snapshot := h.listNodesLocked()
	h.mu.Unlock()

	if h.tunnels != nil {
		h.tunnels.ReleaseNode(id)
	}
	h.persistAsync(snapshot)
	h.RecordAudit(AuditLogEntry{
		Actor:    "ui",
		Action:   "node.delete",
		NodeID:   id,
		NodeName: nodeName,
		OK:       true,
	})
	h.broadcastUI(protocol.UIEvent{
		Type:   protocol.EventNodeRemoved,
		NodeID: id,
	})
	return nil
}

// ServeAgentTunnel handles an incoming yamux reverse tunnel WebSocket from an Agent.
// Only registered online nodes are permitted to bind a reverse tunnel port, preventing
// arbitrary nodeId port-range exhaustion.
func (h *Hub) ServeAgentTunnel(w http.ResponseWriter, r *http.Request, upgrader websocket.Upgrader, nodeID string) {
	if h.tunnels == nil || !h.tunnels.Enabled() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "reverse tunnel disabled"})
		return
	}
	if nodeID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing nodeId"})
		return
	}
	preferredPort, ok := h.waitOnlineNodePort(r.Context(), nodeID, tunnelRegisterWait)
	if !ok {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "node is not registered or online"})
		return
	}
	h.tunnels.ServeAgentTunnel(w, r, upgrader, nodeID, preferredPort)
}

func (h *Hub) waitOnlineNodePort(ctx context.Context, nodeID string, maxWait time.Duration) (int, bool) {
	check := func() (int, bool) {
		h.mu.RLock()
		defer h.mu.RUnlock()
		entry, ok := h.nodes[nodeID]
		if !ok || !entry.info.Online || entry.conn == nil {
			return 0, false
		}
		return entry.info.TunnelPort, true
	}
	if port, ok := check(); ok {
		return port, true
	}
	if maxWait <= 0 {
		return 0, false
	}
	deadline := time.Now().Add(maxWait)
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return 0, false
		case <-ticker.C:
			if port, ok := check(); ok {
				return port, true
			}
		}
	}
	return check()
}

// RecordAudit writes an operational audit entry if an AuditStore is configured.
func (h *Hub) RecordAudit(entry AuditLogEntry) {
	if h.audit == nil {
		return
	}
	if err := h.audit.AppendAudit(entry); err != nil {
		log.Printf("[server] audit write failed: %v", err)
	}
}

// ListAudit returns recent operational audit entries.
func (h *Hub) ListAudit(limit int, nodeID string) ([]AuditLogEntry, error) {
	if h.audit == nil {
		return nil, nil
	}
	return h.audit.ListAudit(limit, nodeID)
}

// GetExtensionsConfig returns a deep copy of the current global extensions configuration.
func (h *Hub) GetExtensionsConfig() protocol.ExtensionsConfig {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.extCfg.Clone()
}

// UpdateExtensionsConfig validates, persists, and pushes updated extensions config to all online agents and UI clients.
func (h *Hub) UpdateExtensionsConfig(cfg protocol.ExtensionsConfig) (protocol.ExtensionsConfig, error) {
	normalized := protocol.NormalizeExtensionsConfig(cfg)
	if h.extStore != nil {
		if err := h.extStore.SaveExtensionsConfig(normalized); err != nil {
			return protocol.ExtensionsConfig{}, err
		}
	}

	h.mu.Lock()
	h.extCfg = normalized
	conns := make([]*agentConn, 0, len(h.nodes))
	for _, entry := range h.nodes {
		if entry.info.Online && entry.conn != nil {
			conns = append(conns, entry.conn)
		}
	}
	h.mu.Unlock()

	if msg, err := protocol.EncodeMessage(protocol.MsgSyncExtensions, "", normalized); err == nil {
		for _, ac := range conns {
			go func(c *agentConn) {
				_ = c.send(msg)
			}(ac)
		}
	}

	cfgCopy := normalized.Clone()
	h.broadcastUI(protocol.UIEvent{
		Type:       protocol.EventExtensionsUpdated,
		Extensions: &cfgCopy,
	})
	return normalized.Clone(), nil
}

func (h *Hub) pushExtensionsToAgent(ac *agentConn) {
	if ac == nil {
		return
	}
	cfg := h.GetExtensionsConfig()
	msg, err := protocol.EncodeMessage(protocol.MsgSyncExtensions, "", cfg)
	if err != nil {
		return
	}
	go func() {
		_ = ac.send(msg)
	}()
}

// SendCommand dispatches an RPC command to an online node and waits for its response.
func (h *Hub) SendCommand(ctx context.Context, nodeID string, cmd protocol.CommandPayload) (protocol.CommandResultPayload, error) {
	reqID := newRequestID()
	respCh := make(chan protocol.CommandResultPayload, 1)

	h.mu.Lock()
	entry, ok := h.nodes[nodeID]
	if !ok {
		h.mu.Unlock()
		return protocol.CommandResultPayload{}, ErrNodeNotFound
	}
	if !entry.info.Online || entry.conn == nil {
		h.mu.Unlock()
		return protocol.CommandResultPayload{}, ErrNodeOffline
	}
	ac := entry.conn
	h.pending[reqID] = respCh
	h.mu.Unlock()

	defer func() {
		h.mu.Lock()
		delete(h.pending, reqID)
		h.mu.Unlock()
	}()

	msg, err := protocol.EncodeMessage(protocol.MsgCommand, reqID, cmd)
	if err != nil {
		return protocol.CommandResultPayload{}, err
	}
	if err := ac.send(msg); err != nil {
		return protocol.CommandResultPayload{}, err
	}

	select {
	case res := <-respCh:
		if res.Node != nil {
			updated := h.updateNodeFromAgent(ac, *res.Node, res.HubToken, true)
			res.Node = &updated
		}
		return res, nil
	case <-ctx.Done():
		return protocol.CommandResultPayload{}, ctx.Err()
	}
}

// BatchResult captures per-node outcome for batch operations.
type BatchResult struct {
	NodeID string `json:"nodeId"`
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
}

// BatchCommand runs an action across all online nodes (or the specified subset) concurrently.
func (h *Hub) BatchCommand(ctx context.Context, action string, nodeIDs []string) []BatchResult {
	var targets []string
	h.mu.RLock()
	if len(nodeIDs) > 0 {
		for _, id := range nodeIDs {
			if e, ok := h.nodes[id]; ok && e.info.Online {
				targets = append(targets, id)
			}
		}
	} else {
		for id, e := range h.nodes {
			if e.info.Online {
				targets = append(targets, id)
			}
		}
	}
	h.mu.RUnlock()

	sort.Strings(targets)
	results := make([]BatchResult, len(targets))
	var wg sync.WaitGroup
	for i, id := range targets {
		wg.Add(1)
		go func(idx int, nid string) {
			defer wg.Done()
			res, err := h.SendCommand(ctx, nid, protocol.CommandPayload{Action: action})
			if err != nil {
				results[idx] = BatchResult{NodeID: nid, OK: false, Error: err.Error()}
				return
			}
			results[idx] = BatchResult{NodeID: nid, OK: res.OK, Error: res.Error}
		}(i, id)
	}
	wg.Wait()
	return results
}

// ServeAgentWS handles an incoming WebSocket connection from a AgyHub Agent.
func (h *Hub) ServeAgentWS(w http.ResponseWriter, r *http.Request, upgrader websocket.Upgrader) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	if !h.trackWS(conn) {
		_ = conn.Close()
		return
	}
	defer h.untrackWS(conn)
	defer conn.Close()

	conn.SetReadLimit(maxAgentWSMessageBytes)
	_ = conn.SetReadDeadline(time.Now().Add(agentWSReadTimeout))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(agentWSReadTimeout))
	})

	// Determine remote peer IP in case agent advertised empty/loopback proxy host.
	remoteIP, _, _ := net.SplitHostPort(r.RemoteAddr)

	ac := &agentConn{conn: conn}
	var registeredID string

	pingDone := make(chan struct{})
	defer close(pingDone)
	go func() {
		ticker := time.NewTicker(agentWSPingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-pingDone:
				return
			case <-ticker.C:
				if err := ac.ping(); err != nil {
					_ = conn.Close()
					return
				}
			}
		}
	}()

	defer func() {
		if registeredID != "" {
			h.markOffline(registeredID, ac)
		}
	}()

	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(agentWSReadTimeout))
		var msg protocol.Message
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}

		switch msg.Type {
		case protocol.MsgRegister:
			var p protocol.RegisterPayload
			if err := json.Unmarshal(msg.Payload, &p); err != nil || p.Node.ID == "" {
				continue
			}
			if (p.Node.ProxyHost == "" || p.Node.ProxyHost == "127.0.0.1") && remoteIP != "" && remoteIP != "127.0.0.1" && remoteIP != "::1" {
				p.Node.ProxyHost = remoteIP
			}
			registeredID = p.Node.ID
			ac.nodeID = registeredID
			h.registerAgent(ac, p.Node, p.HubToken)

		case protocol.MsgHeartbeat:
			var p protocol.StatusPayload
			if err := json.Unmarshal(msg.Payload, &p); err != nil || p.Node.ID == "" {
				continue
			}
			if (p.Node.ProxyHost == "" || p.Node.ProxyHost == "127.0.0.1") && remoteIP != "" && remoteIP != "127.0.0.1" && remoteIP != "::1" {
				p.Node.ProxyHost = remoteIP
			}
			h.updateNodeFromAgent(ac, p.Node, p.HubToken, p.HubToken != "")

		case protocol.MsgStatus:
			var p protocol.StatusPayload
			if err := json.Unmarshal(msg.Payload, &p); err != nil || p.Node.ID == "" {
				continue
			}
			if (p.Node.ProxyHost == "" || p.Node.ProxyHost == "127.0.0.1") && remoteIP != "" && remoteIP != "127.0.0.1" && remoteIP != "::1" {
				p.Node.ProxyHost = remoteIP
			}
			h.updateNodeFromAgent(ac, p.Node, p.HubToken, true)

		case protocol.MsgLog:
			var p protocol.LogPayload
			if err := json.Unmarshal(msg.Payload, &p); err != nil {
				continue
			}
			nid := p.NodeID
			if nid == "" {
				nid = registeredID
			}
			if nid != "" {
				h.appendLog(nid, p.Entry)
			}

		case protocol.MsgCommandResult:
			var p protocol.CommandResultPayload
			if err := json.Unmarshal(msg.Payload, &p); err != nil {
				continue
			}
			h.mu.RLock()
			ch := h.pending[msg.RequestID]
			h.mu.RUnlock()
			if ch != nil {
				select {
				case ch <- p:
				default:
				}
			}
		}
	}
}

// ServeUIWS streams real-time node snapshots and log events to a Web UI client.
func (h *Hub) ServeUIWS(w http.ResponseWriter, r *http.Request, upgrader websocket.Upgrader) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	if !h.trackWS(conn) {
		_ = conn.Close()
		return
	}
	defer h.untrackWS(conn)

	conn.SetReadLimit(maxUIWSMessageBytes)
	_ = conn.SetReadDeadline(time.Now().Add(uiWSReadTimeout))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(uiWSReadTimeout))
	})
	client := &uiClient{conn: conn}

	h.mu.Lock()
	h.uiSubs[client] = struct{}{}
	snapshot := h.listNodesLocked()
	h.mu.Unlock()

	pingDone := make(chan struct{})
	defer close(pingDone)

	defer func() {
		h.mu.Lock()
		delete(h.uiSubs, client)
		h.mu.Unlock()
		_ = conn.Close()
	}()

	if err := client.send(protocol.UIEvent{
		Type:  protocol.EventNodesSnapshot,
		Nodes: snapshot,
	}); err != nil {
		return
	}

	go func() {
		ticker := time.NewTicker(uiWSPingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-pingDone:
				return
			case <-ticker.C:
				if err := client.ping(); err != nil {
					_ = conn.Close()
					return
				}
			}
		}
	}()

	// Drain client frames (pings/keepalives) until disconnect.
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(uiWSReadTimeout))
	}
}

func (h *Hub) registerAgent(ac *agentConn, info protocol.NodeInfo, hubToken string) {
	info.Online = true
	info.LastSeen = time.Now().UTC()
	info.HasHubToken = hubToken != ""

	var replaced *agentConn
	var existingPort int
	var existingMode protocol.AccessMode

	h.mu.RLock()
	if existing, ok := h.nodes[info.ID]; ok {
		existingPort = existing.info.TunnelPort
		existingMode = existing.info.AccessMode
	}
	h.mu.RUnlock()

	if info.AccessMode == "" {
		if existingMode != "" {
			info.AccessMode = existingMode
		} else if h.tunnels.Enabled() {
			info.AccessMode = protocol.AccessTunnel
		} else {
			info.AccessMode = protocol.AccessDirectLAN
		}
	}

	if h.tunnels.Enabled() {
		port, err := h.tunnels.EnsureNodePort(info.ID, existingPort)
		if err != nil {
			log.Printf("[tunnel] failed to assign port for %s: %v", info.ID, err)
			info.TunnelPort = existingPort
		} else {
			info.TunnelPort = port
		}
		_, info.TunnelConnected = h.tunnels.GetNodeState(info.ID)
	} else {
		info.TunnelPort = existingPort
		info.TunnelConnected = false
	}

	h.mu.Lock()
	entry, exists := h.nodes[info.ID]
	if !exists {
		entry = &nodeEntry{}
		h.nodes[info.ID] = entry
	} else if entry.conn != nil && entry.conn != ac {
		replaced = entry.conn
	}
	entry.conn = ac
	entry.info = info
	entry.hubToken = hubToken
	snapshot := h.listNodesLocked()
	h.mu.Unlock()

	if replaced != nil {
		log.Printf("[server] warning: node %s (%s) replaced an existing active connection (duplicate node_id)", info.Name, info.ID)
		replaced.writeMu.Lock()
		_ = replaced.conn.WriteControl(
			websocket.CloseMessage,
			websocket.FormatCloseMessage(4001, "duplicate node_id: replaced by another agent connection"),
			time.Now().Add(2*time.Second),
		)
		replaced.writeMu.Unlock()
		_ = replaced.conn.Close()
	}

	log.Printf("[server] agent connected: %s (%s, %s/%s)", info.Name, info.ID, info.OS, info.Arch)
	h.pushExtensionsToAgent(ac)
	h.persistAsync(snapshot)
	h.RecordAudit(AuditLogEntry{
		Actor:    "agent",
		Action:   "node.register",
		NodeID:   info.ID,
		NodeName: info.Name,
		OK:       true,
		Detail:   fmt.Sprintf("%s/%s mode=%s tunnelPort=%d", info.OS, info.Arch, info.AccessMode, info.TunnelPort),
	})
	h.broadcastUI(protocol.UIEvent{
		Type:   protocol.EventNodeUpdated,
		NodeID: info.ID,
		Node:   &info,
	})
}

func (h *Hub) updateNodeFromAgent(ac *agentConn, info protocol.NodeInfo, hubToken string, updateToken bool) protocol.NodeInfo {
	info.Online = true
	info.LastSeen = time.Now().UTC()
	if updateToken {
		info.HasHubToken = hubToken != ""
	}

	h.mu.Lock()
	entry, exists := h.nodes[info.ID]
	if !exists {
		entry = &nodeEntry{conn: ac}
		h.nodes[info.ID] = entry
	}
	if entry.conn != nil && entry.conn != ac {
		existing := entry.info
		h.mu.Unlock()
		return existing
	}
	if !updateToken {
		info.HasHubToken = entry.hubToken != ""
	} else {
		entry.hubToken = hubToken
	}

	// Preserve server-managed tunnel fields and persisted access mode when agent omits it.
	info.TunnelPort = entry.info.TunnelPort
	info.TunnelConnected = entry.info.TunnelConnected
	if h.tunnels.Enabled() {
		if port, connected := h.tunnels.GetNodeState(info.ID); port > 0 {
			info.TunnelPort = port
			info.TunnelConnected = connected
		}
	}
	if info.AccessMode == "" {
		if entry.info.AccessMode != "" {
			info.AccessMode = entry.info.AccessMode
		} else if h.tunnels.Enabled() {
			info.AccessMode = protocol.AccessTunnel
		} else {
			info.AccessMode = protocol.AccessDirectLAN
		}
	}

	prev := entry.info
	configChanged := prev.Status != info.Status ||
		prev.Name != info.Name ||
		prev.AccessMode != info.AccessMode ||
		prev.HubPort != info.HubPort ||
		prev.ProxyPort != info.ProxyPort ||
		prev.ProxyHost != info.ProxyHost ||
		prev.WorkDir != info.WorkDir ||
		prev.AutoStart != info.AutoStart ||
		prev.AutoRestart != info.AutoRestart ||
		prev.TunnelPort != info.TunnelPort

	entry.info = info
	var snapshot []protocol.NodeInfo
	if configChanged {
		snapshot = h.listNodesLocked()
	}
	h.mu.Unlock()

	if snapshot != nil {
		h.persistAsync(snapshot)
	}
	h.broadcastUI(protocol.UIEvent{
		Type:   protocol.EventNodeUpdated,
		NodeID: info.ID,
		Node:   &info,
	})
	return info
}

func (h *Hub) handleTunnelState(nodeID string, tunnelPort int, connected bool) {
	h.mu.Lock()
	entry, ok := h.nodes[nodeID]
	if !ok {
		h.mu.Unlock()
		return
	}
	portChanged := entry.info.TunnelPort != tunnelPort
	stateChanged := entry.info.TunnelConnected != connected
	entry.info.TunnelPort = tunnelPort
	entry.info.TunnelConnected = connected
	infoCopy := entry.info
	var snapshot []protocol.NodeInfo
	if portChanged {
		snapshot = h.listNodesLocked()
	}
	h.mu.Unlock()

	if snapshot != nil {
		h.persistAsync(snapshot)
	}
	if portChanged || stateChanged {
		h.broadcastUI(protocol.UIEvent{
			Type:   protocol.EventNodeUpdated,
			NodeID: nodeID,
			Node:   &infoCopy,
		})
	}
}

func (h *Hub) markOffline(nodeID string, ac *agentConn) {
	h.mu.Lock()
	entry, ok := h.nodes[nodeID]
	if !ok || entry.conn != ac {
		h.mu.Unlock()
		return
	}
	entry.conn = nil
	entry.hubToken = ""
	entry.info.Online = false
	entry.info.HasHubToken = false
	entry.info.TunnelConnected = false
	entry.info.LastSeen = time.Now().UTC()
	infoCopy := entry.info
	snapshot := h.listNodesLocked()
	h.mu.Unlock()

	log.Printf("[server] agent disconnected: %s (%s)", infoCopy.Name, nodeID)
	h.persistAsync(snapshot)
	h.RecordAudit(AuditLogEntry{
		Actor:    "agent",
		Action:   "node.offline",
		NodeID:   nodeID,
		NodeName: infoCopy.Name,
		OK:       true,
	})
	h.broadcastUI(protocol.UIEvent{
		Type:   protocol.EventNodeUpdated,
		NodeID: nodeID,
		Node:   &infoCopy,
	})
}

func (h *Hub) appendLog(nodeID string, entry protocol.LogEntry) {
	h.mu.Lock()
	node, ok := h.nodes[nodeID]
	if ok {
		if len(node.logs) >= 500 {
			copy(node.logs, node.logs[1:])
			node.logs[len(node.logs)-1] = entry
		} else {
			node.logs = append(node.logs, entry)
		}
	}
	h.mu.Unlock()

	h.broadcastUI(protocol.UIEvent{
		Type:   protocol.EventNodeLog,
		NodeID: nodeID,
		Log:    &entry,
	})
}

func (h *Hub) broadcastUI(ev protocol.UIEvent) {
	h.mu.RLock()
	subs := make([]*uiClient, 0, len(h.uiSubs))
	for c := range h.uiSubs {
		subs = append(subs, c)
	}
	h.mu.RUnlock()

	for _, c := range subs {
		if err := c.send(ev); err != nil {
			h.mu.Lock()
			delete(h.uiSubs, c)
			h.mu.Unlock()
			_ = c.conn.Close()
		}
	}
}

func (h *Hub) persistAsync(snapshot []protocol.NodeInfo) {
	if h.store == nil {
		return
	}
	h.persistSchedMu.Lock()
	h.persistInFlight++
	h.persistSchedMu.Unlock()

	go func() {
		defer func() {
			h.persistSchedMu.Lock()
			h.persistInFlight--
			if h.persistInFlight == 0 && h.persistCond != nil {
				h.persistCond.Broadcast()
			}
			h.persistSchedMu.Unlock()
		}()
		h.persistMu.Lock()
		defer h.persistMu.Unlock()
		if err := h.store.SaveAll(snapshot); err != nil {
			log.Printf("[server] persist nodes failed: %v", err)
		}
	}()
}

// WaitPersisted blocks until all in-flight asynchronous node store writes finish.
func (h *Hub) WaitPersisted() {
	h.persistSchedMu.Lock()
	for h.persistInFlight > 0 {
		h.persistCond.Wait()
	}
	h.persistSchedMu.Unlock()
}

func newRequestID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
