# arcane-mcp end-to-end estate

A disposable Docker Compose estate of real Arcane **v3.5.0** instances that
the e2e suite runs against, and the Go provisioner that sets it up. Nothing
in it touches the host's Docker daemon: every Arcane instance manages a
Docker-in-Docker daemon of its own estate.

```sh
test/e2e/scripts/up.sh     # from empty to provisioned, ~37 s with images cached
test/e2e/scripts/down.sh   # everything gone, volumes included; safe to repeat
```

`make e2e-up` / `make e2e-down` call the same scripts. `up.sh` builds the
provisioner with `GOTOOLCHAIN=go1.27.5` (override by exporting `GOTOOLCHAIN`).
The first run also builds the Podman leg's image (about 2.5 minutes: Fedora
and `dnf install podman systemd`); later runs reuse it.

Images (digests checked against the registry, the Arcane images on 2026-12-25
and the others on 2026-11-16; the tags are what the compose file names):

| Image | Index digest |
|-------|--------------|
| `ghcr.io/getarcaneapp/manager:v3.5.0` | `sha256:9774ca6c132ef1fbf327dac68ff9801605017a4fd20e7a8ae0e24dd047d43e63` |
| `ghcr.io/getarcaneapp/agent:v3.5.0`   | `sha256:7cbbc527f375cc85f09f609efd740096d6e64bc896ccb35750282b7f0d46c760` |
| `docker:28-dind`                      | `sha256:2a232a42256f70d78e3cc5d2b5d6b3276710a0de0596c145f627ecfae90282ac` |
| `fedora:42` (Podman leg base)         | `sha256:99e203b80b1c3d8f7e161ec10a68fd02b081ef83a3963553e513c82846b97814` |

## What runs

| Service          | Image                                   | Published              | Role |
|------------------|-----------------------------------------|------------------------|------|
| `docker`         | `docker:28-dind`                        | none                   | Primary Docker daemon (tcp 2375 on the compose network only). |
| `docker-swarm`   | `docker:28-dind`                        | none                   | Second daemon; `up.sh` runs `docker swarm init` in it (single-node manager). |
| `init-projects`  | `docker:28-dind` (one-shot)             | none                   | Creates the per-process project directories owned by uid 65532. |
| `arcane-a`       | `ghcr.io/getarcaneapp/manager:v3.5.0`   | `127.0.0.1:13552`      | Primary manager. Owns every agent environment. |
| `arcane-b`       | `ghcr.io/getarcaneapp/manager:v3.5.0`   | `127.0.0.1:13553`      | Independent second manager (own DB, users, keys); local environment only. |
| `arcane-agent`   | `ghcr.io/getarcaneapp/agent:v3.5.0`     | none                   | Agent on `docker`, tunnel forced to WebSocket (`ARCANE_AGENT_TRANSPORT=websocket`). |
| `arcane-edge`    | `ghcr.io/getarcaneapp/agent:v3.5.0`     | none                   | Agent on `docker`, default transport (`auto`, connects over gRPC). |
| `swarm-agent`    | `ghcr.io/getarcaneapp/agent:v3.5.0`     | none                   | Agent on `docker-swarm` (gRPC). |
| `podman-agent`   | `arcane-mcp-e2e-podman:v3.5.0` (built from `podman/`) | none | Podman 5.8 engine with systemd as PID 1 and the v3.5.0 agent binary as a systemd unit beside it (gRPC). |

Every agent dials `http://arcane-a:3552` (`ARCANE_MANAGER_API_URL`) and keeps
a tunnel open; nothing dials an agent, and no agent listens on a port.
Ports are overridable with `E2E_ARCANE_A_PORT` / `E2E_ARCANE_B_PORT`; both are
bound to loopback only, because the estate file holds live credentials.

Environments, by role, as recorded in the estate file:

| Manager | Role    | Docker daemon   | Path through Arcane |
|---------|---------|-----------------|---------------------|
| a       | `local` | `docker`        | manager's own Docker client (ID `"0"`) |
| a       | `agent` | `docker`        | manager → WebSocket tunnel → agent |
| a       | `edge`  | `docker`        | manager → gRPC tunnel → agent |
| a       | `swarm` | `docker-swarm`  | manager → gRPC tunnel → agent on a Swarm manager |
| a       | `podman`| Podman (own)    | manager → gRPC tunnel → agent on the Podman host's local socket |
| b       | `local` | `docker`        | manager's own Docker client (ID `"0"`) |

The role names are those of the v2 estate, so the scenarios keep their keys.
Up to v2.17 `agent`, `swarm` and `podman` were direct agents the manager
dialled over HTTP; Arcane v3 removed direct agents, and what now sets
`agent` apart from `edge` is the tunnel transport (WebSocket against gRPC).

`local`, `agent` and `edge` of manager a, and `local` of manager b, are four
views of **the same daemon**: a container created through one is listed by
all of them. Tests that count or delete resources must scope themselves by
name or label. `swarm` and `podman` see engines of their own; only `swarm`
has Swarm enabled, and only `podman` serves the Podman routes
(`/api/agents/{id}/podman/*`; elsewhere they answer 400 "Failed to list pods:
Podman was not detected on this environment"). Swarm mode shows in
`GET /api/agents/{id}/swarm/status` (`enabled: true` on `swarm`, `false`
elsewhere).

## How `up.sh` provisions

First it pulls the images the host lacks (those of the compose file and the
Podman leg's bases), so that a registry that refuses for a moment does not
stop compose halfway. It retries only what clears by itself, by the rules
of the suite's pulls (see "Pull through pullImage or mustPull" below), three
times; any other failure, an unknown tag say, ends it at once with Docker's
message. Retries are listed on stderr and in the `E2E_PULL_RETRIES` file.
`scripts/up_test.go` runs the script against a fake `docker`. Then:

1. `docker compose up --wait`: daemons, `init-projects`, both managers.
2. `docker swarm init` inside `docker-swarm` (skipped if already active).
3. `provision register` (`estate.Register`): for each manager, wait for
   `GET /api/health`, read `GET /api/app/version`, log in as `arcane` with
   the password compose seeds (`POST /api/auth/login` → `data.token`), create
   a personal API key (`POST /api/auth/me/apikeys` `{"name","description"}` →
   `data.key`). On manager a, for each of the four agent legs: create the
   environment with `POST /api/agents` `{"name"}` (in v3 the name and
   `enabled` are the only writable fields; it starts `pending`, with
   `apiUrl` `agent://<name>`), then mint its enrollment token with
   `POST /api/agents/{id}/deployment` → `data.enrollmentToken` (single-use,
   shown once; the same call the UI's "deploy agent" sheet makes, which also
   answers `docker run` and compose snippets). Writes `.estate.json` and
   `.edge.env`.
4. `docker compose --env-file .edge.env --profile agents up --wait`: the four
   agents, each with its token as `ARCANE_AGENT_TOKEN`. On its first start an
   agent calls `POST /api/agents/enroll` with the token and its host's
   details (the Swarm node and cluster IDs on `swarm-agent`), gets an agent
   credential in exchange, stores it encrypted in its `/app/data` volume,
   pairs (`POST /api/agents/pair`) and opens its tunnel; the environment goes
   `online` with `connected: true` within about a second.
5. `provision await` (`estate.Await`): for every environment, until it is
   `online` (an agent environment: and `connected`) **and**
   `GET /api/agents/{id}/containers` succeeds through the manager; then
   `PATCH /api/agents/{id}/settings` `{"trivyNetwork":"host"}` (see gotchas).
   It logs each agent's tunnel transport (`online over websocket`,
   `online over grpc`).
6. Meanwhile (in the background during step 5) the images the estate
   itself runs, `docker:28-dind` and Arcane's manager and agent at the
   estate's version (`docker compose config --images docker arcane-a
   arcane-agent`), are loaded from the host into both daemons, `docker` and
   `docker-swarm` (`docker save --platform <the host daemon's> | docker
   compose exec -T <daemon> docker load`). See "The estate's own images are
   never pulled" below.

`up.sh` refuses to run when the project already has containers: enrollment
tokens are shown only once, so a half-provisioned estate cannot be resumed.
Run `down.sh` first.

**Recreating a service in place** keeps the estate working: a manager keeps
its database, API keys and environments in its volume, and an agent keeps
its agent credential and its enrollment request ID in its own, so it
reconnects although its enrollment token was used up (measured: the
recreated agent logged no new enrollment and no failure, and its tunnel was
back at once).
Use the same compose files and the agent env file, e.g.
`docker compose -f docker-compose.yml [-f docker-compose.ca.yml]
[-f docker-compose.restart.yml] --env-file
.edge.env --profile agents up -d --no-deps --force-recreate arcane-edge
arcane-a` (measured: both back, every environment answering
`GET /api/agents/{id}/containers`, in 11 s). Deleting an agent's volume
instead strands it: its token cannot be used twice; run `down.sh` and
`up.sh`.

## The estate file

`test/e2e/.estate.json` (override with `ARCANE_E2E_ESTATE`), mode 0600,
git-ignored. Load it with `harness.LoadEstate(harness.DefaultEstatePath("test/e2e"))`
(the suite) or `estate.Load(estate.DefaultPath("test/e2e"))`.

```json
{
  "version": 1,
  "arcaneVersion": "v3.5.0",
  "managers": {
    "a": {
      "baseUrl": "http://127.0.0.1:13552",
      "username": "arcane",
      "password": "Arcane-e2e-admin1",
      "apiKey": "arc_…",
      "apiKeyId": "f81fcd76-…",
      "environments": {
        "agent": "a660f1c3-…",
        "edge": "44613cb3-…",
        "local": "0",
        "podman": "28b618a6-…",
        "swarm": "82f93976-…"
      }
    },
    "b": {
      "baseUrl": "http://127.0.0.1:13553",
      "username": "arcane",
      "password": "Arcane-e2e-admin1",
      "apiKey": "arc_…",
      "apiKeyId": "71354ef4-…",
      "environments": { "local": "0" }
    }
  }
}
```

The shape is that of the v2 estate (schema version 1, same fields and
roles); only values changed: `arcaneVersion`, the `password` (see gotchas),
and the IDs, which are environment IDs that the v3 API addresses under
`/api/agents/{id}` instead of `/api/environments/{id}`. `baseUrl` has no
`/api` suffix. Send the key as `X-API-Key`. Generated files, both
git-ignored and removed by `down.sh`:

- `.estate.json`: the above.
- `.edge.env`: `AGENT_TOKEN_AGENT`, `AGENT_TOKEN_EDGE`, `AGENT_TOKEN_SWARM`,
  `AGENT_TOKEN_PODMAN` (the four agents' single-use enrollment tokens;
  `AGENT_TOKEN_DIRECT` became `AGENT_TOKEN_AGENT`), for
  `docker compose --env-file`. Override with `ARCANE_E2E_AGENT_ENV`.

## New in v3.0.1 (estate)

- **Every Arcane variable has the `ARCANE_` prefix, and old names stop
  startup.** A manager or agent that finds a legacy name without its new one
  exits with "legacy environment variables are no longer read: rename
  APP_URL to ARCANE_APP_URL ..." (`backend/internal/config/schema/legacy.go`
  `CheckLegacyEnv`). `ANALYTICS_DISABLED=true` and `UPDATE_CHECK_DISABLED=true`
  became `ARCANE_ANALYTICS_ENABLED=false` and
  `ARCANE_UPDATE_CHECK_ENABLED=false`; `PORT` became `ARCANE_PORT`,
  `PROJECTS_DIRECTORY` `ARCANE_PROJECTS_DIRECTORY`, `AGENT_TOKEN`
  `ARCANE_AGENT_TOKEN`, `MANAGER_API_URL` `ARCANE_MANAGER_API_URL`,
  `EDGE_AGENT` `ARCANE_AGENT`, `EDGE_TRANSPORT` `ARCANE_AGENT_TRANSPORT`,
  `EDGE_MTLS_*` `ARCANE_AGENT_MTLS_*`. `DOCKER_HOST`, `TZ`, `PUID`, `PGID`,
  `ARCANE_UPGRADE_KEEP_CONTAINER` and `ARCANE_BACKUP_VOLUME_NAME` are
  unchanged. Arcane prints the whole list: `arcane config-schema`
  (`renamedEnv`).
- **No direct agents.** `AGENT_MODE=true` (or `ARCANE_AGENT_MODE`) without
  `ARCANE_AGENT=true` stops startup with "direct agents were removed in v3";
  `ARCANE_AGENT=true` needs `ARCANE_MANAGER_API_URL` and `ARCANE_AGENT_TOKEN`
  (`backend/internal/config/config.go` `Validate`). Every agent of the estate
  dials the manager; see "How `up.sh` provisions" for the enrollment.
- **The administrator's password is seeded, and a pending change is
  enforced by the API.** v3 creates the `arcane` user with
  `ARCANE_DEFAULT_ADMIN_PASSWORD` (compose sets it to `Arcane-e2e-admin1`,
  `estate.DefaultAdminPassword`) and then requires no change. Without that
  variable it generates a password into `data/initial-admin-password` and
  answers 403 to every call but a handful until the password is changed
  (`backend/internal/auth/service.go` `RequirePasswordChanged`); the
  provisioner refuses a login that reports `requiresPasswordChange`. The
  password must pass the default policy (12 characters, upper and lower
  case, a digit, a symbol) or the administrator is not created at all.
  `arcane-admin` is gone.
- **Agents listen on no port.** A v3 agent serves the manager only through
  its tunnel; `./arcane-agent health` (a probe of `127.0.0.1:3552`) always
  fails, and the agent image is distroless. The agents have no compose
  healthcheck, so `--wait` waits for them to run and `provision await` is
  the readiness proof; the Podman leg's healthcheck asks systemd whether
  `podman.socket` and `arcane-agent.service` are active.
- **Routes moved from `/api/environments/{id}` to `/api/agents/{id}`** with no
  alias, environment settings are `PATCH /api/agents/{id}/settings` (the
  answer is the settings snapshot, not a `success`/`data` envelope), the
  version is `GET /api/app/version`, API keys `POST /api/auth/me/apikeys`.
- **Settings given by environment variable are locked.** `GET
  /api/agents/{id}/settings` reports `projectsDirectory` with `source: env`,
  `locked: true`, `lockReason: env` on the five environments that set
  `ARCANE_PROJECTS_DIRECTORY` (both managers' local environments, agent,
  edge and swarm; the Podman leg keeps the default
  `/app/data/projects`, as before). A scenario that changes a setting must
  pick one the estate does not set by variable.
- **System backups are per environment**
  (`/api/agents/{id}/backups/{backupId}/...`, history at
  `GET /api/agents/{id}/backups/history`, which answers 200 on every
  environment of the estate), and backup schedules take five-field cron.
- **The Podman leg is still an agent on the Podman host.** v3 keeps
  supporting Arcane on Podman (upstream ships rootful and rootless compose
  files and quadlets for the manager, with the Podman socket and the system
  bus), and an agent is the same binary with `ARCANE_AGENT=true`, so the leg
  keeps its shape: systemd as PID 1 and `/app/arcane-agent` of the v3.5.0
  agent image as a systemd unit on `unix:///run/podman/podman.sock`, as root.
  What changed: `entrypoint.sh` hands the unit every `ARCANE_*` variable
  compose sets (a fixed list of v2 names before), the unit dials arcane-a
  like the other agents and enrolls the same way (measured: enrolled, tunnel
  over gRPC, `GET /api/agents/{id}/podman/pods` 200), and the healthcheck is
  `systemctl is-active` because the agent listens on no port.
- **The Podman leg must not touch the host's binfmt_misc.**
  The table is one for the whole kernel and the container is privileged with
  systemd as PID 1. With qemu-user-static in the image (containers-common-extra
  recommends it), `systemd-binfmt` replaces the host's handlers with about
  thirty `qemu-*` ones at boot, and at shutdown its ExecStop and
  `systemd-shutdown` clear the host's whole table. So the image leaves
  qemu-user-static out (buildah inside Podman could register it too, for a
  build for another platform) and masks `systemd-binfmt.service` and the
  binfmt_misc mount units (the mount masks are what stops `systemd-shutdown`:
  keep them). If the host's table is ever lost, `systemctl restart
  systemd-binfmt.service` (and `binfmt-support.service` where installed) on
  the host restores its handlers.
- **Agent environments report their tunnel**: `connected`,
  `agentTransport` (`grpc`, `websocket`), `lastHeartbeat`, `agentHost` and
  tunnel statistics; `apiUrl` is `agent://<name>`. The local environment
  reports none of them.

## Gotchas

Measured against v2.16.1 to v2.17.3 unless marked; the estate items (images,
transport, Trivy, project directories, CA bundle) were rechecked on v3.0.1
on 2026-11-16.

- **A remote error is the agent's own.** Arcane's errors are RFC 9457,
  `{"title","status","detail"}`, and an agent's comes through the manager with
  the agent's status, title, detail and errors. Only a body that is no such
  document, or has no `detail`, arrives as "environment returned error: "
  followed by the body. `estate.ParseAPIError` keeps the raw body for both.
- **Request bodies reject unknown fields** (`additionalProperties: false`
  throughout the OpenAPI document). v3 request bodies reuse the entity
  types, whose server-owned fields are `readOnly` (`POST /api/agents` takes
  `name` and `enabled`; `POST /api/auth/me/apikeys` `name`, `description`,
  `expiresAt`, `permissions`).
- **Tunnel transport.** `ARCANE_AGENT_TRANSPORT` defaults to `auto`, which
  connects over gRPC on the manager's HTTP port (`transport=grpc` in the
  agent log); `websocket` uses `ws://<manager>/api/tunnel/connect`. Agent
  environments carry `connected: true|false` and `agentTransport`; the local
  one reports neither.
