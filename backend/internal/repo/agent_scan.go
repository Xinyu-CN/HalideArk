package repo

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"luminavault/backend/internal/domain"
)

// ListAgentNodes returns all registered agent nodes ordered by last heartbeat descending.
func (s *Store) ListAgentNodes(ctx context.Context) ([]domain.AgentNode, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, name, hostname, version, capabilities, status,
			processed_count, error_count, current_task, last_ip, last_heartbeat_at, created_at, updated_at
		FROM agent_nodes
		ORDER BY last_heartbeat_at DESC, name ASC
	`)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.AgentNode, 0)
	for rows.Next() {
		var n domain.AgentNode
		var capRaw []byte
		if err := rows.Scan(&n.ID, &n.Name, &n.Hostname, &n.Version, &capRaw, &n.Status,
			&n.ProcessedCount, &n.ErrorCount, &n.CurrentTask, &n.LastIP, &n.LastHeartbeatAt, &n.CreatedAt, &n.UpdatedAt); err != nil {
			return nil, mapPGError(err)
		}
		n.Capabilities = unmarshalJSONMap(capRaw)
		if time.Since(n.LastHeartbeatAt) > 2*time.Minute {
			n.Status = "OFFLINE"
		}
		out = append(out, n)
	}
	return out, mapPGError(rows.Err())
}

// UpsertAgentHeartbeat inserts or updates an agent node heartbeat.
func (s *Store) UpsertAgentHeartbeat(ctx context.Context, node domain.AgentNode) (*domain.AgentNode, error) {
	capJSON, err := marshalJSONMap(node.Capabilities)
	if err != nil {
		return nil, err
	}
	status := node.Status
	if status != "OFFLINE" {
		status = "ONLINE"
	}
	var out domain.AgentNode
	var capRaw []byte
	err = s.pool.QueryRow(ctx, `
		INSERT INTO agent_nodes (
			name, hostname, version, capabilities, status,
			processed_count, error_count, current_task, last_ip, last_heartbeat_at
		) VALUES ($1, $2, $3, $4::jsonb, $5, $6, $7, $8, $9, NOW())
		ON CONFLICT (name) DO UPDATE SET
			hostname = EXCLUDED.hostname,
			version = EXCLUDED.version,
			capabilities = EXCLUDED.capabilities,
			status = EXCLUDED.status,
			processed_count = GREATEST(agent_nodes.processed_count, EXCLUDED.processed_count),
			error_count = GREATEST(agent_nodes.error_count, EXCLUDED.error_count),
			current_task = EXCLUDED.current_task,
			last_ip = EXCLUDED.last_ip,
			last_heartbeat_at = NOW(),
			updated_at = NOW()
		RETURNING id::text, name, hostname, version, capabilities, status,
			processed_count, error_count, current_task, last_ip, last_heartbeat_at, created_at, updated_at
	`, node.Name, node.Hostname, node.Version, capJSON, status,
		node.ProcessedCount, node.ErrorCount, node.CurrentTask, node.LastIP,
	).Scan(&out.ID, &out.Name, &out.Hostname, &out.Version, &capRaw, &out.Status,
		&out.ProcessedCount, &out.ErrorCount, &out.CurrentTask, &out.LastIP, &out.LastHeartbeatAt, &out.CreatedAt, &out.UpdatedAt)
	if err != nil {
		return nil, mapPGError(err)
	}
	out.Capabilities = unmarshalJSONMap(capRaw)
	return &out, nil
}

// CreateAgentToken persists a newly issued machine token hash.
func (s *Store) CreateAgentToken(ctx context.Context, name, prefix, hash string) (*domain.AgentToken, error) {
	var t domain.AgentToken
	err := s.pool.QueryRow(ctx, `
		INSERT INTO agent_tokens (name, token_prefix, token_hash)
		VALUES ($1, $2, $3)
		RETURNING id::text, name, token_prefix, is_revoked, last_used_at, created_at
	`, name, prefix, hash).Scan(&t.ID, &t.Name, &t.TokenPrefix, &t.IsRevoked, &t.LastUsedAt, &t.CreatedAt)
	if err != nil {
		return nil, mapPGError(err)
	}
	return &t, nil
}

// ListAgentTokens returns all agent machine tokens without exposing token hashes.
func (s *Store) ListAgentTokens(ctx context.Context) ([]domain.AgentToken, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, name, token_prefix, is_revoked, last_used_at, created_at
		FROM agent_tokens
		ORDER BY created_at DESC
	`)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.AgentToken, 0)
	for rows.Next() {
		var t domain.AgentToken
		if err := rows.Scan(&t.ID, &t.Name, &t.TokenPrefix, &t.IsRevoked, &t.LastUsedAt, &t.CreatedAt); err != nil {
			return nil, mapPGError(err)
		}
		out = append(out, t)
	}
	return out, mapPGError(rows.Err())
}

