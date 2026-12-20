package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// frontendStubs stand in for sudo for the functions that write a site's two .env files
// and create its frontend. Files written under /home/t8k land under $ROOT/home.
const frontendStubs = `set -euo pipefail
RED='' GREEN='' BLUE='' YELLOW='' WHITE='' RESET=''
INSTALL_TYPE="${INSTALL_TYPE:-prod}"
DOMAIN="${DOMAIN:-example.com}"
SITE_ID="${SITE_ID:-default}"
INCLUDE_EXAMPLES="${INCLUDE_EXAMPLES:-false}"
FRONTEND_PACKAGE_FILE="${FRONTEND_PACKAGE_FILE:-}"
GO_REPO_BRANCH="${GO_REPO_BRANCH:-main}"
SCRIPTS_DIR="/usr/local/lib/t8k"
ALLOCATED_GO_PORT=10000
ALLOCATED_ASTRO_PORT=20000
SETUP_CODE=""

sudo() {
  echo "sudo $*" >>"$CALLS"
  local arg args=()
  for arg in "$@"; do
    args+=("${arg//\/home\/t8k/$ROOT/home}")
  done
  case "$1" in
  -u)
    case "$3" in
    tee | mkdir) "${args[@]:2}" ;;
    esac
    ;;
  cat)
    "${args[@]}"
    ;;
  test)
    case "$3" in
    */tractstack-saas/.env) [[ -n "${SAAS_SECRET:-}" ]] ;;
    */dist) [[ -z "${NO_DIST:-}" ]] ;;
    *) return 1 ;;
    esac
    ;;
  grep)
    echo "PROVISIONING_SECRET=${SAAS_SECRET:-}"
    ;;
  esac
}
python3() { echo "0a1b2c-3d4e5f-a0b1c2-d3e4f5"; }
`

type frontendHost struct {
	t   *testing.T
	dir string
	env map[string]string
}

