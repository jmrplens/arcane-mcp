# HTTP mode

How the Streamable HTTP transport is put together, which layer owns which
guard, and what a change to it has to keep. It is for contributors; the
operator's view (settings, recipes, error messages) is on the site:
[Configuration](https://docs.jmrp.io/arcane-mcp/configuration/#http-mode),
[HTTP deployment](https://docs.jmrp.io/arcane-mcp/operations/http-deployment/),
[Security](https://docs.jmrp.io/arcane-mcp/operations/security/) and
[Troubleshooting](https://docs.jmrp.io/arcane-mcp/operations/troubleshooting/#http-refusals).
The decisions behind it are D21 (hardening), D23 (stateless), D24 (auth
modes, budget, rate limit), D28 (several instances), D32 (TLS, socket,
probe, drain) and D56 (endpoint mode) in [`docs/decisions.md`](decisions.md).

File references are to `main`; functions are named so that a moved line
does not break them.

## The process

`cmd/arcane-mcp/main.go` `serveHTTP` builds everything once per process:

1. `tlsConfigFor` (`tls.go`): the certificate reloader, or nil without TLS.
   Then `checkPlaintextListener` (`plaintext.go`, D52), before anything is
   built or bound: a TCP listener other machines can reach (a wildcard bind,
   a routable address, a name that resolves off loopback) without TLS warns,
   is logged at INFO with `ARCANE_MCP_HTTP_ALLOW_PLAINTEXT=true`, or stops the
   server with `=false` (the hardened mode). TLS, loopback (`listenerIsHostLocal`,
   which resolves a name) and a unix socket say nothing. The authentication
   mode plays no part, as in gitlab-mcp-server.
2. `httpHandler`: the mux below, the MCP endpoint and the auth gate.
3. `newHTTPServer`: `ReadHeaderTimeout` 10 s, `ReadTimeout` 2 min (the whole
   request; it does not end an answer once the body is read),
   `IdleTimeout` 2 min, `MaxHeaderBytes` 64 KiB, **no `WriteTimeout`** (it
   would cut a session's event stream), and `ErrorLog` = `newServerErrorLog`
   (`serverlog.go`).
4. `listenHTTP` (`listen.go`): TCP, or a unix socket when
   `config.IsUnixSocket` says so.
5. `warnExposure`: without a token, one line saying that anyone who reaches
   the address can use the server, which adds the DNS-rebinding risk off
   loopback without `ARCANE_MCP_HTTP_ALLOWED_HOSTS`. It is about access only;
   the clear text is step 1's line, so the two never repeat each other.
6. On `SIGTERM` or `SIGINT` (`signal.NotifyContext` in `main`): `drain` (optional), then `srv.Shutdown` with 10 s;
   `endStreamsOn` cancels every GET (standalone event streams) when shutdown
   starts, so one connected client cannot hold it for the full timeout.

The mux (`httpHandler`) has these routes and nothing else (any other path is
net/http's plain `404`):

| Path | Handler | Guards |
| --- | --- | --- |
| `/healthz` | `healthHandler` (`health.go`) | none |
| `/readyz` | `newReadinessSet` (`ready.go`) | none |
| `/mcp` | `ProtectHost` → `ProtectOrigin` → `AuthGate` → `HTTPHandler` | all of the below |
| `/server-card`, `/mcp/server-card` | `ProtectHost` → `wiring.NewServerCardHandler` (`card.go`), built by `serverCardHandler` (`cmd/arcane-mcp/card.go`); absent with `ARCANE_MCP_HTTP_SERVER_CARD=off` | Host list, then the per-address bucket; no credential, no origin check (the card is public, `Access-Control-Allow-Origin: *`) |

### The server card

The SEP-2127 document (D50 in `docs/decisions.md`): identity (server.json's,
pinned by `TestServerCard_AgreesWithServerJSON`), one `streamable-http`
remote `{baseUrl}/mcp` (a template: the server cannot know the address
clients use), the protocol revisions the SDK's transport serves
(`servedProtocolVersions`, so `ARCANE_MCP_HTTP_STATELESS` changes it), and
the headers the authentication mode needs, never a value. It tells an unauthenticated reader nothing `/mcp` would not: behind a token (which `/mcp` asks for before anything else) `X-Arcane-API-Key` and `X-Arcane-URL` are listed as optional whatever the server's own credential and instance count (`TestServerCard_TokenHidesTheServerCredential`). No primitives or
capabilities (the extension leaves them to the live listing), nothing about
Arcane (D42). Built once at startup, which is enough: everything in it (the build version, the auth mode, the token's presence, the instance count, stateless or not) changes only with a restart, and the ETag changes with it; `http.ServeContent` answers
`If-None-Match` (`304`), `HEAD` and ranges; the ETag is SHA-256 of the
bytes, so replicas agree. Every request to the two paths, preflights and
`304`s included, first spends a token of its client address's bucket
(`keyRates` keyed by `clientAddr.of`, the auth budget's address with the
trusted-proxy rules): `429`, `Retry-After`, `-42900` through `Refuse` (no
body is read). Methods other than `GET`, `HEAD` and `OPTIONS` get `405`
through `Refuse`.

## The request path to `/mcp`

Outermost first. Every layer before `HTTPHandler` refuses **without reading
the body** (D21); see [Refusals](#refusals).

| # | Layer | Where | Refuses with |
| --- | --- | --- | --- |
| 1 | Host list | `wiring.ProtectHost` (`internal/wiring/origin.go`), only when `ARCANE_MCP_HTTP_ALLOWED_HOSTS` is set | `403` |
| 2 | Cross-origin | `wiring.ProtectOrigin` (`origin.go`): `http.CrossOriginProtection` plus the trusted origins; answers CORS preflights of trusted origins itself (`204`) | `403` |
| 3 | Authentication | `wiring.AuthGate.ServeHTTP` (`authmode.go`), see below | `401`, `400`, `403`, `429`, `503` |
| 4 | Transport | `HTTPHandler.ServeHTTP` (`http.go`) → `serveStateful` or `serveStateless` | `400`, `403`, `405`, `500`, `503` |
| 5 | Rate limit | `HTTPHandler.allowRate` (`ratelimit.go`), inside step 4, after the key's server is found | `429`, `400` |
| 4–6 | JSON depth | `limitDepth` (`httpdepth.go`) wraps every POST body when `HTTPHandler.ServeHTTP` starts (after the gate, reading nothing); whoever reads the body first (`peekRequests` in step 5, else the SDK) feeds the shared counter of `jsondepth.go` (the stdio filter's), and the read that passes `MaxJSONDepth` (100 per message; a batch's array adds one) fails. `allowRate` and `serveSDK` then answer `refuseTooDeep` instead of their own error | `400` (`-40000`) |
| 6 | SDK | `mcp.StreamableHTTPHandler` through `HTTPHandler.serveSDK`, its plain-text refusals rewritten by `rpcErrorWriter` (`rpcerror.go`) | `400`, `403`, `404`, `405`, `409`, `413`, `415`, `500` |

### Step 3: the gate

`AuthGate.ServeHTTP`:

- **Token mode without `ARCANE_MCP_HTTP_TOKEN`** (`g.open`): passes a request
  without `X-Arcane-API-Key`, or with the instance's configured key
  (`AuthOptions.ConfiguredKey`), or for an instance the endpoint refuses
  anyway. Another client key is checked like an `apikey` Bearer before
  anything is built for it (`serveOpenToken`, D56: otherwise any string
  filled the server pool): the accepted cache, `refuseBlocked`, `check`
  (`401` charged, `503` when Arcane cannot say, not charged). An
  environment access token (`/api/auth/me` answers `500 Failed to get user
  information`: `errNoUserBehindTheKey` in main.go) passes here, as it
  worked before, and stays refused in `apikey` and endpoint mode. `probeOpen`
  is off without a `Verify` func, a `ConfiguredKey` func or a positive
  cache TTL, as in a `Config` built in code.
- **Token mode with a token**: `refuseBlocked` (a spent budget gets `429`
  before the credential is looked at) → constant-time compare of the Bearer
  → `401` with `WWW-Authenticate: Bearer`; a wrong token (any
  `Authorization` header at all) is charged by `fail`, a missing one is not.
- **`apikey` mode** (`serveAPIKey`): no Bearer → `401` (not charged); an
  `X-Arcane-API-Key` different from the Bearer → `400`; then
  `resolveInstance` (the gate resolves the instance itself, because the
  instance decides which Arcane checks the key; an **unlisted** instance is
  charged, a missing or repeated one is not); then, unless the key is
  already in the accepted cache (`isAccepted`, which passes even a blocked
  address), `refuseBlocked` and `check` (`GET /api/auth/me` through the
  `Verify` func built by `keyVerifier` in main.go; one shared check per key,
  at most 16 at once, 10 s each, a Bearer over 512 bytes refused without
  asking). The accepted key travels on to `HTTPHandler` in the request
  context (`callerKey`), so the handler never reads `X-Arcane-API-Key` in
  this mode.
- **Endpoint mode** (`AuthOptions.Endpoint`, D56: HTTP without `ARCANE_URL`;
  config sets the mode to `apikey`): as `apikey` mode, with the key taken
  from the Bearer or from `X-Arcane-API-Key` (`apiKeyOf`; the same if both,
  else `400`; neither `401`) and the instance from `X-Arcane-URL` through
  `HTTPHandler.clientInstance` (missing or malformed `400`, not charged; a
  host spelled as an address the network list refuses `403`, charged). A
  check is charged to the budget **when it starts** (`charge`), accepted or
  not, runs for at most `AuthOptions.VerifyTimeout` (3 s in endpoint mode)
  and an address has at most `maxChecksPerAddress` (2) in flight (`429`
  past that, `takeCheck`), so a tarpit cannot hold the 16 shared slots. A
  check that neither accepts nor refuses the key answers `403` for a
  destination the dialer refused (`arcane.ErrDestinationRefused`), `503` for
  anything else (`refuseEndpointCheck`). The gate hands the client address
  on in the request context (`callerAddr`).

The client address the budget charges is `clientAddr.of` (`clientip.go`):
the socket peer (IPv6 by `/64`, `budgetKey`), or the trusted proxy header
read from the right skipping trusted hops when the peer is in
`ARCANE_MCP_HTTP_TRUSTED_PROXIES`; `unix` for a socket peer unless the list
contains `unix`. `refuseBlocked` also refuses every `/64` of an IPv6 `/48`
that `fail` has charged `ARCANE_MCP_HTTP_AUTH_NETWORK_FACTOR` (10;
`authBudget.factor`, `0` turns the aggregate off) times
`ARCANE_MCP_HTTP_AUTH_MAX_FAILURES` within the window, across all of its
`/64`s (`failNetwork`; every caller of `fail` refuses a credential the
request carried, or in `apikey` mode carries a key for an unlisted
instance that is never checked, so a missing one never counts). Config
refuses at startup the trusted-proxy lists that do not suit the listener
(`validateTrustedProxies`): addresses without `unix` on a socket, `unix` on
TCP.

### Step 4: the transport

**Stateful** (`serveStateful`), in this order:

1. `instance` (`X-Arcane-URL`): `400` missing or repeated with several
   instances, `403` unlisted (already done by the gate in `apikey` mode;
   repeated here, harmlessly). In endpoint mode, `clientInstance`: the
   canonical URL (`arcane.CanonicalURL`: scheme and host lowercased, default
   port, trailing slashes and a final `/api` dropped, no userinfo, query,
   fragment or dot segment, at most 2048 bytes) is the instance's name and
   URL, so everything below keyed by instance name is keyed by it.
2. A concurrency slot for POST and DELETE (`takeSlot`; GET event streams do
   not take one): `503` when `ARCANE_MCP_HTTP_MAX_CONCURRENT_REQUESTS` are in
   flight. Never queued.
3. `keyOf`: the pool key (instance and Arcane key, `poolKey`) and its
   SHA-256 ID. In `apikey` mode the gate's Bearer; otherwise
   `X-Arcane-API-Key`, else the instance's configured key; a request with
   neither a key nor the instance's login has no credential.
4. With `Mcp-Session-Id`: a session owned by another key ID → `403` (the
   session is bound to the key and the instance that opened it); an unknown
   session is left to the SDK, which answers its plain `404`.
5. Without a session, on POST: no credential → `400`;
   `reserveSession` → `503` at `ARCANE_MCP_HTTP_MAX_SESSIONS`; `acquire`
   the key's server → `503` when every server is in use at
   `ARCANE_MCP_HTTP_MAX_API_KEYS`, `500` when it cannot be built.
6. `allowRate` (step 5 of the table).
7. `serveSDK`. For a request that opens a session, the `onHeader` hook
   claims the new session ID for this key **before** the answer naming it
   is sent (`pool.claim`), and `pool.track` records it afterwards.

**Stateless** (`serveStateless`, `ARCANE_MCP_HTTP_STATELESS`): anything but
POST → `405` with `Allow: POST` (no body read, no slot taken); then the slot,
the instance, `keyOf`, no credential → `400`, `acquire`, `allowRate`, the
SDK. No session map, no owners: every POST resolves its credential afresh;
a stray `Mcp-Session-Id` is ignored. `PropagateRequestCancellation` is on
in stateless mode only, so a 2026-07-28 call whose client left is cancelled.

### Inside the server

`wiring.NewServer` (`server.go`) builds one `mcp.Server` per pooled key
with its method middleware in one `AddReceivingMiddleware` call
(`receivingMiddleware`): `recoverPanics` (`recover.go`), then `withoutIcons`
when `ARCANE_MCP_ICONS=off`, then `withProgress`. A second call would wrap
the first, so everything goes in that one call and `recoverPanics` is the
outermost in every configuration. Every tool it registers carries its
output schema (D59), which the SDK checks once per tool when it is added:
on the individual surface that is most of the cost of building a server
for a new key, and `ARCANE_MCP_OUTPUT_SCHEMAS=off` removes it. A panic in
a handler answers the call (a tool error for `tools/call`, `-32603`
otherwise) instead of ending the process for every user. From there the
path is the same as on stdio (`toolutil.Dispatch`, see
[architecture.md](architecture.md#execution)).

## Refusals

Every refusal is a JSON-RPC error body (`writeRPCError` in `rpcerror.go`)
with `Content-Type: application/json`, `Cache-Control: no-store` and
`X-Content-Type-Options: nosniff`. The code is **the HTTP status × −100**
(`transportCode`: `401` → `-40100`, `429` → `-42900`, `503` → `-50300`),
outside the range JSON-RPC and MCP reserve, except where the message itself
is at fault: `-32700`, `-32600`, `-32601` (`sdkErrorCode`). One refusal of
our own is such an exception: `allowRate` answers a body that starts a batch
but is not one with `400` and `-32700`, `"id": null`
(`writeRPCError(..., codeParseError, ...)`), because the SDK would refuse it
as a parse error too.

| Helper | Reads the body | Used by |
| --- | --- | --- |
| `Refuse` | **Never**. `"id": null`; sets `Connection: close` when a body was announced so net/http does not drain it | Host, Origin, every gate refusal, the instance refusals, the stateless `405` |
| `RefuseWithID` | At most `maxIDProbeBytes` (4 KiB) for at most `probeTimeout` (1 s), to answer with the request's `id`; `Connection: close` when it did not read the body whole | Everything after authentication: busy `503`s, no credential `400`, session `403`, build `500`, rate limit `429` |
| `rpcErrorWriter.finish` | What the SDK already read, captured by `bodyCapture` (4 KiB); when the SDK refused before reading the body to its end, `bodyCapture.complete` reads up to 4 KiB more for up to 1 s | The SDK's plain-text refusals, rewritten with the same status |
| `refuseTooDeep` | Nothing more: the body was read up to the level that passed the bound, of which the first 4 KiB are kept to recover a leading `"id"` (`leadingID`); `Connection: close` | A body nested past `MaxJSONDepth` |
| `allowRate` → `peekRequests` | The start of **every** POST to a key with a rate limit (put back for the SDK): a single message is classified from its first 4 KiB; a body starting with `[` (a batch) is read **whole**, up to `ARCANE_MCP_HTTP_MAX_BODY_BYTES` | The rate limit, after authentication and the pool |

Rules that follow:

- **Nothing a client sends before it is authenticated is read.** A new
  refusal in front of `AuthGate`, or inside it, uses `Refuse`.
- **A refusal for lack of room is `503` with `Retry-After`** (`refuseBusy`,
  5 s), made at once: no layer queues a request.
- **The SDK's `404` for an unknown session stays plain text**: the go-sdk
  client recognises a lost session only by a `404` whose body is not a
  JSON-RPC error, and starts a new one. `rpcErrorWriter.WriteHeader`
  leaves every `404` alone.
- **SDK refusals that reach a client** (all rewritten except the `404`): the
  loopback Host check `Forbidden: invalid Host header` (`403`; turned off
  with `DisableLocalhostProtection` when `ARCANE_MCP_HTTP_ALLOWED_HOSTS` is
  set, so the list decides), the `Accept` and `Content-Type` checks (`400`,
  `415`), the body cap `request body exceeds N bytes` (`413`), malformed
  JSON-RPC (`400` with `-32700` or `-32600`), an unsupported protocol
  revision (`400`), and a GET or DELETE without `Mcp-Session-Id` (`400`).

The guards before `HTTPHandler` log refusals at `warn` (`HTTP request
refused: Host not allowed`, `… cross-origin`, `… an Arcane instance this
server does not serve`); failed authentications are logged at `info` with
the address and reason (`AuthGate.fail`), and the moment an address spends
its budget, or a `/48` is blocked, at `warn`.

## What is per key, per address and per process

| State | Scope | Bound | Where |
| --- | --- | --- | --- |
| `mcp.Server` and Arcane client | per pool key (instance + Arcane key; the key alone on an unnamed instance) | `ARCANE_MCP_HTTP_MAX_API_KEYS`; reclaimed only when it has no session and no call (`unusedLocked`), after `ARCANE_MCP_HTTP_API_KEY_IDLE_TIMEOUT` or for room (LRU) | `serverPool` (`httppool.go`) |
| Session owner | per session → key ID | `ARCANE_MCP_HTTP_MAX_SESSIONS` over all keys; idle sessions closed by the SDK after `ARCANE_MCP_HTTP_SESSION_IDLE_TIMEOUT` | `serverPool.owners` |
| Rate bucket | per pool key ID, **outside the pool** (reclaiming a server must not refill its bucket) | 4096 buckets; a refilled bucket is dropped, the fullest goes first at the cap | `keyRates` (`ratelimit.go`) |
| Accepted keys (`apikey` and endpoint mode, client keys of token mode without a token) | per pool key ID | 4096, `ARCANE_MCP_HTTP_AUTH_CACHE_TTL`; dropped at once when Arcane answers `401` to a call with the key (`forgetOnUnauthorized` in main.go) | `AuthGate.accepted` |
| Auth-failure record | per client address (IPv6 `/64`, or `unix`) | 4096 addresses, then one shared overflow record (never evicted, which would lift a block) | `authBudget` (`authbudget.go`) |
| `/48` aggregate | per IPv6 `/48`: the failures charged across its `/64`s in the window; blocked at `ARCANE_MCP_HTTP_AUTH_NETWORK_FACTOR` (10; `0`: not aggregated) × `ARCANE_MCP_HTTP_AUTH_MAX_FAILURES` | 4096 `/48`s; a further one is not aggregated (fails open: a shared record would block every IPv6 client) | `authBudget.networks` (`authbudget.go`) |
| Server card bucket | per client address (IPv6 `/64`, or `unix`) | 4096 buckets, as `keyRates`; `ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_RPS` and `_BURST` (`0`: none) | `serverCard.rates` (`card.go`) |
| Concurrency slots | per process | `ARCANE_MCP_HTTP_MAX_CONCURRENT_REQUESTS` (POST and DELETE) | `HTTPHandler.slots` |
| Readiness result | per instance; none in endpoint mode (`endpointReadiness`: no configured instance, and an unauthenticated probe must never reach a client's Arcane) | cached 5 s, 3 s per check | `readiness` (`ready.go`) |
| Arcane version | per instance; in endpoint mode per client URL (`clientWatches`, `endpoint.go`), logged at debug | read at startup (endpoint mode: when first needed); kept 10 min (a failed read 30 s), 3 s per read; re-read by `/readyz`'s JSON form and D49's check; endpoint mode keeps at most `ARCANE_MCP_HTTP_MAX_API_KEYS` watches, the least recently used dropped | `versionWatch` (`ready.go`) |
| Audit fingerprint | per key | 12 hex digits of the key's HMAC-SHA-256 under a key drawn per process (D56; `CredentialHash` in gitlab-mcp-server) on every record | `toolutil.KeyFingerprint`, set in `httpHandler` |

Keys are never map keys: everything is indexed by `keyID` (SHA-256).

## Credentials

- **Modes** (`config.HTTPAuthToken`, `config.HTTPAuthAPIKey`; `authMode` in
  main.go). `apikey` refuses at startup `ARCANE_MCP_HTTP_TOKEN`,
  `ARCANE_API_KEY`, `ARCANE_USERNAME` and `ARCANE_PASSWORD`
  (`Config.validateHTTPAuth`): no fallback to a server credential.
- **The login is never lent to a client's key** (`lendsLogin` in main.go,
  D24). A server built for a key other than the
  instance's configured one gets no `ARCANE_USERNAME`/`ARCANE_PASSWORD`;
  neither does any key in `apikey` mode, nor any key with several instances
  over HTTP. `HTTPInstance.HasLogin` follows the same rule, so a keyless
  instance refuses a keyless request with `400` instead of building a server
  with no credential. `lendsLogin` decides on its own because a `Config`
  built in code is not validated.
- **Whose credential a 401 hint names** (`credentialSource` in main.go →
  `toolutil.Deps.Credential` → `unauthorizedHint` in
  `internal/toolutil/dispatch.go`): the client's Bearer in `apikey` mode;
  the client's `X-Arcane-API-Key` in token mode when the key differs from
  the instance's configured one; otherwise the operator's.
- **Redirects**: every Arcane client refuses a redirect to another origin
  (`arcane.SameOriginRedirect`); the `apikey` check follows none at all.

## Endpoint mode (D56)

An HTTP server started without `ARCANE_URL` (`Config.HTTPEndpoint`, set by
`resolveEndpoint` in `internal/config/endpoint.go`) serves anyone who reaches
it, each request naming its own Arcane in `X-Arcane-URL` and bringing its key
(`X-Arcane-API-Key` or the Bearer). Config refuses at startup what would hand a
client's Arcane something of the operator's: `ARCANE_MCP_HTTP_AUTH=token`
named explicitly, `ARCANE_MCP_HTTP_TOKEN`, `ARCANE_API_KEY`, the login,
`ARCANE_SKIP_TLS_VERIFY`, `ARCANE_MCP_INSTANCE` and a `name=id`
environment list (`validateEndpoint`).

- **Destination guard** (`internal/arcane/destination.go`, a port of
  gitlab-mcp-server's ADR-0022): `DestinationPolicy` from
  `ARCANE_MCP_HTTP_ARCANE_NETWORKS` (`public` by default; `private`,
  `loopback`, CIDRs). The cloud metadata addresses (also behind a NAT64
  prefix or IPv4-mapped), link-local, unspecified, multicast and broadcast
  addresses are refused whatever the list says. `Transport()` judges every
  connection in `net.Dialer.ControlContext`, after resolution and per
  address, and uses **no proxy**, so the dialer sees the destination itself.
  One transport serves the key check (`keyVerifier`), every pooled server's
  Arcane client (REST and WebSocket, through `forgetOnUnauthorized`) and the
  version watches, so connection reuse never carries a request past a
  policy it would fail (one policy per process). Redirect hops are dialed
  through the same hook, and `SameOriginRedirect` refuses any other origin.
- **Pinning** (otherwise a name rebound after the check would send the
  client's calls to another host): `keyVerifier` records the address
  that answered `/api/auth/me` (`httptrace` `GotConn`,
  `arcane.ConnectedAddr`) in `pinStore` (`endpoint.go`, per URL and key,
  for the cache TTL, 4096 at most). `NewInstanceServer` builds the server's
  transport with `DestinationPolicy.PinnedTransport` at that address (no
  name resolution, `Host` and TLS by name), so its REST requests, WebSocket
  dials and version reads (`clientWatches.get(canon, addr)`) never follow a
  rebinding (with no pin, see the re-check below). A legitimate address change is picked up when the server is
  reclaimed and rebuilt.
- **Behind a reverse proxy** every per-address limit of this mode (the
  budget, which charges every check; `maxChecksPerAddress`; the pool share
  below) is the proxy's unless `ARCANE_MCP_HTTP_TRUSTED_PROXIES` and
  `_HEADER` name it (`clientAddr.of` falls back to the peer).
  `warnSharedClientAddress` (`endpoint.go`) warns at startup in endpoint
  mode on a loopback listener or a unix socket with no trusted proxy, the
  shape of a proxy on the same machine; the HTTP deployment recipe sets
  both.
- **Re-check without a pin**: the gate checks a key it holds as accepted
  again when its pin is gone (`AuthOptions.Pinned`, `endpointParts.hasPin`),
  through `check` (slots, per-address limit, charge); the pin outlives the
  accepted entry by a check's length. `endpointParts.pinned` never checks:
  a build with no pin is refused, and the client's retry is checked at the
  gate.
- **Per-address pool share**: `serverPool.maxPerOwner`
  (`ARCANE_MCP_HTTP_MAX_API_KEYS_PER_CLIENT`, 10): a server belongs to the
  client address it was built for; past the share, the address's own
  unused server makes room, else `errOwnerFull` → `429`.
- **Identity**: the canonical URL is the instance name in the pool key
  (`canonical URL + NUL + key`, hashed), the session owners, the rate
  buckets, the accepted cache and `Forget`; logs and audit records name only
  its scheme and host (`arcane.URLOrigin`), and `Deps.Instance` too.
- **What a client gets**: a server of its own (as every key), the
  operator's process-wide surface, read-only, safe mode and exclusions, and
  `toolutil.CredentialClientEndpoint` in a 401 hint; a refused destination
  during a call is described as such (`destinationRefusedHint`).
- **Startup**: `logEndpointMode` writes one WARN line (an open endpoint,
  what clients send, the network list, `ARCANE_URL` to serve one Arcane). `/readyz` answers from the process alone. The server
  card lists `X-Arcane-URL` and `X-Arcane-API-Key` as required.

## Probes, drain and shutdown

- `/healthz` answers `200 ok` while the process serves; JSON on
  `?format=json` or an `Accept` of `application/json` alone (`wantsJSON`),
  with `draining` and `configDigest` (`digestedSettings`: settings, never a
  credential, URL or path).
- `/readyz` asks each instance's `GET /api/health` (no credential, no
  redirect): one instance keeps the old `ready` / `not ready: …`; several
  answer `ready`, `degraded` (`200`) or `503` with one `name: …` line each.
  Its JSON form (`wantsJSON`, as for `/healthz`) adds the catalog's version
  (`api.ArcaneVersion`) and, per instance, `versionMatch`: whether the
  version it reports (`versionWatch`: `GET /api/version`, public, read in
  the background at startup; there is no timer: a JSON probe reads it
  again once the cached one is 10 minutes old, or 30 s after a failed
  read) shares the catalog's major.minor. The exact version is never in
  the JSON (`versionState.ArcaneVersion` is `json:"-"`): `/readyz` needs
  no credential, and it would let anyone who reaches the server
  fingerprint the Arcane behind it; the log lines carry it. The version
  never changes the status; a major.minor that differs is logged once per
  instance and version. The plain form never asks for it.
- `markNotReady` turns `/readyz` to `503`: at the start of
  `ARCANE_MCP_HTTP_DRAIN_DELAY`, or at shutdown without one. `/healthz`
  stays `200`.
- `arcane-mcp --probe` (`probe.go`) reads only the listener settings
  (`config.LoadProbeTarget`) and asks `/healthz` or `/readyz`; it is the
  image's `HEALTHCHECK`, so in stdio mode it exits `0`.

## TLS and unix sockets

- **TLS** (`tls.go`): TLS 1.2 floor; `certReloader.GetCertificate` compares
  the files' size and mtime at most once a second (`certCheckEvery`) per
  handshake, with no watcher; a pair that does not load keeps the previous
  certificate and is logged once per state of the files (`reportOnce`).
  `config.validateListener` loads the pair at startup, so a bad pair is a
  configuration error.
- **Handshake log throttling** (`serverlog.go`): net/http logs each failed
  handshake through `ErrorLog`; `serverErrorLog` turns them into one `warn`
  per `handshakeLogEvery` (1 min) with `suppressed`, a flush of the count at
  the end of a burst, and a `debug` line each. Every other `ErrorLog` line
  is an `error`.
- **Unix sockets** (`listen.go`): created under a private umask
  (`withPrivateUmask`), then `chmod` to `ARCANE_MCP_HTTP_SOCKET_MODE`; a file
  already there is replaced only if it is a socket that refuses a connection
  (`clearStaleSocket`); removed on close (`SetUnlinkOnClose` plus a check
  that the path is still a socket). No exposure warnings on a socket, and
  the hardened mode starts one; the Host and Origin guards are unchanged.

## Adding a limit or a refusal

A new bound, budget or refusal touches all of these; the right-hand column
is what fails if a step is forgotten.

| Step | What | Caught by |
| --- | --- | --- |
| Setting | A field in `internal/config` (the HTTP structs: `HTTPAuthConfig`, `ListenerConfig`, or `Config`), read with the typed helpers (`envInt`, `envDuration`, `envFloat`, `envSwitch`), so an **unreadable value stops startup** and an **empty value is the default** (D32) | `internal/config` tests |
| Flag | `fs.IntVar` / `DurationVar`… next to the others; no flag for a secret | **review**, unless you add the flag's `--help` string to the hard-coded list in `TestUsage_ListsEveryFlagAndVariable` (`internal/config/config_test.go`), which checks only the flags it names |
| `--help` | A `Variable` entry (name, default, one line) in `Variables` or its group, and the name in `configKeys` in `config_test.go` | `TestUsage_ListsEveryFlagAndVariable` checks that every name in `configKeys` is in `--help` and that the counts match, so it catches a `Variable` without a `configKeys` name or the reverse, but **not** a setting added to neither: add both |
| Default | A named constant (`DefaultHTTP…`) used by the default config, the `Variable` entry and the code | review |
| Zero | Decide and document it: a **budget or a rate** uses `0` for off (`ARCANE_MCP_HTTP_AUTH_MAX_FAILURES`, `ARCANE_MCP_HTTP_RATE_LIMIT_RPS`); a **cap** refuses `0` at startup (`validateHTTP`'s `positive` list), so no deployment is unbounded by accident; an idle timeout uses `0` for never | `internal/config` tests |
| Combinations | A setting the chosen mode would ignore, or one that only makes sense with another, **stops the server** rather than warning (D24): see `validateHTTPAuth` and `validateEndpoint`. A setting that could only be a rule of thumb (a shared token's length, an Arcane key's shape) is a startup warning (`credentialWarnings`), never a refusal (D56) | `internal/config` tests |
| Bounded memory | Anything keyed by a caller's input has a cap and a rule at the cap that cannot be used to lift a guard (see `authBudget`'s overflow record) | unit tests |
| Refusal | In `HTTPHandler`, in **both** `serveStateful` and `serveStateless` (they order the instance check and the slot differently: stateful resolves the instance first, stateless takes the slot first). `Refuse` before authentication, `RefuseWithID` after; status × −100 by construction; `503`/`429` with `Retry-After`; a `warn` log naming the setting; a message naming the setting the operator can change | unit tests in `internal/wiring` |
| Place | Before the layer whose cost it protects, after the layers whose refusals must not spend it (a rate limit after authentication and the pool, so a bad credential never spends a key's tokens); in both transports' functions | unit tests, and an e2e test on each transport (below) |
| Public route | A route outside `/mcp` that anyone may call without a credential (like the server card) sits behind `ProtectHost`, refuses through `Refuse`, and has a bucket per client address (`keyRates` keyed by `clientAddr.of`, so `ARCANE_MCP_HTTP_TRUSTED_PROXIES` decides the address); a trusted-proxy setting then serves it too, so `validateHTTPAuth`'s "proxies without a budget" rule must count it | unit tests in `internal/wiring` and `cmd/arcane-mcp` |
| Digest | Add the setting to `digestedSettings` in `health.go` if it shapes behaviour | review |
| Wiring | `HTTPOptions` / `AuthOptions` field set in `httpHandler` (main.go) | **nothing generic**: write a test in `cmd/arcane-mcp` that the setting reaches the handler (or rely on the e2e test, which runs the real binary) |
| Unit tests | `internal/wiring/*_test.go` (httptest; the refusal, its code, its id, that it reads no body when before auth) and `internal/config/config_test.go` (parse, default, zero, unreadable value) | `make check`, coverage gate (`make cover`, 90%) |
| Transport e2e | A test in `test/e2e/http` (build tag `httpe2e`, the real binary over a real listener, no Arcane needed; `hardening_test.go` and `authmode_test.go` are the models, `TestHardening_UnauthenticatedBodyNotRead` the one for "no body before auth"), and one in `stateless_test.go` for the stateless transport | `make test-e2e-transport` (`ci.yml`) |
| Docs | The variable in the EN and ES reference tables of `site/src/content/docs/{,es/}configuration.md`, the guard in [HTTP mode](https://docs.jmrp.io/arcane-mcp/configuration/#http-mode), the refusal in the troubleshooting table (EN and ES) | **nothing**: no check compares the site tables with `config.Variables`; do it by hand. `cmd/audit_doc_names` fails on an action ID or tool name that does not exist, `test/sitelinks` and the site build on a broken link |
| Distribution | Only for a setting stdio users need: `server.json`'s packages other than the bundles, `mcp.json` and `.claude-plugin/plugin.json`; one that belongs in the desktop form, `server.json`'s bundles and `mcpb/manifest.json` too | `TestServerJSON_Env_SamePerKindAndKnownToTheServer`, `TestClaudePlugin_Manifests_AreThePluginAndItsPrompts`, `TestMCPBManifest_UserConfig_MatchesServerJSON` (`test/release`) |
| Decision | A paragraph in `docs/decisions.md` under the HTTP decision it extends | review |
