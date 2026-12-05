package handlers

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// attemptLimiter counts failed attempts per tenant, client address and identity. After
// limit failures inside window, Check refuses until the window that the first failure
// opened ends. Only failures count; a success clears the key, so nobody but the
// failing caller is held back. Expired keys are swept when the map passes maxKeys; a
// full map never refuses anything. No goroutine: everything happens in the calls.
type attemptLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	maxKeys int
	now     func() time.Time
	entries map[string]*attemptEntry
}

type attemptEntry struct {
	failures int
	resetAt  time.Time
}

func newAttemptLimiter(limit int, window time.Duration, maxKeys int) *attemptLimiter {
	return &attemptLimiter{
		limit:   limit,
		window:  window,
		maxKeys: maxKeys,
		now:     time.Now,
		entries: map[string]*attemptEntry{},
	}
}

// authLimiter guards login, password reset and the reset-token check: 10 failures in
// 15 minutes per tenant, address and identity.
var authLimiter = newAttemptLimiter(10, 15*time.Minute, 10000)

// leadLimiter guards the lead routes (codeword sign-in, codeword forgot, reset-token
// check, codeword reset) with the same numbers, apart from authLimiter so an admin who
// is also a lead never shares one bucket.
var leadLimiter = newAttemptLimiter(10, 15*time.Minute, 10000)

func attemptKey(tenantID, ip, identity string) string {
	return tenantID + "|" + ip + "|" + identity
}

// normaliseIdentity trims and lower-cases a username or email, so case variants share
// one key.
func normaliseIdentity(identity string) string {
	return strings.ToLower(strings.TrimSpace(identity))
}

// Check reports whether an attempt may go ahead and, if not, how long until it may.
func (l *attemptLimiter) Check(tenantID, ip, identity string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	e, ok := l.entries[attemptKey(tenantID, ip, identity)]
	if !ok || !now.Before(e.resetAt) || e.failures < l.limit {
		return true, 0
	}
	return false, e.resetAt.Sub(now)
}

// Fail records a failed attempt.
func (l *attemptLimiter) Fail(tenantID, ip, identity string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	key := attemptKey(tenantID, ip, identity)
	if e, ok := l.entries[key]; ok && now.Before(e.resetAt) {
		e.failures++
		return
	}
	if _, ok := l.entries[key]; !ok && len(l.entries) >= l.maxKeys {
		l.sweepLocked(now)
	}
	l.entries[key] = &attemptEntry{failures: 1, resetAt: now.Add(l.window)}
}

// Succeed clears the key after a successful attempt.
func (l *attemptLimiter) Succeed(tenantID, ip, identity string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, attemptKey(tenantID, ip, identity))
}

func (l *attemptLimiter) sweepLocked(now time.Time) {
	for key, e := range l.entries {
		if !now.Before(e.resetAt) {
			delete(l.entries, key)
		}
	}
}

// tooManyAttempts answers 429 with Retry-After in whole seconds (at least 1).
func tooManyAttempts(c *gin.Context, retryAfter time.Duration, body gin.H) {
	seconds := int(math.Ceil(retryAfter.Seconds()))
	if seconds < 1 {
		seconds = 1
	}
	c.Header("Retry-After", strconv.Itoa(seconds))
	c.JSON(http.StatusTooManyRequests, body)
}
