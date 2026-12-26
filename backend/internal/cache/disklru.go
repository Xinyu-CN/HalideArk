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
	name string
	size int64
	mod  time.Time
}

// DiskLRU is a bounded on-disk LRU cache. Entries are content-addressed by the SHA-256 of the key,
// written atomically through a temp file rename, and evicted oldest-use-first when the byte budget is exceeded.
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
		items = append(items, lruItem{name: name, size: info.Size(), mod: info.ModTime()})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].mod.Before(items[j].mod) })
	for _, it := range items {
		it := it
		c.index[it.name] = c.order.PushFront(&it)
		c.total += it.size
	}
	c.evictLocked()
	return c, nil
}

func fileName(key, contentType string) string {
	sum := sha256.Sum256([]byte(key))
	ext, ok := extByContentType[contentType]
	if !ok {
		ext = "bin"
	}
	return hex.EncodeToString(sum[:]) + "." + ext
}

func keyPrefix(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:]) + "."
}

// Entry describes a cache hit. Close the file when finished.
type Entry struct {
	File        *os.File
	ContentType string
	ModTime     time.Time
	Size        int64
}

// Open returns a cache hit and marks it as recently used.
func (c *DiskLRU) Open(key string) (*Entry, bool) {
	prefix := keyPrefix(key)
	c.mu.Lock()
	var name string
	for n, el := range c.index {
		if strings.HasPrefix(n, prefix) {
			name = n
			c.order.MoveToFront(el)
			break
		}
	}
	c.mu.Unlock()
	if name == "" {
		return nil, false
	}
	f, err := os.Open(filepath.Join(c.dir, name))
	if err != nil {
		c.drop(name)
		return nil, false
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		c.drop(name)
		return nil, false
	}
	ext := strings.TrimPrefix(filepath.Ext(name), ".")
	ct := contentTypeByExt[ext]
	if ct == "" {
		ct = "application/octet-stream"
	}
	now := time.Now()
	_ = os.Chtimes(filepath.Join(c.dir, name), now, now)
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
		c.drop(filepath.Base(e.File.Name()))
		return nil, "", false
	}
	return data, e.ContentType, true
}

// Put stores a payload and evicts older entries until the budget holds.
func (c *DiskLRU) Put(key string, data []byte, contentType string) error {
	size := int64(len(data))
	if size > c.maxBytes {
		return errors.New("payload exceeds cache budget")
	}
	name := fileName(key, contentType)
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
	prefix := keyPrefix(key)
	for n, el := range c.index {
		if strings.HasPrefix(n, prefix) && n != name {
			c.removeLocked(n, el)
		}
	}
	if err := os.Rename(tmpName, filepath.Join(c.dir, name)); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if el, ok := c.index[name]; ok {
		c.total -= el.Value.(*lruItem).size
		c.order.Remove(el)
	}
	it := &lruItem{name: name, size: size, mod: time.Now()}
	c.index[name] = c.order.PushFront(it)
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

func (c *DiskLRU) drop(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.index[name]; ok {
		c.removeLocked(name, el)
	}
}

func (c *DiskLRU) removeLocked(name string, el *list.Element) {
	c.total -= el.Value.(*lruItem).size
	c.order.Remove(el)
	delete(c.index, name)
	_ = os.Remove(filepath.Join(c.dir, name))
}

func (c *DiskLRU) evictLocked() {
	for c.total > c.maxBytes {
		el := c.order.Back()
		if el == nil {
			return
		}
		c.removeLocked(el.Value.(*lruItem).name, el)
	}
}
