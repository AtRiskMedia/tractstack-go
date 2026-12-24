package scriptstest

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The harness for every test of the shell scripts in pkg/scripts. No test runs the
// installer, the uninstaller, the upgrade script or the concierge: a test copies
// functions out of a script by name (or sources a script that runs nothing when
// sourced) and calls them with the system's commands replaced by stand-ins.

// standardStubs replace the commands that would change or ask the system. Each records
// its call in $CALLS when that is set, and succeeds. A test that needs one of them to
// answer something defines its own after these.
const standardStubs = `set -euo pipefail
RED='' GREEN='' BLUE='' YELLOW='' WHITE='' RESET=''
t8k_record() { if [[ -n "${CALLS:-}" ]]; then echo "$*" >>"$CALLS"; fi; }
sudo() { t8k_record "sudo $*"; }
systemctl() { t8k_record "systemctl $*"; }
id() { t8k_record "id $*"; }
curl() { t8k_record "curl $*"; }
command() {
  if [[ "${1:-}" == "-v" ]]; then
    echo "/usr/bin/$2"
    return 0
  fi
  builtin command "$@"
}
`

// installerSource is t8k-install.sh as text. No test in this package runs the
// installer: its functions are copied out by name and run with every system command
// replaced by a stand-in.
func installerSource(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile("../scripts/t8k-install.sh")
	if err != nil {
		t.Fatal(err)
	}
	return string(src)
}

// installerFunctions returns the text of the named installer functions, each from its
// "name() {" line to its closing "}": the last "}" in column 0 before the next function
// starts (a function's here-documents may hold such a line of their own).
func installerFunctions(t *testing.T, names ...string) string {
	t.Helper()
	lines := strings.Split(installerSource(t), "\n")
	var out []string
	for _, name := range names {
		start := -1
		for i, l := range lines {
			if l == name+"() {" {
				start = i
				break
			}
		}
		if start < 0 {
			t.Fatalf("t8k-install.sh has no function %s", name)
		}
		next := len(lines)
		for i := start + 1; i < len(lines); i++ {
			if installerFuncDef.MatchString(lines[i]) {
				next = i
				break
			}
		}
		end := -1
		for i := next - 1; i > start; i-- {
			if lines[i] == "}" {
				end = i
				break
			}
		}
		if end < 0 {
			t.Fatalf("function %s is not closed", name)
		}
		out = append(out, lines[start:end+1]...)
	}
	return strings.Join(out, "\n") + "\n"
}

var installerFuncDef = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*\(\) \{$`)

// installerAssignment returns the one top-level line of the installer that assigns name.
func installerAssignment(t *testing.T, name string) string {
	t.Helper()
	var found []string
	for _, l := range strings.Split(installerSource(t), "\n") {
		if strings.HasPrefix(l, name+"=") {
			found = append(found, l)
		}
	}
	if len(found) != 1 {
		t.Fatalf("t8k-install.sh assigns %s at top level %d times, want 1", name, len(found))
	}
	return found[0]
}

// runBashScript writes script to a file named name in dir and runs it with bash. It
// returns the combined output and the exit code.
func runBashScript(t *testing.T, dir, name, script string, env []string, args ...string) (string, int) {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", append([]string{path}, args...)...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err == nil {
		return string(out), 0
	}
	if exit, ok := err.(*exec.ExitError); ok {
		return string(out), exit.ExitCode()
	}
	t.Fatalf("bash %s: %v", name, err)
	return "", 0
}

// shellcheck, where the host has it, finds no error in any script. (Its warnings and
// style notes are not held against the scripts.)
func TestScriptsPassShellcheck(t *testing.T) {
	if _, err := exec.LookPath("shellcheck"); err != nil {
		t.Skip("shellcheck not available")
	}
	scripts, err := filepath.Glob("../scripts/*.sh")
	if err != nil || len(scripts) < 5 {
		t.Fatalf("found %d scripts (%v)", len(scripts), err)
	}
	for _, script := range scripts {
		if out, err := exec.Command("shellcheck", "--severity=error", "--shell=bash", script).CombinedOutput(); err != nil {
			t.Errorf("shellcheck %s:\n%s", script, out)
		}
	}
}

// Every script parses.
func TestEveryScriptParses(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	scripts, _ := filepath.Glob("../scripts/*.sh")
	if len(scripts) < 5 {
		t.Fatalf("found %d scripts", len(scripts))
	}
	for _, script := range scripts {
		if out, err := exec.Command("bash", "-n", script).CombinedOutput(); err != nil {
			t.Errorf("bash -n %s: %v\n%s", script, err, out)
		}
	}
}
