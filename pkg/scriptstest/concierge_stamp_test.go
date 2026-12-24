package scriptstest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	stampPath     = "sites/abc/src/my-tractstack/src/generated/buildStamp.ts"
	previousStamp = "export const buildStamp = { jobId: 'OLD', builtAt: '2026-12-01T10:00:03Z' };\n"
)

// stampBuild runs one rebuild, JOB1, of an install stamped OLD. During the build the
// pnpm stand-in compiles the stamp file into the release, then runs after. It returns
// the concierge's output and the install's stamp file.
func stampBuild(t *testing.T, after string) (h *conciergeHost, out, stamp string) {
	t.Helper()
	h = newConciergeHost(t)
	h.rebuildInstall("sites/abc")
	h.write("sites/abc/t8k-go-server/config/default/.keep", "")
	h.write(stampPath, previousStamp)
	h.write("sites/abc/jobs/JOB1.json", `{"status":"queued","jobId":"JOB1"}`)
	h.write("state/build-JOB1.csv", "site=abc,command=rebuild-frontend,job=JOB1\n")
	h.standIn("pnpm", `
mkdir -p "$3/server"
cp src/generated/buildStamp.ts "$3/server/stamp"
cp src/generated/buildStamp.ts "$T8K_HOME/seen-stamp"
`+after)
	out, _ = h.run(`echo $$ >"$T8K_HOME/concierge.pid"; main`)
	// The build is the site's own unit: it ends by itself when the concierge is stopped,
	// and puts the stamp back as it ends.
	var b []byte
	var err error
	for i := 0; i < 40; i++ {
		b, err = os.ReadFile(filepath.Join(h.home, stampPath))
		if err == nil && !h.exists(filepath.Dir(stampPath)+"/buildStamp.ts.tmp") && (string(b) == previousStamp || h.exists("sites/abc/src/my-tractstack/dist")) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, name := range h.names(filepath.Dir(stampPath)) {
		if strings.Contains(name, ".tmp.") {
			t.Errorf("temp file left: %s", name)
		}
	}
	return h, out, string(b)
}

// The live release carries its own stamp, the same as the install's stamp file and the
// job record, not the stamp of the build before it.
func TestConciergeReleaseCarriesItsOwnStamp(t *testing.T) {
	h, out, stamp := stampBuild(t, `echo "export {}" >"$3/server/entry.mjs"`)
	live, err := os.ReadFile(filepath.Join(h.home, "sites/abc/src/my-tractstack/dist/server/stamp"))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := fmt.Sprintf("export const buildStamp = { jobId: 'JOB1', builtAt: '%v' };\n", h.job("sites/abc/jobs/JOB1.json")["builtAt"])
	if string(live) != want {
		t.Errorf("the live release carries %q, want %q", live, want)
	}
	if stamp != want {
		t.Errorf("the stamp file is %q, want %q", stamp, want)
	}
}

// A build that does not go live leaves the stamp of the release that is still running.
func TestConciergeFailedBuildKeepsPreviousStamp(t *testing.T) {
	for name, after := range map[string]string{
		"the build fails":          `exit 1`,
		"the release has no entry": `exit 0`,
		"the concierge is stopped": `kill -TERM "$(cat "$T8K_HOME/concierge.pid")"; sleep 0.3; exit 0`,
	} {
		t.Run(name, func(t *testing.T) {
			h, out, stamp := stampBuild(t, after)
			seen, err := os.ReadFile(filepath.Join(h.home, "seen-stamp"))
			if err != nil || !strings.Contains(string(seen), "JOB1") {
				t.Fatalf("the build saw %q (%v)\n%s", seen, err, out)
			}
			if stamp != previousStamp {
				t.Errorf("the stamp file is %q, want %q\n%s", stamp, previousStamp, out)
			}
		})
	}
}
