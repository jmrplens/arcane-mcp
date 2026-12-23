#!/usr/bin/env bash
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# Tear the e2e estate down: every container, network and named volume of the
# arcane-mcp-e2e compose project (including both dind daemons' storage), plus
# the generated secret files. Safe to run when nothing is up, and twice.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
e2e_dir=$PWD

# --profile agents: the agents only ever run under that profile, and `down`
# without naming it would leave them (and the volumes they hold) behind.
docker compose -f "$e2e_dir/docker-compose.yml" --profile agents down -v --remove-orphans

rm -f "${ARCANE_E2E_ESTATE:-$e2e_dir/.estate.json}" "${ARCANE_E2E_AGENT_ENV:-$e2e_dir/.edge.env}"
echo "down.sh: estate removed" >&2
