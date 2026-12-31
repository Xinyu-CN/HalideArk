package repo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"luminavault/backend/internal/auth"
)

// BootstrapOptions configures initial single-admin and default local storage bootstrapping.
type BootstrapOptions struct {
	AdminUsername    string
	AdminPassword    string
	LocalStorageRoot string
}

// OpenPool opens a PostgreSQL 17 connection pool with default sizing and verifies connectivity.
func OpenPool(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	return OpenPoolWithMaxConns(ctx, databaseURL, 20)
}

// OpenPoolWithMaxConns opens a PostgreSQL 17 connection pool with explicit connection bounds and lifetimes.
func OpenPoolWithMaxConns(ctx context.Context, databaseURL string, maxConns int32) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	if maxConns <= 0 {
		maxConns = 20
	}
	cfg.MaxConns = maxConns
	cfg.MinConns = min(int32(2), maxConns)
	cfg.MaxConnLifetime = time.Hour
	cfg.MaxConnIdleTime = 30 * time.Minute
	cfg.HealthCheckPeriod = time.Minute
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open database pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return pool, nil
}

// RunMigrations executes the idempotent schema DDL file against PostgreSQL.
func RunMigrations(ctx context.Context, pool *pgxpool.Pool, schemaSQLPath string) error {
	raw, err := os.ReadFile(schemaSQLPath)
	if err != nil {
		return fmt.Errorf("read schema sql %s: %w", schemaSQLPath, err)
	}
	if _, err := pool.Exec(ctx, string(raw)); err != nil {
		return fmt.Errorf("apply schema migration: %w", err)
	}
	return nil
}

// Bootstrap seeds the sole administrator and default local storage endpoint/policy when empty.
func Bootstrap(ctx context.Context, pool *pgxpool.Pool, opts BootstrapOptions) error {
	var adminCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM admin_users`).Scan(&adminCount); err != nil {
		return fmt.Errorf("check admin_users: %w", err)
	}
	if adminCount == 0 {
		username := strings.TrimSpace(opts.AdminUsername)
		if username == "" {
			username = "admin"
		}
		if opts.AdminPassword == "" {
			return errors.New("ADMIN_PASSWORD is required to bootstrap the administrator account")
		}
		hash, err := auth.HashPassword(opts.AdminPassword)
		if err != nil {
			return fmt.Errorf("hash admin password: %w", err)
		}
		if _, err := pool.Exec(ctx,
			`INSERT INTO admin_users (username, password_hash) VALUES ($1, $2) ON CONFLICT (username) DO NOTHING`,
			username, hash,
		); err != nil {
			return fmt.Errorf("insert admin user: %w", err)
		}
	}

	var endpointCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM storage_endpoints`).Scan(&endpointCount); err != nil {
		return fmt.Errorf("check storage_endpoints: %w", err)
	}
	var defaultEndpointID string
	if endpointCount == 0 {
		root := opts.LocalStorageRoot
		if strings.TrimSpace(root) == "" {
			root = "./data/storage/local-primary"
		}
		absRoot, err := filepath.Abs(root)
		if err == nil {
			root = absRoot
		}
		if err := os.MkdirAll(root, 0o755); err != nil {
			return fmt.Errorf("create local storage root: %w", err)
		}
		cfgJSON, err := marshalJSONMap(map[string]any{"root_path": root})
		if err != nil {
			return fmt.Errorf("marshal default endpoint config: %w", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO storage_endpoints (
				name, driver_type, config, is_public_edge, is_default_write, is_enabled, read_priority, status
			) VALUES ('local-primary', 'local', $1::jsonb, FALSE, TRUE, TRUE, 10, 'UNKNOWN')
			RETURNING id::text
		`, cfgJSON).Scan(&defaultEndpointID); err != nil {
			return fmt.Errorf("insert default local storage endpoint: %w", err)
		}
	} else {
		_ = pool.QueryRow(ctx, `
			SELECT id::text FROM storage_endpoints
			ORDER BY is_default_write DESC, read_priority ASC, created_at ASC
			LIMIT 1
		`).Scan(&defaultEndpointID)
	}

	var policyCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM storage_policies`).Scan(&policyCount); err != nil {
		return fmt.Errorf("check storage_policies: %w", err)
	}
	if policyCount == 0 && defaultEndpointID != "" {
		if _, err := pool.Exec(ctx, `
			INSERT INTO storage_policies (name, description, sync_endpoint_ids, async_endpoint_ids, is_default)
			VALUES ('default', 'Default synchronous local write policy', ARRAY[$1::uuid], '{}'::uuid[], TRUE)
			ON CONFLICT (name) DO NOTHING
		`, defaultEndpointID); err != nil {
			return fmt.Errorf("insert default storage policy: %w", err)
		}
	}
	return nil
}
