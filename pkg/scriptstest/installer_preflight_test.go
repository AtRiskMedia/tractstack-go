package scriptstest

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// preflightStubs stand in for every command the preflight and the t8k tool check call.
// Each is driven by the environment and writes what it was asked to CALLS. No listener
// is started and nothing is fetched: python3 and curl are stand-ins too.
const preflightStubs = `set -euo pipefail
RED='' GREEN='' BLUE='' YELLOW='' WHITE='' RESET=''
INSTALL_TYPE="${INSTALL_TYPE:-prod}"
DOMAIN="${DOMAIN-example.com}"
SITE_ID="${SITE_ID:-default}"
STANDBY="${STANDBY:-false}"
CHALLENGE_DOMAIN="${CHALLENGE_DOMAIN:-}"
SERVER_ENV_FILE="${SERVER_ENV:-/no/such/server.env}"
read -ra REDIRECT_DOMAINS <<<"${REDIRECTS:-}"
PACKAGE_MANAGER=apt
OS=debian
ALLOCATED_GO_PORT=""
ALLOCATED_ASTRO_PORT=""
PORTS_CONFIG_FILE="/home/t8k/etc/t8k-ports.conf"
OS_RELEASE_FILE="$OS_RELEASE"
CLOUDFLARE_SECRETS_FILE="$SECRETS"
NGINX_BINARY="$NGINX"
SCRIPTS_DIR="/usr/local/lib/t8k"
FRONTEND_PACKAGE_FILE="${FRONTEND_PACKAGE_FILE:-}"
CERT_STORE="/etc/t8k/certs"

command() {
  if [[ "${1:-}" == "-v" ]]; then
    if [[ " ${MISSING:-} " == *" $2 "* ]]; then
      return 1
    fi
    if [[ " ${HOME_TOOLS:-} " == *" $2 "* ]]; then
      echo "/home/installer/.local/bin/$2"
    else
      echo "/opt/tools/bin/$2"
    fi
    return 0
  fi
  builtin command "$@"
}
systemctl() { echo "systemd ${SYSTEMD_VERSION:-257} (257.13-1~deb13u1)"; }
go() { echo "go version go${GO_VERSION} linux/amd64"; }
node() { echo "v${NODE_VERSION}"; }
python3() {
  if [[ "${1:-}" == "-c" ]]; then
    echo "python3 -c $2" >>"$CALLS"
    [[ "${BS4:-yes}" == yes ]]
    return
  fi
  local script
  script=$(cat)
  if [[ "$script" == *getaddrinfo* ]]; then
    echo "resolve $2" >>"$CALLS"
    if [[ -f "$RESOLVE/$2" ]]; then
      cat "$RESOLVE/$2"
      return 0
    fi
    return 1
  fi
  if [[ "$script" == *probe.bind* ]]; then
    # The port-in-use test: 3 means something listens there.
    echo "bind $2" >>"$CALLS"
    if [[ " ${PORTS_BUSY:-} " == *" $2 "* ]]; then
      return 3
    fi
    return 0
  fi
  if [[ "$script" == *serve_forever* ]]; then
    echo "listen $2" >>"$CALLS"
    echo "${LISTENER-listening 0123456789abcdef0123456789abcdef 4242}"
    return 0
  fi
  echo "unexpected python3 $*" >&2
  return 99
}
curl() {
  echo "curl $*" >>"$CALLS"
  local family="$1" url="${*: -1}"
  local host="${url#http://}"
  host="${host%%:*}"
  if [[ " ${UNREACHABLE:-} " == *" ${family}${host} "* ]]; then
    return 7
  fi
  if [[ -n "${WRONG_BODY:-}" ]]; then
    echo "<html>some other server</html>"
    return 0
  fi
  echo "${url##*/}"
}
sudo() {
  echo "sudo $*" >>"$CALLS"
  case "$1" in
  test)
    [[ " ${EXISTING:-} " == *" $3 "* ]]
    ;;
  cat)
    printf '%s\n' "${PORTS:-}"
    ;;
  grep)
    grep "${@:2}"
    ;;
  -i)
    # sudo -i -u t8k bash -c "command -v <tool>"
    [[ " ${T8K_MISSING:-} " != *" ${6##* } "* ]]
    ;;
  -u)
    # sudo -u t8k python3 -c "import bs4"
    [[ "${T8K_BS4:-yes}" == yes ]]
    ;;
  *)
    echo "unexpected sudo $*" >&2
    return 99
    ;;
  esac
}
kill() { echo "kill $*" >>"$CALLS"; }
`

// preflightFunctions are the installer functions the preflight tests run, as written.
var preflightFunctions = []string{
	"show_install_instructions", "installed_go_version", "installed_node_version",
	"version_at_least", "valid_hostname", "compute_ports", "port_in_use", "preflight_fail", "preflight_os",
	"preflight_tools", "preflight_existing_site", "cloudflare_secrets_usable",
	"preflight_certificate", "resolve_name", "probe_listener", "probe_name",
	"preflight_probe", "preflight_production", "check_service_user_tools",
	"certificate_order", "certificate_name", "certificate_is_held", "certificate_holds",
	"redirect_names_fault", "name_points_here", "preflight_names",
	"server_challenge_domain", "challenge_domain_fault", "name_challenge",
}

// preflightOverrides stand in for the three things of the names check that ask root or
// Cloudflare: the names a held certificate has ($SANS, one per line), the other sites of
// the server ($SITES_NAMES, in sites_names' lines), and the zone the token sees for a
// name (every name has one, but those in $NO_ZONE).
const preflightOverrides = `certificate_sans() { if [[ -n "${SANS:-}" ]]; then cat "$SANS"; fi; }
sites_names() { if [[ -n "${SITES_NAMES:-}" ]]; then cat "$SITES_NAMES"; fi; }
cloudflare_zone_of() {
  echo "zone $1" >>"$CALLS"
  if [[ " ${NO_ZONE:-} " != *" $1 "* ]]; then echo "$1"; fi
}
# What _acme-challenge.<name> is a CNAME to: $RECORDS holds "<name>=<target>" words; with
# $NO_RESOLVER no public resolver answers.
challenge_record_of() {
  echo "record $1" >>"$CALLS"
  if [[ -n "${NO_RESOLVER:-}" ]]; then return 3; fi
  local word
  for word in ${RECORDS:-}; do
    if [[ "${word%%=*}" == "$1" ]]; then echo "${word#*=}"; fi
  done
}
`

// probeToken is the string the stand-in listener serves.
const probeToken = "0123456789abcdef0123456789abcdef"

// preflightHost is a pretend host for the preflight: a Debian that has every tool, a
// usable Cloudflare file, no site, and example.com resolving to a public address that
// reaches it. Each test changes what it is about.
type preflightHost struct {
	t   *testing.T
	dir string
	env map[string]string
}

func requiredVersion(t *testing.T, name string) string {
	t.Helper()
	m := regexp.MustCompile(`="([0-9.]+)"$`).FindStringSubmatch(installerAssignment(t, name))
	if m == nil {
		t.Fatalf("%s holds no version", name)
	}
	return m[1]
}

