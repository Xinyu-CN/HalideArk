package repo

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"luminavault/backend/internal/domain"
)

const albumSelectSQL = `
	SELECT
		al.id::text, al.slug, al.title, al.description, al.cover_asset_id::text,
		al.is_public, al.allow_original, al.enable_visible_watermark, al.watermark_text,
		al.sort_order,
		(SELECT COUNT(*)::int FROM album_items ai WHERE ai.album_id = al.id) AS asset_count,
		al.created_at, al.updated_at
	FROM albums al
`

func scanAlbum(row pgx.Row) (*domain.Album, error) {
	var al domain.Album
	err := row.Scan(
		&al.ID, &al.Slug, &al.Title, &al.Description, &al.CoverAssetID,
		&al.IsPublic, &al.AllowOriginal, &al.EnableVisibleWatermark, &al.WatermarkText,
		&al.SortOrder, &al.AssetCount, &al.CreatedAt, &al.UpdatedAt,
	)
	if err != nil {
		return nil, mapPGError(err)
	}
	if al.CoverAssetID != nil && *al.CoverAssetID != "" {
		u := fmt.Sprintf("/api/v1/public/assets/%s/thumb", *al.CoverAssetID)
		if !al.IsPublic {
			u = fmt.Sprintf("/api/v1/assets/%s/thumb", *al.CoverAssetID)
		}
		al.CoverThumbURL = &u
	}
	return &al, nil
}

// ListAlbums returns all albums (or only public albums when onlyPublic is true).
func (s *Store) ListAlbums(ctx context.Context, onlyPublic bool) ([]domain.Album, error) {
	q := albumSelectSQL
	if onlyPublic {
		q += ` WHERE al.is_public = TRUE`
	}
	q += ` ORDER BY al.sort_order ASC, al.created_at DESC`
	rows, err := s.pool.Query(ctx, q)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.Album, 0)
	for rows.Next() {
		al, err := scanAlbum(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *al)
	}
	return out, mapPGError(rows.Err())
}

// GetAlbum returns one album by UUID.
func (s *Store) GetAlbum(ctx context.Context, id string) (*domain.Album, error) {
	return scanAlbum(s.pool.QueryRow(ctx, albumSelectSQL+` WHERE al.id = $1::uuid`, id))
}

// GetAlbumBySlug returns one album by slug.
func (s *Store) GetAlbumBySlug(ctx context.Context, slug string, onlyPublic bool) (*domain.Album, error) {
	q := albumSelectSQL + ` WHERE al.slug = $1`
	if onlyPublic {
		q += ` AND al.is_public = TRUE`
	}
	return scanAlbum(s.pool.QueryRow(ctx, q, slug))
}

// CreateAlbum inserts a new virtual album.
func (s *Store) CreateAlbum(ctx context.Context, in domain.Album) (*domain.Album, error) {
	var id string
	err := s.pool.QueryRow(ctx, `
		INSERT INTO albums (
			slug, title, description, cover_asset_id, is_public,
			allow_original, enable_visible_watermark, watermark_text, sort_order
		) VALUES ($1, $2, $3, $4::uuid, $5, $6, $7, $8, $9)
		RETURNING id::text
	`, in.Slug, in.Title, in.Description, in.CoverAssetID, in.IsPublic,
		in.AllowOriginal, in.EnableVisibleWatermark, in.WatermarkText, in.SortOrder).Scan(&id)
	if err != nil {
		return nil, mapPGError(err)
	}
	return s.GetAlbum(ctx, id)
}

