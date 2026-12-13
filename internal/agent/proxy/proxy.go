package proxy

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"agyhub/internal/extensions"
	"agyhub/internal/protocol"
)

const (
	// ProxyAuthPath is the one-time ticket verification endpoint on the reverse proxy.
	ProxyAuthPath = "/_agyhub/auth"
	// ProxyExtPrefix is the authenticated virtual namespace for AgyHub page extensions.
	ProxyExtPrefix = "/_agyhub/ext/"

	proxySessionCookieName   = "agyhub_proxy_session"
	controlSessionCookieName = "agyhub_session"
	proxyTicketTTL           = 60 * time.Second
	proxySessionTTL        = 4 * time.Hour
	maxPendingProxyTickets = 256
	maxInjectHTMLBytes     = 2 << 20 // 2 MiB safety cap for HTML injection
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

	extMu    sync.RWMutex
	extCfg   protocol.ExtensionsConfig
	nodeMeta extensions.NodeMeta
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
		extCfg:  protocol.DefaultExtensionsConfig(),
	}
	p.hubPort.Store(int64(hubPort))
	return p
}

// SetExtensionsConfig updates the active page extensions configuration used for HTML injection.
func (p *LANProxy) SetExtensionsConfig(cfg protocol.ExtensionsConfig) {
	normalized := protocol.NormalizeExtensionsConfig(cfg)
	p.extMu.Lock()
	p.extCfg = normalized
	p.extMu.Unlock()
}

// ExtensionsConfig returns a deep copy of the active page extensions configuration.
func (p *LANProxy) ExtensionsConfig() protocol.ExtensionsConfig {
	p.extMu.RLock()
	defer p.extMu.RUnlock()
	return p.extCfg.Clone()
}

// SetNodeMeta updates the node metadata exposed to injected page extensions.
func (p *LANProxy) SetNodeMeta(meta extensions.NodeMeta) {
	p.extMu.Lock()
	p.nodeMeta = meta
	p.extMu.Unlock()
}

func (p *LANProxy) extensionsSnapshot() (protocol.ExtensionsConfig, extensions.NodeMeta) {
	p.extMu.RLock()
	defer p.extMu.RUnlock()
	return p.extCfg.Clone(), p.nodeMeta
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

			// Ask upstream for uncompressed HTML when extension injection is active so
			// ModifyResponse can rewrite index.html without extra decompress/recompress work.
			if p.shouldPrepareHTMLInjection(req) {
				req.Header.Del("Accept-Encoding")
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			return p.maybeInjectExtensions(resp)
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
		if strings.HasPrefix(r.URL.Path, ProxyExtPrefix) {
			p.handleExtensionAsset(w, r)
			return
		}
		stripInternalCookies(r)
		rp.ServeHTTP(w, r)
	})
}

func isSafeModeRequest(r *http.Request) bool {
	if r == nil || r.URL == nil {
		return false
	}
	v := strings.TrimSpace(r.URL.Query().Get("agyhub_safe_mode"))
	return v == "1" || strings.EqualFold(v, "true")
}

func (p *LANProxy) shouldPrepareHTMLInjection(r *http.Request) bool {
	if r == nil || r.Method != http.MethodGet || isSafeModeRequest(r) {
		return false
	}
	cfg, _ := p.extensionsSnapshot()
	if !cfg.Enabled {
		return false
	}
	accept := strings.ToLower(r.Header.Get("Accept"))
	return strings.Contains(accept, "text/html") || r.URL.Path == "/" || r.URL.Path == "/index.html"
}

