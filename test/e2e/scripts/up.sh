#!/usr/bin/env bash
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# Bring the e2e estate up from scratch and provision it.
#
#   0. Pull the images the host lacks, retrying a registry's transient refusal.
#   1. docker compose up: both dind daemons and both managers, waiting for
#      their healthchecks.
#   2. Put the docker-swarm daemon into single-node Swarm mode.
#   3. provision register: log in, create API keys, register the agent
#      environments on arcane-a and mint a single-use enrollment token for
#      each; writes .estate.json and .edge.env (the agents' enrollment tokens,
#      which only exist once the manager minted them).
#   4. docker compose --profile agents up with .edge.env: the four agents
#      enroll with their tokens and open their tunnels to arcane-a.
#   5. provision await: wait until every environment is online with its
#      tunnel attached and answers a container listing through its manager,
#      then apply the estate's environment settings (Trivy networking).
#      Meanwhile the images the estate runs (docker:28-dind, Arcane's
#      manager and agent) are loaded from the host into both daemons, so
#      the scenarios never pull them from their registry.
#
# The estate is disposable and is only ever provisioned from empty:
# enrollment tokens are shown once, so a half-provisioned estate cannot be
# resumed. If the
# project is already running, this script refuses rather than guess; run
# scripts/down.sh first.
#
# Environment overrides: E2E_ARCANE_A_PORT (13552), E2E_ARCANE_B_PORT (13553),
# ARCANE_E2E_ESTATE (estate file path), ARCANE_E2E_AGENT_ENV (agent env file),
# E2E_CA_BUNDLE (extra CA bundle, see docker-compose.ca.yml),
# E2E_TRIVY_INSECURE (true/false, see estate.Settings),
# E2E_RESTART_ON_FAILURE (true: restart policies, see
# docker-compose.restart.yml; e2e.yml sets it), E2E_PULL_RETRIES (a file that
# gets one line per retried pull; e2e.yml sets it).
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
e2e_dir=$PWD
repo_root=$(cd ../.. && pwd)

export GOTOOLCHAIN="${GOTOOLCHAIN:-go1.27.5}"
estate_file="${ARCANE_E2E_ESTATE:-$e2e_dir/.estate.json}"
agent_env="${ARCANE_E2E_AGENT_ENV:-$e2e_dir/.edge.env}"
export ARCANE_E2E_ESTATE="$estate_file" ARCANE_E2E_AGENT_ENV="$agent_env"

compose=(docker compose -f "$e2e_dir/docker-compose.yml")
# Extra CA bundle for TLS-intercepting networks; see docker-compose.ca.yml.
if [[ -z "${E2E_CA_BUNDLE:-}" && -n "${SSL_CERT_FILE:-}" && -r "${SSL_CERT_FILE}" ]]; then
    export E2E_CA_BUNDLE="$SSL_CERT_FILE"
fi
if [[ -n "${E2E_CA_BUNDLE:-}" ]]; then
    E2E_CA_BUNDLE=$(realpath "$E2E_CA_BUNDLE")
    export E2E_CA_BUNDLE
    compose+=(-f "$e2e_dir/docker-compose.ca.yml")
    echo "up.sh: trusting CA bundle $E2E_CA_BUNDLE inside the estate" >&2
    # The Trivy scanner runs in a container Arcane creates on the fly, which
    # the bundle cannot be mounted into; let it skip TLS verification instead
    # (see estate.Settings). Override with E2E_TRIVY_INSECURE=false.
    export E2E_TRIVY_INSECURE="${E2E_TRIVY_INSECURE:-true}"
fi
# Restart the managers and the Docker agents on failure (e2e.yml only); see
# docker-compose.restart.yml.
if [[ "${E2E_RESTART_ON_FAILURE:-}" == "true" ]]; then
    compose+=(-f "$e2e_dir/docker-compose.restart.yml")
    echo "up.sh: the managers and the Docker agents restart on failure" >&2
