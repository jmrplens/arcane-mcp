#!/usr/bin/env bash
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# scan-published-image.sh judges the image people pull, not one built here:
# Trivy over linux/amd64 and linux/arm64 of a published tag (D53).
#
# Usage:
#   scripts/scan-published-image.sh <repository>:<tag>
#
# vulns.yml runs it every week on ghcr.io/jmrplens/arcane-mcp:latest. It reads
# the registry without a credential and pulls nothing into a Docker daemon.
# Needs docker (buildx), jq and Trivy (TRIVY_BIN, default: trivy on PATH).
#
#   1. The tag is resolved once to the digest of its index, and that to the
#      digest of each platform's image: what is scanned and reported is named
#      by digest, so a tag that moves meanwhile changes nothing.
#   2. The policy is the one vulns.yml applies to the image built from main
#      (test/release holds them equal): a vulnerability with a fix, of medium
#      severity or above, in the OS packages or the binary's modules fails.
#   3. A platform is clean only on a report about that image that lists its OS
#      packages and the Go binary's modules. A registry that does not answer,
#      a platform the tag lacks or a scan that read nothing is "not judged",
#      and fails too.
#
# The summary of the job (GITHUB_STEP_SUMMARY), when there is one, gets the
# tag, the digests and each verdict, whatever they are.
set -euo pipefail

IMAGE="${1:?Usage: $0 <repository>:<tag>}"
REPOSITORY="${IMAGE%:*}"
TRIVY_BIN="${TRIVY_BIN:-trivy}"
PLATFORMS=(linux/amd64 linux/arm64)
DIGEST='^sha256:[0-9a-f]{64}$'

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

say() {
  printf '%s\n' "$1" | tee -a "${GITHUB_STEP_SUMMARY:-/dev/null}"
}

say "### Published image: $IMAGE"
say ""
if ! docker buildx imagetools inspect "$IMAGE" --format '{{json .Manifest}}' >"$WORK/index.json"; then
  say "Not judged: the registry gave no manifest for $IMAGE."
  exit 1
fi
index="$(jq -r '.digest // empty' "$WORK/index.json" || true)"
if ! [[ "$index" =~ $DIGEST ]]; then
  say "Not judged: the registry gave no digest for $IMAGE."
  exit 1
fi
say "Digest: \`$index\`"
say ""
say "| Platform | Image | Verdict |"
say "| --- | --- | --- |"

# judge scans one platform, prints its row, and fails unless it is clean. Its
# caller tests it, so set -e does not hold inside: every step is tested here,
# and only a count of exactly 0 is clean.
judge() {
  local platform="$1" digest ref report found
  report="$WORK/${platform#*/}.json"
  digest="$(jq -r --arg os "${platform%/*}" --arg arch "${platform#*/}" '
    [.manifests[]? | select(.platform.os == $os and .platform.architecture == $arch) | .digest]
    | if length == 1 then .[0] else empty end' "$WORK/index.json")"
  if ! [[ "$digest" =~ $DIGEST ]]; then
    say "| $platform | none | Not judged: the tag has no single image for it |"
    return 1
  fi
  ref="$REPOSITORY@$digest"
  # --image-src remote: the registry's image, never a local one.
  if ! "$TRIVY_BIN" image --image-src remote --ignore-unfixed --scanners vuln \
    --severity MEDIUM,HIGH,CRITICAL --no-progress --format json --output "$report" "$ref" >&2; then
    say "| $platform | \`$digest\` | Not judged: Trivy failed, its log says why |"
    return 1
  fi
  if ! jq -e --arg ref "$ref" --arg arch "${platform#*/}" '
    def packages($class): [.Results[]? | select(.Class == $class) | .Packages[]?] | length;
    .ArtifactName == $ref and .Metadata.ImageConfig.architecture == $arch
    and packages("os-pkgs") > 0 and packages("lang-pkgs") > 0' "$report" >/dev/null; then
    say "| $platform | \`$digest\` | Not judged: the report does not list the packages of this image |"
    return 1
  fi
  found="$(jq '[.Results[] | .Vulnerabilities[]?] | length' "$report")"
  if [ "$found" != 0 ]; then
    say "| $platform | \`$digest\` | **Vulnerabilities with a fix: $found**, listed in the log |"
    "$TRIVY_BIN" convert --format table "$report" >&2
    return 1
  fi
  say "| $platform | \`$digest\` | Clean: $(jq '[.Results[].Packages[]?] | length' "$report") packages, no vulnerability with a fix of medium severity or above |"
}

failed=0
for platform in "${PLATFORMS[@]}"; do
  judge "$platform" || failed=1
done
exit "$failed"
