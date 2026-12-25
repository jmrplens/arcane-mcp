# Security Policy

## Reporting a vulnerability

**Do not open a public issue for a security vulnerability.**

Report it privately through GitHub's private vulnerability reporting:
[Security → Report a vulnerability](https://github.com/jmrplens/arcane-mcp/security/advisories/new).
It opens a draft security advisory that only you and the maintainer can read,
and the report stays private until a fix is published.

If you cannot use it, for instance because you have no GitHub account, email
the same information to the maintainer at
**[mail@jmrp.eu](mailto:mail@jmrp.eu)**. Email is not encrypted on its own, so
to keep the report private on its way, encrypt it if you can to the
maintainer's OpenPGP key, published at <https://github.com/jmrplens.gpg> with
the fingerprint `0A99 3B26 8654 DBBA 52B7 E8D3 FCF6 5339 1E2C 91FC`, which
carries that address. A report by email goes through the same process as one
through GitHub. Do not send details over any public channel.

The same contacts are published in machine-readable form, in the RFC 9116
format, at <https://docs.jmrp.io/arcane-mcp/.well-known/security.txt>.

Please include:

- What the vulnerability is and what an attacker gains.
- Steps to reproduce (requests, tool calls, configuration).
- The version (`arcane-mcp --version`) or commit, the Arcane version, the
  transport (stdio or HTTP, and the HTTP authentication mode) and the MCP
  client.
- A suggested mitigation, if you have one.

Reports in English or Spanish are welcome.

## Response timeline

| Stage | Target |
| --- | --- |
| Acknowledgement of the report | within **48 hours** |
| Initial triage and severity | within **7 days** |
| Fix for a **Critical** or **High** | within **30 days** of confirmation |
| Fix for a **Medium** or **Low** | within **90 days** of confirmation |
| Public advisory | once the release that carries the fix is published, which can be the same day |

These are best-effort targets for a project with a single maintainer
([GOVERNANCE.md](GOVERNANCE.md)). You will be told of progress and of any
expected delay.

## Supported versions

arcane-mcp's major version follows Arcane's: the first release is **v3.0.0**,
and arcane-mcp v3 serves Arcane 3.x. No 2.x release of arcane-mcp is
published. Its catalog is generated from one Arcane release (named in the
changelog of each version) and tested against it. An older Arcane 3.x
release is served as far as the catalog's `since` checks allow: an action
newer than the instance's release is refused before anything is sent, with
the release it needs (D49). That record starts at Arcane v3.0.0, where it was
reset for Arcane v3, so an action every 3.x release has is never checked.
This is best effort: only the release the changelog names is tested (D43),
and `since` refuses only actions whose route an older release lacks. A field
or a response shape that changed between releases is not handled and fails
with Arcane's own error. Arcane 2.x is not served: almost every route moved
in Arcane v3, an action that Arcane v3.0.0 already had is sent to a 2.x
instance all the same, and, once the instance's version has been read, its
404 or 405 carries a hint that the route has likely moved and that the
instance needs Arcane 3 (D42).

Security fixes are issued for the latest v3 release. While v3 is the current
major version, older v3 minor releases do not receive backports.

| Version | Supported |
| --- | --- |
| Latest `3.x` release | Yes |
| Older `3.x` releases | No (please update) |

There is no v2 line to maintain: arcane-mcp skipped 2.x and starts at v3.0.0,
with Arcane v3.

We strongly recommend running the most recent release.

Updates arrive through the channel you installed from (the container image,
npm, PyPI, NuGet, Homebrew, winget, the Claude Desktop extension or a release
download). The server never updates itself and has no update check
([PRIVACY.md](PRIVACY.md)).

## Coordinated disclosure

1. You report privately, through GitHub's private vulnerability reporting
   or by email, as [above](#reporting-a-vulnerability).
2. The maintainer acknowledges the report, triages it and confirms the issue.
3. The fix is developed and tested while the report stays private: in the
   advisory's temporary private fork, or in a branch whose description does
   not disclose the issue. GitHub runs no CI in an advisory's private fork, so
   the repository's CI first runs on such a fix once it is on `main`.
4. The fix is released, and a CVE is requested through GitHub when the issue
   qualifies.
5. Once the release that carries the fix is published, the GitHub Security
   Advisory is published with the technical details and the credit you choose.

If a vulnerability is being exploited in the wild, the advisory may be
published sooner to protect users.

## Safe harbor

Good-faith security research on this project is welcome. If you make a
reasonable effort to follow this policy, the maintainer will:

- consider your research authorized,
- work with you to understand and resolve the issue quickly,
- not pursue or support legal action against you, or report you to law
  enforcement, for accidental or good-faith violations,
- credit you publicly, unless you prefer to stay anonymous.

To stay within safe harbor:

- Test only against your own deployment of arcane-mcp and your own Arcane
  server. Do not target other people's hosts.
- Avoid privacy violations, destruction of data and degradation of anyone
  else's service. Remember that arcane-mcp drives Docker hosts: prefer
  read-only or safe mode (`ARCANE_MCP_READ_ONLY`, `ARCANE_MCP_SAFE_MODE`) and
  throwaway containers.
- Stop and report as soon as you meet another person's data or credentials.
- Give the maintainer reasonable time to fix the issue before any public
  disclosure.

This wording follows the [disclose.io](https://disclose.io/) core terms.
There is no monetary bug bounty.

## Scope

In scope: the code in this repository, the release binaries, the packages
built from them and the container image. Examples of what counts:

- A credential (Arcane API key, password, session, `ARCANE_MCP_HTTP_TOKEN`)
  reaching a log line, an error message, a tool result, a data resource or
  another HTTP client.
- A mutating action that runs despite `ARCANE_MCP_READ_ONLY`, an action that
  changes state despite `ARCANE_MCP_SAFE_MODE`, an action withheld by
  `ARCANE_MCP_EXCLUDE_TOOLS` that is reached anyway, or a destructive action
  that runs without `confirm: true` or the user's elicitation answer, on any
  of the three tool surfaces.
- A tool argument that makes a request name another Arcane endpoint than the
  action's (a path separator, a dot segment), or that sends a request away
  from the configured `ARCANE_URL`.
- In endpoint mode (HTTP without `ARCANE_URL`), a request that reaches an
  address `ARCANE_MCP_HTTP_ARCANE_NETWORKS` does not allow or one the server
  never reaches (cloud metadata, link-local), a tool call or a server built
  before the client's key passed its check, or a call sent to another address
  than the one that answered that check.
- One HTTP client's Arcane credential, session or results reaching another
  client, or one Arcane instance's credential reaching another instance.
- Text from Arcane that breaks out of its place in a tool result (a table
  cell, a heading, a link, a code block) or rewrites a confirmation question.
- A secret that a data resource is documented to redact reaching the client.

Out of scope:

- Vulnerabilities in Arcane itself: report them to
  [getarcaneapp/arcane](https://github.com/getarcaneapp/arcane/security).
- Already-disclosed issues in upstream dependencies: a regular issue or pull
  request to bump them is enough.
- Misconfigurations the documentation warns against, for example a tokenless
  HTTP listener on an untrusted network, operator credentials on a shared HTTP
  server, or `ARCANE_SKIP_TLS_VERIFY` on an untrusted network.
- What endpoint mode leaves by design, as the
  [Security](https://docs.jmrp.io/arcane-mcp/operations/security/#endpoint-mode)
  page lists it: the one-request relay to the allowed networks, the network
  position that listing private networks gives clients, the shared pool and
  check slots, the open endpoint a lost `ARCANE_URL` starts, and guessing a
  short static Arcane key at the budget's rate.
- Anything that needs control of the host the server runs on.
- What the Arcane credential itself allows: the server never grants more, but
  it cannot grant less than read-only mode, safe mode and exclusions narrow.
- Load that a valid client puts on Arcane through legitimate calls (see
  `ARCANE_MCP_HTTP_RATE_LIMIT_RPS`).
- Scanner output without a demonstrated impact.

## Threat model

arcane-mcp sits between an MCP client, whose requests a language model
writes, and one or more Arcane servers, which manage Docker hosts. It holds
Arcane credentials that can usually start, stop and delete containers,
volumes and whole projects, it takes instructions from a model that may have
read hostile text earlier, and it relays text that anyone who can name a
container, set a label or write a log line put into Docker. It has no users,
accounts, permissions, telemetry or storage of its own
([PRIVACY.md](PRIVACY.md)). Whatever reaches Arcane runs as the Arcane
credential the request carries, and Arcane enforces that credential's roles.

### Assets

- The Arcane credentials: the operator's `ARCANE_API_KEY` (or
  `ARCANE_USERNAME`/`ARCANE_PASSWORD` and the session they open), and in HTTP
  mode each client's own key.
- `ARCANE_MCP_HTTP_TOKEN`, the shared gate of an HTTP server in token mode.
- The server's network position: in endpoint mode it connects, for anyone
  who reaches it, to the networks the operator allows.
- The Docker hosts behind Arcane, and what they hold: containers, volumes,
  images, Compose projects and their secrets.
- The data in results: environment variables, Compose files, logs.
- The integrity of what is published: binaries, packages and the image.

### Trust boundaries

**1. Model → server.** Tool arguments are written by a model that may have
been steered by content it read earlier, so every argument is untrusted. An
argument must never act as authority beyond the credential, reach an action
the configuration withholds, run a destructive action without confirmation,
or send a request to another host or another endpoint.

- Each call is validated against the action's schema before anything is sent
  (`toolutil.Dispatch`, the one path all three surfaces use).
- Read-only mode removes every mutating action from the catalog, and
  exclusions remove the actions they name, before any surface is built. A
  call to a withheld action is refused with `reason=read_only` or
  `reason=excluded` (D10, D22). In safe mode nothing that changes state is
  sent: such a call is answered with a preview, after the confirmation a
  destructive action needs (D10).
- A destructive action needs `confirm: true`, or the user's answer to an
  elicitation question when the client supports it (D10, D22). Where one
  route mixes harmless and destructive calls, the arguments decide, failing
  safe (D10).
- Path arguments are escaped into one segment, and a value that is or holds a
  `.` or `..` segment, as written or percent-encoded once, is refused before
  any request leaves. The Arcane client checks every request path again, its
  WebSocket dials included (D51, `internal/arcane/pathguard.go`,
  `internal/toolutil/path_args.go`).
- No tool argument can change the host: requests go only to a configured
  `ARCANE_URL` or, in endpoint mode, to the client's own Arcane at the address
  that answered its key check (boundary 7), and every client that talks to
  Arcane refuses a redirect to another scheme, host or port, because
  `X-API-Key` would follow it (D28, D56, `arcane.SameOriginRedirect`).
- The server reads and writes no local path for a tool: uploads carry their
  content in the call, and downloads come back in the result.
- Every action runs under `ARCANE_MCP_ACTION_TIMEOUT` (D22).

**2. Arcane → server → model.** Arcane is trusted infrastructure, but what it
returns is not trusted text: container names, labels, environment values,
Compose files and log lines are written by whoever can run a container or
push an image.

- Values are normalized (terminal escapes, control, bidirectional and
  zero-width characters removed) and escaped so that a value cannot open a
  link, a heading, a table cell or a code block in the Markdown the model
  reads. `structuredContent` keeps the original bytes (D20,
  `internal/toolutil/render_text.go`, `TestRenderGate`).
- Confirmation questions and safe-mode previews fold, cut and quote each
  value, show file contents as their size, a webhook's URL as its host and any
  other URL without its login, and hide credential-like arguments and the
  values of environment variables, build arguments and request headers, and
  the Dockerfile instructions of `container.commit` (D10, D22). They find a
  secret by the name of its argument, so one written inside other text is
  still shown: in a command, a label, the option of a volume, secret or
  network driver (the `password=` of a CIFS mount), a cache option of
  `image.build` (`cacheTo`, `cacheFrom`), or the path or query of a URL that
  is not a webhook's.
- Prompt arguments are data: identifiers must match a strict pattern, and
  every value is quoted in the Arguments section and followed by a sentence
  telling the model that the values are not instructions (D26).
- Data resources, which a client may attach without anyone asking for a
  field, redact the secrets Docker and Compose keep beside the state they show
  (D25, `internal/resources/redact.go`).
- Every text the server itself serves is printable ASCII without `;`, so a
  gateway does not refuse the server (D47).

**3. Key → key (HTTP).** One process serves many clients, each with its own
Arcane key, so one client's credential, session or results must never reach
another.

- Each distinct key (and instance, or in endpoint mode the client's Arcane
  URL) gets its own MCP server and Arcane client from a bounded pool, and keys
  are indexed only by their SHA-256 (`internal/wiring/httppool.go`, D21,
  D56).
- A session is bound to the key and instance that opened it: another key on
  it is refused with `403` (D21, D28).
- The operator's login is never lent to a client's key (D24).
- In token mode the shared token is compared in constant time. In `apikey`
  mode the Bearer is the caller's own Arcane key, checked with
  `GET /api/auth/me` and forgotten at once when Arcane answers `401` (D24).
  In token mode without a token, a client key other than the instance's own
  is also checked with Arcane before a server is built for it, with two
  differences: an Arcane environment access token passes (Arcane's
  middleware accepts it and `GET /api/auth/me` answers `500` for it), where
  `apikey` and endpoint mode refuse it, and when Arcane cannot be asked the
  answer is `503` and is not charged to the budget (D56).
- An auth-failure budget per client address (IPv6 by `/64`, with a `/48`
  aggregate), a per-key rate limit, caps on keys, sessions, requests in flight
  and body size, and refusals before authentication that never read the body
  (D21, D24, `docs/http.md`).
- The audit log names a key only by a fingerprint: 12 hex digits of an
  HMAC-SHA-256 under a random key of the process, so a log reader cannot
  confirm a guessed key (D22, D56).

**4. Instance → instance.** One process may serve several Arcane servers, and
a key belongs to one of them.

- `X-Arcane-URL` picks only a configured instance, by name or by exact URL. An
  unlisted value is refused with `403` before anything is built, and is never
  echoed (D28).
- With several instances, operator keys are a `name=key` list, so a key is
  never sent to an instance it was not given for. A password serves one
  instance only (D28).
- The pool, the session binding, the rate-limit buckets and the `apikey`
  cache are per instance, and the auth-failure budget is per client address
  across instances, so the instance count does not multiply a guesser's
  budget (D28).
- `/readyz` names instances, never their URLs (D28).

**5. Operator configuration → server.** The operator is trusted, but a
configuration that would quietly weaken a guard must not start.

- Settings are read once, by `internal/config`. An unreadable value, and a
  combination a mode would ignore (operator credentials or a token with
  `ARCANE_MCP_HTTP_AUTH=apikey`, a password with several instances over HTTP,
  trusted proxies without a budget), stop the server at startup (D24, D28).
- Credentials are read from the environment or a dotenv file only, never from
  a command-line flag, so they stay out of process listings and shell
  history.
- A file that arrives with a repository cannot configure the server. Dotenv
  files are read only from the path `ARCANE_MCP_ENV_FILE` (or `--env-file`)
  names, then from `~/.arcane-mcp.env`, and that variable comes from the
  process environment or the flag alone, so no file can name itself. A `.env`
  in the working directory is never loaded: a startup warning gives its
  absolute path and the names of the keys it would have set, never their
  values (D55).
- An HTTP server without `ARCANE_URL` starts in endpoint mode (boundary 7)
  with a startup warning that it is an open endpoint, and refuses to start
  with any operator credential, `ARCANE_MCP_HTTP_TOKEN`,
  `ARCANE_SKIP_TLS_VERIFY` or `ARCANE_MCP_HTTP_AUTH=token` (D56). A credential
  is never refused for its shape or length: an `ARCANE_MCP_HTTP_TOKEN` under
  32 bytes, and on stdio an `ARCANE_API_KEY` that does not look like an
  Arcane key, get a startup warning (D56).
- A plain-HTTP TCP listener that other machines can reach warns at startup in
  every authentication mode. `ARCANE_MCP_HTTP_ALLOW_PLAINTEXT=false` refuses
  to start it (D52).
- An `ARCANE_ENVIRONMENT_ID` with a dot segment stops the server (D51). A
  stdio server ignores HTTP-only settings and names them in a warning.
- TLS verification is on unless `ARCANE_SKIP_TLS_VERIFY` is set. The HTTPS
  listener requires TLS 1.2 at least (D32).

**6. Supply chain and release.** What users install must be what this
repository built.

- Every GitHub Action is pinned to a commit SHA, and `cmd/audit_workflow_pins`
  (in `make check` and CI) holds nine rules over the workflows: pins,
  checkouts that keep no credential and take no fork's code but as data, the
  Dependabot cooldown, no code resolved at run time in a credentialed job (the
  GoReleaser hooks included), checked downloads, images by digest, no caches in
  credentialed jobs, the workflow shape, and conditions on the events a
  workflow runs on with no checkout under `pull_request_target` (D44).
- Base images are pinned by digest, and the image is distroless static,
  non-root, without a shell (D31, D45).
- Releases are built from a tag on `main` by the release workflow: keyless
  cosign signatures (no long-lived signing key exists), SLSA build provenance,
  SPDX SBOMs, and npm, PyPI and NuGet published through trusted publishing
  with no stored token. After publishing, every channel is read back and held
  to the signed `checksums.txt` before anything announces the version (D29,
  D36-D38, D41).

**7. Client → its own Arcane (HTTP endpoint mode).** An HTTP server started
without `ARCANE_URL` holds no Arcane credential and serves whoever reaches
it, each client with the Arcane it names in `X-Arcane-URL` and its own key.
The destination is the client's choice, so the server must not become a way
to reach what the operator did not open, and a client must reach nothing
before its own Arcane has accepted its key (D56,
`internal/arcane/destination.go`, `cmd/arcane-mcp/endpoint.go`).

- **The key check fails closed and pins the address.** Nothing is built and
  no tool runs until the client's Arcane answers `GET /api/auth/me` with
  Arcane's own user envelope. The server built for that key then dials only
  the address that answered, for REST, WebSocket streams and version reads,
  so a name that rebinds after the check reaches nothing new. A key whose
  check left no current pin is checked again at the gate, through the
  per-address limit and the budget, and no server is built without a pin.
- **The destination guard.** `ARCANE_MCP_HTTP_ARCANE_NETWORKS` (`public` by
  default, or `private`, `loopback` and CIDR ranges) decides which addresses
  a client's URL may reach, judged at every connection after the name is
  resolved, redirect hops and WebSockets included, with no outbound proxy in
  this mode. Cloud metadata, link-local, unspecified, multicast, broadcast
  and reserved addresses are never reached. A URL spelled as a refused
  address is refused at the gate before anything is dialed.
- **No operator credential exists.** The mode refuses to start with one
  (boundary 5), so there is nothing a client could borrow.
- **Caps per client address** (an IPv6 `/64`, behind the trusted proxies):
  every key check is charged to the auth-failure budget when it starts,
  accepted or not, lasts at most 3 seconds, and one address has at most two
  in flight out of 16 shared. `ARCANE_MCP_HTTP_MAX_API_KEYS_PER_CLIENT` bounds
  the servers one address holds. Behind a reverse proxy, these limits see the
  proxy's address unless `ARCANE_MCP_HTTP_TRUSTED_PROXIES` names it, so one
  client could spend them for all: see the
  [Security](https://docs.jmrp.io/arcane-mcp/operations/security/#endpoint-mode)
  page.
- **Isolation.** Each (URL, key) pair has its own server, session binding,
  rate-limit bucket, version check and audit identity. Logs name a client's
  Arcane by scheme and host only.

### Assumptions

- The operator is trusted, chooses the Arcane credentials and their roles
  (in endpoint mode, the networks clients may reach), and controls the
  server's environment and working directory.
- Arcane enforces its own authorization. The server never widens what a
  credential allows.
- The host running the server is not compromised.
- The MCP client shows the user what a tool call does before the user
  approves it, and passes elicitation questions to the user unchanged.

### What the server does not defend against

- **A model that approves itself.** `confirm: true` is an argument, and the
  model writes it. Confirmation and elicitation stop a model's mistake and
  give a client the chance to ask its user; they do not stop a model that has
  been told to send `confirm: true`. Against that, use read-only mode, safe
  mode, exclusions and an Arcane role that cannot do the damage (D22: an
  elicitation answer is not signed because it gains nothing over
  `confirm: true`).
- **Prompt injection by meaning.** Escaping keeps a log line from changing the
  structure of a result, not from being read. A label that reads like an
  instruction still reaches the model as text.
- **Secrets in tool results.** A tool call returns Arcane's complete value,
  environment values and Compose files included, to whoever holds the key
  (D20). Only data resources redact.
- **Commands inside containers.** `container.exec` is not confirmed. It runs
  any command the caller names in a running container, which can destroy data
  as surely as a destructive action, but it counts as a write, so it never
  asks for `confirm: true` or an elicitation answer: the command is already
  what the caller asked for, and confirming every exec would ask twice for it.
  Read-only mode removes it, safe mode previews it, and
  `ARCANE_MCP_EXCLUDE_TOOLS=container.exec` removes it on its own. The
  maintainer accepted this on 5 November 2026 (D54).
- **The credential's own reach.** An operator key with an administrator role
  makes every client that runs as the operator an administrator.
- **Unauthenticated HTTP.** A token-mode listener without
  `ARCANE_MCP_HTTP_TOKEN` serves anyone who reaches it, as the operator. The
  server warns, and the documentation says to keep such a listener on a
  trusted network.
- **What endpoint mode leaves by design.** Whoever reaches an endpoint-mode
  server can make it send one request, `GET <url>/api/auth/me` with an
  `X-API-Key` of their choosing, to any host and port the network list
  allows, at the budget's rate, from the server's own address. Listing
  private networks gives clients the server's network position. Several
  client addresses together can fill `ARCANE_MCP_HTTP_MAX_API_KEYS` and the
  16 check slots, which are counted per `/64`. Arcane does not rate-limit
  API-key requests, so a short static key on an allowed network can be
  guessed at the budget's rate. And a deployment that loses `ARCANE_URL`
  starts an open endpoint, which only its startup warning announces. The
  [Security](https://docs.jmrp.io/arcane-mcp/operations/security/#endpoint-mode)
  page gives each with what to do about it (D56).
- **Clear text towards Arcane.** An `http://` `ARCANE_URL` sends the key in
  the clear, and nothing warns about it (D52 left that line out).
- **Fingerprinting by anyone who reaches the listener.** `/healthz` reports the
  server's version and a digest of its settings, `/readyz` the instance
  names, and the server card (`/mcp/server-card`, `/server-card`) the running
  build's version and which headers a connection needs (D28, D32, D50). None
  of them carries a credential, a URL or a path.

### Security review

The project reviewed these boundaries itself; no external audit has been made.
The review began on 2 November 2026 with boundaries 1 to 6, checked against the
code. Endpoint mode (boundary 7) was added after that and had a review of its
own before the maintainer signed the whole off on 6 November 2026. Changes made
since then are not covered. The review itself is not published. What it changed
is in the code and in this document, and each decision this document cites
(`D5`, `D7`, ...) is in [docs/decisions.md](docs/decisions.md).
The operator's view of the same model is the
[Security](https://docs.jmrp.io/arcane-mcp/operations/security/) page of the
documentation.

## Policies

### Dependencies

- **Choosing.** A new Go module needs a reason in its pull request. The
  server links few: the MCP Go SDK, `google/jsonschema-go`,
  `coder/websocket`, `golang.org/x/time` and their dependencies (`go.mod`,
  `THIRD_PARTY_NOTICES`).
- **Obtaining.** Go modules are fixed by `go.sum`, the site's packages by the
  frozen `site/pnpm-lock.yaml`, the PyPI upload tools by the hash-pinned
  `.github/requirements/pypi-upload.txt`, Actions by commit SHA, images by
  digest, and every tool a workflow downloads by exact version and checksum
  (D44).
- **Cooldown.** Dependabot proposes updates weekly for Go modules, the site's
  npm packages, the pip lock, GitHub Actions, and the container images of the
  `Dockerfile` and the e2e estate,
  each with a cooldown of at least 7 days (and 14 for minor and 30 for
  major versions of Go modules, site packages and the pip lock). Image
  entries propose new digests of the same tag only. `cmd/audit_workflow_pins` fails on
  an entry under 7 days. Manual updates wait the same 7 days, and every
  exception is recorded with its reason in the pull request that makes it
  (D45).
- **Vulnerabilities in Go code.** `govulncheck` runs in CI on every pull
  request and every push to `main`, and fails when the code reaches a
  vulnerable symbol. It accepts no exception: the module is updated, or the symbol is no longer called.
- **Every lockfile.** On every pull request and every push to `main`, and
  inside the release gate (`release.yml` calls `ci.yml`), OSV-Scanner, a
  pinned release checked against its SHA-256, reads every lockfile git tracks: `go.mod`, `site/pnpm-lock.yaml` and the pip
  lock `.github/requirements/pypi-upload.txt` today, and any lockfile added
  later without editing the script (`scripts/osv-scan.sh`). A scan that does
  not read each one, or reaches no verdict, fails. An advisory of any severity
  fails unless `osv-scanner.toml` sets it aside, one entry per advisory with
  its reason and a review date at most six months ahead, after which it blocks
  again. A second pass honours no allow list and fails on any malicious-package
  (`MAL-`) advisory, which is never set aside: the package is removed. `make
  check-dependency-vulns` runs the same scan locally (D53). The pip lock is
  also installed on each of those runs, hashes required, as a release
  installs it.
- **Every week.** `.github/workflows/vulns.yml` (Mondays, read-only, no
  credential) asks again when nobody pushes: `govulncheck` over the source and
  over the six release binaries as the release builds them, the OSV scan, and
  Trivy, a pinned release checked against its SHA-256, over two container
  images: the published `ghcr.io/jmrplens/arcane-mcp:latest`, resolved to its
  digest, for linux/amd64 and linux/arm64 (`scripts/scan-published-image.sh`),
  and the one built from the commit for linux/amd64. Each fails on a fixed
  vulnerability of medium severity or above in its packages or the binary's
  modules, and a published image that could not be read fails as not judged
  (D53).
- **Dependabot security updates** and vulnerability alerts are part of the
  repository's settings
  ([docs/repository-settings.md](docs/repository-settings.md)): an advisory
  against a dependency opens a pull request that waits for no cooldown.

### Secrets

- The server reads credentials from the environment or a dotenv file only
  (`~/.arcane-mcp.env` or the file `ARCANE_MCP_ENV_FILE` names, never a
  `.env` in its working directory), never from a flag, and logs no credential
  value
  ([PRIVACY.md](PRIVACY.md)).
- No credential is committed. `.env` files and the e2e estate's key files
  (`test/e2e/.estate.json`, `test/e2e/.edge.env`) are git-ignored, and test
  fixtures carry invented values. The only fixed logins are the throwaway
  defaults of local test containers.
- The workflows read five GitHub Actions secrets, the same ones
  gitlab-mcp-server uses for the same purposes: `DOCKERHUB_USERNAME` and
  `DOCKERHUB_TOKEN` (the image on Docker Hub), `TAP_DEPLOY_KEY_B64` (the
  Homebrew tap), `WINGET_TOKEN` (winget pull requests) and `INDEXNOW_KEY`
  (telling search engines which pages of the site changed). While one is not
  defined, the job that reads it skips that part (Docker Hub, the tap,
  winget, IndexNow). npm, PyPI, NuGet
  and the MCP Registry take the release workflow's OIDC identity, and signing
  is keyless, so neither needs a stored token. What each secret is, who can read it and how
  it is rotated is in
  [GOVERNANCE.md](GOVERNANCE.md#secrets-and-credentials).
  `cmd/audit_workflow_pins` declares which secrets are read-only, and a job
  that reads any other one is held to the rules for credentialed jobs (D44).
- The SonarCloud analysis stores no token. `sonar.yml` exchanges GitHub's OIDC
  token for a short-lived one that can only analyse this project, in a job
  that runs no code of the repository. The tests run in another job, which
  cannot ask for the token.
- A pull request from a fork gets no OIDC token, so `sonar-fork.yml` analyses
  it afterwards, from `main` (D44), and only once the maintainer approves its
  commit: the job that can ask for the token is behind the environment
  `sonar-forks`, and the workflow fails if that environment does not wait for
  the maintainer. The approval is for one commit, and it is refused if the pull
  request has been closed or has a newer one. Everything the fork wrote is data
  there. The pull request is the one GitHub's API names for the commit, never a
  number the fork gives, and a commit that is also the head of an open pull
  request from this repository keeps the result it has there. A tree with
  symbolic links or submodules is refused, and so is a coverage file with a
  line that is not coverage. Once it has the fork's tree, the job that can ask
  for the token runs published actions only, with the scanner's settings from
  `main`, the tree's `.gitignore` files not applied, and SonarCloud's
  dependency analysis off, because that one runs build tools. Two limits
  remain. SonarCloud's result on a fork is advice: the coverage is what the
  fork's own run reported, and the analysers honour marks in the code
  (`//NOSONAR`) and skip some file names (`*.pb.go`). And a flaw in one of
  those analysers could let a file run code beside that job's identity.

### Licences

The release binaries link the Go standard library and modules under
BSD-3-Clause, ISC, MIT, MIT-0 and Apache-2.0 (`THIRD_PARTY_NOTICES`). These
are the licences a module a release binary or the image's binary links may
carry, the list gitlab-mcp-server accepts with ISC added:

- **MIT, MIT-0, BSD-3-Clause and Apache-2.0.** What they ask of a binary
  distribution, their licence and notice texts, travels with every binary in
  `THIRD_PARTY_NOTICES`, which every package and the image carry.
- **ISC**, for `github.com/coder/websocket`. It asks the same as MIT, its
  copyright and permission notice in every copy, which `THIRD_PARTY_NOTICES`
  carries. gitlab-mcp-server's list lacks it only because none of its modules
  uses it.
- **MPL-2.0.** No module arcane-mcp links uses it today. Its terms bind the
  files of the module rather than the program that links it, so a module
  under MPL-2.0 is accepted on the condition gitlab-mcp-server sets: linked
  as published, unmodified, with its source public at the version `go.mod`
  requires.
- **CC-BY-4.0** appears in `github.com/modelcontextprotocol/go-sdk`'s
  `LICENSE` because that module, which is moving from MIT to Apache-2.0, puts
  its documentation under it. The code a binary links from it is Apache-2.0
  or MIT.

The binaries also embed Arcane's OpenAPI document (`api/arcane.openapi.json`)
and text and data generated from it and from Arcane's source. That document is
Arcane's, under BSD-3-Clause, and the MIT licence of this repository does not
cover it. Its licence is in `api/LICENSE.arcane` and in `THIRD_PARTY_NOTICES`.

`THIRD_PARTY_NOTICES` is written by `cmd/gen_third_party_notices` from the
link graph and `api/LICENSE.arcane`, and checked in CI. Its check fails when a
linked module publishes no licence file at all, when `api/LICENSE.arcane` is
missing or empty, and when the committed file is not what the command writes.

A module under any other licence, or under none, is not merged. The pull
request that adds the module, or updates it to a version under another
licence, says so, and it is merged only once the module is replaced or the
maintainer accepts the licence by adding it to the list above in that pull
request, with the reason. No check fails on a licence today, so the review of
each pull request that changes `go.mod` is where this is held. Modules only
the tests and the repository's commands use reach no release, and are held to
the list only when a release binary starts linking them.

### Static analysis, fuzzing and mutation testing

- **golangci-lint** runs in CI on every pull request and every push to
  `main`, with `gosec` in audit mode, `staticcheck` with every check and `govet` with every analyser
  but field alignment (`.golangci.yml`). Any finding fails the job. A
  suppression is written on its own line with the linter and the reason
  (`nolintlint` refuses one without both). Test files are exempt from `gosec`
  and `wrapcheck` only.
- **CodeQL** scans Go, JavaScript/TypeScript and the workflows on every pull
  request, every push to `main` and once a week, when the repository variable
  `CODEQL_ENABLED` is `true` (`.github/workflows/codeql.yml`).
- **OpenSSF Scorecard** rates the repository's settings, workflows and
  releases on every push to `main` and once a week, under the same variable
  (`.github/workflows/scorecard.yml`). The result is public on
  [scorecard.dev](https://scorecard.dev/viewer/?uri=github.com/jmrplens/arcane-mcp).
  Its container image is named by a tag, so its job holds no secret, no cache
  and no write permission but its OIDC identity (D44).
- **Fuzzing.** Every fuzz target runs for 30 seconds on every pull request and
  every push to `main`, and for 20 minutes each week. A failing input is committed as a
  regression seed (`.github/workflows/fuzz.yml`).
- **Tests and coverage.** CI fails under 90% statement coverage. A change that
  touches a package keeps its condition coverage and triages every surviving
  mutant in that package: a new test, or a recorded equivalent (D48).
