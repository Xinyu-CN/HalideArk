package repo

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"luminavault/backend/internal/domain"
)

const assetSelectSQL = `
	SELECT
		a.id::text, a.folder_id::text, f.display_path, a.upload_batch_id::text,
		a.media_type, a.original_filename, a.original_rel_path,
		TRIM(a.primary_blake3), NULLIF(TRIM(a.live_video_blake3), ''), a.live_content_id,
		a.live_video_filename, a.live_video_rel_path,
		a.mime_type, a.live_video_mime_type,
		a.file_size, a.live_video_size,
		a.width, a.height, a.duration_ms, a.video_codec, a.fps,
		a.thumbhash, a.thumb_ready, a.preview_ready,
		a.public_edge_url, a.public_edge_thumb_url,
		a.upload_source, a.title, a.description, a.captured_at,
		a.camera_make, a.camera_model, a.lens_model,
		a.focal_length_mm, a.aperture, a.shutter_speed, a.shutter_seconds, a.iso,
		a.gps_lat, a.gps_lon, a.exif_raw, a.is_public,
		a.created_at, a.updated_at
	FROM assets a
	LEFT JOIN folders f ON f.id = a.folder_id
`

func scanAsset(row pgx.Row) (*domain.Asset, error) {
	var a domain.Asset
	var mediaType string
	var exifRaw []byte
	err := row.Scan(
		&a.ID, &a.FolderID, &a.FolderPath, &a.UploadBatchID,
		&mediaType, &a.OriginalFilename, &a.OriginalRelPath,
		&a.PrimaryBlake3, &a.LiveVideoBlake3, &a.LiveContentID,
		&a.LiveVideoFilename, &a.LiveVideoRelPath,
		&a.MimeType, &a.LiveVideoMimeType,
		&a.FileSize, &a.LiveVideoSize,
		&a.Width, &a.Height, &a.DurationMS, &a.VideoCodec, &a.FPS,
		&a.ThumbHash, &a.ThumbReady, &a.PreviewReady,
		&a.PublicEdgeURL, &a.PublicEdgeThumbURL,
		&a.UploadSource, &a.Title, &a.Description, &a.CapturedAt,
		&a.CameraMake, &a.CameraModel, &a.LensModel,
		&a.FocalLengthMM, &a.Aperture, &a.ShutterSpeed, &a.ShutterSeconds, &a.ISO,
		&a.GPSLat, &a.GPSLon, &exifRaw, &a.IsPublic,
		&a.CreatedAt, &a.UpdatedAt,
	)
	if err != nil {
		return nil, mapPGError(err)
	}
	a.MediaType = domain.MediaType(mediaType)
	a.ExifRaw = unmarshalJSONMap(exifRaw)
	a.Tags = []domain.Tag{}
	a.Replicas = []domain.AssetReplica{}
	return &a, nil
}

