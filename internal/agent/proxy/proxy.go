package proxy

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// ProxyAuthPath is the one-time ticket verification endpoint on the reverse proxy.
	ProxyAuthPath = "/_agyhub/auth"

	proxySessionCookieName = "agyhub_proxy_session"
	proxyTicketTTL         = 60 * time.Second
	proxySessionTTL        = 4 * time.Hour
	maxPendingProxyTickets = 256
)

// LANProxy exposes a local agy --hub (bound to 127.0.0.1:<hubPort>) over HTTP/WebSocket
// reverse proxy, rewriting Host and Origin headers and requiring a one-time ticket
// exchange before forwarding any traffic.
type LANProxy struct {
	mu       sync.Mutex
	bind     string
	port     int
	hubPort  atomic.Int64
	srv      *http.Server
	ln       net.Listener
	secret   []byte
	ticketMu sync.Mutex
	tickets  map[string]time.Time
}

// New creates a LANProxy configured to listen on bind:port and forward to 127.0.0.1:hubPort.
func New(bind string, port, hubPort int) *LANProxy {
	if bind == "" {
		bind = "127.0.0.1"
	}
	if hubPort <= 0 {
		hubPort = 18318
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		sum := sha256.Sum256([]byte(fmt.Sprintf("agyhub-proxy-%d-%d", time.Now().UnixNano(), hubPort)))
		secret = sum[:]
	}
	p := &LANProxy{
		bind:    bind,
		port:    port,
		secret:  secret,
		tickets: make(map[string]time.Time),
	}
	p.hubPort.Store(int64(hubPort))
	return p
}

// IssueTicket generates a single-use short-lived ticket for authenticating a browser session
// via ProxyAuthPath before any HTTP or WebSocket traffic is forwarded upstream.
func (p *LANProxy) IssueTicket() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	ticket := hex.EncodeToString(buf)
	now := time.Now()

	p.ticketMu.Lock()
	for k, exp := range p.tickets {
		if now.After(exp) {
			delete(p.tickets, k)
		}
	}
	if len(p.tickets) >= maxPendingProxyTickets {
		var oldestKey string
		var oldestExp time.Time
		for k, exp := range p.tickets {
			if oldestKey == "" || exp.Before(oldestExp) {
				oldestKey = k
				oldestExp = exp
			}
		}
		if oldestKey != "" {
			delete(p.tickets, oldestKey)
		}
	}
	p.tickets[ticket] = now.Add(proxyTicketTTL)
	p.ticketMu.Unlock()

	return ticket, nil
}

// SetHubPort updates the upstream local agy --hub port dynamically.
func (p *LANProxy) SetHubPort(hubPort int) {
	if hubPort > 0 {
		p.hubPort.Store(int64(hubPort))
	}
}

// ListenPort returns the actual TCP port the proxy is listening on (useful when started with port 0).
func (p *LANProxy) ListenPort() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ln != nil {
		if addr, ok := p.ln.Addr().(*net.TCPAddr); ok {
			return addr.Port
		}
	}
	return p.port
}

// Start begins serving HTTP/WebSocket traffic in a background goroutine.
func (p *LANProxy) Start() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.srv != nil {
		return nil
	}
	return p.startLocked()
}

func (p *LANProxy) newReverseProxy() *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		FlushInterval: -1,
		Director: func(req *http.Request) {
			targetPort := p.hubPort.Load()
			targetHost := fmt.Sprintf("127.0.0.1:%d", targetPort)
			localOriginHost := fmt.Sprintf("localhost:%d", targetPort)

			req.URL.Scheme = "http"
			req.URL.Host = targetHost
			req.Host = localOriginHost

			if origin := req.Header.Get("Origin"); origin != "" {
				if parsed, err := url.Parse(origin); err == nil {
					scheme := parsed.Scheme
					if scheme == "" {
						scheme = "http"
					}
					req.Header.Set("Origin", fmt.Sprintf("%s://%s", scheme, localOriginHost))
				}
			}
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = fmt.Fprintf(w, "AgyHub proxy: local agy hub is unreachable (%v). Make sure agy --hub is running.", err)
		},
	}
}

func (p *LANProxy) handler() http.Handler {
	rp := p.newReverseProxy()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isAllowedProxyOrigin(r) {
			http.Error(w, "cross-origin request blocked by AgyHub proxy", http.StatusForbidden)
			return
		}
		if r.URL.Path == ProxyAuthPath {
			p.handleAuth(w, r)
			return
		}
		if !p.isAuthenticated(r) {
			w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
			w.Header().Set("Pragma", "no-cache")
			http.Error(w, "AgyHub proxy: authentication required. Open this node from the AgyHub console.", http.StatusUnauthorized)
			return
		}
		stripProxySessionCookie(r)
		rp.ServeHTTP(w, r)
	})
}

func (p *LANProxy) handleAuth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ticket := strings.TrimSpace(r.URL.Query().Get("ticket"))
	if !p.consumeTicket(ticket) {
		http.Error(w, "AgyHub proxy: invalid or expired one-time ticket.", http.StatusUnauthorized)
		return
	}
	p.issueSessionCookie(w, r)
	http.Redirect(w, r, "/", http.StatusFound)
}

func (p *LANProxy) consumeTicket(ticket string) bool {
	if ticket == "" {
		return false
	}
	now := time.Now()
	p.ticketMu.Lock()
	exp, ok := p.tickets[ticket]
	if ok {
		delete(p.tickets, ticket)
	}
	p.ticketMu.Unlock()
	return ok && !now.After(exp)
}

