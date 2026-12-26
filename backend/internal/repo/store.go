package repo

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"luminavault/backend/internal/domain"
)

// Store implements PostgreSQL 17 persistence across all LuminaVault entities.
type Store struct {
	pool *pgxpool.Pool
}

// NewStore wraps an existing connection pool.
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// Pool returns the underlying pool.
func (s *Store) Pool() *pgxpool.Pool { return s.pool }

// Ping verifies database connectivity.
func (s *Store) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

// GetAdminByUsername retrieves the single admin record by username.
func (s *Store) GetAdminByUsername(ctx context.Context, username string) (*domain.AdminUser, error) {
	var u domain.AdminUser
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, username, password_hash, refresh_token_version, last_login_at, created_at, updated_at
		FROM admin_users WHERE username = $1
	`, username).Scan(&u.ID, &u.Username, &u.PasswordHash, &u.RefreshTokenVersion, &u.LastLoginAt, &u.CreatedAt, &u.UpdatedAt)
	if err != nil {
		return nil, mapPGError(err)
	}
	return &u, nil
}

// GetAdminByID retrieves the admin record by UUID.
func (s *Store) GetAdminByID(ctx context.Context, id string) (*domain.AdminUser, error) {
	var u domain.AdminUser
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, username, password_hash, refresh_token_version, last_login_at, created_at, updated_at
		FROM admin_users WHERE id = $1::uuid
	`, id).Scan(&u.ID, &u.Username, &u.PasswordHash, &u.RefreshTokenVersion, &u.LastLoginAt, &u.CreatedAt, &u.UpdatedAt)
	if err != nil {
		return nil, mapPGError(err)
	}
	return &u, nil
}

// UpdateAdminLastLogin updates last_login_at to now.
func (s *Store) UpdateAdminLastLogin(ctx context.Context, id string, at time.Time) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE admin_users SET last_login_at = $2, updated_at = NOW() WHERE id = $1::uuid
	`, id, at)
	return mapPGError(err)
}

// BumpRefreshTokenVersion invalidates all outstanding refresh tokens for the administrator.
func (s *Store) BumpRefreshTokenVersion(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE admin_users
		SET refresh_token_version = refresh_token_version + 1, updated_at = NOW()
		WHERE id = $1::uuid
	`, id)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}