// UpdateAlbum updates an existing virtual album.
func (s *Store) UpdateAlbum(ctx context.Context, in domain.Album) (*domain.Album, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE albums
		SET slug = $2, title = $3, description = $4, cover_asset_id = $5::uuid,
			is_public = $6, allow_original = $7, enable_visible_watermark = $8,
			watermark_text = $9, sort_order = $10, updated_at = NOW()
		WHERE id = $1::uuid
	`, in.ID, in.Slug, in.Title, in.Description, in.CoverAssetID,
		in.IsPublic, in.AllowOriginal, in.EnableVisibleWatermark, in.WatermarkText, in.SortOrder)
	if err != nil {
		return nil, mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return nil, domain.ErrNotFound
	}
	return s.GetAlbum(ctx, in.ID)
}

// DeleteAlbum deletes an album by UUID.
func (s *Store) DeleteAlbum(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM albums WHERE id = $1::uuid`, id)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// AddAlbumItems appends assets to an album and returns how many new links were inserted.
func (s *Store) AddAlbumItems(ctx context.Context, albumID string, assetIDs []string) (int, error) {
	ids := normalizeUUIDSlice(assetIDs)
	if len(ids) == 0 {
		return 0, nil
	}
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO album_items (album_id, asset_id, sort_order)
		SELECT $1::uuid, a.id, 0
		FROM assets a
		WHERE a.id = ANY($2::uuid[])
		ON CONFLICT DO NOTHING
	`, albumID, ids)
	if err != nil {
		return 0, mapPGError(err)
	}
	return int(tag.RowsAffected()), nil
}

// RemoveAlbumItems removes assets from an album.
func (s *Store) RemoveAlbumItems(ctx context.Context, albumID string, assetIDs []string) error {
	ids := normalizeUUIDSlice(assetIDs)
	if len(ids) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
		DELETE FROM album_items WHERE album_id = $1::uuid AND asset_id = ANY($2::uuid[])
	`, albumID, ids)
	return mapPGError(err)
}

