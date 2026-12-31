package storage

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"luminavault/backend/internal/domain"
)

var (
	_ domain.ListableStorageDriver = (*LocalDriver)(nil)
	_ domain.ListableStorageDriver = (*S3Driver)(nil)
	_ domain.ListableStorageDriver = (*AListDriver)(nil)
)

func shouldIgnoreListedName(name string) bool {
	base := path.Base(strings.ReplaceAll(name, "\\", "/"))
	switch base {
	case "", ".", "..", ".DS_Store", "Thumbs.db", "desktop.ini":
		return true
	}
	lower := strings.ToLower(base)
	return strings.HasPrefix(base, "._") ||
		strings.HasPrefix(base, ".lv-") ||
		strings.HasSuffix(lower, ".tmp") ||
		strings.HasSuffix(lower, ".part") ||
		strings.HasSuffix(lower, ".rsync-partial")
}

func cleanListPrefix(prefix string) (string, error) {
	prefix = strings.TrimSpace(strings.ReplaceAll(prefix, "\\", "/"))
	prefix = strings.Trim(prefix, "/")
	if prefix == "" || prefix == "." {
		return "", nil
	}
	return relative(prefix)
}

// ListObjects recursively enumerates regular files beneath root (or optional prefix) confined via os.Root.
func (d *LocalDriver) ListObjects(ctx context.Context, prefix string) ([]domain.StorageObjectEntry, error) {
	clean, err := cleanListPrefix(prefix)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(d.root)
	if errors.Is(err, os.ErrNotExist) {
		return []domain.StorageObjectEntry{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open storage root: %w", err)
	}
	defer root.Close()

	walkStart := "."
	if clean != "" {
		walkStart = clean
		info, serr := root.Stat(walkStart)
		if errors.Is(serr, os.ErrNotExist) {
			return []domain.StorageObjectEntry{}, nil
		}
		if serr != nil {
			return nil, serr
		}
		if !info.IsDir() {
			return []domain.StorageObjectEntry{}, nil
		}
	}
	rootFS := root.FS()
	var out []domain.StorageObjectEntry
	err = fs.WalkDir(rootFS, walkStart, func(relPath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, fs.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		if shouldIgnoreListedName(entry.Name()) {
			return nil
		}
		fi, err := entry.Info()
		if err != nil {
			return err
		}
		out = append(out, domain.StorageObjectEntry{
			RelPath: relPath,
			Size:    fi.Size(),
			ModTime: fi.ModTime(),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ListObjects enumerates all objects under bucket prefix (plus optional subpath) via paginated ListObjectsV2.
func (d *S3Driver) ListObjects(ctx context.Context, prefix string) ([]domain.StorageObjectEntry, error) {
	clean, err := cleanListPrefix(prefix)
	if err != nil {
		return nil, err
	}
	fullPrefix := d.prefix
	if clean != "" {
		if fullPrefix == "" {
			fullPrefix = clean + "/"
		} else {
			fullPrefix = strings.TrimRight(fullPrefix, "/") + "/" + clean + "/"
		}
	}
	baseStrip := ""
	if d.prefix != "" {
		baseStrip = strings.Trim(d.prefix, "/") + "/"
	}
	var out []domain.StorageObjectEntry
	var token *string
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		resp, err := d.client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{
			Bucket:            &d.bucket,
			Prefix:            aws.String(fullPrefix),
			ContinuationToken: token,
		})
		if err != nil {
			return nil, err
		}
		for _, obj := range resp.Contents {
			key := aws.ToString(obj.Key)
			if key == "" || strings.HasSuffix(key, "/") {
				continue
			}
			rel := key
			if baseStrip != "" {
				rel = strings.TrimPrefix(rel, baseStrip)
			}
			rel = strings.TrimLeft(rel, "/")
			if rel == "" || shouldIgnoreListedName(rel) {
				continue
			}
			out = append(out, domain.StorageObjectEntry{
				RelPath: rel,
				Size:    aws.ToInt64(obj.Size),
				ModTime: aws.ToTime(obj.LastModified),
			})
		}
		if !aws.ToBool(resp.IsTruncated) || resp.NextContinuationToken == nil {
			break
		}
		token = resp.NextContinuationToken
	}
	return out, nil
}

// ListObjects recursively walks directories through OpenList/AList REST /api/fs/list,
// falling back to WebDAV PROPFIND Depth:1 when REST listing is unavailable.
func (d *AListDriver) ListObjects(ctx context.Context, prefix string) ([]domain.StorageObjectEntry, error) {
	clean, err := cleanListPrefix(prefix)
	if err != nil {
		return nil, err
	}
	startDir := d.root
	if clean != "" {
		startDir = path.Join(d.root, clean)
	}
	out, err := d.restListRecursive(ctx, startDir)
	if !d.fallback(err) {
		return out, err
	}
	return d.davListRecursive(ctx, startDir)
}

func (d *AListDriver) restListRecursive(ctx context.Context, startDir string) ([]domain.StorageObjectEntry, error) {
	queue := []string{startDir}
	var out []domain.StorageObjectEntry
	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dir := queue[0]
		queue = queue[1:]
		page := 1
		for {
			var res struct {
				Content []struct {
					Name     string `json:"name"`
					Size     int64  `json:"size"`
					IsDir    bool   `json:"is_dir"`
					Modified string `json:"modified"`
				} `json:"content"`
				Total int `json:"total"`
			}
			err := d.rest(ctx, "/api/fs/list", map[string]any{
				"path":     dir,
				"page":     page,
				"per_page": 200,
			}, &res)
			if err != nil {
				return nil, err
			}
			for _, item := range res.Content {
				if item.Name == "" {
					continue
				}
				full := path.Join(dir, item.Name)
				if item.IsDir {
					queue = append(queue, full)
					continue
				}
				if shouldIgnoreListedName(item.Name) {
					continue
				}
				rel := strings.TrimPrefix(full, d.root)
				rel = strings.TrimLeft(rel, "/")
				if rel == "" {
					continue
				}
				var modTime time.Time
				if item.Modified != "" {
					if t, perr := time.Parse(time.RFC3339Nano, item.Modified); perr == nil {
						modTime = t
					} else if t, perr := time.Parse(time.RFC3339, item.Modified); perr == nil {
						modTime = t
					}
				}
				out = append(out, domain.StorageObjectEntry{
					RelPath: rel,
					Size:    item.Size,
					ModTime: modTime,
				})
			}
			if len(res.Content) == 0 || page*200 >= res.Total {
				break
			}
			page++
		}
	}
	return out, nil
}

func (d *AListDriver) davListRecursive(ctx context.Context, startDir string) ([]domain.StorageObjectEntry, error) {
	queue := []string{strings.TrimRight(startDir, "/")}
	if queue[0] == "" {
		queue[0] = "/"
	}
	davParsed, err := url.Parse(d.dav)
	if err != nil {
		return nil, err
	}
	davBasePath := strings.TrimRight(davParsed.Path, "/")
	var out []domain.StorageObjectEntry
	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dir := queue[0]
		queue = queue[1:]
		req, err := http.NewRequestWithContext(ctx, "PROPFIND", d.dav+escapedPath(dir), nil)
		if err != nil {
			return nil, err
		}
		d.basicAuth(req)
		req.Header.Set("Depth", "1")
		resp, err := doRequest(req, nil)
		if err != nil {
			return nil, err
		}
		if err := davStatus(resp); err != nil {
			resp.Body.Close()
			return nil, err
		}
		var doc struct {
			Responses []struct {
				Href  string `xml:"href"`
				Props []struct {
					Status       string `xml:"status"`
					Size         string `xml:"prop>getcontentlength"`
					LastModified string `xml:"prop>getlastmodified"`
					Collection   *struct{} `xml:"prop>resourcetype>collection"`
				} `xml:"propstat"`
			} `xml:"response"`
		}
		decErr := xml.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&doc)
		resp.Body.Close()
		if decErr != nil {
			return nil, decErr
		}
		for _, r := range doc.Responses {
			u, perr := url.Parse(r.Href)
			hrefPath := r.Href
			if perr == nil {
				hrefPath = u.Path
			}
			unescaped, uerr := url.PathUnescape(hrefPath)
			if uerr == nil {
				hrefPath = unescaped
			}
			cleanHref := path.Clean("/" + strings.TrimPrefix(hrefPath, davBasePath))
			cleanDir := path.Clean(dir)
			if cleanHref == cleanDir || cleanHref == "." {
				continue
			}
			isDir := false
			var size int64
			var modTime time.Time
			for _, ps := range r.Props {
				if ps.Status != "" && !strings.Contains(ps.Status, " 200") {
					continue
				}
				if ps.Collection != nil {
					isDir = true
				}
				if ps.Size != "" {
					if n, serr := strconv.ParseInt(strings.TrimSpace(ps.Size), 10, 64); serr == nil {
						size = n
					}
				}
				if ps.LastModified != "" {
					if t, terr := http.ParseTime(ps.LastModified); terr == nil {
						modTime = t
					}
				}
			}
			if isDir || strings.HasSuffix(r.Href, "/") {
				queue = append(queue, cleanHref)
				continue
			}
			if shouldIgnoreListedName(cleanHref) {
				continue
			}
			rel := strings.TrimPrefix(cleanHref, strings.TrimRight(d.root, "/"))
			rel = strings.TrimLeft(rel, "/")
			if rel == "" {
				continue
			}
			out = append(out, domain.StorageObjectEntry{
				RelPath: rel,
				Size:    size,
				ModTime: modTime,
			})
		}
	}
	return out, nil
}

// Verify helper for callers checking errors from storage listings.
func EnsureListable(driver domain.StorageDriver) (domain.ListableStorageDriver, error) {
	if ld, ok := driver.(domain.ListableStorageDriver); ok {
		return ld, nil
	}
	return nil, fmt.Errorf("storage driver %s does not support listing", driver.Type())
}
