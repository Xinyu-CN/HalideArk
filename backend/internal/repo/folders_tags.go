package repo

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	"luminavault/backend/internal/domain"
)

func scanFolder(row pgx.Row) (*domain.Folder, error) {
	var f domain.Folder
	err := row.Scan(&f.ID, &f.ParentID, &f.Name, &f.DisplayPath, &f.TreePath, &f.CreatedAt, &f.UpdatedAt)
	if err != nil {
		return nil, mapPGError(err)
	}
	return &f, nil
}

const folderSelectSQL = `
	SELECT id::text, parent_id::text, name, display_path, tree_path::text, created_at, updated_at
	FROM folders
`

// ListFolders returns all folders ordered by display_path.
func (s *Store) ListFolders(ctx context.Context) ([]domain.Folder, error) {
	rows, err := s.pool.Query(ctx, folderSelectSQL+` ORDER BY display_path ASC`)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.Folder, 0)
	for rows.Next() {
		f, err := scanFolder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *f)
	}
	return out, mapPGError(rows.Err())
}

// GetFolder returns one folder by UUID.
func (s *Store) GetFolder(ctx context.Context, id string) (*domain.Folder, error) {
	return scanFolder(s.pool.QueryRow(ctx, folderSelectSQL+` WHERE id = $1::uuid`, id))
}

// GetFolderByDisplayPath returns one folder by normalized Unicode display path.
func (s *Store) GetFolderByDisplayPath(ctx context.Context, displayPath string) (*domain.Folder, error) {
	return scanFolder(s.pool.QueryRow(ctx, folderSelectSQL+` WHERE display_path = $1`, displayPath))
}

// GetFolderTree returns the full nested folder hierarchy with rolled-up asset counts.
func (s *Store) GetFolderTree(ctx context.Context) ([]*domain.FolderNode, error) {
	folders, err := s.ListFolders(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := s.GetFolderAssetCounts(ctx)
	if err != nil {
		return nil, err
	}
	return BuildFolderTree(folders, counts), nil
}

// GetFolderAssetCounts returns direct (non-recursive) asset counts keyed by folder UUID.
func (s *Store) GetFolderAssetCounts(ctx context.Context) (map[string]int, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT folder_id::text, COUNT(*)::int
		FROM assets
		WHERE folder_id IS NOT NULL
		GROUP BY folder_id
	`)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	counts := make(map[string]int)
	for rows.Next() {
		var id string
		var count int
		if err := rows.Scan(&id, &count); err != nil {
			return nil, mapPGError(err)
		}
		counts[id] = count
	}
	return counts, mapPGError(rows.Err())
}

// EnsureFolderPath creates any missing segments for a relative folder path using ASCII ltree labels.
func (s *Store) EnsureFolderPath(ctx context.Context, rawPath string) (*domain.Folder, error) {
	norm, err := NormalizeDisplayPath(rawPath)
	if err != nil {
		return nil, err
	}
	if norm == "" {
		return nil, nil
	}
	segs := SplitDisplayPath(norm)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var parentID *string
	var curPath string
	var lastFolder domain.Folder
	for _, seg := range segs {
		if curPath == "" {
			curPath = seg
		} else {
			curPath = curPath + "/" + seg
		}
		treePath := BuildTreePath(curPath)
		_, err := tx.Exec(ctx, `
			INSERT INTO folders (parent_id, name, display_path, tree_path)
			VALUES ($1::uuid, $2, $3, $4::ltree)
			ON CONFLICT (display_path) DO NOTHING
		`, parentID, seg, curPath, treePath)
		if err != nil {
			return nil, mapPGError(err)
		}
		f, err := scanFolder(tx.QueryRow(ctx, folderSelectSQL+` WHERE display_path = $1`, curPath))
		if err != nil {
			return nil, err
		}
		lastFolder = *f
		idCopy := f.ID
		parentID = &idCopy
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, mapPGError(err)
	}
	return &lastFolder, nil
}

// CreateFolder creates a folder path and returns its node summary.
func (s *Store) CreateFolder(ctx context.Context, rawPath string) (*domain.FolderNode, error) {
	norm, err := NormalizeDisplayPath(rawPath)
	if err != nil {
		return nil, err
	}
	if norm == "" {
		return nil, domain.ErrBadRequest
	}
	f, err := s.EnsureFolderPath(ctx, norm)
	if err != nil {
		return nil, err
	}
	return &domain.FolderNode{
		ID:          f.ID,
		ParentID:    f.ParentID,
		Name:        f.Name,
		DisplayPath: f.DisplayPath,
		TreePath:    f.TreePath,
		AssetCount:  0,
		Children:    []*domain.FolderNode{},
	}, nil
}

// RenameFolder updates a folder's name, display_path, and ASCII ltree label plus all descendants.
func (s *Store) RenameFolder(ctx context.Context, folderID, rawName string) (*domain.FolderNode, error) {
	newName, err := ValidateFolderName(rawName)
	if err != nil {
		return nil, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	target, err := scanFolder(tx.QueryRow(ctx, folderSelectSQL+` WHERE id = $1::uuid FOR UPDATE`, folderID))
	if err != nil {
		return nil, err
	}
	parentDisplay := ParentDisplayPath(target.DisplayPath)
	newDisplay := newName
	if parentDisplay != "" {
		newDisplay = parentDisplay + "/" + newName
	}
	newTree := BuildTreePath(newDisplay)
	if newDisplay != target.DisplayPath {
		_, err = tx.Exec(ctx, `
			UPDATE folders
			SET name = CASE WHEN id = $1::uuid THEN $4 ELSE name END,
				display_path = CASE WHEN id = $1::uuid THEN $5 ELSE $5 || substring(display_path FROM char_length($2) + 1) END,
				tree_path = CASE WHEN tree_path = $3::ltree THEN $6::ltree ELSE $6::ltree || subpath(tree_path, nlevel($3::ltree)) END,
				updated_at = NOW()
			WHERE tree_path <@ $3::ltree
		`, target.ID, target.DisplayPath, target.TreePath, newName, newDisplay, newTree)
		if err != nil {
			return nil, mapPGError(err)
		}
	}
	updated, err := scanFolder(tx.QueryRow(ctx, folderSelectSQL+` WHERE id = $1::uuid`, folderID))
	if err != nil {
		return nil, err
	}
	var count int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*)::int
		FROM assets a
		JOIN folders f ON f.id = a.folder_id
		WHERE f.tree_path <@ $1::ltree
	`, updated.TreePath).Scan(&count); err != nil {
		return nil, mapPGError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, mapPGError(err)
	}
	return &domain.FolderNode{
		ID:          updated.ID,
		ParentID:    updated.ParentID,
		Name:        updated.Name,
		DisplayPath: updated.DisplayPath,
		TreePath:    updated.TreePath,
		AssetCount:  count,
		Children:    []*domain.FolderNode{},
	}, nil
}

