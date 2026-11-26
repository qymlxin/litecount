package server

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"

	"litecount/internal/manifest"
	"litecount/internal/store"
)

const maxCustomCacheKeys = 64

type rankKey struct {
	hot  int
	cold int
}

type cachedEntry struct {
	payload   []byte
	expiresAt time.Time
}

// OverviewCache caches pre-serialized GET /overview JSON responses using atomic.Pointer.
type OverviewCache struct {
	store           *store.Store
	manifestMgr     *manifest.Manager
	allowedPrefixes []string
	defaultHot      int
	defaultCold     int
	coldIncludeZero bool
	ttl             time.Duration
	now             func() time.Time

	defaultEntry atomic.Pointer[cachedEntry]
	customMap    atomic.Pointer[map[rankKey]*cachedEntry]
	mu           sync.Mutex
}

// NewOverviewCache constructs an OverviewCache.
func NewOverviewCache(
	st *store.Store,
	manifestMgr *manifest.Manager,
	allowedPrefixes []string,
	defaultHot int,
	defaultCold int,
	coldIncludeZero bool,
	ttl time.Duration,
) *OverviewCache {
	c := &OverviewCache{
		store:           st,
		manifestMgr:     manifestMgr,
		allowedPrefixes: allowedPrefixes,
		defaultHot:      defaultHot,
		defaultCold:     defaultCold,
		coldIncludeZero: coldIncludeZero,
		ttl:             ttl,
		now:             time.Now,
	}
	empty := make(map[rankKey]*cachedEntry)
	c.customMap.Store(&empty)
	return c
}

// Invalidate drops all cached payloads so the next read rebuilds from SQLite.
func (c *OverviewCache) Invalidate() {
	c.defaultEntry.Store(nil)
	empty := make(map[rankKey]*cachedEntry)
	c.customMap.Store(&empty)
}

// Get returns the pre-serialized JSON bytes for the requested (hot, cold) limits.
func (c *OverviewCache) Get(ctx context.Context, hot, cold int) ([]byte, error) {
	isDefault := hot == c.defaultHot && cold == c.defaultCold
	now := c.now()

	if c.ttl > 0 {
		if isDefault {
			if entry := c.defaultEntry.Load(); entry != nil && now.Before(entry.expiresAt) {
				return entry.payload, nil
			}
		} else if m := c.customMap.Load(); m != nil {
			if entry := (*m)[rankKey{hot: hot, cold: cold}]; entry != nil && now.Before(entry.expiresAt) {
				return entry.payload, nil
			}
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	now = c.now()
	if c.ttl > 0 {
		if isDefault {
			if entry := c.defaultEntry.Load(); entry != nil && now.Before(entry.expiresAt) {
				return entry.payload, nil
			}
		} else if m := c.customMap.Load(); m != nil {
			if entry := (*m)[rankKey{hot: hot, cold: cold}]; entry != nil && now.Before(entry.expiresAt) {
				return entry.payload, nil
			}
		}
	}

	payload, err := c.buildPayload(ctx, hot, cold)
	if err != nil {
		return nil, err
	}

	if c.ttl > 0 {
		entry := &cachedEntry{
			payload:   payload,
			expiresAt: now.Add(c.ttl),
		}
		if isDefault {
			c.defaultEntry.Store(entry)
		} else {
			cur := c.customMap.Load()
			var next map[rankKey]*cachedEntry
			if cur != nil && len(*cur) < maxCustomCacheKeys {
				next = make(map[rankKey]*cachedEntry, len(*cur)+1)
				for k, v := range *cur {
					if now.Before(v.expiresAt) {
						next[k] = v
					}
				}
			} else {
				next = make(map[rankKey]*cachedEntry, 1)
			}
			next[rankKey{hot: hot, cold: cold}] = entry
			c.customMap.Store(&next)
		}
	}

	return payload, nil
}

func (c *OverviewCache) buildPayload(ctx context.Context, hot, cold int) ([]byte, error) {
	raw, err := c.store.GetOverviewRaw(ctx)
	if err != nil {
		return nil, err
	}
	var snap *manifest.Snapshot
	if c.manifestMgr != nil {
		snap = c.manifestMgr.Snapshot()
	}
	resp := BuildOverview(raw, snap, c.allowedPrefixes, hot, cold, c.coldIncludeZero)
	return json.Marshal(resp)
}