func scanAssets(rows pgx.Rows) ([]domain.Asset, error) {
	out := make([]domain.Asset, 0)
	for rows.Next() {
		a, err := scanAsset(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	if err := rows.Err(); err != nil {
		return nil, mapPGError(err)
	}
	return out, nil
}

func escapeLikePattern(q string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(strings.TrimSpace(q)) + "%"
}

func (s *Store) hydrateAssets(ctx context.Context, assets []domain.Asset) error {
	if len(assets) == 0 {
		return nil
	}
	ids := make([]string, len(assets))
	for i := range assets {
		ids[i] = assets[i].ID
	}
	tagsByAsset, err := s.listTagsForAssets(ctx, ids)
	if err != nil {
		return err
	}
	replicasByAsset, err := s.listReplicasForAssets(ctx, ids)
	if err != nil {
		return err
	}
	for i := range assets {
		if t := tagsByAsset[assets[i].ID]; t != nil {
			assets[i].Tags = t
		}
		if r := replicasByAsset[assets[i].ID]; r != nil {
			assets[i].Replicas = r
		}
	}
	return nil
}

// CreateUploadBatch inserts a new upload batch row.
func (s *Store) CreateUploadBatch(ctx context.Context, b domain.UploadBatch) (*domain.UploadBatch, error) {
	endpointIDs := normalizeUUIDSlice(b.EndpointIDs)
	var out domain.UploadBatch
	err := s.pool.QueryRow(ctx, `
		INSERT INTO upload_batches (upload_source, flatten_camera_dirs, policy_id, endpoint_ids, status)
		VALUES ($1, $2, $3::uuid, $4::uuid[], 'OPEN')
		RETURNING id::text, upload_source, flatten_camera_dirs, policy_id::text, endpoint_ids::text[],
			status, total_files, paired_live_photos, created_at, finalized_at
	`, b.UploadSource, b.FlattenCameraDirs, b.PolicyID, endpointIDs).Scan(
		&out.ID, &out.UploadSource, &out.FlattenCameraDirs, &out.PolicyID, &out.EndpointIDs,
		&out.Status, &out.TotalFiles, &out.PairedLivePhotos, &out.CreatedAt, &out.FinalizedAt,
	)
	if err != nil {
		return nil, mapPGError(err)
	}
	out.EndpointIDs = nonNilSlice(out.EndpointIDs)
	return &out, nil
}

// GetUploadBatch fetches an upload batch by ID.
func (s *Store) GetUploadBatch(ctx context.Context, batchID string) (*domain.UploadBatch, error) {
	var out domain.UploadBatch
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, upload_source, flatten_camera_dirs, policy_id::text, endpoint_ids::text[],
			status, total_files, paired_live_photos, created_at, finalized_at
		FROM upload_batches WHERE id = $1::uuid
	`, batchID).Scan(
		&out.ID, &out.UploadSource, &out.FlattenCameraDirs, &out.PolicyID, &out.EndpointIDs,
		&out.Status, &out.TotalFiles, &out.PairedLivePhotos, &out.CreatedAt, &out.FinalizedAt,
	)
	if err != nil {
		return nil, mapPGError(err)
	}
	out.EndpointIDs = nonNilSlice(out.EndpointIDs)
	return &out, nil
}

// IncrementUploadBatchFiles increments total_files and paired_live_photos counters.
func (s *Store) IncrementUploadBatchFiles(ctx context.Context, batchID string, filesDelta, pairedDelta int) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE upload_batches
		SET total_files = total_files + $2, paired_live_photos = paired_live_photos + $3
		WHERE id = $1::uuid
	`, batchID, filesDelta, pairedDelta)
	return mapPGError(err)
}

// FinalizeUploadBatch updates batch status, paired count, and finalized_at timestamp.
func (s *Store) FinalizeUploadBatch(ctx context.Context, batchID, status string, pairedCount int, finalizedAt *time.Time) (*domain.UploadBatch, error) {
	var out domain.UploadBatch
	err := s.pool.QueryRow(ctx, `
		UPDATE upload_batches
		SET status = $2, paired_live_photos = $3, finalized_at = COALESCE($4, finalized_at)
		WHERE id = $1::uuid
		RETURNING id::text, upload_source, flatten_camera_dirs, policy_id::text, endpoint_ids::text[],
			status, total_files, paired_live_photos, created_at, finalized_at
	`, batchID, status, pairedCount, finalizedAt).Scan(
		&out.ID, &out.UploadSource, &out.FlattenCameraDirs, &out.PolicyID, &out.EndpointIDs,
		&out.Status, &out.TotalFiles, &out.PairedLivePhotos, &out.CreatedAt, &out.FinalizedAt,
	)
	if err != nil {
		return nil, mapPGError(err)
	}
	out.EndpointIDs = nonNilSlice(out.EndpointIDs)
	return &out, nil
}

// ListBatchAssets returns all assets belonging to an upload batch.
func (s *Store) ListBatchAssets(ctx context.Context, batchID string) ([]domain.Asset, error) {
	rows, err := s.pool.Query(ctx, assetSelectSQL+` WHERE a.upload_batch_id = $1::uuid ORDER BY a.created_at ASC`, batchID)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	assets, err := scanAssets(rows)
	if err != nil {
		return nil, err
	}
	if err := s.hydrateAssets(ctx, assets); err != nil {
		return nil, err
	}
	return assets, nil
}

// PrecheckBlake3 checks which BLAKE3 hashes already exist as primary or Live Photo motion components.
func (s *Store) PrecheckBlake3(ctx context.Context, hashes []string) (map[string]string, error) {
	cleaned := make([]string, 0, len(hashes))
	for _, h := range hashes {
		h = strings.ToLower(strings.TrimSpace(h))
		if h != "" {
			cleaned = append(cleaned, h)
		}
	}
	found := make(map[string]string)
	if len(cleaned) == 0 {
		return found, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT TRIM(primary_blake3), id::text FROM assets WHERE primary_blake3 = ANY($1::char(64)[])
		UNION
		SELECT TRIM(live_video_blake3), id::text FROM assets WHERE live_video_blake3 = ANY($1::char(64)[])
	`, cleaned)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var h, id string
		if err := rows.Scan(&h, &id); err != nil {
			return nil, mapPGError(err)
		}
		found[strings.ToLower(h)] = id
	}
	return found, mapPGError(rows.Err())
}

// ListReplicaHealthSummary aggregates replica counts and healthy endpoint IDs for a batch of assets.
func (s *Store) ListReplicaHealthSummary(ctx context.Context, assetIDs []string) (map[string]domain.ReplicaHealthSummary, error) {
	ids := normalizeUUIDSlice(assetIDs)
	out := make(map[string]domain.ReplicaHealthSummary, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT
			asset_id::text,
			COUNT(*)::int AS total_replicas,
			COUNT(*) FILTER (WHERE status = 'HEALTHY')::int AS healthy_replicas,
			COALESCE(ARRAY_AGG(DISTINCT endpoint_id::text ORDER BY endpoint_id::text) FILTER (WHERE status = 'HEALTHY'), '{}'::text[]) AS endpoint_ids
		FROM asset_replicas
		WHERE asset_id = ANY($1::uuid[])
		GROUP BY asset_id
	`, ids)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var assetID string
		var sum domain.ReplicaHealthSummary
		if err := rows.Scan(&assetID, &sum.TotalReplicas, &sum.HealthyReplicas, &sum.EndpointIDs); err != nil {
			return nil, mapPGError(err)
		}
		sum.EndpointIDs = nonNilSlice(sum.EndpointIDs)
		out[assetID] = sum
	}
	return out, mapPGError(rows.Err())
}