// DeleteFolder deletes a folder (cascading subfolders, nulling asset folder_id).
func (s *Store) DeleteFolder(ctx context.Context, folderID string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM folders WHERE id = $1::uuid`, folderID)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// BatchTagSubtree adds and/or removes tags for every asset in a folder's ltree subtree.
func (s *Store) BatchTagSubtree(ctx context.Context, folderID string, addTags, removeTags []string) (int, error) {
	f, err := s.GetFolder(ctx, folderID)
	if err != nil {
		return 0, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT a.id::text
		FROM assets a
		JOIN folders fl ON fl.id = a.folder_id
		WHERE fl.tree_path <@ $1::ltree
	`, f.TreePath)
	if err != nil {
		return 0, mapPGError(err)
	}
	var assetIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, mapPGError(err)
		}
		assetIDs = append(assetIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, mapPGError(err)
	}
	if len(assetIDs) == 0 {
		return 0, nil
	}
	return s.BatchTagAssets(ctx, assetIDs, addTags, removeTags)
}

// ListSubtreeAssets returns all assets belonging to a folder or any descendant folder.
func (s *Store) ListSubtreeAssets(ctx context.Context, folderID string) ([]domain.Asset, error) {
	f, err := s.GetFolder(ctx, folderID)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, assetSelectSQL+`
		JOIN folders fl ON fl.id = a.folder_id
		WHERE fl.tree_path <@ $1::ltree
		ORDER BY a.created_at ASC
	`, f.TreePath)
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

// ListTags returns all tags ordered by name with associated asset counts.
func (s *Store) ListTags(ctx context.Context) ([]domain.Tag, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT t.id::text, t.name, COUNT(at.asset_id)::int AS asset_count
		FROM tags t
		LEFT JOIN asset_tags at ON at.tag_id = t.id
		GROUP BY t.id, t.name
		ORDER BY t.name ASC
	`)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.Tag, 0)
	for rows.Next() {
		var t domain.Tag
		if err := rows.Scan(&t.ID, &t.Name, &t.AssetCount); err != nil {
			return nil, mapPGError(err)
		}
		out = append(out, t)
	}
	return out, mapPGError(rows.Err())
}

// CreateTag creates a tag by name.
func (s *Store) CreateTag(ctx context.Context, rawName string) (*domain.Tag, error) {
	name := strings.TrimSpace(rawName)
	if name == "" {
		return nil, domain.ErrBadRequest
	}
	var t domain.Tag
	err := s.pool.QueryRow(ctx, `
		INSERT INTO tags (name) VALUES ($1)
		RETURNING id::text, name
	`, name).Scan(&t.ID, &t.Name)
	if err != nil {
		return nil, mapPGError(err)
	}
	return &t, nil
}

// DeleteTag removes a tag by UUID.
func (s *Store) DeleteTag(ctx context.Context, tagID string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM tags WHERE id = $1::uuid`, tagID)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (s *Store) listTagsForAssets(ctx context.Context, assetIDs []string) (map[string][]domain.Tag, error) {
	res := make(map[string][]domain.Tag, len(assetIDs))
	if len(assetIDs) == 0 {
		return res, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT at.asset_id::text, t.id::text, t.name
		FROM asset_tags at
		JOIN tags t ON t.id = at.tag_id
		WHERE at.asset_id = ANY($1::uuid[])
		ORDER BY t.name ASC
	`, assetIDs)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var assetID string
		var t domain.Tag
		if err := rows.Scan(&assetID, &t.ID, &t.Name); err != nil {
			return nil, mapPGError(err)
		}
		res[assetID] = append(res[assetID], t)
	}
	return res, mapPGError(rows.Err())
}

func normalizeTagNames(names []string) []string {
	out := make([]string, 0, len(names))
	seen := make(map[string]struct{}, len(names))
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		if _, ok := seen[n]; ok {
			continue
		}
		seen[n] = struct{}{}
		out = append(out, n)
	}
	return out
}
