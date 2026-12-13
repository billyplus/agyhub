package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"agyhub/internal/config"
	"agyhub/internal/protocol"
)

const (
	maxLoginBodyBytes = 4 << 10 // 4 KiB
	maxAPIBodyBytes   = 1 << 20 // 1 MiB
)

// ServerInfo exposes runtime metadata to the Web UI (e.g. for building Add Node commands).
type ServerInfo struct {
	Version       string `json:"version"`
	AgentToken    string `json:"agentToken,omitempty"`
	Mode          string `json:"mode"`
	TunnelEnabled bool   `json:"tunnelEnabled"`
}

// NewHandler creates the root HTTP mux serving REST APIs, WebSocket endpoints,
// and the embedded React Web UI (with SPA history fallback).
func NewHandler(hub *Hub, auth *AuthManager, info ServerInfo, uiFS fs.FS) http.Handler {
	mux := http.NewServeMux()
	agentUpgrader := websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return true },
	}
	uiUpgrader := websocket.Upgrader{
		CheckOrigin: isAllowedUIWSOrigin,
	}

	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"version": config.Version,
		})
	})

	mux.HandleFunc("GET /api/auth/me", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"authRequired":  auth.UIAuthRequired(),
			"authenticated": auth.IsUIAuthenticated(r),
		})
	})

	mux.HandleFunc("POST /api/auth/login", func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r)
		if allowed, retryAfter := auth.CheckLoginAllowed(ip); !allowed {
			secs := int(retryAfter.Seconds()) + 1
			if secs < 1 {
				secs = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(secs))
			hub.RecordAudit(AuditLogEntry{
				Actor:  ip,
				Action: "auth.login",
				OK:     false,
				Detail: "rate limited",
			})
			writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "too many failed login attempts, please try again later"})
			return
		}
		var body struct {
			Password string `json:"password"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxLoginBodyBytes)
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
			return
		}
		if !auth.VerifyPassword(body.Password) {
			auth.RecordLoginFailure(ip)
			hub.RecordAudit(AuditLogEntry{
				Actor:  ip,
				Action: "auth.login",
				OK:     false,
				Detail: "invalid password",
			})
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid password"})
			return
		}
		auth.ResetLoginAttempts(ip)
		auth.IssueSessionCookie(w, r)
		hub.RecordAudit(AuditLogEntry{
			Actor:  ip,
			Action: "auth.login",
			OK:     true,
		})
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})

	mux.HandleFunc("POST /api/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		auth.ClearSessionCookie(w)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})

	mux.HandleFunc("GET /api/info", auth.RequireUIAuth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, info)
	}))

	mux.HandleFunc("GET /api/nodes", auth.RequireUIAuth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"nodes": hub.ListNodes(),
		})
	}))

	mux.HandleFunc("POST /api/nodes/batch", auth.RequireUIAuth(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Action  string   `json:"action"`
			NodeIDs []string `json:"nodeIds"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
			return
		}
		switch body.Action {
		case protocol.ActionStart, protocol.ActionStop, protocol.ActionRestart, protocol.ActionUpdate:
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unsupported batch action"})
			return
		}
		timeout := 30 * time.Second
		if body.Action == protocol.ActionUpdate {
			timeout = 5 * time.Minute
		}
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		results := hub.BatchCommand(ctx, body.Action, body.NodeIDs)
		okCount := 0
		for _, res := range results {
			if res.OK {
				okCount++
			}
		}
		hub.RecordAudit(AuditLogEntry{
			Actor:  "ui:" + clientIP(r),
			Action: "batch." + body.Action,
			OK:     okCount == len(results),
			Detail: fmt.Sprintf("%d/%d succeeded", okCount, len(results)),
		})
		writeJSON(w, http.StatusOK, map[string]any{"results": results})
	}))

	mux.HandleFunc("POST /api/nodes/{id}/start", auth.RequireUIAuth(handleNodeAction(hub, protocol.ActionStart, 25*time.Second)))
	mux.HandleFunc("POST /api/nodes/{id}/stop", auth.RequireUIAuth(handleNodeAction(hub, protocol.ActionStop, 20*time.Second)))
	mux.HandleFunc("POST /api/nodes/{id}/restart", auth.RequireUIAuth(handleNodeAction(hub, protocol.ActionRestart, 30*time.Second)))
	mux.HandleFunc("POST /api/nodes/{id}/update", auth.RequireUIAuth(handleNodeAction(hub, protocol.ActionUpdate, 5*time.Minute)))

	openURLHandler := auth.RequireUIAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Expires", "0")

		reqScheme := "http"
		if isHTTPSRequest(r) {
			reqScheme = "https"
		}
		openURL, err := hub.GetOpenURL(r.Context(), id, r.Host, reqScheme, r.URL.Query().Get("mode"))
		if err != nil {
			hub.RecordAudit(AuditLogEntry{
				Actor:  "ui:" + clientIP(r),
				Action: "node.open_url",
				NodeID: id,
				OK:     false,
				Detail: err.Error(),
			})
			status := http.StatusBadRequest
			if errors.Is(err, ErrNodeNotFound) {
				status = http.StatusNotFound
			} else if errors.Is(err, ErrNodeOffline) || errors.Is(err, ErrNoHubToken) {
				status = http.StatusConflict
			}
			writeJSON(w, status, map[string]any{"error": err.Error()})
			return
		}
		var nodeName string
		if n, ok := hub.GetNode(id); ok {
			nodeName = n.Name
		}
		hub.RecordAudit(AuditLogEntry{
			Actor:    "ui:" + clientIP(r),
			Action:   "node.open_url",
			NodeID:   id,
			NodeName: nodeName,
			OK:       true,
		})
		writeJSON(w, http.StatusOK, map[string]any{"url": openURL})
	})
	mux.HandleFunc("GET /api/nodes/{id}/open-url", openURLHandler)
	mux.HandleFunc("POST /api/nodes/{id}/open-url", openURLHandler)

	mux.HandleFunc("GET /api/nodes/{id}/logs", auth.RequireUIAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		res, err := hub.SendCommand(ctx, id, protocol.CommandPayload{Action: protocol.ActionGetLogs})
		if err == nil && res.OK {
			writeJSON(w, http.StatusOK, map[string]any{"logs": res.Logs})
			return
		}
		if errors.Is(err, ErrNodeOffline) {
			if cached, ok := hub.GetCachedLogs(id); ok {
				writeJSON(w, http.StatusOK, map[string]any{"logs": cached, "cached": true})
				return
			}
		}
		if errors.Is(err, ErrNodeNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
			return
		}
		errMsg := "failed to fetch logs"
		if err != nil {
			errMsg = err.Error()
		} else if res.Error != "" {
			errMsg = res.Error
		}
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": errMsg})
	}))

	mux.HandleFunc("PATCH /api/nodes/{id}/config", auth.RequireUIAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		var patch protocol.NodeConfigPatch
		if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		res, err := hub.SendCommand(ctx, id, protocol.CommandPayload{
			Action: protocol.ActionUpdateConfig,
			Config: &patch,
		})
		if err != nil {
			hub.RecordAudit(AuditLogEntry{
				Actor:  "ui:" + clientIP(r),
				Action: "node.config",
				NodeID: id,
				OK:     false,
				Detail: err.Error(),
			})
			writeCommandError(w, err)
			return
		}
		nodeName := ""
		if res.Node != nil {
			nodeName = res.Node.Name
		}
		hub.RecordAudit(AuditLogEntry{
			Actor:    "ui:" + clientIP(r),
			Action:   "node.config",
			NodeID:   id,
			NodeName: nodeName,
			OK:       res.OK,
			Detail:   res.Error,
		})
		if !res.OK {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": res.Error})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "node": res.Node})
	}))

	mux.HandleFunc("GET /api/extensions", auth.RequireUIAuth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"config": hub.GetExtensionsConfig(),
		})
	}))

	mux.HandleFunc("PUT /api/extensions", auth.RequireUIAuth(func(w http.ResponseWriter, r *http.Request) {
		var body protocol.ExtensionsConfig
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
			return
		}
		updated, err := hub.UpdateExtensionsConfig(body)
		if err != nil {
			hub.RecordAudit(AuditLogEntry{
				Actor:  "ui:" + clientIP(r),
				Action: "extensions.update",
				OK:     false,
				Detail: err.Error(),
			})
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		hub.RecordAudit(AuditLogEntry{
			Actor:  "ui:" + clientIP(r),
			Action: "extensions.update",
			OK:     true,
			Detail: fmt.Sprintf("enabled=%v version=%s", updated.Enabled, updated.Version),
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"config": updated,
		})
	}))

	mux.HandleFunc("GET /api/audit", auth.RequireUIAuth(func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		nodeID := r.URL.Query().Get("nodeId")
		logs, err := hub.ListAudit(limit, nodeID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		if logs == nil {
			logs = []AuditLogEntry{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
	}))

	mux.HandleFunc("DELETE /api/nodes/{id}", auth.RequireUIAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if err := hub.RemoveOfflineNode(id); err != nil {
			status := http.StatusConflict
			if errors.Is(err, ErrNodeNotFound) {
				status = http.StatusNotFound
			}
			writeJSON(w, status, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}))

	mux.HandleFunc("/ws/agent", func(w http.ResponseWriter, r *http.Request) {
		if !auth.ValidateAgentRequest(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid agent token"})
			return
		}
		hub.ServeAgentWS(w, r, agentUpgrader)
	})

	mux.HandleFunc("/ws/tunnel", func(w http.ResponseWriter, r *http.Request) {
		if !auth.ValidateAgentRequest(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid agent token"})
			return
		}
		nodeID := strings.TrimSpace(r.URL.Query().Get("nodeId"))
		hub.ServeAgentTunnel(w, r, agentUpgrader, nodeID)
	})

	mux.HandleFunc("/ws/ui", func(w http.ResponseWriter, r *http.Request) {
		if !auth.IsUIAuthenticated(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "authentication required"})
			return
		}
		hub.ServeUIWS(w, r, uiUpgrader)
	})

	if uiFS != nil {
		mux.Handle("/", spaHandler(uiFS))
	}

	return securityHeadersMiddleware(apiGuardMiddleware(auth, mux))
}

