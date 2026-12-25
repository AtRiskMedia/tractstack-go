package scriptstest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// certStubs stand in for sudo and the system for the certificate step. sudo runs the
// root shells for real, as the test's own user, against a pretend acme.sh; it records
// everything else. No certificate is asked for and nothing outside $ROOT is written.
const certStubs = `set -euo pipefail
RED='' GREEN='' BLUE='' YELLOW='' WHITE='' RESET=''
DOMAIN="${DOMAIN:-example.com}"
SITE_ID="${SITE_ID:-mysite}"
CHALLENGE_DOMAIN="${CHALLENGE_DOMAIN:-}"
SERVER_ENV_FILE="$ROOT/etc-t8k/server.env"
read -ra REDIRECT_DOMAINS <<<"${REDIRECTS:-}"
CLOUDFLARE_SECRETS_FILE="$ROOT/cloudflare.ini"
ACME_HOME="$ROOT/acme-home"
CERT_STORE="$ROOT/etc-t8k/certs"
CERT_HOOK="$ROOT/etc-t8k/cert-hook.sh"

sudo() {
  case "$1" in
  test)
    # The live folder is the pretend acme.sh's to fill.
    if [[ "$3" == /home/t8k/sites/mysite/certs/* ]]; then
      [[ -f "$ROOT/live/${3##*/}" ]]
    else
      test "${@:2}"
    fi
    ;;
  grep | mkdir | chmod | tee | mv)
    "$@"
    ;;
  chown | systemctl)
    echo "sudo $*" >>"$CALLS"
    ;;
  -H)
    echo "root shell: ${*:5}" >>"$CALLS"
    SUDO_COMMAND="/bin/bash -s" SUDO_USER=someone SUDO_UID=1000 SUDO_GID=1000 "${@:2}"
    ;;
  -u)
    echo "sudo $*" >>"$CALLS"
    ;;
  *)
    echo "unexpected sudo $*" >&2
    return 99
    ;;
  esac
}
command() {
  if [[ "${1:-}" == "-v" ]]; then
    echo "/usr/bin/$2"
    return 0
  fi
  builtin command "$@"
}
`

// pretendAcme is acme.sh for these tests: it records how it was called and with what in
// its environment, and for --install-cert it puts the two files where the hook would.
const pretendAcme = `#!/bin/bash
echo "acme.sh $*" >>"$CALLS"
echo "  env CF_Token=${CF_Token-unset} CF_Account_ID=${CF_Account_ID-unset} SUDO_COMMAND=${SUDO_COMMAND-unset} SUDO_USER=${SUDO_USER-unset} HOME_ARG=$2" >>"$CALLS"
case " $* " in
*" --issue "*)
  echo "acme: line one"
  echo "acme: the reason it failed" >&2
  exit "${ISSUE_STATUS:-0}"
  ;;
*" --install-cert "*)
  if [[ "${INSTALL_STATUS:-0}" != 0 ]]; then
    exit "$INSTALL_STATUS"
  fi
  if [[ -z "${HOOK_COPIES_NOTHING:-}" ]]; then
    mkdir -p "$ROOT/live" && touch "$ROOT/live/fullchain.pem" "$ROOT/live/privkey.pem"
  fi
  ;;
*" --install "*)
  exit 0
  ;;
esac
`

type certHost struct {
	t   *testing.T
	dir string
	env map[string]string
}

// newCertHost is a host with a token-only Cloudflare file and the pinned acme.sh
// already installed for root.
func newCertHost(t *testing.T) *certHost {
	t.Helper()
	dir := t.TempDir()
	h := &certHost{t: t, dir: dir, env: map[string]string{"ROOT": dir, "CALLS": filepath.Join(dir, "calls")}}
	h.write("cloudflare.ini", "dns_cloudflare_api_token = tok-123\n", 0o600)
	version := requiredVersion(t, "ACME_SH_VERSION")
	h.write("acme-home/acme.sh", strings.Replace(pretendAcme, "#!/bin/bash\n", "#!/bin/bash\nVER="+version+"\n", 1), 0o755)
	return h
}

func (h *certHost) write(name, content string, mode os.FileMode) {
	h.t.Helper()
	path := filepath.Join(h.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		h.t.Fatal(err)
	}
}