- **Agent images.** Agents are `ghcr.io/getarcaneapp/agent:<tag>` (same
  version tags as the manager, with the `v` prefix: `v3.0.1` exists, `3.0.1`
  does not). The image sets `ARCANE_AGENT=true` (and no port: agents do not
  listen, see "New in v3.0.1"); the manager image sets `ARCANE_PORT=3552` and
  has `./arcane health`. Neither image declares a Docker `HEALTHCHECK`. Both
  start as root; the process that serves requests runs as uid/gid 65532. The
  `arcane` and `arcane-headless` names have no v3 tags (404).
- **Why tcp `DOCKER_HOST`, and `trivyNetwork=host`.** With the socket shared
  into Arcane (`unix:///var/run/docker.sock`), every vulnerability scan failed
  with `failed to resolve socket path "/var/run/docker.sock": could not detect
  Arcane container`: to bind the socket into the Trivy container Arcane looks
  itself up on the managed daemon, and it does not run there. With
  `DOCKER_HOST=tcp://docker:2375` Arcane passes that address to Trivy instead,
  which only resolves from the dind container's network namespace, hence the
  setting. With both in place a scan completes in about 30 s on every
  environment (local, agent, edge, swarm; on v3.0.1, busybox through the
  edge agent's tunnel in 15 s). The setting lives per environment
  (for agent environments the manager forwards it to the agent), so a test
  that resets settings must restore it.
- **Project bind mounts.** Arcane passes project paths straight to compose.
  Each Arcane process has `ARCANE_PROJECTS_DIRECTORY=/e2e-projects/<service>` on a
  volume mounted at the same path in its daemon, so `./data:/data` in a
  project resolves to the project's real files (verified on all four
  environments of manager a). Without it the containers get empty
  directories. The volume is root-owned when created, and Arcane only fixes
  ownership of `/app/data`, hence `init-projects`; without it the first
  project create fails with `mkdir /e2e-projects/...: permission denied`.
- **Project create is multipart.** `POST /api/agents/{id}/projects`
  takes `project` (JSON: `name`, `composeContent`, ...), `manifest` (JSON:
  `{"fileChanges":[{"operation":"create_file","relativePath":"x","uploadIndex":0}]}`)
  and `files` parts.
- **TLS-intercepting networks.** If outbound TLS is intercepted by a proxy,
  the dind daemons cannot pull (`x509: certificate signed by unknown
  authority`). `up.sh` then layers `docker-compose.ca.yml`, which mounts a
  complete CA bundle over every container's trust store. It is used when
  `E2E_CA_BUNDLE` is set, or else when `SSL_CERT_FILE` names a readable file.
  Trivy's own container cannot get the bundle, so in that case the
  provisioner also sets `trivyConfig: "insecure: true"`
  (`E2E_TRIVY_INSECURE=false` to opt out).
