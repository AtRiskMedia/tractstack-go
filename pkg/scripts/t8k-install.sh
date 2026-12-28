#!/bin/bash

# TractStack Installation Script
# Final Architecture: Configure t8k user environment, then use it via login shells.
#
# https://github.com/AtRiskMedia/tractstack-go

set -euo pipefail

# Colors for output
GREEN='\033[32m'
BLUE='\033[34m'
YELLOW='\033[33m'
RED='\033[31m'
WHITE='\033[97m'
RESET='\033[0m'

# Global variables
INSTALL_TYPE=""
DOMAIN=""
NON_INTERACTIVE=false
SITE_ID=""
SITE_FOLDER_CREATED=false
OS=""
PACKAGE_MANAGER=""
ALLOCATED_GO_PORT=""
ALLOCATED_ASTRO_PORT=""
PORTS_CONFIG_FILE="/home/t8k/etc/t8k-ports.conf"
# --challenge <domain>: this server's challenge domain, where the certificate challenges
# of names whose DNS is elsewhere are answered. It is kept in SERVER_ENV_FILE.
CHALLENGE_DOMAIN=""
# The site's redirect domains (--redirect-domain): names that only send the visitor to
# the domain.
REDIRECT_DOMAINS=()
STANDBY=false
INCLUDE_EXAMPLES=false
SETUP_CODE=""

# The two values a release holds. To try unreleased work on a staging server, a branch
# may name itself here and a packed package; both go back to these before the merge.
# The tractstack-go branch a site's backend is cloned from.
GO_REPO_BRANCH="saas"
# A packed astro-tractstack (pnpm pack) to install the frontend from. Empty: the latest
# release on npm. The installer copies the file into each site's folder.
FRONTEND_PACKAGE_FILE="/opt/t8k-test/astro-tractstack.tgz"

# The Go version the build needs: the "go" line of go.mod. A test in pkg/config fails
# when the two differ.
REQUIRED_GO_VERSION="1.26.10"
# The Node version astro-tractstack and astro need.
REQUIRED_NODE_VERSION="22.23.4"
# The systemd version each site's box needs (PrivatePIDs=).
REQUIRED_SYSTEMD_VERSION=257

# The Node.js line a server without a usable Node.js gets, from NodeSource's packages.
# The Docker image installs the same line.
NODE_INSTALL_LINE="26"
# True once prepare_debian_server has installed something on this server.
PREPARED_SERVER=false

OS_RELEASE_FILE="/etc/os-release"
NGINX_BINARY="/usr/sbin/nginx"
CLOUDFLARE_SECRETS_FILE="/root/.secrets/acme/cloudflare.ini"

# acme.sh gets and renews every certificate. It is installed for root, at exactly this
# release, so the Cloudflare token stays under /root. Raise the version by hand.
ACME_SH_VERSION="3.1.8"
ACME_HOME="/root/.acme.sh"
# acme.sh (root) writes each domain's key and certificate to CERT_STORE/<domain>/, a
# folder only root can change. CERT_HOOK, which acme.sh runs after every issue and
# renewal, hands copies to the t8k user and reloads nginx. Root never writes into a
# folder t8k owns.
CERT_STORE="/etc/t8k/certs"
CERT_HOOK="/etc/t8k/cert-hook.sh"
# The settings of this server that are not a site's: readable by all, changed by root.
SERVER_ENV_FILE="/etc/t8k/server.env"

# The operational scripts (concierge, uninstaller, upgrade script, this installer). Every
# part of this path is root's, so the t8k user cannot put a script of its own in their
# place. Builds never refresh it: t8k-upgrade.sh says when it is out of date.
SCRIPTS_DIR="/usr/local/lib/t8k"
# The build watcher's environment, written on every install: where the tools are.
BUILD_ENV_FILE="/home/t8k/etc/t8k-build.env"

cleanup_lock() {
  if [[ -n "${LOCK_FILE:-}" ]]; then
    if [[ -f "$LOCK_FILE" ]]; then
      rm -f "$LOCK_FILE"
    fi
  fi
}

# A piped run (curl | bash) downloads a copy of this script and exec's it (see main),
# naming the copy in T8K_INSTALL_TEMP_COPY. The copy deletes itself: only when the name
# is this script's own and lies in the user's ~/.tmp.
remove_temp_copy() {
  local copy="${T8K_INSTALL_TEMP_COPY:-}"
  if [[ -n "$copy" ]] && [[ "$copy" == "$0" ]] && [[ "$copy" == "$HOME/.tmp/t8k-install."* ]]; then
    rm -f "$copy"
  fi
}

# A run that stops before anything is put into the site folder it created takes the
# empty folders away again, so they do not block the next run. Only empty folders are
# removed (rmdir); a folder that holds anything is left for t8k-uninstall.sh.
remove_empty_site_folder() {
  if [[ "${SITE_FOLDER_CREATED:-false}" != true ]]; then
    return 0
  fi
  local base="/home/t8k/sites/${SITE_ID}"
  # From /: find fails when it is started in a folder the t8k user cannot enter, such
  # as the installing user's home.
  if [[ -n "$(cd / && sudo -n -u t8k find "$base" -mindepth 2 -print -quit 2>/dev/null || echo unknown)" ]]; then
    return 0
  fi
  sudo -n -u t8k rmdir "$base/src" "$base/t8k-go-server" "$base/bin" "$base/jobs" "$base/domain-jobs" "$base/certs" "$base" 2>/dev/null || true
}

cleanup_on_exit() {
  remove_empty_site_folder
  cleanup_lock
  remove_temp_copy
}

# Takes the installation lock. From here on every way out of the script, a failed
# command under set -e included, releases it.
take_lock() {
  if [[ -f "$LOCK_FILE" ]]; then
    echo -e "${RED}❌ Another TractStack installation is already running${RESET}"
    echo "Lock file: $LOCK_FILE"
    remove_temp_copy
    exit 1
  fi
  # The lock file is touched by the user
  touch "$LOCK_FILE"
  trap cleanup_on_exit EXIT
}

LOCK_FILE="/tmp/t8k-install.lock"
take_lock

# Check if running interactively (no arguments)
is_interactive() {
  [[ $# -eq 0 ]]
}

# Detect package manager and OS
detect_os_and_package_manager() {
  if [[ "$OSTYPE" == "darwin"* ]]; then
    OS="macos"
    if command -v brew &>/dev/null; then
      PACKAGE_MANAGER="brew"
    else
      PACKAGE_MANAGER="none"
    fi
  elif [[ -f /etc/os-release ]]; then
    . /etc/os-release
    case $ID in
    ubuntu | debian)
      OS="debian"
      PACKAGE_MANAGER="apt"
      ;;
    fedora | rhel | centos)
      OS="redhat"
      PACKAGE_MANAGER="dnf"
      ;;
    arch | manjaro)
      OS="arch"
      PACKAGE_MANAGER="pacman"
      ;;
    opensuse* | suse)
      OS="opensuse"
      PACKAGE_MANAGER="zypper"
      ;;
    alpine)
      OS="alpine"
      PACKAGE_MANAGER="apk"
      ;;
    *)
      OS="unknown"
      PACKAGE_MANAGER="unknown"
      ;;
    esac
  else
    OS="unknown"
    PACKAGE_MANAGER="unknown"
  fi
}

# Check if user has sudo privileges
has_sudo() {
  if sudo -v 2>/dev/null; then
    echo -e "${YELLOW}Sudo access has been confirmed.${RESET}"
    return 0
  else
    return 1
  fi
}