func newPreflightHost(t *testing.T) *preflightHost {
	t.Helper()
	dir := t.TempDir()
	h := &preflightHost{t: t, dir: dir, env: map[string]string{}}
	h.write("os-release", "PRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\nVERSION_ID=\"13\"\nID=debian\n", 0o644)
	h.write("cloudflare.ini", "dns_cloudflare_api_token = abc123\n", 0o600)
	h.write("nginx", "#!/bin/sh\n", 0o755)
	h.write("calls", "", 0o644)
	if err := os.MkdirAll(filepath.Join(dir, "resolve"), 0o755); err != nil {
		t.Fatal(err)
	}
	h.resolve("example.com", "v4 203.0.113.10\n")
	h.env["OS_RELEASE"] = filepath.Join(dir, "os-release")
	h.env["SECRETS"] = filepath.Join(dir, "cloudflare.ini")
	h.env["NGINX"] = filepath.Join(dir, "nginx")
	h.env["CALLS"] = filepath.Join(dir, "calls")
	h.env["RESOLVE"] = filepath.Join(dir, "resolve")
	h.env["EXISTING"] = h.env["SECRETS"]
	h.env["GO_VERSION"] = requiredVersion(t, "REQUIRED_GO_VERSION")
	h.env["NODE_VERSION"] = requiredVersion(t, "REQUIRED_NODE_VERSION")
	return h
}

func (h *preflightHost) write(name, content string, mode os.FileMode) {
	h.t.Helper()
	if err := os.WriteFile(filepath.Join(h.dir, name), []byte(content), mode); err != nil {
		h.t.Fatal(err)
	}
}

// resolve sets what a name resolves to, in the lines resolve_name prints.
func (h *preflightHost) resolve(name, lines string) {
	h.write(filepath.Join("resolve", name), lines, 0o644)
}

// run runs one installer function on the pretend host. It returns the output, the exit
// code and the calls the stand-ins recorded.
func (h *preflightHost) run(function string) (string, int, string) {
	h.t.Helper()
	script := preflightStubs +
		installerAssignment(h.t, "REQUIRED_GO_VERSION") + "\n" +
		installerAssignment(h.t, "REQUIRED_NODE_VERSION") + "\n" +
		installerAssignment(h.t, "REQUIRED_SYSTEMD_VERSION") + "\n" +
		installerFunctions(h.t, preflightFunctions...) + preflightOverrides +
		function + "\necho \"RETURNED go=${ALLOCATED_GO_PORT} astro=${ALLOCATED_ASTRO_PORT}\"\n"
	h.write("calls", "", 0o644)
	var env []string
	for k, v := range h.env {
		env = append(env, k+"="+v)
	}
	out, code := runBashScript(h.t, h.dir, "preflight.sh", script, env)
	calls, err := os.ReadFile(filepath.Join(h.dir, "calls"))
	if err != nil {
		h.t.Fatal(err)
	}
	return out, code, string(calls)
}

func wantAll(t *testing.T, what, text string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(text, w) {
			t.Errorf("%s lacks %q:\n%s", what, w, text)
		}
	}
}

func wantNone(t *testing.T, what, text string, unwanted ...string) {
	t.Helper()
	for _, u := range unwanted {
		if strings.Contains(text, u) {
			t.Errorf("%s has %q:\n%s", what, u, text)
		}
	}
}

// A ready Debian host passes, with no note, and the preflight changes nothing: through
// sudo it only tests for files, reads the ports file and reads the Cloudflare file.
func TestPreflightPassesAndChangesNothing(t *testing.T) {
	h := newPreflightHost(t)
	out, code, calls := h.run("preflight_production")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	wantAll(t, "output", out, "This host is ready for a production install", "RETURNED go=10000")
	wantNone(t, "output", out, "Note:", "❌")
	for _, call := range strings.Split(strings.TrimSpace(calls), "\n") {
		if !strings.HasPrefix(call, "sudo ") {
			continue
		}
		if !regexp.MustCompile(`^sudo (test -[df] |cat |grep -Eq )`).MatchString(call) {
			t.Errorf("the preflight ran %q", call)
		}
	}
	wantAll(t, "calls", calls,
		"sudo test -d /home/t8k/sites/default\n",
		"listen 10000\n",
		"curl -4 -s --connect-timeout 5 --max-time 10 http://example.com:10000/"+probeToken+"\n",
		"kill 4242\n")
	wantNone(t, "calls", calls, "curl -6", "www.")
}

// Debian itself gets no note; Ubuntu and a system that declares itself Debian-like go
// on with one line; anything else is refused.
func TestPreflightDebianOnly(t *testing.T) {
	note := "Note: This installer has been tested and designed for Debian.\n"
	cases := []struct {
		name, osRelease string
		code            int
		notes           int
	}{
		{"debian", "ID=debian\n", 0, 0},
		{"ubuntu", "ID=ubuntu\nID_LIKE=debian\n", 0, 1},
		{"ubuntu without ID_LIKE", "ID=ubuntu\n", 0, 1},
		{"mint", "ID=linuxmint\nID_LIKE=\"ubuntu debian\"\n", 0, 1},
		{"raspbian", "ID=raspbian\nID_LIKE=debian\n", 0, 1},
		{"arch", "ID=arch\n", 1, 0},
		{"fedora", "ID=fedora\nID_LIKE=\"rhel centos\"\n", 1, 0},
		{"a name that only contains debian", "ID=notdebian\nID_LIKE=debianish\n", 1, 0},
	}
	for _, c := range cases {
		h := newPreflightHost(t)
		h.write("os-release", c.osRelease, 0o644)
		out, code, calls := h.run("preflight_production")
		if code != c.code || strings.Count(out, note) != c.notes {
			t.Errorf("%s: exit %d with %d notes, want %d with %d\n%s", c.name, code, strings.Count(out, note), c.code, c.notes, out)
		}
		if c.code != 0 {
			wantAll(t, c.name, out, "is not Debian", "Production installs run on Debian only", "--quick", "Nothing was created or changed")
			wantNone(t, c.name+" calls", calls, "sudo -u", "sudo -i")
		}
	}
	h := newPreflightHost(t)
	h.env["OS_RELEASE"] = filepath.Join(h.dir, "no-such-file")
	if out, code, _ := h.run("preflight_production"); code != 1 || !strings.Contains(out, "is not Debian (unknown)") {
		t.Errorf("no os-release file: exit %d\n%s", code, out)
	}
}