// CreateAsset inserts a new logical asset row and returns it hydrated.
func (s *Store) CreateAsset(ctx context.Context, a domain.Asset) (*domain.Asset, error) {
	exifJSON, err := marshalJSONMap(a.ExifRaw)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid exif json", domain.ErrBadRequest)
	}
	var id string
	err = s.pool.QueryRow(ctx, `
		INSERT INTO assets (
			folder_id, upload_batch_id, media_type, original_filename, original_rel_path,
			primary_blake3, live_video_blake3, live_content_id, live_video_filename, live_video_rel_path,
			mime_type, live_video_mime_type, file_size, live_video_size,
			width, height, duration_ms, video_codec, fps,
			thumbhash, thumb_ready, preview_ready, public_edge_url, public_edge_thumb_url,
			upload_source, title, description, captured_at,
			camera_make, camera_model, lens_model,
			focal_length_mm, aperture, shutter_speed, shutter_seconds, iso,
			gps_lat, gps_lon, exif_raw, is_public
		) VALUES (
			$1::uuid, $2::uuid, $3, $4, $5,
			$6, $7, $8, $9, $10,
			$11, $12, $13, $14,
			$15, $16, $17, $18, $19,
			$20, $21, $22, $23, $24,
			$25, $26, $27, $28,
			$29, $30, $31,
			$32, $33, $34, $35, $36,
			$37, $38, $39::jsonb, $40
		)
		RETURNING id::text
	`,
		a.FolderID, a.UploadBatchID, string(a.MediaType), a.OriginalFilename, a.OriginalRelPath,
		strings.ToLower(a.PrimaryBlake3), a.LiveVideoBlake3, a.LiveContentID, a.LiveVideoFilename, a.LiveVideoRelPath,
		a.MimeType, a.LiveVideoMimeType, a.FileSize, a.LiveVideoSize,
		a.Width, a.Height, a.DurationMS, a.VideoCodec, a.FPS,
		a.ThumbHash, a.ThumbReady, a.PreviewReady, a.PublicEdgeURL, a.PublicEdgeThumbURL,
		a.UploadSource, a.Title, a.Description, a.CapturedAt,
		a.CameraMake, a.CameraModel, a.LensModel,
		a.FocalLengthMM, a.Aperture, a.ShutterSpeed, a.ShutterSeconds, a.ISO,
		a.GPSLat, a.GPSLon, exifJSON, a.IsPublic,
	).Scan(&id)
	if err != nil {
		return nil, mapPGError(err)
	}
	return s.GetAsset(ctx, id)
}

