package scriptstest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The tests of t8k-domains.sh. The script is sourced, never run whole: its own functions
// and the installer functions it takes by name run as written, against a pretend server
// in a temp folder. Root, the t8k user, nginx, acme.sh, curl and DNS are stand-ins.

// domainsHost is a pretend server with one installed site.
type domainsHost struct {
	t   *testing.T
	dir string
	env map[string]string
}

// domainsStandIns are the commands of the pretend server, as files on PATH, because the
// installer's root shells are real child shells that see no function of the test.
var domainsStandIns = map[string]string{
	// nginx -t passes unless $NGINX_REFUSES is set; with "once", only the first time.
	"nginx": `#!/bin/bash
echo "nginx $*" >>"$CALLS"
if [[ "${NGINX_REFUSES:-}" == "once" && ! -e "$ROOT/nginx-refused" ]]; then
  touch "$ROOT/nginx-refused"
  echo "nginx: [emerg] a refusal for the test" >&2
  exit 1
fi
if [[ "${NGINX_REFUSES:-}" == "always" ]]; then
  echo "nginx: [emerg] a refusal for the test" >&2
  exit 1
fi
`,
	// curl answers for Cloudflare's zones, for a site and its /health, and for a redirect
	// domain's /t8k-check. --resolve marks a question put to this machine itself.
	"curl": `#!/bin/bash
echo "curl $*" >>"$CALLS"
url="${*: -1}"
format=""
here=false
while [[ $# -gt 0 ]]; do
  case "$1" in
  -w) format="$2" ;;
  --resolve) here=true ;;
  esac
  shift
done
if [[ "$url" == https://api.cloudflare.com/* ]]; then
  cat >/dev/null
  name="${url#*name=}"
  name="${name%%&*}"
  if [[ " ${ZONES:-} " == *" $name "* ]]; then
    echo "{\"success\":true,\"result\":[{\"id\":\"z\",\"name\":\"$name\"}],\"result_info\":{\"total_count\":1}}"
  else
    echo "{\"success\":true,\"result\":[],\"result_info\":{\"total_count\":0}}"
  fi
  exit 0
fi
host="${url#https://}"
host="${host%%[:/]*}"
if [[ "$here" == false && " ${UNREACHABLE:-} " == *" $host "* ]]; then
  if [[ "$format" == *redirect_url* ]]; then printf '000 '; else printf '000'; fi
  exit 7
fi
status=200
redirect=""
if [[ "$url" == */t8k-check ]]; then
  # What the nginx files in place would answer: each server block that redirects, by its
  # names. An exact name is preferred to a wildcard and to a pattern, as nginx prefers it.
  blocks=$(awk '
    /^ *server_name /{ names=$0; sub(/^ *server_name /, "", names); sub(/;$/, "", names) }
    /^ *return 301 https:\/\//{ t=$3; sub(/^https:\/\//, "", t); sub(/\$request_uri;$/, "", t)
      if (t !~ /^\$host/) { n=split(names, a, " "); for (i=1; i<=n; i++) print a[i], t } }
  ' "$NGINX_DIR"/sites-enabled/*.conf 2>/dev/null)
  found=""
  while read -r token target; do
    [[ "$token" == "$host" ]] && found="$target"
  done <<<"$blocks"
  if [[ -z "$found" ]]; then
    while read -r token target; do
      case "$token" in
      "~^([^.]+)"*)
        base="${token#'~^([^.]+)\.'}"
        base="${base%\$}"
        base="${base//\\./.}"
        if [[ "$host" == *".$base" && "${host%".$base"}" != *.* ]]; then
          found="${host%".$base"}.${target#\$1.}"
        fi
        ;;
      "*."*)
        [[ "$host" == *".${token#\*.}" ]] && found="$target"
        ;;
      esac
    done <<<"$blocks"
  fi
  if [[ -n "$found" ]]; then
    status=301
    redirect="https://${found}/t8k-check"
  fi
  if [[ " ${WRONG_REDIRECT:-} " == *" $host "* ]]; then
    status=301
    redirect="https://elsewhere.example/t8k-check"
  fi
elif [[ -n "${SITE_DOWN:-}" ]]; then
  status=502
elif [[ -n "${SITE_MAINT:-}" && "$url" == "https://$host/" ]]; then
  status=302
  redirect="https://$host/maint?from=%2F"
fi
if [[ "$format" == *redirect_url* ]]; then
  printf '%s %s' "$status" "$redirect"
else
  printf '%s' "$status"
fi
`,
	// acme.sh: --issue records the names; --install-cert writes a pretend certificate
	// that lists them into root's store and, as the hook would, into the site.
	"acme.sh": `#!/bin/bash
echo "acme.sh $*" >>"$CALLS"
echo "  env SUDO_COMMAND=${SUDO_COMMAND-unset} SUDO_USER=${SUDO_USER-unset}" >>"$CALLS"
names=()
key="" site="" tenant=""
args=("$@")
for ((i = 0; i < ${#args[@]}; i++)); do
  case "${args[i]}" in
  -d) names+=("${args[i + 1]}") ;;
  --key-file) key="${args[i + 1]}" ;;
  --reloadcmd) read -r _ _ site tenant <<<"${args[i + 1]}" ;;
  esac
done
case " $* " in
*" --issue "*)
  if [[ "${ISSUE_STATUS:-0}" != 0 ]]; then
    exit "$ISSUE_STATUS"
  fi
  mkdir -p "$ROOT/acme-home/${names[0]}_ecc"
  rest=$(IFS=,; echo "${names[*]:1}")
  aliases=""
  for ((i = 0; i < ${#args[@]}; i++)); do
    if [[ "${args[i]}" == "--challenge-alias" ]]; then aliases+="${args[i + 1]},"; fi
  done
  printf "Le_Domain='%s'\nLe_Alt='%s'\nLe_ChallengeAlias='%s'\n" "${names[0]}" "$rest" "$aliases" >"$ROOT/acme-home/${names[0]}_ecc/${names[0]}.conf"
  ;;
*" --install-cert "*)
  conf="$ROOT/acme-home/${names[0]}_ecc/${names[0]}.conf"
  store=$(dirname "$key")
  mkdir -p "$store"
  { sed -n "s/^Le_Domain='\(.*\)'$/\1/p" "$conf"; sed -n "s/^Le_Alt='\(.*\)'$/\1/p" "$conf" | tr ',' '\n'; } >"$store/fullchain.pem"
  touch "$store/privkey.pem"
  hook=$(printf '%s' "$ROOT/etc-t8k/cert-hook.sh ${names[0]} $site${tenant:+ $tenant}" | base64 -w0)
  echo "Le_ReloadCmd='__ACME_BASE64__START_${hook}__ACME_BASE64__END_'" >>"$conf"
  live="$T8K_HOME/sites/$site/certs${tenant:+/tenants/$tenant}"
  mkdir -p "$live"
  cp "$store/fullchain.pem" "$store/privkey.pem" "$live/"
  ;;
*" --remove "*)
  exit "${REMOVE_STATUS:-0}"
  ;;
esac
`,
	// dig answers what _acme-challenge.<name> is a CNAME to, from $RECORDS: words of
	// "<name>=<target>". With $NO_RESOLVER no resolver can be reached.
	"dig": `#!/bin/bash
echo "dig $*" >>"$CALLS"
if [[ -n "${NO_RESOLVER:-}" ]]; then
  echo ";; communications error: timed out"
  exit 9
fi
name=""
for arg in "$@"; do
  if [[ "$arg" == _acme-challenge.* ]]; then name="${arg#_acme-challenge.}"; fi
done
for word in ${RECORDS:-}; do
  if [[ "${word%%=*}" == "$name" ]]; then echo "${word#*=}."; fi
done
`,
	// openssl: a pretend certificate is a list of names; it is never close to its last day
	// unless $CERT_EXPIRING is set.
	"openssl": `#!/bin/bash
case " $* " in
*" -checkend "*) cat >/dev/null; [[ -z "${CERT_EXPIRING:-}" ]] ;;
*" -enddate "*) cat >/dev/null; echo "notAfter=Mar  1 00:00:00 2027 GMT" ;;
*) cat ;;
esac
`,
}

// domainsOverrides replace, after the installer's functions are taken, the few that ask
// the real system: who runs the script, the t8k user, DNS, and the other sites.
const domainsOverrides = `
whoami() { echo root; }
runuser() { shift 3; "$@"; }
systemctl() { echo "systemctl $*" >>"$CALLS"; }
sudo() {
  if [[ "$1" == "-H" ]]; then
    shift
  fi
  SUDO_COMMAND="/bin/bash -s" SUDO_USER=someone SUDO_UID=1000 SUDO_GID=1000 "$@"
}
sites_names() {
  local dir site domain redirects kind record
  for dir in "$T8K_HOME"/sites/*/; do
    site=$(basename "$dir")
    domain=$(sed -n 's/^T8K_DOMAIN=//p' "${dir}site.env" | head -1)
    redirects=$(sed -n 's/^T8K_REDIRECT_DOMAINS=//p' "${dir}site.env" | head -1)
    kind=single
    if grep -q '^ENABLE_MULTI_TENANT=true$' "${dir}src/tractstack-go/.env" 2>/dev/null; then kind=multi; fi
    echo "$site $kind ${domain:--} ${redirects:--}"
    for record in "${dir}"tenant-domains/*.env; do
      [[ -f "$record" ]] || continue
      domain=$(sed -n 's/^T8K_DOMAIN=//p' "$record" | head -1)
      redirects=$(sed -n 's/^T8K_REDIRECT_DOMAINS=//p' "$record" | head -1)
      echo "${site}/$(basename "$record" .env) tenant ${domain:--} ${redirects:--}"
    done
  done
}
resolve_name() {
  echo "resolve $1" >>"$CALLS"
  local line
  while read -r line; do
    set -- "$1" $line
    if [[ "${2:-}" == "$1" ]] || [[ "${2:-}" == "*."* && "$1" == t8k-probe-*".${2#\*.}" ]]; then
      shift 2
      printf 'v4 %s\n' "$@"
      return 0
    fi
    set -- "$1"
  done <<<"${RESOLVED:-}"
  return 1
}
# A pretend certificate file is its list of names.
certificate_sans() { cat "$1" 2>/dev/null || true; }
`

func newDomainsHost(t *testing.T) *domainsHost {
	t.Helper()
	dir := t.TempDir()
	h := &domainsHost{t: t, dir: dir, env: map[string]string{
		"ROOT":                        dir,
		"CALLS":                       filepath.Join(dir, "calls"),
		"T8K_HOME":                    filepath.Join(dir, "home"),
		"NGINX_DIR":                   filepath.Join(dir, "nginx"),
		"T8K_DOMAINS_LOCK":            filepath.Join(dir, "lock", "t8k-domains.lock"),
		"T8K_ACME_HOME":               filepath.Join(dir, "acme-home"),
		"T8K_CERT_STORE":              filepath.Join(dir, "etc-t8k", "certs"),
		"T8K_CERT_HOOK":               filepath.Join(dir, "etc-t8k", "cert-hook.sh"),
		"T8K_CLOUDFLARE_SECRETS_FILE": filepath.Join(dir, "cloudflare.ini"),
		"T8K_NGINX_BINARY":            filepath.Join(dir, "bin", "nginx"),
		"T8K_SERVER_ENV_FILE":         filepath.Join(dir, "etc-t8k", "server.env"),
		"PATH":                        filepath.Join(dir, "bin") + ":" + os.Getenv("PATH"),
		"ZONES":                       "example.com a.com b.ca other.org",
		"RESOLVED":                    "example.com 203.0.113.10\na.com 203.0.113.10\nb.ca 203.0.113.10\nwww.a.com 203.0.113.10",
	}}
	installer, err := filepath.Abs("../scripts/t8k-install.sh")
	if err != nil {
		t.Fatal(err)
	}
	h.env["T8K_INSTALLER"] = installer
	for name, body := range domainsStandIns {
		h.write(filepath.Join("bin", name), body, 0o755)
	}
	h.write("acme-home/acme.sh", domainsStandIns["acme.sh"], 0o755)
	h.write("cloudflare.ini", "dns_cloudflare_api_token = tok-123\n", 0o600)
	h.write("calls", "", 0o644)
	return h
}

func (h *domainsHost) write(rel, content string, mode os.FileMode) {
	h.t.Helper()
	path := filepath.Join(h.dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		h.t.Fatal(err)
	}
}

func (h *domainsHost) read(rel string) string {
	b, err := os.ReadFile(filepath.Join(h.dir, rel))
	if err != nil {
		return ""
	}
	return string(b)
}

func (h *domainsHost) exists(rel string) bool {
	_, err := os.Lstat(filepath.Join(h.dir, rel))
	return err == nil
}

// site installs a pretend site as an installer of before this script left it: a
// site.env with the two lines of old, its Go and frontend .env, the nginx file an older
// installer wrote, and a certificate for the domain in acme.sh, root's store and the
// site. kind is "single" or "multi".
func (h *domainsHost) site(id, domain, kind string) {
	h.t.Helper()
	base := "home/sites/" + id + "/"
	h.write(base+"site.env", "# Written by prod-migrate.sh.\nPORT=20001\nT8K_DOMAIN="+domain+"\n", 0o644)
	multi := "false"
	if kind == "multi" {
		multi = "true"
	}
	h.write(base+"src/tractstack-go/.env", "PORT=10001\nENABLE_MULTI_TENANT="+multi+"\n", 0o644)
	h.write(base+"src/my-tractstack/.env", "PUBLIC_GO_BACKEND=\"https://"+domain+":10001\"\n", 0o644)
	h.write("nginx/sites-available/t8k-"+id+".conf", "# an older installer's file\nserver { server_name "+domain+" www."+domain+"; }\n", 0o644)
	if err := os.MkdirAll(filepath.Join(h.dir, "nginx/sites-enabled"), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(h.dir, "nginx/sites-available/t8k-"+id+".conf"), filepath.Join(h.dir, "nginx/sites-enabled/t8k-"+id+".conf")); err != nil {
		h.t.Fatal(err)
	}
	cert := domain + "\n*." + domain + "\n"
	h.write("etc-t8k/certs/"+domain+"/fullchain.pem", cert, 0o644)
	h.write("etc-t8k/certs/"+domain+"/privkey.pem", "", 0o600)
	h.write(base+"certs/fullchain.pem", cert, 0o644)
	h.write(base+"certs/privkey.pem", "", 0o600)
	hook := "__ACME_BASE64__START_" + base64Of(filepath.Join(h.dir, "etc-t8k", "cert-hook.sh")+" "+domain+" "+id) + "__ACME_BASE64__END_"
	h.write("acme-home/"+domain+"_ecc/"+domain+".conf", "Le_Domain='"+domain+"'\nLe_Alt='*."+domain+"'\nLe_ReloadCmd='"+hook+"'\n", 0o644)
}

