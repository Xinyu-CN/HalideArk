// Package storage implements LuminaVault's physical storage backends.
package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"

	"github.com/zeebo/blake3"

	"luminavault/backend/internal/domain"
)

var (
	spoolDirMu sync.RWMutex
	spoolDir   string
)

// SetTempDir configures the directory used by storage upload spools instead of system /tmp.
func SetTempDir(dir string) {
	spoolDirMu.Lock()
	spoolDir = strings.TrimSpace(dir)
	spoolDirMu.Unlock()
}

func currentTempDir() string {
	spoolDirMu.RLock()
	dir := spoolDir
	spoolDirMu.RUnlock()
	return dir
}

type cachedDriverEntry struct {
	fingerprint string
	driver      domain.StorageDriver
}

// NewCachedDriverBuilder caches instantiated StorageDriver instances (such as AListDriver
// holding an authenticated JWT token or S3Driver HTTP connection pools) keyed by endpoint ID,
// UpdatedAt timestamp, and serialized config fingerprint.
func NewCachedDriverBuilder(underlying domain.DriverBuilder) domain.DriverBuilder {
	if underlying == nil {
		underlying = NewDriver
	}
	var mu sync.RWMutex
	cache := make(map[string]cachedDriverEntry)
	return func(endpoint domain.StorageEndpoint) (domain.StorageDriver, error) {
		if endpoint.ID == "" {
			return underlying(endpoint)
		}
		cfgJSON, _ := json.Marshal(endpoint.Config)
		sum := blake3.Sum256(cfgJSON)
		fp := fmt.Sprintf("%s|%d|%x", endpoint.DriverType, endpoint.UpdatedAt.UnixNano(), sum[:16])

		mu.RLock()
		if entry, ok := cache[endpoint.ID]; ok && entry.fingerprint == fp {
			mu.RUnlock()
			return entry.driver, nil
		}
		mu.RUnlock()

		drv, err := underlying(endpoint)
		if err != nil {
			return nil, err
		}
		mu.Lock()
		if len(cache) >= 256 {
			clear(cache)
		}
		cache[endpoint.ID] = cachedDriverEntry{fingerprint: fp, driver: drv}
		mu.Unlock()
		return drv, nil
	}
}

func NewDriver(endpoint domain.StorageEndpoint) (domain.StorageDriver, error) {
	switch endpoint.DriverType {
	case domain.EndpointLocal:
		return newLocal(endpoint.Config)
	case domain.EndpointS3:
		return newS3(endpoint.Config)
	case domain.EndpointAList:
		return newAList(endpoint.Config)
	default:
		return nil, fmt.Errorf("unsupported storage type %q", endpoint.DriverType)
	}
}

func setting(config map[string]any, key string) string {
	value, _ := config[key].(string)
	return value
}

func httpURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") &&
		u.Hostname() != "" && u.User == nil && u.Fragment == ""
}

// Object names use forward slashes on every backend. Reject parent components
// before cleaning so a normalized path can never cross an endpoint boundary.
func relative(name string) (string, error) {
	name = strings.ReplaceAll(name, `\`, "/")
	clean := path.Clean(name)
	if clean == "." || path.IsAbs(clean) || strings.ContainsRune(name, 0) ||
		strings.Contains("/"+name+"/", "/../") || (len(clean) >= 2 && clean[1] == ':') {
		return "", fmt.Errorf("%w: invalid storage path", domain.ErrBadRequest)
	}
	return clean, nil
}

func prefixPath(s string) (string, error) {
	s = strings.Trim(strings.ReplaceAll(s, `\`, "/"), "/")
	if s == "" || s == "." {
		return "", nil
	}
	return relative(s)
}

func escapedPath(name string) string {
	return (&url.URL{Path: name}).EscapedPath()
}

func rangeHeader(start, end int64) (string, error) {
	if start < 0 || (end >= 0 && end < start) {
		return "", errors.New("invalid byte range")
	}
	h := "bytes=" + strconv.FormatInt(start, 10) + "-"
	if end >= 0 {
		h += strconv.FormatInt(end, 10)
	}
	return h, nil
}

// The Content-Length of a partial response is the slice length, not the file size.
func rangeTotal(header string, start, end int64) (int64, error) {
	span, total, ok := strings.Cut(strings.TrimPrefix(header, "bytes "), "/")
	first, last, _ := strings.Cut(span, "-")
	a, errA := strconv.ParseInt(first, 10, 64)
	b, errB := strconv.ParseInt(last, 10, 64)
	if !ok || !strings.HasPrefix(header, "bytes ") || errA != nil || errB != nil ||
		a != start || b < a || (end >= 0 && b > end) {
		return -1, errors.New("invalid storage range response")
	}
	if total == "*" {
		return -1, nil
	}
	n, err := strconv.ParseInt(total, 10, 64)
	if err != nil || n <= b || (b != n-1 && b != end) {
		return -1, errors.New("inconsistent storage range size")
	}
	return n, nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