// GetAsset returns one hydrated asset by UUID.
func (s *Store) GetAsset(ctx context.Context, assetID string) (*domain.Asset, error) {
	a, err := scanAsset(s.pool.QueryRow(ctx, assetSelectSQL+` WHERE a.id = $1::uuid`, assetID))
	if err != nil {
		return nil, err
	}
	slice := []domain.Asset{*a}
	if err := s.hydrateAssets(ctx, slice); err != nil {
		return nil, err
	}
	return &slice[0], nil
}

// GetAssetByPrimaryBlake3 fetches an asset matching a primary BLAKE3 hash.
func (s *Store) GetAssetByPrimaryBlake3(ctx context.Context, hash string) (*domain.Asset, error) {
	a, err := scanAsset(s.pool.QueryRow(ctx, assetSelectSQL+` WHERE a.primary_blake3 = $1`, strings.ToLower(strings.TrimSpace(hash))))
	if err != nil {
		return nil, err
	}
	slice := []domain.Asset{*a}
	if err := s.hydrateAssets(ctx, slice); err != nil {
		return nil, err
	}
	return &slice[0], nil
}

// UpdateAssetFields describes mutable scalar fields for PATCH /assets/{assetId}.
type UpdateAssetFields struct {
	Title        *string
	Description  *string
	UploadSource *string
	SetFolder    bool
	FolderID     *string
	IsPublic     *bool
}

// UpdateAsset applies partial metadata updates to an asset.
func (s *Store) UpdateAsset(ctx context.Context, assetID string, in UpdateAssetFields) (*domain.Asset, error) {
	sets := []string{"updated_at = NOW()"}
	args := []any{assetID}
	if in.Title != nil {
		args = append(args, *in.Title)
		sets = append(sets, fmt.Sprintf("title = $%d", len(args)))
	}
	if in.Description != nil {
		args = append(args, *in.Description)
		sets = append(sets, fmt.Sprintf("description = $%d", len(args)))
	}
	if in.UploadSource != nil {
		args = append(args, *in.UploadSource)
		sets = append(sets, fmt.Sprintf("upload_source = $%d", len(args)))
	}
	if in.SetFolder {
		args = append(args, in.FolderID)
		sets = append(sets, fmt.Sprintf("folder_id = $%d::uuid", len(args)))
	}
	if in.IsPublic != nil {
		args = append(args, *in.IsPublic)
		sets = append(sets, fmt.Sprintf("is_public = $%d", len(args)))
	}
	q := `UPDATE assets SET ` + strings.Join(sets, ", ") + ` WHERE id = $1::uuid`
	tag, err := s.pool.Exec(ctx, q, args...)
	if err != nil {
		return nil, mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return nil, domain.ErrNotFound
	}
	return s.GetAsset(ctx, assetID)
}

