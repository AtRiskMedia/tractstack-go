#!/bin/bash

# TractStack site build
# Installs and builds one site's frontend. It is run by tractstack-build@<site>.service,
# inside that site's box: it sees the site's frontend folder, the site's package store
# and the Go templates, and nothing else under /home. Everything that touches the
# frontend folder's contents happens here and not in the concierge, because a site's own
# code runs during its build and may leave anything behind in that folder.
#
# The concierge writes what to build to sites/<site>/build-request.env, which the unit
# loads into this script's environment:
#   BUILD_MODE      build (update the package, install, build),
#                   rebuild (install only when the package files changed, build), or
#                   back (build nothing: point dist at a release that is already there,
#                   named by the concierge, and write that release's stamp back)
#   RELEASE_NAME    the folder under releases/ to build into; for back, to go back to
#   STAMP_ID        the id compiled into the release
#   BUILT_AT        the time compiled into the release
#
# It ends by pointing dist at the new release. The concierge judges the build by that
# link and the release's entry file, and by nothing else.

set -euo pipefail

# A build moves the site to npm's latest astro-tractstack. false only while unreleased
# work is tried on a staging server from a packed file, and true again before the merge:
# a test in pkg/config fails on main while it is false.
UPDATE_FRONTEND_PACKAGE=false

# The site's own package store, beside the frontend folder.
STORE_DIR="${T8K_STORE_DIR:-../pnpm-store}"
SCRIPTS_DIR="${T8K_SCRIPTS_DIR:-/usr/local/lib/t8k}"
# Where the Go templates are, from the frontend folder (the whitelist reads them).
GO_TEMPLATES_DIR="${T8K_GO_TEMPLATES_DIR:-../tractstack-go/internal/presentation/templates}"
# What this script leaves for the concierge to pick up: the build's log and the
# Tailwind whitelist.
OUT_DIR=".t8k"

BUILD_MODE="${BUILD_MODE:-}"
RELEASE_NAME="${RELEASE_NAME:-}"
STAMP_ID="${STAMP_ID:-}"
BUILT_AT="${BUILT_AT:-}"

STAMP_FILE=""
STAMP_PREVIOUS=""

# Replaced whole (temp file, then rename), so Go never reads half of it.
write_stamp() {
  printf '%s\n' "$2" >"$1.tmp.$$" && mv -f "$1.tmp.$$" "$1"
}

# Until the release is swapped in, the previous stamp is put back when the build fails
# or is stopped.
restore_stamp() {
  if [[ -z "$STAMP_FILE" ]]; then
    return 0
  fi
  if [[ -n "$STAMP_PREVIOUS" ]]; then
    write_stamp "$STAMP_FILE" "$STAMP_PREVIOUS"
  else
    rm -f "$STAMP_FILE"
  fi
  STAMP_FILE=""
}

# Goes back to a release that is already there: dist points at it again and its stamp is
# written back. Nothing is installed or built. The release and the stamp are named by the
# concierge in the build request, which lies outside this folder; nothing this folder
# says about itself is asked.
site_back() {
  mkdir -p "$OUT_DIR"
  exec > >(tee "$OUT_DIR/build.log") 2>&1
  echo "Site build: mode back, to release ${RELEASE_NAME}, stamp ${STAMP_ID}"
  if [[ -L releases ]] || [[ ! -d "releases/${RELEASE_NAME}" ]] || [[ -L "releases/${RELEASE_NAME}" ]] ||
    [[ ! -f "releases/${RELEASE_NAME}/server/entry.mjs" ]]; then
    echo "ERROR: releases/${RELEASE_NAME} is not a release of this site (dist left unchanged)" >&2
    return 1
  fi
  mkdir -p src/generated
  write_stamp "src/generated/buildStamp.ts" "export const buildStamp = { jobId: '${STAMP_ID}', builtAt: '${BUILT_AT}' };"
  ln -sfn "releases/${RELEASE_NAME}" dist.tmp && mv -Tf dist.tmp dist
  echo "Swapped dist → releases/${RELEASE_NAME}"
  return 0
}

