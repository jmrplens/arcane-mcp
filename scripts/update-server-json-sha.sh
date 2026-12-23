#!/usr/bin/env bash
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# update-server-json-sha.sh stamps server.json (the MCP Registry entry) for
# one release: the version, the three .mcpb bundles' download URLs and
# SHA-256, the image pinned by digest, and the npm, PyPI and NuGet versions.
#
# Usage: scripts/update-server-json-sha.sh <version> <mcpb-dir> <oci-digest> [registries]
#
#   <version>     X.Y.Z (the release tag without its v)
#   <mcpb-dir>    directory holding arcane-mcp-{darwin,windows,linux}.mcpb, the
#                 bundles scripts/build-mcpb.sh packed for this release
#   <oci-digest>  sha256:<64 hex>, the image index publish-image.yml pushed
#   [registries]  comma-separated image registries to declare (default
#                 ghcr.io,docker.io); an oci entry for any other is dropped,
#                 since the registry would fail to fetch an image that was not
#                 pushed there
#
# SERVER_JSON names the file (default server.json); it is rewritten in place
# only after every check passed. The committed server.json carries all-zero
# placeholders for the hashes and the digest; a stamped one must carry none.
#
# Checks: each bundle exists, is a zip whose manifest has this version and
# lists exactly its own platform; every mcpb entry of server.json names one of
# the three systems and gets that bundle; the result has one mcpb entry per
# system, an oci entry per declared registry, the npm launcher, the PyPI
# package and the NuGet tool once each, and no placeholder left.
set -euo pipefail

VERSION="${1:?Usage: $0 <version> <mcpb-dir> <oci-digest> [registries]}"
MCPB_DIR="${2:?Usage: $0 <version> <mcpb-dir> <oci-digest> [registries]}"
DIGEST="${3:?Usage: $0 <version> <mcpb-dir> <oci-digest> [registries]}"
REGISTRIES="${4:-ghcr.io,docker.io}"
SERVER_JSON="${SERVER_JSON:-server.json}"
REPO_URL="https://github.com/jmrplens/arcane-mcp"
IMAGE_PATH="jmrplens/arcane-mcp"
ZERO="$(printf '0%.0s' $(seq 1 64))"

err() { echo "ERROR: $*" >&2; exit 1; }
[[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || err "version '$VERSION' is not X.Y.Z"
[[ "$DIGEST" =~ ^sha256:[0-9a-f]{64}$ ]] || err "digest '$DIGEST' is not sha256:<64 hex>"
[[ "$DIGEST" != "sha256:$ZERO" ]] || err "the digest is the placeholder"
[[ -f "$SERVER_JSON" ]] || err "$SERVER_JSON not found"
for tool in jq unzip sha256sum; do command -v "$tool" >/dev/null || err "$tool is required"; done

# platform_of maps a system to its mcpb platform name (a function, not an
# associative array: macOS ships bash 3.2, which has none).
platform_of() { case "$1" in windows) echo win32 ;; *) echo "$1" ;; esac; }
hashes='{}'
for os in darwin windows linux; do
  file="$MCPB_DIR/arcane-mcp-$os.mcpb"
  [[ -f "$file" ]] || err "$file not found"
  manifest="$(unzip -p "$file" manifest.json 2>/dev/null)" || err "$file has no manifest.json"
  got="$(jq -r '.version' <<< "$manifest")"
  [[ "$got" == "$VERSION" ]] || err "$file: manifest version $got, expected $VERSION"
  got="$(jq -c '.compatibility.platforms' <<< "$manifest")"
  platform="$(platform_of "$os")"
  [[ "$got" == "[\"$platform\"]" ]] || err "$file: compatibility.platforms $got, expected [\"$platform\"]"
  hashes="$(jq -c --arg os "$os" --arg sha "$(sha256sum "$file" | cut -d' ' -f1)" '.[$os] = $sha' <<< "$hashes")"
done

registries_json="$(tr ',' '\n' <<< "$REGISTRIES" | sed '/^$/d' | jq -R . | jq -sc .)"
[[ "$registries_json" != "[]" ]] || err "no image registry to declare"

stamped="$(jq --arg v "$VERSION" --arg base "$REPO_URL/releases/download/v$VERSION/" \
  --arg image "$IMAGE_PATH" --arg digest "$DIGEST" \
  --argjson hashes "$hashes" --argjson registries "$registries_json" '
  .version = $v
  | .packages |= map(
      if .registryType == "mcpb" then
        (.identifier | capture("arcane-mcp-(?<os>darwin|windows|linux)\\.mcpb$").os // error("mcpb entry \(.identifier) names no system")) as $os
        | .identifier = $base + "arcane-mcp-" + $os + ".mcpb"
        | .version = $v
        | .fileSha256 = $hashes[$os]
      elif .registryType == "npm" or .registryType == "pypi" or .registryType == "nuget" then
        .version = $v
      elif .registryType == "oci" then
        (.identifier | split("/")[0]) as $reg
        | if ($reg | IN($registries[])) then .identifier = "\($reg)/\($image):\($v)@\($digest)" else empty end
      else . end)
' "$SERVER_JSON")" || err "could not stamp $SERVER_JSON"

problems="$(jq -r --arg zero "$ZERO" --argjson registries "$registries_json" '
  [.packages[] | select(.registryType == "mcpb") | .identifier | capture("arcane-mcp-(?<os>[a-z]+)\\.mcpb$").os] as $oses
  | [.packages[] | select(.registryType == "oci") | .identifier | split("/")[0]] as $regs
  | (("darwin", "windows", "linux") | . as $os | select([$oses[] | select(. == $os)] | length != 1) | "\($os) is not declared exactly once"),
    ($registries[] | . as $r | select([$regs[] | select(. == $r)] | length != 1) | "\($r) is not declared exactly once"),
    (select([.packages[] | select(.registryType == "npm" and .identifier == "@jmrp.io/arcane-mcp")] | length != 1) | "the npm launcher is not declared exactly once"),
    (select([.packages[] | select(.registryType == "pypi" and .identifier == "jmrplens-arcane-mcp")] | length != 1) | "the PyPI package is not declared exactly once"),
    (select([.packages[] | select(.registryType == "nuget" and .identifier == "jmrplens-arcane-mcp")] | length != 1) | "the NuGet tool is not declared exactly once"),
    (tostring | select(contains($zero)) | "a placeholder is left")
' <<< "$stamped")"
[[ -z "$problems" ]] || err "$(tr '\n' ';' <<< "$problems")"

printf '%s\n' "$stamped" > "$SERVER_JSON"
echo "stamped $SERVER_JSON for $VERSION: $(jq -r '[.packages[].identifier] | join(", ")' "$SERVER_JSON")"
