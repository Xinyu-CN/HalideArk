package repo

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"luminavault/backend/internal/domain"
)

func scanEndpoint(row pgx.Row) (*domain.StorageEndpoint, error) {
	var e domain.StorageEndpoint
	var driverType, status string
	var cfgRaw []byte
	err := row.Scan(
		&e.ID, &e.Name, &driverType, &cfgRaw,
		&e.IsPublicEdge, &e.IsDefaultWrite, &e.IsEnabled, &e.ReadPriority,
		&status, &e.LastError, &e.LastTestedAt,
		&e.ReplicaCount, &e.AnomalyCount,
		&e.CreatedAt, &e.UpdatedAt,
	)
	if err != nil {
		return nil, mapPGError(err)
	}
	e.DriverType = domain.EndpointType(driverType)
	e.Status = domain.EndpointStatus(status)
	e.Config = unmarshalJSONMap(cfgRaw)
	return &e, nil
}

const endpointSelectSQL = `
	SELECT
		e.id::text, e.name, e.driver_type, e.config,
		e.is_public_edge, e.is_default_write, e.is_enabled, e.read_priority,
		e.status, e.last_error, e.last_tested_at,
		COALESCE(rc.replica_count, 0),
		COALESCE(rc.anomaly_count, 0),
		e.created_at, e.updated_at
	FROM storage_endpoints e
	LEFT JOIN (
		SELECT
			endpoint_id,
			COUNT(*)::int AS replica_count,
			COUNT(*) FILTER (WHERE status IN ('MISSING', 'SIZE_MISMATCH', 'HASH_CORRUPTED', 'FAILED'))::int AS anomaly_count
		FROM asset_replicas
		GROUP BY endpoint_id
	) rc ON rc.endpoint_id = e.id
`

// ListEndpoints returns all storage endpoints ordered by read priority.
func (s *Store) ListEndpoints(ctx context.Context) ([]domain.StorageEndpoint, error) {
	rows, err := s.pool.Query(ctx, endpointSelectSQL+` ORDER BY e.read_priority ASC, e.created_at ASC`)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.StorageEndpoint, 0)
	for rows.Next() {
		ep, err := scanEndpoint(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *ep)
	}
	return out, mapPGError(rows.Err())
}

// GetEndpoint returns one storage endpoint by ID.
func (s *Store) GetEndpoint(ctx context.Context, id string) (*domain.StorageEndpoint, error) {
	return scanEndpoint(s.pool.QueryRow(ctx, endpointSelectSQL+` WHERE e.id = $1::uuid`, id))
}

// GetPublicEdgeEndpoint returns the enabled public edge endpoint if configured.
func (s *Store) GetPublicEdgeEndpoint(ctx context.Context) (*domain.StorageEndpoint, error) {
	return scanEndpoint(s.pool.QueryRow(ctx, endpointSelectSQL+` WHERE e.is_public_edge = TRUE AND e.is_enabled = TRUE LIMIT 1`))
}

// CreateEndpoint creates a storage endpoint, enforcing unique public_edge / default_write flags.
func (s *Store) CreateEndpoint(ctx context.Context, in domain.StorageEndpoint) (*domain.StorageEndpoint, error) {
	cfgJSON, err := marshalJSONMap(in.Config)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid config json", domain.ErrBadRequest)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if in.IsPublicEdge {
		if _, err := tx.Exec(ctx, `UPDATE storage_endpoints SET is_public_edge = FALSE WHERE is_public_edge = TRUE`); err != nil {
			return nil, mapPGError(err)
		}
	}
	if in.IsDefaultWrite {
		if _, err := tx.Exec(ctx, `UPDATE storage_endpoints SET is_default_write = FALSE WHERE is_default_write = TRUE`); err != nil {
			return nil, mapPGError(err)
		}
	}
	priority := in.ReadPriority
	if priority == 0 {
		priority = 100
	}
	var id string
	if err := tx.QueryRow(ctx, `
		INSERT INTO storage_endpoints (
			name, driver_type, config, is_public_edge, is_default_write, is_enabled, read_priority, status
		) VALUES ($1, $2, $3::jsonb, $4, $5, $6, $7, 'UNKNOWN')
		RETURNING id::text
	`, in.Name, string(in.DriverType), cfgJSON, in.IsPublicEdge, in.IsDefaultWrite, in.IsEnabled, priority).Scan(&id); err != nil {
		return nil, mapPGError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, mapPGError(err)
	}
	return s.GetEndpoint(ctx, id)
}