// RevokeAgentToken revokes a machine token by UUID.
func (s *Store) RevokeAgentToken(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE agent_tokens SET is_revoked = TRUE WHERE id = $1::uuid`, id)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// ValidateAgentTokenHash checks whether a BLAKE3 token hash exists and is active,
// throttling last_used_at writes to at most once per minute per token.
func (s *Store) ValidateAgentTokenHash(ctx context.Context, hash string) (string, bool, error) {
	var name string
	var lastUsed *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT name, last_used_at
		FROM agent_tokens
		WHERE token_hash = $1 AND is_revoked = FALSE
	`, hash).Scan(&name, &lastUsed)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, mapPGError(err)
	}
	if lastUsed == nil || time.Since(*lastUsed) >= time.Minute {
		_, _ = s.pool.Exec(ctx, `
			UPDATE agent_tokens
			SET last_used_at = NOW()
			WHERE token_hash = $1 AND is_revoked = FALSE
		`, hash)
	}
	return name, true, nil
}

// CreateScanJob inserts a new in-place storage scan job record.
func (s *Store) CreateScanJob(ctx context.Context, j domain.StorageScanJob) (*domain.StorageScanJob, error) {
	var out domain.StorageScanJob
	err := s.pool.QueryRow(ctx, `
		INSERT INTO storage_scan_jobs (
			endpoint_id, prefix, upload_source, flatten_camera_dirs,
			trigger_replication, offload_compute, status, summary, started_at
		) VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id::text, endpoint_id::text, prefix, upload_source, flatten_camera_dirs,
			trigger_replication, offload_compute, status, scanned_objects, skipped_existing,
			adopted_assets, linked_replicas, paired_live_photos, queued_derivatives, failed_count,
			summary, error_message, started_at, completed_at, created_at
	`, j.EndpointID, j.Prefix, j.UploadSource, j.FlattenCameraDirs,
		j.TriggerReplication, j.OffloadCompute, j.Status, j.Summary, j.StartedAt,
	).Scan(&out.ID, &out.EndpointID, &out.Prefix, &out.UploadSource, &out.FlattenCameraDirs,
		&out.TriggerReplication, &out.OffloadCompute, &out.Status, &out.ScannedObjects, &out.SkippedExisting,
		&out.AdoptedAssets, &out.LinkedReplicas, &out.PairedLivePhotos, &out.QueuedDerivatives, &out.FailedCount,
		&out.Summary, &out.ErrorMessage, &out.StartedAt, &out.CompletedAt, &out.CreatedAt)
	if err != nil {
		return nil, mapPGError(err)
	}
	return &out, nil
}

// UpdateScanJob updates scan job progress and terminal fields.
func (s *Store) UpdateScanJob(ctx context.Context, j domain.StorageScanJob) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE storage_scan_jobs SET
			status = $2,
			scanned_objects = $3,
			skipped_existing = $4,
			adopted_assets = $5,
			linked_replicas = $6,
			paired_live_photos = $7,
			queued_derivatives = $8,
			failed_count = $9,
			summary = $10,
			error_message = $11,
			started_at = $12,
			completed_at = $13
		WHERE id = $1::uuid
	`, j.ID, j.Status, j.ScannedObjects, j.SkippedExisting, j.AdoptedAssets, j.LinkedReplicas,
		j.PairedLivePhotos, j.QueuedDerivatives, j.FailedCount, j.Summary, j.ErrorMessage,
		j.StartedAt, j.CompletedAt)
	return mapPGError(err)
}

// ListScanJobs returns recent storage scan jobs with endpoint names.
func (s *Store) ListScanJobs(ctx context.Context, limit int) ([]domain.StorageScanJob, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	rows, err := s.pool.Query(ctx, `
		SELECT j.id::text, j.endpoint_id::text, e.name, j.prefix, j.upload_source,
			j.flatten_camera_dirs, j.trigger_replication, j.offload_compute, j.status,
			j.scanned_objects, j.skipped_existing, j.adopted_assets, j.linked_replicas,
			j.paired_live_photos, j.queued_derivatives, j.failed_count, j.summary,
			j.error_message, j.started_at, j.completed_at, j.created_at
		FROM storage_scan_jobs j
		JOIN storage_endpoints e ON e.id = j.endpoint_id
		ORDER BY j.created_at DESC
		LIMIT $1
	`, limit)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.StorageScanJob, 0)
	for rows.Next() {
		var j domain.StorageScanJob
		if err := rows.Scan(&j.ID, &j.EndpointID, &j.EndpointName, &j.Prefix, &j.UploadSource,
			&j.FlattenCameraDirs, &j.TriggerReplication, &j.OffloadCompute, &j.Status,
			&j.ScannedObjects, &j.SkippedExisting, &j.AdoptedAssets, &j.LinkedReplicas,
			&j.PairedLivePhotos, &j.QueuedDerivatives, &j.FailedCount, &j.Summary,
			&j.ErrorMessage, &j.StartedAt, &j.CompletedAt, &j.CreatedAt); err != nil {
			return nil, mapPGError(err)
		}
		out = append(out, j)
	}
	return out, mapPGError(rows.Err())
}

// ListEndpointReplicaIndex returns known storage_rel_path -> expected_size for O(1) incremental scanning.
func (s *Store) ListEndpointReplicaIndex(ctx context.Context, endpointID string) (map[string]int64, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT storage_rel_path, expected_size
		FROM asset_replicas
		WHERE endpoint_id = $1::uuid
	`, endpointID)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	idx := make(map[string]int64)
	for rows.Next() {
		var rel string
		var size int64
		if err := rows.Scan(&rel, &size); err != nil {
			return nil, mapPGError(err)
		}
		idx[rel] = size
	}
	return idx, mapPGError(rows.Err())
}

