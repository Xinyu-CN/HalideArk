package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Cookie and header names shared with the web client.
const (
	AccessCookie      = "lv_access_token"
	RefreshCookie     = "lv_refresh_token"
	ShareCookiePrefix = "lv_share_"
	ShareTokenHeader  = "X-Share-Token"
	authorizationHdr  = "Authorization"
	bearerPrefix      = "bearer "
)

type ctxKey struct{}

// ClaimsFromContext returns the authenticated admin claims set by RequireAdmin.
func ClaimsFromContext(ctx context.Context) (*Claims, bool) {
	c, ok := ctx.Value(ctxKey{}).(*Claims)
	return c, ok
}

// WithClaims stores claims in a context, used by tests.
func WithClaims(ctx context.Context, c *Claims) context.Context {
	return context.WithValue(ctx, ctxKey{}, c)
}

// ExtractAccessToken reads the access token from the Bearer header first, then the HttpOnly cookie.
func ExtractAccessToken(r *http.Request) string {
	if h := strings.TrimSpace(r.Header.Get(authorizationHdr)); len(h) > len(bearerPrefix) && strings.EqualFold(h[:len(bearerPrefix)], bearerPrefix) {
		return strings.TrimSpace(h[len(bearerPrefix):])
	}
	if c, err := r.Cookie(AccessCookie); err == nil {
		return c.Value
	}
	return ""
}

// ExtractRefreshToken reads a refresh token from an explicit value, then the refresh cookie.
func ExtractRefreshToken(r *http.Request, explicit string) string {
	if explicit != "" {
		return explicit
	}
	if c, err := r.Cookie(RefreshCookie); err == nil {
		return c.Value
	}
	return ""
}

// ShareCookieName returns the unlock session cookie name for a share token.
func ShareCookieName(shareToken string) string { return ShareCookiePrefix + shareToken }

// ExtractShareUnlockToken reads the share unlock token from X-Share-Token first, then the share cookie.
func ExtractShareUnlockToken(r *http.Request, shareToken string) string {
	if v := strings.TrimSpace(r.Header.Get(ShareTokenHeader)); v != "" {
		return v
	}
	if c, err := r.Cookie(ShareCookieName(shareToken)); err == nil {
		return c.Value
	}
	return ""
}

// Middleware authenticates admin requests and enforces same-origin CSRF checks on cookie mutations.
type Middleware struct {
	Tokens         *Manager
	AllowedOrigins []string
}

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func hasBearerHeader(r *http.Request) bool {
	h := strings.TrimSpace(r.Header.Get(authorizationHdr))
	return len(h) > len(bearerPrefix) && strings.EqualFold(h[:len(bearerPrefix)], bearerPrefix)
}

func (m *Middleware) isAllowedOrigin(r *http.Request, origin string) bool {
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" {
		return false
	}
	if strings.EqualFold(parsed.Host, r.Host) {
		return true
	}
	if fwdHost := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0]); fwdHost != "" {
		if strings.EqualFold(parsed.Host, fwdHost) {
			return true
		}
	}
	trimmed := strings.TrimRight(origin, "/")
	for _, allowed := range m.AllowedOrigins {
		if strings.EqualFold(strings.TrimRight(strings.TrimSpace(allowed), "/"), trimmed) {
			return true
		}
	}
	return false
}

// RequireAdmin rejects requests without a valid access token and blocks cross-site cookie mutations.
func (m *Middleware) RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		usedBearer := hasBearerHeader(r)
		if !usedBearer && isMutatingMethod(r.Method) {
			secFetch := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
			origin := strings.TrimSpace(r.Header.Get("Origin"))
			if secFetch == "cross-site" && (origin == "" || !m.isAllowedOrigin(r, origin)) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "csrf_rejected", "message": "Cross-site state-changing request rejected."})
				return
			}
			if origin != "" && !m.isAllowedOrigin(r, origin) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "csrf_rejected", "message": "Origin mismatch on state-changing request."})
				return
			}
		}
		claims, err := m.Tokens.ParseAccess(ExtractAccessToken(r))
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized", "message": "Authentication is required."})
			return
		}
		next.ServeHTTP(w, r.WithContext(WithClaims(r.Context(), claims)))
	})
}

func baseCookie(name, value string, secure bool) *http.Cookie {
	return &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode}
}

// SetAuthCookies writes the access and refresh cookies.
func SetAuthCookies(w http.ResponseWriter, access, refresh string, accessTTL, refreshTTL time.Duration, secure bool) {
	a := baseCookie(AccessCookie, access, secure)
	a.MaxAge = int(accessTTL.Seconds())
	r := baseCookie(RefreshCookie, refresh, secure)
	r.MaxAge = int(refreshTTL.Seconds())
	http.SetCookie(w, a)
	http.SetCookie(w, r)
}

// ClearAuthCookies expires the access and refresh cookies.
func ClearAuthCookies(w http.ResponseWriter, secure bool) {
	for _, name := range []string{AccessCookie, RefreshCookie} {
		c := baseCookie(name, "", secure)
		c.MaxAge = -1
		c.Expires = time.Unix(0, 0)
		http.SetCookie(w, c)
	}
}

// SetShareCookie writes the share unlock session cookie.
func SetShareCookie(w http.ResponseWriter, shareToken, unlockToken string, ttl time.Duration, secure bool) {
	c := baseCookie(ShareCookieName(shareToken), unlockToken, secure)
	c.MaxAge = int(ttl.Seconds())
	http.SetCookie(w, c)
}
