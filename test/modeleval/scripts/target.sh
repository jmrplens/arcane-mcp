#!/usr/bin/env bash
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# The model evaluation's own disposable Arcane: one docker:28-dind daemon and
# one Arcane v3.5.0 pointed at it over tcp, both named me-*, on a private
# network, Arcane published on 127.0.0.1 only. It is deliberately not the e2e
# estate (arcane-mcp-e2e-*): a model under evaluation sends whatever it sends,
# and nothing it does may reach containers another suite depends on.
#
#   test/modeleval/scripts/target.sh up      # create, wait, write the target file
#   test/modeleval/scripts/target.sh down    # remove containers, network and volumes; safe to repeat
#   test/modeleval/scripts/target.sh status  # print what exists
#
# Environment:
#   MODELEVAL_TARGET_PORT  host port for Arcane (default 16000; the range
#                          16000-16009 is reserved for this target)
#   MODELEVAL_TARGET_FILE  where the target file is written
#                          (default dist/modeleval/target.json, git-ignored)
#   MODELEVAL_CA_BUNDLE    a complete CA bundle to trust inside both containers,
#                          for TLS-intercepting networks; defaults to
#                          SSL_CERT_FILE when that names a readable file
#   ARCANE_IMAGE           default ghcr.io/getarcaneapp/manager:v3.5.0
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
repo_root=$PWD

prefix=me
network="${prefix}-net"
dind="${prefix}-docker"
arcane="${prefix}-arcane"
data_volume="${prefix}-arcane-data"
dind_volume="${prefix}-docker-data"
builds_volume="${prefix}-arcane-builds"
port="${MODELEVAL_TARGET_PORT:-16000}"
target_file="${MODELEVAL_TARGET_FILE:-$repo_root/dist/modeleval/target.json}"
arcane_image="${ARCANE_IMAGE:-ghcr.io/getarcaneapp/manager:v3.5.0}"
dind_image="docker:28-dind"
# Arcane v3 seeds the administrator with ARCANE_DEFAULT_ADMIN_PASSWORD (it
# must pass the default password policy); without it v3 generates one and
# the API refuses nearly every call until it is changed. Test-only, like the
# e2e estate's (test/e2e/docker-compose.yml).
username=arcane
password=Arcane-modeleval1

if (( port < 16000 || port > 16009 )); then
    echo "target.sh: MODELEVAL_TARGET_PORT=$port is outside the reserved range 16000-16009" >&2
    exit 2
fi

ca_args=()
ca_bundle="${MODELEVAL_CA_BUNDLE:-}"
if [[ -z "$ca_bundle" && -n "${SSL_CERT_FILE:-}" && -r "${SSL_CERT_FILE}" ]]; then
    ca_bundle="$SSL_CERT_FILE"
fi
if [[ -n "$ca_bundle" ]]; then
    ca_bundle=$(realpath "$ca_bundle")
    ca_args=(-v "$ca_bundle:/etc/ssl/certs/ca-certificates.crt:ro")
fi

exists() { docker inspect "$1" >/dev/null 2>&1; }