func base64Of(s string) string {
	const table = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	var out strings.Builder
	b := []byte(s)
	for i := 0; i < len(b); i += 3 {
		var n uint32
		chunk := b[i:min(i+3, len(b))]
		for j := 0; j < 3; j++ {
			n <<= 8
			if j < len(chunk) {
				n |= uint32(chunk[j])
			}
		}
		for j := 0; j < 4; j++ {
			if j <= len(chunk) {
				out.WriteByte(table[(n>>(18-6*j))&63])
			} else {
				out.WriteByte('=')
			}
		}
	}
	return out.String()
}

// run sources the script and runs it as its main does, with the stand-ins put in after
// the installer's functions are taken. It returns the output, the exit code and the
// recorded calls.
func (h *domainsHost) run(args string) (string, int, string) {
	h.t.Helper()
	script, err := filepath.Abs("../scripts/t8k-domains.sh")
	if err != nil {
		h.t.Fatal(err)
	}
	body := "source " + script + "\nRED='' GREEN='' BLUE='' YELLOW='' WHITE='' RESET=''\nRETRY_SLEEP=0\nwhoami() { echo root; }\nparse_args " + args + "\ncheck_root\nload_installer\n" + domainsOverrides + "\nrun_action\necho RETURNED\n"
	h.write("calls", "", 0o644)
	os.Remove(filepath.Join(h.dir, "nginx-refused"))
	var env []string
	for k, v := range h.env {
		env = append(env, k+"="+v)
	}
	out, code := runBashScript(h.t, h.dir, "domains.sh", body, env)
	return strings.ReplaceAll(out, h.dir, "$ROOT"), code, strings.ReplaceAll(h.read("calls"), h.dir, "$ROOT")
}

// kept lists what the run kept in removed/, as paths under the one folder of the run.
func (h *domainsHost) kept() []string {
	var names []string
	root := filepath.Join(h.dir, "home", "removed")
	filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			rel, _ := filepath.Rel(root, path)
			names = append(names, rel[strings.Index(rel, string(filepath.Separator))+1:])
		}
		return nil
	})
	sort.Strings(names)
	return names
}

// Sourcing the script runs nothing, and it names acme.sh's file in one place only: the
// function that clears sudo's variables before every call.
func TestDomainsSourcedDoesNotRun(t *testing.T) {
	h := newDomainsHost(t)
	script, _ := filepath.Abs("../scripts/t8k-domains.sh")
	out, code := runBashScript(t, h.dir, "source.sh", "source "+script+"\necho SOURCED\n", nil)
	if code != 0 || out != "SOURCED\n" {
		t.Errorf("sourcing the script: exit %d\n%s", code, out)
	}
	src, err := os.ReadFile("../scripts/t8k-domains.sh")
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range strings.Split(string(src), "\n") {
		if strings.Contains(line, "/acme.sh") && !strings.HasPrefix(strings.TrimSpace(line), "#") &&
			!strings.Contains(line, `env -u SUDO_COMMAND -u SUDO_USER -u SUDO_UID -u SUDO_GID "${ACME_HOME}/acme.sh"`) {
			t.Errorf("line %d calls acme.sh outside the acme function: %s", i+1, line)
		}
	}
}

// Every function the script takes from the installer comes out as the tests' own
// extractor returns it, and an installer that lacks one stops the run before anything.
func TestDomainsTakesInstallerFunctions(t *testing.T) {
	h := newDomainsHost(t)
	script, _ := filepath.Abs("../scripts/t8k-domains.sh")
	names := "valid_hostname resolve_name cloudflare_secrets_usable cloudflare_zone_of name_points_here name_extras " +
		"redirect_answers sites_names redirect_names_fault certificate_order certificate_name certificate_sans " +
		"certificate_holds certificate_is_held server_challenge_domain challenge_domain_fault set_server_challenge_domain " +
		"challenge_record_of name_challenge sudoers_line issue_certificate install_certificate nginx_site_file nginx_redirects_file nginx_tenant_file write_cert_hook"
	var env []string
	for k, v := range h.env {
		env = append(env, k+"="+v)
	}
	for _, name := range strings.Fields(names) {
		out, code := runBashScript(t, h.dir, "take.sh", "source "+script+"\ninstaller_function "+name+"\n", env)
		if want := installerFunctions(t, name); code != 0 || out != want {
			t.Errorf("installer_function %s: exit %d, and not the text the tests' extractor returns", name, code)
		}
	}
	// The list the script takes is the list tested here.
	out, _ := runBashScript(t, h.dir, "list.sh", "source "+script+"\necho \"${INSTALLER_FUNCTIONS[*]}\"\n", env)
	if strings.TrimSpace(out) != names {
		t.Errorf("the script takes %q; this test knows %q", strings.TrimSpace(out), names)
	}

	src, err := os.ReadFile("../scripts/t8k-install.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, missing := range []string{"nginx_redirects_file() {", "CERT_STORE="} {
		h := newDomainsHost(t)
		h.site("mysite", "example.com", "single")
		h.write("old-installer.sh", strings.Replace(string(src), missing, "gone_"+missing, 1), 0o755)
		h.env["T8K_INSTALLER"] = filepath.Join(h.dir, "old-installer.sh")
		out, code, calls := h.run("site mysite --redirect-domain a.com")
		if code != 1 || !strings.Contains(out, "The installer beside this script is not the one it was released with") || calls != "" {
			t.Errorf("an installer without %q: exit %d\n%s\n%s", missing, code, out, calls)
		}
	}
}

func TestDomainsArguments(t *testing.T) {
	cases := []struct {
		args string
		code int
		want string
	}{
		{"site mysite", 0, "ACTION=show site=mysite"},
		{"main", 0, "ACTION=show site=default"},
		{"site mysite --redirect-domain a.com --redirect-domain=b.ca", 0, "ACTION=set site=mysite redirects=a.com b.ca rewrite=false"},
		{"site mysite --no-redirect-domains", 0, "ACTION=set site=mysite redirects= rewrite=false"},
		{"site mysite --rewrite-nginx", 0, "ACTION=rewrite site=mysite redirects= rewrite=true"},
		{"site mysite --redirect-domain a.com --rewrite-nginx --non-interactive --standby", 0, "ACTION=set site=mysite redirects=a.com rewrite=true standby=true quiet=true"},
		{"site mysite --verify", 0, "ACTION=verify site=mysite"},
		{"site", 1, "Site ID required after 'site'"},
		{"site -ab", 1, "Not a site ID: -ab"},
		{"site My_Site", 1, "Not a site ID: My_Site"},
		{"--verify", 1, "Name the site: site <site-id>"},
		{"site mysite --frobnicate", 1, "Unknown option: --frobnicate"},
		{"site mysite --redirect-domain", 1, "--redirect-domain requires a domain name"},
		{"site mysite --redirect-domain --verify", 1, "--redirect-domain requires a domain name"},
		{"site mysite --redirect-domain=", 1, "--redirect-domain requires a domain name"},
		{"site mysite --redirect-domain a.com --no-redirect-domains", 1, "cannot be given together"},
		{"site mysite --verify --rewrite-nginx", 1, "--verify changes nothing: give it alone"},
		{"site mysite --verify --redirect-domain a.com", 1, "--verify changes nothing: give it alone"},
	}
	script, _ := filepath.Abs("../scripts/t8k-domains.sh")
	for _, c := range cases {
		body := "source " + script + "\nparse_args " + c.args +
			"\necho \"ACTION=$ACTION site=$TARGET_SITE redirects=${NEW_REDIRECTS[*]} rewrite=$REWRITE_NGINX standby=$STANDBY quiet=$NON_INTERACTIVE\"\n"
		out, code := runBashScript(t, t.TempDir(), "args.sh", body, nil)
		if code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("%q: exit %d, want %d with %q\n%s", c.args, code, c.code, c.want, out)
		}
	}
}

// A redirect domain is added: the checks, then the certificate, then the redirects file
// and the reload, then site.env, then the proof. Nothing of the site's own file changes.
func TestDomainsAddRedirectDomain(t *testing.T) {
	h := newDomainsHost(t)
	h.site("mysite", "example.com", "single")
	siteFile := h.read("nginx/sites-available/t8k-mysite.conf")
	out, code, calls := h.run("site mysite --redirect-domain a.com")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, calls)
	}
	wantAll(t, "calls", calls,
		"zones?name=a.com\n",
		"resolve a.com\n",
		"acme.sh --home $ROOT/acme-home --issue -d example.com -d a.com -d *.example.com -d *.a.com --dns dns_cf --server letsencrypt --dnssleep 30\n",
		"acme.sh --home $ROOT/acme-home --install-cert --force -d example.com -d *.example.com --key-file $ROOT/etc-t8k/certs/example.com/privkey.pem",
		"--reloadcmd $ROOT/etc-t8k/cert-hook.sh example.com mysite\n",
		"nginx -t\n", "systemctl reload nginx\n",
		"--resolve a.com:443:127.0.0.1 https://a.com/t8k-check\n")
	// acme.sh never sees sudo, though the script is always started through it.
	wantNone(t, "calls", calls, "SUDO_COMMAND=/bin/bash", "SUDO_USER=someone", "tok-123", "--remove")
	order := []string{"zones?name=a.com", "--issue", "--install-cert", "nginx -t", "systemctl reload nginx", "https://a.com/t8k-check"}
	last := -1
	for _, step := range order {
		at := strings.Index(calls, step)
		if at < last {
			t.Errorf("%q happens before the step ahead of it:\n%s", step, calls)
		}
		last = at
	}
	// Only the new name is asked where it points: not www, not a made-up subdomain. Every
	// name of the order is asked how its challenge is answered, the domain included.
	wantNone(t, "calls", calls, "resolve www.", "resolve t8k-probe", "--challenge-alias")
	wantAll(t, "calls", calls, "zones?name=example.com\n")

	if got, want := h.read("nginx/sites-available/t8k-mysite-redirects.conf"), renderRedirects(t, "dedicated", "a.com"); got != want {
		t.Errorf("the redirects file:\n%s\nwant:\n%s", got, want)
	}
	if !h.exists("nginx/sites-enabled/t8k-mysite-redirects.conf") {
		t.Error("the redirects file is not linked")
	}
	if h.read("nginx/sites-available/t8k-mysite.conf") != siteFile {
		t.Error("the site's own nginx file was touched by a change of redirect domains")
	}
	if got := h.read("home/sites/mysite/site.env"); got != "# Written by prod-migrate.sh.\nPORT=20001\nT8K_DOMAIN=example.com\nT8K_REDIRECT_DOMAINS=a.com\nT8K_CERT_NAME=example.com\n" {
		t.Errorf("site.env:\n%s", got)
	}
	if got := h.read("home/sites/mysite/certs/fullchain.pem"); got != "example.com\na.com\n*.example.com\n*.a.com\n" {
		t.Errorf("the site's certificate:\n%s", got)
	}
	wantAll(t, "output", out, "a.com redirects to https://example.com", "Site mysite: domain example.com; redirect domains: a.com", "RETURNED")
	if kept := h.kept(); len(kept) != 1 || kept[0] != "site.env" {
		t.Errorf("kept: %v, want the old site.env", kept)
	}

	// The same list again: nothing is ordered and nothing is written.
	before := h.read("home/sites/mysite/site.env")
	out, code, calls = h.run("site mysite --redirect-domain a.com")
	if code != 0 || !strings.Contains(out, "Nothing to change") {
		t.Errorf("the same list again: exit %d\n%s", code, out)
	}
	wantNone(t, "calls", calls, "acme.sh", "nginx", "systemctl", "zones?")
	if h.read("home/sites/mysite/site.env") != before {
		t.Error("site.env was written though nothing changed")
	}
}

// One name is added and one removed in the same run: the first certificate still holds
// the name that goes, and the certificate for the new list alone is ordered last.
func TestDomainsAddAndRemove(t *testing.T) {
	h := newDomainsHost(t)
	h.site("mysite", "example.com", "single")
	if out, code, _ := h.run("site mysite --redirect-domain a.com"); code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	out, code, calls := h.run("site mysite --redirect-domain b.ca")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, calls)
	}
	first := "--issue -d example.com -d a.com -d b.ca -d *.example.com -d *.a.com -d *.b.ca "
	second := "--issue -d example.com -d b.ca -d *.example.com -d *.b.ca "
	wantAll(t, "calls", calls, first, second)
	if !(strings.Index(calls, first) < strings.Index(calls, "nginx -t") && strings.Index(calls, "nginx -t") < strings.Index(calls, second)) {
		t.Errorf("the order is not: certificate with every name, nginx, certificate for the new list:\n%s", calls)
	}
	wantNone(t, "calls", calls, "--remove", "resolve a.com\n")
	if got := h.read("nginx/sites-available/t8k-mysite-redirects.conf"); got != renderRedirects(t, "dedicated", "b.ca") {
		t.Errorf("the redirects file:\n%s", got)
	}
	if got := h.read("home/sites/mysite/site.env"); !strings.HasSuffix(got, "T8K_REDIRECT_DOMAINS=b.ca\nT8K_CERT_NAME=example.com\n") {
		t.Errorf("site.env:\n%s", got)
	}
	if got := h.read("home/sites/mysite/certs/fullchain.pem"); got != "example.com\nb.ca\n*.example.com\n*.b.ca\n" {
		t.Errorf("the site's certificate:\n%s", got)
	}

	// The last one is removed: file and link go, and the certificate is the domain's alone.
	out, code, calls = h.run("site mysite --no-redirect-domains")
	if code != 0 {
		t.Fatalf("clearing: exit %d\n%s\n%s", code, out, calls)
	}
	if h.exists("nginx/sites-available/t8k-mysite-redirects.conf") || h.exists("nginx/sites-enabled/t8k-mysite-redirects.conf") {
		t.Error("the redirects file is still there with no redirect domain")
	}
	wantAll(t, "calls", calls, "--issue -d example.com -d *.example.com --dns dns_cf", "nginx -t\n")
	if strings.Count(calls, "--issue") != 1 || strings.Index(calls, "nginx -t") > strings.Index(calls, "--issue") {
		t.Errorf("a removal alone orders once, after nginx:\n%s", calls)
	}
	if got := h.read("home/sites/mysite/site.env"); !strings.HasSuffix(got, "T8K_REDIRECT_DOMAINS=\nT8K_CERT_NAME=example.com\n") {
		t.Errorf("site.env:\n%s", got)
	}
	wantAll(t, "output", out, "redirect domains: none")
}

