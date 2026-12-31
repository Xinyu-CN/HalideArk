package repo

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"luminavault/backend/internal/domain"
)

const uploadSessionColumns = `
	id::text, filename, rel_path, mime_type, TRIM(expected_blake3),
	total_size, chunk_size, total_chunks, uploaded_chunks,
	upload_source, flatten_camera_dirs, policy_id::text, endpoint_ids::text[],
	tags, batch_id::text, live_photo_pair_key, pair_asset_id::text,
	is_public, status, asset_id::text, expires_at, created_at, updated_at
`

func scanUploadSession(row pgx.Row) (*domain.UploadSession, error) {
	var out domain.UploadSession
	var chunks32 []int32
	err := row.Scan(
		&out.ID, &out.Filename, &out.RelPath, &out.MimeType, &out.ExpectedBlake3,
		&out.TotalSize, &out.ChunkSize, &out.TotalChunks, &chunks32,
		&out.UploadSource, &out.FlattenCameraDirs, &out.PolicyID, &out.EndpointIDs,
		&out.Tags, &out.BatchID, &out.LivePhotoPairKey, &out.PairAssetID,
		&out.IsPublic, &out.Status, &out.AssetID, &out.ExpiresAt, &out.CreatedAt, &out.UpdatedAt,
	)
	if err != nil {
		return nil, mapPGError(err)
	}
	out.ExpectedBlake3 = strings.ToLower(strings.TrimSpace(out.ExpectedBlake3))
	out.UploadedChunks = int32SliceToInt(chunks32)
	out.EndpointIDs = nonNilSlice(out.EndpointIDs)
	out.Tags = nonNilSlice(out.Tags)
	return &out, nil
}

func int32SliceToInt(in []int32) []int {
	out := make([]int, len(in))
	for i, v := range in {
		out[i] = int(v)
	}
	return out
}

func intSliceToInt32Sorted(in []int) []int32 {
	if len(in) == 0 {
		return []int32{}
	}
	seen := make(map[int]struct{}, len(in))
	uniq := make([]int, 0, len(in))
	for _, v := range in {
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		uniq = append(uniq, v)
	}
	sort.Ints(uniq)
	out := make([]int32, len(uniq))
	for i, v := range uniq {
		out[i] = int32(v)
	}
	return out
}

// FindActiveUploadSession returns the most recent OPEN non-expired session matching expected_blake3 and total_size.
func (s *Store) FindActiveUploadSession(ctx context.Context, expectedBlake3 string, totalSize int64, now time.Time) (*domain.UploadSession, error) {
	return scanUploadSession(s.pool.QueryRow(ctx, `
		SELECT `+uploadSessionColumns+`
		FROM upload_sessions
		WHERE expected_blake3 = $1 AND total_size = $2 AND status = 'OPEN' AND expires_at > $3
		ORDER BY expires_at DESC, created_at DESC
		LIMIT 1
	`, strings.ToLower(strings.TrimSpace(expectedBlake3)), totalSize, now))
}

// CreateUploadSession inserts a new chunked upload session row.
func (s *Store) CreateUploadSession(ctx context.Context, in domain.UploadSession) (*domain.UploadSession, error) {
	endpointIDs := normalizeUUIDSlice(in.EndpointIDs)
	tags := normalizeTagNames(in.Tags)
	chunks := intSliceToInt32Sorted(in.UploadedChunks)
	status := in.Status
	if status == "" {
		status = "OPEN"
	}
	mimeType := strings.TrimSpace(in.MimeType)
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	return scanUploadSession(s.pool.QueryRow(ctx, `
		INSERT INTO upload_sessions (
			filename, rel_path, mime_type, expected_blake3,
			total_size, chunk_size, total_chunks, uploaded_chunks,
			upload_source, flatten_camera_dirs, policy_id, endpoint_ids,
			tags, batch_id, live_photo_pair_key, pair_asset_id,
			is_public, status, expires_at
		) VALUES (
			$1, $2, $3, $4,
			$5, $6, $7, $8::int[],
			$9, $10, $11::uuid, $12::uuid[],
			$13::text[], $14::uuid, $15, $16::uuid,
			$17, $18, $19
		)
		RETURNING `+uploadSessionColumns,
		in.Filename, in.RelPath, mimeType, strings.ToLower(strings.TrimSpace(in.ExpectedBlake3)),
		in.TotalSize, in.ChunkSize, in.TotalChunks, chunks,
		in.UploadSource, in.FlattenCameraDirs, in.PolicyID, endpointIDs,
		tags, in.BatchID, in.LivePhotoPairKey, in.PairAssetID,
		in.IsPublic, status, in.ExpiresAt,
	))
}