func (h *certHost) run(function string) (string, int, string) {
	h.t.Helper()
	script := certStubs + installerAssignment(h.t, "ACME_SH_VERSION") + "\n" +
		installerFunctions(h.t, "cloudflare_secrets_usable", "install_acme_sh", "write_cert_hook",
			"certificate_order", "certificate_name", "certificate_is_held", "certificate_holds",
			"server_challenge_domain", "set_server_challenge_domain",
			"issue_certificate", "install_certificate", "setup_ssl_certificates") +
		// How each name's challenge is answered: in its own zone, unless the test says the
		// name has its record ($ALIAS_NAMES) or has nothing ($MISSING_NAMES).
		`name_challenge() {
  if [[ " ${ALIAS_NAMES:-} " == *" $1 "* ]]; then echo alias
  elif [[ " ${MISSING_NAMES:-} " == *" $1 "* ]]; then echo "missing $1 needs one DNS record"
  else echo zone; fi
}
` +
		// The names of a held certificate: the pretend host's "sans" file, one per line.
		"certificate_sans() { if [[ -f \"$ROOT/sans\" ]]; then cat \"$ROOT/sans\"; fi; }\n" +
		function + "\necho RETURNED\n"
	h.write("calls", "", 0o644)
	var env []string
	for k, v := range h.env {
		env = append(env, k+"="+v)
	}
	out, code := runBashScript(h.t, h.dir, "cert.sh", script, env)
	calls, err := os.ReadFile(filepath.Join(h.dir, "calls"))
	if err != nil {
		h.t.Fatal(err)
	}
	return out, code, strings.ReplaceAll(string(calls), h.dir, "$ROOT")
}

// The Cloudflare path, start to finish: the exact acme.sh command lines, run as root
// from root's acme.sh, with the token read inside the root shell and the certificate
// written to the root-owned store.
func TestCertificateIssueAndInstallCommands(t *testing.T) {
	h := newCertHost(t)
	out, code, calls := h.run("setup_ssl_certificates")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, calls)
	}
	wantAll(t, "calls", calls,
		"acme.sh --home $ROOT/acme-home --issue -d example.com -d *.example.com --dns dns_cf --server letsencrypt --dnssleep 30\n",
		"acme.sh --home $ROOT/acme-home --install-cert --force -d example.com -d *.example.com"+
			" --key-file $ROOT/etc-t8k/certs/example.com/privkey.pem"+
			" --fullchain-file $ROOT/etc-t8k/certs/example.com/fullchain.pem"+
			" --reloadcmd $ROOT/etc-t8k/cert-hook.sh example.com mysite\n",
		"sudo chown root:root $ROOT/etc-t8k/cert-hook.sh\n")
	// Token only: the account id is not invented. acme.sh does not see sudo.
	if n := strings.Count(calls, "  env CF_Token=tok-123 CF_Account_ID=unset SUDO_COMMAND=unset SUDO_USER=unset"); n != 1 {
		t.Errorf("the issue call's environment is wrong:\n%s", calls)
	}
	if strings.Count(calls, "acme.sh ") != 2 {
		t.Errorf("acme.sh was called other than once to issue and once to install:\n%s", calls)
	}
	issue := strings.Index(calls, "--issue")
	if strings.Contains(calls[issue:strings.Index(calls, "--install-cert")], "--force") {
		t.Errorf("--issue is forced:\n%s", calls)
	}
	wantNone(t, "calls", calls, "dns_manual", "/home/t8k/.acme.sh", "/home/t8k/.secrets", "sudo -u t8k cp", "sudo cp")
	wantAll(t, "output", out, "RETURNED", "Certificate for example.com installed")
	wantNone(t, "output", out, "tok-123")
	// Only root can change the store.
	for _, dir := range []string{"etc-t8k/certs", "etc-t8k/certs/example.com"} {
		info, err := os.Stat(filepath.Join(h.dir, dir))
		if err != nil || info.Mode().Perm() != 0o700 {
			t.Errorf("%s: %v, mode %v, want 700", dir, err, info.Mode().Perm())
		}
	}
}

