package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookieName = "agyhub_session"
	sessionTTL        = 7 * 24 * time.Hour

	maxLoginFailures   = 5
	loginWindow        = 1 * time.Minute
	loginBlockDuration = 1 * time.Minute
	maxRateLimitIPs    = 1024
)

type loginAttempt struct {
	failures    int
	windowStart time.Time
	blockedTill time.Time
}

// AuthManager handles Agent Bearer token validation, UI session cookie signing,
// and per-IP login rate limiting.
type AuthManager struct {
	agentToken string
	password   string
	secret     []byte

	loginMu       sync.Mutex
	loginAttempts map[string]*loginAttempt
}

// NewAuthManager initializes authentication settings. When password is empty,
// Web UI authentication is disabled (open access).
func NewAuthManager(agentToken, password string) *AuthManager {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		// Fallback deterministic derivation if system entropy fails unexpectedly.
		sum := sha256.Sum256([]byte(agentToken + "|" + password + "|agyhub"))
		secret = sum[:]
	}
	return &AuthManager{
		agentToken:    agentToken,
		password:      password,
		secret:        secret,
		loginAttempts: make(map[string]*loginAttempt),
	}
}

// CheckLoginAllowed returns whether ip is permitted to attempt login and, if blocked,
// the remaining cooldown duration.
func (a *AuthManager) CheckLoginAllowed(ip string) (bool, time.Duration) {
	if ip == "" {
		return true, 0
	}
	now := time.Now()
	a.loginMu.Lock()
	defer a.loginMu.Unlock()
	rec, ok := a.loginAttempts[ip]
	if !ok {
		return true, 0
	}
	if now.Before(rec.blockedTill) {
		return false, rec.blockedTill.Sub(now)
	}
	if now.Sub(rec.windowStart) > loginWindow {
		delete(a.loginAttempts, ip)
	}
	return true, 0
}

// RecordLoginFailure increments the failed login count for ip and blocks further attempts
// once maxLoginFailures is reached within loginWindow.
func (a *AuthManager) RecordLoginFailure(ip string) {
	if ip == "" {
		return
	}
	now := time.Now()
	a.loginMu.Lock()
	defer a.loginMu.Unlock()

	if len(a.loginAttempts) >= maxRateLimitIPs {
		for k, v := range a.loginAttempts {
			if now.After(v.blockedTill) && now.Sub(v.windowStart) > loginWindow {
				delete(a.loginAttempts, k)
			}
		}
		if len(a.loginAttempts) >= maxRateLimitIPs {
			for k := range a.loginAttempts {
				delete(a.loginAttempts, k)
				break
			}
		}
	}

	rec, ok := a.loginAttempts[ip]
	if !ok || now.Sub(rec.windowStart) > loginWindow {
		rec = &loginAttempt{windowStart: now}
		a.loginAttempts[ip] = rec
	}
	rec.failures++
	if rec.failures >= maxLoginFailures {
		rec.blockedTill = now.Add(loginBlockDuration)
	}
}

// ResetLoginAttempts clears recorded login failures for ip after a successful login.
func (a *AuthManager) ResetLoginAttempts(ip string) {
	if ip == "" {
		return
	}
	a.loginMu.Lock()
	delete(a.loginAttempts, ip)
	a.loginMu.Unlock()
}

// UIAuthRequired returns true when a Web UI password is configured.
func (a *AuthManager) UIAuthRequired() bool {
	return a.password != ""
}

// ValidateAgentRequest verifies the Bearer token on /ws/agent.
func (a *AuthManager) ValidateAgentRequest(r *http.Request) bool {
	if a.agentToken == "" {
		return true
	}
	authz := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(authz) < 7 || !strings.EqualFold(authz[:7], "Bearer ") {
		return false
	}
	provided := strings.TrimSpace(authz[7:])
	return subtle.ConstantTimeCompare([]byte(provided), []byte(a.agentToken)) == 1
}

// VerifyPassword checks the user-submitted UI password in constant time.
func (a *AuthManager) VerifyPassword(password string) bool {
	if a.password == "" {
		return true
	}
	return subtle.ConstantTimeCompare([]byte(password), []byte(a.password)) == 1
}

// IssueSessionCookie signs a session token and sets the HttpOnly cookie on w.
func (a *AuthManager) IssueSessionCookie(w http.ResponseWriter, r *http.Request) {
	exp := time.Now().Add(sessionTTL).Unix()
	nonceBytes := make([]byte, 8)
	_, _ = rand.Read(nonceBytes)
	payload := strconv.FormatInt(exp, 10) + "." + hex.EncodeToString(nonceBytes)
	sig := a.sign(payload)
	val := base64.RawURLEncoding.EncodeToString([]byte(payload + "." + sig))

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    val,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
		MaxAge:   int(sessionTTL.Seconds()),
	})
}

// ClearSessionCookie expires the AgyHub session cookie.
func (a *AuthManager) ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// IsUIAuthenticated reports whether the request holds a valid session cookie
// (or if UI password auth is disabled).
func (a *AuthManager) IsUIAuthenticated(r *http.Request) bool {
	if !a.UIAuthRequired() {
		return true
	}
	cookie, err := r.Cookie(sessionCookieName)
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
	expected := a.sign(payload)
	return hmac.Equal([]byte(parts[2]), []byte(expected))
}

// RequireUIAuth wraps an HTTP handler to enforce UI authentication when configured.
func (a *AuthManager) RequireUIAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.IsUIAuthenticated(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error": "authentication required",
			})
			return
		}
		next(w, r)
	}
}

func (a *AuthManager) sign(payload string) string {
	mac := hmac.New(sha256.New, a.secret)
	_, _ = mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}
