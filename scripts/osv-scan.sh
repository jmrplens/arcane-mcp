#!/usr/bin/env bash
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# osv-scan.sh holds every dependency lockfile the repository tracks to
# OSV.dev's advisories (D53).
#
# Usage:
#   scripts/osv-scan.sh [repository-root]
#
# OSV_SCANNER names the osv-scanner binary (default: osv-scanner on PATH);
# `make check-dependency-vulns` fetches the pinned release, checks its
# SHA-256 and passes it here.
#
# The lockfiles are those git tracks under the root whose names OSV-Scanner
# reads (go.mod, pnpm-lock.yaml, package-lock.json, yarn.lock, poetry.lock,
# uv.lock, Cargo.lock, requirements*.txt and any .txt under a requirements/
# directory), so a lockfile added later is
# scanned without editing this script. Two scans:
#
#   1. Every advisory, of any severity, fails the scan unless osv-scanner.toml
#      at the root sets it aside ([[IgnoredVulns]]: id, ignoreUntil, reason).
#      Go is read at module grain (--no-call-analysis=go): govulncheck, in
#      ci.yml and in the weekly vulns.yml, says whether the code calls it.
#   2. With no allow list at all (--config /dev/null), the scan fails on any
#      malicious-package advisory: an id or alias starting with MAL-, which
#      no entry of osv-scanner.toml can set aside.
#
# Each scan must report reading every lockfile; one OSV-Scanner could not
# read, or an OSV.dev that did not answer, fails the run.
set -euo pipefail

ROOT="${1:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
OSV="${OSV_SCANNER:-osv-scanner}"
# cd -P resolves a symlinked checkout, so $ROOT is the physical path that
# OSV-Scanner (os.Getwd) prints in its "Scanned" lines.
cd -P "$ROOT"
ROOT="$(pwd)"

LOCKS=()
NAMES=()
while IFS= read -r file; do
  case "${file##*/}" in
    go.mod | pnpm-lock.yaml | package-lock.json | yarn.lock | poetry.lock | uv.lock | Cargo.lock)
      LOCKS+=(-L "$file")
      ;;
    requirements*.txt)
      LOCKS+=(-L "requirements.txt:$file")
      ;;
    *.txt)
      # A pip lock under a requirements/ directory
      # (.github/requirements/pypi-upload.txt).
      case "$file" in
        requirements/* | */requirements/*) LOCKS+=(-L "requirements.txt:$file") ;;
        *) continue ;;
      esac
      ;;
    *) continue ;;
  esac
  NAMES+=("$file")
done < <(git ls-files)
if [ "${#NAMES[@]}" -eq 0 ]; then
  echo "osv-scan: git tracks no lockfile under $ROOT" >&2
  exit 1
fi
if [ ! -f osv-scanner.toml ]; then
  echo "osv-scan: $ROOT/osv-scanner.toml is missing (the allow list, even when empty)" >&2
  exit 1
fi

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

# scan runs OSV-Scanner with the given config and output format, writing the
# report to $WORK/$1.out and the log to $WORK/$1.log; it returns 0 (nothing
# found) or 1 (advisories found) and fails on anything else, and on a
# lockfile the log does not report reading.
scan() {
  local name="$1" config="$2" format="$3" status=0 file line
  "$OSV" scan source --no-call-analysis=go --config "$config" --format "$format" "${LOCKS[@]}" \
    >"$WORK/$name.out" 2>"$WORK/$name.log" || status=$?
  if [ "$status" -gt 1 ]; then
    cat "$WORK/$name.log" "$WORK/$name.out" >&2
    echo "osv-scan: the $name scan reached no verdict (osv-scanner exit $status)" >&2
    exit 1
  fi
  for file in "${NAMES[@]}"; do
    # The progress lines go to stdout with the table format and to stderr
    # with JSON, so both are read (no pipe: under pipefail grep -q leaving
    # early would fail the cat). A lockfile read as no package at all (one
    # OSV-Scanner could not parse) counts as not read.
    line="$(grep -hF "Scanned $ROOT/$file file and found " "$WORK/$name.out" "$WORK/$name.log" || true)"
    if ! [[ "$line" =~ found\ [1-9][0-9]*\ package ]]; then
      cat "$WORK/$name.out" "$WORK/$name.log" >&2
      echo "osv-scan: the $name scan did not report reading $file (or found no package in it)" >&2
      exit 1
    fi
  done
  return "$status"
}

echo "osv-scan: ${#NAMES[@]} lockfiles: ${NAMES[*]}"
failed=0
if scan advisories osv-scanner.toml table; then
  echo "osv-scan: no advisory beyond those osv-scanner.toml sets aside"
else
  cat "$WORK/advisories.out"
  echo "osv-scan: advisories found (fix the version, or set one aside in osv-scanner.toml with its reason and a review date)" >&2
  failed=1
fi

scan malicious /dev/null json || true
mal="$(jq -r '[.results[]?.packages[]? | .package as $p | .vulnerabilities[]?
  | ([.id] + (.aliases // []) | map(select(startswith("MAL-")))) as $mal
  | select($mal | length > 0)
  | "\($p.ecosystem) \($p.name) \($p.version): \($mal | join(", "))"] | unique | .[]' "$WORK/malicious.out")"
if [ -n "$mal" ]; then
  printf '%s\n' "$mal"
  echo "osv-scan: a malicious-package advisory (MAL-) names a locked package; no allow list sets one aside" >&2
  failed=1
else
  echo "osv-scan: no malicious-package advisory"
fi
exit "$failed"
