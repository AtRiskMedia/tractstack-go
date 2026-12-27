package scriptstest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Tenants of the multi install are removed with its Go server stopped, all in one stop,
// and nothing of anybody else is touched. The uninstaller is sourced; the Go program, the
// domains script, systemctl, runuser and curl are stand-ins that note their calls.
func TestRemovingTenants(t *testing.T) {
	uninstaller, err := filepath.Abs("../scripts/t8k-uninstall.sh")
	if err != nil {
		t.Fatal(err)
	}
	run := func(args string, env ...string) (home, calls, out string, code int) {
		home = t.TempDir()
		write := func(name, text string, mode os.FileMode) {
			path := filepath.Join(home, name)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(text), mode); err != nil {
				t.Fatal(err)
			}
		}
		write("etc/t8k-ports.conf", "default=10000,20000\n", 0o644)
		write("sites/default/src/tractstack-go/.env", "PORT=10000\n", 0o644)
		for _, tenant := range []string{"t1", "t2", "t3a", "bikes", "shop", "default"} {
			write("sites/default/t8k-go-server/config/"+tenant+"/env.json", tenant, 0o644)
			write("sites/default/t8k-go-server/db/"+tenant+"/tractstack.db", tenant, 0o644)
		}
		write("sites/default/bin/tractstack-go", "#!/bin/bash\necho \"go $*\" >>\"$T8K_HOME/calls\"\n[[ \"$2\" != nobody && ! ( \"$2\" == \"${GO_FAILS:-}\" && \"$*\" != *dry-run* ) ]]\n", 0o755)
		write("scripts/t8k-domains.sh", "#!/bin/bash\necho \"domains $*\" >>\"$T8K_HOME/calls\"\n[[ -z \"${FORGET_FAILS:-}\" ]]\n", 0o755)
		cmd := exec.Command("bash", "-c", `source "$UNINSTALLER"
whoami() { echo root; }
systemctl() { echo "systemctl $*" >>"$T8K_HOME/calls"; }
runuser() { shift 3; "$@"; }
curl() { echo "curl" >>"$T8K_HOME/calls"; [[ -z "${AWAY:-}" ]]; }
main `+args)
		cmd.Env = append(append(os.Environ(), "UNINSTALLER="+uninstaller, "T8K_HOME="+home, "SCRIPTS_DIR="+home+"/scripts", "RETRY_SLEEP=0"), env...)
		said, err := cmd.CombinedOutput()
		if exit, ok := err.(*exec.ExitError); ok {
			code = exit.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		raw, _ := os.ReadFile(filepath.Join(home, "calls"))
		return home, string(raw), string(said), code
	}
	there := func(home, name string) bool {
		found, _ := filepath.Glob(filepath.Join(home, name))
		return len(found) == 1
	}

	home, calls, out, code := run("tenant bikes shop --non-interactive")
	want := `go --remove-tenant bikes --dry-run
go --remove-tenant shop --dry-run
domains site default tenant bikes --forget --non-interactive
domains site default tenant shop --forget --non-interactive
systemctl stop tractstack-go@default
go --remove-tenant bikes
go --remove-tenant shop
systemctl start tractstack-go@default
curl
`
	if code != 0 || calls != want {
		t.Fatalf("exit %d\n%s\n%s", code, calls, out)
	}
	for _, tenant := range []string{"bikes", "shop"} {
		if there(home, "sites/default/t8k-go-server/*/"+tenant) || !there(home, "removed/tenant-"+tenant+"-*/config/"+tenant+"/env.json") || !there(home, "removed/tenant-"+tenant+"-*/db/"+tenant+"/tractstack.db") {
			t.Errorf("%s was not moved aside", tenant)
		}
	}
	for _, tenant := range []string{"t3a", "default"} {
		if !there(home, "sites/default/t8k-go-server/config/"+tenant+"/env.json") || !there(home, "sites/default/t8k-go-server/db/"+tenant+"/tractstack.db") {
			t.Errorf("%s was touched", tenant)
		}
	}

	// One that is no tenant stops it before anything is changed; so do names that cannot
	// be taken away.
	for name, c := range map[string][]string{"a tenant there is none of": {"tenant bikes nobody --non-interactive"}, "names that stay": {"tenant bikes --non-interactive", "FORGET_FAILS=1"}} {
		home, calls, _, code := run(c[0], c[1:]...)
		if code == 0 || strings.Contains(calls, "systemctl") || !there(home, "sites/default/t8k-go-server/config/bikes/env.json") {
			t.Errorf("%s: exit %d\n%s", name, code, calls)
		}
	}
	// One that fails half way: the server is started all the same, and it is said.
	home, calls, _, code = run("tenant bikes shop --non-interactive", "GO_FAILS=bikes")
	if code == 0 || !strings.Contains(calls, "systemctl start") || !there(home, "sites/default/t8k-go-server/config/bikes/env.json") || there(home, "sites/default/t8k-go-server/config/shop") {
		t.Errorf("one that fails: exit %d\n%s", code, calls)
	}
	if _, _, out, code := run("tenant bikes --non-interactive", "AWAY=1"); code == 0 || !strings.Contains(out, "does not answer") {
		t.Errorf("a server that stays away: exit %d\n%s", code, out)
	}
	for _, args := range []string{"tenant --non-interactive", "tenant default --non-interactive", "tenant ../x --non-interactive"} {
		if _, calls, _, code := run(args); code == 0 || calls != "" {
			t.Errorf("%s: exit %d\n%s", args, code, calls)
		}
	}
}
