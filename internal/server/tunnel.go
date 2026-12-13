package server

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"sync"

	"github.com/gorilla/websocket"
	"github.com/hashicorp/yamux"

	"agyhub/internal/protocol"
	"agyhub/internal/tunnel"
)

// TunnelConfig configures the Server's per-node yamux reverse tunnel gateway.
type TunnelConfig struct {
	Enabled      bool
	Bind         string
	PortStart    int
	PortEnd      int
	PublicHost   string
	PublicScheme string
}

type nodeTunnel struct {
	nodeID   string
	port     int
	listener net.Listener
	session  *yamux.Session
}

// TunnelManager manages persistent per-node TCP gateway ports backed by
// Agent-initiated yamux reverse tunnel sessions.
type TunnelManager struct {
	cfg           TunnelConfig
	onStateChange func(nodeID string, tunnelPort int, connected bool)

	mu        sync.Mutex
	closed    bool
	nodes     map[string]*nodeTunnel
	usedPorts map[int]string
}

// NewTunnelManager creates a TunnelManager with the given port range and state callback.
func NewTunnelManager(cfg TunnelConfig, onStateChange func(nodeID string, tunnelPort int, connected bool)) *TunnelManager {
	if cfg.Bind == "" {
		cfg.Bind = "127.0.0.1"
	}
	if cfg.PortStart < 0 {
		cfg.PortStart = 19001
	}
	if cfg.PortEnd < cfg.PortStart {
		cfg.PortEnd = cfg.PortStart + 998
	}
	return &TunnelManager{
		cfg:           cfg,
		onStateChange: onStateChange,
		nodes:         make(map[string]*nodeTunnel),
		usedPorts:     make(map[int]string),
	}
}

// Enabled reports whether reverse tunnel gateway support is active.
func (m *TunnelManager) Enabled() bool {
	return m != nil && m.cfg.Enabled
}

// PublicHost returns the explicitly configured tunnel host override, if any.
func (m *TunnelManager) PublicHost() string {
	if m == nil {
		return ""
	}
	return m.cfg.PublicHost
}

// PublicScheme returns the configured tunnel URL scheme ("http" or "https"), if any.
func (m *TunnelManager) PublicScheme() string {
	if m == nil {
		return ""
	}
	return m.cfg.PublicScheme
}

// InitFromNodes restores previously assigned tunnel ports and starts listeners for known nodes.
func (m *TunnelManager) InitFromNodes(nodes []protocol.NodeInfo) {
	if !m.Enabled() {
		return
	}
	for _, n := range nodes {
		if n.TunnelPort > 0 {
			if _, err := m.EnsureNodePort(n.ID, n.TunnelPort); err != nil {
				log.Printf("[tunnel] warning: failed to restore port %d for node %s: %v", n.TunnelPort, n.ID, err)
			}
		}
	}
}

// EnsureNodePort guarantees a persistent TCP gateway port and active listener for nodeID.
func (m *TunnelManager) EnsureNodePort(nodeID string, preferredPort int) (int, error) {
	if !m.Enabled() {
		return 0, errors.New("tunnel gateway is disabled")
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return 0, errors.New("tunnel manager closed")
	}
	if nt, ok := m.nodes[nodeID]; ok && nt.listener != nil && nt.port > 0 {
		port := nt.port
		m.mu.Unlock()
		return port, nil
	}

	var ln net.Listener
	var boundPort int
	var err error

	// Try preferred port first if it is unassigned or already assigned to this node.
	if preferredPort > 0 {
		owner, taken := m.usedPorts[preferredPort]
		if !taken || owner == nodeID {
			ln, err = net.Listen("tcp", net.JoinHostPort(m.cfg.Bind, fmt.Sprintf("%d", preferredPort)))
			if err == nil {
				boundPort = preferredPort
			}
		}
	}

	// Otherwise scan the configured range (or allocate ephemeral port if PortStart == 0).
	if ln == nil {
		if m.cfg.PortStart == 0 {
			ln, err = net.Listen("tcp", net.JoinHostPort(m.cfg.Bind, "0"))
			if err == nil {
				if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok {
					boundPort = tcpAddr.Port
				}
			}
		} else {
			for p := m.cfg.PortStart; p <= m.cfg.PortEnd; p++ {
				if owner, taken := m.usedPorts[p]; taken && owner != nodeID {
					continue
				}
				candidate, lerr := net.Listen("tcp", net.JoinHostPort(m.cfg.Bind, fmt.Sprintf("%d", p)))
				if lerr != nil {
					err = lerr
					continue
				}
				ln = candidate
				boundPort = p
				err = nil
				break
			}
		}
	}

	if ln == nil || boundPort <= 0 {
		m.mu.Unlock()
		if err != nil {
			return 0, fmt.Errorf("allocate tunnel port for %s: %w", nodeID, err)
		}
		return 0, fmt.Errorf("no available tunnel port in range %d-%d", m.cfg.PortStart, m.cfg.PortEnd)
	}

	nt, ok := m.nodes[nodeID]
	if !ok {
		nt = &nodeTunnel{nodeID: nodeID}
		m.nodes[nodeID] = nt
	}
	if nt.port > 0 && nt.port != boundPort {
		delete(m.usedPorts, nt.port)
	}
	nt.port = boundPort
	nt.listener = ln
	m.usedPorts[boundPort] = nodeID
	m.mu.Unlock()

	log.Printf("[tunnel] listening on %s:%d for node %s", m.cfg.Bind, boundPort, nodeID)
	go m.acceptLoop(nodeID, ln)
	return boundPort, nil
}

