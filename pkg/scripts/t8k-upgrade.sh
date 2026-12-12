#!/bin/bash

# TractStack Upgrade
# Lists every production install under /home/t8k (the ones etc/t8k-ports.conf holds),
# with what its frontend and backend are behind. For the install chosen by number, or
# all of them with *, it moves every package of my-tractstack to its latest release
# (pnpm update --latest, then pnpm install) and queues a build. The concierge then
# pulls and builds tractstack-go, builds the frontend and restarts the install.
#
# Run it as the user that owns the installs, with that user's login environment:
#   sudo -i -u t8k /home/t8k/scripts/t8k-upgrade.sh

set -euo pipefail

# The host directory that holds every install, as in t8k-concierge.sh. Tests point it
# at a temp directory.
T8K_HOME="${T8K_HOME:-/home/t8k}"
PORTS_CONFIG_FILE="$T8K_HOME/etc/t8k-ports.conf"
STATE_DIR="$T8K_HOME/state"
# The concierge touches its heartbeat every 10 seconds while it runs; one older than
# this means no concierge is running.
HEARTBEAT_FILE="$T8K_HOME/log/concierge.heartbeat"
HEARTBEAT_STALE_SECONDS=30
RUN_DIR="$T8K_HOME/backups/upgrade-$(date +%Y%m%d-%H%M%S)"

log() {
  echo "[$(date '+%Y-%m-%d %H:%M:%S')] $*"
}

log_error() {
  echo "[$(date '+%Y-%m-%d %H:%M:%S')] ERROR: $*" >&2
}

# The source directory of an install: the main install's, or a dedicated site's.
src_dir_for() {
  if [[ "$1" == "main" ]]; then
    echo "$T8K_HOME/src"
  else
    echo "$T8K_HOME/sites/$1/src"
  fi
}

# The build trigger line the concierge reads for an install.
trigger_line_for() {
  if [[ "$1" == "main" ]]; then
    echo "type=main,command=build"
  else
    echo "type=dedicated,site=$1,command=build"
  fi
}

# Every install in the ports config, the main one first, as t8k-uninstall.sh reads it.
read_installed_sites() {
  local site_id port_pair
  local main_site=() other_sites=()
  while IFS="=" read -r site_id port_pair; do
    if [[ -n "$site_id" ]] && [[ "$site_id" =~ ^[a-zA-Z0-9_-]+$ ]]; then
      if [[ "$site_id" == "main" ]]; then
        main_site=("main")
      else
        other_sites+=("$site_id")
      fi
    fi
  done <"$PORTS_CONFIG_FILE"
  SITES=("${main_site[@]}" "${other_sites[@]}")
}

concierge_running() {
  [[ -f "$HEARTBEAT_FILE" ]] || return 1
  local age=$(($(date +%s) - $(stat -c %Y "$HEARTBEAT_FILE")))
  ((age < HEARTBEAT_STALE_SECONDS))
}

# pnpm must not change an install while the concierge builds it.
wait_for_concierge() {
  while concierge_running; do
    log "The concierge is running; waiting for it to finish..."
    sleep 10
  done
}

# One line on the frontend: the installed astro-tractstack against the latest release,
# and how many packages have a newer release.
frontend_status() {
  local astro_dir="$1/my-tractstack"
  if [[ ! -d "$astro_dir" ]]; then
    echo "frontend: no my-tractstack directory"
    return
  fi
  local installed behind
  installed=$(node -p "require('$astro_dir/node_modules/astro-tractstack/package.json').version" 2>/dev/null || echo "not installed")
  behind=$(cd "$astro_dir" && { pnpm outdated --format json 2>/dev/null || true; } |
    node -e 'let s="";process.stdin.on("data",d=>s+=d).on("end",()=>{try{console.log(Object.keys(JSON.parse(s||"{}")).length)}catch(e){console.log("?")}})')
  echo "frontend: astro-tractstack $installed (latest $LATEST_ASTRO_TRACTSTACK), $behind package(s) with a newer release"
}

# One line on the backend: the tractstack-go commit and how many commits its upstream
# is ahead, after a fetch.
backend_status() {
  local go_dir="$1/tractstack-go"
  if [[ ! -d "$go_dir/.git" ]]; then
    echo "backend: no tractstack-go checkout"
    return
  fi
  local head behind
  head=$(git -C "$go_dir" rev-parse --short HEAD 2>/dev/null || echo "?")
  if git -C "$go_dir" fetch --quiet 2>/dev/null &&
    behind=$(git -C "$go_dir" rev-list --count 'HEAD..@{u}' 2>/dev/null); then
    echo "backend: tractstack-go $head, $behind commit(s) behind"
  else
    echo "backend: tractstack-go $head, could not check its upstream"
  fi
}