func handleNodeAction(hub *Hub, action string, timeout time.Duration) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()

		res, err := hub.SendCommand(ctx, id, protocol.CommandPayload{Action: action})
		if err != nil {
			hub.RecordAudit(AuditLogEntry{
				Actor:  "ui:" + clientIP(r),
				Action: "node." + action,
				NodeID: id,
				OK:     false,
				Detail: err.Error(),
			})
			writeCommandError(w, err)
			return
		}
		nodeName := ""
		if res.Node != nil {
			nodeName = res.Node.Name
		}
		hub.RecordAudit(AuditLogEntry{
			Actor:    "ui:" + clientIP(r),
			Action:   "node." + action,
			NodeID:   id,
			NodeName: nodeName,
			OK:       res.OK,
			Detail:   res.Error,
		})
		if !res.OK {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": res.Error, "node": res.Node})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "node": res.Node})
	}
}

func clientIP(r *http.Request) string {
	// Only trust forwarded IP headers from a local loopback reverse proxy,
	// and take the rightmost X-Forwarded-For entry appended by that local proxy
	// so client-supplied X-Forwarded-For headers cannot bypass login rate limits.
	if isLoopbackRemoteAddr(r.RemoteAddr) {
		if fwd := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); fwd != "" {
			parts := strings.Split(fwd, ",")
			for i := len(parts) - 1; i >= 0; i-- {
				if candidate := strings.TrimSpace(parts[i]); candidate != "" {
					return candidate
				}
			}
		}
		if realIP := strings.TrimSpace(r.Header.Get("X-Real-IP")); realIP != "" {
			return realIP
		}
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

func isHTTPSRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	if r.TLS != nil {
		return true
	}
	return isLoopbackRemoteAddr(r.RemoteAddr) &&
		strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

func writeCommandError(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	if errors.Is(err, ErrNodeNotFound) {
		status = http.StatusNotFound
	} else if errors.Is(err, ErrNodeOffline) {
		status = http.StatusConflict
	} else if errors.Is(err, context.DeadlineExceeded) {
		status = http.StatusGatewayTimeout
	}
	writeJSON(w, status, map[string]any{"error": err.Error()})
}

func spaHandler(root fs.FS) http.Handler {
	fileServer := http.FileServer(http.FS(root))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cleanPath := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if cleanPath == "" || cleanPath == "." {
			cleanPath = "index.html"
		}
		if f, err := root.Open(cleanPath); err == nil {
			info, statErr := f.Stat()
			_ = f.Close()
			if statErr == nil && !info.IsDir() {
				fileServer.ServeHTTP(w, r)
				return
			}
		}

		// SPA fallback to index.html for client-side routes.
		idx, err := root.Open("index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer idx.Close()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.Copy(w, idx)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func apiGuardMiddleware(auth *AuthManager, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/health" {
			// When UI password authentication is disabled (loopback no-auth mode),
			// strictly enforce a loopback Host header to block DNS rebinding attacks.
			if auth != nil && !auth.UIAuthRequired() && !isLoopbackHostHeader(r.Host) {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden host"})
				return
			}
			if strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site") {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "cross-site request blocked"})
				return
			}
			if !isAllowedUIWSOrigin(r) {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "cross-origin request blocked"})
				return
			}
			if r.Body != nil && r.URL.Path != "/api/auth/login" {
				switch r.Method {
				case http.MethodPost, http.MethodPut, http.MethodPatch:
					r.Body = http.MaxBytesReader(w, r.Body, maxAPIBodyBytes)
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isLoopbackHostHeader(hostport string) bool {
	trimmed := strings.TrimSpace(hostport)
	if trimmed == "" {
		return false
	}
	host := trimmed
	if h, _, err := net.SplitHostPort(trimmed); err == nil {
		host = h
	} else {
		host = strings.Trim(trimmed, "[]")
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

func isAllowedUIWSOrigin(r *http.Request) bool {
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