- **What needs Arcane inside the daemon it manages** (anything that inspects
  Arcane's own container: system backups and restore, self-upgrade, mirroring
  Arcane's own mounts into backup helpers) is out of reach of the estate's
  managers, which run beside their daemon. The suite starts private managers
  inside the primary daemon for it (`platform_privmgr_test.go`,
  `platform_upgrade_test.go`). Volume backups on the estate managers fall
  back to a named volume.
- **Self-upgrade and update-all run on the upgrade manager only.**
  `TestPlatform_PrivateManagerUpgrade` starts a private manager from a copy
  of the manager image under a mutable tag (`mcpe2e/manager:e2e`) in a
  registry inside the primary daemon (tagged and pushed by a one-shot Docker
  CLI on the daemon's socket from the image already there, not downloaded
  again), with `UPDATE_CHECK_DISABLED=true` (v3: `ARCANE_UPDATE_CHECK_ENABLED=false`) and
  `ARCANE_UPGRADE_KEEP_CONTAINER=true`. Arcane keeps a mutable tag, pulls it
  again, and the upgrader exits 0 without recreating the container; an
  update-all job on it completes with the manager `up_to_date` about 15 s
  after its upgrader exits. A guard fails the test unless the target is that
  manager: not manager a or b by address, no remote environment, and the
  only running container labelled `com.getarcaneapp.arcane` on the daemon.
  Never call `system.upgrade` or `system.update_all` on an estate manager:
  update-all on manager a upgrades every agent of the estate first.
- **image.patch needs the containerd image store**, which the estate's
  daemons do not use (Arcane refuses before patching).
  `TestCore_ImagePatch` starts a throwaway `docker:28-dind` inside the
  primary daemon with `{"features":{"containerd-snapshotter":true}}` and a
  tunnel agent of its own beside it, enrolled on manager a like the estate's
  (`corePatchAgent`), and patches `alpine:3.10`
  (Copacetic through the daemon's BuildKit, `apk upgrade` against Alpine's
  mirror, about 5 s a run). The inner daemon names DNS servers in its
  `daemon.json`: on a user network its resolv.conf holds only `127.0.0.11`,
  BuildKit then hands RUN steps Docker's fallback servers including the IPv6
  ones, and musl's resolver fails every lookup (`apk update` exits 2). Both
  the inner daemon and the agent mount the outer daemon's CA bundle, which is
  the estate's extra bundle on a TLS-intercepting network. `E2E_PATCH_DNS`
  (comma-separated) replaces the default `8.8.8.8,8.8.4.4` where public DNS
  is blocked. A run whose error names a host outside the estate (Alpine's
  mirror, Docker Hub, a failed name lookup) is excused with a line on
  stderr; on GitHub Actions it is retried once and then fails, so the
  canonical record counts `image.patch` only for a completed patch. Any
  other failure fails the test.
- **Patch deployments and whole-environment updates have a node of their own.**
  `TestUpdater_Node` uses the same kind of node (`corePatchNode`), because an
  unscoped `updater.run`, the vulnerability gate, `pruneAfterUpdating` and the
  auto-patch job act on a whole environment. Only the auto-patch job proposes
  deployments, so it scans `alpine:3.10` once, starts the workloads of the three
  surfaces and runs the job once for all of them (about six minutes in all).
  Trivy runs with `trivyNetwork=host` and takes the agent's `DOCKER_HOST`, so the
  node's daemon listens on the very port it is published under.
- **Image references with a slash on remote environments need Arcane v3.1.0
  or later.** Up to v3.0.1, an image route through an agent with
  `docker.io/library/busybox:1.37` (sent as `%2F`) answered 403 "You don't
  have permission to perform this action on this environment", while short
  references, image IDs and the local environment worked
  (getarcaneapp/arcane#4806).
- **Shared daemon, shared state.** See "Environments" above; the four
  views of `docker` share images too, so an image pulled through one is
  "already up to date" through the others.
- **Project archives need free disk on the agent's temporary directory**
  (v3.2.1, `TestProjectV3_Archives`). Arcane stages an archive under
  `os.TempDir()/arcane-uploads` and refuses an export or import with 507
  when that disk would keep less than 5% of its size (at least 1 GiB). The
  scenario enrolls an agent of its own with tmpfs mounts on `/app/data` and
  `/tmp`, so the reserve is measured on a nearly empty 1 GiB tmpfs and not
  on the host's disk; its projects directory is on that tmpfs too.
- **Compose jobs need Docker's jobs extension** (v3.1.1,
  `TestProjectV3_JobRun`). `project.job_run` needs a daemon started with
  `--extension-enable org.mobyproject.jobs.v0` (Docker API 1.57), which the
  estate's Docker 28 daemons are not. The scenario runs a
  `docker:29.10-dind` daemon with the extension behind an agent it enrolls,
  and deletes the dind and agent images afterwards when the daemon did not
  already have them. Both scenarios excuse a pull refused by a registry
  outside the estate (Docker Hub's rate limit) with a line on stderr, and
  on GitHub Actions retry once and then fail.
- **An `unexpected EOF` behind the XFF proxy, cause unknown** (v3.4.2, seen
  twice, not reproduced). A call made through `identityAs` (the binary's
  `ARCANE_URL` at a `harness.XFFProxy`) failed once with `read response:
  unexpected EOF` while the proxy logged `httputil: ReverseProxy read error
  during body copy: ... use of closed network connection` on its connection
  to the manager: `settings.search` in `TestSettingsV3_Discovery/meta`
  (on a GitHub runner, over stdio) and `passkey.login_finish` in
  `TestIdentity_Passkeys/meta` (on a local estate). The proxy
  is closed only after the run, so its own shutdown is not the closer, and
  three re-runs with a tracer of every connection close did not reproduce
  it. A rerun of the scenario passes. Since then the proxy opens a
  connection per request on a transport of its own (below, "The
  X-Forwarded-For proxy opens a connection per request"), a mitigation, not
  a known fix. Until the closer is found, a failure of this shape on a call
  through `identityAs` is this item, not the action's.

### Notes: image, network, volume, volume_backup, port

These notes and those of the sections below were first measured on Arcane
v3.2.1. A later version is named where the behaviour changed.

- **Two host-network Arcane agents on the estate's daemon collide.** An agent container with networkMode host binds
  127.0.0.1:3551/udp (the actor runtime, ARCANE_ACTOR_PORT) and its HTTP port (ARCANE_PORT) in that daemon's network
  namespace. A second one fails at start with "bind actor loopback UDP listener: listen udp 127.0.0.1:3551: bind: address
  already in use" and its environment stays offline. This happens with pv3Agent from two scenarios at once. Give
  every extra agent its own ARCANE_PORT and ARCANE_ACTOR_PORT, as corePatchAgent (core_patch_test.go) does.
- **A host port a scenario names itself comes from `hostPorts.Take(n)`** (`harness/hostports.go`), never from a random
  number of its own; leave the host port empty where Docker may pick it. The ports are bound in the estate daemon's
  network namespace, where the suite cannot probe them, and an outgoing connection there holds any port of Linux's
  ephemeral range (32768-60999): container.create then fails with "failed to bind host port for 0.0.0.0:39434: address
  already in use" (CI, TestSystemV3_PrivateDaemon). `Take` hands out 20000-29999, below that range and Swarm's own
  (30000-32767), and never the same port twice in a run.
- **Pull test daemons and Docker official images from mirror.gcr.io.** Docker Hub's anonymous limit
  (toomanyrequests) hits the shared estate often. mirror.gcr.io/library/<name> serves Docker's official images
  (docker:28-dind, alpine:3.10) without that limit. TestCore_ImagePatch uses it for the image it patches. A daemon of
  a scenario's own starts from the estate's docker:28-dind, which up.sh loads (scenarioDind; the mirror's copy only on
  a daemon without it).
- **The estate's own images are never pulled.** docker:28-dind and ghcr.io/getarcaneapp/manager and agent at the
  estate's version are on the host already (compose runs them), and up.sh loads them into both estate daemons. The
  scenarios start agents, managers and daemons of their own from them on those daemons, and use the copy there:
  pv3Pull, startSwarmNode and platformEnsureImage call no image.pull for an estate image the daemon holds
  (`estateHas`, `estateImage` in pull_helpers_test.go). The reason is CI: ghcr.io refused every try to pull
  ghcr.io/getarcaneapp/agent:v3.2.1 (`toomanyrequests: retry-after: 800µs, allowed: 44000/minute`, four tries over
  two minutes, TestUploadV3_Download), and in another run both the manager and the agent
  (TestPlatform_PrivateManagerUpgrade, TestSystemV3_PrivateDaemon): the runner shares its address with other jobs,
  and a pull of an image the daemon holds still asks the registry for its manifest. An estate image a daemon lacks
  (an estate brought up by an older up.sh, or one a scenario deleted) is pulled as before and noted like a retry
  (stderr and `E2E_PULL_RETRIES`). image.pull stays covered by the images the estate does not hold (busybox, alpine,
  the in-estate registries). Still pulled from ghcr.io: ghcr.io/getarcaneapp/manager:v3.1.1, the private manager's
  legacy version (TestPlatform_PrivateManager), which the estate does not run.
- **Pull through pullImage or mustPull (pull_helpers_test.go).** CI's stdio and http legs pull the same images at the
  same time, anonymously: ghcr.io answers `toomanyrequests: retry-after: 837µs, allowed: 44000/minute` and a manifest
  request now and then ends in EOF. The helpers retry only a registry's rate limit, a gateway's
  502/503/504 and, in the daemon's `Error response from daemon:`, a dropped or timed out connection or a name lookup
  that failed for now, three times with jittered backoff and at least the registry's retry-after. Docker Hub's hourly
  quota, a retry-after over 3 minutes or one they cannot read, and any other failure are returned at once, and so is
  an EOF or timeout between arcane-mcp, Arcane and its agents: that is the system under test (swarmPull alone retries
  the Swarm agent's `stream interrupted: unexpected EOF`). Each retry is a line on stderr (`image.pull ... failed in a
  way that clears by itself`), which go test shows only with -v or for a package that fails; with `E2E_PULL_RETRIES`
  set to a file the line is also appended there, and CI lists that file in the job summary and warns when it is not
  empty. pv3Pull's second pass on CI comes only after a failure pullImage did not retry.
- **A build context without the build workspace.** contextDir must be a directory on the Arcane host of the environment.
  /tmp does not work: Arcane stages the build under /tmp, the context then contains its own staging directory, and the
  build fails with "file name too long". /etc/ssl/certs exists in the manager and agent images and holds one small file
  (ca-certificates.crt). TestImageV3_Build builds FROM scratch with it.
- **Containers of a test daemon need the estate's CA too.** On a TLS-intercepting network, Trivy on a daemon of a
  test's own (the patch node) cannot fetch its database from ghcr.io ("x509: certificate signed by unknown authority").
  The CA bind on the daemon covers only the daemon's own pulls. There TestUpdater_Node cannot scan and fails, while on a
  network without interception the scan works.
- **The estate's daemons are dual-stack**: IPv6 is on inside the dind containers (`all` and `default` have
  `disable_ipv6=0`, the host kernel's default; their eth0 has none, because the compose network has no IPv6, but the
  dind's own `lo` and `docker0` keep it), `network.create` with enableIPv6=true creates a network with an IPv4 and a
  ULA IPv6 subnet (checked on Docker 28.5.2, 2026-12-09), and a port published without a host IP is bound on 0.0.0.0
  and on `::` (see the port.list notes). GitHub's Ubuntu runners very likely behave the same, but one may be
  single-stack: assert nothing that only one of the two gives. Arcane answers Docker's 403 refusals (a network with active endpoints, a pre-defined network, a container already connected or not connected) with 500 and Docker's message: assert on the text.
- **container.create starts the container at once**, so a stopped fixture needs a `container.lifecycle` stop after it; a container joined to a network at creation has a live endpoint until then.
- **A daemon-wide action on a daemon of the test's own**: `TestNetwork_V3Prune` runs `network.prune` on a docker:28-dind container on the Swarm daemon (the image is already there, no Docker Hub pull), enrolled as an agent environment with `pv3Agent` (DOCKER_HOST=tcp://127.0.0.1:<published port>); counts on it are exact (bridge, host, none). The helper startSwarmNode is stale for v3 (environment.create with apiUrl and useApiKey is refused: it accepts enabled and name).
- **Volume export needs free disk on the environment's temporary directory**
  (v3.2.1, `TestVolumeV3_Export`). `volume.export` stages its archive as an
  upload session of kind volume-backup and is refused ("the upload needs
  176B, more than can be stored while keeping 12.6GiB free") while the disk
  keeps less than 5% of its size free (at least 1 GiB,
  `pkg/projects.FreeSpaceBudget`), like the project archives. The scenario
  enrolls an agent of its own (`volAgent`) with tmpfs mounts on
  `/app/data` and `/tmp`.
- **An extra agent on the shared daemon needs its own backup volume and
  ports.** On the host network an agent does not use a repository of its
  own: its Rustic repository is the volume named by `ARCANE_BACKUP_VOLUME_NAME`,
  default `arcane-backups`: the estate's managers created that repository
  with another password, and a restore there (`volume_backup.upload` takes a
  safety backup first) fails with "rustic_core experienced an error related
  to credentials handling". `volAgent` sets `ARCANE_BACKUP_VOLUME_NAME` to a
  volume of its own, and `ARCANE_PORT` / `ARCANE_ACTOR_PORT` to ports of
  `hostPorts`: two agents on the host network otherwise collide on 3551 ("bind
  actor loopback UDP listener ... address already in use") and the second
  never comes online.
- **A starting agent older than Arcane v3.3.0 removed every orphaned volume
  browse helper of the daemon** ("Orphaned volume helper cleanup completed
  removedCount=6" in the agent's log), including the helpers of the estate's
  own Arcane instances. Since v3.3.0 (#5262) it removes only the helpers its
  own instance made, and those of an Arcane older than v3.3.0, which carry
  no owner label.
- **The browse helper of another Arcane counts as a user of the volume.**
  After a workspace read or a restore, Arcane's helper container mounts the
  volume for `volumeHelperIdleTimeout` minutes (default 10). Since v3.4.2
  (#5551) `volume.usage`, `get`, `list` (inUse) and `counts` leave out the
  idle helpers of the Arcane process asked, but count one serving a request
  and every helper of another Arcane on the same daemon (another environment
  of the estate). Docker refuses a plain remove through ANOTHER environment
  (409 "volume is in use") because only the environment that started the
  helper stops it before deleting. Assert usage before browsing, and delete a
  volume through the environment that last read it (`TestVolumeV3_Export`
  registers the cleanup through its agent).
- **volume.list inUse is a string** ("true" / "false"), as Arcane's query
  parameter; a JSON boolean is refused by the schema.
- **Volume backups write one repository per Arcane process, at one path**
  (v3.2.1, `backend/internal/backup/service.go:290`, `volumeRepositoryPath`
  /repository/volumes). Every manager and agent of the estate runs beside the daemon and falls
  back to the named volume `arcane-backups` (`ARCANE_BACKUP_VOLUME_NAME`), each with its own
  key, so volume backups run on manager b only (`TestPlatform_Backups`,
  `TestVolumeBackupV3_Lifecycle`). `TestVolumeBackupV3_Upload` enrolls an agent of its own with
  `ARCANE_BACKUP_VOLUME_NAME` set to a volume it creates first (a volume Arcane creates itself
  carries com.getarcaneapp.internal.resource and `volume.delete` refuses it: "Arcane's backup
  volume cannot be removed"). `TestVolumeBackupV3_RemotePolicy` only sets policies on the estate
  agent, which touches no repository.
- **Volume-backup upload sessions need 5% of the disk free** (v3.2.0, `upload.session_create`
  422 "the upload needs ..., more than can be stored while keeping 12.6GiB free" on a 252 GB host
  disk). The shared development host is often below that, so `volume_backup.upload` runs on the
  tmpfs agent of `TestVolumeBackupV3_Upload` (`/tmp` on tmpfs, as `TestProjectV3_Archives`).
  `platformBackupUpload` of `TestPlatform_Backups` (manager b) fails with that 422 on such a
  host; on GitHub's runners the reserve is small and it passes.
- **Rustic helpers removed before Arcane reads them.** Now and then a Rustic call on the shared
  daemon fails with "failed to read Rustic output: ... can not get logs from container which is
  dead or marked for removal" (500, or 400 from `volume_backup.discover`), and Arcane logs
  "removal of container ... is already in progress" when it removes the helper itself: something
  else removed the stopped helper first. Cause (v3.2.1): every Arcane that
  starts with local Docker runs `CleanupOrphanedVolumeHelpers` (bootstrap/bootstrap.go:364,
  internal/volume/helpers.go:372), which lists every container of its daemon, running ones
  included, and force-removes each one labeled `com.getarcaneapp.volume-helper=true`
  (pkg/volumes/helper.go:64); Rustic helpers carry that label (pkg/rustic/run.go:73), as do
  capture helpers (internal/backup/capture.go:232). So any scenario that enrolls an agent on the
  shared daemon could fail a concurrent Rustic run of another domain. Arcane v3.3.0 fixed it
  (getarcaneapp/arcane #5262: every helper carries `com.getarcaneapp.volume-helper.owner` with its
  instance's id, and the startup cleanup keeps other instances' helpers), so the volume_backup,
  backup and project_backup scenarios no longer retry that failure: a Rustic call that fails this
  way now fails its scenario. One older Arcane still starts on the shared daemon:
  `TestPlatform_PrivateManager`'s manager on `platformLegacyArcaneVersion`, whose cleanup removes
  every helper whatever its owner. The scenarios run one at a time, so no Rustic call of another
  scenario is in flight then.
- **Browse helpers of manager a outlived `volume.delete`** in an upload scenario (409 "volume is
  in use" by a `ghcr.io/getarcaneapp/tools` `sleep infinity` container for 30s and more) after
  `volume.workspace_file_get` reads through manager a of volumes an agent had written. The upload
  scenario reads those volumes with a one-shot busybox instead, and its volume cleanup tries the
  scenario's environment and the agent in turn.
- port.list rows come from Arcane's cached container inventory, refreshed on Docker events: wait with Eventually after a
  create, start or stop. Scope every assertion with search on your own name prefix (local, agent, edge and b-local share one
  daemon), and never assert an exact grandTotalItems.
- port.list has one row per host binding (the id is containerId:hostIp:hostPort:containerPort:protocol). The estate's
  daemons have IPv6, so Docker (since 20.10) publishes a binding without a host IP (`ports`, or `portBindings` with no
  `hostIp`) on 0.0.0.0 and on `::`: two rows with the same host port, ids `<id>:0.0.0.0:<p>:80:tcp` and
  `<id>::::<p>:80:tcp` (the `::` between two separators); a single-stack daemon gives the first only. So TestPort_V3's three-row fixture binds
  `hostIp: 0.0.0.0` explicitly for its counts, while its container C and TestPort_V3Podman (Podman binds 0.0.0.0
  only) publish with no host IP and accept one `::` row with the same host port beside the 0.0.0.0 one
  (portCheckUnspecified), and TestPort_V3Swarm's host-mode port reads every row instead of counting.
- On the Swarm environment a service port published in ingress mode (the default) has no port.list row; a host-mode one has
  a row for the task container (containerName <service>.1.<task>). Read ingress ports with swarm_service.get.
- A role granting containers:list on one container (resourceType container) is refused by port.list with 403
  "permission denied: containers:list": the handler wants the permission in the whole environment (port/handler.go:41).

### Notes: environment, event, activity, job, system

- **Enrollment tokens embed manager a's ARCANE_APP_URL** (`http://localhost:13552`), so the snippets carry no
  ARCANE_MANAGER_API_URL and an agent the suite starts inside a dind daemon cannot reach that address: keep
  `ARCANE_MANAGER_API_URL=http://arcane-a:3552` in its environment (still honoured as an override).
- **Never call environment.deployment_snippets on the estate's environments**: it replaces the environment's bound
  enrollment token (the old record is deleted, used or not). Their tokens e2e-agent, e2e-edge, e2e-swarm and e2e-podman
  show in environment.enrollment_token_list.
- environment.enroll with an unbound token and an empty hostname creates an environment named Agent with apiUrl
  agent://agent: name hostnames mcpe2e-environment-... and register environment.delete for every environment enroll
  creates. environment.test on an environment whose agent is not connected answers 500 "unexpected error occurred" with
  the probe's message in errors[0], not a 4xx.
- **Enrollments are rate-limited per client IP**: /api/agents/enroll allows 30 a minute with a burst of 10
  (manager_bootstrap.go PerIPRateLimitForPaths), and every arcane-mcp the suite starts calls from the same address (an MCP
  call cannot send X-Forwarded-For). TestPlatform_EnvironmentEdge retries a 429 after 10 s (ev3Enroll, ev3EnrollRefused).
- **Agent mTLS needs a manager of the test's own.** The estate's managers run with agent mTLS disabled, so the three mTLS
  downloads answer 404 there. TestEnvironmentV3_MTLS starts ghcr.io/getarcaneapp/manager:<estate version> in the primary
  daemon with ARCANE_AGENT_MTLS_MODE=optional, ARCANE_LOCAL_DOCKER_ENABLED=false (it never touches the shared daemon),
  /app/data on tmpfs and an ARCANE_DEFAULT_ADMIN_PASSWORD that passes v3's password policy. The CA is generated on the
  first deployment_snippets; agent.crt appears only once an agent enrolled with a CSR.
- **A connected agent of the test's own** (ev3Agent) is the only place for environment.tunnel_restart, sync, test and
  version success, and for update enabled=false: disabling closes the tunnel and refuses the agent token, and the agent
  (reconnect backoff up to 10 s) is back within seconds of enabled=true. tunnel_restart answers reconnected true with a new
  sessionId, and environment.get then shows agentTunnelStats.lastDisconnectReason "restarted by user".
- **Daemon events are recorded once per Arcane process that watches the daemon.** Manager a's local, agent and edge share
  one daemon, so a volume created on local leaves "Volume created: <name>" (environmentId 0) and, from the agent and edge
  processes, "Docker volume create: <name>" (metadata.source docker) under their environment IDs. Filter by environmentId
  and metadata.source when a scenario counts events. event.list_recent reads the manager's log: an unknown environmentId
  answers an empty list, not 404.
- **event.wait_changes wakes on any change of the environment**, whatever since says, and the estate is shared: never
  assert that a wait timed out with an unchanged map, and keep wait at 15 s or less. On a remote environment the agent
  answers (environmentId "0", the agent's own epoch). To wake it with a change of the scenario's own, make the change from
  a goroutine through a client straight to the manager (evClient in event_v3_test.go; a T is not safe for concurrent
  calls). event.delete publishes a change of kind event on environment 0, a deterministic check.
- **activity.clear_history only on an environment of the test's own**: it deletes every finished activity of the
  environment, of every user, and other scenarios poll their finished activities on local, agent and edge.
  TestActivityV3_ClearHistory enrolls an agent of its own (actAgent). Filter every activity.list by the resource name of a
  container of the scenario: the lists are shared.
- **Activities of a remote environment live on its agent, started by the manager's user.** A stop through the Agent
  environment is listed and read with that environment's id; manager a's local environment neither lists nor finds it
  (404), though both manage the same daemon. startedBy.username is the caller's (the API key's owner) since Arcane v3.4.0
  (#5408), and a cancel forwarded by the manager logs "Cancellation requested by <the caller>" since v3.4.2 (#5553). Only
  what the manager forwards without a user, such as a webhook's action, is still started by 'agent'. A plain container
  lifecycle activity logs one message ("Container stopped"); the start text is only the first latestMessage.
- **A stubborn stop to cancel**: actStubbornCmd traps SIGTERM without exiting, so a stop waits for Docker's 10 s timeout
  (container.create cannot set another), and logs a mark when SIGTERM arrives. **Cancel only after that mark**
  (actAwaitTerm waits for it, at most 8 s): Arcane v3.2.1 lists the running row before it registers the activity's cancel
  function, and a cancel in between answers 200 with a cancelled snapshot, but the stop runs on and the activity ends
  success (seen once, with a cancel 7 ms after the stop began). Docker sends SIGTERM only after the registration,
  so a cancel right after the mark lands several seconds before Docker kills the container (each container.logs call
  takes about 2 s): put checks of the running activity before actAwaitTerm (actStartStop, then the checks), not between
  the mark and the cancel. A cancel that reached the work answers the running snapshot.
- **Job schedules are five cron fields or a descriptor** (@daily, @every 7h) on Arcane v3: six fields are refused with 400
  "expected five fields" (job/service.go:196). TestJob_V3 changes eventCleanupInterval on the manager and on the agent and
  restores both.
- **Never run scheduled-prune or auto-update on the estate**: job.run and job.run_lifecycle need confirm=true for them and
  TestJob_V3 asserts only the refusal. docker-client-refresh is the safe job to run, vulnerability-risk (about 0.3 s) the one
  to queue a second run behind and cancel. Every manually runnable job succeeds on manager a, so a successful retry is
  asserted only by TestPlatform_Backups (a system-backup run fails on manager b). The agent's catalog lists the
  manager-only jobs, which the manager refuses to run there; ack of a run only the agent knows answers 404. job.run's
  answer has no success field (the envelope is unwrapped): assert message and runId.
- **A private Arcane on v3 refuses its v2 environment names and has no default password**: a legacy variable
  (ENCRYPTION_KEY, APP_URL, ANALYTICS_DISABLED, UPDATE_CHECK_DISABLED) stops it at start, and without an
  ARCANE_DEFAULT_ADMIN_PASSWORD that passes the policy the admin gets a random password. platform_upgrade_test.go and
  platform_privmgr_test.go set the v3 names and a password.
- **Daemon-wide system actions run on a daemon of the test's own**: TestSystemV3_PrivateDaemon runs system.prune_all,
  system.containers_lifecycle (stopall too) and the disk usage figures on a docker:28-dind on the Swarm daemon behind a
  tunnel agent of its own, so stopall stops nothing of Arcane and the figures are exact. zz_global's system tests run
  alone (see "Daemon-wide scenarios run alone").
- **The upgrade-job routes stay on the manager** (system.upgrade_job_get through the Agent environment answers the
  manager's 404), and no upgrade job runs on managers a or b: only on the private upgrade manager (platformUpgradeGuard).
  An instance that ran no upgrade answers the progress stream at once with one replayed done event (percent 100), then
  closes; event-stream actions return each event as {event, data}: assert on data.
- **Manual system backups have no projects since v3.2.0** (backup/service.go:803-817): only the safety backup before a
  restore holds them.

### Notes: swarm, swarm_node, swarm_service, swarm_stack, swarm_task

- **The estate's Swarm environment is one shared single-node swarm: only read it.** Cluster changes (swarm.init,
  join, leave, spec_update, join_tokens_rotate, unlock, node promote, demote, drain, removal, the agent bindings,
  reconcile and deployments) run on swarms of the test's own: docker:28-dind daemons on the Swarm daemon behind tunnel
  agents of their own (random ARCANE_PORT and ARCANE_ACTOR_PORT, tmpfs data, enrolled with a token), as
  TestSwarmV3_PrivateSwarm (two daemons, pools in 10.241-10.245/16) and TestSwarm_MultiNode (startSwarmNode in
  swarm_helpers_test.go) build them. Never let an estate environment init or join a swarm, not even as a failure probe,
  and never pass the estate's agents to swarm.join_environments although swarm.join_candidates lists them.
  swarm_node.agents_reconcile on the estate's swarm would bind e2e-swarm to its own node, and agent_deployment_create
  would add a pending environment for it.
- **Stack services need no placement constraint since Arcane v3.3.0.** Before it (getarcaneapp/arcane #5214), a stack
  update that kept a digest without asking the registry dropped the Placement Docker set at create, and dockerd 28
  panicked on it (swarmkit's nodeMatches) and crashed the estate's Swarm daemon once. TestSwarmStackV3_Lifecycle
  asserts that a resolveImage never update keeps the platforms. Should the estate ever run an older manager, the
  recovery is: stop docker-swarm, move /var/lib/docker/swarm aside in the volume arcane-mcp-e2e_swarm-data, start it,
  docker swarm init, then provision await.
- **Pin test services to the leader** with TaskTemplate.Placement.Constraints node.id==<id from swarm_node.list>:
  throwaway nodes other scenarios join to the estate's swarm would otherwise take replicated tasks (their containers
  are then missing from container.get) or extra global tasks.
- **Arcane caches each environment's swarm identity for 30 s** (nodes/service.go:90, swarmNodeIdentityCacheTTL), and
  swarm.join_environments, agent.candidates, agents_reconcile and agent_binding_set's identity check trust it: after a
  node joins, leaves or joins again with a new ID, wait out the TTL or poll swarm_node.get for up to 45 s. Since
  v3.4.0 Arcane's own swarm.init, swarm.join and swarm.leave of a remote environment drop its entry
  (nodes.RemoteAction), so a node that leaves through Arcane can join again at once; one that leaves with the docker
  CLI cannot (Easy Join answers "environment is active in another swarm cluster"). That is why swv3Fixture.reset
  leaves through Arcane and uses the CLI only for a locked or pending node.
- **A removed node's binding stays**: after swarm_node.delete and a new join (a new node ID) agents_reconcile skips the
  environment and agent_binding_set answers 400 "environment is already bound to another swarm node" until
  body.rebind is true. agent_binding_delete succeeds for any nodeId on a manager: one that nothing is bound to is looked
  up in the swarm, so a hostname or an ID prefix finds its node. agent_deployment_delete never asks Docker.
- Docker refuses the last manager's demotion with "can't remove member from the raft: this would result in a loss of
  quorum" while a just-demoted second manager is still leaving the Raft, then "attempting to demote the last manager
  of the swarm"; both come back as 400.
- **swarm.init forceNewCluster right after an init fails about 1 run in 5**: the daemon's log says 0.0.0.0:2377 is
  still bound by the stopped manager. Since v3.4.2 (#5576) the error carries the agent's reason (v3.4.1 answered 500
  "Failed to initialize swarm" without it). swv3ForceNewCluster logs the error and the daemon's log and retries once.
- **Swarm refusals keep their reason since v3.4.2** (#5576): on an agent environment init answers 400 "swarm spec is
  required" for a null spec, 400 'failed to parse default address pool "nope"', 400 'swarm spec must be named
  "default"' (Docker's) and 409 "this node is already part of a swarm", leave outside a swarm 409 "Swarm mode is not
  enabled", a manager's leave without force 503 with Docker's text naming --force (the local environment too), and
  unlock on a worker 503 "This node is not a swarm manager" (Docker's). v3.4.1 put "Failed to initialize swarm",
  "Failed to leave swarm" or "Failed to unlock swarm" in place of the reason, and answered the leave without force
  and the worker's unlock 500.
- An autolocked dind comes back locked after container.lifecycle restart (its swarm state is in the container's
  anonymous /var/lib/docker volume); while locked swarm.info answers 409 "Swarm mode is not enabled", swarm.leave
  (force true too) the same 409 since v3.4.2 (v3.4.1: 409 "Failed to leave swarm"), and swarm.status (read from the
  engine since v3.4.0) enabled false alone. A join
  with a rotated-out token fails at once with 400 and leaves the engine inactive. swarm.spec_update resets what the
  spec leaves out (Labels {}, Dispatcher HeartbeatPeriod 0, AutoLockManagers false). swarm.status answers clusterId
  and managerNodeId only on a manager.
- **Durations are integer nanoseconds**: a string duration in swarm_service.update is refused by the input schema
  before Arcane sees it (a direct REST call gets Arcane's 422, swarm_service.create gets 500 failed to parse service
  spec); integer durations round-trip.
- **A scale down and a service delete remove the task containers with their anonymous volumes** (a Mounts entry of
  Type volume without Source); a named volume stays and can be deleted a few seconds later. A service removed while
  its daemon was down leaves exited task containers (<stack>_<service>.1.<task id>) that hold the stack's named
  volume (409 "volume is in use"): container.delete them first. swarm_service.scale is
  destructive (every scale, up or down): call it with confirm.
- **Swarm stack names**: Arcane names configs and secrets <stack>_<key>_<12 hex of the content hash> and services
  <stack>_<service>; Docker caps config and secret names at 64 and service names at 63 characters, so swsName keeps
  the label and config keys short. Write mirror.gcr.io/library/<name> in the compose itself: swarm_stack.deploy
  (resolveImage always by default) and swarm_stack.up query the image's registry at every deploy, even for a local
  image. swarm_stack.up is destructive: call it with confirm.
- swarm_task.list has no filter and keeps the swarm's task history; since v3.4.2 (#5549) a task's name is
  <service>.<slot>, or <service>.<nodeId> for a global service, shared by the past tasks of the slot, and error is
  Docker's error alone, "" for a running task (v3.4.1: name "" and error "started"). Search your service name
  prefix. search matches name, serviceName, nodeName, task id and currentState only; only order=desc in lower case
  reverses; limit 0 or -1 returns everything and ignores start. A failing on-failure service with MaxAttempts 1
  settles at two failed tasks in slot 1; an unsatisfiable constraint gives one pending task with no node and error
  "no suitable node (...)".
- Manager a's local environment and the Agent environment are not in a swarm: swarm reads there answer 409 "Swarm
  mode is not enabled"; a worker's environment answers 403 "Swarm manager access required".

### Notes: swarm_config, swarm_secret, podman, podman_pod, podman_quadlet

- **Swarm configs and secrets** go on the shared swarm named mcpe2e-<domain>-<run>-<surface>-...: always pass search
  (the lists are shared), Docker caps the names at 64 characters. spec.Labels is optional on create since v3.5.0
  (this server refuses a lower-case or unknown key before the call); bad or unpadded base64 gets Arcane's 422. An
  ID resolves the full ID, a unique ID prefix or the exact name, never a name prefix. An update with a version that
  is not current answers a bare 500 (0 uses the current one). A delete is refused while any service spec references
  the config or secret (a 0-replica service pinned to the leader holds it without a pull or a task) and succeeds at
  once after that service is deleted. Docker never returns a secret's Data. An unknown spec.Driver plugin takes
  about 17 s before a 500: keep it out of scenarios.
- **Never install a template quadlet (`name@.container`) on the Podman leg.** Podman 5.8's quadlet list asks systemd
  for `name@.service`, which has no instance, and fails; Arcane answers 500 to list, get, update and lifecycle of every
  quadlet on the host, and to the template's own delete. Recovery: a busybox container created through Arcane on
  the Podman environment with /etc/containers/systemd bind-mounted (not privileged), rm -f the file, remove the
  container.
- **Quadlet extra files must sort after the quadlet's file name** (Podman 5.8 handles uploads in byte order): a.env
  beside b.container, or web.conf beside web.container, is refused with 400 "not a supported Quadlet file type" while
  the quadlet itself is installed (a retry answers "already exists"). Use stem.env beside stem.container.
  installedQuadlets is keyed by the temporary upload path, not the file name. Podman 5.8 writes a replaced quadlet
  without truncating it: arcane-mcp pads a shorter content with blank lines; extra files cannot be padded.
- **The quadlet name filter is an unanchored regular expression** (a prefix keeps longer names), and get, update and
  lifecycle look a quadlet up through it, so a name with +, ( or [ is never found (404). Set ContainerName= to the
  scenario's mcpe2e- prefix (the default is systemd-<stem>). A delete leaves Podman's hidden
  /etc/containers/systemd/.<name>.asset and systemd remembers the removed units as failed (the leg's systemd reads
  degraded: `systemctl reset-failed 'mcpe2e-*'` in the podman-agent container clears it). TestPodmanQuadletV3 takes
  about 100 s per surface.
- **Doing something on the Podman host** (v3.4.1): `pqHostHelper` starts a busybox container through Arcane with the
  host's /etc/containers/systemd and /run mounted, and `pqHost` runs a command in it. TestPodmanQuadletV3Outside writes
  a quadlet into a subfolder with it: Podman lists it (Not loaded until systemd reloads, which a start does by itself),
  podman_quadlet.update refuses it with 409, and podman_quadlet.create of the same name is not refused but writes a
  second file. The list then has a second row without a name, update still answers 409, and each delete removes one
  file, the install directory's first, so the scenario deletes the name twice.
- **A quadlet with a syntax error is not "Not loaded"** (v3.4.1): TestPodmanQuadletV3Syntax installs one, and its
  status is Podman's parse error (parsing Quadlet file ...). Not loaded is for a file the generator refuses, such as
  one without Image=, or one systemd has not read yet.
- **The Podman leg's journal is closed to Arcane until a scenario opens it** (v3.4.1). The agent runs inside the
  podman-agent container, so it reads /run/arcane-journal, as any containerized Arcane does, and the leg has no such
  path: podman_quadlet.journal answers 503. TestPodmanQuadletV3Journal links it to /var/log/journal through its helper
  and removes the link at the end. The path is fixed, so two runs of that scenario at once disturb each other. A unit
  without an [Install] section that stops cleanly is unloaded by systemd and its journal answers 503 again, while a
  failed one, or one with an [Install] section, keeps it. With LogDriver=k8s-file the journal holds Podman's lines
  only. podman_quadlet.preview works as it is: the leg's agent has Podman's generator beside it, which
  Arcane's own container images do not.
- **A .kube quadlet ends when its last pod stops**: TestPodmanQuadletV3KubePodStop installs stem.kube with its
  manifest as the extra file stem.yaml (Yaml=/etc/containers/systemd/stem.yaml), starts it (confirmed), and stops its
  pod with podman_pod.lifecycle, unconfirmed: Podman stops the service container, the unit stops, and its
  ExecStopPost podman kube down removes the pod and the manifest's Podman secret. The scenario records that gap
  (documented in safety.md); its names use the mcpe2e-podman_kubeq- prefix. It then starts the quadlet again and
  kills the pod's container with container.lifecycle (confirmed, and the refusal without confirm names the unit):
  the kill goes to Podman, the pod's exit policy stops the pod, and the unit ends the same way. A third start ends
  with a kill of the manifest's service container (the first 12 hex digits of the manifest's SHA-256 and -service),
  which ends the unit at once, the pod still running, with the same kube down.
  TestPodmanQuadletV3KubeContainerStop (prefix mcpe2e-podman_kubes-) checks that container.lifecycle stop and
  restart of the pod's container and of the service container are refused without confirm, naming the unit and the
  quadlet, and what they do once confirmed. No Arcane route starts a podman-kube@ unit by name, but a .container
  quadlet whose [Unit] has Wants= and After= podman-kube@-etc-containers-systemd-<file>.service starts it with its
  own unit (the manifest is the quadlet's extra file, named without dashes, which systemd would write as \x2d in the
  unit's name): TestPodmanQuadletV3KubeTemplateStop (prefixes mcpe2e-podman_kubet- and mcpe2e_kubet_) checks that
  stop and restart of its containers ask, naming the unit, that a confirmed restart plays the manifest again (new pod
  container and service container) and a confirmed stop runs podman kube down (pod, containers and secret gone)
  while the starter quadlet's unit keeps running, and that a plain container on the leg stops, starts and restarts
  without being asked. TestContainerV3_StopReadsFirst checks the Docker side: a stray unit label does not ask, and
  a key granted containers:stop and containers:restart only stops and restarts without being asked, since Arcane
  stores containers:read (and containers:list, activities:read, activities:list) with those grants. stopall of
  system.containers_lifecycle reaches the same units but is not run live, as it would stop every container of the
  shared estate.
- **podman_pod.prune cannot be filtered** (Arcane v3.2.1 sends Podman no filter, pkg/podman/pods.go:305-307) and
  removes every Exited or Stopped pod of the shared leg (Stopped: some containers exited, none runs). TestPodmanPod_V3
  prunes only when every such pod is its own, waiting up to two minutes, else skips that step (declared in
  cmd/audit_e2e_coverage/skips.go, shared-engine, intermittent): remove your pods, do not just stop them. A
  podman.kube_play with start=false leaves a Created pod, which prune does not take.
- **A pod stop is a no-op unless the pod is Running**: Podman answers 304 for a Degraded or Paused pod and Arcane
  still reports completed; kill with SIGTERM leaves busybox sleep running while the infra container exits (Degraded).
  podman_pod.delete without force removes a pod whose only running container is the infra one, and takes the
  anonymous volumes (a kube emptyDir included) but not named volumes. podman_pod.stats of a stopped container reads
  0.00% and -- and gives 12-character IDs.
- **podman.auto_update_run runs in systemd mode on Podman 5.8**: Arcane starts podman-auto-update.service, which
  updates every io.containers.autoupdate container of the host and then runs podman image prune -f. Only podman
  scenarios call it; no other scenario may rely on a dangling image there or label a container for auto-update. Its
  REST options (dryRun and the rest) answer 400 "requires Podman 6.2 or later".
- podman.status on a Docker environment answers 200 with detected false and podman.info 400 "Podman was not
  detected"; podman.kube_generate of an unknown name relays Podman's 500 (assert the message); a Deployment plays as
  one pod named <deployment>-pod; kube_down removes the pods and the manifest's Secrets, and with force its
  PersistentVolumeClaim volumes too.

### Notes: podman_secret, registry, template, git_repository, app_image

- **Podman secrets are host-wide on the shared leg**: always pass search to podman_secret.list. Podman's create
  refuses with 500 (not 409) a name in use, a bad name, an unknown driver and a value of 512000 bytes or more.
  podman_secret.update is a replace by name: an unknown name creates the secret, a full ID replaces it but answers
  404 (Arcane re-reads by the old ID), an ID prefix would create a secret named after it; it keeps the name and
  createdAt under a new id. podman.kube_play replaces a secret with the name of a manifest's Secret even without
  replace, and also when a later document of the manifest fails (Podman plays Secrets before Pods and undoes
  nothing): every kube_play asks for confirm. In list only a lower-case order=desc reverses.
- **Registries are manager-wide and pushed to the agents**: every registry change on manager a reaches the four
  agents in the background, so keep registries short-lived, described mcpe2e-registry-..., and delete them.
  registry.update asks for confirmation when it passes token, awsSecretAccessKey or awsAccessKeyId (even ""). The
  in-estate registries (platformStartRegistries) pull mirror.gcr.io/library/registry:2 and seed from the mirror's
  busybox; the daemon pulls plain HTTP only through 127.0.0.1:<published port>. Arcane cannot browse the TLS
  registry (it does not trust the throw-away CA, only the daemon does), so the browse refusals use a third,
  authenticated plain registry with deletes disabled (regStartLocked). Browsing caches names for 30 seconds: push
  before the first registry.repositories of a registry id. registry.pull_usage counts pulls per host on manager a's
  own daemon. "Registry saved (no credentials to test)" is reachable only through registry.sync (manager b).
- **Templates and template registries are manager-wide**; the estate seeds none. template.download names the local
  copy after the remote slug (uptime-kuma), not your prefix: delete it by the returned id. Arcane fetches
  registries only from public addresses, so the scenarios use the public getarcaneapp manifest on
  raw.githubusercontent.com; while every enabled registry fails, an unknown template id answers that registry's
  error instead of 404, so keep a failing registry disabled or delete it at once. template.update confirms when it
  sends content or envContent, template.download on every call. template.list search reads names, description and
  tags, not ids. A registry_update with name and description set saves a changed url without a working fetch.
- **git_repository.sync replaces the instance's whole set field by field**: a listed repository loses every field
  and credential its item leaves out, and a dropped repository a GitOps sync there uses is kept and answered with 409.
  Run it only on manager b. A git_repository.delete on manager a is refused with 409 while a sync of a remote
  environment uses it (TestGitRepository_V3/agent_cascade). test, branches and browse_files answer 400 for an
  unknown id (404 on get, update and delete). Repository names are mcpe2e-<run>-<surface>-git_repository-<label>.
- **A saved Git credential authenticates live only over SSH here** (TestGitCredential_V3, Arcane v3.4.0): Arcane
  sends an http one only to an https:// URL, and the managers trust no certificate the suite could make. gitcredServer
  runs sshd in the alpine/git image with the same host key in every run, because accept_new writes the key of
  `docker:<port>` to each Arcane's known_hosts, which outlives the run while the daemon hands the port out again.
- **Never save a gitSyncMax setting on an environment of the estate** (TestGitOps_V341/own_agent): since Arcane v3.4.0
  a saved one, even at its default, overrides the limits of every sync there, and no action unsaves it. The scenario
  saves them on an agent of its own (pbAgent), each surface another setting. That agent is also where a project's files
  can be edited behind Arcane's back for the configuration drift. It sits on the daemon's default bridge, where the
  name `docker` does not resolve, so it clones from the git server's bridge address (gitopsBridgeURL).
- **job.run of a GitOps sync is not the same on an agent** (TestGitOps_V341/always_job_run_agent): the agent records
  the manager's run with trigger remote, so an always sync of an unchanged branch is skipped there and redeployed on
  the local environment, while gitops.sync and a webhook redeploy it on both. Every request the manager sends an agent
  runs as the agent's own user, so {user} in a backup's commit message is agent there (commit_message_agent).
- **Branding uploads change the whole manager**: app_image uploads and deletes run on manager b only and leave it
  as found (the custom*Hash settings, read with settings.public, are empty on a fresh estate). A custom slot's hash
  is the hex of the first 8 bytes of the upload's sha256; logo and favicon come back byte for byte, a PWA icon only
  as Arcane's resized re-encodings (compare pixels). loop on app_image.get_logo has no effect in v3.2.1 (the
  scenario asserts the one-shot animation, so it fails when Arcane fixes it).

### Notes: backup, project_backup, s3_destination, upload, build

- **No estate Arcane can back up a project or keep a succeeded system backup.** Arcane reads project files through a
  helper container binding the folder as its own container mounts it, and the managers and estate agents run in
  containers of the host's daemon while managing the dind daemon, so every project backup ends failed with "could
  not detect Arcane container" (seen on manager b). TestProjectBackupV3_Lifecycle enrolls an agent of its own inside
  the dind daemon (pbAgent, on the daemon's default bridge, dialing manager a by the address `nslookup arcane-a.`
  answers there, projects under /e2e-projects/<name> bound at the same path). Never give a dind container the label
  `com.getarcaneapp.arcane=true`: it disturbs the other scenarios.
- **Busybox's nslookup never asks a bare name when resolv.conf has a search domain.** For a name without a dot it
  asks only `<name>.<domain>` for each search domain, and a GitHub runner's search domain (`*.internal.cloudapp.net`)
  reaches the dind daemon and its host-network containers, so `nslookup arcane-a` fails with NXDOMAIN there and
  passes locally (`search .`). Look a compose name up with a trailing dot (`nslookup arcane-a.`), which skips the
  search list. Libc lookups (ping, wget, Arcane itself) still try the bare name and are not affected.
- **The private manager** (TestPlatform_PrivateManager) runs in the primary dind daemon with its socket, data and
  backup repository on volumes of its own, named mcpe2e-backup-<run>-priv-*. Since v3.2.0 a manual system backup
  covers Arcane only, so a browsable backup is taken on ghcr.io/getarcaneapp/manager:v3.1.1, then the container is
  recreated on the estate's version with the same volumes; the full restore works on this cgroup v2 host. Stop an
  Arcane container before replacing it on the same data (container.lifecycle stop): its actor runtime allows one host
  per data directory, and a killed one blocks the next for the 150 s health deadline.
- **Manager b stores no system backup recovery key on a fresh estate**, and a stored key cannot be removed:
  TestBackupV3_Manager never stores one (it sends platformRecoveryKey per call and asserts a keyless manager's
  refusals); TestPlatform_Backups and TestVolumeBackupV3_Lifecycle store it, after which those refusals are skipped.
  backup.discover knows snapshots per destination: a second destination on the same bucket and prefix records them
  again as remote-<destination>-<snapshot>.
- **S3 destinations are manager-wide**: the s3_destination scenarios run on manager b only. s3_destination.sync deletes
  every destination it does not list (the backup scenarios keep theirs on b while they run): TestS3DestinationV3_Sync
  waits two minutes for b to hold only its own and else skips (declared); do not run the sync scenarios beside the
  backup ones. Never send a destination body without endpoint but with a region: that is AWS S3 and Arcane contacts
  the real cloud. platformStartS3 returns only once versitygw answers HTTP at the endpoint Arcane is given
  (platformAwaitS3): an open published port is not enough, since Docker's proxy accepts connections before the gateway
  listens, and a connection test sent then answers "connection refused". Sync stores the call's time as updatedAt. A disabled per-volume policy with s3Enabled marks a destination in use without running a backup.
- **upload.chunk_get and upload.session_download read project-archive sessions only** since Arcane v3.4.0 (#5341): both
  need projects:export on the session's project, work on an agent environment, and answer another kind with 403. A chunk
  reads only from a complete session (409 while any chunk is missing). Image and build-workspace sessions carry no
  disk budget; project-archive and volume-backup sessions need 5% of their disk, so TestUploadV3_Download and
  TestUploadV3_Copy (a project bundle copied chunk by chunk from one agent to another) enroll agents of their own
  with /tmp and /app/data on tmpfs (upAgent: its own ports and backup volume, no project at the start).
- **Keep text downloads in scenarios well under 8 MiB**: the harness runs the server with ARCANE_MCP_MAX_DOWNLOAD_BYTES
  at 8 MiB, and a text download cut there is sent twice (text and structured content), past the Go SDK client's 16 MiB
  stdio frame, which closes the session and every cleanup with it.
- **The build workspace needs a root of its own**: the estate's managers and agents have no /builds and uid 65532
  cannot create it, so build workspace actions answer 500 until the buildsDirectory setting (environment scope) points
  at a writable directory; Arcane refuses one under /app/data (400). The build scenarios use /e2e-projects/<name>,
  delete it through a setting moved to /e2e-projects (bldDropRoot, retried on 409) and restore /builds. An agent uses
  its own setting and disk. build.workspace_update has no rollback: changes apply in order and earlier ones stay when
  one fails, and fileTreeRevision hashes paths and kinds only.

### Notes: user, role, group, api_key, auth

- **Identity is manager-wide, and the suite is one of its users**: the estate authenticates with a personal API key of
  the administrator named `arcane-mcp-e2e` on each manager (`apiKeyId` in the estate file), and manager a also lists
  its agent environments' pairing keys (`isBootstrap`, `Environment Bootstrap Key - <id prefix>`). Scenarios never
  update or delete either, never touch the administrator, its password or its sessions, and name every user, role,
  group and key mcpe2e-<domain>-<run>-<surface>-...; `_` is a LIKE wildcard in Arcane's search, so a scenario filters
  its own by `search` plus a name prefix. Deleting a user takes its keys, sessions and memberships; deleting a group
  its memberships, role assignments and IdP mappings.
- **LDAP sync runs on manager b against an OpenLDAP of the test's own** (TestUserV3_LdapSync,
  `mirror.gcr.io/bitnamilegacy/openldap:2.6` on the primary daemon, reached as `ldap://docker:<port>`). It fails unless
  b's LDAP settings are blank, sets `ldapStartTls` false and `ldapAttributeUserUniqueIdentifier` entryUUID, and undoes
  in this order: `ldapEnabled` false first (an enabled LDAP user that is not disabled cannot be deleted, 403), then the
  synced users, then the other keys in one call. Run it on one transport at a time: two copies at once break each
  other's guard or soft-delete each other's users. Local users, the administrator included, keep signing in with their
  local password while LDAP is on. A run that skips the individual surface leaves the openldap image behind.
- **Roles and permissions**: a role stores the permissions sent plus everything they require, so compare as a superset;
  build permission lists from `role.permissions`' permission field (an action's key is not always its verb). A grant
  reaches a signed-in holder within a second or two (scenarios poll). `assignedUserCount` counts distinct users, group
  members and federated credentials' service users included; a federated credential with an unreachable issuer
  (`https://mcpe2e-role.invalid`) is accepted without contacting it. A group's role grant for one environment gives
  only env-scope permissions there: groups:list and groups:read count only from a global grant. IdP mappings take any
  claim value, no identity provider needed; the same pair twice answers 500.
- **API keys**: an expired key is refused with 401 at once and works again as soon as `expiresAt: null` removes the
  expiry. The pairing key the api_key scenarios refuse to change belongs to a pending environment of their own
  (enrolled through its bound token and deleted with the environment). Personal keys (`api_key.my_*`) need a signed-in
  session: the scenarios sign in as a user of their own, and through an API key this server refuses them before
  calling Arcane.
- **The auth background image is per user**, shown only to that user while their preferences.backdrop is custom; it is
  not the login page's image, so scenarios use a user of their own. Keep test images small: over
  ARCANE_MCP_MAX_DOWNLOAD_BYTES `auth.backdrop_get` answers without the image (truncated true), and past about 11 MB an
  upload gets 413. `auth.bootstrap` is the web UI's session bootstrap read, not the creation of a first administrator.
- **Sign-in budget**: /api/auth/login and /api/auth/password are rate limited at 5 per minute per client IP, each route
  its own bucket; auth.change_password scenarios go through identityAs (random X-Forwarded-For). A wrong current
  password is a 401 ("Current password is incorrect"). A session that must change its password gets 403 on every route
  but auth.me, auth.bootstrap, role.permissions, auth.change_password and auth.logout; API keys are not held back. A
  personal key's auth.logout_other_sessions ends every session of its owner, the identitySession caller's included.
- `user.update` with a password, `role.update` with permissions and `api_key.update` with permissions need confirm:
  TestPlatform_V321Refusals, TestIdentity_UsersAndRoles and TestIdentity_APIKeys pass it.

### Notes: oidc, passkey, federated_credential, mobile_push, settings

- **No identity scenario contacts the internet**: OIDC runs against a fake provider per surface (TestOIDCV3_Login),
  passkeys with the software authenticator (identityNewAuthenticator: rpId localhost, zero AAGUID), the federated
  token exchange against an issuer of the test's own, and mobile push against the fake relay.
- **OIDC state is signed since v3.2.1**: oidc.callback takes only the `cookies.oidc_state` value oidc.auth_url returned;
  a hand-built state cookie answers 400 "state signature is invalid", and the ID token must carry the URL's nonce.
  auth_url's redirectUri is required by the schema and ignored (send ""). To alter a cookie's MAC change its first
  character, not its last (padding bits). The redirect_uri Arcane sends is built from the Host the caller reaches it
  at, so compare it from the same caller.
- **OIDC settings live in manager a's authentication scope**: TestOIDCV3_Login reads them first, blanks a leftover of
  its own client ID (mcpe2e-oidc-client), fails (never skips) on anything else configured, and restores every key in
  one call with oidcClientSecret "" included. Arcane caches a discovered provider for an hour per issuer URL, so each
  surface's fake provider has its own port; its CGIs read their status line from a `<name>.status` file. The callback
  is limited to 5 calls a minute per client IP and the device routes to 30: the scenario calls through identityAdmin.
- **Passkeys run only for users of their own** (pkNewUser): MFA on the estate administrator would stop the suite's next
  login at mfa_required. Every refused WebAuthn finish spends its ceremony (begin again before retrying); a wrong
  recovery code does not. Login, mobile, MFA, recovery and password step-up routes are limited to 5 a minute per client
  IP each, and this server replays a 401 once after renewing its session, so a wrong step-up password costs two calls.
  Check a revocation through auth.refresh on a refresh token, not through a second caller, which signs in again.
- **Federated credentials**: a rule starts disabled unless enabled is true and its issuer is not contacted until an
  exchange, so `https://mcpe2e-federated_credential.invalid` serves every step but a successful exchange; role.delete
  answers 409 while a rule uses the role (register the role's cleanup first). Exchange refusals are a bare OAuth 400:
  read the reason from event.list type federated.exchange (written asynchronously, poll on metadata.subject). The
  exchange is limited to 10 a minute per client IP. A successful exchange needs a manager of the test's own
  (TestFederatedCredentialV3_Exchange): Arcane fetches the issuer over HTTPS with the system pool, so the test serves
  discovery and JWKS from nginx with a throwaway CA's certificate (platformNewTLS) and starts a manager with
  `SSL_CERT_FILE` naming that CA; each subject token is accepted once (fresh jti).
- **Mobile push on manager a only**: arcane-a's relayUrl is the fake relay at `http://docker:18990` (fixed host port, one
  relay at a time), but **arcane-b's is the real relay `https://apns.getarcane.app`: never call a mobile_push action on
  manager b**. TestMobilePushV3 skips unless relayUrl is the fake relay. Turning apnsEnabled off revokes the channel in
  the background and, only once the relay accepts, deletes every device of every user of manager a. Event pushes need
  an enrolled environment's access token; other agents' activity can push to the fake relay too, so never assert the
  relay log holds only the scenario's lines.
- **Settings answers are snapshots split by scope** (manager 14 keys, authentication 43, environment 121, a remote one
  read through its agent), and each update refuses a key of another scope with 400. The settings scenarios change
  manager b and the estate agent's own copy only, and restore every value they read first; a restored key keeps source
  db, so assert on value. settings.public with an API key answers only the public keys. Never set depotToken on
  the estate: an empty value keeps it, so it cannot be cleared (an empty trivyServerToken clears it since Arcane v3.4.0). A refused locked
  projectsDirectory still creates the path: send an existing directory when asserting that refusal.

### Notes: notification, webhook, vulnerability, variable, diagnostics

- **Notification providers are manager-wide and reach the outside world**: TestNotificationV3 uses only manager a's
  generic provider (and googlechat, disabled, when nobody saved it), pointed at a busybox httpd of its own in the
  estate's daemon. It refuses to run over a generic provider that is not its own or over any enabled provider (a
  dispatch goes to every enabled provider subscribed to the event), refuses unless manager a's push relay is the fake
  one, and deletes what it saved. Never configure another provider with a real target, and never call notification
  actions on manager b. Credentials read back blank, and a blank or omitted one keeps the stored value (only a delete
  clears it). notification.dispatch needs an enrolled environment's agent token (ev3MustEnroll); each attempt is an
  event written before the answer. While the generic provider is on, other activity on manager a reaches its receiver
  too: assert the scenario's own markers. notification.test always speaks for environment "0", sends even when the
  provider is disabled, writes no event and answers 500 on a delivery error. gitStack deploys a swarm stack from a
  Git sync on the estate's swarm, to hold that it raises deployment_successful. Its repository is saved before the
  scenario's pending environment, so that it is deleted after it: Arcane refuses to delete a repository (409) while
  an environment it cannot reach exists.
- **webhook.trigger confirms on every call**: `t.MustConfirm` for a trigger and `t.MustFail(..., true)` for a refusal
  probe (disabled 403, unknown token 404), or the probe matches the confirmation refusal. Unknown tokens share one
  bucket per client address (60 a minute, burst 10) with every arcane-mcp on the machine: whRefused waits out a 429;
  never probe the limit itself. **Never trigger an updater webhook on the estate**: it applies every pending image update
  of a daemon manager a's local, agent and edge and manager b share. A run of a container, updater or provider webhook
  is reported by its webhook.trigger event (whFireAndWait), and one of a project or gitops webhook, since Arcane v3.4.0,
  by its job_run activity with a message per target (whRun). On the local environment the project's own up, down,
  restart or redeploy gets no activity, while on a remote one the agent records it, started by agent (whByAgent). A
  skipped target, or one refused for its owner's permissions, gets no event. **Create and fire targetMode all only on
  an agent of the test's own without other projects** (whAll): it acts on every project of its environment, archived
  ones included. On a remote environment a project up or redeploy reads the agent's deploy stream since Arcane
  v3.4.2: it succeeds when the agent's deploy did and fails with the agent's own error ("project up failed: project is
  archived"), where v3.4.1 ended failed with "failed to decode response body" whether it worked or not. A webhook
  runs with the rights of the API key that created it, so a webhook of a key deleted before it fires fails: a
  container one with an error webhook.trigger event. A container redeployed by a webhook gets a new ID under the same
  name: register its removal by name.
  Update and redeploy fixtures pull mirror.gcr.io/library/busybox:1.37.
- **Vulnerability scans are keyed by the exact imageId string**, and every image delete or prune through Arcane deletes
  the scans (with their ignore records) of images no longer present on that daemon, so another agent's cleanup on the
  shared daemon can remove a scan: scan an image you own and read the result in the same test. TestVulnerabilityV3 scans
  mirror.gcr.io's alpine:3.10 (CVE-2021-36159) on manager a's local environment, scopes every ignore and bulk call to
  that image and CVE, and deletes the image only if the daemon did not have it. The scan result lists ignored findings
  too: assert ignores through vulnerability.list ignored=true or the summary's actionableCount. The first scan on a
  daemon takes about 20 s (Trivy image and database).
- **Global variables are manager-wide** and neither manager provisions one: TestVariableV3 and TestContainerV3_SecretEnv
  (one secret variable, whose value a standalone container holds) run on manager b (keys
  `MCPE2E_VARIABLE_<RUN>_<SUR>_<LABEL>`). On manager a an all-environments variable is written into every remote's
  .env.global (since v3.4.2 a secret one is pushed into every remote's memory instead, #5573), and injectIntoContainers=true puts it into every project deployed there, so scope such a variable to
  environment "0" of manager b and delete it at once. variable.sync deletes nothing; it rewrites each .env.global.
  variable.update confirms only when it sends value. variable.list orders by created_at, then key.
- **container.edit and container.redeploy answer only the new id and activityId** on v3.4.2 (measured 2026-12-22 on
  both managers, through the API and through every surface): every other field of the details is empty (name "",
  config.env and labels null), the fallback of Arcane's recreatedContainerOutput when its inspect of the new container
  fails, though container.get of the same id at once answers in full (the cause is not known). Read the recreated
  container with container.get (TestContainerV3_SecretEnv does, and checks config.env of the answer only when it has
  one).
- **A variable provider without values stops every deploy in its scope** (project and stack deploys answer "deploy
  refused because secret provider values are not loaded"), so a provider that cannot be read must never be left enabled
  on an environment other scenarios deploy to: save it with enabled false, or repair it in the next call, as
  TestVariableProviderV3 does for the two refused deploys it asserts on manager b. TestVariableProviderV3_Stack also
  refuses every deploy on manager a's Swarm environment, from its broken update until it deletes the provider (seconds,
  at most the 60 s it waits for the push), so do not run it beside other scenarios that deploy there. Once a broken
  source works again only variable.provider_refresh reads it at once: Arcane keeps the failure for 2 minutes, which
  variable.sync and an update without changes respect. The same refusal names "startup sync in progress" until a
  restarted manager or agent has had its first variable sync. The managers read the source, not the agents, and refuse
  loopback and link-local addresses, so the HTTP source is a busybox container on the primary daemon
  (`http://docker:<port>`). It answers with `nc -e`, so the script sees every request header. Arcane sends
  the fields of a templated JSON body in any order. A deploy that should see a value on the agent leg must wait for
  variable.sync_status to show that environment synced after the change.
- **diagnostics.server_logs returns nothing** once the manager has served a request (Arcane v3.2.1 drops the log stream
  at the first entry with a duration): assert its note, never a count. diagnostics.actors answers environment 0 with no
  name for every process. The heap and allocs text profiles run to about 70 MB on manager a: read them as protobuf, or
  the 8 MiB text sent twice breaks the stdio frame. The leak scan report is cached for 30 s across callers. Keep CPU
  profiles and traces at 1 s; only one CPU profile runs per process at a time.

### Notes: server, stream

- **The estate turns update checks off** (ARCANE_UPDATE_CHECK_ENABLED=false, locked), so server.version and
  server.app_version make no GitHub lookup: no newestVersion, updateAvailable false and releaseUrl .../releases/latest
  whatever current says. Assert what Arcane normalizes current to, never an update. The managers' Docker is a dind
  daemon over tcp, so Arcane cannot find its own container and server.app_version has no currentTag or currentDigest.
  The server reads are the manager's own routes: a remote default environment does not move them.
- **stream.snapshot's events channel carries change revisions, not event log entries**, and keeps every environment
  that changed since the manager started, deleted ones included (about 130 on the shared estate). Assert on
  environment 0 and on a revision rising (TestStream_Snapshot creates a container and waits for kinds.container of "0"
  to rise), never on the list holding only live environments, and never log a whole envelope. Opening snapshots
  arrive at once, so 2 to 3 s windows are enough; another scenario may add a second environments snapshot (assert at
  least one). The arcane-upgrade channel sends nothing on the estate, and an unknown channel gives an empty window. A
  user with no role is not refused: it gets version and empty snapshots.

### New in v3.5.0: plugins, SCIM and the changed answers

- **Plugins are this project's own.** `suite/plugin_v350_test.go` builds `testdata/plugin` for the estate daemon's
  platform and installs nothing else. The plugin writes every start, command and hook to a journal in its own
  directory, and the journal decides whether something ran. The scenario of `registryUrl` with `sha256` serves the
  package from a registry the test starts.
- **A plugin with hooks affects its whole manager**, so `TestPluginV350_Lifecycle` runs on a throwaway manager in the
  estate's daemon. `TestPluginV350_Agents` installs on manager a, with a plugin that has no hook, no permission and
  no background access. The throwaway manager's `check` hook always fails, which gives the 503 of a plugin that checks
  an action.
- **SCIM runs on a private manager** (`suite/scim_v350_test.go`): a manager has one token and one `scimEnabled`
  setting. The test plays the identity provider over plain HTTP and never prints the token.
- **Never run a throwaway manager of another `go test` beside the backup scenarios.** They share the estate's daemon,
  and a manager also cleans up volume helpers there. A full run does not overlap them.
- **A throwaway manager changes `notMounted` of `project.directories` on managers a and b.** They run outside the
  daemon they manage, so each takes an Arcane container it finds there for its own and keeps that container's mounts
  until it restarts. Do not assert `notMounted` on them.
- **ntfy** (`ntSurface.ntfy`): the settings are saved and read back, never sent: a null `password` clears the stored
  one, a blank host becomes `ntfy.sh`.
- **An upload that is no archive** answers `volume_backup.upload` with 400 "invalid archive" before any container
  stops, and uses its session up.
- **A system backup that matches no environment** ends its activity `success` with "No environment matched the backup
  selection" (`suite/platform_backup_v321_test.go`).
- **`image.prune` relies on a daemon with Docker's classic image store**, for `olderThan` (it compares build dates) and
  for the base image that loses its tags. A dind image that defaults to the containerd store would fail both.

### Arcane v3.4.1: projects and project backups

- **composeHash is in `project.compose` and in the answer of `project.update` only**, never in `project.get`. It hashes
  the contents, so a restored project has the hash it had before the edit (`TestProjectV341_Revisions`).
- **An edit with `composeHistoryLimit` 0 saves no revision and drops none**: the revisions there stay. On an agent
  `createdBy` is `agent`, whoever calls.
- **`project.metrics` has its first point within one sampling interval** (30 seconds by default) of a deploy. Assert it
  last in a scenario and wait up to two minutes.
- **Docker asks a registry for a tag twice when refused**: HEAD, then GET. `u5RegistryScript` (`project_v341_test.go`)
  counts only the GETs, so the count is the number of pulls Arcane tried. `127.0.0.0/8` is an insecure registry for
  Docker by default, so a registry on a port published in the estate daemon needs no TLS, and `127.0.0.1:1` refuses
  every pull at once.
- **Images of their own for a prune**: `pruneAfterUpdating` deletes the replaced image by its ID without force, and
  Docker refuses that for an image with tags in two repositories, such as a second tag of busybox. `u5Commit` makes
  each image with `container.commit`.
- **Bind mounts in project backups** are listed only while a container of the project mounts them, so deploy first.
  Arcane leaves out the project's own folder, the host directory of its `/backups` and the system paths, with any
  directory inside them or holding them, and a directory inside another listed one. A directory beside the project's
  folder, in the projects directory, is listed and backed up, but a restore of it always fails with "is mounted by a
  running container outside project": Arcane's own container mounts the projects directory and counts as one. So the
  directory `u5Binds` restores is outside the projects directory of `pbAgent`. `inUse` is never set for a bind mount, not
  even while another container mounts it (`u5BindInUse`).

### Streams and metrics scenarios on v3.4.1 (container.attach, container.metrics, system)

- **How a stream ends says nothing by itself.** A finished log or stats
  stream is a bare end of the connection, without a close frame. A stream the
  agent refuses is accepted by the manager first and then closed with 1014
  and no reason (`backend/pkg/ws/proxy.go`). An offline agent is neither: it
  answers 503 before the upgrade. A blank container ID makes the agent refuse
  any container stream (`TestStreamEnds_V3AgentRefuses`).
- **An agent allows five `system.stats` streams for everyone together**, since
  it sees one caller, its manager. `TestSystemStats_V3AgentLimit` holds the
  five on the Podman environment for a second or so: a `system.stats` of
  another scenario there at that moment fails.
- **Metrics are sampled every 30 seconds, and every instance keeps its own.** A
  new container has its second point within a minute, on manager a and on the
  agent alike, though both sample one daemon. `container.metrics` answers no
  points, not an error, for a name or a short ID.
- **The disk sum is not proven live.** Every environment of the estate sees
  one filesystem, so `diskUsage` is the same number whether it sums `disks` or
  reads the one holding `diskUsagePath`. `TestSystemMetrics_V3` logs how many
  disks each reports and would check the sum with a second one. That it is a
  sum comes from the source (`internal/system/children/host/service.go`).
- **The network figures are those of Arcane's own container**, not the
  host's: the instance reads `/proc/1/net/dev`, and the estate sets neither
  host networking nor `HOST_PROC`.

### Assertion depth and flakes

What an audit of how deeply each scenario checks its action (2026-12-22)
measured on the estate:

- **Docker prunes keep named volumes.** `volume.prune` removes only unused
  anonymous volumes. A container created with an anonymous mount
  (`hostConfig.mounts` with `type: volume` and an empty `source`; Arcane's
  schema needs `source` present) and deleted without `volumes` leaves one;
  `volume.create` refuses a blank name. `container.commit` without a
  repository leaves an untagged image that `image.prune` with
  `dangling: true` removes (`TestZZGlobal_Prune`).
- **`system.prune_all` answers before it prunes.** Its answer is an
  activity ID only; check the effect after `activity.get` says success.
- **Discovery imports only what the destination does not know.** Snapshots
  are recorded per S3 destination: a second destination on the same bucket
  and prefix discovers them again, and while those imported records exist
  the destination cannot be deleted (409, "in use"). Deleting an imported
  record forgets the shared snapshot; Arcane skips the forget for a
  snapshot already gone, so the first destination's records still delete.
- **A container start can outlast Arcane's timeout on a loaded runner.**
  `container.create` starts the container within the container operation
  timeout (60 seconds by default) and answers `failed to start container:
  ... context deadline exceeded` past it, leaving the container behind when
  its clean-up times out too. `usrCreateStarted` (`user_v3_test.go`) finds
  it by name and starts it.
- **ghcr.io rate-limits Trivy's database.** The first scan on a daemon
  downloads it from `ghcr.io/getarcaneapp/trivy-db`; a 429 fails the scan
  before it reads the image. `vulnScan` scans again after 30, 60 and 120
  seconds, waiting on the surface's context, and fails at once with the
  scan's error when a pause would leave less than four minutes.
- **A manager can exit on its own.** When SQLite stalls past the host
  health check (seen on a GitHub runner), Arcane logs
  `francis host failed ... context deadline exceeded` and exits with 1.
  In `e2e.yml` the managers and the Docker agents restart on failure (up
  to three times, `docker-compose.restart.yml`, which `up.sh` layers when
  `E2E_RESTART_ON_FAILURE=true`), and a step warns with every restart and
  every such container not running at the end. Read in Arcane v3.4.2, not
  seen in a run: an agent does not exit when its manager goes (its tunnel
  client redials every 10 seconds at most), and three restarts can be
  spent within about a second (Docker's delay starts at 100 ms), after
  which the container stays down. A local estate keeps Docker's default
  (no restart): it runs on the host's daemon, where a restart policy could
  bring a manager or an agent back on its own after a daemon restart,
  without the rest of the estate.
- **The X-Forwarded-For proxy opens a connection per request.** It once
  lost a response mid-body (`read error during body copy: use of closed
  network connection`) on the shared default transport;
  it now has a transport of its own without idle connections, and its
  errors are labeled with the target.

### New in v2.17.0 (unchanged in v2.17.1 to v2.17.3 unless noted; history)

- **The local environment is named after the host.** v2.17.0 renames a local
  environment still called "Local Docker" to the container's hostname, so
  look environment `"0"` up by ID, never by name.
- **A finished log stream ends without a close frame.** The log WebSocket of
  a container that exited closes the TCP connection after a short drain
  instead of sending a close frame; a container that printed nothing gives a
  bare EOF. arcane-mcp's log actions read that as the end of the log.
- **Proxied responses could be truncated on a reused connection (fixed in
  v2.17.2).** Through a direct agent on v2.17.0 and v2.17.1, between 1 in 60
  and 1 in 12 requests with a body sent on a keep-alive connection (image
  pulls, project redeploys), depending on the run, got the first lines of
  its progress stream and then EOF; the manager logs "Proxied response ended
  early ... use of closed network connection". arcane-mcp sent
  `Connection: close` on every request with a body to a remote environment
  until v2.17.2 shipped the fix (getarcaneapp/arcane#4592): 0 of 1000 pulls
  cut without the header, so the workaround is gone.
- **The Podman leg needs systemd, and systemd needs care.** Arcane lists and
  installs quadlets through Podman's quadlet API, which needs systemd on the
  Podman host, and drives their units and `podman auto-update` over the
  host's D-Bus, which it only reaches for a local engine; so the agent runs
  inside the Podman container (as root: `PUID=0`/`PGID=0`, or it cannot open
  the root-owned Podman socket). Podman 5.8 ships in images with systemd 258+,
  which no longer boots on cgroup v1 hosts, hence Fedora 42 (Podman 5.8,
  systemd 257) and `SYSTEMD_PROC_CMDLINE` with the legacy-hierarchy switches,
  which `up.sh` sets on cgroup v1 hosts only. Podman's storage must be a
  volume (overlay on the container's overlay refuses to mount), `/run` and
  `/tmp` are tmpfs, and the container has a private cgroup namespace (pod
  stats fail with "cgroup deleted" without it). A restarted agent waits for
  its previous actor-host registration to expire before it listens again
  ("the cluster has reached its maximum number of hosts"); `down.sh` and a
  fresh `up.sh` avoid that.

### New in v2.17.3

- **Direct agents log a deprecation warning** (#4619): `arcane-agent`,
  `swarm-agent` and the Podman leg's agent log "Direct agent mode is
  deprecated and will be removed in v3" at startup; the edge agent does not.
  The v2.17.3 estate kept its direct agents beside edge and the suite tested
  both (history: v3 removed direct agents, all four agents now tunnel). The manager UI marks direct
  environments as deprecated too; the API does not.
- **The estate runs the `manager` image name** (the `arcane` name is
  deprecated since v2.17.2, #4585, same digest). The image-name warning would
  not show here anyway: the manager finds its own image by inspecting its
  container through the Docker it manages, and the estate's managers run
  beside their dind daemons (tcp `DOCKER_HOST`), so they never find
  themselves.
- **Container name sort ignores case** (#4620) in `container.list` and the
  stats tie-breaks.

### New in v2.17.2

- **Client errors are 4xx** (#4595-#4598): unknown events, git
  repositories, volume and system backups answer 404, a git repository a
  sync still uses 409, build workspace errors 404/403/400/409 (only a
  workspace root Arcane cannot create stays 500), a second `swarm.init` or
  `swarm.join` 409, a webhook on a missing local container 400, a
  notification dispatch without its payload 400. The suite asserts these
  codes (event, git repository, volume backup, build workspace, swarm,
  webhook and notification scenarios).
- **`build` on project deploys.** `project.up` and `project.redeploy` take
  `build=true` to rebuild services with a build section first, and a GitOps
  sync's redeploy does that by itself.
- **The `arcane` and `arcane-headless` image names are deprecated** (#4585):
  the manager logs a warning at startup naming `ghcr.io/getarcaneapp/manager`
  (and `agent` for the headless one), the same image under its new name. The
  estate moved to `ghcr.io/getarcaneapp/manager` at v2.17.3 (both
  names carry the same digests); its agents always used `agent`.

### New in v2.17.1

- **Manual updater runs ignore opt-outs.** `updater.run` without
  `automatic=true` updates (or, with `dryRun`, plans) containers labelled
  `com.getarcaneapp.arcane.updater=false` or named in
  `autoUpdateExcludedContainers`, with or without `resourceIds`; with
  `automatic=true` they are skipped with "updates disabled by label" /
  "container excluded by settings", as in a scheduled run.
  `TestZZGlobal_UpdaterDryRun` pins the label case with scoped dry runs,
  including the confirmation note an unconfirmed manual run returns; the
  settings case and the unscoped run are read from the source
  (`containerEligibility`, `usedImages` in go.getarcane.app/updater v0.11.13),
  not run.
- **Two compose fields in project responses** (compose-go v2.16.2): a
  service's `umask` and a service network's `use_service_name_alias`
  (`TestProjects_ComposeFields`).

## Harness layout

- `estate/` (package `estate`, imports nothing of arcane-mcp, so the
  provisioner builds whatever state the catalog is in):
  - `estate.go`: `Estate`, `Manager`, role constants, `Load`, `Parse`,
    `DefaultPath`, `Save` (atomic, 0600);
  - `client.go`: a minimal net/http Arcane client (deliberately not
    `internal/arcane`, so a client bug cannot hide in the fixture);
  - `provision.go`: `Register`, `Await`, `Settings`,
    `DefaultAgentLegs`, `DefaultAdminPassword`, `WriteAgentEnv`;
  - `wait.go`: `Backoff`, `Until`, `Permanent`.
- `harness/estate.go`: what the suite reads of the estate, re-exported
  (`harness.Estate`, `harness.LoadEstate`, `harness.DefaultEstatePath`, the
  role and manager constants).
- `harness/cmd/provision`: the `register` / `await` command `up.sh` runs
  (imports `estate` only).
- `harness/server.go`, `harness/caller.go`: build and start the binary,
  connect an SDK client over stdio or Streamable HTTP (`RemoteCaller`, a
  `surfacecall.Caller` backed by the real process), `Launcher`.
- `harness/elicit.go`: `Launcher.ConnectWith`, a session of a client the
  test configures (an elicitation handler, a protocol version) on the
  binary, for the elicitation scenario.
- `harness/modes.go`: what the HTTP mode scenarios need: `Launcher.Binary`
  and `Workdir`, `SelfSigned` and `TLSClient`, `StartHTTPS` (a TLS listener,
  waited for over TLS) and `ConnectHTTPSession` (headers, base transport and
  retry policy of the test's choice).
- `harness/hostports.go`: `HostPorts`, the host ports scenarios publish or
  listen on inside the estate's daemons.
- `harness/pdeathsig_linux.go`: `DieWithParent`, called wherever the harness
  and the transport modules start the binary: on Linux the kernel kills the
  server when the test process dies, so a killed run leaves none behind
  (elsewhere it does nothing).
- `harness/fakearcane.go`: the fake Arcane the transport modules use.

Unit tests (`go test ./test/...`) cover the parsing, the backoff/wait helpers
and both passes against an in-process fake Arcane; they need no estate.

## Transport tests and the transport switch

The live suite drives the real `arcane-mcp` binary by default, as
gitlab-mcp-server's does: startup, configuration loading, the transport and,
over HTTP, the handler chain are exercised against the estate on every run.
Two offline modules cover what the estate cannot (auth modes, limits, TLS,
signals).

- `stdio/` (build tag `stdioe2e`, `make test-e2e-stdio`) and `http/` (build
  tag `httpe2e`, `make test-e2e-http`) start the real binary the way an MCP
  client does: over pipes, or with `--http` on a free loopback port. Calls
  that reach Arcane go to `harness.FakeArcane`, an `httptest` server with
  login and refresh, a container list and get (the container `slow` is held
  until the test releases it) and a delete. They need no estate, no
  credentials and no Docker. Their package docs (`doc.go`) list what they
  check.
- `E2E_TRANSPORT` chooses how the live suite reaches the server:
  - `stdio` (the default, unset included): the binary, one process per
    scenario and surface, over its stdin and stdout;
  - `http`: the binary with `--http`, one process per configuration and a
    Streamable HTTP session per scenario and surface. A process with no
    session is kept for the next session of its configuration until more
    than `harness.MaxIdleHTTP` (8) are idle, and then the one idle longest
    is stopped with SIGTERM: every configuration's process kept to the end
    of the run (each scenario's own users and keys are configurations too)
    filled a 7.7 GB runner and stalled the managers;
  - `inproc`: the server built inside the test process
    (`surfacecall.Connect`), a debugging switch. It skips the binary, so the
    coverage record refuses it as a claim (`record-transport`).

  `make test-e2e` builds the binary once and runs the suite over
  `E2E_TRANSPORT` (`make test-e2e E2E_TRANSPORT=http`);
  `make test-e2e-live-stdio` and `make test-e2e-live-http` are the same
  with the transport spelled out. Both binary transports go through
  `harness.Launcher`, and on HTTP every process must exit cleanly on SIGTERM,
  whether it is stopped for being idle or at the end of the run (the run
  reports both at its end). Helpers that build callers of their own
  with another identity or a private manager (`identityAs`,
  `platformEachPrivateSurface`) go through the same transport, with a
  binary configured for that identity or manager. `identityAs` points the
  binary's `ARCANE_URL` at a loopback `harness.XFFProxy` that gives every
  request to Arcane a random `X-Forwarded-For`, as its in-process client
  does, so Arcane's per-IP rate limit on login routes does not throttle it.
- The weekly `e2e` workflow runs two legs, `stdio` and `http`, each on a
  fresh runner with its own estate and its own artifact
  (`e2e-coverage-stdio`, `e2e-coverage-http`).
- Every target builds the binary once and passes it as `E2E_SERVER_BINARY`;
  without that variable each suite builds its own into a temporary
  directory. `make lint` already covers both suites
  (`--build-tags e2e,stdioe2e,httpe2e` over the whole module);
  `make lint-e2e-transport` lints only them, with only their two tags, a
  quicker check while working on them.

## Daemon-wide scenarios run alone

`suite/zz_global_test.go` stops every container of the shared daemon and
prunes unused resources. Go runs a package's tests in file order without
`t.Parallel`, so in a full run it comes last and disturbs nothing. Never run
it at the same time as another `go test` against the same estate: it kills
the helper containers other scenarios depend on (S3 server, registries, the
private manager, git server).

## Read-only and safe-mode sweeps

`suite/modes_test.go` calls every mutating action of the catalog
on each surface against manager a's local environment,
through the run's transport, with the action's written example call
(confirmed when destructive): a preview needs no real IDs, so the sweeps need
no fixture and take about 4 seconds in all.

- `TestModes_ReadOnly` (`ARCANE_MCP_READ_ONLY`): dynamic and meta refuse each
  with `action "<id>" is not available: the server runs in read-only mode`
  (a meta domain whose every action changes state has no tool, so its call is
  the unknown-tool protocol error); on individual no mutating tool is listed
  and each call is the unknown-tool error. A read still runs.
- `TestModes_SafeMode` (`ARCANE_MCP_SAFE_MODE`): each answers the preview, an
  error result without structured content whose text says `**NOT EXECUTED.**`
  and names the action; every tool still declares its output schema. The
  actions without an example call would stop at argument validation instead
  and be listed in `unpreviewable` with the reason; there are none since
  `registry.create` got its example. A read still runs.
- **Arcane's side.** The sweeps' servers use the API key only (no session
  login) and reach the manager through a counting reverse proxy in the test:
  any request other than GET or HEAD fails the test, and so does any request
  on the route of a mutating action, built from the catalog's
  `ActionSpec.Method` and `Path` (three mutating actions send a GET:
  `image_update.check_by_id` and `image_update.check_ref`, which store their
  result, and `container.exec`, a WebSocket upgrade to the terminal). Arcane
  keeps no access log, so its event log is the second witness: an event of
  the sweep's user (the estate's administrator, whose API key the sweep
  uses) that appeared during the sweep fails it too. Arcane writes the
  requesting user into the events a request causes, and names its own jobs'
  events System. A real mutating call through the same setup (an
  image pull, tried once by hand) trips both.
- The calls are not in the ledger: refusals and previews are not coverage of
  the actions. The scenarios' statuses are.

## Prompts, completions, resources and elicitation

`suite/capabilities_test.go` (D22, D25-D27) exercises what the
server serves beside its tools, on each surface:

- `TestCapabilities_PromptsCompletionsTemplates`: fixtures on manager a (a
  busybox container, a running Compose project with service `app`, the
  busybox image, a volume, and a Swarm service on the Swarm environment),
  then every prompt got with them as arguments (values quoted, the first
  required action spelled for the surface, a non-identifier refused with
  -32602), every completion target completed to them (environments with an
  empty value, a container by its name, a project by its name to its ID, an
  image by its tag to its ID, `services` with the project in the context,
  `serviceId` with the Swarm environment in the context, severities), and
  every resource template read filled with them.
- `TestCapabilities_ManifestAndGuides`: `arcane://tools` in the default,
  read-only and safe modes against the catalog of that mode and the tools
  listed, `arcane://tools/container.delete` (withheld in read-only mode),
  prompts/list per mode, and the four guides as `resources.GuideText`
  writes them for the surface.
- `TestCapabilities_Elicitation`: `volume.delete` without `confirm` through
  a second session whose client answers the question
  (`harness.Launcher.ConnectWith`), declined then accepted; the volume
  stays, then goes, and the server's audit record of each call
  (`ClientSession.Audit`, `AuditLog.AwaitSettled`, which passes over the
  `outcome=pending` record of a 2026-07-28 call whose question went out in
  its result) says `outcome=declined reason=decline`, then `outcome=ok`. Over
  stdio on 2026-07-28 (input-required result) and 2025-11-25
  (`elicitation/create`); a stateful HTTP endpoint negotiates 2025-11-25 for
  both. Skipped in process. The calls of the second session are not in the
  ledger.

The scenario keeps a table of the prompt names (`capPrompts`), completion
targets (`capCompletions`: `prompt <name>: <argument>`,
`resource <template>: <variable>`, as `completions.Handler.Targets` spells
them), resource templates (`capTemplates`), static resources (`capResources`
with `capManifest`) and guide URIs (`capGuides`), and checks each against
what the server lists (resources/list against `capResources` and `capGuides`
on every surface and mode). `audit_e2e_coverage -static` fails on a
capability of the real server that is not a string literal inside one of
those tables of `capabilities_test.go`; a literal elsewhere names nothing.
The manifest is also held to facts written in the test: no entry that
changes state in read-only mode and fewer than by default, as many as by
default in safe mode; read-only mode's prompts are a written list. The
in-process skip of the elicitation scenario is declared in
`skipDeclarations` (category `in-process`).

## HTTP deployment modes

`suite/http_modes_test.go` (D23, D24, D28, D32, D56) starts the
binary over Streamable HTTP once per mode, whatever `E2E_TRANSPORT` says, and
calls through it on the dynamic surface; the calls go into the ledger under
each scenario's name. `TestHTTPMode_APIKey` (manager a's real key as the
Bearer, `auth.me` as its user, an unknown key 401 twice then 429 with
`ARCANE_MCP_HTTP_AUTH_MAX_FAILURES=2`), `TestHTTPMode_Instances`
(`ARCANE_URL=a=...,b=...`, `X-Arcane-URL` routes, `environment.list` differs,
no header 400, unlisted 403), `TestHTTPMode_Endpoint` (no `ARCANE_URL`,
`ARCANE_MCP_HTTP_ARCANE_NETWORKS=loopback`: manager a admitted, a private
address 403, a's key on b 401), `TestHTTPMode_Stateless` (calls without a
session, GET 405) and `TestHTTPMode_TLS` (a certificate generated for the
run, HTTPS calls, plain HTTP refused). Skipped in process.
`audit_e2e_coverage` requires the five (`modes.go`: `-static` on the suite,
`-check-record` on the record once it credits any of them, or once the floor
file's `modes`, which `-adopt` raises, says an adopted record did).

## Output schema validation

Every live run holds the `structuredContent` of each successful call to the
output schema its action declares (`toolutil.ActionSpec.OutputSchema`: the
operation's relaxed schema from `internal/openapi`, or the one
`internal/tools/output_schemas.go` writes for a handler, a download, a
progress stream or a stream window; see
`site/src/content/docs/reference/output-schemas.md`), in one of two modes, and
**a misfit fails the run**: the scenarios run to the end, then
`TestMain` prints one line per distinct misfit and exits non-zero. Failed
calls (safe-mode previews among them, which are error results) and declined
confirmations are not the action's output and are skipped.

- **Watch** (the default, `E2E_VALIDATE_OUTPUT` unset or off): the server runs
  as users run it, output schemas on, and conforms every result itself (the
  misfit parts sent as null, Arcane's values in a note that opens with
  `**Output schema:**`). The suite reads each successful result's text for
  that note; one is a misfit, with the note's JSON Pointers and values.
- **Validate** (`E2E_VALIDATE_OUTPUT=1`): the suite turns output schemas off
  in the servers it drives (`Policy.NoOutputSchemas` in process,
  `ARCANE_MCP_OUTPUT_SCHEMAS=off` for the binary) and checks Arcane's values
  as they came against the action's schema and, on the meta and dynamic
  surfaces, `toolutil.DispatchOutputSchema` too, as the server would.

```sh
make test-e2e                                             # watch
E2E_VALIDATE_OUTPUT=1 make test-e2e                       # validate; any transport works
E2E_VALIDATE_OUTPUT=1 E2E_OUTPUT_REPORT=/tmp/out.json make test-e2e
```

A failing run ends like this (the report holds every detail):

```text
e2e: output schema misfits (validate mode): 1 of 3484 successful result(s) checked
  project.get /runtime/services/0/mem_limit: expected integer|null, got string (2 call(s), dynamic+meta; sample "0")
e2e: output schema report: /tmp/arcane-mcp-e2e-output-report.json
```

- **The weekly run** (`.github/workflows/e2e.yml`): the stdio leg, whose
  coverage record is canonical, runs the default, watch; the http leg
  validates. Each leg uploads its report (`e2e-output-report-stdio`,
  `e2e-output-report-http`). The release calls this workflow (D59), so a
  misfit on either leg blocks a release until the schema or its override is
  fixed.
- `E2E_OUTPUT_REPORT` sets the report's path; unset, it is
  `$TMPDIR/arcane-mcp-e2e-output-report.json`, outside the work tree. Every
  run writes it, and prints its mode, counts and path on stderr at the end.
- **The floor.** Every action the run saw succeed (in the ledger, outside a
  cleanup) must have had a result held to its schema; one that did not fails
  the run, named, so the check cannot pass by checking nothing.
  `TestOutputRecorder_ServerNotes` (no estate) runs the real server against
  a fake Arcane that sends the wrong types and holds both modes to finding
  them in the server's own note.
- **Only the server's note counts.** Watch mode reads the last note in the
  form the server writes it (`**Output schema:** N part(s) of Arcane's answer
  ...` at the start of a line), so Arcane text holding the heading, such as
  a downloaded log line, is no misfit.
  Each run overwrites it.
- Code: `harness/outputcheck.go` (the recorder) and the hook in
  `suite/main_test.go` (`actionLedger.call` checks, `TestMain` judges and
  saves).

Reading the report (JSON): `mode` is `watch` or `validate`, `checked` counts
the successful calls held to their schema and `violating` those with at
least one misfit; `actions` has one entry
per action called successfully, by action ID, with its `operationId`,
`schema` (whether it declares one), `checked`, `violating` and
`violations`. Each violation is one distinct place: `pointer` (a JSON
Pointer into `structuredContent`; list items carry their index, so the same
field in several items appears once per index), `expected` (the schema's
types there, such as `integer|null`; in watch mode, that the server sent
null), `got` (the JSON type found), `count`,
the `surfaces` it was seen on and a `sample` of the value (cut at 160
bytes; it is real estate data). A divergence Arcane really has goes in the
override table (`internal/openapi/output_overrides.go`) with its evidence;
one known case is compose byte sizes such as `mem_limit`, documented as
integers and sent as strings.

## Coverage record

While it runs, the suite writes `test/e2e/.ledger.json` (git-ignored; override
with `ARCANE_E2E_LEDGER`; format in `cmd/audit_e2e_coverage/ledger`): per
action, surface and test, the calls made and what the scenario expected of
each (`Must`/`MustConfirm` success, `MustFail` failure, a plain `Call`, a
cleanup), the last error text, every subtest's final status and skip reason
(`T.Skip`/`T.Skipf` keep it), and each `go test` run's commit, Arcane version,
start, end, `-run`/`-skip` filter, transport, and the host whose Docker runs
the estate (`harness.DockerHost`: `docker info`'s operating system, kernel,
architecture, server version and cgroup version, the kernel cut to its major
and minor version; never the host name). The host is whatever daemon the
test process's `docker` CLI reaches, so run `up.sh` and the suite with the
same `DOCKER_HOST` and `DOCKER_CONTEXT`, or the record describes another
machine. The
commit and whether the tree is clean are read as the run starts, so a commit
made during a run does not become its provenance. Runs
written to the same file add up, but a record is folded only from runs over
one transport on one host; `make test-e2e` deletes the file first.

A run cut by go test's `-timeout` ends in a panic outside `TestMain`, whose
own save never runs. So the suite saves the ledger one minute before the
timeout too (the timer in `ledger_save_test.go`, the file logic in
`ledger.Saver`, unit-tested in `cmd/audit_e2e_coverage/ledger`): what was
recorded up to then, as a run with `timedOut` and exit code 2, and every
scenario still running (calls, no status) failed with the reason "cut by go
test -timeout". A run that finishes after all puts the file back as it was
and saves once, so nothing is counted twice. The fold of such a ledger
needs `-allow-failures`, lists "(go test -timeout)" among the failures, and
`-check-record` reports record-timeout. Give partial runs a `-timeout`
above two minutes for the watchdog to arm (the default 10m does).

After every call (not a cleanup) the suite also reads the server's audit
record of it (D22, `harness.AuditLog`): over stdio and http the binary's
stderr, in process the server's audit logger, both slog's text format. A
record counts when it is a `tool call` at info that names the call's action
on its surface and tool, logged after the call started; its outcome goes into
the ledger (version 3) as `confirmed` (outcome `ok`; `asserted` too for a
`Must`, `MustConfirm` or `platformMust`) or `previews` (outcome `previewed`).
The wait for it is a 30 s hang guard; the server writes the record before it
answers, so it is normally there at once. A call no record confirms is
logged in the test's output and credited as a call, never as asserted.
Scenarios run one at a time, so on HTTP, where several sessions share a
process and its log, the record after the mark is the call's own. The record
format is pinned by unit tests where it is written
(`internal/toolutil` `TestDispatch_Audit_TextFormatContract`,
`cmd/arcane-mcp` `TestNewLogger_TextRecords`) and where it is read
(`harness` `TestContract_AuditRecordShape`), so a change to it fails
`make check`, not the live run.

```sh
make e2e-up && make test-e2e && make e2e-coverage-record && make e2e-down
make e2e-coverage-adopt E2E_ADOPT_COMMIT=<sha>   # CI's record into the tree
make gen-site-stats          # the site's figures, which include the record's
make check-e2e-coverage      # offline: needs neither the estate nor a network
```

The committed record is CI's (D59): the stdio leg of `e2e.yml` on a GitHub
runner, a cgroup v2 host where `backup.restore` works, so every action the
estate can run counts as covered there. A run anywhere else is a local
record, for development.

- `make e2e-coverage-record` folds the ledger into the local record
  `test/e2e/coverage-record.local.json` (git-ignored; refusing a filtered
  run or failing subtests, `E2E_COVERAGE_FLAGS=-allow-failures` records them
  anyway) and judges it like the committed one minus the canonical rules
  (`-check-record -local`; `make check-e2e-coverage-local` again later). It
  draws no pages: they show the committed record.
- `make e2e-coverage-adopt` takes CI's record: the `e2e-coverage-stdio`
  artifact of the newest completed `e2e.yml` run of `E2E_ADOPT_COMMIT`
  (default `HEAD`; dispatch `e2e.yml` on a pushed branch first; a SHA
  abbreviated to at least 7 hex digits is resolved to the one commit it
  names, in the local repository or else on GitHub, and refused when it
  names several or none), or of the
  run `E2E_ADOPT_RUN` names, such as a release run, whose E2E gate uploads
  the same artifact. It needs `GITHUB_TOKEN` (GitHub serves artifacts only
  to an authenticated caller; the download's redirect to storage gets no
  token). Only a fully green run is adopted: a named run whose conclusion is
  not `success` is refused, and so is a commit whose newest completed
  `e2e.yml` run did not succeed (the refusal gives that run's conclusion and
  URL; an older green run of the commit is not taken instead). The record must name the run's commit, gets the run as its CI
  provenance, is reclassified under the current declarations and judged as
  the committed record, and is written with both pages only when nothing is
  found. The record and the pages say which transport ran, on which host,
  and in which run. The pages link the run only when GitHub says its
  repository is not private (`public` in the record): otherwise they name
  the run and its commit without a link and say why.
- `make gen-e2e-coverage-page` reclassifies the record under the current
  `untested.yaml` and redraws the pages, without a run.
- `make gen-site-stats` comes after either of the two: the site's home page
  shows the record's version, date and counts from `site/src/data/stats.json`,
  and `make check` fails while that file is stale.
- `make check-e2e-coverage` scans `suite/*.go` for the action IDs each
  scenario names and fails on an action no scenario names that
  `untested.yaml` does not list, on an unknown ID passed to a call verb, on a
  stale or reasonless `untested.yaml` entry; checks the record against the
  catalog (either way), the declarations and the suite, and fails on a
  record whose run did not go through the binary (`stdio` or `http`) or
  does not describe its host, and on a committed record that is not
  canonical (`record-canonical`: no GitHub Actions run, not the stdio leg,
  or not a cgroup v2 host); and compares both pages with a fresh rendering.

Each cell of the record (schema 2) is `asserted` (a call that had to succeed
did, in a passing test, and its audit record confirmed it), `call_only` (a
call succeeded, but none asserted: a plain `Call`, or a `Must` no record
confirmed, marked `unconfirmed`), `test_failed`, `preview_only`,
`cleanup_only`, `error_only` (with `mustFail` when a `MustFail` asked for it)
or `not_called`; each action is `covered` (asserted on all three surfaces,
level L3), `exercised` (asserted or called on all three), `untested` (listed
in `untested.yaml`), `environment` (failed only with an error a
host-dependent declaration in `cmd/audit_e2e_coverage/declarations.go`
names), `partial`, `preview_only`, `cleanup_only`, `error_only` or
`not_exercised`. The summary counts levels as gitlab-mcp-server does: L1
asserted on any surface, L2 on `dynamic`, L3 on all three.

`test/e2e/coverage-floor.json` is the asserted floor: the fewest `covered`
actions the committed record may have. `make check-e2e-coverage` fails a
committed record below it (`record-floor`; a local record gets a note), and
`make e2e-coverage-adopt` refuses a record below it and raises it to the
adopted record's count, and its `modes` to the deployment modes the adopted
record credits. Nothing lowers it but an edit by hand; deleting the file
fails the check too, and CI's `Ratchets` job fails a pull request that
lowers `covered` or `modes` against its merge base with the base branch
(`make check-ratchets` before pushing). There is no allowance: a healthy CI run that lost
`template.download` or `federated_credential.token_exchange` to an outside
outage falls below the floor and is refused; dispatch `e2e.yml` again. A
record of schema 1, folded before the audit-confirmed credit, is read with
its `succeeded` cells as `call_only`: it asserts nothing, is only noted
while the floor is 0 (`record-legacy`) and fails the check once the floor
is above 0, `make gen-e2e-coverage-page` redraws its pages without
rewriting it, and `make e2e-coverage-adopt` refuses one.
A skipped subtest must be declared in `skipDeclarations`
(`cmd/audit_e2e_coverage/skips.go`: test, a fragment of the skip reason, a
category, why it may stand): `make check-e2e-coverage` fails a record with an
undeclared skip (`skip-undeclared`) and a non-intermittent declaration that
matched no skip (`skip-stale`). The guards that skip when the estate is not as
provisioned (a push relay that is not the estate's) are deliberately not
declared: such a run is to be repeated on a fresh estate. A skipped top-level test is judged too, and the static scan
refuses a skip through a `*testing.T` (`skip-raw`): skip through `T.Skip` or
`T.Skipf`, which keep the reason.

`E2E_COVER=1 make test-e2e` builds the binary with `-cover` and reports its
statement coverage after the run (`scripts/e2e-cover-report.sh`, profile in
`test/e2e/.cover.out`); `e2e.yml` always does. A figure, no floor.

See `cmd/audit_e2e_coverage/doc.go`. The declarations:

- `backup.restore`, on cgroup v1 hosts only: inside the estate's
  Docker-in-Docker the restore answers
  `inspect Arcane container: … No such container` there. On cgroup v2
  (GitHub's runners) it succeeds and `TestPlatform_PrivateManager` checks
  the restore took effect. The suite accepts that error only when the host
  reports cgroup v1, and the record counts it `environment` only then; on any
  other host it is a failure. `audit_e2e_gaps` knows no host: on a cgroup v1
  machine run it with `-allow backup.restore`.
- `template.download`, marked intermittent: registry.getarcane.app fails to
  answer now and then (502 on GitHub's runners on 2026-10-24; downloaded on
  2026-10-26, 2026-11-02 and 2026-11-06). Only a 5xx, a failed request or a
  failed name lookup of the compose file is excused (`ErrorMatches`, the same
  pattern `TestProjects_Templates` accepts); a 404 or a refused address is a
  failure. A run that downloads it raises no `environment-unused` note, which
  a host-dependent declaration whose host succeeded does; a record or check
  where it was excused prints an `environment-intermittent` note, since a
  service gone for good would look the same.

A call whose success the scenario requires is asserted only through the
verbs that say so: `Must`, `MustConfirm`, `MustResult` (the whole result, for
an embedded download or the text) and `Attempt` (expected to succeed, with
the failure handled by the scenario: a retry until a resource is released, a
race tried again, a third-party service that may not answer). A plain `Call`
is credited as `call_only`, even when the scenario checks the answer itself.

Helpers that call actions record through the suite's ledger with the test
name (`ledger.call`, `ledger.must`, `ledger.cleanup`); `ledger.record`
remains for code that only knows the surface and files the call as an
unattributed cleanup. Calls made straight through `t.caller.Call` are not
recorded. The static scan counts every string literal that names a catalog
action, so table-driven calls (`t.Must(c.id, …)`) are covered by the literals
in their tables; the call sites it cannot resolve are printed as notes.
