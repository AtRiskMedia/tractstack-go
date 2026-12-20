package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// serviceStubs stand in for sudo and the system for the functions that set up the t8k
// environment, the systemd units and pm2. Files the installer writes under /home/t8k
// and /etc/systemd/system land under $ROOT; everything else is only recorded.
const serviceStubs = `set -euo pipefail
RED='' GREEN='' BLUE='' YELLOW='' WHITE='' RESET=''
INSTALL_TYPE="${INSTALL_TYPE:-dedicated}"
DOMAIN="${DOMAIN:-example.com}"
SITE_ID="${SITE_ID:-mysite}"
STANDBY="${STANDBY:-false}"
ALLOCATED_GO_PORT=10001
ALLOCATED_ASTRO_PORT=20001

sudo() {
  echo "sudo $*" >>"$CALLS"
  local arg args=()
  for arg in "$@"; do
    arg="${arg//\/home\/t8k/$ROOT/home}"
    args+=("${arg//\/etc\/systemd\/system/$ROOT/systemd}")
  done
  case "$1" in
  -u)
    case "$3" in
    touch | sed | tee | mkdir) "${args[@]:2}" ;;
    esac
    ;;
  tee)
    "${args[@]}"
    ;;
  esac
}
command() {
  if [[ "${1:-}" == "-v" ]]; then
    case "$2" in
    go) echo "/opt/go/bin/go" ;;
    node | npm) echo "/opt/node-22/bin/$2" ;;
    pnpm) echo "/home/installer/.local/share/pnpm/pnpm" ;;
    *) echo "/usr/bin/$2" ;;
    esac
    return 0
  fi
  builtin command "$@"
}
sleep() { echo "sleep $*" >>"$CALLS"; }
curl() {
  echo "curl $*" >>"$CALLS"
  local url="${*: -1}" tries
  tries=$(grep -c -F -- " $url" "$CALLS" || true)
  if [[ "$url" == *"/health" ]]; then
    if ((tries >= ${GO_ANSWERS_AFTER:-1})); then echo -n "${GO_STATUS:-200}"; else echo -n "000"; return 7; fi
  else
    echo -n "${SITE_STATUS:-200}"
  fi
}
`

type serviceHost struct {
	t   *testing.T
	dir string
	env map[string]string
}

