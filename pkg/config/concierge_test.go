package config

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// conciergeHost is a temp host tree for the concierge: its T8K_HOME, with the state and
// jobs folders and a folder of stand-ins for the commands a build runs.
type conciergeHost struct {
	t    *testing.T
	home string
	bin  string
}

func newConciergeHost(t *testing.T) *conciergeHost {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	home := t.TempDir()
	h := &conciergeHost{t: t, home: home, bin: filepath.Join(home, "test-bin")}
	for _, dir := range []string{"state", "jobs", "scripts", "test-bin"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

func (h *conciergeHost) write(rel, content string) string {
	h.t.Helper()
	path := filepath.Join(h.home, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		h.t.Fatal(err)
	}
	return path
}

// standIn puts an executable named name first on the concierge's PATH.
func (h *conciergeHost) standIn(name, body string) {
	h.t.Helper()
	path := filepath.Join(h.bin, name)
	if err := os.WriteFile(path, []byte("#!/bin/bash\n"+body+"\n"), 0o755); err != nil {
		h.t.Fatal(err)
	}
}

// run sources the real concierge with T8K_HOME at the temp tree, then runs script. It
// returns the combined output and the exit code.
func (h *conciergeHost) run(script string) (string, int) {
	h.t.Helper()
	concierge, err := filepath.Abs("../scripts/t8k-concierge.sh")
	if err != nil {
		h.t.Fatal(err)
	}
	siteBuild, err := filepath.Abs("../scripts/t8k-site-build.sh")
	if err != nil {
		h.t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", `source "$CONCIERGE"`+"\n"+script)
	cmd.Env = append(os.Environ(),
		"T8K_HOME="+h.home,
		"T8K_SCRIPTS_DIR="+filepath.Join(h.home, "scripts"),
		"CONCIERGE="+concierge,
		"SITE_BUILD="+siteBuild,
		"PATH="+h.bin+":"+os.Getenv("PATH"),
	)
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		exit, ok := err.(*exec.ExitError)
		if !ok {
			h.t.Fatalf("run concierge: %v\n%s", err, out)
		}
		code = exit.ExitCode()
	}
	return string(out), code
}

func (h *conciergeHost) exists(rel string) bool {
	_, err := os.Stat(filepath.Join(h.home, rel))
	return err == nil
}

func (h *conciergeHost) job(rel string) map[string]any {
	h.t.Helper()
	b, err := os.ReadFile(filepath.Join(h.home, rel))
	if err != nil {
		h.t.Fatal(err)
	}
	var job map[string]any
	if err := json.Unmarshal(b, &job); err != nil {
		h.t.Fatalf("%s is not JSON: %v\n%s", rel, err, b)
	}
	return job
}

func (h *conciergeHost) names(rel string) []string {
	h.t.Helper()
	entries, err := os.ReadDir(filepath.Join(h.home, rel))
	if err != nil {
		h.t.Fatal(err)
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names
}

func TestConciergeScriptSyntax(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	for _, script := range []string{"../scripts/t8k-concierge.sh", "../scripts/t8k-install.sh", "../scripts/t8k-uninstall.sh", "../scripts/t8k-upgrade.sh", "../scripts/t8k-site-build.sh"} {
		if out, err := exec.Command("bash", "-n", script).CombinedOutput(); err != nil {
			t.Errorf("bash -n %s: %v\n%s", script, err, out)
		}
	}
}

// Sourcing the script runs nothing: no build, no heartbeat, no exit.
func TestConciergeSourcedDoesNotRun(t *testing.T) {
	h := newConciergeHost(t)
	h.write("state/build-A.csv", "site=abc,command=build\n")
	out, code := h.run(`echo sourced-ok`)
	if code != 0 || strings.TrimSpace(out) != "sourced-ok" {
		t.Fatalf("exit %d, output %q", code, out)
	}
	if h.exists("log/concierge.heartbeat") {
		t.Fatal("sourcing the script started the heartbeat")
	}
}

// A job record is replaced whole: a new file each time, valid JSON, and no temp file
// left for a reader that lists *.json to trip on.
func TestConciergeJobRecordAtomic(t *testing.T) {
	h := newConciergeHost(t)
	out, code := h.run(`
CSV_JOB=J1; CSV_SITE=abc; JOB_STARTED_AT=2026-12-01T10:00:00Z
write_job_record "$T8K_HOME/jobs/J1.json" started
stat -c %i "$T8K_HOME/jobs/J1.json"
JOB_BUILT_AT=2026-12-01T10:00:03Z
write_job_record "$T8K_HOME/jobs/J1.json" succeeded '"reloadedAt":"2026-12-01T10:00:04Z"'
stat -c %i "$T8K_HOME/jobs/J1.json"
`)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	inodes := strings.Fields(out)
	if len(inodes) != 2 || inodes[0] == inodes[1] {
		t.Fatalf("the job file was rewritten in place (inodes %v)", inodes)
	}
	job := h.job("jobs/J1.json")
	for key, want := range map[string]any{"status": "succeeded", "jobId": "J1", "site": "abc", "builtAt": "2026-12-01T10:00:03Z", "reloadedAt": "2026-12-01T10:00:04Z"} {
		if job[key] != want {
			t.Errorf("%s = %v, want %v", key, job[key], want)
		}
	}
	if _, ok := job["type"]; ok {
		t.Errorf("the job record still carries type: %v", job)
	}
	if names := h.names("jobs"); len(names) != 1 {
		t.Fatalf("jobs folder holds %v, want only J1.json", names)
	}
}

// Every install is a site under sites/<site>, its jobs included; a trigger naming no
// site, or something that is not a site id, gets no paths.
func TestConciergeBuildPaths(t *testing.T) {
	h := newConciergeHost(t)
	out, code := h.run(`
determine_build_paths default && echo "$BUILD_SRC_DIR $BUILD_BIN_DIR $BUILD_DATA_DIR $BUILD_JOBS_DIR $BUILD_SITE_ID"
for bad in "" AB ../etc toolongsiteid1 "a b"; do
  if determine_build_paths "$bad" 2>/dev/null; then echo "accepted:$bad"; fi
done
`)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	base := h.home + "/sites/default"
	want := base + "/src " + base + "/bin " + base + "/t8k-go-server " + base + "/jobs default"
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if lines[0] != want {
		t.Fatalf("got %q\nwant %q", lines[0], want)
	}
	for _, line := range lines[1:] {
		if strings.HasPrefix(line, "accepted:") {
			t.Errorf("determine_build_paths accepted %q", strings.TrimPrefix(line, "accepted:"))
		}
	}
}

// A trigger written while a build runs is processed by the same concierge run.
func TestConciergeRescansStateDir(t *testing.T) {
	h := newConciergeHost(t)
	h.write("state/build-A.csv", "site=abc,command=build\n")
	out, code := h.run(`
process_build_command() {
  echo "ran $(basename "$1")" >>"$T8K_HOME/ran.log"
  if [[ "$(basename "$1")" == build-A.csv ]]; then
    echo "site=abc,command=build" >"$T8K_HOME/state/build-B.csv"
  fi
  rm -f "$1"
}
main
`)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	b, _ := os.ReadFile(filepath.Join(h.home, "ran.log"))
	if string(b) != "ran build-A.csv\nran build-B.csv\n" {
		t.Fatalf("processed %q, want A then B\n%s", b, out)
	}
	if !strings.Contains(out, "Processed: 2, Failed: 0") {
		t.Fatalf("summary missing:\n%s", out)
	}
}

// A trigger that fails is tried once and deleted, so it cannot run again before a later
// build, and later triggers still run.
func TestConciergeDeletesFailedTrigger(t *testing.T) {
	h := newConciergeHost(t)
	h.write("state/build-A.csv", "site=abc,command=build\n")
	h.write("state/build-B.csv", "site=abc,command=build\n")
	out, code := h.run(`
process_build_command() {
  echo "ran $(basename "$1")" >>"$T8K_HOME/ran.log"
  if [[ "$(basename "$1")" == build-A.csv ]]; then
    return 1
  fi
  rm -f "$1"
}
main
`)
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, out)
	}
	b, _ := os.ReadFile(filepath.Join(h.home, "ran.log"))
	if string(b) != "ran build-A.csv\nran build-B.csv\n" {
		t.Fatalf("processed %q, want A once and B once\n%s", b, out)
	}
	if h.exists("state/build-A.csv") {
		t.Fatal("the failed trigger was left behind")
	}
	if !strings.Contains(out, "Deleted the failed trigger: "+filepath.Join(h.home, "state/build-A.csv")) {
		t.Fatalf("the deletion is not in the log:\n%s", out)
	}

	// The next run finds nothing to do: the failed build is not repeated.
	out, code = h.run(`
process_build_command() { echo "ran $(basename "$1")" >>"$T8K_HOME/ran.log"; return 1; }
main
`)
	b, _ = os.ReadFile(filepath.Join(h.home, "ran.log"))
	if code != 0 || string(b) != "ran build-A.csv\nran build-B.csv\n" || !strings.Contains(out, "No build files found") {
		t.Fatalf("second run: exit %d, ran %q\n%s", code, b, out)
	}
}

// A real build that fails (here: the site's folder is missing) leaves no trigger behind.
func TestConciergeFailedBuildLeavesNoTrigger(t *testing.T) {
	h := newConciergeHost(t)
	h.write("state/build-A.csv", "site=nosuch,command=build\n")
	out, code := h.run(`main`)
	if code != 1 || !strings.Contains(out, "Processed: 0, Failed: 1") {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if h.exists("state/build-A.csv") {
		t.Fatalf("the failed trigger was left behind\n%s", out)
	}
}

// The heartbeat is touched as soon as the concierge starts and again while it works,
// lives outside the watched state folder, and stops with the concierge.
func TestConciergeHeartbeat(t *testing.T) {
	h := newConciergeHost(t)
	h.write("state/build-A.csv", "site=abc,command=build\n")
	start := time.Now()
	out, code := h.run(`
HEARTBEAT_SECONDS=1
process_build_command() {
  stat -c %Y.%y "$HEARTBEAT_FILE" >"$T8K_HOME/beat-first"
  sleep 2.5
  stat -c %Y.%y "$HEARTBEAT_FILE" >"$T8K_HOME/beat-later"
  rm -f "$1"
}
main
`)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	first, err := os.ReadFile(filepath.Join(h.home, "beat-first"))
	if err != nil {
		t.Fatalf("no heartbeat when the first job started: %v", err)
	}
	later, _ := os.ReadFile(filepath.Join(h.home, "beat-later"))
	if string(first) == string(later) {
		t.Fatalf("the heartbeat was not touched again during the job: %s", first)
	}
	if !h.exists("log/concierge.heartbeat") || h.exists("state/concierge.heartbeat") {
		t.Fatal("the heartbeat is not at log/concierge.heartbeat")
	}
	// The run returned although a beat loop was sleeping: the loop ended with it.
	if elapsed := time.Since(start); elapsed > 20*time.Second {
		t.Fatalf("the concierge took %s to exit", elapsed)
	}
	info, _ := os.Stat(filepath.Join(h.home, "log", "concierge.heartbeat"))
	stopped := info.ModTime()
	time.Sleep(2500 * time.Millisecond)
	info, _ = os.Stat(filepath.Join(h.home, "log", "concierge.heartbeat"))
	if !info.ModTime().Equal(stopped) {
		t.Fatal("the heartbeat is still being touched after the concierge exited")
	}
}

// An unfinished job file from a run that died ages out with the finished ones; the 20
// newest files are kept whatever their status.
func TestConciergePruneJobs(t *testing.T) {
	h := newConciergeHost(t)
	base := time.Now().Add(-time.Hour)
	for i := 0; i < 25; i++ {
		status := "succeeded"
		if i == 0 || i == 24 {
			status = "building"
		}
		id := fmt.Sprintf("J%02d", i)
		path := h.write("jobs/"+id+".json", `{"status":"`+status+`","jobId":"`+id+`"}`)
		log := h.write("jobs/"+id+".log", "log")
		at := base.Add(time.Duration(i) * time.Minute)
		for _, p := range []string{path, log} {
			if err := os.Chtimes(p, at, at); err != nil {
				t.Fatal(err)
			}
		}
	}
	h.write("jobs/latest.json", `{"status":"succeeded","jobId":"J23"}`)
	out, code := h.run(`prune_jobs "$T8K_HOME/jobs"`)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	for i := 0; i < 25; i++ {
		id := fmt.Sprintf("J%02d", i)
		want := i >= 5
		if got := h.exists("jobs/" + id + ".json"); got != want {
			t.Errorf("%s.json kept = %v, want %v", id, got, want)
		}
		if got := h.exists("jobs/" + id + ".log"); got != want {
			t.Errorf("%s.log kept = %v, want %v", id, got, want)
		}
	}
	if !h.exists("jobs/latest.json") {
		t.Fatal("latest.json was pruned")
	}
}

// systemdStandIn is sudo for the concierge: "systemctl start tractstack-build@<site>"
// runs the real site build script in the site's frontend folder with the request file's
// settings, as the unit would (without the box); everything else is recorded.
const systemdStandIn = `
echo "sudo $*" >>"$T8K_HOME/sudo.log"
if [[ "$1 $2" == "systemctl start" && "$3" == tractstack-build@* ]]; then
  site="${3#tractstack-build@}"
  cd "$T8K_HOME/sites/$site/src/my-tractstack" || exit 1
  set -a
  . "$T8K_HOME/sites/$site/build-request.env" || exit 1
  set +a
  exec bash "$SITE_BUILD"
fi
exit 0`

// rebuildInstall prepares an install's source tree and the stand-ins for pnpm and for
// sudo systemctl.
func (h *conciergeHost) rebuildInstall(base string) {
	h.write(filepath.Join(base, "src/my-tractstack/package.json"), "{}")
	h.write(filepath.Join(base, "src/my-tractstack/pnpm-lock.yaml"), "")
	h.write(filepath.Join(base, "src/my-tractstack/releases/.last-install"), "")
	future := time.Now().Add(time.Hour)
	_ = os.Chtimes(filepath.Join(h.home, base, "src/my-tractstack/releases/.last-install"), future, future)
	h.standIn("pnpm", `
if [[ "$1" == build ]]; then
  mkdir -p "$3/server" && echo "export {}" >"$3/server/entry.mjs"
  echo "stand-in build into $3"
fi`)
	h.standIn("sudo", systemdStandIn)
	h.write("scripts/extractTailwindWhitelist.py", "import sys\nopen(sys.argv[2], 'w').write('{\"safelist\": []}')\n")
}

// A whole rebuild for a dedicated install whose Go keeps its jobs in its own tree: the
// job record, the log and latest.json land there, nothing lands in the host folder,
// and the trigger is removed.
func TestConciergeRebuildUsesInstallJobsDir(t *testing.T) {
	h := newConciergeHost(t)
	h.rebuildInstall("sites/abc")
	h.write("sites/abc/t8k-go-server/config/default/.keep", "")
	h.write("sites/abc/jobs/JOB1.json", `{"status":"queued","jobId":"JOB1","queuedAt":"2026-12-01T10:00:00Z"}`)
	h.write("state/build-JOB1.csv", "site=abc,command=rebuild-frontend,job=JOB1\n")

	out, code := h.run(`main`)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	job := h.job("sites/abc/jobs/JOB1.json")
	if job["status"] != "succeeded" || job["site"] != "abc" || job["builtAt"] == nil || job["reloadedAt"] == nil {
		t.Fatalf("job = %v\n%s", job, out)
	}
	latest := h.job("sites/abc/jobs/latest.json")
	if latest["jobId"] != "JOB1" || latest["status"] != "succeeded" {
		t.Fatalf("latest = %v", latest)
	}
	if !h.exists("sites/abc/jobs/JOB1.log") {
		t.Fatal("the job log is not in the install's jobs folder")
	}
	if names := h.names("jobs"); len(names) != 0 {
		t.Fatalf("the host jobs folder holds %v", names)
	}
	for _, name := range h.names("sites/abc/jobs") {
		if strings.Contains(name, ".tmp.") {
			t.Fatalf("temp file left: %s", name)
		}
	}
	if h.exists("state/build-JOB1.csv") {
		t.Fatal("the trigger was not removed")
	}
	if !h.exists("sites/abc/src/my-tractstack/dist/server/entry.mjs") {
		t.Fatal("the release was not swapped in")
	}
	if !h.exists("log/concierge.heartbeat") {
		t.Fatal("no heartbeat")
	}
}

// A job id is a file name in the site's jobs folder: one that is not a plain name is
// refused before it reaches a path, and its trigger is removed.
func TestConciergeRefusesAJobIDThatIsAPath(t *testing.T) {
	h := newConciergeHost(t)
	h.rebuildInstall("sites/abc")
	h.write("sites/abc/t8k-go-server/config/default/.keep", "")
	h.write("state/build-X.csv", "site=abc,command=rebuild-frontend,job=../../../planted\n")

	out, code := h.run(`main`)
	if code != 1 || !strings.Contains(out, "job id is not a plain name") {
		t.Fatalf("exit %d, want 1 with the refusal\n%s", code, out)
	}
	if h.exists("state/build-X.csv") {
		t.Error("the refused trigger was left behind")
	}
	for _, planted := range []string{"planted.json", "planted.log", "sites/planted.json", "sites/planted.log", "sites/abc/planted.log"} {
		if h.exists(planted) {
			t.Errorf("%s was written outside the jobs folder", planted)
		}
	}
}

// A trigger naming no site is refused and deleted, and the site's trigger after it
// still runs.
func TestConciergeTriggerWithoutSite(t *testing.T) {
	h := newConciergeHost(t)
	h.rebuildInstall("sites/abc")
	h.write("sites/abc/t8k-go-server/config/default/.keep", "")
	h.write("sites/abc/jobs/JOB2.json", `{"status":"queued","jobId":"JOB2"}`)
	h.write("state/build-JOB1.csv", "command=rebuild-frontend,job=JOB1\n")
	h.write("state/build-JOB2.csv", "site=abc,command=rebuild-frontend,job=JOB2\n")

	out, code := h.run(`main`)
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, out)
	}
	if job := h.job("sites/abc/jobs/JOB2.json"); job["status"] != "succeeded" {
		t.Fatalf("JOB2 = %v\n%s", job, out)
	}
	if h.exists("state/build-JOB2.csv") {
		t.Fatal("the site's trigger was not removed")
	}
	if h.exists("state/build-JOB1.csv") {
		t.Fatal("the trigger naming no site was left behind")
	}
	if !strings.Contains(out, "The trigger names no site") || !strings.Contains(out, "Processed: 1, Failed: 1") {
		t.Fatalf("output:\n%s", out)
	}
	if names := h.names("jobs"); len(names) != 0 {
		t.Fatalf("the host jobs folder holds %v", names)
	}
}

