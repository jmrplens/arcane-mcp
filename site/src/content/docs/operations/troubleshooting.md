---
title: Troubleshooting
description: The errors people meet with arcane-mcp, quoted as the server writes them, what causes each and how to fix it — startup errors, unreachable Arcane, Docker or agents, Arcane's 401, 403 and 404, withheld actions, confirmation and safe mode, HTTP refusals, TLS and unix sockets, health checks, stdio and logs.
---

The messages below are quoted as the server writes them; parts in angle brackets (`<action>`) vary. Most of them reach the model as a tool result with `isError` set, so the assistant can read the reason and often correct its own call. HTTP refusals and startup errors happen before any tool runs. Problems with a particular client's configuration (where its log is, the Docker form of an entry, which surface to pick) are in [Client setup](/arcane-mcp/install/clients/#when-something-does-not-work).

## How to read a failed call

A call that Arcane refused looks like this:

```text
container.get failed: arcane: GET /agents/0/containers/web: 404 Not Found: Failed to retrieve container: container not found: Error response from daemon: No such container: web
Hint: the referenced resource does not exist. Use container.list to find valid IDs.
```

- `container.get` is the action, `GET /agents/0/containers/web` the request it sent (under Arcane's `/api`), and `404 Not Found: Failed to retrieve container: container not found: …` Arcane's status and its own explanation.
- The **Hint** line is the server's suggestion for the next step, chosen from the status and from what Arcane wrote (below).

An error without a status (`dial tcp …: connect: connection refused`, `tls: failed to verify certificate`, `context deadline exceeded`) means the request never got an answer from Arcane.

## The server does not start

Configuration errors are written to standard error and the process exits with status 2. Values that cannot be read are listed together:

```text
config: ARCANE_MCP_READ_ONLY="ture" is not on or off (use true/false, 1/0, yes/no or on/off)
ARCANE_MCP_TIMEOUT="60" is not a duration (use a unit: 90s, 5m, 1h30m)
```

and, once every value reads, every missing setting and every combination that cannot work:

```text
config: ARCANE_URL is required
ARCANE_API_KEY, or ARCANE_USERNAME and ARCANE_PASSWORD, are required in stdio mode
```

- A desktop client usually reports only that the server "failed to start" or "disconnected". The real message is in the client's MCP log, or run the same command with the same variables in a terminal.
- `arcane-mcp --help` lists every setting and its default, and exits with status 0 whatever the environment holds.
- A combination is refused with a message naming both settings: for example `ARCANE_MCP_HTTP_TOKEN cannot be used with ARCANE_MCP_HTTP_AUTH=apikey: …`, `ARCANE_URL lists several instances and a stdio server serves one: set ARCANE_MCP_INSTANCE to its name`, or `ARCANE_MCP_HTTP_TLS_CERT and ARCANE_MCP_HTTP_TLS_KEY must be set together`. A certificate and key that do not load (missing, unreadable, not a pair) are a configuration error too.
- A listener that cannot be opened (the port is in use, the socket path is taken) is found after the configuration: the server logs `arcane-mcp stopped` with the reason and exits with status 1. See [Unix socket](#unix-socket).
- `ARCANE_URL is required` although a `.env` holds it: a `.env` in the working directory is never loaded. The line before the error says so, `ignoring the .env file in the working directory`, with the file's path and the keys it wanted to set. Move them to `~/.arcane-mcp.env`, or name the file by absolute path in `ARCANE_MCP_ENV_FILE` (see [Configuration files](/arcane-mcp/configuration/#configuration-files)). A named file that cannot be read is logged as `env file named by ARCANE_MCP_ENV_FILE could not be read`, with the reason.
- Apart from reading Arcane's version in the background (see [Arcane's version differs from the catalog's](#arcanes-version-differs-from-the-catalogs)), which never stops or delays it, the server does not contact Arcane at startup. An unreachable Arcane or a wrong key shows up on the first call, not here.

Some problems are only warnings, logged at startup while the server goes on: an `ARCANE_MCP_EXCLUDE_TOOLS` entry that matches nothing, a deprecated `LOG_LEVEL`, an HTTP listener without a token (`HTTP without ARCANE_MCP_HTTP_TOKEN: anyone who reaches the address can use the server, so keep it on a trusted network`, which on TCP beyond loopback without `ARCANE_MCP_HTTP_ALLOWED_HOSTS` adds the DNS-rebinding risk), a TCP listener other machines can reach that serves plain HTTP, in any authentication mode (`the HTTP listener serves plain HTTP on an address other machines can reach, …`, unless `ARCANE_MCP_HTTP_ALLOW_PLAINTEXT` is set: `true` logs it at INFO, `false` refuses to start), and, on stdio, HTTP-only settings that stdio ignores (`stdio mode ignores HTTP-only settings, …`, naming them).

## Arcane cannot be reached

```text
container.list failed: arcane: GET /agents/0/containers: Get "http://127.0.0.1:3552/api/agents/0/containers": dial tcp 127.0.0.1:3552: connect: connection refused
Hint: the server could not connect to Arcane, so the request never reached it. Check that ARCANE_URL has the scheme, host and port Arcane listens on, as seen from where this server runs (in a container, localhost is the container itself), and that Arcane is running. See https://docs.jmrp.io/arcane-mcp/operations/troubleshooting/#arcane-cannot-be-reached
```

`ARCANE_URL` is wrong or not reachable from where the server runs. When the request never reached Arcane, the error ends with a `Hint:` line that says so and links here: the connection was refused or timed out, the host name does not resolve (`no such host`), the proxy of `HTTPS_PROXY` or `HTTP_PROXY` cannot be reached (`proxyconnect`), Arcane's certificate was refused (below), or an `https://` URL reached a port that answers plain HTTP (`server gave HTTP response to HTTPS client`: use `http://`). In endpoint mode the hint names the URL the client sent in `X-Arcane-URL` instead. A connection that Arcane closes after reading the request gets no such hint: the request may have done its work.

- A URL without a scheme (`arcane.lan:3552`) never gets this far: the server refuses to start with `ARCANE_URL: "arcane.lan:3552" has no scheme: write it as http://arcane.lan:3552 or https://arcane.lan:3552`. One with a mistyped scheme (`http:/arcane.lan:3552`) is refused the same way, with the URL it meant (`write it as http://arcane.lan:3552`), and a value that does not say which host it means is refused without a suggestion.

- In a container, `localhost` is the container itself: use the Arcane service's name on a shared network, the host's name, or `host.docker.internal` (Docker Desktop).
- The server honours `HTTPS_PROXY`, `HTTP_PROXY` and `NO_PROXY`. If those are set for other tools, put Arcane's host in `NO_PROXY`, or the requests go to the proxy.
- Over HTTP, `/readyz` answers `not ready: arcane is unreachable` in the same situation, and the server logs `readiness: Arcane health check failed` with the cause.
- A redirect to another host is refused (`arcane: refused a redirect to another host: …`): `ARCANE_URL` points at something that sends the request elsewhere, such as an `http://` address that redirects to `https://`, or a login page in front of Arcane. Use the address Arcane answers on directly.

### Certificate errors

```text
container.list failed: arcane: GET /agents/0/containers: Get "https://arcane.lan/api/agents/0/containers": tls: failed to verify certificate: x509: certificate signed by unknown authority
```

Arcane's certificate is not signed by an authority the server trusts (a private CA or a self-signed certificate). The error ends with a `Hint:` line that says the request was not sent and links to this section. The other common endings are `x509: certificate is valid for …, not …` (the name in `ARCANE_URL` is not in the certificate) and `x509: certificate relies on legacy Common Name field, use SANs instead` (the certificate has no subject alternative names).

- **Trust the authority.** On Linux and in the container image, point `SSL_CERT_FILE` at a PEM file with your CA's certificate (mount it into the container). On macOS and Windows, add the CA to the system's trust store.
- **Fix the name.** Use the host name the certificate was issued for in `ARCANE_URL`.
- **Last resort:** `ARCANE_SKIP_TLS_VERIFY=true` turns verification off, for every instance. Anyone on the network path can then read the API key; use it only on a network you trust.

## Arcane cannot reach Docker or the agent

Arcane answers `404`, `500`, `502`, `503` or `504` when it cannot reach the Docker daemon of an environment or the agent of a remote one (and `409` to `environment.tunnel_restart` on an environment whose agent has no tunnel). The server recognises Arcane's wording and says so instead of calling the resource missing:

```text
container.get failed: arcane: GET /agents/0/containers/web: 503 Service Unavailable: Failed to retrieve container: container not found: Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?
Hint: Arcane could not reach the Docker daemon of this environment, so this error does not mean the resource is missing. Check the environment with `environment.test` (it probes the connection) and `environment.get` (its status), and retry once it is reachable.
```

Arcane's words differ when the environment is an agent's (`Agent is not connected`, `Proxy request failed: …`), and so does the hint:

```text
container.get failed: arcane: GET /agents/619d6d24-d944-4775-a4aa-4543b0d4c14a/containers/web: 503 Agent is not connected
Hint: Arcane could not reach this environment's agent (a remote environment whose agent is offline or not connected), so this error says nothing about the resource itself. Check the environment with `environment.test` (it probes the connection) and `environment.get` (its status), and retry once it is reachable.
```

When the agent's tunnel is up but the agent has stopped answering (since Arcane v3.2.1 `Agent is connected, but its readiness check is not responding (its Docker daemon may be down or slow)`, earlier `Agent is not responding`), the hint begins `Arcane could not reach this environment's agent: its tunnel is up but the agent stopped answering its readiness check` and adds `environment.tunnel_restart`, which closes the stuck tunnel so that the agent dials a new one. The actions it suggests are spelled for the surface in use (on `meta`, `arcane_environment` with the action `test`).

- **Local environment:** Arcane has lost its Docker socket (the mount `/var/run/docker.sock` in Arcane's container, its permissions, or Docker itself is down).
- **Agent environment:** the agent is stopped, its tunnel to the manager is down (in Arcane v3 the agent dials the manager over WebSocket or gRPC and nothing dials the agent), or its agent token was replaced when the environment enrolled again. `environment.get` shows its status and whether it is `connected`, and `environment.tunnel_restart` closes a stuck tunnel and waits for the agent to reconnect.
- `environment.test` counts as a change in Arcane's API (it is a `POST`), so read-only mode withholds it and the hint names only `environment.get`; in safe mode it returns a preview.

## 401: Arcane rejected the credential

A `401` inside a tool result is Arcane's answer; a `401` to the HTTP request itself, before any tool runs, is the server's own gate (see [HTTP refusals](#http-refusals)). The hint names the credential the request actually carried:

| Hint | Credential to check |
| --- | --- |
| `Hint: Arcane rejected the credentials. Check ARCANE_API_KEY (or ARCANE_USERNAME/ARCANE_PASSWORD).` | The operator's: stdio, or an HTTP client that sent no key of its own (or the server's own key) in token mode |
| `Hint: Arcane rejected the API key this client sent in its X-Arcane-API-Key header (the server's ARCANE_API_KEY is not used for it). …` | The key in the client's `X-Arcane-API-Key` header, in token mode |
| `Hint: Arcane rejected the API key this client sent as its Authorization Bearer token (the server's ARCANE_API_KEY is not used for it). …` | The client's Bearer, in `apikey` mode |
| `Hint: Arcane refused the apiKey parameter (missing or not valid), which is this action's only credential …` | The environment key passed to `environment.pair` or `notification.dispatch`, which never send the server's credentials |
| `Hint: this action does not send the server's credentials (ARCANE_API_KEY is not used). Arcane rejected the credentials passed in its parameters …` | What a public route such as `auth.login` was given in its parameters |

The key may be mistyped, revoked, expired, or from another Arcane instance. In `apikey` mode a key that gets `401` from Arcane is also forgotten at once, so its next request is checked again and refused at the gate.

### Operations that need a logged-in session

```text
api_key.my_create failed: arcane: this operation accepts only a logged-in session: configure ARCANE_USERNAME and ARCANE_PASSWORD
```

A few account operations (passkeys, multi-factor authentication, your own API keys) are accepted by Arcane only from a logged-in session; log streams and other WebSocket actions say the same with `needs a logged-in session` when they need one. Configure a username and password as well as the key; the session is used only for those operations.

Over HTTP the login goes only to clients that run as the operator: a client that sends no key, or the server's own `ARCANE_API_KEY`, in token mode. A client with its own key gets this error even when the server has a login configured, and in `apikey` mode, or with several instances, every client does. That is by design: the operator's account is never lent to someone else's key.

```text
arcane: session login did not complete (mfa_required). An account that requires a second factor cannot be used by this server, so use an API key
```

The configured account has multi-factor authentication. Use an API key instead.

## 403: the credential lacks a permission

```text
container.delete failed: arcane: DELETE /agents/0/containers/web: 403 Forbidden: permission denied: containers:delete
Hint: Arcane refused this credential's access: container.delete needs the Arcane permission containers:delete in the environment it acts on. Built-in roles that hold it: role_admin, role_editor, role_no_shell_editor. An Arcane administrator grants it to the user with a role assignment (`role.user_assignments_set`), and a scoped API key holds only its own list of permissions (`api_key.update`), within its user's. An environment access token holds the permissions of its own environment only.
```

The key works, but it does not hold what this action needs on this environment. The hint says what that is, from where Arcane registers the action's route: the permission and whether a grant in the environment is enough or only a global one counts, or a global administrator, plus the note when the handler checks more (sorting containers by CPU also needs `containers:read`, for instance). Where an argument chooses the permission (`container.lifecycle`'s `action`), the hint names the permission of the value the call passed: `kill` needs `containers:kill`. Either it is expected (you gave the assistant a narrow role on purpose) or an administrator grants it: to the key's user with a role assignment, and, for a scoped API key, in the key's own list of permissions too, since such a key holds only those, within its user's. The actions that grant it are named only when the server offers them (not in read-only mode). A remote environment refuses with its own words (`You don't have permission to perform this action on this environment`); the hint is the same. Arcane also answers 403 for refusals that are not about access (a static API key that cannot be changed, a built-in role, a path outside a build workspace, an account that needs a second factor, a projects directory on the host that Arcane cannot write to, whose operating-system error reads `permission denied (projects directory ... must be writable by uid ...)`): when its message is not one of Arcane's access refusals (`permission denied: <permission>`, `You don't have permission ...`, `insufficient permissions`, `... requires the <permission> permission` and the like), the hint opens with `Arcane gives its reason above. If the reason is access,` and goes on with what the action needs, so read Arcane's message first. Every action's access is also in its description, in `arcane://tools/{id}` and in the [tool reference](/arcane-mcp/reference/tools/).

## 404: not found

```text
container.get failed: arcane: GET /agents/0/containers/web: 404 Not Found: Failed to retrieve container: container not found: Error response from daemon: No such container: web
Hint: the referenced resource does not exist. Use container.list to find valid IDs.
```

- The hint names the domain's list action. Many Arcane resources are found by ID only, not by name (projects, users, registries, API keys…), so the assistant must list them first.
- `404 Not Found: Environment not found` means the `environmentId` (or `ARCANE_ENVIRONMENT_ID`) does not exist on this Arcane. The hint then reads `Hint: the environment does not exist. Use environment.list to find valid environment IDs.`, whatever the action's domain; `0` is Arcane's local Docker.
- A `404` whose explanation says Docker or the agent could not be reached gets the hint of [Arcane cannot reach Docker or the agent](#arcane-cannot-reach-docker-or-the-agent) instead: the resource may well exist.

Other statuses (`400`, `409`, `422`, `500`) carry Arcane's own explanation. For `400` and `422` the server adds the parameters the action accepts and requires, and, when Arcane names the fields it rejected, one line per field with the argument as you passed it, Arcane's reason and the rejected value (never the value of a credential or of a file's contents):

```text
api_key.create failed: arcane: POST /apikeys: 422 Unprocessable Entity: validation failed | body.expiresAt: expected string to be RFC 3339 date-time
Fields Arcane rejected:
- expiresAt (body.expiresAt): expected string to be RFC 3339 date-time (got "tomorrow")
Accepted: description, expiresAt, name, permissions.
```

## Arcane's version differs from the catalog's

```text
level=WARN msg="Arcane version differs from the catalog's major.minor: actions whose routes changed between the two may fail with 404 or 422. Use an arcane-mcp release built for this Arcane version" instance=home arcaneVersion=v3.5.0 catalogVersion=v3.4.2
```

The catalog is generated from one Arcane release, the `catalogVersion`. At startup, over stdio and HTTP alike, the server asks each Arcane instance for its version (`GET /api/version`, a public route, sent without a credential) in the background, so the MCP handshake and the listener never wait for it. When the instance's major.minor differs from the catalog's, the server logs this warning, once per instance (again only if the instance later reports another version). A matching version is logged as `Arcane version matches the catalog`, and a development build (`next`, a commit) as a version that `names no release`.

- The difference is a warning and nothing more: over HTTP `/readyz` stays ready, and every action runs except one that the instance's release is known not to have (see [An action needs a newer Arcane](#an-action-needs-a-newer-arcane)). Most routes do not move between minor releases, and a `503` would take a working server out of a load balancer for a version bump.
- Under that warning, a `404` or `422` may come from a route or a field that changed between the two releases rather than from the call's arguments. Use the arcane-mcp release that targets your Arcane version (the [changelog](/arcane-mcp/changelog/) names it), or run the Arcane release the catalog targets.
- Across major releases most routes moved (Arcane 3 serves every environment under `/agents/{id}` where Arcane 2 used `/environments/{id}`), so a `404` or `405` from an instance of another major carries a hint that says so: `Hint: this arcane-mcp drives Arcane 3.x (its catalog is v3.4.2), and this Arcane runs v2.17.3. Most routes moved between the two major releases, so the route itself is likely missing there, not the resource. Upgrade that Arcane to 3.x to use this server.` An instance of a newer major gets `Use an arcane-mcp release built for Arcane 4.x.` as its last sentence instead. No arcane-mcp release drives Arcane 2.x, so for a 2.x instance the way out is to upgrade it to Arcane 3 (Arcane v3 refuses a database older than v2.17.1's, so upgrade an older 2.x to v2.17.1 first). An instance whose version is unknown gets no such hint.
- Over HTTP, `/readyz?format=json` shows `catalogVersion` and `versionMatch`, never the exact version, which only the log has (per instance with several; see [Health, readiness and shutdown](/arcane-mcp/operations/http-deployment/#health-readiness-and-shutdown)). When asked, the version is read again after 10 minutes, so an upgraded Arcane shows without a restart.
- A version that cannot be read (Arcane down at startup, a proxy that blocks the route) stays unknown: `versionMatch` is `null`, the failure is logged only at `ARCANE_MCP_LOG_LEVEL=debug`, and the server works as before.
- On stdio the version is read once at startup, and again, when it is older than 10 minutes, before a call to an action newer than the oldest release the catalog's history covers. A session that ends within milliseconds of starting stops the startup read, so it may not log the warning at all.

## An action needs a newer Arcane

```text
action "project.job_run" is not available: project.job_run exists since Arcane v3.1.1, and instance "prod" runs v3.0.1. Nothing was sent to Arcane. Upgrade Arcane to use it.
```

The catalog records the first Arcane release that served each action, from Arcane v3.0.0 onwards (the history started over with Arcane 3, since every route moved). An action that appeared after v3.0.0 carries that release: `find` results and `arcane://tools/{id}` show it as `since`, and the [tool reference](/arcane-mcp/reference/tools/) as **Since**. Before calling such an action, the server compares it with the version it read from the instance (the same read as the warning above). On a release known to be older, the call is refused before anything is sent to Arcane and before a destructive call is put to you for confirmation, in the same words on every surface; the audit log records `reason=older_arcane`. Upgrade Arcane, or call another instance.

- Before refusing, the server reads the version again if the one it holds is more than 30 seconds old, so after an upgrade a call is refused for at most about 30 seconds more; restarting the server clears it at once. Other version reads are kept for 10 minutes (the warning above, `/readyz`).

- An unknown version is never a refusal: a version that could not be read, a development build (`next`, a commit) or a prerelease. The call goes to Arcane, and if Arcane answers `404` or `405` the error ends with the same sentence as a hint: `Hint: project.job_run exists since Arcane v3.1.1, and this Arcane runs next, which names no release. If it is older, the route does not exist there.`
- Actions present in v3.0.0 are never checked, whatever the instance runs; the history starts there.
- Only whether an action exists is checked. A parameter or field newer than the instance still reaches Arcane, which answers with its own error.
- Each instance is judged by its own version, so with several instances a call can be refused on one and run on another.

## Destructive calls that do not run

Without `confirm: true`, on a client without elicitation, with `ARCANE_MCP_ELICITATION=off`, or in safe mode:

```text
volume.delete is destructive (Remove a volume). Nothing was done. Repeat the call with confirm: true once the user has approved it.
```

The model is expected to ask you and repeat the call with `confirm: true`. On a client with elicitation, the same refusal comes with a note when asking failed: `The user was asked to confirm it but did not answer within 5m0s.` (`ARCANE_MCP_ELICITATION_TIMEOUT`) or `Asking the user to confirm it failed, so it was not run.` The second one also appears on stateless HTTP when the answer reaches a server process other than the one that asked, and the server acts with a login or a static key that Arcane did not generate (`arcane generate apikey` makes one that works across replicas; see [Stateful or stateless](/arcane-mcp/operations/http-deployment/#stateful-or-stateless)).

When you answered the question:

```text
The user declined to run volume.delete (Remove a volume) when asked to confirm it. Nothing was done. Do not retry it unless the user asks again.
```

```text
The user dismissed the confirmation of volume.delete (Remove a volume) without answering. Nothing was done. Ask the user before trying again.
```

These are not errors: nothing ran because you said no. See [Confirmation of destructive actions](/arcane-mcp/safety/#confirmation-of-destructive-actions).

## An action is missing

An action that read-only mode or an exclusion withholds is answered with the reason on the `dynamic` and `meta` surfaces, whatever name the call used for it:

```text
action "image.prune" is not available: the server runs in read-only mode (ARCANE_MCP_READ_ONLY)
```

```text
action "image.prune" is not available: excluded by the server configuration (ARCANE_MCP_EXCLUDE_TOOLS)
```

- On `individual`, a withheld action has no tool, so the client gets an unknown-tool error and the server writes no audit record.
- The audit record of a withheld call carries `reason=read_only` or `reason=excluded` and the action, so the log tells you which setting removed it.
- A name that matches no action gets suggestions: `unknown action "volumes.prune". Did you mean: volume.prune, image.prune, …? Use arcane_find_action to search.` On `meta`, `unknown volume action "prunex". Valid actions: …`, listing what the server serves in that domain.

If an action you expect is missing, check `ARCANE_MCP_READ_ONLY` and `ARCANE_MCP_EXCLUDE_TOOLS` where the server runs. Some calls that read as checks change something in Arcane and disappear in read-only mode: `image_update.check_ref` and `updater.project_check` store results, and `environment.test` is a `POST`.

## A change was reported but nothing happened

In safe mode, a call that would change something answers with a preview and sends nothing. The preview is an error result, so a client that shows errors shows it as one, but a model may still report the change as done:

```text
## Safe mode preview: Run container lifecycle action (container.lifecycle)

**NOT EXECUTED.** Safe mode is on (ARCANE_MCP_SAFE_MODE or --safe-mode): this mutating action was not sent to Arcane. Nothing changed.

- **Request**: `POST /api/agents/0/containers/web`
- **Query**: `action=restart`
- **Destructive**: no
```

**NOT EXECUTED** is the tell, and the audit record says `outcome=previewed`. Turn safe mode off when you want changes to happen: restart the server with `ARCANE_MCP_SAFE_MODE` unset or `false` and without `--safe-mode`, whichever of the two turned it on (a flag wins over the variable).

## A long call is cut off

```text
image.pull did not finish within the action deadline (30m0s, ARCANE_MCP_ACTION_TIMEOUT). It was cancelled. Arcane may still complete work it had already started: check its state before retrying. Cause: …
```

Large pulls, builds or deployments can run longer than `ARCANE_MCP_ACTION_TIMEOUT`; raise it. A single ordinary request is bounded by `ARCANE_MCP_TIMEOUT` (`60s`) instead, fails with `context deadline exceeded`, and is logged with `reason=request_timeout`. A reverse proxy in front of an HTTP server may have a shorter timeout of its own: nginx cuts a response that sends nothing for 60 seconds unless `proxy_read_timeout` is raised (see [Behind a reverse proxy](/arcane-mcp/operations/http-deployment/#behind-a-reverse-proxy)).

## A field is null, with an Output schema note

```text
**Output schema:** 1 part(s) of Arcane's answer do not match this tool's output schema, so structuredContent carries null there. Arcane's original values, by JSON Pointer:
```

The call worked. Every tool declares an [output schema](/arcane-mcp/reference/output-schemas/), and a part of Arcane's answer that does not fit it (most often a field a newer or older Arcane sends with another type) is sent as `null` in `structuredContent`, so that a client which checks results does not reject the call. The note lists each such part by JSON Pointer with Arcane's own value, and the server logs a warning naming the action. If it happens on the Arcane release the catalog targets, please report it: the schema needs widening.

A client that mishandles output schemas (refuses the tool list, or reads every result as a failure) works with `ARCANE_MCP_OUTPUT_SCHEMAS=off`: no tool declares one, `arcane_find_action` included, and results are sent as Arcane sent them.

## HTTP refusals

Over Streamable HTTP, the transport refuses some requests before any tool runs. Every refusal is a JSON-RPC error whose code is the HTTP status times −100 (`401` → `-40100`), with `"id": null` when it was made before the body was read:

```json
{"jsonrpc":"2.0","id":null,"error":{"code":-40100,"message":"unauthorized: send the server's token as Authorization: Bearer <ARCANE_MCP_HTTP_TOKEN>"}}
```

| Status | Message (beginning) | Cause and fix |
| --- | --- | --- |
| `401` | `unauthorized: send the server's token as Authorization: Bearer <ARCANE_MCP_HTTP_TOKEN>` | Token mode: the `Authorization` header is missing or the token is wrong |
| `401` | `unauthorized: send your Arcane API key as Authorization: Bearer <key> (this server runs ARCANE_MCP_HTTP_AUTH=apikey)` | `apikey` mode: no Bearer token |
| `401` | `unauthorized: Arcane does not accept this API key` | `apikey` mode: Arcane refused the key (or it is an environment access token, which is no user's key) |
| `400` | `two different credentials: this server (ARCANE_MCP_HTTP_AUTH=apikey) takes the Arcane API key from Authorization: Bearer, so drop X-Arcane-API-Key` | `apikey` mode with a different key in `X-Arcane-API-Key`; drop the header |
| `400` | `no Arcane credential: send your Arcane API key in the X-Arcane-API-Key header` | Token mode with no operator credentials for this instance and no key from the client |
| `400` | `this server serves several Arcane instances: name one in the X-Arcane-URL header (its name, or its URL as configured)` | Several instances and no `X-Arcane-URL`; `send one X-Arcane-URL header` when it was repeated |
| `400` | `Accept must contain both 'application/json' and 'text/event-stream'` | A hand-made request (curl) without the headers Streamable HTTP requires |
| `403` | `X-Arcane-URL names an Arcane instance this server does not serve` | The instance is not in `ARCANE_URL`; names are case-sensitive. In `apikey` mode it also counts as a failed authentication |
| `403` | `request refused: the Host is not allowed by this server (see ARCANE_MCP_HTTP_ALLOWED_HOSTS)` | The `Host` the client (or the proxy) sends is not in the list; add it, or make the proxy pass the client's `Host` |
| `403` | `Forbidden: invalid Host header "<host>"` | A loopback listener without `ARCANE_MCP_HTTP_ALLOWED_HOSTS` reached with a non-loopback name (a proxy forwarding the public name, or a container name); set the list |
| `403` | `cross-origin request refused: the Origin is not trusted by this server (see ARCANE_MCP_HTTP_TRUSTED_ORIGINS)` | A browser-based client on another origin; add its origin to the list |
| `403` | `this session was opened with another Arcane API key: …` | The client changed keys (or instance) mid-session; send the same one, or initialize a new session |
| `404` | `session not found` (plain text) | The session expired (`ARCANE_MCP_HTTP_SESSION_IDLE_TIMEOUT`), the server restarted, or a load balancer sent the request to another replica; clients initialize again on their own |
| `405` | `method not allowed: this server runs stateless Streamable HTTP …` | Stateless mode serves only POST; the client tried to open an event stream or delete a session |
| `400` | `Invalid Request: a message nests JSON deeper than 100 levels` | A message in the body nests objects and arrays past 100 levels (JSON-RPC code `-40000`); no client this server knows sends one, so look for a value built by mistake, such as a structure that contains itself |
| `413` | `request body exceeds 16777216 bytes` | A body over `ARCANE_MCP_HTTP_MAX_BODY_BYTES`. A proxy may refuse smaller bodies first (nginx: `client_max_body_size`) |
| `429` | `too many failed authentications from this address or its IPv6 /48 (ARCANE_MCP_HTTP_AUTH_MAX_FAILURES), retry after the time in Retry-After` | Too many wrong tokens or keys from one address, or `ARCANE_MCP_HTTP_AUTH_NETWORK_FACTOR` (10) times that many refused credentials across the `/64`s of one IPv6 `/48` (`0` turns that limit off). Behind a proxy, every client shares the proxy's address unless `ARCANE_MCP_HTTP_TRUSTED_PROXIES` is set |
| `429` | `rate limit: too many requests with this Arcane API key (ARCANE_MCP_HTTP_RATE_LIMIT_RPS), retry after the time in Retry-After` | The key's rate limit; wait for `Retry-After` |
| `429` | `Too many requests for the server card from this address (ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_RPS). Retry later.` | One address asked for `/server-card` or `/mcp/server-card` faster than its bucket allows; wait for `Retry-After`, or cache the card (it has an `ETag`) |
| `503` | `too many requests in flight …`, `too many sessions are open …`, `too many Arcane API keys are in use at once …` | A cap is full (`ARCANE_MCP_HTTP_MAX_CONCURRENT_REQUESTS`, `_MAX_SESSIONS`, `_MAX_API_KEYS`); retry after `Retry-After` or raise the cap |
| `503` | `could not check the API key with Arcane, retry later` | `apikey` mode: Arcane did not answer the key check clearly (unreachable, or something in front of it answered); `too many API keys are being checked at once, retry later` when 16 checks are already running |
| `400` | `this server serves your own Arcane: send its base URL in the X-Arcane-URL header …` | [Endpoint mode](/arcane-mcp/configuration/#endpoint-mode) (no `ARCANE_URL`): the client sent no `X-Arcane-URL`. `X-Arcane-URL must be the http or https base URL of your Arcane …` when it is not one (credentials, query or fragment included) |
| `401` | `unauthorized: send your Arcane API key in the X-Arcane-API-Key header (or as Authorization: Bearer <key>) …` | Endpoint mode: no key. `Arcane does not accept this API key` when the client's Arcane refused it (counted) |
| `403` | `X-Arcane-URL names an address this server does not connect to` | Endpoint mode: the URL is, or resolves to, an address `ARCANE_MCP_HTTP_ARCANE_NETWORKS` does not allow (`public` by default, so a homelab Arcane needs its range listed), or a cloud metadata or link-local address, which is never allowed. Counted as a failed authentication |
| `503` | `could not check the API key with the Arcane at X-Arcane-URL, retry later` | Endpoint mode: nothing at that URL answered `GET /api/auth/me` as Arcane does (wrong URL, Arcane down, a page in front of it). Counted as a failed authentication, so a client cannot map a network with it |
| `429` | `this address already uses as many Arcane API keys at once as this server allows (ARCANE_MCP_HTTP_MAX_API_KEYS_PER_CLIENT) …` | Endpoint mode: the client's address holds that many keys' servers in use (sessions open on them); end a session, or raise the setting for clients that share an address |
| `429` | `too many API key checks from this address at once, retry later` | Endpoint mode: two key checks from the address are already in flight; wait and retry |

Refusals are logged at `warn` (`HTTP request refused: Host not allowed`, `… cross-origin`, `… an Arcane instance this server does not serve`, `… could not check the API key with Arcane`) and failed authentications at `info` with the client address (`HTTP request refused: failed authentication addr=… reason=…`), so the server's log tells you which guard answered and whom it charged. If every failure shows the proxy's address, set `ARCANE_MCP_HTTP_TRUSTED_PROXIES`.

## TLS on the listener

- **Clients cannot connect, and the log shows `TLS handshake failed`.** The `error` field says why: `client sent an HTTP request to an HTTPS server` means the client uses `http://`; errors such as `remote error: tls: bad certificate` or `local error: tls: bad record MAC` usually mean the client does not trust the certificate (a self-signed one, or a chain without its intermediate). These warnings are throttled to one a minute with `suppressed=<n>` counting the ones left out, plus a `TLS handshakes failed and were not logged` line at the end of a burst; set `ARCANE_MCP_LOG_LEVEL=debug` to see each one.
- **A renewed certificate is not served.** The server picks up new files at the next handshake (checked at most once a second) and logs `reloaded the TLS certificate`. `the TLS certificate on disk cannot be loaded, so serving the previous one` means the new pair does not load yet (half written, key and certificate from different renewals); it is logged once per state of the files. In a container, mount the directory rather than the two files, or the container keeps seeing the old ones.

## Unix socket

- `serve HTTP: "<path>" exists and is not a socket, refusing to replace it`: a regular file or directory is at `ARCANE_MCP_HTTP_ADDR`. Choose another path or remove it.
- `serve HTTP: unix socket "<path>" is already served by another process`: another arcane-mcp (or something else) answers on it. A socket left by a crashed run, which nobody answers on, is replaced with a warning (`removed a stale unix socket left by an earlier run`).
- **The proxy gets `permission denied` (nginx: `connect() to unix:… failed (13: Permission denied)`).** The socket has `ARCANE_MCP_HTTP_SOCKET_MODE` (`0660`) and belongs to the server's user and group: run the server with a group the proxy is in, and make sure the proxy can enter the socket's directory.
- **Every client shares one auth-failure budget.** A socket connection has no client address, so failures are charged to `unix` unless `ARCANE_MCP_HTTP_TRUSTED_PROXIES` contains `unix` and the proxy fills `ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER`.

## Health checks

`arcane-mcp --probe` (the image's `HEALTHCHECK`) prints what it found and exits `0` healthy, `1` unhealthy, `2` on a usage error:

- `arcane-mcp --probe: unhealthy: …`: nothing answered at the configured address within 3 seconds (`--timeout`), or it answered with another status. The probe reads `ARCANE_MCP_HTTP_ADDR` and `ARCANE_MCP_HTTP_TLS_CERT` from the same environment and dotenv files as the server (`--env-file` after `--probe` if the server was given one); if you changed them with flags on the server's command line, pass the same flags after `--probe`.
- `the server listens on port 0, chosen by the kernel: …`: pass the port the server logged, as `--http 127.0.0.1:<port>`.
- `arcane-mcp --probe: stdio mode (ARCANE_MCP_HTTP_ADDR is not set): …`: a stdio container has no listener and probes healthy while it runs.
- `/readyz` (`--probe --ready`) failing while `/healthz` succeeds means the server is up but cannot reach Arcane, or is draining; liveness stays healthy so the container is not restarted for Arcane's sake. An Arcane version that differs from the catalog's never makes `/readyz` fail: see [Arcane's version differs from the catalog's](#arcanes-version-differs-from-the-catalogs).

## stdio problems

- **A malformed line does not end the session.** It is answered with a JSON-RPC error (`-32700 Parse error`, or `-32600 Invalid Request: …`, for example for a line over 16 MiB) and the next line is read as usual.
- **Closing stdin does not lose answers.** The server answers every request already sent before it exits with status 0, so `printf '…' | arcane-mcp` gets the answer of a running tool call too. The wait is bounded by `ARCANE_MCP_ACTION_TIMEOUT`; a destructive call waiting for an elicitation answer the departed client can no longer give ends after `ARCANE_MCP_ELICITATION_TIMEOUT` with the `confirm: true` refusal. A signal still ends the process within 2 seconds.
- **Standard output is the protocol.** Nothing else may write to it; a wrapper script that prints to stdout breaks the session. The server's own logs go to stderr.
- **The Docker form hangs or exits at once.** See [Client setup](/arcane-mcp/install/clients/#when-something-does-not-work): keep `-i`, never add `-t` or `-d`.

## Logs

- **Where:** standard error only. For a stdio server that is the client's MCP log (not the chat); for a container, `docker logs`.
- **How much:** `ARCANE_MCP_LOG_LEVEL` (or `--log-level`): `debug`, `info` (default), `warn` or `error`. `debug` adds detail such as failed completion lookups, each failed TLS handshake and HTTP servers reclaimed from the pool.
- **The audit log:** one `msg="tool call"` record per call at `info` (`ARCANE_MCP_AUDIT_LOG`), with the outcome and reason, which shows whether a call was refused (`reason=needs_confirmation`, `unknown_action`, `invalid_args`, `read_only`, `excluded`), declined, previewed or failed (`status=404`, `reason=action_deadline`). A level above `info` hides it. See [Logs and audit trail](/arcane-mcp/safety/#logs-and-audit-trail).

```text
level=INFO msg="tool call" surface=dynamic tool=arcane_execute_action action=volume.delete outcome=refused reason=needs_confirmation duration=246µs
level=INFO msg="tool call" surface=dynamic tool=arcane_execute_action action=image.prune outcome=refused reason=excluded duration=26µs
level=INFO msg="tool call" surface=dynamic tool=arcane_execute_action action=container.list outcome=error duration=524ms status=404
```

When reporting a problem, include `arcane-mcp --version`, the Arcane version, the transport, the client, the error text and the matching log lines (they contain no argument values or keys).
