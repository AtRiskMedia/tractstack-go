#!/bin/bash

# TractStack Upgrade
# Lists every production install under /home/t8k (the sites etc/t8k-ports.conf holds,
# each in sites/<site>), with what its frontend and backend are behind. For the install
# chosen by number, or all of them with *, it queues a build. The concierge then pulls
# and builds tractstack-go, and the site's boxed build step moves astro-tractstack to its
# latest release, installs, builds the frontend and the site restarts.
#
# This script runs no pnpm and nothing else inside a site's frontend folder: a site's own
# code may have left anything there, and this script runs outside the site's box.
#
# Run it as the user that owns the installs, with that user's login environment:
#   sudo -i -u t8k /usr/local/lib/t8k/t8k-upgrade.sh
#
# It also says whether the scripts in /usr/local/lib/t8k (this one, the concierge, the
# installer, the uninstaller, the domains script) differ from the newest site checkout, and prints the one
# command that refreshes them. That folder is root's and no build changes it.

set -euo pipefail

# The host directory that holds every install, as in t8k-concierge.sh. Tests point it
# at a temp directory.
T8K_HOME="${T8K_HOME:-/home/t8k}"
PORTS_CONFIG_FILE="$T8K_HOME/etc/t8k-ports.conf"
STATE_DIR="$T8K_HOME/state"
# The root-owned folder the operational scripts are installed in.
T8K_SCRIPTS_DIR="${T8K_SCRIPTS_DIR:-/usr/local/lib/t8k}"
# Where a build trigger is written before it is moved into the state folder.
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
    echo "Scripts in $T8K_SCRIPTS_DIR differ from $newest_dir: ${differing[*]}"
    echo "  That checkout is as of the site's last build. If it is the newer of the two, refresh"
    echo "  the scripts, as a user with sudo (if the scripts are the newer, build the site instead):"
    # In root's own shell: the * has to be expanded by a user who can read the checkout,
    # and the user with sudo usually cannot read inside $T8K_HOME.
    echo "    sudo sh -c 'cp $newest_dir/* $T8K_SCRIPTS_DIR/'"
  fi
  echo
}

# Read a site's state: SITE_FRONTEND and SITE_BACKEND are one line each for the menu,
# and SITE_CURRENT is true only when nothing is behind: the installed astro-tractstack
# is the latest release and tractstack-go is at its upstream. Anything that cannot be
# checked counts as behind. The frontend's version is read from one JSON file; nothing
# is run in the frontend folder.
site_status() {
  local src="$1"
  local astro_dir="$src/my-tractstack"
  local go_dir="$src/tractstack-go"
  local installed="" head="?" behind="?"
  local manifest="$astro_dir/node_modules/astro-tractstack/package.json"
  SITE_CURRENT=false

  if [[ ! -d "$astro_dir" ]]; then
    SITE_FRONTEND="frontend: no my-tractstack directory"
  else
    if [[ -f "$manifest" ]]; then
      installed=$(sed -n 's/^[[:space:]]*"version":[[:space:]]*"\([^"]*\)".*/\1/p' "$manifest" | head -1)
    fi
    installed="${installed:-not installed}"
    SITE_FRONTEND="frontend: astro-tractstack $installed (latest $LATEST_ASTRO_TRACTSTACK)"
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

  if [[ "$installed" == "$LATEST_ASTRO_TRACTSTACK" && "$behind" == "0" ]]; then
    SITE_CURRENT=true
  fi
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

  for site in "${selected[@]}"; do
    queue_build "$site"
  done

  echo
  log "Queued for build: ${selected[*]}"
  log "Each build updates the site, in its own box. Follow it with: journalctl -u t8k-build-watcher -f"
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  main "$@"
fi