// UpdateAssetDerivatives updates thumbhash, readiness flags, dimensions, and public edge URLs.
func (s *Store) UpdateAssetDerivatives(ctx context.Context, assetID, thumbHash string, thumbReady, previewReady bool, width, height int, edgeURL, edgeThumbURL *string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE assets
		SET thumbhash = CASE WHEN $2 <> '' THEN $2 ELSE thumbhash END,
			thumb_ready = $3,
			preview_ready = $4,
			width = CASE WHEN $5 > 0 THEN $5 ELSE width END,
			height = CASE WHEN $6 > 0 THEN $6 ELSE height END,
			public_edge_url = COALESCE($7, public_edge_url),
			public_edge_thumb_url = COALESCE($8, public_edge_thumb_url),
			updated_at = NOW()
		WHERE id = $1::uuid
	`, assetID, thumbHash, thumbReady, previewReady, width, height, edgeURL, edgeThumbURL)
	return mapPGError(err)
}

// UpdateAssetVideoMetadata persists offloaded ffprobe video metadata without overwriting non-empty existing fields.
func (s *Store) UpdateAssetVideoMetadata(ctx context.Context, assetID string, durationMS *int, videoCodec *string, fps *float64) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE assets
		SET duration_ms = COALESCE($2, duration_ms),
			video_codec = COALESCE($3, video_codec),
			fps = COALESCE($4, fps),
			updated_at = NOW()
		WHERE id = $1::uuid
	`, assetID, durationMS, videoCodec, fps)
	return mapPGError(err)
}

// UpdateAssetEdgeURLs sets public_edge_url and public_edge_thumb_url for an asset.
func (s *Store) UpdateAssetEdgeURLs(ctx context.Context, assetID string, edgeURL, edgeThumbURL *string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE assets
		SET public_edge_url = $2, public_edge_thumb_url = $3, updated_at = NOW()
		WHERE id = $1::uuid
	`, assetID, edgeURL, edgeThumbURL)
	return mapPGError(err)
}

// UpdateAssetRelPath updates original_rel_path (or live_video_rel_path for LIVE_VIDEO) on an asset.
func (s *Store) UpdateAssetRelPath(ctx context.Context, assetID string, component domain.ComponentType, newRelPath string) error {
	col := "original_rel_path"
	if component == domain.ComponentLiveVideo {
		col = "live_video_rel_path"
	}
	_, err := s.pool.Exec(ctx, `UPDATE assets SET `+col+` = $2, updated_at = NOW() WHERE id = $1::uuid`, assetID, newRelPath)
	return mapPGError(err)
}

// PromoteAssetToLivePhoto merges a standalone motion clip asset into a photo asset as a LIVE_PHOTO.
// Replicas of the motion asset are reassigned to the photo asset as LIVE_VIDEO, and the standalone
// motion asset row is deleted atomically.
func (s *Store) PromoteAssetToLivePhoto(ctx context.Context, photoAssetID, motionAssetID string, durationMS *int, videoCodec *string, fps *float64) (*domain.Asset, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	motion, err := scanAsset(tx.QueryRow(ctx, assetSelectSQL+` WHERE a.id = $1::uuid FOR UPDATE OF a`, motionAssetID))
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE assets
		SET media_type = 'LIVE_PHOTO',
			live_video_blake3 = $2,
			live_content_id = COALESCE(live_content_id, $3),
			live_video_filename = $4,
			live_video_rel_path = $5,
			live_video_mime_type = $6,
			live_video_size = $7,
			duration_ms = COALESCE($8, duration_ms),
			video_codec = COALESCE($9, video_codec),
			fps = COALESCE($10, fps),
			updated_at = NOW()
		WHERE id = $1::uuid
	`, photoAssetID, strings.ToLower(motion.PrimaryBlake3), motion.LiveContentID,
		motion.OriginalFilename, motion.OriginalRelPath, motion.MimeType, motion.FileSize,
		durationMS, videoCodec, fps); err != nil {
		return nil, mapPGError(err)
	}
	// Delete any conflicting LIVE_VIDEO replica rows on photoAssetID before reassigning.
	if _, err := tx.Exec(ctx, `
		DELETE FROM asset_replicas p
		USING asset_replicas m
		WHERE p.asset_id = $1::uuid AND p.component_type = 'LIVE_VIDEO'
			AND m.asset_id = $2::uuid AND m.component_type = 'PRIMARY'
			AND p.endpoint_id = m.endpoint_id
	`, photoAssetID, motionAssetID); err != nil {
		return nil, mapPGError(err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE asset_replicas
		SET asset_id = $1::uuid, component_type = 'LIVE_VIDEO', updated_at = NOW()
		WHERE asset_id = $2::uuid AND component_type = 'PRIMARY'
	`, photoAssetID, motionAssetID); err != nil {
		return nil, mapPGError(err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM assets WHERE id = $1::uuid`, motionAssetID); err != nil {
		return nil, mapPGError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, mapPGError(err)
	}
	return s.GetAsset(ctx, photoAssetID)
}