// ListAlbumAssets returns hydrated assets inside an album in album order.
func (s *Store) ListAlbumAssets(ctx context.Context, albumID string) ([]domain.Asset, error) {
	rows, err := s.pool.Query(ctx, assetSelectSQL+`
		JOIN album_items ai ON ai.asset_id = a.id
		WHERE ai.album_id = $1::uuid
		ORDER BY ai.sort_order ASC, ai.added_at DESC
	`, albumID)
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

// GenerateShareToken creates a cryptographically random URL-safe share token.
func GenerateShareToken() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

const shareCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// GenerateShareCode creates a readable SH-XXXXXX code suitable for blind watermark payloads.
func GenerateShareCode() (string, error) {
	var b strings.Builder
	b.WriteString("SH-")
	max := big.NewInt(int64(len(shareCodeAlphabet)))
	for i := 0; i < 6; i++ {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b.WriteByte(shareCodeAlphabet[n.Int64()])
	}
	return b.String(), nil
}

const shareSelectSQL = `
	SELECT
		s.id::text, s.token, s.share_code, s.title, s.remark, s.source_type,
		s.folder_id::text, f.display_path, s.folder_mode,
		s.album_id::text, al.title,
		s.password_hash, s.expires_at, s.max_views, s.view_count,
		s.enable_visible_watermark, s.watermark_text, s.enable_blind_watermark,
		s.allow_original, s.allow_download, s.is_revoked,
		CASE
			WHEN s.source_type = 'ASSETS' THEN (SELECT COUNT(*)::int FROM share_items si WHERE si.share_id = s.id)
			WHEN s.source_type = 'ALBUM' THEN (SELECT COUNT(*)::int FROM album_items ai WHERE ai.album_id = s.album_id)
			WHEN s.source_type = 'FOLDER' AND s.folder_mode = 'SNAPSHOT' THEN (SELECT COUNT(*)::int FROM share_items si WHERE si.share_id = s.id)
			WHEN s.source_type = 'FOLDER' AND s.folder_mode = 'DYNAMIC' AND f.tree_path IS NOT NULL THEN (
				SELECT COUNT(*)::int FROM assets a JOIN folders fl ON fl.id = a.folder_id WHERE fl.tree_path <@ f.tree_path
			)
			ELSE 0
		END AS asset_count,
		s.created_at, s.updated_at
	FROM share_links s
	LEFT JOIN folders f ON f.id = s.folder_id
	LEFT JOIN albums al ON al.id = s.album_id
`

func scanShare(row pgx.Row) (*domain.ShareLink, error) {
	var sh domain.ShareLink
	var sourceType string
	var folderMode *string
	err := row.Scan(
		&sh.ID, &sh.Token, &sh.ShareCode, &sh.Title, &sh.Remark, &sourceType,
		&sh.FolderID, &sh.FolderPath, &folderMode,
		&sh.AlbumID, &sh.AlbumTitle,
		&sh.PasswordHash, &sh.ExpiresAt, &sh.MaxViews, &sh.ViewCount,
		&sh.EnableVisibleWatermark, &sh.WatermarkText, &sh.EnableBlindWatermark,
		&sh.AllowOriginal, &sh.AllowDownload, &sh.IsRevoked,
		&sh.AssetCount, &sh.CreatedAt, &sh.UpdatedAt,
	)
	if err != nil {
		return nil, mapPGError(err)
	}
	sh.SourceType = domain.ShareSourceType(sourceType)
	if folderMode != nil && *folderMode != "" {
		fm := domain.ShareFolderMode(*folderMode)
		sh.FolderMode = &fm
	}
	sh.HasPassword = sh.PasswordHash != nil && *sh.PasswordHash != ""
	return &sh, nil
}

// CreateShare creates a share link and materializes share_items for ASSETS or SNAPSHOT folder shares.
func (s *Store) CreateShare(ctx context.Context, in domain.ShareLink, assetIDs []string) (*domain.ShareLink, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	token := in.Token
	if token == "" {
		token, err = GenerateShareToken()
		if err != nil {
			return nil, err
		}
	}
	code := in.ShareCode
	if code == "" {
		code, err = GenerateShareCode()
		if err != nil {
			return nil, err
		}
	}
	var folderMode *string
	if in.FolderMode != nil {
		v := string(*in.FolderMode)
		folderMode = &v
	}
	var shareID string
	for attempt := 0; attempt < 5; attempt++ {
		err = tx.QueryRow(ctx, `
			INSERT INTO share_links (
				token, share_code, title, remark, source_type,
				folder_id, folder_mode, album_id, password_hash, expires_at, max_views,
				enable_visible_watermark, watermark_text, enable_blind_watermark,
				allow_original, allow_download, is_revoked
			) VALUES (
				$1, $2, $3, $4, $5,
				$6::uuid, $7, $8::uuid, $9, $10, $11,
				$12, $13, $14,
				$15, $16, FALSE
			)
			RETURNING id::text
		`, token, code, in.Title, in.Remark, string(in.SourceType),
			in.FolderID, folderMode, in.AlbumID, in.PasswordHash, in.ExpiresAt, in.MaxViews,
			in.EnableVisibleWatermark, in.WatermarkText, in.EnableBlindWatermark,
			in.AllowOriginal, in.AllowDownload).Scan(&shareID)
		if err == nil {
			break
		}
		mapped := mapPGError(err)
		if mapped == domain.ErrConflict && strings.Contains(err.Error(), "share_code") && attempt < 4 {
			code, err = GenerateShareCode()
			if err != nil {
				return nil, err
			}
			continue
		}
		return nil, mapped
	}
	switch in.SourceType {
	case domain.ShareSourceAssets:
		ids := normalizeUUIDSlice(assetIDs)
		for i, aid := range ids {
			if _, err := tx.Exec(ctx, `
				INSERT INTO share_items (share_id, asset_id, sort_order)
				VALUES ($1::uuid, $2::uuid, $3)
				ON CONFLICT DO NOTHING
			`, shareID, aid, i); err != nil {
				return nil, mapPGError(err)
			}
		}
	case domain.ShareSourceFolder:
		if in.FolderMode != nil && *in.FolderMode == domain.ShareFolderSnapshot && in.FolderID != nil {
			if _, err := tx.Exec(ctx, `
				INSERT INTO share_items (share_id, asset_id, sort_order)
				SELECT $1::uuid, a.id, ROW_NUMBER() OVER (ORDER BY a.captured_at DESC NULLS LAST, a.created_at DESC)
				FROM assets a
				JOIN folders fl ON fl.id = a.folder_id
				WHERE fl.tree_path <@ (SELECT tree_path FROM folders WHERE id = $2::uuid)
				ON CONFLICT DO NOTHING
			`, shareID, *in.FolderID); err != nil {
				return nil, mapPGError(err)
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, mapPGError(err)
	}
	return s.GetShareByID(ctx, shareID)
}

// ListShares returns all share links newest first.
func (s *Store) ListShares(ctx context.Context) ([]domain.ShareLink, error) {
	rows, err := s.pool.Query(ctx, shareSelectSQL+` ORDER BY s.created_at DESC`)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.ShareLink, 0)
	for rows.Next() {
		sh, err := scanShare(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *sh)
	}
	return out, mapPGError(rows.Err())
}

// GetShareByID retrieves a share link by UUID.
func (s *Store) GetShareByID(ctx context.Context, id string) (*domain.ShareLink, error) {
	return scanShare(s.pool.QueryRow(ctx, shareSelectSQL+` WHERE s.id = $1::uuid`, id))
}

// GetShareByToken retrieves a share link by public token.
func (s *Store) GetShareByToken(ctx context.Context, token string) (*domain.ShareLink, error) {
	return scanShare(s.pool.QueryRow(ctx, shareSelectSQL+` WHERE s.token = $1`, token))
}

// GetShareByCode retrieves a share link by watermark share_code (case-insensitive).
func (s *Store) GetShareByCode(ctx context.Context, code string) (*domain.ShareLink, error) {
	return scanShare(s.pool.QueryRow(ctx, shareSelectSQL+` WHERE UPPER(s.share_code) = UPPER($1)`, strings.TrimSpace(code)))
}

// UpdateShareFields holds optional fields for PATCH /shares/{shareId}.
type UpdateShareFields struct {
	Title         *string
	Remark        *string
	IsRevoked     *bool
	SetExpiresAt  bool
	ExpiresAt     *time.Time
	SetMaxViews   bool
	MaxViews      *int
	AllowOriginal *bool
	AllowDownload *bool
}

// UpdateShare updates mutable share settings.
func (s *Store) UpdateShare(ctx context.Context, shareID string, in UpdateShareFields) (*domain.ShareLink, error) {
	sets := []string{"updated_at = NOW()"}
	args := []any{shareID}
	if in.Title != nil {
		args = append(args, *in.Title)
		sets = append(sets, fmt.Sprintf("title = $%d", len(args)))
	}
	if in.Remark != nil {
		args = append(args, *in.Remark)
		sets = append(sets, fmt.Sprintf("remark = $%d", len(args)))
	}
	if in.IsRevoked != nil {
		args = append(args, *in.IsRevoked)
		sets = append(sets, fmt.Sprintf("is_revoked = $%d", len(args)))
	}
	if in.SetExpiresAt {
		args = append(args, in.ExpiresAt)
		sets = append(sets, fmt.Sprintf("expires_at = $%d", len(args)))
	}
	if in.SetMaxViews {
		args = append(args, in.MaxViews)
		sets = append(sets, fmt.Sprintf("max_views = $%d", len(args)))
	}
	if in.AllowOriginal != nil {
		args = append(args, *in.AllowOriginal)
		sets = append(sets, fmt.Sprintf("allow_original = $%d", len(args)))
	}
	if in.AllowDownload != nil {
		args = append(args, *in.AllowDownload)
		sets = append(sets, fmt.Sprintf("allow_download = $%d", len(args)))
	}
	tag, err := s.pool.Exec(ctx, `UPDATE share_links SET `+strings.Join(sets, ", ")+` WHERE id = $1::uuid`, args...)
	if err != nil {
		return nil, mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return nil, domain.ErrNotFound
	}
	return s.GetShareByID(ctx, shareID)
}

// DeleteShare deletes a share link by UUID.
func (s *Store) DeleteShare(ctx context.Context, shareID string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM share_links WHERE id = $1::uuid`, shareID)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// IncrementShareViewCount increments view_count by 1.
func (s *Store) IncrementShareViewCount(ctx context.Context, shareID string) error {
	_, err := s.pool.Exec(ctx, `UPDATE share_links SET view_count = view_count + 1, updated_at = NOW() WHERE id = $1::uuid`, shareID)
	return mapPGError(err)
}

// ConsumeShareView atomically increments view_count only when the share is active and under max_views.
func (s *Store) ConsumeShareView(ctx context.Context, shareID string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE share_links
		SET view_count = view_count + 1, updated_at = NOW()
		WHERE id = $1::uuid
		  AND is_revoked = FALSE
		  AND (expires_at IS NULL OR expires_at > NOW())
		  AND (max_views IS NULL OR view_count < max_views)
	`, shareID)
	if err != nil {
		return false, mapPGError(err)
	}
	return tag.RowsAffected() > 0, nil
}

// IsAssetInShare reports whether assetID belongs to the share scope.
func (s *Store) IsAssetInShare(ctx context.Context, sh *domain.ShareLink, assetID string) (bool, error) {
	var exists bool
	var err error
	switch sh.SourceType {
	case domain.ShareSourceAssets:
		err = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM share_items WHERE share_id = $1::uuid AND asset_id = $2::uuid)`, sh.ID, assetID).Scan(&exists)
	case domain.ShareSourceAlbum:
		if sh.AlbumID == nil {
			return false, nil
		}
		err = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM album_items WHERE album_id = $1::uuid AND asset_id = $2::uuid)`, *sh.AlbumID, assetID).Scan(&exists)
	case domain.ShareSourceFolder:
		if sh.FolderMode != nil && *sh.FolderMode == domain.ShareFolderSnapshot {
			err = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM share_items WHERE share_id = $1::uuid AND asset_id = $2::uuid)`, sh.ID, assetID).Scan(&exists)
		} else if sh.FolderID != nil {
			err = s.pool.QueryRow(ctx, `
				SELECT EXISTS (
					SELECT 1 FROM assets a
					JOIN folders fl ON fl.id = a.folder_id
					WHERE a.id = $2::uuid AND fl.tree_path <@ (SELECT tree_path FROM folders WHERE id = $1::uuid)
				)
			`, *sh.FolderID, assetID).Scan(&exists)
		}
	}
	return exists, mapPGError(err)
}

// ListShareAssets lists paginated assets inside a share link using SQL LIMIT/OFFSET
// and computes subfolder summaries from lightweight metadata without fetching exif_raw for every row.
func (s *Store) ListShareAssets(ctx context.Context, sh *domain.ShareLink, subfolder *string, mediaType *domain.MediaType, page, pageSize int) ([]domain.Asset, int, []domain.SubfolderSummary, error) {
	rootPrefix := ""
	if sh.SourceType == domain.ShareSourceFolder && sh.FolderPath != nil {
		rootPrefix = *sh.FolderPath
	}
	targetSub := ""
	if subfolder != nil {
		norm, err := NormalizeDisplayPath(*subfolder)
		if err != nil {
			return nil, 0, nil, err
		}
		targetSub = norm
	}

	var baseFrom, baseOrder string
	var baseArgs []any
	switch sh.SourceType {
	case domain.ShareSourceAssets:
		baseFrom = ` FROM assets a LEFT JOIN folders f ON f.id = a.folder_id JOIN share_items si ON si.asset_id = a.id WHERE si.share_id = $1::uuid`
		baseOrder = ` ORDER BY si.sort_order ASC, a.captured_at DESC NULLS LAST, a.created_at DESC`
		baseArgs = []any{sh.ID}
	case domain.ShareSourceAlbum:
		if sh.AlbumID == nil {
			return []domain.Asset{}, 0, []domain.SubfolderSummary{}, nil
		}
		baseFrom = ` FROM assets a LEFT JOIN folders f ON f.id = a.folder_id JOIN album_items ai ON ai.asset_id = a.id WHERE ai.album_id = $1::uuid`
		baseOrder = ` ORDER BY ai.sort_order ASC, a.captured_at DESC NULLS LAST, a.created_at DESC`
		baseArgs = []any{*sh.AlbumID}
	case domain.ShareSourceFolder:
		if sh.FolderMode != nil && *sh.FolderMode == domain.ShareFolderSnapshot {
			baseFrom = ` FROM assets a LEFT JOIN folders f ON f.id = a.folder_id JOIN share_items si ON si.asset_id = a.id WHERE si.share_id = $1::uuid`
			baseOrder = ` ORDER BY si.sort_order ASC, a.captured_at DESC NULLS LAST, a.created_at DESC`
			baseArgs = []any{sh.ID}
		} else if sh.FolderID != nil {
			baseFrom = ` FROM assets a JOIN folders f ON f.id = a.folder_id WHERE f.tree_path <@ (SELECT tree_path FROM folders WHERE id = $1::uuid)`
			baseOrder = ` ORDER BY a.captured_at DESC NULLS LAST, a.created_at DESC`
			baseArgs = []any{*sh.FolderID}
		} else {
			return []domain.Asset{}, 0, []domain.SubfolderSummary{}, nil
		}
	default:
		return []domain.Asset{}, 0, []domain.SubfolderSummary{}, nil
	}

	// Compute subfolder tree counts directly from grouped folder display_path rows.
	subRows, err := s.pool.Query(ctx, `SELECT f.display_path, COUNT(*)::int`+baseFrom+` GROUP BY f.display_path`, baseArgs...)
	if err != nil {
		return nil, 0, nil, mapPGError(err)
	}
	subCounts := make(map[string]int)
	for subRows.Next() {
		var fp *string
		var cnt int
		if err := subRows.Scan(&fp, &cnt); err != nil {
			subRows.Close()
			return nil, 0, nil, mapPGError(err)
		}
		rel := relativeFolderPath(fp, rootPrefix)
		if rel == "" {
			continue
		}
		parts := strings.Split(rel, "/")
		acc := ""
		for _, seg := range parts {
			if acc == "" {
				acc = seg
			} else {
				acc = acc + "/" + seg
			}
			subCounts[acc] += cnt
		}
	}
	subRows.Close()
	if err := subRows.Err(); err != nil {
		return nil, 0, nil, mapPGError(err)
	}

	subfolders := make([]domain.SubfolderSummary, 0, len(subCounts))
	for p, count := range subCounts {
		subfolders = append(subfolders, domain.SubfolderSummary{
			Path:  p,
			Name:  BaseName(p),
			Count: count,
		})
	}
	sort.Slice(subfolders, func(i, j int) bool { return subfolders[i].Path < subfolders[j].Path })

	filterSQL := ""
	args := append([]any{}, baseArgs...)
	if targetSub != "" {
		fullSub := targetSub
		if rootPrefix != "" {
			fullSub = rootPrefix + "/" + targetSub
		}
		args = append(args, fullSub, fullSub+"/%")
		filterSQL += fmt.Sprintf(" AND (f.display_path = $%d OR f.display_path LIKE $%d)", len(args)-1, len(args))
	}
	if mediaType != nil && *mediaType != "" {
		args = append(args, string(*mediaType))
		filterSQL += fmt.Sprintf(" AND a.media_type = $%d", len(args))
	}

	var total int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*)::int`+baseFrom+filterSQL, args...).Scan(&total); err != nil {
		return nil, 0, nil, mapPGError(err)
	}
	_, ps, offset := normalizePage(page, pageSize)
	if offset >= total {
		return []domain.Asset{}, total, subfolders, nil
	}

	pageArgs := append(append([]any{}, args...), ps, offset)
	selectCols := strings.SplitN(assetSelectSQL, "FROM assets a", 2)[0]
	querySQL := selectCols + baseFrom + filterSQL + baseOrder +
		fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(pageArgs)-1, len(pageArgs))
	rows, err := s.pool.Query(ctx, querySQL, pageArgs...)
	if err != nil {
		return nil, 0, nil, mapPGError(err)
	}
	defer rows.Close()
	pageItems, err := scanAssets(rows)
	if err != nil {
		return nil, 0, nil, err
	}
	return pageItems, total, subfolders, nil
}