// Everything the host lacks is reported in one run, and the run stops before anything
// is created.
func TestPreflightReportsEveryFailureAtOnce(t *testing.T) {
	h := newPreflightHost(t)
	h.write("os-release", "ID=arch\n", 0o644)
	h.env["GO_VERSION"] = "1.25.7"
	h.env["NODE_VERSION"] = "22.23.3"
	h.env["MISSING"] = "cc gcc git pnpm crontab systemctl npm"
	h.env["BS4"] = "no"
	h.env["NGINX"] = filepath.Join(h.dir, "no-nginx")
	h.env["SITE_ID"] = "mysite"
	h.env["INSTALL_TYPE"] = "dedicated"
	h.env["EXISTING"] = "/home/t8k/sites/mysite"
	out, code, calls := h.run("preflight_production")
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, out)
	}
	wantAll(t, "output", out,
		"This system is not Debian (arch)",
		"Go 1.25.7 found, but Go "+requiredVersion(t, "REQUIRED_GO_VERSION")+" or newer is needed",
		"No C compiler (cc or gcc)",
		"sudo apt update && sudo apt install build-essential",
		"Node 22.23.3 found, but Node "+requiredVersion(t, "REQUIRED_NODE_VERSION")+" or newer is needed",
		"Git is not installed",
		"npm is not installed",
		"pnpm is not installed",
		"crontab is not installed",
		"sudo apt update && sudo apt install cron",
		"The python3 module bs4 is not installed",
		"nginx is not installed",
		"systemd is not available",
		"Site 'mysite' already exists at /home/t8k/sites/mysite/",
		"      sudo /usr/local/lib/t8k/t8k-uninstall.sh site mysite\n",
		"No certificate is held for example.com",
		"      dns_cloudflare_api_token = <your Cloudflare API token>\n",
		"(13 found)",
		"Nothing was created or changed on this host.")
	wantNone(t, "output", out, "RETURNED", "This host is ready")
	// With the site there, its Go port is the live site's: the probe is not run.
	wantAll(t, "output", out, "was not run")
	wantNone(t, "calls", calls, "listen", "curl", "resolve")
}

// Missing tools are each named, and without python3 or curl the probe is not attempted.
func TestPreflightMissingToolsOneByOne(t *testing.T) {
	for tool, want := range map[string]string{
		"go":      "Go is not installed",
		"node":    "Node.js is not installed",
		"curl":    "curl is not installed",
		"tar":     "tar is not installed",
		"openssl": "openssl is not installed",
		"python3": "python3 is not installed",
		"crontab": "crontab is not installed",
		"dig":     "dig is not installed",
		"git":     "Git is not installed",
	} {
		h := newPreflightHost(t)
		h.env["MISSING"] = tool
		out, code, calls := h.run("preflight_production")
		if code != 1 || !strings.Contains(out, want) || !strings.Contains(out, "(1 found)") {
			t.Errorf("without %s: exit %d, want 1 with %q as the only failure\n%s", tool, code, want, out)
		}
		if tool == "python3" || tool == "curl" {
			wantNone(t, "calls without "+tool, calls, "listen", "curl ")
		}
	}
	// One C compiler is enough, under either name.
	for _, missing := range []string{"cc", "gcc"} {
		h := newPreflightHost(t)
		h.env["MISSING"] = missing
		if out, code, _ := h.run("preflight_production"); code != 0 {
			t.Errorf("without %s only: exit %d\n%s", missing, code, out)
		}
	}
}

func TestInstallerVersionAtLeast(t *testing.T) {
	cases := []struct {
		have, need string
		ok         bool
	}{
		{"1.26.10", "1.26.10", true}, {"1.26.11", "1.26.10", true}, {"1.27.0", "1.26.10", true},
		{"1.27", "1.26.10", true}, {"2.0.0", "1.26.10", true}, {"1.26.9", "1.26.10", false},
		{"1.25.99", "1.26.10", false}, {"1.26", "1.26.10", false}, {"0.99.99", "1.26.10", false},
		{"22.23.4", "22.23.4", true}, {"22.23.3", "22.23.4", false}, {"22.9.9", "22.23.4", false},
		{"24.0.0", "22.23.4", true}, {"20.19.0", "22.23.4", false}, {"1.08.0", "1.8.0", true},
	}
	script := "set -euo pipefail\n" + installerFunctions(t, "version_at_least") + `
while [[ $# -gt 0 ]]; do
  if version_at_least "$1" "$2"; then echo "$1>=$2 yes"; else echo "$1>=$2 no"; fi
  shift 2
done
`
	var args []string
	for _, c := range cases {
		args = append(args, c.have, c.need)
	}
	out, code := runBashScript(t, t.TempDir(), "version.sh", script, nil, args...)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	for _, c := range cases {
		want := c.have + ">=" + c.need + " no\n"
		if c.ok {
			want = c.have + ">=" + c.need + " yes\n"
		}
		if !strings.Contains(out, want) {
			t.Errorf("want %q in:\n%s", strings.TrimSpace(want), out)
		}
	}
}

// The existing-site check goes through sudo (the installing user cannot look inside
// /home/t8k), and the failure prints the exact uninstall command.
func TestPreflightExistingSite(t *testing.T) {
	h := newPreflightHost(t)
	h.env["EXISTING"] += " /home/t8k/sites/default"
	out, code, calls := h.run("preflight_production")
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, out)
	}
	wantAll(t, "output", out, "Site 'default' already exists", "never installs over an existing site",
		"      sudo /usr/local/lib/t8k/t8k-uninstall.sh site default\n", "(1 found)")
	wantAll(t, "calls", calls, "sudo test -d /home/t8k/sites/default\n")

	// The install from before every install moved to sites/<site> blocks site default only.
	h = newPreflightHost(t)
	h.env["EXISTING"] += " /home/t8k/t8k-go-server"
	if out, code, _ := h.run("preflight_production"); code != 1 || !strings.Contains(out, "An older prod or multi install exists in /home/t8k") {
		t.Errorf("older install, site default: exit %d\n%s", code, out)
	}
	h.env["INSTALL_TYPE"] = "dedicated"
	h.env["SITE_ID"] = "mysite"
	if out, code, _ := h.run("preflight_production"); code != 0 {
		t.Errorf("older install, dedicated site: exit %d\n%s", code, out)
	}
}

// The install goes on only with a certificate already installed for the domain or a
// Cloudflare file that holds a token; the account id is optional.
func TestPreflightCertificate(t *testing.T) {
	cases := []struct {
		name, secrets string
		installed     bool
		code          int
	}{
		{"token only", "dns_cloudflare_api_token = abc123\n", false, 0},
		{"token without spaces", "dns_cloudflare_api_token=abc123\n", false, 0},
		{"token and account id", "dns_cloudflare_account_id = 99\ndns_cloudflare_api_token = abc123\n", false, 0},
		{"empty token", "dns_cloudflare_api_token = \n", false, 1},
		{"commented token", "# dns_cloudflare_api_token = abc123\n", false, 1},
		{"account id only", "dns_cloudflare_account_id = 99\n", false, 1},
		{"no file", "", false, 1},
		{"no file, certificate installed", "", true, 0},
		{"empty token, certificate installed", "dns_cloudflare_api_token =\n", true, 0},
	}
	// A chain without its key is not a certificate the install can use.
	half := newPreflightHost(t)
	half.env["EXISTING"] = "/etc/t8k/certs/example.com/fullchain.pem"
	if out, code, _ := half.run("preflight_production"); code != 1 || !strings.Contains(out, "No certificate is held for example.com") {
		t.Errorf("chain without key: exit %d, want 1 with the certificate failure\n%s", code, out)
	}
	for _, c := range cases {
		h := newPreflightHost(t)
		h.env["EXISTING"] = ""
		if c.secrets != "" {
			h.write("cloudflare.ini", c.secrets, 0o600)
			h.env["EXISTING"] = h.env["SECRETS"]
		}
		if c.installed {
			h.env["EXISTING"] += " /etc/t8k/certs/example.com/fullchain.pem /etc/t8k/certs/example.com/privkey.pem"
			h.write("sans", "example.com\n*.example.com\n", 0o644)
			h.env["SANS"] = filepath.Join(h.dir, "sans")
		}
		out, code, _ := h.run("preflight_production")
		if code != c.code {
			t.Errorf("%s: exit %d, want %d\n%s", c.name, code, c.code, out)
		}
		if c.code != 0 {
			wantAll(t, c.name, out, "No certificate is held for example.com", h.env["SECRETS"],
				"dns_cloudflare_api_token = <your Cloudflare API token>", "(1 found)")
		}
	}
}