// DeleteAsset deletes an asset record by UUID.
func (s *Store) DeleteAsset(ctx context.Context, assetID string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM assets WHERE id = $1::uuid`, assetID)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// ListUploadSources returns all non-empty distinct upload_source values.
func (s *Store) ListUploadSources(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT upload_source FROM assets
		WHERE upload_source <> ''
		ORDER BY upload_source ASC
	`)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var src string
		if err := rows.Scan(&src); err != nil {
			return nil, mapPGError(err)
		}
		out = append(out, src)
	}
	return out, mapPGError(rows.Err())
}

// ListAssets executes a multi-dimensional filter query over assets.
func (s *Store) ListAssets(ctx context.Context, filter domain.AssetFilter) ([]domain.Asset, int, error) {
	conds := []string{"1=1"}
	args := make([]any, 0, 12)
	add := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if filter.FolderID != nil && *filter.FolderID != "" {
		p := add(*filter.FolderID)
		if filter.IncludeSubfolders {
			conds = append(conds, fmt.Sprintf("f.tree_path <@ (SELECT tree_path FROM folders WHERE id = %s::uuid)", p))
		} else {
			conds = append(conds, fmt.Sprintf("a.folder_id = %s::uuid", p))
		}
	}
	if filter.MediaType != nil && *filter.MediaType != "" {
		conds = append(conds, "a.media_type = "+add(string(*filter.MediaType)))
	}
	if filter.UploadSource != nil && *filter.UploadSource != "" {
		conds = append(conds, "a.upload_source = "+add(*filter.UploadSource))
	}
	if filter.CameraModel != nil && *filter.CameraModel != "" {
		conds = append(conds, "a.camera_model = "+add(*filter.CameraModel))
	}
	if filter.LensModel != nil && *filter.LensModel != "" {
		conds = append(conds, "a.lens_model = "+add(*filter.LensModel))
	}
	if filter.FocalMin != nil {
		conds = append(conds, "a.focal_length_mm >= "+add(*filter.FocalMin))
	}
	if filter.FocalMax != nil {
		conds = append(conds, "a.focal_length_mm <= "+add(*filter.FocalMax))
	}
	if filter.ISOMin != nil {
		conds = append(conds, "a.iso >= "+add(*filter.ISOMin))
	}
	if filter.ISOMax != nil {
		conds = append(conds, "a.iso <= "+add(*filter.ISOMax))
	}
	if filter.CapturedFrom != nil {
		conds = append(conds, "a.captured_at >= "+add(*filter.CapturedFrom))
	}
	if filter.CapturedTo != nil {
		conds = append(conds, "a.captured_at <= "+add(*filter.CapturedTo))
	}
	if filter.IsPublic != nil {
		conds = append(conds, "a.is_public = "+add(*filter.IsPublic))
	}
	if tags := normalizeTagNames(filter.Tags); len(tags) > 0 {
		tp := add(tags)
		cp := add(len(tags))
		conds = append(conds, fmt.Sprintf(`
			a.id IN (
				SELECT at.asset_id FROM asset_tags at
				JOIN tags t ON t.id = at.tag_id
				WHERE t.name = ANY(%s::text[])
				GROUP BY at.asset_id
				HAVING COUNT(DISTINCT t.name) = %s
			)
		`, tp, cp))
	}
	if filter.Query != nil && strings.TrimSpace(*filter.Query) != "" {
		pat := escapeLikePattern(*filter.Query)
		p := add(pat)
		conds = append(conds, fmt.Sprintf(`(
			a.original_filename ILIKE %s ESCAPE '\' OR
			a.title ILIKE %s ESCAPE '\' OR
			a.description ILIKE %s ESCAPE '\' OR
			COALESCE(a.camera_model, '') ILIKE %s ESCAPE '\' OR
			COALESCE(a.lens_model, '') ILIKE %s ESCAPE '\' OR
			a.upload_source ILIKE %s ESCAPE '\' OR
			a.exif_raw::text ILIKE %s ESCAPE '\'
		)`, p, p, p, p, p, p, p))
	}
	whereSQL := " WHERE " + strings.Join(conds, " AND ")

	var total int
	countSQL := `SELECT COUNT(*)::int FROM assets a LEFT JOIN folders f ON f.id = a.folder_id` + whereSQL
	if err := s.pool.QueryRow(ctx, countSQL, args...).Scan(&total); err != nil {
		return nil, 0, mapPGError(err)
	}

	_, pageSize, offset := normalizePage(filter.Page, filter.PageSize)
	limitPlaceholder := add(pageSize)
	offsetPlaceholder := add(offset)
	querySQL := assetSelectSQL + whereSQL +
		` ORDER BY a.captured_at DESC NULLS LAST, a.created_at DESC LIMIT ` + limitPlaceholder + ` OFFSET ` + offsetPlaceholder
	rows, err := s.pool.Query(ctx, querySQL, args...)
	if err != nil {
		return nil, 0, mapPGError(err)
	}
	defer rows.Close()
	assets, err := scanAssets(rows)
	if err != nil {
		return nil, 0, err
	}
	if err := s.hydrateAssets(ctx, assets); err != nil {
		return nil, 0, err
	}
	return assets, total, nil
}