# Show header conditionally
show_header() {
  # Only show header for interactive runs without CLI args
  if [[ $# -eq 0 ]] && [[ "${NON_INTERACTIVE}" != true ]]; then
    echo -e "${GREEN}"
    echo ' ▄██▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄██▄▄▄▄▄▄▄██▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄ ▄▄▄'
    echo '  ██  ██ ██ ▀▀ ██ ██ ▀▀ ██ ██ ▀▀ ██ ▀▀ ██ ██ ▀▀ ██ ██'
    echo '  ██  ██▀█▄ ██▀██ ██ ▄▄ ██ ▀▀▀██ ██ ██▀██ ██ ▄▄ ██▀█▄'
    echo '  ██  ██ ██ ██▄██ ██▄██ ██ ██▄██ ██ ██▄██ ██▄██ ██ ██'
    echo '   ▀▀                   ▀▀       ▀▀             ▀▀ ▀▀▀'
    echo -e "${WHITE}"
    echo '  made by At Risk Media'
    echo -e "${RESET}"
    echo
  fi
}

# Ask for domain in interactive mode
ask_domain() {
  echo
  read -p "Enter your domain (e.g., tractstack.com): " domain </dev/tty
  if [[ -z "$domain" ]]; then
    echo -e "${RED}Domain is required${RESET}"
    ask_domain
  fi
  DOMAIN="$domain"
}

# Every install lives in /home/t8k/sites/<site>. A prod or multi install is the site
# "default"; a dedicated site takes any other id that Go and the concierge accept: 3 to
# 12 characters, lowercase letters and digits, with "-" only between the first and the
# last (a site id becomes the first part of a hostname).
valid_dedicated_site_id() {
  [[ "$1" =~ ^[a-z0-9][a-z0-9-]{1,10}[a-z0-9]$ ]] && [[ "$1" != "default" ]]
}

SITE_ID_RULE="3-12 characters: lowercase letters and digits, '-' only between the first and last; 'default' is reserved"

# A hostname: lowercase letters, digits, "-" and ".", no part starting or ending with
# "-". The domain is written unquoted into nginx, systemd and .env files.
valid_hostname() {
  [[ ${#1} -le 253 ]] &&
    [[ "$1" =~ ^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)*[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$ ]]
}

# Interactive installs ask whether to include the example components; with arguments it
# is the --examples flag.
ask_examples() {
  local answer=""
  read -p "Include the example components (CodeHooks)? [y/N]: " answer </dev/tty
  if [[ "$answer" =~ ^[Yy] ]]; then
    INCLUDE_EXAMPLES=true
  fi
}

# Ask for dedicated site info
ask_dedicated_info() {
  echo
  local site_id domain
  while true; do
    read -p "Enter site ID (${SITE_ID_RULE}): " site_id </dev/tty
    if valid_dedicated_site_id "$site_id"; then
      break
    fi
    echo -e "${RED}Invalid site ID${RESET}"
  done
  SITE_ID="$site_id"

  while true; do
    read -p "Enter your domain (e.g., atriskmedia.com): " domain </dev/tty
    if [[ -n "$domain" ]]; then
      break
    fi
    echo -e "${RED}Domain is required${RESET}"
  done
  DOMAIN="$domain"
}

# CLI argument parsing
parse_cli_args() {
  while [[ $# -gt 0 ]]; do
    # --domain=value, --challenge=value and --dedicated=value are the two-word form.
    case $1 in
    --domain=* | --challenge=* | --dedicated=* | --redirect-domain=*)
      set -- "${1%%=*}" "${1#*=}" "${@:2}"
      ;;
    esac

    case $1 in
    --quick)
      INSTALL_TYPE="quick"
      shift
      ;;
    --prod)
      INSTALL_TYPE="prod"
      shift
      ;;
    --challenge)
      if [[ -z "${2:-}" ]] || [[ "$2" =~ ^-- ]]; then
        echo -e "${RED}--challenge requires a domain name${RESET}"
        exit 1
      fi
      CHALLENGE_DOMAIN="$2"
      shift 2
      ;;
    --redirect-domain)
      if [[ -z "${2:-}" ]] || [[ "$2" =~ ^-- ]]; then
        echo -e "${RED}--redirect-domain requires a domain name${RESET}"
        exit 1
      fi
      REDIRECT_DOMAINS+=("$2")
      shift 2
      ;;
    --standby)
      STANDBY=true
      shift
      ;;
    --examples)
      INCLUDE_EXAMPLES=true
      shift
      ;;
    --multi)
      INSTALL_TYPE="multi"
      shift
      ;;
    --dedicated)
      INSTALL_TYPE="dedicated"
      if [[ -z "${2:-}" ]] || [[ "$2" =~ ^-- ]]; then
        echo -e "${RED}--dedicated requires site ID${RESET}"
        exit 1
      fi
      if ! valid_dedicated_site_id "$2"; then
        echo -e "${RED}Invalid site ID '$2' (${SITE_ID_RULE})${RESET}"
        exit 1
      fi
      SITE_ID="$2"
      shift 2
      ;;
    --domain)
      if [[ -z "${2:-}" ]] || [[ "$2" =~ ^-- ]]; then
        echo -e "${RED}--domain requires a domain name${RESET}"
        exit 1
      fi
      DOMAIN="$2"
      shift 2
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
      echo -e "${RED}Unknown option: $1${RESET}"
      show_usage
      exit 1
      ;;
    esac
  done

  # Validate required parameters
  if [[ -z "${INSTALL_TYPE}" ]]; then
    echo -e "${RED}Please specify installation type${RESET}"
    show_usage
    exit 1
  fi

  if [[ "${INSTALL_TYPE}" != "quick" ]] && [[ -z "${DOMAIN}" ]]; then
    echo -e "${RED}Domain is required for production installations${RESET}"
    exit 1
  fi

  if [[ "${INSTALL_TYPE}" == "quick" ]] && [[ ${#REDIRECT_DOMAINS[@]} -gt 0 ]]; then
    echo -e "${RED}--redirect-domain is for production installs: a quick install has no domain${RESET}"
    exit 1
  fi
}

# Show usage for CLI mode
show_usage() {
  echo "TractStack Installer"
  echo
  echo "Usage: $0 [OPTIONS]"
  echo
  echo "Options:"
  echo "  --quick                    Quick development setup"
  echo "  --prod                     Production single-tenant (site 'default')"
  echo "  --multi                    Production multi-tenant (site 'default')"
  echo "  --dedicated <site-id>      Dedicated site"
  echo "  --domain <domain>          Base domain (required for production)"
  echo "  --challenge <domain>       This server's challenge domain: where the certificate"
  echo "                             challenges of names with DNS elsewhere are answered"
  echo "  --redirect-domain <domain> A domain that only redirects to the site's domain;"
  echo "                             may be given more than once"
  echo "  --standby                  Standby copy of a live site: skips the check that"
  echo "                             the domain reaches this host"
  echo "  --examples                 Include the example components (CodeHooks) in the site"
  echo "  --non-interactive          Fail if manual verification needed"
  echo "  --help, -h                 Show this help message"
  echo
  echo "--dedicated, --domain, --challenge and --redirect-domain take their value as the next word or as"
  echo "--flag=value. Site ID: ${SITE_ID_RULE}."
  echo
  echo "Examples:"
  echo "  $0 --quick"
  echo "  $0 --prod --domain tractstack.com"
  echo "  $0 --multi --domain=tractstack.com"
  echo "  $0 --dedicated mysite --domain tractstack.com"
}

# Works out the site's ports from the ports file and changes nothing: the pair already
# recorded for the site, else the first free pair. Sets ALLOCATED_GO_PORT,
# ALLOCATED_ASTRO_PORT and PORTS_ALREADY_RECORDED.
compute_ports() {
  local used_go_ports=()
  local used_astro_ports=()
  PORTS_ALREADY_RECORDED=false

  # Read existing allocations from the file using sudo
  local ports_content=""
  if sudo test -f "$PORTS_CONFIG_FILE"; then
    ports_content=$(sudo cat "$PORTS_CONFIG_FILE")
  fi
  while IFS= read -r line; do
    if [[ "$line" =~ ^([a-zA-Z0-9_-]+)=([0-9]+),([0-9]+)$ ]]; then
      local go_port=${BASH_REMATCH[2]}
      local astro_port=${BASH_REMATCH[3]}
      used_go_ports+=("$go_port")
      used_astro_ports+=("$astro_port")
    fi
  done <<<"$ports_content"

  local current_site_id="$SITE_ID"

  local existing_go_port=""
  local existing_astro_port=""
  while IFS= read -r line; do
    if [[ "$line" =~ ^${current_site_id}=([0-9]+),([0-9]+)$ ]]; then
      existing_go_port=${BASH_REMATCH[1]}
      existing_astro_port=${BASH_REMATCH[2]}
      break
    fi
  done <<<"$ports_content"

  if [[ -n "$existing_go_port" ]] && [[ -n "$existing_astro_port" ]]; then
    ALLOCATED_GO_PORT="$existing_go_port"
    ALLOCATED_ASTRO_PORT="$existing_astro_port"
    PORTS_ALREADY_RECORDED=true
    return 0
  fi

  # The first port that no site has and nothing listens on.
  local go_port_start=10000
  [[ "${INSTALL_TYPE}" == "dedicated" ]] && go_port_start=10001
  for ((port = go_port_start; ; port++)); do
    if [[ ! " ${used_go_ports[*]} " =~ " ${port} " ]] && ! port_in_use "$port"; then
      ALLOCATED_GO_PORT="$port"
      break
    fi
  done

  local astro_port_start=20000
  [[ "${INSTALL_TYPE}" == "dedicated" ]] && astro_port_start=20001
  for ((port = astro_port_start; ; port++)); do
    if [[ ! " ${used_astro_ports[*]} " =~ " ${port} " ]] && ! port_in_use "$port"; then
      ALLOCATED_ASTRO_PORT="$port"
      break
    fi
  done
}

# True when something on this host already listens on port $1: the port cannot be
# bound. Nothing is left listening by the test.
port_in_use() {
  local status=0
  python3 - "$1" <<'PORT_PY' || status=$?
import errno
import socket
import sys

port = int(sys.argv[1])
for family, address in ((socket.AF_INET6, "::"), (socket.AF_INET, "0.0.0.0")):
    try:
        probe = socket.socket(family, socket.SOCK_STREAM)
    except OSError:
        continue
    try:
        probe.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        if family == socket.AF_INET6:
            probe.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 0)
        probe.bind((address, port))
    except OSError as err:
        if err.errno == errno.EADDRINUSE:
            sys.exit(3)
    finally:
        probe.close()
PORT_PY
  [[ $status -eq 3 ]]
}

# Allocate ports
allocate_ports() {
  echo -e "${BLUE}Allocating ports for production instance...${RESET}"

  sudo -u t8k mkdir -p "$(dirname "$PORTS_CONFIG_FILE")"
  if ! sudo test -f "$PORTS_CONFIG_FILE"; then
    sudo -u t8k touch "$PORTS_CONFIG_FILE"
  fi

  compute_ports

  local current_site_id="$SITE_ID"

  if [[ "$PORTS_ALREADY_RECORDED" == true ]]; then
    echo -e "${GREEN}✅ Re-using existing allocated ports for ${current_site_id}: Go Port ${ALLOCATED_GO_PORT}, Astro Port ${ALLOCATED_ASTRO_PORT}${RESET}"
    return 0
  fi

  if [[ -z "$ALLOCATED_GO_PORT" ]] || [[ -z "$ALLOCATED_ASTRO_PORT" ]]; then
    echo -e "${RED}❌ Failed to allocate Go or Astro ports.${RESET}"
    exit 1
  fi

  echo -e "${GREEN}✅ Allocated new ports for ${current_site_id}: Go Port ${ALLOCATED_GO_PORT}, Astro Port ${ALLOCATED_ASTRO_PORT}${RESET}"

  local new_entry="${current_site_id}=${ALLOCATED_GO_PORT},${ALLOCATED_ASTRO_PORT}"
  sudo bash -c "echo '${new_entry}' >> ${PORTS_CONFIG_FILE}"
  echo -e "${GREEN}✅ Ports configuration updated in ${PORTS_CONFIG_FILE}${RESET}"
}

setup_directories() {
  echo -e "${BLUE}Setting up directories...${RESET}"

  sudo -u t8k mkdir -p "/home/t8k/sites/${SITE_ID}"/{src,t8k-go-server,bin,jobs,domain-jobs,certs}
  SITE_FOLDER_CREATED=true
  # The site's certificate is its own: only the t8k user reads it.
  sudo -u t8k chmod 700 "/home/t8k/sites/${SITE_ID}/certs"
  sudo -u t8k mkdir -p /home/t8k/{etc,log,state}

  sudo mkdir -p "$SCRIPTS_DIR"
  sudo chown root:root "$SCRIPTS_DIR"
  sudo chmod 755 "$SCRIPTS_DIR"

  echo -e "${GREEN}✅ Site directories created at /home/t8k/sites/${SITE_ID}/${RESET}"
}

deploy_go_backend() {
  echo -e "${BLUE}Deploying Go backend...${RESET}"

  local base_dir="/home/t8k/sites/${SITE_ID}"
  local src_dir="${base_dir}/src"
  local bin_dir="${base_dir}/bin"
  local data_dir="${base_dir}/t8k-go-server"

  echo -e "${BLUE}Cloning TractStack Go backend...${RESET}"
  if sudo test -d "${src_dir}/tractstack-go/.git"; then
    echo -e "${YELLOW}Source exists. Pulling latest changes...${RESET}"
    sudo -i -u t8k bash -c "cd '${src_dir}/tractstack-go' && git pull"
  else
    # A folder without .git is an incomplete download or something else: the installer
    # never deletes it, so it stops and leaves the folder for the sysop.
    if sudo test -e "${src_dir}/tractstack-go"; then
      echo -e "${RED}❌ ${src_dir}/tractstack-go exists but is not a git checkout${RESET}"
      echo "Move it out of the way, then run the installer again."
      exit 1
    fi
    sudo -i -u t8k git clone --branch "$GO_REPO_BRANCH" https://github.com/AtRiskMedia/tractstack-go.git "${src_dir}/tractstack-go"
  fi

  # Before anything that can fail: a site folder that holds a checkout always has the
  # uninstaller beside it.
  echo -e "${BLUE}Deploying operational scripts...${RESET}"
  sudo bash -c "cp -r ${src_dir}/tractstack-go/pkg/scripts/* ${SCRIPTS_DIR}/"
  sudo chown -R root:root "$SCRIPTS_DIR"
  sudo bash -c "chmod 755 ${SCRIPTS_DIR}/*.sh"

  echo -e "${BLUE}Creating Go backend configuration...${RESET}"
  sudo -u t8k tee "${src_dir}/tractstack-go/.env" >/dev/null <<EOF
GO_BACKEND_PATH=${data_dir}/
PORT=${ALLOCATED_GO_PORT}
GIN_MODE=release
SSL_ENABLED=true
SSL_CERT_PATH=/home/t8k/sites/${SITE_ID}/certs/fullchain.pem
SSL_KEY_PATH=/home/t8k/sites/${SITE_ID}/certs/privkey.pem
BIND_ADDRESS=0.0.0.0
EOF

  if [[ "${INSTALL_TYPE}" == "multi" ]]; then
    cat <<EOF | sudo -u t8k tee -a "${src_dir}/tractstack-go/.env" >/dev/null
ENABLE_MULTI_TENANT=true
MAX_TENANTS=100
MAX_SESSIONS_PER_TENANT=1000
SSE_HEARTBEAT_INTERVAL_SECONDS=60
EOF
  else
    echo "ENABLE_MULTI_TENANT=false" | sudo -u t8k tee -a "${src_dir}/tractstack-go/.env" >/dev/null
  fi

  # On a SaaS node, tractstack-saas sends PROVISIONING_SECRET when it sets up a tenant
  # here, so dedicated and multi installs copy it from its .env (sudo drops the worker's
  # environment). Self-host installs have no such file and keep the browser first run.
  local saas_env="/home/t8k/src/tractstack-saas/.env"
  local has_provisioning_secret=false
  if [[ "${INSTALL_TYPE}" == "dedicated" || "${INSTALL_TYPE}" == "multi" ]] && sudo test -f "${saas_env}"; then
    local provisioning_secret
    provisioning_secret=$(sudo grep -m1 '^PROVISIONING_SECRET=' "${saas_env}" | cut -d= -f2- || true)
    if [[ -n "${provisioning_secret}" ]]; then
      echo "PROVISIONING_SECRET=${provisioning_secret}" | sudo -u t8k tee -a "${src_dir}/tractstack-go/.env" >/dev/null
      has_provisioning_secret=true
    fi
  fi

  # Without that secret the site is set up from the browser, and a fresh site would
  # belong to whoever opens it first. So the backend asks for this one-time code, which
  # is printed at the end of the install.
  SETUP_CODE=""
  if [[ "$has_provisioning_secret" != true ]]; then
    SETUP_CODE=$(python3 -c 'import secrets; print("-".join(secrets.token_hex(3) for _ in range(4)))')
    echo "SETUP_CODE=${SETUP_CODE}" | sudo -u t8k tee -a "${src_dir}/tractstack-go/.env" >/dev/null
  fi

  echo -e "${BLUE}Building Go backend...${RESET}"
  sudo -i -u t8k bash -c "cd '${src_dir}/tractstack-go' && go build -tags sqlite_fts5 -o '${bin_dir}/tractstack-go' ./cmd/tractstack-go"

  echo -e "${GREEN}✅ Go backend deployed to ${bin_dir}/tractstack-go${RESET}"
}

# The command that creates the site's Astro project. The scaffolder (astro-tractstack's
# create-tractstack) creates it in the empty folder it is run in, from the versions its
# own release names, so the Astro version always belongs to the code that needs it.
# --yes: every setting comes from the .env written first, and nothing is asked.
# --no-build: the one build is the caller's. Examples only when asked for.
# $1 is the packed package inside the site's folder during the testing phase, else empty.
scaffolder_command() {
  local args="--yes --no-build"
  if [[ "$INCLUDE_EXAMPLES" == true ]]; then
    args+=" --examples"
  fi
  if [[ -n "$1" ]]; then
    echo "pnpm dlx '$1' ${args} --package '$1'"
  else
    echo "pnpm dlx astro-tractstack@latest ${args}"
  fi
}

# Deploy Astro frontend
deploy_astro_frontend() {
  echo -e "${BLUE}Deploying Astro frontend...${RESET}"

  local base_dir="/home/t8k/sites/${SITE_ID}"
  local tenant_id="default"
  local src_dir="${base_dir}/src"
  local data_dir="${base_dir}/t8k-go-server"

  # The scaffolder creates the project here. The folder starts empty and is never a git
  # repository.
  sudo -u t8k mkdir -p "${src_dir}/my-tractstack"

  echo -e "${BLUE}Creating Astro frontend configuration...${RESET}"
  sudo -u t8k tee "${src_dir}/my-tractstack/.env" >/dev/null <<EOF
PRIVATE_GO_BACKEND_PATH=${data_dir}/
PUBLIC_GO_BACKEND=https://${DOMAIN}:${ALLOCATED_GO_PORT}
PUBLIC_TENANTID=${tenant_id}
EOF

  if [[ "${INSTALL_TYPE}" == "multi" ]]; then
    echo "PUBLIC_ENABLE_MULTI_TENANT=true" | sudo -u t8k tee -a "${src_dir}/my-tractstack/.env" >/dev/null
  else
    echo "PUBLIC_ENABLE_MULTI_TENANT=false" | sudo -u t8k tee -a "${src_dir}/my-tractstack/.env" >/dev/null
  fi

  # The site's own package store, beside the frontend folder: no file in node_modules
  # is shared with another site. pnpm reads the setting from this file. esbuild's build
  # script is allowed there too: pnpm 12 fails an install that leaves it undecided.
  # astro-tractstack is exempt from pnpm's wait for new releases (a day, from pnpm 11
  # on): without that, on the day of a release the scaffolder and every build get the
  # release before it. Every other package keeps the wait.
  sudo -u t8k mkdir -p "${src_dir}/pnpm-store"
  printf 'storeDir: ../pnpm-store\nallowBuilds:\n  esbuild: true\nminimumReleaseAgeExclude:\n  - astro-tractstack\n' | sudo -u t8k tee "${src_dir}/my-tractstack/pnpm-workspace.yaml" >/dev/null

  # Testing phase: the packed package is copied into the site's folder, written there by
  # the t8k user itself.
  local package_file=""
  if [[ -n "$FRONTEND_PACKAGE_FILE" ]]; then
    package_file="${src_dir}/astro-tractstack.tgz"
    sudo cat "$FRONTEND_PACKAGE_FILE" | sudo -u t8k tee "$package_file" >/dev/null
  fi

  echo -e "${BLUE}Creating the Astro project and installing TractStack...${RESET}"
  sudo -i -u t8k bash -c "cd '${src_dir}/my-tractstack' && $(scaffolder_command "$package_file")"

  echo -e "${BLUE}Building Astro frontend for production...${RESET}"
  sudo -i -u t8k bash -c "cd '${src_dir}/my-tractstack' && pnpm build"

  if ! sudo test -d "${src_dir}/my-tractstack/dist"; then
    echo -e "${RED}❌ Astro build failed - no dist directory found${RESET}"
    exit 1
  fi

  echo -e "${GREEN}✅ Astro frontend deployed and built at ${src_dir}/my-tractstack${RESET}"
}

show_install_instructions() {
  local dep=$1
  echo -e "${YELLOW}To install ${dep}, you can try:${RESET}"
  case $dep in
  nginx)
    case $PACKAGE_MANAGER in
    apt) echo -e "  ${BLUE}sudo apt update && sudo apt install nginx${RESET}" ;;
    dnf) echo -e "  ${BLUE}sudo dnf install nginx${RESET}" ;;
    pacman) echo -e "  ${BLUE}sudo pacman -S nginx${RESET}" ;;
    zypper) echo -e "  ${BLUE}sudo zypper install nginx${RESET}" ;;
    apk) echo -e "  ${BLUE}sudo apk add nginx${RESET}" ;;
    brew) echo -e "  ${BLUE}brew install nginx${RESET}" ;;
    *) echo -e "  ${YELLOW}Please install nginx using your system's package manager.${RESET}" ;;
    esac
    ;;
  pnpm)
    echo -e "  ${BLUE}sudo npm install -g pnpm${RESET}"
    ;;
  systemd)
    if [[ "$OS" == "macos" ]]; then
      echo -e "  ${YELLOW}systemd is not available on macOS. Production installs are not supported.${RESET}"
    else
      echo -e "  ${YELLOW}systemd should be included with your Linux distribution.${RESET}"
    fi
    ;;
  python3)
    case $PACKAGE_MANAGER in
    apt) echo -e "  ${BLUE}sudo apt update && sudo apt install python3${RESET}" ;;
    dnf) echo -e "  ${BLUE}sudo dnf install python3${RESET}" ;;
    pacman) echo -e "  ${BLUE}sudo pacman -S python${RESET}" ;;
    zypper) echo -e "  ${BLUE}sudo zypper install python3${RESET}" ;;
    apk) echo -e "  ${BLUE}sudo apk add python3${RESET}" ;;
    brew) echo -e "  ${BLUE}brew install python@3.12${RESET}" ;;
    *) echo -e "  ${YELLOW}Please install python3 using your system's package manager.${RESET}" ;;
    esac
    ;;
  python3-bs4)
    case $PACKAGE_MANAGER in
    apt) echo -e "  ${BLUE}sudo apt update && sudo apt install python3-bs4${RESET}" ;;
    dnf) echo -e "  ${BLUE}sudo dnf install python3-beautifulsoup4${RESET}" ;;
    pacman) echo -e "  ${BLUE}sudo pacman -S python-beautifulsoup4${RESET}" ;;
    zypper) echo -e "  ${BLUE}sudo zypper install python3-beautifulsoup4${RESET}" ;;
    apk) echo -e "  ${BLUE}sudo apk add py3-beautifulsoup4${RESET}" ;;
    brew) echo -e "  ${BLUE}pip3 install beautifulsoup4${RESET}" ;;
    *) echo -e "  ${YELLOW}Please install python3-beautifulsoup4 using your system's package manager.${RESET}" ;;
    esac
    ;;
  bind9-dnsutils | build-essential | cron | curl | git | openssl | tar)
    case $PACKAGE_MANAGER in
    apt) echo -e "  ${BLUE}sudo apt update && sudo apt install ${dep}${RESET}" ;;
    *) echo -e "  ${YELLOW}Please install ${dep} using your system's package manager.${RESET}" ;;
    esac
    ;;
  esac
}