site_build() {
  if [[ "$BUILD_MODE" != "build" && "$BUILD_MODE" != "rebuild" && "$BUILD_MODE" != "back" ]]; then
    echo "ERROR: BUILD_MODE is '${BUILD_MODE}', not build, rebuild or back" >&2
    return 1
  fi
  if [[ ! "$RELEASE_NAME" =~ ^[A-Za-z0-9_-]+$ ]] || [[ ! "$STAMP_ID" =~ ^[A-Za-z0-9_-]+$ ]]; then
    echo "ERROR: RELEASE_NAME or STAMP_ID is missing or not a plain name" >&2
    return 1
  fi
  if [[ ! "$BUILT_AT" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$ ]]; then
    echo "ERROR: BUILT_AT is missing or not a time" >&2
    return 1
  fi
  if [[ ! -f package.json ]]; then
    echo "ERROR: $(pwd) holds no package.json: not a site's frontend folder" >&2
    return 1
  fi
  if [[ "$BUILD_MODE" == "back" ]]; then
    site_back
    return
  fi

  # The log of this build, for the concierge to hand to the job that asked for it.
  rm -rf "$OUT_DIR"
  mkdir -p "$OUT_DIR"
  exec > >(tee "$OUT_DIR/build.log") 2>&1

  echo "Site build: mode ${BUILD_MODE}, release ${RELEASE_NAME}, stamp ${STAMP_ID}"

  # First-run conversion: real dist directory → releases/legacy + symlink
  if [[ -d dist && ! -L dist ]]; then
    echo "Converting dist directory to releases/legacy + symlink"
    mkdir -p releases && mv dist releases/legacy && ln -s releases/legacy dist
  fi
  mkdir -p src/generated releases

  if [[ "$BUILD_MODE" == "build" ]]; then
    if [[ "$UPDATE_FRONTEND_PACKAGE" == true ]]; then
      echo "Updating astro-tractstack to the latest version..."
      pnpm up astro-tractstack --latest --store-dir "$STORE_DIR"
    else
      echo "Testing build: astro-tractstack is left at the version installed"
    fi
    # Not frozen: the build unit sets CI=true, under which pnpm would refuse to bring
    # the lockfile up to a package.json that was changed (a clone, a hand edit).
    pnpm install --no-frozen-lockfile --store-dir "$STORE_DIR"
    touch releases/.last-install
  elif [[ package.json -nt releases/.last-install ]] || [[ pnpm-lock.yaml -nt releases/.last-install ]]; then
    echo "package.json or lockfile newer than releases/.last-install; running pnpm install --frozen-lockfile"
    pnpm install --frozen-lockfile --store-dir "$STORE_DIR"
    touch releases/.last-install
  else
    echo "Skipping pnpm install (lockfile not newer than releases/.last-install)"
  fi

  # The build stamp is compiled into the release, so it is written before the build.
  # The file also tells Go which build is live.
  local stamp_file="src/generated/buildStamp.ts"
  STAMP_PREVIOUS=$(cat "$stamp_file" 2>/dev/null || true)
  STAMP_FILE="$stamp_file"
  write_stamp "$stamp_file" "export const buildStamp = { jobId: '${STAMP_ID}', builtAt: '${BUILT_AT}' };"

  if ! pnpm build --outDir "releases/${RELEASE_NAME}"; then
    echo "ERROR: Astro build failed (symlink left unchanged; stamp put back)" >&2
    return 1
  fi
  if [[ ! -f "releases/${RELEASE_NAME}/server/entry.mjs" ]]; then
    echo "ERROR: Release entry missing: releases/${RELEASE_NAME}/server/entry.mjs (symlink left unchanged; stamp put back)" >&2
    return 1
  fi

  ln -sfn "releases/${RELEASE_NAME}" dist.tmp && mv -Tf dist.tmp dist
  # The new release is live, and so is its stamp.
  STAMP_FILE=""
  echo "Swapped dist → releases/${RELEASE_NAME}"

  # The Tailwind whitelist is read from the built files, so it is made here too. A
  # failure does not undo the release; the concierge reports it.
  echo "Extracting Tailwind whitelist from built assets..."
  if python3 "$SCRIPTS_DIR/extractTailwindWhitelist.py" dist "$OUT_DIR/tailwindWhitelist.json" "$GO_TEMPLATES_DIR"; then
    echo "Tailwind whitelist extracted successfully"
  else
    echo "ERROR: Failed to extract Tailwind whitelist" >&2
    rm -f "$OUT_DIR/tailwindWhitelist.json"
  fi
  return 0
}

main() {
  trap restore_stamp EXIT
  site_build
}

# Run main only when executed, so tests can source the functions.
if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  main "$@"
fi