// The account id is passed on when given. A name whose DNS is elsewhere is answered at
// the server's challenge domain: one alias for each -d, by position, and "no" for a name
// in a zone of ours. --challenge is written down as the server's before the order.
func TestCertificateAccountIDAndChallenge(t *testing.T) {
	h := newCertHost(t)
	h.write("cloudflare.ini", "# comment\ndns_cloudflare_account_id = acct-9\n  dns_cloudflare_api_token=tok-123  \n", 0o600)
	h.env["CHALLENGE_DOMAIN"] = "alias.example.net"
	h.env["ALIAS_NAMES"] = "example.com"
	out, code, calls := h.run("setup_ssl_certificates")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	wantAll(t, "calls", calls,
		"--issue -d example.com -d *.example.com --dns dns_cf --server letsencrypt --dnssleep 30 --challenge-alias alias.example.net --challenge-alias alias.example.net\n",
		"  env CF_Token=tok-123 CF_Account_ID=acct-9 SUDO_COMMAND=unset")
	if got, _ := os.ReadFile(filepath.Join(h.dir, "etc-t8k", "server.env")); string(got) != "# Written by TractStack (t8k-install.sh and t8k-domains.sh).\nT8K_CHALLENGE_DOMAIN=alias.example.net\n" {
		t.Errorf("the server's settings file:\n%s", got)
	}
	if info, err := os.Stat(filepath.Join(h.dir, "etc-t8k", "server.env")); err != nil || info.Mode().Perm() != 0o644 {
		t.Errorf("the server's settings file is not readable by all: %v", err)
	}
	wantAll(t, "output", out, "This server's challenge domain is alias.example.net")

	// A challenge domain, and every name in a zone of ours: no alias is passed at all.
	h = newCertHost(t)
	h.env["CHALLENGE_DOMAIN"] = "alias.example.net"
	if _, _, calls = h.run("setup_ssl_certificates"); !strings.Contains(calls, "--dnssleep 30\n") || strings.Contains(calls, "--challenge-alias") {
		t.Errorf("every name in our zone: an alias is passed\n%s", calls)
	}

	// The domain in our zone and a redirect domain elsewhere, and the other way round:
	// each -d has its own word, the wildcard its name's.
	for _, c := range []struct{ alias, want string }{
		{"a.com", "--issue -d example.com -d a.com -d *.example.com -d *.a.com --dns dns_cf --server letsencrypt --dnssleep 30" +
			" --challenge-alias no --challenge-alias tractstack.com --challenge-alias no --challenge-alias tractstack.com\n"},
		{"example.com", "--dnssleep 30 --challenge-alias tractstack.com --challenge-alias no --challenge-alias tractstack.com --challenge-alias no\n"},
		{"example.com a.com", "--dnssleep 30 --challenge-alias tractstack.com --challenge-alias tractstack.com --challenge-alias tractstack.com --challenge-alias tractstack.com\n"},
	} {
		h = newCertHost(t)
		h.write("etc-t8k/server.env", "T8K_CHALLENGE_DOMAIN=tractstack.com\n", 0o644)
		h.env["REDIRECTS"] = "a.com"
		h.env["ALIAS_NAMES"] = c.alias
		if out, code, calls = h.run("setup_ssl_certificates"); code != 0 || !strings.Contains(calls, c.want) {
			t.Errorf("names elsewhere %q: exit %d\n%s\n%s", c.alias, code, out, calls)
		}
	}

	// A plain name left out of the order: its wildcard is still answered at its own record.
	h = newCertHost(t)
	h.write("etc-t8k/server.env", "T8K_CHALLENGE_DOMAIN=tractstack.com\n", 0o644)
	h.env["DOMAIN"] = "app.example.com"
	h.env["REDIRECTS"] = "example.com"
	h.env["ALIAS_NAMES"] = "app.example.com"
	if _, _, calls = h.run("setup_ssl_certificates"); !strings.Contains(calls, "--issue -d example.com -d *.app.example.com -d *.example.com --dns dns_cf --server letsencrypt --dnssleep 30"+
		" --challenge-alias no --challenge-alias tractstack.com --challenge-alias no\n") {
		t.Errorf("a wildcard whose plain name was left out:\n%s", calls)
	}

	// A name that has neither a zone of ours nor its record never reaches acme.sh.
	h = newCertHost(t)
	h.env["REDIRECTS"] = "a.com"
	h.env["MISSING_NAMES"] = "a.com"
	out, code, calls = h.run("setup_ssl_certificates")
	if code != 1 || strings.Contains(calls, "acme.sh") || !strings.Contains(out, "No certificate can be ordered: a.com needs one DNS record") {
		t.Errorf("a name with nothing: exit %d\n%s\n%s", code, out, calls)
	}
}