// The domain is a hostname. Anything else is refused before it reaches a path, curl or
// the listener.
func TestPreflightDomainIsAHostname(t *testing.T) {
	for _, domain := range []string{"Example.com", "example.com/x", "exa mple.com", "example.com;id", "-example.com",
		"example-.com", "example..com", ".example.com", "example.com.", "exam_ple.com", "$(id).com", "../../etc", "",
		strings.Repeat("a", 64) + ".com"} {
		h := newPreflightHost(t)
		h.env["DOMAIN"] = domain
		out, code, calls := h.run("preflight_production")
		if code != 1 || !strings.Contains(out, "is not a hostname") {
			t.Errorf("domain %q: exit %d\n%s", domain, code, out)
		}
		wantNone(t, "calls for "+domain, calls, "/etc/t8k/certs", "listen", "curl", "resolve")
	}
	for _, domain := range []string{"example.com", "a.b-c.example.co.uk", "xn--bcher-kva.example", "1example.com", "localhost"} {
		h := newPreflightHost(t)
		h.env["DOMAIN"] = domain
		h.resolve(domain, "v4 203.0.113.10\n")
		if out, code, _ := h.run("preflight_production"); code != 0 {
			t.Errorf("domain %q: exit %d\n%s", domain, code, out)
		}
	}
}

// The probe fetches the listener's string through the domain: over IPv4 always, over
// IPv6 only when the domain has an IPv6 record, and it passes only when the string
// comes back. A failure names the domain and the port.
func TestPreflightProbe(t *testing.T) {
	advice := "Point example.com at this server and open port 10000 (the Go port) to it."

	h := newPreflightHost(t)
	h.env["UNREACHABLE"] = "-4example.com"
	out, code, calls := h.run("preflight_production")
	if code != 1 {
		t.Fatalf("unreachable over IPv4: exit %d\n%s", code, out)
	}
	wantAll(t, "unreachable over IPv4", out, "example.com does not reach this host on port 10000 over IPv4. "+advice,
		"(1 found)", "Nothing was created or changed")
	wantAll(t, "calls", calls, "kill 4242\n")

	// Something answers, but not the listener: the string does not come back.
	h = newPreflightHost(t)
	h.env["WRONG_BODY"] = "yes"
	if out, code, _ := h.run("preflight_production"); code != 1 || !strings.Contains(out, "does not reach this host on port 10000 over IPv4") {
		t.Errorf("another server answers: exit %d\n%s", code, out)
	}

	// An IPv6 record is fetched through as well.
	h = newPreflightHost(t)
	h.resolve("example.com", "v4 203.0.113.10\nv6 2001:db8::10\n")
	out, code, calls = h.run("preflight_production")
	if code != 0 {
		t.Errorf("IPv4 and IPv6 reachable: exit %d\n%s", code, out)
	}
	wantAll(t, "calls", calls, "curl -4 ", "curl -6 -s --connect-timeout 5 --max-time 10 http://example.com:10000/"+probeToken+"\n")
	h.env["UNREACHABLE"] = "-6example.com"
	out, code, _ = h.run("preflight_production")
	if code != 1 {
		t.Errorf("IPv6 record that does not reach the host: exit %d\n%s", code, out)
	}
	wantAll(t, "IPv6 unreachable", out, "example.com has an IPv6 record and does not reach this host on port 10000 over IPv6. "+advice, "(1 found)")

	// A loopback address is refused without a fetch: it would never leave the host.
	for _, lines := range []string{"loopback 127.0.0.1\n", "v4 203.0.113.10\nloopback ::1\n"} {
		h = newPreflightHost(t)
		h.resolve("example.com", lines)
		out, code, calls = h.run("preflight_production")
		if code != 1 || !strings.Contains(out, "example.com resolves to the loopback address") {
			t.Errorf("loopback %q: exit %d\n%s", lines, code, out)
		}
		wantNone(t, "calls", calls, "curl ")
		wantAll(t, "calls", calls, "kill 4242\n")
	}

	// A name that does not resolve.
	h = newPreflightHost(t)
	h.env["DOMAIN"] = "nowhere.example"
	out, code, calls = h.run("preflight_production")
	if code != 1 || !strings.Contains(out, "nowhere.example does not resolve to an address. Point nowhere.example at this server and open port 10000") {
		t.Errorf("unresolvable: exit %d\n%s", code, out)
	}
	wantNone(t, "calls", calls, "curl ")

	// The port cannot be bound.
	h = newPreflightHost(t)
	h.env["LISTENER"] = "in-use"
	out, code, calls = h.run("preflight_production")
	if code != 1 || !strings.Contains(out, "Port 10000, the Go port for site 'default', is in use on this host") {
		t.Errorf("port in use: exit %d\n%s", code, out)
	}
	wantNone(t, "calls", calls, "curl ", "kill ")

	// The listener fails some other way, or says nothing.
	for _, line := range []string{"failed [Errno 13] Permission denied", ""} {
		h = newPreflightHost(t)
		h.env["LISTENER"] = line
		out, code, calls = h.run("preflight_production")
		if code != 1 || !strings.Contains(out, "could not start its listener") {
			t.Errorf("listener says %q: exit %d\n%s", line, code, out)
		}
		wantNone(t, "calls", calls, "curl ", "kill ")
	}

	// A listener that reports no usable process id is never passed to kill.
	for _, line := range []string{"listening " + probeToken + " 0", "listening " + probeToken + " 1", "listening " + probeToken + " -1", "listening " + probeToken} {
		h = newPreflightHost(t)
		h.env["LISTENER"] = line
		_, _, calls = h.run("preflight_production")
		wantNone(t, "calls for "+line, calls, "kill ")
	}
}

