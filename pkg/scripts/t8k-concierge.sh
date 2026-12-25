#!/bin/bash

# TractStack v2 Build Concierge
# Processes build commands from the state directory (/home/t8k/state)
# Monitors for ULID-named CSV files and processes sequentially

set -e
set -o pipefail

# Basic logging function
log() {
  local line="[$(date '+%Y-%m-%d %H:%M:%S')] $*"
  echo "$line"
  if [[ -n "${JOB_LOG:-}" ]]; then
    echo "$line" >>"$JOB_LOG"
  fi
}

log_error() {
  local line="[$(date '+%Y-%m-%d %H:%M:%S')] ERROR: $*"
  echo "$line" >&2
  if [[ -n "${JOB_LOG:-}" ]]; then
    echo "$line" >>"$JOB_LOG"
  fi
}

# Run a command, teeing to JOB_LOG when set (rebuild-frontend)
run_logged() {
  if [[ -n "${JOB_LOG:-}" ]]; then
    "$@" 2>&1 | tee -a "$JOB_LOG"
    return "${PIPESTATUS[0]}"
  fi
  "$@"
}

# The host directory that holds every install, each in sites/<site> under it (the
# multi-tenant install is site default). Tests point it at a temp directory.
T8K_HOME="${T8K_HOME:-/home/t8k}"
# The root-owned folder this script and its helpers are installed in. A build never
# changes it: t8k-upgrade.sh says when it is out of date.
T8K_SCRIPTS_DIR="${T8K_SCRIPTS_DIR:-/usr/local/lib/t8k}"
# CSV trigger mailbox (watched by t8k-build-watcher.path)
STATE_DIR="$T8K_HOME/state"
# Touched every HEARTBEAT_SECONDS while the concierge runs, so each install's Go can
# tell a job that is waiting or building from one that nothing will ever finish.
# Outside STATE_DIR: a write there would start the concierge again.
HEARTBEAT_FILE="$T8K_HOME/log/concierge.heartbeat"
HEARTBEAT_SECONDS=10

# Parse a trigger line: comma-separated key=value pairs, site=<site>,command=<command>
# and, for rebuild-frontend and domains, job=<job>.
parse_csv() {
  local csv_line="$1"
  local site="" command="" job=""

  IFS=',' read -ra PAIRS <<<"$csv_line"
  for pair in "${PAIRS[@]}"; do
    IFS='=' read -r key value <<<"$pair"
    case "$key" in
    "site") site="$value" ;;
    "command") command="$value" ;;
    "job") job="$value" ;;
    esac
  done

  # Return parsed values via global variables
  CSV_SITE="$site"
  CSV_COMMAND="$command"
  CSV_JOB="$job"
}

# Set the build paths and names of the install for site: everything lives in
# $T8K_HOME/sites/<site>. A site id is what Go accepts for one, so it is safe in a path
# and a unit name.
determine_build_paths() {
  local site="$1"

  if [[ -z "$site" ]]; then
    log_error "The trigger names no site"
    return 1
  fi
  if [[ ! "$site" =~ ^[a-z0-9][a-z0-9-]{1,10}[a-z0-9]$ ]]; then
    log_error "Not a site id: $site"
    return 1
  fi

  BUILD_SITE_ID="$site"
  BUILD_BASE_DIR="$T8K_HOME/sites/$site"
  BUILD_SRC_DIR="$BUILD_BASE_DIR/src"
  BUILD_BIN_DIR="$BUILD_BASE_DIR/bin"
  BUILD_DATA_DIR="$BUILD_BASE_DIR/t8k-go-server"
  BUILD_JOBS_DIR="$BUILD_BASE_DIR/jobs"
  return 0
}

# Function to build Go backend
build_go_backend() {
  local go_src_dir="$BUILD_SRC_DIR/tractstack-go"
  local go_binary="$BUILD_BIN_DIR/tractstack-go"

  log "Building Go backend from $go_src_dir"

  if [[ ! -d "$go_src_dir" ]]; then
    log_error "Go source directory not found: $go_src_dir"
    return 1
  fi

  # Ensure bin directory exists
  mkdir -p "$BUILD_BIN_DIR"

  # Build Go binary
  cd "$go_src_dir"
  if ! go build -tags sqlite_fts5 -o "$go_binary" ./cmd/tractstack-go; then
    log_error "Go build failed"
    return 1
  fi

  # Make executable
  chmod +x "$go_binary"

  log "Go backend built successfully: $go_binary"
  return 0
}

