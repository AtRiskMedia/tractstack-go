package services

import (
	"errors"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// ErrInvalidLeadCredentials is a failed codeword check (unknown email or wrong
// codeword); the caller counts it against the limiter.
var ErrInvalidLeadCredentials = errors.New("invalid credentials")

// ErrLeadBusy means every lead bcrypt slot stayed taken for the whole wait; the caller
// answers 429.
var ErrLeadBusy = errors.New("too many codeword checks at once")

// leadBcryptGate bounds the bcrypt work strangers can start: lead codeword checks
// (sign-in, fast pass, the unknown-email dummy) run at most slots at a time, and a
// check that cannot get a slot within wait is refused.
type leadBcryptGate struct {
	slots chan struct{}
	wait  time.Duration
}

func newLeadBcryptGate(slots int, wait time.Duration) *leadBcryptGate {
	return &leadBcryptGate{slots: make(chan struct{}, slots), wait: wait}
}

// leadBcrypt is the process-wide gate: 4 checks at once, 2 s wait (owner, 2026-12-05).
var leadBcrypt = newLeadBcryptGate(4, 2*time.Second)

// matches reports whether codeword matches hash, or ErrLeadBusy.
func (g *leadBcryptGate) matches(hash, codeword string) (bool, error) {
	timer := time.NewTimer(g.wait)
	defer timer.Stop()
	select {
	case g.slots <- struct{}{}:
	case <-timer.C:
		return false, ErrLeadBusy
	}
	defer func() { <-g.slots }()
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(codeword)) == nil, nil
}

// hash makes a codeword's hash inside the gate, or answers ErrLeadBusy.
func (g *leadBcryptGate) hash(codeword string) (string, error) {
	timer := time.NewTimer(g.wait)
	defer timer.Stop()
	select {
	case g.slots <- struct{}{}:
	case <-timer.C:
		return "", ErrLeadBusy
	}
	defer func() { <-g.slots }()
	hash, err := bcrypt.GenerateFromPassword([]byte(codeword), bcrypt.DefaultCost)
	return string(hash), err
}

// leadDummyHash is compared for an unknown email, so both answers take one bcrypt.
var leadDummyHash = sync.OnceValue(func() string {
	hash, err := bcrypt.GenerateFromPassword([]byte("tractstack-unknown-lead"), bcrypt.DefaultCost)
	if err != nil {
		return ""
	}
	return string(hash)
})