// BatchTagAssets adds and/or removes tags on the given asset IDs inside one transaction.
func (s *Store) BatchTagAssets(ctx context.Context, assetIDs, addTags, removeTags []string) (int, error) {
	ids := normalizeUUIDSlice(assetIDs)
	if len(ids) == 0 {
		return 0, nil
	}
	addList := normalizeTagNames(addTags)
	rmList := normalizeTagNames(removeTags)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, mapPGError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if len(addList) > 0 {
		for _, name := range addList {
			if _, err := tx.Exec(ctx, `INSERT INTO tags (name) VALUES ($1) ON CONFLICT (name) DO NOTHING`, name); err != nil {
				return 0, mapPGError(err)
			}
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO asset_tags (asset_id, tag_id)
			SELECT a.id, t.id
			FROM assets a
			CROSS JOIN tags t
			WHERE a.id = ANY($1::uuid[]) AND t.name = ANY($2::text[])
			ON CONFLICT DO NOTHING
		`, ids, addList); err != nil {
			return 0, mapPGError(err)
		}
	}
	if len(rmList) > 0 {
		if _, err := tx.Exec(ctx, `
			DELETE FROM asset_tags at
			USING tags t
			WHERE at.tag_id = t.id AND at.asset_id = ANY($1::uuid[]) AND t.name = ANY($2::text[])
		`, ids, rmList); err != nil {
			return 0, mapPGError(err)
		}
	}
	var affected int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*)::int FROM assets WHERE id = ANY($1::uuid[])`, ids).Scan(&affected); err != nil {
		return 0, mapPGError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, mapPGError(err)
	}
	return affected, nil
}

// BatchUpdateAssets updates is_public, folder_id, or upload_source across multiple assets.
func (s *Store) BatchUpdateAssets(ctx context.Context, assetIDs []string, isPublic *bool, folderID *string, setFolder bool, uploadSource *string) (int, error) {
	ids := normalizeUUIDSlice(assetIDs)
	if len(ids) == 0 {
		return 0, nil
	}
	sets := []string{"updated_at = NOW()"}
	args := []any{ids}
	if isPublic != nil {
		args = append(args, *isPublic)
		sets = append(sets, fmt.Sprintf("is_public = $%d", len(args)))
	}
	if setFolder {
		args = append(args, folderID)
		sets = append(sets, fmt.Sprintf("folder_id = $%d::uuid", len(args)))
	}
	if uploadSource != nil {
		args = append(args, *uploadSource)
		sets = append(sets, fmt.Sprintf("upload_source = $%d", len(args)))
	}
	tag, err := s.pool.Exec(ctx, `UPDATE assets SET `+strings.Join(sets, ", ")+` WHERE id = ANY($1::uuid[])`, args...)
	if err != nil {
		return 0, mapPGError(err)
	}
	return int(tag.RowsAffected()), nil
}

// ListPublicGalleryAssets returns assets marked public or included in any public album.
func (s *Store) ListPublicGalleryAssets(ctx context.Context, mediaType *domain.MediaType, page, pageSize int) ([]domain.Asset, int, error) {
	conds := []string{`(a.is_public = TRUE OR EXISTS (
		SELECT 1 FROM album_items ai JOIN albums al ON al.id = ai.album_id
		WHERE ai.asset_id = a.id AND al.is_public = TRUE
	))`}
	args := make([]any, 0, 3)
	if mediaType != nil && *mediaType != "" {
		args = append(args, string(*mediaType))
		conds = append(conds, fmt.Sprintf("a.media_type = $%d", len(args)))
	}
	whereSQL := " WHERE " + strings.Join(conds, " AND ")
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*)::int FROM assets a`+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, mapPGError(err)
	}
	_, ps, offset := normalizePage(page, pageSize)
	args = append(args, ps, offset)
	rows, err := s.pool.Query(ctx, assetSelectSQL+whereSQL+
		fmt.Sprintf(` ORDER BY a.captured_at DESC NULLS LAST, a.created_at DESC LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, mapPGError(err)
	}
	defer rows.Close()
	assets, err := scanAssets(rows)
	if err != nil {
		return nil, 0, err
	}
	if err := s.hydrateAssets(ctx, assets); err != nil {
		return nil, 0, err
	}
	return assets, total, nil
}

