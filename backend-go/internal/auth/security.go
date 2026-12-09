package auth

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

type limiterEntry struct {
	lim      *rate.Limiter
	lastSeen time.Time
}

// KeyLimiter enforces per-key rate limits with automatic TTL eviction and a hard entry cap
// so rotating keys/IPs cannot cause unbounded memory growth.
type KeyLimiter struct {
	mu           sync.Mutex
	limiters     map[string]*limiterEntry
	r            rate.Limit
	burst        int
	idleTTL      time.Duration
	maxEntries   int
	lastCleanup  time.Time
	cleanupEvery time.Duration
	nowFunc      func() time.Time
}

func NewKeyLimiter(r rate.Limit, burst int) *KeyLimiter {
	return NewKeyLimiterWithBounds(r, burst, 15*time.Minute, 50000)
}

func NewKeyLimiterWithBounds(r rate.Limit, burst int, idleTTL time.Duration, maxEntries int) *KeyLimiter {
	if idleTTL <= 0 {
		idleTTL = 15 * time.Minute
	}
	if maxEntries <= 0 {
		maxEntries = 50000
	}
	return &KeyLimiter{
		limiters:     make(map[string]*limiterEntry),
		r:            r,
		burst:        burst,
		idleTTL:      idleTTL,
		maxEntries:   maxEntries,
		lastCleanup:  time.Now(),
		cleanupEvery: time.Minute,
		nowFunc:      time.Now,
	}
}

func (k *KeyLimiter) Allow(key string) bool {
	now := k.nowFunc()

	k.mu.Lock()
	if now.Sub(k.lastCleanup) >= k.cleanupEvery {
		k.evictLocked(now)
	}
	entry, ok := k.limiters[key]
	if !ok {
		if len(k.limiters) >= k.maxEntries {
			k.evictLocked(now)
			if len(k.limiters) >= k.maxEntries {
				k.evictOldestLocked()
			}
		}
		entry = &limiterEntry{
			lim:      rate.NewLimiter(k.r, k.burst),
			lastSeen: now,
		}
		k.limiters[key] = entry
	} else {
		entry.lastSeen = now
	}
	lim := entry.lim
	k.mu.Unlock()

	return lim.Allow()
}

func (k *KeyLimiter) Len() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.limiters)
}

func (k *KeyLimiter) evictLocked(now time.Time) {
	cutoff := now.Add(-k.idleTTL)
	for key, entry := range k.limiters {
		if entry.lastSeen.Before(cutoff) {
			delete(k.limiters, key)
		}
	}
	k.lastCleanup = now
}

func (k *KeyLimiter) evictOldestLocked() {
	var oldestKey string
	var oldestTime time.Time
	first := true
	for key, entry := range k.limiters {
		if first || entry.lastSeen.Before(oldestTime) {
			oldestKey = key
			oldestTime = entry.lastSeen
			first = false
		}
	}
	if oldestKey != "" {
		delete(k.limiters, oldestKey)
	}
}

type lockoutEntry struct {
	failures    int
	lockCount   int
	lockedUntil time.Time
	lastFailure time.Time
}

// LockoutGuard enforces progressive temporary lockouts after consecutive failures
// (used for IP login floods, unknown-account brute force, and profile PIN attempts).
type LockoutGuard struct {
	mu           sync.Mutex
	entries      map[string]*lockoutEntry
	maxFailures  int
	baseLockout  time.Duration
	maxLockout   time.Duration
	failureDecay time.Duration
	maxEntries   int
	lastCleanup  time.Time
	nowFunc      func() time.Time
}

func NewLockoutGuard(maxFailures int, baseLockout, maxLockout, failureDecay time.Duration) *LockoutGuard {
	if maxFailures <= 0 {
		maxFailures = 5
	}
	if baseLockout <= 0 {
		baseLockout = 15 * time.Minute
	}
	if maxLockout < baseLockout {
		maxLockout = baseLockout
	}
	if failureDecay <= 0 {
		failureDecay = 30 * time.Minute
	}
	return &LockoutGuard{
		entries:      make(map[string]*lockoutEntry),
		maxFailures:  maxFailures,
		baseLockout:  baseLockout,
		maxLockout:   maxLockout,
		failureDecay: failureDecay,
		maxEntries:   50000,
		lastCleanup:  time.Now(),
		nowFunc:      time.Now,
	}
}

// Check returns whether the key is currently locked and the remaining duration.
func (g *LockoutGuard) Check(key string) (bool, time.Duration) {
	now := g.nowFunc()
	g.mu.Lock()
	defer g.mu.Unlock()

	entry, ok := g.entries[key]
	if !ok {
		return false, 0
	}
	if !entry.lockedUntil.IsZero() && now.Before(entry.lockedUntil) {
		return true, entry.lockedUntil.Sub(now)
	}
	if now.Sub(entry.lastFailure) > g.failureDecay {
		delete(g.entries, key)
	}
	return false, 0
}