func (p *LANProxy) maybeInjectExtensions(resp *http.Response) error {
	if resp == nil || resp.Request == nil || resp.Body == nil {
		return nil
	}
	if resp.Request.Method != http.MethodGet || resp.StatusCode != http.StatusOK || isSafeModeRequest(resp.Request) {
		return nil
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if !strings.Contains(ct, "text/html") {
		return nil
	}
	cfg, meta := p.extensionsSnapshot()
	if !cfg.Enabled {
		return nil
	}

	enc := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding")))
	if enc != "" && enc != "identity" && enc != "gzip" {
		return nil
	}

	origBody := resp.Body
	var reader io.Reader = origBody
	var gzReader *gzip.Reader
	if enc == "gzip" {
		gr, err := gzip.NewReader(origBody)
		if err != nil {
			return nil
		}
		gzReader = gr
		reader = gr
	}

	limited, err := io.ReadAll(io.LimitReader(reader, maxInjectHTMLBytes+1))
	if err != nil {
		if gzReader != nil {
			_ = gzReader.Close()
		}
		return err
	}
	if len(limited) > maxInjectHTMLBytes {
		// Document exceeds safety cap; stream it through untouched.
		if gzReader != nil {
			resp.Body = struct {
				io.Reader
				io.Closer
			}{
				Reader: io.MultiReader(bytes.NewReader(limited), gzReader),
				Closer: closeFuncs(gzReader.Close, origBody.Close),
			}
			resp.Header.Del("Content-Encoding")
			resp.Header.Del("Content-Length")
			resp.ContentLength = -1
		} else {
			resp.Body = struct {
				io.Reader
				io.Closer
			}{
				Reader: io.MultiReader(bytes.NewReader(limited), origBody),
				Closer: origBody,
			}
		}
		return nil
	}

	if gzReader != nil {
		_ = gzReader.Close()
	}
	_ = origBody.Close()

	injected := extensions.InjectHTML(limited, cfg, meta)
	resp.Body = io.NopCloser(bytes.NewReader(injected))
	resp.ContentLength = int64(len(injected))
	resp.Header.Set("Content-Length", strconv.Itoa(len(injected)))
	resp.Header.Del("Content-Encoding")
	resp.Header.Del("ETag")
	resp.Header.Set("Cache-Control", "no-cache, no-store, must-revalidate")
	return nil
}

type multiCloser []func() error

func (mc multiCloser) Close() error {
	var firstErr error
	for _, fn := range mc {
		if err := fn(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func closeFuncs(fns ...func() error) io.Closer {
	return multiCloser(fns)
}

func (p *LANProxy) handleExtensionAsset(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	rel := strings.TrimPrefix(r.URL.Path, ProxyExtPrefix)
	if rel == "config.json" {
		cfg, meta := p.extensionsSnapshot()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		_ = json.NewEncoder(w).Encode(extensions.BootstrapPayload{
			Config: cfg,
			Node:   meta,
		})
		return
	}

	clean := strings.TrimPrefix(path.Clean("/"+rel), "/")
	if clean == "" || clean == "." || strings.Contains(clean, "..") {
		http.NotFound(w, r)
		return
	}

	fsys := extensions.AssetsFS()
	f, err := fsys.Open(clean)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}

	switch {
	case strings.HasSuffix(clean, ".js"):
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	case strings.HasSuffix(clean, ".css"):
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case strings.HasSuffix(clean, ".json"):
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("Cache-Control", "no-cache")

	if r.Method == http.MethodHead {
		w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
		w.WriteHeader(http.StatusOK)
		return
	}
	_, _ = io.Copy(w, f)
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

func (p *LANProxy) sessionCookieName() string {
	p.extMu.RLock()
	nodeID := strings.TrimSpace(p.nodeMeta.ID)
	p.extMu.RUnlock()
	if nodeID == "" {
		return proxySessionCookieName
	}
	if isSafeCookieSuffix(nodeID) {
		return proxySessionCookieName + "_" + nodeID
	}
	sum := sha256.Sum256([]byte(nodeID))
	return proxySessionCookieName + "_" + hex.EncodeToString(sum[:8])
}

func isSafeCookieSuffix(s string) bool {
	if len(s) == 0 || len(s) > 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlphaNum && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

func (p *LANProxy) issueSessionCookie(w http.ResponseWriter, r *http.Request) {
	exp := time.Now().Add(proxySessionTTL).Unix()
	nonceBytes := make([]byte, 8)
	_, _ = rand.Read(nonceBytes)
	payload := strconv.FormatInt(exp, 10) + "." + hex.EncodeToString(nonceBytes)
	sig := p.sign(payload)
	val := base64.RawURLEncoding.EncodeToString([]byte(payload + "." + sig))

	http.SetCookie(w, &http.Cookie{
		Name:     p.sessionCookieName(),
		Value:    val,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https"),
		MaxAge:   int(proxySessionTTL.Seconds()),
	})
}

func (p *LANProxy) isAuthenticated(r *http.Request) bool {
	cookie, err := r.Cookie(p.sessionCookieName())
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

func stripInternalCookies(r *http.Request) {
	cookies := r.Cookies()
	if len(cookies) == 0 {
		return
	}
	kept := make([]string, 0, len(cookies))
	removed := false
	for _, c := range cookies {
		if c.Name == controlSessionCookieName ||
			c.Name == proxySessionCookieName ||
			strings.HasPrefix(c.Name, proxySessionCookieName+"_") {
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
