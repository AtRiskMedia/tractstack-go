package config

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// siteBuild is one site's frontend folder in a temp tree, for the site build script.
// pnpm and python3 are stand-ins: "pnpm build" makes the release's entry file, the
// whitelist script writes a file, and both record how they were called.
type siteBuild struct {
	t    *testing.T
	root string
	dir  string // the frontend folder
	env  map[string]string
}

func newSiteBuild(t *testing.T) *siteBuild {
	t.Helper()
	root := t.TempDir()
	b := &siteBuild{t: t, root: root, dir: filepath.Join(root, "src", "my-tractstack"), env: map[string]string{
		"BUILD_MODE": "build", "RELEASE_NAME": "build-1", "STAMP_ID": "build-1", "BUILT_AT": "2026-12-20T10:00:00Z",
	}}
	b.write("src/my-tractstack/package.json", "{}")
	b.write("src/my-tractstack/pnpm-lock.yaml", "")
	b.write("scripts/extractTailwindWhitelist.py", "import sys\nopen(sys.argv[2], 'w').write('{\"safelist\": [\"from %s\"]}' % sys.argv[3])\n")
	b.write("bin/pnpm", `#!/bin/bash
echo "pnpm $*" >>"$CALLS"
if [[ "$1" == build ]]; then
  if [[ -n "${BUILD_FAILS:-}" ]]; then echo "stand-in build fails"; exit 1; fi
  cp src/generated/buildStamp.ts "$CALLS.stamp-seen"
  mkdir -p "$3/server"
  cp src/generated/buildStamp.ts "$3/server/stamp"
  if [[ -z "${NO_ENTRY:-}" ]]; then echo "export {}" >"$3/server/entry.mjs"; fi
  if [[ -n "${BUILD_FAILS_LATE:-}" ]]; then echo "stand-in build fails after writing its entry file"; exit 1; fi
  echo "stand-in build into $3"
fi
`)
	if err := os.Chmod(filepath.Join(root, "bin/pnpm"), 0o755); err != nil {
		t.Fatal(err)
	}
	return b
}

func (b *siteBuild) write(rel, content string) {
	b.t.Helper()
	path := filepath.Join(b.root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		b.t.Fatal(err)
	}
}

func (b *siteBuild) read(rel string) string {
	b.t.Helper()
	c, err := os.ReadFile(filepath.Join(b.dir, rel))
	if err != nil {
		b.t.Fatal(err)
	}
	return string(c)
}

func (b *siteBuild) has(rel string) bool { return exists(filepath.Join(b.dir, rel)) }

// run runs the site build script in the frontend folder, as its unit would (without the
// box). script is the script's text, so a test can run a changed copy.
func (b *siteBuild) run(script string) (string, int, string) {
	b.t.Helper()
	calls := filepath.Join(b.root, "calls")
	if err := os.WriteFile(calls, nil, 0o644); err != nil {
		b.t.Fatal(err)
	}
	env := []string{"CALLS=" + calls, "PATH=" + filepath.Join(b.root, "bin") + ":" + os.Getenv("PATH"),
		"T8K_SCRIPTS_DIR=" + filepath.Join(b.root, "scripts")}
	for k, v := range b.env {
		env = append(env, k+"="+v)
	}
	wrapper := "cd " + b.dir + " && exec bash " + filepath.Join(b.root, "site-build.sh") + "\n"
	if err := os.WriteFile(filepath.Join(b.root, "site-build.sh"), []byte(script), 0o755); err != nil {
		b.t.Fatal(err)
	}
	out, code := runBashScript(b.t, b.root, "run.sh", wrapper, env)
	c, _ := os.ReadFile(calls)
	return out, code, string(c)
}

func siteBuildScript(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile("../scripts/t8k-site-build.sh")
	if err != nil {
		t.Fatal(err)
	}
	return string(src)
}