// A multi-tenant install also proves the wildcard record through one made-up subdomain.
// prod and dedicated check the domain alone. www.<domain> is never checked.
func TestPreflightProbeNames(t *testing.T) {
	madeUp := "t8k-probe-01234567.example.com"

	h := newPreflightHost(t)
	h.env["INSTALL_TYPE"] = "multi"
	h.resolve(madeUp, "v4 203.0.113.10\n")
	out, code, calls := h.run("preflight_production")
	if code != 0 {
		t.Fatalf("multi: exit %d\n%s", code, out)
	}
	wantAll(t, "multi calls", calls, "http://example.com:10000/"+probeToken, "http://"+madeUp+":10000/"+probeToken)
	wantNone(t, "multi calls", calls, "www.")

	// No wildcard record.
	h = newPreflightHost(t)
	h.env["INSTALL_TYPE"] = "multi"
	out, code, _ = h.run("preflight_production")
	if code != 1 || !strings.Contains(out, madeUp+" does not resolve to an address") {
		t.Errorf("multi without a wildcard record: exit %d\n%s", code, out)
	}

	// A wildcard record that points somewhere else.
	h = newPreflightHost(t)
	h.env["INSTALL_TYPE"] = "multi"
	h.resolve(madeUp, "v4 198.51.100.7\n")
	h.env["UNREACHABLE"] = "-4" + madeUp
	out, code, _ = h.run("preflight_production")
	if code != 1 || !strings.Contains(out, madeUp+" does not reach this host on port 10000 over IPv4") || !strings.Contains(out, "(1 found)") {
		t.Errorf("multi with a wildcard record elsewhere: exit %d\n%s", code, out)
	}

	for _, installType := range []string{"prod", "dedicated"} {
		h = newPreflightHost(t)
		h.env["INSTALL_TYPE"] = installType
		h.env["SITE_ID"] = map[string]string{"prod": "default", "dedicated": "mysite"}[installType]
		out, code, calls = h.run("preflight_production")
		if code != 0 {
			t.Errorf("%s: exit %d\n%s", installType, code, out)
		}
		wantNone(t, installType+" calls", calls, "t8k-probe-", "www.")
		if n := strings.Count(calls, "curl "); n != 1 {
			t.Errorf("%s: %d fetches, want 1\n%s", installType, n, calls)
		}
	}
}

// The probe listens on the port the site will be given: the pair already recorded for
// it, else the first free one. Working that out writes nothing.
func TestPreflightProbePort(t *testing.T) {
	cases := []struct {
		installType, site, ports, busy, port, astro string
	}{
		{"prod", "default", "", "", "10000", "20000"},
		{"dedicated", "mysite", "", "", "10001", "20001"},
		{"dedicated", "mysite", "default=10000,20000\nother=10001,20001", "", "10002", "20002"},
		{"dedicated", "mysite", "default=10000,20000\nmysite=10007,20007", "", "10007", "20007"},
		{"prod", "default", "other=10001,20001", "", "10000", "20000"},
		{"multi", "default", "other=10000,20000", "", "10001", "20001"},
		// A port something already listens on is passed over, for Go and for Astro.
		{"prod", "default", "", "10000 10001 20000", "10002", "20001"},
		{"dedicated", "mysite", "default=10000,20000", "10001 10002 20001", "10003", "20002"},
		// The pair already recorded for the site is its own, in use or not.
		{"dedicated", "mysite", "mysite=10007,20007", "10007 20007", "10007", "20007"},
	}
	for _, c := range cases {
		h := newPreflightHost(t)
		h.env["INSTALL_TYPE"] = c.installType
		h.env["SITE_ID"] = c.site
		h.env["PORTS_BUSY"] = c.busy
		h.resolve("t8k-probe-01234567.example.com", "v4 203.0.113.10\n")
		if c.ports != "" {
			h.env["PORTS"] = c.ports
			h.env["EXISTING"] += " /home/t8k/etc/t8k-ports.conf"
		}
		out, code, calls := h.run("preflight_production")
		if code != 0 {
			t.Errorf("%s %s: exit %d\n%s", c.installType, c.site, code, out)
		}
		wantAll(t, c.installType+" "+c.site, calls, "listen "+c.port+"\n", "http://example.com:"+c.port+"/")
		wantAll(t, c.installType+" "+c.site, out, "RETURNED go="+c.port+" astro="+c.astro+"\n")
		wantNone(t, c.installType+" "+c.site, calls, "sudo bash", "sudo -u", "tee", "mkdir", "touch")
	}
}

// --standby skips the probe and nothing else: a standby is installed with the live
// site's domain, which points at the live server.
func TestPreflightStandbySkipsOnlyTheProbe(t *testing.T) {
	h := newPreflightHost(t)
	h.env["STANDBY"] = "true"
	h.env["UNREACHABLE"] = "-4example.com"
	out, code, calls := h.run("preflight_production")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	wantAll(t, "output", out, "Standby install: the check that example.com reaches this host is skipped.")
	wantNone(t, "calls", calls, "listen", "curl", "resolve", "kill")

	h.env["GO_VERSION"] = "1.20.0"
	h.env["EXISTING"] = "/home/t8k/sites/default"
	out, code, _ = h.run("preflight_production")
	if code != 1 {
		t.Fatalf("standby on a host that is not ready: exit %d\n%s", code, out)
	}
	wantAll(t, "output", out, "Go 1.20.0 found", "already exists", "No certificate is held", "(3 found)")
}

// The two python programs of the probe parse. They are never run here: the test only
// asks python3 to parse them.
func TestPreflightProbePythonParses(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	src := installerSource(t)
	for _, marker := range []string{"RESOLVE_PY", "PROBE_PY"} {
		start := strings.Index(src, "<<'"+marker+"'\n")
		end := strings.Index(src, "\n"+marker+"\n")
		if start < 0 || end < start {
			t.Fatalf("no %s program in t8k-install.sh", marker)
		}
		program := src[start+len("<<'"+marker+"'\n") : end+1]
		cmd := exec.Command("python3", "-c", "import ast, sys; ast.parse(sys.stdin.read())")
		cmd.Stdin = strings.NewReader(program)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s does not parse: %v\n%s", marker, err, out)
		}
		if marker == "PROBE_PY" {
			// The listener ends itself if the installer dies before killing it, serves the
			// string only at its own path, and reports its process id for the kill.
			wantAll(t, marker, program, "signal.alarm(", `if self.path != "/" + token:`, "os.getpid()", `print("in-use", flush=True)`)
		}
	}
}

// The tools are checked again as the t8k user, which runs every build. A failure names
// each tool with the folder the installing user has it in, and stops the run.
func TestServiceUserToolCheck(t *testing.T) {
	h := newPreflightHost(t)
	out, code, calls := h.run("check_service_user_tools")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	for _, tool := range []string{"go", "node", "pnpm", "npm", "git", "python3"} {
		wantAll(t, "calls", calls, "sudo -i -u t8k bash -c command -v "+tool+"\n")
	}
	wantAll(t, "calls", calls, "sudo -u t8k python3 -c import bs4\n")

	h.env["T8K_MISSING"] = "pnpm go"
	h.env["T8K_BS4"] = "no"
	out, code, _ = h.run("check_service_user_tools")
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, out)
	}
	wantAll(t, "output", out,
		"  - go: ", "has it in /opt/tools/bin, and the t8k user cannot run it from there",
		"  - pnpm: ",
		"  - the python3 module bs4: the t8k user cannot import it",
		"none of them blocks the next run")
	wantNone(t, "output", out, "  - node", "  - git", "RETURNED")
}

// lockScript is the installer's lock handling with a main of the test's own.
func lockScript(t *testing.T, main string) string {
	return `set -euo pipefail
RED='' RESET=''
` + installerFunctions(t, "cleanup_lock", "remove_temp_copy", "remove_empty_site_folder", "cleanup_on_exit", "take_lock") + `
LOCK_FILE="$LOCK"
take_lock
main() {
` + main + `
}
main
exit 0
`
}

