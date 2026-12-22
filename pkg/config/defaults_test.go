package config

import (
	"bytes"
	"log"
	"os"
	"strings"
	"testing"
	"time"
)

// reloadAfter restores the package settings when the test ends. It must be called
// before any t.Setenv, so the environment is restored first and load() then reads it.
// Tests in this package must not run in parallel.
func reloadAfter(t *testing.T) {
	t.Helper()
	t.Cleanup(load)
}

func parseEnvString(t *testing.T, content string) map[string]string {
	t.Helper()
	pairs, _, err := parseEnv(strings.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	values := make(map[string]string)
	for _, pair := range pairs {
		values[pair.Key] = pair.Value
	}
	return values
}

func expectValue(t *testing.T, values map[string]string, key, want string) {
	t.Helper()
	got, ok := values[key]
	if !ok {
		t.Fatalf("%s: missing", key)
	}
	if got != want {
		t.Fatalf("%s: got %q, want %q", key, got, want)
	}
}

func TestParseEnvStripsInlineComment(t *testing.T) {
	values := parseEnvString(t, "PORT=8080   # Server port\n"+
		"GO_BACKEND_PATH=    # Path to backend data directory (auto-detected if empty)\n"+
		"TABBED=on\t# tab before the hash\n"+
		"# FULL=line comment\n")
	expectValue(t, values, "PORT", "8080")
	expectValue(t, values, "GO_BACKEND_PATH", "")
	expectValue(t, values, "TABBED", "on")
	if _, ok := values["FULL"]; ok {
		t.Fatal("a commented-out line must be skipped")
	}
}

func TestParseEnvKeepsHashInQuotedValue(t *testing.T) {
	values := parseEnvString(t, `DOUBLE="a # b"   # comment after the quote
SINGLE='a # b'trailing
EMPTY=""
UNCLOSED="abc # comment
UNCLOSED_SINGLE='8080
`)
	expectValue(t, values, "DOUBLE", "a # b")
	expectValue(t, values, "SINGLE", "a # b")
	expectValue(t, values, "EMPTY", "")
	expectValue(t, values, "UNCLOSED", `"abc`)
	expectValue(t, values, "UNCLOSED_SINGLE", `'8080`)
}

func TestParseEnvKeepsHashWithoutLeadingSpace(t *testing.T) {
	values := parseEnvString(t, "SANDBOX_SECRET=abc#123\nURL=https://example.com/#top\n")
	expectValue(t, values, "SANDBOX_SECRET", "abc#123")
	expectValue(t, values, "URL", "https://example.com/#top")
}

func TestParseEnvWarnsOnLineWithoutEquals(t *testing.T) {
	_, warnings, err := parseEnv(strings.NewReader("A=1\nsecret-looking-text\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "line 2") {
		t.Fatalf("got warnings %q, want one naming line 2", warnings)
	}
	if strings.Contains(warnings[0], "secret-looking-text") {
		t.Fatal("a warning must not contain the line's content")
	}
}

func TestParseEnvRealEnvWins(t *testing.T) {
	t.Setenv("T8K_TEST_REAL", "from-environment")
	t.Setenv("T8K_TEST_EMPTY", "")
	t.Setenv("T8K_TEST_DUP", "")
	pairs, _, err := parseEnv(strings.NewReader("T8K_TEST_REAL=from-file\nT8K_TEST_EMPTY=filled\nT8K_TEST_DUP=first\nT8K_TEST_DUP=second\n"))
	if err != nil {
		t.Fatal(err)
	}
	applyEnv(pairs)
	if got := os.Getenv("T8K_TEST_REAL"); got != "from-environment" {
		t.Fatalf("real environment overwritten: got %q", got)
	}
	if got := os.Getenv("T8K_TEST_EMPTY"); got != "filled" {
		t.Fatalf("an empty environment value is filled from .env as before: got %q", got)
	}
	if got := os.Getenv("T8K_TEST_DUP"); got != "first" {
		t.Fatalf("the first copy of a duplicated key is kept: got %q", got)
	}
}

func expectErrNames(t *testing.T, key string) {
	t.Helper()
	err := Err()
	if err == nil {
		t.Fatalf("Err() is nil; want an error naming %s", key)
	}
	if !strings.Contains(err.Error(), key) {
		t.Fatalf("Err() = %q; want it to name %s", err, key)
	}
}

func TestLoadBadIntReturnsError(t *testing.T) {
	reloadAfter(t)
	t.Setenv("PORT", "8080")
	t.Setenv("HTML_CHUNK_TTL_HOURS", "2 # comment kept by an old parser")
	load()
	expectErrNames(t, "HTML_CHUNK_TTL_HOURS")
	if HTMLChunkTTL != time.Hour {
		t.Fatalf("a bad value keeps the default: got %s", HTMLChunkTTL)
	}
}

func TestLoadBadBoolReturnsError(t *testing.T) {
	reloadAfter(t)
	t.Setenv("ENABLE_MULTI_TENANT", "yes")
	t.Setenv("EXPOSE_ANALYTICS", "true")
	load()
	expectErrNames(t, "ENABLE_MULTI_TENANT")
	if strings.Contains(Err().Error(), "EXPOSE_ANALYTICS") || !ExposeAnalytics {
		t.Fatal("EXPOSE_ANALYTICS=true must parse and open the analytics routes")
	}
}

func TestLoadBadDurationReturnsError(t *testing.T) {
	reloadAfter(t)
	t.Setenv("SLOW_QUERY_THRESHOLD", "500")
	load()
	expectErrNames(t, "SLOW_QUERY_THRESHOLD")
}

func TestLoadNonPositiveIntervalReturnsError(t *testing.T) {
	cases := map[string]string{
		"REPOSITORY_CLEANUP_INTERVAL":     "0",
		"VIDEO_PIPELINE_TICK":             "0s",
		"YOUTUBE_BROADCAST_POLL_INTERVAL": "0s",
		"SSE_HEARTBEAT_INTERVAL_SECONDS":  "-5",
		"SSE_CONNECTION_TIMEOUT_MINUTES":  "0",
	}
	for key, value := range cases {
		t.Run(key, func(t *testing.T) {
			reloadAfter(t)
			t.Setenv(key, value)
			load()
			expectErrNames(t, key)
		})
	}
	t.Run("ShopifyZeroStaysValid", func(t *testing.T) {
		reloadAfter(t)
		t.Setenv("SHOPIFY_RECONCILE_INTERVAL_HOURS", "0")
		load()
		if err := Err(); err != nil {
			t.Fatalf("SHOPIFY_RECONCILE_INTERVAL_HOURS=0 must stay valid: %v", err)
		}
	})
}

func TestRepositoryCleanupVerboseNotInverted(t *testing.T) {
	for value, want := range map[string]bool{"": false, "true": true, "false": false} {
		t.Run("value="+value, func(t *testing.T) {
			reloadAfter(t)
			t.Setenv("REPOSITORY_CLEANUP_VERBOSE", value)
			load()
			if RepositoryCleanupVerbose != want {
				t.Fatalf("REPOSITORY_CLEANUP_VERBOSE=%q gives %t, want %t", value, RepositoryCleanupVerbose, want)
			}
		})
	}
}

func TestSecretValuesNotLogged(t *testing.T) {
	reloadAfter(t)
	var buffer bytes.Buffer
	previousWriter, previousFlags := log.Writer(), log.Flags()
	log.SetOutput(&buffer)
	t.Cleanup(func() {
		log.SetOutput(previousWriter)
		log.SetFlags(previousFlags)
	})

	const sandbox, badToken, badKey = "sandbox-s3cret", "token-v4lue", "key-v4lue"
	t.Setenv("SANDBOX_SECRET", sandbox)
	t.Setenv("T8K_TEST_API_TOKEN", badToken)
	t.Setenv("T8K_TEST_KEY_TTL", badKey)
	load()
	// No setting the code reads is both secret-named and typed, so the masking of a
	// bad value is checked through the helpers with secret-named test keys.
	getEnvInt("T8K_TEST_API_TOKEN", 1)
	getEnvDuration("T8K_TEST_KEY_TTL", time.Second)

	if !strings.Contains(buffer.String(), "Config override: SANDBOX_SECRET is set") {
		t.Fatalf("the override line must name the key; log was %q", buffer.String())
	}
	expectErrNames(t, "T8K_TEST_API_TOKEN")
	expectErrNames(t, "T8K_TEST_KEY_TTL")
	for _, value := range []string{sandbox, badToken, badKey} {
		if strings.Contains(buffer.String(), value) {
			t.Fatalf("log contains the secret value %q", value)
		}
		if strings.Contains(Err().Error(), value) {
			t.Fatalf("Err() contains the secret value %q", value)
		}
	}
}

func TestEnvExampleMatchesCode(t *testing.T) {
	// Documented as commented-out examples, because an empty value would mean nothing
	// useful: the default path and no certificate.
	commentedOut := map[string]bool{"GO_BACKEND_PATH": true, "SSL_CERT_PATH": true, "SSL_KEY_PATH": true}

	content, err := os.ReadFile("../../env.example")
	if err != nil {
		t.Fatal(err)
	}
	pairs, warnings, err := parseEnv(bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) > 0 {
		t.Fatalf("env.example has lines without '=': %v", warnings)
	}

	reloadAfter(t)
	listed := make(map[string]bool)
	for _, pair := range pairs {
		if listed[pair.Key] {
			t.Errorf("env.example lists %s twice", pair.Key)
		}
		listed[pair.Key] = true
		t.Setenv(pair.Key, pair.Value)
	}
	load()
	if err := Err(); err != nil {
		t.Fatalf("env.example values do not parse: %v", err)
	}
	for key := range listed {
		if _, ok := knownKeys[key]; !ok {
			t.Errorf("env.example lists %s, which the code does not read", key)
		}
	}
	for key := range knownKeys {
		if listed[key] {
			continue
		}
		if commentedOut[key] && strings.Contains(string(content), "\n# "+key+"=") {
			continue
		}
		t.Errorf("the code reads %s, which env.example does not list", key)
	}
}

// MAX_SESSIONS_PER_TENANT, the per-tenant SSE cap: 1000 when unset, the .env value
// when set.
func TestMaxSessionsPerTenantDefault(t *testing.T) {
	reloadAfter(t)
	t.Setenv("MAX_SESSIONS_PER_TENANT", "")
	load()
	if MaxSessionsPerTenant != 1000 {
		t.Errorf("unset: %d, want 1000", MaxSessionsPerTenant)
	}
	t.Setenv("MAX_SESSIONS_PER_TENANT", "7")
	load()
	if MaxSessionsPerTenant != 7 {
		t.Errorf("MAX_SESSIONS_PER_TENANT=7: %d", MaxSessionsPerTenant)
	}
}

// With the pool keys unset a tenant's pool is finite: 40 open, 10 idle.
func TestDBPoolDefaults(t *testing.T) {
	reloadAfter(t)
	t.Setenv("DB_MAX_OPEN_CONNS", "")
	t.Setenv("DB_MAX_IDLE_CONNS", "")
	load()
	if DBMaxOpenConns != 40 || DBMaxIdleConns != 10 {
		t.Fatalf("pool defaults = %d open, %d idle; want 40 and 10", DBMaxOpenConns, DBMaxIdleConns)
	}
}

// A value that lets someone in is never written to the log. SETUP_CODE makes the first
// person who presents it the site's admin.
func TestSecretKeysAreNotLogged(t *testing.T) {
	for _, key := range []string{"SETUP_CODE", "PROVISIONING_SECRET", "JWT_SECRET", "TURSO_AUTH_TOKEN", "AES_KEY", "ADMIN_PASSWORD"} {
		if !isSecretKey(key) {
			t.Errorf("%s is logged with its value", key)
		}
	}
	for _, key := range []string{"PORT", "BIND_ADDRESS", "SSL_CERT_PATH"} {
		if isSecretKey(key) {
			t.Errorf("%s is treated as a secret", key)
		}
	}
}
