package config

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// parseInstallerArgs runs the installer's argument parser alone.
func parseInstallerArgs(t *testing.T, args ...string) (string, int) {
	t.Helper()
	script := `set -euo pipefail
RED='' GREEN='' BLUE='' YELLOW='' WHITE='' RESET=''
INSTALL_TYPE="" DOMAIN="" NON_INTERACTIVE=false SITE_ID="" CHALLENGE_ALIAS="" STANDBY=false INCLUDE_EXAMPLES=false
` + installerFunctions(t, "valid_dedicated_site_id", "parse_cli_args", "show_usage") +
		installerAssignment(t, "SITE_ID_RULE") + `
parse_cli_args "$@"
echo "PARSED type=$INSTALL_TYPE domain=$DOMAIN site=$SITE_ID challenge=$CHALLENGE_ALIAS standby=$STANDBY examples=$INCLUDE_EXAMPLES"
`
	return runBashScript(t, t.TempDir(), "args.sh", script, nil, args...)
}

// The parser cases of the audit's fixture 01-args-check.sh.txt, and the forms added
// with them.
func TestInstallerArguments(t *testing.T) {
	cases := []struct {
		args string
		code int
		want string
	}{
		{"--prod --domain=tractstack.com", 0, "PARSED type=prod domain=tractstack.com site= challenge= standby=false"},
		{"--prod --domain tractstack.com", 0, "PARSED type=prod domain=tractstack.com site= challenge= standby=false"},
		{"--prod --domain tractstack.com --challenge", 1, "--challenge requires a domain name"},
		{"--prod --domain tractstack.com --challenge --non-interactive", 1, "--challenge requires a domain name"},
		{"--prod --domain tractstack.com --challenge=", 1, "--challenge requires a domain name"},
		{"--dedicated -ab --domain x.com", 1, "Invalid site ID '-ab'"},
		{"--multi --domain", 1, "--domain requires a domain name"},
		{"--multi --domain=", 1, "--domain requires a domain name"},
		{"--multi --domain=x.com", 0, "PARSED type=multi domain=x.com site= challenge= standby=false"},
		{"--dedicated=mysite --domain=x.com --challenge=alias.example.net", 0, "PARSED type=dedicated domain=x.com site=mysite challenge=alias.example.net standby=false"},
		{"--dedicated mysite --domain x.com --challenge alias.example.net", 0, "PARSED type=dedicated domain=x.com site=mysite challenge=alias.example.net standby=false"},
		{"--dedicated= --domain x.com", 1, "--dedicated requires site ID"},
		{"--dedicated --domain x.com", 1, "--dedicated requires site ID"},
		{"--dedicated my-site --domain x.com --standby --non-interactive", 0, "PARSED type=dedicated domain=x.com site=my-site challenge= standby=true"},
		{"--dedicated default --domain x.com", 1, "Invalid site ID 'default'"},
		{"--prod", 1, "Domain is required for production installations"},
		{"--domain x.com", 1, "Please specify installation type"},
		{"--quick", 0, "PARSED type=quick domain= site= challenge= standby=false"},
		{"--prod --domain x.com --frobnicate", 1, "Unknown option: --frobnicate"},
		{"--help", 0, "TractStack Installer"},
		{"--prod --domain x.com", 0, "standby=false examples=false"},
		{"--prod --domain x.com --examples", 0, "standby=false examples=true"},
		{"--quick --examples --non-interactive", 0, "PARSED type=quick domain= site= challenge= standby=false examples=true"},
	}
	for _, c := range cases {
		out, code := parseInstallerArgs(t, strings.Fields(c.args)...)
		if code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("%q: exit %d, want %d with %q; output:\n%s", c.args, code, c.code, c.want, out)
		}
		if strings.Contains(out, "unbound variable") {
			t.Errorf("%q: the parser crashed:\n%s", c.args, out)
		}
		if c.code != 0 && strings.Contains(out, "PARSED") {
			t.Errorf("%q: refused arguments were parsed:\n%s", c.args, out)
		}
	}
}

// The usage text names no version of the product, shows every flag, and its examples
// are arguments the parser accepts.
func TestInstallerUsage(t *testing.T) {
	out, code := parseInstallerArgs(t, "--help")
	if code != 0 {
		t.Fatalf("--help: exit %d\n%s", code, out)
	}
	if strings.Contains(out, "v2") {
		t.Errorf("the usage text still says v2:\n%s", out)
	}
	for _, flag := range []string{"--quick", "--prod", "--multi", "--dedicated", "--domain", "--challenge", "--standby", "--examples", "--non-interactive", "--help"} {
		if !strings.Contains(out, "  "+flag) {
			t.Errorf("the usage text does not list %s", flag)
		}
	}
	examples := 0
	inExamples := false
	for _, l := range strings.Split(out, "\n") {
		if l == "Examples:" {
			inExamples = true
			continue
		}
		if !inExamples || strings.TrimSpace(l) == "" {
			continue
		}
		args := strings.Fields(l)[1:] // the first word is the script's name
		examples++
		if parsed, code := parseInstallerArgs(t, args...); code != 0 || !strings.Contains(parsed, "PARSED") {
			t.Errorf("usage example %q is refused:\n%s", strings.TrimSpace(l), parsed)
		}
	}
	if examples < 4 {
		t.Errorf("found %d usage examples, want at least 4", examples)
	}
}

