// Package cache provides concurrent-safe in-memory caches, a sliding-window rate limiter,
// and bounded on-disk caches. No external cache service is used.
package cache

import (
	"sync"
	"time"
)

type entry[V any] struct {
	value   V
	expires time.Time
}

// TTLCache is a concurrent-safe in-memory cache with per-entry expiry.
type TTLCache[V any] struct {
	mu      sync.Mutex
	items   map[string]entry[V]
	now     func() time.Time
	maxSize int
	ops     int
}

// NewTTLCache creates a cache. maxSize bounds the entry count (0 means unbounded).
func NewTTLCache[V any](maxSize int) *TTLCache[V] {
	return &TTLCache[V]{items: make(map[string]entry[V]), now: time.Now, maxSize: maxSize}
}

// SetClock overrides the time source, used by tests.
func (c *TTLCache[V]) SetClock(now func() time.Time) {
	c.mu.Lock()
	c.now = now
	c.mu.Unlock()
}

// Set stores a value for ttl. A non-positive ttl removes the key.
func (c *TTLCache[V]) Set(key string, value V, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ttl <= 0 {
		delete(c.items, key)
		return
	}
	now := c.now()
	c.ops++
	if c.ops%256 == 0 || (c.maxSize > 0 && len(c.items) >= c.maxSize) {
		c.sweepLocked(now)
	}
	if c.maxSize > 0 && len(c.items) >= c.maxSize {
		if _, exists := c.items[key]; !exists {
			c.evictOldestLocked()
		}
	}
	c.items[key] = entry[V]{value: value, expires: now.Add(ttl)}
}

// Get returns a live value.
func (c *TTLCache[V]) Get(key string) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.items[key]
	if !ok {
		var zero V
		return zero, false
	}
	if !c.now().Before(e.expires) {
		delete(c.items, key)
		var zero V
		return zero, false
	}
	return e.value, true
}

// Delete removes a key.
func (c *TTLCache[V]) Delete(key string) {
	c.mu.Lock()
	delete(c.items, key)
	c.mu.Unlock()
}

// Len returns the number of live entries.
func (c *TTLCache[V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sweepLocked(c.now())
	return len(c.items)
}

func (c *TTLCache[V]) sweepLocked(now time.Time) {
	for k, e := range c.items {
		if !now.Before(e.expires) {
			delete(c.items, k)
		}
	}
}

func (c *TTLCache[V]) evictOldestLocked() {
	var oldestKey string
	var oldest time.Time
	first := true
	for k, e := range c.items {
		if first || e.expires.Before(oldest) {
			oldestKey, oldest, first = k, e.expires, false
		}
	}
	if !first {
		delete(c.items, oldestKey)
	}
}

// DefaultRateLimiterMaxKeys caps tracked keys in RateLimiter to prevent memory exhaustion.
const DefaultRateLimiterMaxKeys = 16384

// RateLimiter is a sliding-window limiter keyed by an arbitrary string such as a client IP.
type RateLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	maxKeys int
	hits    map[string][]time.Time
	now     func() time.Time
	ops     int
}

// NewRateLimiter allows at most limit events per key within window.
func NewRateLimiter(limit int, window time.Duration) *RateLimiter {
	return &RateLimiter{
		limit:   limit,
		window:  window,
		maxKeys: DefaultRateLimiterMaxKeys,
		hits:    make(map[string][]time.Time),
		now:     time.Now,
	}
}

// SetClock overrides the time source, used by tests.
func (l *RateLimiter) SetClock(now func() time.Time) {
	l.mu.Lock()
	l.now = now
	l.mu.Unlock()
}

func (l *RateLimiter) prune(key string, now time.Time) []time.Time {
	cutoff := now.Add(-l.window)
	hits := l.hits[key]
	i := 0
	for i < len(hits) && !hits[i].After(cutoff) {
		i++
	}
	hits = hits[i:]
	if len(hits) == 0 {
		delete(l.hits, key)
		return nil
	}
	l.hits[key] = hits
	return hits
}

// Allow records an attempt and reports whether it is within the limit.
func (l *RateLimiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.ops++
	if l.ops%512 == 0 {
		for k := range l.hits {
			l.prune(k, now)
		}
	}
	hits := l.prune(key, now)
	if len(hits) >= l.limit {
		return false
	}
	if len(hits) == 0 && l.maxKeys > 0 && len(l.hits) >= l.maxKeys {
		for k := range l.hits {
			l.prune(k, now)
		}
		if len(l.hits) >= l.maxKeys {
			var oldestKey string
			var oldestTime time.Time
			first := true
			for k, kh := range l.hits {
				if len(kh) == 0 {
					oldestKey = k
					first = false
					break
				}
				last := kh[len(kh)-1]
				if first || last.Before(oldestTime) {
					oldestKey, oldestTime, first = k, last, false
				}
			}
			if !first {
				delete(l.hits, oldestKey)
			}
		}
	}
	l.hits[key] = append(hits, now)
	return true
}

// Reset clears the attempts for a key, used after a successful login.
func (l *RateLimiter) Reset(key string) {
	l.mu.Lock()
	delete(l.hits, key)
	l.mu.Unlock()
}
