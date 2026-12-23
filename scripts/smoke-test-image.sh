#!/usr/bin/env bash
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# smoke-test-image.sh starts the container image on every platform it is
# built for and checks that it is the image a release promises: it runs,
# reports the expected version, speaks MCP over stdio and serves Streamable
# HTTP, records its version where SBOM scanners read it, and carries its
# license texts. Nothing it does needs Arcane, credentials or the network: the
# server is given a dummy ARCANE_URL and API key, and neither initialize,
# tools/list nor /healthz calls Arcane.
#
# Usage:
#   scripts/smoke-test-image.sh <expected-version> <image>=<platform> [...]
#
#   scripts/smoke-test-image.sh 3.0.0 \
#     arcane-mcp:smoke-amd64=linux/amd64 arcane-mcp:smoke-arm64=linux/arm64
#
# A platform other than the host's needs QEMU binfmt registered
# (docker/setup-qemu-action in CI). Containers are named
# ${SMOKE_PREFIX:-arcane-mcp-smoke}-<pid>-<n> and removed on exit.
#
# Checks, per image:
#   1. `--version` prints "arcane-mcp <version> (<commit>, <date>)";
#   2. the labels: org.opencontainers.image.version is the version and
#      io.modelcontextprotocol.server.name is io.github.jmrplens/arcane-mcp;
#      the image runs as a non-root user;
#   3. the binary's build information records -X ...version.Version=<version>
#      (what syft reads to give the server a versioned purl);
#   4. /usr/share/licenses/arcane-mcp holds this repository's LICENSE and
#      THIRD_PARTY_NOTICES, byte for byte;
#   5. stdio: initialize answers serverInfo arcane-mcp <version>, and
#      tools/list lists arcane_find_action and arcane_execute_action;
#   6. HTTP (ARCANE_MCP_HTTP_ADDR=:8080): /healthz answers ok, and an MCP
#      initialize POSTed to /mcp answers serverInfo arcane-mcp <version>;
#      the HEALTHCHECK's `arcane-mcp --probe` exits 0 inside the container
#      (and `--probe --ready` 1, the dummy Arcane being unreachable), and 0
#      in a stdio container.
set -euo pipefail

VERSION="${1:?Usage: $0 <expected-version> <image>=<platform> [...]}"
shift
if [ "$#" -eq 0 ]; then
  echo "ERROR: name at least one <image>=<platform> pair" >&2
  exit 2
fi
for tool in docker jq curl; do
  command -v "$tool" >/dev/null || { echo "ERROR: $tool is required" >&2; exit 2; }
