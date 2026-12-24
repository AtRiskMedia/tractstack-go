package tenant

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry/tursotest"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
)

// allowLocalTursoURL lets a test open tursotest's http://127.0.0.1 stand-in as a Turso
// database.
func allowLocalTursoURL(t *testing.T) {
	t.Helper()
	previous := validateTursoURL
	validateTursoURL = func(string) error { return nil }
	t.Cleanup(func() { validateTursoURL = previous })
}

func assertNoFile(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s exists (or cannot be checked: %v)", path, err)
	}
}

func TestValidateTursoURL(t *testing.T) {
	for _, ok := range []string{
		"libsql://db-org.turso.io",
		"https://db-org.aws-us-east-1.turso.io",
		"libsql://db-org.turso.io/",
		"LIBSQL://DB-ORG.TURSO.IO",
	} {
		if err := ValidateTursoURL(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"",
		"file:",
		"file:/x.db",
		"file:local.db",
		"file:///home/t8k/db/other/tractstack.db",
		"http://127.0.0.1",
		"http://db.turso.io",
		"ws://db.turso.io",
		"wss://db.turso.io",
		"libsql://evil.example",
		"libsql://db.turso.io.evil.example",
		"libsql://turso.io",
		"libsql://.turso.io",
		"libsql://u@db.turso.io",
		"libsql://u:p@db.turso.io",
		"libsql://db.turso.io:8080",
		"libsql://db.turso.io:",
		"libsql://db.turso.io?tls=0",
		"libsql://db.turso.io?",
		"libsql://db.turso.io#x",
		"libsql://db.turso.io#",
		"libsql://db.turso.io/x",
		"libsql:db.turso.io",
		" libsql://db.turso.io",
		"libsql://db.turso.io\x7f",
		"libsql://db%2eturso.io",
		"libsql://[::1]",
	} {
		err := ValidateTursoURL(bad)
		if !errors.Is(err, ErrTursoURL) {
			t.Errorf("%q: got %v, want ErrTursoURL", bad, err)
			continue
		}
		if bad != "" && strings.Contains(err.Error(), bad) {
			t.Errorf("%q: the error carries the input", bad)
		}
	}
}

func TestValidateProvisionDatabase(t *testing.T) {
	cases := []struct {
		name, url, token string
		want             error
	}{
		{"sandbox: file URL, no token", "file:local.db", "", nil},
		{"plain SQLite: nothing", "", "", nil},
		{"file URL with a token", "file:local.db", "token", ErrTursoURL},
		{"another tenant's file with a token", "file:/srv/db/other/tractstack.db", "token", ErrTursoURL},
		{"internal host with a token", "http://10.0.0.5", "token", ErrTursoURL},
		{"Turso URL with a token", "libsql://db-org.turso.io", "token", nil},
		{"token without a URL", "", "token", ErrTursoURLMissing},
	}
	for _, c := range cases {
		if err := ValidateProvisionDatabase(c.url, c.token); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
}

// Errors from opening and querying never carry the token: it is passed as an option,
// not in the URL.
func TestOpenTursoErrorOmitsToken(t *testing.T) {
	const secret = "SECRET-TOKEN"

	if _, err := openTurso("libsql://x.turso.io\x7f", secret); err == nil {
		t.Fatal("an unparseable URL was opened")
	} else if strings.Contains(err.Error(), secret) {
		t.Fatalf("the open error carries the token: %v", err)
	}

	srv := tursotest.New(t)
	db, err := openTurso(srv.URL, secret)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	srv.Fail(500)
	var n int
	err = db.QueryRowContext(context.Background(), "SELECT 1").Scan(&n)
	if err == nil {
		t.Fatal("the query succeeded against a failing server")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("the query error carries the token: %v", err)
	}
}

// A sandbox tenant (a stored URL, Turso off) runs on SQLite; reusing its pool must not
// report it as Turso.
func TestReusedSQLiteHandleNotReportedAsTurso(t *testing.T) {
	cfg := &Config{TenantID: "sandbox-label", TursoDatabase: "file:local.db", SQLitePath: filepath.Join(t.TempDir(), "db", "tractstack.db")}
	t.Cleanup(func() { dropFromPool(t, cfg) })

	for i := range 2 {
		db, err := NewDatabase(cfg, testsupport.QuietLogger(t))
		if err != nil {
			t.Fatal(err)
		}
		if db.UseTurso {
			t.Fatalf("call %d reports Turso for a SQLite handle", i+1)
		}
		if db.GetConnectionInfo() != "SQLite (tenant: sandbox-label) (pooled)" {
			t.Fatalf("call %d: connection info %q", i+1, db.GetConnectionInfo())
		}
	}
	if key := getPoolKey(cfg); !strings.HasPrefix(key, "sqlite:") {
		t.Fatalf("pool key %q, want the SQLite file's", key)
	}
}

func TestPoolKeyChangesWithCredentials(t *testing.T) {
	base := Config{TenantID: "t1", TursoEnabled: true, TursoDatabase: "libsql://a.turso.io", TursoToken: "one", SQLitePath: "/x/tractstack.db"}
	otherURL, otherToken := base, base
	otherURL.TursoDatabase = "libsql://b.turso.io"
	otherToken.TursoToken = "two"

	key := getPoolKey(&base)
	if !strings.HasPrefix(key, "turso:t1:") {
		t.Fatalf("key %q, want turso:t1:<hash>", key)
	}
	if strings.Contains(key, "one") || strings.Contains(key, "a.turso.io") {
		t.Fatalf("key %q carries the URL or token", key)
	}
	if getPoolKey(&otherURL) == key || getPoolKey(&otherToken) == key {
		t.Fatal("another URL or token maps to the same pool")
	}
	again := base
	if getPoolKey(&again) != key {
		t.Fatal("the same credentials map to another pool")
	}
	off := base
	off.TursoEnabled = false
	if getPoolKey(&off) != "sqlite:/x/tractstack.db" {
		t.Fatalf("Turso off: key %q, want the SQLite file's", getPoolKey(&off))
	}
}

// Decision 4: a tenant marked as Turso without its URL or token fails instead of
// starting on an empty local file.
func TestNewDatabaseRefusesTursoWithoutCredentials(t *testing.T) {
	dir := t.TempDir()
	for name, cfg := range map[string]*Config{
		"no token": {TenantID: "no-token", TursoEnabled: true, TursoDatabase: "libsql://db.turso.io", SQLitePath: filepath.Join(dir, "a", "tractstack.db")},
		"no URL":   {TenantID: "no-url", TursoEnabled: true, TursoToken: "token", SQLitePath: filepath.Join(dir, "b", "tractstack.db")},
	} {
		t.Cleanup(func() { dropFromPool(t, cfg) })
		_, err := NewDatabase(cfg, testsupport.QuietLogger(t))
		if err == nil || !strings.Contains(err.Error(), "marked as Turso but its database URL or token is missing") {
			t.Fatalf("%s: got %v, want the missing-credentials error", name, err)
		}
		assertNoFile(t, cfg.SQLitePath)
		assertNoFile(t, filepath.Dir(cfg.SQLitePath))
	}
}

// A hand-made env.json pointing Turso at a file is refused before it is opened.
func TestNewDatabaseRefusesFileURLWhenTursoEnabled(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "other", "tractstack.db")
	cfg := &Config{TenantID: "file-url", TursoEnabled: true, TursoDatabase: "file:" + target, TursoToken: "token", SQLitePath: filepath.Join(dir, "own", "tractstack.db")}
	t.Cleanup(func() { dropFromPool(t, cfg) })

	_, err := NewDatabase(cfg, testsupport.QuietLogger(t))
	if !errors.Is(err, ErrTursoURL) {
		t.Fatalf("got %v, want the URL refusal", err)
	}
	if strings.Contains(err.Error(), target) {
		t.Fatalf("the refusal carries the URL: %v", err)
	}
	assertNoFile(t, target)
	assertNoFile(t, cfg.SQLitePath)
}
