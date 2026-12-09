package services

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// useLeadBcryptGate swaps the process-wide gate for the test.
func useLeadBcryptGate(t *testing.T, gate *leadBcryptGate) {
	t.Helper()
	previous := leadBcrypt
	leadBcrypt = gate
	t.Cleanup(func() { leadBcrypt = previous })
}

// The gate lets 4 checks run at once (2 s wait); a fifth waits for the wait and is
// refused, and runs once a slot frees.
func TestLeadBcryptSemaphore(t *testing.T) {
	if cap(leadBcrypt.slots) != 4 || leadBcrypt.wait != 2*time.Second {
		t.Fatalf("gate = %d slots, %v wait; want 4, 2s", cap(leadBcrypt.slots), leadBcrypt.wait)
	}
	gate := newLeadBcryptGate(4, 150*time.Millisecond)
	for range 4 {
		gate.slots <- struct{}{} // four checks in progress
	}
	start := time.Now()
	if _, err := gate.matches(leadDummyHash(), "x"); !errors.Is(err, ErrLeadBusy) {
		t.Fatalf("fifth check: err = %v, want ErrLeadBusy", err)
	}
	if waited := time.Since(start); waited < 150*time.Millisecond {
		t.Errorf("refused after %v, before the wait", waited)
	}

	go func() {
		time.Sleep(50 * time.Millisecond)
		<-gate.slots // one check ends
	}()
	if ok, err := gate.matches(leadDummyHash(), "tractstack-unknown-lead"); err != nil || !ok {
		t.Errorf("check after a slot freed = %v, %v", ok, err)
	}
}

// An unknown email runs one bcrypt through the gate, like a wrong codeword, and both
// answer ErrInvalidLeadCredentials.
func TestLeadSignInUnknownEmailRunsBcrypt(t *testing.T) {
	site := setupLeadTest(t)
	site.createLead(t, "ada@example.com", "secret-codeword")

	full := newLeadBcryptGate(1, 50*time.Millisecond)
	full.slots <- struct{}{}
	useLeadBcryptGate(t, full)
	if _, err := site.sessions.ValidateLeadCredentials("nobody@example.com", "x", site.tenantCtx); !errors.Is(err, ErrLeadBusy) {
		t.Fatalf("unknown email with the gate full: err = %v, want ErrLeadBusy (no bcrypt was attempted)", err)
	}

	useLeadBcryptGate(t, newLeadBcryptGate(1, time.Second))
	start := time.Now()
	if _, err := site.sessions.ValidateLeadCredentials("nobody@example.com", "x", site.tenantCtx); !errors.Is(err, ErrInvalidLeadCredentials) {
		t.Fatalf("unknown email: err = %v, want ErrInvalidLeadCredentials", err)
	}
	unknown := time.Since(start)
	start = time.Now()
	if _, err := site.sessions.ValidateLeadCredentials("ada@example.com", "wrong", site.tenantCtx); !errors.Is(err, ErrInvalidLeadCredentials) {
		t.Fatalf("wrong codeword: err = %v, want ErrInvalidLeadCredentials", err)
	}
	wrong := time.Since(start)
	if unknown < wrong/3 {
		t.Errorf("unknown email took %v, wrong codeword %v: the unknown email skipped bcrypt", unknown, wrong)
	}
	if lead, err := site.sessions.ValidateLeadCredentials("ada@example.com", "secret-codeword", site.tenantCtx); err != nil || lead == nil {
		t.Errorf("right codeword: %v, %v", lead, err)
	}
}

// resetTokenFrom pulls the raw token out of a queued reset email's link.
func resetTokenFrom(t *testing.T, link string) string {
	t.Helper()
	u, err := url.Parse(link)
	if err != nil || u.Path != "/storykeep/profile" {
		t.Fatalf("reset link %q: want <site>/storykeep/profile?reset=…", link)
	}
	raw := u.Query().Get("reset")
	if raw == "" {
		t.Fatalf("reset link %q has no token", link)
	}
	return raw
}

func (s *leadTestSite) requestReset(t *testing.T, email string) string {
	t.Helper()
	s.auth.RequestCodewordReset(email, s.tenantCtx, true)
	queued := s.outbox.unseen(t)
	if len(queued) != 1 || queued[0].TemplateName != "lead-codeword-reset" || len(queued[0].To) != 1 || queued[0].To[0] != email {
		t.Fatalf("queued = %+v, want one lead-codeword-reset to %s", queued, email)
	}
	if queued[0].Data["ExpiresMinutes"] != float64(60) || queued[0].Data["FirstName"] != "Ada" {
		t.Errorf("reset data = %v", queued[0].Data)
	}
	s.outbox.seen[queued[0].ID] = true
	link, _ := queued[0].Data["ResetURL"].(string)
	return resetTokenFrom(t, link)
}