# Move every package of the install's my-tractstack to its latest release. On failure
# the package files are put back as they were and installed again.
upgrade_frontend() {
  local site="$1"
  local astro_dir
  astro_dir="$(src_dir_for "$site")/my-tractstack"
  local backup_dir="$RUN_DIR/$site"

  if [[ ! -d "$astro_dir" ]]; then
    log_error "$site: no my-tractstack directory at $astro_dir"
    return 1
  fi

  wait_for_concierge

  mkdir -p "$backup_dir"
  local f
  for f in package.json pnpm-lock.yaml pnpm-workspace.yaml; do
    if [[ -f "$astro_dir/$f" ]]; then
      cp -p "$astro_dir/$f" "$backup_dir/$f"
    fi
  done
  log "$site: package files saved in $backup_dir"

  log "$site: pnpm update --latest"
  if (cd "$astro_dir" && pnpm update --latest && pnpm install); then
    log "$site: packages updated"
    return 0
  fi

  log_error "$site: the update failed; putting the package files back"
  for f in package.json pnpm-lock.yaml pnpm-workspace.yaml; do
    if [[ -f "$backup_dir/$f" ]]; then
      cp -p "$backup_dir/$f" "$astro_dir/$f"
    fi
  done
  if ! (cd "$astro_dir" && pnpm install); then
    log_error "$site: pnpm install after putting the package files back failed"
  fi
  return 1
}

# Queue a build for the install. The file is written outside the state directory and
# moved in, so the concierge's watcher sees one finished file.
queue_build() {
  local site="$1"
  local staged="$RUN_DIR/$site.build.csv"
  trigger_line_for "$site" >"$staged"
  mv "$staged" "$STATE_DIR/build-$(date +%s%N).csv"
  log "$site: build queued"
}

main() {
  local owner
  owner=$(stat -c %U "$T8K_HOME")
  if [[ "$(id -un)" != "$owner" ]]; then
    log_error "Run this as $owner, the owner of $T8K_HOME: sudo -i -u $owner $0"
    exit 1
  fi
  if [[ ! -f "$PORTS_CONFIG_FILE" ]]; then
    log_error "No installs found: $PORTS_CONFIG_FILE does not exist"
    exit 1
  fi
  if [[ ! -d "$STATE_DIR" ]]; then
    log_error "State directory not found: $STATE_DIR"
    exit 1
  fi

  read_installed_sites
  if [[ ${#SITES[@]} -eq 0 ]]; then
    log "No installs listed in $PORTS_CONFIG_FILE"
    exit 0
  fi

  LATEST_ASTRO_TRACTSTACK=$(npm view astro-tractstack version 2>/dev/null || echo "?")

  echo "TractStack installs:"
  local i site src
  for i in "${!SITES[@]}"; do
    site="${SITES[$i]}"
    src=$(src_dir_for "$site")
    echo "$((i + 1))) $site  ($src)"
    echo "     $(frontend_status "$src")"
    echo "     $(backend_status "$src")"
  done
  echo "*) all"
  echo

  local choice
  read -r -p "Upgrade which install? (number, * for all, Enter to cancel): " choice

  local selected=()
  if [[ "$choice" == "*" ]]; then
    selected=("${SITES[@]}")
  elif [[ "$choice" =~ ^[0-9]+$ ]] && ((choice >= 1 && choice <= ${#SITES[@]})); then
    selected=("${SITES[$((choice - 1))]}")
  elif [[ -z "$choice" ]]; then
    echo "Cancelled"
    exit 0
  else
    log_error "Not a choice: $choice"
    exit 1
  fi

  mkdir -p "$RUN_DIR"

  local upgraded=() failed=()
  for site in "${selected[@]}"; do
    if upgrade_frontend "$site"; then
      upgraded+=("$site")
    else
      failed+=("$site")
    fi
  done

  # Builds are queued once every frontend is updated, so the concierge never runs while
  # this script still changes an install.
  for site in "${upgraded[@]}"; do
    queue_build "$site"
  done

  echo
  log "Updated and queued for build: ${upgraded[*]:-none}"
  if [[ ${#failed[@]} -gt 0 ]]; then
    log_error "Not updated (package files put back, no build queued): ${failed[*]}"
    exit 1
  fi
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  main "$@"
fi