iso_now() {
  date -u +%Y-%m-%dT%H:%M:%SZ
}

# Write job JSON (rebuild-frontend). Extra optional JSON object fields as raw suffix.
# Always includes jobId from CSV_JOB. Includes builtAt when JOB_BUILT_AT is set (after stamp).
# The file is replaced whole (temp file, then rename), so a reader never sees half of it;
# the temp name does not end in .json, which is what readers list.
write_job_record() {
  local job_file="$1"
  local status="$2"
  shift 2
  local extras=("$@")
  local extra_json=""
  local e
  for e in "${extras[@]}"; do
    extra_json+=", ${e}"
  done
  local built_at_json=""
  if [[ -n "${JOB_BUILT_AT:-}" ]]; then
    built_at_json=", \"builtAt\":\"$JOB_BUILT_AT\""
  fi
  cat >"$job_file.tmp.$$" <<EOF
{"status":"$status","jobId":"$CSV_JOB","startedAt":"$JOB_STARTED_AT","site":"$CSV_SITE"${built_at_json}${extra_json}}
EOF
  mv -f "$job_file.tmp.$$" "$job_file"
}

prune_releases() {
  local astro_src_dir="$1"
  local releases_dir="$astro_src_dir/releases"

  # A releases folder that is a link is not this site's own: nothing in it is deleted.
  if [[ ! -d "$releases_dir" ]] || [[ -L "$releases_dir" ]]; then
    return 0
  fi

  local current=""
  if [[ -L "$astro_src_dir/dist" ]]; then
    current=$(readlink -f "$astro_src_dir/dist" 2>/dev/null || true)
  fi

  declare -A keep_set=()
  if [[ -n "$current" && "$current" == "$releases_dir"/* ]]; then
    keep_set["$current"]=1
  fi

  local dirs=()
  local line path
  while IFS= read -r line; do
    path="${line#* }"
    [[ -n "$path" ]] && dirs+=("$path")
  done < <(find "$releases_dir" -mindepth 1 -maxdepth 1 -type d -printf '%T@ %p\n' 2>/dev/null | sort -rn)

  local kept=0
  local d
  for d in "${dirs[@]}"; do
    if [[ $kept -lt 3 ]]; then
      keep_set["$d"]=1
      kept=$((kept + 1))
    fi
  done

  for d in "${dirs[@]}"; do
    if [[ -z "${keep_set[$d]:-}" ]]; then
      remove_release_dir "$releases_dir" "$d"
    fi
  done
}

# Delete one old release folder. Only a real folder (not a link) directly inside
# $T8K_HOME/sites/<site>/src/my-tractstack/releases, with a plain release name, is
# deleted, and never across a file system boundary; anything else is logged and left.
remove_release_dir() {
  local releases_dir="$1"
  local dir="$2"
  local name="${dir##*/}"
  local rel="${releases_dir#"$T8K_HOME"/sites/}"
  local site="${rel%%/*}"

  if [[ ! "$site" =~ ^[a-z0-9][a-z0-9-]{1,10}[a-z0-9]$ ]] ||
    [[ "$releases_dir" != "$T8K_HOME/sites/$site/src/my-tractstack/releases" ]] ||
    [[ "$dir" != "$releases_dir/$name" ]] ||
    [[ ! "$name" =~ ^[A-Za-z0-9_-]+$ ]] ||
    [[ -L "$dir" ]] || [[ ! -d "$dir" ]]; then
    log_error "Not pruning $dir: not a release folder of a site"
    return 0
  fi

  log "Pruning old release: $dir"
  rm -r --one-file-system -- "$dir"
}

prune_jobs() {
  local jobs_dir="$1"
  if [[ ! -d "$jobs_dir" ]]; then
    return 0
  fi

  local jsons=()
  local line path
  while IFS= read -r line; do
    path="${line#* }"
    [[ -n "$path" ]] && jsons+=("$path")
  done < <(find "$jobs_dir" -maxdepth 1 -name '*.json' ! -name 'latest.json' -printf '%T@ %p\n' 2>/dev/null | sort -rn)

  # Only one concierge runs and it has just finished its job here, so a file still
  # marked started or building belongs to a run that died: it ages out like the rest.
  local kept=0
  local f base
  for f in "${jsons[@]}"; do
    if [[ $kept -lt 20 ]]; then
      kept=$((kept + 1))
      continue
    fi
    base=$(basename "$f" .json)
    log "Pruning old job: $base"
    rm -f "$f" "$jobs_dir/$base.log"
  done
}

# Everything that happens inside a site's frontend folder (the package install, the
# build stamp, the build, the swap of dist, the Tailwind whitelist) is done by
# t8k-site-build.sh in the site's own box, tractstack-build@<site>.service. A site's own
# code runs during its build, so that folder may hold anything afterwards: this script
# runs outside the box, as a user that can read every site, and so it runs nothing in
# that folder and reads only what is checked below.

# True when the build left what it should have: the release is a real folder of the
# site's releases, with its entry file, and dist points at it. Nothing in the path may
# be a link except dist itself.
release_is_live() {
  local astro_src_dir="$1"
  local release_name="$2"
  local release_dir="$astro_src_dir/releases/$release_name"

  [[ -d "$astro_src_dir/releases" && ! -L "$astro_src_dir/releases" ]] &&
    [[ -d "$release_dir" && ! -L "$release_dir" ]] &&
    [[ -d "$release_dir/server" && ! -L "$release_dir/server" ]] &&
    [[ -f "$release_dir/server/entry.mjs" && ! -L "$release_dir/server/entry.mjs" ]] &&
    [[ -L "$astro_src_dir/dist" ]] &&
    [[ "$(readlink "$astro_src_dir/dist")" == "releases/$release_name" ]]
}

# The path of a file the build left for this script, when it is a plain file in a
# plain .t8k folder; nothing when a link is anywhere in it.
build_output() {
  local astro_src_dir="$1"
  local name="$2"
  local out_dir="$astro_src_dir/.t8k"

  if [[ -d "$out_dir" && ! -L "$out_dir" && -f "$out_dir/$name" && ! -L "$out_dir/$name" ]]; then
    echo "$out_dir/$name"
  fi
}

# Runs one build of the site's frontend in the site's box and judges it by what it left.
# Usage: run_site_build <build|rebuild> <release-name> <stamp-id>
# Sets BUILD_WHITELIST_FAILED=1 when the build made no whitelist (non-fatal).
run_site_build() {
  local mode="$1"
  local release_name="$2"
  local stamp_id="$3"
  local astro_src_dir="$BUILD_SRC_DIR/my-tractstack"
  local unit="tractstack-build@${BUILD_SITE_ID}"
  # In the site's folder, beside the frontend folder: the build cannot write it.
  local request="$BUILD_BASE_DIR/build-request.env"
  BUILD_WHITELIST_FAILED=0

  log "Building Astro release $release_name (stamp $stamp_id, $mode) for site $BUILD_SITE_ID"

  if [[ ! -d "$astro_src_dir" ]]; then
    log_error "Astro source directory not found: $astro_src_dir"
    return 1
  fi

  local built_at
  built_at=$(iso_now)
  # Same ISO for stamp and job records.
  JOB_BUILT_AT="$built_at"

  if ! printf 'BUILD_MODE=%s\nRELEASE_NAME=%s\nSTAMP_ID=%s\nBUILT_AT=%s\n' "$mode" "$release_name" "$stamp_id" "$built_at" >"$request.tmp.$$" ||
    ! mv -f "$request.tmp.$$" "$request"; then
    log_error "Could not write the build request: $request"
    return 1
  fi

  # The unit's own result is not the judge: in its box a crash can look like a clean end.
  local unit_status=0
  sudo systemctl start "$unit" || unit_status=$?
  rm -f "$request"

  local build_log
  build_log=$(build_output "$astro_src_dir" build.log)
  if [[ -n "$build_log" ]]; then
    if [[ -n "${JOB_LOG:-}" ]]; then
      head -c 4000000 "$build_log" >>"$JOB_LOG"
    else
      head -c 4000000 "$build_log"
    fi
  fi

  if [[ -n "${JOB_JSON:-}" ]]; then
    write_job_record "$JOB_JSON" "swapping"
  fi

  if ! release_is_live "$astro_src_dir" "$release_name"; then
    log_error "The build of $release_name did not go live ($unit ended with status $unit_status; the site stays on its previous release)"
    return 1
  fi
  log "Live: dist → releases/${release_name}"

  # The whitelist the build made goes to the site's data folder, where Go reads it.
  local whitelist
  whitelist=$(build_output "$astro_src_dir" tailwindWhitelist.json)
  local whitelist_output="$BUILD_DATA_DIR/config/default/tailwindWhitelist.json"
  if [[ -n "$whitelist" ]] && mkdir -p "$(dirname "$whitelist_output")" &&
    head -c 20000000 "$whitelist" >"$whitelist_output.tmp.$$" && mv -f "$whitelist_output.tmp.$$" "$whitelist_output"; then
    log "Tailwind whitelist installed"
  else
    log_error "The build left no Tailwind whitelist"
    BUILD_WHITELIST_FAILED=1
  fi

  prune_releases "$astro_src_dir"
  log "Astro release built successfully: $astro_src_dir/releases/$release_name"
  return 0
}

# Notes which release of the site is live and that release's stamp, before a job that
# may have to go back to it. Sets NOTED_RELEASE, NOTED_STAMP_ID and NOTED_BUILT_AT, or
# leaves them empty when either cannot be read as exactly what a build leaves: dist a link
# to releases/<plain name>, and the stamp file the one line a build writes. It reads and
# changes nothing else.
note_live_release() {
  local astro_src_dir="$BUILD_SRC_DIR/my-tractstack"
  local target name stamp
  NOTED_RELEASE="" NOTED_STAMP_ID="" NOTED_BUILT_AT=""
  if [[ ! -L "$astro_src_dir/dist" ]]; then
    return 0
  fi
  target=$(readlink "$astro_src_dir/dist")
  name="${target#releases/}"
  if [[ "$target" != "releases/$name" ]] || [[ ! "$name" =~ ^[A-Za-z0-9_-]+$ ]] || ! release_is_live "$astro_src_dir" "$name"; then
    return 0
  fi
  local stamp_file="$astro_src_dir/src/generated/buildStamp.ts"
  if [[ -L "$astro_src_dir/src" || -L "$astro_src_dir/src/generated" || -L "$stamp_file" || ! -f "$stamp_file" ]]; then
    return 0
  fi
  stamp=$(head -c 400 "$stamp_file")
  if [[ ! "$stamp" =~ ^export\ const\ buildStamp\ =\ \{\ jobId:\ \'([A-Za-z0-9_-]+)\',\ builtAt:\ \'([0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z)\'\ \}\;$ ]]; then
    return 0
  fi
  NOTED_RELEASE="$name"
  NOTED_STAMP_ID="${BASH_REMATCH[1]}"
  NOTED_BUILT_AT="${BASH_REMATCH[2]}"
}

# Puts the site back on a release it had: the boxed build unit points dist at it and
# writes its stamp back, and nothing is built. The release and its stamp are the ones
# this script noted itself (note_live_release); the outcome is judged by the link, for
# that release, as a build's is.
# Usage: run_site_back <release-name> <stamp-id> <built-at>
run_site_back() {
  local release_name="$1" stamp_id="$2" built_at="$3"
  local astro_src_dir="$BUILD_SRC_DIR/my-tractstack"
  local unit="tractstack-build@${BUILD_SITE_ID}"
  local request="$BUILD_BASE_DIR/build-request.env"

  log "Going back to release $release_name (stamp $stamp_id) for site $BUILD_SITE_ID"
  if ! printf 'BUILD_MODE=back\nRELEASE_NAME=%s\nSTAMP_ID=%s\nBUILT_AT=%s\n' "$release_name" "$stamp_id" "$built_at" >"$request.tmp.$$" ||
    ! mv -f "$request.tmp.$$" "$request"; then
    log_error "Could not write the build request: $request"
    return 1
  fi
  local unit_status=0
  sudo systemctl start "$unit" || unit_status=$?
  rm -f "$request"
  if ! release_is_live "$astro_src_dir" "$release_name"; then
    log_error "The site did not go back to $release_name ($unit ended with status $unit_status)"
    return 1
  fi
  log "Live again: dist → releases/${release_name}"
  return 0
}

# Restarts the site's Astro server on its new release.
restart_astro() {
  local astro_service_name="tractstack-astro@${BUILD_SITE_ID}"
  if sudo systemctl restart "$astro_service_name"; then
    log "Restarted $astro_service_name"
  else
    log "Restart warning for $astro_service_name"
  fi
}

# Sysop Astro path: the package update, the install and the build, as one boxed run
build_astro_frontend() {
  local release_name="build-$(date +%s)"
  run_site_build build "$release_name" "$release_name"
}

# Author rebuild-frontend: no git pull, pnpm up, go build, or systemctl restart
process_rebuild_frontend() {
  local csv_file="$1"
  local jobs_dir
  local job_id="$CSV_JOB"
  local astro_src_dir

  if [[ -z "$job_id" ]]; then
    log_error "rebuild-frontend requires job parameter"
    rm -f "$csv_file"
    return 1
  fi
  # The id becomes a file name in the site's jobs folder. Every site's Go server can
  # write a trigger, so it is checked before it is used in a path.
  if [[ ! "$job_id" =~ ^[A-Za-z0-9_-]+$ ]]; then
    log_error "rebuild-frontend: job id is not a plain name"
    rm -f "$csv_file"
    return 1
  fi

  if ! determine_build_paths "$CSV_SITE"; then
    return 1
  fi

  astro_src_dir="$BUILD_SRC_DIR/my-tractstack"
  jobs_dir="$BUILD_JOBS_DIR"
  mkdir -p "$jobs_dir"
  JOB_STARTED_AT=$(iso_now)
  JOB_JSON="$jobs_dir/$job_id.json"
  JOB_LOG="$jobs_dir/$job_id.log"
  : >"$JOB_LOG"

  write_job_record "$JOB_JSON" "started"
  log "rebuild-frontend job=$job_id site=$CSV_SITE"

  write_job_record "$JOB_JSON" "building"

  if ! run_site_build rebuild "$job_id" "$job_id"; then
    write_job_record "$JOB_JSON" "failed" "\"log\":\"$JOB_LOG\""
    rm -f "$csv_file"
    prune_jobs "$jobs_dir"
    JOB_LOG=""
    JOB_JSON=""
    return 1
  fi

  local extras=()
  if [[ "${BUILD_WHITELIST_FAILED:-0}" -eq 1 ]]; then
    extras+=("\"whitelist\":\"failed\"")
  fi

  write_job_record "$JOB_JSON" "reloading" "${extras[@]}"

  restart_astro

  local reloaded_at
  reloaded_at=$(iso_now)
  local succeed_extras=("\"reloadedAt\":\"$reloaded_at\"")
  if [[ "${BUILD_WHITELIST_FAILED:-0}" -eq 1 ]]; then
    succeed_extras+=("\"whitelist\":\"failed\"")
  fi
  write_job_record "$JOB_JSON" "succeeded" "${succeed_extras[@]}"
  cp -f "$JOB_JSON" "$jobs_dir/latest.json.tmp.$$" && mv -f "$jobs_dir/latest.json.tmp.$$" "$jobs_dir/latest.json"
  rm -f "$csv_file"
  log "Removed processed file: $csv_file"

  prune_jobs "$jobs_dir"

  JOB_LOG=""
  JOB_JSON=""
  return 0
}

# A domains job queued by a site's Go server: its redirect domains are to be checked or
# changed. That needs root (certificates, nginx), which the concierge does not have: it
# has one sudo right, for exactly this line, and the script reads what is wanted from
# the job's own file in the site's folder and checks every word of it.
process_domains() {
  local csv_file="$1"
  local job_id="$CSV_JOB"
  local status=0

  # The trigger is done with whatever follows: left behind, it would run again.
  rm -f "$csv_file"

  if [[ -z "$job_id" ]]; then
    log_error "domains requires job parameter"
    return 1
  fi
  # The id becomes a file name in the site's folder and a word of a root command line.
  if [[ ! "$job_id" =~ ^[A-Za-z0-9_-]+$ ]]; then
    log_error "domains: job id is not a plain name"
    return 1
  fi
  if ! determine_build_paths "$CSV_SITE"; then
    return 1
  fi

  # A job that changes the site's own domain builds the frontend in its middle and may
  # have to put the present release back: which one that is, and its stamp, are noted
  # now, before anything is changed.
  note_live_release

  log "domains job=$job_id site=$CSV_SITE"
  sudo "$T8K_SCRIPTS_DIR/t8k-domains.sh" site "$CSV_SITE" --job "$job_id" --non-interactive || status=$?

  # Status 10: the script has prepared a change of the site's domain and asks for the
  # frontend to be built, which only the concierge can have done (in the site's box).
  # It is then called again and told how the build went. When that second call fails
  # (status 11: the script has put everything of its own back), the frontend is put back
  # here.
  if [[ $status -eq 10 ]]; then
    local built="--not-built"
    JOB_LOG="$BUILD_BASE_DIR/domain-jobs/$job_id.log"
    JOB_JSON=""
    if [[ -z "$NOTED_RELEASE" ]]; then
      log_error "The site's live release could not be read, so nothing is built: it could not be put back"
      echo "The site's live release could not be read, so nothing is built: it could not be put back." >>"$JOB_LOG" || true
    else
      # A build prunes old releases by their age: the one to go back to is made the
      # youngest of them first.
      touch "$BUILD_SRC_DIR/my-tractstack/releases/$NOTED_RELEASE" || true
      if run_site_build rebuild "$job_id" "$job_id"; then
        built="--built"
      fi
    fi
    status=0
    sudo "$T8K_SCRIPTS_DIR/t8k-domains.sh" site "$CSV_SITE" --job "$job_id" --non-interactive "$built" || status=$?
    # Whatever way the change did not happen, the site's domain is the one it had, and
    # so the frontend goes back to the release it had.
    if [[ $status -ne 0 && -n "$NOTED_RELEASE" ]] && ! release_is_live "$BUILD_SRC_DIR/my-tractstack" "$NOTED_RELEASE"; then
      run_site_back "$NOTED_RELEASE" "$NOTED_STAMP_ID" "$NOTED_BUILT_AT" || true
      restart_astro
    fi
    JOB_LOG=""
  fi

  if [[ $status -eq 0 ]]; then
    log "domains job $job_id done"
    return 0
  fi

  # The script writes the job's end itself. When it could not even be started (no such
  # script, no sudo right: a server whose scripts or rights are older than this site),
  # nothing was written, and the browser would wait for a state that never comes.
  local state_file="$BUILD_BASE_DIR/domain-jobs/$job_id.state.json"
  if [[ -d "$BUILD_BASE_DIR/domain-jobs" && ! -L "$BUILD_BASE_DIR/domain-jobs" ]] &&
    ! grep -qs '"status": *"\(succeeded\|failed\)"' "$state_file"; then
    printf '{"status":"failed","jobId":"%s","message":"%s"}\n' "$job_id" \
      "The job could not be run: this server's scripts or the t8k user's rights are older than this site. As root: /usr/local/lib/t8k/t8k-domains.sh server --sudo-rights" \
      >"$state_file.tmp.$$" && mv -f "$state_file.tmp.$$" "$state_file"
  fi
  log_error "domains job $job_id failed (status $status)"
  return 1
}

# Function to process a single build command
process_build_command() {
  local csv_file="$1"
  local csv_content

  log "Processing build command from: $csv_file"

  # Read CSV content
  if ! csv_content=$(cat "$csv_file" 2>/dev/null); then
    log_error "Failed to read CSV file: $csv_file"
    return 1
  fi

  # Parse CSV
  parse_csv "$csv_content"

  log "Parsed command - Site: $CSV_SITE, Command: $CSV_COMMAND, Job: $CSV_JOB"

  if [[ "$CSV_COMMAND" == "rebuild-frontend" ]]; then
    process_rebuild_frontend "$csv_file"
    return $?
  fi

  if [[ "$CSV_COMMAND" == "domains" ]]; then
    process_domains "$csv_file"
    return $?
  fi

  # Validate command
  if [[ "$CSV_COMMAND" != "build" ]]; then
    log_error "Unknown command: $CSV_COMMAND (only 'build', 'rebuild-frontend' and 'domains' are supported)"
    return 1
  fi

  # Determine build paths
  if ! determine_build_paths "$CSV_SITE"; then
    return 1
  fi

  log "Build paths - Source: $BUILD_SRC_DIR, Binary: $BUILD_BIN_DIR, Data: $BUILD_DATA_DIR"

  # Pull latest code from Git repositories
  log "Pulling latest code..."
  cd "$BUILD_SRC_DIR/tractstack-go" || {
    log_error "Failed to change directory to tractstack-go"
    return 1
  }
  git pull || {
    log_error "git pull failed for tractstack-go"
    return 1
  }

  log "Code pull successful."

  # Execute build process
  local build_success=true

  # Build Go backend
  if ! build_go_backend; then
    build_success=false
  fi

  # Build Astro frontend (release layout)
  if ! build_astro_frontend; then
    build_success=false
  fi

  if [[ "$build_success" == true ]]; then
    # Restart services
    log "Build successful. Restarting services..."
    local go_service_name="tractstack-go@${BUILD_SITE_ID}"

    if ! sudo systemctl restart "$go_service_name"; then
      log_error "Failed to restart $go_service_name"
      return 1
    fi
    log "Restarted $go_service_name"

    restart_astro

    log "Build and restart completed successfully for site $BUILD_SITE_ID"
    # Remove processed file
    rm -f "$csv_file" || true
    log "Removed processed file: $csv_file"
  else
    log_error "Build failed for site $BUILD_SITE_ID"
    return 1
  fi

  return 0
}

# Touch the heartbeat now and every HEARTBEAT_SECONDS until the concierge exits.
start_heartbeat() {
  mkdir -p "$(dirname "$HEARTBEAT_FILE")"
  touch "$HEARTBEAT_FILE"
  (
    # Stop at once when the concierge exits, without leaving a sleep behind.
    trap 'kill "$beat_sleep" 2>/dev/null; exit 0' TERM
    while true; do
      sleep "$HEARTBEAT_SECONDS" &
      beat_sleep=$!
      wait "$beat_sleep"
      touch "$HEARTBEAT_FILE"
    done
  ) &
  HEARTBEAT_PID=$!
  trap 'kill "$HEARTBEAT_PID" 2>/dev/null || true' EXIT
}

# Main function
main() {
  log "TractStack Build Concierge starting"

  # Ensure state directory exists
  if [[ ! -d "$STATE_DIR" ]]; then
    log_error "State directory not found: $STATE_DIR"
    exit 1
  fi

  start_heartbeat

  # Process build-*.csv files in name order (chronological for ULIDs), then look again:
  # a trigger written while a build was running is picked up by this same run. A
  # trigger that fails is deleted: left behind, it would run again before every later
  # build of any site. The failure is in the journal (and, for a rebuild, in the site's
  # job record); to try again, queue the build again. A file is also handled once per
  # run, so one that cannot be deleted cannot loop.
  declare -A handled=()
  local processed=0
  local failed=0
  local build_files file

  while true; do
    build_files=()
    while IFS= read -r -d '' file; do
      if [[ -z "${handled[$file]:-}" ]]; then
        build_files+=("$file")
      fi
    done < <(find "$STATE_DIR" -name "build-*.csv" -type f -print0 | sort -z)

    if [[ ${#build_files[@]} -eq 0 ]]; then
      break
    fi

    log "Found ${#build_files[@]} build file(s) to process"

    for file in "${build_files[@]}"; do
      handled["$file"]=1
      if process_build_command "$file"; then
        processed=$((processed + 1))
      else
        failed=$((failed + 1))
        log_error "Failed to process: $file"
        if rm -f "$file"; then
          log "Deleted the failed trigger: $file"
        else
          log_error "Could not delete the failed trigger: $file"
        fi
      fi
    done
  done

  if [[ $((processed + failed)) -eq 0 ]]; then
    log "No build files found in $STATE_DIR"
    exit 0
  fi

  log "Build processing complete - Processed: $processed, Failed: $failed"

  if [[ $failed -gt 0 ]]; then
    log_error "Some builds failed"
    exit 1
  fi

  log "All builds completed successfully"
  exit 0
}

# Run main only when executed, so tests can source the functions.
if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  main "$@"
fi
