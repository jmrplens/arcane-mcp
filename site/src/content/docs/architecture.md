---
title: Architecture
description: How arcane-mcp is built — one catalog generated from Arcane's own OpenAPI document, three surfaces projected from it, one dispatcher, and the handlers for routes outside the spec.
---

arcane-mcp follows the catalog-first design of [gitlab-mcp-server](https://github.com/jmrplens/gitlab-mcp-server), scaled to an API that publishes a machine-readable contract.

## One catalog, three surfaces

Every Arcane capability is declared once, as a `toolutil.ActionSpec` with a canonical ID `domain.action` (`container.lifecycle`, `swarm_service.scale`). The surfaces are projections of that catalog, never parallel registrations, so they cannot drift apart:

| Surface | Package | Tools | Call shape |
| --- | --- | --- | --- |
| dynamic (default) | `internal/tools/dynamic` | `arcane_find_action`, `arcane_execute_action` | `{"action":"container.lifecycle","params":{...},"confirm":false}` |
| meta | `internal/tools/meta` | `arcane_<domain>` | `{"action":"lifecycle","params":{"action":"restart",...},"confirm":false}` |
| individual | `internal/tools/individual` | `arcane_<domain>_<action>` | `{...params, "confirm":false}` |

All three call `toolutil.Dispatch`, which applies the same rules in the same order: validate arguments against the action's input schema; for a destructive action without `confirm: true`, ask the user through MCP elicitation when the client supports it and safe mode is off, otherwise refuse; answer with a preview in safe mode (an error result); run under the action deadline (`ARCANE_MCP_ACTION_TIMEOUT`), render, and make the result fit the [output schema](/arcane-mcp/reference/output-schemas/) the tool declares; write one audit record. Errors are returned as tool results with `isError` and a next step, never as protocol errors.

`internal/wiring` builds the server for the configured surface; `internal/tools/manifest` adds the `arcane://tools` and `arcane://tools/{id}` resources, `internal/resources` the Docker-state resources and workflow guides ([Resources](/arcane-mcp/reference/resources/)), `internal/prompts` the workflow prompts ([Prompts](/arcane-mcp/reference/prompts/)), and `internal/completions` the suggestions for their arguments and for the resource-template variables, taken from the catalog's list actions with the same client and cached for a few seconds ([Completions](/arcane-mcp/reference/completions/)). Read-only mode and exclusions are applied once, when `actioncatalog.Build` filters the catalog, so no surface has to remember them.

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

## Where the catalog comes from

```text
api/arcane.openapi.json      Arcane's own OpenAPI document (Huma-generated), vendored
api/actions.yaml             operationId → domain.action, plus safety overrides
api/extra-routes.yaml        routes Arcane serves outside OpenAPI (from its source)
api/coverage-allowlist.yaml  routes and operations deliberately not exposed, with reasons
api/permissions.yaml         the access each action needs in Arcane, generated from Arcane's source
api/permission-notes.yaml    what Arcane's handlers check beyond their route, reviewed by hand
        │
        ▼  go run ./cmd/gen_actions
internal/tools/<pkg>/zz_generated_actions.go   ID constants + declarations
internal/tools/<pkg>/actions.go                hand-owned overlay
internal/tools/zz_generated_domains.go         the list of domains
internal/tools/zz_generated_access.go          the two permission files as a Go table (cmd/gen_permissions)
        │
        ▼  internal/tools.BuildCatalog
actioncatalog.Catalog  (validated, filtered by read-only / exclusions)
```

- **Arcane's REST API is declared with Huma**, so the OpenAPI document it serves is generated from the same code that routes requests. It is vendored in `api/`, and every action's input schema is derived from it.
- **Generated declarations** carry the ID, operationId, route, Arcane's summary and description, and the mutating / destructive / idempotent classification. `api/actions.yaml` names every operation and overrides the classification where a verb misleads.
- **Input schemas are not hand-written**: `internal/openapi` derives each action's schema from the operation when the catalog is built. Path, query, header and cookie parameters and the JSON body's properties become one flat object; referenced components are copied under `$defs`. The `{id}` path parameter of `/agents/{id}/...` (Arcane v3 serves each environment there) becomes an optional `environmentId` that defaults to `ARCANE_ENVIRONMENT_ID`; on the environment's own routes (`/agents/{id}`: get, update, delete) it stays required, so a delete never lands on the default.
- **Routes outside the OpenAPI document** — WebSockets, pprof, the webhook trigger, the federated token exchange — were enumerated from Arcane's source and are declared in `api/extra-routes.yaml`, each with every parameter Arcane reads on it (an input of the action, a fixed value or an omission with its reason), which a test holds the actions to. Those not exposed (agent wire protocol, browser telemetry relay, test-only helpers, the web addresses a plugin serves itself, the OpenAPI document's own routes) are listed with reasons in `api/coverage-allowlist.yaml`, which can also name an OpenAPI operation by its operationId: the HEAD twin of the health check, two pprof twins and the SCIM protocol, which only an identity provider's token opens. An entry that names neither a route nor an operation fails the audit.
- **Overlays** (`actions.go` in each domain package) add what a spec cannot know: usage notes that disambiguate neighbours (`project.lifecycle` vs `project.destroy`), aliases (`docker ps`), related actions, and handlers for actions with behaviour of their own. Applying an overlay fails on an ID that no longer exists, so a rename upstream cannot leave a stale refinement behind.

