#!/usr/bin/env bash
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# publish-npm.sh publishes the npm distribution build-npm.mjs assembled (and
# validate-npm.mjs checked): the six platform packages first, then the
# launcher that pins them, so an install between the two never finds the
# launcher pointing at packages that are not on the registry yet.
#
# Usage: scripts/publish-npm.sh <out-dir> <version> [--tag <dist-tag>] [--provenance] [--dry-run]
#
#   <out-dir>     what build-npm.mjs wrote (manifest.json lists the packages in
#                 publish order); it is published as it is, never rebuilt
#   <version>     the version every package must carry
#   --tag         the dist-tag (npm's default is latest; the release workflow
#                 passes latest for the newest release and release-X.Y for a
#                 backport, so `npm install` keeps resolving the newest)
#   --provenance  attach npm provenance (CI, under trusted publishing)
#   --dry-run     publish nothing: pack each package as npm publish would
#
# A version already on the registry is skipped, so a re-run after a partial
# failure finishes the set instead of failing on npm's 403. Authentication is
# npm's own: OIDC trusted publishing in the release workflow, or `npm login`
# for the one-time bootstrap (site: development/release, "npm"); this script
# never sees a credential.
set -euo pipefail

USAGE="Usage: $0 <out-dir> <version> [--tag <dist-tag>] [--provenance] [--dry-run]"
OUT="${1:?$USAGE}"
VERSION="${2:?$USAGE}"
shift 2
TAG=()
PROVENANCE=()
DRY_RUN=0
while [ $# -gt 0 ]; do
  case "$1" in
    --tag)
      [ $# -ge 2 ] && [ -n "$2" ] && [[ "$2" != --* ]] || { echo "--tag needs a dist-tag" >&2; exit 2; }
      TAG=(--tag "$2")
      shift
      ;;
    --provenance) PROVENANCE=(--provenance) ;;
    --dry-run) DRY_RUN=1 ;;
    *) echo "unknown option: $1" >&2; echo "$USAGE" >&2; exit 2 ;;
  esac
  shift
done

MANIFEST="$OUT/manifest.json"
[ -f "$MANIFEST" ] || { echo "ERROR: $MANIFEST not found: run scripts/build-npm.mjs first" >&2; exit 1; }
built="$(node -p "require('$(cd "$OUT" && pwd)/manifest.json').version")"
[ "$built" = "$VERSION" ] || { echo "ERROR: $OUT holds version $built, not $VERSION" >&2; exit 1; }

mapfile -t DIRS < <(node -e "for (const p of require('$(cd "$OUT" && pwd)/manifest.json').packages) console.log(p.dir)")
[ "${#DIRS[@]}" -eq 7 ] || { echo "ERROR: $MANIFEST lists ${#DIRS[@]} packages, not 7" >&2; exit 1; }

for rel in "${DIRS[@]}"; do
  dir="$OUT/$rel"
  name="$(node -p "require('$(cd "$dir" && pwd)/package.json').name")"
  version="$(node -p "require('$(cd "$dir" && pwd)/package.json').version")"
  [ "$version" = "$VERSION" ] || { echo "ERROR: $name in $dir is $version, not $VERSION" >&2; exit 1; }
  if [ "$DRY_RUN" -eq 1 ]; then
    echo "dry run: $name@$VERSION"
    npm pack --dry-run --ignore-scripts "$dir"
    continue
  fi
  # `npm view` prints the version when it exists and nothing when it does not.
  if [ "$(npm view "$name@$VERSION" version 2>/dev/null || true)" = "$VERSION" ]; then
    echo "$name@$VERSION is already published; skipped"
    continue
  fi
  echo "publishing $name@$VERSION ${TAG[*]-}"
  npm publish "$dir" --access public --ignore-scripts ${TAG[@]+"${TAG[@]}"} ${PROVENANCE[@]+"${PROVENANCE[@]}"}
done
echo "npm: ${#DIRS[@]} packages at $VERSION"
