#!/bin/bash

# TractStack domains
# Shows and changes the names of one installed site. A site has one domain, where its
# pages and its Go server answer, and any number of redirect domains, which only send
# the visitor to the domain.
#
# Usage, as root:
#   ./t8k-domains.sh site <site-id>                        # show the site's names
#   ./t8k-domains.sh site <site-id> --redirect-domain <name> [--redirect-domain <name> ...]
#   ./t8k-domains.sh site <site-id> --no-redirect-domains
#   ./t8k-domains.sh site <site-id> --rewrite-nginx        # write the site's nginx file again
#   ./t8k-domains.sh site <site-id> --verify               # check everything, change nothing
#   ./t8k-domains.sh site <site-id> --check <name> [--check <name> ...]
#                                                          # say what a name needs; change nothing
#   ./t8k-domains.sh site <site-id> --promote <name>       # a redirect domain becomes the
#                                                          # site's domain; the old domain
#                                                          # becomes a redirect domain
#   ./t8k-domains.sh main ...                              # the same for site default
#
# One tenant of a multi-tenant site, for its own names:
#
#   ./t8k-domains.sh site <site-id> tenant <tenant>                       # show
#   ./t8k-domains.sh site <site-id> tenant <tenant> --redirect-domain <d> # set the list
#   ./t8k-domains.sh site <site-id> tenant <tenant> --no-redirect-domains
#   ./t8k-domains.sh site <site-id> tenant <tenant> --check <name>
#   ./t8k-domains.sh site <site-id> tenant <tenant> --promote <name>      # the tenant's
#                                                                         # domain
#   ./t8k-domains.sh site <site-id> tenant <tenant> --forget              # take all of
#                                                          # the tenant's own names away
#   ./t8k-domains.sh server                                # show this server's challenge domain
#   ./t8k-domains.sh server --challenge-domain <domain>    # set it
#   ./t8k-domains.sh server --sudo-rights                  # give the t8k user the installer's rights
#
# From StoryKeep, through the build concierge, which runs as t8k and has the one sudo
# right for exactly this line:
#   ./t8k-domains.sh site <site-id> --job <job-id> --non-interactive
# The site's Go server has written what is wanted to <site>/domain-jobs/<job-id>.json.
# Nothing in that file is trusted: every name in it passes the same checks as a name
# typed at the terminal. The job's state and log are written beside it for the Go server.
#
# A promote takes two calls of that line, because the frontend has to be built in its
# middle and only the concierge can have that done. The first call ends with status 10:
# "build the site's frontend, then call again". The second has one more word, --built or
# --not-built. Status 11 from it: the change failed and everything of this script's was
# put back; the concierge puts the frontend back.
#
#   --non-interactive   ask nothing
#   --standby           the site's names point at another server: where they point is not asked
#
# The redirect domains given are the whole new list: the one command adds, removes and
# replaces. --rewrite-nginx may be given with a change of the redirect domains.
#
# A name whose DNS is in a zone the server's Cloudflare token sees needs nothing more. A
# name whose DNS is elsewhere needs one record, created once by whoever holds its DNS:
#   _acme-challenge.<name>  CNAME  _acme-challenge.<this server's challenge domain>
# --check says which, and whether the record is there.
#
# This script has no text of its own for a certificate order, a check of a name or an
# nginx file: it takes those functions from the installer beside it, by name, so there
# is one text of each. What it replaces it keeps in /home/t8k/removed/domains-<site>-<time>/.

set -euo pipefail

GREEN='\033[32m'
BLUE='\033[34m'
YELLOW='\033[33m'
RED='\033[31m'
WHITE='\033[97m'
RESET='\033[0m'

# Where everything lives. Tests point these at a temp directory.
T8K_HOME="${T8K_HOME:-/home/t8k}"
NGINX_DIR="${NGINX_DIR:-/etc/nginx}"
REMOVED_DIR="$T8K_HOME/removed"
# The installer this script takes its functions from: the one beside it.
INSTALLER="${T8K_INSTALLER:-$(dirname "${BASH_SOURCE[0]}")/t8k-install.sh}"
LOCK_FILE="${T8K_DOMAINS_LOCK:-/run/lock/t8k-domains.lock}"
RUN_STAMP=$(date +%Y%m%d-%H%M%S)
# Seconds between two tries of asking a site that has just been reloaded.
RETRY_SLEEP=2

# What the installer holds for root, and what this script takes from it.
INSTALLER_VALUES=(ACME_HOME CERT_STORE CERT_HOOK CLOUDFLARE_SECRETS_FILE NGINX_BINARY SERVER_ENV_FILE SCRIPTS_DIR)
INSTALLER_FUNCTIONS=(valid_hostname resolve_name cloudflare_secrets_usable cloudflare_zone_of
  name_points_here name_extras redirect_answers sites_names redirect_names_fault
  certificate_order certificate_name certificate_sans certificate_holds certificate_is_held
  server_challenge_domain challenge_domain_fault set_server_challenge_domain
  challenge_record_of name_challenge sudoers_line
  issue_certificate install_certificate nginx_site_file nginx_redirects_file
  nginx_tenant_file write_cert_hook)

NON_INTERACTIVE=false
STANDBY=false
TARGET_SITE=""
TARGET_SERVER=false
ACTION="show"
REWRITE_NGINX=false
NEW_REDIRECTS=()
CHECK_NAMES=()
NEW_CHALLENGE_DOMAIN=""
SERVER_SUDO_RIGHTS=false
# A job queued by the site's Go server (--job): its id, its files, and when it began.
JOB_ID=""
JOB_STATE_FILE=""
JOB_STARTED_AT=""
JOB_ACTION=""
# The second call of a promote's job: built or not-built.
JOB_TURN=""
# --promote <name>, from the terminal.
PROMOTE_NAME=""
# What a promote remembers between its two calls, in a folder only root can write.
PROMOTE_ROOT="${T8K_DOMAINS_STATE:-/etc/t8k/domains}"
PROMOTE_DIR=""
# The installer's functions read these.
SITE_ID=""
DOMAIN=""
INSTALL_TYPE=""
ALLOCATED_ASTRO_PORT=""
# Only an install sets this (--challenge); here the challenge domain is the server's own.
CHALLENGE_DOMAIN=""
REDIRECT_DOMAINS=()
# The rest of what a site's files say.
SITE_DIR=""
SITE_GO_PORT=""
SITE_CERT_NAME=""
SITE_HAS_REDIRECT_LINE=false
SITE_HAS_CERT_NAME_LINE=false
KEEP_DIR=""
# One tenant of a multi-tenant site ("site <id> tenant <tenant>", or a job that names
# one): what its record says. The installer's nginx_tenant_file and install_certificate
# read these.
TENANT_ID=""
TENANT_DOMAIN=""
TENANT_REDIRECT_DOMAINS=()
TENANT_CERT_NAME=""
# <tenant>.<the site's domain>: where every tenant begins, and what the site's own
# nginx file and certificate answer.
TENANT_FIRST=""
TENANT_RECORD=""
FORGET=false
# The tenant a job is for, from its request; empty for a job of the site itself.
JOB_TENANT=""
ORDERED_CERT_NAME=""

say() { echo -e "$*"; }

die() {
  echo -e "${RED}❌ $*${RESET}" >&2
  if [[ -n "$JOB_STATE_FILE" ]]; then
    job_state failed "" "$*" || true
  fi
  exit 1
}

# In a job, says which part of the work begins, for the browser to show. At a terminal it
# does nothing: the script's own lines say it.
phase() {
  if [[ -n "$JOB_STATE_FILE" ]]; then
    job_state started "$1" ""
  fi
}

# ---------------------------------------------------------------------------------
# The installer's own text
# ---------------------------------------------------------------------------------

