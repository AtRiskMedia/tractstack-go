package scriptstest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// prepareStubs replace, after preflightStubs, what the preparation of a clean server
// calls: nothing is installed and nothing is fetched. sudo and curl write what they were
// asked to CALLS; FAIL names a word that makes the sudo call holding it fail.
const prepareStubs = `
NON_INTERACTIVE="${NON_INTERACTIVE:-false}"
PREPARED_SERVER=false
sudo() {
  echo "sudo $*" >>"$CALLS"
  if [[ -n "${FAIL:-}" && " $* " == *" ${FAIL} "* ]]; then
    return 1
  fi
}
curl() {
  echo "curl $*" >>"$CALLS"
  [[ "${DOWNLOADS:-ok}" == ok ]] && : >"$3"
}
dpkg() { echo "${ARCH:-amd64}"; }
mktemp() { mkdir -p "$WORK" && echo "$WORK"; }
`

// prepare runs prepare_debian_server on the pretend host, then the lines of after. The
// answer is what the person types at the question; "none" fails the test if it is asked.
func (h *preflightHost) prepare(answer, after string) (string, int, string) {
	h.t.Helper()
	h.env["WORK"] = filepath.Join(h.dir, "work")
	ask := `ask_at_terminal() { echo "ASKED: $1" >&2; echo "` + answer + `"; }`
	if answer == "none" {
		ask = `ask_at_terminal() { echo "ASKED WITHOUT A TERMINAL" >&2; exit 97; }`
	}
	return h.run(prepareStubs + installerAssignment(h.t, "NODE_INSTALL_LINE") + "\n" +
		installerFunctions(h.t, "prepare_failed", "prepare_debian_server") + ask + "\nprepare_debian_server\n" + after)
}

// everyTool is every command the preparation looks for.
const everyTool = "git curl tar openssl crontab dig cc gcc python3 go node pnpm"

// On a clean Debian 13 the installer installs every missing tool, in an order in which
// each step has what it needs, and the preflight that follows then judges the server.
func TestPrepareCleanDebian13(t *testing.T) {
	h := newPreflightHost(t)
	goVersion := requiredVersion(t, "REQUIRED_GO_VERSION")
	work := filepath.Join(h.dir, "work")
	h.env["MISSING"] = everyTool
	h.env["NGINX"] = filepath.Join(h.dir, "no-nginx")
	out, code, calls := h.prepare("y", `echo "prepared=$PREPARED_SERVER"`)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	want := "sudo apt-get update\n" +
		"sudo env DEBIAN_FRONTEND=noninteractive apt-get install -y git curl ca-certificates tar openssl cron bind9-dnsutils build-essential python3 python3-bs4 nginx\n" +
		"curl -fsSL -o " + work + "/go.tar.gz https://go.dev/dl/go" + goVersion + ".linux-amd64.tar.gz\n" +
		"sudo rm -rf /usr/local/go\n" +
		"sudo tar -C /usr/local -xzf " + work + "/go.tar.gz\n" +
		"sudo ln -sf /usr/local/go/bin/go /usr/local/go/bin/gofmt /usr/local/bin/\n" +
		"curl -fsSL -o " + work + "/nodesource.sh https://deb.nodesource.com/setup_26.x\n" +
		"sudo bash " + work + "/nodesource.sh\n" +
		"sudo env DEBIAN_FRONTEND=noninteractive apt-get install -y nodejs\n" +
		"sudo npm install -g pnpm@latest\n"
	if calls != want {
		t.Errorf("calls:\n%s\nwant:\n%s", calls, want)
	}
	wantAll(t, "output", out, "Debian packages: git curl ca-certificates tar openssl cron bind9-dnsutils build-essential python3 python3-bs4 nginx\n",
		"Go "+goVersion+", from https://go.dev/dl/", "Node.js 26, from NodeSource", "pnpm, the latest release", "prepared=true\n")
	if exists(work) {
		t.Errorf("the downloads were left in %s", work)
	}

	h.env["ARCH"] = "arm64"
	_, _, calls = h.prepare("y", "")
	wantAll(t, "arm64 calls", calls, "https://go.dev/dl/go"+goVersion+".linux-arm64.tar.gz\n")
}