up() {
    if exists "$dind" || exists "$arcane"; then
        echo "target.sh: $dind or $arcane already exists; run '$0 down' first" >&2
        exit 1
    fi
    start=$(date +%s)
    docker network create "$network" >/dev/null
    docker volume create "$dind_volume" >/dev/null
    docker volume create "$data_volume" >/dev/null
    docker volume create "$builds_volume" >/dev/null
    # The build workspace root (/builds, Arcane's default) is a volume of its
    # own: v3 refuses one inside its data directory, and the unprivileged
    # user it drops to (65532) cannot create /builds itself.
    docker run --rm -v "$builds_volume:/b" --entrypoint chown "$dind_image" 65532:65532 /b

    docker run -d --name "$dind" --network "$network" --privileged \
        --label arcane-mcp.modeleval=target \
        -e DOCKER_TLS_CERTDIR= \
        -v "$dind_volume:/var/lib/docker" \
        "${ca_args[@]}" \
        "$dind_image" --host=unix:///var/run/docker.sock --host=tcp://0.0.0.0:2375 >/dev/null
    for _ in $(seq 1 90); do
        docker exec "$dind" docker info >/dev/null 2>&1 && break
        sleep 1
    done
    docker exec "$dind" docker info >/dev/null 2>&1 || { echo "target.sh: $dind never answered docker info" >&2; exit 1; }

    # Arcane v3 takes every variable with the ARCANE_ prefix and refuses to
    # start on a legacy name (ENCRYPTION_KEY, APP_URL, ...); DOCKER_HOST keeps
    # its name. localhost, not 127.0.0.1, in the app URL: Arcane derives the
    # WebAuthn RP ID from it and refuses an IP address.
    docker run -d --name "$arcane" --network "$network" \
        --label arcane-mcp.modeleval=target \
        -p "127.0.0.1:$port:3552" \
        -e ARCANE_ENCRYPTION_KEY=0123456789abcdef0123456789abcdef \
        -e ARCANE_DEFAULT_ADMIN_PASSWORD="$password" \
        -e ARCANE_ANALYTICS_ENABLED=false \
        -e ARCANE_UPDATE_CHECK_ENABLED=false \
        -e ARCANE_APP_URL="http://localhost:$port" \
        -e DOCKER_HOST="tcp://$dind:2375" \
        -v "$data_volume:/app/data" \
        -v "$builds_volume:/builds" \
        "${ca_args[@]}" \
        "$arcane_image" >/dev/null

    base="http://127.0.0.1:$port"
    for _ in $(seq 1 120); do
        curl -fsS "$base/api/health" >/dev/null 2>&1 && break
        sleep 1
    done
    curl -fsS "$base/api/health" >/dev/null || { echo "target.sh: Arcane never became healthy at $base" >&2; docker logs --tail 50 "$arcane" >&2; exit 1; }
    # Health answers before the local environment can list containers; wait
    # for a login and a listing through the managed daemon.
    token=""
    listed=""
    for _ in $(seq 1 60); do
        token=$(curl -fsS -H 'Content-Type: application/json' \
            -d "{\"username\":\"$username\",\"password\":\"$password\"}" \
            "$base/api/auth/login" 2>/dev/null | jq -r '.data.token // empty' || true)
        if [[ -n "$token" ]] && curl -fsS -H "Authorization: Bearer $token" \
            "$base/api/agents/0/containers" >/dev/null 2>&1; then
            listed=yes
            break
        fi
        sleep 1
    done
    [[ -n "$token" ]] || { echo "target.sh: could not log in to $base" >&2; exit 1; }
    [[ -n "$listed" ]] || { echo "target.sh: $base never listed the containers of environment 0" >&2; exit 1; }
    version=$(curl -fsS "$base/api/app/version" 2>/dev/null | jq -r '.currentVersion // .version // empty' 2>/dev/null || true)
    [[ -n "$version" ]] || version="${arcane_image##*:}"

    mkdir -p "$(dirname "$target_file")"
    umask 077
    jq -n --arg base "$base" --arg user "$username" --arg pass "$password" \
        --arg version "$version" --arg image "$arcane_image" \
        '{version:1, baseUrl:$base, username:$user, password:$pass, environmentId:"0", arcaneVersion:$version, arcaneImage:$image}' \
        > "$target_file"
    echo "target.sh: Arcane $version at $base, managing $dind, ready after $(( $(date +%s) - start ))s; wrote $target_file" >&2
}

down() {
    for c in "$arcane" "$dind"; do
        exists "$c" && docker rm -f -v "$c" >/dev/null
    done
    for v in "$data_volume" "$builds_volume" "$dind_volume"; do
        docker volume inspect "$v" >/dev/null 2>&1 && docker volume rm "$v" >/dev/null
    done
    docker network inspect "$network" >/dev/null 2>&1 && docker network rm "$network" >/dev/null
    rm -f "$target_file"
    echo "target.sh: removed the me-* target" >&2
}

status() {
    docker ps -a --filter "name=^${prefix}-" --format '{{.Names}}\t{{.Status}}\t{{.Ports}}'
    [[ -f "$target_file" ]] && echo "target file: $target_file" || echo "no target file"
}

case "${1:-}" in
    up) up ;;
    down) down ;;
    status) status ;;
    *) echo "usage: $0 up|down|status" >&2; exit 2 ;;
esac