// A redirect domain that is the domain's parent: the certificate gets a new name, the
// site records it, and the certificate under the old name is ended only after the proof.
func TestDomainsParentRedirectDomain(t *testing.T) {
	h := newDomainsHost(t)
	h.site("mysite", "app.example.com", "single")
	h.env["RESOLVED"] = "app.example.com 203.0.113.10\nexample.com 203.0.113.10"
	h.env["SITE_DOMAIN_NOW"] = "app.example.com"
	out, code, calls := h.run("site mysite --redirect-domain example.com")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, calls)
	}
	wantAll(t, "calls", calls,
		"--issue -d example.com -d *.app.example.com -d *.example.com --dns dns_cf",
		"--install-cert --force -d example.com -d *.example.com --key-file $ROOT/etc-t8k/certs/example.com/privkey.pem",
		"--reloadcmd $ROOT/etc-t8k/cert-hook.sh example.com mysite\n",
		"acme.sh --home $ROOT/acme-home --remove -d app.example.com\n")
	if strings.Index(calls, "--remove") < strings.Index(calls, "https://example.com/t8k-check") {
		t.Errorf("the old certificate is ended before the site is proved:\n%s", calls)
	}
	if got := h.read("home/sites/mysite/site.env"); !strings.HasSuffix(got, "T8K_REDIRECT_DOMAINS=example.com\nT8K_CERT_NAME=example.com\n") {
		t.Errorf("site.env:\n%s", got)
	}
	if h.exists("etc-t8k/certs/app.example.com") || h.exists("acme-home/app.example.com_ecc") {
		t.Error("the certificate under its old name is still in root's store or acme.sh")
	}
	kept := strings.Join(h.kept(), " ")
	wantAll(t, "kept", kept, "certificate-certs/app.example.com/fullchain.pem", "certificate-acme-home/app.example.com_ecc/app.example.com.conf")
	wantAll(t, "output", out, "The certificate named app.example.com is ended")

	// The parent is removed again: the certificate goes back to the domain's name.
	out, code, calls = h.run("site mysite --no-redirect-domains")
	if code != 0 {
		t.Fatalf("removing the parent: exit %d\n%s\n%s", code, out, calls)
	}
	wantAll(t, "calls", calls, "--issue -d app.example.com -d *.app.example.com --dns dns_cf", "--remove -d example.com\n")
	if got := h.read("home/sites/mysite/site.env"); !strings.HasSuffix(got, "T8K_REDIRECT_DOMAINS=\nT8K_CERT_NAME=app.example.com\n") {
		t.Errorf("site.env after the parent is removed:\n%s", got)
	}

	// A redirect domain that is the domain's child changes no certificate's name.
	h = newDomainsHost(t)
	h.site("mysite", "example.com", "single")
	h.env["RESOLVED"] = "example.com 203.0.113.10\napp.example.com 203.0.113.10"
	out, code, calls = h.run("site mysite --redirect-domain app.example.com")
	if code != 0 {
		t.Fatalf("child: exit %d\n%s\n%s", code, out, calls)
	}
	wantAll(t, "calls", calls, "--issue -d example.com -d *.example.com -d *.app.example.com --dns dns_cf")
	wantNone(t, "calls", calls, "--remove")
}

// What stops a change before anything is changed.
func TestDomainsRefusals(t *testing.T) {
	cases := []struct {
		name  string
		setup func(h *domainsHost)
		args  string
		want  string
	}{
		{"a name that is not a hostname", nil, "site mysite --redirect-domain Bad_Name.com", "'Bad_Name.com' is not a hostname"},
		{"the site's own www", nil, "site mysite --redirect-domain www.example.com", "'www.example.com' already redirects to example.com"},
		{"another site's domain", func(h *domainsHost) { h.site("other", "other.org", "single") }, "site mysite --redirect-domain other.org", "'other.org' belongs to site 'other'"},
		{"no Cloudflare token", func(h *domainsHost) { h.write("cloudflare.ini", "", 0o600) }, "site mysite --redirect-domain a.com", "holds no Cloudflare API token"},
		{"no zone for the name and no challenge domain", func(h *domainsHost) { h.env["ZONES"] = "example.com" }, "site mysite --redirect-domain a.com",
			"No certificate can be issued for a.com: a.com is in no zone the Cloudflare token of this server sees, and this server has no challenge domain"},
		{"a name that points elsewhere", func(h *domainsHost) { h.env["RESOLVED"] = "example.com 203.0.113.10\na.com 198.51.100.7" }, "site mysite --redirect-domain a.com", "a.com points at 198.51.100.7, not where example.com does"},
		{"a name that does not resolve", func(h *domainsHost) { h.env["RESOLVED"] = "example.com 203.0.113.10" }, "site mysite --redirect-domain a.com", "a.com does not resolve to an address"},
		{"a site that is not there", nil, "site nosuch --redirect-domain a.com", "No site 'nosuch' on this server"},
	}
	for _, c := range cases {
		h := newDomainsHost(t)
		h.site("mysite", "example.com", "single")
		if c.setup != nil {
			c.setup(h)
		}
		env := h.read("home/sites/mysite/site.env")
		out, code, calls := h.run(c.args)
		if code != 1 || !strings.Contains(out, c.want) {
			t.Errorf("%s: exit %d, want 1 with %q\n%s", c.name, code, c.want, out)
		}
		wantNone(t, c.name+" calls", calls, "acme.sh", "nginx", "systemctl")
		if h.read("home/sites/mysite/site.env") != env || h.exists("nginx/sites-available/t8k-mysite-redirects.conf") || len(h.kept()) != 0 {
			t.Errorf("%s: something was changed or kept", c.name)
		}
	}

	// A standby's names point at the live server: where they point is not asked.
	h := newDomainsHost(t)
	h.site("mysite", "example.com", "single")
	h.env["RESOLVED"] = "example.com 203.0.113.10\na.com 198.51.100.7"
	if out, code, calls := h.run("site mysite --redirect-domain a.com --standby"); code != 0 || strings.Contains("\n"+calls, "\nresolve a.com\n") {
		t.Errorf("standby: exit %d\n%s\n%s", code, out, calls)
	}

	// acme.sh fails: the site keeps what it had.
	h = newDomainsHost(t)
	h.site("mysite", "example.com", "single")
	h.env["ISSUE_STATUS"] = "1"
	out, code, calls := h.run("site mysite --redirect-domain a.com")
	if code != 1 || !strings.Contains(out, "acme.sh could not issue the certificate (status 1). The site keeps the certificate it had.") {
		t.Errorf("acme.sh fails: exit %d\n%s", code, out)
	}
	wantNone(t, "calls", calls, "--install-cert", "nginx", "systemctl")
	if h.exists("nginx/sites-available/t8k-mysite-redirects.conf") || strings.Contains(h.read("home/sites/mysite/site.env"), "REDIRECT") {
		t.Error("acme.sh failed, yet the redirects file or site.env was written")
	}
	// Status 2: acme.sh already holds a valid certificate for exactly these names.
	h = newDomainsHost(t)
	h.site("mysite", "example.com", "single")
	h.write("acme-home/example.com_ecc/example.com.conf", "Le_Domain='example.com'\nLe_Alt='a.com,*.example.com,*.a.com'\n", 0o644)
	h.env["ISSUE_STATUS"] = "2"
	if out, code, calls := h.run("site mysite --redirect-domain a.com"); code != 0 || !strings.Contains(calls, "--install-cert") {
		t.Errorf("status 2 from acme.sh: exit %d\n%s\n%s", code, out, calls)
	}
}

// nginx refuses the new configuration: the old redirects file is back, nginx is not
// reloaded, site.env is unchanged, and the run ends in an error with nginx's own words.
func TestDomainsNginxRefuses(t *testing.T) {
	h := newDomainsHost(t)
	h.site("mysite", "example.com", "single")
	if out, code, _ := h.run("site mysite --redirect-domain a.com"); code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	file := h.read("nginx/sites-available/t8k-mysite-redirects.conf")
	env := h.read("home/sites/mysite/site.env")

	h.env["NGINX_REFUSES"] = "once"
	out, code, calls := h.run("site mysite --redirect-domain a.com --redirect-domain b.ca")
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, out)
	}
	wantAll(t, "output", out, "nginx refuses the new configuration. The files are as they were, and nginx was not reloaded.", "nginx: [emerg] a refusal for the test")
	wantNone(t, "output", out, "RETURNED")
	wantNone(t, "calls", calls, "systemctl reload nginx")
	if strings.Count(calls, "nginx -t") != 2 {
		t.Errorf("nginx is tested once with the new files and once with the old ones back:\n%s", calls)
	}
	if h.read("nginx/sites-available/t8k-mysite-redirects.conf") != file || !h.exists("nginx/sites-enabled/t8k-mysite-redirects.conf") {
		t.Error("the old redirects file is not back")
	}
	if h.read("home/sites/mysite/site.env") != env {
		t.Error("site.env was changed though nginx refused")
	}

	// The first redirects file of a site is refused: no file and no link are left.
	h = newDomainsHost(t)
	h.site("mysite", "example.com", "single")
	h.env["NGINX_REFUSES"] = "once"
	if _, code, _ := h.run("site mysite --redirect-domain a.com"); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if h.exists("nginx/sites-available/t8k-mysite-redirects.conf") || h.exists("nginx/sites-enabled/t8k-mysite-redirects.conf") {
		t.Error("a refused first redirects file is left in place")
	}

	// nginx refuses even with the files back: the run says that something else is wrong.
	h.env["NGINX_REFUSES"] = "always"
	if out, _, _ := h.run("site mysite --redirect-domain a.com"); !strings.Contains(out, "still refuses with the files put back") {
		t.Errorf("nginx refuses whatever is there:\n%s", out)
	}
}

// --rewrite-nginx writes the site's own file again from the installer's function, keeps
// the old one, and brings an older site.env up to date.
func TestDomainsRewriteNginx(t *testing.T) {
	for _, kind := range []string{"single", "multi"} {
		h := newDomainsHost(t)
		h.site("mysite", "example.com", kind)
		old := h.read("nginx/sites-available/t8k-mysite.conf")
		out, code, calls := h.run("site mysite --rewrite-nginx --non-interactive")
		if code != 0 {
			t.Fatalf("%s: exit %d\n%s\n%s", kind, code, out, calls)
		}
		installType := map[string]string{"single": "dedicated", "multi": "multi"}[kind]
		want, _ := runNames(t, []string{"nginx_site_file"}, "DOMAIN=example.com ALLOCATED_ASTRO_PORT=20001\nnginx_site_file\n", "INSTALL_TYPE="+installType, "SITE_ID=mysite")
		if got := h.read("nginx/sites-available/t8k-mysite.conf"); got != want {
			t.Errorf("%s: the site's file is not what nginx_site_file prints:\n%s", kind, got)
		}
		if kind == "multi" && !strings.Contains(want, "server_name example.com *.example.com;") {
			t.Errorf("the multi-tenant file does not answer the tenants' names:\n%s", want)
		}
		wantAll(t, kind+" output", out, "The site's nginx file will be written again. The difference:", "-# an older installer's file", "+# Written by TractStack")
		wantAll(t, kind+" calls", calls, "nginx -t\n", "systemctl reload nginx\n",
			"--resolve example.com:443:127.0.0.1 https://example.com:443/\n", "--resolve example.com:10001:127.0.0.1 https://example.com:10001/health\n")
		wantNone(t, kind+" calls", calls, "acme.sh")
		// The site.env of before this script gets its two lines.
		if got := h.read("home/sites/mysite/site.env"); got != "# Written by prod-migrate.sh.\nPORT=20001\nT8K_DOMAIN=example.com\nT8K_REDIRECT_DOMAINS=\nT8K_CERT_NAME=example.com\n" {
			t.Errorf("%s: site.env:\n%s", kind, got)
		}
		kept := h.kept()
		if len(kept) != 2 || kept[0] != "site.env" || kept[1] != "t8k-mysite.conf" {
			t.Errorf("%s: kept %v", kind, kept)
		}
		if b, _ := os.ReadFile(filepath.Join(h.dir, "home", "removed", "domains-mysite-"+runStampOf(t, h), "t8k-mysite.conf")); string(b) != old {
			t.Errorf("%s: the kept copy is not the old file", kind)
		}

		// A second run finds nothing to write.
		out, code, calls = h.run("site mysite --rewrite-nginx --non-interactive")
		if code != 0 || !strings.Contains(out, "already what the installer writes") || !strings.Contains(out, "Nothing to change") || strings.Contains(calls, "nginx -t") {
			t.Errorf("%s, again: exit %d\n%s\n%s", kind, code, out, calls)
		}
	}

	// With a change of the redirect domains, both files are written before the one test.
	h := newDomainsHost(t)
	h.site("mysite", "example.com", "single")
	out, code, calls := h.run("site mysite --redirect-domain a.com --rewrite-nginx --non-interactive")
	if code != 0 || strings.Count(calls, "nginx -t") != 1 || strings.Count(calls, "systemctl reload nginx") != 1 {
		t.Errorf("both at once: exit %d\n%s\n%s", code, out, calls)
	}
	if !strings.HasPrefix(h.read("nginx/sites-available/t8k-mysite.conf"), "# Written by TractStack") || !h.exists("nginx/sites-enabled/t8k-mysite-redirects.conf") {
		t.Error("both at once: one of the two files was not written")
	}

	// nginx refuses the site's new file: the old one is back.
	h = newDomainsHost(t)
	h.site("mysite", "example.com", "single")
	old := h.read("nginx/sites-available/t8k-mysite.conf")
	h.env["NGINX_REFUSES"] = "once"
	if _, code, _ := h.run("site mysite --rewrite-nginx --non-interactive"); code != 1 || h.read("nginx/sites-available/t8k-mysite.conf") != old {
		t.Errorf("a refused site file: exit %d, and the old file is back: %v", code, h.read("nginx/sites-available/t8k-mysite.conf") == old)
	}

	// At a terminal it asks, and anything but yes changes nothing.
	h = newDomainsHost(t)
	h.site("mysite", "example.com", "single")
	out, code, calls = h.run("site mysite --rewrite-nginx <<<no")
	if code != 1 || !strings.Contains(out, "Nothing was changed.") || strings.Contains(calls, "nginx") || h.read("nginx/sites-available/t8k-mysite.conf") != old {
		t.Errorf("answering no: exit %d\n%s", code, out)
	}
}