// EnqueueDerivativeTask inserts or resets a pending offloaded compute task for an asset.
func (s *Store) EnqueueDerivativeTask(ctx context.Context, assetID string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO derivative_tasks (asset_id, status)
		VALUES ($1::uuid, 'PENDING')
		ON CONFLICT (asset_id) DO UPDATE SET
			status = CASE WHEN derivative_tasks.status = 'COMPLETED' THEN 'COMPLETED' ELSE 'PENDING' END,
			updated_at = NOW()
	`, assetID)
	return mapPGError(err)
}

// ClaimNextDerivativeTask atomically claims the oldest PENDING (or stale CLAIMED) task using SKIP LOCKED.
func (s *Store) ClaimNextDerivativeTask(ctx context.Context, agentName string) (*domain.DerivativeTask, error) {
	var t domain.DerivativeTask
	err := s.pool.QueryRow(ctx, `
		WITH next_task AS (
			SELECT id FROM derivative_tasks
			WHERE attempts < 5
			  AND (status = 'PENDING'
			    OR (status = 'CLAIMED' AND claimed_at < NOW() - INTERVAL '10 minutes'))
			ORDER BY created_at ASC
			LIMIT 1
			FOR UPDATE SKIP LOCKED
		)
		UPDATE derivative_tasks d SET
			status = 'CLAIMED',
			claimed_by = $1,
			claimed_at = NOW(),
			attempts = d.attempts + 1,
			updated_at = NOW()
		FROM next_task
		WHERE d.id = next_task.id
		RETURNING d.id::text, d.asset_id::text, d.status, d.claimed_by, d.claimed_at,
			d.attempts, d.error_message, d.created_at, d.updated_at
	`, agentName).Scan(&t.ID, &t.AssetID, &t.Status, &t.ClaimedBy, &t.ClaimedAt,
		&t.Attempts, &t.ErrorMessage, &t.CreatedAt, &t.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, mapPGError(err)
	}
	return &t, nil
}

// GetDerivativeTask fetches one derivative compute task by ID.
func (s *Store) GetDerivativeTask(ctx context.Context, taskID string) (*domain.DerivativeTask, error) {
	var t domain.DerivativeTask
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, asset_id::text, status, claimed_by, claimed_at,
			attempts, error_message, created_at, updated_at
		FROM derivative_tasks
		WHERE id = $1::uuid
	`, taskID).Scan(&t.ID, &t.AssetID, &t.Status, &t.ClaimedBy, &t.ClaimedAt,
		&t.Attempts, &t.ErrorMessage, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return nil, mapPGError(err)
	}
	return &t, nil
}

// CompleteDerivativeTask marks a claimed task COMPLETED or FAILED.
func (s *Store) CompleteDerivativeTask(ctx context.Context, taskID string, errMsg string) (*domain.DerivativeTask, error) {
	status := "COMPLETED"
	var errPtr *string
	if errMsg != "" {
		status = "FAILED"
		msg := errMsg
		errPtr = &msg
	}
	var t domain.DerivativeTask
	err := s.pool.QueryRow(ctx, `
		UPDATE derivative_tasks SET
			status = $2,
			error_message = $3,
			updated_at = NOW()
		WHERE id = $1::uuid AND status IN ('CLAIMED', 'PENDING')
		RETURNING id::text, asset_id::text, status, claimed_by, claimed_at,
			attempts, error_message, created_at, updated_at
	`, taskID, status, errPtr).Scan(&t.ID, &t.AssetID, &t.Status, &t.ClaimedBy, &t.ClaimedAt,
		&t.Attempts, &t.ErrorMessage, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return nil, mapPGError(err)
	}
	return &t, nil
}
