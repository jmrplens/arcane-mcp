#!/bin/sh
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# systemd services do not inherit the container's environment, so hand the
# agent its settings through an EnvironmentFile, then boot systemd.
set -eu
: > /etc/arcane-agent.env
# Arcane v3 reads only ARCANE_-prefixed names (and refuses to start on a
# legacy one), so pass through every ARCANE_ variable compose sets, plus TZ.
for v in $(env | sed -n 's/^\(ARCANE_[A-Z0-9_]*\)=.*/\1/p') TZ; do
    eval "val=\${$v:-}"
    if [ -n "$val" ]; then
        printf '%s=%s\n' "$v" "$val" >> /etc/arcane-agent.env
    fi
done
cat >> /etc/arcane-agent.env <<'ENV'
DOCKER_HOST=unix:///run/podman/podman.sock
PUID=0
PGID=0
PODMAN_IGNORE_CGROUPSV1_WARNING=1
ENV
chmod 0600 /etc/arcane-agent.env
exec /sbin/init