// UpdateEndpoint updates an existing storage endpoint.
func (s *Store) UpdateEndpoint(ctx context.Context, in domain.StorageEndpoint) (*domain.StorageEndpoint, error) {
	cfgJSON, err := marshalJSONMap(in.Config)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid config json", domain.ErrBadRequest)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if in.IsPublicEdge {
		if _, err := tx.Exec(ctx, `UPDATE storage_endpoints SET is_public_edge = FALSE WHERE is_public_edge = TRUE AND id <> $1::uuid`, in.ID); err != nil {
			return nil, mapPGError(err)
		}
	}
	if in.IsDefaultWrite {
		if _, err := tx.Exec(ctx, `UPDATE storage_endpoints SET is_default_write = FALSE WHERE is_default_write = TRUE AND id <> $1::uuid`, in.ID); err != nil {
			return nil, mapPGError(err)
		}
	}
	tag, err := tx.Exec(ctx, `
		UPDATE storage_endpoints
		SET name = $2, driver_type = $3, config = $4::jsonb,
			is_public_edge = $5, is_default_write = $6, is_enabled = $7,
			read_priority = $8, updated_at = NOW()
		WHERE id = $1::uuid
	`, in.ID, in.Name, string(in.DriverType), cfgJSON, in.IsPublicEdge, in.IsDefaultWrite, in.IsEnabled, in.ReadPriority)
	if err != nil {
		return nil, mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return nil, domain.ErrNotFound
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, mapPGError(err)
	}
	return s.GetEndpoint(ctx, in.ID)
}

// DeleteEndpoint removes a storage endpoint by ID.
func (s *Store) DeleteEndpoint(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM storage_endpoints WHERE id = $1::uuid`, id)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// UpdateEndpointStatus records the latest connectivity check outcome.
func (s *Store) UpdateEndpointStatus(ctx context.Context, id string, status domain.EndpointStatus, lastErr *string, testedAt time.Time) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE storage_endpoints
		SET status = $2, last_error = $3, last_tested_at = $4, updated_at = NOW()
		WHERE id = $1::uuid
	`, id, string(status), lastErr, testedAt)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func scanPolicy(row pgx.Row) (*domain.StoragePolicy, error) {
	var p domain.StoragePolicy
	err := row.Scan(&p.ID, &p.Name, &p.Description, &p.SyncEndpointIDs, &p.AsyncEndpointIDs, &p.IsDefault, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return nil, mapPGError(err)
	}
	p.SyncEndpointIDs = nonNilSlice(p.SyncEndpointIDs)
	p.AsyncEndpointIDs = nonNilSlice(p.AsyncEndpointIDs)
	return &p, nil
}

const policySelectSQL = `
	SELECT id::text, name, description, sync_endpoint_ids::text[], async_endpoint_ids::text[], is_default, created_at, updated_at
	FROM storage_policies
`

// ListPolicies returns all storage write routing policies.
func (s *Store) ListPolicies(ctx context.Context) ([]domain.StoragePolicy, error) {
	rows, err := s.pool.Query(ctx, policySelectSQL+` ORDER BY is_default DESC, name ASC`)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.StoragePolicy, 0)
	for rows.Next() {
		p, err := scanPolicy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, mapPGError(rows.Err())
}

// GetPolicy returns a storage policy by ID.
func (s *Store) GetPolicy(ctx context.Context, id string) (*domain.StoragePolicy, error) {
	return scanPolicy(s.pool.QueryRow(ctx, policySelectSQL+` WHERE id = $1::uuid`, id))
}

// GetDefaultPolicy returns the default storage policy.
func (s *Store) GetDefaultPolicy(ctx context.Context) (*domain.StoragePolicy, error) {
	return scanPolicy(s.pool.QueryRow(ctx, policySelectSQL+` WHERE is_default = TRUE LIMIT 1`))
}