// acme.sh already holds a valid certificate for the names (status 2): no new order, the
// install goes on. Any other failure stops the run and shows acme.sh's own last lines.
func TestCertificateIssueOutcomes(t *testing.T) {
	h := newCertHost(t)
	h.env["ISSUE_STATUS"] = "2"
	out, code, calls := h.run("setup_ssl_certificates")
	if code != 0 || !strings.Contains(calls, "--install-cert") {
		t.Errorf("status 2 from --issue: exit %d\n%s\n%s", code, out, calls)
	}

	for _, status := range []string{"1", "3"} {
		h = newCertHost(t)
		h.env["ISSUE_STATUS"] = status
		out, code, calls = h.run("setup_ssl_certificates")
		if code != 1 {
			t.Errorf("status %s from --issue: exit %d, want 1\n%s", status, code, out)
		}
		wantAll(t, "output", out, "acme.sh could not issue the certificate for example.com (status "+status+"). Its last lines:")
		// Once as acme.sh says it, once more under the failure message.
		if n := strings.Count(out, "acme: the reason it failed"); n != 2 {
			t.Errorf("acme.sh's reason is shown %d times, want 2:\n%s", n, out)
		}
		wantNone(t, "output", out, "RETURNED", "manual")
		wantNone(t, "calls", calls, "--install-cert", "dns_manual")
		if strings.Count(calls, "--issue") != 1 {
			t.Errorf("--issue was tried again:\n%s", calls)
		}
	}

	h = newCertHost(t)
	h.env["INSTALL_STATUS"] = "1"
	if out, code, _ := h.run("setup_ssl_certificates"); code != 1 || !strings.Contains(out, "acme.sh could not install the certificate") {
		t.Errorf("--install-cert fails: exit %d\n%s", code, out)
	}

	// acme.sh reports success but the hook put nothing in the live folder.
	h = newCertHost(t)
	h.env["HOOK_COPIES_NOTHING"] = "yes"
	if out, code, _ := h.run("setup_ssl_certificates"); code != 1 || !strings.Contains(out, "its files are not in /home/t8k/sites/mysite/certs") {
		t.Errorf("no files after the install: exit %d\n%s", code, out)
	}
}

// A certificate root already holds for the domain is not ordered again; acme.sh still
// installs it into this site, with the hook. No usable Cloudflare file and no
// certificate: the run stops, with no fallback.
func TestCertificateAlreadyInstalledOrNoToken(t *testing.T) {
	h := newCertHost(t)
	h.write("etc-t8k/certs/example.com/fullchain.pem", "x", 0o644)
	h.write("etc-t8k/certs/example.com/privkey.pem", "x", 0o600)
	h.write("sans", "example.com\n*.example.com\n", 0o644)
	os.Remove(filepath.Join(h.dir, "cloudflare.ini"))
	out, code, calls := h.run("setup_ssl_certificates")
	if code != 0 || strings.Contains(calls, "--issue") || strings.Count(calls, "--install-cert") != 1 || !strings.Contains(out, "is already in") {
		t.Errorf("already held: exit %d\n%s\n%s", code, out, calls)
	}

	for _, secrets := range []string{"", "dns_cloudflare_account_id = acct-9\n", "dns_cloudflare_api_token = \n"} {
		h = newCertHost(t)
		if secrets == "" {
			os.Remove(filepath.Join(h.dir, "cloudflare.ini"))
		} else {
			h.write("cloudflare.ini", secrets, 0o600)
		}
		out, code, calls = h.run("setup_ssl_certificates")
		if code != 1 || strings.Contains(calls, "acme.sh") || !strings.Contains(out, "holds no Cloudflare API token") {
			t.Errorf("secrets %q: exit %d\n%s\n%s", secrets, code, out, calls)
		}
	}
	wantNone(t, "t8k-install.sh", installerSource(t), "dns_manual", "manual DNS", "manual challenge",
		"get.acme.sh", "/home/t8k/.acme.sh", "/home/t8k/.secrets", "T8K_SECRETS", "/home/t8k/etc/letsencrypt")
}