// One boxed run does everything that touches the frontend folder: the install into the
// site's own store, the stamp, the build, the swap of dist and the whitelist.
func TestSiteBuildScript(t *testing.T) {
	script := siteBuildScript(t)
	b := newSiteBuild(t)
	out, code, calls := b.run(script)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if calls != "pnpm install --no-frozen-lockfile --store-dir ../pnpm-store\npnpm build --outDir releases/build-1\n" {
		t.Errorf("pnpm calls:\n%s", calls)
	}
	if link, _ := os.Readlink(filepath.Join(b.dir, "dist")); link != "releases/build-1" {
		t.Errorf("dist points at %q", link)
	}
	stamp := "export const buildStamp = { jobId: 'build-1', builtAt: '2026-12-20T10:00:00Z' };\n"
	if b.read("src/generated/buildStamp.ts") != stamp || b.read("dist/server/stamp") != stamp {
		t.Errorf("stamp file %q, compiled in %q", b.read("src/generated/buildStamp.ts"), b.read("dist/server/stamp"))
	}
	wantAll(t, "whitelist", b.read(".t8k/tailwindWhitelist.json"), "from ../tractstack-go/internal/presentation/templates")
	wantAll(t, "build log", b.read(".t8k/build.log"), "stand-in build into releases/build-1", "Swapped dist")
	if !b.has("releases/.last-install") {
		t.Errorf("the install was not recorded")
	}

	// A second release: the first stays, dist moves.
	b.env["RELEASE_NAME"], b.env["STAMP_ID"] = "build-2", "build-2"
	if out, code, _ := b.run(script); code != 0 {
		t.Fatalf("second build: exit %d\n%s", code, out)
	}
	if link, _ := os.Readlink(filepath.Join(b.dir, "dist")); link != "releases/build-2" || !b.has("releases/build-1/server/entry.mjs") {
		t.Errorf("after the second build dist points at %q", link)
	}
	wantNone(t, "build log", b.read(".t8k/build.log"), "build-1")

	// rebuild: installs only when the package files changed since the last install.
	b = newSiteBuild(t)
	b.env["BUILD_MODE"] = "rebuild"
	b.write("src/my-tractstack/releases/.last-install", "")
	old := filepath.Join(b.dir, "package.json")
	past := mustStat(t, old).ModTime().Add(-3600e9)
	for _, f := range []string{"package.json", "pnpm-lock.yaml"} {
		if err := os.Chtimes(filepath.Join(b.dir, f), past, past); err != nil {
			t.Fatal(err)
		}
	}
	if _, code, calls := b.run(script); code != 0 || calls != "pnpm build --outDir releases/build-1\n" {
		t.Errorf("rebuild, nothing changed: exit %d, calls:\n%s", code, calls)
	}
	future := mustStat(t, old).ModTime().Add(7200e9)
	if err := os.Chtimes(filepath.Join(b.dir, "pnpm-lock.yaml"), future, future); err != nil {
		t.Fatal(err)
	}
	b.env["RELEASE_NAME"] = "JOB2"
	if _, code, calls := b.run(script); code != 0 || calls != "pnpm install --frozen-lockfile --store-dir ../pnpm-store\npnpm build --outDir releases/JOB2\n" {
		t.Errorf("rebuild, lockfile changed: exit %d, calls:\n%s", code, calls)
	}

	// A site from before: its real dist folder becomes releases/legacy.
	b = newSiteBuild(t)
	b.write("src/my-tractstack/dist/server/entry.mjs", "old")
	if _, code, _ := b.run(script); code != 0 || b.read("releases/legacy/server/entry.mjs") != "old" {
		t.Errorf("legacy dist: exit %d", code)
	}
}