// The lock is released however the run ends: a command that fails under set -e, an
// explicit exit, or the end of the script.
func TestInstallerLockReleasedOnEveryExit(t *testing.T) {
	cases := []struct {
		name, main string
		code       int
	}{
		{"a failed command", "  echo started\n  false\n  echo not-reached", 1},
		{"a failed pipeline", "  echo started\n  cat /no/such/file | grep x\n  echo not-reached", 1},
		{"an explicit exit", "  echo started\n  exit 3", 3},
		{"an unset variable", "  echo started\n  echo \"$NO_SUCH_VARIABLE\"\n  echo not-reached", 1},
		{"the end of the run", "  echo started", 0},
	}
	for _, c := range cases {
		dir := t.TempDir()
		lock := filepath.Join(dir, "install.lock")
		out, code := runBashScript(t, dir, "lock.sh", lockScript(t, c.main), []string{"LOCK=" + lock})
		if code != c.code || !strings.Contains(out, "started") || strings.Contains(out, "not-reached") {
			t.Errorf("%s: exit %d, want %d\n%s", c.name, code, c.code, out)
		}
		if _, err := os.Stat(lock); !os.IsNotExist(err) {
			t.Errorf("%s: the lock is still there", c.name)
		}
	}

	// While main runs, the lock is held.
	dir := t.TempDir()
	lock := filepath.Join(dir, "install.lock")
	out, code := runBashScript(t, dir, "lock.sh", lockScript(t, `  [[ -f "$LOCK_FILE" ]] && echo held`), []string{"LOCK=" + lock})
	if code != 0 || !strings.Contains(out, "held") {
		t.Errorf("the lock is not held during the run: exit %d\n%s", code, out)
	}
}

// A second run stops while the first holds the lock, and leaves that lock alone.
func TestInstallerLockRefusesSecondRun(t *testing.T) {
	dir := t.TempDir()
	lock := filepath.Join(dir, "install.lock")
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := runBashScript(t, dir, "lock.sh", lockScript(t, "  echo started"), []string{"LOCK=" + lock})
	if code != 1 || !strings.Contains(out, "Another TractStack installation is already running") || strings.Contains(out, "started") {
		t.Errorf("exit %d\n%s", code, out)
	}
	if _, err := os.Stat(lock); err != nil {
		t.Errorf("the second run removed the first run's lock: %v", err)
	}
}

