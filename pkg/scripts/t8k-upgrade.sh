#!/bin/bash

# TractStack Upgrade
# Lists every production install under /home/t8k (the sites etc/t8k-ports.conf holds,
# each in sites/<site>), with what its frontend and backend are behind. For the install chosen by number, or
# all of them with *, it moves every package of my-tractstack to its latest release
# (pnpm update --latest, then pnpm install) and queues a build. The concierge then
# pulls and builds tractstack-go, builds the frontend and restarts the install.
#
# Run it as the user that owns the installs, with that user's login environment:
#   sudo -i -u t8k /usr/local/lib/t8k/t8k-upgrade.sh
#
# It also says whether the scripts in /usr/local/lib/t8k (this one, the concierge, the
# installer, the uninstaller) differ from the newest site checkout, and prints the one
# command that refreshes them. That folder is root's and no build changes it.

set -euo pipefail

# The host directory that holds every install, as in t8k-concierge.sh. Tests point it
# at a temp directory.
T8K_HOME="${T8K_HOME:-/home/t8k}"
PORTS_CONFIG_FILE="$T8K_HOME/etc/t8k-ports.conf"
STATE_DIR="$T8K_HOME/state"
# The root-owned folder the operational scripts are installed in.
T8K_SCRIPTS_DIR="${T8K_SCRIPTS_DIR:-/usr/local/lib/t8k}"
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

# The source directory of a site's install.
src_dir_for() {
  echo "$T8K_HOME/sites/$1/src"
}

# Every site in the ports config, in its order.
read_installed_sites() {
  local site_id port_pair
  SITES=()
  while IFS="=" read -r site_id port_pair; do
    if [[ -n "$site_id" ]] && [[ "$site_id" =~ ^[a-z0-9][a-z0-9-]{1,10}[a-z0-9]$ ]]; then
      SITES+=("$site_id")
    fi
  done <"$PORTS_CONFIG_FILE"
}

# Says whether the installed scripts differ from those of the newest site checkout (the
# checkout whose last commit is the latest), and how to refresh them. It changes nothing:
# the folder is root's, and refreshing it is the sysop's one command.
report_scripts_folder() {
  local site dir stamp newest_dir="" newest_stamp=0
  for site in "${SITES[@]}"; do
    dir="$(src_dir_for "$site")/tractstack-go"
    [[ -d "$dir/pkg/scripts" ]] || continue
    stamp=$(git -C "$dir" log -1 --format=%ct 2>/dev/null || echo 0)
    if [[ "$stamp" =~ ^[0-9]+$ ]] && ((stamp > newest_stamp)); then
      newest_stamp=$stamp
      newest_dir="$dir/pkg/scripts"
    fi
  done
  if [[ -z "$newest_dir" ]]; then
    return 0
  fi

  local file name differing=()
  for file in "$newest_dir"/*; do
    [[ -f "$file" ]] || continue
    name="${file##*/}"
    if ! cmp -s "$file" "$T8K_SCRIPTS_DIR/$name"; then
      differing+=("$name")
    fi
  done

  if [[ ${#differing[@]} -eq 0 ]]; then
    echo "Scripts in $T8K_SCRIPTS_DIR: the same as $newest_dir"
  else
    echo "Scripts in $T8K_SCRIPTS_DIR are out of date: ${differing[*]}"
    echo "  differ from $newest_dir"
    echo "  To refresh them, as a user with sudo:"
    echo "    sudo cp $newest_dir/* $T8K_SCRIPTS_DIR/"
  fi
  echo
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

# Read a site's state: SITE_FRONTEND and SITE_BACKEND are one line each for the menu,
# and SITE_CURRENT is true only when nothing is behind: the installed astro-tractstack
# is the latest release, no package has a newer release, and tractstack-go is at its
# upstream. Anything that cannot be checked counts as behind.
site_status() {
  local src="$1"
  local astro_dir="$src/my-tractstack"
  local go_dir="$src/tractstack-go"
  local installed="" outdated="?" head="?" behind="?"
  SITE_CURRENT=false

  if [[ ! -d "$astro_dir" ]]; then
    SITE_FRONTEND="frontend: no my-tractstack directory"
  else
    installed=$(node -p "require('$astro_dir/node_modules/astro-tractstack/package.json').version" 2>/dev/null || echo "not installed")
    outdated=$(cd "$astro_dir" && { pnpm outdated --format json 2>/dev/null || true; } |
      node -e 'let s="";process.stdin.on("data",d=>s+=d).on("end",()=>{try{console.log(Object.keys(JSON.parse(s||"{}")).length)}catch(e){console.log("?")}})')
    SITE_FRONTEND="frontend: astro-tractstack $installed (latest $LATEST_ASTRO_TRACTSTACK), $outdated package(s) with a newer release"
  fi

  if [[ ! -d "$go_dir/.git" ]]; then
    SITE_BACKEND="backend: no tractstack-go checkout"
  else
    head=$(git -C "$go_dir" rev-parse --short HEAD 2>/dev/null || echo "?")
    if git -C "$go_dir" fetch --quiet 2>/dev/null &&
      behind=$(git -C "$go_dir" rev-list --count 'HEAD..@{u}' 2>/dev/null); then
      SITE_BACKEND="backend: tractstack-go $head, $behind commit(s) behind"
    else
      behind="?"
      SITE_BACKEND="backend: tractstack-go $head, could not check its upstream"
    fi
  fi

  if [[ "$installed" == "$LATEST_ASTRO_TRACTSTACK" && "$outdated" == "0" && "$behind" == "0" ]]; then
    SITE_CURRENT=true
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
  echo "site=$site,command=build" >"$staged"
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

  report_scripts_folder

  LATEST_ASTRO_TRACTSTACK=$(npm view astro-tractstack version 2>/dev/null || echo "?")

  # Only a site with something behind is offered; a current one is listed apart.
  local site src
  local behind_sites=() current_sites=()
  local behind_lines=()
  for site in "${SITES[@]}"; do
    src=$(src_dir_for "$site")
    site_status "$src"
    if [[ "$SITE_CURRENT" == true ]]; then
      current_sites+=("$site")
    else
      behind_sites+=("$site")
      behind_lines+=("$site  ($src)"$'\n'"     $SITE_FRONTEND"$'\n'"     $SITE_BACKEND")
    fi
  done

  if [[ ${#current_sites[@]} -gt 0 ]]; then
    echo "Up to date: ${current_sites[*]}"
    echo
  fi
  if [[ ${#behind_sites[@]} -eq 0 ]]; then
    echo "Every site is up to date."
    exit 0
  fi

  echo "Sites with an upgrade:"
  local i
  for i in "${!behind_lines[@]}"; do
    echo "$((i + 1))) ${behind_lines[$i]}"
  done
  echo "*) all ${#behind_sites[@]} above"
  echo

  local choice
  read -r -p "Upgrade which site? (number, * for all above, Enter to cancel): " choice

  local selected=()
  if [[ "$choice" == "*" ]]; then
    selected=("${behind_sites[@]}")
  elif [[ "$choice" =~ ^[0-9]+$ ]] && ((choice >= 1 && choice <= ${#behind_sites[@]})); then
    selected=("${behind_sites[$((choice - 1))]}")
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