func (p *LANProxy) issueSessionCookie(w http.ResponseWriter, r *http.Request) {
	exp := time.Now().Add(proxySessionTTL).Unix()
	nonceBytes := make([]byte, 8)
	_, _ = rand.Read(nonceBytes)
	payload := strconv.FormatInt(exp, 10) + "." + hex.EncodeToString(nonceBytes)
	sig := p.sign(payload)
	val := base64.RawURLEncoding.EncodeToString([]byte(payload + "." + sig))

	http.SetCookie(w, &http.Cookie{
		Name:     proxySessionCookieName,
		Value:    val,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https"),
		MaxAge:   int(proxySessionTTL.Seconds()),
	})
}

func (p *LANProxy) isAuthenticated(r *http.Request) bool {
	cookie, err := r.Cookie(proxySessionCookieName)
	if err != nil || cookie.Value == "" {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	if err != nil {
		return false
	}
	parts := strings.Split(string(raw), ".")
	if len(parts) != 3 {
		return false
	}
	expUnix, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || time.Now().Unix() > expUnix {
		return false
	}
	payload := parts[0] + "." + parts[1]
	expected := p.sign(payload)
	return hmac.Equal([]byte(parts[2]), []byte(expected))
}

func (p *LANProxy) sign(payload string) string {
	mac := hmac.New(sha256.New, p.secret)
	_, _ = mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}

func stripProxySessionCookie(r *http.Request) {
	cookies := r.Cookies()
	if len(cookies) == 0 {
		return
	}
	kept := make([]string, 0, len(cookies))
	removed := false
	for _, c := range cookies {
		if c.Name == proxySessionCookieName {
			removed = true
			continue
		}
		kept = append(kept, c.Name+"="+c.Value)
	}
	if !removed {
		return
	}
	if len(kept) == 0 {
		r.Header.Del("Cookie")
		return
	}
	r.Header.Set("Cookie", strings.Join(kept, "; "))
}

func isAllowedProxyOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	if strings.EqualFold(origin, "null") {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	if isLoopbackRemoteAddr(r.RemoteAddr) {
		if fwdHost := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); fwdHost != "" && strings.EqualFold(u.Host, fwdHost) {
			return true
		}
	}
	return false
}

func isLoopbackRemoteAddr(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// ServeListener serves HTTP and WebSocket reverse-proxy traffic over an arbitrary
// net.Listener (such as a yamux.Session) until ln closes or ctx is cancelled.
func (p *LANProxy) ServeListener(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{
		Handler:           p.handler(),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = srv.Shutdown(shutdownCtx)
			cancel()
		case <-done:
		}
	}()
	err := srv.Serve(ln)
	close(done)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (p *LANProxy) startLocked() error {
	addr := net.JoinHostPort(p.bind, fmt.Sprintf("%d", p.port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen lan proxy %s: %w", addr, err)
	}

	srv := &http.Server{
		Handler:           p.handler(),
		ReadHeaderTimeout: 15 * time.Second,
	}

	p.ln = ln
	p.srv = srv

	go func() {
		_ = srv.Serve(ln)
	}()
	return nil
}

// Stop gracefully shuts down the proxy HTTP server.
func (p *LANProxy) Stop(ctx context.Context) error {
	p.mu.Lock()
	srv := p.srv
	p.srv = nil
	p.ln = nil
	p.mu.Unlock()

	if srv == nil {
		return nil
	}
	return srv.Shutdown(ctx)
}

// Reconfigure updates proxy listen port and/or target hub port, restarting listener if port changed.
func (p *LANProxy) Reconfigure(ctx context.Context, newProxyPort, newHubPort int) error {
	p.SetHubPort(newHubPort)
	if newProxyPort <= 0 {
		return nil
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if newProxyPort == p.port && p.srv != nil {
		return nil
	}

	if p.srv != nil {
		_ = p.srv.Shutdown(ctx)
		p.srv = nil
		p.ln = nil
	}
	p.port = newProxyPort
	return p.startLocked()
}

// DetectLocalIP returns the preferred non-loopback IPv4 address for advertising
// this host's LAN proxy URL to the AgyHub server.
func DetectLocalIP() string {
	// First try dialing a UDP socket (no packets sent) to find the primary outbound interface IP.
	if conn, err := net.DialTimeout("udp4", "8.8.8.8:80", 300*time.Millisecond); err == nil {
		defer conn.Close()
		if udpAddr, ok := conn.LocalAddr().(*net.UDPAddr); ok && udpAddr.IP != nil && !udpAddr.IP.IsLoopback() {
			if ip4 := udpAddr.IP.To4(); ip4 != nil {
				return ip4.String()
			}
		}
	}

	ifaces, err := net.Interfaces()
	if err != nil {
		return "127.0.0.1"
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		nameLower := strings.ToLower(iface.Name)
		if strings.Contains(nameLower, "vethernet") || strings.Contains(nameLower, "docker") || strings.Contains(nameLower, "wsl") {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipNet, ok := a.(*net.IPNet); ok && ipNet.IP != nil && !ipNet.IP.IsLoopback() {
				if ip4 := ipNet.IP.To4(); ip4 != nil && !ip4.IsLinkLocalUnicast() {
					return ip4.String()
				}
			}
		}
	}
	return "127.0.0.1"
}