// A server that has everything is not touched and not asked, and neither is any system
// other than Debian 13, where the preflight reports what is missing.
func TestPrepareLeavesAReadyOrForeignServerAlone(t *testing.T) {
	h := newPreflightHost(t)
	out, code, calls := h.prepare("none", `echo "prepared=$PREPARED_SERVER"`)
	if code != 0 || calls != "python3 -c import bs4\n" || out != "prepared=false\nRETURNED go= astro=\n" {
		t.Errorf("ready server: exit %d, calls %q\n%s", code, calls, out)
	}

	for name, release := range map[string]string{
		"Debian 12": "ID=debian\nVERSION_ID=\"12\"\n",
		"Ubuntu":    "ID=ubuntu\nID_LIKE=debian\nVERSION_ID=\"13\"\n",
		"Fedora":    "ID=fedora\nVERSION_ID=\"13\"\n",
		"unknown":   "",
	} {
		h := newPreflightHost(t)
		h.write("os-release", release, 0o644)
		h.env["MISSING"] = everyTool
		out, code, calls := h.prepare("none", "")
		if code != 0 || calls != "" || strings.Contains(out, "install") {
			t.Errorf("%s: exit %d, calls %q\n%s", name, code, calls, out)
		}
	}
}

// Only what is missing or too old is installed: a tool the server has in a new enough
// version is left alone.
func TestPrepareInstallsOnlyWhatIsMissing(t *testing.T) {
	cases := []struct {
		name     string
		env      map[string]string
		wants    []string
		wantsNot []string
	}{
		{"Debian's own Go and Node.js, too old", map[string]string{"GO_VERSION": "1.24.4", "NODE_VERSION": "20.19.2", "MISSING": "pnpm"},
			[]string{"sudo rm -rf /usr/local/go\n", "sudo bash ", "apt-get install -y nodejs\n", "npm install -g pnpm@latest\n"}, []string{"apt-get update"}},
		{"only pnpm", map[string]string{"MISSING": "pnpm"},
			[]string{"sudo npm install -g pnpm@latest\n"}, []string{"apt-get", "go.dev", "nodesource"}},
		{"only the bs4 module", map[string]string{"BS4": "no"},
			[]string{"apt-get install -y python3-bs4\n"}, []string{"go.dev", "nodesource", "npm", " python3 "}},
		{"only a C compiler and cron", map[string]string{"MISSING": "cc gcc crontab"},
			[]string{"apt-get install -y cron build-essential\n"}, []string{"go.dev", "nodesource", "npm"}},
		{"gcc without cc is a compiler", map[string]string{"MISSING": "cc pnpm"},
			[]string{"npm install -g pnpm@latest\n"}, []string{"build-essential"}},
	}
	for _, c := range cases {
		h := newPreflightHost(t)
		for k, v := range c.env {
			h.env[k] = v
		}
		out, code, calls := h.prepare("y", "")
		if code != 0 {
			t.Errorf("%s: exit %d\n%s", c.name, code, out)
		}
		wantAll(t, c.name, calls, c.wants...)
		wantNone(t, c.name, calls, c.wantsNot...)
	}
}

// With a person at the terminal the installer says what it would install and asks; only
// yes installs. After a no the preflight reports the missing tools and nothing changed.
func TestPrepareAsksFirst(t *testing.T) {
	for answer, installs := range map[string]bool{"y": true, "Y": true, "yes": true, "": false, "n": false, "no": false, "yep": false, "maybe": false} {
		h := newPreflightHost(t)
		h.env["MISSING"] = "pnpm go"
		out, code, calls := h.prepare(answer, `echo "prepared=$PREPARED_SERVER"`)
		if code != 0 || !strings.Contains(out, "ASKED: Install these now? [y/N]: ") {
			t.Fatalf("answer %q: exit %d\n%s", answer, code, out)
		}
		if got := strings.Contains(calls, "sudo "); got != installs {
			t.Errorf("answer %q: installed %v, want %v\n%s", answer, got, installs, calls)
		}
		if installs != strings.Contains(out, "prepared=true") || installs == strings.Contains(out, "Nothing was installed.") {
			t.Errorf("answer %q:\n%s", answer, out)
		}
		// The question comes after the list of what would be installed.
		if list, ask := strings.Index(out, "pnpm, the latest release"), strings.Index(out, "ASKED"); list < 0 || list > ask {
			t.Errorf("answer %q: asked before saying what would be installed\n%s", answer, out)
		}
	}

	h := newPreflightHost(t)
	h.env["MISSING"] = "pnpm"
	out, code, _ := h.prepare("n", "preflight_production\n")
	if code != 1 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	wantAll(t, "after no", out, "pnpm is not installed", "Nothing was created or changed on this host.")
}

