package guard

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

type ipVisitor struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// IPRateLimiter enforces per-IP token bucket rate limiting with periodic idle eviction.
type IPRateLimiter struct {
	mu       sync.Mutex
	visitors map[string]*ipVisitor
	rps      rate.Limit
	burst    int
	idleTTL  time.Duration
	now      func() time.Time
	stopCh   chan struct{}
	wg       sync.WaitGroup
}

// NewIPRateLimiter creates a per-IP limiter and starts a background cleanup loop.
func NewIPRateLimiter(rps float64, burst int, idleTTL, cleanupInterval time.Duration) *IPRateLimiter {
	l := &IPRateLimiter{
		visitors: make(map[string]*ipVisitor),
		rps:      rate.Limit(rps),
		burst:    burst,
		idleTTL:  idleTTL,
		now:      time.Now,
		stopCh:   make(chan struct{}),
	}
	if idleTTL > 0 && cleanupInterval > 0 {
		l.wg.Add(1)
		go l.cleanupLoop(cleanupInterval)
	}
	return l
}

func (l *IPRateLimiter) cleanupLoop(interval time.Duration) {
	defer l.wg.Done()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			l.Cleanup()
		case <-l.stopCh:
			return
		}
	}
}

// Allow reports whether a request from ip may proceed now.
func (l *IPRateLimiter) Allow(ip string) bool {
	if ip == "" {
		ip = "unknown"
	}
	now := l.now()
	l.mu.Lock()
	v, ok := l.visitors[ip]
	if !ok {
		v = &ipVisitor{
			limiter: rate.NewLimiter(l.rps, l.burst),
		}
		l.visitors[ip] = v
	}
	v.lastSeen = now
	lim := v.limiter
	l.mu.Unlock()

	return lim.AllowN(now, 1)
}

// Cleanup evicts IP entries idle longer than idleTTL.
func (l *IPRateLimiter) Cleanup() {
	if l.idleTTL <= 0 {
		return
	}
	cutoff := l.now().Add(-l.idleTTL)
	l.mu.Lock()
	for ip, v := range l.visitors {
		if v.lastSeen.Before(cutoff) {
			delete(l.visitors, ip)
		}
	}
	l.mu.Unlock()
}

// Len returns the number of tracked IP entries.
func (l *IPRateLimiter) Len() int {
	l.mu.Lock()
	n := len(l.visitors)
	l.mu.Unlock()
	return n
}

// Close stops the background cleanup goroutine and waits for it to exit.
func (l *IPRateLimiter) Close() {
	select {
	case <-l.stopCh:
		return
	default:
		close(l.stopCh)
	}
	l.wg.Wait()
}
