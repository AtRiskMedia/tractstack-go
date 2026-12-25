package templates

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

type scopeCase struct {
	Name string `json:"name"`
	CSS  string `json:"css"`
	Want string `json:"want"`
	OK   *bool  `json:"ok"`
}

// The cases are shared with the editor's rewrite (astro-tractstack,
// tests/fixtures/scope_cases.json). The two files are the same file.
func loadScopeCases(t *testing.T) []scopeCase {
	t.Helper()
	raw, err := os.ReadFile("testdata/scope_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []scopeCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	return cases
}

func TestScopeCSSCases(t *testing.T) {
	const token = "1a2b3c4d"
	for _, c := range loadScopeCases(t) {
		want := strings.ReplaceAll(c.Want, "TOKEN", token)
		wantOK := c.OK == nil || *c.OK
		got, ok := ScopeCSS(c.CSS, token)
		if ok != wantOK {
			t.Errorf("%s: ok = %v, want %v", c.Name, ok, wantOK)
		}
		if got != want {
			t.Errorf("%s:\n got  %s\n want %s", c.Name, got, want)
		}
	}
}

// Whatever it is given, the rewrite ends, and quickly: it runs on the visitor's
// render path.
func TestScopeCSSAlwaysEnds(t *testing.T) {
	hard := []string{
		".a { color: red };",
		strings.Repeat("{", 5000),
		strings.Repeat("}", 5000),
		strings.Repeat("@media x {", 200) + ".a{top:0}" + strings.Repeat("}", 200),
		strings.Repeat(".a,", 20000) + ".b{top:0}",
		strings.Repeat(";", 20000),
		"@keyframes",
		"@keyframes {",
		"\\",
		".a{animation:",
		".a{content:'",
		"/*",
		strings.Repeat(".a{top:0}", 20000),
	}
	for _, css := range hard {
		done := make(chan struct{})
		go func() {
			ScopeCSS(css, "1a2b3c4d")
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("the rewrite did not end on %q…", css[:min(len(css), 40)])
		}
	}
}

func TestScopeToken(t *testing.T) {
	for _, id := range []string{"01KWJR57YTPCTDR03HYBB73A5K", "preview-temp", `x" onclick="alert(1)`, "</style>", "a b"} {
		token := ScopeToken(id)
		if !scopePlainToken.MatchString(token) || len(token) != 8 {
			t.Errorf("token for %q is not a plain 8-character name: %q", id, token)
		}
		if token != ScopeToken(id) {
			t.Errorf("token for %q is not stable", id)
		}
	}
	if ScopeToken("") != "" {
		t.Error("no id, no token")
	}
	if ScopeToken("01KWJR57YTPCTDR03HYBB73A5K") == ScopeToken("01KWJT4FR01R68MT1XNNB4BY5C") {
		t.Error("two panes share a token")
	}
}