// runStampOf returns the time stamp of the one folder the run kept things in.
func runStampOf(t *testing.T, h *domainsHost) string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(h.dir, "home", "removed"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("removed/ holds %d folders, want 1 (%v)", len(entries), err)
	}
	return strings.TrimPrefix(entries[0].Name(), "domains-mysite-")
}

// --verify changes nothing and says, check by check, whether a site's names are right.
func TestDomainsVerify(t *testing.T) {
	// A site brought up to date, with a redirect domain, passes every check.
	ready := func() *domainsHost {
		h := newDomainsHost(t)
		h.site("mysite", "example.com", "single")
		if out, code, _ := h.run("site mysite --redirect-domain a.com --rewrite-nginx --non-interactive"); code != 0 {
			t.Fatalf("setting the site up: exit %d\n%s", code, out)
		}
		return h
	}
	h := ready()
	snapshot := func() string {
		var all []string
		filepath.Walk(h.dir, func(path string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() && !strings.HasSuffix(path, "/calls") && !strings.HasSuffix(path, "domains.sh") && !strings.Contains(path, "/lock/") {
				b, _ := os.ReadFile(path)
				all = append(all, path+"\n"+string(b))
			}
			return nil
		})
		return strings.Join(all, "\n")
	}
	before := snapshot()
	out, code, calls := h.run("site mysite --verify")
	if code != 0 || !strings.Contains(out, "everything about its names is as it should be") || strings.Contains(out, "FAULT") {
		t.Fatalf("a site that is right: exit %d\n%s", code, out)
	}
	if snapshot() != before {
		t.Error("--verify changed a file")
	}
	wantNone(t, "calls", calls, "acme.sh", "systemctl", "nginx -t")
	wantAll(t, "output", out,
		"site.env records the redirect domains and the certificate's name (example.com)",
		"the site's nginx file is what the installer writes",
		"the redirects file is what the installer writes, and is linked",
		"the site's certificate holds every name: example.com a.com *.example.com *.a.com",
		"it is the certificate in root's store",
		"its last day is more than 14 days away",
		"acme.sh renews exactly these names",
		"after a renewal acme.sh hands the certificate to this site",
		"the frontend calls the Go server at https://example.com:10001",
		"the site and its Go server answer on this machine",
		"a.com redirects to the domain on this machine",
		"a.com redirects to the domain when asked through its own name",
		"a.com points here")

	faults := []struct {
		name   string
		break_ func(h *domainsHost)
		want   string
	}{
		{"a site.env of before", func(h *domainsHost) {
			h.write("home/sites/mysite/site.env", "PORT=20001\nT8K_DOMAIN=example.com\n", 0o644)
		}, "site.env has no T8K_REDIRECT_DOMAINS or no T8K_CERT_NAME line"},
		{"a hand-edited site file", func(h *domainsHost) {
			h.write("nginx/sites-available/t8k-mysite.conf", h.read("nginx/sites-available/t8k-mysite.conf")+"# by hand\n", 0o644)
		}, "the site's nginx file is not what the installer writes"},
		{"a redirects file that is gone", func(h *domainsHost) {
			os.Remove(filepath.Join(h.dir, "nginx/sites-enabled/t8k-mysite-redirects.conf"))
		}, "the redirects file is missing, not linked, or not what the installer writes"},
		{"another file that claims a name", func(h *domainsHost) {
			h.write("nginx/sites-enabled/stray.conf", "server {\n    server_name old.example www.a.com;\n}\n", 0o644)
		}, "another nginx file names one of this site's names"},
		{"a certificate that lacks a name", func(h *domainsHost) {
			h.write("home/sites/mysite/certs/fullchain.pem", "example.com\n*.example.com\n", 0o644)
		}, "the site's certificate lacks one of: example.com a.com *.example.com *.a.com (it holds: example.com *.example.com)"},
		{"a certificate that is not root's", func(h *domainsHost) {
			h.write("etc-t8k/certs/example.com/fullchain.pem", "something else\n", 0o644)
		}, "the site's certificate is not the one in root's store"},
		{"a certificate near its last day", func(h *domainsHost) { h.env["CERT_EXPIRING"] = "yes" },
			"the certificate's last day is 14 days away or less: it has not renewed"},
		{"no record in acme.sh", func(h *domainsHost) { os.RemoveAll(filepath.Join(h.dir, "acme-home/example.com_ecc")) },
			"acme.sh has no certificate named example.com, so nothing renews it"},
		{"other names in acme.sh", func(h *domainsHost) {
			conf := h.read("acme-home/example.com_ecc/example.com.conf")
			h.write("acme-home/example.com_ecc/example.com.conf", strings.Replace(conf, "Le_Alt='a.com,*.example.com,*.a.com'", "Le_Alt='*.example.com'", 1), 0o644)
		}, "acme.sh renews example.com,*.example.com, not example.com,a.com,*.example.com,*.a.com"},
		{"a second certificate handed to the site", func(h *domainsHost) {
			hook := "__ACME_BASE64__START_" + base64Of(filepath.Join(h.dir, "etc-t8k", "cert-hook.sh")+" old.example mysite") + "__ACME_BASE64__END_"
			h.write("acme-home/old.example_ecc/old.example.conf", "Le_Domain='old.example'\nLe_ReloadCmd='"+hook+"'\n", 0o644)
		}, "a second certificate in acme.sh is handed to this site after its renewals"},
		{"a frontend that calls another address", func(h *domainsHost) {
			h.write("home/sites/mysite/src/my-tractstack/.env", "PUBLIC_GO_BACKEND=https://old.example:10001\n", 0o644)
		}, "PUBLIC_GO_BACKEND in the frontend's .env is 'https://old.example:10001', not https://example.com:10001"},
		{"a site that does not answer", func(h *domainsHost) { h.env["SITE_DOWN"] = "yes" },
			"The site does not answer on this machine at https://example.com/ (HTTP 502)."},
		{"a redirect domain sent somewhere else", func(h *domainsHost) { h.env["WRONG_REDIRECT"] = "a.com" },
			"a.com answers HTTP 301 to https://elsewhere.example/t8k-check"},
	}
	for _, f := range faults {
		h := ready()
		f.break_(h)
		out, code, _ := h.run("site mysite --verify")
		if code != 1 || !strings.Contains(out, "FAULT") || !strings.Contains(out, f.want) || strings.Contains(out, "RETURNED") {
			t.Errorf("%s: exit %d, want 1 with a fault holding %q\n%s", f.name, code, f.want, out)
		}
	}

	// Things that are reported and are not faults.
	h = ready()
	h.write("nginx/sites-enabled/psg1.conf", "server {\n    server_name psg1.example.com;\n    ssl_certificate /home/t8k/sites/mysite/certs/fullchain.pem;\n}\n", 0o644)
	h.env["UNREACHABLE"] = "a.com example.com"
	h.env["RESOLVED"] = "example.com 203.0.113.10\na.com 104.16.0.1"
	conf := h.read("acme-home/example.com_ecc/example.com.conf")
	h.write("acme-home/example.com_ecc/example.com.conf", strings.Replace(conf, "Le_Alt='a.com,*.example.com,*.a.com'", "Le_Alt='*.example.com,*.a.com,a.com'", 1), 0o644)
	out, code, _ = h.run("site mysite --verify")
	if code != 0 || strings.Contains(out, "FAULT") {
		t.Errorf("notes are held against the site: exit %d\n%s", code, out)
	}
	wantAll(t, "notes", out,
		"another nginx file uses this site's certificate files: $ROOT/nginx/sites-enabled/psg1.conf",
		"a.com could not be reached over https. (asked from this server through its own name)",
		"https://example.com:10001/health could not be reached through the domain from this server",
		"a.com does not point here by its addresses: behind a proxy, or pointed elsewhere",
		"acme.sh renews these names, listed in another order")

	// A frontend .env without quotes, as the installer writes it, is as good as one with.
	h = ready()
	h.write("home/sites/mysite/src/my-tractstack/.env", "PUBLIC_GO_BACKEND=https://example.com:10001\n", 0o644)
	if out, code, _ := h.run("site mysite --verify"); code != 0 {
		t.Errorf("an unquoted PUBLIC_GO_BACKEND: exit %d\n%s", code, out)
	}

	// A site as the migration left it: every check that the production script is for.
	h = newDomainsHost(t)
	h.site("mysite", "example.com", "single")
	out, code, _ = h.run("site mysite --verify")
	if code != 1 || strings.Count(out, "FAULT") != 2 {
		t.Errorf("a site of before: exit %d, want 2 faults (site.env, the nginx file)\n%s", code, out)
	}
}

// The show form prints the site's names and changes nothing.
func TestDomainsShow(t *testing.T) {
	h := newDomainsHost(t)
	h.site("mysite", "example.com", "single")
	if out, code, _ := h.run("site mysite --redirect-domain a.com"); code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	out, code, calls := h.run("site mysite")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	wantAll(t, "output", out, "Site mysite", "(single-tenant)", "Domain: example.com", "answers on this machine",
		"a.com", "points here", "answers: redirects to https://example.com", "also pointing here: www yes, wildcard no",
		"Certificate (named example.com): example.com a.com *.example.com *.a.com", "last day: Mar  1 00:00:00 2027 GMT")
	wantNone(t, "calls", calls, "acme.sh", "nginx", "systemctl")
	if len(h.kept()) != 1 { // only what the first run kept
		t.Errorf("the show form kept something: %v", h.kept())
	}
}

// The script changes root's things: it runs as root or not at all.
func TestDomainsNeedsRoot(t *testing.T) {
	script, _ := filepath.Abs("../scripts/t8k-domains.sh")
	out, code := runBashScript(t, t.TempDir(), "root.sh", "source "+script+"\nwhoami() { echo adon; }\ncheck_root site mysite\necho WENT_ON\n", nil)
	if code != 1 || !strings.Contains(out, "Run this as root: sudo") || strings.Contains(out, "WENT_ON") {
		t.Errorf("not root: exit %d\n%s", code, out)
	}
}

// One run at a time on a server.
func TestDomainsLock(t *testing.T) {
	h := newDomainsHost(t)
	h.site("mysite", "example.com", "single")
	script, _ := filepath.Abs("../scripts/t8k-domains.sh")
	var env []string
	for k, v := range h.env {
		env = append(env, k+"="+v)
	}
	body := "source " + script + "\nmkdir -p \"$(dirname \"$LOCK_FILE\")\"\nexec 9>\"$LOCK_FILE\"\nflock -n 9\n(take_lock; echo TOOK) || echo REFUSED\n"
	out, _ := runBashScript(t, h.dir, "lock.sh", body, env)
	if !strings.Contains(out, "Another run of t8k-domains.sh is at work on this server") || !strings.Contains(out, "REFUSED") || strings.Contains(out, "TOOK") {
		t.Errorf("a second run while the lock is held:\n%s", out)
	}
}