- **The access each action needs** is read from Arcane's own source, where it registers the action's route: a permission (or several, each granted globally or per environment, with the built-in roles that hold it), a global administrator, a signed-in caller, or no authentication at all; and which credentials can succeed on it (a user API key, an environment access token, a logged-in session: the passkey actions, for instance, take a session only, and an environment access token, which Arcane gives only the environment-scoped permissions of its own environment, is not listed where an administrator, a global permission or a global grant is needed). An environment-scoped permission on a route whose path names no environment needs a global grant, and the data says so. `cmd/gen_permissions` writes it to `api/permissions.yaml` and, for what a handler checks beyond its route (the grants an API key may carry, the target of a webhook...), `api/permission-notes.yaml` holds a note reviewed by hand. Where the value of an argument chooses the permission Arcane checks (the merged lifecycle operations, `container.lifecycle`'s `action`), the entry lists the permission of each value. With a checkout, the scan of Arcane's source is held route by route to Arcane's own `arcane permissions` export of the same checkout, and every conditional permission Arcane declares (a backup-mode GitOps sync needs `gitops:backup`) must be named by a note. A check a handler makes beyond its route is matched to its note by file and line: a new or moved check fails until it is reviewed, but a permission changed in place on a line already cited is not detected, so a release sync also reviews the changes to the cited lines. A checking helper Arcane hands on as a value (such as `ImageService.CheckImageAccess`) is followed into a local, a struct field or a non-variadic call argument of its signature, where a call that chooses the permission is a check to review; every struct, function, method and field it is followed into must be declared in the backend outside `pkg/authz`. Anywhere else (returned, in a map, slice or channel, in a package-level variable, behind a variadic parameter or a parameter of another type such as `any`, in `pkg/authz` or a module beside the backend) the scan refuses it, and it refuses a function or method of `pkg/authz` or of a module beside the backend that takes a helper's signature when it is used as a value, a check such as `PermissionSet.Allows` used other than in a call, and a dot import of a backend package. The scan has no types, so a few shapes still escape it: a method whose name another method shares is no helper (a check it makes itself is cited, but a helper it hands its permission to is not, as in Arcane v3.2.0's volume backup `requireBackupAccess`, and its callers are not), a check method whose name is also a struct field's (`IsGlobalAdmin`) used as a value, a function of a package outside the checkout that takes a helper's signature, held by a field or parameter and given a helper there, and the callers of a function literal that hands its own parameter to a check (the check inside the literal is cited). A call through any field or value of a helper's signature is read as that helper, which can add checks to review. The server reads both through a generated Go table and attaches them to every action; building the catalog fails on an action without an entry. Every surface serves it with the action, one wording for all of them (`toolutil.Access`): the individual description, the meta description's line, the `arcane_find_action` match and `arcane://tools` carry it, `arcane://tools/{id}` as data, the tool reference in its Access lines, and the answer to a 403 names the permission, where it must be granted and how an administrator grants it. See [What an action needs in Arcane](/arcane-mcp/tool-surfaces/#what-an-action-needs-in-arcane).

## Execution

Most actions run through the generic executor `toolutil.ExecuteREST`: arguments are bound back to the path template, query string, headers, cookies and body (JSON, multipart with file objects, or a raw octet-stream) using the bindings the schema was built from. `toolutil.ReadResponse` then shapes the answer:

| Arcane answers | The action returns |
| --- | --- |
| `{success, data, pagination}` JSON | `data` as structured content (arrays under `items`), `pagination` alongside |
| `application/x-json-stream` progress (pull, build, up, redeploy) | consumed to the end; status, activity ID, errors and the last progress lines |
| a text download (logs, YAML, PEM) | the text, capped by `ARCANE_MCP_MAX_DOWNLOAD_BYTES` |
| a binary download (tarballs, backups, profiles) | metadata plus an embedded blob resource |

Hand-written handlers (`internal/tools/livestream` and domain overlays) cover the routes outside OpenAPI: WebSocket logs and stats, the container terminal behind `container.exec`, the SSE feed, the diagnostics streams, pprof, the anonymous webhook trigger and the RFC 8693 federated token exchange. [Streams and files](/arcane-mcp/streams-and-files/) describes what each returns.

## Authentication

`internal/arcane.Client` sends `X-API-Key` when an API key is configured. With `ARCANE_USERNAME`/`ARCANE_PASSWORD` it logs in, keeps the access and refresh tokens, and on a 401 refreshes (or logs in again) and replays the request once. Operations whose OpenAPI security accepts only a Bearer session (passkeys, MFA) use the session even when an API key is configured.

In HTTP mode the server keeps one MCP server per distinct Arcane key (the client's `X-Arcane-API-Key`, or the server's own), all sharing one built catalog.

## Parity checks

| Check | What it proves |
| --- | --- |
| `go run ./cmd/gen_actions -check` | The generated declarations match the vendored spec and the inventory files |
| `go run ./cmd/audit_1to1` | Every OpenAPI operation and extra route maps to a catalog action (or the allowlist), and every action covers a route |
| `internal/wiring` tests | Every action is registered on the meta and individual surfaces and resolvable by dynamic execute; the same call gives the same result on all three |
| `test/e2e` | Scenarios run against live Arcane instances, each as a subtest per surface |
| `go run ./cmd/gen_tool_reference -check` | This site's [tool reference](/arcane-mcp/reference/tools/) matches the catalog |
| `go run ./cmd/gen_site_stats -check` | The figures this site shows are counted from the catalog, a server on each surface and the e2e coverage record; pages name them, and the build writes them in |
| `make check-permissions` | One entry per action in `api/permissions.yaml`, coherent with its routes, Arcane's permission vocabulary, the OpenAPI document and the extra routes; the notes can be served; the Go table is the two files |
| `make audit-routes` (needs Arcane's source) | Every route Arcane's source registers is in the vendored OpenAPI document or `api/extra-routes.yaml`, with the same method and path, and every one of those is still registered |
| `make check-permissions-source` (needs Arcane's source) | `api/permissions.yaml` is what the source registers, and every place a handler checks a permission itself is answered in `api/permission-notes.yaml` |
| `go run ./cmd/audit_discovery -check` | The hand-written help (parameter descriptions at every depth, example calls, a next-steps decision) never loses ground: every open item is in `docs/discovery-baseline/<domain>.json`, one file per domain, which only shrinks. Building the catalog refuses help that breaks its rules: an example its schema refuses or that is a placeholder, a description too short, restating the parameter's name, or for an ID without the action that produces it |

The two checks that need Arcane's source read a checkout given in `ARCANE_SRC`, or clone Arcane at the vendored release into the user cache. They run in every release sync and once a week in the `upstream-drift.yml` workflow, at the vendored release (where they must pass) and at Arcane's main branch, where a failure lists what the next release changes: routes added, moved or removed, and registrations the source scanner has to be taught. The scanner reads only shapes it can resolve and refuses the rest: since Arcane's main of December 2026 it also follows an operation built by a function literal a local variable holds (the SCIM operations), with the literal's parameters bound to the call's arguments, and a registration repeated over a slice of plain values such as a list of methods, where the loop variable counts as each element only where Go's scoping rules make it that variable, and not at all when the loop body may change it. A literal assigned more than once, variadic, returning in more than one place or sharing a local with its function, a call of a function value a parameter holds, and an operation whose `Hidden` it cannot compute are refused.

## Upgrading to a new Arcane release

```bash
ARCANE_URL=http://<new arcane> make update-spec   # fetch the new OpenAPI document
make generate                                      # refuses until every new operation is named in api/actions.yaml
make audit-1to1                                    # every route mapped
make audit-routes ARCANE_SRC=<checkout>            # the spec and extra routes against Arcane's source
make gen-permissions ARCANE_SRC=<checkout>         # the access every action needs
make gen-tool-reference                            # refresh this site's reference
make gen-site-stats                                # and the figures it shows
```

Then run the [end-to-end suite](/arcane-mcp/testing/) against an estate of the new release. When you adopt CI's record of that run (`make e2e-coverage-adopt`), run `make gen-site-stats` again, because the site shows the record's figures too.
