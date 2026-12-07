package proxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// LANProxy exposes a local agy --hub (bound to 127.0.0.1:<hubPort>) over a LAN-reachable
// bind address, rewriting Host and Origin headers so WebSocket and SPA requests succeed.
type LANProxy struct {
	mu      sync.Mutex
	bind    string
	port    int
	hubPort atomic.Int64
	srv     *http.Server
	ln      net.Listener
}

// New creates a LANProxy configured to listen on bind:port and forward to 127.0.0.1:hubPort.
func New(bind string, port, hubPort int) *LANProxy {
	if bind == "" {
		bind = "0.0.0.0"
	}
	if hubPort <= 0 {
		hubPort = 18318
	}
	p := &LANProxy{
		bind: bind,
		port: port,
	}
	p.hubPort.Store(int64(hubPort))
	return p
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

// ServeListener serves HTTP and WebSocket reverse-proxy traffic over an arbitrary
// net.Listener (such as a yamux.Session) until ln closes or ctx is cancelled.
func (p *LANProxy) ServeListener(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{
		Handler:           p.newReverseProxy(),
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
		Handler:           p.newReverseProxy(),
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
