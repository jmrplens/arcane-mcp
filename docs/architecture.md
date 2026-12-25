# Architecture

arcane-mcp follows the catalog-first design of
[gitlab-mcp-server](https://github.com/jmrplens/gitlab-mcp-server) (its
ADR-0004), scaled to an API that publishes a machine-readable contract.

A number such as D49, here or in a comment of the code, is a design decision
of the project: [decisions.md](decisions.md) lists them with their reasons.

## One catalog, three surfaces

Every Arcane capability is declared once, as a `toolutil.ActionSpec` with a
canonical ID `domain.action` (`container.lifecycle`, `swarm_service.scale`).
The surfaces are projections of that catalog, never parallel registrations,
so they cannot drift apart:

| Surface | Package | Tools | Call shape |
| --- | --- | --- | --- |
| dynamic (default) | `internal/tools/dynamic` | `arcane_find_action`, `arcane_execute_action` | `{"action":"container.lifecycle","params":{...},"confirm":false}` |
| meta | `internal/tools/meta` | `arcane_<domain>` | `{"action":"lifecycle","params":{"action":"restart",...},"confirm":false}` |
| individual | `internal/tools/individual` | `arcane_<domain>_<action>` | `{...params, "confirm":false}` |

All three call `toolutil.Dispatch`, which applies the same rules in the same
order: refuse an action newer than the instance's known Arcane release (`ActionSpec.Since`, D49; an unknown version is never refused, and a 404 then gets a hint); validate arguments against the action's input schema (a refusal leaves out a
value that may be a credential, judged by what the argument's schema can
hold, `toolutil/refused_value.go`), then refuse a path
argument with a `.` or `..` segment (D51), arguments the action's own
`ArgsCheck` refuses (`plugin.call` never sends the method `$api`, which runs
any Arcane operation past that operation's own confirmation) and, for a
mutating action, an
argument that holds one of the markers this server writes in place of a
hidden value (`toolutil/hidden.go`, so that copying an answer back cannot
overwrite the value; all of these refusals are `invalid_args`); for a
destructive call without `confirm: true` (every call of a destructive action,
or, for an action with `DestructiveWhen`, only the calls whose arguments match
one of its conditions: `ActionSpec.DestructiveFor`; a condition names a
top-level argument, a key of an object argument (`Key`), or a predicate on
the argument's value (`Holds`, with the words `Says` for the texts); the
refusal names only the conditions the call meets, and the question shows
their arguments and keys first; an action whose arguments cannot tell
declares a `ConfirmCheck` (`toolutil/confirmcheck.go`), which reads Arcane
only for a call its conditions cover and only when the answer matters: not
after the user answered the question about this very call, nor for
`confirm: true` outside safe mode; a check that cannot tell asks, except
when its read failed as the action would, with no answer from Arcane, a 401
or an answer about the whole environment: the call then fails with that
error, unsent),
ask the user through MCP
elicitation when the client supports it and safe mode is off (an
`elicitation/create` request before protocol 2026-07-28, an input-required
result from 2026-07-28 on, judged by the version the session negotiated as
the SDK judges it, so the SDK never asks in the server's place outside
`ARCANE_MCP_ELICITATION_TIMEOUT`), otherwise refuse; answer with a preview in safe
mode (an error result without structured content on every surface, as
gitlab-mcp-server answers it on its individual tools: the action did not
run, so it has none of the value its output schema describes); run under the action deadline (`ARCANE_MCP_ACTION_TIMEOUT`)
and render through `toolutil.Finish` with the surface's `RenderOptions`, then
conform the result to the output schemas the calling tool declares
(`conformResult`: the action's, and on meta and dynamic the dispatch
schema too; misfit parts sent as null, Arcane's values in the text, a
warning; skipped with `ARCANE_MCP_OUTPUT_SCHEMAS=off`); write one audit record (`toolutil/audit.go`). See D22. Errors are returned as tool results with `isError`
and a next step (the required parameters, the list action to find a valid
ID, the permission involved), never as protocol errors. A request that never
reached Arcane gets its next step from the HTTP client's error, judged by
type (`toolutil/notreached.go`: a dial or proxy failure, an unresolved name,
a refused certificate, `http.ErrSchemeMismatch`; never a cancelled call or a
failure after the connection opened), naming `ARCANE_URL`, or the client's
`X-Arcane-URL` in endpoint mode, and the troubleshooting section
(`test/sitelinks` checks that every site link written in the server's
source names a page, and its `#fragment` a heading, that exist).

`internal/wiring` builds the server for the configured surface;
`internal/tools/manifest` adds `arcane://tools` and `arcane://tools/{id}`;
`internal/resources` adds the data resources (each a view of one read action,
run through its ActionSpec with the server's client, with secrets redacted by
schema position; tool calls stay complete, but for the values
`container.get` hides) and the workflow guides
(see the [resources reference](https://docs.jmrp.io/arcane-mcp/reference/resources/));
`internal/prompts` adds the workflow prompts, templates that name catalog
actions spelled for the surface (`toolutil.RenderOptions.Ref`, as next steps
do), attach the matching guide and run nothing. A prompt is registered only
when the catalog serves its essential actions; steps naming withheld actions
are dropped, and arguments are checked and quoted as untrusted data (see the
[prompts reference](https://docs.jmrp.io/arcane-mcp/reference/prompts/));
`internal/completions` answers `completion/complete` for the prompt arguments
and resource-template variables: it runs the catalog's list actions the way a
data resource runs its action (same client, so the caller's key in HTTP mode),
skips arguments whose action is excluded, filters and ranks the values itself
(at most 100) and keeps each list for a few seconds per server. Arcane
failures give an empty list, and the capability is advertised only when
something can be completed (see the
[completions reference](https://docs.jmrp.io/arcane-mcp/reference/completions/)).

## Where the catalog comes from

```text
api/arcane.openapi.json   Arcane's own OpenAPI document (Huma-generated), vendored
api/actions.yaml          operationId → domain.action, plus safety overrides
api/extra-routes.yaml     routes Arcane serves outside OpenAPI (from its source), with the parameters Arcane reads on each
api/coverage-allowlist.yaml  routes and operations deliberately not exposed, with reasons
api/since.yaml            first Arcane release of each route (cmd/gen_since, D49)
api/permissions.yaml      access each action needs in Arcane, from Arcane's source (cmd/gen_permissions, D59)
api/permission-notes.yaml what handlers check beyond their route, reviewed by hand
        │
        ▼  go run ./cmd/gen_actions
internal/tools/<pkg>/zz_generated_actions.go   ID constants + declarations
internal/tools/<pkg>/actions.go                hand-owned overlay
internal/tools/zz_generated_domains.go         the list of domains
internal/tools/zz_generated_access.go          permissions.yaml + notes as a Go table (cmd/gen_permissions)
        │
        ▼  internal/tools.BuildCatalog
actioncatalog.Catalog  (validated, filtered by read-only / exclusions)
```

- **Generated declarations** carry the ID, operationId, route, Arcane's
  summary and description, and the mutating / destructive / idempotent
  classification (DELETE and verbs such as prune, kill, destroy, restore are
  destructive; `api/actions.yaml` overrides either way).
- **Input schemas** are not hand-written: `internal/openapi` derives each
  action's schema from the operation when the catalog is built. Path, query,
  header and cookie parameters and the JSON body's properties become one flat
  object; referenced components are copied under `$defs`. The `{id}` path
  parameter of `/agents/{id}/...` becomes an optional `environmentId`
  that defaults to `ARCANE_ENVIRONMENT_ID` (it stays required on the
  environment's own `/agents/{id}` routes).
- **Overlays** (`actions.go`) add what a spec cannot know: usage notes that
  disambiguate neighbours (`project.lifecycle` vs `project.destroy`), aliases
  (`docker ps`), related actions, and handlers for actions with behaviour of
  their own. `Overlay.Apply` fails on an ID that no longer exists, so a
  rename upstream cannot leave a stale refinement behind.
- **Access** (`ActionSpec.Access`, D59) is what Arcane requires of the
  credential that calls an action, read from where Arcane's source registers
  its route: `permission` (every permission listed, each with its scope,
  `global` or `environment`, where this action resolves the grant, and the
  built-in roles that hold it), `admin` (a global administrator),
  `authenticated` (a signed-in caller) or `public`; the credentials that
  can succeed on it (`api_key` and `environment_token` in X-API-Key,
  `session` as a Bearer token: what the operation's `Security` accepts, or
  the API's when it names none; all three behind Echo's AuthMiddleware;
  none when public), without `environment_token` where it can never pass
  (an admin action, a global permission or a global-only grant: Arcane gives
  an environment token only the environment-scoped permissions of its own
  environment), and narrowed where a reviewed note says the handler takes
  fewer; and a
  reviewed note when the handler checks more than its route. An
  environment-scoped permission on a route whose path names no environment
  resolves globally: only a global grant satisfies it there. The
  catalog sets it for every action from `zz_generated_access.go`, the Go
  form of the two YAML files, so the server parses no YAML for it; building
  the catalog fails on an action without an entry and on an entry or a note
  for no action. It is served from `toolutil.Access`, one wording
  for every surface: `Access.Line` (a sentence, the credentials when fewer
  than assumed, then the note) ends each individual description
  (`ActionDescription`) and is the `access` of an `arcane_find_action`
  match and of an `arcane://tools` entry; `Access.Tag` is the last bracket
  of a meta description's line (`[containers:delete]`, `(global)` for a
  global-only grant, `see note`); `arcane://tools/{id}` adds `requires`, the
  access as data; `cmd/gen_tool_reference` writes the Access, Credentials
  and Access note lines (EN+ES, the note in English); and on a 403,
  `DescribeErrorWith` appends `Access.ForbiddenHint`, after "Arcane refused
  this credential's access:" when Arcane's words are one of its access
  refusals (`accessRefusal`: "permission denied" followed by ":" or ending
  the text, not the OS error of an unwritable host directory nor an unknown
  upload kind, "have permission", "insufficient permission", "privilege",
  "... requires the X permission") and after "If the reason is access," otherwise (Arcane also
  answers 403 for static keys, built-in roles, paths outside a workspace):
  the permissions and
  where each is granted, the built-in roles that hold them all
  (`Access.Roles`), the credentials, the note, and the actions that grant
  them (`role.user_assignments_set`, `api_key.update`) spelled for the
  surface and dropped when not served. The dynamic surface's two tool
  descriptions stay fixed. Every served string is printable ASCII without
  `;` (D47), which `TestAllSpecs_ServedAccessIsGatewaySafe` holds for every
  action.
- **OutputSchema** (`ActionSpec.OutputSchema`, D33, D59) is the relaxed JSON
  Schema of the action's `structuredContent` (types stated, null everywhere,
  nothing required, objects open). `tools.AllSpecs` attaches it
  (`attachOutputSchemas`): the operation's (`openapi.Operation.OutputSchema`)
  for an answer the document declares as JSON, otherwise the entry of
  `builtOutputs` (`internal/tools/output_schemas.go`), written from the code
  that builds the value: toolutil's download, progress, status and answer
  shapes (`toolutil/output.go`), livestream's windows
  (`livestream/output.go`) and a few handlers'. A handler needs an entry
  (`fromOperation` when it answers as the operation does, with the members
  it adds in `operationAdds`), an action left without a schema or an entry
  for no action fails the build, and `individual.Register` refuses a spec
  without one (`individual tool "..." output schema is required`, as
  gitlab-mcp-server words it). Every individual tool declares its action's;
  each meta tool and `arcane_execute_action` declare
  `toolutil.DispatchOutputSchema` (an open object documenting `items`,
  `value`, `pagination`, `cookies`, `status` and `httpStatus`, typed as every
  action's schema types them, which a catalog test holds); find's top
  matches carry the action's `outputSchema` up to 6 KiB of compact JSON
  (`maxInlineOutputSchema`) and `outputSchemaUri` with a note above it, and
  `arcane://tools/{id}` carries it always.
  `Dispatch` conforms each successful result to the action's schema and, on
  the meta and dynamic surfaces, to the dispatch schema too
  (`conformResult`). `ARCANE_MCP_OUTPUT_SCHEMAS=off`
  (`Policy.NoOutputSchemas`) declares none (find registers with an untyped
  result then, so the SDK derives no schema from `FindOutput`) and conforms
  nothing.

## Execution

Most actions run through `toolutil.ExecuteREST`: arguments are bound back to
the path template, query string, headers, cookies and body (JSON,
multipart with file objects, or the raw bytes of an octet-stream or a ZIP,
sent under the declared type) using the bindings the schema was built from. `toolutil.ReadResponse` then shapes the answer:

| Arcane answers | The action returns |
| --- | --- |
| `{success, data, pagination}` JSON | `data` as structured content (arrays under `items`), `pagination` alongside |
| `application/x-json-stream` progress (pull, build, up, redeploy) | consumed to the end; status, activity ID, errors and the last progress lines |
| a text download (logs, YAML, PEM) | the text, capped by `ARCANE_MCP_MAX_DOWNLOAD_BYTES` |
| a binary download (tarballs, backups, profiles) | metadata plus an embedded blob resource |

### Middleware and progress

Every request first passes through three server middlewares in `internal/wiring`: `recoverPanics`, which turns a panicking handler into a tool error (or JSON-RPC -32603) and logs the stack once so the process keeps serving, `toolutil.RecordInitialize`, which records the protocol version each session's `initialize` settled on (the SDK keeps it unexported) until the session ends, for the confirmation above, and `withProgress`, which gives a `tools/call` that carries a progress token a `toolutil.Progress` in its context. The long operations (x-json-stream pulls, builds and deploys, the log, stats and live-feed windows, `container.exec`) report through that reporter, rate-limited to one notification per 500 ms plus a final one per stage, and do nothing when the call has no token.

### Result text

Every successful result carries the whole value as `structuredContent` and a
Markdown rendering of it as its text content, the convention of
gitlab-mcp-server's formatters (decision D20). One exception: `container.get`,
`container.edit` and `container.redeploy` hide the values of `config.env` that
Arcane marks in `secretEnvKeys` and say so in `secretEnvNote`
(`internal/tools/container/secretenv.go`), unless `container.get` is called
with `includeSecretValues`. One tail builds the result on every surface,
`toolutil.Finish(spec, res, RenderOptions)` (`finish.go`):

1. **Render** (`render.go`). A handler's own `Result.Text` wins (logs,
   `container.exec`); then a bespoke renderer registered for the action ID
   with `toolutil.RegisterRenderer` (from the domain's `markdown.go`, may
   return `""` to decline a shape); then the generic renderer, driven by the
   shape of the data:
   - a list (`render_list.go`) is a heading, the count and pagination, and a
     table of the fields that identify and describe an item (the overlay's
     `Rendering.Columns`, or heuristics), capped at `MaxListRows` (50);
   - one object (`render_object.go`) is one `- **field**: value` line per
     scalar field, key fields first (`Rendering.KeyFields`), multi-line text
     in fenced sections and nested objects in one JSON block; null fields
     are the only thing it leaves out;
   - a text download (ReadResponse's shape: `content`, `contentType`,
     `bytes`) is its other fields and the text in a fence, while any other
     result with a `content` field (`template.content`, workspace files
     such as `build.workspace_file_get`) is an object like the rest.

   A model that reads only the text is told what it does not see: a table
   names the fields it leaves out and the action that returns one item in
   full, and a page longer than 50 rows says how many rows were cut and how
   to page through them.
2. **Next steps** (`render_hints.go`). At most four lines: the overlay's
   `NextSteps` sentences (known follow-ups, actions named in backticks), then
   the action's curated `RelatedActions` with their titles, marking the
   destructive ones. Actions the served catalog withholds (read-only mode,
   exclusions) are never offered. Under safe mode (`RenderOptions.SafeMode`)
   an action that changes state is still offered, marked "(safe mode:
   preview only)": calling it returns the request preview, which is a useful
   next step, and dropping it would hide what the action would do. There is
   no section after a handler's own text, a download or a safe-mode preview.
   The section is text only; the structured content stays Arcane's value.
3. **Surface-aware names.** Server-written references (the next steps and
   the "returns one item in full" note) are spelled the way the calling
   surface takes them: `container.get` on dynamic, `arcane_container`
   (action `get`) on meta, `arcane_container_get` on individual.
   `RenderOptions` carries the surface, the catalog's `Lookup` and
   actioncatalog's tool-name functions. Values from Arcane are never
   rewritten.
4. **Normalize and escape** (`render_text.go`). Values are untrusted:
   container labels, env values, compose text and log lines can carry
   terminal sequences, `<tag>`s or `[links](…)`. `NormalizeText` strips ANSI
   escape sequences, C0/C1 control bytes other than `\n` and `\t`, bidi
   controls and zero-width characters; a CR is kept before an LF (CRLF text
   stays CRLF) and a lone CR, U+2028 and U+2029 become LF. It runs on every
   value and once more on the finished text, whoever wrote it.
   `EscapeInline` keeps a value exact for a model that copies it from the
   raw text: a value Markdown reads as plain text is written as it is
   (`my_container`, `…/_data`, `app_`, `*/5 * * * *`, digests); a single
   token that would form a construct becomes a code span with a fence longer
   than any backtick run (`` `<none>:<none>` ``); text with spaces gets a
   backslash only where a construct would really form (a `<` opening a tag,
   comment or autolink, a `[` before `](`/`][`, emphasis delimiters with a
   matching closer, paired backtick runs). Bold keys, inline array values
   and field names use the stricter `escapeName`, since a partner of `*`,
   `` ` ``, `[` or a word-edge `_` may sit in the next value. `EscapeCell`
   also escapes pipes, `EscapeHeading` a closing `#` run, and a bullet that
   would open a block (heading, quote, list, rule, fence, task box) is kept
   literal. Fenced blocks keep their contents verbatim (normalized) under a
   fence longer than any backtick run. Bespoke renderers use the same
   exported escapers.
5. **Annotate.** The text block has audience `assistant`; a binary download
   (an embedded blob) has audience `user`.

Errors never go through `Finish`: `Dispatch` returns them as plain text with
`isError`. `TestRenderGate` (`render_gate_test.go`) renders every catalog
action on every surface with fixtures generated from its OpenAPI response
schema (empty, and populated with hostile strings) and with generic shapes
full of common identifiers, and fails on a panic, a missing heading, a raw
control byte or ANSI leftover, a `<` opening a tag or a `[` opening a link
outside fences and code spans, a table row whose cell count differs from
its header's, an unclosed fence, a changed structured content, or an
identifier (`<none>:<none>`, `…/_data`, `app_`, cron expressions, digests,
`my_container`) that does not appear in the text exactly as it is. `ValidateRendering` fails
on a renderer registered, or a `NextSteps` sentence naming an action, that
the catalog does not declare. The user-facing description is the site's
[output format](https://docs.jmrp.io/arcane-mcp/reference/output-format/)
page.

Hand-written handlers (`internal/tools/livestream` and domain overlays)
cover the routes outside OpenAPI:

- WebSocket logs (container, project, Swarm service): connect with
  `follow=false` (or follow for a window), collect up to `maxLines`.
- WebSocket stats (container, all containers, host) and diagnostics
  snapshots: collect `samples` messages.
- Container terminal → `container.exec`: the TTY is silenced first (empty
  prompts, no line editing, `stty -echo`), then the command runs framed by
  markers the echo cannot contain; output and exit code are returned.
- `/stream` (SSE): listen for a window, return the events.
- pprof, the public webhook trigger (anonymous, token in the path) and the
  RFC 8693 federated token exchange (form-encoded).

## Authentication

`internal/arcane.Client` sends `X-API-Key` when an API key is configured.
With `ARCANE_USERNAME`/`ARCANE_PASSWORD` it logs in, keeps the access and
refresh tokens, and on a 401 refreshes (or logs in again) and replays the
request once. Operations whose OpenAPI security accepts only a Bearer session
(passkeys, MFA) use the session even when an API key is configured.

`toolutil.CredentialFor` decides, per operation, whether the generic executor
sends that credential at all:

| Route | Credential sent |
| --- | --- |
| takes an `X-API-Key` header parameter (`environment.pair`, `notification.dispatch`) | only that parameter: an environment's key, never the operator's |
| public (`"security": []`) under `/agents/{id}/` (`settings.public`) | the operator's: Arcane's environment proxy authenticates before it forwards to a remote environment |
| any other public route (logins, refresh, `oidc.*`, passkey logins, version, health, app images, avatars) | none: Arcane ignores an API key there and no handler but logout reads the caller |
| everything else, including operations that inherit the document's security | the operator's |

`auth.logout` has a handler that sends the session it ends. A 401 hint names
the credential that was actually sent: the `apiKey` parameter, the
parameters of a public route, or `ARCANE_API_KEY` / the session.

## HTTP mode

Over Streamable HTTP each Arcane key gets its own server from a bounded
pool, behind a Host guard, cross-origin protection, an auth gate with a
failure budget and a per-key rate limit. [http.md](http.md) describes the
request path, which refusals read the body, what is per key and per process,
and the checklist for adding a limit or a refusal.

## Parity checks

- `cmd/gen_actions -check` — generated files match the spec and inventory.
- `cmd/audit_1to1` — every OpenAPI operation (GET, HEAD, POST, PUT, PATCH
  and DELETE) and extra route maps to a catalog action (or the allowlist,
  which names an extra route by its id or an operation by its operationId),
  every action covers a route. An allowlist entry that names neither, or an
  operation that is also mapped, fails the inventory's load.
- `cmd/gen_site_stats -check` (`make check-site-stats`) — the figures the
  documentation site shows (`site/src/data/stats.json`) are what the catalog,
  the inventory, a server on each surface and the e2e coverage record say. The
  landing pages and the guides name a figure instead of typing it
  (`site/README.md`).
- `cmd/gen_permissions -check` (`make check-permissions`) — one entry in
  `api/permissions.yaml` per action and none stale, each coherent with the
  routes, the vocabulary, the OpenAPI document (public exactly where it says
  so) and `api/extra-routes.yaml`; the notes well formed and servable; the
  file and the Go table exactly as the generator writes them.
- Against Arcane's source (`make audit-upstream`, needs a checkout: the
  release sync and the weekly `upstream-drift.yml` at the pinned release and
  at Arcane's main) — `cmd/audit_routes` holds the vendored spec and
  `api/extra-routes.yaml` to the routes the source registers, and
  `cmd/gen_permissions -arcane <checkout> -check` the permission files to
  the registrations, the in-handler permission checks and the vocabulary.
  Both read the source through `cmd/internal/arcanescan` (`go/ast`), which
  refuses a registration it cannot read instead of guessing: an operation
  or a `Security` it cannot resolve, a wrapper it does not know, Huma's
  convenience registrars, and an Echo method call with a route path on a
  receiver it cannot follow to a group (the shapes it reads are in its
  `doc.go`). It follows an operation built by a function literal a local
  holds (the SCIM operations of Arcane v3.5.0), with the literal's
  parameters bound to the call's arguments, and a registration in a range
  over a slice of plain values (a `[]string` of methods), the range
  variable read as the element only where Go's scopes read that variable
  and not at all when the body may change it; it refuses such
  a literal assigned more than once, variadic, returning in more than one
  place or sharing a local with its function, a call of a function value
  a parameter holds, and a `Hidden` it cannot compute. Since Arcane v3
  the permission check also builds Arcane's own CLI from the checkout and
  holds the scan, route by route, to its `arcane permissions` export
  (class, permission, the permission an argument chooses, declared
  conditional permissions), so a shape the scan
  reads wrongly without refusing it is a finding too, and every
  conditional permission Arcane declares must be named by a note. A
  checking helper Arcane hands on as a value (a method value such as
  `ImageService.CheckImageAccess`) is followed into a local, a struct
  field or a non-variadic call argument of its signature, where a call
  that chooses the permission is a site (a call through such a field is
  read as the helper even when a method of that name exists); every
  struct, function, method and field it is followed into must be declared
  in the backend outside `pkg/authz`. Anywhere else (returned, in a map,
  slice or channel, in a package-level variable, behind a variadic
  parameter or a parameter of another type such as `any`, in `pkg/authz`
  or a module beside the backend, a pointer, a method expression) the
  scan refuses it; it refuses a function or method of `pkg/authz` or of a
  module beside the backend that takes a helper's signature when it is
  used as a value, a check (`PermissionSet.Allows` and the like) used
  other than in a call, and a dot import of a backend package. Known
  limits: an in-handler check is matched to its note or review by file and
  line, so a permission changed in place on a line already cited still
  agrees (a new or moved check is caught); the release sync reviews the
  diff of the cited lines for that. The scan has no types and knows
  methods and fields by name: a method whose name another method shares
  is no helper (a check it makes itself is cited; a helper it hands its
  permission to is cited nowhere, as Arcane v3.2.0's volume backup
  `requireBackupAccess` does, and its callers are not sites), a check
  method whose name is also a struct field's (`IsGlobalAdmin`) is not
  refused as a value, a function of a package outside the checkout that
  takes a helper's signature, held by a field or parameter and given a
  helper there, is not seen, a call through any field or value of a
  helper's signature is read as that helper (more sites to review), and a
  function literal that hands its own parameter to a check is cited where
  it is written, not at its callers.
- `internal/tools/catalog_quality_test.go` — every action keeps a usage
  note of at least 100 characters and a related action, a closed object
  input schema, coherent annotations (read-only versus destructive,
  read-only exactly for GET and HEAD unless a table gives the reason, the
  verb of its name, idempotency by method) and aliases no other action
  claims. Its input schema carries every field of its Arcane operation at
  every depth, `$defs` included, and its output schema every top-level
  response field, apart from the by-design changes (re-derived from D5
  and D7, so a parser applying them wrongly in the same way is not
  caught) and a reasoned exception table. An input its operation (or, for a
  route outside the document, `api/extra-routes.yaml`) does not have, such as
  `container.get`'s `includeSecretValues`, is listed with its reason in
  `ownInputs` (`extra_params_test.go`).
- `cmd/audit_discovery -check` (`make check-discovery`) — the hand-written
  help (D59: parameter descriptions at every depth, Arcane's filler
  descriptions replaced, example calls, a next-steps decision) never loses
  ground: every open item is listed in
  `docs/discovery-baseline/<domain>.json`, one file per domain, which only
  shrinks. Building the catalog (`ActionSpec.ApplyParamHelp`) refuses help
  that breaks its rules: an example its schema refuses or that is a
  placeholder, a description too short, restating the name, or for an ID
  without the action that produces it. How to write the help:
  `docs/help-metadata.md`.
- `internal/wiring` tests — every action is registered on the meta and
  individual surfaces and resolvable by dynamic execute; the same call gives
  the same result on all three.
- `test/e2e` — scenarios run against live Arcane instances, each as a
  subtest per surface.