// FindPublicAlbumForAsset returns the matching public album containing assetID if one exists.
func (s *Store) FindPublicAlbumForAsset(ctx context.Context, assetID string, albumSlug string) (*domain.Album, error) {
	q := albumSelectSQL + `
		JOIN album_items ai ON ai.album_id = al.id
		WHERE al.is_public = TRUE AND ai.asset_id = $1::uuid
	`
	args := []any{assetID}
	if albumSlug != "" {
		q += ` AND al.slug = $2`
		args = append(args, albumSlug)
	}
	q += ` ORDER BY al.allow_original DESC, al.sort_order ASC LIMIT 1`
	al, err := scanAlbum(s.pool.QueryRow(ctx, q, args...))
	if err != nil {
		return nil, err
	}
	return al, nil
}

// FindPublicAlbumsForAssets batch-resolves the highest-priority public album for each asset ID.
func (s *Store) FindPublicAlbumsForAssets(ctx context.Context, assetIDs []string) (map[string]domain.Album, error) {
	out := make(map[string]domain.Album, len(assetIDs))
	ids := normalizeUUIDSlice(assetIDs)
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT ON (ai.asset_id)
			ai.asset_id::text,
			al.id::text, al.slug, al.title, al.description, al.cover_asset_id::text,
			al.is_public, al.allow_original, al.enable_visible_watermark, al.watermark_text,
			al.sort_order, 0 AS asset_count, al.created_at, al.updated_at
		FROM album_items ai
		JOIN albums al ON al.id = ai.album_id
		WHERE al.is_public = TRUE AND ai.asset_id = ANY($1::uuid[])
		ORDER BY ai.asset_id, al.allow_original DESC, al.sort_order ASC
	`, ids)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var assetID string
		var al domain.Album
		if err := rows.Scan(
			&assetID,
			&al.ID, &al.Slug, &al.Title, &al.Description, &al.CoverAssetID,
			&al.IsPublic, &al.AllowOriginal, &al.EnableVisibleWatermark, &al.WatermarkText,
			&al.SortOrder, &al.AssetCount, &al.CreatedAt, &al.UpdatedAt,
		); err != nil {
			return nil, mapPGError(err)
		}
		out[assetID] = al
	}
	return out, mapPGError(rows.Err())
}