// acme.sh is installed for root at the pinned release, from that release's download,
// and only when that release is not there already.
func TestAcmeInstalledAtPinnedRelease(t *testing.T) {
	version := requiredVersion(t, "ACME_SH_VERSION")

	h := newCertHost(t)
	out, code, calls := h.run("install_acme_sh")
	if code != 0 || strings.Contains(calls, "root shell") || !strings.Contains(out, "acme.sh "+version+" is installed for root") {
		t.Errorf("pinned release present: exit %d\n%s\n%s", code, out, calls)
	}

	// Another release, or none: the pinned one is downloaded and installed.
	for _, present := range []string{"VER=3.0.1\n", ""} {
		h = newCertHost(t)
		if present == "" {
			os.RemoveAll(filepath.Join(h.dir, "acme-home"))
		} else {
			h.write("acme-home/acme.sh", "#!/bin/bash\n"+present, 0o755)
		}
		// curl and tar for the root shell: the "download" unpacks to the pretend acme.sh.
		h.write("bin/curl", "#!/bin/bash\necho \"curl $*\" >>\"$CALLS\"\n", 0o755)
		h.write("bin/tar", "#!/bin/bash\ncat >/dev/null\necho \"tar $1 $2\" >>\"$CALLS\"\nmkdir -p \"$3/acme.sh-"+version+"\"\ncp \"$ROOT/pretend-acme.sh\" \"$3/acme.sh-"+version+"/acme.sh\"\n", 0o755)
		h.write("pretend-acme.sh", pretendAcme, 0o755)
		h.env["PATH"] = filepath.Join(h.dir, "bin") + ":" + os.Getenv("PATH")
		out, code, calls = h.run("install_acme_sh")
		if code != 0 {
			t.Fatalf("present %q: exit %d\n%s\n%s", present, code, out, calls)
		}
		wantAll(t, "calls", calls,
			"curl -fsSL https://github.com/acmesh-official/acme.sh/archive/refs/tags/"+version+".tar.gz\n",
			"tar -xz -C\n",
			"acme.sh --install --home $ROOT/acme-home\n")
	}
}

// renderCertHook returns the hook the installer writes, and the same hook pointed at a
// temp store and live folder with runuser and systemctl replaced.
func renderCertHook(t *testing.T) (h *certHost, hook, local string) {
	t.Helper()
	h = newCertHost(t)
	if out, code, _ := h.run("write_cert_hook"); code != 0 {
		t.Fatalf("write_cert_hook: exit %d\n%s", code, out)
	}
	raw, err := os.ReadFile(filepath.Join(h.dir, "etc-t8k/cert-hook.sh"))
	if err != nil {
		t.Fatal(err)
	}
	hook = string(raw)
	local = strings.ReplaceAll(hook, "/etc/t8k/certs", filepath.Join(h.dir, "store"))
	local = strings.ReplaceAll(local, "/home/t8k/sites", filepath.Join(h.dir, "t8k-sites"))
	local = strings.Replace(local, "PATH=/usr/sbin:/usr/bin:/sbin:/bin\n", "", 1)
	h.write("bin/runuser", "#!/bin/bash\necho \"runuser $1 $2 $3\" >>\"$CALLS\"\nshift 3\nexec \"$@\"\n", 0o755)
	h.write("bin/systemctl", "#!/bin/bash\necho \"systemctl $*\" >>\"$CALLS\"\n", 0o755)
	h.env["PATH"] = filepath.Join(h.dir, "bin") + ":" + os.Getenv("PATH")
	return h, hook, local
}

func (h *certHost) runHook(local string, args ...string) (string, int, string) {
	h.t.Helper()
	h.write("calls", "", 0o644)
	var env []string
	for k, v := range h.env {
		env = append(env, k+"="+v)
	}
	out, code := runBashScript(h.t, h.dir, "hook.sh", local, env, args...)
	calls, _ := os.ReadFile(filepath.Join(h.dir, "calls"))
	return out, code, string(calls)
}

