package cache

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

var extByContentType = map[string]string{
	"image/webp": "webp",
	"image/jpeg": "jpg",
	"image/png":  "png",
	"image/avif": "avif",
}

var contentTypeByExt = map[string]string{
	"webp": "image/webp",
	"jpg":  "image/jpeg",
	"png":  "image/png",
	"avif": "image/avif",
	"bin":  "application/octet-stream",
}

type lruItem struct {
	keyHash string
	name    string
	size    int64
	mod     time.Time
}

// DiskLRU is a bounded on-disk LRU cache. Entries are content-addressed by the SHA-256 of the key,
// indexed in O(1) by that hex digest, written atomically through a temp file rename, and evicted
// oldest-use-first when the byte budget is exceeded.
type DiskLRU struct {
	dir      string
	maxBytes int64
	mu       sync.Mutex
	order    *list.List
	index    map[string]*list.Element
	total    int64
}

// OpenDiskLRU opens or creates a cache directory and indexes existing entries by modification time.
func OpenDiskLRU(dir string, maxBytes int64) (*DiskLRU, error) {
	if maxBytes <= 0 {
		return nil, errors.New("disk lru max bytes must be positive")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create cache dir: %w", err)
	}
	c := &DiskLRU{dir: dir, maxBytes: maxBytes, order: list.New(), index: make(map[string]*list.Element)}
	dirEntries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("scan cache dir: %w", err)
	}
	var items []lruItem
	for _, de := range dirEntries {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if strings.HasPrefix(name, ".tmp-") {
			_ = os.Remove(filepath.Join(dir, name))
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		items = append(items, lruItem{
			keyHash: keyHashFromFileName(name),
			name:    name,
			size:    info.Size(),
			mod:     info.ModTime(),
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].mod.Before(items[j].mod) })
	for _, it := range items {
		it := it
		if prev, exists := c.index[it.keyHash]; exists {
			c.removeLocked(prev)
		}
		c.index[it.keyHash] = c.order.PushFront(&it)
		c.total += it.size
	}
	c.evictLocked()
	return c, nil
}

func keyHash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func keyHashFromFileName(name string) string {
	if dot := strings.IndexByte(name, '.'); dot > 0 {
		return name[:dot]
	}
	return name
}

func fileNameFromHash(kh, contentType string) string {
	ext, ok := extByContentType[contentType]
	if !ok {
		ext = "bin"
	}
	return kh + "." + ext
}

// Entry describes a cache hit. Close the file when finished.
type Entry struct {
	File        *os.File
	ContentType string
	ModTime     time.Time
	Size        int64
}

// Open returns a cache hit in O(1) and marks it as recently used in memory without mutating file mtime.
func (c *DiskLRU) Open(key string) (*Entry, bool) {
	kh := keyHash(key)
	c.mu.Lock()
	var name string
	if el, ok := c.index[kh]; ok {
		name = el.Value.(*lruItem).name
		c.order.MoveToFront(el)
	}
	c.mu.Unlock()
	if name == "" {
		return nil, false
	}
	f, err := os.Open(filepath.Join(c.dir, name))
	if err != nil {
		c.dropHash(kh, name)
		return nil, false
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		c.dropHash(kh, name)
		return nil, false
	}
	ext := strings.TrimPrefix(filepath.Ext(name), ".")
	ct := contentTypeByExt[ext]
	if ct == "" {
		ct = "application/octet-stream"
	}
	return &Entry{File: f, ContentType: ct, ModTime: info.ModTime(), Size: info.Size()}, true
}

// Get returns a cached payload.
func (c *DiskLRU) Get(key string) ([]byte, string, bool) {
	e, ok := c.Open(key)
	if !ok {
		return nil, "", false
	}
	defer e.File.Close()
	data := make([]byte, e.Size)
	if _, err := e.File.ReadAt(data, 0); err != nil && int64(len(data)) > 0 {
		name := filepath.Base(e.File.Name())
		c.dropHash(keyHashFromFileName(name), name)
		return nil, "", false
	}
	return data, e.ContentType, true
}

// Put stores a payload in O(1) and evicts older entries until the budget holds.
func (c *DiskLRU) Put(key string, data []byte, contentType string) error {
	size := int64(len(data))
	if size > c.maxBytes {
		return errors.New("payload exceeds cache budget")
	}
	kh := keyHash(key)
	name := fileNameFromHash(kh, contentType)
	tmp, err := os.CreateTemp(c.dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := os.Rename(tmpName, filepath.Join(c.dir, name)); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if el, ok := c.index[kh]; ok {
		prev := el.Value.(*lruItem)
		c.total -= prev.size
		c.order.Remove(el)
		if prev.name != name {
			_ = os.Remove(filepath.Join(c.dir, prev.name))
		}
	}
	it := &lruItem{keyHash: kh, name: name, size: size, mod: time.Now()}
	c.index[kh] = c.order.PushFront(it)
	c.total += size
	c.evictLocked()
	return nil
}

// Size returns the total cached bytes.
func (c *DiskLRU) Size() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.total
}

// Len returns the number of cached entries.
func (c *DiskLRU) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.index)
}

func (c *DiskLRU) dropHash(kh, expectedName string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.index[kh]; ok && el.Value.(*lruItem).name == expectedName {
		c.removeLocked(el)
	}
}

func (c *DiskLRU) removeLocked(el *list.Element) {
	it := el.Value.(*lruItem)
	c.total -= it.size
	c.order.Remove(el)
	delete(c.index, it.keyHash)
	_ = os.Remove(filepath.Join(c.dir, it.name))
}

func (c *DiskLRU) evictLocked() {
	for c.total > c.maxBytes {
		el := c.order.Back()
		if el == nil {
			return
		}
		c.removeLocked(el)
	}
}
