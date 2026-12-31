package cache

import (
	"bytes"
	"fmt"
	"testing"
	"time"
)

func TestTTLCacheExpiry(t *testing.T) {
	c := NewTTLCache[string](0)
	now := time.Now()
	c.SetClock(func() time.Time { return now })
	c.Set("k", "v", time.Minute)
	if v, ok := c.Get("k"); !ok || v != "v" {
		t.Fatalf("expected hit, got %q %v", v, ok)
	}
	c.SetClock(func() time.Time { return now.Add(2 * time.Minute) })
	if _, ok := c.Get("k"); ok {
		t.Fatal("expected expiry")
	}
	if c.Len() != 0 {
		t.Fatal("expected empty cache")
	}
}

func TestTTLCacheBounded(t *testing.T) {
	c := NewTTLCache[int](3)
	for i := 0; i < 10; i++ {
		c.Set(fmt.Sprint(i), i, time.Hour)
	}
	if c.Len() > 3 {
		t.Fatalf("cache exceeded bound: %d", c.Len())
	}
}

func TestRateLimiterSlidingWindow(t *testing.T) {
	l := NewRateLimiter(3, time.Minute)
	now := time.Now()
	l.SetClock(func() time.Time { return now })
	for i := 0; i < 3; i++ {
		if !l.Allow("ip") {
			t.Fatalf("attempt %d should pass", i)
		}
	}
	if l.Allow("ip") {
		t.Fatal("fourth attempt must be blocked")
	}
	if !l.Allow("other") {
		t.Fatal("other key must be independent")
	}
	l.SetClock(func() time.Time { return now.Add(61 * time.Second) })
	if !l.Allow("ip") {
		t.Fatal("window should have slid")
	}
	l.Reset("ip")
	if !l.Allow("ip") {
		t.Fatal("reset should clear")
	}
}

func TestDiskLRUEvictionAndPersistence(t *testing.T) {
	dir := t.TempDir()
	c, err := OpenDiskLRU(dir, 100)
	if err != nil {
		t.Fatal(err)
	}
	blob := func(b byte) []byte { return bytes.Repeat([]byte{b}, 40) }
	if err := c.Put("a", blob('a'), "image/webp"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	if err := c.Put("b", blob('b'), "image/jpeg"); err != nil {
		t.Fatal(err)
	}
	// Touch a so b becomes the eviction candidate and verify Open preserves mtime (for HTTP 304).
	entry, ok := c.Open("a")
	if !ok {
		t.Fatal("expected a to be cached")
	}
	infoBefore, err := entry.File.Stat()
	_ = entry.File.Close()
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(15 * time.Millisecond)
	entry2, ok := c.Open("a")
	if !ok {
		t.Fatal("expected a to remain cached")
	}
	infoAfter, err := entry2.File.Stat()
	_ = entry2.File.Close()
	if err != nil {
		t.Fatal(err)
	}
	if !infoBefore.ModTime().Equal(infoAfter.ModTime()) {
		t.Fatalf("DiskLRU.Open mutated ModTime: before=%v after=%v", infoBefore.ModTime(), infoAfter.ModTime())
	}
	if err := c.Put("c", blob('c'), "image/webp"); err != nil {
		t.Fatal(err)
	}
	if c.Size() > 100 {
		t.Fatalf("budget exceeded: %d", c.Size())
	}
	if _, _, ok := c.Get("b"); ok {
		t.Fatal("b should have been evicted")
	}
	data, ct, ok := c.Get("a")
	if !ok || ct != "image/webp" || !bytes.Equal(data, blob('a')) {
		t.Fatalf("a lost: ok=%v ct=%s", ok, ct)
	}
	if err := c.Put("huge", bytes.Repeat([]byte{1}, 101), "image/webp"); err == nil {
		t.Fatal("oversized payload must be rejected")
	}

	reopened, err := OpenDiskLRU(dir, 100)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Len() != c.Len() || reopened.Size() != c.Size() {
		t.Fatalf("reopen mismatch: %d/%d vs %d/%d", reopened.Len(), reopened.Size(), c.Len(), c.Size())
	}
	if data, _, ok := reopened.Get("a"); !ok || !bytes.Equal(data, blob('a')) {
		t.Fatal("persisted entry missing after reopen")
	}
	smaller, err := OpenDiskLRU(dir, 50)
	if err != nil {
		t.Fatal(err)
	}
	if smaller.Size() > 50 {
		t.Fatalf("startup scan must enforce budget: %d", smaller.Size())
	}
}

func TestDerivativeStore(t *testing.T) {
	s, err := NewDerivativeStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id := "11111111-2222-3333-4444-555555555555"
	if s.Exists(id, DerivativeThumb) {
		t.Fatal("unexpected derivative")
	}
	if err := s.Put(id, DerivativeThumb, []byte("thumb")); err != nil {
		t.Fatal(err)
	}
	data, err := s.Read(id, DerivativeThumb)
	if err != nil || string(data) != "thumb" {
		t.Fatalf("read: %v %q", err, data)
	}
	if err := s.Put("../evil", DerivativeThumb, nil); err == nil {
		t.Fatal("path traversal must be rejected")
	}
	if err := s.DeleteAsset(id); err != nil || s.Exists(id, DerivativeThumb) {
		t.Fatal("delete failed")
	}
}