// With --non-interactive nobody can be asked, so nothing is installed: the installer
// lists what is missing, and the preflight then stops the run with nothing changed.
func TestPrepareNeverInstallsUnasked(t *testing.T) {
	h := newPreflightHost(t)
	h.env["MISSING"] = everyTool
	h.env["NGINX"] = filepath.Join(h.dir, "no-nginx")
	h.env["NON_INTERACTIVE"] = "true"
	out, code, calls := h.prepare("none", `echo "prepared=$PREPARED_SERVER"`+"\npreflight_production\n")
	if code != 1 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	wantNone(t, "calls", calls, "apt-get", "curl", "npm", "tar", "nodesource", "sudo bash", "rm -rf")
	wantAll(t, "output", out, "Debian packages: git curl", "With --non-interactive the installer installs none of it.",
		"prepared=false\n", "Go is not installed", "pnpm is not installed", "Nothing was created or changed on this host.")
}

// A quick install is prepared too, by the same question, without the packages only a
// production install needs. It uses sudo for nothing else, so a user without sudo is
// told so and nothing is installed; and never without a person to ask.
func TestPrepareQuickInstall(t *testing.T) {
	goVersion := requiredVersion(t, "REQUIRED_GO_VERSION")
	h := newPreflightHost(t)
	h.env["INSTALL_TYPE"] = "quick"
	h.env["MISSING"] = everyTool
	h.env["NGINX"] = filepath.Join(h.dir, "no-nginx")
	work := filepath.Join(h.dir, "work")
	out, code, calls := h.prepare("y", `echo "prepared=$PREPARED_SERVER"`)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	want := "sudo -v\n" +
		"sudo apt-get update\n" +
		"sudo env DEBIAN_FRONTEND=noninteractive apt-get install -y git curl ca-certificates tar build-essential python3 python3-bs4\n" +
		"curl -fsSL -o " + work + "/go.tar.gz https://go.dev/dl/go" + goVersion + ".linux-amd64.tar.gz\n" +
		"sudo rm -rf /usr/local/go\n" +
		"sudo tar -C /usr/local -xzf " + work + "/go.tar.gz\n" +
		"sudo ln -sf /usr/local/go/bin/go /usr/local/go/bin/gofmt /usr/local/bin/\n" +
		"curl -fsSL -o " + work + "/nodesource.sh https://deb.nodesource.com/setup_26.x\n" +
		"sudo bash " + work + "/nodesource.sh\n" +
		"sudo env DEBIAN_FRONTEND=noninteractive apt-get install -y nodejs\n" +
		"sudo npm install -g pnpm@latest\n"
	if calls != want {
		t.Errorf("calls:\n%s\nwant:\n%s", calls, want)
	}
	wantAll(t, "output", out, "prepared=true\n")
	wantNone(t, "output", out, "nginx", "openssl", "cron", "bind9-dnsutils", "production")

	// It installs nothing a quick install does not rely on: with Go and Node.js there,
	// no curl and no tar, which only fetch and unpack those two.
	h = newPreflightHost(t)
	h.env["INSTALL_TYPE"] = "quick"
	h.env["MISSING"] = "curl tar openssl crontab pnpm git"
	h.env["NGINX"] = filepath.Join(h.dir, "no-nginx")
	_, _, calls = h.prepare("y", "")
	if calls != "python3 -c import bs4\nsudo -v\nsudo apt-get update\nsudo env DEBIAN_FRONTEND=noninteractive apt-get install -y git\nsudo npm install -g pnpm@latest\n" {
		t.Errorf("quick with Go and Node.js present:\n%s", calls)
	}
	// A production install on the same server needs all of them itself.
	h = newPreflightHost(t)
	h.env["MISSING"] = "curl tar openssl crontab pnpm git"
	h.env["NGINX"] = filepath.Join(h.dir, "no-nginx")
	_, _, calls = h.prepare("y", "")
	wantAll(t, "production", calls, "apt-get install -y git curl ca-certificates tar openssl cron nginx\n")

	// No sudo: told so, not asked, nothing installed.
	h = newPreflightHost(t)
	h.env["INSTALL_TYPE"] = "quick"
	h.env["MISSING"] = "pnpm go"
	h.env["FAIL"] = "-v"
	out, code, calls = h.prepare("none", `echo "prepared=$PREPARED_SERVER"`)
	if code != 0 || calls != "python3 -c import bs4\nsudo -v\n" {
		t.Errorf("no sudo: exit %d, calls %q\n%s", code, calls, out)
	}
	wantAll(t, "no sudo", out, "Installing it needs sudo, which ", "prepared=false\n")

	// Nobody to ask (the Docker image's run): nothing installed, sudo not even tried.
	h = newPreflightHost(t)
	h.env["INSTALL_TYPE"] = "quick"
	h.env["MISSING"] = "pnpm go"
	h.env["NON_INTERACTIVE"] = "true"
	out, code, calls = h.prepare("none", `echo "prepared=$PREPARED_SERVER"`)
	if code != 0 || strings.Contains(calls, "sudo") || !strings.Contains(out, "installs none of it") {
		t.Errorf("non-interactive: exit %d, calls %q\n%s", code, calls, out)
	}

	// A production install asks sudo nothing here: it made sure of it before.
	h = newPreflightHost(t)
	h.env["MISSING"] = "pnpm"
	if _, _, calls := h.prepare("y", ""); strings.Contains(calls, "sudo -v") {
		t.Errorf("a production install checked sudo again:\n%s", calls)
	}
}