func relativeFolderPath(folderPath *string, rootPrefix string) string {
	if folderPath == nil || *folderPath == "" {
		return ""
	}
	fp := *folderPath
	if rootPrefix == "" {
		return fp
	}
	if fp == rootPrefix {
		return ""
	}
	if strings.HasPrefix(fp, rootPrefix+"/") {
		return strings.TrimPrefix(fp, rootPrefix+"/")
	}
	return ""
}

// AppendShareAccessLog inserts an audit log record for share activity or watermark trace hits.
func (s *Store) AppendShareAccessLog(ctx context.Context, entry domain.ShareAccessLog) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO share_access_logs (share_id, action, asset_id, ip_address, user_agent)
		VALUES ($1::uuid, $2, $3::uuid, $4, $5)
	`, entry.ShareID, entry.Action, entry.AssetID, entry.IPAddress, entry.UserAgent)
	return mapPGError(err)
}

// ListShareAccessLogs returns recent access logs for a share link.
func (s *Store) ListShareAccessLogs(ctx context.Context, shareID string, limit int) ([]domain.ShareAccessLog, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, share_id::text, action, asset_id::text, ip_address, user_agent, created_at
		FROM share_access_logs
		WHERE share_id = $1::uuid
		ORDER BY created_at DESC
		LIMIT $2
	`, shareID, limit)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.ShareAccessLog, 0)
	for rows.Next() {
		var l domain.ShareAccessLog
		if err := rows.Scan(&l.ID, &l.ShareID, &l.Action, &l.AssetID, &l.IPAddress, &l.UserAgent, &l.CreatedAt); err != nil {
			return nil, mapPGError(err)
		}
		out = append(out, l)
	}
	return out, mapPGError(rows.Err())
}
