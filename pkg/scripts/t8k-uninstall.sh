#!/bin/bash

# TractStack v2 Uninstall Script
# Takes a site, or every site, out of service. Nothing is deleted: every file and folder
# that belonged to a site is moved to /home/t8k/removed/<site>-<time>/, where the sysop
# can look through it and delete it.
#
# Usage:
#   ./t8k-uninstall.sh site <site-id>    # Remove a site
#   ./t8k-uninstall.sh main              # Remove the prod or multi install (site default)
#   ./t8k-uninstall.sh tenant <id> ...   # Remove tenants of the multi install
#   ./t8k-uninstall.sh all               # Remove every site and the shared services
#   ./t8k-uninstall.sh --non-interactive # Run without prompts or ASCII art
#
# Removing a site also ends its certificate: its domain is taken off acme.sh's renewal
# list and the certificate files are moved aside with the site.
# "all" asks, at the end, whether to remove the t8k sudo rights and root's acme.sh.
# Root's acme.sh folder holds the Cloudflare token, so it is the one thing deleted and
# not moved aside.

set -euo pipefail

# Colors for output
GREEN='\033[32m'
BLUE='\033[34m'
YELLOW='\033[33m'
RED='\033[31m'
WHITE='\033[97m'
RESET='\033[0m'

# Global variables
NON_INTERACTIVE=false
UNINSTALL_TARGET=""
SITE_ID=""
# Tenants of the multi install, for the target "tenant".
TENANT_IDS=()

# Where everything lives. Tests point these at a temp directory.
T8K_HOME="${T8K_HOME:-/home/t8k}"
SYSTEMD_DIR="${SYSTEMD_DIR:-/etc/systemd/system}"
NGINX_DIR="${NGINX_DIR:-/etc/nginx}"
PORTS_CONFIG_FILE="$T8K_HOME/etc/t8k-ports.conf"
REMOVED_DIR="$T8K_HOME/removed"
# What the installer sets up for root.
ACME_HOME="${ACME_HOME:-/root/.acme.sh}"
CERT_STORE="${CERT_STORE:-/etc/t8k/certs}"
CERT_HOOK="${CERT_HOOK:-/etc/t8k/cert-hook.sh}"
SUDOERS_FILE="${SUDOERS_FILE:-/etc/sudoers.d/t8k-services}"
# Where a SaaS node keeps the script that removes the SaaS services.
SAAS_UNINSTALLER="$T8K_HOME/src/tractstack-saas/pkg/scripts/t8k-saas-uninstall.sh"
SCRIPTS_DIR="${SCRIPTS_DIR:-/usr/local/lib/t8k}"
RUN_STAMP=$(date +%Y%m%d-%H%M%S)

# Show TractStack ASCII art (only in interactive mode)
show_header() {
  if [[ "$NON_INTERACTIVE" == true ]]; then
    return
  fi

  echo -e "${RED}"
  echo ' ▄██▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄██▄▄▄▄▄▄▄██▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄ ▄▄▄'
  echo '  ██  ██ ██ ▀▀ ██ ██ ▀▀ ██ ██ ▀▀ ██ ▀▀ ██ ██ ▀▀ ██ ██'
  echo '  ██  ██▀█▄ ██▀██ ██ ▄▄ ██ ▀▀▀██ ██ ██▀██ ██ ▄▄ ██▀█▄'
  echo '  ██  ██ ██ ██▄██ ██▄██ ██ ██▄██ ██ ██▄██ ██▄██ ██ ██'
  echo '   ▀▀                   ▀▀       ▀▀             ▀▀ ▀▀▀'
  echo -e "${WHITE}"
  echo '  UNINSTALLER'
  echo -e "${RESET}"
  echo
}

# Basic logging function
log() {
  echo "[$(date '+%Y-%m-%d %H:%M:%S')] $*"
}

log_error() {
  echo "[$(date '+%Y-%m-%d %H:%M:%S')] ERROR: $*" >&2
}