done

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
PREFIX="${SMOKE_PREFIX:-arcane-mcp-smoke}-$$"
MCP_NAME="io.github.jmrplens/arcane-mcp"
LICENSES=/usr/share/licenses/arcane-mcp
BINARY=/usr/local/bin/arcane-mcp
STDIO_WAIT="${SMOKE_STDIO_WAIT:-5}"
DUMMY_ENV=(-e ARCANE_URL=http://arcane.invalid:3552 -e ARCANE_API_KEY=smoke-test-dummy)
INITIALIZE='{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"smoke-test-image","version":"0"}}}'
INITIALIZED='{"jsonrpc":"2.0","method":"notifications/initialized"}'
TOOLS_LIST='{"jsonrpc":"2.0","id":2,"method":"tools/list"}'

workdir="$(mktemp -d)"
containers=()
cleanup() {
  if [ "${#containers[@]}" -gt 0 ]; then
    docker rm -f "${containers[@]}" >/dev/null 2>&1 || true
  fi
  rm -rf "$workdir"
}
trap cleanup EXIT

# next_name sets c to a new container name and records it for cleanup (a
# function, not a command substitution, so the record survives).
seq=0
c=""
next_name() {
  seq=$((seq + 1))
  c="${PREFIX}-${seq}"
  containers+=("$c")
}

fail() {
  echo "FAIL: $*" >&2
  return 1
}

# check_image <image> <platform>: every check above; returns 1 on the first
# failure, after saying which.
check_image() {
  local image="$1" platform="$2" out label user

  # 1. --version
  out="$(docker run --rm --platform "$platform" "$image" --version 2>&1)" ||
    fail "$image ($platform) did not start: $out" || return 1
  [[ "$out" =~ ^arcane-mcp\ ${VERSION//./\\.}\ \([^,]+,\ [^\)]+\)$ ]] ||
    fail "$image ($platform) --version printed '$out', expected 'arcane-mcp $VERSION (<commit>, <date>)'" || return 1
  echo "    $out"

  # 2. labels and user
  label="$(docker inspect --format '{{ index .Config.Labels "org.opencontainers.image.version" }}' "$image")"
  [ "$label" = "$VERSION" ] || fail "$image: label org.opencontainers.image.version is '$label'" || return 1
  label="$(docker inspect --format '{{ index .Config.Labels "io.modelcontextprotocol.server.name" }}' "$image")"
  [ "$label" = "$MCP_NAME" ] || fail "$image: label io.modelcontextprotocol.server.name is '$label'" || return 1
  user="$(docker inspect --format '{{ .Config.User }}' "$image")"
  case "$user" in "" | root | 0 | root:* | 0:*) fail "$image runs as root ('$user')" || return 1 ;; esac
  echo "    labels ok, user $user"

  # 3 and 4. files, copied out (the image has no shell or cat)
  next_name
  docker create --platform "$platform" --name "$c" "$image" >/dev/null
  docker cp "$c:$BINARY" "$workdir/binary" >/dev/null
  docker cp "$c:$LICENSES/LICENSE" "$workdir/LICENSE" >/dev/null ||
    fail "$image has no $LICENSES/LICENSE" || return 1
  docker cp "$c:$LICENSES/THIRD_PARTY_NOTICES" "$workdir/THIRD_PARTY_NOTICES" >/dev/null ||
    fail "$image has no $LICENSES/THIRD_PARTY_NOTICES" || return 1
  docker rm "$c" >/dev/null
  grep -aq -- "internal/version.Version=${VERSION} " "$workdir/binary" ||
    fail "$image: the binary's build information does not record -X ...version.Version=$VERSION (built with -trimpath?)" || return 1
  cmp -s "$workdir/LICENSE" "$ROOT/LICENSE" || fail "$image: LICENSE is not this repository's" || return 1
  cmp -s "$workdir/THIRD_PARTY_NOTICES" "$ROOT/THIRD_PARTY_NOTICES" ||
    fail "$image: THIRD_PARTY_NOTICES is not this repository's" || return 1
  echo "    build information records the version; LICENSE and THIRD_PARTY_NOTICES present"

  # 5. stdio. The input stays open for STDIO_WAIT seconds: the server ends
  # the session at end of input.
  next_name
  { printf '%s\n' "$INITIALIZE" "$INITIALIZED" "$TOOLS_LIST"; sleep "$STDIO_WAIT"; } |
    docker run -i --rm --name "$c" --platform "$platform" "${DUMMY_ENV[@]}" "$image" \
      > "$workdir/stdio.out" 2> "$workdir/stdio.err" ||
    { cat "$workdir/stdio.err" >&2; fail "$image ($platform): stdio session failed"; } || return 1
  out="$(jq -r 'select(.id == 1) | "\(.result.serverInfo.name) \(.result.serverInfo.version)"' "$workdir/stdio.out")"
  [ "$out" = "arcane-mcp $VERSION" ] ||
    { cat "$workdir/stdio.err" >&2; fail "$image ($platform): stdio initialize answered '$out'"; } || return 1
  out="$(jq -r 'select(.id == 2) | [.result.tools[].name] | sort | join(",")' "$workdir/stdio.out")"
  [ "$out" = "arcane_execute_action,arcane_find_action" ] ||
    fail "$image ($platform): stdio tools/list answered '$out'" || return 1
  echo "    stdio: initialize and tools/list ok"

  # 6. Streamable HTTP
  next_name
  docker run -d --name "$c" --platform "$platform" "${DUMMY_ENV[@]}" \
    -e ARCANE_MCP_HTTP_ADDR=:8080 -p 127.0.0.1::8080 "$image" >/dev/null
  local port="" health="" i
  for i in $(seq 1 30); do
    port="$(docker port "$c" 8080/tcp 2>/dev/null | head -n 1 | sed 's/.*://')"
    if [ -n "$port" ] && health="$(curl -fsS --max-time 2 "http://127.0.0.1:$port/healthz" 2>/dev/null)"; then
      break
    fi
    sleep 1
  done
  [ "$health" = "ok" ] || { docker logs "$c" >&2; fail "$image ($platform): /healthz answered '$health' (after ${i}s)"; } || return 1
  out="$(curl -fsS --max-time 10 -X POST "http://127.0.0.1:$port/mcp" \
    -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
    --data "$INITIALIZE" | sed -n -e 's/^data: //' -e '/^{/p' |
    jq -r 'select(.id == 1) | "\(.result.serverInfo.name) \(.result.serverInfo.version)"')" ||
    { docker logs "$c" >&2; fail "$image ($platform): POST /mcp failed"; } || return 1
  [ "$out" = "arcane-mcp $VERSION" ] ||
    { docker logs "$c" >&2; fail "$image ($platform): HTTP initialize answered '$out'"; } || return 1
  docker exec "$c" "$BINARY" --probe >/dev/null ||
    { docker logs "$c" >&2; fail "$image ($platform): --probe failed against the HTTP listener"; } || return 1
  if docker exec "$c" "$BINARY" --probe --ready >/dev/null 2>&1; then
    fail "$image ($platform): --probe --ready succeeded with no Arcane to reach" || return 1
  fi
  [ "$(docker inspect --format '{{json .Config.Healthcheck.Test}}' "$image")" = '["CMD","/usr/local/bin/arcane-mcp","--probe"]' ] ||
    fail "$image: the HEALTHCHECK is not arcane-mcp --probe" || return 1
  docker rm -f "$c" >/dev/null
  next_name
  out="$(docker run --rm --name "$c" --platform "$platform" "${DUMMY_ENV[@]}" "$image" --probe)" ||
    fail "$image ($platform): --probe failed in a stdio container" || return 1
  case "$out" in *"stdio mode"*) ;; *) fail "$image ($platform): --probe in stdio answered '$out'" || return 1 ;; esac
  echo "    HTTP: /healthz, initialize on /mcp and --probe ok; --probe in stdio ok"
}

failures=0
for pair in "$@"; do
  image="${pair%%=*}"
  platform="${pair#*=}"
  if [ "$image" = "$pair" ] || [ -z "$image" ] || [ -z "$platform" ]; then
    echo "ERROR: '$pair' is not <image>=<platform>" >&2
    exit 2
  fi
  echo "==> $image on $platform"
  if ! check_image "$image" "$platform"; then
    failures=$((failures + 1))
  fi
done

if [ "$failures" -ne 0 ]; then
  echo "$failures image(s) failed the smoke test" >&2
  exit 1
fi
echo "Every image runs, reports $VERSION, speaks MCP over stdio and HTTP and carries its licenses"
