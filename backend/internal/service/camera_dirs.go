// Package service implements LuminaVault business logic decoupled from HTTP and concrete drivers.
package service

import (
	"path"
	"regexp"
	"strings"

	"luminavault/backend/internal/auth"
	"luminavault/backend/internal/cache"
	"luminavault/backend/internal/config"
	"luminavault/backend/internal/domain"
	"luminavault/backend/internal/repo"
)

// A camera prefix has three digits. Preserve year-prefixed albums such as 2026Trip.
var cameraDirPattern = regexp.MustCompile(`^[0-9]{3}[A-Z][A-Z0-9]{3,5}$`)

var cameraShellDirs = map[string]struct{}{
	"DCIM":     {},
	"100MEDIA": {},
	"101MSDCF": {},
	"100APPLE": {},
	"101APPLE": {},
	"100CANON": {},
	"100NIKON": {},
	"PRIVATE":  {},
	"M4ROOT":   {},
	"CLIP":     {},
}

func isCameraShellDir(seg string) bool {
	upper := strings.ToUpper(seg)
	if _, ok := cameraShellDirs[upper]; ok {
		return true
	}
	return cameraDirPattern.MatchString(upper)
}

// FlattenCameraRelPath normalizes a relative upload path and optionally strips
// standard empty camera card shell directories while preserving Unicode album names and filename.
func FlattenCameraRelPath(relPath string, flatten bool) string {
	cleaned := strings.ReplaceAll(strings.TrimSpace(relPath), "\\", "/")
	parts := strings.Split(cleaned, "/")
	segs := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" || p == "." || p == ".." {
			continue
		}
		segs = append(segs, p)
	}
	if len(segs) == 0 {
		return ""
	}
	if !flatten || len(segs) == 1 {
		return strings.Join(segs, "/")
	}
	filename := segs[len(segs)-1]
	dirs := make([]string, 0, len(segs)-1)
	for _, d := range segs[:len(segs)-1] {
		if isCameraShellDir(d) {
			continue
		}
		dirs = append(dirs, d)
	}
	if len(dirs) == 0 {
		return filename
	}
	return strings.Join(dirs, "/") + "/" + filename
}

// SplitRelPath separates a cleaned relative path into directory ("" at root) and filename.
func SplitRelPath(relPath string) (string, string) {
	cleaned := FlattenCameraRelPath(relPath, false)
	if cleaned == "" {
		return "", ""
	}
	dir := path.Dir(cleaned)
	if dir == "." || dir == "/" {
		dir = ""
	}
	return dir, path.Base(cleaned)
}

// IsVideoFilename reports whether a filename or MIME type represents a video container.
func IsVideoFilename(filename, mimeType string) bool {
	if strings.HasPrefix(strings.ToLower(mimeType), "video/") {
		return true
	}
	switch strings.ToLower(path.Ext(filename)) {
	case ".mp4", ".mov", ".m4v", ".mkv", ".webm":
		return true
	default:
		return false
	}
}

// Dependencies collects every external boundary required to construct Services.
// Phase 3 wires concrete watermark, mediapipe, storage, and scrubber implementations here.
type Dependencies struct {
	Config          *config.Config
	Store           Store
	Tokens          *auth.Manager
	ShareCache      *cache.TTLCache[string]
	LoginLimiter    *cache.RateLimiter
	ShareLimiter    *cache.RateLimiter
	ShareLRU        *cache.DiskLRU
	Derivatives     *cache.DerivativeStore
	MediaProcessor  domain.MediaProcessor
	LivePhotoPairer domain.LivePhotoPairer
	Watermarker     domain.BlindWatermarker
	DriverBuilder   domain.DriverBuilder
	PathResolver    domain.PathResolver
	Replicator      domain.ReplicationManager
	Scrubber        domain.Scrubber
}

// Compile-time check confirming *repo.Store implements Store.
var _ Store = (*repo.Store)(nil)