# Check if running as root (required for production uninstalls)
check_root() {
  if [[ "$(whoami)" != "root" ]]; then
    echo -e "${RED}Production uninstalls must be run as root${RESET}"
    echo "Please run with: sudo $0 $*"
    exit 1
  fi
}

# A site id as the installer, Go and the concierge accept it.
valid_site_id() {
  [[ "$1" =~ ^[a-z0-9][a-z0-9-]{1,10}[a-z0-9]$ ]]
}

# Parse command line arguments
parse_args() {
  while [[ $# -gt 0 ]]; do
    case $1 in
    --non-interactive)
      NON_INTERACTIVE=true
      shift
      ;;
    main)
      UNINSTALL_TARGET="site"
      SITE_ID="default"
      shift
      ;;
    site)
      UNINSTALL_TARGET="site"
      if [[ -z "${2:-}" ]]; then
        echo -e "${RED}Site ID required after 'site'${RESET}"
        exit 1
      fi
      if ! valid_site_id "$2"; then
        echo -e "${RED}Not a site ID: $2${RESET}"
        exit 1
      fi
      SITE_ID="$2"
      shift 2
      ;;
    tenant)
      UNINSTALL_TARGET="tenant"
      shift
      while [[ $# -gt 0 && "$1" != --* ]]; do
        if ! valid_site_id "$1" || [[ "$1" == "default" ]]; then
          echo -e "${RED}Not a tenant that can be removed: $1${RESET}"
          exit 1
        fi
        TENANT_IDS+=("$1")
        shift
      done
      if [[ ${#TENANT_IDS[@]} -eq 0 ]]; then
        echo -e "${RED}Tenant IDs required after 'tenant'${RESET}"
        exit 1
      fi
      ;;
    all)
      UNINSTALL_TARGET="all"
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
}

# Show usage
show_usage() {
  echo "TractStack v2 Uninstaller"
  echo
  echo "Usage: $0 [TARGET] [OPTIONS]"
  echo
  echo "Targets:"
  echo "  site <site-id>            Remove a site"
  echo "  main                      Remove the prod or multi install (site default)"
  echo "  tenant <id> [<id> ...]    Remove tenants of the multi install. Every site of that"
  echo "                            install is away for some seconds, once for all of them"
  echo "  all                       Remove every site and the shared services"
  echo
  echo "Options:"
  echo "  --non-interactive         Run without prompts or ASCII art"
  echo "  --help, -h               Show this help message"
  echo
  echo "Nothing is deleted: a removed site's files are moved to ${REMOVED_DIR}/<site>-<time>/."
  echo
  echo "Examples:"
  echo "  $0 site mysite"
  echo "  $0 main"
  echo "  $0 all"
}

# Every site in the ports config, in its order.
read_installed_sites() {
  local sites=()

  if [[ ! -f "$PORTS_CONFIG_FILE" ]]; then
    echo "${sites[@]}"
    return
  fi

  local site_id port_pair
  while IFS="=" read -r site_id port_pair; do
    if [[ -n "$site_id" ]] && valid_site_id "$site_id"; then
      sites+=("$site_id")
    fi
  done <"$PORTS_CONFIG_FILE"

  echo "${sites[@]}"
}

# Interactive target selection
choose_uninstall_target() {
  local sites
  read -ra sites <<<"$(read_installed_sites)"

  if [[ ${#sites[@]} -eq 0 ]]; then
    echo -e "${YELLOW}No TractStack sites found${RESET}"
    echo -e "${BLUE}You can still choose:${RESET}"
    echo "*) all (take any remaining shared services out)"
    echo
    read -p "Enter choice: " choice

    case "$choice" in
    "*" | "all")
      UNINSTALL_TARGET="all"
      ;;
    *)
      echo "Nothing to uninstall"
      exit 0
      ;;
    esac
    return
  fi

  echo -e "${BLUE}Choose what to uninstall:${RESET}"
  local i
  for i in "${!sites[@]}"; do
    if [[ "${sites[$i]}" == "default" ]]; then
      echo "$((i + 1))) site: default (prod/multi)"
    else
      echo "$((i + 1))) site: ${sites[$i]}"
    fi
  done
  echo "*) all (every site and the shared services)"
  echo

  while true; do
    read -p "Enter choice: " choice
    if [[ "$choice" == "*" || "$choice" == "all" ]]; then
      UNINSTALL_TARGET="all"
      return
    fi
    if [[ "$choice" =~ ^[0-9]+$ ]] && ((choice >= 1 && choice <= ${#sites[@]})); then
      UNINSTALL_TARGET="site"
      SITE_ID="${sites[$((choice - 1))]}"
      return
    fi
    echo -e "${RED}Invalid choice${RESET}"
  done
}

confirm_uninstall() {
  local target_desc=""

  case "$UNINSTALL_TARGET" in
  "site")
    target_desc="site: $SITE_ID"
    ;;
  "tenant")
    target_desc="tenant ${TENANT_IDS[*]} of the multi install (all its sites are away for some seconds)"
    ;;
  "all")
    target_desc="every TractStack site and the shared services"
    if systemctl list-unit-files | grep -q "tractstack-saas.service"; then
      echo -e "${RED}ERROR: SaaS Orchestrator detected.${RESET}"
      echo -e "${YELLOW}You cannot run a full system uninstall while the SaaS infrastructure is present.${RESET}"
      echo -e "Please run: ${BLUE}sudo ${SAAS_UNINSTALLER}${RESET} first."
      exit 1
    fi
    ;;
  esac

  if [[ "$NON_INTERACTIVE" == true ]]; then
    return 0
  fi

  echo -e "${YELLOW}WARNING: This takes ${target_desc} out of service.${RESET}"
  echo "Its files are moved to ${REMOVED_DIR}/, not deleted."
  read -p "Are you sure? [y/N]: " confirm

  if [[ ! "$confirm" =~ ^[Yy] ]]; then
    echo "Uninstall cancelled"
    exit 0
  fi
}

# Move path (a file, folder or link) into dest_dir, keeping its name. Nothing is
# deleted; a path that does not exist is skipped.
move_aside() {
  local path="$1"
  local dest_dir="$2"

  if [[ ! -e "$path" && ! -L "$path" ]]; then
    return 0
  fi
  mkdir -p "$dest_dir"
  if [[ -e "$dest_dir/$(basename "$path")" || -L "$dest_dir/$(basename "$path")" ]]; then
    log_error "Not moving $path: $dest_dir already holds $(basename "$path")"
    return 1
  fi
  mv -- "$path" "$dest_dir/"
  log "Moved $path to $dest_dir/"
}

# Take the site's line out of the ports config. The config as it was is kept in run_dir.
update_ports_config() {
  local site="$1"
  local run_dir="$2"

  if [[ ! -f "$PORTS_CONFIG_FILE" ]]; then
    log "Ports config file not found, skipping port cleanup"
    return 0
  fi

  log "Removing port allocation for site: $site"
  mkdir -p "$run_dir"
  cp -p "$PORTS_CONFIG_FILE" "$run_dir/t8k-ports.conf"
  local temp_file="${PORTS_CONFIG_FILE}.tmp"
  grep -v "^${site}=" "$PORTS_CONFIG_FILE" >"$temp_file" || true
  mv "$temp_file" "$PORTS_CONFIG_FILE"
  chown t8k:t8k "$PORTS_CONFIG_FILE" 2>/dev/null || true
}

# Stop and disable the site's Go and Astro services, and a build of it that is running.
# The unit templates serve every site and are moved aside only when no site is left
# (remove_shared_services).
remove_systemd_service() {
  local site="$1"
  local run_dir="$2"
  local service_name

  for service_name in "tractstack-astro@${site}.service" "tractstack-go@${site}.service" "tractstack-build@${site}.service"; do
    log "Stopping and disabling $service_name"
    # Stopped whatever state it is in: a build that is running and a server between two
    # restarts are both "activating", not "active".
    systemctl stop "$service_name" 2>/dev/null || true
    if systemctl is-enabled --quiet "$service_name" 2>/dev/null; then
      systemctl disable "$service_name"
    fi
    move_aside "$SYSTEMD_DIR/${service_name}.d" "$run_dir/systemd"
  done
  systemctl daemon-reload
}

# Move the site's nginx config aside, then check and reload nginx.
remove_nginx_config() {
  local site="$1"
  local run_dir="$2"

  log "Removing nginx configuration for site: $site"
  move_aside "$NGINX_DIR/sites-enabled/t8k-${site}.conf" "$run_dir/nginx/sites-enabled"
  move_aside "$NGINX_DIR/sites-available/t8k-${site}.conf" "$run_dir/nginx/sites-available"
  # The file of the site's redirect domains, when it has any (t8k-domains.sh).
  move_aside "$NGINX_DIR/sites-enabled/t8k-${site}-redirects.conf" "$run_dir/nginx/sites-enabled"
  move_aside "$NGINX_DIR/sites-available/t8k-${site}-redirects.conf" "$run_dir/nginx/sites-available"
  # The file of each tenant of the site that has names of its own (t8k-domains.sh).
  local tenant_conf
  for tenant_conf in "$NGINX_DIR"/sites-enabled/t8k-"${site}"-tenant-*.conf; do
    [[ -e "$tenant_conf" || -L "$tenant_conf" ]] || continue
    move_aside "$tenant_conf" "$run_dir/nginx/sites-enabled"
  done
  for tenant_conf in "$NGINX_DIR"/sites-available/t8k-"${site}"-tenant-*.conf; do
    [[ -e "$tenant_conf" || -L "$tenant_conf" ]] || continue
    move_aside "$tenant_conf" "$run_dir/nginx/sites-available"
  done
  # What a promote that stopped half-way kept for the site (t8k-domains.sh), when there is any.
  move_aside "${T8K_DOMAINS_STATE:-/etc/t8k/domains}/${site}" "$run_dir/domains-state"

  if nginx -t 2>/dev/null; then
    systemctl reload nginx
    log "Nginx configuration reloaded"
  else
    log_error "Nginx configuration test failed after removing t8k-${site}.conf"
  fi
}

# The domain a site is installed for: T8K_DOMAIN in its site.env. A site installed
# before each site kept its own certificate has it in the certificate path of its Go
# .env. Empty when neither is there.
site_domain() {
  local site_env="$T8K_HOME/sites/$1/site.env"
  local env_file="$T8K_HOME/sites/$1/src/tractstack-go/.env"
  local domain=""
  if [[ -f "$site_env" ]]; then
    domain=$(sed -n 's/^T8K_DOMAIN=//p' "$site_env" | head -1)
  fi
  if [[ -z "$domain" ]] && [[ -f "$env_file" ]]; then
    domain=$(sed -n 's#^SSL_CERT_PATH=.*/letsencrypt/live/\([^/]*\)/fullchain\.pem$#\1#p' "$env_file" | head -1)
  fi
  echo "$domain"
}

# The name of a site's certificate in acme.sh and in root's store: T8K_CERT_NAME in its
# site.env. It is the site's domain, unless a redirect domain is the domain's parent
# (the installer's certificate_order). A site.env without the line is of a site installed
# before the line existed: its certificate is named for its domain.
site_cert_name() {
  local site_env="$T8K_HOME/sites/$1/site.env"
  local name=""
  if [[ -f "$site_env" ]]; then
    name=$(sed -n 's/^T8K_CERT_NAME=//p' "$site_env" | head -1)
  fi
  if [[ -z "$name" ]]; then
    name=$(site_domain "$1")
  fi
  echo "$name"
}

# acme.sh, as root runs it. acme.sh stops, with "It seems that you are using sudo", when
# it is started through sudo from a terminal by a user who is not root, and this script
# is started through sudo: so sudo's variables are cleared, as the installer clears them.
acme() {
  env -u SUDO_COMMAND -u SUDO_USER -u SUDO_UID -u SUDO_GID "$ACME_HOME/acme.sh" --home "$ACME_HOME" "$@"
}

# End a removed site's certificate: take its domain off acme.sh's renewal list, so it
# is not renewed for a site that is gone, and move root's copy aside. The site's own copy
# is in its folder and moves with it. Called before the site's folder is moved. Restoring the site means issuing a certificate again.
remove_site_certificate() {
  local site="$1"
  local run_dir="$2"
  local domain cert_name
  domain=$(site_domain "$site")
  # The certificate is ended by its own name, which is the domain for most sites.
  cert_name=$(site_cert_name "$site")

  if [[ ! "$domain" =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$ ]] || [[ ! "$cert_name" =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$ ]]; then
    log "No domain found for site $site; its certificate, if any, is left as it is"
    return 0
  fi
  move_aside "$T8K_HOME/etc/letsencrypt/live/$domain" "$run_dir/certificate/live"
  domain="$cert_name"

  if [[ -x "$ACME_HOME/acme.sh" ]]; then
    if acme --remove -d "$domain"; then
      log "Took $domain off acme.sh's renewal list"
    else
      log_error "acme.sh could not take $domain off its renewal list"
    fi
  else
    log "No acme.sh at $ACME_HOME; $domain is on no renewal list of root's"
  fi
  move_aside "$CERT_STORE/$domain" "$run_dir/certificate/store"
  # acme.sh keeps the domain's key in its own folder after --remove, and refuses to order
  # a certificate for the domain again while the key is there: a later install of the
  # same domain would stop at its certificate.
  move_aside "$ACME_HOME/${domain}_ecc" "$run_dir/certificate/acme"
  move_aside "$ACME_HOME/$domain" "$run_dir/certificate/acme"

  # A tenant of a multi-tenant site that has names of its own has a certificate of its
  # own (t8k-domains.sh), named in the tenant's record. Each is ended as the site's is.
  local record tenant_cert
  for record in "$T8K_HOME/sites/$site/tenant-domains"/*.env; do
    [[ -f "$record" ]] || continue
    tenant_cert=$(sed -n 's/^T8K_CERT_NAME=//p' "$record" | head -1)
    if [[ ! "$tenant_cert" =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$ ]]; then
      continue
    fi
    if [[ -x "$ACME_HOME/acme.sh" ]]; then
      if acme --remove -d "$tenant_cert"; then
        log "Took $tenant_cert (tenant $(basename "$record" .env)) off acme.sh's renewal list"
      else
        log_error "acme.sh could not take $tenant_cert off its renewal list"
      fi
    fi
    move_aside "$CERT_STORE/$tenant_cert" "$run_dir/certificate/store"
    move_aside "$ACME_HOME/${tenant_cert}_ecc" "$run_dir/certificate/acme"
    move_aside "$ACME_HOME/$tenant_cert" "$run_dir/certificate/acme"
  done
}

# Take one site out of service and move its files to REMOVED_DIR/<site>-<time>/.
remove_site() {
  local site="$1"
  local run_dir="${REMOVED_DIR}/${site}-${RUN_STAMP}"

  log "Starting site removal: $site"
  remove_site_certificate "$site" "$run_dir"
  update_ports_config "$site" "$run_dir"
  remove_systemd_service "$site" "$run_dir"
  remove_nginx_config "$site" "$run_dir"
  move_aside "$T8K_HOME/sites/$site" "$run_dir"
  echo -e "${GREEN}Site '$site' removed; its files are in $run_dir${RESET}"
}

# The multi install's own Go program, as the t8k user (site_go in t8k-domains.sh).
multi_go() {
  local dir="$T8K_HOME/sites/default"
  (cd "$dir/src/tractstack-go" && runuser -u t8k -- env GO_BACKEND_PATH="$dir/t8k-go-server/" "$dir/bin/tractstack-go" "$@")
}

# Takes tenants of the multi install out of service. The Go server holds its registry in
# memory and writes it whole from there, so it is stopped while the tenants are taken out
# of it: once, however many there are. Nothing is deleted.
remove_tenants() {
  local dir="$T8K_HOME/sites/default" tenant run_dir port try failed=false

  # Everything is looked at before anything is changed.
  for tenant in "${TENANT_IDS[@]}"; do
    if ! multi_go --remove-tenant "$tenant" --dry-run; then
      log_error "Nothing was changed. (Is ${tenant} a tenant here, and is the Go server as new as this script?)"
      exit 1
    fi
  done

  # The names of their own, with their certificates.
  for tenant in "${TENANT_IDS[@]}"; do
    if ! "$SCRIPTS_DIR/t8k-domains.sh" site default tenant "$tenant" --forget --non-interactive; then
      log_error "The names of tenant ${tenant} could not be taken away. No tenant was removed."
      exit 1
    fi
  done

  systemctl stop "tractstack-go@default"
  for tenant in "${TENANT_IDS[@]}"; do
    run_dir="${REMOVED_DIR}/tenant-${tenant}-${RUN_STAMP}"
    if ! multi_go --remove-tenant "$tenant"; then
      log_error "Tenant ${tenant} was not removed"
      failed=true
      continue
    fi
    move_aside "$dir/t8k-go-server/config/$tenant" "$run_dir/config" || failed=true
    move_aside "$dir/t8k-go-server/db/$tenant" "$run_dir/db" || failed=true
    log "Tenant ${tenant} is removed; its files are in $run_dir"
  done
  systemctl start "tractstack-go@default"

  port=$(sed -n 's/^PORT=//p' "$dir/src/tractstack-go/.env" | head -1)
  for ((try = 1; try <= 30; try++)); do
    if curl -fsk -o /dev/null --connect-timeout 2 --max-time 5 "https://127.0.0.1:${port}/health"; then
      break
    fi
    if ((try == 30)); then
      log_error "The Go server does not answer after its restart: sudo journalctl -u tractstack-go@default -n 50"
      exit 1
    fi
    sleep "${RETRY_SLEEP:-1}"
  done
  if [[ "$failed" == true ]]; then
    log_error "Not every tenant was removed: see above"
    exit 1
  fi
  echo -e "${GREEN}Removed: ${TENANT_IDS[*]}. Press Remove beside each in the hub's table (/admin).${RESET}"
}

# When no site is left, take the services every site shares out: the build watcher and
# the Go unit template, moved aside like a site's files.
remove_shared_services() {
  local sites
  read -ra sites <<<"$(read_installed_sites)"
  if [[ ${#sites[@]} -gt 0 ]]; then
    return 0
  fi

  local shared_dir="${REMOVED_DIR}/shared-${RUN_STAMP}"
  log "No site is left; removing the shared services"

  local unit
  for unit in t8k-build-watcher.path t8k-build-watcher.service; do
    if systemctl is-active --quiet "$unit" 2>/dev/null; then
      systemctl stop "$unit"
    fi
    if systemctl is-enabled --quiet "$unit" 2>/dev/null; then
      systemctl disable "$unit"
    fi
  done
  move_aside "$SYSTEMD_DIR/t8k-build-watcher.path" "$shared_dir/systemd"
  move_aside "$SYSTEMD_DIR/t8k-build-watcher.service" "$shared_dir/systemd"
  move_aside "$SYSTEMD_DIR/tractstack-go@.service" "$shared_dir/systemd"
  move_aside "$SYSTEMD_DIR/tractstack-astro@.service" "$shared_dir/systemd"
  move_aside "$SYSTEMD_DIR/tractstack-build@.service" "$shared_dir/systemd"
  systemctl daemon-reload
}

# Take every site out, then the shared services. The t8k user and /home/t8k
# stay: everything removed is in REMOVED_DIR.
remove_all() {
  local sites site
  read -ra sites <<<"$(read_installed_sites)"
  for site in "${sites[@]}"; do
    remove_site "$site"
  done

  remove_shared_services

  echo -e "${GREEN}Every TractStack site is out of service.${RESET}"
  echo "Removed files are in ${REMOVED_DIR}/."
  echo "The t8k user and ${T8K_HOME} were left in place; remove them yourself once you no longer need them."

  offer_root_cleanup
}

# Asks one yes-or-no question; anything but y is no. Without a terminal to ask, no.
ask_yes() {
  local answer=""
  if [[ "$NON_INTERACTIVE" == true ]]; then
    return 1
  fi
  read -r -p "$1 [y/N]: " answer || return 1
  [[ "$answer" =~ ^[Yy] ]]
}

# After "all": what the installer set up for root is left unless the sysop says
# otherwise. The owner's own Cloudflare file under /root/.secrets is never touched.
offer_root_cleanup() {
  local shared_dir="${REMOVED_DIR}/shared-${RUN_STAMP}"

  if [[ -e "$SUDOERS_FILE" ]]; then
    if ask_yes "Remove the t8k user's sudo rights (${SUDOERS_FILE})?"; then
      move_aside "$SUDOERS_FILE" "$shared_dir/sudoers.d"
    else
      echo "Left in place: ${SUDOERS_FILE}"
    fi
  fi

  if [[ -d "$ACME_HOME" ]]; then
    if ask_yes "Remove root's acme.sh (${ACME_HOME}: its cron job, its certificates and its saved Cloudflare token)?"; then
      if [[ -x "$ACME_HOME/acme.sh" ]]; then
        acme --uninstall || log_error "acme.sh --uninstall failed"
      fi
      # Deleted, not moved aside: the folder holds the Cloudflare token.
      rm -rf -- "$ACME_HOME"
      log "Deleted $ACME_HOME"
      move_aside "$CERT_HOOK" "$shared_dir/etc-t8k"
      move_aside "$CERT_STORE" "$shared_dir/etc-t8k"
    else
      echo "Left in place: ${ACME_HOME} (it goes on renewing whatever is on its list)"
    fi
  fi
}

# Validate target exists
validate_target() {
  if [[ "$UNINSTALL_TARGET" == "all" ]]; then
    return 0
  fi
  if [[ "$UNINSTALL_TARGET" == "tenant" ]]; then
    SITE_ID="default"
  fi

  local sites site
  read -ra sites <<<"$(read_installed_sites)"
  for site in "${sites[@]}"; do
    if [[ "$site" == "$SITE_ID" ]]; then
      return 0
    fi
  done
  # A site whose install stopped part-way has a folder and may have no ports line yet.
  if [[ -d "$T8K_HOME/sites/$SITE_ID" ]]; then
    return 0
  fi
  echo -e "${RED}Site '$SITE_ID' is not in $PORTS_CONFIG_FILE and has no folder in $T8K_HOME/sites${RESET}"
  exit 1
}

# Main uninstall function
perform_uninstall() {
  case "$UNINSTALL_TARGET" in
  "site")
    remove_site "$SITE_ID"
    remove_shared_services
    ;;
  "tenant")
    remove_tenants
    ;;
  "all")
    remove_all
    ;;
  esac
}

# Main execution
main() {
  if [[ $# -eq 0 ]]; then
    # Interactive mode
    show_header
    check_root
    choose_uninstall_target
    validate_target
    confirm_uninstall
    perform_uninstall
  else
    # CLI mode
    parse_args "$@"

    if [[ "$NON_INTERACTIVE" == false ]]; then
      show_header
    fi

    check_root

    if [[ -z "$UNINSTALL_TARGET" ]]; then
      echo -e "${RED}No uninstall target specified${RESET}"
      show_usage
      exit 1
    fi

    validate_target
    confirm_uninstall
    perform_uninstall
  fi

  log "TractStack uninstall completed"
}

# Run main only when executed, so tests can source the functions.
if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  main "$@"
fi
