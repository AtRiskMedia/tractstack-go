package handlers

import (
	"sync"

	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// sseLimiter counts open SSE streams per tenant. The check against the cap and the
// increment happen under one lock, so concurrent opens can never pass the cap.
type sseLimiter struct {
	mu     sync.Mutex
	limit  func() int
	counts map[string]int
}

func newSSELimiter(limit func() int) *sseLimiter {
	return &sseLimiter{limit: limit, counts: map[string]int{}}
}

// sseStreams is the process-wide limiter, capped by MAX_SESSIONS_PER_TENANT.
var sseStreams = newSSELimiter(func() int { return config.MaxSessionsPerTenant })

// Acquire takes a stream slot for the tenant. When ok, release must be called once the
// stream ends; it frees the slot and drops a zero entry.
func (l *sseLimiter) Acquire(tenantID string) (release func(), ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.counts[tenantID] >= l.limit() {
		return nil, false
	}
	l.counts[tenantID]++
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.counts[tenantID]--
			if l.counts[tenantID] <= 0 {
				delete(l.counts, tenantID)
			}
		})
	}, true
}

// Count is the tenant's open streams.
func (l *sseLimiter) Count(tenantID string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.counts[tenantID]
}