check_essential_prerequisites() {
  echo -e "${BLUE}Checking essential prerequisites...${RESET}"
  local MISSING_DEPS=()
  if ! command -v go &>/dev/null; then MISSING_DEPS+=("Go"); elif ! check_go_version; then MISSING_DEPS+=("Go ${REQUIRED_GO_VERSION}+"); fi
  if ! command -v node &>/dev/null; then MISSING_DEPS+=("Node.js"); fi
  if ! command -v git &>/dev/null; then MISSING_DEPS+=("Git"); fi
  if ! command -v npm &>/dev/null; then MISSING_DEPS+=("npm"); fi
  if ! command -v pnpm &>/dev/null; then MISSING_DEPS+=("pnpm"); fi
  if ! command -v python3 &>/dev/null; then MISSING_DEPS+=("python3"); fi
  if ! python3 -c "import bs4" &>/dev/null 2>&1; then MISSING_DEPS+=("python3-bs4"); fi

  if [[ ${#MISSING_DEPS[@]} -gt 0 ]]; then
    echo -e "${RED}Error: Missing essential developer dependencies:${RESET}"
    for dep in "${MISSING_DEPS[@]}"; do
      echo -e "  ${RED}⌘ ${dep}${RESET}"
      show_install_instructions "$dep"
    done
    exit 1
  fi

  echo -e "${GREEN}✅ All essential prerequisites found.${RESET}"
}

create_t8k_user() {
  echo -e "${BLUE}Setting up t8k user...${RESET}"

  if id "t8k" &>/dev/null; then
    echo -e "${GREEN}✅ User 't8k' already exists${RESET}"
  else
    echo -e "${BLUE}Creating system user 't8k'...${RESET}"
    case $PACKAGE_MANAGER in
    apt)
      sudo adduser --system --group --shell /bin/bash --home /home/t8k t8k
      ;;
    dnf | pacman | zypper | apk | *)
      sudo useradd --system --create-home --shell /bin/bash -m t8k
      ;;
    esac

    if [[ "${NON_INTERACTIVE}" != true ]]; then
      echo -e "${YELLOW}Please set a password for the 't8k' user for maintenance.${RESET}"
      sudo passwd t8k </dev/tty
    fi
  fi

  if ! id -nG "www-data" | grep -q "t8k"; then
    echo -e "${BLUE}Adding 'www-data' user to 't8k' group for Nginx media access.${RESET}"
    sudo usermod -aG t8k www-data
  fi

  sudo chmod 750 /home/t8k

  sudoers_line | sudo tee /etc/sudoers.d/t8k-services >/dev/null
  sudo chmod 440 /etc/sudoers.d/t8k-services

  echo -e "${GREEN}✅ User 't8k' configured successfully${RESET}"
}

# The one line of /etc/sudoers.d/t8k-services: everything the t8k user may do as root.
# Each right names one unit of one site, or one script with its exact words. The
# arguments are regular expressions (sudo 1.9.10 and later), because a sudoers wildcard
# also matches spaces and would let more words follow the first.
#
# The last right is for the build concierge: a domains job that a site's Go server
# queued (t8k-domains.sh). That script, for one site and one job, and nothing after
# those words but the one word of a promote's second call (--built or --not-built);
# what the job wants is in a file the script reads and checks itself.
# t8k-domains.sh takes this function by name, to give the right to a server installed
# before it existed (server --sudo-rights).
sudoers_line() {
  local sysctl_path
  sysctl_path=$(which systemctl)
  echo "t8k ALL=(root) NOPASSWD: ${sysctl_path} ^restart tractstack-go@[A-Za-z0-9_-]+(\.service)?\$, ${sysctl_path} ^reload tractstack-go@[A-Za-z0-9_-]+(\.service)?\$, ${sysctl_path} reload nginx, ${sysctl_path} ^restart tractstack-astro@[A-Za-z0-9_-]+(\.service)?\$, ${sysctl_path} ^start tractstack-build@[A-Za-z0-9_-]+(\.service)?\$, ${SCRIPTS_DIR}/t8k-domains.sh ^site [a-z0-9][a-z0-9-]{1,10}[a-z0-9] --job [A-Za-z0-9_-]+ --non-interactive( --built| --not-built)?\$"
}

setup_t8k_environment() {
  echo -e "${BLUE}Configuring build environment for t8k user...${RESET}"

  local go_path node_path pnpm_path npm_path augmented_path
  go_path=$(dirname "$(command -v go)")
  node_path=$(dirname "$(command -v node)")
  pnpm_path=$(dirname "$(command -v pnpm)")
  npm_path=$(dirname "$(command -v npm)")

  augmented_path=$(echo "${go_path}:${node_path}:${pnpm_path}:${npm_path}:${PATH}" | awk -v RS=: '{ if (!seen[$0]++) { if (NR > 1) printf(":"); printf("%s", $0) } }')

  # Both are written again on every install, so a tool that has moved is found. The
  # installer's block in .profile is replaced, not added to; so is the three-line block
  # earlier installers wrote.
  sudo -u t8k touch /home/t8k/.profile
  sudo -u t8k sed -i \
    -e '/^# >>> TractStack installer >>>$/,/^# <<< TractStack installer <<<$/d' \
    -e '/^# This file is automatically generated by the TractStack installer\.$/,+2d' \
    /home/t8k/.profile
  sudo -u t8k tee -a /home/t8k/.profile >/dev/null <<EOF
# >>> TractStack installer >>>
# Written by the TractStack installer on every install. Do not edit between the markers.
export PATH="${augmented_path}"
# <<< TractStack installer <<<
EOF

  # systemd does not read .profile: the build watcher gets the same PATH from this file.
  sudo -u t8k mkdir -p "$(dirname "$BUILD_ENV_FILE")"
  sudo -u t8k tee "$BUILD_ENV_FILE" >/dev/null <<EOF
# Written by the TractStack installer on every install. The build watcher and every
# site's Astro server and build unit load it.
PATH="${augmented_path}"
EOF

  echo -e "${GREEN}✅ t8k user environment configured.${RESET}"
}

# Installs acme.sh for root at the pinned release, from the release's own download.
# Nothing is done when that release is already there.
install_acme_sh() {
  if sudo grep -q "^VER=${ACME_SH_VERSION}\$" "${ACME_HOME}/acme.sh" 2>/dev/null; then
    echo -e "${GREEN}✅ acme.sh ${ACME_SH_VERSION} is installed for root.${RESET}"
    return 0
  fi

  echo -e "${BLUE}Installing acme.sh ${ACME_SH_VERSION} for root...${RESET}"
  sudo -H bash -s -- "$ACME_SH_VERSION" "$ACME_HOME" <<'ACME_INSTALL_SH'
set -euo pipefail
version="$1"
acme_home="$2"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
curl -fsSL "https://github.com/acmesh-official/acme.sh/archive/refs/tags/${version}.tar.gz" | tar -xz -C "$work"
cd "$work/acme.sh-${version}"
./acme.sh --install --home "$acme_home"
ACME_INSTALL_SH
  echo -e "${GREEN}✅ acme.sh ${ACME_SH_VERSION} installed.${RESET}"
}

# Writes CERT_HOOK. acme.sh runs "CERT_HOOK <domain> <site> [<tenant>]" as root after it has put a new key
# and certificate into CERT_STORE/<domain>/. The copies in /home/t8k are written by the
# t8k user itself, so nothing t8k puts in its own folder can point root at another file.
write_cert_hook() {
  sudo mkdir -p "$(dirname "$CERT_HOOK")" "$CERT_STORE"
  sudo chmod 755 "$(dirname "$CERT_HOOK")"
  sudo chmod 700 "$CERT_STORE"
  sudo tee "$CERT_HOOK" >/dev/null <<'CERT_HOOK_SH'
#!/bin/bash
# Written by the TractStack installer; a later install overwrites it.
# acme.sh (root) runs this after every issue and renewal:
#   cert-hook.sh <domain> <site>            the site's own certificate
#   cert-hook.sh <domain> <site> <tenant>   the certificate of one tenant of a
#                                           multi-tenant site, for its own names
set -euo pipefail
PATH=/usr/sbin:/usr/bin:/sbin:/bin

domain="${1:-}"
site="${2:-}"
tenant="${3:-}"
if [[ ! "$domain" =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$ ]]; then
  echo "cert-hook: not a domain: ${domain}" >&2
  exit 1
fi
if [[ ! "$site" =~ ^[a-z0-9][a-z0-9-]{1,10}[a-z0-9]$ ]]; then
  echo "cert-hook: not a site id: ${site}" >&2
  exit 1
fi
if [[ -n "$tenant" && ! "$tenant" =~ ^[a-z0-9][a-z0-9-]{1,10}[a-z0-9]$ ]]; then
  echo "cert-hook: not a tenant id: ${tenant}" >&2
  exit 1
fi
store="/etc/t8k/certs/${domain}"
# The site's own folder: its Go server sees no other site's key.
live="/home/t8k/sites/${site}/certs"
if [[ -n "$tenant" ]]; then
  # A tenant's pair lies beside the site's own, where the site's Go server picks it by
  # the name a browser asks for.
  live+="/tenants/${tenant}"
  runuser -u t8k -- mkdir -p -m 700 "${live%/*}" "$live"
fi

# Root reads its own copy; the t8k user writes its copy. Both new files are written
# before either replaces the old one.
for file in privkey.pem fullchain.pem; do
  runuser -u t8k -- sh -c 'umask 077 && cat >"$1.new"' sh "${live}/${file}" <"${store}/${file}"
done
for file in privkey.pem fullchain.pem; do
  runuser -u t8k -- mv -f "${live}/${file}.new" "${live}/${file}"
done

systemctl reload nginx
CERT_HOOK_SH
  sudo chown root:root "$CERT_HOOK"
  sudo chmod 755 "$CERT_HOOK"
}

# One line for each site on this server: "<site> <single|multi> <domain> <redirect
# domains, comma-separated>", with "-" where a site has none. After a multi-tenant
# site's line, one line for each of its tenants that has names of its own:
# "<site>/<tenant> tenant <domain> <redirect domains>". Read as root: /home/t8k is
# closed to the installing user.
sites_names() {
  sudo bash -s -- /home/t8k/sites <<'SITES_NAMES_SH'
set -euo pipefail
shopt -s nullglob
for dir in "$1"/*/; do
  env_file="${dir}site.env"
  [[ -f "$env_file" ]] || continue
  site=$(basename "$dir")
  domain=$(sed -n 's/^T8K_DOMAIN=//p' "$env_file" | head -1)
  redirects=$(sed -n 's/^T8K_REDIRECT_DOMAINS=//p' "$env_file" | head -1)
  kind=single
  if grep -q '^ENABLE_MULTI_TENANT=true$' "${dir}src/tractstack-go/.env" 2>/dev/null; then
    kind=multi
  fi
  echo "$site $kind ${domain:--} ${redirects:--}"
  # A tenant of a multi-tenant site that has names of its own (t8k-domains.sh).
  for tenant_file in "${dir}"tenant-domains/*.env; do
    [[ -f "$tenant_file" ]] || continue
    domain=$(sed -n 's/^T8K_DOMAIN=//p' "$tenant_file" | head -1)
    redirects=$(sed -n 's/^T8K_REDIRECT_DOMAINS=//p' "$tenant_file" | head -1)
    echo "${site}/$(basename "$tenant_file" .env) tenant ${domain:--} ${redirects:--}"
  done
done
SITES_NAMES_SH
}

# Why a list of redirect domains cannot be this site's, as one line, or nothing when it
# can. A name is refused only when it is not a hostname or already belongs to
# something: to this site (which serves it), or to another site of this server. A
# redirect domain may be the parent or the child of the domain: certificate_order sees
# to the one certificate order Let's Encrypt would refuse.
# Usage: redirect_names_fault <site id> <domain> <single|multi> [<name>...]
redirect_names_fault() {
  local site="$1" domain="$2" kind="$3"
  shift 3
  local name seen=" "
  if [[ $# -eq 0 ]]; then
    return 0
  fi
  for name in "$@"; do
    if ! valid_hostname "$name"; then
      echo "'${name}' is not a hostname: lowercase letters, digits, '-' and '.' only."
      return 0
    fi
    if [[ "$seen" == *" ${name} "* ]]; then
      echo "'${name}' is named twice."
      return 0
    fi
    seen+="${name} "
    if [[ "$name" == "$domain" ]]; then
      echo "'${name}' is the site's own domain: there is nothing to redirect."
      return 0
    fi
    if [[ "$name" == "www.${domain}" ]]; then
      echo "'${name}' already redirects to ${domain}: every site answers www of its domain."
      return 0
    fi
    if [[ "$kind" == "multi" && "$name" == *".${domain}" ]]; then
      echo "'${name}' is under ${domain}, where this multi-tenant site's tenants live."
      return 0
    fi
  done

  local other other_kind other_domain other_redirects other_name others owner
  while read -r other other_kind other_domain other_redirects; do
    if [[ -z "$other" || "$other" == "$site" ]]; then
      continue
    fi
    owner="site '${other}'"
    if [[ "$other_kind" == "tenant" ]]; then
      owner="tenant '${other#*/}' of site '${other%%/*}'"
    fi
    for name in "$@"; do
      if [[ "$other_domain" != "-" ]]; then
        if [[ "$name" == "$other_domain" || "$name" == "www.${other_domain}" ]] ||
          [[ "$other_kind" == "multi" && "$name" == *".${other_domain}" ]]; then
          echo "'${name}' belongs to ${owner} of this server (its domain is ${other_domain})."
          return 0
        fi
      fi
      if [[ "$other_redirects" != "-" ]]; then
        IFS=, read -ra others <<<"$other_redirects"
        for other_name in "${others[@]}"; do
          if [[ "$name" == "$other_name" || "$name" == *".${other_name}" ]]; then
            echo "'${name}' belongs to ${owner} of this server (${other_name} is one of its redirect domains)."
            return 0
          fi
        done
      fi
    done
  done < <(sites_names)
}

# This server's challenge domain, or nothing. A name whose DNS is not in a zone the
# Cloudflare token sees is validated there: its owner creates, once, the record
#   _acme-challenge.<name>  CNAME  _acme-challenge.<challenge domain>
# and from then on acme.sh answers every issue and renewal in the challenge domain's
# zone, which the token does see. An install that was given --challenge carries the name
# in CHALLENGE_DOMAIN until the certificate step writes it down.
server_challenge_domain() {
  if [[ -n "${CHALLENGE_DOMAIN:-}" ]]; then
    echo "$CHALLENGE_DOMAIN"
    return 0
  fi
  if [[ -f "$SERVER_ENV_FILE" ]]; then
    sed -n 's/^T8K_CHALLENGE_DOMAIN=//p' "$SERVER_ENV_FILE" | head -1
  fi
}

# Why a name cannot be this server's challenge domain, as one line, or nothing.
challenge_domain_fault() {
  if ! valid_hostname "$1"; then
    echo "'$1' is not a hostname: lowercase letters, digits, '-' and '.' only."
    return 0
  fi
  if [[ -z "$(cloudflare_zone_of "$1")" ]]; then
    echo "The Cloudflare token in ${CLOUDFLARE_SECRETS_FILE} sees no zone that holds $1, so it could not answer a certificate challenge there."
  fi
}

# Writes this server's challenge domain to SERVER_ENV_FILE, keeping any other line of
# it. The folder and the file are readable by all: a site's Go server reads the file.
set_server_challenge_domain() {
  local dir
  dir=$(dirname "$SERVER_ENV_FILE")
  sudo mkdir -p "$dir"
  sudo chmod 755 "$dir"
  {
    echo "# Written by TractStack (t8k-install.sh and t8k-domains.sh)."
    if [[ -f "$SERVER_ENV_FILE" ]]; then
      grep -v -e '^# Written by TractStack' -e '^T8K_CHALLENGE_DOMAIN=' "$SERVER_ENV_FILE" || true
    fi
    echo "T8K_CHALLENGE_DOMAIN=$1"
  } | sudo tee "${SERVER_ENV_FILE}.tmp" >/dev/null
  sudo chmod 644 "${SERVER_ENV_FILE}.tmp"
  sudo mv -f "${SERVER_ENV_FILE}.tmp" "$SERVER_ENV_FILE"
}

# What _acme-challenge.<name> is a CNAME to, lower-case and without its final dot, or
# nothing when it is none. A public resolver is asked, so that the answer is what Let's
# Encrypt will see and not this server's cache. Status 3 when no resolver could be
# reached, which is not the same as "no record".
challenge_record_of() {
  local resolver answer status
  for resolver in 1.1.1.1 8.8.8.8; do
    status=0
    answer=$(dig +short +time=3 +tries=1 CNAME "_acme-challenge.$1" "@${resolver}" 2>/dev/null) || status=$?
    if [[ $status -eq 0 && "$answer" != ";;"* ]]; then
      answer=$(head -1 <<<"$answer")
      answer="${answer%.}"
      echo "${answer,,}"
      return 0
    fi
  done
  return 3
}

# How the certificate challenge of a name is answered, as one line:
#   zone       the Cloudflare token sees the name's zone, and answers in it;
#   alias      the name has its record, and the challenge domain answers for it;
#   missing <why>   neither: no certificate can be had for the name as things are.
name_challenge() {
  local name="$1" challenge record status=0
  if [[ -n "$(cloudflare_zone_of "$name")" ]]; then
    echo "zone"
    return 0
  fi
  challenge=$(server_challenge_domain)
  if [[ -z "$challenge" ]]; then
    echo "missing ${name} is in no zone the Cloudflare token of this server sees, and this server has no challenge domain to answer for it (t8k-domains.sh server --challenge-domain <domain>)."
    return 0
  fi
  record=$(challenge_record_of "$name") || status=$?
  if [[ $status -ne 0 ]]; then
    echo "missing No public DNS resolver could be reached to read _acme-challenge.${name}."
    return 0
  fi
  if [[ "$record" == "_acme-challenge.${challenge}" ]]; then
    echo "alias"
  elif [[ -z "$record" ]]; then
    echo "missing ${name} needs one DNS record, created once and left in place:  _acme-challenge.${name}  CNAME  _acme-challenge.${challenge}  (at Cloudflare: \"DNS only\")"
  else
    echo "missing _acme-challenge.${name} is a CNAME to ${record}; it has to be a CNAME to _acme-challenge.${challenge}"
  fi
}

# The names to ask Let's Encrypt for, one per line, for a site's domain and its redirect
# domains: each name and its wildcard. Let's Encrypt refuses an order that holds both a
# wildcard and a name that wildcard covers ("redundant with a wildcard domain in the
# same request"), so a name whose parent is also in the list is left out: the parent's
# wildcard answers for it, and nothing is lost. The first line is the certificate's
# name: the domain, or, when the domain was left out, the nearest name above it.
# Usage: certificate_order <domain> [<redirect domain>...]
certificate_order() {
  local name parent cert_name="$1"
  local -A listed=()
  for name in "$@"; do
    listed[$name]=1
  done
  while true; do
    parent="${cert_name#*.}"
    if [[ "$parent" == "$cert_name" || -z "${listed[$parent]:-}" ]]; then
      break
    fi
    cert_name="$parent"
  done
  echo "$cert_name"
  for name in "$@"; do
    parent="${name#*.}"
    if [[ "$name" == "$cert_name" ]] || [[ "$parent" != "$name" && -n "${listed[$parent]:-}" ]]; then
      continue
    fi
    echo "$name"
  done
  for name in "$@"; do
    echo "*.${name}"
  done
}

# The certificate's name for this install: what acme.sh and root's store call it.
certificate_name() {
  certificate_order "$DOMAIN" "${REDIRECT_DOMAINS[@]}" | sed -n 1p
}

# True when root's store already holds a certificate with every name this install asks
# for.
certificate_is_held() {
  local cert_name names
  cert_name=$(certificate_name)
  mapfile -t names < <(certificate_order "$DOMAIN" "${REDIRECT_DOMAINS[@]}")
  sudo test -f "${CERT_STORE}/${cert_name}/fullchain.pem" && sudo test -f "${CERT_STORE}/${cert_name}/privkey.pem" &&
    certificate_holds "${CERT_STORE}/${cert_name}/fullchain.pem" "${names[@]}"
}

# The names a certificate file holds, one per line. Root's store is closed to others.
certificate_sans() {
  sudo openssl x509 -in "$1" -noout -ext subjectAltName 2>/dev/null | tr ',' '\n' |
    sed -n 's/^[[:space:]]*DNS:\([^[:space:]]*\)[[:space:]]*$/\1/p'
}

# True when the certificate file holds every name given: a plain name as itself or
# through the wildcard one label above it, a wildcard as itself.
# Usage: certificate_holds <file> <name>...
certificate_holds() {
  local file="$1" sans name
  shift
  sans=$(certificate_sans "$file") || return 1
  for name in "$@"; do
    if grep -qxF -- "$name" <<<"$sans"; then
      continue
    fi
    if [[ "$name" != "*."* && "${name#*.}" != "$name" ]] && grep -qxF -- "*.${name#*.}" <<<"$sans"; then
      continue
    fi
    return 1
  done
}

# The Cloudflare zone that holds a name, or nothing: the zone the token in root's
# Cloudflare file can see. It asks as acme.sh's dns_cf does when it orders (the name,
# then the name without its first label, and so on), so this check and the order cannot
# disagree. The token goes to curl in a configuration on standard input, never as an
# argument, so it is in no process list.
cloudflare_zone_of() {
  sudo -H bash -s -- "$CLOUDFLARE_SECRETS_FILE" "$1" <<'CLOUDFLARE_ZONE_SH'
set -euo pipefail
secrets="$1"
candidate="$2"
token=$(grep -E "^[[:space:]]*dns_cloudflare_api_token[[:space:]]*=" "$secrets" | head -1 | cut -d= -f2- | xargs || true)
account=$(grep -E "^[[:space:]]*dns_cloudflare_account_id[[:space:]]*=" "$secrets" | head -1 | cut -d= -f2- | xargs || true)
if [[ -z "$token" ]]; then
  exit 0
fi
while [[ "$candidate" == *.* ]]; do
  query="name=${candidate}"
  if [[ -n "$account" ]]; then
    query+="&account.id=${account}"
  fi
  answer=$(printf 'header = "Authorization: Bearer %s"\n' "$token" |
    curl -s -K - --connect-timeout 5 --max-time 15 "https://api.cloudflare.com/client/v4/zones?${query}" || true)
  if printf '%s' "$answer" | python3 -c '
import json, sys
try:
    data = json.load(sys.stdin)
except ValueError:
    sys.exit(1)
if not isinstance(data, dict) or not data.get("success"):
    sys.exit(1)
zones = data.get("result") or []
named = any(isinstance(z, dict) and z.get("name") == sys.argv[1] for z in zones)
one = (data.get("result_info") or {}).get("total_count") == 1
sys.exit(0 if named or (one and zones) else 1)
' "$candidate"; then
    echo "$candidate"
    exit 0
  fi
  candidate="${candidate#*.}"
done
CLOUDFLARE_ZONE_SH
}

# True when a name points at this server: it resolves, and every address it resolves to
# is one the site's domain resolves to. When it does not, one line says what was found
# and what was wanted. It asks for the name itself and nothing more: whether www or any
# other subdomain of a redirect domain also points here is its owner's choice
# (name_extras reports it). A name behind Cloudflare's proxy fails this, and that is the
# rule while a name is added and before it is promoted.
# Usage: name_points_here <name> <domain>
name_points_here() {
  local name="$1" domain="$2" wanted found line
  if ! wanted=$(resolve_name "$domain") || [[ -z "$wanted" ]]; then
    echo "${domain} does not resolve to an address, so there is nothing to compare ${name} with."
    return 1
  fi
  wanted=$(awk '{print $2}' <<<"$wanted" | sort -u)
  if ! found=$(resolve_name "$name") || [[ -z "$found" ]]; then
    echo "${name} does not resolve to an address. It must point where ${domain} does: $(paste -sd' ' <<<"$wanted")."
    return 1
  fi
  found=$(awk '{print $2}' <<<"$found" | sort -u)
  while read -r line; do
    if ! grep -qxF -- "$line" <<<"$wanted"; then
      echo "${name} points at $(paste -sd' ' <<<"$found"), not where ${domain} does ($(paste -sd' ' <<<"$wanted")). If it is at Cloudflare, set it to \"DNS only\"."
      return 1
    fi
  done <<<"$found"
}

# What else of a name points at this server, reported and not judged: two lines, "www
# yes|no" and "wildcard yes|no" (the wildcard is asked through one made-up subdomain).
# Usage: name_extras <name> <domain>
name_extras() {
  local name="$1" domain="$2" answer
  answer=no
  if name_points_here "www.${name}" "$domain" >/dev/null; then
    answer=yes
  fi
  echo "www ${answer}"
  answer=no
  if name_points_here "t8k-probe-${RANDOM}${RANDOM}.${name}" "$domain" >/dev/null; then
    answer=yes
  fi
  echo "wildcard ${answer}"
}

# Whether a redirect domain answers: asked for /t8k-check over https, it gives 301 to the
# same path of the domain. Status 0 when it does; 1, with one line, when it answers
# anything else; 2, with one line, when there was no connection at all (a server cannot
# always reach its own public address, so the caller decides what that means). Further
# arguments go to curl: --resolve asks this machine itself.
# Usage: redirect_answers <name> <domain> [<curl argument>...]
redirect_answers() {
  local name="$1" domain="$2" answer status redirect=""
  shift 2
  answer=$(curl -s -o /dev/null -w '%{http_code} %{redirect_url}' --connect-timeout 5 --max-time 10 "$@" "https://${name}/t8k-check" || true)
  status="${answer%% *}"
  if [[ "$answer" == *" "* ]]; then
    redirect="${answer#* }"
  fi
  if [[ -z "$status" || "$status" == "000" ]]; then
    echo "${name} could not be reached over https."
    return 2
  fi
  if [[ "$status" == "301" && "$redirect" == "https://${domain}/t8k-check" ]]; then
    return 0
  fi
  echo "${name} answers HTTP ${status}${redirect:+ to ${redirect}}, not 301 to https://${domain}/t8k-check."
  return 1
}

# Asks Let's Encrypt for the certificate through the Cloudflare DNS API, as root. The
# token is read from the Cloudflare file inside the root shell; the account id is used
# when the file has one. The names are certificate_order's. No --force: when acme.sh
# already holds a valid certificate for these names it says so (status 2) and no new one
# is ordered; when the names have changed it orders.
#
# A name whose DNS is elsewhere is answered at the server's challenge domain
# (name_challenge). acme.sh takes one alias for each -d, by position, and "no" for a
# name that needs none; a wildcard is validated at its own name's record. When no name
# needs an alias, none is passed, as for every site before there were aliases per name.
issue_certificate() {
  local names aliases=() name base challenge any_alias=false
  local -A words=()
  mapfile -t names < <(certificate_order "$DOMAIN" "${REDIRECT_DOMAINS[@]}")
  challenge=$(server_challenge_domain)
  for name in "${names[@]}"; do
    base="${name#\*.}"
    if [[ -z "${words[$base]:-}" ]]; then
      words[$base]=$(name_challenge "$base")
    fi
    case "${words[$base]%% *}" in
    zone)
      aliases+=(no)
      ;;
    alias)
      aliases+=("$challenge")
      any_alias=true
      ;;
    *)
      echo "No certificate can be ordered: ${words[$base]#missing }" >&2
      return 1
      ;;
    esac
  done
  if [[ "$any_alias" != true ]]; then
    aliases=()
  fi
  sudo -H bash -s -- "$ACME_HOME" "$CLOUDFLARE_SECRETS_FILE" "${#names[@]}" "${names[@]}" "${aliases[@]}" <<'ACME_ISSUE_SH'
set -euo pipefail
acme_home="$1"
secrets="$2"
count="$3"
shift 3
CF_Token=$(grep -E "^[[:space:]]*dns_cloudflare_api_token[[:space:]]*=" "$secrets" | head -1 | cut -d= -f2- | xargs || true)
CF_Account_ID=$(grep -E "^[[:space:]]*dns_cloudflare_account_id[[:space:]]*=" "$secrets" | head -1 | cut -d= -f2- | xargs || true)
export CF_Token
if [[ -n "$CF_Account_ID" ]]; then
  export CF_Account_ID
else
  unset CF_Account_ID
fi
# acme.sh stops when it sees it was started through sudo from a terminal.
unset SUDO_COMMAND SUDO_USER SUDO_UID SUDO_GID
args=(--issue)
for name in "${@:1:count}"; do
  args+=(-d "$name")
done
args+=(--dns dns_cf --server letsencrypt --dnssleep 30)
for alias in "${@:count+1}"; do
  args+=(--challenge-alias "$alias")
done
exec "$acme_home/acme.sh" --home "$acme_home" "${args[@]}"
ACME_ISSUE_SH
}

# Has acme.sh copy the key and certificate to CERT_STORE/<domain>/ and run CERT_HOOK, now
# and after every renewal. --force here only copies the files again.
install_certificate() {
  local cert_name
  cert_name=$(certificate_name)
  # TENANT_ID is set when the certificate is one tenant's (t8k-domains.sh): the hook
  # then hands it to that tenant's folder in the site.
  sudo -H bash -s -- "$ACME_HOME" "$cert_name" "${CERT_STORE}/${cert_name}" "$CERT_HOOK" "$SITE_ID" "${TENANT_ID:-}" <<'ACME_INSTALL_CERT_SH'
set -euo pipefail
unset SUDO_COMMAND SUDO_USER SUDO_UID SUDO_GID
exec "$1/acme.sh" --home "$1" --install-cert --force -d "$2" -d "*.$2" \
  --key-file "$3/privkey.pem" \
  --fullchain-file "$3/fullchain.pem" \
  --reloadcmd "$4 $2 $5${6:+ $6}"
ACME_INSTALL_CERT_SH
}

# A production install has a certificate when this returns, or the run stops here. The
# preflight has already made sure of a usable Cloudflare file or an installed certificate.
setup_ssl_certificates() {
  local live_dir="/home/t8k/sites/${SITE_ID}/certs"
  local cert_name names
  cert_name=$(certificate_name)
  mapfile -t names < <(certificate_order "$DOMAIN" "${REDIRECT_DOMAINS[@]}")
  # Root's store names the certificate's folder by the certificate's name: the domain,
  # unless a redirect domain is the domain's parent (certificate_order).
  local store_dir="${CERT_STORE}/${cert_name}"

  install_acme_sh
  write_cert_hook

  # --challenge names this server's challenge domain. The preflight has checked it and
  # written nothing; it is written down here, before the order that may rely on it.
  if [[ -n "$CHALLENGE_DOMAIN" && "$(CHALLENGE_DOMAIN="" server_challenge_domain)" != "$CHALLENGE_DOMAIN" ]]; then
    set_server_challenge_domain "$CHALLENGE_DOMAIN"
    echo -e "${GREEN}✅ This server's challenge domain is ${CHALLENGE_DOMAIN} (${SERVER_ENV_FILE}).${RESET}"
  fi

  if command -v systemctl &>/dev/null; then
    sudo systemctl start nginx 2>/dev/null || true
  fi

  # A certificate root already holds is not ordered again, when it has every name wanted.
  if certificate_is_held; then
    echo -e "${GREEN}✅ A certificate for ${names[*]} is already in ${store_dir}.${RESET}"
  else
    if ! cloudflare_secrets_usable; then
      echo -e "${RED}❌ ${CLOUDFLARE_SECRETS_FILE} holds no Cloudflare API token, so no certificate can be issued for ${DOMAIN}.${RESET}"
      exit 1
    fi

    echo -e "${BLUE}Issuing the certificate for ${names[*]}...${RESET}"
    local acme_log status=0
    acme_log=$(mktemp)
    issue_certificate 2>&1 | tee "$acme_log" || status=${PIPESTATUS[0]}
    if [[ $status -ne 0 ]] && [[ $status -ne 2 ]]; then
      echo -e "${RED}❌ acme.sh could not issue the certificate for ${DOMAIN} (status ${status}). Its last lines:${RESET}"
      tail -n 15 "$acme_log"
      rm -f "$acme_log"
      exit 1
    fi
    rm -f "$acme_log"
  fi

  sudo mkdir -p "$store_dir"
  sudo chmod 700 "$store_dir"

  # acme.sh copies the pair to the store and runs the hook, which hands it to the site;
  # it does the same after every renewal.
  if ! install_certificate; then
    echo -e "${RED}❌ acme.sh could not install the certificate for ${DOMAIN}.${RESET}"
    exit 1
  fi
  if ! sudo test -f "${live_dir}/fullchain.pem" || ! sudo test -f "${live_dir}/privkey.pem"; then
    echo -e "${RED}❌ The certificate for ${DOMAIN} was issued, but its files are not in ${live_dir}.${RESET}"
    exit 1
  fi
  echo -e "${GREEN}✅ Certificate for ${DOMAIN} installed; acme.sh renews it.${RESET}"
}

# Prints the nginx file of one site, from SITE_ID, DOMAIN, ALLOCATED_ASTRO_PORT and
# INSTALL_TYPE, and does nothing else: no sudo, no file, no nginx. The installer writes
# it at install; t8k-domains.sh takes this function by name and writes the file again
# whole whenever it has to, so no site's file is ever edited by hand.
nginx_site_file() {
  # Uploaded SVG (and HTML in /custom/) is served with CSP sandbox, so it cannot run
  # script on the site origin. nginx refuses a variable defined by two map blocks, and
  # one host carries several sites, so the name is per site; nginx variable names
  # cannot contain "-", which site ids may.
  local csp_var="t8k_${SITE_ID//-/_}_upload_csp"
  local csp_map
  csp_map=$(
    cat <<EOF
map \$uri \$${csp_var} {
    default "";
    ~*^/media/.+\.svg\$ "sandbox";
    ~*^/custom/.+\.(svg|html?)\$ "sandbox";
}
EOF
  )

  # Every site serves its media and custom files from its own data folder. A multi-tenant
  # site also answers for each subdomain, and serves each tenant's files from that
  # tenant's folder; the bare domain is tenant default.
  local data_dir="/home/t8k/sites/${SITE_ID}/t8k-go-server"
  local server_names="${DOMAIN}"
  local media_location="        alias ${data_dir}/config/default/media/;"
  local custom_location="        alias ${data_dir}/config/default/custom/;"
  if [[ "${INSTALL_TYPE}" == "multi" ]]; then
    local tenant_select
    tenant_select=$(
      cat <<EOF
        set \$tenant_dir "default";
        if (\$host ~* ^([^.]+)\\.${DOMAIN//./\\.}\$) {
            set \$tenant_dir \$1;
        }
EOF
    )
    server_names="${DOMAIN} *.${DOMAIN}"
    media_location="${tenant_select}"$'\n'"        alias ${data_dir}/config/\$tenant_dir/media/;"
    custom_location="${tenant_select}"$'\n'"        alias ${data_dir}/config/\$tenant_dir/custom/;"
  fi

  cat <<EOF
# Written by TractStack (t8k-install.sh and t8k-domains.sh). It is written again whole: do not edit it.
${csp_map}

server {
    listen 80;
    server_name www.${DOMAIN};
    return 301 https://${DOMAIN}\$request_uri;
}

server {
    listen 443 ssl;
    http2 on;
    server_name www.${DOMAIN};
    ssl_certificate /home/t8k/sites/${SITE_ID}/certs/fullchain.pem;
    ssl_certificate_key /home/t8k/sites/${SITE_ID}/certs/privkey.pem;
    return 301 https://${DOMAIN}\$request_uri;
}

server {
    listen 80;
    server_name ${server_names};
    return 301 https://\$host\$request_uri;
}

server {
    listen 443 ssl;
    http2 on;
    server_name ${server_names};
    ssl_certificate /home/t8k/sites/${SITE_ID}/certs/fullchain.pem;
    ssl_certificate_key /home/t8k/sites/${SITE_ID}/certs/privkey.pem;
    
    location / {
        proxy_pass http://127.0.0.1:${ALLOCATED_ASTRO_PORT};
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        client_max_body_size 10m;
    }
    
    location /media/ {
${media_location}
        expires 30d;
        add_header Cache-Control "public, immutable";
        add_header X-Content-Type-Options nosniff always;
        add_header Content-Security-Policy \$${csp_var} always;
    }

    location /custom/ {
${custom_location}
        etag on;
        include mime.types;
        add_header Cache-Control "no-cache";
        add_header X-Content-Type-Options nosniff always;
        add_header Content-Security-Policy \$${csp_var} always;
    }
}
EOF
}

# Prints the nginx file of a site's redirect domains, t8k-<site>-redirects.conf, from
# SITE_ID, DOMAIN, INSTALL_TYPE and REDIRECT_DOMAINS, and does nothing else. It prints
# nothing when the site has no redirect domain. A redirect domain and everything under it
# only send the visitor to the domain, with the path kept. On a multi-tenant site a
# tenant lives at <tenant>.<domain>, so there a subdomain of a redirect domain goes to
# the same subdomain of the domain; only the bare name and www go to the domain itself.
nginx_redirects_file() {
  if [[ ${#REDIRECT_DOMAINS[@]} -eq 0 ]]; then
    return 0
  fi
  local certs="/home/t8k/sites/${SITE_ID}/certs" name names=""
  echo "# Written by TractStack (t8k-install.sh and t8k-domains.sh). It is written again whole: do not edit it."
  for name in "${REDIRECT_DOMAINS[@]}"; do
    if [[ "${INSTALL_TYPE}" == "multi" ]]; then
      names+="${name} www.${name} "
    else
      names+="${name} *.${name} "
    fi
  done
  names="${names% }"
  cat <<EOF
server {
    listen 80;
    server_name ${names};
    return 301 https://${DOMAIN}\$request_uri;
}

server {
    listen 443 ssl;
    http2 on;
    server_name ${names};
    ssl_certificate ${certs}/fullchain.pem;
    ssl_certificate_key ${certs}/privkey.pem;
    return 301 https://${DOMAIN}\$request_uri;
}
EOF
  if [[ "${INSTALL_TYPE}" != "multi" ]]; then
    return 0
  fi
  for name in "${REDIRECT_DOMAINS[@]}"; do
    cat <<EOF

server {
    listen 80;
    server_name ~^([^.]+)\\.${name//./\\.}\$;
    return 301 https://\$1.${DOMAIN}\$request_uri;
}

server {
    listen 443 ssl;
    http2 on;
    server_name ~^([^.]+)\\.${name//./\\.}\$;
    ssl_certificate ${certs}/fullchain.pem;
    ssl_certificate_key ${certs}/privkey.pem;
    return 301 https://\$1.${DOMAIN}\$request_uri;
}
EOF
  done
}

# Prints the nginx file of one tenant of a multi-tenant site, t8k-<site>-tenant-<tenant>.conf,
# from SITE_ID, DOMAIN (the install's), ALLOCATED_ASTRO_PORT, TENANT_ID, TENANT_DOMAIN and
# TENANT_REDIRECT_DOMAINS, and does nothing else. It prints nothing for a tenant with no
# names of its own: one at <tenant>.<DOMAIN> with no redirect domains, which the site's
# own file answers.
#
#   - The tenant's domain, when it is its own: the site's main block with this tenant's
#     folders and this tenant's certificate, and a redirect of www.
#   - Each redirect domain and everything under it: a redirect to the tenant's domain.
#   - <tenant>.<DOMAIN> as a redirect domain (the tenant has moved to a domain of its
#     own): a block for that exact name, which nginx prefers to the site's wildcard,
#     with the site's certificate.
nginx_tenant_file() {
  local first="${TENANT_ID}.${DOMAIN}"
  local certs="/home/t8k/sites/${SITE_ID}/certs"
  local tenant_certs="${certs}/tenants/${TENANT_ID}"
  local data_dir="/home/t8k/sites/${SITE_ID}/t8k-go-server"
  local csp_var="t8k_${SITE_ID//-/_}_upload_csp"
  local name names="" first_redirects=false
  for name in "${TENANT_REDIRECT_DOMAINS[@]}"; do
    if [[ "$name" == "$first" ]]; then
      first_redirects=true
    else
      names+="${name} *.${name} "
    fi
  done
  names="${names% }"
  if [[ "$TENANT_DOMAIN" == "$first" && -z "$names" ]]; then
    return 0
  fi

  echo "# Written by TractStack (t8k-domains.sh). It is written again whole: do not edit it."
  if [[ "$TENANT_DOMAIN" != "$first" ]]; then
    cat <<EOF

server {
    listen 80;
    server_name www.${TENANT_DOMAIN};
    return 301 https://${TENANT_DOMAIN}\$request_uri;
}

server {
    listen 443 ssl;
    http2 on;
    server_name www.${TENANT_DOMAIN};
    ssl_certificate ${tenant_certs}/fullchain.pem;
    ssl_certificate_key ${tenant_certs}/privkey.pem;
    return 301 https://${TENANT_DOMAIN}\$request_uri;
}

server {
    listen 80;
    server_name ${TENANT_DOMAIN};
    return 301 https://\$host\$request_uri;
}

server {
    listen 443 ssl;
    http2 on;
    server_name ${TENANT_DOMAIN};
    ssl_certificate ${tenant_certs}/fullchain.pem;
    ssl_certificate_key ${tenant_certs}/privkey.pem;

    location / {
        proxy_pass http://127.0.0.1:${ALLOCATED_ASTRO_PORT};
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        client_max_body_size 10m;
    }

    location /media/ {
        alias ${data_dir}/config/${TENANT_ID}/media/;
        expires 30d;
        add_header Cache-Control "public, immutable";
        add_header X-Content-Type-Options nosniff always;
        add_header Content-Security-Policy \$${csp_var} always;
    }

    location /custom/ {
        alias ${data_dir}/config/${TENANT_ID}/custom/;
        etag on;
        include mime.types;
        add_header Cache-Control "no-cache";
        add_header X-Content-Type-Options nosniff always;
        add_header Content-Security-Policy \$${csp_var} always;
    }
}
EOF
  fi
  if [[ -n "$names" ]]; then
    cat <<EOF

server {
    listen 80;
    server_name ${names};
    return 301 https://${TENANT_DOMAIN}\$request_uri;
}

server {
    listen 443 ssl;
    http2 on;
    server_name ${names};
    ssl_certificate ${tenant_certs}/fullchain.pem;
    ssl_certificate_key ${tenant_certs}/privkey.pem;
    return 301 https://${TENANT_DOMAIN}\$request_uri;
}
EOF
  fi
  if [[ "$first_redirects" == true ]]; then
    cat <<EOF

server {
    listen 80;
    server_name ${first};
    return 301 https://${TENANT_DOMAIN}\$request_uri;
}

server {
    listen 443 ssl;
    http2 on;
    server_name ${first};
    ssl_certificate ${certs}/fullchain.pem;
    ssl_certificate_key ${certs}/privkey.pem;
    return 301 https://${TENANT_DOMAIN}\$request_uri;
}
EOF
  fi
}

configure_nginx() {
  echo -e "${BLUE}Configuring nginx...${RESET}"

  if ! systemctl is-active --quiet nginx &>/dev/null; then
    sudo systemctl start nginx
    sudo systemctl enable nginx
  fi

  local config_name="t8k-${SITE_ID}"

  sudo mkdir -p /etc/nginx/sites-available /etc/nginx/sites-enabled
  local config_file="/etc/nginx/sites-available/${config_name}.conf"

  local nginx_config
  nginx_config=$(nginx_site_file)

  echo "$nginx_config" | sudo tee "$config_file" >/dev/null
  echo -e "${BLUE}Creating nginx site configuration: ${config_name}.conf${RESET}"
  sudo ln -sf "$config_file" "/etc/nginx/sites-enabled/${config_name}.conf"

  # The redirect domains have a file of their own, so that a change of them never
  # touches the site's.
  local redirects_name="${config_name}-redirects"
  local redirects_file="/etc/nginx/sites-available/${redirects_name}.conf"
  if [[ ${#REDIRECT_DOMAINS[@]} -gt 0 ]]; then
    nginx_redirects_file | sudo tee "$redirects_file" >/dev/null
    echo -e "${BLUE}Creating nginx redirects configuration: ${redirects_name}.conf${RESET}"
    sudo ln -sf "$redirects_file" "/etc/nginx/sites-enabled/${redirects_name}.conf"
  fi

  if ! sudo nginx -t; then
    echo -e "${RED}⛌ nginx configuration test failed${RESET}"
    sudo rm -f "/etc/nginx/sites-enabled/${config_name}.conf" "/etc/nginx/sites-enabled/${redirects_name}.conf"
    exit 1
  fi
  sudo systemctl reload nginx
  echo -e "${GREEN}✅ nginx configuration complete${RESET}"
}

# The box every site unit runs in: a private view of the system. Of /home, /root and
# /run/user the unit sees only what its own BindPaths lines name; it sees and signals no
# other process; it cannot gain privileges (so sudo does not work inside); /tmp and
# shared memory are its own; the rest of the system is read-only.
site_box() {
  cat <<EOF
ProtectHome=tmpfs
PrivateUsers=yes
PrivatePIDs=yes
NoNewPrivileges=yes
PrivateTmp=yes
PrivateIPC=yes
ProtectSystem=strict
EOF
}

# The Go backend's unit. It sees its own site's folder, the build queue, and the
# concierge's heartbeat.
go_unit() {
  cat <<EOF
[Unit]
Description=TractStack Go Backend (Site: %i)
After=network.target
StartLimitIntervalSec=300
StartLimitBurst=10
[Service]
Type=simple
User=t8k
Group=t8k
WorkingDirectory=/home/t8k/sites/%i/src/tractstack-go
Environment=GO_BACKEND_PATH=/home/t8k/sites/%i/t8k-go-server/
Environment=GIN_MODE=release
ExecStart=/bin/sh -c '/home/t8k/sites/%i/bin/tractstack-go & wait'
Restart=always
RestartSec=5
$(site_box)
BindPaths=/home/t8k/sites/%i /home/t8k/state
BindReadOnlyPaths=/home/t8k/log
MemoryMax=512M
MemorySwapMax=0
TasksMax=256
CPUQuota=100%
[Install]
WantedBy=multi-user.target
EOF
}

# The Astro server's unit. It sees its own site's frontend folder, read-only, and
# nothing else of the site: not its data folder, not its settings, not its certificate.
# The port is the site's own, from the site.env in its folder.
astro_unit() {
  cat <<EOF
[Unit]
Description=TractStack Astro Frontend (Site: %i)
After=network.target
StartLimitIntervalSec=300
StartLimitBurst=10
[Service]
Type=simple
User=t8k
Group=t8k
WorkingDirectory=/home/t8k/sites/%i/src/my-tractstack
EnvironmentFile=${BUILD_ENV_FILE}
EnvironmentFile=/home/t8k/sites/%i/site.env
Environment=NODE_ENV=production
Environment=HOST=127.0.0.1
ExecStart=/bin/sh -c 'node dist/server/entry.mjs & wait'
Restart=always
RestartSec=5
$(site_box)
BindReadOnlyPaths=/home/t8k/sites/%i/src/my-tractstack
MemoryMax=512M
MemorySwapMax=0
TasksMax=128
CPUQuota=100%
[Install]
WantedBy=multi-user.target
EOF
}

# The build unit: one run of t8k-site-build.sh for one site. It sees the site's frontend
# folder and package store, read and write, and the Go templates, read-only. What to
# build comes from the request file the concierge writes in the site's folder.
# It also sees, read-only, one file beside the frontend folder when it is there:
# astro-tractstack.tgz, a packed package. A site whose package.json points at it
# ("file:../astro-tractstack.tgz") is built from it, which is how unreleased frontend
# work is tried on any server, a site that is already installed included. The "-" makes
# the line nothing where there is no such file, which is every site on a release.
# CI=true: there is no terminal, and without it pnpm stops with a question it cannot ask
# when it has to make node_modules again (after the package store moved, for one).
build_unit() {
  cat <<EOF
[Unit]
Description=TractStack Site Build (Site: %i)
[Service]
Type=oneshot
User=t8k
Group=t8k
WorkingDirectory=/home/t8k/sites/%i/src/my-tractstack
EnvironmentFile=${BUILD_ENV_FILE}
EnvironmentFile=/home/t8k/sites/%i/build-request.env
Environment=HOME=/tmp
Environment=CI=true
ExecStart=${SCRIPTS_DIR}/t8k-site-build.sh
TimeoutStartSec=3600
$(site_box)
BindPaths=/home/t8k/sites/%i/src/my-tractstack /home/t8k/sites/%i/src/pnpm-store
BindReadOnlyPaths=/home/t8k/sites/%i/src/tractstack-go/internal/presentation/templates
BindReadOnlyPaths=-/home/t8k/sites/%i/src/astro-tractstack.tgz
MemoryMax=4G
MemorySwapMax=0
TasksMax=256
CPUQuota=200%
EOF
}

# Configure systemd services
configure_systemd_services() {
  echo -e "${BLUE}Configuring systemd services...${RESET}"

  # Three templates serve every site, and are written again on every install. What
  # differs between sites lives in the site's own folder: Go reads its settings from the
  # .env in its working directory (written by deploy_go_backend), and the Astro server
  # takes its port from site.env.
  local go_service="tractstack-go@${SITE_ID}"
  local astro_service="tractstack-astro@${SITE_ID}"

  echo -e "${BLUE}Writing the unit templates...${RESET}"
  go_unit | sudo tee /etc/systemd/system/tractstack-go@.service >/dev/null
  astro_unit | sudo tee /etc/systemd/system/tractstack-astro@.service >/dev/null
  build_unit | sudo tee /etc/systemd/system/tractstack-build@.service >/dev/null

  # The redirect domains, comma-separated (the line is there, empty, when there are
  # none), and the certificate's name, which is the domain unless certificate_order left
  # the domain out. t8k-domains.sh and the uninstaller read both.
  local redirect_list
  redirect_list=$(
    IFS=,
    echo "${REDIRECT_DOMAINS[*]}"
  )
  sudo -u t8k tee "/home/t8k/sites/${SITE_ID}/site.env" >/dev/null <<EOF
# Written by the TractStack installer. tractstack-astro@${SITE_ID}.service loads it.
PORT=${ALLOCATED_ASTRO_PORT}
T8K_DOMAIN=${DOMAIN}
T8K_REDIRECT_DOMAINS=${redirect_list}
T8K_CERT_NAME=$(certificate_name)
EOF

  setup_build_watcher

  echo -e "${BLUE}Reloading systemd daemon...${RESET}"
  sudo systemctl daemon-reload

  local service_name
  for service_name in "$go_service" "$astro_service"; do
    echo -e "${BLUE}Enabling and starting ${service_name}...${RESET}"
    sudo systemctl enable "$service_name"
    sudo systemctl restart "$service_name"

    if sudo systemctl is-active --quiet "$service_name"; then
      echo -e "${GREEN}✅ ${service_name} is running${RESET}"
    else
      echo -e "${RED}⛌ ${service_name} failed to start${RESET}"
      sudo journalctl -u "$service_name" -n 20 --no-pager
      exit 1
    fi
  done
}

# Setup build system file watcher. The two units are written on every install, so a
# host set up by an earlier installer gets the environment file and the scripts path.
# PathExistsGlob is there for a trigger written while the concierge is on its way out:
# when the concierge ends, systemd looks at the path unit's paths again and starts it
# once more while a trigger is waiting. The concierge deletes every trigger it has
# handled, failed ones too, so nothing is left to start it for.
setup_build_watcher() {
  local path_unit="/etc/systemd/system/t8k-build-watcher.path"
  local service_unit="/etc/systemd/system/t8k-build-watcher.service"

  echo -e "${BLUE}Setting up build system file watcher...${RESET}"
  sudo tee "$path_unit" >/dev/null <<EOF
[Unit]
Description=TractStack Build Watcher
[Path]
PathModified=/home/t8k/state
PathExistsGlob=/home/t8k/state/build-*.csv
Unit=t8k-build-watcher.service
[Install]
WantedBy=multi-user.target
EOF
  sudo tee "$service_unit" >/dev/null <<EOF
[Unit]
Description=TractStack Build Concierge
[Service]
Type=oneshot
User=t8k
Group=t8k
EnvironmentFile=${BUILD_ENV_FILE}
ExecStart=${SCRIPTS_DIR}/t8k-concierge.sh
[Install]
WantedBy=multi-user.target
EOF

  echo -e "${GREEN}✅ Wrote build watcher systemd units${RESET}"
  sudo systemctl daemon-reload
  sudo systemctl enable t8k-build-watcher.path
  sudo systemctl start t8k-build-watcher.path
}

# Quick install implementation
quick_install() {
  # Under the user's own home, wherever that is.
  INSTALL_DIR="$HOME/t8k"
  local data_dir="$INSTALL_DIR/t8k-go-server"
  echo -e "${BLUE}Starting TractStack quick installation...${RESET}"
  echo -e "Install directory: ${WHITE}$INSTALL_DIR${RESET}"
  if [[ -d "$INSTALL_DIR" ]]; then
    echo -e "${RED}❌ Directory $INSTALL_DIR already exists!${RESET}"
    exit 1
  fi
  if [[ -n "$FRONTEND_PACKAGE_FILE" ]] && [[ ! -f "$FRONTEND_PACKAGE_FILE" ]]; then
    echo -e "${RED}❌ This is a testing build of the installer: it installs the frontend from ${FRONTEND_PACKAGE_FILE}, which is not there.${RESET}"
    exit 1
  fi

  mkdir -p "$INSTALL_DIR/src"
  cd "$INSTALL_DIR/src"
  echo -e "${BLUE}Cloning and building Go backend...${RESET}"
  git clone --branch "$GO_REPO_BRANCH" https://github.com/AtRiskMedia/tractstack-go.git
  cd tractstack-go

  # Check if we're running in the non-interactive mode used by Docker.
  # If so, create a container-friendly .env file.
  if [[ "${NON_INTERACTIVE}" == true ]]; then
    echo -e "${BLUE}Creating Docker-specific Go backend configuration...${RESET}"
    tee .env >/dev/null <<EOF
GO_BACKEND_PATH=${data_dir}/
PORT=8080
BIND_ADDRESS=0.0.0.0
GIN_MODE=release
EOF
  # Otherwise, use the standard configuration for local development.
  else
    echo "GO_BACKEND_PATH=${data_dir}/" >.env
  fi

  echo -e "${BLUE}Building Go backend with embedded FTS5 support...${RESET}"
  go build -tags "sqlite_fts5" -o tractstack-go ./cmd/tractstack-go

  # The scaffolder creates the Astro project in the empty folder, from the settings
  # written first. Nothing is asked, so no terminal is needed.
  echo -e "${BLUE}Creating the Astro project and installing TractStack...${RESET}"
  mkdir -p "$INSTALL_DIR/src/my-tractstack"
  cd "$INSTALL_DIR/src/my-tractstack"
  echo "PRIVATE_GO_BACKEND_PATH=${data_dir}/" >.env
  echo "PUBLIC_GO_BACKEND=http://localhost:8080" >>.env
  echo "PUBLIC_TENANTID=default" >>.env
  echo "PUBLIC_ENABLE_MULTI_TENANT=false" >>.env
  # astro-tractstack is exempt from pnpm's wait for new releases (a day, from pnpm 11
  # on): without that, on the day of a release pnpm runs the scaffolder of the release
  # before it. pnpm reads this where the scaffolder is started.
  printf 'minimumReleaseAgeExclude:\n  - astro-tractstack\n' >pnpm-workspace.yaml

  local package_file=""
  if [[ -n "$FRONTEND_PACKAGE_FILE" ]]; then
    package_file="$INSTALL_DIR/src/astro-tractstack.tgz"
    cp "$FRONTEND_PACKAGE_FILE" "$package_file"
  fi
  bash -c "$(scaffolder_command "$package_file")"

  echo -e "${BLUE}Building Astro project for whitelist extraction...${RESET}"
  pnpm build

  # Ensure config directory exists
  mkdir -p "${data_dir}/config/default"
  echo -e "${BLUE}Extracting Tailwind whitelist...${RESET}"
  # Extract whitelist from built assets
  python3 "$INSTALL_DIR/src/tractstack-go/pkg/scripts/extractTailwindWhitelist.py" \
    "$INSTALL_DIR/src/my-tractstack/dist" \
    "${data_dir}/config/default/tailwindWhitelist.json" \
    "$INSTALL_DIR/src/tractstack-go/internal/presentation/templates"

  echo -e "\n${GREEN}🎉 TractStack installation complete!${RESET}\n"
  echo -e "${WHITE}To start your TractStack site:${RESET}"
  echo -e "1. Start Go backend:   ${BLUE}cd $INSTALL_DIR/src/tractstack-go && ./tractstack-go${RESET}"
  echo -e "2. Start dev server:   ${BLUE}cd $INSTALL_DIR/src/my-tractstack && pnpm dev${RESET}"
  echo -e "\nYour site will be at: ${BLUE}http://localhost:4321${RESET}\n"
}

# Production install orchestration
production_install() {
  echo -e "${BLUE}Starting TractStack production installation...${RESET}"
  if [[ "${INSTALL_TYPE}" == "prod" || "${INSTALL_TYPE}" == "multi" ]]; then
    SITE_ID="default"
  fi
  echo -e "Type: ${WHITE}${INSTALL_TYPE}${RESET}, Domain: ${WHITE}${DOMAIN}${RESET}"
  echo -e "Site ID: ${WHITE}${SITE_ID}${RESET}"

  prepare_debian_server
  preflight_production

  create_t8k_user
  setup_t8k_environment
  check_service_user_tools
  setup_directories

  setup_ssl_certificates

  allocate_ports

  deploy_go_backend
  deploy_astro_frontend

  configure_nginx
  configure_systemd_services
  extract_initial_whitelist

  check_site_answers

  echo -e "\n${GREEN}🎉 TractStack production installation complete!${RESET}\n"
  echo -e "${WHITE}Your site is available at:${RESET}"
  echo -e "   ${BLUE}https://${DOMAIN}${RESET} (Production domain)"
  local redirect_name
  for redirect_name in "${REDIRECT_DOMAINS[@]}"; do
    echo -e "   ${BLUE}https://${redirect_name}${RESET} (redirects to the production domain)"
  done
  echo -e "   ${BLUE}https://${DOMAIN}:${ALLOCATED_GO_PORT}${RESET} (Go backend API)"
  echo -e "   ${BLUE}http://localhost:${ALLOCATED_ASTRO_PORT}${RESET} (Direct Astro access, on this host only)"
  echo -e "${WHITE}Ports that must stay open to visitors:${RESET} 80, 443 and ${ALLOCATED_GO_PORT} (browsers call the Go backend on it)."
  print_setup_code
}

# The site has no admin yet. The code below is what proves it is the installer's owner
# who creates one; the backend accepts it once.
print_setup_code() {
  if [[ -z "$SETUP_CODE" ]]; then
    return 0
  fi
  echo
  echo -e "${WHITE}Setup code:${RESET} ${GREEN}${SETUP_CODE}${RESET}"
  echo -e "  Open ${BLUE}https://${DOMAIN}/storykeep/init${RESET} and enter it to create the admin account."
  echo "  It works once. It is also SETUP_CODE in /home/t8k/sites/${SITE_ID}/src/tractstack-go/.env"
  if [[ "${INSTALL_TYPE}" == "multi" ]]; then
    echo "  When you set up tenant 'default' through the API, send it as \"setupCode\" in the request body."
  fi
}

# Fetches one address until it answers as wanted, for up to a minute. $1 is what is
# asked, for the report; $2 the address; $3 a pattern the HTTP status must match; the
# rest goes to curl.
wait_for_answer() {
  local what="$1" url="$2" want="$3"
  shift 3
  local try answer status="" redirect="" refused=false
  for ((try = 1; try <= 12; try++)); do
    answer=$(curl -s -o /dev/null -w '%{http_code} %{redirect_url}' --connect-timeout 3 --max-time 5 "$@" "$url" || true)
    status="${answer%% *}"
    redirect=""
    if [[ "$answer" == *" "* ]]; then
      redirect="${answer#* }"
    fi
    if [[ "$status" =~ $want ]]; then
      # REFUSED_REDIRECT, when the caller sets it, is where an answer must not send the
      # visitor.
      if [[ -n "${REFUSED_REDIRECT:-}" && "$redirect" =~ $REFUSED_REDIRECT ]]; then
        refused=true
      else
        echo -e "${GREEN}✅ ${what} answers at ${url} (HTTP ${status}).${RESET}"
        return 0
      fi
    else
      refused=false
    fi
    if ((try < 12)); then
      sleep 5
    fi
  done
  if [[ "$refused" == true ]]; then
    echo -e "${RED}❌ ${what} answers at ${url}, but only by sending the visitor to ${redirect}.${RESET}"
  else
    echo -e "${RED}❌ ${what} does not answer at ${url} (last HTTP status: ${status:-none}).${RESET}"
  fi
  return 1
}

# The install is not complete until the site answers: the Go backend's /health on its
# own port, and the site itself through nginx. Both are asked through the domain, with
# its certificate verified. A standby is installed with the live site's domain, which
# points at the live server, so there the same requests are sent to this machine.
check_site_answers() {
  echo -e "${BLUE}Checking that the site answers (up to a minute each)...${RESET}"
  local go_extra=() site_extra=() failed=false

  if [[ "$STANDBY" == true ]]; then
    echo "Standby install: asking this machine itself, under the name ${DOMAIN}."
    go_extra=(--resolve "${DOMAIN}:${ALLOCATED_GO_PORT}:127.0.0.1")
    site_extra=(--resolve "${DOMAIN}:443:127.0.0.1")
  fi

  # /health is the Go backend's liveness route. The site must give any answer of its
  # own: a status of 500 or more is nginx or Astro failing.
  wait_for_answer "The Go backend" "https://${DOMAIN}:${ALLOCATED_GO_PORT}/health" '^200$' "${go_extra[@]}" || failed=true

  # The frontend asks the Go backend before it shows any page, and sends the visitor to
  # its maintenance page when the backend does not answer it: a new site that works
  # sends the visitor to the first-run form. So a redirect to /maint is the frontend
  # failing to reach the backend. A standby's frontend asks the backend under the
  # domain's name, which is the live server, so there the redirect says nothing about
  # this machine and is not looked at.
  local refused_redirect='/maint([?#]|$)'
  if [[ "$STANDBY" == true ]]; then
    refused_redirect=""
  fi
  local site_ok=true
  REFUSED_REDIRECT="$refused_redirect" wait_for_answer "The site" "https://${DOMAIN}/" '^[1-4][0-9][0-9]$' "${site_extra[@]}" || site_ok=false
  if [[ "$site_ok" == false ]]; then
    failed=true
    echo "If the site sends visitors to /maint, its frontend cannot reach the Go backend: see PUBLIC_GO_BACKEND in /home/t8k/sites/${SITE_ID}/src/my-tractstack/.env."
  fi

  # Each redirect domain, asked on this machine, sends the visitor to the domain.
  local name fault try
  for name in "${REDIRECT_DOMAINS[@]}"; do
    fault=""
    for ((try = 1; try <= 3; try++)); do
      if fault=$(redirect_answers "$name" "$DOMAIN" --resolve "${name}:443:127.0.0.1"); then
        fault=""
        break
      fi
      sleep 2
    done
    if [[ -z "$fault" ]]; then
      echo -e "${GREEN}✅ ${name} redirects to https://${DOMAIN}.${RESET}"
    else
      echo -e "${RED}❌ ${fault}${RESET}"
      failed=true
    fi
  done

  if [[ "$failed" == true ]]; then
    echo -e "${RED}❌ The install finished its steps, but the site does not answer.${RESET}"
    echo "Look at: sudo journalctl -u tractstack-go@${SITE_ID} -n 50, and sudo journalctl -u tractstack-astro@${SITE_ID} -n 50"
    echo "Ports 80, 443 and ${ALLOCATED_GO_PORT} must be open to this host."
    exit 1
  fi
}

# The version of the go on the PATH, as 1.26.10. Empty when there is none.
installed_go_version() {
  go version 2>/dev/null | grep -o 'go[0-9][.0-9]*' | head -1 | sed 's/go//' || true
}

# The version of the node on the PATH, as 22.23.4. Empty when there is none.
installed_node_version() {
  node --version 2>/dev/null | sed 's/^v//' || true
}

# True when version $1 is at least version $2. Up to three numeric parts are compared.
version_at_least() {
  local -a have need
  IFS=. read -r -a have <<<"$1"
  IFS=. read -r -a need <<<"$2"
  local i h n
  for i in 0 1 2; do
    h="${have[i]:-0}"
    n="${need[i]:-0}"
    h="${h//[!0-9]/}"
    n="${n//[!0-9]/}"
    h=$((10#${h:-0}))
    n=$((10#${n:-0}))
    if ((h > n)); then
      return 0
    fi
    if ((h < n)); then
      return 1
    fi
  done
  return 0
}

# More robust go version check
check_go_version() {
  local full_version
  full_version=$(installed_go_version)
  if [[ -z "$full_version" ]]; then
    echo -e "${RED}❌ Could not determine Go version. Is it in your PATH?${RESET}"
    return 1
  fi

  if ! version_at_least "$full_version" "$REQUIRED_GO_VERSION"; then
    echo -e "${RED}❌ Go version $full_version found, but TractStack requires Go ${REQUIRED_GO_VERSION} or newer${RESET}"
    return 1
  fi
  echo -e "${GREEN}✅ Go $full_version found${RESET}"
  return 0
}

# ---------------------------------------------------------------------------------
# Preflight for a production install. Nothing below changes the host: every check that
# can be made up front is made here, before the t8k user or any folder is created, and
# every failure found is reported in one run.
# ---------------------------------------------------------------------------------

# Records one failure. $1 is the message; $2, when given, is the name
# show_install_instructions knows the missing thing by.
preflight_fail() {
  PREFLIGHT_FAILURES+=("$1")
  PREFLIGHT_HINTS+=("${2:-}")
}

# Production installs are for Debian. Debian goes on; Ubuntu and any system that
# declares itself Debian-like go on with one line; everything else is refused.
preflight_os() {
  local os_id="" os_like=""
  if [[ -f "$OS_RELEASE_FILE" ]]; then
    os_id=$(. "$OS_RELEASE_FILE" && echo "${ID:-}") || true
    os_like=$(. "$OS_RELEASE_FILE" && echo "${ID_LIKE:-}") || true
  fi
  if [[ "$os_id" == "debian" ]]; then
    return 0
  fi
  if [[ "$os_id" == "ubuntu" ]] || [[ " ${os_like} " == *" debian "* ]]; then
    echo "Note: This installer has been tested and designed for Debian."
    return 0
  fi
  preflight_fail "This system is not Debian (${os_id:-unknown}). Production installs run on Debian only; a quick install (--quick) works on any system."
}

# The tools a production install needs, as the installing user sees them. The same
# tools are checked again for the t8k user by check_service_user_tools.
preflight_tools() {
  local version

  if ! command -v go &>/dev/null; then
    preflight_fail "Go is not installed (Go ${REQUIRED_GO_VERSION} or newer is needed)"
  else
    version=$(installed_go_version)
    if [[ -z "$version" ]]; then
      preflight_fail "Could not determine the Go version (Go ${REQUIRED_GO_VERSION} or newer is needed)"
    elif ! version_at_least "$version" "$REQUIRED_GO_VERSION"; then
      preflight_fail "Go ${version} found, but Go ${REQUIRED_GO_VERSION} or newer is needed"
    fi
  fi

  if ! command -v cc &>/dev/null && ! command -v gcc &>/dev/null; then
    preflight_fail "No C compiler (cc or gcc): the Go build needs one" "build-essential"
  fi

  if ! command -v node &>/dev/null; then
    preflight_fail "Node.js is not installed (Node ${REQUIRED_NODE_VERSION} or newer is needed)"
  else
    version=$(installed_node_version)
    if [[ -z "$version" ]]; then
      preflight_fail "Could not determine the Node.js version (Node ${REQUIRED_NODE_VERSION} or newer is needed)"
    elif ! version_at_least "$version" "$REQUIRED_NODE_VERSION"; then
      preflight_fail "Node ${version} found, but Node ${REQUIRED_NODE_VERSION} or newer is needed"
    fi
  fi

  if ! command -v git &>/dev/null; then preflight_fail "Git is not installed" "git"; fi
  if ! command -v npm &>/dev/null; then preflight_fail "npm is not installed"; fi
  if ! command -v pnpm &>/dev/null; then preflight_fail "pnpm is not installed" "pnpm"; fi
  if ! command -v curl &>/dev/null; then preflight_fail "curl is not installed" "curl"; fi
  if ! command -v tar &>/dev/null; then preflight_fail "tar is not installed" "tar"; fi
  if ! command -v openssl &>/dev/null; then
    preflight_fail "openssl is not installed: acme.sh needs it to make keys" "openssl"
  fi
  if ! command -v crontab &>/dev/null; then
    preflight_fail "crontab is not installed: acme.sh, which gets and renews the certificate, needs cron" "cron"
  fi
  if ! command -v dig &>/dev/null; then
    preflight_fail "dig is not installed: it reads the DNS record of a name whose certificate is answered at this server's challenge domain" "bind9-dnsutils"
  fi
  if ! command -v python3 &>/dev/null; then
    preflight_fail "python3 is not installed" "python3"
  elif ! python3 -c "import bs4" &>/dev/null; then
    preflight_fail "The python3 module bs4 is not installed" "python3-bs4"
  fi
  if ! [[ -x "$NGINX_BINARY" ]]; then preflight_fail "nginx is not installed" "nginx"; fi
  if ! command -v systemctl &>/dev/null; then
    preflight_fail "systemd is not available" "systemd"
  else
    # Each site runs in a box that needs PrivatePIDs=, which systemd has from 257.
    version=$(systemctl --version 2>/dev/null | head -1 | grep -o '[0-9][0-9]*' | head -1 || true)
    if [[ -z "$version" ]] || ((version < REQUIRED_SYSTEMD_VERSION)); then
      preflight_fail "systemd ${version:-of an unknown version} found, but ${REQUIRED_SYSTEMD_VERSION} or newer is needed (Debian 13 has it)"
    fi
  fi

  # A site's servers and builds see nothing under /home, /root or /run/user, so the
  # tools they run must live elsewhere.
  local tool where
  for tool in node pnpm python3; do
    where=$(command -v "$tool" 2>/dev/null || true)
    if [[ -z "$where" ]]; then
      continue
    fi
    where=$(readlink -f "$where" 2>/dev/null || echo "$where")
    case "$where" in
    /home/* | /root/* | /run/user/*)
      preflight_fail "${tool} is at ${where}, inside a home folder, where a site's servers and builds cannot see it. Install it system-wide (under /usr or /usr/local)"
      ;;
    esac
  done
}

# The installer never installs over an existing site. /home/t8k is closed to the
# installing user, so the test goes through sudo.
preflight_existing_site() {
  PREFLIGHT_SITE_EXISTS=false
  if sudo test -d "/home/t8k/sites/${SITE_ID}"; then
    PREFLIGHT_SITE_EXISTS=true
    preflight_fail "Site '${SITE_ID}' already exists at /home/t8k/sites/${SITE_ID}/. The installer never installs over an existing site. Remove it with the command below, then run the installer again:"$'\n'"      sudo ${SCRIPTS_DIR}/t8k-uninstall.sh site ${SITE_ID}"
  fi

  # A prod or multi install made before every install moved to sites/<site> lives in
  # /home/t8k itself, and its nginx site has the same name as site default's.
  if [[ "${SITE_ID}" == "default" ]] && sudo test -d "/home/t8k/t8k-go-server"; then
    preflight_fail "An older prod or multi install exists in /home/t8k. Remove it before installing site 'default'."
  fi
}

# A Cloudflare file the certificate step can use: it holds an API token. The account id
# line is optional.
cloudflare_secrets_usable() {
  sudo test -f "$CLOUDFLARE_SECRETS_FILE" &&
    sudo grep -Eq '^[[:space:]]*dns_cloudflare_api_token[[:space:]]*=[[:space:]]*[^[:space:]]' "$CLOUDFLARE_SECRETS_FILE"
}

# The install can get a certificate: root's store already holds one for the domain, or
# the Cloudflare file is usable.
preflight_certificate() {
  if certificate_is_held; then
    return 0
  fi
  if cloudflare_secrets_usable; then
    return 0
  fi
  preflight_fail "No certificate is held for ${DOMAIN} and ${CLOUDFLARE_SECRETS_FILE} holds no Cloudflare API token. Create that file with this line:"$'\n'"      dns_cloudflare_api_token = <your Cloudflare API token>"
}

# The names of the install can be had: the redirect domains break no rule, and when a
# certificate has to be ordered, the challenge of each name can be answered and each
# redirect domain points at this server. A standby's names point at the live server, so
# there the last is not asked.
preflight_names() {
  local kind=single fault name
  if [[ "${INSTALL_TYPE}" == "multi" ]]; then
    kind=multi
  fi
  fault=$(redirect_names_fault "$SITE_ID" "$DOMAIN" "$kind" "${REDIRECT_DOMAINS[@]}")
  if [[ -n "$fault" ]]; then
    preflight_fail "--redirect-domain: ${fault}"
    return 0
  fi
  if certificate_is_held || ! cloudflare_secrets_usable; then
    return 0
  fi
  # The challenge of each name can be answered: in the name's own zone, or, for a name
  # whose DNS is elsewhere, at this server's challenge domain through the name's record.
  local word
  for name in "$DOMAIN" "${REDIRECT_DOMAINS[@]}"; do
    word=$(name_challenge "$name")
    if [[ "$word" == missing* ]]; then
      preflight_fail "No certificate can be issued for ${name}: ${word#missing }"
    fi
  done
  if [[ "$STANDBY" != true ]]; then
    for name in "${REDIRECT_DOMAINS[@]}"; do
      if ! fault=$(name_points_here "$name" "$DOMAIN"); then
        preflight_fail "--redirect-domain ${name}: ${fault}"
      fi
    done
  fi
}

# The addresses a name resolves to, one per line as "v4 <address>", "v6 <address>" or
# "loopback <address>". Fails when the name does not resolve.
resolve_name() {
  python3 - "$1" <<'RESOLVE_PY'
import ipaddress
import socket
import sys

try:
    infos = socket.getaddrinfo(sys.argv[1], None, type=socket.SOCK_STREAM)
except OSError:
    sys.exit(1)
seen = set()
for family, _, _, _, sockaddr in infos:
    address = sockaddr[0].split("%")[0]
    if address in seen:
        continue
    seen.add(address)
    kind = "v6" if family == socket.AF_INET6 else "v4"
    if ipaddress.ip_address(address).is_loopback:
        kind = "loopback"
    print(kind, address)
RESOLVE_PY
}

# The reachability probe's listener: serves one random string over plain HTTP on port
# $1, at the path of that string, on IPv4 and IPv6. Its first line of output is
# "listening <string> <pid>", "in-use" when the port is taken, or "failed <reason>".
# It ends itself after three minutes if nothing kills it first.
probe_listener() {
  python3 - "$1" <<'PROBE_PY'
import errno
import http.server
import os
import secrets
import signal
import socket
import socketserver
import sys

port = int(sys.argv[1])
token = secrets.token_hex(16)


class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path != "/" + token:
            self.send_error(404)
            return
        body = token.encode()
        self.send_response(200)
        self.send_header("Content-Type", "text/plain")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *args):
        pass


class Server(socketserver.ThreadingMixIn, socketserver.TCPServer):
    allow_reuse_address = True
    daemon_threads = True


class DualStackServer(Server):
    address_family = socket.AF_INET6

    def server_bind(self):
        self.socket.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 0)
        super().server_bind()


def listen():
    try:
        return DualStackServer(("::", port), Handler)
    except OSError as err:
        if err.errno == errno.EADDRINUSE:
            raise
    return Server(("0.0.0.0", port), Handler)


signal.alarm(180)
try:
    server = listen()
except OSError as err:
    if err.errno == errno.EADDRINUSE:
        print("in-use", flush=True)
    else:
        print("failed " + str(err), flush=True)
    sys.exit(1)
print("listening", token, os.getpid(), flush=True)
server.serve_forever()
PROBE_PY
}

# Fetches the probe's string through one name: over IPv4, and over IPv6 when the name
# has an IPv6 record. $1 is the name, $2 the port, $3 the string.
probe_name() {
  local name="$1" port="$2" token="$3"
  local addresses kind address got has_v6=false
  local advice="Point ${name} at this server and open port ${port} (the Go port) to it."

  if ! addresses=$(resolve_name "$name") || [[ -z "$addresses" ]]; then
    preflight_fail "${name} does not resolve to an address. ${advice}"
    return 0
  fi
  while read -r kind address; do
    case "$kind" in
    loopback)
      preflight_fail "${name} resolves to the loopback address ${address}, so a fetch through it never leaves this host. ${advice}"
      return 0
      ;;
    v6)
      has_v6=true
      ;;
    esac
  done <<<"$addresses"

  got=$(curl -4 -s --connect-timeout 5 --max-time 10 "http://${name}:${port}/${token}" || true)
  if [[ "$got" != "$token" ]]; then
    preflight_fail "${name} does not reach this host on port ${port} over IPv4. ${advice}"
  fi
  if [[ "$has_v6" == true ]]; then
    got=$(curl -6 -s --connect-timeout 5 --max-time 10 "http://${name}:${port}/${token}" || true)
    if [[ "$got" != "$token" ]]; then
      preflight_fail "${name} has an IPv6 record and does not reach this host on port ${port} over IPv6. ${advice}"
    fi
  fi
}

# The reachability probe: the domain reaches this host on the site's Go port. A
# temporary listener on that port serves a random string and the string is fetched
# through the domain. A multi-tenant install also fetches it through one made-up
# subdomain, which proves the wildcard record. www.<domain> is never checked.
preflight_probe() {
  local port="$ALLOCATED_GO_PORT"
  local probe_fd status="" state token="" pid="" name
  local names=("$DOMAIN")

  exec {probe_fd}< <(probe_listener "$port")
  IFS= read -r -t 15 -u "$probe_fd" status || true
  read -r state token pid <<<"$status" || true

  if [[ "$state" == "listening" ]] && [[ -n "$token" ]]; then
    if [[ "${INSTALL_TYPE}" == "multi" ]]; then
      names+=("t8k-probe-${token:0:8}.${DOMAIN}")
    fi
    for name in "${names[@]}"; do
      probe_name "$name" "$port" "$token"
    done
  elif [[ "$state" == "in-use" ]]; then
    preflight_fail "Port ${port}, the Go port for site '${SITE_ID}', is in use on this host, so the check that ${DOMAIN} reaches it could not run."
  else
    preflight_fail "The check that ${DOMAIN} reaches this host on port ${port} could not start its listener${status:+ (${status})}."
  fi

  if [[ "$pid" =~ ^[0-9]+$ ]] && ((pid > 1)); then
    kill "$pid" 2>/dev/null || true
  fi
  exec {probe_fd}<&-
}

# Ask one question at the terminal (the installer's own input may be a pipe) and print
# the answer; no terminal is no answer.
ask_at_terminal() {
  local line=""
  read -r -p "$1" line </dev/tty || true
  echo "$line"
}

prepare_failed() {
  echo -e "${RED}❌ Preparing this server stopped: $1${RESET}"
  echo "What was installed before that stays. No site was created. Fix the cause and run the installer again."
  exit 1
}

# A clean Debian 13 has none of the tools a production install needs, and its own Go
# and Node.js packages are too old. This installs what is missing, system-wide, and
# leaves alone every tool the server already has in a new enough version: Debian's
# packages for what Debian carries, Go REQUIRED_GO_VERSION from go.dev into
# /usr/local/go, Node.js from NodeSource's packages, pnpm with npm. It says what it
# will install and installs only after a yes typed at the terminal; with
# --non-interactive it installs nothing. The preflight that follows is still the judge
# of whether the server is ready. On any other system this does
# nothing, and the preflight reports what is missing. A quick install is prepared the
# same way, without openssl, cron, dig and nginx; its own check of the tools follows.
prepare_debian_server() {
  local os_id="" os_version=""
  if [[ -f "$OS_RELEASE_FILE" ]]; then
    os_id=$(. "$OS_RELEASE_FILE" && echo "${ID:-}") || true
    os_version=$(. "$OS_RELEASE_FILE" && echo "${VERSION_ID:-}") || true
  fi
  if [[ "$os_id" != "debian" || "${os_version%%.*}" != "13" ]]; then
    return 0
  fi

  # A quick install serves nothing to the outside and gets no certificate: it needs no
  # openssl, cron, dig or nginx.
  local quick=false
  if [[ "${INSTALL_TYPE:-}" == "quick" ]]; then
    quick=true
  fi

  local packages=() need_go=false need_node=false need_pnpm=false version
  if ! command -v go &>/dev/null; then
    need_go=true
  else
    version=$(installed_go_version)
    if [[ -z "$version" ]] || ! version_at_least "$version" "$REQUIRED_GO_VERSION"; then
      need_go=true
    fi
  fi
  if ! command -v node &>/dev/null; then
    need_node=true
  else
    version=$(installed_node_version)
    if [[ -z "$version" ]] || ! version_at_least "$version" "$REQUIRED_NODE_VERSION"; then
      need_node=true
    fi
  fi
  command -v pnpm &>/dev/null || need_pnpm=true

  # A production install needs curl and tar itself. A quick install does not: there
  # they are installed only to fetch and unpack Go or Node.js.
  command -v git &>/dev/null || packages+=(git)
  if [[ "$quick" == false || "$need_go" == true || "$need_node" == true ]]; then
    command -v curl &>/dev/null || packages+=(curl ca-certificates)
    command -v tar &>/dev/null || packages+=(tar)
  fi
  if [[ "$quick" == false ]]; then
    command -v openssl &>/dev/null || packages+=(openssl)
    command -v crontab &>/dev/null || packages+=(cron)
    command -v dig &>/dev/null || packages+=(bind9-dnsutils)
  fi
  if ! command -v cc &>/dev/null && ! command -v gcc &>/dev/null; then
    packages+=(build-essential)
  fi
  if ! command -v python3 &>/dev/null; then
    packages+=(python3 python3-bs4)
  elif ! python3 -c "import bs4" &>/dev/null; then
    packages+=(python3-bs4)
  fi
  if [[ "$quick" == false ]]; then
    [[ -x "$NGINX_BINARY" ]] || packages+=(nginx)
  fi

  if [[ ${#packages[@]} -eq 0 && "$need_go" == false && "$need_node" == false && "$need_pnpm" == false ]]; then
    return 0
  fi

  local arch=""
  if [[ "$need_go" == true ]]; then
    arch=$(dpkg --print-architecture 2>/dev/null || true)
  fi

  echo -e "${BLUE}This server lacks some of what the install needs. The installer can install it:${RESET}"
  if [[ ${#packages[@]} -gt 0 ]]; then
    echo "  - Debian packages: ${packages[*]}"
  fi
  if [[ "$need_go" == true ]]; then
    echo "  - Go ${REQUIRED_GO_VERSION}, from https://go.dev/dl/, into /usr/local/go (replacing a Go that is there), with go and gofmt linked in /usr/local/bin"
  fi
  if [[ "$need_node" == true ]]; then
    echo "  - Node.js ${NODE_INSTALL_LINE}, from NodeSource's packages (deb.nodesource.com, added to this server's package sources)"
  fi
  if [[ "$need_pnpm" == true ]]; then
    echo "  - pnpm, the latest release, with npm install -g"
  fi

  # Nothing is ever installed without a yes typed at the terminal.
  if [[ "${NON_INTERACTIVE}" == true ]]; then
    echo "With --non-interactive the installer installs none of it. Run it without --non-interactive to be asked, or install it yourself."
    return 0
  fi
  # A production install has already made sure of sudo; a quick install uses it for
  # nothing else.
  if [[ "$quick" == true ]] && ! sudo -v 2>/dev/null; then
    echo "Installing it needs sudo, which $(whoami) does not have here. Install it yourself, or run the installer as a user with sudo."
    return 0
  fi
  local answer=""
  answer=$(ask_at_terminal "Install these now? [y/N]: ")
  if [[ ! "$answer" =~ ^[Yy]([Ee][Ss])?$ ]]; then
    echo "Nothing was installed."
    return 0
  fi

  if [[ "$need_go" == true && "$arch" != "amd64" && "$arch" != "arm64" ]]; then
    prepare_failed "this installer knows no Go download for the architecture '${arch:-unknown}'. Install Go ${REQUIRED_GO_VERSION} or newer by hand"
  fi

  PREPARED_SERVER=true
  local work
  work=$(mktemp -d)

  if [[ ${#packages[@]} -gt 0 ]]; then
    echo -e "${BLUE}Installing Debian packages...${RESET}"
    sudo apt-get update || prepare_failed "apt-get update failed"
    sudo env DEBIAN_FRONTEND=noninteractive apt-get install -y "${packages[@]}" ||
      prepare_failed "apt-get could not install: ${packages[*]}"
  fi

  if [[ "$need_go" == true ]]; then
    echo -e "${BLUE}Installing Go ${REQUIRED_GO_VERSION}...${RESET}"
    curl -fsSL -o "$work/go.tar.gz" "https://go.dev/dl/go${REQUIRED_GO_VERSION}.linux-${arch}.tar.gz" ||
      prepare_failed "Go ${REQUIRED_GO_VERSION} could not be downloaded from go.dev"
    # go.dev: never unpack over an existing /usr/local/go.
    sudo rm -rf /usr/local/go || prepare_failed "the Go in /usr/local/go could not be removed"
    sudo tar -C /usr/local -xzf "$work/go.tar.gz" || prepare_failed "Go could not be unpacked into /usr/local"
    sudo ln -sf /usr/local/go/bin/go /usr/local/go/bin/gofmt /usr/local/bin/ ||
      prepare_failed "go could not be linked into /usr/local/bin"
  fi

  if [[ "$need_node" == true ]]; then
    echo -e "${BLUE}Installing Node.js ${NODE_INSTALL_LINE}...${RESET}"
    curl -fsSL -o "$work/nodesource.sh" "https://deb.nodesource.com/setup_${NODE_INSTALL_LINE}.x" ||
      prepare_failed "NodeSource's set-up script could not be downloaded"
    sudo bash "$work/nodesource.sh" || prepare_failed "NodeSource's set-up script failed"
    sudo env DEBIAN_FRONTEND=noninteractive apt-get install -y nodejs || prepare_failed "apt-get could not install nodejs"
  fi

  if [[ "$need_pnpm" == true ]]; then
    echo -e "${BLUE}Installing pnpm...${RESET}"
    sudo npm install -g pnpm@latest || prepare_failed "npm could not install pnpm"
  fi

  rm -rf "$work"
  hash -r
  echo -e "${GREEN}✅ The missing tools are installed.${RESET}"
}

preflight_production() {
  echo -e "${BLUE}Checking this host before anything is changed...${RESET}"
  PREFLIGHT_FAILURES=()
  PREFLIGHT_HINTS=()

  preflight_os
  preflight_tools
  preflight_existing_site
  if [[ -n "$FRONTEND_PACKAGE_FILE" ]] && ! sudo test -f "$FRONTEND_PACKAGE_FILE"; then
    preflight_fail "This is a testing build of the installer: it installs the frontend from ${FRONTEND_PACKAGE_FILE}, which is not there."
  fi

  # --challenge names this server's challenge domain. It is checked here and written by
  # the certificate step: the preflight changes nothing. A server has one; certificates
  # rely on it for as long as they renew, so a second name is refused.
  if [[ -n "$CHALLENGE_DOMAIN" ]]; then
    local challenge_set challenge_fault=""
    challenge_set=$(CHALLENGE_DOMAIN="" server_challenge_domain)
    if [[ -n "$challenge_set" && "$challenge_set" != "$CHALLENGE_DOMAIN" ]]; then
      preflight_fail "This server's challenge domain is ${challenge_set} (${SERVER_ENV_FILE}), and --challenge names ${CHALLENGE_DOMAIN}. Leave --challenge out; to change the server's, see: sudo ${SCRIPTS_DIR}/t8k-domains.sh server"
      CHALLENGE_DOMAIN=""
    elif ! valid_hostname "$CHALLENGE_DOMAIN"; then
      preflight_fail "'${CHALLENGE_DOMAIN}' (--challenge) is not a hostname: lowercase letters, digits, '-' and '.' only."
      CHALLENGE_DOMAIN=""
    elif [[ -z "$challenge_set" ]] && cloudflare_secrets_usable; then
      challenge_fault=$(challenge_domain_fault "$CHALLENGE_DOMAIN")
      if [[ -n "$challenge_fault" ]]; then
        preflight_fail "--challenge: ${challenge_fault}"
        CHALLENGE_DOMAIN=""
      fi
    fi
  fi

  if ! valid_hostname "$DOMAIN"; then
    preflight_fail "'${DOMAIN}' is not a hostname: lowercase letters, digits, '-' and '.' only."
  else
    preflight_certificate
    preflight_names
    if [[ "$STANDBY" == true ]]; then
      echo "Standby install: the check that ${DOMAIN} reaches this host is skipped."
    elif [[ "$PREFLIGHT_SITE_EXISTS" == true ]] || ! command -v python3 &>/dev/null || ! command -v curl &>/dev/null; then
      echo "The check that ${DOMAIN} reaches this host was not run: see the failures below."
    else
      compute_ports
      preflight_probe
    fi
  fi

  if [[ ${#PREFLIGHT_FAILURES[@]} -gt 0 ]]; then
    echo -e "${RED}❌ This host is not ready for a production install (${#PREFLIGHT_FAILURES[@]} found):${RESET}"
    local i
    for i in "${!PREFLIGHT_FAILURES[@]}"; do
      printf '  - %s\n' "${PREFLIGHT_FAILURES[$i]}"
      if [[ -n "${PREFLIGHT_HINTS[$i]}" ]]; then
        show_install_instructions "${PREFLIGHT_HINTS[$i]}"
      fi
    done
    if [[ "${PREPARED_SERVER:-false}" == true ]]; then
      echo "No site was created. What the installer installed to prepare this server stays."
    else
      echo "Nothing was created or changed on this host."
    fi
    exit 1
  fi

  echo -e "${GREEN}✅ This host is ready for a production install.${RESET}"
}

# Every build runs as t8k in a login shell, so the tools must be found there too. A
# tool inside the installing user's home is on the PATH written to t8k's .profile, yet
# t8k cannot enter the folder. When this stops the run, only the t8k user, its .profile
# and the sudoers file exist, and none of them blocks the next run.
check_service_user_tools() {
  echo -e "${BLUE}Checking the build tools as the t8k user...${RESET}"
  local tool where
  local missing=()

  for tool in go node pnpm npm git python3; do
    if ! sudo -i -u t8k bash -c "command -v ${tool}" &>/dev/null; then
      where=$(command -v "$tool" 2>/dev/null || true)
      missing+=("${tool}: $(whoami) has it in ${where%/*}, and the t8k user cannot run it from there")
    fi
  done
  if ! sudo -u t8k python3 -c "import bs4" &>/dev/null; then
    missing+=("the python3 module bs4: the t8k user cannot import it (installed for $(whoami) only?)")
  fi

  if [[ ${#missing[@]} -gt 0 ]]; then
    echo -e "${RED}❌ The t8k user builds and runs every site and cannot use these:${RESET}"
    printf '  - %s\n' "${missing[@]}"
    echo "Install them where every user can reach them (not inside a home folder), then run the installer again."
    echo "So far only the t8k user, its .profile, /home/t8k/etc/t8k-build.env and /etc/sudoers.d/t8k-services exist; none of them blocks the next run."
    exit 1
  fi

  echo -e "${GREEN}✅ The t8k user finds every build tool.${RESET}"
}

# Function to extract initial tailwind whitelist
extract_initial_whitelist() {
  echo -e "${BLUE}Extracting Tailwind whitelist from built assets...${RESET}"

  local base_dir="/home/t8k/sites/${SITE_ID}"

  local astro_dist_dir="${base_dir}/src/my-tractstack/dist"
  local whitelist_output="${base_dir}/t8k-go-server/config/default/tailwindWhitelist.json"

  # Ensure config directory exists
  sudo -u t8k mkdir -p "${base_dir}/t8k-go-server/config/default"

  # Verify dist directory exists
  if ! sudo test -d "$astro_dist_dir"; then
    echo -e "${RED}⌘ Astro dist directory not found: $astro_dist_dir${RESET}"
    return 1
  fi

  # Run extraction as t8k user
  if sudo -u t8k python3 "${SCRIPTS_DIR}/extractTailwindWhitelist.py" "$astro_dist_dir" "$whitelist_output" "$base_dir/src/tractstack-go/internal/presentation/templates"; then
    echo -e "${GREEN}✅ Tailwind whitelist extracted successfully${RESET}"
  else
    echo -e "${RED}⌘ Failed to extract Tailwind whitelist${RESET}"
    return 1
  fi

  return 0
}

# Main execution logic
# Main execution logic
main() {
  # Self-download logic for curl | bash execution
  if [[ ! -t 0 ]] && [[ ! -f "$0" || "$0" == "bash" ]]; then
    # Create user-specific temp directory
    user_temp_dir="$HOME/.tmp"
    mkdir -p "$user_temp_dir"

    # Create temp script in user directory instead of /tmp
    temp_script=$(mktemp "$user_temp_dir/t8k-install.XXXXXX")

    # Download to user temp directory
    if ! curl -fsSL https://get.tractstack.com >"$temp_script"; then
      rm -f "$temp_script"
      echo -e "${RED}❌ Could not download the installer${RESET}"
      exit 1
    fi
    chmod +x "$temp_script"

    # An EXIT trap does not run across exec: the lock is removed here (the copy takes
    # its own), and the copy is told its name so that it deletes itself when it ends.
    rm -f "$LOCK_FILE"
    export T8K_INSTALL_TEMP_COPY="$temp_script"

    exec "$temp_script" "$@"
  fi

  show_header "$@"
  detect_os_and_package_manager

  if [[ "$(whoami)" == "t8k" ]]; then
    echo -e "${RED}❌ This installer cannot be run as the 't8k' service user.${RESET}"
    exit 1
  fi

  # Non-interactive / CLI mode
  if ! is_interactive "$@"; then
    parse_cli_args "$@"
    if [[ "${INSTALL_TYPE}" == "quick" ]]; then
      prepare_debian_server
      check_essential_prerequisites
      quick_install
    else
      if [[ "$(whoami)" == "root" ]] && [[ "${NON_INTERACTIVE}" != true ]]; then
        echo -e "${RED}❌ For safety, please run production installs as a regular user with sudo access, not as root.${RESET}"
        exit 1
      fi
      if ! has_sudo; then
        echo -e "${RED}❌ Sudo access is required for production installs.${RESET}"
        exit 1
      fi
      production_install
    fi
  # Interactive mode
  else
    if [[ "$(whoami)" == "root" ]]; then
      echo -e "${RED}❌ For safety, please run interactive installs as a regular user with sudo access, not as root.${RESET}"
      exit 1
    fi

    echo -e "${BLUE}Choose your installation goal:${RESET}"
    echo "1) Quick Install (for local development)"
    echo "2) Production Install (to set up a live server)"
    local choice prod_choice
    while true; do
      read -p "Enter choice [1-2]: " choice </dev/tty
      if [[ "$choice" == "1" ]] || [[ "$choice" == "2" ]]; then
        break
      fi
      echo -e "${RED}Invalid choice. Please try again.${RESET}"
    done

    case $choice in
    1)
      INSTALL_TYPE="quick"
      prepare_debian_server
      check_essential_prerequisites
      ask_examples
      quick_install
      ;;
    2)
      if ! has_sudo; then
        echo -e "${RED}❌ Sudo access is required for production installs.${RESET}"
        exit 1
      fi

      echo -e "${BLUE}Choose production installation type:${RESET}"
      echo "1) Production single-tenant"
      echo "2) Production multi-tenant"
      echo "3) Dedicated site"
      while true; do
        read -p "Enter choice [1-3]: " prod_choice </dev/tty
        if [[ "$prod_choice" =~ ^[123]$ ]]; then
          break
        fi
        echo -e "${RED}Invalid choice. Please try again.${RESET}"
      done

      case $prod_choice in
      1)
        INSTALL_TYPE="prod"
        ask_domain
        ;;
      2)
        INSTALL_TYPE="multi"
        ask_domain
        ;;
      3)
        INSTALL_TYPE="dedicated"
        ask_dedicated_info
        ;;
      esac

      ask_examples

      # Every check runs in production_install's preflight, once the domain is known.
      production_install
      ;;
    esac
  fi
}

# Run main function, passing all arguments to it
main "$@"
exit 0
