// Package repo implements PostgreSQL 17 persistence with ltree folder paths and JSONB EXIF indexing.
package repo

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"

	"luminavault/backend/internal/domain"
)

const rootTreeLabel = "root"

// NormalizeDisplayPath cleans a relative folder path while preserving exact Unicode names.
// It returns "" for the root directory. Traversal segments ("..") are rejected.
func NormalizeDisplayPath(raw string) (string, error) {
	replaced := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if replaced == "" || replaced == "/" || replaced == "." {
		return "", nil
	}
	parts := strings.Split(replaced, "/")
	cleaned := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" || p == "." {
			continue
		}
		if p == ".." {
			return "", fmt.Errorf("%w: path traversal segment is not allowed", domain.ErrBadRequest)
		}
		cleaned = append(cleaned, p)
	}
	return strings.Join(cleaned, "/"), nil
}

// SplitDisplayPath returns the individual path segments of a normalized display path.
func SplitDisplayPath(displayPath string) []string {
	if displayPath == "" {
		return nil
	}
	return strings.Split(displayPath, "/")
}

// SegmentLabel deterministically encodes a single Unicode folder name into an ASCII ltree label.
func SegmentLabel(segment string) string {
	sum := sha256.Sum256([]byte(segment))
	return "f_" + hex.EncodeToString(sum[:4])
}

// BuildTreePath maps a normalized Unicode display path to a PostgreSQL-safe ASCII ltree path.
func BuildTreePath(displayPath string) string {
	segs := SplitDisplayPath(displayPath)
	if len(segs) == 0 {
		return rootTreeLabel
	}
	labels := make([]string, 0, len(segs)+1)
	labels = append(labels, rootTreeLabel)
	for _, seg := range segs {
		labels = append(labels, SegmentLabel(seg))
	}
	return strings.Join(labels, ".")
}

// ParentDisplayPath returns the parent directory of a normalized display path, or "" at root.
func ParentDisplayPath(displayPath string) string {
	if displayPath == "" {
		return ""
	}
	dir := path.Dir(displayPath)
	if dir == "." || dir == "/" {
		return ""
	}
	return dir
}

// BaseName returns the final segment of a normalized display path.
func BaseName(displayPath string) string {
	if displayPath == "" {
		return ""
	}
	return path.Base(displayPath)
}

// ValidateFolderName checks a single folder name segment for rename operations.
func ValidateFolderName(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || trimmed == "." || trimmed == ".." {
		return "", errors.Join(domain.ErrBadRequest, errors.New("folder name is invalid"))
	}
	if strings.ContainsAny(trimmed, "/\\") {
		return "", errors.Join(domain.ErrBadRequest, errors.New("folder name must not contain path separators"))
	}
	return trimmed, nil
}

// BuildFolderTree constructs a sorted folder tree and rolls up descendant asset counts.
func BuildFolderTree(folders []domain.Folder, directCounts map[string]int) []*domain.FolderNode {
	nodes := make(map[string]*domain.FolderNode, len(folders))
	for _, f := range folders {
		nodes[f.ID] = &domain.FolderNode{
			ID:          f.ID,
			ParentID:    f.ParentID,
			Name:        f.Name,
			DisplayPath: f.DisplayPath,
			TreePath:    f.TreePath,
			AssetCount:  directCounts[f.ID],
			Children:    []*domain.FolderNode{},
		}
	}
	roots := make([]*domain.FolderNode, 0)
	for _, f := range folders {
		node := nodes[f.ID]
		if f.ParentID != nil {
			if parent, ok := nodes[*f.ParentID]; ok {
				parent.Children = append(parent.Children, node)
				continue
			}
		}
		roots = append(roots, node)
	}
	var sortAndRollup func(list []*domain.FolderNode) int
	sortAndRollup = func(list []*domain.FolderNode) int {
		sort.Slice(list, func(i, j int) bool {
			return list[i].Name < list[j].Name
		})
		total := 0
		for _, n := range list {
			n.AssetCount += sortAndRollup(n.Children)
			total += n.AssetCount
		}
		return total
	}
	sortAndRollup(roots)
	return roots
}
