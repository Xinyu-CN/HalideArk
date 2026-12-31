package auth

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Token kinds embedded in the typ claim.
const (
	KindAccess  = "access"
	KindRefresh = "refresh"
)

// ErrInvalidToken is returned for malformed, expired, or wrongly typed tokens.
var ErrInvalidToken = errors.New("invalid token")

// Claims are the verified contents of an access or refresh token.
type Claims struct {
	ID        string
	UserID    string
	Username  string
	Kind      string
	Version   int
	ExpiresAt time.Time
}

type jwtClaims struct {
	Username string `json:"username"`
	Kind     string `json:"typ"`
	Version  int    `json:"ver,omitempty"`
	jwt.RegisteredClaims
}

// Manager issues and verifies HS256 tokens.
type Manager struct {
	secret     []byte
	accessTTL  time.Duration
	refreshTTL time.Duration
	now        func() time.Time
}

// NewManager builds a token manager.
func NewManager(secret string, accessTTL, refreshTTL time.Duration) *Manager {
	return &Manager{secret: []byte(secret), accessTTL: accessTTL, refreshTTL: refreshTTL, now: time.Now}
}

// SetClock overrides the time source, used by tests.
func (m *Manager) SetClock(now func() time.Time) { m.now = now }

// AccessTTL returns the access token lifetime.
func (m *Manager) AccessTTL() time.Duration { return m.accessTTL }

// RefreshTTL returns the refresh token lifetime.
func (m *Manager) RefreshTTL() time.Duration { return m.refreshTTL }

func generateJTI() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

func (m *Manager) issue(kind, userID, username string, version int, ttl time.Duration) (string, time.Time, error) {
	jti, err := generateJTI()
	if err != nil {
		return "", time.Time{}, err
	}
	now := m.now()
	exp := now.Add(ttl)
	claims := jwtClaims{
		Username: username,
		Kind:     kind,
		Version:  version,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        jti,
			Subject:   userID,
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now.Add(-time.Second)),
			ExpiresAt: jwt.NewNumericDate(exp),
		},
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(m.secret)
	if err != nil {
		return "", time.Time{}, err
	}
	return signed, exp, nil
}

// IssueAccess creates a short-lived access token.
func (m *Manager) IssueAccess(userID, username string) (string, time.Time, error) {
	return m.issue(KindAccess, userID, username, 0, m.accessTTL)
}

// IssueRefresh creates a refresh token bound to the admin refresh_token_version.
func (m *Manager) IssueRefresh(userID, username string, version int) (string, time.Time, error) {
	return m.issue(KindRefresh, userID, username, version, m.refreshTTL)
}

func (m *Manager) parse(token, kind string) (*Claims, error) {
	if token == "" {
		return nil, ErrInvalidToken
	}
	parsed, err := jwt.ParseWithClaims(token, &jwtClaims{}, func(t *jwt.Token) (any, error) {
		return m.secret, nil
	}, jwt.WithValidMethods([]string{"HS256"}), jwt.WithTimeFunc(m.now), jwt.WithExpirationRequired())
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidToken, err)
	}
	c, ok := parsed.Claims.(*jwtClaims)
	if !ok || !parsed.Valid || c.Kind != kind || c.Subject == "" {
		return nil, ErrInvalidToken
	}
	out := &Claims{ID: c.ID, UserID: c.Subject, Username: c.Username, Kind: c.Kind, Version: c.Version}
	if c.ExpiresAt != nil {
		out.ExpiresAt = c.ExpiresAt.Time
	}
	return out, nil
}

// ParseAccess verifies an access token.
func (m *Manager) ParseAccess(token string) (*Claims, error) { return m.parse(token, KindAccess) }

// ParseRefresh verifies a refresh token signature and expiry. The caller must compare Version
// against admin_users.refresh_token_version.
func (m *Manager) ParseRefresh(token string) (*Claims, error) { return m.parse(token, KindRefresh) }
