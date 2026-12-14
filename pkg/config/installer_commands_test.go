package config

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// installerExternalCommands are the programs the installer expects on the host.
var installerExternalCommands = map[string]bool{
	"apk": true, "awk": true, "cat": true, "chmod": true, "curl": true, "cut": true,
	"dirname": true, "dnf": true, "git": true, "go": true, "grep": true, "head": true,
	"id": true, "mkdir": true, "mktemp": true, "npx": true, "pacman": true, "pnpm": true,
	"python3": true, "rm": true, "sed": true, "sudo": true, "systemctl": true, "tee": true,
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