// The uninstaller takes a site's redirects file with its nginx file, ends the
// certificate by its own name, which need not be the domain, and calls acme.sh with
// sudo's variables cleared.
func TestUninstallSiteWithRedirectDomains(t *testing.T) {
	home := uninstallHome(t)
	write := func(rel, content string) {
		path := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// The site's domain is under a redirect domain: its certificate is named for that.
	write("sites/mysite/site.env", "PORT=20001\nT8K_DOMAIN=mysite.example.com\nT8K_REDIRECT_DOMAINS=example.com\nT8K_CERT_NAME=example.com\n")
	write("etc-t8k/certs/example.com/privkey.pem", "KEY\n")
	write("root-acme/example.com_ecc/example.com.key", "KEY\n")
	for _, dir := range []string{"sites-available", "sites-enabled"} {
		write("nginx/"+dir+"/t8k-mysite.conf", "site\n")
		write("nginx/"+dir+"/t8k-mysite-redirects.conf", "redirects\n")
		write("nginx/"+dir+"/t8k-other-redirects.conf", "another site's\n")
	}
	// acme.sh records what it sees of sudo.
	acme := "#!/bin/bash\necho \"acme.sh $* SUDO_COMMAND=${SUDO_COMMAND-unset} SUDO_USER=${SUDO_USER-unset}\" >>\"$CALLS\"\n"
	if err := os.WriteFile(filepath.Join(home, "root-acme/acme.sh"), []byte(acme), 0o755); err != nil {
		t.Fatal(err)
	}
	out, code := runUninstallerFunctions(t, home, "export SUDO_COMMAND=/bin/bash SUDO_USER=adon SUDO_UID=1000 SUDO_GID=1000\nremove_site mysite\n")
	if code != 0 {
		t.Fatalf("remove_site: exit %d\n%s", code, out)
	}
	calls, _ := os.ReadFile(filepath.Join(home, "calls"))
	if want := "acme.sh --home " + filepath.Join(home, "root-acme") + " --remove -d example.com SUDO_COMMAND=unset SUDO_USER=unset\n"; string(calls) != want {
		t.Errorf("acme.sh calls %q, want %q", calls, want)
	}
	for _, gone := range []string{"sites/mysite", "etc-t8k/certs/example.com", "root-acme/example.com_ecc",
		"nginx/sites-available/t8k-mysite.conf", "nginx/sites-enabled/t8k-mysite.conf",
		"nginx/sites-available/t8k-mysite-redirects.conf", "nginx/sites-enabled/t8k-mysite-redirects.conf"} {
		if exists(filepath.Join(home, gone)) {
			t.Errorf("%s is still there", gone)
		}
	}
	// A certificate that happens to be named for the domain is not this site's.
	for _, stays := range []string{"etc-t8k/certs/mysite.example.com/privkey.pem", "nginx/sites-available/t8k-other-redirects.conf", "nginx/sites-enabled/t8k-other-redirects.conf"} {
		if !exists(filepath.Join(home, stays)) {
			t.Errorf("%s was taken away", stays)
		}
	}
	removed, _ := filepath.Glob(filepath.Join(home, "removed", "mysite-*", "nginx", "sites-available", "t8k-mysite-redirects.conf"))
	if len(removed) != 1 {
		t.Errorf("the redirects file is not kept in removed/: %v", removed)
	}

	// site_cert_name: the line when it is there, else the domain.
	out, _ = runUninstallerFunctions(t, uninstallHome(t), "site_cert_name mysite\n")
	if strings.TrimSpace(out) != "mysite.example.com" {
		t.Errorf("site_cert_name without the line: %q", out)
	}
}

// elsewhereHost is a server whose challenge domain is tractstack.com, with one site, and
// a name, customer.org, whose DNS the server's token does not see.
func elsewhereHost(t *testing.T) *domainsHost {
	h := newDomainsHost(t)
	h.site("mysite", "example.com", "single")
	if err := os.MkdirAll(filepath.Join(h.dir, "home/sites/mysite/domain-jobs"), 0o755); err != nil {
		t.Fatal(err)
	}
	h.write("etc-t8k/server.env", "T8K_CHALLENGE_DOMAIN=tractstack.com\n", 0o644)
	h.env["ZONES"] = "example.com a.com tractstack.com"
	h.env["RESOLVED"] = "example.com 203.0.113.10\na.com 203.0.113.10\ncustomer.org 203.0.113.10"
	return h
}

// A name whose DNS is elsewhere: refused, with its one record, until the record is
// there; then ordered with an alias for it and "no" for the names in our zones.
func TestDomainsNameElsewhere(t *testing.T) {
	h := elsewhereHost(t)
	env := h.read("home/sites/mysite/site.env")
	out, code, calls := h.run("site mysite --redirect-domain customer.org")
	if code != 1 || !strings.Contains(out, "No certificate can be issued for customer.org: customer.org needs one DNS record, created once and left in place:  _acme-challenge.customer.org  CNAME  _acme-challenge.tractstack.com") {
		t.Errorf("no record yet: exit %d\n%s", code, out)
	}
	wantAll(t, "calls", calls, "dig +short +time=3 +tries=1 CNAME _acme-challenge.customer.org @1.1.1.1\n")
	wantNone(t, "calls", calls, "acme.sh", "nginx", "systemctl")
	if h.read("home/sites/mysite/site.env") != env || len(h.kept()) != 0 {
		t.Error("a refused name changed or kept something")
	}

	h.env["RECORDS"] = "customer.org=_acme-challenge.tractstack.com"
	out, code, calls = h.run("site mysite --redirect-domain customer.org --rewrite-nginx --non-interactive")
	if code != 0 {
		t.Fatalf("with the record: exit %d\n%s\n%s", code, out, calls)
	}
	wantAll(t, "calls", calls, "--issue -d example.com -d customer.org -d *.example.com -d *.customer.org --dns dns_cf --server letsencrypt --dnssleep 30"+
		" --challenge-alias no --challenge-alias tractstack.com --challenge-alias no --challenge-alias tractstack.com\n")
	// The name in our zone is not looked up in DNS for a record.
	wantNone(t, "calls", calls, "_acme-challenge.example.com")

	// --verify passes, and says how each name is answered.
	out, code, _ = h.run("site mysite --verify")
	if code != 0 {
		t.Errorf("--verify with the record in place: exit %d\n%s", code, out)
	}
	wantAll(t, "verify", out, "example.com: its certificate challenge is answered (zone)", "customer.org: its certificate challenge is answered (alias)")

	// The record is taken away: the next renewal would fail, and --verify says so now.
	h.env["RECORDS"] = ""
	out, code, _ = h.run("site mysite --verify")
	if code != 1 || !strings.Contains(out, "the certificate cannot renew for customer.org: customer.org needs one DNS record") {
		t.Errorf("--verify with the record gone: exit %d\n%s", code, out)
	}
	// The show form says the same, and changes nothing.
	out, _, _ = h.run("site mysite")
	wantAll(t, "show", out, "certificate: this server manages its DNS; nothing is needed", "certificate: customer.org needs one DNS record")

	// A certificate answered somewhere other than the server's challenge domain.
	h.env["RECORDS"] = "customer.org=_acme-challenge.tractstack.com"
	conf := h.read("acme-home/example.com_ecc/example.com.conf")
	h.write("acme-home/example.com_ecc/example.com.conf", strings.ReplaceAll(conf, "tractstack.com", "old-alias.net"), 0o644)
	if out, code, _ = h.run("site mysite --verify"); code != 1 || !strings.Contains(out, "acme.sh answers this certificate's challenges at old-alias.net, which is not this server's challenge domain (tractstack.com)") {
		t.Errorf("an old alias: exit %d\n%s", code, out)
	}
}

// --check says what a name needs and whether it has it, changes nothing, and ends in an
// error when a name is not ready.
func TestDomainsCheck(t *testing.T) {
	h := elsewhereHost(t)
	h.site("other", "other.org", "single")
	h.env["RESOLVED"] += "\nwww.a.com 203.0.113.10\naway.org 198.51.100.7"
	before := h.read("home/sites/mysite/site.env")

	out, code, calls := h.run("site mysite --check a.com")
	if code != 0 {
		t.Errorf("a name in our zone that points here: exit %d\n%s", code, out)
	}
	wantAll(t, "a.com", out, "a.com\n", "certificate: this server manages this name's DNS; nothing is needed", "address: points here",
		"also pointing here (not needed): www yes, every other subdomain no", "ready", "RETURNED")
	wantNone(t, "calls", calls, "acme.sh", "nginx", "systemctl", "dig ")

	out, code, _ = h.run("site mysite --check customer.org")
	if code != 1 || strings.Contains(out, "RETURNED") {
		t.Errorf("a name with no record: exit %d\n%s", code, out)
	}
	wantAll(t, "customer.org", out, "certificate: customer.org needs one DNS record, created once and left in place:  _acme-challenge.customer.org  CNAME  _acme-challenge.tractstack.com",
		"found: no record", "address: points here", "not ready")

	h.env["RECORDS"] = "customer.org=_acme-challenge.somewhere-else.net"
	out, _, _ = h.run("site mysite --check customer.org")
	wantAll(t, "a record that points elsewhere", out, "it has to be a CNAME to _acme-challenge.tractstack.com", "found: _acme-challenge.somewhere-else.net", "not ready")

	h.env["RECORDS"] = "customer.org=_acme-challenge.tractstack.com"
	out, code, _ = h.run("site mysite --check customer.org --check=a.com")
	if code != 0 || strings.Count(out, "ready") != 2 || strings.Contains(out, "not ready") {
		t.Errorf("two names that are ready: exit %d\n%s", code, out)
	}
	wantAll(t, "the record in place", out, "certificate: _acme-challenge.customer.org  CNAME  _acme-challenge.tractstack.com  (found)")

	// One name of several that is not ready is enough for the error.
	h.env["ZONES"] += " away.org"
	out, code, _ = h.run("site mysite --check a.com --check away.org --check other.org --check www.example.com")
	if code != 1 {
		t.Errorf("one name that points elsewhere: exit %d\n%s", code, out)
	}
	wantAll(t, "several names", out, "address: away.org points at 198.51.100.7, not where example.com does",
		"cannot be a name of this site: 'other.org' belongs to site 'other'", "cannot be a name of this site: 'www.example.com' already redirects to example.com")

	// No resolver: said as that, not as "no record".
	h.env["NO_RESOLVER"] = "yes"
	out, _, _ = h.run("site mysite --check customer.org")
	wantAll(t, "no resolver", out, "certificate: No public DNS resolver could be reached to read _acme-challenge.customer.org.", "not ready")

	if h.read("home/sites/mysite/site.env") != before || len(h.kept()) != 0 || h.exists("nginx/sites-available/t8k-mysite-redirects.conf") {
		t.Error("--check changed or kept something")
	}

	// A name the site already has is judged by what it needs, not refused as taken.
	h = elsewhereHost(t)
	if out, code, _ := h.run("site mysite --redirect-domain a.com"); code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if out, code, _ = h.run("site mysite --check a.com"); code != 0 || strings.Contains(out, "cannot be a name") {
		t.Errorf("a name the site has: exit %d\n%s", code, out)
	}

	for _, args := range []string{"site mysite --check", "site mysite --check a.com --redirect-domain b.ca", "site mysite --check a.com --verify", "site mysite --check a.com --rewrite-nginx"} {
		if out, code, _ := h.run(args); code != 1 {
			t.Errorf("%q: exit %d, want 1\n%s", args, code, out)
		}
	}
}

// The server's challenge domain: shown, set once, and not changed while a certificate is
// answered there.
func TestDomainsServerChallengeDomain(t *testing.T) {
	h := newDomainsHost(t)
	h.site("mysite", "example.com", "single")
	h.env["ZONES"] += " tractstack.com other-zone.net"

	out, code, _ := h.run("server")
	if code != 0 || !strings.Contains(out, "This server has no challenge domain.") {
		t.Errorf("none set: exit %d\n%s", code, out)
	}

	out, code, calls := h.run("server --challenge-domain tractstack.com")
	if code != 0 || !strings.Contains(out, "This server's challenge domain is tractstack.com") {
		t.Fatalf("setting it: exit %d\n%s", code, out)
	}
	if got := h.read("etc-t8k/server.env"); got != "# Written by TractStack (t8k-install.sh and t8k-domains.sh).\nT8K_CHALLENGE_DOMAIN=tractstack.com\n" {
		t.Errorf("the server's settings file:\n%s", got)
	}
	if info, err := os.Stat(filepath.Join(h.dir, "etc-t8k", "server.env")); err != nil || info.Mode().Perm() != 0o644 {
		t.Errorf("the settings file is not readable by all: %v", err)
	}
	if info, err := os.Stat(filepath.Join(h.dir, "etc-t8k")); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("the settings folder is not open to read: %v", err)
	}
	wantAll(t, "calls", calls, "zones?name=tractstack.com\n")
	wantNone(t, "calls", calls, "acme.sh", "nginx", "systemctl")

	out, _, _ = h.run("server")
	wantAll(t, "show", out, "This server's challenge domain: tractstack.com", "_acme-challenge.<name>  CNAME  _acme-challenge.tractstack.com", "Certificates answered there now: none")

	// The same again changes nothing; another line of the file is kept by a change.
	h.write("etc-t8k/server.env", h.read("etc-t8k/server.env")+"T8K_SOMETHING_ELSE=kept\n", 0o644)
	if out, code, _ = h.run("server --challenge-domain=tractstack.com"); code != 0 || !strings.Contains(out, "already tractstack.com") {
		t.Errorf("the same again: exit %d\n%s", code, out)
	}
	if out, code, _ = h.run("server --challenge-domain other-zone.net"); code != 0 {
		t.Errorf("changing it while nothing uses it: exit %d\n%s", code, out)
	}
	if got := h.read("etc-t8k/server.env"); got != "# Written by TractStack (t8k-install.sh and t8k-domains.sh).\nT8K_SOMETHING_ELSE=kept\nT8K_CHALLENGE_DOMAIN=other-zone.net\n" {
		t.Errorf("the settings file after a change:\n%s", got)
	}

	// A name the token sees no zone for, and one that is not a hostname.
	if out, code, _ = h.run("server --challenge-domain nowhere.example"); code != 1 || !strings.Contains(out, "sees no zone that holds nowhere.example") {
		t.Errorf("no zone: exit %d\n%s", code, out)
	}
	if out, code, _ = h.run("server --challenge-domain Bad_Name"); code != 1 || !strings.Contains(out, "'Bad_Name' is not a hostname") {
		t.Errorf("not a hostname: exit %d\n%s", code, out)
	}

	// A certificate is answered there: it cannot be changed, and the show form names it.
	conf := h.read("acme-home/example.com_ecc/example.com.conf")
	h.write("acme-home/example.com_ecc/example.com.conf", conf+"Le_ChallengeAlias='no,other-zone.net,'\n", 0o644)
	out, code, _ = h.run("server --challenge-domain tractstack.com")
	if code != 1 || !strings.Contains(out, "Certificates on this server are answered at other-zone.net: example.com.") || !strings.Contains(h.read("etc-t8k/server.env"), "other-zone.net") {
		t.Errorf("changing it while a certificate uses it: exit %d\n%s", code, out)
	}
	out, _, _ = h.run("server")
	wantAll(t, "show", out, "Certificates answered there now: example.com")

	for _, args := range []string{"server site mysite", "server --verify", "server --redirect-domain a.com", "site mysite --challenge-domain x.com", "server --challenge-domain"} {
		if out, code, _ := h.run(args); code != 1 {
			t.Errorf("%q: exit %d, want 1\n%s", args, code, out)
		}
	}
}

// A server installed before this script existed has no dig: the script says how to get it.
func TestDomainsNeedsDig(t *testing.T) {
	script, _ := filepath.Abs("../scripts/t8k-domains.sh")
	body := "source " + script + "\ncommand() { if [[ \"${1:-}\" == -v && \"${2:-}\" == dig ]]; then return 1; fi; builtin command \"$@\"; }\nrequire_dig\necho WENT_ON\n"
	out, code := runBashScript(t, t.TempDir(), "dig.sh", body, nil)
	if code != 1 || !strings.Contains(out, "sudo apt update && sudo apt install bind9-dnsutils") || strings.Contains(out, "WENT_ON") {
		t.Errorf("without dig: exit %d\n%s", code, out)
	}
}

// job writes a job's request as the site's Go server would, and returns the job's
// state after the script has run it.
func (h *domainsHost) job(id, request string) (map[string]any, string, int, string) {
	h.t.Helper()
	if request != "" {
		h.write("home/sites/mysite/domain-jobs/"+id+".json", request, 0o644)
	}
	out, code, calls := h.run("site mysite --job " + id + " --non-interactive")
	state := map[string]any{}
	if b, err := os.ReadFile(filepath.Join(h.dir, "home/sites/mysite/domain-jobs", id+".state.json")); err == nil {
		if err := json.Unmarshal(b, &state); err != nil {
			h.t.Fatalf("the job's state is not JSON: %v\n%s", err, b)
		}
	}
	return state, out, code, calls
}

