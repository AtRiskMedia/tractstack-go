package config

import (
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// installerExternalCommands are the programs the installer expects on the host.
var installerExternalCommands = map[string]bool{
	"apk": true, "awk": true, "bash": true, "cat": true, "cp": true, "chmod": true, "curl": true, "cut": true,
	"dirname": true, "dnf": true, "find": true, "git": true, "go": true, "grep": true, "head": true,
	"id": true, "mkdir": true, "mktemp": true, "node": true, "npx": true, "pacman": true, "pnpm": true,
	"python3": true, "readlink": true, "rm": true, "sed": true, "sleep": true, "sudo": true, "systemctl": true, "tail": true, "tee": true,
	"touch": true, "tr": true, "which": true, "zypper": true,
}

// TestInstallerCallsOnlyDefinedCommands fails when a line of the installer starts with
// a command that is neither one of its own functions, a bash builtin or keyword, nor a
// known host program. Under set -euo pipefail such a call stops the install.
func TestInstallerCallsOnlyDefinedCommands(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	if out, err := exec.Command("bash", "-n", "../scripts/t8k-install.sh").CombinedOutput(); err != nil {
		t.Fatalf("bash -n: %v\n%s", err, out)
	}
	builtins, err := exec.Command("bash", "-c", "compgen -b; compgen -k").Output()
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for _, w := range strings.Fields(string(builtins)) {
		known[w] = true
	}
	for w := range installerExternalCommands {
		known[w] = true
	}
	src, err := os.ReadFile("../scripts/t8k-install.sh")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(src), "\n")
	funcDef := regexp.MustCompile(`^([a-zA-Z_][a-zA-Z0-9_]*)\(\) \{$`)
	for _, l := range lines {
		if m := funcDef.FindStringSubmatch(l); m != nil {
			known[m[1]] = true
		}
	}
	heredoc := regexp.MustCompile(`<<-?\s*['"]?([A-Za-z_]+)['"]?`)
	first := regexp.MustCompile(`^(?:!\s+)?([A-Za-z_][A-Za-z0-9_.-]*)(\s|$)`)
	end := ""
	for i, l := range lines {
		s := strings.TrimSpace(l)
		if end != "" {
			if s == end {
				end = ""
			}
			continue
		}
		if m := heredoc.FindStringSubmatch(s); m != nil {
			end = m[1]
		}
		if s == "" || strings.HasPrefix(s, "#") || funcDef.MatchString(s) {
			continue
		}
		m := first.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		rest := strings.TrimSpace(s[len(m[0]):])
		if strings.HasPrefix(rest, "|") || strings.HasPrefix(rest, ")") || strings.HasPrefix(s, m[1]+"=") {
			continue // case pattern or assignment
		}
		if !known[m[1]] {
			t.Errorf("t8k-install.sh:%d calls undefined command %q", i+1, m[1])
		}
	}
}

// TestInstallerChangesUsersWithSudo fails when the installer changes a system user or
// group without sudo. Production installs run as a regular user with sudo access, so
// such a call stops the install.
func TestInstallerChangesUsersWithSudo(t *testing.T) {
	src, err := os.ReadFile("../scripts/t8k-install.sh")
	if err != nil {
		t.Fatal(err)
	}
	bare := regexp.MustCompile(`^\s*(usermod|useradd|adduser|groupadd|gpasswd|passwd)\s`)
	for i, l := range strings.Split(string(src), "\n") {
		if m := bare.FindStringSubmatch(l); m != nil {
			t.Errorf("t8k-install.sh:%d runs %s without sudo", i+1, m[1])
		}
	}
}

// The Go version the installer asks for is the one go.mod names. A host with an older
// Go passes a stale check and then fails in the build, with the site half set up.
func TestInstallerGoVersionMatchesGoMod(t *testing.T) {
	mod, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^go ([0-9.]+)$`).FindStringSubmatch(string(mod))
	if m == nil {
		t.Fatal("go.mod has no go line")
	}
	want := `REQUIRED_GO_VERSION="` + m[1] + `"`
	if got := installerAssignment(t, "REQUIRED_GO_VERSION"); got != want {
		t.Errorf("t8k-install.sh has %s, go.mod needs %s", got, want)
	}
	// Every Go check goes through the constant: no version is written out beside it.
	src := installerSource(t)
	if n := strings.Count(src, `version_at_least "$full_version" "$REQUIRED_GO_VERSION"`) +
		strings.Count(src, `version_at_least "$version" "$REQUIRED_GO_VERSION"`); n != 2 {
		t.Errorf("%d Go version checks use REQUIRED_GO_VERSION, want 2 (quick and production)", n)
	}
	if regexp.MustCompile(`Go 1\.[0-9]+`).MatchString(src) {
		t.Errorf("t8k-install.sh names a Go version outside REQUIRED_GO_VERSION")
	}
}

// The Node version the installer asks for is three numeric parts, and the preflight
// compares against it.
func TestInstallerNodeVersionConstant(t *testing.T) {
	m := regexp.MustCompile(`^REQUIRED_NODE_VERSION="([0-9]+)\.([0-9]+)\.([0-9]+)"$`).FindStringSubmatch(installerAssignment(t, "REQUIRED_NODE_VERSION"))
	if m == nil {
		t.Fatalf("REQUIRED_NODE_VERSION is not three numeric parts")
	}
	if major, _ := strconv.Atoi(m[1]); major < 22 {
		t.Errorf("REQUIRED_NODE_VERSION major is %d, below 22", major)
	}
	if !strings.Contains(installerSource(t), `version_at_least "$version" "$REQUIRED_NODE_VERSION"`) {
		t.Errorf("the preflight does not compare Node against REQUIRED_NODE_VERSION")
	}
}

// Leftovers the installer no longer carries: a dry-run switch no flag could set, a
// requirement for socat that nothing used, an nginx group it worked out and ignored,
// and an install hint for sqlite3 that nothing asked for.
func TestInstallerLeftoversRemoved(t *testing.T) {
	src := installerSource(t)
	for _, gone := range []string{"DRY_RUN", "socat", "NGINX_GROUP", "sqlite3)", "pm2", "PM2"} {
		if strings.Contains(src, gone) {
			t.Errorf("t8k-install.sh still has %s", gone)
		}
	}
	// Every exit releases the lock through the EXIT trap; no exit path does it by hand.
	body := regexp.MustCompile(`(?m)^\s+cleanup_lock$`).FindAllString(src, -1)
	if len(body) != 1 {
		t.Errorf("cleanup_lock is called %d times, want once (from cleanup_on_exit)", len(body))
	}
	// An EXIT trap set anywhere else would replace the one that releases the lock.
	// (The root shell that installs acme.sh is another process with a trap of its own.)
	traps := regexp.MustCompile(`(?m)^\s*trap .*$`).FindAllString(src, -1)
	want := []string{"  trap cleanup_on_exit EXIT", `trap 'rm -rf "$work"' EXIT`}
	if !slices.Equal(traps, want) {
		t.Errorf("t8k-install.sh sets the traps %q, want %q", traps, want)
	}
}