fi
# The Podman leg is built (test/e2e/podman/Dockerfile): its build context gets
# the extra CA bundle, or an empty file, so dnf works behind such a proxy.
if [[ -n "${E2E_CA_BUNDLE:-}" ]]; then
    cp "$E2E_CA_BUNDLE" "$e2e_dir/podman/extra-ca.crt"
else
    : > "$e2e_dir/podman/extra-ca.crt"
fi
# systemd 257 in the Podman leg boots on a cgroup v1 host only when told to
# accept the legacy hierarchy; on cgroup v2 hosts nothing is set.
if [[ "$(docker info --format '{{.CgroupVersion}}' 2>/dev/null)" == "1" ]]; then
    export E2E_PODMAN_SYSTEMD_CMDLINE="systemd.unified_cgroup_hierarchy=0 SYSTEMD_CGROUP_ENABLE_LEGACY_FORCE=1"
fi
start=$(date +%s)
elapsed() { echo "$(( $(date +%s) - start ))s"; }

if [[ -n "$("${compose[@]}" --profile agents ps -aq 2>/dev/null)" ]]; then
    echo "up.sh: the arcane-mcp-e2e project already has containers; run test/e2e/scripts/down.sh first" >&2
    exit 1
fi
rm -f "$estate_file" "$agent_env"

# Build the provisioner before anything starts so a compile error does not
# leave a half-started estate behind.
provision_bin=$(mktemp -d)/provision
trap 'rm -rf "$(dirname "$provision_bin")"' EXIT
(cd "$repo_root" && go build -o "$provision_bin" ./test/e2e/harness/cmd/provision)

# Pull every image the estate's compose steps and the Podman leg's build need
# before starting anything. Compose gives up at the first refusal, and ghcr.io
# refuses a pull now and then when a CI address has asked too much ("error from
# registry: retry-after: 992.417µs, allowed: 44000/minute"). Only failures that
# clear by themselves are retried, three times, by the rules of the suite's own
# pulls (suite/pull_helpers_test.go): a registry's rate limit, its 5xx, a
# connection dropped or timed out, a name lookup that failed for now. Anything
# else (an unknown tag, a denied pull, Docker Hub's hourly quota, a retry-after
# over three minutes) ends the script at once with Docker's message.
pull_backoff=(5 20 60)
pull_transient='toomanyrequests|too many requests|retry-after:|500 Internal Server Error|502 Bad Gateway|503 Service Unavailable|504 Gateway Time-?out|EOF|connection reset by peer|i/o timeout|TLS handshake timeout|Client\.Timeout exceeded|context deadline exceeded|server misbehaving|temporary failure in name resolution'

