package service

import (
	"context"
	"errors"
	"sync"
	"time"

	"luminavault/backend/internal/auth"
	"luminavault/backend/internal/cache"
	"luminavault/backend/internal/domain"
)

// AuthTokens bundles issued JWT tokens and user metadata returned by login and refresh.
type AuthTokens struct {
	AccessToken  string
	RefreshToken string
	ExpiresIn    int
	User         *domain.AdminUser
}

// AuthService manages single-admin authentication and per-session refresh-token rotation.
type AuthService struct {
	store       Store
	tokens      *auth.Manager
	limiter     *cache.RateLimiter
	rotatedJTIs *cache.TTLCache[bool]
	rotateMu    sync.Mutex
}

// NewAuthService constructs an AuthService.
func NewAuthService(store Store, tokens *auth.Manager, limiter *cache.RateLimiter) *AuthService {
	return &AuthService{
		store:       store,
		tokens:      tokens,
		limiter:     limiter,
		rotatedJTIs: cache.NewTTLCache[bool](4096),
	}
}

// Login validates administrator credentials and issues access and refresh tokens.
func (s *AuthService) Login(ctx context.Context, clientIP, username, password string) (*AuthTokens, error) {
	if s.limiter != nil && !s.limiter.Allow(clientIP) {
		return nil, domain.ErrRateLimited
	}
	user, err := s.store.GetAdminByUsername(ctx, username)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			auth.BurnPasswordCheck(password)
			return nil, domain.ErrUnauthorized
		}
		return nil, err
	}
	if !auth.VerifyPassword(user.PasswordHash, password) {
		return nil, domain.ErrUnauthorized
	}
	if s.limiter != nil {
		s.limiter.Reset(clientIP)
	}
	now := time.Now()
	_ = s.store.UpdateAdminLastLogin(ctx, user.ID, now)
	user.LastLoginAt = &now
	return s.issuePair(user)
}

// Refresh verifies a refresh token signature, expiry, single-use jti rotation state,
// and server-side token version without invalidating sibling sessions on other devices.
func (s *AuthService) Refresh(ctx context.Context, refreshToken string) (*AuthTokens, error) {
	claims, err := s.tokens.ParseRefresh(refreshToken)
	if err != nil {
		return nil, domain.ErrUnauthorized
	}
	user, err := s.store.GetAdminByID(ctx, claims.UserID)
	if err != nil {
		return nil, domain.ErrUnauthorized
	}
	if claims.Version != user.RefreshTokenVersion {
		return nil, domain.ErrUnauthorized
	}
	s.rotateMu.Lock()
	defer s.rotateMu.Unlock()
	if claims.ID != "" {
		if spent, ok := s.rotatedJTIs.Get(claims.ID); ok && spent {
			return nil, domain.ErrUnauthorized
		}
	}
	pair, err := s.issuePair(user)
	if err != nil {
		return nil, err
	}
	if claims.ID != "" {
		s.rotatedJTIs.Set(claims.ID, true, s.tokens.RefreshTTL())
	}
	return pair, nil
}

// Logout invalidates all outstanding refresh tokens for the administrator.
func (s *AuthService) Logout(ctx context.Context, userID string) error {
	return s.store.BumpRefreshTokenVersion(ctx, userID)
}

// CurrentUser fetches the administrator profile.
func (s *AuthService) CurrentUser(ctx context.Context, userID string) (*domain.AdminUser, error) {
	return s.store.GetAdminByID(ctx, userID)
}

func (s *AuthService) issuePair(user *domain.AdminUser) (*AuthTokens, error) {
	access, _, err := s.tokens.IssueAccess(user.ID, user.Username)
	if err != nil {
		return nil, err
	}
	refresh, _, err := s.tokens.IssueRefresh(user.ID, user.Username, user.RefreshTokenVersion)
	if err != nil {
		return nil, err
	}
	return &AuthTokens{
		AccessToken:  access,
		RefreshToken: refresh,
		ExpiresIn:    int(s.tokens.AccessTTL().Seconds()),
		User:         user,
	}, nil
}