// CreatePolicy inserts a new storage policy.
func (s *Store) CreatePolicy(ctx context.Context, in domain.StoragePolicy) (*domain.StoragePolicy, error) {
	syncIDs := normalizeUUIDSlice(in.SyncEndpointIDs)
	asyncIDs := normalizeUUIDSlice(in.AsyncEndpointIDs)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if in.IsDefault {
		if _, err := tx.Exec(ctx, `UPDATE storage_policies SET is_default = FALSE WHERE is_default = TRUE`); err != nil {
			return nil, mapPGError(err)
		}
	}
	var id string
	if err := tx.QueryRow(ctx, `
		INSERT INTO storage_policies (name, description, sync_endpoint_ids, async_endpoint_ids, is_default)
		VALUES ($1, $2, $3::uuid[], $4::uuid[], $5)
		RETURNING id::text
	`, in.Name, in.Description, syncIDs, asyncIDs, in.IsDefault).Scan(&id); err != nil {
		return nil, mapPGError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, mapPGError(err)
	}
	return s.GetPolicy(ctx, id)
}

// UpdatePolicy updates an existing storage policy.
func (s *Store) UpdatePolicy(ctx context.Context, in domain.StoragePolicy) (*domain.StoragePolicy, error) {
	syncIDs := normalizeUUIDSlice(in.SyncEndpointIDs)
	asyncIDs := normalizeUUIDSlice(in.AsyncEndpointIDs)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if in.IsDefault {
		if _, err := tx.Exec(ctx, `UPDATE storage_policies SET is_default = FALSE WHERE is_default = TRUE AND id <> $1::uuid`, in.ID); err != nil {
			return nil, mapPGError(err)
		}
	}
	tag, err := tx.Exec(ctx, `
		UPDATE storage_policies
		SET name = $2, description = $3, sync_endpoint_ids = $4::uuid[], async_endpoint_ids = $5::uuid[], is_default = $6, updated_at = NOW()
		WHERE id = $1::uuid
	`, in.ID, in.Name, in.Description, syncIDs, asyncIDs, in.IsDefault)
	if err != nil {
		return nil, mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return nil, domain.ErrNotFound
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, mapPGError(err)
	}
	return s.GetPolicy(ctx, in.ID)
}

// DeletePolicy deletes a storage policy by ID.
func (s *Store) DeletePolicy(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM storage_policies WHERE id = $1::uuid`, id)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

const replicaSelectSQL = `
	SELECT
		r.id::text, r.asset_id::text, r.endpoint_id::text,
		e.name, e.driver_type, r.component_type,
		r.storage_rel_path, TRIM(r.expected_blake3), r.expected_size, r.actual_size,
		r.status, r.error_message, r.last_verified_at, r.last_deep_verified_at,
		a.original_filename, r.created_at, r.updated_at
	FROM asset_replicas r
	JOIN storage_endpoints e ON e.id = r.endpoint_id
	JOIN assets a ON a.id = r.asset_id
`

func scanReplica(row pgx.Row) (*domain.AssetReplica, error) {
	var r domain.AssetReplica
	var driverType, compType, status string
	err := row.Scan(
		&r.ID, &r.AssetID, &r.EndpointID,
		&r.EndpointName, &driverType, &compType,
		&r.StorageRelPath, &r.ExpectedBlake3, &r.ExpectedSize, &r.ActualSize,
		&status, &r.ErrorMessage, &r.LastVerifiedAt, &r.LastDeepVerifiedAt,
		&r.AssetFilename, &r.CreatedAt, &r.UpdatedAt,
	)
	if err != nil {
		return nil, mapPGError(err)
	}
	r.DriverType = domain.EndpointType(driverType)
	r.ComponentType = domain.ComponentType(compType)
	r.Status = domain.ReplicaStatus(status)
	return &r, nil
}

// UpsertReplica inserts or updates a physical replica record for an asset component.
func (s *Store) UpsertReplica(ctx context.Context, r domain.AssetReplica) (*domain.AssetReplica, error) {
	var id string
	err := s.pool.QueryRow(ctx, `
		INSERT INTO asset_replicas (
			asset_id, endpoint_id, component_type, storage_rel_path,
			expected_blake3, expected_size, actual_size, status, error_message, last_verified_at
		) VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (asset_id, endpoint_id, component_type) DO UPDATE SET
			storage_rel_path = EXCLUDED.storage_rel_path,
			expected_blake3 = EXCLUDED.expected_blake3,
			expected_size = EXCLUDED.expected_size,
			actual_size = EXCLUDED.actual_size,
			status = EXCLUDED.status,
			error_message = EXCLUDED.error_message,
			last_verified_at = EXCLUDED.last_verified_at,
			updated_at = NOW()
		RETURNING id::text
	`, r.AssetID, r.EndpointID, string(r.ComponentType), r.StorageRelPath,
		r.ExpectedBlake3, r.ExpectedSize, r.ActualSize, string(r.Status), r.ErrorMessage, r.LastVerifiedAt).Scan(&id)
	if err != nil {
		return nil, mapPGError(err)
	}
	return scanReplica(s.pool.QueryRow(ctx, replicaSelectSQL+` WHERE r.id = $1::uuid`, id))
}

// UpdateReplicaStatusByKey updates replication outcome by logical key (asset, endpoint, component).
func (s *Store) UpdateReplicaStatusByKey(ctx context.Context, assetID, endpointID string, component domain.ComponentType, status domain.ReplicaStatus, actualSize *int64, errMsg string) error {
	var msgPtr *string
	if errMsg != "" {
		msgPtr = &errMsg
	}
	var verifiedAt *time.Time
	if status == domain.ReplicaStatusHealthy {
		now := time.Now()
		verifiedAt = &now
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE asset_replicas
		SET status = $4, actual_size = $5, error_message = $6,
			last_verified_at = COALESCE($7, last_verified_at),
			updated_at = NOW()
		WHERE asset_id = $1::uuid AND endpoint_id = $2::uuid AND component_type = $3
	`, assetID, endpointID, string(component), string(status), actualSize, msgPtr, verifiedAt)
	return mapPGError(err)
}