# pull_wait TEXT N prints the seconds to wait before retry N (from 0) of a pull
# that failed with TEXT: the backoff plus up to half of it again, so that the
# CI legs do not retry in step, and at least the registry's retry-after. It
# fails when the pull is not to be retried.
pull_wait() {
    local text=$1 n=$2 wait after seconds
    (( n < ${#pull_backoff[@]} )) || return 1
    grep -Eiq "$pull_transient" <<<"$text" || return 1
    if grep -iq 'pull rate limit' <<<"$text"; then return 1; fi
    wait=$(( pull_backoff[n] + RANDOM % (pull_backoff[n] / 2 + 1) ))
    if [[ "${text,,}" =~ retry-after:\ *([^[:space:],\;\"]+) ]]; then
        after=${BASH_REMATCH[1]%.}
        if [[ "$after" =~ ^(([0-9]{1,3})m)?(([0-9]{1,3})(\.[0-9]+)?s?)?$ ]]; then
            seconds=$(( 10#${BASH_REMATCH[2]:-0} * 60 + 10#${BASH_REMATCH[4]:-0} ))
            (( seconds <= 180 )) || return 1
            if (( wait <= seconds )); then wait=$(( seconds + 1 )); fi
        elif [[ ! "$after" =~ ^[0-9.]+(ms|us|µs|μs|ns)$ ]]; then
            return 1
        fi
    fi
    echo "$wait"
}

# pull_image pulls IMAGE unless the host has it, as compose would. A retry is
# noted on stderr and, when E2E_PULL_RETRIES names a file, there too: e2e.yml
# lists it in the job summary (step "Pull retries").
pull_image() {
    local image=$1 n=0 out wait line
    if docker image inspect "$image" >/dev/null 2>&1; then return 0; fi
    until out=$(docker pull -q "$image" 2>&1); do
        if ! wait=$(pull_wait "$out" "$n"); then
            printf 'up.sh: docker pull %s failed (try %d): %s\n' "$image" "$(( n + 1 ))" "$out" >&2
            return 1
        fi
        n=$(( n + 1 ))
        line="up.sh: docker pull $image failed in a way that clears by itself (try $n), retrying in ${wait}s: ${out//$'\n'/ }"
        echo "$line" >&2
        if [[ -n "${E2E_PULL_RETRIES:-}" ]]; then echo "$line" >>"$E2E_PULL_RETRIES"; fi
        sleep "$wait"
    done
}

# The image compose builds (the Podman leg) is not pulled; the ones its
# Dockerfile starts from are.
compose_images=$("${compose[@]}" --profile agents config --images)
build_images=$(sed -nE 's/^FROM ([^ ]+).*/\1/p; s/^COPY --from=([^ ]+).*/\1/p' "$e2e_dir/podman/Dockerfile")
mapfile -t pull_images < <(printf '%s\n' "$compose_images" "$build_images" | grep -v '^arcane-mcp-e2e-podman:' | sort -u)
for image in "${pull_images[@]}"; do
    pull_image "$image"
done
echo "up.sh: ${#pull_images[@]} images on the host after $(elapsed)" >&2

echo "up.sh: starting daemons and managers" >&2
"${compose[@]}" up -d --wait --wait-timeout 300
echo "up.sh: daemons and managers healthy after $(elapsed)" >&2

swarm_state=$("${compose[@]}" exec -T docker-swarm docker info --format '{{.Swarm.LocalNodeState}}')
if [[ "$swarm_state" != "active" ]]; then
    "${compose[@]}" exec -T docker-swarm docker swarm init >/dev/null
fi
echo "up.sh: swarm daemon is a single-node manager" >&2

"$provision_bin" register

echo "up.sh: starting agents" >&2
"${compose[@]}" --env-file "$agent_env" --profile agents up -d --build --wait --wait-timeout 600

# Load the images the estate itself runs (the daemons' docker:28-dind,
# Arcane's manager and agent) from the host into both estate daemons, where
# the scenarios start agents, managers and daemons of their own from them:
# the suite then pulls none of them from its registry, which on a shared
# CI address refuses even a pull of an image the daemon already holds
# (ghcr.io's "toomanyrequests", seen in CI; see the README). Only
# the platform the daemon runs is saved (where the Docker CLI can choose,
# 28 and later), so a host on the containerd image store does not need
# every platform of an image. In the background, while the provisioner
# waits for the agents.
mapfile -t seed_images < <("${compose[@]}" --profile agents config --images docker arcane-a arcane-agent | sort -u)
if (( ${#seed_images[@]} != 3 )); then
    echo "up.sh: expected three images to load into the daemons, got: ${seed_images[*]}" >&2
    exit 1
fi
save=(docker save)
if docker save --help 2>/dev/null | grep -q -- --platform; then
    save+=(--platform "$(docker version --format '{{.Server.Os}}/{{.Server.Arch}}')")
fi
seed() {
    "${save[@]}" "${seed_images[@]}" | "${compose[@]}" exec -T "$1" docker load -q >/dev/null
}
seed docker & seed_docker=$!
seed docker-swarm & seed_swarm=$!

"$provision_bin" await

wait "$seed_docker"
wait "$seed_swarm"
echo "up.sh: loaded ${seed_images[*]} into docker and docker-swarm" >&2

echo "up.sh: estate ready after $(elapsed): $estate_file" >&2
