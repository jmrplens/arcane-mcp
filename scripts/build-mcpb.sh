#!/usr/bin/env bash
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# build-mcpb.sh packs the Claude Desktop extension bundles (.mcpb) from the
# release's raw binaries.
#
# Usage: scripts/build-mcpb.sh <version> <assets-dir> [out-dir]
#
#   <version>     release version without its v (3.0.0)
#   <assets-dir>  the release assets, named as GoReleaser uploads them (the
#                 release-dist artifact, or dist/assets after
#                 `make release-snapshot` and staging): arcane-mcp-darwin-universal,
#                 arcane-mcp-windows-amd64.exe, arcane-mcp-linux-amd64,
#                 arcane-mcp-linux-arm64
#   [out-dir]     where the bundles go (default: <assets-dir>)
#
# Bundles:
#   arcane-mcp-darwin.mcpb    macOS: the universal binary (arm64 + amd64)
#   arcane-mcp-windows.mcpb   Windows: the amd64 executable (Windows on Arm
#                             runs it under emulation)
#   arcane-mcp-linux.mcpb     Linux: launch.sh and both Linux binaries
#   arcane-mcp.mcpb           all three, one download for any system
#
# The three per-OS bundles are the ones server.json declares; each manifest
# lists only its platform (mcpb/platform.jq). Every bundle has one layout:
#
#   manifest.json  icon.png  LICENSE  THIRD_PARTY_NOTICES
#   server/arcane-mcp                         darwin universal
#   server/arcane-mcp.exe                     windows amd64
#   server/linux/launch.sh                    picks the binary by uname -m
#   server/linux/arcane-mcp-linux-{amd64,arm64}
#
# A .mcpb is a zip with manifest.json at its root. Entries are written in a
# fixed order with fixed modes and timestamps, so the same inputs give the
# same bytes (server.json carries each bundle's SHA-256). Each archive is
# then read back and checked: its entries, the execute bits Desktop restores,
# and every path its manifest names. A failed check removes every bundle.
set -euo pipefail

VERSION="${1:?Usage: $0 <version> <assets-dir> [out-dir]}"
ASSETS="${2:?Usage: $0 <version> <assets-dir> [out-dir]}"
OUT="${3:-$ASSETS}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"

[[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "ERROR: version '$VERSION' is not X.Y.Z" >&2; exit 2; }
for tool in jq zip unzip; do
  command -v "$tool" >/dev/null || { echo "ERROR: $tool is required" >&2; exit 2; }
done

MANIFEST="$ROOT/mcpb/manifest.json"
PLATFORM_JQ="$ROOT/mcpb/platform.jq"
COMMON=(manifest.json icon.png LICENSE THIRD_PARTY_NOTICES)
DARWIN=(server/arcane-mcp)
WINDOWS=(server/arcane-mcp.exe)
LINUX=(server/linux/launch.sh server/linux/arcane-mcp-linux-amd64 server/linux/arcane-mcp-linux-arm64)

# source_of prints the file a bundle entry is copied from. A function rather
# than an associative array: macOS ships bash 3.2, which has none.
source_of() {
  case "$1" in
    icon.png) echo "$ROOT/site/public/logo-512.png" ;;
    LICENSE) echo "$ROOT/LICENSE" ;;
    THIRD_PARTY_NOTICES) echo "$ROOT/THIRD_PARTY_NOTICES" ;;
    server/arcane-mcp) echo "$ASSETS/arcane-mcp-darwin-universal" ;;
    server/arcane-mcp.exe) echo "$ASSETS/arcane-mcp-windows-amd64.exe" ;;
    server/linux/launch.sh) echo "$ROOT/mcpb/linux/launch.sh" ;;
    server/linux/arcane-mcp-linux-amd64) echo "$ASSETS/arcane-mcp-linux-amd64" ;;
    server/linux/arcane-mcp-linux-arm64) echo "$ASSETS/arcane-mcp-linux-arm64" ;;
    *) echo "ERROR: no source for $1" >&2; exit 1 ;;
  esac
}

# sha256_of prints a file's SHA-256: sha256sum (GNU coreutils), or shasum on
# a macOS without it.
sha256_of() {
  if command -v sha256sum >/dev/null; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi
}

for f in "$MANIFEST" "$PLATFORM_JQ"; do
  [[ -f "$f" ]] || { echo "ERROR: $f not found" >&2; exit 1; }
done
for entry in "${COMMON[@]}" "${DARWIN[@]}" "${WINDOWS[@]}" "${LINUX[@]}"; do
  [[ "$entry" == manifest.json ]] && continue
  f="$(source_of "$entry")"
  [[ -f "$f" ]] || { echo "ERROR: $f not found" >&2; exit 1; }
done
TARGETS=(darwin windows linux universal)

output_of() {
  if [[ "$1" == universal ]]; then echo "$OUT/arcane-mcp.mcpb"; else echo "$OUT/arcane-mcp-$1.mcpb"; fi
}
mkdir -p "$OUT"
OUT="$(cd "$OUT" && pwd)"
OUTPUTS=()
for t in "${TARGETS[@]}"; do OUTPUTS+=("$(output_of "$t")"); done
rm -f "${OUTPUTS[@]}"
STAGING="$(mktemp -d)"
trap 'rm -rf "$STAGING"; rm -f "${OUTPUTS[@]}"' EXIT