// UpdateReplicaScrubStatus applies a scrub or heal result to a replica row.
func (s *Store) UpdateReplicaScrubStatus(ctx context.Context, replicaID string, status domain.ReplicaStatus, actualSize *int64, deepCheck bool, errMsg string) error {
	var msgPtr *string
	if errMsg != "" {
		msgPtr = &errMsg
	}
	now := time.Now()
	var deepAt *time.Time
	if deepCheck {
		deepAt = &now
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE asset_replicas
		SET status = $2, actual_size = $3, error_message = $4,
			last_verified_at = $5,
			last_deep_verified_at = COALESCE($6, last_deep_verified_at),
			updated_at = NOW()
		WHERE id = $1::uuid
	`, replicaID, string(status), actualSize, msgPtr, now, deepAt)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// UpdateReplicaPath updates a replica's physical storage path after a move.
func (s *Store) UpdateReplicaPath(ctx context.Context, replicaID, newRelPath string) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE asset_replicas SET storage_rel_path = $2, updated_at = NOW() WHERE id = $1::uuid
	`, replicaID, newRelPath)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// ListAnomalies returns replicas currently in an error state.
func (s *Store) ListAnomalies(ctx context.Context, endpointID *string, status *domain.ReplicaStatus) ([]domain.AssetReplica, error) {
	conds := []string{`r.status IN ('MISSING', 'SIZE_MISMATCH', 'HASH_CORRUPTED', 'FAILED')`}
	args := make([]any, 0, 2)
	if endpointID != nil && *endpointID != "" {
		args = append(args, *endpointID)
		conds = append(conds, fmt.Sprintf("r.endpoint_id = $%d::uuid", len(args)))
	}
	if status != nil && *status != "" {
		args = append(args, string(*status))
		conds = append(conds, fmt.Sprintf("r.status = $%d", len(args)))
	}
	q := replicaSelectSQL + ` WHERE ` + strings.Join(conds, " AND ") + ` ORDER BY r.updated_at DESC`
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.AssetReplica, 0)
	for rows.Next() {
		r, err := scanReplica(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, mapPGError(rows.Err())
}

// ListReplicasForScrub fetches replica snapshots eligible for scrubbing.
func (s *Store) ListReplicasForScrub(ctx context.Context, endpointID *string) ([]domain.ScrubReplicaTarget, error) {
	cond := ""
	args := []any{}
	if endpointID != nil && *endpointID != "" {
		cond = ` WHERE r.endpoint_id = $1::uuid`
		args = append(args, *endpointID)
	}
	rows, err := s.pool.Query(ctx, `
		SELECT r.id::text, r.asset_id::text, r.endpoint_id::text, r.component_type,
			r.storage_rel_path, TRIM(r.expected_blake3), r.expected_size
		FROM asset_replicas r
	`+cond+` ORDER BY r.last_verified_at ASC NULLS FIRST`, args...)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.ScrubReplicaTarget, 0)
	for rows.Next() {
		var t domain.ScrubReplicaTarget
		var comp string
		if err := rows.Scan(&t.ReplicaID, &t.AssetID, &t.EndpointID, &comp, &t.StorageRelPath, &t.ExpectedBlake3, &t.ExpectedSize); err != nil {
			return nil, mapPGError(err)
		}
		t.ComponentType = domain.ComponentType(comp)
		out = append(out, t)
	}
	return out, mapPGError(rows.Err())
}

// ListReplicasForHeal loads anomalous replicas filtered by optional replica IDs or endpoint ID.
func (s *Store) ListReplicasForHeal(ctx context.Context, replicaIDs []string, endpointID *string) ([]domain.AssetReplica, error) {
	conds := []string{`r.status IN ('MISSING', 'SIZE_MISMATCH', 'HASH_CORRUPTED', 'FAILED')`}
	args := make([]any, 0, 2)
	ids := normalizeUUIDSlice(replicaIDs)
	if len(ids) > 0 {
		args = append(args, ids)
		conds = append(conds, fmt.Sprintf("r.id = ANY($%d::uuid[])", len(args)))
	}
	if endpointID != nil && *endpointID != "" {
		args = append(args, *endpointID)
		conds = append(conds, fmt.Sprintf("r.endpoint_id = $%d::uuid", len(args)))
	}
	q := replicaSelectSQL + ` WHERE ` + strings.Join(conds, " AND ") + ` ORDER BY r.updated_at ASC`
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.AssetReplica, 0)
	for rows.Next() {
		r, err := scanReplica(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, mapPGError(rows.Err())
}

// ListReplicasByAsset returns all replicas for one asset ordered by endpoint read priority.
func (s *Store) ListReplicasByAsset(ctx context.Context, assetID string) ([]domain.AssetReplica, error) {
	rows, err := s.pool.Query(ctx, replicaSelectSQL+` WHERE r.asset_id = $1::uuid ORDER BY e.read_priority ASC, r.created_at ASC`, assetID)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.AssetReplica, 0)
	for rows.Next() {
		r, err := scanReplica(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, mapPGError(rows.Err())
}

// ListReplicasForAssets fetches replicas for multiple asset IDs in a single query.
func (s *Store) ListReplicasForAssets(ctx context.Context, assetIDs []string) (map[string][]domain.AssetReplica, error) {
	return s.listReplicasForAssets(ctx, normalizeUUIDSlice(assetIDs))
}

func (s *Store) listReplicasForAssets(ctx context.Context, assetIDs []string) (map[string][]domain.AssetReplica, error) {
	res := make(map[string][]domain.AssetReplica, len(assetIDs))
	if len(assetIDs) == 0 {
		return res, nil
	}
	rows, err := s.pool.Query(ctx, replicaSelectSQL+` WHERE r.asset_id = ANY($1::uuid[]) ORDER BY e.read_priority ASC, r.created_at ASC`, assetIDs)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	for rows.Next() {
		r, err := scanReplica(rows)
		if err != nil {
			return nil, err
		}
		res[r.AssetID] = append(res[r.AssetID], *r)
	}
	return res, mapPGError(rows.Err())
}

// LookupStoragePathHash checks if a relative path is already known on an endpoint and returns its BLAKE3 hash.
func (s *Store) LookupStoragePathHash(ctx context.Context, endpointID, relPath string) (string, bool, error) {
	var hash string
	err := s.pool.QueryRow(ctx, `
		SELECT TRIM(expected_blake3) FROM asset_replicas
		WHERE endpoint_id = $1::uuid AND storage_rel_path = $2
		LIMIT 1
	`, endpointID, relPath).Scan(&hash)
	if err != nil {
		if mapPGError(err) == domain.ErrNotFound {
			return "", false, nil
		}
		return "", false, mapPGError(err)
	}
	return hash, true, nil
}

// FailStaleSyncingReplicas transitions replicas stuck in SYNCING beyond olderThan to FAILED
// so anomalies and cross-replica heal jobs can repair them after process restarts.
func (s *Store) FailStaleSyncingReplicas(ctx context.Context, olderThan time.Duration) (int64, error) {
	if olderThan <= 0 {
		olderThan = 15 * time.Minute
	}
	cutoff := time.Now().Add(-olderThan)
	tag, err := s.pool.Exec(ctx, `
		UPDATE asset_replicas
		SET status = 'FAILED',
			error_message = COALESCE(error_message, 'async replication interrupted before completion'),
			updated_at = NOW()
		WHERE status = 'SYNCING' AND updated_at < $1
	`, cutoff)
	if err != nil {
		return 0, mapPGError(err)
	}
	return tag.RowsAffected(), nil
}

// FailStaleRunningJobs marks scrub and in-place scan jobs left PENDING/RUNNING across a restart as FAILED.
func (s *Store) FailStaleRunningJobs(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE scrub_jobs
		SET status = 'FAILED',
			error_message = COALESCE(error_message, 'server restarted before job completed'),
			summary = 'Interrupted by server restart.',
			completed_at = NOW()
		WHERE status IN ('PENDING', 'RUNNING')
	`)
	if err != nil {
		return mapPGError(err)
	}
	_, err = s.pool.Exec(ctx, `
		UPDATE storage_scan_jobs
		SET status = 'FAILED',
			error_message = COALESCE(error_message, 'server restarted before scan completed'),
			summary = 'Interrupted by server restart.',
			completed_at = NOW()
		WHERE status IN ('PENDING', 'RUNNING')
	`)
	return mapPGError(err)
}

func scanScrubJob(row pgx.Row) (*domain.ScrubJob, error) {
	var j domain.ScrubJob
	var jobType, status string
	err := row.Scan(
		&j.ID, &jobType, &j.EndpointID, &j.SampleRate, &status,
		&j.TotalReplicas, &j.CheckedReplicas, &j.HealthyCount, &j.AnomalyCount,
		&j.HealedCount, &j.FailedCount, &j.Summary, &j.ErrorMessage,
		&j.StartedAt, &j.CompletedAt, &j.CreatedAt,
	)
	if err != nil {
		return nil, mapPGError(err)
	}
	j.JobType = domain.ScrubJobType(jobType)
	j.Status = domain.ScrubJobStatus(status)
	return &j, nil
}

const scrubJobSelectSQL = `
	SELECT id::text, job_type, endpoint_id::text, sample_rate, status,
		total_replicas, checked_replicas, healthy_count, anomaly_count,
		healed_count, failed_count, summary, error_message,
		started_at, completed_at, created_at
	FROM scrub_jobs
`

// CreateScrubJob inserts a new scrub or heal job record.
func (s *Store) CreateScrubJob(ctx context.Context, j domain.ScrubJob) (*domain.ScrubJob, error) {
	rate := j.SampleRate
	if rate <= 0 {
		rate = 1.0
	}
	var id string
	err := s.pool.QueryRow(ctx, `
		INSERT INTO scrub_jobs (job_type, endpoint_id, sample_rate, status, summary)
		VALUES ($1, $2::uuid, $3, $4, $5)
		RETURNING id::text
	`, string(j.JobType), j.EndpointID, rate, string(j.Status), j.Summary).Scan(&id)
	if err != nil {
		return nil, mapPGError(err)
	}
	return scanScrubJob(s.pool.QueryRow(ctx, scrubJobSelectSQL+` WHERE id = $1::uuid`, id))
}

// UpdateScrubJob updates job status and counters.
func (s *Store) UpdateScrubJob(ctx context.Context, j domain.ScrubJob) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE scrub_jobs
		SET status = $2, total_replicas = $3, checked_replicas = $4,
			healthy_count = $5, anomaly_count = $6, healed_count = $7, failed_count = $8,
			summary = $9, error_message = $10, started_at = $11, completed_at = $12
		WHERE id = $1::uuid
	`, j.ID, string(j.Status), j.TotalReplicas, j.CheckedReplicas,
		j.HealthyCount, j.AnomalyCount, j.HealedCount, j.FailedCount,
		j.Summary, j.ErrorMessage, j.StartedAt, j.CompletedAt)
	return mapPGError(err)
}

// ListScrubJobs returns the most recent scrub and heal jobs.
func (s *Store) ListScrubJobs(ctx context.Context, limit int) ([]domain.ScrubJob, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, scrubJobSelectSQL+` ORDER BY created_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.ScrubJob, 0)
	for rows.Next() {
		j, err := scanScrubJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *j)
	}
	return out, mapPGError(rows.Err())
}