// Forgot for a known email queues one reset email and stores only the token's hash; the
// reset sets the new codeword, after which the old one fails.
func TestCodewordResetFlow(t *testing.T) {
	site := setupLeadTest(t)
	site.createLead(t, "ada@example.com", "old-codeword")
	raw := site.requestReset(t, "ada@example.com")

	var stored string
	if err := site.tenantCtx.Database.Conn.QueryRow(`SELECT token_hash FROM lead_tokens`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(raw))
	if stored != hex.EncodeToString(sum[:]) || strings.Contains(stored, raw) {
		t.Fatalf("stored %q: want only the SHA-256 of the token", stored)
	}
	if !site.auth.CodewordTokenStatus(raw, site.tenantCtx) {
		t.Fatal("fresh token reported invalid")
	}

	lead, err := site.auth.ConsumeCodewordReset(raw, "new-codeword", site.tenantCtx)
	if err != nil || lead == nil || lead.Email != "ada@example.com" {
		t.Fatalf("reset = %+v, %v", lead, err)
	}
	if _, err := site.sessions.ValidateLeadCredentials("ada@example.com", "new-codeword", site.tenantCtx); err != nil {
		t.Errorf("new codeword refused: %v", err)
	}
	if _, err := site.sessions.ValidateLeadCredentials("ada@example.com", "old-codeword", site.tenantCtx); !errors.Is(err, ErrInvalidLeadCredentials) {
		t.Errorf("old codeword: err = %v, want ErrInvalidLeadCredentials", err)
	}
	if _, err := site.auth.ConsumeCodewordReset("", "", site.tenantCtx); !errors.Is(err, ErrCodewordRequired) {
		t.Errorf("empty codeword: err = %v, want ErrCodewordRequired", err)
	}
}

// A token works once, even under concurrent use; a newer request cancels the older
// token; an expired token is refused.
func TestCodewordResetTokenSingleUseAndExpiry(t *testing.T) {
	site := setupLeadTest(t)
	site.createLead(t, "ada@example.com", "old-codeword")

	first := site.requestReset(t, "ada@example.com")
	second := site.requestReset(t, "ada@example.com")
	if site.auth.CodewordTokenStatus(first, site.tenantCtx) {
		t.Error("an older token still valid after a newer request")
	}
	if _, err := site.auth.ConsumeCodewordReset(first, "x", site.tenantCtx); !errors.Is(err, ErrCodewordResetInvalid) {
		t.Errorf("older token: err = %v", err)
	}

	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := site.auth.ConsumeCodewordReset(second, "new-codeword", site.tenantCtx); err == nil {
				wins.Add(1)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("token consumed %d times, want 1", wins.Load())
	}
	if site.auth.CodewordTokenStatus(second, site.tenantCtx) {
		t.Error("a used token still reported valid")
	}

	expiring := site.requestReset(t, "ada@example.com")
	if _, err := site.tenantCtx.Database.Conn.Exec(`UPDATE lead_tokens SET expires_at = ? WHERE used_at IS NULL`,
		time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if site.auth.CodewordTokenStatus(expiring, site.tenantCtx) {
		t.Error("an expired token reported valid")
	}
	if _, err := site.auth.ConsumeCodewordReset(expiring, "later", site.tenantCtx); !errors.Is(err, ErrCodewordResetInvalid) {
		t.Errorf("expired token: err = %v", err)
	}
}

// An unknown email, or a site without Resend, queues nothing and stores no token.
func TestCodewordForgotUnknownEmailSendsNothing(t *testing.T) {
	site := setupLeadTest(t)
	site.createLead(t, "ada@example.com", "old-codeword")
	site.auth.RequestCodewordReset("nobody@example.com", site.tenantCtx, true)
	site.auth.RequestCodewordReset("ada@example.com", site.tenantCtx, false)
	if queued := site.outbox.unseen(t); len(queued) != 0 {
		t.Fatalf("queued %+v", queued)
	}
	var tokens int
	if err := site.tenantCtx.Database.Conn.QueryRow(`SELECT COUNT(*) FROM lead_tokens`).Scan(&tokens); err != nil {
		t.Fatal(err)
	}
	if tokens != 0 {
		t.Errorf("%d tokens stored", tokens)
	}
}