# select_target sets ENTRIES (archive order), PLATFORM (the per-OS manifest's
# platform, empty for the universal one) and PLATFORMS (what the manifest
# must list).
select_target() {
  case "$1" in
    darwin) ENTRIES=("${COMMON[@]}" "${DARWIN[@]}"); PLATFORM=darwin; PLATFORMS='["darwin"]' ;;
    windows) ENTRIES=("${COMMON[@]}" "${WINDOWS[@]}"); PLATFORM=win32; PLATFORMS='["win32"]' ;;
    linux) ENTRIES=("${COMMON[@]}" "${LINUX[@]}"); PLATFORM=linux; PLATFORMS='["linux"]' ;;
    universal)
      ENTRIES=("${COMMON[@]}" "${DARWIN[@]}" "${WINDOWS[@]}" "${LINUX[@]}")
      PLATFORM=""
      PLATFORMS='["darwin","win32","linux"]'
      ;;
  esac
}

pack() {
  local output="$1" stage entry
  stage="$STAGING/$(basename "$output" .mcpb)"
  mkdir -p "$stage"
  if [[ -z "$PLATFORM" ]]; then
    jq --arg v "$VERSION" '.version = $v' "$MANIFEST" > "$stage/manifest.json"
  else
    jq --arg platform "$PLATFORM" -f "$PLATFORM_JQ" "$MANIFEST" | jq --arg v "$VERSION" '.version = $v' > "$stage/manifest.json"
  fi
  for entry in "${ENTRIES[@]}"; do
    [[ "$entry" == manifest.json ]] && continue
    mkdir -p "$stage/$(dirname "$entry")"
    cp "$(source_of "$entry")" "$stage/$entry"
  done
  (
    cd "$stage"
    chmod 0644 "${ENTRIES[@]}"
    for entry in "${ENTRIES[@]}"; do
      case "$entry" in server/*) chmod 0755 "$entry" ;; esac
    done
    find . -exec touch -t 198001010000 {} +
    zip -q -X -D "$output" "${ENTRIES[@]}"
  )
}

failures=0
fail() {
  echo "ERROR: $1" >&2
  failures=$((failures + 1))
}

check() {
  local output="$1" expected actual entry mode problems entries_json
  expected="$(printf '%s\n' "${ENTRIES[@]}")"
  actual="$(unzip -Z1 "$output")"
  [[ "$actual" == "$expected" ]] || fail "$output: entries differ from the expected list"
  for entry in "${ENTRIES[@]}"; do
    case "$entry" in
      server/*)
        mode="$(unzip -Z "$output" "$entry" | awk -v n="$entry" '$NF == n { print $1, $3 }')"
        [[ "$mode" == "-rwxr-xr-x unx" ]] || fail "$output: $entry is recorded as '$mode', not '-rwxr-xr-x unx'"
        ;;
    esac
  done
  entries_json="$(printf '%s\n' "${ENTRIES[@]}" | jq -R . | jq -s .)"
  problems="$(unzip -p "$output" manifest.json | jq -r --arg v "$VERSION" --argjson entries "$entries_json" --argjson platforms "$PLATFORMS" '
    (.server.mcp_config.platform_overrides // {}) as $o
    | ([ .server.mcp_config.command, (.server.mcp_config.args // [])[], ($o[] | .command, (.args // [])[]) ]
       | map(select(type == "string" and startswith("${__dirname}/")) | ltrimstr("${__dirname}/"))) as $named
    | [
        (if $named == [] then "the manifest names no path in the bundle" else empty end),
        ($named[] | select(IN($entries[]) | not) | "the manifest names \(.), which is not in the archive"),
        (.server.entry_point | select(IN($entries[]) | not) | "server.entry_point \(.) is not in the archive"),
        (.icon | select(IN($entries[]) | not) | "icon \(.) is not in the archive"),
        (select(.version != $v) | "manifest version \(.version), expected \($v)"),
        (select(.compatibility.platforms != $platforms) | "compatibility.platforms is \(.compatibility.platforms), expected \($platforms)"),
        ($o | keys[] | select(IN($platforms[]) | not) | "platform_overrides.\(.) for a platform the bundle does not serve"),
        ($o | to_entries[] | select(.value | has("env")) | "platform_overrides.\(.key) declares env, which would replace the base env")
      ] | .[]' 2>&1)" || { fail "$output: the manifest could not be read: $problems"; problems=""; }
  if [[ -n "$problems" ]]; then
    while IFS= read -r line; do fail "$output: $line"; done <<< "$problems"
  fi
}

ROWS=()
for t in "${TARGETS[@]}"; do
  output="$(output_of "$t")"
  select_target "$t"
  pack "$output"
  check "$output"
  size="$(stat -c %s "$output" 2>/dev/null || stat -f %z "$output")"
  unpacked="$(unzip -Zt "$output" | awk '{ print $3 }')"
  echo "$(basename "$output"): $size bytes, $unpacked unpacked, sha256 $(sha256_of "$output")"
  ROWS+=("| \`$(basename "$output")\` | $size | $unpacked |")
done

if [[ "$failures" -ne 0 ]]; then
  echo "ERROR: $failures check(s) failed; no bundle is kept" >&2
  exit 1
fi
trap 'rm -rf "$STAGING"' EXIT

if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
  {
    echo "### Claude Desktop extension bundles $VERSION"
    echo
    echo "| Bundle | Bytes | Unpacked |"
    echo "| --- | ---: | ---: |"
    printf '%s\n' "${ROWS[@]}"
  } >> "$GITHUB_STEP_SUMMARY"
fi