// GetUploadSession fetches one upload session by UUID.
func (s *Store) GetUploadSession(ctx context.Context, sessionID string) (*domain.UploadSession, error) {
	return scanUploadSession(s.pool.QueryRow(ctx, `
		SELECT `+uploadSessionColumns+`
		FROM upload_sessions
		WHERE id = $1::uuid
	`, sessionID))
}

// AddUploadSessionChunk atomically adds partNumber to uploaded_chunks (sorted and deduplicated).
func (s *Store) AddUploadSessionChunk(ctx context.Context, sessionID string, partNumber int) (*domain.UploadSession, error) {
	return scanUploadSession(s.pool.QueryRow(ctx, `
		UPDATE upload_sessions
		SET uploaded_chunks = ARRAY(
				SELECT DISTINCT u
				FROM UNNEST(array_append(uploaded_chunks, $2::int)) AS u
				ORDER BY u
			),
			updated_at = NOW()
		WHERE id = $1::uuid AND status = 'OPEN'
		RETURNING `+uploadSessionColumns,
		sessionID, int32(partNumber),
	))
}

// UpdateUploadSessionChunks replaces uploaded_chunks with the reconciled sorted slice.
func (s *Store) UpdateUploadSessionChunks(ctx context.Context, sessionID string, uploadedChunks []int) (*domain.UploadSession, error) {
	return scanUploadSession(s.pool.QueryRow(ctx, `
		UPDATE upload_sessions
		SET uploaded_chunks = $2::int[], updated_at = NOW()
		WHERE id = $1::uuid
		RETURNING `+uploadSessionColumns,
		sessionID, intSliceToInt32Sorted(uploadedChunks),
	))
}

// UpdateUploadSessionStatus updates session lifecycle status and optional finalized asset_id.
// Transitions into COMPLETING require the current status to be OPEN (compare-and-swap).
func (s *Store) UpdateUploadSessionStatus(ctx context.Context, sessionID, status string, assetID *string) (*domain.UploadSession, error) {
	sess, err := scanUploadSession(s.pool.QueryRow(ctx, `
		UPDATE upload_sessions
		SET status = $2, asset_id = COALESCE($3::uuid, asset_id), updated_at = NOW()
		WHERE id = $1::uuid AND ($2 <> 'COMPLETING' OR status = 'OPEN')
		RETURNING `+uploadSessionColumns,
		sessionID, status, assetID,
	))
	if err != nil && status == "COMPLETING" && errors.Is(err, domain.ErrNotFound) {
		if existing, gerr := s.GetUploadSession(ctx, sessionID); gerr == nil && existing != nil {
			return nil, domain.ErrConflict
		}
	}
	return sess, err
}

// ExpireStaleUploadSessions marks expired OPEN (or long-abandoned COMPLETING) sessions as EXPIRED
// and returns their IDs so on-disk chunk directories can be removed.
func (s *Store) ExpireStaleUploadSessions(ctx context.Context, now time.Time) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		UPDATE upload_sessions
		SET status = 'EXPIRED', updated_at = NOW()
		WHERE (status = 'OPEN' AND expires_at <= $1)
		   OR (status = 'COMPLETING' AND expires_at <= $2)
		RETURNING id::text
	`, now, now.Add(-time.Hour))
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, mapPGError(err)
		}
		ids = append(ids, id)
	}
	return ids, mapPGError(rows.Err())
}