// A step that fails stops the run there, says which step, and installs nothing after it.
func TestPrepareStopsAtAFailedStep(t *testing.T) {
	cases := []struct {
		name, fail, downloads, arch string
		message                     string
		never                       []string
	}{
		{"apt-get update", "update", "ok", "amd64", "apt-get update failed", []string{"install", "go.dev", "npm"}},
		{"the packages", "git", "ok", "amd64", "apt-get could not install: git curl", []string{"go.dev", "npm"}},
		{"the Go download", "", "fail", "amd64", "could not be downloaded from go.dev", []string{"rm -rf", "sudo tar", "nodesource", "npm"}},
		{"unpacking Go", "-C", "ok", "amd64", "Go could not be unpacked", []string{"ln -sf", "nodesource", "npm"}},
		{"NodeSource's script", "bash", "ok", "amd64", "NodeSource's set-up script failed", []string{"nodejs", "npm"}},
		{"nodejs", "nodejs", "ok", "amd64", "apt-get could not install nodejs", []string{"npm"}},
		{"pnpm", "npm", "ok", "amd64", "npm could not install pnpm", nil},
		{"an architecture with no Go download here", "", "ok", "riscv64", "no Go download for the architecture 'riscv64'", []string{"sudo", "curl"}},
	}
	for _, c := range cases {
		h := newPreflightHost(t)
		h.env["MISSING"] = everyTool
		h.env["NGINX"] = filepath.Join(h.dir, "no-nginx")
		h.env["FAIL"], h.env["DOWNLOADS"], h.env["ARCH"] = c.fail, c.downloads, c.arch
		out, code, calls := h.prepare("y", "echo WENT ON\n")
		if code != 1 || strings.Contains(out, "WENT ON") {
			t.Errorf("%s: exit %d\n%s", c.name, code, out)
		}
		wantAll(t, c.name, out, "Preparing this server stopped: ", c.message, "No site was created.")
		wantNone(t, c.name, calls, c.never...)
	}
}

// When the preflight still finds a fault after the installer has installed tools, it
// does not claim that nothing changed.
func TestPreflightAfterPreparationSaysWhatStays(t *testing.T) {
	h := newPreflightHost(t)
	h.env["MISSING"] = "pnpm"
	// The stand-in for command still reports pnpm missing after the stand-in install.
	out, code, _ := h.prepare("y", "preflight_production\n")
	if code != 1 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	wantAll(t, "output", out, "pnpm is not installed", "No site was created. What the installer installed to prepare this server stays.")
	wantNone(t, "output", out, "Nothing was created or changed")
	if _, err := os.Stat(filepath.Join(h.dir, "work")); !os.IsNotExist(err) {
		t.Errorf("the work folder is still there")
	}
}