// RecordFailure increments failure count and applies progressive lockout if the threshold is reached.
func (g *LockoutGuard) RecordFailure(key string) (locked bool, retryAfter time.Duration, failures int) {
	now := g.nowFunc()
	g.mu.Lock()
	defer g.mu.Unlock()

	if now.Sub(g.lastCleanup) >= time.Minute {
		g.evictLocked(now)
	}

	entry, ok := g.entries[key]
	if !ok {
		if len(g.entries) >= g.maxEntries {
			g.evictLocked(now)
			if len(g.entries) >= g.maxEntries {
				g.evictOldestLocked()
			}
		}
		entry = &lockoutEntry{}
		g.entries[key] = entry
	} else if !entry.lastFailure.IsZero() && now.Sub(entry.lastFailure) > g.failureDecay && now.After(entry.lockedUntil) {
		entry.failures = 0
		entry.lockCount = 0
		entry.lockedUntil = time.Time{}
	}

	entry.failures++
	entry.lastFailure = now

	if entry.failures >= g.maxFailures {
		entry.lockCount++
		dur := g.baseLockout
		for i := 1; i < entry.lockCount; i++ {
			dur *= 2
			if dur >= g.maxLockout {
				dur = g.maxLockout
				break
			}
		}
		entry.lockedUntil = now.Add(dur)
		entry.failures = 0
		return true, dur, g.maxFailures
	}

	return false, 0, entry.failures
}

func (g *LockoutGuard) Reset(key string) {
	g.mu.Lock()
	delete(g.entries, key)
	g.mu.Unlock()
}

func (g *LockoutGuard) evictLocked(now time.Time) {
	for key, entry := range g.entries {
		if now.After(entry.lockedUntil) && now.Sub(entry.lastFailure) > g.failureDecay {
			delete(g.entries, key)
		}
	}
	g.lastCleanup = now
}

func (g *LockoutGuard) evictOldestLocked() {
	var oldestKey string
	var oldestTime time.Time
	first := true
	for key, entry := range g.entries {
		if first || entry.lastFailure.Before(oldestTime) {
			oldestKey = key
			oldestTime = entry.lastFailure
			first = false
		}
	}
	if oldestKey != "" {
		delete(g.entries, oldestKey)
	}
}

// TrustedProxyResolver extracts the real client IP only when the direct TCP peer
// belongs to a configured trusted proxy CIDR (e.g., local nginx or Docker bridge).
// True-Client-IP is intentionally ignored because untrusted clients can spoof it.
type TrustedProxyResolver struct {
	nets []*net.IPNet
}

func NewTrustedProxyResolver(cidrs []string) *TrustedProxyResolver {
	nets := make([]*net.IPNet, 0, len(cidrs))
	for _, raw := range cidrs {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if !strings.Contains(s, "/") {
			if ip := net.ParseIP(s); ip != nil {
				if ip.To4() != nil {
					s += "/32"
				} else {
					s += "/128"
				}
			}
		}
		_, ipNet, err := net.ParseCIDR(s)
		if err == nil && ipNet != nil {
			nets = append(nets, ipNet)
		}
	}
	return &TrustedProxyResolver{nets: nets}
}

func (tr *TrustedProxyResolver) isTrusted(ip net.IP) bool {
	if tr == nil || ip == nil {
		return false
	}
	for _, n := range tr.nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func parseHostIP(addr string) net.IP {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return nil
	}
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return net.ParseIP(strings.Trim(host, "[]"))
	}
	return net.ParseIP(strings.Trim(addr, "[]"))
}

// ClientIP returns the canonical client IP without port, trusting X-Forwarded-For / X-Real-IP
// ONLY when the immediate network peer is in the trusted proxy list.
func (tr *TrustedProxyResolver) ClientIP(r *http.Request) string {
	peerIP := parseHostIP(r.RemoteAddr)
	if peerIP == nil {
		return strings.TrimSpace(r.RemoteAddr)
	}
	if !tr.isTrusted(peerIP) {
		return peerIP.String()
	}

	// Walk X-Forwarded-For from right to left and return the first untrusted hop.
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		for i := len(parts) - 1; i >= 0; i-- {
			cand := parseHostIP(parts[i])
			if cand == nil {
				continue
			}
			if !tr.isTrusted(cand) {
				return cand.String()
			}
		}
	}

	if xri := parseHostIP(r.Header.Get("X-Real-IP")); xri != nil {
		return xri.String()
	}

	return peerIP.String()
}

// Middleware rewrites r.RemoteAddr to the validated client IP.
func (tr *TrustedProxyResolver) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = tr.ClientIP(r)
		next.ServeHTTP(w, r)
	})
}

// ClientIPFromRequest extracts a clean IP string (no port) from r.RemoteAddr.
func ClientIPFromRequest(r *http.Request) string {
	if ip := parseHostIP(r.RemoteAddr); ip != nil {
		return ip.String()
	}
	return strings.TrimSpace(r.RemoteAddr)
}
