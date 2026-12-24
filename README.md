<p align="center"><img src=".github/brand/banner.svg" alt="Arcane MCP Server: the crate mark, a container cube split into three faces around one node, beside the tagline Every Arcane capability for your AI assistant, one action catalog, three MCP tool surfaces" width="100%"></p>

# arcane-mcp

<!-- A <div>, not a <p>: GitHub closes a <p> before the Markdown badges, which then are not centred. -->
<div align="center">

[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
![Platform](https://img.shields.io/badge/Windows%20%7C%20Linux%20%7C%20macOS-amd64%20%26%20arm64-lightgrey?style=flat&logo=windows-terminal&logoColor=white)
[![CI](https://img.shields.io/github/actions/workflow/status/jmrplens/arcane-mcp/ci.yml?branch=main&style=flat&logo=githubactions&logoColor=white&label=CI)](https://github.com/jmrplens/arcane-mcp/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/jmrplens/arcane-mcp/v3.svg)](https://pkg.go.dev/github.com/jmrplens/arcane-mcp/v3)

</div>

<!-- Release and package badges, to put back in the row above (first) in the commit that prepares the first release:
[![GitHub Release](https://img.shields.io/github/v/release/jmrplens/arcane-mcp?style=flat&logo=github&label=Release)](https://github.com/jmrplens/arcane-mcp/releases/latest)
[![npm](https://img.shields.io/npm/v/@jmrp.io/arcane-mcp?style=flat&logo=npm&label=npm)](https://www.npmjs.com/package/@jmrp.io/arcane-mcp)
[![PyPI](https://img.shields.io/pypi/v/jmrplens-arcane-mcp?style=flat&logo=pypi&label=PyPI)](https://pypi.org/project/jmrplens-arcane-mcp/)
[![NuGet](https://img.shields.io/nuget/v/jmrplens-arcane-mcp?style=flat&logo=nuget&label=NuGet)](https://www.nuget.org/packages/jmrplens-arcane-mcp)
Directory badges, to add once each listing exists (site: development/directories):
[![Glama MCP Score](https://glama.ai/mcp/servers/jmrplens/arcane-mcp/badges/score.svg)](https://glama.ai/mcp/servers/jmrplens/arcane-mcp)
[![MCP Badge](https://lobehub.com/badge/mcp/jmrplens-arcane-mcp)](https://lobehub.com/mcp/jmrplens-arcane-mcp)
[![MCP Toplist](https://mcptoplist.com/badge/io.github.jmrplens%2Farcane-mcp.svg)](https://mcptoplist.com/server/io.github.jmrplens%2Farcane-mcp)
[![Cursor Directory](https://img.shields.io/badge/Cursor-Directory-000000?logo=cursor&logoColor=white)](https://cursor.directory/plugins/arcane-mcp)
SonarCloud badges once the project exists there and SONAR_TOKEN is set (sonar.yml skips the scan until then):
[![Quality Gate](https://sonarcloud.io/api/project_badges/measure?project=jmrplens_arcane-mcp&metric=alert_status)](https://sonarcloud.io/summary/overall?id=jmrplens_arcane-mcp)
-->

**Documentation:** [docs.jmrp.io/arcane-mcp](https://docs.jmrp.io/arcane-mcp/) (English and Spanish)

An [MCP](https://modelcontextprotocol.io) server for
[Arcane](https://github.com/getarcaneapp/arcane), the Docker management
platform. It exposes **every capability of Arcane's API**: containers,
images, Compose projects, volumes, networks, Swarm, Podman pods and quadlets, environments and agents,
registries, GitOps, templates, backups, vulnerability scanning, users, roles,
settings and diagnostics, to any MCP client.

It is an independent community project, not affiliated with or endorsed by the
Arcane project.

- **1:1 parity.** Every Arcane OpenAPI operation (525 in Arcane v3.4.2, the
  HEAD twin of the health check and the pprof redirect and GET symbol twins
  aside, allowlisted with their reasons) and every route Arcane serves
  outside its OpenAPI document (WebSocket log and stats streams, the
  container terminal, the webhook trigger, the federated token exchange) maps to one catalog action: **536 actions in 53
  domains**. `make audit-1to1` enforces it in CI; the full list is in
  [docs/capabilities.md](docs/capabilities.md).
- **Validated live.** The e2e suite drives a Docker-in-Docker estate of two
  Arcane managers, agents, a Swarm node and a Podman host, through the real
  binary, on all three surfaces. Self-upgrade and image patching run on
  setups the suite builds for them: a disposable Arcane inside the Docker it
  manages, and a Docker daemon with the containerd image store. The latest
  recorded run covers all 536 actions on the three surfaces against Arcane
  v3.4.2 ([E2E coverage](https://docs.jmrp.io/arcane-mcp/testing/e2e-coverage/)).
- **Three tool surfaces over one catalog**, the same design as
  [gitlab-mcp-server](https://github.com/jmrplens/gitlab-mcp-server):

  | Surface | Select with | Tools | Context cost | Best for |
  | --- | --- | --- | --- | --- |
  | `dynamic` (default) | nothing, or `ARCANE_MCP_TOOL_SURFACE=dynamic` | 2: `arcane_find_action`, `arcane_execute_action` | ~900 tokens | Any client; smallest tool list |
  | `meta` | `ARCANE_MCP_TOOL_SURFACE=meta` | 53: one per domain (`arcane_container`, `arcane_image`, …) | ~40 k tokens | Clients that work better with a fixed, browsable tool list |
  | `individual` | `ARCANE_MCP_TOOL_SURFACE=individual` | 536: one per action (`arcane_container_lifecycle`, …) | ~639 k tokens | Maximum granularity; per-tool allow-lists |

- **Safe by default where it matters.** Destructive actions (deletes, prunes,
  kills, restores, redeploys…) need approval: without `confirm: true`, a client
  with MCP elicitation asks the user directly and any other is refused. With it
  the server does not ask, and relies on the model having asked the user.
  `ARCANE_MCP_READ_ONLY` removes every mutating action; `ARCANE_MCP_SAFE_MODE`
  previews mutations instead of running them.
- **Private by design.** No telemetry and nothing stored: data goes only
  between your client, the server and your Arcane ([PRIVACY.md](PRIVACY.md)).

## Install

**While the [Releases page](https://github.com/jmrplens/arcane-mcp/releases)
is empty, build from source.** Once it lists a version, you can also use
[one of the channels below](#from-the-first-release). To build, you need Go
1.27.5 (an older Go fetches it with `GOTOOLCHAIN=go1.27.5`):

```bash
git clone https://github.com/jmrplens/arcane-mcp
cd arcane-mcp
make build    # writes dist/arcane-mcp
```

In Arcane, create an API key (a personal one on your **Account** page, or a
scoped one under **System → API Keys**). Then use the absolute path of
`dist/arcane-mcp` as the server's command:

```json
{
  "mcpServers": {
    "arcane": {
      "command": "/path/to/arcane-mcp",
      "env": {
        "ARCANE_URL": "https://arcane.example.com",
        "ARCANE_API_KEY": "arc_..."
      }
    }
  }
}
```

Then ask things like *"which containers are unhealthy on my NAS
environment?"*, *"pull nginx:1.27 and redeploy the web project"* or *"show
the last 50 log lines of the database container"*.

### From the first release

The buttons and commands in this section work once the
[Releases page](https://github.com/jmrplens/arcane-mcp/releases) lists a
version: its release publishes the image and the packages. The buttons register
the container image, so they need [Docker](https://www.docker.com/), and
`ARCANE_URL` must be reachable from inside the container (`localhost` there
is the container itself). The Claude Desktop row downloads a native
extension instead.

<table>
  <tr>
    <th align="left">Client</th>
    <th align="left">One-click button</th>
    <th align="left">URL and key</th>
  </tr>
  <tr>
    <td><b>VS Code</b></td>
    <td><a href="https://insiders.vscode.dev/redirect/mcp/install?name=arcane&amp;inputs=%5B%7B%22id%22%3A%22arcane_url%22%2C%22type%22%3A%22promptString%22%2C%22description%22%3A%22Arcane%20server%20URL%2C%20reachable%20from%20inside%20the%20container%22%7D%2C%7B%22id%22%3A%22arcane_api_key%22%2C%22type%22%3A%22promptString%22%2C%22description%22%3A%22Arcane%20API%20key%20%28Arcane%3A%20Account%2C%20or%20System%20%3E%20API%20Keys%29%22%2C%22password%22%3Atrue%7D%5D&amp;config=%7B%22command%22%3A%22docker%22%2C%22args%22%3A%5B%22run%22%2C%22-i%22%2C%22--rm%22%2C%22-e%22%2C%22ARCANE_URL%22%2C%22-e%22%2C%22ARCANE_API_KEY%22%2C%22ghcr.io%2Fjmrplens%2Farcane-mcp%3Alatest%22%5D%2C%22env%22%3A%7B%22ARCANE_URL%22%3A%22%24%7Binput%3Aarcane_url%7D%22%2C%22ARCANE_API_KEY%22%3A%22%24%7Binput%3Aarcane_api_key%7D%22%7D%7D"><img alt="Install in VS Code" src="https://img.shields.io/badge/Install_in-VS_Code-0098FF?style=flat-square&amp;logo=visualstudiocode&amp;logoColor=white" /></a> <a href="https://insiders.vscode.dev/redirect/mcp/install?name=arcane&amp;inputs=%5B%7B%22id%22%3A%22arcane_url%22%2C%22type%22%3A%22promptString%22%2C%22description%22%3A%22Arcane%20server%20URL%2C%20reachable%20from%20inside%20the%20container%22%7D%2C%7B%22id%22%3A%22arcane_api_key%22%2C%22type%22%3A%22promptString%22%2C%22description%22%3A%22Arcane%20API%20key%20%28Arcane%3A%20Account%2C%20or%20System%20%3E%20API%20Keys%29%22%2C%22password%22%3Atrue%7D%5D&amp;config=%7B%22command%22%3A%22docker%22%2C%22args%22%3A%5B%22run%22%2C%22-i%22%2C%22--rm%22%2C%22-e%22%2C%22ARCANE_URL%22%2C%22-e%22%2C%22ARCANE_API_KEY%22%2C%22ghcr.io%2Fjmrplens%2Farcane-mcp%3Alatest%22%5D%2C%22env%22%3A%7B%22ARCANE_URL%22%3A%22%24%7Binput%3Aarcane_url%7D%22%2C%22ARCANE_API_KEY%22%3A%22%24%7Binput%3Aarcane_api_key%7D%22%7D%7D&amp;quality=insiders"><img alt="Install in VS Code Insiders" src="https://img.shields.io/badge/Install_in-VS_Code_Insiders-24bfa5?style=flat-square&amp;logo=visualstudiocode&amp;logoColor=white" /></a></td>
    <td>prompts you (the key masked)</td>
  </tr>
  <tr>
    <td><b>Cursor</b></td>
    <td><a href="https://cursor.com/install-mcp?name=arcane&amp;config=eyJjb21tYW5kIjoiZG9ja2VyIiwiYXJncyI6WyJydW4iLCItaSIsIi0tcm0iLCItZSIsIkFSQ0FORV9VUkwiLCItZSIsIkFSQ0FORV9BUElfS0VZIiwiZ2hjci5pby9qbXJwbGVucy9hcmNhbmUtbWNwOmxhdGVzdCJdLCJlbnYiOnsiQVJDQU5FX1VSTCI6Imh0dHBzOi8vYXJjYW5lLmV4YW1wbGUuY29tIiwiQVJDQU5FX0FQSV9LRVkiOiJZT1VSX0FSQ0FORV9BUElfS0VZIn19"><img alt="Install in Cursor" src="https://cursor.com/deeplink/mcp-install-dark.svg" height="28" /></a></td>
    <td>edit <code>ARCANE_URL</code> and <code>YOUR_ARCANE_API_KEY</code></td>
  </tr>
  <tr>
    <td><b>LM Studio</b></td>
    <td><a href="https://lmstudio.ai/install-mcp?name=arcane&amp;config=eyJjb21tYW5kIjoiZG9ja2VyIiwiYXJncyI6WyJydW4iLCItaSIsIi0tcm0iLCItZSIsIkFSQ0FORV9VUkwiLCItZSIsIkFSQ0FORV9BUElfS0VZIiwiZ2hjci5pby9qbXJwbGVucy9hcmNhbmUtbWNwOmxhdGVzdCJdLCJlbnYiOnsiQVJDQU5FX1VSTCI6Imh0dHBzOi8vYXJjYW5lLmV4YW1wbGUuY29tIiwiQVJDQU5FX0FQSV9LRVkiOiJZT1VSX0FSQ0FORV9BUElfS0VZIn19"><img alt="Add to LM Studio" src="https://files.lmstudio.ai/deeplink/mcp-install-dark.svg" height="28" /></a></td>
    <td>edit <code>ARCANE_URL</code> and <code>YOUR_ARCANE_API_KEY</code></td>
  </tr>
  <tr>
    <td><b>Kiro</b></td>
    <td><a href="https://kiro.dev/launch/mcp/add?name=arcane&amp;config=%7B%22command%22%3A%22docker%22%2C%22args%22%3A%5B%22run%22%2C%22-i%22%2C%22--rm%22%2C%22-e%22%2C%22ARCANE_URL%22%2C%22-e%22%2C%22ARCANE_API_KEY%22%2C%22ghcr.io%2Fjmrplens%2Farcane-mcp%3Alatest%22%5D%2C%22env%22%3A%7B%22ARCANE_URL%22%3A%22https%3A%2F%2Farcane.example.com%22%2C%22ARCANE_API_KEY%22%3A%22YOUR_ARCANE_API_KEY%22%7D%7D"><img alt="Add to Kiro" src="https://kiro.dev/images/add-to-kiro.svg" height="28" /></a></td>
    <td>edit <code>ARCANE_URL</code> and <code>YOUR_ARCANE_API_KEY</code></td>
  </tr>
  <tr>
    <td><b>Claude Desktop</b></td>
    <td><a href="https://github.com/jmrplens/arcane-mcp/releases/latest/download/arcane-mcp-darwin.mcpb"><img alt="Download the .mcpb extension for macOS" src="https://img.shields.io/badge/.mcpb-macOS-d97757?style=flat-square&amp;logo=claude&amp;logoColor=white" /></a> <a href="https://github.com/jmrplens/arcane-mcp/releases/latest/download/arcane-mcp-windows.mcpb"><img alt="Download the .mcpb extension for Windows" src="https://img.shields.io/badge/.mcpb-Windows-d97757?style=flat-square&amp;logo=claude&amp;logoColor=white" /></a> <a href="https://github.com/jmrplens/arcane-mcp/releases/latest/download/arcane-mcp-linux.mcpb"><img alt="Download the .mcpb extension for Linux" src="https://img.shields.io/badge/.mcpb-Linux-d97757?style=flat-square&amp;logo=claude&amp;logoColor=white" /></a></td>
    <td>settings UI</td>
  </tr>
</table>

**Claude Code.** The command carries neither value: `-e` forwards both from
the environment Claude Code hands `docker`.

```bash
export ARCANE_URL=https://arcane.example.com ARCANE_API_KEY=arc_...
claude mcp add arcane --transport stdio \
  -- docker run -i --rm -e ARCANE_URL -e ARCANE_API_KEY ghcr.io/jmrplens/arcane-mcp:latest
```

**Any other client** runs one of these as the server's command, with
`ARCANE_URL` and `ARCANE_API_KEY` in the environment it passes:

```bash
docker run -i --rm -e ARCANE_URL -e ARCANE_API_KEY ghcr.io/jmrplens/arcane-mcp:latest
npx -y @jmrp.io/arcane-mcp                    # npm, nothing installed first
brew install jmrplens/tap/arcane-mcp          # Homebrew (macOS, Linux), then: arcane-mcp
winget install --id jmrplens.arcane-mcp -e    # winget (Windows), then: arcane-mcp
```

On PyPI and NuGet (.NET 10+ SDK) the package is `jmrplens-arcane-mcp`.
**Do not install that name while the Releases page is empty: until the first
release it is not this project's**, and whoever registers it first would
receive your Arcane API key. The
PyPI project named `arcane-mcp` belongs to an unrelated project, so never
install that one. The command every channel installs is `arcane-mcp`.

Every release will also ship the raw binaries for Linux, macOS and Windows on
amd64 and arm64, with a signed `checksums.txt`, SBOMs and build provenance;
each release will be published to the [MCP Registry](https://registry.modelcontextprotocol.io/)
as `io.github.jmrplens/arcane-mcp`. Every channel and how to verify what you
download: [Releases](https://docs.jmrp.io/arcane-mcp/development/release/);
the configuration of every client: [Client setup](https://docs.jmrp.io/arcane-mcp/install/clients/).
An assistant installing it for you will find the steps in
[`llms-install.md`](llms-install.md) and an index in [`llms.txt`](llms.txt).

## Configuration

Flags override environment variables, which override the file
`ARCANE_MCP_ENV_FILE` (`--env-file`) names, which overrides `~/.arcane-mcp.env`.
A `.env` in the working directory is never loaded, only reported at startup
([Configuration files](https://docs.jmrp.io/arcane-mcp/configuration/#configuration-files)).

| Variable | Flag | Default | Meaning |
| --- | --- | --- | --- |
| `ARCANE_URL` | `--arcane-url` | none | Arcane server URL (required over stdio; an HTTP server without it runs in [endpoint mode](#endpoint-mode), open to whoever reaches it), or several as `name=url,...` (HTTP clients pick one with `X-Arcane-URL`) |
| `ARCANE_API_KEY` | none | none | API key, sent as `X-API-Key` (recommended); `name=key,...` with several instances |
| `ARCANE_USERNAME`, `ARCANE_PASSWORD` | none | none | Session login instead of, or in addition to, an API key. Arcane accepts only a logged-in session for a few account operations (passkeys, MFA); with both configured, those use the session and everything else the key |
| `ARCANE_ENVIRONMENT_ID` | `--environment` | `0` | Environment used when an action's `environmentId` is omitted (`0` is Arcane's local Docker); one for all or `name=id,...` |
| `ARCANE_MCP_INSTANCE` | `--instance` | none | With several instances, the one a stdio server serves |
| `ARCANE_SKIP_TLS_VERIFY` | `--skip-tls-verify` | `false` | Accept self-signed certificates |
| `ARCANE_MCP_TOOL_SURFACE` | `--tool-surface` | `dynamic` | `dynamic`, `meta` or `individual` |
| `ARCANE_MCP_READ_ONLY` | `--read-only` | `false` | Expose only read-only actions |
| `ARCANE_MCP_SAFE_MODE` | `--safe-mode` | `false` | Answer mutating calls with a preview |
| `ARCANE_MCP_EXCLUDE_TOOLS` | `--exclude-tools` | none | Comma-separated action IDs (`image.prune`), domains (`swarm_node`) or tool names to hide |
| `ARCANE_MCP_MAX_DOWNLOAD_BYTES` | none | `4194304` | Cap for downloads and collected stream output |
| `ARCANE_MCP_STDIO_MAX_LINE_BYTES` | none | `16777216` | Largest stdio message (one line); a longer one is answered with an error and the session goes on |
| `ARCANE_MCP_TIMEOUT` | none | `60s` | Timeout of one non-streaming request |
| `ARCANE_MCP_ACTION_TIMEOUT` | `--action-timeout` | `30m` | Deadline of one whole action, streams and downloads included (or `ARCANE_MCP_TIMEOUT` when that is longer) |
| `ARCANE_MCP_ELICITATION` | `--elicitation` | `true` | Ask the user to confirm a destructive call when the client can ask (`off`: always refuse without `confirm: true`) |
| `ARCANE_MCP_ELICITATION_TIMEOUT` | `--elicitation-timeout` | `5m` | How long to wait for that answer before refusing |
| `ARCANE_MCP_AUDIT_LOG` | `--audit-log` | `true` | One log record per tool call, never with argument values |
| `ARCANE_MCP_AUDIT_LOG_ARG_NAMES` | `--audit-log-arg-names` | `false` | Add the names of the arguments to those records |
| `ARCANE_MCP_HTTP_ADDR` | `--http` | none | Serve Streamable HTTP on this address (path `/mcp`) instead of stdio |
| `ARCANE_MCP_HTTP_TOKEN` | none | none | Bearer token HTTP clients must present (no flag: a command line is visible to every user of the host) |
| `ARCANE_MCP_HTTP_MAX_API_KEYS` | `--http-max-api-keys` | `100` | Distinct Arcane keys served at once |
| `ARCANE_MCP_HTTP_MAX_API_KEYS_PER_CLIENT` | `--http-max-api-keys-per-client` | `10` | [Endpoint mode](#endpoint-mode) only: keys one client address may hold at once (`0`: no limit) |
| `ARCANE_MCP_HTTP_ARCANE_NETWORKS` | `--http-arcane-networks` | `public` | [Endpoint mode](#endpoint-mode) only: networks a client's Arcane may be on (`public`, `private`, `loopback` or CIDR ranges) |
| `ARCANE_MCP_HTTP_API_KEY_IDLE_TIMEOUT` | `--http-api-key-idle-timeout` | `10m` | Reclaim an unused key's server after this long (`0`: only when room is needed) |
| `ARCANE_MCP_HTTP_SESSION_IDLE_TIMEOUT` | `--http-session-idle-timeout` | `30m` | Close a session idle this long (`0`: never) |
| `ARCANE_MCP_HTTP_MAX_SESSIONS` | `--http-max-sessions` | `1000` | Live sessions over every key |
| `ARCANE_MCP_HTTP_MAX_CONCURRENT_REQUESTS` | `--http-max-concurrent-requests` | `64` | POST and DELETE requests served at once |
| `ARCANE_MCP_HTTP_MAX_BODY_BYTES` | `--http-max-body-bytes` | `16777216` | Largest request body |
| `ARCANE_MCP_HTTP_TRUSTED_ORIGINS` | `--http-trusted-origins` | none | Browser origins allowed cross-origin (`*`: any) |
| `ARCANE_MCP_HTTP_ALLOWED_HOSTS` | `--http-allowed-hosts` | none (any) | `Host` names (or `host:port`) `/mcp` answers, against DNS rebinding |
| `ARCANE_MCP_HTTP_STATELESS` | `--http-stateless` | `false` | Stateless Streamable HTTP (protocol 2026-07-28's transport): no sessions, `GET`/`DELETE` answer `405` |
| `ARCANE_MCP_HTTP_AUTH` | `--http-auth` | `token` | `token`: the Bearer is `ARCANE_MCP_HTTP_TOKEN`; `apikey`: the Bearer is the caller's own Arcane API key, checked against Arcane (no shared token, `ARCANE_API_KEY` or login allowed) |
| `ARCANE_MCP_HTTP_AUTH_CACHE_TTL` | `--http-auth-cache-ttl` | `5m` | `apikey` mode: how long a key Arcane accepted is served before asking again |
| `ARCANE_MCP_HTTP_AUTH_MAX_FAILURES` | `--http-auth-max-failures` | `10` | Failed authentications per client address and window before `429` (`0`: no limit) |
| `ARCANE_MCP_HTTP_AUTH_FAILURE_WINDOW` | `--http-auth-failure-window` | `1m` | Window of those failures |
| `ARCANE_MCP_HTTP_AUTH_NETWORK_FACTOR` | `--http-auth-network-factor` | `10` | An IPv6 `/48` is refused after this many times `ARCANE_MCP_HTTP_AUTH_MAX_FAILURES` refused credentials per window (`0`: no `/48` limit) |
| `ARCANE_MCP_HTTP_TRUSTED_PROXIES` | `--http-trusted-proxies` | none | Proxy addresses or CIDR ranges whose header names the client address (with the next one) |
| `ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER` | `--http-trusted-proxy-header` | none | That header (`X-Forwarded-For`, `X-Real-IP`) |
| `ARCANE_MCP_HTTP_RATE_LIMIT_RPS` | `--http-rate-limit-rps` | `0` (off) | Sustained requests per second of one Arcane key |
| `ARCANE_MCP_HTTP_TLS_CERT`, `ARCANE_MCP_HTTP_TLS_KEY` | `--http-tls-cert`, `--http-tls-key` | none | Serve HTTPS (TLS 1.2+) with this certificate and key, reloaded when the files change |
| `ARCANE_MCP_HTTP_SOCKET_MODE` | `--http-socket-mode` | `0660` | Permission of the unix socket when `ARCANE_MCP_HTTP_ADDR` is a path or `unix:<path>` |
| `ARCANE_MCP_HTTP_DRAIN_DELAY` | `--http-drain-delay` | `0s` | After SIGTERM, how long `/readyz` answers `503` before the server stops accepting |
| `ARCANE_MCP_HTTP_ALLOW_PLAINTEXT` | `--http-allow-plaintext` | none | A TCP listener other machines can reach without TLS: unset warns, `true` declares a proxy encrypts the hop (INFO), `false` refuses to start it |
| `ARCANE_MCP_HTTP_RATE_LIMIT_BURST` | `--http-rate-limit-burst` | `40` | Requests one key may make at once |
| `ARCANE_MCP_HTTP_SERVER_CARD` | none | `true` | Serve the SEP-2127 server card at `/server-card` and `/mcp/server-card` |
| `ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_RPS` | `--http-discovery-rate-limit-rps` | `20` | Server card requests a second per client address (`0`: no limit) |
| `ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_BURST` | `--http-discovery-rate-limit-burst` | `200` | Server card requests one client address may make at once |
| `ARCANE_MCP_ICONS` | none | `true` | Send the brand icon with the server, tools, prompts and resources (`off` for a client that refuses `data:` URI icons) |
| `ARCANE_MCP_OUTPUT_SCHEMAS` | none | `true` | Declare an output schema on every tool and make each result fit it (`off` for a client that mishandles output schemas) |
| `ARCANE_MCP_LOG_LEVEL` | `--log-level` | `info` | Logs go to stderr only (also read as `LOG_LEVEL`, with a warning) |
| `ARCANE_MCP_ENV_FILE` | `--env-file` | none | One dotenv file to load besides `~/.arcane-mcp.env`, by absolute path (read from the environment or the flag only) |

An unreadable value (a switch, a number or a duration) stops the server at
startup with status 2; `arcane-mcp --help` lists every flag and variable and
exits 0. The [Configuration](https://docs.jmrp.io/arcane-mcp/configuration/)
page explains each one.

### HTTP mode

`--http :8080` serves Streamable HTTP at `/mcp`, liveness at `/healthz` and
readiness at `/readyz` (`503` while Arcane's health check fails or the server
is shutting down); the probes never ask for the token. It can serve HTTPS
itself (`ARCANE_MCP_HTTP_TLS_CERT`/`_KEY`, reloaded on renewal) or listen on a
unix socket (`--http /run/arcane-mcp.sock`). Plain HTTP on an address other
machines can reach warns at startup; `ARCANE_MCP_HTTP_ALLOW_PLAINTEXT=true`
declares that a proxy encrypts the hop, `false` refuses to start instead.
`arcane-mcp --probe` checks the
local listener (the image's `HEALTHCHECK`), `/healthz?format=json` adds the
build and a configuration digest, and `ARCANE_MCP_HTTP_DRAIN_DELAY` keeps
serving with `/readyz` at `503` for a while after SIGTERM.

With several instances in `ARCANE_URL` (`home=https://nas:3552,lab=https://lab:3552`)
each request names one in the `X-Arcane-URL` header (a listed name or URL;
missing `400`, unlisted `403`, so the server never calls a URL it was not
given), and the same key gets a separate server, session binding and rate
limit per instance; `/readyz` reports each one (`degraded` when only some
answer). A stdio server serves the one `ARCANE_MCP_INSTANCE` names.

Each client may send its own Arcane key in the `X-Arcane-API-Key` header, so
one deployment serves several users with their own Arcane permissions. A
session stays bound to the key it was opened with (another key on it gets
`403`); servers, sessions, requests in flight and body size are capped, and a
request over a cap gets `503` with `Retry-After` rather than waiting.
Cross-origin browser requests are refused unless their origin is in
`ARCANE_MCP_HTTP_TRUSTED_ORIGINS`; clients that send no `Origin` are not
affected. Every refusal is a JSON-RPC error.

With `--http-auth apikey` (`ARCANE_MCP_HTTP_AUTH`) the `Authorization: Bearer`
value is the caller's own Arcane API key, checked once against Arcane: one
secret per user, for clients that can only set `Authorization` (remote
connectors, `mcp-remote`), and no server-wide credential at all. In both
modes a client address that fails authentication 10 times in a minute gets
`429` for the rest of it (behind a reverse proxy, set
`ARCANE_MCP_HTTP_TRUSTED_PROXIES` and `ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER`,
or every client shares the proxy's budget), and
`ARCANE_MCP_HTTP_RATE_LIMIT_RPS` can pace each key.

`--http-stateless` (`ARCANE_MCP_HTTP_STATELESS`) serves the stateless
transport that protocol 2026-07-28 requires: no sessions, each POST runs as
the key it carries, `GET` and `DELETE` answer `405`. It is off by default
because 2025-era clients, still the majority, lose elicitation on it (they get
the `confirm: true` refusal instead); clients on 2026-07-28 fall back to
2025-11-25 on the default stateful transport.

> **Without `ARCANE_MCP_HTTP_TOKEN` (in the default token mode), HTTP is for
> trusted networks only:** anyone who reaches the address can use the server,
> with its own Arcane credential if it has one. In apikey mode every request
> needs a key Arcane accepts instead. Bind to `127.0.0.1` or a private network, or set
> a token (behind TLS) before exposing it. On a listener other than loopback
> (`0.0.0.0`, a container) a web page can also reach it through DNS
> rebinding: set `ARCANE_MCP_HTTP_ALLOWED_HOSTS` to the names clients use
> (e.g. the Compose service name), or a token. The server warns at startup
> when it has neither.

#### Endpoint mode

An HTTP server started without `ARCANE_URL` serves everybody's own Arcane:
each request names its Arcane in `X-Arcane-URL` and brings its key, which that
Arcane must accept before any tool runs. It holds no Arcane credential, but it
is an open endpoint for whoever reaches it, and it says so in a warning at
startup. If that is not what you want, set `ARCANE_URL`. If it is, limit where
it may connect with `ARCANE_MCP_HTTP_ARCANE_NETWORKS` and read its
[risks and controls](https://docs.jmrp.io/arcane-mcp/operations/security/#endpoint-mode)
first.

See [Configuration](https://docs.jmrp.io/arcane-mcp/configuration/#http-mode),
[HTTP authentication](https://docs.jmrp.io/arcane-mcp/configuration/#http-authentication)
and [Several instances](https://docs.jmrp.io/arcane-mcp/configuration/#several-instances)
for the details.

## How it works

```text
api/arcane.openapi.json ─┐
api/extra-routes.yaml ───┼─► cmd/gen_actions ─► internal/tools/<domain>/zz_generated_actions.go
api/actions.yaml ────────┘                       + hand-written overlay (actions.go)
                                                        │
                                          internal/tools.BuildCatalog
                                                        │
                        ┌───────────────────────────────┼───────────────────────────────┐
                    dynamic                            meta                         individual
            find / execute (2 tools)          one tool per domain             one tool per action
```

- Arcane's REST API is declared with Huma, so the OpenAPI document it serves
  is generated from the same code that routes requests. It is vendored in
  `api/`; every action's input schema is derived from it, so the model sees
  exactly the schema Arcane validates against.
- Routes outside the OpenAPI document were enumerated from Arcane's source
  and are declared in `api/extra-routes.yaml`; the few not exposed (agent wire
  protocol, test-only helpers) are listed with reasons in
  `api/coverage-allowlist.yaml`.
- Live streams become bounded actions: `container.logs`, `project.logs`,
  `swarm_service.logs`, `container.stats`, `system.stats`,
  `stream.snapshot`… listen for a few seconds and return what arrived.
  `container.exec` runs one command through Arcane's terminal and returns its
  output and exit code, and `container.attach` writes to a container's main
  process and returns what it answers. A stream that Arcane closes with an
  error or that an agent refuses is an error. A log or stats connection that
  ends without a close frame looks like a finished one, so what arrived is
  returned; a reset is an error that ends with the last of what arrived.
- Progress streams (image pull/build, project up/pull/build/redeploy) are
  consumed to the end and summarised; downloads return text inline or binary
  as an embedded resource.
- `arcane://tools` and `arcane://tools/{id}` publish the catalog with each
  action's full schema and the call shape of the active surface.
- Resources give Docker state as JSON (`arcane://environments`, an
  environment's containers, projects and images...) and four workflow guides
  as Markdown: see the
  [resources reference](https://docs.jmrp.io/arcane-mcp/reference/resources/).

See [docs/architecture.md](docs/architecture.md) for the details and
[CONTRIBUTING.md](CONTRIBUTING.md) to work on the project.

## Development

```bash
make check        # generator up to date, 1:1 audit, vet, unit tests
make test-e2e     # live suite against the Docker-in-Docker Arcane estate (make e2e-up first)
```

Upgrading to a new Arcane release: `ARCANE_URL=http://<new arcane> make
update-spec`, then `make generate` (it refuses to run until every new
operation has a name in `api/actions.yaml`), then `make audit-1to1` and the
e2e suite.

## Contributing, security and licence

Contributions are welcome; [CONTRIBUTING.md](CONTRIBUTING.md) describes the
workflow and [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) applies. Report a
vulnerability privately, as [SECURITY.md](SECURITY.md) describes.
[GOVERNANCE.md](GOVERNANCE.md) says who decides and how the project is run. The
server is MIT licensed ([LICENSE](LICENSE)); the licences of the modules it
links are in [THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES). The OpenAPI document
in `api/arcane.openapi.json` is Arcane's, under BSD-3-Clause
([api/LICENSE.arcane](api/LICENSE.arcane)); the MIT licence of this repository
does not cover it. The binaries embed it, so `THIRD_PARTY_NOTICES` carries its
licence too.