func newFrontendHost(t *testing.T) *frontendHost {
	t.Helper()
	dir := t.TempDir()
	for _, d := range []string{"home/sites/default/src/tractstack-go", "home/sites/mysite/src/tractstack-go"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return &frontendHost{t: t, dir: dir, env: map[string]string{"ROOT": dir, "CALLS": filepath.Join(dir, "calls")}}
}

func (h *frontendHost) run(function string) (string, int, string) {
	h.t.Helper()
	script := frontendStubs +
		installerFunctions(h.t, "scaffolder_command", "deploy_go_backend", "deploy_astro_frontend", "print_setup_code") +
		function + "\necho \"RETURNED code=${SETUP_CODE}\"\n"
	if err := os.WriteFile(filepath.Join(h.dir, "calls"), nil, 0o644); err != nil {
		h.t.Fatal(err)
	}
	var env []string
	for k, v := range h.env {
		env = append(env, k+"="+v)
	}
	out, code := runBashScript(h.t, h.dir, "frontend.sh", script, env)
	calls, _ := os.ReadFile(filepath.Join(h.dir, "calls"))
	return out, code, string(calls)
}

func (h *frontendHost) read(rel string) string {
	h.t.Helper()
	b, err := os.ReadFile(filepath.Join(h.dir, rel))
	if err != nil {
		h.t.Fatal(err)
	}
	return string(b)
}

// The site's Astro project is created by the scaffolder, from the release it came
// from: unattended, with no build of its own, and with examples only when asked for.
func TestScaffolderCommand(t *testing.T) {
	cases := []struct {
		examples, pkg, want string
	}{
		{"false", "", "pnpm dlx astro-tractstack@latest --yes --no-build\n"},
		{"true", "", "pnpm dlx astro-tractstack@latest --yes --no-build --examples\n"},
		{"false", "/x/site/src/astro-tractstack.tgz", "pnpm dlx '/x/site/src/astro-tractstack.tgz' --yes --no-build --package '/x/site/src/astro-tractstack.tgz'\n"},
		{"true", "/x/a.tgz", "pnpm dlx '/x/a.tgz' --yes --no-build --examples --package '/x/a.tgz'\n"},
	}
	for _, c := range cases {
		h := newFrontendHost(t)
		h.env["INCLUDE_EXAMPLES"] = c.examples
		out, code, _ := h.run(`scaffolder_command "` + c.pkg + `"; exit 0`)
		if code != 0 || out != c.want {
			t.Errorf("examples %s, package %q: %q, want %q", c.examples, c.pkg, out, c.want)
		}
	}
}

// A production site's frontend: the settings are written first, the scaffolder creates
// the project with nothing asked, and there is one build. No "create astro", no git
// repository, no keystroke piped in.
func TestProductionFrontendSteps(t *testing.T) {
	h := newFrontendHost(t)
	h.env["INSTALL_TYPE"] = "dedicated"
	h.env["SITE_ID"] = "mysite"
	out, code, calls := h.run("deploy_astro_frontend")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	env := h.read("home/sites/mysite/src/my-tractstack/.env")
	want := "PRIVATE_GO_BACKEND_PATH=/home/t8k/sites/mysite/t8k-go-server/\nPUBLIC_GO_BACKEND=https://example.com:10000\nPUBLIC_TENANTID=default\nPUBLIC_ENABLE_MULTI_TENANT=false\n"
	if env != want {
		t.Errorf("frontend .env:\n%s\nwant:\n%s", env, want)
	}
	dir := "cd '/home/t8k/sites/mysite/src/my-tractstack' && "
	wantAll(t, "calls", calls,
		"sudo -u t8k mkdir -p /home/t8k/sites/mysite/src/my-tractstack\n",
		"sudo -i -u t8k bash -c "+dir+"pnpm dlx astro-tractstack@latest --yes --no-build\n",
		"sudo -i -u t8k bash -c "+dir+"pnpm build\n")
	if strings.Count(calls, "pnpm build") != 1 || strings.Count(calls, "pnpm dlx") != 1 {
		t.Errorf("not one scaffolder run and one build:\n%s", calls)
	}
	if strings.Index(calls, "tee /home/t8k/sites/mysite/src/my-tractstack/.env") > strings.Index(calls, "pnpm dlx") {
		t.Errorf("the scaffolder runs before the settings are written:\n%s", calls)
	}
	wantNone(t, "calls", calls, "create astro", "npx", "git", "echo 'y'", "--examples", "@latest my-tractstack", "pnpm add")
	wantNone(t, "deploy_astro_frontend", installerFunctions(t, "deploy_astro_frontend"), "/dev/tty", "create astro", "echo 'y'", "--git")

	// Multi-tenant and examples.
	h = newFrontendHost(t)
	h.env["INSTALL_TYPE"] = "multi"
	h.env["INCLUDE_EXAMPLES"] = "true"
	_, _, calls = h.run("deploy_astro_frontend")
	wantAll(t, "multi .env", h.read("home/sites/default/src/my-tractstack/.env"), "PUBLIC_ENABLE_MULTI_TENANT=true\n")
	wantAll(t, "calls", calls, "pnpm dlx astro-tractstack@latest --yes --no-build --examples\n")

	// A build that leaves no dist folder stops the install.
	h = newFrontendHost(t)
	h.env["NO_DIST"] = "yes"
	if out, code, _ := h.run("deploy_astro_frontend"); code != 1 || !strings.Contains(out, "Astro build failed") {
		t.Errorf("no dist: exit %d\n%s", code, out)
	}
}

// Testing phase: the packed package is copied into the site's folder, written there by
// the t8k user, and the scaffolder installs from that copy.
func TestProductionFrontendFromPackedFile(t *testing.T) {
	h := newFrontendHost(t)
	packed := filepath.Join(h.dir, "packed.tgz")
	if err := os.WriteFile(packed, []byte("TGZ BYTES"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.env["FRONTEND_PACKAGE_FILE"] = packed
	out, code, calls := h.run("deploy_astro_frontend")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if got := h.read("home/sites/default/src/astro-tractstack.tgz"); got != "TGZ BYTES" {
		t.Errorf("the copy in the site's folder holds %q", got)
	}
	copyPath := "/home/t8k/sites/default/src/astro-tractstack.tgz"
	wantAll(t, "calls", calls, "sudo -u t8k tee "+copyPath+"\n",
		"pnpm dlx '"+copyPath+"' --yes --no-build --package '"+copyPath+"'\n")
	wantNone(t, "calls", calls, "astro-tractstack@latest", "sudo cp", "sudo chown")
}

// A self-hosted site gets a one-time setup code in its Go .env, printed at the end. A
// site on a SaaS node gets the node's provisioning secret and no code.
func TestInstallerSetupCode(t *testing.T) {
	h := newFrontendHost(t)
	out, code, _ := h.run("deploy_go_backend; print_setup_code")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	env := h.read("home/sites/default/src/tractstack-go/.env")
	wantAll(t, "Go .env", env, "SETUP_CODE=0a1b2c-3d4e5f-a0b1c2-d3e4f5\n", "SSL_ENABLED=true\n")
	wantNone(t, "Go .env", env, "PROVISIONING_SECRET")
	wantAll(t, "output", out, "Setup code: 0a1b2c-3d4e5f-a0b1c2-d3e4f5\n", "https://example.com/storykeep/init", "It works once.",
		"RETURNED code=0a1b2c-3d4e5f-a0b1c2-d3e4f5")
	wantNone(t, "output", out, "setupCode")

	// Dedicated and multi installs with no SaaS on the host are self-hosted too.
	for _, installType := range []string{"dedicated", "multi"} {
		h = newFrontendHost(t)
		h.env["INSTALL_TYPE"] = installType
		site := "default"
		if installType == "dedicated" {
			site = "mysite"
			h.env["SITE_ID"] = site
		}
		out, _, _ = h.run("deploy_go_backend; print_setup_code")
		wantAll(t, installType+" Go .env", h.read("home/sites/"+site+"/src/tractstack-go/.env"), "SETUP_CODE=0a1b2c-3d4e5f-a0b1c2-d3e4f5\n")
		if strings.Contains(out, `send it as "setupCode" in the request body`) != (installType == "multi") {
			t.Errorf("%s: the API hint is shown = %v\n%s", installType, installType != "multi", out)
		}
	}

	// On a SaaS node the node sets tenants up with its secret.
	h = newFrontendHost(t)
	h.env["INSTALL_TYPE"] = "dedicated"
	h.env["SITE_ID"] = "mysite"
	h.env["SAAS_SECRET"] = "node-secret"
	out, code, _ = h.run("deploy_go_backend; print_setup_code")
	if code != 0 {
		t.Fatalf("SaaS node: exit %d\n%s", code, out)
	}
	env = h.read("home/sites/mysite/src/tractstack-go/.env")
	wantAll(t, "SaaS Go .env", env, "PROVISIONING_SECRET=node-secret\n")
	wantNone(t, "SaaS Go .env", env, "SETUP_CODE")
	wantNone(t, "SaaS output", out, "Setup code")
	wantAll(t, "SaaS output", out, "RETURNED code=\n")

	// A --prod install never takes the node's secret, SaaS or not: it is browser set-up.
	h = newFrontendHost(t)
	h.env["SAAS_SECRET"] = "node-secret"
	h.run("deploy_go_backend")
	wantAll(t, "prod Go .env", h.read("home/sites/default/src/tractstack-go/.env"), "SETUP_CODE=")

	// The code is made by python3's secrets module: four groups of six hex digits.
	body := installerFunctions(t, "deploy_go_backend")
	m := regexp.MustCompile(`SETUP_CODE=\$\(python3 -c '([^']+)'\)`).FindStringSubmatch(body)
	if m == nil {
		t.Fatal("deploy_go_backend does not make the code with python3")
	}
	if !strings.Contains(m[1], "secrets.token_hex") {
		t.Errorf("the code is not made with the secrets module: %s", m[1])
	}
	if _, err := exec.LookPath("python3"); err == nil {
		a, _ := exec.Command("python3", "-c", m[1]).Output()
		b, _ := exec.Command("python3", "-c", m[1]).Output()
		if !regexp.MustCompile(`^[0-9a-f]{6}(-[0-9a-f]{6}){3}\n$`).Match(a) || string(a) == string(b) {
			t.Errorf("codes %q and %q: want two different codes of four groups of six hex digits", a, b)
		}
	}
	// It is the last thing the install prints.
	install := installerFunctions(t, "production_install")
	if !strings.HasSuffix(strings.TrimSpace(install), "print_setup_code\n}") {
		t.Errorf("production_install does not end by printing the setup code")
	}
}

// The backend is cloned from the branch the installer names.
func TestBackendClonedFromNamedBranch(t *testing.T) {
	h := newFrontendHost(t)
	h.env["GO_REPO_BRANCH"] = "some-branch"
	_, _, calls := h.run("deploy_go_backend")
	wantAll(t, "calls", calls, "sudo -i -u t8k git clone --branch some-branch https://github.com/AtRiskMedia/tractstack-go.git /home/t8k/sites/default/src/tractstack-go\n")
	wantAll(t, "quick_install", installerFunctions(t, "quick_install"), `git clone --branch "$GO_REPO_BRANCH" https://github.com/AtRiskMedia/tractstack-go.git`)
}

// quickInstall runs the installer's quick_install with git, go, pnpm and python3
// replaced by recorders, in a home that is not /home/<user>. Nothing is cloned, built
// or installed, and stdin is not a terminal.
func quickInstall(t *testing.T, env map[string]string) (home, out string, code int, calls string) {
	t.Helper()
	root := t.TempDir()
	home = filepath.Join(root, "srv", "people", "dev")
	bin := filepath.Join(root, "bin")
	for _, d := range []string{home, bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	stubs := map[string]string{
		"git":     "echo \"git $*\" >>\"$CALLS\"\nmkdir -p tractstack-go\n",
		"go":      "echo \"go $*\" >>\"$CALLS\"\n",
		"pnpm":    "echo \"pnpm $* (in $PWD)\" >>\"$CALLS\"\n",
		"python3": "echo \"python3 $*\" >>\"$CALLS\"\n",
	}
	for name, body := range stubs {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/bash\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script := `set -euo pipefail
RED='' GREEN='' BLUE='' YELLOW='' WHITE='' RESET=''
NON_INTERACTIVE="${NON_INTERACTIVE:-false}"
INCLUDE_EXAMPLES="${INCLUDE_EXAMPLES:-false}"
FRONTEND_PACKAGE_FILE="${FRONTEND_PACKAGE_FILE:-}"
GO_REPO_BRANCH=main
` + installerFunctions(t, "scaffolder_command", "quick_install") + "quick_install </dev/null\necho RETURNED\n"
	callsFile := filepath.Join(root, "calls")
	if err := os.WriteFile(callsFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	vars := []string{"HOME=" + home, "CALLS=" + callsFile, "PATH=" + bin + ":" + os.Getenv("PATH")}
	for k, v := range env {
		vars = append(vars, k+"="+v)
	}
	out, code = runBashScript(t, root, "quick.sh", script, vars)
	b, _ := os.ReadFile(callsFile)
	return home, out, code, string(b)
}

// A quick install goes under the user's own home wherever that is, needs no terminal,
// builds once and includes examples only when asked.
func TestQuickInstall(t *testing.T) {
	home, out, code, calls := quickInstall(t, nil)
	if code != 0 || !strings.Contains(out, "RETURNED") {
		t.Fatalf("exit %d\n%s", code, out)
	}
	site := filepath.Join(home, "t8k", "src", "my-tractstack")
	data := filepath.Join(home, "t8k", "t8k-go-server") + "/"
	env, err := os.ReadFile(filepath.Join(site, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "PRIVATE_GO_BACKEND_PATH=" + data + "\nPUBLIC_GO_BACKEND=http://localhost:8080\nPUBLIC_TENANTID=default\nPUBLIC_ENABLE_MULTI_TENANT=false\n"; string(env) != want {
		t.Errorf("frontend .env:\n%s\nwant:\n%s", env, want)
	}
	goEnv, _ := os.ReadFile(filepath.Join(home, "t8k", "src", "tractstack-go", ".env"))
	if string(goEnv) != "GO_BACKEND_PATH="+data+"\n" {
		t.Errorf("Go .env: %q", goEnv)
	}
	wantAll(t, "calls", calls,
		"git clone --branch main https://github.com/AtRiskMedia/tractstack-go.git\n",
		"pnpm dlx astro-tractstack@latest --yes --no-build (in "+site+")\n",
		"pnpm build (in "+site+")\n",
		"python3 "+filepath.Join(home, "t8k/src/tractstack-go/pkg/scripts/extractTailwindWhitelist.py")+" "+site+"/dist "+data+"config/default/tailwindWhitelist.json")
	if strings.Count(calls, "pnpm build") != 1 || strings.Count(calls, "pnpm ") != 2 {
		t.Errorf("not one scaffolder run and one build:\n%s", calls)
	}
	wantNone(t, "calls", calls, "create astro", "npx", "--examples", "pnpm add")
	wantNone(t, "quick_install", installerFunctions(t, "quick_install"), "/dev/tty", "/home/$USER", "index.astro", "create astro", `echo "y"`)
	wantAll(t, "output", out, "cd "+home+"/t8k/src/tractstack-go && ./tractstack-go")

	// The Docker image's run (--non-interactive) and --examples.
	home, _, code, calls = quickInstall(t, map[string]string{"NON_INTERACTIVE": "true", "INCLUDE_EXAMPLES": "true"})
	goEnv, _ = os.ReadFile(filepath.Join(home, "t8k", "src", "tractstack-go", ".env"))
	if code != 0 || !strings.Contains(string(goEnv), "BIND_ADDRESS=0.0.0.0\n") || !strings.Contains(string(goEnv), "GO_BACKEND_PATH="+home+"/t8k/t8k-go-server/\n") {
		t.Errorf("non-interactive: exit %d, Go .env %q", code, goEnv)
	}
	wantAll(t, "calls", calls, "pnpm dlx astro-tractstack@latest --yes --no-build --examples (in ")

	// An install that is already there is left alone.
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "t8k"), 0o755); err != nil {
		t.Fatal(err)
	}
	// (quickInstall makes its own home; this checks the guard's text only.)
	wantAll(t, "quick_install", installerFunctions(t, "quick_install"), `if [[ -d "$INSTALL_DIR" ]]; then`, `INSTALL_DIR="$HOME/t8k"`)
}

// Testing phase: a quick install copies the packed package beside the site and
// installs from the copy; without the file it stops before it creates anything.
func TestQuickInstallFromPackedFile(t *testing.T) {
	packed := filepath.Join(t.TempDir(), "packed.tgz")
	if err := os.WriteFile(packed, []byte("TGZ"), 0o644); err != nil {
		t.Fatal(err)
	}
	home, out, code, calls := quickInstall(t, map[string]string{"FRONTEND_PACKAGE_FILE": packed})
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	copyPath := filepath.Join(home, "t8k/src/astro-tractstack.tgz")
	if got, _ := os.ReadFile(copyPath); string(got) != "TGZ" {
		t.Errorf("the copy holds %q", got)
	}
	wantAll(t, "calls", calls, "pnpm dlx "+copyPath+" --yes --no-build --package "+copyPath+" (in ")

	home, out, code, calls = quickInstall(t, map[string]string{"FRONTEND_PACKAGE_FILE": packed + ".missing"})
	if code != 1 || !strings.Contains(out, "testing build of the installer") || calls != "" {
		t.Errorf("no packed file: exit %d, calls %q\n%s", code, calls, out)
	}
	if _, err := os.Stat(filepath.Join(home, "t8k")); !os.IsNotExist(err) {
		t.Errorf("a quick install without its packed file created %s/t8k", home)
	}
}

// During the testing phase the installer clones the installer branch and installs the
// frontend from a packed file. Neither value may reach main.
func TestInstallerTestingValuesNotOnMain(t *testing.T) {
	branch := installerAssignment(t, "GO_REPO_BRANCH")
	pkg := installerAssignment(t, "FRONTEND_PACKAGE_FILE")
	release := branch == `GO_REPO_BRANCH="main"` && pkg == `FRONTEND_PACKAGE_FILE=""`
	head, err := os.ReadFile("../../.git/HEAD")
	if err != nil {
		t.Skipf("no .git/HEAD to read the branch from: %v", err)
	}
	onMain := strings.TrimSpace(string(head)) == "ref: refs/heads/main"
	if onMain && !release {
		t.Errorf("on main the installer still holds testing values: %s, %s", branch, pkg)
	}
	if !release {
		t.Logf("testing-phase values in place: %s, %s", branch, pkg)
	}
}

// The Docker bundle holds the same three files as the folder it is in.
func TestDockerBundleIsCurrent(t *testing.T) {
	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("tar not available")
	}
	dir := t.TempDir()
	if out, err := exec.Command("tar", "-xzf", "../docker/t8k-docker.tar.gz", "-C", dir).CombinedOutput(); err != nil {
		t.Fatalf("unpacking the bundle: %v\n%s", err, out)
	}
	names, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(names) != 3 {
		t.Errorf("the bundle holds %d files, want Dockerfile, entrypoint.sh and README.md", len(names))
	}
	for _, name := range []string{"Dockerfile", "entrypoint.sh", "README.md"} {
		packed, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Errorf("the bundle has no %s", name)
			continue
		}
		current, err := os.ReadFile(filepath.Join("../docker", name))
		if err != nil {
			t.Fatal(err)
		}
		if string(packed) != string(current) {
			t.Errorf("the %s in t8k-docker.tar.gz is not pkg/docker/%s: pack the bundle again", name, name)
		}
	}
}

// The Docker image runs on a Node.js the frontend accepts, and takes bs4 from Debian.
func TestDockerfileNodeAndPython(t *testing.T) {
	docker, err := os.ReadFile("../docker/Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`https://deb\.nodesource\.com/setup_([0-9]+)\.x`).FindStringSubmatch(string(docker))
	if m == nil {
		t.Fatal("the Dockerfile installs no Node.js")
	}
	need := regexp.MustCompile(`^[0-9]+`).FindString(requiredVersion(t, "REQUIRED_NODE_VERSION"))
	have, _ := strconv.Atoi(m[1])
	want, _ := strconv.Atoi(need)
	// The required version is a late release of its line, so the image takes a newer line.
	if have <= want {
		t.Errorf("the Dockerfile installs Node %s.x; the frontend needs %s or newer", m[1], requiredVersion(t, "REQUIRED_NODE_VERSION"))
	}
	wantAll(t, "Dockerfile", string(docker), "FROM debian:trixie-slim\n", "python3-bs4")
	wantNone(t, "Dockerfile", string(docker), "pip3 install", "bullseye", "setup_20.x")
}

// The Docker image installs the Go version go.mod needs.
func TestDockerfileGoVersion(t *testing.T) {
	docker, err := os.ReadFile("../docker/Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`https://go\.dev/dl/go([0-9.]+)\.linux-amd64\.tar\.gz`).FindStringSubmatch(string(docker))
	if m == nil {
		t.Fatal("the Dockerfile downloads no Go")
	}
	if want := requiredVersion(t, "REQUIRED_GO_VERSION"); m[1] != want {
		t.Errorf("the Dockerfile installs Go %s, go.mod needs %s", m[1], want)
	}
}

// The concierge runs no git in a site's frontend folder.
func TestConciergeRunsNoGitInFrontend(t *testing.T) {
	src, err := os.ReadFile("../scripts/t8k-concierge.sh")
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(src), "build_astro_frontend() {")
	end := strings.Index(string(src)[start:], "\n}\n")
	if start < 0 || end < 0 {
		t.Fatal("no build_astro_frontend in the concierge")
	}
	for _, l := range strings.Split(string(src)[start:start+end], "\n") {
		if code := strings.TrimSpace(l); !strings.HasPrefix(code, "#") && regexp.MustCompile(`\bgit\b`).MatchString(code) {
			t.Errorf("build_astro_frontend runs git: %s", code)
		}
	}
}

// A testing build without its packed file stops in the preflight.
func TestPreflightTestingPackage(t *testing.T) {
	h := newPreflightHost(t)
	h.env["FRONTEND_PACKAGE_FILE"] = "/opt/t8k-test/astro-tractstack.tgz"
	out, code, _ := h.run("preflight_production")
	if code != 1 || !strings.Contains(out, "it installs the frontend from /opt/t8k-test/astro-tractstack.tgz, which is not there") || !strings.Contains(out, "(1 found)") {
		t.Errorf("packed file missing: exit %d\n%s", code, out)
	}
	h.env["EXISTING"] += " /opt/t8k-test/astro-tractstack.tgz"
	if out, code, _ := h.run("preflight_production"); code != 0 {
		t.Errorf("packed file present: exit %d\n%s", code, out)
	}
}