// siteIDRule is the site id rule as every script and Go file writes it: 3 to 12
// characters, lowercase letters and digits, "-" only between the first and the last.
const siteIDRule = `^[a-z0-9][a-z0-9-]{1,10}[a-z0-9]$`

// siteIDCases are ids with whether the rule accepts them.
var siteIDCases = []struct {
	id string
	ok bool
}{
	{"abc", true}, {"a-c", true}, {"a1b2c3", true}, {"sneaky-psg1", true}, {"123", true},
	{"a--b", true}, {"abcdefghijkl", true}, {"default", true},
	{"-ab", false}, {"ab-", false}, {"-a-", false}, {"---", false}, {"ab", false}, {"a", false},
	{"", false}, {"abcdefghijklm", false}, {"Abc", false}, {"ab_c", false}, {"ab.c", false},
	{"ab c", false}, {"../etc", false},
}

// The installer's own check of a dedicated site id: the rule, and "default" is reserved.
func TestInstallerSiteIDRule(t *testing.T) {
	script := "set -uo pipefail\n" + installerFunctions(t, "valid_dedicated_site_id") + `
for id in "$@"; do
  if valid_dedicated_site_id "$id"; then echo "ok [$id]"; else echo "no [$id]"; fi
done
`
	var ids []string
	for _, c := range siteIDCases {
		ids = append(ids, c.id)
	}
	out, code := runBashScript(t, t.TempDir(), "siteid.sh", script, nil, ids...)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	for _, c := range siteIDCases {
		want := "no"
		if c.ok && c.id != "default" {
			want = "ok"
		}
		if !strings.Contains(out, want+" ["+c.id+"]\n") {
			t.Errorf("valid_dedicated_site_id %q: want %s; output:\n%s", c.id, want, out)
		}
	}
	if !strings.Contains(installerAssignment(t, "SITE_ID_RULE"), "between the first and last") {
		t.Errorf("SITE_ID_RULE does not describe where '-' is allowed")
	}
}

// The uninstaller's check of a site id is the same rule ("default" is a site there).
func TestUninstallerSiteIDRule(t *testing.T) {
	uninstaller, err := filepath.Abs("../scripts/t8k-uninstall.sh")
	if err != nil {
		t.Fatal(err)
	}
	// Sourcing defines the functions; the uninstaller runs main only when executed.
	script := `set -uo pipefail
source "$UNINSTALLER"
shift
for id in "$@"; do
  if valid_site_id "$id"; then echo "ok [$id]"; else echo "no [$id]"; fi
done
`
	args := []string{"--"}
	for _, c := range siteIDCases {
		args = append(args, c.id)
	}
	home := t.TempDir()
	out, code := runBashScript(t, t.TempDir(), "siteid.sh", script, []string{"UNINSTALLER=" + uninstaller, "T8K_HOME=" + home}, args...)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	for _, c := range siteIDCases {
		want := "no"
		if c.ok {
			want = "ok"
		}
		if !strings.Contains(out, want+" ["+c.id+"]\n") {
			t.Errorf("valid_site_id %q: want %s; output:\n%s", c.id, want, out)
		}
	}
}

// Every script writes the site id rule the same way, the number of times it checks a
// site id, and none still holds the rule that let an id start or end with "-".
func TestScriptsShareSiteIDRule(t *testing.T) {
	if !regexp.MustCompile(siteIDRule).MatchString("a-b") {
		t.Fatal("siteIDRule does not compile to the rule")
	}
	for name, want := range map[string]int{
		"t8k-install.sh":   2, // the --dedicated argument, and the certificate hook it writes
		"t8k-uninstall.sh": 1,
		"t8k-upgrade.sh":   1,
		"t8k-concierge.sh": 2,
	} {
		src, err := os.ReadFile(filepath.Join("../scripts", name))
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Count(string(src), "=~ "+siteIDRule+" ]]"); got != want {
			t.Errorf("%s tests the site id rule %d times, want %d", name, got, want)
		}
		if strings.Contains(string(src), `[a-z0-9-]{3,12}`) {
			t.Errorf("%s still holds the old site id rule", name)
		}
	}
}
