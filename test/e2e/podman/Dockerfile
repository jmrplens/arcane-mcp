# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# The estate's Podman leg (docker-compose.yml, service podman-agent): a Podman
# engine with systemd as PID 1 and the Arcane agent running beside it as a
# systemd unit, on the engine's local socket.
#
# Why systemd: Arcane manages quadlets through Podman's quadlet REST API, which
# needs systemd on the Podman host, and starts/stops their units and runs
# `podman auto-update` (below Podman 6.2) over the host's D-Bus, which Arcane
# only reaches for a local engine. So the agent runs inside this container.
#
# Why Fedora 42 and not quay.io/podman/stable: Podman 5.8 (quadlets need >= 5.8)
# ships in images with systemd 258+, which no longer boots on cgroup v1 hosts;
# Fedora 42 has Podman 5.8 with systemd 257, which still does when asked to
# (SYSTEMD_PROC_CMDLINE, set by up.sh on cgroup v1 hosts only).
FROM fedora:42

# up.sh writes extra-ca.crt (empty unless E2E_CA_BUNDLE is set), so dnf works
# behind a TLS-intercepting proxy. qemu-user-static (recommended by
# containers-common-extra) is left out: its /usr/lib/binfmt.d entries would
# go into the HOST kernel's binfmt_misc table (see below; buildah inside
# Podman can register them too, for a build for another platform).
COPY extra-ca.crt /etc/pki/ca-trust/source/anchors/extra-ca.crt
RUN update-ca-trust && dnf -y install --exclude='qemu-user-static*' podman systemd \
    && dnf clean all

# The agent binary of the Arcane release the estate pins (keep in step with
# the image tags in docker-compose.yml).
COPY --from=ghcr.io/getarcaneapp/agent:v3.4.2 /app/arcane-agent /usr/local/bin/arcane-agent
COPY arcane-agent.service /etc/systemd/system/arcane-agent.service
COPY entrypoint.sh /usr/local/bin/entrypoint.sh
RUN chmod 0755 /usr/local/bin/entrypoint.sh && mkdir -p /app/data \
    && systemctl enable podman.socket arcane-agent.service

# binfmt_misc is one table for the whole kernel, and this container runs
# privileged with systemd as PID 1: systemd-binfmt clears the whole table
# before it registers anything at boot, and at shutdown both its ExecStop
# (systemd-binfmt --unregister) and systemd-shutdown clear it again, all of
# them the HOST's table. Nothing in the estate runs foreign binaries: mask
# the unit and the mount units (with binfmt_misc never mounted inside, every
# one of those paths does nothing; keep the mount masks even if the service
# mask goes).
RUN systemctl mask systemd-binfmt.service proc-sys-fs-binfmt_misc.automount \
    proc-sys-fs-binfmt_misc.mount

STOPSIGNAL SIGRTMIN+3
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
