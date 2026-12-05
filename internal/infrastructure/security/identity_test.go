package security

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/oklog/ulid/v2"
)

// 100 000 ids from 16 goroutines: no duplicate, and every one a strict ULID.
func TestGenerateULIDUniqueConcurrent(t *testing.T) {
	const workers, perWorker = 16, 6250
	ids := make(chan string, workers*perWorker)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for range perWorker {
				ids <- GenerateULID()
			}
		})
	}
	wg.Wait()
	close(ids)

	seen := make(map[string]bool, workers*perWorker)
	for id := range ids {
		if seen[id] {
			t.Fatalf("duplicate id %s", id)
		}
		seen[id] = true
		if _, err := ulid.ParseStrict(id); err != nil {
			t.Fatalf("id %q is not a ULID: %v", id, err)
		}
	}
	if len(seen) != workers*perWorker {
		t.Fatalf("got %d ids, want %d", len(seen), workers*perWorker)
	}
}

// Ids made in the same millisecond are independent: ulid.Make's Monotonic reader would
// make each one a small step (under 2^32) above the one before, so the next id is
// guessable from a known one.
func TestGenerateULIDNotMonotonic(t *testing.T) {
	samePair, smallSteps := 0, 0
	prev := ulid.MustParseStrict(GenerateULID())
	for range 20000 {
		next := ulid.MustParseStrict(GenerateULID())
		if next.Time() == prev.Time() {
			samePair++
			a, b := prev.Entropy(), next.Entropy()
			if bytes.Compare(b, a) > 0 && bytes.Equal(a[:5], b[:5]) {
				smallSteps++
			}
		}
		prev = next
	}
	if samePair < 100 {
		t.Fatalf("only %d id pairs shared a millisecond; the check needs more", samePair)
	}
	if smallSteps > samePair/100 {
		t.Fatalf("%d of %d same-millisecond pairs were small upward steps", smallSteps, samePair)
	}
}

// Every id comes through GenerateULID: no other non-test file calls ulid.Make, whose
// entropy is math/rand seeded from the clock.
func TestNoDirectULIDMake(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("module root not found from the security package: %v", err)
	}
	self := filepath.Join(root, "internal", "infrastructure", "security", "generators.go")
	checked := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); name == ".git" || name == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || path == self {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		checked++
		if strings.Contains(string(body), "ulid.Make(") {
			t.Errorf("%s calls ulid.Make(); use security.GenerateULID()", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 100 {
		t.Fatalf("only %d Go files checked; the walk did not cover the module", checked)
	}
}

const (
	testFingerprintSecret = "tenant-jwt-secret"
	testFingerprintTenant = "default"
)

func TestFingerprintTokenRoundTrip(t *testing.T) {
	id := GenerateULID()
	token := SignFingerprint(testFingerprintTenant, id, testFingerprintSecret)
	prefix := id + "."
	if !strings.HasPrefix(token, prefix) || len(token) != len(prefix)+22 {
		t.Fatalf("token %q: want %q followed by 22 characters", token, prefix)
	}
	got, ok := VerifyFingerprintToken(testFingerprintTenant, token, testFingerprintSecret)
	if !ok || got != id {
		t.Fatalf("verify = %q, %v; want %q, true", got, ok, id)
	}
}

func TestFingerprintTokenRejectsUnsignedTamperedAndOtherTenant(t *testing.T) {
	id := GenerateULID()
	token := SignFingerprint(testFingerprintTenant, id, testFingerprintSecret)
	last := token[len(token)-1]
	flipped := byte('A')
	if last == 'A' {
		flipped = 'B'
	}
	notULID := "not-a-ulid-at-all"
	notULIDToken := notULID + "." + fingerprintMAC(testFingerprintTenant, notULID, testFingerprintSecret)

	cases := []struct {
		name, tenant, token, secret string
	}{
		{"raw id", testFingerprintTenant, id, testFingerprintSecret},
		{"flipped MAC character", testFingerprintTenant, token[:len(token)-1] + string(flipped), testFingerprintSecret},
		{"MAC cut short", testFingerprintTenant, token[:len(token)-1], testFingerprintSecret},
		{"other tenant", "other", token, testFingerprintSecret},
		{"other secret", testFingerprintTenant, token, "another-secret"},
		{"empty secret", testFingerprintTenant, token, ""},
		{"non-ULID id with a valid MAC", testFingerprintTenant, notULIDToken, testFingerprintSecret},
		{"empty", testFingerprintTenant, "", testFingerprintSecret},
	}
	for _, tc := range cases {
		if got, ok := VerifyFingerprintToken(tc.tenant, tc.token, tc.secret); ok || got != "" {
			t.Errorf("%s: verify = %q, %v; want refused", tc.name, got, ok)
		}
	}

	if got := SignFingerprint(testFingerprintTenant, id, ""); got != "" {
		t.Errorf("empty secret signed %q", got)
	}
	if got := SignFingerprint(testFingerprintTenant, notULID, testFingerprintSecret); got != "" {
		t.Errorf("non-ULID id signed %q", got)
	}
}

func TestValidSessionID(t *testing.T) {
	valid := []string{
		GenerateULID(),
		"client-1733400000000-k3j9x2m1q",
		"a",
		"A_b-9",
		strings.Repeat("x", 64),
	}
	for _, s := range valid {
		if !ValidSessionID(s) {
			t.Errorf("ValidSessionID(%q) = false, want true", s)
		}
	}
	invalid := []string{
		"",
		strings.Repeat("x", 65),
		`abc"def`,
		"abc\ndef",
		"abc/def",
		"abc def",
		"abc.def",
		"é",
	}
	for _, s := range invalid {
		if ValidSessionID(s) {
			t.Errorf("ValidSessionID(%q) = true, want false", s)
		}
	}
}