// The copy a piped run downloads deletes itself when it ends, failed or not, and
// deletes nothing else: not a file named in the variable that is not the running
// script, and not a script outside ~/.tmp.
func TestInstallerTempCopyDeletesItself(t *testing.T) {
	for _, main := range []string{"  echo started", "  echo started\n  false"} {
		home := t.TempDir()
		tmp := filepath.Join(home, ".tmp")
		if err := os.MkdirAll(tmp, 0o755); err != nil {
			t.Fatal(err)
		}
		lock := filepath.Join(home, "install.lock")
		copyPath := filepath.Join(tmp, "t8k-install.Ab12Cd")
		out, _ := runBashScript(t, tmp, "t8k-install.Ab12Cd", lockScript(t, main),
			[]string{"LOCK=" + lock, "HOME=" + home, "T8K_INSTALL_TEMP_COPY=" + copyPath})
		if !strings.Contains(out, "started") {
			t.Fatalf("the copy did not run:\n%s", out)
		}
		if _, err := os.Stat(copyPath); !os.IsNotExist(err) {
			t.Errorf("the temp copy is still there after %q", main)
		}
		if _, err := os.Stat(lock); !os.IsNotExist(err) {
			t.Errorf("the lock is still there after %q", main)
		}
	}

	// The variable names some other file: it is left alone.
	home := t.TempDir()
	tmp := filepath.Join(home, ".tmp")
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(tmp, "t8k-install.other")
	if err := os.WriteFile(other, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	runBashScript(t, tmp, "t8k-install.Ab12Cd", lockScript(t, "  echo started"),
		[]string{"LOCK=" + filepath.Join(home, "install.lock"), "HOME=" + home, "T8K_INSTALL_TEMP_COPY=" + other})
	if _, err := os.Stat(other); err != nil {
		t.Errorf("a file that is not the running script was deleted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "t8k-install.Ab12Cd")); err != nil {
		t.Errorf("the running script was deleted though the variable did not name it: %v", err)
	}

	// The running script is named, but it is not in ~/.tmp: it is left alone.
	elsewhere := t.TempDir()
	script := filepath.Join(elsewhere, "t8k-install.sh")
	runBashScript(t, elsewhere, "t8k-install.sh", lockScript(t, "  echo started"),
		[]string{"LOCK=" + filepath.Join(elsewhere, "install.lock"), "HOME=" + home, "T8K_INSTALL_TEMP_COPY=" + script})
	if _, err := os.Stat(script); err != nil {
		t.Errorf("a script outside ~/.tmp was deleted: %v", err)
	}

	// A second run stopped by the lock deletes its own copy too.
	lock := filepath.Join(home, "held.lock")
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(tmp, "t8k-install.Zz99Zz")
	runBashScript(t, tmp, "t8k-install.Zz99Zz", lockScript(t, "  echo started"),
		[]string{"LOCK=" + lock, "HOME=" + home, "T8K_INSTALL_TEMP_COPY=" + copyPath})
	if _, err := os.Stat(copyPath); !os.IsNotExist(err) {
		t.Errorf("a run stopped by the lock left its temp copy")
	}
	if _, err := os.Stat(lock); err != nil {
		t.Errorf("a run stopped by the lock removed the lock: %v", err)
	}
}

// --challenge names this server's challenge domain, which is written into the acme.sh
// command line: it is a hostname too, or the run stops in the preflight.
func TestPreflightChallengeIsAHostname(t *testing.T) {
	for _, alias := range []string{"x.com; id", "$(id)", "Alias.example.net", "a b", "x.com --force"} {
		h := newPreflightHost(t)
		h.env["CHALLENGE_DOMAIN"] = alias
		out, code, _ := h.run("preflight_production")
		if code != 1 || !strings.Contains(out, "(--challenge) is not a hostname") || !strings.Contains(out, "(1 found)") {
			t.Errorf("challenge %q: exit %d\n%s", alias, code, out)
		}
	}
	for _, alias := range []string{"", "alias.example.net"} {
		h := newPreflightHost(t)
		h.env["CHALLENGE_DOMAIN"] = alias
		if out, code, _ := h.run("preflight_production"); code != 0 {
			t.Errorf("challenge %q: exit %d\n%s", alias, code, out)
		}
	}
}

// --challenge is checked in the preflight and written by nothing there: the token must
// see its zone, and a server that already has another challenge domain keeps it.
func TestPreflightChallengeDomain(t *testing.T) {
	h := newPreflightHost(t)
	h.env["CHALLENGE_DOMAIN"] = "alias.example.net"
	h.env["NO_ZONE"] = "alias.example.net"
	out, code, calls := h.run("preflight_production")
	if code != 1 || !strings.Contains(out, "--challenge: The Cloudflare token in") || !strings.Contains(out, "sees no zone that holds alias.example.net") || !strings.Contains(out, "(1 found)") {
		t.Errorf("a challenge domain in no zone of ours: exit %d\n%s", code, out)
	}
	wantNone(t, "calls", calls, "sudo tee", "sudo mv", "sudo mkdir")

	// The same one already set: nothing to say. Another one: refused, naming both.
	h = newPreflightHost(t)
	h.write("server.env", "T8K_CHALLENGE_DOMAIN=tractstack.com\n", 0o644)
	h.env["SERVER_ENV"] = filepath.Join(h.dir, "server.env")
	h.env["CHALLENGE_DOMAIN"] = "tractstack.com"
	if out, code, _ = h.run("preflight_production"); code != 0 {
		t.Errorf("the challenge domain the server already has: exit %d\n%s", code, out)
	}
	h.env["CHALLENGE_DOMAIN"] = "other.example.net"
	out, code, _ = h.run("preflight_production")
	if code != 1 || !strings.Contains(out, "This server's challenge domain is tractstack.com") || !strings.Contains(out, "--challenge names other.example.net") || !strings.Contains(out, "(1 found)") {
		t.Errorf("a second challenge domain: exit %d\n%s", code, out)
	}
}

// A name whose DNS is not in a zone the token sees needs its one record, and is refused
// in the preflight, with the record, until it has it.
func TestPreflightNamesElsewhere(t *testing.T) {
	elsewhere := func() *preflightHost {
		h := newPreflightHost(t)
		h.write("server.env", "T8K_CHALLENGE_DOMAIN=tractstack.com\n", 0o644)
		h.env["SERVER_ENV"] = filepath.Join(h.dir, "server.env")
		h.env["REDIRECTS"] = "customer.org"
		h.env["NO_ZONE"] = "customer.org"
		h.resolve("customer.org", "v4 203.0.113.10\n")
		return h
	}

	h := elsewhere()
	out, code, calls := h.run("preflight_production")
	if code != 1 || !strings.Contains(out, "(1 found)") {
		t.Errorf("no record yet: exit %d\n%s", code, out)
	}
	wantAll(t, "output", out, "No certificate can be issued for customer.org: customer.org needs one DNS record, created once and left in place:  _acme-challenge.customer.org  CNAME  _acme-challenge.tractstack.com")
	// A name in a zone of ours is not looked up.
	wantAll(t, "calls", calls, "record customer.org\n")
	wantNone(t, "calls", calls, "record example.com")

	h = elsewhere()
	h.env["RECORDS"] = "customer.org=_acme-challenge.tractstack.com"
	if out, code, _ = h.run("preflight_production"); code != 0 {
		t.Errorf("the record in place: exit %d\n%s", code, out)
	}

	h = elsewhere()
	h.env["RECORDS"] = "customer.org=_acme-challenge.somewhere-else.net"
	if out, code, _ = h.run("preflight_production"); code != 1 || !strings.Contains(out, "_acme-challenge.customer.org is a CNAME to _acme-challenge.somewhere-else.net; it has to be a CNAME to _acme-challenge.tractstack.com") {
		t.Errorf("a record that points elsewhere: exit %d\n%s", code, out)
	}

	h = elsewhere()
	h.env["NO_RESOLVER"] = "yes"
	if out, code, _ = h.run("preflight_production"); code != 1 || !strings.Contains(out, "No public DNS resolver could be reached to read _acme-challenge.customer.org.") {
		t.Errorf("no resolver: exit %d\n%s", code, out)
	}

	// A server with no challenge domain says so, and offers no record.
	h = elsewhere()
	h.env["SERVER_ENV"] = filepath.Join(h.dir, "no-such-file")
	out, code, calls = h.run("preflight_production")
	if code != 1 || !strings.Contains(out, "customer.org is in no zone the Cloudflare token of this server sees, and this server has no challenge domain to answer for it") || strings.Contains(calls, "record ") {
		t.Errorf("no challenge domain: exit %d\n%s", code, out)
	}
	// --challenge on the same command line is enough: the name's record is then asked for.
	h.env["CHALLENGE_DOMAIN"] = "tractstack.com"
	h.env["RECORDS"] = "customer.org=_acme-challenge.tractstack.com"
	if out, code, _ = h.run("preflight_production"); code != 0 {
		t.Errorf("--challenge given with the install: exit %d\n%s", code, out)
	}

	// The domain itself may be the name elsewhere.
	h = newPreflightHost(t)
	h.write("server.env", "T8K_CHALLENGE_DOMAIN=tractstack.com\n", 0o644)
	h.env["SERVER_ENV"] = filepath.Join(h.dir, "server.env")
	h.env["NO_ZONE"] = "example.com"
	if out, code, _ = h.run("preflight_production"); code != 1 || !strings.Contains(out, "_acme-challenge.example.com  CNAME  _acme-challenge.tractstack.com") {
		t.Errorf("the domain elsewhere, no record: exit %d\n%s", code, out)
	}
}

// siteFolderScript runs the installer's exit handling over a pretend /home/t8k at
// $ROOT: sudo drops its flags and points every /home/t8k path there.
func siteFolderScript(t *testing.T, main string) string {
	return `set -euo pipefail
RED='' RESET=''
SITE_ID=mysite
SITE_FOLDER_CREATED=false
sudo() {
  shift 3
  local arg args=()
  for arg in "$@"; do
    args+=("${arg/#\/home\/t8k/$ROOT}")
  done
  "${args[@]}"
}
` + installerFunctions(t, "cleanup_lock", "remove_temp_copy", "remove_empty_site_folder", "cleanup_on_exit", "take_lock") + `
LOCK_FILE="$ROOT/install.lock"
take_lock
main() {
` + main + `
}
main
exit 0
`
}

// A run that stops with nothing in the site folder it created removes the empty
// folders, so the next run is not stopped by "already exists". A folder that holds
// anything is left whole, and so is a folder this run did not create.
func TestInstallerRemovesItsEmptySiteFolder(t *testing.T) {
	makeFolders := `  mkdir -p "$ROOT/sites/mysite"/{src,t8k-go-server,bin,jobs,domain-jobs,certs}` + "\n"
	cases := []struct {
		name, main string
		code       int
		left       []string
		gone       []string
	}{
		{"stops with the folder empty", makeFolders + "  SITE_FOLDER_CREATED=true\n  false", 1,
			[]string{"sites"}, []string{"sites/mysite"}},
		{"stops after the checkout", makeFolders + "  SITE_FOLDER_CREATED=true\n" + `  mkdir "$ROOT/sites/mysite/src/tractstack-go"` + "\n  false", 1,
			[]string{"sites/mysite/src/tractstack-go", "sites/mysite/bin", "sites/mysite/jobs", "sites/mysite/t8k-go-server"}, nil},
		{"stops with one file in the folder", makeFolders + "  SITE_FOLDER_CREATED=true\n" + `  touch "$ROOT/sites/mysite/jobs/latest.json"` + "\n  exit 2", 2,
			[]string{"sites/mysite/jobs/latest.json", "sites/mysite/src", "sites/mysite/bin"}, nil},
		{"stops before creating the folder, another run's empty folder is there", makeFolders + "  false", 1,
			[]string{"sites/mysite/src", "sites/mysite/bin", "sites/mysite/jobs", "sites/mysite/t8k-go-server"}, nil},
		{"finishes", makeFolders + "  SITE_FOLDER_CREATED=true\n" + `  touch "$ROOT/sites/mysite/bin/tractstack-go"`, 0,
			[]string{"sites/mysite/bin/tractstack-go", "sites/mysite/src"}, nil},
	}
	for _, c := range cases {
		root := t.TempDir()
		// Another site, empty, must never be touched.
		if err := os.MkdirAll(filepath.Join(root, "sites", "other", "src"), 0o755); err != nil {
			t.Fatal(err)
		}
		out, code := runBashScript(t, root, "run.sh", siteFolderScript(t, c.main), []string{"ROOT=" + root})
		if code != c.code {
			t.Errorf("%s: exit %d, want %d\n%s", c.name, code, c.code, out)
		}
		for _, p := range append(c.left, "sites/other/src") {
			if _, err := os.Stat(filepath.Join(root, p)); err != nil {
				t.Errorf("%s: %s is gone", c.name, p)
			}
		}
		for _, p := range c.gone {
			if _, err := os.Stat(filepath.Join(root, p)); !os.IsNotExist(err) {
				t.Errorf("%s: %s is still there", c.name, p)
			}
		}
		if _, err := os.Stat(filepath.Join(root, "install.lock")); !os.IsNotExist(err) {
			t.Errorf("%s: the lock is still there", c.name)
		}
	}
	// setup_directories is where the folder is created and the run takes note of it.
	wantAll(t, "setup_directories", installerFunctions(t, "setup_directories"),
		`sudo -u t8k mkdir -p "/home/t8k/sites/${SITE_ID}"/{src,t8k-go-server,bin,jobs,domain-jobs,certs}`+"\n  SITE_FOLDER_CREATED=true\n")
	// The site's certificate folder is the t8k user's alone.
	wantAll(t, "setup_directories", installerFunctions(t, "setup_directories"), `sudo -u t8k chmod 700 "/home/t8k/sites/${SITE_ID}/certs"`+"\n")
	// Every folder setup_directories makes in the site is one the exit handler removes.
	wantAll(t, "remove_empty_site_folder", installerFunctions(t, "remove_empty_site_folder"),
		`rmdir "$base/src" "$base/t8k-go-server" "$base/bin" "$base/jobs" "$base/domain-jobs" "$base/certs" "$base"`,
		// From /: find fails when started in a folder the t8k user cannot enter.
		`$(cd / && sudo -n -u t8k find "$base" -mindepth 2 -print -quit`)
}

// runUninstallerFunctions sources the uninstaller over a temp T8K_HOME with the system
// commands replaced, then runs script. The uninstaller itself is never executed.
func runUninstallerFunctions(t *testing.T, home, script string) (string, int) {
	t.Helper()
	uninstaller, err := filepath.Abs("../scripts/t8k-uninstall.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"etc", "sites", "systemd", "nginx/sites-enabled", "nginx/sites-available"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	full := `set -euo pipefail
source "$UNINSTALLER"
systemctl() { [[ "$1" != is-* ]]; }
nginx() { return 1; }
id() { return 1; }
sudo() { return 0; }
chown() { return 0; }
` + script
	return runBashScript(t, t.TempDir(), "uninstall.sh", full, []string{"UNINSTALLER=" + uninstaller, "T8K_HOME=" + home,
		"SYSTEMD_DIR=" + filepath.Join(home, "systemd"), "NGINX_DIR=" + filepath.Join(home, "nginx"),
		"ACME_HOME=" + filepath.Join(home, "root-acme"), "CERT_STORE=" + filepath.Join(home, "etc-t8k", "certs"),
		"CERT_HOOK=" + filepath.Join(home, "etc-t8k", "cert-hook.sh"), "SUDOERS_FILE=" + filepath.Join(home, "sudoers-t8k"),
		"CALLS=" + filepath.Join(home, "calls")})
}

// "t8k-uninstall.sh site <id>" is the command the installer prints for a site that is
// in the way. It takes a site whose install stopped before its ports were recorded: a
// folder with no line in the ports file. A site with neither is still refused.
func TestUninstallerTakesHalfInstalledSite(t *testing.T) {
	validate := `UNINSTALL_TARGET=site
SITE_ID="$1"
validate_target
echo "accepted $1"
`
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "sites", "halfway", "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "etc", "t8k-ports.conf"), []byte("listed=10001,20001\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for site, code := range map[string]int{"halfway": 0, "listed": 0, "nowhere": 1} {
		out, got := runUninstallerFunctions(t, home, strings.ReplaceAll(validate, "$1", site))
		if got != code || strings.Contains(out, "accepted "+site) != (code == 0) {
			t.Errorf("validate_target %s: exit %d, want %d\n%s", site, got, code, out)
		}
	}
	out, _ := runUninstallerFunctions(t, home, strings.ReplaceAll(validate, "$1", "nowhere"))
	wantAll(t, "refusal", out, "Site 'nowhere' is not in", "and has no folder in")

	// Removing it moves the folder aside, deletes nothing and leaves the other site's line.
	out, code := runUninstallerFunctions(t, home, "remove_site halfway\n")
	if code != 0 {
		t.Fatalf("remove_site halfway: exit %d\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(home, "sites", "halfway")); !os.IsNotExist(err) {
		t.Errorf("the half-installed site is still in sites/")
	}
	moved, _ := filepath.Glob(filepath.Join(home, "removed", "halfway-*", "halfway", "src"))
	if len(moved) != 1 {
		t.Errorf("the half-installed site was not moved to removed/halfway-<time>/: %v\n%s", moved, out)
	}
	ports, _ := os.ReadFile(filepath.Join(home, "etc", "t8k-ports.conf"))
	if string(ports) != "listed=10001,20001\n" {
		t.Errorf("the ports file is now %q", ports)
	}
}

// Each site runs in a box that needs systemd 257 or newer, and the tools a box runs
// must not be inside a home folder, where the box cannot see them.
func TestPreflightForTheBox(t *testing.T) {
	for version, code := range map[string]int{"257": 0, "258": 0, "260": 0, "256": 1, "252": 1} {
		h := newPreflightHost(t)
		h.env["SYSTEMD_VERSION"] = version
		out, got, _ := h.run("preflight_production")
		if got != code {
			t.Errorf("systemd %q: exit %d, want %d\n%s", version, got, code, out)
		}
		if code == 1 {
			wantAll(t, "systemd "+version, out, "but 257 or newer is needed", "(1 found)")
		}
	}
	for _, tool := range []string{"node", "pnpm", "python3"} {
		h := newPreflightHost(t)
		h.env["HOME_TOOLS"] = tool
		out, code, _ := h.run("preflight_production")
		if code != 1 || !strings.Contains(out, tool+" is at /home/installer/.local/bin/"+tool+", inside a home folder") {
			t.Errorf("%s in a home folder: exit %d\n%s", tool, code, out)
		}
	}
	// Go and git are used outside the box only.
	h := newPreflightHost(t)
	h.env["HOME_TOOLS"] = "go git npm"
	if out, code, _ := h.run("preflight_production"); code != 0 {
		t.Errorf("go, git and npm in a home folder: exit %d\n%s", code, out)
	}
	wantNone(t, "preflight", installerFunctions(t, "preflight_tools", "check_service_user_tools"), "pm2")
}