func mustStat(t *testing.T, path string) os.FileInfo {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

// A build that does not go live changes nothing that is live: dist and the stamp stay.
func TestSiteBuildScriptFailures(t *testing.T) {
	script := siteBuildScript(t)
	previous := "export const buildStamp = { jobId: 'OLD', builtAt: '2026-12-01T10:00:03Z' };\n"
	for name, env := range map[string]map[string]string{
		"the build fails": {"BUILD_FAILS": "yes"},
		"the build fails after writing its entry file": {"BUILD_FAILS_LATE": "yes"},
		"the release has no entry":                     {"NO_ENTRY": "yes"},
	} {
		b := newSiteBuild(t)
		b.write("src/my-tractstack/src/generated/buildStamp.ts", previous)
		b.write("src/my-tractstack/releases/live/server/entry.mjs", "live")
		if err := os.Symlink("releases/live", filepath.Join(b.dir, "dist")); err != nil {
			t.Fatal(err)
		}
		for k, v := range env {
			b.env[k] = v
		}
		out, code, _ := b.run(script)
		if code == 0 {
			t.Errorf("%s: exit 0\n%s", name, out)
		}
		if link, _ := os.Readlink(filepath.Join(b.dir, "dist")); link != "releases/live" {
			t.Errorf("%s: dist now points at %q", name, link)
		}
		if got := b.read("src/generated/buildStamp.ts"); got != previous {
			t.Errorf("%s: the stamp file is %q, want the live release's", name, got)
		}
		if b.has(".t8k/tailwindWhitelist.json") {
			t.Errorf("%s: a whitelist was left for a build that is not live", name)
		}
	}

	// What to build is checked before anything is touched.
	for _, bad := range []map[string]string{
		{"BUILD_MODE": "other"}, {"BUILD_MODE": ""}, {"RELEASE_NAME": "../escape"}, {"RELEASE_NAME": "a/b"}, {"RELEASE_NAME": ""},
		{"STAMP_ID": "x'; evil"}, {"STAMP_ID": ""}, {"BUILT_AT": "yesterday"}, {"BUILT_AT": ""},
	} {
		b := newSiteBuild(t)
		for k, v := range bad {
			b.env[k] = v
		}
		out, code, calls := b.run(script)
		if code == 0 || calls != "" || b.has("releases") || b.has(".t8k") || b.has("src") {
			t.Errorf("request %v: exit %d, calls %q\n%s", bad, code, calls, out)
		}
	}

	// What an earlier build left in the output folder is gone before this one writes: a
	// link planted there is replaced by a folder of this build's own.
	b := newSiteBuild(t)
	elsewhere := filepath.Join(b.root, "elsewhere")
	if err := os.MkdirAll(elsewhere, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(b.dir, ".t8k")); err != nil {
		t.Fatal(err)
	}
	if out, code, _ := b.run(script); code != 0 {
		t.Fatalf("planted output folder: exit %d\n%s", code, out)
	}
	if info, err := os.Lstat(filepath.Join(b.dir, ".t8k")); err != nil || !info.IsDir() {
		t.Errorf("the output folder is still the planted link")
	}
	if names, _ := os.ReadDir(elsewhere); len(names) != 0 {
		t.Errorf("the build wrote through the planted link: %v", names)
	}

	// A whitelist that cannot be made does not undo the release.
	b = newSiteBuild(t)
	b.write("scripts/extractTailwindWhitelist.py", "import sys\nsys.exit(1)\n")
	if out, code, _ := b.run(script); code != 0 || b.has(".t8k/tailwindWhitelist.json") {
		t.Errorf("whitelist fails: exit %d\n%s", code, out)
	} else if link, _ := os.Readlink(filepath.Join(b.dir, "dist")); link != "releases/build-1" {
		t.Errorf("whitelist fails: dist points at %q", link)
	}
}

// Outside the testing phase a build moves the site to the latest astro-tractstack.
// During it the package comes from a packed file and is left alone; that value may not
// reach main.
func TestSiteBuildPackageUpdate(t *testing.T) {
	script := siteBuildScript(t)
	testing_ := strings.Contains(script, "\nUPDATE_FRONTEND_PACKAGE=false\n")
	release := strings.Contains(script, "\nUPDATE_FRONTEND_PACKAGE=true\n")
	if testing_ == release {
		t.Fatal("UPDATE_FRONTEND_PACKAGE is not set once, to true or false")
	}
	if head, err := os.ReadFile("../../.git/HEAD"); err == nil && strings.TrimSpace(string(head)) == "ref: refs/heads/main" && !release {
		t.Errorf("on main the site build still holds the testing value UPDATE_FRONTEND_PACKAGE=false")
	}

	b := newSiteBuild(t)
	_, code, calls := b.run(strings.Replace(script, "\nUPDATE_FRONTEND_PACKAGE=false\n", "\nUPDATE_FRONTEND_PACKAGE=true\n", 1))
	if code != 0 || calls != "pnpm up astro-tractstack --latest --store-dir ../pnpm-store\npnpm install --no-frozen-lockfile --store-dir ../pnpm-store\npnpm build --outDir releases/build-1\n" {
		t.Errorf("release value: exit %d, calls:\n%s", code, calls)
	}
	b = newSiteBuild(t)
	_, _, calls = b.run(strings.Replace(script, "\nUPDATE_FRONTEND_PACKAGE=true\n", "\nUPDATE_FRONTEND_PACKAGE=false\n", 1))
	wantNone(t, "testing value", calls, "pnpm up")

	// A rebuild asked for by an editor never moves the package.
	b = newSiteBuild(t)
	b.env["BUILD_MODE"] = "rebuild"
	_, _, calls = b.run(strings.Replace(script, "\nUPDATE_FRONTEND_PACKAGE=false\n", "\nUPDATE_FRONTEND_PACKAGE=true\n", 1))
	wantNone(t, "rebuild", calls, "pnpm up")
}

// The concierge runs outside the box, as a user that can read every site. It runs
// nothing in a site's frontend folder, and what it takes from there it takes only as
// plain files: a link planted by a site's own code is never followed.
func TestConciergeRunsNothingInFrontendFolder(t *testing.T) {
	src, err := os.ReadFile("../scripts/t8k-concierge.sh")
	if err != nil {
		t.Fatal(err)
	}
	for i, l := range strings.Split(string(src), "\n") {
		code := strings.TrimSpace(l)
		if strings.HasPrefix(code, "#") {
			continue
		}
		if regexp.MustCompile(`\b(pnpm|npm|npx|node|python3|pm2)\b`).MatchString(code) {
			t.Errorf("t8k-concierge.sh:%d runs a tool the site's box should run: %s", i+1, code)
		}
		if strings.Contains(code, `cd "$astro_src_dir"`) || strings.Contains(code, "buildStamp") {
			t.Errorf("t8k-concierge.sh:%d works inside the frontend folder: %s", i+1, code)
		}
	}
	wantAll(t, "concierge", string(src), `sudo systemctl start "$unit"`, `local unit="tractstack-build@${BUILD_SITE_ID}"`,
		`local astro_service_name="tractstack-astro@${BUILD_SITE_ID}"`, `sudo systemctl restart "$astro_service_name"`,
		`local request="$BUILD_BASE_DIR/build-request.env"`)
}

// plantHost is a concierge host whose "build" is whatever the test plants: sudo
// systemctl start runs $PLANT in the frontend folder in place of a build.
func plantHost(t *testing.T, plant string) *conciergeHost {
	t.Helper()
	h := newConciergeHost(t)
	h.rebuildInstall("sites/abc")
	h.write("sites/abc/t8k-go-server/config/default/tailwindWhitelist.json", "LIVE WHITELIST")
	h.write("sites/abc/jobs/JOB1.json", `{"status":"queued","jobId":"JOB1"}`)
	h.write("state/build-JOB1.csv", "site=abc,command=rebuild-frontend,job=JOB1\n")
	h.write("sites/other/t8k-go-server/config/default/env.json", `{"JWT_SECRET":"other-site-secret"}`)
	h.write("sites/other/src/my-tractstack/releases/keep/server/entry.mjs", "other site")
	h.standIn("sudo", `
echo "sudo $*" >>"$T8K_HOME/sudo.log"
if [[ "$1 $2" == "systemctl start" && "$3" == tractstack-build@* ]]; then
  cd "$T8K_HOME/sites/abc/src/my-tractstack" || exit 1
  cp "$T8K_HOME/sites/abc/build-request.env" "$T8K_HOME/request-seen"
  OTHER="$T8K_HOME/sites/other"
  good() { mkdir -p "releases/JOB1/server" .t8k && echo "export {}" >releases/JOB1/server/entry.mjs && ln -sfn releases/JOB1 dist; }
`+plant+`
fi
exit 0`)
	return h
}

func TestConciergeFollowsNoPlantedLinks(t *testing.T) {
	secret := "other-site-secret"
	cases := []struct {
		name, plant string
		live        bool // whether the concierge may call the build live
	}{
		{"an honest build", `good; echo '{"safelist": []}' >.t8k/tailwindWhitelist.json; echo "build output" >.t8k/build.log`, true},
		{"the whitelist is a link to another site's settings", `good; ln -s "$OTHER/t8k-go-server/config/default/env.json" .t8k/tailwindWhitelist.json`, true},
		{"the build log is a link to another site's settings", `good; ln -s "$OTHER/t8k-go-server/config/default/env.json" .t8k/build.log`, true},
		{"the output folder is a link to another site's folder", `good; rmdir .t8k; ln -s "$OTHER/t8k-go-server/config/default" .t8k; cp .t8k/env.json .t8k/build.log 2>/dev/null; true`, true},
		{"releases is a link to another site's releases", `rm -rf releases; ln -s "$OTHER/src/my-tractstack/releases" releases; mkdir -p releases/JOB1/server; echo x >releases/JOB1/server/entry.mjs; ln -sfn releases/JOB1 dist`, false},
		{"the release is a link", `mkdir -p releases; ln -s "$OTHER/src/my-tractstack/releases/keep" releases/JOB1; ln -sfn releases/JOB1 dist`, false},
		{"the entry file is a link", `mkdir -p releases/JOB1/server; ln -s "$OTHER/t8k-go-server/config/default/env.json" releases/JOB1/server/entry.mjs; ln -sfn releases/JOB1 dist`, false},
		{"dist points somewhere else", `mkdir -p releases/JOB1/server; echo x >releases/JOB1/server/entry.mjs; ln -sfn "$OTHER/src/my-tractstack/releases/keep" dist`, false},
		{"dist is a real folder", `mkdir -p releases/JOB1/server dist; echo x >releases/JOB1/server/entry.mjs`, false},
		{"nothing was built, and the unit says it went well", `true`, false},
	}
	for _, c := range cases {
		h := plantHost(t, c.plant)
		out, _ := h.run(`main`)
		job := h.job("sites/abc/jobs/JOB1.json")
		if got := job["status"] == "succeeded"; got != c.live {
			t.Errorf("%s: job status %v, want live=%v\n%s", c.name, job["status"], c.live, out)
		}
		for _, f := range []string{"sites/abc/jobs/JOB1.log", "sites/abc/jobs/JOB1.json", "sites/abc/t8k-go-server/config/default/tailwindWhitelist.json"} {
			if b, err := os.ReadFile(filepath.Join(h.home, f)); err == nil && strings.Contains(string(b), secret) {
				t.Errorf("%s: another site's secret is now in %s", c.name, f)
			}
		}
		if strings.Contains(out, secret) {
			t.Errorf("%s: another site's secret is in the concierge's output", c.name)
		}
		if !h.exists("sites/other/src/my-tractstack/releases/keep/server/entry.mjs") || !h.exists("sites/other/t8k-go-server/config/default/env.json") {
			t.Errorf("%s: another site's files were removed", c.name)
		}
		sudoLog, _ := os.ReadFile(filepath.Join(h.home, "sudo.log"))
		if restarted := strings.Contains(string(sudoLog), "systemctl restart tractstack-astro@abc"); restarted != c.live {
			t.Errorf("%s: Astro restarted = %v, want %v", c.name, restarted, c.live)
		}
		if h.exists("sites/abc/build-request.env") {
			t.Errorf("%s: the build request was left behind", c.name)
		}
	}

	// The honest build: its whitelist and its log are taken.
	h := plantHost(t, cases[0].plant)
	h.run(`main`)
	if b, _ := os.ReadFile(filepath.Join(h.home, "sites/abc/t8k-go-server/config/default/tailwindWhitelist.json")); string(b) != "{\"safelist\": []}\n" {
		t.Errorf("the whitelist in the data folder is %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(h.home, "sites/abc/jobs/JOB1.log")); !strings.Contains(string(b), "build output") {
		t.Errorf("the job log lacks the build's output: %q", b)
	}
	request, _ := os.ReadFile(filepath.Join(h.home, "request-seen"))
	if !regexp.MustCompile(`^BUILD_MODE=rebuild\nRELEASE_NAME=JOB1\nSTAMP_ID=JOB1\nBUILT_AT=[0-9T:Z-]+\n$`).Match(request) {
		t.Errorf("the build request was:\n%s", request)
	}
	// With no whitelist from the build the live one stays, and the job says so.
	h = plantHost(t, cases[1].plant)
	h.run(`main`)
	if b, _ := os.ReadFile(filepath.Join(h.home, "sites/abc/t8k-go-server/config/default/tailwindWhitelist.json")); string(b) != "LIVE WHITELIST" {
		t.Errorf("the live whitelist was replaced by %q", b)
	}
	if job := h.job("sites/abc/jobs/JOB1.json"); job["whitelist"] != "failed" {
		t.Errorf("the job does not report the missing whitelist: %v", job)
	}
}

// A whole "build" trigger: the backend is pulled and built outside the box, the
// frontend in its box, then both servers are restarted.
func TestConciergeBuildCommand(t *testing.T) {
	h := newConciergeHost(t)
	h.rebuildInstall("sites/abc")
	h.write("sites/abc/src/tractstack-go/go.mod", "module x\n")
	h.write("state/build-1.csv", "site=abc,command=build\n")
	h.standIn("git", `echo "git $* (in $PWD)" >>"$T8K_HOME/tools.log"`)
	h.standIn("go", `echo "go $* (in $PWD)" >>"$T8K_HOME/tools.log"; touch "$5"`)
	h.standIn("pnpm", `
echo "pnpm $* (in $PWD)" >>"$T8K_HOME/tools.log"
if [[ "$1" == build ]]; then mkdir -p "$3/server" && echo "export {}" >"$3/server/entry.mjs"; fi`)
	out, code := h.run(`main`)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	tools, _ := os.ReadFile(filepath.Join(h.home, "tools.log"))
	goDir := h.home + "/sites/abc/src/tractstack-go"
	front := h.home + "/sites/abc/src/my-tractstack"
	wantAll(t, "tools", string(tools), "git pull (in "+goDir+")\n", "go build -tags sqlite_fts5 -o "+h.home+"/sites/abc/bin/tractstack-go ./cmd/tractstack-go (in "+goDir+")\n",
		"pnpm install --no-frozen-lockfile --store-dir ../pnpm-store (in "+front+")\n")
	for _, l := range strings.Split(string(tools), "\n") {
		if strings.HasPrefix(l, "git ") && strings.Contains(l, "my-tractstack") {
			t.Errorf("git ran in the frontend folder: %s", l)
		}
	}
	sudoLog, _ := os.ReadFile(filepath.Join(h.home, "sudo.log"))
	if !regexp.MustCompile(`^sudo systemctl start tractstack-build@abc\nsudo systemctl restart tractstack-go@abc\nsudo systemctl restart tractstack-astro@abc\n$`).Match(sudoLog) {
		t.Errorf("sudo calls:\n%s", sudoLog)
	}
	if link, _ := os.Readlink(filepath.Join(front, "dist")); !strings.HasPrefix(link, "releases/build-") {
		t.Errorf("dist points at %q", link)
	}
	if h.exists("state/build-1.csv") {
		t.Errorf("the trigger was not removed")
	}
}

// The upgrade script runs nothing in a site's frontend folder: it reads one version
// from one JSON file and queues builds.
func TestUpgradeRunsNothingInFrontendFolder(t *testing.T) {
	src, err := os.ReadFile("../scripts/t8k-upgrade.sh")
	if err != nil {
		t.Fatal(err)
	}
	for i, l := range strings.Split(string(src), "\n") {
		code := strings.TrimSpace(l)
		if strings.HasPrefix(code, "#") {
			continue
		}
		if regexp.MustCompile(`\b(pnpm|npx|node)\b`).MatchString(code) || strings.Contains(code, `cd "$astro_dir"`) {
			t.Errorf("t8k-upgrade.sh:%d: %s", i+1, code)
		}
	}

	home := t.TempDir()
	upgrade, _ := filepath.Abs("../scripts/t8k-upgrade.sh")
	manifest := filepath.Join(home, "sites/abc/src/my-tractstack/node_modules/astro-tractstack/package.json")
	if err := os.MkdirAll(filepath.Dir(manifest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte("{\n  \"name\": \"astro-tractstack\",\n  \"version\": \"2.13.0\",\n  \"type\": \"module\"\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"state", "sites/abc/src/tractstack-go/.git"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(home, "bin")
	os.MkdirAll(bin, 0o755)
	os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/bash\ncase \"$*\" in *rev-parse*) echo abc1234;; *rev-list*) echo 0;; esac\n"), 0o755)
	os.WriteFile(filepath.Join(bin, "pnpm"), []byte("#!/bin/bash\necho \"pnpm $*\" >>\""+home+"/pnpm.log\"\n"), 0o755)
	script := `set -euo pipefail
source "$UPGRADE"
LATEST_ASTRO_TRACTSTACK=2.13.0
site_status "$(src_dir_for abc)"; echo "$SITE_FRONTEND | $SITE_BACKEND | current=$SITE_CURRENT"
LATEST_ASTRO_TRACTSTACK=2.14.0
site_status "$(src_dir_for abc)"; echo "$SITE_FRONTEND | current=$SITE_CURRENT"
mkdir -p "$RUN_DIR"
queue_build abc
ls "$STATE_DIR"; cat "$STATE_DIR"/build-*.csv
`
	out, code := runBashScript(t, t.TempDir(), "upgrade.sh", script, []string{"UPGRADE=" + upgrade, "T8K_HOME=" + home, "PATH=" + bin + ":" + os.Getenv("PATH")})
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	wantAll(t, "upgrade", out, "frontend: astro-tractstack 2.13.0 (latest 2.13.0) | backend: tractstack-go abc1234, 0 commit(s) behind | current=true\n",
		"frontend: astro-tractstack 2.13.0 (latest 2.14.0) | current=false\n", "site=abc,command=build\n")
	if exists(filepath.Join(home, "pnpm.log")) {
		t.Errorf("the upgrade script ran pnpm")
	}
}

// Removing a site stops its three units; when the last site goes, the three templates
// go with the watcher.
func TestUninstallerHandlesTheSiteUnits(t *testing.T) {
	home := uninstallHome(t)
	for _, name := range []string{"tractstack-go@.service", "tractstack-astro@.service", "tractstack-build@.service", "t8k-build-watcher.path", "t8k-build-watcher.service"} {
		if err := os.MkdirAll(filepath.Join(home, "systemd"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, "systemd", name), []byte("[Unit]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// No unit is "active": a running build and a server between restarts are not, and
	// are stopped all the same.
	out, code := runUninstallerFunctions(t, home, `systemctl() { echo "systemctl $*" >>"$T8K_HOME/systemctl.log"; [[ "$1" != is-enabled && "$1" != is-active ]]; }
remove_site mysite
remove_shared_services
`)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	log, _ := os.ReadFile(filepath.Join(home, "systemctl.log"))
	wantAll(t, "systemctl", string(log), "systemctl stop tractstack-astro@mysite.service\n", "systemctl stop tractstack-go@mysite.service\n",
		"systemctl stop tractstack-build@mysite.service\n")
	for _, name := range []string{"tractstack-go@.service", "tractstack-astro@.service", "tractstack-build@.service", "t8k-build-watcher.service"} {
		if exists(filepath.Join(home, "systemd", name)) {
			t.Errorf("%s is still in the systemd folder after the last site was removed", name)
		}
		if m, _ := filepath.Glob(filepath.Join(home, "removed/shared-*/systemd", name)); len(m) != 1 {
			t.Errorf("%s was not moved aside", name)
		}
	}
}

// Each site has its own package store beside its frontend folder, set before the
// scaffolder installs anything, so no file in node_modules is shared between sites.
func TestSiteHasItsOwnPackageStore(t *testing.T) {
	h := newFrontendHost(t)
	h.env["INSTALL_TYPE"] = "dedicated"
	h.env["SITE_ID"] = "mysite"
	out, code, calls := h.run("deploy_astro_frontend")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if got := h.read("home/sites/mysite/src/my-tractstack/pnpm-workspace.yaml"); got != "storeDir: ../pnpm-store\nallowBuilds:\n  esbuild: true\n" {
		t.Errorf("pnpm-workspace.yaml: %q", got)
	}
	if !exists(filepath.Join(h.dir, "home/sites/mysite/src/pnpm-store")) {
		t.Errorf("the site's store folder was not made")
	}
	if strings.Index(calls, "pnpm-workspace.yaml") > strings.Index(calls, "pnpm dlx") {
		t.Errorf("the store is set after the scaffolder ran:\n%s", calls)
	}
	wantAll(t, "site build", siteBuildScript(t), `STORE_DIR="${T8K_STORE_DIR:-../pnpm-store}"`)
}