// A job from StoryKeep: what is wanted is read from the job's own file, every name in it
// is checked as a name typed at the terminal is, and the state and log are written for
// the Go server.
func TestDomainsJob(t *testing.T) {
	// A check: one answer for each name, and nothing changed.
	h := elsewhereHost(t)
	h.env["RESOLVED"] += "\nwww.a.com 203.0.113.10"
	env := h.read("home/sites/mysite/site.env")
	state, out, code, calls := h.job("JOB1", `{"action":"check","names":["a.com","customer.org","Bad_Name"],"queuedAt":"2026-12-24T00:00:00Z"}`)
	if code != 0 || state["status"] != "succeeded" || state["jobId"] != "JOB1" {
		t.Fatalf("a check: exit %d, state %v\n%s", code, state, out)
	}
	result, _ := state["result"].([]any)
	if len(result) != 3 {
		t.Fatalf("a check of three names answers for %d: %v", len(result), state["result"])
	}
	first, second, third := result[0].(map[string]any), result[1].(map[string]any), result[2].(map[string]any)
	if first["name"] != "a.com" || first["challenge"] != "zone" || first["points"] != "yes" || first["www"] != "yes" || first["wildcard"] != "no" || first["ready"] != "yes" || first["fault"] != "" {
		t.Errorf("a.com: %v", first)
	}
	if second["name"] != "customer.org" || second["challenge"] != "missing" || second["ready"] != "no" ||
		second["recordWanted"] != "_acme-challenge.tractstack.com" || second["recordFound"] != "" || !strings.Contains(second["challengeWhy"].(string), "needs one DNS record") {
		t.Errorf("customer.org: %v", second)
	}
	if third["name"] != "Bad_Name" || third["ready"] != "no" || !strings.Contains(third["fault"].(string), "is not a hostname") {
		t.Errorf("Bad_Name: %v", third)
	}
	wantNone(t, "calls", calls, "acme.sh", "nginx", "systemctl")
	if h.read("home/sites/mysite/site.env") != env {
		t.Error("a check changed site.env")
	}
	if log := h.read("home/sites/mysite/domain-jobs/JOB1.log"); !strings.Contains(log, "Job JOB1: check a.com customer.org Bad_Name") {
		t.Errorf("the job's log:\n%s", log)
	}

	// A set: the same commands as from the terminal, and the phases on the way.
	h = elsewhereHost(t)
	state, out, code, calls = h.job("JOB2", `{"action":"set","names":["a.com"]}`)
	if code != 0 || state["status"] != "succeeded" {
		t.Fatalf("a set: exit %d, state %v\n%s", code, state, out)
	}
	if result, _ := state["result"].(map[string]any); result["domain"] != "example.com" || result["redirectDomains"] != "a.com" {
		t.Errorf("a set's result: %v", state["result"])
	}
	wantAll(t, "calls", calls, "--issue -d example.com -d a.com -d *.example.com -d *.a.com", "nginx -t\n", "systemctl reload nginx\n")
	if got := h.read("home/sites/mysite/site.env"); !strings.HasSuffix(got, "T8K_REDIRECT_DOMAINS=a.com\nT8K_CERT_NAME=example.com\n") {
		t.Errorf("site.env after a set:\n%s", got)
	}
	log := h.read("home/sites/mysite/domain-jobs/JOB2.log")
	wantAll(t, "the job's log", log, "Job JOB2: set a.com", "Ordering the certificate for example.com a.com", "a.com redirects to https://example.com")
	// The log is read in a browser: no terminal colours.
	if strings.Contains(log, "\x1b[") || strings.Contains(log, `\033[`) {
		t.Errorf("the job's log holds terminal colours:\n%s", log)
	}
	if state["startedAt"] == "" || state["updatedAt"] == "" {
		t.Errorf("the state lacks its times: %v", state)
	}

	// A set with no names clears the list.
	state, _, code, _ = h.job("JOB3", `{"action":"set","names":[]}`)
	if code != 0 || state["status"] != "succeeded" || h.exists("nginx/sites-available/t8k-mysite-redirects.conf") {
		t.Errorf("a set with no names: exit %d, state %v", code, state)
	}

	// A name that fails a check fails the job, with the reason, and nothing is changed.
	h = elsewhereHost(t)
	env = h.read("home/sites/mysite/site.env")
	state, _, code, calls = h.job("JOB4", `{"action":"set","names":["customer.org"]}`)
	if code != 1 || state["status"] != "failed" || !strings.Contains(state["message"].(string), "customer.org needs one DNS record") {
		t.Errorf("a set of a name with no record: exit %d, state %v", code, state)
	}
	wantNone(t, "calls", calls, "acme.sh", "nginx")
	if h.read("home/sites/mysite/site.env") != env {
		t.Error("a failed set changed site.env")
	}

	// nginx refuses: the job ends failed, with nginx's words, and the files are back.
	h = elsewhereHost(t)
	h.env["NGINX_REFUSES"] = "once"
	state, _, code, _ = h.job("JOB5", `{"action":"set","names":["a.com"]}`)
	if code != 1 || state["status"] != "failed" || !strings.Contains(state["message"].(string), "nginx refused the new configuration; its files are as they were.") ||
		h.exists("nginx/sites-available/t8k-mysite-redirects.conf") {
		t.Errorf("nginx refuses in a job: exit %d, state %v", code, state)
	}

	// Requests that cannot be used: each fails the job and runs nothing.
	bad := map[string]string{
		"not JSON":           `{"action":`,
		"not an object":      `["set"]`,
		"an unknown action":  `{"action":"promote-everything","names":["a.com"]}`,
		"no action":          `{"names":["a.com"]}`,
		"names not a list":   `{"action":"set","names":"a.com"}`,
		"a name not a text":  `{"action":"set","names":[1]}`,
		"too many names":     `{"action":"check","names":[` + strings.TrimSuffix(strings.Repeat(`"a.com",`, 21), ",") + `]}`,
		"a name with a line": `{"action":"set","names":["a.com\nb.ca"]}`,
		"an option as name":  `{"action":"set","names":["--rewrite-nginx"]}`,
	}
	for name, request := range bad {
		h = elsewhereHost(t)
		state, out, code, calls = h.job("BAD", request)
		if code != 1 || state["status"] != "failed" {
			t.Errorf("%s: exit %d, state %v\n%s", name, code, state, out)
		}
		wantNone(t, name+" calls", calls, "acme.sh", "nginx", "systemctl")
		if strings.Contains(h.read("home/sites/mysite/site.env"), "REDIRECT") {
			t.Errorf("%s: site.env was changed", name)
		}
	}

	// No request file, one that is a link, one that is too large.
	h = elsewhereHost(t)
	os.MkdirAll(filepath.Join(h.dir, "home/sites/mysite/domain-jobs"), 0o755)
	if state, _, code, _ = h.job("NONE", ""); code != 1 || state["status"] != "failed" || !strings.Contains(state["message"].(string), "has no request file, or it is not a plain file") {
		t.Errorf("no request file: exit %d, state %v", code, state)
	}
	h.write("elsewhere.json", `{"action":"set","names":["a.com"]}`, 0o644)
	if err := os.Symlink(filepath.Join(h.dir, "elsewhere.json"), filepath.Join(h.dir, "home/sites/mysite/domain-jobs/LINK.json")); err != nil {
		t.Fatal(err)
	}
	if state, _, code, calls = h.job("LINK", ""); code != 1 || state["status"] != "failed" || strings.Contains(calls, "acme.sh") {
		t.Errorf("a request that is a link: exit %d, state %v", code, state)
	}
	if state, _, code, _ = h.job("BIG", `{"action":"check","names":["a.com"],"pad":"`+strings.Repeat("x", 70000)+`"}`); code != 1 || !strings.Contains(state["message"].(string), "empty or too large") {
		t.Errorf("a request that is too large: exit %d, state %v", code, state)
	}

	// A site with no jobs folder: nothing can be written, and the run ends in an error.
	h = newDomainsHost(t)
	h.site("mysite", "example.com", "single")
	if _, code, _ := h.run("site mysite --job JOB --non-interactive"); code != 1 {
		t.Errorf("no jobs folder: exit %d", code)
	}

	// --job takes nothing else, and needs --non-interactive: the sudo right is for that line only.
	for _, args := range []string{"site mysite --job JOB", "site mysite --job JOB --non-interactive --redirect-domain a.com",
		"site mysite --job JOB --non-interactive --verify", "site mysite --job ../x --non-interactive", "site mysite --job --non-interactive",
		"server --job JOB --non-interactive"} {
		if out, code, _ := h.run(args); code != 1 {
			t.Errorf("%q: exit %d, want 1\n%s", args, code, out)
		}
	}
}

// server --sudo-rights writes the installer's own line, through visudo, and keeps the old file.
func TestDomainsSudoRights(t *testing.T) {
	h := newDomainsHost(t)
	h.site("mysite", "example.com", "single")
	h.env["T8K_SUDOERS_FILE"] = filepath.Join(h.dir, "sudoers", "t8k-services")
	h.write("sudoers/t8k-services", "t8k ALL=(root) NOPASSWD: /usr/bin/systemctl reload nginx\n", 0o440)
	h.write("bin/visudo", "#!/bin/bash\necho \"visudo $1\" >>\"$CALLS\"\n[[ -z \"${VISUDO_REFUSES:-}\" ]]\n", 0o755)
	h.write("bin/chown", "#!/bin/bash\nexit 0\n", 0o755)
	h.write("bin/which", "#!/bin/bash\necho /usr/bin/$1\n", 0o755)

	out, code, calls := h.run("server --sudo-rights")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	got := h.read("sudoers/t8k-services")
	wantAll(t, "the rights file", got, "t8k ALL=(root) NOPASSWD: /usr/bin/systemctl ^restart tractstack-go@",
		"/usr/local/lib/t8k/t8k-domains.sh ^site [a-z0-9][a-z0-9-]{1,10}[a-z0-9] --job [A-Za-z0-9_-]+ --non-interactive( --built| --not-built)?$\n")
	if strings.Count(got, "\n") != 1 {
		t.Errorf("the rights file is not one line:\n%s", got)
	}
	if info, err := os.Stat(filepath.Join(h.dir, "sudoers/t8k-services")); err != nil || info.Mode().Perm() != 0o440 {
		t.Errorf("the rights file's mode: %v", err)
	}
	wantAll(t, "calls", calls, "visudo -cf\n")
	kept, _ := filepath.Glob(filepath.Join(h.dir, "home/removed/domains-server-*/t8k-services"))
	if len(kept) != 1 {
		t.Errorf("the old rights file is not kept: %v", kept)
	}

	// Again: nothing to do.
	if out, code, calls = h.run("server --sudo-rights"); code != 0 || !strings.Contains(out, "already the installer's") || strings.Contains(calls, "visudo") {
		t.Errorf("again: exit %d\n%s", code, out)
	}

	// visudo refuses: the file is as it was.
	os.Remove(filepath.Join(h.dir, "sudoers/t8k-services"))
	h.write("sudoers/t8k-services", "old\n", 0o440)
	h.env["VISUDO_REFUSES"] = "yes"
	if out, code, _ = h.run("server --sudo-rights"); code != 1 || h.read("sudoers/t8k-services") != "old\n" || !strings.Contains(out, "visudo refuses") {
		t.Errorf("visudo refuses: exit %d\n%s", code, out)
	}
	for _, args := range []string{"site mysite --sudo-rights", "server --sudo-rights --challenge-domain x.com"} {
		if out, code, _ := h.run(args); code != 1 {
			t.Errorf("%q: exit %d, want 1\n%s", args, code, out)
		}
	}
}

