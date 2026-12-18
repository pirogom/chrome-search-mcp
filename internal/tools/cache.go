package tools

import (
	"context"
	"sync"
	"time"
)

type cacheEntry[V any] struct {
	val       V
	expiresAt time.Time
}

type inflightCall[V any] struct {
	done chan struct{}
	val  V
	err  error
}

// flightCache combines singleflight in-flight deduplication with a bounded TTL cache.
type flightCache[V any] struct {
	ttl        time.Duration
	maxEntries int

	mu       sync.Mutex
	entries  map[string]cacheEntry[V]
	inflight map[string]*inflightCall[V]
}

func newFlightCache[V any](ttl time.Duration, maxEntries int) *flightCache[V] {
	if maxEntries <= 0 {
		maxEntries = 128
	}
	return &flightCache[V]{
		ttl:        ttl,
		maxEntries: maxEntries,
		entries:    make(map[string]cacheEntry[V]),
		inflight:   make(map[string]*inflightCall[V]),
	}
}

// Do returns a cached value if fresh, joins an in-flight call for the same key if one exists,
// or executes fn once and shares the result with all concurrent waiters.
func (c *flightCache[V]) Do(
	ctx context.Context,
	key string,
	shouldCache func(V) bool,
	fn func(context.Context) (V, error),
) (V, error) {
	now := time.Now()

	c.mu.Lock()
	if c.ttl > 0 {
		if e, ok := c.entries[key]; ok {
			if now.Before(e.expiresAt) {
				c.mu.Unlock()
				return e.val, nil
			}
			delete(c.entries, key)
		}
	}

	if call, ok := c.inflight[key]; ok {
		c.mu.Unlock()
		select {
		case <-call.done:
			return call.val, call.err
		case <-ctx.Done():
			var zero V
			return zero, ctx.Err()
		}
	}

	call := &inflightCall[V]{done: make(chan struct{})}
	c.inflight[key] = call
	c.mu.Unlock()

	// Run shared work detached from any single waiter's cancellation so other
	// concurrent callers still receive the result; bridge timeouts bound execution.
	go func() {
		val, err := fn(context.WithoutCancel(ctx))

		c.mu.Lock()
		call.val = val
		call.err = err
		if err == nil && c.ttl > 0 && (shouldCache == nil || shouldCache(val)) {
			c.evictIfNeededLocked(time.Now())
			c.entries[key] = cacheEntry[V]{
				val:       val,
				expiresAt: time.Now().Add(c.ttl),
			}
		}
		delete(c.inflight, key)
		close(call.done)
		c.mu.Unlock()
	}()

	select {
	case <-call.done:
		return call.val, call.err
	case <-ctx.Done():
		var zero V
		return zero, ctx.Err()
	}
}

func (c *flightCache[V]) evictIfNeededLocked(now time.Time) {
	if len(c.entries) < c.maxEntries {
		return
	}
	// First purge expired entries.
	for k, e := range c.entries {
		if !now.Before(e.expiresAt) {
			delete(c.entries, k)
		}
	}
	if len(c.entries) < c.maxEntries {
		return
	}
	// Evict the entry expiring soonest.
	var oldestKey string
	var oldestTime time.Time
	first := true
	for k, e := range c.entries {
		if first || e.expiresAt.Before(oldestTime) {
			oldestKey = k
			oldestTime = e.expiresAt
			first = false
		}
	}
	if oldestKey != "" {
		delete(c.entries, oldestKey)
	}
}
