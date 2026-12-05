package handlers

import (
	"testing"
	"time"
)

// limiterAt is a limiter whose clock the test moves.
func limiterAt(limit int, window time.Duration, maxKeys int) (*attemptLimiter, *time.Time) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	l := newAttemptLimiter(limit, window, maxKeys)
	l.now = func() time.Time { return now }
	return l, &now
}

func TestAttemptLimiterCountsFailuresOnly(t *testing.T) {
	l, _ := limiterAt(3, 15*time.Minute, 100)
	// Successes never count.
	for range 10 {
		if ok, _ := l.Check("t", "198.51.100.1", "admin"); !ok {
			t.Fatal("refused before any failure")
		}
		l.Succeed("t", "198.51.100.1", "admin")
	}
	l.Fail("t", "198.51.100.1", "admin")
	l.Fail("t", "198.51.100.1", "admin")
	l.Succeed("t", "198.51.100.1", "admin") // a success clears the key
	l.Fail("t", "198.51.100.1", "admin")
	l.Fail("t", "198.51.100.1", "admin")
	if ok, _ := l.Check("t", "198.51.100.1", "admin"); !ok {
		t.Fatal("refused after 2 failures since the success; limit is 3")
	}
}

func TestAttemptLimiterPerAddressLimit(t *testing.T) {
	l, now := limiterAt(10, 15*time.Minute, 100)
	for range 10 {
		if ok, _ := l.Check("t", "203.0.113.9", "admin"); !ok {
			t.Fatal("refused before the limit")
		}
		l.Fail("t", "203.0.113.9", "admin")
	}
	ok, retryAfter := l.Check("t", "203.0.113.9", "admin")
	if ok || retryAfter != 15*time.Minute {
		t.Fatalf("after 10 failures: ok %v, retry after %v; want refused for 15m", ok, retryAfter)
	}
	// The attacker's failures do not hold back the real user's address, another
	// identity or another tenant.
	for _, k := range [][3]string{{"t", "198.51.100.1", "admin"}, {"t", "203.0.113.9", "editor"}, {"u", "203.0.113.9", "admin"}} {
		if ok, _ := l.Check(k[0], k[1], k[2]); !ok {
			t.Errorf("%v refused by another key's failures", k)
		}
	}
	*now = now.Add(15 * time.Minute)
	if ok, _ := l.Check("t", "203.0.113.9", "admin"); !ok {
		t.Fatal("still refused after the window ended")
	}
	if normaliseIdentity("  Admin ") != normaliseIdentity("admin") {
		t.Fatal("case variants of a username do not share a key")
	}
}

func TestAttemptLimiterSweepsExpired(t *testing.T) {
	l, now := limiterAt(10, time.Minute, 3)
	l.Fail("t", "a", "x")
	l.Fail("t", "b", "x")
	l.Fail("t", "c", "x")
	*now = now.Add(2 * time.Minute)
	l.Fail("t", "d", "x") // the map is full: expired keys are swept first
	if len(l.entries) != 1 {
		t.Fatalf("%d keys after the sweep, want 1", len(l.entries))
	}
	// A full map of live keys still records and never refuses a new key.
	l.Fail("t", "e", "x")
	l.Fail("t", "f", "x")
	l.Fail("t", "g", "x")
	if ok, _ := l.Check("t", "h", "x"); !ok {
		t.Fatal("a full map refused a new key")
	}
	if len(l.entries) != 4 {
		t.Fatalf("%d keys, want 4 (no live key dropped)", len(l.entries))
	}
}
