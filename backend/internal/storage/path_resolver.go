package storage

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"strings"

	"luminavault/backend/internal/domain"
)

type RelativePathResolver struct{}

var _ domain.PathResolver = RelativePathResolver{}

func (RelativePathResolver) ResolvePath(ctx context.Context, driver domain.StorageDriver, desired, hash string, lookup domain.HashLookup) (string, bool, error) {
	name, err := relative(desired)
	if err != nil {
		return "", false, err
	}
	a, _, reused, err := resolve(ctx, driver, lookup, component{name, hash}, component{})
	return a, reused, err
}

func (RelativePathResolver) ResolvePairPath(ctx context.Context, driver domain.StorageDriver, primary, photoHash, motion, videoHash string, lookup domain.HashLookup) (string, string, error) {
	a, err := relative(primary)
	if err != nil {
		return "", "", err
	}
	b, err := relative(motion)
	if err != nil {
		return "", "", err
	}
	if a == b {
		return "", "", errors.New("live photo paths must differ")
	}
	a, b, _, err = resolve(ctx, driver, lookup, component{a, photoHash}, component{b, videoHash})
	return a, b, err
}

type component struct{ name, hash string }

func (c component) withSuffix(suffix string) string {
	if c.name == "" || suffix == "" {
		return c.name
	}
	ext := path.Ext(c.name)
	if ext == path.Base(c.name) {
		ext = ""
	}
	return strings.TrimSuffix(c.name, ext) + "_" + suffix + ext
}

// Both components advance together using the primary hash, even when only
// the motion file collides. An unknown existing object is never reused.
func resolve(ctx context.Context, driver domain.StorageDriver, lookup domain.HashLookup, primary, motion component) (string, string, bool, error) {
	hash := strings.ToLower(primary.hash)
	for length := 0; ; length = max(4, length+2) {
		if length > len(hash) || length > 64 {
			return "", "", false, domain.ErrConflict
		}
		suffix := hash[:length]
		if strings.Trim(suffix, "0123456789abcdef") != "" {
			return "", "", false, errors.New("invalid BLAKE3 suffix")
		}
		a, b := primary.withSuffix(suffix), motion.withSuffix(suffix)
		available, reused, err := checkPath(ctx, driver, lookup, a, primary.hash)
		if err != nil {
			return "", "", false, err
		}
		if available && b != "" {
			available, _, err = checkPath(ctx, driver, lookup, b, motion.hash)
			if err != nil {
				return "", "", false, err
			}
		}
		if available {
			return a, b, reused, nil
		}
	}
}

func checkPath(ctx context.Context, driver domain.StorageDriver, lookup domain.HashLookup, name, hash string) (available, reused bool, err error) {
	info, err := driver.Stat(ctx, name)
	if errors.Is(err, domain.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
		return true, false, nil
	}
	if err != nil {
		return false, false, err
	}
	if !info.Exists {
		return true, false, nil
	}
	if lookup == nil || hash == "" {
		return false, false, nil
	}
	known, found, err := lookup(ctx, name)
	match := found && strings.EqualFold(hash, known)
	return match, match, err
}