// releases makes five release folders r1 (oldest) to r5 under base's my-tractstack,
// with dist pointing at r1, and returns the my-tractstack folder.
func (h *conciergeHost) releases(base string) string {
	h.t.Helper()
	src := filepath.Join(h.home, base, "src", "my-tractstack")
	at := time.Now().Add(-time.Hour)
	for i := 1; i <= 5; i++ {
		dir := filepath.Join(src, "releases", fmt.Sprintf("r%d", i))
		h.write(filepath.Join(base, "src", "my-tractstack", "releases", fmt.Sprintf("r%d", i), "server", "entry.mjs"), "export {}")
		stamp := at.Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(dir, stamp, stamp); err != nil {
			h.t.Fatal(err)
		}
	}
	if err := os.Symlink("releases/r1", filepath.Join(src, "dist")); err != nil {
		h.t.Fatal(err)
	}
	return src
}

// A site keeps its live release and its three newest; only the others are deleted.
func TestConciergePruneReleases(t *testing.T) {
	h := newConciergeHost(t)
	src := h.releases("sites/abc")
	out, code := h.run(`prune_releases "` + src + `"`)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	for name, want := range map[string]bool{"r1": true, "r2": false, "r3": true, "r4": true, "r5": true} {
		if got := h.exists("sites/abc/src/my-tractstack/releases/" + name); got != want {
			t.Errorf("%s kept = %v, want %v\n%s", name, got, want, out)
		}
	}
}

// Releases outside a site's folder under $T8K_HOME/sites are never deleted.
func TestConciergePruneReleasesOutsideSites(t *testing.T) {
	h := newConciergeHost(t)
	src := h.releases("elsewhere")
	out, code := h.run(`prune_releases "` + src + `"`)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	for i := 1; i <= 5; i++ {
		if !h.exists(fmt.Sprintf("elsewhere/src/my-tractstack/releases/r%d", i)) {
			t.Errorf("r%d was deleted\n%s", i, out)
		}
	}
	if !strings.Contains(out, "Not pruning") {
		t.Fatalf("no refusal logged:\n%s", out)
	}
}