// promoteHost is a site at example.com with a.com as a redirect domain, brought up to
// date, with a stand-in for the site's Go binary: it records how it was called and
// fails when $GO_FAILS says so, and an older one knows no --set-domain at all.
func promoteHost(t *testing.T, kind string) *domainsHost {
	t.Helper()
	h := newDomainsHost(t)
	h.site("mysite", "example.com", kind)
	h.env["RESOLVED"] = "example.com 203.0.113.10\na.com 203.0.113.10\nb.ca 203.0.113.10"
	h.env["T8K_DOMAINS_STATE"] = filepath.Join(h.dir, "etc-t8k", "domains")
	h.env["T8K_SUDOERS_FILE"] = filepath.Join(h.dir, "sudoers", "t8k-services")
	h.write("sudoers/t8k-services", "t8k ALL=(root) NOPASSWD: /usr/local/lib/t8k/t8k-domains.sh ^site [a-z0-9][a-z0-9-]{1,10}[a-z0-9] --job [A-Za-z0-9_-]+ --non-interactive( --built| --not-built)?$\n", 0o644)
	if err := os.MkdirAll(filepath.Join(h.dir, "home/sites/mysite/domain-jobs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(h.dir, "home/state"), 0o755); err != nil {
		t.Fatal(err)
	}
	h.write("home/sites/mysite/bin/tractstack-go", `#!/bin/bash
echo "go $* (in $(basename "$PWD"), GO_BACKEND_PATH=${GO_BACKEND_PATH#$T8K_HOME/})" >>"$CALLS"
if [[ -n "${GO_OLD:-}" ]]; then echo "flag provided but not defined: -set-domain" >&2; exit 2; fi
if [[ " $* " != *" --dry-run "* && -n "${GO_FAILS:-}" ]]; then exit 1; fi
if [[ " $* " != *" --dry-run "* ]]; then
  pair="${2}"
  sed -i "s/${pair%=*}/${pair#*=}/g" "$T8K_HOME/sites/mysite/t8k-go-server/config/t8k/tenants.json" "$T8K_HOME/sites/mysite/t8k-go-server/config/default/brand.json"
fi
`, 0o755)
	// The certificate hook, as the installer writes it: root's stored copy goes to the site.
	h.write("etc-t8k/cert-hook.sh", `#!/bin/bash
echo "cert-hook $*" >>"$CALLS"
cp "$T8K_CERT_STORE/$1/fullchain.pem" "$T8K_CERT_STORE/$1/privkey.pem" "$T8K_HOME/sites/$2/certs/"
`, 0o755)
	h.write("home/sites/mysite/t8k-go-server/config/t8k/tenants.json", `{"tenants":{"default":{"domains":["example.com"]}}}`, 0o644)
	h.write("home/sites/mysite/t8k-go-server/config/default/brand.json", `{"SITE_URL": "https://example.com"}`, 0o644)
	if out, code, _ := h.run("site mysite --redirect-domain a.com --rewrite-nginx --non-interactive"); code != 0 {
		t.Fatalf("setting the site up: exit %d\n%s", code, out)
	}
	return h
}

// A promote, start to finish: the first call prepares and asks for a build (status 10);
// the second, after the build, switches the site and proves it.
func TestDomainsPromote(t *testing.T) {
	h := promoteHost(t, "single")
	siteEnv := h.read("home/sites/mysite/site.env")

	state, out, code, calls := h.job("PROMOTE1", `{"action":"promote","names":["a.com"]}`)
	if code != 10 {
		t.Fatalf("turn 1: exit %d, want 10\n%s\n%s", code, out, calls)
	}
	if state["status"] != "started" || state["phase"] != "building" {
		t.Errorf("turn 1 leaves the state %v", state)
	}
	wantAll(t, "turn 1 calls", calls,
		"go --set-domain example.com=a.com --dry-run (in tractstack-go, GO_BACKEND_PATH=sites/mysite/t8k-go-server/)\n",
		"systemctl is-active --quiet tractstack-go@mysite\n", "systemctl is-active --quiet tractstack-astro@mysite\n",
		// The same four names, under the new domain's name.
		"acme.sh --home $ROOT/acme-home --issue -d a.com -d example.com -d *.a.com -d *.example.com --dns dns_cf",
		"--install-cert --force -d a.com -d *.a.com --key-file $ROOT/etc-t8k/certs/a.com/privkey.pem",
		"--reloadcmd $ROOT/etc-t8k/cert-hook.sh a.com mysite\n")
	// Nothing of the site is switched yet.
	wantNone(t, "turn 1 calls", calls, "systemctl stop", "systemctl start", "systemctl restart", "nginx -t", "--remove", "go --set-domain example.com=a.com (")
	if h.read("home/sites/mysite/site.env") != siteEnv {
		t.Error("turn 1 changed site.env")
	}
	if got := h.read("home/sites/mysite/src/my-tractstack/.env"); got != "PUBLIC_GO_BACKEND=https://a.com:10001\n" {
		t.Errorf("the frontend's .env after turn 1: %q", got)
	}
	record := h.read("etc-t8k/domains/mysite/record")
	wantAll(t, "the record", record, "job=PROMOTE1\n", "old=example.com\n", "new=a.com\n", "old_cert_name=example.com\n", "new_cert_name=a.com\n", "ordered=yes\n")
	if got := h.read("etc-t8k/domains/mysite/files/frontend.env"); got != "PUBLIC_GO_BACKEND=\"https://example.com:10001\"\n" {
		t.Errorf("the kept frontend .env: %q", got)
	}

	// Turn 3.
	out, code, calls = h.run("site mysite --job PROMOTE1 --non-interactive --built")
	if code != 0 {
		t.Fatalf("turn 3: exit %d\n%s\n%s", code, out, calls)
	}
	order := []string{"systemctl stop tractstack-go@mysite", "go --set-domain example.com=a.com (", "nginx -t", "systemctl reload nginx",
		"systemctl start tractstack-go@mysite", "systemctl restart tractstack-astro@mysite", "https://a.com:10001/health",
		"https://a.com/\n", "https://example.com/t8k-check", "--remove -d example.com"}
	last := -1
	for _, step := range order {
		at := strings.Index(calls, step)
		if at < 0 || at < last {
			t.Errorf("turn 3: %q is missing or out of its place:\n%s", step, calls)
		}
		last = at
	}
	if got := h.read("home/sites/mysite/site.env"); got != "# Written by prod-migrate.sh.\nPORT=20001\nT8K_DOMAIN=a.com\nT8K_REDIRECT_DOMAINS=example.com\nT8K_CERT_NAME=a.com\n" {
		t.Errorf("site.env after the promote:\n%s", got)
	}
	site := h.read("nginx/sites-available/t8k-mysite.conf")
	wantAll(t, "the site's nginx file", site, "server_name www.a.com;", "return 301 https://a.com$request_uri;", "    server_name a.com;\n")
	wantNone(t, "the site's nginx file", site, "example.com")
	wantAll(t, "the redirects file", h.read("nginx/sites-available/t8k-mysite-redirects.conf"), "server_name example.com *.example.com;", "return 301 https://a.com$request_uri;")
	if got := h.read("home/sites/mysite/t8k-go-server/config/t8k/tenants.json"); !strings.Contains(got, `"a.com"`) {
		t.Errorf("the registry after the promote: %s", got)
	}
	// The certificate under the old name is ended, and nothing is left in root's folder.
	if h.exists("etc-t8k/certs/example.com") || h.exists("acme-home/example.com_ecc") || h.exists("etc-t8k/domains/mysite") {
		t.Error("the old certificate or the promote's folder is still there")
	}
	kept := strings.Join(h.kept(), " ")
	wantAll(t, "kept", kept, "promote/record", "promote/files/frontend.env", "promote/files/site.env", "promote/files/t8k-mysite.conf", "promote/files/go/t8k/tenants.json", "promote/files/go/default/brand.json")
	job := map[string]any{}
	if err := json.Unmarshal([]byte(h.read("home/sites/mysite/domain-jobs/PROMOTE1.state.json")), &job); err != nil {
		t.Fatal(err)
	}
	if result, _ := job["result"].(map[string]any); job["status"] != "succeeded" || result["domain"] != "a.com" || result["redirectDomains"] != "example.com" || result["oldDomain"] != "example.com" {
		t.Errorf("the job's end: %v", job)
	}
	wantAll(t, "the job's log", h.read("home/sites/mysite/domain-jobs/PROMOTE1.log"), "Job PROMOTE1: promote a.com", "Site mysite is now at a.com. example.com redirects to it.")

	// The site passes --verify under its new domain, and can be promoted back.
	if out, code, _ := h.run("site mysite --verify"); code != 0 {
		t.Errorf("--verify after the promote: exit %d\n%s", code, out)
	}
	if _, _, code, _ := h.job("PROMOTE2", `{"action":"promote","names":["example.com"]}`); code != 10 {
		t.Fatalf("promoting back, turn 1: exit %d", code)
	}
	if out, code, _ := h.run("site mysite --job PROMOTE2 --non-interactive --built"); code != 0 {
		t.Fatalf("promoting back, turn 3: exit %d\n%s", code, out)
	}
	if got := h.read("home/sites/mysite/site.env"); !strings.HasSuffix(got, "T8K_DOMAIN=example.com\nT8K_REDIRECT_DOMAINS=a.com\nT8K_CERT_NAME=example.com\n") {
		t.Errorf("site.env after promoting back:\n%s", got)
	}
}

// The frontend could not be built: the second call undoes what the first prepared, and
// the site is exactly as it was.
func TestDomainsPromoteNotBuilt(t *testing.T) {
	h := promoteHost(t, "single")
	siteEnv := h.read("home/sites/mysite/site.env")
	frontend := h.read("home/sites/mysite/src/my-tractstack/.env")
	if _, _, code, _ := h.job("P1", `{"action":"promote","names":["a.com"]}`); code != 10 {
		t.Fatalf("turn 1: exit %d", code)
	}
	out, code, calls := h.run("site mysite --job P1 --non-interactive --not-built")
	if code != 1 {
		t.Fatalf("--not-built: exit %d, want 1\n%s", code, out)
	}
	// The old certificate is handed back to the site before the new one is ended.
	wantAll(t, "calls", calls, "cert-hook example.com mysite\n", "acme.sh --home $ROOT/acme-home --remove -d a.com\n")
	wantNone(t, "calls", calls, "systemctl stop", "systemctl start", "nginx", "go --set-domain")
	if h.read("home/sites/mysite/certs/fullchain.pem") != h.read("etc-t8k/certs/example.com/fullchain.pem") {
		t.Error("the site's certificate is not the old one from root's store")
	}
	if h.read("home/sites/mysite/site.env") != siteEnv || h.read("home/sites/mysite/src/my-tractstack/.env") != frontend {
		t.Error("the site's files are not as they were")
	}
	if h.exists("etc-t8k/domains/mysite") || h.exists("etc-t8k/certs/a.com") || !h.exists("etc-t8k/certs/example.com") {
		t.Error("the promote's folder or the new certificate is left, or the old certificate is gone")
	}
	state := map[string]any{}
	json.Unmarshal([]byte(h.read("home/sites/mysite/domain-jobs/P1.state.json")), &state)
	if state["status"] != "failed" || !strings.Contains(state["message"].(string), "could not be built for a.com. The site is as it was.") {
		t.Errorf("the job's end: %v", state)
	}
	// A second promote can be started.
	if _, _, code, _ := h.job("P2", `{"action":"promote","names":["a.com"]}`); code != 10 {
		t.Errorf("a promote after a failed one: exit %d", code)
	}

	// A second call that nobody prepared does nothing.
	h = promoteHost(t, "single")
	for _, turn := range []string{"--built", "--not-built"} {
		out, code, calls := h.run("site mysite --job NOBODY --non-interactive " + turn)
		if code != 1 || !strings.Contains(out, "No promote of this site was prepared by job NOBODY") {
			t.Errorf("%s with nothing prepared: exit %d\n%s\n%s", turn, code, out, calls)
		}
		wantNone(t, turn+" calls", calls, "systemctl", "nginx", "acme.sh", "go --set-domain")
	}
	// Nor does one for another job than the one that prepared.
	if _, _, code, _ := h.job("MINE", `{"action":"promote","names":["a.com"]}`); code != 10 {
		t.Fatalf("turn 1: exit %d", code)
	}
	if _, code, calls := h.run("site mysite --job OTHER --non-interactive --built"); code != 1 || strings.Contains(calls, "systemctl stop") {
		t.Errorf("--built for another job: exit %d\n%s", code, calls)
	}
}

// A failure in the switch puts back, in reverse, everything that was replaced, and ends
// with status 11 so that the concierge puts the frontend back.
func TestDomainsPromotePutsBack(t *testing.T) {
	cases := []struct {
		name   string
		break_ func(h *domainsHost)
		want   string
	}{
		{"the Go server's domains cannot be moved", func(h *domainsHost) { h.env["GO_FAILS"] = "yes" }, "The Go server's registered domains could not be moved."},
		{"nginx refuses", func(h *domainsHost) { h.env["NGINX_REFUSES"] = "once" }, "nginx refused the new configuration"},
		{"the site does not answer", func(h *domainsHost) { h.env["SITE_DOWN"] = "yes" }, "The Go server does not answer under the new domain"},
		{"the old domain does not redirect", func(h *domainsHost) { h.env["WRONG_REDIRECT"] = "example.com" }, "The old domain does not redirect to the new one"},
		{"the new frontend cannot reach the Go server", func(h *domainsHost) { h.env["SITE_MAINT"] = "yes" }, "sends the visitor to its maintenance page"},
		// What nobody foresaw: the nginx folder cannot be written.
		{"an unforeseen stop", func(h *domainsHost) { os.Chmod(filepath.Join(h.dir, "nginx/sites-available"), 0o555) }, "The switch stopped before its end."},
	}
	for _, c := range cases {
		h := promoteHost(t, "single")
		before := map[string]string{}
		for _, file := range []string{"home/sites/mysite/site.env", "home/sites/mysite/src/my-tractstack/.env", "nginx/sites-available/t8k-mysite.conf",
			"nginx/sites-available/t8k-mysite-redirects.conf", "home/sites/mysite/t8k-go-server/config/t8k/tenants.json",
			"home/sites/mysite/t8k-go-server/config/default/brand.json", "home/sites/mysite/certs/fullchain.pem"} {
			before[file] = h.read(file)
		}
		if _, _, code, _ := h.job("P1", `{"action":"promote","names":["a.com"]}`); code != 10 {
			t.Fatalf("%s: turn 1: exit %d", c.name, code)
		}
		c.break_(h)
		out, code, calls := h.run("site mysite --job P1 --non-interactive --built")
		os.Chmod(filepath.Join(h.dir, "nginx/sites-available"), 0o755)
		if code != 11 {
			t.Fatalf("%s: turn 3: exit %d, want 11\n%s\n%s", c.name, code, out, calls)
		}
		for file, was := range before {
			if got := h.read(file); got != was {
				t.Errorf("%s: %s is not as it was:\n%s\nwas:\n%s", c.name, file, got, was)
			}
		}
		// The Go server is running again, and the new certificate's entry is ended.
		if strings.LastIndex(calls, "systemctl start tractstack-go@mysite") < strings.LastIndex(calls, "systemctl stop tractstack-go@mysite") {
			t.Errorf("%s: the Go server was left stopped:\n%s", c.name, calls)
		}
		wantAll(t, c.name+" calls", calls, "--remove -d a.com\n")
		wantNone(t, c.name+" calls", calls, "--remove -d example.com")
		if h.exists("etc-t8k/domains/mysite") || !h.exists("acme-home/example.com_ecc") {
			t.Errorf("%s: the promote's folder is left, or the old certificate's record is gone", c.name)
		}
		state := map[string]any{}
		json.Unmarshal([]byte(h.read("home/sites/mysite/domain-jobs/P1.state.json")), &state)
		if state["status"] != "failed" || !strings.Contains(state["message"].(string), c.want) || !strings.Contains(state["message"].(string), "Everything was put back: the site is under example.com again.") {
			t.Errorf("%s: the job's end: %v", c.name, state)
		}
		// The site passes --verify as it did before, and a second promote can be started.
		delete(h.env, "GO_FAILS")
		delete(h.env, "SITE_DOWN")
		delete(h.env, "WRONG_REDIRECT")
		delete(h.env, "NGINX_REFUSES")
		delete(h.env, "SITE_MAINT")
		if out, code, _ := h.run("site mysite --verify"); code != 0 {
			t.Errorf("%s: --verify after the put-back: exit %d\n%s", c.name, code, out)
		}
		if _, _, code, _ := h.job("P2", `{"action":"promote","names":["a.com"]}`); code != 10 {
			t.Errorf("%s: a promote after a put-back: exit %d", c.name, code)
		}
	}
}

// What stops a promote in its first call, with nothing changed.
func TestDomainsPromoteRefusals(t *testing.T) {
	cases := []struct {
		name    string
		kind    string
		setup   func(h *domainsHost)
		request string
		want    string
	}{
		{"a name that is not a redirect domain", "single", nil, `{"action":"promote","names":["b.ca"]}`, "b.ca is not a redirect domain of this site"},
		{"two names", "single", nil, `{"action":"promote","names":["a.com","b.ca"]}`, "A promote names one name."},
		{"no name", "single", nil, `{"action":"promote","names":[]}`, "A promote names one name."},
		{"a certificate that lacks the name", "single", func(h *domainsHost) {
			h.write("home/sites/mysite/certs/fullchain.pem", "example.com\n*.example.com\n", 0o644)
		}, `{"action":"promote","names":["a.com"]}`, "The site's certificate does not hold a.com and its wildcard."},
		{"a name behind a proxy", "single", func(h *domainsHost) { h.env["RESOLVED"] = "example.com 203.0.113.10\na.com 104.16.0.1" },
			`{"action":"promote","names":["a.com"]}`, "turn the proxy off for a.com (set it to DNS only), then promote it."},
		{"a multi-tenant site whose new name has no wildcard record", "multi", nil, `{"action":"promote","names":["a.com"]}`,
			"Create an address record for *.a.com, the same as for a.com, then promote it."},
		{"a Go server older than the flag", "single", func(h *domainsHost) { h.env["GO_OLD"] = "yes" }, `{"action":"promote","names":["a.com"]}`,
			"The site's Go server is older than this script"},
		{"an earlier promote that stopped half-way", "single", func(h *domainsHost) {
			h.write("etc-t8k/domains/mysite/record", "job=EARLIER\nold=example.com\nnew=a.com\n", 0o600)
		}, `{"action":"promote","names":["a.com"]}`, "An earlier promote of this site stopped half-way (job EARLIER, from example.com to a.com)"},
		{"sudo rights from before the promote", "single", func(h *domainsHost) {
			h.write("sudoers/t8k-services", "t8k ALL=(root) NOPASSWD: /usr/local/lib/t8k/t8k-domains.sh ^site [a-z0-9][a-z0-9-]{1,10}[a-z0-9] --job [A-Za-z0-9_-]+ --non-interactive$\n", 0o644)
		}, `{"action":"promote","names":["a.com"]}`, "t8k-domains.sh server --sudo-rights"},
		{"a frontend that calls another address", "single", func(h *domainsHost) {
			h.write("home/sites/mysite/src/my-tractstack/.env", "PUBLIC_GO_BACKEND=https://elsewhere.net:10001\n", 0o644)
		}, `{"action":"promote","names":["a.com"]}`, "this script does not know how to move it"},
	}
	for _, c := range cases {
		h := promoteHost(t, c.kind)
		if c.setup != nil {
			c.setup(h)
		}
		siteEnv := h.read("home/sites/mysite/site.env")
		state, out, code, calls := h.job("P1", c.request)
		message, _ := state["message"].(string)
		if code != 1 || state["status"] != "failed" || !strings.Contains(message, c.want) {
			t.Errorf("%s: exit %d, state %v\n%s", c.name, code, state, out)
		}
		wantNone(t, c.name+" calls", calls, "acme.sh", "systemctl stop", "nginx -t", "go --set-domain example.com=a.com (")
		if h.read("home/sites/mysite/site.env") != siteEnv {
			t.Errorf("%s: site.env was changed", c.name)
		}
		if c.name != "an earlier promote that stopped half-way" && h.exists("etc-t8k/domains/mysite") {
			t.Errorf("%s: a promote's folder was left", c.name)
		}
	}

	// The certificate cannot be ordered: the frontend's .env is as it was and nothing is left.
	h := promoteHost(t, "single")
	frontend := h.read("home/sites/mysite/src/my-tractstack/.env")
	h.env["ISSUE_STATUS"] = "1"
	state, _, code, _ := h.job("P1", `{"action":"promote","names":["a.com"]}`)
	if code != 1 || state["status"] != "failed" || h.read("home/sites/mysite/src/my-tractstack/.env") != frontend || h.exists("etc-t8k/domains/mysite") {
		t.Errorf("the certificate cannot be ordered: exit %d, state %v", code, state)
	}

	// On a multi-tenant site whose new name has its wildcard record, the first call passes.
}

// Two names that are parent and child of each other share one certificate whatever
// their order: a promote between them orders nothing.
func TestDomainsPromoteBetweenParentAndChild(t *testing.T) {
	h := newDomainsHost(t)
	h.site("mysite", "app.example.com", "single")
	h.env["RESOLVED"] = "app.example.com 203.0.113.10\nexample.com 203.0.113.10"
	h.env["T8K_DOMAINS_STATE"] = filepath.Join(h.dir, "etc-t8k", "domains")
	h.env["T8K_SUDOERS_FILE"] = filepath.Join(h.dir, "sudoers", "t8k-services")
	h.write("sudoers/t8k-services", "t8k ALL=(root) NOPASSWD: /usr/local/lib/t8k/t8k-domains.sh ^site x --job y --non-interactive( --built| --not-built)?$\n", 0o644)
	os.MkdirAll(filepath.Join(h.dir, "home/sites/mysite/domain-jobs"), 0o755)
	h.write("home/sites/mysite/bin/tractstack-go", "#!/bin/bash\nexit 0\n", 0o755)
	if out, code, _ := h.run("site mysite --redirect-domain example.com --rewrite-nginx --non-interactive"); code != 0 {
		t.Fatalf("setting the site up: exit %d\n%s", code, out)
	}
	state, out, code, calls := h.job("P1", `{"action":"promote","names":["example.com"]}`)
	if code != 10 {
		t.Fatalf("turn 1: exit %d, state %v\n%s", code, state, out)
	}
	wantNone(t, "calls", calls, "acme.sh")
	wantAll(t, "the record", h.read("etc-t8k/domains/mysite/record"), "old_cert_name=example.com\n", "new_cert_name=example.com\n", "ordered=no\n")
	wantAll(t, "output", out, "nothing is ordered")
	out, code, calls = h.run("site mysite --job P1 --non-interactive --built")
	if code != 0 {
		t.Fatalf("turn 3: exit %d\n%s", code, out)
	}
	wantNone(t, "calls", calls, "acme.sh")
	if got := h.read("home/sites/mysite/site.env"); !strings.HasSuffix(got, "T8K_DOMAIN=example.com\nT8K_REDIRECT_DOMAINS=app.example.com\nT8K_CERT_NAME=example.com\n") {
		t.Errorf("site.env:\n%s", got)
	}
}

// --promote from the terminal queues the job as the site's Go server would, and follows it.
func TestDomainsPromoteFromTheTerminal(t *testing.T) {
	h := promoteHost(t, "single")
	// The concierge of this test: while the script waits, it ends the one queued job.
	ends := `
sleep() {
  local request
  for request in "$T8K_HOME"/sites/mysite/domain-jobs/cli-*.json; do
    [[ "$request" == *.state.json ]] && continue
    echo "the job's log line" >"${request%.json}.log"
    echo "{\"status\": \"$JOB_ENDS\", \"message\": \"the reason\"}" >"${request%.json}.state.json"
  done
}
`
	run := func(args, ending string) (string, int) {
		script, _ := filepath.Abs("../scripts/t8k-domains.sh")
		body := "source " + script + "\nRED='' GREEN='' BLUE='' YELLOW='' WHITE='' RESET=''\nRETRY_SLEEP=0\nwhoami() { echo root; }\nparse_args " + args +
			"\ncheck_root\nload_installer\n" + domainsOverrides + ends + "\nrun_action\necho RETURNED\n"
		env := []string{"JOB_ENDS=" + ending}
		for k, v := range h.env {
			env = append(env, k+"="+v)
		}
		out, code := runBashScript(t, h.dir, "terminal.sh", body, env)
		return strings.ReplaceAll(out, h.dir, "$ROOT"), code
	}

	out, code := run("site mysite --promote a.com --non-interactive", "succeeded")
	if code != 0 || !strings.Contains(out, "Promoted.") {
		t.Fatalf("exit %d\n%s", code, out)
	}
	wantAll(t, "output", out, "Promote a.com to be the domain of site mysite", "example.com becomes a redirect domain",
		"Everyone signed in is signed out", "sign-in callbacks at Google", "Queued as job cli-", "the job's log line")
	requests, _ := filepath.Glob(filepath.Join(h.dir, "home/sites/mysite/domain-jobs/cli-*.json"))
	var request string
	for _, r := range requests {
		if !strings.HasSuffix(r, ".state.json") {
			request = r
		}
	}
	id := strings.TrimSuffix(filepath.Base(request), ".json")
	if !regexp.MustCompile(`^cli-[0-9]{14}-[a-z]{6}$`).MatchString(id) {
		t.Errorf("the job's id: %q", id)
	}
	var queued map[string]any
	b, _ := os.ReadFile(request)
	if err := json.Unmarshal(b, &queued); err != nil || queued["action"] != "promote" || len(queued["names"].([]any)) != 1 || queued["names"].([]any)[0] != "a.com" || queued["queuedAt"] == "" {
		t.Errorf("the request: %s", b)
	}
	if got := h.read("home/state/build-" + id + ".csv"); got != "site=mysite,command=domains,job="+id+"\n" {
		t.Errorf("the trigger: %q", got)
	}

	// A job that fails ends the command in an error, with the reason.
	os.RemoveAll(filepath.Join(h.dir, "home/sites/mysite/domain-jobs"))
	os.MkdirAll(filepath.Join(h.dir, "home/sites/mysite/domain-jobs"), 0o755)
	if out, code = run("site mysite --promote a.com --non-interactive", "failed"); code != 1 || !strings.Contains(out, "The promote failed: the reason") {
		t.Errorf("a failed job: exit %d\n%s", code, out)
	}

	// A job of the site that has not ended is in the way.
	if out, code = func() (string, int) {
		h.write("home/sites/mysite/domain-jobs/OPEN.json", `{"action":"set","names":[]}`, 0o644)
		return run("site mysite --promote a.com --non-interactive", "succeeded")
	}(); code != 1 || !strings.Contains(out, "A domains job of this site has not ended (OPEN)") {
		t.Errorf("an unfinished job: exit %d\n%s", code, out)
	}
	os.Remove(filepath.Join(h.dir, "home/sites/mysite/domain-jobs/OPEN.json"))

	// Not a redirect domain; and at a terminal, anything but yes changes nothing.
	if out, code = run("site mysite --promote b.ca --non-interactive", "succeeded"); code != 1 || !strings.Contains(out, "b.ca is not a redirect domain of this site") {
		t.Errorf("not a redirect domain: exit %d\n%s", code, out)
	}
	if out, code = run("site mysite --promote a.com <<<no", "succeeded"); code != 1 || !strings.Contains(out, "Nothing was changed.") {
		t.Errorf("answering no: exit %d\n%s", code, out)
	}
	for _, args := range []string{"site mysite --promote", "site mysite --promote a.com --redirect-domain b.ca", "site mysite --promote a.com --verify",
		"site mysite --built", "site mysite --job J --non-interactive --promote a.com"} {
		if out, code := run(args, "succeeded"); code != 1 {
			t.Errorf("%q: exit %d, want 1\n%s", args, code, out)
		}
	}
}

// A multi-tenant site: the new domain needs its wildcard record, every tenant's old
// address is proved to redirect to its new one, and the nginx files carry the tenants.
func TestDomainsPromoteMultiTenant(t *testing.T) {
	h := promoteHost(t, "multi")
	h.env["RESOLVED"] += "\n*.a.com 203.0.113.10"
	if state, out, code, _ := h.job("P1", `{"action":"promote","names":["a.com"]}`); code != 10 {
		t.Fatalf("turn 1: exit %d, state %v\n%s", code, state, out)
	}
	out, code, calls := h.run("site mysite --job P1 --non-interactive --built")
	if code != 0 {
		t.Fatalf("turn 3: exit %d\n%s\n%s", code, out, calls)
	}
	wantAll(t, "calls", calls, "https://example.com/t8k-check", "https://t8k-probe.example.com/t8k-check")
	site := h.read("nginx/sites-available/t8k-mysite.conf")
	wantAll(t, "the site's nginx file", site, "a.com")
	wantNone(t, "the site's nginx file", site, "example.com")
	redirects := h.read("nginx/sites-available/t8k-mysite-redirects.conf")
	wantAll(t, "the redirects file", redirects, "server_name example.com www.example.com;", "return 301 https://a.com$request_uri;",
		`server_name ~^([^.]+)\.example\.com$;`, "return 301 https://$1.a.com$request_uri;")
	if got := h.read("home/sites/mysite/site.env"); !strings.Contains(got, "T8K_DOMAIN=a.com\nT8K_REDIRECT_DOMAINS=example.com\nT8K_CERT_NAME=a.com\n") {
		t.Errorf("site.env:\n%s", got)
	}
	if out, code, _ := h.run("site mysite --verify"); code != 0 {
		t.Errorf("--verify after the promote: exit %d\n%s", code, out)
	}
}

// With other redirect domains: the old domain goes first, the others keep their order.
func TestDomainsPromoteKeepsTheOtherRedirectDomains(t *testing.T) {
	h := promoteHost(t, "single")
	if out, code, _ := h.run("site mysite --redirect-domain a.com --redirect-domain b.ca --non-interactive"); code != 0 {
		t.Fatalf("adding b.ca: exit %d\n%s", code, out)
	}
	if _, out, code, _ := h.job("P1", `{"action":"promote","names":["b.ca"]}`); code != 10 {
		t.Fatalf("turn 1: exit %d\n%s", code, out)
	}
	if out, code, _ := h.run("site mysite --job P1 --non-interactive --built"); code != 0 {
		t.Fatalf("turn 3: exit %d\n%s", code, out)
	}
	if got := h.read("home/sites/mysite/site.env"); !strings.Contains(got, "T8K_DOMAIN=b.ca\nT8K_REDIRECT_DOMAINS=example.com,a.com\nT8K_CERT_NAME=b.ca\n") {
		t.Errorf("site.env:\n%s", got)
	}
}
