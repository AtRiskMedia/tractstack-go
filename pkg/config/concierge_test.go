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
	cmd := exec.Command("bash", "-c", `source "$CONCIERGE"`+"\n"+script)
	cmd.Env = append(os.Environ(),
		"T8K_HOME="+h.home,
		"CONCIERGE="+concierge,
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
	for _, script := range []string{"../scripts/t8k-concierge.sh", "../scripts/t8k-install.sh"} {
		if out, err := exec.Command("bash", "-n", script).CombinedOutput(); err != nil {
			t.Errorf("bash -n %s: %v\n%s", script, err, out)
		}
	}
}

// Sourcing the script runs nothing: no build, no heartbeat, no exit.
func TestConciergeSourcedDoesNotRun(t *testing.T) {
	h := newConciergeHost(t)
	h.write("state/build-A.csv", "type=main,command=build\n")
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
CSV_JOB=J1; CSV_TYPE=dedicated; CSV_SITE=abc; JOB_STARTED_AT=2026-12-01T10:00:00Z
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
	for key, want := range map[string]any{"status": "succeeded", "jobId": "J1", "type": "dedicated", "site": "abc", "builtAt": "2026-12-01T10:00:03Z", "reloadedAt": "2026-12-01T10:00:04Z"} {
		if job[key] != want {
			t.Errorf("%s = %v, want %v", key, job[key], want)
		}
	}
	if names := h.names("jobs"); len(names) != 1 {
		t.Fatalf("jobs folder holds %v, want only J1.json", names)
	}
}

// The jobs folder is the install's own when its Go wrote the job file there, and the
// host folder for the main install and for a dedicated install whose Go is older.
func TestConciergeJobsDirDetection(t *testing.T) {
	h := newConciergeHost(t)
	h.write("sites/abc/jobs/NEW.json", `{"status":"queued","jobId":"NEW"}`)
	h.write("jobs/OLD.json", `{"status":"queued","jobId":"OLD"}`)
	out, code := h.run(`
resolve_jobs_dir main "" MAIN
resolve_jobs_dir dedicated abc NEW
resolve_jobs_dir dedicated abc OLD
resolve_jobs_dir dedicated other NEW
`)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	want := []string{h.home + "/jobs", h.home + "/sites/abc/jobs", h.home + "/jobs", h.home + "/jobs"}
	if got := strings.Fields(out); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}

// A trigger written while a build runs is processed by the same concierge run.
func TestConciergeRescansStateDir(t *testing.T) {
	h := newConciergeHost(t)
	h.write("state/build-A.csv", "type=main,command=build\n")
	out, code := h.run(`
process_build_command() {
  echo "ran $(basename "$1")" >>"$T8K_HOME/ran.log"
  if [[ "$(basename "$1")" == build-A.csv ]]; then
    echo "type=dedicated,site=abc,command=build" >"$T8K_HOME/state/build-B.csv"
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

// A trigger that fails and stays behind is tried once per run, and later triggers
// still run.
func TestConciergeRescanSkipsFailed(t *testing.T) {
	h := newConciergeHost(t)
	h.write("state/build-A.csv", "type=main,command=build\n")
	h.write("state/build-B.csv", "type=main,command=build\n")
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
	if !h.exists("state/build-A.csv") {
		t.Fatal("the failed trigger was removed")
	}
}

// The heartbeat is touched as soon as the concierge starts and again while it works,
// lives outside the watched state folder, and stops with the concierge.
func TestConciergeHeartbeat(t *testing.T) {
	h := newConciergeHost(t)
	h.write("state/build-A.csv", "type=main,command=build\n")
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

// rebuildInstall prepares an install's source tree and the stand-ins for pnpm and pm2.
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
	h.standIn("pm2", `exit 0`)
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
	h.write("state/build-JOB1.csv", "type=dedicated,site=abc,command=rebuild-frontend,job=JOB1\n")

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

// The same rebuild for a dedicated install whose Go is older (its job file is in the
// host folder) and for the main install: both use the host folder, as before.
func TestConciergeRebuildOldGoAndMainUseHostJobsDir(t *testing.T) {
	h := newConciergeHost(t)
	h.rebuildInstall("sites/abc")
	h.rebuildInstall(".")
	h.write("sites/abc/t8k-go-server/config/default/.keep", "")
	h.write("t8k-go-server/config/default/.keep", "")
	h.write("jobs/OLDGO.json", `{"status":"queued","jobId":"OLDGO"}`)
	h.write("jobs/MAIN.json", `{"status":"queued","jobId":"MAIN"}`)
	h.write("state/build-MAIN.csv", "type=main,command=rebuild-frontend,job=MAIN\n")
	h.write("state/build-OLDGO.csv", "type=dedicated,site=abc,command=rebuild-frontend,job=OLDGO\n")

	out, code := h.run(`main`)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	for _, id := range []string{"OLDGO", "MAIN"} {
		if job := h.job("jobs/" + id + ".json"); job["status"] != "succeeded" {
			t.Fatalf("%s = %v\n%s", id, job, out)
		}
	}
	if h.exists("sites/abc/jobs") {
		t.Fatal("a jobs folder was made for an install whose Go does not use one")
	}
	if !strings.Contains(out, "Processed: 2, Failed: 0") {
		t.Fatalf("summary missing:\n%s", out)
	}
}