// ServeAgentTunnel upgrades an Agent WebSocket connection on /ws/tunnel and binds it
// as the active yamux reverse tunnel session for nodeID.
func (m *TunnelManager) ServeAgentTunnel(w http.ResponseWriter, r *http.Request, upgrader websocket.Upgrader, nodeID string, preferredPort ...int) {
	if !m.Enabled() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "tunnel gateway disabled"})
		return
	}
	if nodeID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing nodeId"})
		return
	}
	wsConn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	sess, err := yamux.Client(tunnel.WrapWSConn(wsConn), tunnel.DefaultYamuxConfig())
	if err != nil {
		_ = wsConn.Close()
		log.Printf("[tunnel] yamux init failed for %s: %v", nodeID, err)
		return
	}

	pref := 0
	if len(preferredPort) > 0 {
		pref = preferredPort[0]
	}
	port, err := m.EnsureNodePort(nodeID, pref)
	if err != nil {
		_ = sess.Close()
		log.Printf("[tunnel] port alloc failed for %s: %v", nodeID, err)
		return
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		_ = sess.Close()
		return
	}
	nt := m.nodes[nodeID]
	oldSess := nt.session
	nt.session = sess
	m.mu.Unlock()

	if oldSess != nil && oldSess != sess {
		_ = oldSess.Close()
	}

	log.Printf("[tunnel] session connected: node=%s port=%d", nodeID, port)
	if m.onStateChange != nil {
		m.onStateChange(nodeID, port, true)
	}

	// Block until the yamux session closes (EOF, keepalive failure, or replaced).
	<-sess.CloseChan()
	_ = sess.Close()

	m.mu.Lock()
	stillCurrent := false
	if cur, ok := m.nodes[nodeID]; ok && cur.session == sess {
		cur.session = nil
		stillCurrent = true
	}
	m.mu.Unlock()

	if stillCurrent {
		log.Printf("[tunnel] session disconnected: node=%s port=%d", nodeID, port)
		if m.onStateChange != nil {
			m.onStateChange(nodeID, port, false)
		}
	}
}

// GetNodeState returns the node's assigned tunnel port and whether a yamux session is currently active.
func (m *TunnelManager) GetNodeState(nodeID string) (int, bool) {
	if m == nil {
		return 0, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	nt, ok := m.nodes[nodeID]
	if !ok {
		return 0, false
	}
	connected := nt.session != nil && !nt.session.IsClosed()
	return nt.port, connected
}

// ReleaseNode closes the node's tunnel listener and session and frees its port reservation.
func (m *TunnelManager) ReleaseNode(nodeID string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	nt, ok := m.nodes[nodeID]
	if !ok {
		m.mu.Unlock()
		return
	}
	delete(m.nodes, nodeID)
	if nt.port > 0 {
		delete(m.usedPorts, nt.port)
	}
	ln := nt.listener
	sess := nt.session
	m.mu.Unlock()

	if sess != nil {
		_ = sess.Close()
	}
	if ln != nil {
		_ = ln.Close()
	}
}

// Close shuts down all tunnel listeners and active yamux sessions.
func (m *TunnelManager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	listeners := make([]net.Listener, 0, len(m.nodes))
	sessions := make([]*yamux.Session, 0, len(m.nodes))
	for _, nt := range m.nodes {
		if nt.listener != nil {
			listeners = append(listeners, nt.listener)
		}
		if nt.session != nil {
			sessions = append(sessions, nt.session)
		}
	}
	m.nodes = make(map[string]*nodeTunnel)
	m.usedPorts = make(map[int]string)
	m.mu.Unlock()

	for _, s := range sessions {
		_ = s.Close()
	}
	for _, ln := range listeners {
		_ = ln.Close()
	}
}

func (m *TunnelManager) acceptLoop(nodeID string, ln net.Listener) {
	for {
		tcpConn, err := ln.Accept()
		if err != nil {
			return
		}
		go m.handleTCPConn(nodeID, tcpConn)
	}
}

func (m *TunnelManager) handleTCPConn(nodeID string, tcpConn net.Conn) {
	m.mu.Lock()
	var sess *yamux.Session
	if nt, ok := m.nodes[nodeID]; ok {
		sess = nt.session
	}
	m.mu.Unlock()

	if sess == nil || sess.IsClosed() {
		writeTunnelError(tcpConn, "AgyHub tunnel: agent is offline or reverse tunnel is not connected.")
		_ = tcpConn.Close()
		return
	}

	stream, err := sess.Open()
	if err != nil {
		writeTunnelError(tcpConn, fmt.Sprintf("AgyHub tunnel: failed to open multiplexed stream (%v).", err))
		_ = tcpConn.Close()
		return
	}

	bridgeConns(tcpConn, stream)
}

func bridgeConns(a, b net.Conn) {
	errCh := make(chan error, 2)
	go func() {
		_, err := io.Copy(b, a)
		errCh <- err
	}()
	go func() {
		_, err := io.Copy(a, b)
		errCh <- err
	}()
	<-errCh
	_ = a.Close()
	_ = b.Close()
	<-errCh
}

func writeTunnelError(conn net.Conn, msg string) {
	body := msg + "\n"
	resp := fmt.Sprintf(
		"HTTP/1.1 502 Bad Gateway\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s",
		len(body), body,
	)
	_, _ = io.WriteString(conn, resp)
}