func newServiceHost(t *testing.T) *serviceHost {
	t.Helper()
	dir := t.TempDir()
	h := &serviceHost{t: t, dir: dir, env: map[string]string{"ROOT": dir, "CALLS": filepath.Join(dir, "calls")}}
	for _, d := range []string{"home/etc/pm2", "systemd"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

func (h *serviceHost) read(name string) string {
	h.t.Helper()
	b, err := os.ReadFile(filepath.Join(h.dir, name))
	if err != nil {
		h.t.Fatal(err)
	}
	return string(b)
}

func (h *serviceHost) run(function string) (string, int, string) {
	h.t.Helper()
	script := serviceStubs +
		installerAssignment(h.t, "SCRIPTS_DIR") + "\n" + installerAssignment(h.t, "BUILD_ENV_FILE") + "\n" +
		installerFunctions(h.t, "setup_t8k_environment", "configure_systemd_services", "setup_build_watcher",
			"setup_pm2_ecosystem", "wait_for_answer", "check_site_answers") +
		function + "\necho RETURNED\n"
	if err := os.WriteFile(filepath.Join(h.dir, "calls"), nil, 0o644); err != nil {
		h.t.Fatal(err)
	}
	var env []string
	for k, v := range h.env {
		env = append(env, k+"="+v)
	}
	out, code := runBashScript(h.t, h.dir, "services.sh", script, env)
	return out, code, h.read("calls")
}

// The scripts folder is one whose every part is root's, and nothing names the old one.
func TestScriptsFolderIsRootOwnedPath(t *testing.T) {
	if got := installerAssignment(t, "SCRIPTS_DIR"); got != `SCRIPTS_DIR="/usr/local/lib/t8k"` {
		t.Errorf("%s", got)
	}
	for _, name := range []string{"t8k-install.sh", "t8k-concierge.sh", "t8k-upgrade.sh", "t8k-uninstall.sh"} {
		src, err := os.ReadFile(filepath.Join("../scripts", name))
		if err != nil {
			t.Fatal(err)
		}
		wantNone(t, name, string(src), "/home/t8k/scripts", "T8K_HOME/scripts")
	}
	wantAll(t, "setup_directories", installerFunctions(t, "setup_directories"),
		`sudo mkdir -p "$SCRIPTS_DIR"`, `sudo chown root:root "$SCRIPTS_DIR"`, `sudo chmod 755 "$SCRIPTS_DIR"`)
	wantAll(t, "deploy_go_backend", installerFunctions(t, "deploy_go_backend"), `sudo chown -R root:root "$SCRIPTS_DIR"`)
	message, err := os.ReadFile("../../internal/application/services/extend_rebuild.go")
	if err != nil {
		t.Fatal(err)
	}
	wantAll(t, "extend_rebuild.go", string(message), "that /usr/local/lib/t8k/t8k-concierge.sh is current")
	wantNone(t, "extend_rebuild.go", string(message), "/home/t8k/scripts")
	concierge, _ := os.ReadFile("../scripts/t8k-concierge.sh")
	wantAll(t, "concierge", string(concierge), `T8K_SCRIPTS_DIR="${T8K_SCRIPTS_DIR:-/usr/local/lib/t8k}"`,
		`python3 "$T8K_SCRIPTS_DIR/extractTailwindWhitelist.py"`)
}

// Installing a site starts or reloads that site's Astro process and no other.
func TestPm2StartsOnlyThisSite(t *testing.T) {
	h := newServiceHost(t)
	out, code, calls := h.run("setup_pm2_ecosystem")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	wantAll(t, "calls", calls, "sudo -i -u t8k pm2 startOrReload /home/t8k/etc/pm2/ecosystem.config.js --only astro-mysite\n")
	for _, l := range strings.Split(calls, "\n") {
		if strings.Contains(l, "startOrReload") && !strings.HasSuffix(l, " --only astro-mysite") {
			t.Errorf("pm2 is started for every site: %s", l)
		}
	}
}

// The build watcher gets its PATH from a file the installer writes on every install,
// holding the folder of each tool as the installing user has it. .profile gets the
// same PATH, in a block that is replaced and never added to.
func TestBuildEnvironmentWrittenEveryInstall(t *testing.T) {
	h := newServiceHost(t)
	legacy := "# mine\nexport EDITOR=vi\n\n# This file is automatically generated by the TractStack installer.\n" +
		"export PATH=\"/old/go/bin:/usr/bin\"\nexport PM2_HOME=\"/home/t8k/.pm2\"\nalias ll='ls -l'\n"
	if err := os.WriteFile(filepath.Join(h.dir, "home/.profile"), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.dir, "home/etc/t8k-build.env"), []byte("PATH=\"/stale\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for run := 1; run <= 2; run++ {
		if out, code, _ := h.run("setup_t8k_environment"); code != 0 {
			t.Fatalf("run %d: exit %d\n%s", run, code, out)
		}
		env := h.read("home/etc/t8k-build.env")
		m := regexp.MustCompile(`(?m)^PATH="([^"]+)"$`).FindStringSubmatch(env)
		if m == nil {
			t.Fatalf("run %d: no PATH line in the build environment file:\n%s", run, env)
		}
		if !strings.HasPrefix(m[1], "/opt/go/bin:/opt/node-22/bin:/home/installer/.local/share/pnpm:") {
			t.Errorf("run %d: the build PATH does not start with the tool folders: %s", run, m[1])
		}
		wantAll(t, "build environment file", env, "PM2_HOME=\"/home/t8k/.pm2\"\n")
		wantNone(t, "build environment file", env, "/stale", "export ")

		profile := h.read("home/.profile")
		if strings.Count(profile, "# >>> TractStack installer >>>") != 1 || strings.Count(profile, "# <<< TractStack installer <<<") != 1 {
			t.Errorf("run %d: .profile does not hold exactly one installer block:\n%s", run, profile)
		}
		wantAll(t, ".profile", profile, "# mine\nexport EDITOR=vi\n", "alias ll='ls -l'\n", `export PATH="`+m[1]+`"`+"\n", `export PM2_HOME="/home/t8k/.pm2"`+"\n")
		wantNone(t, ".profile", profile, "/old/go/bin", "automatically generated")
		if strings.Count(profile, "export PATH=") != 1 {
			t.Errorf("run %d: .profile sets PATH %d times", run, strings.Count(profile, "export PATH="))
		}
	}
}

// unitSection returns the lines of one section of a unit file.
func unitSection(unit, name string) string {
	start := strings.Index(unit, "["+name+"]\n")
	if start < 0 {
		return ""
	}
	rest := unit[start+len(name)+3:]
	if end := strings.Index(rest, "\n["); end >= 0 {
		rest = rest[:end+1]
	}
	return rest
}

// The Go unit waits between restarts and gives up after ten starts in five minutes.
// The watcher unit loads the build environment file and runs the concierge from the
// root-owned scripts folder; both watcher units are written again on every install.
func TestSystemdUnits(t *testing.T) {
	h := newServiceHost(t)
	old := "[Service]\nEnvironment=PATH=/usr/local/go/bin:/usr/bin:/usr/local/bin:/bin\nExecStart=/home/t8k/scripts/t8k-concierge.sh\n"
	if err := os.WriteFile(filepath.Join(h.dir, "systemd/t8k-build-watcher.service"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code, calls := h.run("configure_systemd_services")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}

	goUnit := h.read("systemd/tractstack-go@.service")
	wantAll(t, "Go unit [Unit]", unitSection(goUnit, "Unit"), "StartLimitIntervalSec=300\n", "StartLimitBurst=10\n")
	wantAll(t, "Go unit [Service]", unitSection(goUnit, "Service"), "Restart=always\n", "RestartSec=5\n",
		"ExecStart=/home/t8k/sites/%i/bin/tractstack-go\n", "User=t8k\n")
	wantNone(t, "Go unit [Service]", unitSection(goUnit, "Service"), "StartLimit")

	watcher := h.read("systemd/t8k-build-watcher.service")
	wantAll(t, "watcher unit", unitSection(watcher, "Service"), "EnvironmentFile=/home/t8k/etc/t8k-build.env\n",
		"ExecStart=/usr/local/lib/t8k/t8k-concierge.sh\n", "User=t8k\n", "Type=oneshot\n")
	wantNone(t, "watcher unit", watcher, "Environment=PATH", "/home/t8k/scripts")
	wantAll(t, "watcher path unit", h.read("systemd/t8k-build-watcher.path"), "PathModified=/home/t8k/state\n", "Unit=t8k-build-watcher.service\n")
	wantAll(t, "calls", calls, "sudo systemctl daemon-reload\n", "sudo systemctl enable t8k-build-watcher.path\n", "sudo systemctl enable tractstack-go@mysite\n")

	// Where the host has it, systemd reads the three units without a complaint about a
	// key or a section. (It also reports files and users this machine lacks; those
	// lines are not about the unit text.)
	if _, err := exec.LookPath("systemd-analyze"); err != nil {
		t.Log("systemd-analyze not available; the units were not parsed by systemd")
		return
	}
	for _, name := range []string{"tractstack-go@.service", "t8k-build-watcher.service", "t8k-build-watcher.path"} {
		verify := name
		if name == "tractstack-go@.service" {
			// A template is verified as an instance of itself.
			verify = "tractstack-go@mysite.service"
			if err := os.WriteFile(filepath.Join(h.dir, "systemd", verify), []byte(goUnit), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		out, _ := exec.Command("systemd-analyze", "verify", "--man=no", filepath.Join(h.dir, "systemd", verify)).CombinedOutput()
		for _, l := range strings.Split(string(out), "\n") {
			if regexp.MustCompile(`Unknown (key|section)|Failed to parse|Invalid|Missing '='`).MatchString(l) {
				t.Errorf("systemd-analyze verify %s: %s", name, l)
			}
		}
	}
}

// The install is complete only when the Go backend and the site answer through the
// domain, with the certificate verified. Each is asked for up to a minute.
func TestInstallEndsOnlyWhenTheSiteAnswers(t *testing.T) {
	health := "https://example.com:10001/health"
	site := "https://example.com/"

	h := newServiceHost(t)
	out, code, calls := h.run("check_site_answers")
	if code != 0 || !strings.Contains(out, "RETURNED") {
		t.Fatalf("both answer: exit %d\n%s", code, out)
	}
	wantAll(t, "calls", calls, "curl -s -o /dev/null -w %{http_code} --connect-timeout 3 --max-time 5 "+health+"\n",
		"curl -s -o /dev/null -w %{http_code} --connect-timeout 3 --max-time 5 "+site+"\n")
	wantNone(t, "calls", calls, "--resolve", "-k", "--insecure", "http://", "sleep")
	wantAll(t, "output", out, "The Go backend answers at "+health+" (HTTP 200)", "The site answers at "+site+" (HTTP 200)")

	// A service that takes a while is waited for.
	h = newServiceHost(t)
	h.env["GO_ANSWERS_AFTER"] = "4"
	out, code, calls = h.run("check_site_answers")
	if code != 0 || strings.Count(calls, " "+health+"\n") != 4 || strings.Count(calls, "sleep 5\n") != 3 {
		t.Errorf("answers at the fourth try: exit %d\n%s\n%s", code, out, calls)
	}

	// The Go backend never answers: twelve tries, then the install fails. The site is
	// still asked, so both are reported.
	h = newServiceHost(t)
	h.env["GO_ANSWERS_AFTER"] = "99"
	out, code, calls = h.run("check_site_answers")
	if code != 1 || strings.Contains(out, "RETURNED") {
		t.Errorf("Go never answers: exit %d, want 1\n%s", code, out)
	}
	if n := strings.Count(calls, " "+health+"\n"); n != 12 {
		t.Errorf("Go was asked %d times, want 12", n)
	}
	wantAll(t, "output", out, "The Go backend does not answer at "+health, "The site answers at "+site,
		"the site does not answer", "journalctl -u tractstack-go@mysite", "pm2 logs astro-mysite", "80, 443 and 10001")

	// What counts as an answer: /health must be 200; the site any status below 500.
	for _, c := range []struct {
		goStatus, siteStatus string
		code                 int
	}{
		{"200", "302", 0}, {"200", "404", 0}, {"200", "502", 1}, {"200", "500", 1}, {"200", "000", 1},
		{"404", "200", 1}, {"502", "200", 1}, {"301", "200", 1},
	} {
		h = newServiceHost(t)
		h.env["GO_STATUS"] = c.goStatus
		h.env["SITE_STATUS"] = c.siteStatus
		if out, code, _ := h.run("check_site_answers"); code != c.code {
			t.Errorf("Go %s, site %s: exit %d, want %d\n%s", c.goStatus, c.siteStatus, code, c.code, out)
		}
	}

	// A standby asks this machine, under the domain's name, so the certificate is still
	// verified.
	h = newServiceHost(t)
	h.env["STANDBY"] = "true"
	out, code, calls = h.run("check_site_answers")
	if code != 0 {
		t.Fatalf("standby: exit %d\n%s", code, out)
	}
	wantAll(t, "standby calls", calls, "--resolve example.com:10001:127.0.0.1 "+health+"\n", "--resolve example.com:443:127.0.0.1 "+site+"\n")
	wantNone(t, "standby calls", calls, "-k", "--insecure", "https://127.0.0.1", "https://localhost")

	// It is the last step before "complete".
	body := installerFunctions(t, "production_install")
	check := strings.Index(body, "\n  check_site_answers\n")
	if check < 0 || check < strings.Index(body, "\n  extract_initial_whitelist\n") || check > strings.Index(body, "installation complete") {
		t.Errorf("production_install does not check that the site answers between its last step and its closing message")
	}
}

// The port-in-use program parses, and it leaves nothing listening: it binds and closes.
func TestPortInUseProgram(t *testing.T) {
	src := installerSource(t)
	start := strings.Index(src, "<<'PORT_PY' || status=$?\n")
	end := strings.Index(src, "\nPORT_PY\n")
	if start < 0 || end < start {
		t.Fatal("no PORT_PY program in t8k-install.sh")
	}
	program := src[start+len("<<'PORT_PY' || status=$?\n") : end+1]
	wantAll(t, "PORT_PY", program, "probe.bind(", "probe.close()", "sys.exit(3)")
	wantNone(t, "PORT_PY", program, ".listen(", "serve_forever", ".accept(")
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	cmd := exec.Command("python3", "-c", "import ast, sys; ast.parse(sys.stdin.read())")
	cmd.Stdin = strings.NewReader(program)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("PORT_PY does not parse: %v\n%s", err, out)
	}
	// Only "address in use" says a port is taken: a python3 that fails some other way
	// must not send the search for a free port round for ever.
	wantAll(t, "port_in_use", installerFunctions(t, "port_in_use"), "  [[ $status -eq 3 ]]\n")
}

// upgradeScriptReport runs the upgrade script's scripts-folder report over a temp
// tree, with git replaced by a stand-in that gives each checkout the commit time in
// its .stamp file. The upgrade script itself is not executed.
func upgradeScriptReport(t *testing.T, home string) string {
	t.Helper()
	upgrade, err := filepath.Abs("../scripts/t8k-upgrade.sh")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/bash\ncat \"$2/.stamp\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := "set -euo pipefail\nsource \"$UPGRADE\"\nSITES=(alpha beta gone)\nreport_scripts_folder\n"
	out, code := runBashScript(t, t.TempDir(), "report.sh", script, []string{"UPGRADE=" + upgrade, "T8K_HOME=" + home,
		"T8K_SCRIPTS_DIR=" + filepath.Join(home, "lib"), "PATH=" + bin + ":" + os.Getenv("PATH")})
	if code != 0 {
		t.Fatalf("report_scripts_folder: exit %d\n%s", code, out)
	}
	return out
}

// The upgrade script says whether the root-owned scripts differ from the newest site
// checkout and prints the one command that refreshes them. It copies nothing itself.
func TestUpgradeReportsScriptsFolder(t *testing.T) {
	home := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		path := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	alpha := filepath.Join(home, "sites/alpha/src/tractstack-go")
	beta := filepath.Join(home, "sites/beta/src/tractstack-go")
	write("sites/alpha/src/tractstack-go/.stamp", "1000\n")
	write("sites/alpha/src/tractstack-go/pkg/scripts/t8k-concierge.sh", "old concierge\n")
	write("sites/beta/src/tractstack-go/.stamp", "2000\n")
	write("sites/beta/src/tractstack-go/pkg/scripts/t8k-concierge.sh", "new concierge\n")
	write("sites/beta/src/tractstack-go/pkg/scripts/t8k-install.sh", "installer\n")
	write("lib/t8k-concierge.sh", "new concierge\n")
	write("lib/t8k-install.sh", "installer\n")

	out := upgradeScriptReport(t, home)
	if !strings.Contains(out, "Scripts in "+filepath.Join(home, "lib")+": the same as "+beta+"/pkg/scripts") {
		t.Errorf("scripts equal to the newest checkout:\n%s", out)
	}
	wantNone(t, "report", out, "sudo cp", alpha)

	// The installed concierge is the older one, and a new script is not installed at all.
	write("lib/t8k-concierge.sh", "old concierge\n")
	write("sites/beta/src/tractstack-go/pkg/scripts/t8k-new.sh", "new script\n")
	out = upgradeScriptReport(t, home)
	wantAll(t, "report", out, "are out of date: t8k-concierge.sh t8k-new.sh\n", "differ from "+beta+"/pkg/scripts\n",
		"    sudo cp "+beta+"/pkg/scripts/* "+filepath.Join(home, "lib")+"/\n")
	if got, _ := os.ReadFile(filepath.Join(home, "lib/t8k-concierge.sh")); string(got) != "old concierge\n" {
		t.Errorf("the upgrade script changed the scripts folder itself")
	}

	// The newest checkout is the one with the latest commit, whatever the site order.
	write("sites/alpha/src/tractstack-go/.stamp", "3000\n")
	out = upgradeScriptReport(t, home)
	wantAll(t, "report", out, "the same as "+alpha+"/pkg/scripts")

	src, _ := os.ReadFile("../scripts/t8k-upgrade.sh")
	wantNone(t, "t8k-upgrade.sh", string(src), "sudo cp \"", "\n  cp ", "\n    cp -r")
	wantAll(t, "t8k-upgrade.sh main", string(src), "  report_scripts_folder\n\n  LATEST_ASTRO_TRACTSTACK=")
}

// uninstallHome is a temp T8K_HOME with one site, its certificate, and what the
// installer sets up for root, all under the temp folder.
func uninstallHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	files := map[string]string{
		"etc/t8k-ports.conf":                                    "mysite=10001,20001\n",
		"sites/mysite/src/tractstack-go/.env":                   "PORT=10001\nSSL_ENABLED=true\nSSL_CERT_PATH=/home/t8k/etc/letsencrypt/live/mysite.example.com/fullchain.pem\nSSL_KEY_PATH=/home/t8k/etc/letsencrypt/live/mysite.example.com/privkey.pem\n",
		"etc/letsencrypt/live/mysite.example.com/fullchain.pem": "CHAIN\n",
		"etc/letsencrypt/live/other.example.com/fullchain.pem":  "OTHER\n",
		"etc-t8k/certs/mysite.example.com/privkey.pem":          "KEY\n",
		"etc-t8k/certs/other.example.com/privkey.pem":           "OTHER KEY\n",
		"etc-t8k/cert-hook.sh":                                  "#!/bin/bash\n",
		"sudoers-t8k":                                           "t8k ALL=(root) NOPASSWD: ...\n",
		"root-acme/account.conf":                                "SAVED_CF_Token='tok-123'\n",
		"calls":                                                 "",
	}
	for rel, content := range files {
		path := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	acme := "#!/bin/bash\necho \"acme.sh $*\" >>\"$CALLS\"\nexit \"${ACME_STATUS:-0}\"\n"
	if err := os.WriteFile(filepath.Join(home, "root-acme/acme.sh"), []byte(acme), 0o755); err != nil {
		t.Fatal(err)
	}
	return home
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// Removing a site ends its certificate: the domain comes off acme.sh's renewal list
// and both copies of the certificate are moved aside with the site. Another site's
// certificate is not touched.
func TestUninstallSiteEndsItsCertificate(t *testing.T) {
	home := uninstallHome(t)
	out, code := runUninstallerFunctions(t, home, "remove_site mysite\n")
	if code != 0 {
		t.Fatalf("remove_site: exit %d\n%s", code, out)
	}
	calls, _ := os.ReadFile(filepath.Join(home, "calls"))
	if want := "acme.sh --home " + filepath.Join(home, "root-acme") + " --remove -d mysite.example.com\n"; string(calls) != want {
		t.Errorf("acme.sh calls %q, want %q", calls, want)
	}
	for _, gone := range []string{"sites/mysite", "etc/letsencrypt/live/mysite.example.com", "etc-t8k/certs/mysite.example.com"} {
		if exists(filepath.Join(home, gone)) {
			t.Errorf("%s is still in place", gone)
		}
	}
	for _, pattern := range []string{"removed/mysite-*/mysite/src", "removed/mysite-*/certificate/live/mysite.example.com/fullchain.pem",
		"removed/mysite-*/certificate/store/mysite.example.com/privkey.pem"} {
		if m, _ := filepath.Glob(filepath.Join(home, pattern)); len(m) != 1 {
			t.Errorf("nothing at %s", pattern)
		}
	}
	for _, kept := range []string{"etc/letsencrypt/live/other.example.com/fullchain.pem", "etc-t8k/certs/other.example.com/privkey.pem", "root-acme/acme.sh", "sudoers-t8k"} {
		if !exists(filepath.Join(home, kept)) {
			t.Errorf("%s was removed with another site", kept)
		}
	}

	// acme.sh refusing (the domain is not on its list) does not stop the removal.
	home = uninstallHome(t)
	out, code = runUninstallerFunctions(t, home, "export ACME_STATUS=1\nremove_site mysite\n")
	if code != 0 || exists(filepath.Join(home, "sites/mysite")) || !strings.Contains(out, "could not take mysite.example.com off its renewal list") {
		t.Errorf("acme.sh fails: exit %d\n%s", code, out)
	}

	// A site with no certificate path in its .env (half-installed): no acme.sh call.
	home = uninstallHome(t)
	os.Remove(filepath.Join(home, "sites/mysite/src/tractstack-go/.env"))
	out, code = runUninstallerFunctions(t, home, "remove_site mysite\n")
	calls, _ = os.ReadFile(filepath.Join(home, "calls"))
	if code != 0 || len(calls) != 0 || !exists(filepath.Join(home, "etc/letsencrypt/live/mysite.example.com")) {
		t.Errorf("no .env: exit %d, calls %q\n%s", code, calls, out)
	}
}

// "all" asks before it removes what the installer set up for root, and the answer is
// no unless it is yes. Root's acme.sh folder holds the Cloudflare token: it is deleted,
// not moved into /home/t8k.
func TestUninstallAllAsksBeforeRootCleanup(t *testing.T) {
	for _, answers := range []string{"n\nn\n", "\n\n", "", "no\nx\n"} {
		home := uninstallHome(t)
		out, code := runUninstallerFunctions(t, home, "offer_root_cleanup <<'ANSWERS'\n"+answers+"ANSWERS\n")
		if code != 0 {
			t.Fatalf("answers %q: exit %d\n%s", answers, code, out)
		}
		for _, kept := range []string{"sudoers-t8k", "root-acme/acme.sh", "root-acme/account.conf", "etc-t8k/cert-hook.sh", "etc-t8k/certs"} {
			if !exists(filepath.Join(home, kept)) {
				t.Errorf("answers %q: %s was removed", answers, kept)
			}
		}
		if calls, _ := os.ReadFile(filepath.Join(home, "calls")); len(calls) != 0 {
			t.Errorf("answers %q: acme.sh was called: %s", answers, calls)
		}
		wantAll(t, "output", out, "Left in place: "+filepath.Join(home, "sudoers-t8k"), "Left in place: "+filepath.Join(home, "root-acme"))
	}

	// Without a terminal to ask (--non-interactive) nothing is asked and nothing removed.
	home := uninstallHome(t)
	out, code := runUninstallerFunctions(t, home, "NON_INTERACTIVE=true\noffer_root_cleanup <<<$'y\\ny'\n")
	if code != 0 || !exists(filepath.Join(home, "sudoers-t8k")) || !exists(filepath.Join(home, "root-acme")) {
		t.Errorf("non-interactive: exit %d\n%s", code, out)
	}

	// Yes to the sudo rights only.
	home = uninstallHome(t)
	runUninstallerFunctions(t, home, "offer_root_cleanup <<<$'y\\nn'\n")
	if exists(filepath.Join(home, "sudoers-t8k")) || !exists(filepath.Join(home, "root-acme/acme.sh")) {
		t.Errorf("yes, no: the sudoers file is still there or acme.sh is gone")
	}
	if m, _ := filepath.Glob(filepath.Join(home, "removed/shared-*/sudoers.d/sudoers-t8k")); len(m) != 1 {
		t.Errorf("the sudoers file was not moved aside")
	}

	// Yes to both.
	home = uninstallHome(t)
	out, code = runUninstallerFunctions(t, home, "offer_root_cleanup <<<$'y\\ny'\n")
	if code != 0 {
		t.Fatalf("yes, yes: exit %d\n%s", code, out)
	}
	calls, _ := os.ReadFile(filepath.Join(home, "calls"))
	if want := "acme.sh --home " + filepath.Join(home, "root-acme") + " --uninstall\n"; string(calls) != want {
		t.Errorf("acme.sh calls %q, want %q", calls, want)
	}
	if exists(filepath.Join(home, "root-acme")) {
		t.Errorf("root's acme.sh folder, with the token, is still there")
	}
	moved, _ := filepath.Glob(filepath.Join(home, "removed", "*", "*", "*"))
	for _, m := range moved {
		if strings.Contains(m, "root-acme") || strings.Contains(m, "account.conf") {
			t.Errorf("the folder holding the token was moved into the t8k home: %s", m)
		}
	}
	for _, pattern := range []string{"removed/shared-*/etc-t8k/cert-hook.sh", "removed/shared-*/etc-t8k/certs"} {
		if m, _ := filepath.Glob(filepath.Join(home, pattern)); len(m) != 1 {
			t.Errorf("nothing at %s", pattern)
		}
	}

	src, _ := os.ReadFile("../scripts/t8k-uninstall.sh")
	wantAll(t, "t8k-uninstall.sh", string(src),
		`pm2 unstartup systemd -u t8k --hp "$T8K_HOME" || true`,
		`SAAS_UNINSTALLER="$T8K_HOME/src/tractstack-saas/pkg/scripts/t8k-saas-uninstall.sh"`,
		"Please run: ${BLUE}sudo ${SAAS_UNINSTALLER}${RESET} first.",
		"Every TractStack site is out of service.")
	wantNone(t, "t8k-uninstall.sh", string(src), "./t8k-saas-uninstall.sh")
	// remove_all ends by offering the cleanup.
	if body := string(src); !strings.Contains(body[strings.Index(body, "remove_all() {"):strings.Index(body, "ask_yes() {")], "\n  offer_root_cleanup\n}") {
		t.Errorf("remove_all does not end by offering the cleanup")
	}
}
