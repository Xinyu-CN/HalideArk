package auth

import (
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"luminavault/backend/internal/domain"
)

func TestPasswordHashVerify(t *testing.T) {
	hash, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword(hash, "correct horse") {
		t.Fatal("expected password to verify")
	}
	if VerifyPassword(hash, "wrong") || VerifyPassword("", "x") {
		t.Fatal("expected wrong password to fail")
	}
	if _, err := HashPassword(""); !errors.Is(err, domain.ErrBadRequest) {
		t.Fatalf("empty password must return ErrBadRequest, got %v", err)
	}
	if _, err := HashPassword(strings.Repeat("a", 73)); !errors.Is(err, domain.ErrBadRequest) {
		t.Fatalf(">72 byte password must return ErrBadRequest, got %v", err)
	}
}

func TestTokenRoundTrip(t *testing.T) {
	m := NewManager("0123456789abcdef", time.Minute, time.Hour)
	access, _, err := m.IssueAccess("u1", "admin")
	if err != nil {
		t.Fatal(err)
	}
	c, err := m.ParseAccess(access)
	if err != nil || c.UserID != "u1" || c.Username != "admin" {
		t.Fatalf("access parse: %v %+v", err, c)
	}
	refresh, _, err := m.IssueRefresh("u1", "admin", 3)
	if err != nil {
		t.Fatal(err)
	}
	rc, err := m.ParseRefresh(refresh)
	if err != nil || rc.Version != 3 {
		t.Fatalf("refresh parse: %v %+v", err, rc)
	}
	for _, id := range []string{c.ID, rc.ID} {
		if _, err := hex.DecodeString(id); err != nil || len(id) != 32 {
			t.Fatalf("invalid token ID %q", id)
		}
	}
	if c.ID == rc.ID {
		t.Fatal("access and refresh shared a token ID")
	}
	if _, err := m.ParseAccess(refresh); err == nil {
		t.Fatal("refresh token must not parse as access")
	}
	if _, err := m.ParseRefresh(access); err == nil {
		t.Fatal("access token must not parse as refresh")
	}
	other := NewManager("another-secret-value", time.Minute, time.Hour)
	if _, err := other.ParseAccess(access); err == nil {
		t.Fatal("token signed with another secret must fail")
	}
}

func TestTokenExpiryAndVersionClaim(t *testing.T) {
	m := NewManager("0123456789abcdef", time.Minute, time.Hour)
	now := time.Now()
	m.SetClock(func() time.Time { return now })
	access, _, _ := m.IssueAccess("u1", "admin")
	refresh, _, _ := m.IssueRefresh("u1", "admin", 1)
	m.SetClock(func() time.Time { return now.Add(2 * time.Minute) })
	if _, err := m.ParseAccess(access); err == nil {
		t.Fatal("expired access token must fail")
	}
	rc, err := m.ParseRefresh(refresh)
	if err != nil {
		t.Fatal(err)
	}
	// A server-side refresh_token_version bump to 2 must invalidate this token.
	if rc.Version == 2 {
		t.Fatal("version should be bound at issue time")
	}
	if rc.Version != 1 {
		t.Fatalf("unexpected version %d", rc.Version)
	}
}

func TestDualModeExtraction(t *testing.T) {
	m := NewManager("0123456789abcdef", time.Minute, time.Hour)
	token, _, _ := m.IssueAccess("u1", "admin")
	mw := &Middleware{Tokens: m}
	var seen string
	h := mw.RequireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, ok := ClaimsFromContext(r.Context())
		if !ok {
			t.Error("claims missing")
			return
		}
		seen = c.UserID
		w.WriteHeader(http.StatusNoContent)
	}))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no credentials: got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent || seen != "u1" {
		t.Fatalf("bearer: got %d", rec.Code)
	}

	seen = ""
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: AccessCookie, Value: token})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent || seen != "u1" {
		t.Fatalf("cookie: got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer garbage")
	req.AddCookie(&http.Cookie{Name: AccessCookie, Value: token})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bearer must take precedence over cookie: got %d", rec.Code)
	}

	// Mutating cookie-authenticated requests must pass same-origin CSRF checks.
	req = httptest.NewRequest(http.MethodPost, "http://gallery.local/api/v1/folders", nil)
	req.Host = "gallery.local"
	req.AddCookie(&http.Cookie{Name: AccessCookie, Value: token})
	req.Header.Set("Origin", "https://evil.example")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin cookie POST must return 403, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "http://gallery.local/api/v1/folders", nil)
	req.Host = "gallery.local"
	req.AddCookie(&http.Cookie{Name: AccessCookie, Value: token})
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site Sec-Fetch-Site cookie POST must return 403, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "http://gallery.local/api/v1/folders", nil)
	req.Host = "gallery.local"
	req.AddCookie(&http.Cookie{Name: AccessCookie, Value: token})
	req.Header.Set("Origin", "http://gallery.local")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("same-origin cookie POST must succeed, got %d", rec.Code)
	}

	// Bearer-authenticated requests are unaffected by Origin/Sec-Fetch-Site.
	req = httptest.NewRequest(http.MethodPost, "http://gallery.local/api/v1/folders", nil)
	req.Host = "gallery.local"
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Origin", "https://evil.example")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("bearer POST must bypass cookie CSRF check, got %d", rec.Code)
	}
}

func TestCookiesAndShareExtraction(t *testing.T) {
	rec := httptest.NewRecorder()
	SetAuthCookies(rec, "a", "r", time.Minute, time.Hour, true)
	cookies := rec.Result().Cookies()
	if len(cookies) != 2 {
		t.Fatalf("expected 2 cookies, got %d", len(cookies))
	}
	for _, c := range cookies {
		if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
			t.Fatalf("cookie attributes wrong: %+v", c)
		}
	}
	rec = httptest.NewRecorder()
	ClearAuthCookies(rec, false)
	for _, c := range rec.Result().Cookies() {
		if c.MaxAge >= 0 {
			t.Fatalf("cookie not cleared: %+v", c)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: ShareCookieName("tok"), Value: "cookie-val"})
	if got := ExtractShareUnlockToken(req, "tok"); got != "cookie-val" {
		t.Fatalf("share cookie: %q", got)
	}
	req.Header.Set(ShareTokenHeader, "header-val")
	if got := ExtractShareUnlockToken(req, "tok"); got != "header-val" {
		t.Fatalf("share header: %q", got)
	}
}