// The renewal hook hands the new key and certificate to the t8k user: it is the t8k
// user that writes into /home/t8k, both new files are written before either replaces
// the old one, and nginx is reloaded after.
func TestCertHookHandsFilesToT8K(t *testing.T) {
	h, hook, local := renderCertHook(t)
	wantAll(t, "hook", hook, "#!/bin/bash\n", "set -euo pipefail\n", "PATH=/usr/sbin:/usr/bin:/sbin:/bin\n",
		`store="/etc/t8k/certs/${domain}"`, `live="/home/t8k/sites/${site}/certs"`, "systemctl reload nginx\n")
	// Root writes nothing under /home/t8k: every line that names the live folder runs as t8k.
	for _, l := range strings.Split(hook, "\n") {
		if strings.Contains(l, "${live}") && !strings.HasPrefix(strings.TrimSpace(l), "runuser -u t8k -- ") {
			t.Errorf("the hook touches the live folder as root: %s", l)
		}
	}
	wantNone(t, "hook", hook, "chown", "cp ", "sudo")

	h.write("store/example.com/privkey.pem", "NEW KEY\n", 0o600)
	h.write("store/example.com/fullchain.pem", "NEW CHAIN\n", 0o644)
	h.write("t8k-sites/mysite/certs/privkey.pem", "OLD KEY\n", 0o600)
	h.write("t8k-sites/mysite/certs/fullchain.pem", "OLD CHAIN\n", 0o600)
	h.write("t8k-sites/other/certs/privkey.pem", "OTHER SITE'S KEY\n", 0o600)
	out, code, calls := h.runHook(local, "example.com", "mysite")
	if code != 0 {
		t.Fatalf("hook: exit %d\n%s", code, out)
	}
	for name, want := range map[string]string{"privkey.pem": "NEW KEY\n", "fullchain.pem": "NEW CHAIN\n"} {
		path := filepath.Join(h.dir, "t8k-sites/mysite/certs", name)
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Errorf("%s holds %q (%v), want %q", name, got, err, want)
		}
		if info, _ := os.Stat(path); info != nil && info.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v, want 600", name, info.Mode().Perm())
		}
		if _, err := os.Stat(path + ".new"); !os.IsNotExist(err) {
			t.Errorf("%s.new was left behind", name)
		}
	}
	if strings.Count(calls, "runuser -u t8k --\n") != 4 || !strings.HasSuffix(calls, "systemctl reload nginx\n") {
		t.Errorf("hook calls:\n%s", calls)
	}

	// A renewal whose certificate is missing from the store replaces neither file and
	// does not reload nginx.
	h.write("store/example.com/privkey.pem", "NEWER KEY\n", 0o600)
	os.Remove(filepath.Join(h.dir, "store/example.com/fullchain.pem"))
	out, code, calls = h.runHook(local, "example.com", "mysite")
	if code == 0 || strings.Contains(calls, "systemctl") {
		t.Errorf("hook with a file missing: exit %d\n%s\n%s", code, out, calls)
	}
	for name, want := range map[string]string{"privkey.pem": "NEW KEY\n", "fullchain.pem": "NEW CHAIN\n"} {
		if got, _ := os.ReadFile(filepath.Join(h.dir, "t8k-sites/mysite/certs", name)); string(got) != want {
			t.Errorf("after a failed hook %s holds %q, want %q still", name, got, want)
		}
	}

	// Anything that is not a domain is refused before a path is built from it.
	// (Each of these names a folder that exists, so only the check refuses it.)
	h.write("store/example.com/fullchain.pem", "NEW CHAIN\n", 0o644)
	for _, dir := range []string{"store/Example.com", "store/-x.com", "store/x", "t8k-sites/Mysite/certs", "t8k-sites/-ab/certs", "t8k-sites/ab-/certs"} {
		h.write(dir+"/privkey.pem", "K\n", 0o600)
		h.write(dir+"/fullchain.pem", "C\n", 0o600)
	}
	for _, bad := range []string{"", "../../etc", "x/../example.com", "example.com/", "Example.com", "x;id", "-x.com"} {
		out, code, calls = h.runHook(local, bad, "mysite")
		if code == 0 || calls != "" {
			t.Errorf("hook domain %q: exit %d, calls %q\n%s", bad, code, calls, out)
		}
	}
	// The site is a site id, or nothing is copied: the certificate goes to one site.
	for _, bad := range []string{"", "Mysite", "-ab", "ab-", "../other", "mysite/../other", "a", "my site"} {
		out, code, calls = h.runHook(local, "example.com", bad)
		if code == 0 || calls != "" {
			t.Errorf("hook site %q: exit %d, calls %q\n%s", bad, code, calls, out)
		}
	}
	if got, _ := os.ReadFile(filepath.Join(h.dir, "t8k-sites/other/certs/privkey.pem")); string(got) != "OTHER SITE'S KEY\n" {
		t.Errorf("another site's key was changed: %q", got)
	}
}
