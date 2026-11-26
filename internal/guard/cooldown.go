package guard

import (
	"sync"
	"time"
)

// Cooldown provides a concurrent-safe in-memory TTL deduplication window for page hits.
type Cooldown struct {
	mu      sync.Mutex
	entries map[string]time.Time
	ttl     time.Duration
	now     func() time.Time
	stopCh  chan struct{}
	wg      sync.WaitGroup
}

// NewCooldown constructs a Cooldown tracker with periodic background cleanup.
func NewCooldown(ttl, cleanupInterval time.Duration) *Cooldown {
	c := &Cooldown{
		entries: make(map[string]time.Time),
		ttl:     ttl,
		now:     time.Now,
		stopCh:  make(chan struct{}),
	}
	if ttl > 0 && cleanupInterval > 0 {
		c.wg.Add(1)
		go c.cleanupLoop(cleanupInterval)
	}
	return c
}

func (c *Cooldown) cleanupLoop(interval time.Duration) {
	defer c.wg.Done()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			c.Cleanup()
		case <-c.stopCh:
			return
		}
	}
}

// Allow returns true if key is not currently inside its cooldown window and records its new expiry.
func (c *Cooldown) Allow(key string) bool {
	if c.ttl <= 0 {
		return true
	}
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()

	if exp, ok := c.entries[key]; ok && now.Before(exp) {
		return false
	}
	c.entries[key] = now.Add(c.ttl)
	return true
}

// Revert removes a previously recorded cooldown entry (for example, if persistence failed).
func (c *Cooldown) Revert(key string) {
	if c.ttl <= 0 {
		return
	}
	c.mu.Lock()
	delete(c.entries, key)
	c.mu.Unlock()
}

// Cleanup evicts all expired cooldown entries.
func (c *Cooldown) Cleanup() {
	now := c.now()
	c.mu.Lock()
	for k, exp := range c.entries {
		if !now.Before(exp) {
			delete(c.entries, k)
		}
	}
	c.mu.Unlock()
}

// Len returns the number of entries currently stored.
func (c *Cooldown) Len() int {
	c.mu.Lock()
	n := len(c.entries)
	c.mu.Unlock()
	return n
}

// Close stops the background cleanup goroutine and waits for it to exit.
func (c *Cooldown) Close() {
	select {
	case <-c.stopCh:
		return
	default:
		close(c.stopCh)
	}
	c.wg.Wait()
}