# Prints one function of the installer: from its "name() {" line to the last "}" in
# column 0 before the next function starts. A function's here-documents may hold such a
# line of their own (the nginx files do), so the first one is not the end.
installer_function() {
  awk -v name="$1" '
    $0 == name "() {" { on = 1; kept = ""; held = "" }
    on && $0 != name "() {" && /^[a-zA-Z_][a-zA-Z0-9_]*\(\) \{$/ { exit }
    on { held = held $0 "\n"; if ($0 == "}") { kept = kept held; held = "" } }
    END { printf "%s", kept }
  ' "$INSTALLER"
}

load_installer() {
  local name line text
  if [[ ! -f "$INSTALLER" ]]; then
    die "No installer at ${INSTALLER}: this script takes its certificate, name and nginx functions from it."
  fi
  for name in "${INSTALLER_VALUES[@]}"; do
    line=$(grep -m1 "^${name}=" "$INSTALLER" || true)
    if [[ -z "$line" ]]; then
      die "The installer beside this script is not the one it was released with: it sets no ${name}."
    fi
    eval "$line"
  done
  for name in "${INSTALLER_FUNCTIONS[@]}"; do
    text=$(installer_function "$name")
    if [[ -z "$text" ]]; then
      die "The installer beside this script is not the one it was released with: it has no function ${name}."
    fi
    eval "$text"
  done
  # Tests point root's places at a temp directory.
  ACME_HOME="${T8K_ACME_HOME:-$ACME_HOME}"
  CERT_STORE="${T8K_CERT_STORE:-$CERT_STORE}"
  CERT_HOOK="${T8K_CERT_HOOK:-$CERT_HOOK}"
  CLOUDFLARE_SECRETS_FILE="${T8K_CLOUDFLARE_SECRETS_FILE:-$CLOUDFLARE_SECRETS_FILE}"
  NGINX_BINARY="${T8K_NGINX_BINARY:-$NGINX_BINARY}"
  SERVER_ENV_FILE="${T8K_SERVER_ENV_FILE:-$SERVER_ENV_FILE}"
  SUDOERS_FILE="${T8K_SUDOERS_FILE:-/etc/sudoers.d/t8k-services}"
}

# dig reads the one DNS record of a name whose certificate is answered at the server's
# challenge domain. A server installed before this script existed does not have it.
require_dig() {
  if ! command -v dig &>/dev/null; then
    die "dig is not installed, and this script needs it to read a name's DNS record. Install it with:  sudo apt update && sudo apt install bind9-dnsutils"
  fi
}

# ---------------------------------------------------------------------------------
# Small tools
# ---------------------------------------------------------------------------------

check_root() {
  if [[ "$(whoami)" != "root" ]]; then
    die "Run this as root: sudo $0 $*"
  fi
}

# Runs a command as the t8k user. Everything this script reads or writes in a folder
# t8k owns goes through here, so that root follows no link planted there.
as_t8k() {
  runuser -u t8k -- "$@"
}

# Every call of acme.sh that is not the installer's own. acme.sh stops, with "It seems
# that you are using sudo", when it is started through sudo from a terminal by a user who
# is not root, and this script is always started through sudo: so sudo's variables are
# cleared, as the installer clears them.
acme() {
  env -u SUDO_COMMAND -u SUDO_USER -u SUDO_UID -u SUDO_GID "${ACME_HOME}/acme.sh" --home "$ACME_HOME" "$@"
}

take_lock() {
  mkdir -p "$(dirname "$LOCK_FILE")"
  exec {LOCK_FD}>"$LOCK_FILE"
  if ! flock -n "$LOCK_FD"; then
    die "Another run of t8k-domains.sh is at work on this server (${LOCK_FILE}). Try again when it has ended."
  fi
}

ask_yes() {
  if [[ "$NON_INTERACTIVE" == true ]]; then
    return 0
  fi
  local answer=""
  read -r -p "$1 [yes/N]: " answer || true
  [[ "$answer" == "yes" ]]
}

# Keeps a copy of a file before it is replaced: the first copy of a file in a run is the
# one kept.
keep() {
  local path="$1"
  if [[ ! -e "$path" && ! -L "$path" ]]; then
    return 0
  fi
  if [[ -z "$KEEP_DIR" ]]; then
    KEEP_DIR="${REMOVED_DIR}/domains-${SITE_ID}-${RUN_STAMP}"
  fi
  mkdir -p "$KEEP_DIR"
  if [[ ! -e "$KEEP_DIR/$(basename "$path")" ]]; then
    cp -a -- "$path" "$KEEP_DIR/"
  fi
}

in_list() {
  local wanted="$1" item
  shift
  for item in "$@"; do
    if [[ "$item" == "$wanted" ]]; then
      return 0
    fi
  done
  return 1
}

# ---------------------------------------------------------------------------------
# Arguments
# ---------------------------------------------------------------------------------

valid_site_id() {
  [[ "$1" =~ ^[a-z0-9][a-z0-9-]{1,10}[a-z0-9]$ ]]
}

show_usage() {
  echo "Usage: $0 site <site-id> [--redirect-domain <name> ...] [--no-redirect-domains] [--rewrite-nginx] [--verify] [--check <name> ...] [--standby] [--non-interactive]"
  echo "       $0 server [--challenge-domain <domain>]"
  echo
  echo "  site <site-id>             The site (main: the same as site default)"
  echo "  (nothing more)             Show the site's domain and redirect domains"
  echo "  --redirect-domain <name>   A redirect domain; the names given are the whole new list"
  echo "  --no-redirect-domains      The site has no redirect domain"
  echo "  --rewrite-nginx            Write the site's nginx file again, from the installer"
  echo "  --verify                   Check everything about the site's names; change nothing"
  echo "  --check <name>             Say what a name needs to be a name of the site; change nothing"
  echo "  --promote <name>           Make a redirect domain the site's domain; the old domain"
  echo "                             becomes a redirect domain"
  echo "  tenant <tenant>            After 'site <id>': one tenant of a multi-tenant site. It takes"
  echo "                             --redirect-domain, --no-redirect-domains, --check, --promote"
  echo "                             and --forget (take all of the tenant's own names away)"
  echo "  --standby                  The names point at another server: do not ask where they point"
  echo "  --non-interactive          Ask nothing"
  echo
  echo "  server                     Show this server's challenge domain: where the certificate"
  echo "                             challenges of names with DNS elsewhere are answered"
  echo "  --challenge-domain <name>  Set it"
  echo "  --sudo-rights              Give the t8k user the rights the installer gives it today"
  echo "                             (for a server installed before a right was added)"
}

parse_args() {
  local named_redirects=false no_redirects=false
  while [[ $# -gt 0 ]]; do
    case "$1" in
    main)
      TARGET_SITE="default"
      shift
      ;;
    server)
      TARGET_SERVER=true
      shift
      ;;
    --sudo-rights)
      SERVER_SUDO_RIGHTS=true
      shift
      ;;
    --promote)
      if [[ -z "${2:-}" ]] || [[ "$2" == --* ]]; then
        die "--promote requires a domain name"
      fi
      PROMOTE_NAME="$2"
      shift 2
      ;;
    --built)
      JOB_TURN="built"
      shift
      ;;
    --not-built)
      JOB_TURN="not-built"
      shift
      ;;
    --job)
      if [[ -z "${2:-}" ]] || [[ ! "$2" =~ ^[A-Za-z0-9_-]+$ ]]; then
        die "--job requires a job id: letters, digits, '-' and '_' only"
      fi
      JOB_ID="$2"
      shift 2
      ;;
    --challenge-domain)
      if [[ -z "${2:-}" ]] || [[ "$2" == --* ]]; then
        die "--challenge-domain requires a domain name"
      fi
      NEW_CHALLENGE_DOMAIN="$2"
      shift 2
      ;;
    --challenge-domain=*)
      if [[ -z "${1#*=}" ]]; then
        die "--challenge-domain requires a domain name"
      fi
      NEW_CHALLENGE_DOMAIN="${1#*=}"
      shift
      ;;
    --check)
      if [[ -z "${2:-}" ]] || [[ "$2" == --* ]]; then
        die "--check requires a domain name"
      fi
      CHECK_NAMES+=("$2")
      shift 2
      ;;
    --check=*)
      if [[ -z "${1#*=}" ]]; then
        die "--check requires a domain name"
      fi
      CHECK_NAMES+=("${1#*=}")
      shift
      ;;
    site)
      if [[ -z "${2:-}" ]]; then
        die "Site ID required after 'site'"
      fi
      if ! valid_site_id "$2"; then
        die "Not a site ID: $2"
      fi
      TARGET_SITE="$2"
      shift 2
      ;;
    tenant)
      if [[ -z "${2:-}" ]] || [[ "$2" == --* ]]; then
        die "Tenant ID required after 'tenant'"
      fi
      if ! valid_site_id "$2"; then
        die "Not a tenant ID: $2"
      fi
      TENANT_ID="$2"
      shift 2
      ;;
    --forget)
      FORGET=true
      shift
      ;;
    --redirect-domain)
      if [[ -z "${2:-}" ]] || [[ "$2" == --* ]]; then
        die "--redirect-domain requires a domain name"
      fi
      NEW_REDIRECTS+=("$2")
      named_redirects=true
      shift 2
      ;;
    --redirect-domain=*)
      if [[ -z "${1#*=}" ]]; then
        die "--redirect-domain requires a domain name"
      fi
      NEW_REDIRECTS+=("${1#*=}")
      named_redirects=true
      shift
      ;;
    --no-redirect-domains)
      no_redirects=true
      shift
      ;;
    --rewrite-nginx)
      REWRITE_NGINX=true
      shift
      ;;
    --verify)
      ACTION="verify"
      shift
      ;;
    --standby)
      STANDBY=true
      shift
      ;;
    --non-interactive)
      NON_INTERACTIVE=true
      shift
      ;;
    --help | -h)
      show_usage
      exit 0
      ;;
    *)
      echo -e "${RED}Unknown option: $1${RESET}" >&2
      show_usage >&2
      exit 1
      ;;
    esac
  done

  if [[ "$TARGET_SERVER" == true ]]; then
    if [[ -n "$TARGET_SITE" || "$named_redirects" == true || "$no_redirects" == true || "$REWRITE_NGINX" == true || "$ACTION" == "verify" || ${#CHECK_NAMES[@]} -gt 0 || -n "$JOB_ID" ]]; then
      die "'server' is about this server's own settings: it takes --challenge-domain or --sudo-rights, and nothing of a site."
    fi
    if [[ "$SERVER_SUDO_RIGHTS" == true && -n "$NEW_CHALLENGE_DOMAIN" ]]; then
      die "--sudo-rights and --challenge-domain are two changes: give one at a time."
    fi
    ACTION="server-show"
    if [[ -n "$NEW_CHALLENGE_DOMAIN" ]]; then
      ACTION="server-set"
    elif [[ "$SERVER_SUDO_RIGHTS" == true ]]; then
      ACTION="server-sudo"
    fi
    return 0
  fi
  if [[ "$SERVER_SUDO_RIGHTS" == true ]]; then
    die "--sudo-rights is a setting of the server: $0 server --sudo-rights"
  fi
  if [[ -n "$NEW_CHALLENGE_DOMAIN" ]]; then
    die "--challenge-domain is a setting of the server: $0 server --challenge-domain <domain>"
  fi
  if [[ -z "$TARGET_SITE" ]]; then
    echo -e "${RED}Name the site: site <site-id>${RESET}" >&2
    show_usage >&2
    exit 1
  fi
  if [[ "$named_redirects" == true && "$no_redirects" == true ]]; then
    die "--redirect-domain and --no-redirect-domains cannot be given together."
  fi
  if [[ "$FORGET" == true && -z "$TENANT_ID" ]]; then
    die "--forget is for one tenant of a multi-tenant site: site <site-id> tenant <tenant> --forget"
  fi
  # One tenant of a multi-tenant site. A job names its tenant in its own file, never here.
  if [[ -n "$TENANT_ID" ]]; then
    if [[ -n "$JOB_ID" || -n "$JOB_TURN" ]]; then
      die "A job names its tenant in its own file: give --job without 'tenant'."
    fi
    if [[ "$REWRITE_NGINX" == true || "$ACTION" == "verify" || "$STANDBY" == true ]]; then
      die "--rewrite-nginx, --verify and --standby are about a whole site: give them without 'tenant'."
    fi
    local wanted=0
    if [[ "$named_redirects" == true || "$no_redirects" == true ]]; then
      wanted=$((wanted + 1))
      ACTION="tenant-set"
    fi
    if [[ ${#CHECK_NAMES[@]} -gt 0 ]]; then
      wanted=$((wanted + 1))
      ACTION="tenant-check"
    fi
    if [[ -n "$PROMOTE_NAME" ]]; then
      wanted=$((wanted + 1))
      ACTION="tenant-promote"
    fi
    if [[ "$FORGET" == true ]]; then
      wanted=$((wanted + 1))
      ACTION="tenant-forget"
    fi
    if ((wanted > 1)); then
      die "A change of the redirect domains, --check, --promote and --forget are four things: give one at a time."
    fi
    if ((wanted == 0)); then
      ACTION="tenant-show"
    fi
    return 0
  fi
  # A job says what is wanted in its own file: nothing else is taken from the command
  # line, and nothing is ever asked.
  if [[ -n "$JOB_TURN" && -z "$JOB_ID" ]]; then
    die "--built and --not-built are the second call of a job: they need --job."
  fi
  if [[ -n "$JOB_ID" ]]; then
    if [[ "$named_redirects" == true || "$no_redirects" == true || "$REWRITE_NGINX" == true || "$ACTION" == "verify" || ${#CHECK_NAMES[@]} -gt 0 || "$STANDBY" == true || "$NON_INTERACTIVE" != true || -n "$PROMOTE_NAME" ]]; then
      die "--job takes what is wanted from the job's own file: give it with --non-interactive and nothing else."
    fi
    ACTION="job"
    return 0
  fi
  if [[ "$ACTION" == "verify" ]]; then
    if [[ "$named_redirects" == true || "$no_redirects" == true || "$REWRITE_NGINX" == true || ${#CHECK_NAMES[@]} -gt 0 || -n "$PROMOTE_NAME" ]]; then
      die "--verify changes nothing: give it alone."
    fi
    return 0
  fi
  if [[ ${#CHECK_NAMES[@]} -gt 0 ]]; then
    if [[ "$named_redirects" == true || "$no_redirects" == true || "$REWRITE_NGINX" == true || -n "$PROMOTE_NAME" ]]; then
      die "--check changes nothing: give it without a change."
    fi
    ACTION="check"
    return 0
  fi
  if [[ -n "$PROMOTE_NAME" ]]; then
    if [[ "$named_redirects" == true || "$no_redirects" == true || "$REWRITE_NGINX" == true || "$STANDBY" == true ]]; then
      die "--promote is one change by itself: give it alone."
    fi
    ACTION="promote"
    return 0
  fi
  if [[ "$named_redirects" == true || "$no_redirects" == true ]]; then
    ACTION="set"
  elif [[ "$REWRITE_NGINX" == true ]]; then
    ACTION="rewrite"
  fi
}

# ---------------------------------------------------------------------------------
# The site as its files say it is
# ---------------------------------------------------------------------------------

# Reads the site's names and ports from its site.env and its Go .env, as the t8k user,
# and checks each before it is used: they go unquoted into nginx and command lines.
read_site() {
  SITE_ID="$1"
  SITE_DIR="$T8K_HOME/sites/$SITE_ID"
  if [[ ! -d "$SITE_DIR" ]]; then
    die "No site '${SITE_ID}' on this server: ${SITE_DIR} is not there."
  fi
  local env_text go_env redirects name
  if ! env_text=$(as_t8k cat "$SITE_DIR/site.env" 2>/dev/null); then
    die "Site '${SITE_ID}' has no site.env to read its domain from (${SITE_DIR}/site.env)."
  fi
  DOMAIN=$(sed -n 's/^T8K_DOMAIN=//p' <<<"$env_text" | head -1)
  ALLOCATED_ASTRO_PORT=$(sed -n 's/^PORT=//p' <<<"$env_text" | head -1)
  if ! valid_hostname "$DOMAIN"; then
    die "T8K_DOMAIN in ${SITE_DIR}/site.env is not a hostname: '${DOMAIN}'."
  fi
  if [[ ! "$ALLOCATED_ASTRO_PORT" =~ ^[0-9]{2,5}$ ]]; then
    die "PORT in ${SITE_DIR}/site.env is not a port: '${ALLOCATED_ASTRO_PORT}'."
  fi

  REDIRECT_DOMAINS=()
  SITE_HAS_REDIRECT_LINE=false
  if grep -q '^T8K_REDIRECT_DOMAINS=' <<<"$env_text"; then
    SITE_HAS_REDIRECT_LINE=true
    redirects=$(sed -n 's/^T8K_REDIRECT_DOMAINS=//p' <<<"$env_text" | head -1)
    if [[ -n "$redirects" ]]; then
      IFS=, read -ra REDIRECT_DOMAINS <<<"$redirects"
    fi
    for name in "${REDIRECT_DOMAINS[@]}"; do
      if ! valid_hostname "$name"; then
        die "T8K_REDIRECT_DOMAINS in ${SITE_DIR}/site.env holds '${name}', which is not a hostname."
      fi
    done
  fi

  # A site.env without the line is of a site installed before the line existed: its
  # certificate is named for its domain.
  SITE_CERT_NAME="$DOMAIN"
  SITE_HAS_CERT_NAME_LINE=false
  if grep -q '^T8K_CERT_NAME=' <<<"$env_text"; then
    SITE_HAS_CERT_NAME_LINE=true
    SITE_CERT_NAME=$(sed -n 's/^T8K_CERT_NAME=//p' <<<"$env_text" | head -1)
    if ! valid_hostname "$SITE_CERT_NAME"; then
      die "T8K_CERT_NAME in ${SITE_DIR}/site.env is not a hostname: '${SITE_CERT_NAME}'."
    fi
  fi

  go_env=$(as_t8k cat "$SITE_DIR/src/tractstack-go/.env" 2>/dev/null || true)
  INSTALL_TYPE="dedicated"
  if grep -q '^ENABLE_MULTI_TENANT=true$' <<<"$go_env"; then
    INSTALL_TYPE="multi"
  fi
  SITE_GO_PORT=$(sed -n 's/^PORT=//p' <<<"$go_env" | head -1)
  if [[ ! "$SITE_GO_PORT" =~ ^[0-9]{2,5}$ ]]; then
    SITE_GO_PORT=""
  fi
}

site_kind() {
  if [[ "$INSTALL_TYPE" == "multi" ]]; then
    echo multi
  else
    echo single
  fi
}

# Replaces the two lines of the site's names in site.env and keeps every other line. It
# is written as the t8k user, into a temporary file that is renamed over the old.
write_site_env_names() {
  local cert_name="$1" redirect_list env_file="$SITE_DIR/site.env"
  redirect_list=$(
    IFS=,
    echo "${REDIRECT_DOMAINS[*]}"
  )
  keep "$env_file"
  {
    as_t8k cat "$env_file" | grep -v -e '^T8K_REDIRECT_DOMAINS=' -e '^T8K_CERT_NAME=' || true
    echo "T8K_REDIRECT_DOMAINS=${redirect_list}"
    echo "T8K_CERT_NAME=${cert_name}"
  } | as_t8k tee "${env_file}.tmp.$$" >/dev/null
  as_t8k mv -f "${env_file}.tmp.$$" "$env_file"
  SITE_CERT_NAME="$cert_name"
  SITE_HAS_REDIRECT_LINE=true
  SITE_HAS_CERT_NAME_LINE=true
}

# ---------------------------------------------------------------------------------
# nginx
# ---------------------------------------------------------------------------------

site_nginx_name() { echo "t8k-${SITE_ID}"; }
redirects_nginx_name() { echo "t8k-${SITE_ID}-redirects"; }

# Puts one nginx file in place and links it; with no text, takes file and link away. The
# file it replaces is kept first.
put_nginx_file() {
  local name="$1" text="$2"
  local available="$NGINX_DIR/sites-available/${name}.conf" enabled="$NGINX_DIR/sites-enabled/${name}.conf"
  keep "$available"
  if [[ -z "$text" ]]; then
    rm -f "$enabled" "$available"
    return 0
  fi
  mkdir -p "$NGINX_DIR/sites-available" "$NGINX_DIR/sites-enabled"
  printf '%s\n' "$text" >"${available}.tmp.$$"
  mv -f "${available}.tmp.$$" "$available"
  ln -sf "$available" "$enabled"
}

# Puts back the file kept by put_nginx_file, or takes the new one away when there was
# none before.
restore_nginx_file() {
  local name="$1"
  local available="$NGINX_DIR/sites-available/${name}.conf" enabled="$NGINX_DIR/sites-enabled/${name}.conf"
  if [[ -n "$KEEP_DIR" && -e "$KEEP_DIR/${name}.conf" ]]; then
    cp -a -- "$KEEP_DIR/${name}.conf" "$available"
    ln -sf "$available" "$enabled"
  else
    rm -f "$enabled" "$available"
  fi
}

# Tests nginx's whole configuration and reloads it. When nginx refuses, the files named
# are put back, the old configuration is proved, and the run stops with nginx's words.
test_and_reload_nginx() {
  local refusal name
  if refusal=$("$NGINX_BINARY" -t 2>&1); then
    systemctl reload nginx
    return 0
  fi
  for name in "$@"; do
    restore_nginx_file "$name"
  done
  if "$NGINX_BINARY" -t >/dev/null 2>&1; then
    echo -e "${RED}❌ nginx refuses the new configuration. The files are as they were, and nginx was not reloaded.${RESET}" >&2
  else
    echo -e "${RED}❌ nginx refuses the new configuration, and still refuses with the files put back: something else in ${NGINX_DIR} is wrong.${RESET}" >&2
  fi
  echo "$refusal" >&2
  if [[ -n "$JOB_STATE_FILE" ]]; then
    job_state failed "" "nginx refused the new configuration; its files are as they were. $(head -3 <<<"$refusal" | paste -sd' ')" || true
  fi
  exit 1
}

# ---------------------------------------------------------------------------------
# The certificate
# ---------------------------------------------------------------------------------

# Orders the certificate for DOMAIN and REDIRECT_DOMAINS as they are now, and has it
# installed into the site. When acme.sh already holds a valid certificate for exactly
# these names it says so (status 2), and nothing is ordered.
order_certificate() {
  local status=0 cert_name
  cert_name=$(certificate_name)
  say "${BLUE}Ordering the certificate for $(certificate_order "$DOMAIN" "${REDIRECT_DOMAINS[@]}" | paste -sd' ')...${RESET}"
  issue_certificate || status=$?
  if [[ $status -ne 0 && $status -ne 2 ]]; then
    die "acme.sh could not issue the certificate (status ${status}). The site keeps the certificate it had."
  fi
  mkdir -p "${CERT_STORE}/${cert_name}"
  chmod 700 "${CERT_STORE}/${cert_name}"
  if ! install_certificate; then
    die "acme.sh could not install the certificate for ${cert_name}."
  fi
}

# Ends a certificate that no site uses any more: off acme.sh's renewal list, and its
# folders moved aside, as the uninstaller ends a removed site's.
end_certificate() {
  local name="$1" path dest
  if [[ -z "$KEEP_DIR" ]]; then
    KEEP_DIR="${REMOVED_DIR}/domains-${SITE_ID}-${RUN_STAMP}"
  fi
  if ! acme --remove -d "$name"; then
    say "${YELLOW}acme.sh could not take ${name} off its renewal list; its folders are moved aside all the same.${RESET}"
  fi
  for path in "${CERT_STORE}/${name}" "${ACME_HOME}/${name}_ecc" "${ACME_HOME}/${name}"; do
    if [[ -e "$path" ]]; then
      dest="$KEEP_DIR/certificate-$(basename "$(dirname "$path")")"
      mkdir -p "$dest"
      mv -- "$path" "$dest/"
    fi
  done
  say "The certificate named ${name} is ended; its files are in ${KEEP_DIR}."
}

# ---------------------------------------------------------------------------------
# Asking the site
# ---------------------------------------------------------------------------------

# One answer from this machine itself, under a name: the HTTP status, or 000.
local_status() {
  local name="$1" port="$2" path="$3"
  curl -s -o /dev/null -w '%{http_code}' --connect-timeout 3 --max-time 8 \
    --resolve "${name}:${port}:127.0.0.1" "https://${name}:${port}${path}" || true
}

# The site's pages and its Go server answer on this machine, as the installer requires
# of a new site. Prints one line per fault; returns 1 when there is any.
site_answers_here() {
  local status try failed=0
  for ((try = 1; try <= 3; try++)); do
    status=$(local_status "$DOMAIN" 443 /)
    if [[ "$status" =~ ^[1-4][0-9][0-9]$ ]]; then
      break
    fi
    sleep "$RETRY_SLEEP"
  done
  if [[ ! "$status" =~ ^[1-4][0-9][0-9]$ ]]; then
    echo "The site does not answer on this machine at https://${DOMAIN}/ (HTTP ${status:-none})."
    failed=1
  fi
  if [[ -z "$SITE_GO_PORT" ]]; then
    echo "The site's Go port could not be read from ${SITE_DIR}/src/tractstack-go/.env."
    return 1
  fi
  for ((try = 1; try <= 3; try++)); do
    status=$(local_status "$DOMAIN" "$SITE_GO_PORT" /health)
    if [[ "$status" == "200" ]]; then
      break
    fi
    sleep "$RETRY_SLEEP"
  done
  if [[ "$status" != "200" ]]; then
    echo "The site's Go server does not answer on this machine at https://${DOMAIN}:${SITE_GO_PORT}/health (HTTP ${status:-none})."
    failed=1
  fi
  return $failed
}

# ---------------------------------------------------------------------------------
# What a name needs
# ---------------------------------------------------------------------------------

# How a name's certificate challenge is answered, as a line to print.
challenge_line() {
  local word
  word=$(name_challenge "$1")
  case "${word%% *}" in
  zone) echo "certificate: this server manages its DNS; nothing is needed" ;;
  alias) echo "certificate: answered at this server's challenge domain, through the name's record" ;;
  *) echo "certificate: ${word#missing }" ;;
  esac
}

# Everything about one name that decides whether it can be a name of the site. Sets:
#   CHECK_FAULT        the rule it breaks, or nothing
#   CHECK_CHALLENGE    zone, alias or missing; CHECK_CHALLENGE_WHY says why it is missing
#   CHECK_RECORD_WANTED, CHECK_RECORD_FOUND   the record of a name that is not in a zone
#                      of ours: what _acme-challenge.<name> has to be a CNAME to, and is
#   CHECK_POINTS       yes or no; CHECK_POINTS_WHY says what was found and wanted
#   CHECK_WWW, CHECK_WILDCARD   yes or no: reported, never held against the name
#   CHECK_READY        yes when the name can be added as it is
check_name() {
  local name="$1" word challenge extras
  CHECK_FAULT="" CHECK_CHALLENGE="" CHECK_CHALLENGE_WHY="" CHECK_RECORD_WANTED="" CHECK_RECORD_FOUND=""
  CHECK_POINTS=no CHECK_POINTS_WHY="" CHECK_WWW=no CHECK_WILDCARD=no CHECK_READY=no

  # A name the site already has breaks no rule by being named again.
  if [[ -n "$TENANT_ID" ]]; then
    # For a tenant: its own names, under its own domain, which has no tenants below it.
    if ! in_list "$name" "${TENANT_REDIRECT_DOMAINS[@]}"; then
      CHECK_FAULT=$(redirect_names_fault "${SITE_ID}/${TENANT_ID}" "$TENANT_DOMAIN" single "$name")
    fi
  elif ! in_list "$name" "${REDIRECT_DOMAINS[@]}"; then
    CHECK_FAULT=$(redirect_names_fault "$SITE_ID" "$DOMAIN" "$(site_kind)" "$name")
  fi
  if [[ -n "$CHECK_FAULT" ]]; then
    return 0
  fi

  word=$(name_challenge "$name")
  CHECK_CHALLENGE="${word%% *}"
  if [[ "$CHECK_CHALLENGE" == "missing" ]]; then
    CHECK_CHALLENGE_WHY="${word#missing }"
  fi
  if [[ "$CHECK_CHALLENGE" != "zone" ]]; then
    challenge=$(server_challenge_domain)
    if [[ -n "$challenge" ]]; then
      CHECK_RECORD_WANTED="_acme-challenge.${challenge}"
      CHECK_RECORD_FOUND=$(challenge_record_of "$name" || true)
    fi
  fi

  if CHECK_POINTS_WHY=$(name_points_here "$name" "$DOMAIN"); then
    CHECK_POINTS=yes
  fi
  extras=$(name_extras "$name" "$DOMAIN")
  if grep -qx "www yes" <<<"$extras"; then
    CHECK_WWW=yes
  fi
  if grep -qx "wildcard yes" <<<"$extras"; then
    CHECK_WILDCARD=yes
  fi

  if [[ "$CHECK_CHALLENGE" != "missing" && "$CHECK_POINTS" == "yes" ]]; then
    CHECK_READY=yes
  fi
}

# --check: what each name needs, and whether it has it. It changes nothing, and ends in an
# error when a name is not ready, so that a script can use it.
check_names() {
  local name ready=true
  for name in "${CHECK_NAMES[@]}"; do
    check_name "$name"
    say "${WHITE}${name}${RESET}"
    if [[ -n "$CHECK_FAULT" ]]; then
      say "  ${RED}cannot be a name of this site:${RESET} ${CHECK_FAULT}"
      ready=false
      continue
    fi
    case "$CHECK_CHALLENGE" in
    zone)
      say "  certificate: this server manages this name's DNS; nothing is needed"
      ;;
    alias)
      say "  certificate: _acme-challenge.${name}  CNAME  ${CHECK_RECORD_WANTED}  (found)"
      ;;
    *)
      say "  ${YELLOW}certificate: ${CHECK_CHALLENGE_WHY}${RESET}"
      if [[ -n "$CHECK_RECORD_WANTED" ]]; then
        say "    found: ${CHECK_RECORD_FOUND:-no record}"
      fi
      ;;
    esac
    if [[ "$CHECK_POINTS" == "yes" ]]; then
      say "  address: points here"
    else
      say "  ${YELLOW}address: ${CHECK_POINTS_WHY}${RESET}"
    fi
    say "  also pointing here (not needed): www ${CHECK_WWW}, every other subdomain ${CHECK_WILDCARD}"
    if [[ "$CHECK_READY" == "yes" ]]; then
      say "  ${GREEN}ready${RESET}"
    else
      say "  ${RED}not ready${RESET}"
      ready=false
    fi
  done
  [[ "$ready" == true ]]
}

# ---------------------------------------------------------------------------------
# The server's challenge domain
# ---------------------------------------------------------------------------------

# The certificates in acme.sh that are answered at a challenge domain: their names, one
# per line.
certificates_answered_at() {
  local conf alias
  for conf in "$ACME_HOME"/*/*.conf; do
    [[ -f "$conf" ]] || continue
    alias=$(acme_conf_value "$conf" Le_ChallengeAlias)
    if [[ ",${alias}," == *",$1,"* ]]; then
      acme_conf_value "$conf" Le_Domain
      echo
    fi
  done
}

show_server() {
  local challenge users
  challenge=$(server_challenge_domain)
  if [[ -z "$challenge" ]]; then
    say "This server has no challenge domain. A name whose DNS is not in a zone its Cloudflare token sees cannot be given a certificate here."
    say "Set one with:  $0 server --challenge-domain <a domain in a zone the token sees>"
    return 0
  fi
  say "This server's challenge domain: ${WHITE}${challenge}${RESET} (${SERVER_ENV_FILE})"
  say "A name whose DNS is elsewhere needs, once:  _acme-challenge.<name>  CNAME  _acme-challenge.${challenge}"
  users=$(certificates_answered_at "$challenge" | paste -sd' ')
  say "Certificates answered there now: ${users:-none}"
}

set_challenge_domain() {
  local new="$1" old fault users
  old=$(server_challenge_domain)
  if [[ "$old" == "$new" ]]; then
    say "${GREEN}✅ This server's challenge domain is already ${new}.${RESET}"
    return 0
  fi
  fault=$(challenge_domain_fault "$new")
  if [[ -n "$fault" ]]; then
    die "$fault"
  fi
  if [[ -n "$old" ]]; then
    users=$(certificates_answered_at "$old" | paste -sd' ')
    if [[ -n "$users" ]]; then
      die "Certificates on this server are answered at ${old}: ${users}. The DNS record of each such name points there, so the challenge domain cannot be changed while they are."
    fi
  fi
  set_server_challenge_domain "$new"
  say "${GREEN}✅ This server's challenge domain is ${new} (${SERVER_ENV_FILE}).${RESET}"
}

# ---------------------------------------------------------------------------------
# Show
# ---------------------------------------------------------------------------------

show_site() {
  local name fault extras expiry cert_file="$SITE_DIR/certs/fullchain.pem"
  say "${WHITE}Site ${SITE_ID}${RESET} ($(site_kind)-tenant)"
  say "  Domain: ${WHITE}${DOMAIN}${RESET}"
  say "    $(challenge_line "$DOMAIN")"
  if [[ "$STANDBY" != true ]]; then
    if [[ -n "$SITE_GO_PORT" && "$(local_status "$DOMAIN" "$SITE_GO_PORT" /health)" == "200" ]]; then
      say "    answers on this machine"
    else
      say "    ${YELLOW}does not answer on this machine${RESET}"
    fi
  fi
  if [[ ${#REDIRECT_DOMAINS[@]} -eq 0 ]]; then
    say "  Redirect domains: none"
  else
    say "  Redirect domains:"
    for name in "${REDIRECT_DOMAINS[@]}"; do
      say "    ${WHITE}${name}${RESET}"
      if [[ "$STANDBY" == true ]]; then
        continue
      fi
      if fault=$(name_points_here "$name" "$DOMAIN"); then
        say "      points here"
      else
        say "      does not point here by its addresses (behind a proxy, or pointed elsewhere)"
      fi
      if fault=$(redirect_answers "$name" "$DOMAIN"); then
        say "      answers: redirects to https://${DOMAIN}"
      else
        say "      ${YELLOW}${fault}${RESET}"
      fi
      extras=$(name_extras "$name" "$DOMAIN" | paste -sd, | sed 's/,/, /')
      say "      also pointing here: ${extras}"
      say "      $(challenge_line "$name")"
    done
  fi
  if as_t8k test -f "$cert_file"; then
    say "  Certificate (named ${SITE_CERT_NAME}): $(certificate_sans "$cert_file" | paste -sd' ')"
    expiry=$(as_t8k cat "$cert_file" | openssl x509 -noout -enddate 2>/dev/null | sed 's/^notAfter=//')
    say "    last day: ${expiry:-unknown}"
  else
    say "  ${YELLOW}Certificate: none in ${SITE_DIR}/certs${RESET}"
  fi
}

# ---------------------------------------------------------------------------------
# Change the redirect domains, and write the site's nginx file again
# ---------------------------------------------------------------------------------

# The site's own nginx file as the installer would write it today; the difference from
# the file in place is shown, and asked about at a terminal. Sets SITE_FILE_TEXT, or
# leaves it empty when the file is already so.
SITE_FILE_TEXT=""
prepare_site_file() {
  local available
  available="$NGINX_DIR/sites-available/$(site_nginx_name).conf"
  SITE_FILE_TEXT=$(nginx_site_file)
  if [[ -f "$available" ]] && [[ "$(cat "$available")" == "$SITE_FILE_TEXT" ]]; then
    say "The site's nginx file is already what the installer writes: ${available}"
    SITE_FILE_TEXT=""
    return 0
  fi
  say "${BLUE}The site's nginx file will be written again. The difference:${RESET}"
  diff -u "$available" <(printf '%s\n' "$SITE_FILE_TEXT") || true
  if ! ask_yes "Write ${available} again?"; then
    die "Nothing was changed."
  fi
}

# The one path for every change: the new list of redirect domains (NEW_REDIRECTS), and
# with REWRITE_NGINX the site's own file too.
change_site() {
  local old=("${REDIRECT_DOMAINS[@]}") new=("${NEW_REDIRECTS[@]}")
  local added=() removed=() name fault
  if [[ "$ACTION" == "rewrite" ]]; then
    new=("${old[@]}")
  fi
  for name in "${new[@]}"; do
    in_list "$name" "${old[@]}" || added+=("$name")
  done
  for name in "${old[@]}"; do
    in_list "$name" "${new[@]}" || removed+=("$name")
  done

  # 1. Checks. Nothing is changed before every one has passed.
  phase checking
  fault=$(redirect_names_fault "$SITE_ID" "$DOMAIN" "$(site_kind)" "${new[@]}")
  if [[ -n "$fault" ]]; then
    die "$fault"
  fi
  if [[ ${#added[@]} -gt 0 ]]; then
    if ! cloudflare_secrets_usable; then
      die "${CLOUDFLARE_SECRETS_FILE} holds no Cloudflare API token, so no certificate can be issued for the new names."
    fi
    for name in "${added[@]}"; do
      fault=$(name_challenge "$name")
      if [[ "$fault" == missing* ]]; then
        die "No certificate can be issued for ${name}: ${fault#missing }"
      fi
      if [[ "$STANDBY" != true ]] && ! fault=$(name_points_here "$name" "$DOMAIN"); then
        die "$fault"
      fi
    done
  fi
  if [[ "$REWRITE_NGINX" == true ]]; then
    prepare_site_file
  fi
  local list_changed=false
  if [[ ${#added[@]} -gt 0 || ${#removed[@]} -gt 0 || "${old[*]}" != "${new[*]}" ]]; then
    list_changed=true
  fi
  if [[ "$list_changed" == false && -z "$SITE_FILE_TEXT" && "$SITE_HAS_REDIRECT_LINE" == true && "$SITE_HAS_CERT_NAME_LINE" == true ]]; then
    say "${GREEN}✅ Nothing to change.${RESET}"
    return 0
  fi

  local first_cert_name="$SITE_CERT_NAME" cert_name="$SITE_CERT_NAME"

  # 2. The certificate, when a name is added: for every name the site has now and the
  # new ones. A name that is going is still in it, so that it is never served with a
  # certificate that lacks it.
  if [[ ${#added[@]} -gt 0 ]]; then
    REDIRECT_DOMAINS=("${old[@]}" "${added[@]}")
    phase ordering
    order_certificate
    cert_name=$(certificate_name)
  fi

  # 3. The nginx files.
  local touched=()
  REDIRECT_DOMAINS=("${new[@]}")
  phase writing
  if [[ "$list_changed" == true ]]; then
    put_nginx_file "$(redirects_nginx_name)" "$(nginx_redirects_file)"
    touched+=("$(redirects_nginx_name)")
  fi
  if [[ -n "$SITE_FILE_TEXT" ]]; then
    put_nginx_file "$(site_nginx_name)" "$SITE_FILE_TEXT"
    touched+=("$(site_nginx_name)")
  fi
  if [[ ${#touched[@]} -gt 0 ]]; then
    phase reloading
    test_and_reload_nginx "${touched[@]}"
  fi

  # 4. site.env.
  write_site_env_names "$cert_name"

  # 5. The certificate, when a name is removed: now for the new list alone.
  if [[ ${#removed[@]} -gt 0 ]]; then
    phase ordering
    order_certificate
    cert_name=$(certificate_name)
    if [[ "$cert_name" != "$SITE_CERT_NAME" ]]; then
      write_site_env_names "$cert_name"
    fi
  fi

  # 6. Proof.
  phase proving
  local failed=false status
  for name in "${new[@]}"; do
    status=0
    fault=$(redirect_answers "$name" "$DOMAIN" --resolve "${name}:443:127.0.0.1") || status=$?
    if [[ $status -ne 0 ]]; then
      echo -e "${RED}❌ On this machine: ${fault}${RESET}"
      failed=true
      continue
    fi
    say "${GREEN}✅ ${name} redirects to https://${DOMAIN}.${RESET}"
    # A redirect domain that was already there may be behind a proxy by now: it is asked
    # through its own name too. No connection from here is not a fault.
    if in_list "$name" "${old[@]}" && [[ "$STANDBY" != true ]]; then
      status=0
      fault=$(redirect_answers "$name" "$DOMAIN") || status=$?
      if [[ $status -eq 1 ]]; then
        echo -e "${RED}❌ ${fault}${RESET}"
        failed=true
      elif [[ $status -eq 2 ]]; then
        say "${YELLOW}${fault} (asked from this server through its own name; not held against it)${RESET}"
      fi
    fi
  done
  if [[ -n "$SITE_FILE_TEXT" ]] && ! fault=$(site_answers_here); then
    echo -e "${RED}❌ ${fault}${RESET}"
    failed=true
  fi
  if [[ "$failed" == true ]]; then
    die "The change is written, but the site does not answer as it should. What was replaced is in ${KEEP_DIR:-(nothing was replaced)}."
  fi

  # The certificate under its old name is ended only now, when the site is proved.
  if [[ "$cert_name" != "$first_cert_name" ]]; then
    end_certificate "$first_cert_name"
  fi

  say "${GREEN}✅ Site ${SITE_ID}: domain ${DOMAIN}; redirect domains: ${new[*]:-none}.${RESET}"
  if [[ -n "$KEEP_DIR" ]]; then
    say "What was replaced is kept in ${KEEP_DIR}."
  fi
}

# ---------------------------------------------------------------------------------
# Verify
# ---------------------------------------------------------------------------------

VERIFY_FAULTS=0
v_ok() { echo -e "  ${GREEN}ok${RESET}     $*"; }
v_note() { echo -e "  ${YELLOW}note${RESET}   $*"; }
v_fault() {
  echo -e "  ${RED}FAULT${RESET}  $*"
  VERIFY_FAULTS=$((VERIFY_FAULTS + 1))
}

# One value of a certificate's record in acme.sh. acme.sh keeps some of them encoded.
acme_conf_value() {
  local file="$1" key="$2" value
  value=$(sed -n "s/^${key}='\(.*\)'\$/\1/p" "$file" | head -1)
  if [[ "$value" == __ACME_BASE64__START_*__ACME_BASE64__END_ ]]; then
    value="${value#__ACME_BASE64__START_}"
    value="${value%__ACME_BASE64__END_}"
    value=$(printf '%s' "$value" | base64 -d 2>/dev/null || true)
  fi
  printf '%s' "$value"
}

# The file of a certificate's record in acme.sh, or nothing.
acme_conf_file() {
  local name="$1" file
  for file in "${ACME_HOME}/${name}_ecc/${name}.conf" "${ACME_HOME}/${name}/${name}.conf"; do
    if [[ -f "$file" ]]; then
      echo "$file"
      return 0
    fi
  done
}

verify_site() {
  local name fault status text file order
  say "${WHITE}Site ${SITE_ID}${RESET}: domain ${DOMAIN}; redirect domains: ${REDIRECT_DOMAINS[*]:-none}"

  # site.env
  if [[ "$SITE_HAS_REDIRECT_LINE" == true && "$SITE_HAS_CERT_NAME_LINE" == true ]]; then
    v_ok "site.env records the redirect domains and the certificate's name (${SITE_CERT_NAME})"
  else
    v_fault "site.env has no T8K_REDIRECT_DOMAINS or no T8K_CERT_NAME line: the site was installed before they existed, and has not been brought up to date"
  fi
  if [[ "$(certificate_name)" == "$SITE_CERT_NAME" ]]; then
    v_ok "the certificate's name is what the site's names give"
  else
    v_fault "site.env names the certificate ${SITE_CERT_NAME}, but the site's names give $(certificate_name)"
  fi

  # nginx
  file="$NGINX_DIR/sites-available/$(site_nginx_name).conf"
  if [[ -f "$file" ]] && [[ "$(cat "$file")" == "$(nginx_site_file)" ]]; then
    v_ok "the site's nginx file is what the installer writes"
  else
    v_fault "the site's nginx file is not what the installer writes: ${file} (--rewrite-nginx writes it again)"
  fi
  if [[ ! -L "$NGINX_DIR/sites-enabled/$(site_nginx_name).conf" ]]; then
    v_fault "the site's nginx file is not linked in ${NGINX_DIR}/sites-enabled"
  fi
  file="$NGINX_DIR/sites-available/$(redirects_nginx_name).conf"
  text=$(nginx_redirects_file)
  if [[ -z "$text" ]]; then
    if [[ -e "$file" || -L "$NGINX_DIR/sites-enabled/$(redirects_nginx_name).conf" ]]; then
      v_fault "the site has no redirect domain, but a redirects file is there: ${file}"
    else
      v_ok "no redirect domains and no redirects file"
    fi
  elif [[ -f "$file" ]] && [[ "$(cat "$file")" == "$text" ]] && [[ -L "$NGINX_DIR/sites-enabled/$(redirects_nginx_name).conf" ]]; then
    v_ok "the redirects file is what the installer writes, and is linked"
  else
    v_fault "the redirects file is missing, not linked, or not what the installer writes: ${file}"
  fi

  # Other nginx files that claim one of the site's names, or borrow its certificate.
  local other names_pattern
  names_pattern=$(printf '%s\n' "$DOMAIN" "${REDIRECT_DOMAINS[@]}" | sed 's/[.]/\\./g' | paste -sd'|')
  for other in "$NGINX_DIR"/sites-enabled/*; do
    [[ -e "$other" ]] || continue
    case "$(basename "$other")" in
    "$(site_nginx_name).conf" | "$(redirects_nginx_name).conf") continue ;;
    esac
    if grep -Eq "^[[:space:]]*server_name[[:space:]].*[[:space:]](www\.)?(${names_pattern})[[:space:];]" "$other"; then
      v_fault "another nginx file names one of this site's names: ${other}"
    elif grep -q "/sites/${SITE_ID}/certs/" "$other"; then
      v_note "another nginx file uses this site's certificate files: ${other}"
    fi
  done

  # The certificate
  mapfile -t order < <(certificate_order "$DOMAIN" "${REDIRECT_DOMAINS[@]}")
  local live="$SITE_DIR/certs/fullchain.pem" store="${CERT_STORE}/${SITE_CERT_NAME}/fullchain.pem"
  if ! as_t8k test -f "$live"; then
    v_fault "the site has no certificate at ${live}"
  else
    if certificate_holds "$live" "${order[@]}"; then
      v_ok "the site's certificate holds every name: ${order[*]}"
    else
      v_fault "the site's certificate lacks one of: ${order[*]} (it holds: $(certificate_sans "$live" | paste -sd' '))"
    fi
    if [[ -f "$store" ]] && cmp -s "$store" <(as_t8k cat "$live"); then
      v_ok "it is the certificate in root's store (${CERT_STORE}/${SITE_CERT_NAME})"
    else
      v_fault "the site's certificate is not the one in root's store (${store})"
    fi
    if as_t8k cat "$live" | openssl x509 -noout -checkend $((14 * 24 * 3600)) >/dev/null 2>&1; then
      v_ok "its last day is more than 14 days away"
    else
      v_fault "the certificate's last day is 14 days away or less: it has not renewed"
    fi
  fi

  # acme.sh's record of it
  file=$(acme_conf_file "$SITE_CERT_NAME")
  if [[ -z "$file" ]]; then
    v_fault "acme.sh has no certificate named ${SITE_CERT_NAME}, so nothing renews it"
  else
    local recorded wanted
    recorded="$(acme_conf_value "$file" Le_Domain),$(acme_conf_value "$file" Le_Alt)"
    wanted=$(
      IFS=,
      echo "${order[*]}"
    )
    if [[ "$recorded" == "$wanted" ]]; then
      v_ok "acme.sh renews exactly these names"
    elif [[ "$(tr ',' '\n' <<<"$recorded" | sort | paste -sd,)" == "$(tr ',' '\n' <<<"$wanted" | sort | paste -sd,)" ]]; then
      v_note "acme.sh renews these names, listed in another order (${recorded}): the next change of the site's names orders one new certificate for the same names"
    else
      v_fault "acme.sh renews ${recorded}, not ${wanted}"
    fi
    if [[ "$(acme_conf_value "$file" Le_ReloadCmd)" == "${CERT_HOOK} ${SITE_CERT_NAME} ${SITE_ID}" ]]; then
      v_ok "after a renewal acme.sh hands the certificate to this site"
    else
      v_fault "acme.sh's command after a renewal is '$(acme_conf_value "$file" Le_ReloadCmd)', not '${CERT_HOOK} ${SITE_CERT_NAME} ${SITE_ID}'"
    fi
  fi
  for other in "$ACME_HOME"/*/*.conf; do
    [[ -f "$other" && "$other" != "$file" ]] || continue
    case "$(basename "$other")" in
    account.conf | ca.conf | *.csr.conf) continue ;;
    esac
    if [[ "$(acme_conf_value "$other" Le_ReloadCmd)" == "${CERT_HOOK} "*" ${SITE_ID}" ]]; then
      v_fault "a second certificate in acme.sh is handed to this site after its renewals: ${other}"
    fi
  done

  # How each name's certificate challenge is answered
  local word answered
  for name in "$DOMAIN" "${REDIRECT_DOMAINS[@]}"; do
    word=$(name_challenge "$name")
    if [[ "$word" == missing* ]]; then
      v_fault "the certificate cannot renew for ${name}: ${word#missing }"
    else
      v_ok "${name}: its certificate challenge is answered (${word})"
    fi
  done
  if [[ -n "$file" ]]; then
    answered=$(acme_conf_value "$file" Le_ChallengeAlias | tr ',' '\n' | grep -v -e '^no$' -e '^$' | sort -u | paste -sd' ' || true)
    if [[ -n "$answered" && "$answered" != "$(server_challenge_domain)" ]]; then
      v_fault "acme.sh answers this certificate's challenges at ${answered}, which is not this server's challenge domain ($(server_challenge_domain))"
    fi
  fi

  # The frontend's address of the Go server
  text=$(as_t8k cat "$SITE_DIR/src/my-tractstack/.env" 2>/dev/null | sed -n 's/^PUBLIC_GO_BACKEND=//p' | head -1)
  text="${text%\"}"
  text="${text#\"}"
  if [[ -n "$SITE_GO_PORT" && "$text" == "https://${DOMAIN}:${SITE_GO_PORT}" ]]; then
    v_ok "the frontend calls the Go server at ${text}"
  else
    v_fault "PUBLIC_GO_BACKEND in the frontend's .env is '${text}', not https://${DOMAIN}:${SITE_GO_PORT:-<the Go port>}"
  fi

  # Whether the site and its redirect domains answer
  if [[ "$STANDBY" == true ]]; then
    v_note "standby: the names point at another server, so where they point and whether they answer through them is not asked"
  fi
  if fault=$(site_answers_here); then
    v_ok "the site and its Go server answer on this machine"
  else
    while read -r text; do
      v_fault "$text"
    done <<<"$fault"
  fi
  if [[ "$STANDBY" != true && -n "$SITE_GO_PORT" ]]; then
    status=$(curl -s -o /dev/null -w '%{http_code}' --connect-timeout 5 --max-time 10 "https://${DOMAIN}:${SITE_GO_PORT}/health" || true)
    if [[ "$status" == "200" ]]; then
      v_ok "the domain reaches the Go server from outside this machine's own name table"
    elif [[ -z "$status" || "$status" == "000" ]]; then
      v_note "https://${DOMAIN}:${SITE_GO_PORT}/health could not be reached through the domain from this server (a server cannot always reach its own public address)"
    else
      v_fault "https://${DOMAIN}:${SITE_GO_PORT}/health, asked through the domain, answers HTTP ${status}"
    fi
  fi
  for name in "${REDIRECT_DOMAINS[@]}"; do
    status=0
    fault=$(redirect_answers "$name" "$DOMAIN" --resolve "${name}:443:127.0.0.1") || status=$?
    if [[ $status -eq 0 ]]; then
      v_ok "${name} redirects to the domain on this machine"
    else
      v_fault "on this machine: ${fault}"
    fi
    if [[ "$STANDBY" == true ]]; then
      continue
    fi
    # A redirect domain may be behind a proxy by now, so it is judged by whether it
    # answers, not by its addresses.
    status=0
    fault=$(redirect_answers "$name" "$DOMAIN") || status=$?
    if [[ $status -eq 0 ]]; then
      v_ok "${name} redirects to the domain when asked through its own name"
    elif [[ $status -eq 2 ]]; then
      v_note "${fault} (asked from this server through its own name)"
    else
      v_fault "$fault"
    fi
    if name_points_here "$name" "$DOMAIN" >/dev/null; then
      v_note "${name} points here"
    else
      v_note "${name} does not point here by its addresses: behind a proxy, or pointed elsewhere"
    fi
  done

  if [[ $VERIFY_FAULTS -eq 0 ]]; then
    say "${GREEN}✅ Site ${SITE_ID}: everything about its names is as it should be.${RESET}"
    return 0
  fi
  say "${RED}❌ Site ${SITE_ID}: ${VERIFY_FAULTS} fault(s).${RESET}"
  return 1
}

# ---------------------------------------------------------------------------------

# ---------------------------------------------------------------------------------
# Promote: a redirect domain becomes the site's domain
# ---------------------------------------------------------------------------------
#
# The old domain becomes a redirect domain, so every old link keeps working. It is three
# turns. This script prepares (the certificate, the frontend's address of the Go
# server); the concierge has the frontend built in the site's box; this script switches
# (the Go server's registered domains, site.env, nginx) and proves the site. A failure
# before the switch leaves the site exactly as it was; a failure in it puts back what was
# replaced. What the first turn did is remembered in PROMOTE_DIR, which only root can
# write, so a second call that nobody prepared does nothing.

# Moves a promote's own folder to where everything replaced is kept. It moves that one
# folder and nothing else: the path must be exactly the promote folder of a site with a
# real id, so that an empty or wrong value can never make this move anything wider.
promote_dir_aside() {
  if ! valid_site_id "$SITE_ID" || [[ -z "$PROMOTE_ROOT" || "$PROMOTE_DIR" != "${PROMOTE_ROOT}/${SITE_ID}" || -z "$KEEP_DIR" ]]; then
    say "${YELLOW}Not moving '${PROMOTE_DIR}': it is not the promote folder of site '${SITE_ID}'. It is left where it is.${RESET}"
    return 0
  fi
  if [[ -d "$PROMOTE_DIR" && ! -L "$PROMOTE_DIR" ]]; then
    mkdir -p "$KEEP_DIR"
    mv -- "$PROMOTE_DIR" "$KEEP_DIR/promote"
  fi
}

# One value of the promote's record.
promote_value() {
  sed -n "s/^$1=//p" "$PROMOTE_DIR/record" 2>/dev/null | head -1 || true
}

# The site's Go binary, run as t8k in the site's Go folder, as the server itself is run.
site_go() {
  (cd "$SITE_DIR/src/tractstack-go" && as_t8k env GO_BACKEND_PATH="$SITE_DIR/t8k-go-server/" "$SITE_DIR/bin/tractstack-go" "$@")
}

# Copies a file t8k owns into root's folder. t8k reads it, so root follows no link.
promote_keep() {
  local path="$1" name="$2"
  if as_t8k test -f "$path" && ! as_t8k test -L "$path"; then
    mkdir -p "$(dirname "$PROMOTE_DIR/files/$name")"
    as_t8k cat "$path" >"$PROMOTE_DIR/files/$name"
  fi
}

# Puts a kept file back where t8k owns it. t8k writes it.
promote_restore() {
  local path="$1" name="$2"
  if [[ -f "$PROMOTE_DIR/files/$name" ]]; then
    as_t8k tee "${path}.tmp.$$" <"$PROMOTE_DIR/files/$name" >/dev/null
    as_t8k mv -f "${path}.tmp.$$" "$path"
  fi
}

# The frontend's .env line that names the Go server, with or without quotes round its
# value. Prints the value.
frontend_go_backend() {
  local value
  value=$(as_t8k cat "$SITE_DIR/src/my-tractstack/.env" 2>/dev/null | sed -n 's/^PUBLIC_GO_BACKEND=//p' | head -1 || true)
  value="${value%\"}"
  value="${value#\"}"
  echo "$value"
}

# The names a certificate order asks for, sorted: two orders ask for the same
# certificate when these are the same, whatever their order.
order_set() {
  certificate_order "$@" | sort | paste -sd' '
}

# The site's redirect domains after a promote of $1: the old domain first, then the
# others, without the new one.
redirects_after_promote() {
  local new="$1" name
  echo "$DOMAIN"
  for name in "${REDIRECT_DOMAINS[@]}"; do
    if [[ "$name" != "$new" ]]; then
      echo "$name"
    fi
  done
}

# Undoes what promote_prepare did: the frontend's .env, and the certificate when a new
# one was ordered under another name. The site is then exactly as it was. What the
# promote kept goes where everything replaced is kept.
promote_undo_prepare() {
  local new_cert_name old_cert_name
  KEEP_DIR="${REMOVED_DIR}/domains-${SITE_ID}-${RUN_STAMP}"
  promote_restore "$SITE_DIR/src/my-tractstack/.env" frontend.env
  new_cert_name=$(promote_value new_cert_name)
  old_cert_name=$(promote_value old_cert_name)
  if [[ -n "$new_cert_name" && "$new_cert_name" != "$old_cert_name" && "$(promote_value ordered)" == "yes" ]]; then
    # Ordering handed the new certificate to the site. The one under the old name, which
    # is still in root's store and still renewed, is handed back before the new one ends.
    if [[ -f "${CERT_STORE}/${old_cert_name}/fullchain.pem" ]] && ! "$CERT_HOOK" "$old_cert_name" "$SITE_ID"; then
      say "${YELLOW}The certificate named ${old_cert_name} could not be handed back to the site: it keeps the one named ${new_cert_name}, which has the same names, until the next renewal.${RESET}"
    fi
    end_certificate "$new_cert_name"
  fi
  mkdir -p "$KEEP_DIR"
  promote_dir_aside
}

# Turn 1. Ends with status 10 when the frontend is to be built.
promote_prepare() {
  local new="$1" old="$DOMAIN" fault word name
  local old_redirects=("${REDIRECT_DOMAINS[@]}") new_redirects=()

  phase checking
  if ! valid_hostname "$new"; then
    die "'${new}' is not a hostname."
  fi
  if ! in_list "$new" "${REDIRECT_DOMAINS[@]}"; then
    die "${new} is not a redirect domain of this site. Add it as one first, see that it redirects, then promote it."
  fi
  if ! certificate_holds "$SITE_DIR/certs/fullchain.pem" "$new" "*.${new}"; then
    die "The site's certificate does not hold ${new} and its wildcard."
  fi
  if ! fault=$(name_points_here "$new" "$old"); then
    die "${fault} The site's own domain cannot be behind a proxy: turn the proxy off for ${new} (set it to DNS only), then promote it."
  fi
  if [[ "$INSTALL_TYPE" == "multi" ]] && ! name_extras "$new" "$old" | grep -qx "wildcard yes"; then
    die "Every tenant of this site will live at <tenant>.${new}, and no subdomain of ${new} points here yet. Create an address record for *.${new}, the same as for ${new}, then promote it."
  fi
  for name in "$old" "${REDIRECT_DOMAINS[@]}"; do
    word=$(name_challenge "$name")
    if [[ "$word" == missing* ]]; then
      die "The certificate could not be ordered again for ${name}: ${word#missing }"
    fi
  done
  if [[ -z "$SITE_GO_PORT" ]]; then
    die "The site's Go port could not be read from ${SITE_DIR}/src/tractstack-go/.env."
  fi
  if [[ "$(frontend_go_backend)" != "https://${old}:${SITE_GO_PORT}" ]]; then
    die "PUBLIC_GO_BACKEND in the frontend's .env is '$(frontend_go_backend)', not https://${old}:${SITE_GO_PORT}: this script does not know how to move it."
  fi
  if as_t8k test -L "$SITE_DIR/src/my-tractstack/.env"; then
    die "The frontend's .env is a link, not a file."
  fi
  if ! systemctl is-active --quiet "tractstack-go@${SITE_ID}" || ! systemctl is-active --quiet "tractstack-astro@${SITE_ID}"; then
    die "The site's servers are not both running; a promote starts from a site that works."
  fi
  if ! site_go --set-domain "${old}=${new}" --dry-run >/dev/null 2>&1; then
    die "The site's Go server is older than this script: it cannot move its own domains. Build the site first, then promote."
  fi
  if [[ -n "$JOB_ID" ]] && ! grep -qs -- 't8k-domains.sh .*--built' "$SUDOERS_FILE"; then
    die "The t8k user's sudo rights on this server are older than this script: the build concierge could not finish a promote. As root: ${SCRIPTS_DIR}/t8k-domains.sh server --sudo-rights"
  fi
  if [[ -e "$PROMOTE_DIR" ]]; then
    die "An earlier promote of this site stopped half-way (job $(promote_value job), from $(promote_value old) to $(promote_value new)). What it kept is in ${PROMOTE_DIR}. Look at the site before anything else is tried."
  fi

  mapfile -t new_redirects < <(redirects_after_promote "$new")
  local old_cert_name="$SITE_CERT_NAME" new_cert_name ordered=no
  new_cert_name=$(certificate_order "$new" "${new_redirects[@]}" | sed -n 1p)

  mkdir -p "$PROMOTE_DIR/files"
  chmod 700 "$PROMOTE_ROOT" "$PROMOTE_DIR"
  printf 'job=%s\nold=%s\nnew=%s\nold_cert_name=%s\nnew_cert_name=%s\nordered=no\n' \
    "$JOB_ID" "$old" "$new" "$old_cert_name" "$new_cert_name" >"$PROMOTE_DIR/record"
  promote_keep "$SITE_DIR/src/my-tractstack/.env" frontend.env

  # The certificate. Its names are the ones the site's certificate already has; what may
  # be new is its name, which is the first name asked for. When that and the names are
  # the same (the two names are parent and child of each other), nothing is ordered.
  phase ordering
  if [[ "$new_cert_name" != "$old_cert_name" || "$(order_set "$new" "${new_redirects[@]}")" != "$(order_set "$old" "${old_redirects[@]}")" ]]; then
    sed -i 's/^ordered=.*/ordered=yes/' "$PROMOTE_DIR/record"
    DOMAIN="$new"
    REDIRECT_DOMAINS=("${new_redirects[@]}")
    local status=0
    (order_certificate) || status=$?
    DOMAIN="$old"
    REDIRECT_DOMAINS=("${old_redirects[@]}")
    if [[ $status -ne 0 ]]; then
      promote_undo_prepare
      die "The certificate could not be ordered under its new name. The site is as it was."
    fi
    ordered=yes
  else
    say "The certificate already has these names under the name ${new_cert_name}: nothing is ordered."
  fi

  # The frontend takes the Go server's address when it is built.
  phase preparing
  if ! {
    as_t8k cat "$SITE_DIR/src/my-tractstack/.env" | sed "s|^PUBLIC_GO_BACKEND=.*|PUBLIC_GO_BACKEND=https://${new}:${SITE_GO_PORT}|" |
      as_t8k tee "$SITE_DIR/src/my-tractstack/.env.tmp.$$" >/dev/null &&
      as_t8k mv -f "$SITE_DIR/src/my-tractstack/.env.tmp.$$" "$SITE_DIR/src/my-tractstack/.env"
  }; then
    promote_undo_prepare
    die "The frontend's .env could not be written. The site is as it was."
  fi

  say "Prepared: the certificate${ordered:+ (ordered: ${ordered})} and the frontend's address of the Go server. The frontend is built next."
  job_state started building ""
  exit 10
}

# The concierge could not build the frontend. Nothing of the site has changed but what
# turn 1 prepared, which is undone.
promote_not_built() {
  if [[ "$(promote_value job)" != "$JOB_ID" ]]; then
    die "No promote of this site was prepared by job ${JOB_ID}: nothing is done."
  fi
  local new
  new=$(promote_value new)
  promote_undo_prepare
  die "The site's frontend could not be built for ${new}. The site is as it was."
}

# Asks this machine itself, several times, until the answer is the one wanted.
# Usage: wait_local <name> <port> <path> <regex the status must match>
wait_local() {
  local name="$1" port="$2" path="$3" want="$4" try status=""
  for ((try = 1; try <= 12; try++)); do
    status=$(local_status "$name" "$port" "$path")
    if [[ "$status" =~ $want ]]; then
      return 0
    fi
    sleep "$((RETRY_SLEEP * 5 / 2))"
  done
  echo "https://${name}:${port}${path} answers HTTP ${status:-none} on this machine"
  return 1
}

# The site's first page under a name, asked on this machine until it answers as the
# installer requires of a site (check_site_answers): a status under 500, and no redirect
# to the maintenance page, which is the frontend failing to reach the Go server.
wait_site_local() {
  local name="$1" try answer="" status="" to=""
  for ((try = 1; try <= 12; try++)); do
    answer=$(curl -s -o /dev/null -w '%{http_code} %{redirect_url}' --connect-timeout 3 --max-time 8 \
      --resolve "${name}:443:127.0.0.1" "https://${name}/" || true)
    status="${answer%% *}"
    to="${answer#* }"
    if [[ "$status" =~ ^[1-4][0-9][0-9]$ ]] && [[ ! "$to" =~ /maint([?#]|$) ]]; then
      return 0
    fi
    sleep "$((RETRY_SLEEP * 5 / 2))"
  done
  if [[ "$to" =~ /maint([?#]|$) ]]; then
    echo "https://${name}/ sends the visitor to its maintenance page: the frontend cannot reach the Go server"
  else
    echo "https://${name}/ answers HTTP ${status:-none} on this machine"
  fi
  return 1
}

# Puts one nginx file back as a promote found it: the copy it kept, or, when there was
# no such file before, the new one moved out of nginx's folders into the promote's own.
nginx_file_back() {
  local name="$1" path
  if [[ -f "$PROMOTE_DIR/files/${name}.conf" ]]; then
    cp -a -- "$PROMOTE_DIR/files/${name}.conf" "$NGINX_DIR/sites-available/${name}.conf"
    ln -sf "$NGINX_DIR/sites-available/${name}.conf" "$NGINX_DIR/sites-enabled/${name}.conf"
    return 0
  fi
  mkdir -p "$PROMOTE_DIR/not-kept/sites-enabled" "$PROMOTE_DIR/not-kept/sites-available"
  for path in sites-enabled sites-available; do
    if [[ -e "$NGINX_DIR/${path}/${name}.conf" || -L "$NGINX_DIR/${path}/${name}.conf" ]]; then
      mv -f -- "$NGINX_DIR/${path}/${name}.conf" "$PROMOTE_DIR/not-kept/${path}/"
    fi
  done
}

# Puts back everything turn 3 replaced, in reverse, and ends with status 11: the
# concierge then puts the previous frontend back.
promote_put_back() {
  local why="$1" old new name
  trap - EXIT
  set +e
  old=$(promote_value old)
  new=$(promote_value new)
  say "${why} Putting back what was replaced..."
  systemctl stop "tractstack-go@${SITE_ID}" || true
  for name in "$(site_nginx_name)" "$(redirects_nginx_name)"; do
    nginx_file_back "$name"
  done
  if "$NGINX_BINARY" -t >/dev/null 2>&1; then
    systemctl reload nginx
  fi
  promote_restore "$SITE_DIR/site.env" site.env
  local kept rel
  # The tenants' records and nginx files that followed the site's domain.
  while IFS= read -r kept; do
    promote_restore "$SITE_DIR/tenant-domains/$(basename "$kept")" "tenants/$(basename "$kept")"
  done < <(find "$PROMOTE_DIR/files/tenants" -type f -name '*.env' 2>/dev/null)
  while IFS= read -r kept; do
    nginx_file_back "$(basename "$kept" .conf)"
  done < <(find "$PROMOTE_DIR/files" -maxdepth 1 -type f -name "t8k-${SITE_ID}-tenant-*.conf" 2>/dev/null)
  if "$NGINX_BINARY" -t >/dev/null 2>&1; then
    systemctl reload nginx
  fi
  while IFS= read -r kept; do
    rel="${kept#"$PROMOTE_DIR/files/go/"}"
    promote_restore "$SITE_DIR/t8k-go-server/config/$rel" "go/$rel"
  done < <(find "$PROMOTE_DIR/files/go" -type f 2>/dev/null)
  systemctl start "tractstack-go@${SITE_ID}" || true
  DOMAIN="$old"
  promote_undo_prepare
  job_state failed "" "${why} Everything was put back: the site is under ${old} again." || true
  exit 11
}

# On a multi-tenant site whose domain moves, each tenant that has a record moves with
# it where the record names the tenant's first address, <tenant>.<old>: as the tenant's
# domain (it has redirect domains only) or as a redirect domain (it has a domain of its
# own, which it keeps). The tenant's nginx file is written again for the new domain.
# Every file is kept first. DOMAIN is the new domain when this runs.
promote_move_tenants() {
  local old="$1" new="$2" record conf
  if [[ "$INSTALL_TYPE" != "multi" ]]; then
    return 0
  fi
  for record in "$SITE_DIR"/tenant-domains/*.env; do
    as_t8k test -f "$record" || continue
    TENANT_ID=$(basename "$record" .env)
    valid_site_id "$TENANT_ID" || continue
    promote_keep "$record" "tenants/${TENANT_ID}.env"
    conf="$NGINX_DIR/sites-available/$(tenant_nginx_name).conf"
    if [[ -f "$conf" ]]; then
      cp -a -- "$conf" "$PROMOTE_DIR/files/"
    fi
    as_t8k cat "$record" |
      sed -E "s/(^T8K_DOMAIN=|^T8K_REDIRECT_DOMAINS=|,)${TENANT_ID}\\.${old//./\\.}(,|\$)/\\1${TENANT_ID}.${new}\\2/" |
      as_t8k tee "${record}.tmp.$$" >/dev/null
    as_t8k mv -f "${record}.tmp.$$" "$record"
    TENANT_RECORD="$record"
    load_tenant_record
    put_nginx_file "$(tenant_nginx_name)" "$(tenant_file_text "$TENANT_DOMAIN" "${TENANT_REDIRECT_DOMAINS[@]}")"
  done
  TENANT_ID=""
}

# Turn 3: the switch, and the proof.
promote_finish() {
  if [[ "$(promote_value job)" != "$JOB_ID" ]]; then
    die "No promote of this site was prepared by job ${JOB_ID}: nothing is done."
  fi
  local old new name new_redirects=() old_cert_name new_cert_name fault
  old=$(promote_value old)
  new=$(promote_value new)
  old_cert_name=$(promote_value old_cert_name)
  new_cert_name=$(promote_value new_cert_name)
  if [[ "$old" != "$DOMAIN" ]] || ! in_list "$new" "${REDIRECT_DOMAINS[@]}"; then
    die "The site's names are not what job ${JOB_ID} prepared for (${old} to ${new}): nothing is done. What it kept is in ${PROMOTE_DIR}."
  fi
  mapfile -t new_redirects < <(redirects_after_promote "$new")

  phase switching
  # From here on, whatever stops this turn before its end, also what nobody foresaw, puts
  # back what was replaced.
  trap 'promote_put_back "The switch stopped before its end."' EXIT
  # Everything that is about to be replaced is kept first.
  promote_keep "$SITE_DIR/site.env" site.env
  for name in "$(site_nginx_name)" "$(redirects_nginx_name)"; do
    if [[ -f "$NGINX_DIR/sites-available/${name}.conf" ]]; then
      cp -a -- "$NGINX_DIR/sites-available/${name}.conf" "$PROMOTE_DIR/files/${name}.conf"
    fi
  done
  local path
  while IFS= read -r path; do
    promote_keep "$path" "go/${path#"$SITE_DIR/t8k-go-server/config/"}"
  done < <(as_t8k find "$SITE_DIR/t8k-go-server/config" -maxdepth 2 \( -name tenants.json -o -name brand.json \) -type f 2>/dev/null)

  # The Go server holds its registered domains in memory and writes them from there: they
  # are moved while it is stopped.
  if ! systemctl stop "tractstack-go@${SITE_ID}"; then
    promote_put_back "The site's Go server could not be stopped."
  fi
  if ! site_go --set-domain "${old}=${new}"; then
    promote_put_back "The Go server's registered domains could not be moved."
  fi

  DOMAIN="$new"
  REDIRECT_DOMAINS=("${new_redirects[@]}")
  if ! {
    as_t8k cat "$SITE_DIR/site.env" | sed "s|^T8K_DOMAIN=.*|T8K_DOMAIN=${new}|" | as_t8k tee "$SITE_DIR/site.env.tmp.$$" >/dev/null &&
      as_t8k mv -f "$SITE_DIR/site.env.tmp.$$" "$SITE_DIR/site.env"
  }; then
    promote_put_back "site.env could not be written."
  fi
  KEEP_DIR="$PROMOTE_DIR/replaced"
  write_site_env_names "$new_cert_name"

  put_nginx_file "$(site_nginx_name)" "$(nginx_site_file)"
  put_nginx_file "$(redirects_nginx_name)" "$(nginx_redirects_file)"
  promote_move_tenants "$old" "$new"
  if ! fault=$("$NGINX_BINARY" -t 2>&1); then
    promote_put_back "nginx refused the new configuration ($(head -2 <<<"$fault" | paste -sd' '))."
  fi
  systemctl reload nginx
  if ! systemctl start "tractstack-go@${SITE_ID}" || ! systemctl restart "tractstack-astro@${SITE_ID}"; then
    promote_put_back "The site's servers could not be started."
  fi

  phase proving
  if ! fault=$(wait_local "$new" "$SITE_GO_PORT" /health '^200$'); then
    promote_put_back "The Go server does not answer under the new domain (${fault})."
  fi
  if ! fault=$(wait_site_local "$new"); then
    promote_put_back "The site does not answer under the new domain (${fault})."
  fi
  if ! fault=$(redirect_answers "$old" "$new" --resolve "${old}:443:127.0.0.1"); then
    promote_put_back "The old domain does not redirect to the new one (${fault})"
  fi
  if [[ "$INSTALL_TYPE" == "multi" ]] &&
    ! fault=$(redirect_answers "t8k-probe.${old}" "t8k-probe.${new}" --resolve "t8k-probe.${old}:443:127.0.0.1"); then
    promote_put_back "A tenant's old address does not redirect to its new one (${fault})"
  fi

  # The site is proved under its new domain. The certificate under its old name, when it
  # has a new one, is ended, and what was kept goes where everything replaced is kept.
  trap - EXIT
  KEEP_DIR="${REMOVED_DIR}/domains-${SITE_ID}-${RUN_STAMP}"
  if [[ "$new_cert_name" != "$old_cert_name" ]]; then
    end_certificate "$old_cert_name" || say "${YELLOW}The certificate named ${old_cert_name} could not be ended; --verify names what is left.${RESET}"
  fi
  mkdir -p "$KEEP_DIR"
  promote_dir_aside
  say "Site ${SITE_ID} is now at ${new}. ${old} redirects to it. Everyone signs in again under the new domain."
  job_state succeeded "" "" "$(json_object domain "$new" redirectDomains "$(
    IFS=,
    echo "${new_redirects[*]}"
  )" oldDomain "$old")"
}

# What a promote changes that this server cannot change, for the person to see before
# they say yes.
promote_notice() {
  local new="$1"
  say "${WHITE}Promote ${new} to be the domain of site ${SITE_ID}${RESET}"
  say "  - The site's domain becomes ${new}. ${DOMAIN} becomes a redirect domain: every old link keeps working."
  say "  - The site's frontend is built again, which takes some minutes. The site is away for some seconds at the end."
  say "  - Everyone signed in is signed out: a sign-in belongs to the address it was made under."
  say "  - What lives outside this server and still names ${DOMAIN} is yours to change: sign-in callbacks at Google,"
  say "    webhooks at Stripe or Shopify, the sending domain for email."
  if [[ "$INSTALL_TYPE" == "multi" ]]; then
    say "  - Every tenant's address changes from <tenant>.${DOMAIN} to <tenant>.${new}, each old address redirects to its"
    say "    new one, and each tenant has outside settings of its own of the same kinds."
  fi
  if grep -qs '^PROVISIONING_SECRET=' <(as_t8k cat "$SITE_DIR/src/tractstack-go/.env" 2>/dev/null); then
    say "  - This is a SaaS node: the hub names it by its domain (INFRA_MAP). Change that entry before the next order."
  fi
}

# --promote from the terminal. There is one path for a promote, the job: this queues it
# exactly as the site's Go server would, and follows it to its end.
promote_from_terminal() {
  local new="$PROMOTE_NAME" dir="$SITE_DIR/domain-jobs" job other state shown=0 lines status="" waited=0
  if ! in_list "$new" "${REDIRECT_DOMAINS[@]}"; then
    die "${new} is not a redirect domain of this site. Add it as one first, see that it redirects, then promote it."
  fi
  if ! as_t8k test -d "$dir"; then
    as_t8k mkdir -p "$dir"
  fi
  for other in "$dir"/*.json; do
    [[ -f "$other" && "$other" != *.state.json ]] || continue
    state="${other%.json}.state.json"
    if ! grep -qs '"status": *"\(succeeded\|failed\)"' "$state"; then
      die "A domains job of this site has not ended ($(basename "$other" .json)). Wait for it, or look at ${dir}."
    fi
  done
  promote_notice "$new"
  if ! ask_yes "Promote ${new}?"; then
    die "Nothing was changed."
  fi

  local letters="abcdefghijklmnopqrstuvwxyz" tail="" i
  for ((i = 0; i < 6; i++)); do
    tail+="${letters:RANDOM%26:1}"
  done
  job="cli-$(date -u +%Y%m%d%H%M%S)-${tail}"
  json_object action promote | python3 -c '
import json, sys
request = json.load(sys.stdin)
request["names"] = [sys.argv[1]]
request["queuedAt"] = sys.argv[2]
print(json.dumps(request))
' "$new" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" | as_t8k tee "$dir/${job}.json" >/dev/null
  echo "site=${SITE_ID},command=domains,job=${job}" | as_t8k tee "$T8K_HOME/state/build-${job}.csv" >/dev/null
  say "Queued as job ${job}. Following it (the build concierge runs it):"

  while true; do
    if as_t8k test -f "$dir/${job}.log"; then
      lines=$(as_t8k cat "$dir/${job}.log" | wc -l)
      if ((lines > shown)); then
        as_t8k cat "$dir/${job}.log" | sed -n "$((shown + 1)),${lines}p"
        shown=$lines
      fi
    fi
    status=$(as_t8k cat "$dir/${job}.state.json" 2>/dev/null | sed -n 's/.*"status": *"\([a-z]*\)".*/\1/p' | head -1 || true)
    if [[ "$status" == "succeeded" ]]; then
      say "${GREEN}✅ Promoted.${RESET}"
      return 0
    fi
    if [[ "$status" == "failed" ]]; then
      die "The promote failed: $(as_t8k cat "$dir/${job}.state.json" | sed -n 's/.*"message": *"\([^"]*\)".*/\1/p')"
    fi
    waited=$((waited + 1))
    if [[ -z "$status" && $waited -eq 30 ]]; then
      say "${YELLOW}The build concierge has not started the job yet (systemctl status t8k-build-watcher.path). This command keeps waiting, and may be stopped: the job stays queued.${RESET}"
    fi
    sleep "$RETRY_SLEEP"
  done
}

# ---------------------------------------------------------------------------------
# One tenant of a multi-tenant site
# ---------------------------------------------------------------------------------
#
# A tenant begins at <tenant>.<the site's domain>, which the site's own nginx file and
# certificate answer. It can have redirect domains of its own, and one of them can
# become its domain. Its names are recorded in sites/<site>/tenant-domains/<tenant>.env;
# no record means it is where it began. For its own names it has an nginx file of its
# own (the installer's nginx_tenant_file) and a certificate of its own, which the hook
# hands to sites/<site>/certs/tenants/<tenant>/. Nothing here touches the site's own
# nginx files, certificate or site.env.

tenant_nginx_name() { echo "t8k-${SITE_ID}-tenant-${TENANT_ID}"; }
tenant_certs_dir() { echo "$SITE_DIR/certs/tenants/${TENANT_ID}"; }

# Reads one tenant: that the site has it and it is active, and what its record says.
read_tenant() {
  TENANT_ID="$1"
  if [[ "$INSTALL_TYPE" != "multi" ]]; then
    die "Site '${SITE_ID}' is not multi-tenant: it has no tenants. Leave out 'tenant'."
  fi
  if [[ "$TENANT_ID" == "default" ]]; then
    die "The default tenant is the site itself: leave out 'tenant default'."
  fi
  local status
  status=$(as_t8k cat "$SITE_DIR/t8k-go-server/config/t8k/tenants.json" 2>/dev/null | python3 -c '
import json, sys
try:
    print(json.load(sys.stdin)["tenants"][sys.argv[1]]["status"])
except Exception:
    print("")
' "$TENANT_ID" || true)
  if [[ "$status" != "active" ]]; then
    die "Site '${SITE_ID}' has no active tenant '${TENANT_ID}'."
  fi
  load_tenant_record
}

# What the record of tenant TENANT_ID says, or where a tenant with no record is.
load_tenant_record() {
  local text redirects name
  TENANT_FIRST="${TENANT_ID}.${DOMAIN}"
  TENANT_RECORD="$SITE_DIR/tenant-domains/${TENANT_ID}.env"
  TENANT_DOMAIN="$TENANT_FIRST"
  TENANT_REDIRECT_DOMAINS=()
  TENANT_CERT_NAME=""
  if ! text=$(as_t8k cat "$TENANT_RECORD" 2>/dev/null); then
    return 0
  fi
  TENANT_DOMAIN=$(sed -n 's/^T8K_DOMAIN=//p' <<<"$text" | head -1)
  if ! valid_hostname "$TENANT_DOMAIN"; then
    die "T8K_DOMAIN in ${TENANT_RECORD} is not a hostname: '${TENANT_DOMAIN}'."
  fi
  redirects=$(sed -n 's/^T8K_REDIRECT_DOMAINS=//p' <<<"$text" | head -1)
  if [[ -n "$redirects" ]]; then
    IFS=, read -ra TENANT_REDIRECT_DOMAINS <<<"$redirects"
  fi
  for name in "${TENANT_REDIRECT_DOMAINS[@]}"; do
    if ! valid_hostname "$name"; then
      die "T8K_REDIRECT_DOMAINS in ${TENANT_RECORD} holds '${name}', which is not a hostname."
    fi
  done
  TENANT_CERT_NAME=$(sed -n 's/^T8K_CERT_NAME=//p' <<<"$text" | head -1)
  if [[ -n "$TENANT_CERT_NAME" ]] && ! valid_hostname "$TENANT_CERT_NAME"; then
    die "T8K_CERT_NAME in ${TENANT_RECORD} is not a hostname: '${TENANT_CERT_NAME}'."
  fi
}

# Of the names given, the tenant's own: every one but its first address, which needs
# no certificate of the tenant's because the site's wildcard covers it.
tenant_own_names() {
  local name
  for name in "$@"; do
    if [[ "$name" != "$TENANT_FIRST" ]]; then
      echo "$name"
    fi
  done
}

# Writes the tenant's record, as the t8k user, from a domain, a certificate name and a
# list of redirect domains. A tenant at its first address with no redirect domains has
# no record: the one it had is moved to where everything replaced is kept.
write_tenant_record() {
  local domain="$1" cert_name="$2" list
  shift 2
  list=$(
    IFS=,
    echo "$*"
  )
  keep "$TENANT_RECORD"
  if [[ "$domain" == "$TENANT_FIRST" && $# -eq 0 ]]; then
    if as_t8k test -f "$TENANT_RECORD"; then
      mv -f -- "$TENANT_RECORD" "$KEEP_DIR/$(basename "$TENANT_RECORD").ended"
    fi
  else
    as_t8k mkdir -p "$(dirname "$TENANT_RECORD")"
    printf '# Written by TractStack (t8k-domains.sh).\nT8K_DOMAIN=%s\nT8K_REDIRECT_DOMAINS=%s\nT8K_CERT_NAME=%s\n' \
      "$domain" "$list" "$cert_name" | as_t8k tee "${TENANT_RECORD}.tmp.$$" >/dev/null
    as_t8k mv -f "${TENANT_RECORD}.tmp.$$" "$TENANT_RECORD"
  fi
  TENANT_DOMAIN="$domain"
  TENANT_REDIRECT_DOMAINS=("$@")
  TENANT_CERT_NAME="$cert_name"
}

# The tenant's nginx file for a domain and a list of redirect domains.
tenant_file_text() {
  local TENANT_DOMAIN="$1"
  shift
  local TENANT_REDIRECT_DOMAINS=("$@")
  nginx_tenant_file
}

# The certificate hook of a server installed before tenants had certificates takes no
# tenant. It is the installer's file, which every install writes again whole: so is it
# written here, by the installer's own function.
ensure_tenant_hook() {
  if grep -qs 'tenant=' "$CERT_HOOK"; then
    return 0
  fi
  say "${BLUE}Writing the certificate hook again (${CERT_HOOK}): the one in place takes no tenant.${RESET}"
  write_cert_hook
}

# Orders the tenant's certificate for the names given, the first of which leads, and has
# it handed to the tenant's folder. Sets ORDERED_CERT_NAME.
tenant_order_certificate() {
  local saved_domain="$DOMAIN" saved_redirects=("${REDIRECT_DOMAINS[@]}")
  ensure_tenant_hook
  DOMAIN="$1"
  shift
  REDIRECT_DOMAINS=("$@")
  order_certificate
  ORDERED_CERT_NAME=$(certificate_name)
  DOMAIN="$saved_domain"
  REDIRECT_DOMAINS=("${saved_redirects[@]}")
}

# A tenant with no names of its own has no certificate of its own: the folder the hook
# filled is moved to where everything replaced is kept.
tenant_certs_aside() {
  # One tenant's folder, of a site and a tenant with real ids: an empty id would name
  # the folder of every tenant's certificates.
  if ! valid_site_id "$SITE_ID" || ! valid_site_id "$TENANT_ID" || [[ -z "$SITE_DIR" ]]; then
    say "${YELLOW}Not moving a certificate folder: '${SITE_ID}' / '${TENANT_ID}' is not a site and a tenant.${RESET}"
    return 0
  fi
  if ! as_t8k test -d "$(tenant_certs_dir)" || as_t8k test -L "$(tenant_certs_dir)"; then
    return 0
  fi
  if [[ -z "$KEEP_DIR" ]]; then
    KEEP_DIR="${REMOVED_DIR}/domains-${SITE_ID}-${RUN_STAMP}"
  fi
  mkdir -p "$KEEP_DIR"
  mv -f -- "$(tenant_certs_dir)" "$KEEP_DIR/tenant-certs-${TENANT_ID}"
}

show_tenant() {
  local name fault expiry cert_file
  cert_file="$(tenant_certs_dir)/fullchain.pem"
  say "${WHITE}Tenant ${TENANT_ID}${RESET} of site ${SITE_ID}"
  say "  Domain: ${WHITE}${TENANT_DOMAIN}${RESET}"
  if [[ "$TENANT_DOMAIN" == "$TENANT_FIRST" ]]; then
    say "    its first address, under the site's own domain and certificate"
  else
    say "    $(challenge_line "$TENANT_DOMAIN")"
  fi
  if [[ ${#TENANT_REDIRECT_DOMAINS[@]} -eq 0 ]]; then
    say "  Redirect domains: none"
  else
    say "  Redirect domains:"
    for name in "${TENANT_REDIRECT_DOMAINS[@]}"; do
      say "    ${WHITE}${name}${RESET}"
      if [[ "$name" == "$TENANT_FIRST" ]]; then
        say "      its first address"
      elif fault=$(name_points_here "$name" "$DOMAIN"); then
        say "      points here"
      else
        say "      does not point here by its addresses (behind a proxy, or pointed elsewhere)"
      fi
      if fault=$(redirect_answers "$name" "$TENANT_DOMAIN"); then
        say "      answers: redirects to https://${TENANT_DOMAIN}"
      else
        say "      ${YELLOW}${fault}${RESET}"
      fi
      if [[ "$name" != "$TENANT_FIRST" ]]; then
        say "      $(challenge_line "$name")"
      fi
    done
  fi
  if as_t8k test -f "$cert_file"; then
    say "  Certificate (named ${TENANT_CERT_NAME:-unknown}): $(certificate_sans "$cert_file" | paste -sd' ')"
    expiry=$(as_t8k cat "$cert_file" | openssl x509 -noout -enddate 2>/dev/null | sed 's/^notAfter=//')
    say "    last day: ${expiry:-unknown}"
  else
    say "  Certificate: none of its own (the site's covers ${TENANT_FIRST})"
  fi
}

# A change of the tenant's redirect domains to NEW_REDIRECTS: plan 01's change, with the
# tenant's record, certificate and nginx file in place of the site's. The tenant's first
# address is not the person's to add or take away: it redirects for as long as the
# tenant's domain is another.
tenant_change() {
  local old=("${TENANT_REDIRECT_DOMAINS[@]}") asked=() new=() added=() removed=() name fault
  for name in "${NEW_REDIRECTS[@]}"; do
    if [[ "$name" == "$TENANT_FIRST" && "$TENANT_DOMAIN" != "$TENANT_FIRST" ]]; then
      continue
    fi
    asked+=("$name")
  done
  if [[ "$TENANT_DOMAIN" != "$TENANT_FIRST" ]]; then
    new=("$TENANT_FIRST")
  fi
  new+=("${asked[@]}")
  for name in "${new[@]}"; do
    in_list "$name" "${old[@]}" || added+=("$name")
  done
  for name in "${old[@]}"; do
    in_list "$name" "${new[@]}" || removed+=("$name")
  done

  # 1. Checks. Nothing is changed before every one has passed.
  phase checking
  fault=$(redirect_names_fault "${SITE_ID}/${TENANT_ID}" "$TENANT_DOMAIN" single "${asked[@]}")
  if [[ -n "$fault" ]]; then
    die "$fault"
  fi
  if [[ ${#added[@]} -gt 0 ]]; then
    if ! cloudflare_secrets_usable; then
      die "${CLOUDFLARE_SECRETS_FILE} holds no Cloudflare API token, so no certificate can be issued for the new names."
    fi
    for name in "${added[@]}"; do
      fault=$(name_challenge "$name")
      if [[ "$fault" == missing* ]]; then
        die "No certificate can be issued for ${name}: ${fault#missing }"
      fi
      if ! fault=$(name_points_here "$name" "$DOMAIN"); then
        die "$fault"
      fi
    done
  fi
  if [[ ${#added[@]} -eq 0 && ${#removed[@]} -eq 0 && "${old[*]}" == "${new[*]}" ]]; then
    say "${GREEN}✅ Nothing to change.${RESET}"
    return 0
  fi

  local first_cert_name="$TENANT_CERT_NAME" cert_name="$TENANT_CERT_NAME" own=()

  # 2. The certificate, when a name is added: for the tenant's own names of now and the
  # new ones. A name that is going is still in it.
  if [[ ${#added[@]} -gt 0 ]]; then
    mapfile -t own < <(tenant_own_names "$TENANT_DOMAIN" "${old[@]}" "${added[@]}")
    phase ordering
    tenant_order_certificate "${own[@]}"
    cert_name="$ORDERED_CERT_NAME"
  fi

  # 3. The tenant's nginx file.
  phase writing
  put_nginx_file "$(tenant_nginx_name)" "$(tenant_file_text "$TENANT_DOMAIN" "${new[@]}")"
  phase reloading
  test_and_reload_nginx "$(tenant_nginx_name)"

  # 4. The record.
  write_tenant_record "$TENANT_DOMAIN" "$cert_name" "${new[@]}"

  # 5. The certificate, when a name is removed: now for the new list alone.
  mapfile -t own < <(tenant_own_names "$TENANT_DOMAIN" "${new[@]}")
  if [[ ${#removed[@]} -gt 0 && ${#own[@]} -gt 0 ]]; then
    phase ordering
    tenant_order_certificate "${own[@]}"
    if [[ "$ORDERED_CERT_NAME" != "$cert_name" ]]; then
      cert_name="$ORDERED_CERT_NAME"
      write_tenant_record "$TENANT_DOMAIN" "$cert_name" "${new[@]}"
    fi
  fi

  # 6. Proof.
  phase proving
  local failed=false
  for name in "${new[@]}"; do
    if fault=$(redirect_answers "$name" "$TENANT_DOMAIN" --resolve "${name}:443:127.0.0.1"); then
      say "${GREEN}✅ ${name} redirects to https://${TENANT_DOMAIN}.${RESET}"
    else
      echo -e "${RED}❌ On this machine: ${fault}${RESET}"
      failed=true
    fi
  done
  if [[ "$failed" == true ]]; then
    die "The change is written, but a name does not answer as it should. What was replaced is in ${KEEP_DIR:-(nothing was replaced)}."
  fi

  # A certificate that no name is left for, or that has another name now, is ended.
  if [[ ${#own[@]} -eq 0 ]]; then
    if [[ -n "$first_cert_name" ]]; then
      end_certificate "$first_cert_name"
    fi
    tenant_certs_aside
  elif [[ -n "$first_cert_name" && "$cert_name" != "$first_cert_name" ]]; then
    end_certificate "$first_cert_name"
  fi

  say "${GREEN}✅ Tenant ${TENANT_ID}: domain ${TENANT_DOMAIN}; redirect domains: ${new[*]:-none}.${RESET}"
  if [[ -n "$KEEP_DIR" ]]; then
    say "What was replaced is kept in ${KEEP_DIR}."
  fi
}

# What a tenant's promote changes, for the person to see before they say yes.
tenant_promote_notice() {
  local new="$1"
  say "${WHITE}Promote ${new} to be the domain of tenant ${TENANT_ID}${RESET}"
  say "  - The tenant's domain becomes ${new}. ${TENANT_DOMAIN} becomes a redirect domain: every old link keeps working."
  say "  - Nothing is built. The site's Go server restarts once, so every tenant of site ${SITE_ID} is away for some seconds."
  say "  - Everyone signed in to this tenant is signed out: a sign-in belongs to the address it was made under."
  say "  - What lives outside this server and still names ${TENANT_DOMAIN} is the tenant's to change: sign-in callbacks at"
  say "    Google, webhooks at Stripe or Shopify, the sending domain for email."
}

# Puts back everything a tenant's promote replaced, in reverse, and ends the run.
tenant_put_back() {
  local why="$1" old new_cert_name old_cert_name rel kept
  trap - EXIT
  set +e
  old=$(promote_value old)
  old_cert_name=$(promote_value old_cert_name)
  new_cert_name=$(promote_value new_cert_name)
  say "${why} Putting back what was replaced..."
  systemctl stop "tractstack-go@${SITE_ID}" || true
  nginx_file_back "$(tenant_nginx_name)"
  if "$NGINX_BINARY" -t >/dev/null 2>&1; then
    systemctl reload nginx
  fi
  if [[ -f "$PROMOTE_DIR/files/tenant-record.env" ]]; then
    promote_restore "$TENANT_RECORD" tenant-record.env
  elif as_t8k test -f "$TENANT_RECORD"; then
    mkdir -p "$PROMOTE_DIR/not-kept"
    mv -f -- "$TENANT_RECORD" "$PROMOTE_DIR/not-kept/"
  fi
  while IFS= read -r kept; do
    rel="${kept#"$PROMOTE_DIR/files/go/"}"
    promote_restore "$SITE_DIR/t8k-go-server/config/$rel" "go/$rel"
  done < <(find "$PROMOTE_DIR/files/go" -type f 2>/dev/null)
  systemctl start "tractstack-go@${SITE_ID}" || true

  KEEP_DIR="${REMOVED_DIR}/domains-${SITE_ID}-${RUN_STAMP}"
  if [[ -n "$new_cert_name" && "$new_cert_name" != "$old_cert_name" && "$(promote_value ordered)" == "yes" ]]; then
    # Ordering handed the new certificate to the tenant's folder: the one it had goes
    # back there before the new one is ended.
    if [[ -n "$old_cert_name" && -f "${CERT_STORE}/${old_cert_name}/fullchain.pem" ]]; then
      "$CERT_HOOK" "$old_cert_name" "$SITE_ID" "$TENANT_ID" ||
        say "${YELLOW}The certificate named ${old_cert_name} could not be handed back to the tenant.${RESET}"
    fi
    end_certificate "$new_cert_name"
  fi
  mkdir -p "$KEEP_DIR"
  promote_dir_aside
  job_state_if_job failed "${why} Everything was put back: tenant ${TENANT_ID} is under ${old} again."
  exit 1
}

# Writes a job's end when this run is a job, and nothing at a terminal.
job_state_if_job() {
  if [[ -n "$JOB_STATE_FILE" ]]; then
    job_state "$1" "" "$2" "${3:-}" || true
  fi
}

# Promote: one of the tenant's redirect domains becomes its domain, and the old domain
# becomes a redirect domain. No build: the frontend is one for every tenant and takes
# the Go server's address from the host a page is served under. One run: the checks,
# the certificate, then the switch (the Go server stopped for it) and the proof. A
# failure before the switch leaves everything as it was; a failure in it puts back what
# was replaced.
tenant_promote() {
  local new="$1" old="$TENANT_DOMAIN" name fault word
  local new_redirects=() old_own=() new_own=()
  PROMOTE_DIR="${PROMOTE_ROOT}/${SITE_ID}"

  phase checking
  if ! valid_hostname "$new"; then
    die "'${new}' is not a hostname."
  fi
  if ! in_list "$new" "${TENANT_REDIRECT_DOMAINS[@]}"; then
    die "${new} is not a redirect domain of tenant ${TENANT_ID}. Add it as one first, see that it redirects, then promote it."
  fi
  if [[ "$new" != "$TENANT_FIRST" ]]; then
    if ! certificate_holds "$(tenant_certs_dir)/fullchain.pem" "$new" "*.${new}"; then
      die "The tenant's certificate does not hold ${new} and its wildcard."
    fi
    if ! fault=$(name_points_here "$new" "$DOMAIN"); then
      die "${fault} A tenant's own domain cannot be behind a proxy: turn the proxy off for ${new} (set it to DNS only), then promote it."
    fi
  fi
  mapfile -t old_own < <(tenant_own_names "$old" "${TENANT_REDIRECT_DOMAINS[@]}")
  for name in "${old_own[@]}"; do
    word=$(name_challenge "$name")
    if [[ "$word" == missing* ]]; then
      die "The certificate could not be ordered again for ${name}: ${word#missing }"
    fi
  done
  if [[ -z "$SITE_GO_PORT" ]]; then
    die "The site's Go port could not be read from ${SITE_DIR}/src/tractstack-go/.env."
  fi
  if ! systemctl is-active --quiet "tractstack-go@${SITE_ID}"; then
    die "The site's Go server is not running; a promote starts from a site that works."
  fi
  if ! site_go --set-tenant-domain "${TENANT_ID}=${new}" --dry-run >/dev/null 2>&1; then
    die "The site's Go server cannot register ${new} for tenant ${TENANT_ID}: it is older than this script, or another tenant has the name. Run as the t8k user in ${SITE_DIR}/src/tractstack-go to see why: ${SITE_DIR}/bin/tractstack-go --set-tenant-domain ${TENANT_ID}=${new} --dry-run"
  fi
  if [[ -e "$PROMOTE_DIR" ]]; then
    die "An earlier promote on this site stopped half-way (job $(promote_value job), from $(promote_value old) to $(promote_value new)). What it kept is in ${PROMOTE_DIR}. Look at the site before anything else is tried."
  fi

  new_redirects=("$old")
  for name in "${TENANT_REDIRECT_DOMAINS[@]}"; do
    if [[ "$name" != "$new" ]]; then
      new_redirects+=("$name")
    fi
  done
  mapfile -t new_own < <(tenant_own_names "$new" "${new_redirects[@]}")
  local old_cert_name="$TENANT_CERT_NAME" new_cert_name=""
  if [[ ${#new_own[@]} -gt 0 ]]; then
    new_cert_name=$(certificate_order "${new_own[@]}" | sed -n 1p)
  fi

  mkdir -p "$PROMOTE_DIR/files"
  chmod 700 "$PROMOTE_ROOT" "$PROMOTE_DIR"
  printf 'job=%s\ntenant=%s\nold=%s\nnew=%s\nold_cert_name=%s\nnew_cert_name=%s\nordered=no\n' \
    "${JOB_ID:-terminal}" "$TENANT_ID" "$old" "$new" "$old_cert_name" "$new_cert_name" >"$PROMOTE_DIR/record"
  # From here on, whatever stops this run before its end puts back what was replaced.
  trap 'tenant_put_back "The promote stopped before its end."' EXIT

  # The certificate. Its names are the ones the tenant's certificate already has; what
  # may be new is its name, which is the first name asked for.
  phase ordering
  if [[ ${#new_own[@]} -gt 0 ]] &&
    [[ "$new_cert_name" != "$old_cert_name" || "$(order_set "${new_own[@]}")" != "$(order_set "${old_own[@]}")" ]]; then
    sed -i 's/^ordered=.*/ordered=yes/' "$PROMOTE_DIR/record"
    if ! (tenant_order_certificate "${new_own[@]}"); then
      tenant_put_back "The certificate could not be ordered under its new name."
    fi
  else
    say "No certificate is ordered: the tenant's names of its own are the same, under the same name."
  fi

  phase switching
  promote_keep "$TENANT_RECORD" tenant-record.env
  if [[ -f "$NGINX_DIR/sites-available/$(tenant_nginx_name).conf" ]]; then
    cp -a -- "$NGINX_DIR/sites-available/$(tenant_nginx_name).conf" "$PROMOTE_DIR/files/$(tenant_nginx_name).conf"
  fi
  promote_keep "$SITE_DIR/t8k-go-server/config/t8k/tenants.json" go/t8k/tenants.json
  promote_keep "$SITE_DIR/t8k-go-server/config/${TENANT_ID}/brand.json" "go/${TENANT_ID}/brand.json"

  # The Go server holds its registered domains in memory and writes them from there:
  # the tenant's are changed while it is stopped.
  if ! systemctl stop "tractstack-go@${SITE_ID}"; then
    tenant_put_back "The site's Go server could not be stopped."
  fi
  if ! site_go --set-tenant-domain "${TENANT_ID}=${new}"; then
    tenant_put_back "The Go server's registered domains could not be changed."
  fi
  KEEP_DIR="$PROMOTE_DIR/replaced"
  write_tenant_record "$new" "$new_cert_name" "${new_redirects[@]}"
  put_nginx_file "$(tenant_nginx_name)" "$(tenant_file_text "$new" "${new_redirects[@]}")"
  if ! fault=$("$NGINX_BINARY" -t 2>&1); then
    tenant_put_back "nginx refused the new configuration ($(head -2 <<<"$fault" | paste -sd' '))."
  fi
  systemctl reload nginx
  if ! systemctl start "tractstack-go@${SITE_ID}"; then
    tenant_put_back "The site's Go server could not be started."
  fi

  phase proving
  if ! fault=$(wait_local "$new" "$SITE_GO_PORT" /health '^200$'); then
    tenant_put_back "The Go server does not answer under the tenant's new domain (${fault})."
  fi
  if ! fault=$(wait_site_local "$new"); then
    tenant_put_back "The tenant's site does not answer under its new domain (${fault})."
  fi
  if ! fault=$(redirect_answers "$old" "$new" --resolve "${old}:443:127.0.0.1"); then
    tenant_put_back "The tenant's old domain does not redirect to the new one (${fault})"
  fi

  # Proved. The certificate under its old name, when there is a new one or none is
  # needed any more, is ended, and what was kept goes where everything replaced is kept.
  trap - EXIT
  KEEP_DIR="${REMOVED_DIR}/domains-${SITE_ID}-${RUN_STAMP}"
  if [[ -n "$old_cert_name" && "$old_cert_name" != "$new_cert_name" ]]; then
    end_certificate "$old_cert_name" || say "${YELLOW}The certificate named ${old_cert_name} could not be ended.${RESET}"
  fi
  if [[ ${#new_own[@]} -eq 0 ]]; then
    tenant_certs_aside
  fi
  mkdir -p "$KEEP_DIR"
  promote_dir_aside
  say "${GREEN}✅ Tenant ${TENANT_ID} is now at ${new}. ${old} redirects to it. Its people sign in again under the new domain.${RESET}"
  job_state_if_job succeeded "" "$(json_object domain "$new" redirectDomains "$(
    IFS=,
    echo "${new_redirects[*]}"
  )" oldDomain "$old")"
}

# --forget: everything of the tenant's own names is taken off the server in one run,
# for a tenant that is ending or leaving. Nothing is deleted: the nginx file, the record
# and the certificate's folders are moved to where everything replaced is kept. The Go
# server and its registry are not touched: the tenant itself is ended by whatever ends
# tenants.
tenant_forget() {
  if ! as_t8k test -f "$TENANT_RECORD" && [[ ! -e "$NGINX_DIR/sites-available/$(tenant_nginx_name).conf" ]] && ! as_t8k test -d "$(tenant_certs_dir)"; then
    say "${GREEN}✅ Tenant ${TENANT_ID} has no names of its own: nothing to forget.${RESET}"
    return 0
  fi
  if [[ "$TENANT_DOMAIN" != "$TENANT_FIRST" ]]; then
    say "${YELLOW}Tenant ${TENANT_ID} answers at ${TENANT_DOMAIN}. Its site stops answering there when nginx is reloaded.${RESET}"
  fi
  if ! ask_yes "Take every name of tenant ${TENANT_ID}'s own off this server?"; then
    die "Nothing was changed."
  fi
  put_nginx_file "$(tenant_nginx_name)" ""
  test_and_reload_nginx "$(tenant_nginx_name)"
  if [[ -n "$TENANT_CERT_NAME" ]]; then
    end_certificate "$TENANT_CERT_NAME"
  fi
  tenant_certs_aside
  if as_t8k test -f "$TENANT_RECORD"; then
    keep "$TENANT_RECORD"
    mv -f -- "$TENANT_RECORD" "$KEEP_DIR/$(basename "$TENANT_RECORD").ended"
  fi
  say "${GREEN}✅ Tenant ${TENANT_ID} has no names of its own on this server any more. What it had is kept in ${KEEP_DIR}.${RESET}"
}

# ---------------------------------------------------------------------------------
# A job from StoryKeep
# ---------------------------------------------------------------------------------

# Writes the job's state for the site's Go server, whole, as the t8k user: a temporary
# file, then a rename, so that a reader never sees half of it. Root writes nothing itself
# into a folder t8k owns.
# Usage: job_state <started|succeeded|failed> <phase> <message> [<result, as JSON>]
job_state() {
  python3 -c '
import datetime, json, sys
status, phase, message, result, job, started = sys.argv[1:7]
state = {"status": status, "jobId": job, "startedAt": started,
         "updatedAt": datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")}
if phase:
    state["phase"] = phase
if message:
    state["message"] = message
if result:
    state["result"] = json.loads(result)
print(json.dumps(state))
' "$1" "$2" "$3" "${4:-}" "$JOB_ID" "$JOB_STARTED_AT" | as_t8k tee "${JOB_STATE_FILE}.tmp.$$" >/dev/null
  as_t8k mv -f "${JOB_STATE_FILE}.tmp.$$" "$JOB_STATE_FILE"
}

# One JSON object from pairs of key and value, every value a string.
json_object() {
  python3 -c 'import json, sys; print(json.dumps(dict(zip(sys.argv[1::2], sys.argv[2::2]))))' "$@"
}

# One JSON array of strings.
json_strings() {
  python3 -c 'import json, sys; print(json.dumps(sys.argv[1:]))' "$@"
}

# Reads what the job wants from its file, as the t8k user. The file is the Go server's,
# in a folder the site can write, so nothing in it is taken on trust: it must be a plain
# file of a sane size that says one action this script knows and a list of names. Sets
# JOB_ACTION and JOB_NAMES. The names themselves are judged later, each by the checks a
# name typed at the terminal passes.
JOB_NAMES=()
read_job_request() {
  local file="$1" size parsed
  if as_t8k test -L "$file" || ! as_t8k test -f "$file"; then
    die "The job has no request file, or it is not a plain file: ${file}"
  fi
  size=$(as_t8k stat -c %s "$file" 2>/dev/null || echo 0)
  if [[ ! "$size" =~ ^[0-9]+$ ]] || ((size == 0 || size > 65536)); then
    die "The job's request file is empty or too large (${size} bytes)."
  fi
  if ! parsed=$(as_t8k cat "$file" | python3 -c '
import json, re, sys
try:
    request = json.load(sys.stdin)
except ValueError:
    sys.exit("not JSON")
if not isinstance(request, dict):
    sys.exit("not an object")
action = request.get("action")
names = request.get("names", [])
if action not in ("check", "set", "promote"):
    sys.exit("an action this script does not know")
if not isinstance(names, list) or len(names) > 20 or not all(isinstance(n, str) and n and "\n" not in n for n in names):
    sys.exit("names that are not a list of at most 20 names")
tenant = request.get("tenant", "")
if not isinstance(tenant, str) or (tenant and not re.fullmatch(r"[a-z0-9][a-z0-9-]{1,10}[a-z0-9]", tenant)):
    sys.exit("a tenant that is no tenant id")
print(action)
print(tenant or "-")
for name in names:
    print(name)
' 2>&1); then
    die "The job's request cannot be used: ${parsed}."
  fi
  JOB_ACTION=$(sed -n 1p <<<"$parsed")
  JOB_TENANT=$(sed -n 2p <<<"$parsed")
  if [[ "$JOB_TENANT" == "-" ]]; then
    JOB_TENANT=""
  fi
  JOB_NAMES=()
  local name
  while IFS= read -r name; do
    if [[ -n "$name" ]]; then
      JOB_NAMES+=("$name")
    fi
  done < <(sed 1,2d <<<"$parsed")
}

# The answer of a check job: one object for each name, in the order asked.
check_job() {
  local name objects=() result
  if [[ ${#JOB_NAMES[@]} -eq 0 ]]; then
    die "A check names no name."
  fi
  phase checking
  for name in "${JOB_NAMES[@]}"; do
    if ! valid_hostname "$name"; then
      objects+=("$(json_object name "$name" fault "'${name}' is not a hostname: lowercase letters, digits, '-' and '.' only." ready no)")
      continue
    fi
    check_name "$name"
    objects+=("$(json_object name "$name" fault "$CHECK_FAULT" challenge "$CHECK_CHALLENGE" challengeWhy "$CHECK_CHALLENGE_WHY" \
      recordWanted "$CHECK_RECORD_WANTED" recordFound "$CHECK_RECORD_FOUND" points "$CHECK_POINTS" pointsWhy "$CHECK_POINTS_WHY" \
      www "$CHECK_WWW" wildcard "$CHECK_WILDCARD" ready "$CHECK_READY")")
    say "${name}: ${CHECK_FAULT:-challenge ${CHECK_CHALLENGE}, points here ${CHECK_POINTS}, ready ${CHECK_READY}}"
  done
  result="[$(
    IFS=,
    echo "${objects[*]}"
  )]"
  job_state succeeded "" "" "$result"
}

# Runs one job. Everything it prints goes to the job's log as well, written as t8k.
# A job that stopped with nothing said (a command failed where no message was written
# for it) is still given its end, so that the browser does not wait for ever. Status 10
# is no end: the promote goes on.
job_must_have_ended() {
  local status="$1"
  if [[ "$status" -eq 0 || "$status" -eq 10 ]]; then
    return 0
  fi
  if ! as_t8k cat "$JOB_STATE_FILE" 2>/dev/null | grep -q '"status": *"\(succeeded\|failed\)"'; then
    job_state failed "" "The job stopped before its end (status ${status}). Its log says where." || true
  fi
}

run_job() {
  local dir="$SITE_DIR/domain-jobs"
  local request="$dir/${JOB_ID}.json" log="$dir/${JOB_ID}.log" status=0
  JOB_STARTED_AT=$(date -u +%Y-%m-%dT%H:%M:%SZ)
  # The colours are for a terminal; the log is read in a browser.
  GREEN='' BLUE='' YELLOW='' RED='' WHITE='' RESET=''
  if ! as_t8k test -d "$dir"; then
    die "The site has no jobs folder for its domains: ${dir}"
  fi
  JOB_STATE_FILE="$dir/${JOB_ID}.state.json"
  PROMOTE_DIR="${PROMOTE_ROOT}/${SITE_ID}"

  # The second call of a promote: the concierge has built the frontend, or could not.
  if [[ -n "$JOB_TURN" ]]; then
    JOB_STARTED_AT=$(as_t8k cat "$JOB_STATE_FILE" 2>/dev/null | sed -n 's/.*"startedAt": *"\([^"]*\)".*/\1/p' | head -1 || true)
    JOB_STARTED_AT="${JOB_STARTED_AT:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
    set +e
    (
      set -e
      take_lock
      if [[ "$JOB_TURN" == "built" ]]; then
        promote_finish
      else
        promote_not_built
      fi
    ) 2>&1 | as_t8k tee -a "$log"
    status=${PIPESTATUS[0]}
    set -e
    job_must_have_ended "$status"
    return "$status"
  fi

  as_t8k tee "$log" </dev/null >/dev/null
  # The job runs in a shell of its own whose output is the log. That shell is no part of
  # a condition here: inside one, bash would let a failed command pass unseen.
  set +e
  (
    set -e
    job_state started "" ""
    read_job_request "$request"
    say "Job ${JOB_ID}: ${JOB_ACTION} ${JOB_NAMES[*]:-(no names)}${JOB_TENANT:+ (tenant ${JOB_TENANT})}"
    if [[ -n "$JOB_TENANT" ]]; then
      # A tenant's job: the same three actions, for the tenant's own names. Its promote
      # needs no build, so it is one call.
      read_tenant "$JOB_TENANT"
      case "$JOB_ACTION" in
      check)
        check_job
        ;;
      set)
        NEW_REDIRECTS=("${JOB_NAMES[@]}")
        take_lock
        tenant_change
        job_state succeeded "" "" "$(json_object domain "$TENANT_DOMAIN" redirectDomains "$(
          IFS=,
          echo "${TENANT_REDIRECT_DOMAINS[*]}"
        )")"
        ;;
      promote)
        if [[ ${#JOB_NAMES[@]} -ne 1 ]]; then
          die "A promote names one name."
        fi
        take_lock
        tenant_promote "${JOB_NAMES[0]}"
        ;;
      esac
      exit 0
    fi
    case "$JOB_ACTION" in
    promote)
      if [[ ${#JOB_NAMES[@]} -ne 1 ]]; then
        die "A promote names one name."
      fi
      take_lock
      promote_prepare "${JOB_NAMES[0]}"
      ;;
    check)
      check_job
      ;;
    set)
      NEW_REDIRECTS=("${JOB_NAMES[@]}")
      ACTION="set"
      take_lock
      change_site
      job_state succeeded "" "" "$(json_object domain "$DOMAIN" redirectDomains "$(
        IFS=,
        echo "${REDIRECT_DOMAINS[*]}"
      )")"
      ;;
    esac
  ) 2>&1 | as_t8k tee -a "$log"
  status=${PIPESTATUS[0]}
  set -e
  job_must_have_ended "$status"
  return "$status"
}

# ---------------------------------------------------------------------------------
# The t8k user's sudo rights
# ---------------------------------------------------------------------------------

# Writes the sudo rights the installer gives the t8k user today, for a server installed
# before one of them existed. The line is the installer's own (sudoers_line); visudo
# must accept it before it replaces the file.
write_sudo_rights() {
  local line temp
  line=$(sudoers_line)
  if [[ -f "$SUDOERS_FILE" ]] && [[ "$(cat "$SUDOERS_FILE")" == "$line" ]]; then
    say "${GREEN}✅ The t8k user's sudo rights are already the installer's (${SUDOERS_FILE}).${RESET}"
    return 0
  fi
  temp=$(mktemp)
  echo "$line" >"$temp"
  if ! visudo -cf "$temp" >/dev/null; then
    rm -f "$temp"
    die "visudo refuses the installer's sudo rights line; ${SUDOERS_FILE} is as it was."
  fi
  if [[ -f "$SUDOERS_FILE" ]]; then
    mkdir -p "${REMOVED_DIR}/domains-server-${RUN_STAMP}"
    cp -a -- "$SUDOERS_FILE" "${REMOVED_DIR}/domains-server-${RUN_STAMP}/"
  fi
  chown root:root "$temp"
  chmod 440 "$temp"
  mv -f "$temp" "$SUDOERS_FILE"
  say "${GREEN}✅ The t8k user's sudo rights are written (${SUDOERS_FILE}).${RESET}"
}

# What was asked for, once the arguments are read and the installer's functions taken.
run_action() {
  case "$ACTION" in
  server-show)
    show_server
    return 0
    ;;
  server-set)
    take_lock
    set_challenge_domain "$NEW_CHALLENGE_DOMAIN"
    return 0
    ;;
  server-sudo)
    take_lock
    write_sudo_rights
    return 0
    ;;
  esac

  read_site "$TARGET_SITE"

  case "$ACTION" in
  tenant-*)
    read_tenant "$TENANT_ID"
    case "$ACTION" in
    tenant-show) show_tenant ;;
    tenant-check) check_names ;;
    tenant-set)
      take_lock
      tenant_change
      ;;
    tenant-promote)
      take_lock
      tenant_promote_notice "$PROMOTE_NAME"
      if ! ask_yes "Promote ${PROMOTE_NAME} for tenant ${TENANT_ID}?"; then
        die "Nothing was changed."
      fi
      tenant_promote "$PROMOTE_NAME"
      ;;
    tenant-forget)
      take_lock
      tenant_forget
      ;;
    esac
    ;;
  job)
    run_job
    ;;
  promote)
    promote_from_terminal
    ;;
  check)
    check_names
    ;;
  show)
    show_site
    ;;
  verify)
    verify_site
    ;;
  set | rewrite)
    take_lock
    change_site
    ;;
  esac
}

main() {
  parse_args "$@"
  check_root "$@"
  load_installer
  require_dig
  run_action
}

# Run main only when executed, so tests can source the functions.
if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  main "$@"
fi
