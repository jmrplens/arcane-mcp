---
title: Testing
description: "How arcane-mcp is tested: unit tests, the generator and 1:1 parity checks, and the live end-to-end suite against a Docker-in-Docker estate of real Arcane instances, with its coverage ledger."
---

arcane-mcp claims every Arcane capability on three surfaces, except the routes `api/coverage-allowlist.yaml` lists with a reason. Three layers of tests back that claim: unit tests that need nothing running, parity checks over the catalog, and a live suite that drives real Arcane instances.

```bash
make check       # generator up to date, 1:1 audit, vet, unit tests
make e2e-up      # start the Docker-in-Docker Arcane estate
make test-e2e    # live suite on every surface, then the coverage report
make e2e-down    # remove the estate, volumes included
```

All need Go 1.27.5 (`GOTOOLCHAIN=go1.27.5` works with an older host Go); the live suite also needs Docker.

## Unit tests

`make test` (or `go test ./...`) runs the unit suite. Arcane is faked with `httptest` servers; tests are table-driven and named `TestUnit_Scenario_Expected`. `make cover` measures coverage across `internal/...` and `cmd/...`, and CI fails below 90%.

Beyond per-package behaviour (argument binding, multipart encoding, response shaping, progress summaries, WebSocket collection, the terminal framing of `container.exec`), the unit suite checks the catalog as a whole:

- every action of the inventory is in the catalog and validates (ID shape, operationId, title and description, an object input schema, destructive implies mutating), and every related action it names exists;
- every action is registered on the meta and individual surfaces and resolvable by dynamic execute, and each surface registers the expected number of tools;
- every action keeps its help and its fields (`internal/tools/catalog_quality_test.go`): a usage note of at least 100 characters and at least one related action; a root input schema that is a closed object (`additionalProperties: false`); annotations that agree (never read-only and destructive at once, read-only exactly when the method is GET or HEAD unless a table gives the reason, read-only when the name starts with a read verb such as `list` or `get`, not read-only when it ends with a mutating verb such as `delete` or `rotate`, idempotent when a mutating action is a PUT or DELETE and not when it is a POST or PATCH); no search alias that is an action ID, nor one two actions share unless a table gives the reason. Input parity: every parameter and body field of the action's Arcane operation is in its input schema with the same type, enum, default, format, bounds, length and item limits, pattern, nullable and readOnly flags and required list, at every depth, and every referenced component the schema carries under `$defs` is compared with Arcane's own, so a field lost inside a nested object fails. Output parity: every top-level field of the 2xx JSON response, as the envelope is unwrapped, is in the output schema (the output schema is relaxed on purpose, so nothing deeper is compared). The by-design changes are allowed (the environment `{id}` as an optional `environmentId`, a colliding body under `body`, Huma's transport headers dropped, an octet-stream body as `content`/`contentBase64`), and anything else needs an entry with its reason in the test's exception tables, which fail once they excuse nothing. The test reads the OpenAPI document itself rather than through `openapi.Parse`, so a field the parser loses fails, but it derives those by-design changes from the decisions as the parser does, so a parser that applied one wrongly in the same way would pass. Each rule has a negative test that proves it fires;
- every action of a route outside the OpenAPI document keeps to the parameters Arcane reads there (`internal/tools/extra_params_test.go`): `api/extra-routes.yaml` lists, per route, every path, query, form, body and WebSocket message value that the Arcane release in `api/ARCANE_VERSION` reads, each as an input (the property that carries it), a fixed value or an omission with its reason. Every declared input is a property the action serves, every property is declared or is one of the action's own (a stream's window or limit, listed with its reason), and the request each handler builds against a fake Arcane, once with every property given (each a value of its own) and once with only the required ones, goes to one of the action's routes with each path variable carrying the value passed for its input, sends no query or form parameter the route does not declare or declares omitted, every fixed one with its value, every input it was given under its declared name and with that value, and a body parameter as the body. What it cannot see is the WebSocket message fields (a command, a subscription, the terminal's input), since the fake refuses the upgrade: those are declared and checked against the schema only. The inventory refuses a route without the list. Each rule has a negative test;
- the same call returns the same result on all three surfaces, a destructive call without `confirm` is refused on all three, and safe mode previews a mutation;
- read-only mode leaves no mutating action, exclusions by domain and by tool name remove what they name, and a withheld action reports why under any surface's name for it.

## Parity checks

| Command | Fails when |
| --- | --- |
| `go run ./cmd/gen_actions -check` (`make check-generated`) | The generated declarations differ from what the vendored spec and `api/*.yaml` produce |
| `go run ./cmd/audit_1to1` (`make audit-1to1`) | An Arcane OpenAPI operation or extra route has no action and no allowlist entry, an action covers no route, or a tool name exceeds 64 characters |
| `go run ./cmd/gen_tool_reference -check` (`make check-tool-reference`) | The [tool reference](/arcane-mcp/reference/tools/) on this site is out of date |
| `go run ./cmd/gen_site_stats -check` (`make check-site-stats`) | The figures this site shows (`site/src/data/stats.json`, which its home page and other pages read when the site is built) are not what the catalog, a server on each surface and the e2e coverage record say |
| `go test ./test/sitelinks` | A site page links to a page of the other language, a link written in the server's texts or on the home page leads nowhere, or a command or configuration differs between a page and its Spanish twin in more than comments and placeholders |
| `go run ./cmd/audit_doc_names` (`make audit-doc-names`) | An action ID or tool name written in served prose, the README, `docs/` or a site page is not in the catalog, or a catalog figure written by hand (`N actions`, `N domains`, `N operations`, `N meta-tools`, `one tool per action (N)`, in English or Spanish) in those pages or in a registry or marketplace listing (`server.json`, `plugin.json`, `lhm.plugin.json`, the package READMEs) differs from the catalog; pages a generator writes are left to its own check, and a figure about something else is listed with its reason in `cmd/audit_doc_names/figures.go` |

`make inventory` writes `docs/capabilities.md`, the full table of Arcane routes, their actions and their tools.

## The live end-to-end suite

The suite in `test/e2e` (build tag `e2e`) runs against a disposable Docker Compose estate of real Arcane **v3.5.0** instances. Nothing in it touches the host's Docker daemon: every Arcane instance manages a Docker-in-Docker daemon of the estate.

### The estate

| Service | Role |
| --- | --- |
| `docker` | Primary Docker-in-Docker daemon |
| `docker-swarm` | Second daemon, initialised as a single-node Swarm manager |
| `arcane-a` | Primary Arcane manager (`127.0.0.1:13552`); owns every agent environment |
| `arcane-b` | Independent second manager (`127.0.0.1:13553`), own database, users and keys |
| `arcane-agent` | Agent on `docker`, its tunnel forced to WebSocket |
| `arcane-edge` | Agent on `docker`, default transport (gRPC) |
| `swarm-agent` | Agent on `docker-swarm` (gRPC) |
| `podman-agent` | Podman engine with the agent binary beside it (gRPC) |

So manager a has five environments (`local`, `agent`, `edge`, `swarm` and `podman`). Arcane v3 has one kind of remote environment, an agent that dials the manager and keeps a tunnel open, so the legs differ by tunnel transport and by engine: the manager's own client, a WebSocket tunnel, a gRPC tunnel, a Swarm manager and a Podman host. The role names are the v2 estate's, so the scenarios keep their keys. Manager b exists for cross-manager scenarios.

`make e2e-up` (`test/e2e/scripts/up.sh`) goes from nothing to a provisioned estate with images cached: it starts the daemons and managers, initialises the Swarm, logs in to each manager and creates an API key, creates the four agent environments and mints a single-use enrollment token for each, starts the agents with their tokens (each enrolls on its first start and opens its tunnel), and waits until every environment is online and answers a container list. Meanwhile it loads the images the estate runs (`docker:28-dind` and Arcane's manager and agent) from the host into both daemons, so the scenarios that start agents, managers or daemons of their own use those copies and never pull them from their registry, whose rate limit a shared CI address reaches. The result is `test/e2e/.estate.json` (git-ignored, mode 0600: it holds live keys). Ports bind to loopback only.

The [estate README](https://github.com/jmrplens/arcane-mcp/blob/main/test/e2e/README.md) records how provisioning works on Arcane v3 and every gotcha measured, from v2.16.1 to v3.1.1: how agents enroll and which tunnel each uses, errors nested from agents, why the daemons are reached over TCP, how project bind mounts are made to resolve, and more.

### Every scenario on every surface

Scenarios are written once against `internal/surfacecall`, which drives arcane-mcp (by default the real binary, see below) through any surface with one call shape, and each runs as three subtests: `/dynamic`, `/meta` and `/individual`. They cover containers and images, Compose projects and their lifecycle, Git repositories and GitOps, templates and variables, networks and volumes, vulnerability scans, environments and agents, registries, backups, jobs, webhooks, the event feed and diagnostics, users, roles, API keys, OIDC and passkey settings, and the Swarm cluster, nodes, services, stacks, configs and secrets, on the remote environments as well as the local one.

### The ledger and `audit_e2e_gaps`

Every action a scenario calls is recorded, per surface, in `test/e2e/.ledger.json`. After the suite, `make test-e2e` runs `go run ./cmd/audit_e2e_gaps`, which compares the ledger with the catalog:

```text
e2e coverage: N/549 actions on all three surfaces, P partial, U untestable (listed), M not exercised
```

An action counts as covered when at least one call succeeded on **each** of the three surfaces. An action the estate cannot exercise would be listed with its reason in `test/e2e/untested.yaml`, which is empty today, and the audit accepts those. Any other action that is partial or not exercised is reported, and the command exits 1. `go run ./cmd/audit_e2e_gaps -list` prints every action's status.

### The coverage record

The committed `test/e2e/coverage-record.json` is the record of the live suite's stdio leg on a GitHub runner: per action and surface, whether it succeeded, which tests exercised it and whether a failure path was checked. `make check-e2e-coverage` needs no estate: it scans the scenarios for the actions they call, compares them with the catalog, `untested.yaml` and the record, and checks the generated [e2e coverage page](/arcane-mcp/testing/e2e-coverage/). An action used only in a cleanup does not count as covered. The record says which transport the run used and describes the host whose Docker ran the estate (operating system, kernel series, architecture, Docker version and cgroup version, never its name); the check fails on a record that was not made through the binary or does not describe its host. An action that fails only on a kind of host is declared as host-dependent: `backup.restore` works on cgroup v2 hosts such as GitHub's runners and not on cgroup v1 inside nested Docker, so a cgroup v1 run counts it host-dependent and a cgroup v2 run must succeed. That is why the committed record is CI's: `make e2e-coverage-adopt` downloads the coverage record of an `e2e.yml` run (the newest of a commit, `E2E_ADOPT_COMMIT`, whose SHA may be abbreviated to at least 7 hex digits when they name one commit in your clone or, failing that, on GitHub; or a named run, `E2E_ADOPT_RUN`, such as a release's) with `GITHUB_TOKEN`, only from a run that succeeded (by commit, the newest completed run must have, or the adoption is refused with its conclusion rather than taken from an older green run), holds it to that run's commit, records the run in it, judges it and writes it with the pages; the check refuses a committed record that names no GitHub Actions run, is not the stdio leg's or was not measured on cgroup v2. The coverage page links the recorded run only when anyone can open it; a run from before the project was published is named without a link. A run on your own machine folds into a local record beside it (`make e2e-coverage-record`, `test/e2e/coverage-record.local.json`, not committed), judged without those three rules.

The record credits a call as **asserted** only when the scenario required it to succeed (`Must`, `MustConfirm`), it did in a test that passed, and the server's own [audit record](/arcane-mcp/safety/#logs-and-audit-trail) of the call confirms that it ran that action on that surface with outcome `ok`. After every call the suite reads that record from the binary's stderr (or from the in-process server's audit logger) and keeps what it said in the ledger. Each action and surface is one cell, in the first of these states that applies: asserted, call only (a call succeeded, but none asserted: a plain `Call` whose answer the scenario read itself, or a `Must` no audit record confirmed), test failed, preview only (safe mode previewed it), cleanup only, error only, not called. An action is **covered** when it is asserted on all three surfaces, and **exercised** when it is asserted or called on all three but not asserted on each. The [e2e coverage page](/arcane-mcp/testing/e2e-coverage/) also counts levels as gitlab-mcp-server does: L1 asserted on any surface, L2 on the dynamic surface, L3 on all three. Since the credit rests on the audit record, its format is a contract: unit tests pin it where the server writes it and where the suite reads it, so a change to it fails `make check` rather than the live run.

A subtest that skips must be declared: `-check-record` fails a record with a skip that no entry of `skipDeclarations` (`cmd/audit_e2e_coverage/skips.go`) excuses by its test, a fragment of its reason and a category, and an entry that is not marked intermittent and matched no skip, as gitlab-mcp-server's skip gate does. The entries are the elicitation scenario, which needs the binary and so skips in process, and two scenarios on a shared engine that skip one step when other scenarios' resources are in its way (`podman_pod.prune`, which Arcane sends unfiltered, and `s3_destination.sync`, which replaces every destination of manager b); every other skip in the suite guards against an estate that is not as provisioned, and fails the record. A skipped top-level test is judged the same way. So that every skip carries its reason to the record, `make check-e2e-coverage` also refuses a skip through a `*testing.T` (`Skip`, `Skipf` or `SkipNow` on a test's own `t`, on a nested `t.Run`'s, or on a scenario's embedded `t.T`): scenarios skip through their `T`'s `Skip` and `Skipf`, and an exception would have to be declared, with its reason, in `rawSkipAllowed`, which holds none.

`test/e2e/coverage-floor.json` is a floor that only rises, as gitlab-mcp-server's asserted floors: `make check-e2e-coverage` fails a committed record with fewer covered actions, and `make e2e-coverage-adopt` refuses such a record and raises the floor to each record it adopts. Run `make gen-site-stats` after an adoption: this site shows the record's figures, and `make check` fails while they are stale. The floor file is committed: a check without it fails, and only adoption writes a first one. CI's `Ratchets` job fails a pull request whose `covered` or `modes` is below that of its merge base with the base branch (`make check-ratchets` runs the same comparison before you push; it reads git, so commit first). The floor is the adopted count exactly, with no allowance: a healthy run in which an outside service did not answer (registry.getarcane.app for `template.download`) loses that action's credit and is refused, and the adoption says so; dispatch `e2e.yml` again rather than lowering the floor. A record folded before this credit existed (schema 1) asserts nothing: it is still read, its successes counted as calls only, and adoption refuses one. While the floor is 0 the check only notes it, so the tree can carry it until the first adoption; once an adoption has raised the floor, a schema 1 record fails the check, so a revert to the old record cannot pass.

An asserted call says that the action succeeded, not that the scenario looked at what it did. Scenarios check the effect: the answer's fields, or a later read that sees the resource created, changed or gone. A depth audit of 2026-12-22 read every site where a write or destructive action's answer was thrown away; each is followed by such a read, except the calls of `image.prune` and `volume.prune`, which then had nothing to remove. As actions, only those two, `container.processes`, `container.stats`, `container.commit` and `volume_backup.discover`'s import (it only ever found every snapshot recorded) were never observed; `network.prune`, `system.prune_all` and the lifecycle states were already checked by other scenarios. The scenarios now make something to prune or import and check that it went or came, and the shallow call sites of the others check the effect too. Where the estate cannot show an action's effect (an auto-update run with no labelled container, a template registry Arcane only reaches on the internet), the action's scenario says so.

### Read-only, safe mode and output schemas

Two sweeps call every mutating action of the catalog on each surface through the run's transport, with the action's written example call: in read-only mode each is withheld as [Safety](/arcane-mcp/safety/#read-only-mode) documents, and in safe mode each answers the preview, an error result that says NOT EXECUTED. Neither may let a mutating request reach Arcane: the sweeps' servers reach the manager through a counting proxy that fails the test on any request other than GET or HEAD and on any request on the route of a mutating action, taken from the catalog (a few mutating actions send a GET: the two image update checks, which store their result, `upload.session_download`, which deletes the session, and the WebSockets of `container.exec` and `container.attach`), and Arcane's event log must show no event of the sweep's user. They need no fixture and take about 4 seconds. Every mutating action has an example call, so each one is previewed; an action without one would stop at argument validation instead, and the test would have to name it with the reason.

Every run also holds each successful result to its action's [output schema](/arcane-mcp/reference/output-schemas/), and a misfit fails the run, printing one line per misfit (action, JSON Pointer, what was expected and what came, the surfaces, a sample). So does an action the run saw succeed with no result checked, so the check cannot pass by checking nothing; a unit test with no estate runs the real server against a fake Arcane that sends wrong types and holds both modes to finding them in the server's own note. By default the server runs as users run it, output schemas on, and the suite looks for the note the server adds when it had to send part of a result as null; with `E2E_VALIDATE_OUTPUT=1` the suite turns output schemas off and checks Arcane's values itself. The weekly run's stdio leg does the first and its http leg the second, so a release, which calls that workflow, is blocked by a misfit on either.

### Prompts, completions, resources and elicitation

`test/e2e/suite/capabilities_test.go` exercises what the server serves beside its tools, against the estate and on every surface. It sets up a container, a running Compose project, an image and a volume on the local environment and a service on the Swarm one, then gets each of the 7 prompts with those values as arguments (each value quoted in the Arguments section, the first action named as the surface spells it, a value that is not an identifier refused with invalid params), completes each of the 22 completion targets of prompt arguments and resource-template variables to them, and reads each of the 7 resource templates filled with them. It reads `arcane://tools` in the default, read-only and safe modes and holds it to the catalog the server serves in that mode and to the tools it lists, and to facts written in the test rather than taken from the server's code: in read-only mode no entry changes state and there are fewer than by default, in safe mode as many as by default. It reads one action's detail (a withheld one in read-only mode says so), holds prompts/list to a written list per mode (read-only mode drops `rollback_service` and `backup_volume`), resources/list to the scenario's tables of static resources and guides, and reads the 4 guides, each naming the surface's own tool. Last, a client that answers the confirmation question runs `volume.delete` without `confirm` on each surface: decline leaves the volume, accept deletes it, and the server's audit record of each call says `outcome=declined` (reason `decline`), then `outcome=ok`. Over stdio it does so on both protocol versions (the question in the call's result on 2026-07-28, an `elicitation/create` request before it); a stateful HTTP endpoint serves only the second. In process (`E2E_TRANSPORT=inproc`) the elicitation scenario is skipped.

`make check-e2e-coverage` holds the scenario to the server: `audit_e2e_coverage -static` lists the prompts, resources, resource templates and completion targets of the real server and fails on one that is not in the scenario's tables: only a string literal inside one of the table variables of `capabilities_test.go` names a capability, so a stray literal elsewhere names nothing. The scenario keeps a table of each kind and checks it against what the server lists, so a new prompt, resource or argument fails both the static check and the live run until a case is written for it.

### HTTP deployment modes

`test/e2e/suite/http_modes_test.go` runs one scenario per HTTP deployment mode against the estate, each starting the real binary over Streamable HTTP with that mode's settings, whatever transport the rest of the run uses, and calling actions through it on the dynamic surface:

- `TestHTTPMode_APIKey` (`ARCANE_MCP_HTTP_AUTH=apikey`): the Bearer is manager a's real API key, which Arcane checks, and `auth.me` answers as its user; a key Arcane does not know is refused with 401, twice, and the third attempt from the same address is 429 (`ARCANE_MCP_HTTP_AUTH_MAX_FAILURES=2`).
- `TestHTTPMode_Instances` (`ARCANE_URL=a=...,b=...` with a key per instance): `X-Arcane-URL` routes one session to each manager, and `environment.list` differs (manager a's agent environments are not manager b's); a request without the header is 400, one naming an unlisted instance 403.
- `TestHTTPMode_Endpoint` (no `ARCANE_URL`): the client names manager a in `X-Arcane-URL` with its key and the calls answer as its user; with `ARCANE_MCP_HTTP_ARCANE_NETWORKS=loopback`, where the estate publishes its managers, a private address is refused with 403 before anything is dialed, and manager a's key named with manager b is refused by b (401).
- `TestHTTPMode_Stateless` (`ARCANE_MCP_HTTP_STATELESS`): calls work with no session, and the GET stream answers 405.
- `TestHTTPMode_TLS` (`ARCANE_MCP_HTTP_TLS_CERT` and `_KEY` with a certificate generated for the run): a client that trusts it calls through HTTPS, and plain HTTP on the same address gets no MCP answer.

In process they skip, since there is no binary. `audit_e2e_coverage` holds them as required cells: `-static` fails when the suite lacks one of these five scenarios, and `-check-record` fails when the record credits asserted calls of some of them but not of all, or of none once an adopted record has credited them: adoption writes how many it credits into `test/e2e/coverage-floor.json` (`modes`), which only rises. Until then a record that credits none predates them and gets a note.

### Through the real binary

`make test-e2e` builds the `arcane-mcp` binary once and runs every scenario through it over its stdin and stdout, so startup, configuration loading and the stdio transport are exercised against the estate on every run. `E2E_TRANSPORT=http` runs the same scenarios through `arcane-mcp --http`, with a Streamable HTTP session per scenario and surface. `E2E_TRANSPORT=inproc` builds the server inside the test process instead, which is quicker to debug but skips the binary, so the coverage record refuses it. The scenarios, the ledger and the audit stay the same.

## Transport tests

Two modules drive the real binary the way an MCP client does. They need no Arcane, no credentials and no Docker: calls that reach Arcane go to a fake served by the test.

| Command | Module | What it checks |
| --- | --- | --- |
| `make test-e2e-stdio` | `test/e2e/stdio` (tag `stdioe2e`) | Handshake, server info and protocol versions; the tool list on each surface against the catalog (read-only, exclusions); a call on each surface; the `arcane://tools` resources, and the data resources and guides read through the fake Arcane ([Resources](/arcane-mcp/reference/resources/)); stdout carries only JSON-RPC while logs go to stderr; configuration from `~/.arcane-mcp.env`, the file `ARCANE_MCP_ENV_FILE` or `--env-file` names (the flag winning), the environment and flags, in that order of precedence, and none from a hostile `.env` in the working directory, which is only reported; refusal of a bad configuration with a message and a non-zero exit; confirm, read-only and safe mode; destructive calls confirmed through elicitation (decline and accept) with their audit records; session renewal after a 401; a clean exit on stdin EOF (after answering a call still in flight), SIGTERM and SIGINT |
| `make test-e2e-http` | `test/e2e/http` (tag `httpe2e`) | Session lifecycle (`Mcp-Session-Id`, calls, `DELETE`); the optional bearer token (`ARCANE_MCP_HTTP_TOKEN`) and per-client keys (`X-Arcane-API-Key`); the localhost `Host` check; how malformed requests and wrong methods are answered; isolated concurrent sessions; `/healthz`; shutdown on SIGTERM, idle, with a client connected, and with a call in flight that is allowed to finish |

Each target builds the binary once into a temporary directory and passes it on as `E2E_SERVER_BINARY`. The `Cross-platform` workflow runs both modules on Linux, macOS and Windows too. Windows has no SIGTERM, so there the HTTP module's shutdown checks send a CTRL_BREAK to the server's own process group, which Go delivers to the server as an interrupt, one of the two signals it stops on, as gitlab-mcp-server does; the unix socket test is skipped there.

With `E2E_COVER=1` (on these targets and on `make test-e2e`) the binary is built with `-cover`, every server the run starts writes its counters as it exits, and `scripts/e2e-cover-report.sh` prints the binary's statement coverage per package and in total and leaves the merged profile in `test/e2e/.cover.out`. The weekly live run always does this and shows the figure in its job summary. It is a figure, not a gate: no floor applies.

## Condition coverage and mutation testing

Beyond the statement coverage gate, `make coverage-conditions PKG=./internal/toolutil` (gobco) reports every boolean condition a package's tests never evaluate both ways, and `make coverage-mutants PKG=./internal/toolutil` (gremlins) mutates the package and reports the mutants its tests let live. Both run on demand, locally or through the `conditions` workflow.

The `conditions` workflow also runs every Monday over a fixed list of packages, conditions only and report-only (no gate, no mutation run); dispatch it with `mutants=true` for mutation runs.

gremlins' survivors are re-checked by hand, because gremlins never runs a mutant in a constant or package-level variable initializer (Go's coverage profile has no block there, so it reads NOT COVERED; before v0.7.0 a `case` expression read NOT COVERED too), and a mutant that lives is worth confirming in a run of its own. `make coverage-mutants-hand PKG=./internal/config REPORT=gremlins.txt`, with the output of `make coverage-mutants` saved to `gremlins.txt` (its JSON report works too), applies each LIVED and NOT COVERED mutant alone in a scratch copy of the module, runs the package's tests on it (`go test -failfast`, which runs `go vet`), and prints KILLED, LIVED, NOT VIABLE (it does not build, or `go vet` refuses it) or NOT APPLIED for each. A mutant is applied the way gremlins applies it, through the AST and `go/printer`, which adds the parentheses the new precedence needs: the first `&&` of `a && b && c` turned into `||` is `(a || b) && c`, not `a || b && c`; `MUTANT_WORKERS` sets how many run at once. Some code is run only by the transport modules, which a package's own tests do not reach: the e2e harness's launcher over HTTP, say. `HAND_TRANSPORT=1` runs each mutant the package's tests leave alive against them too, as `make test-e2e-transport` does: the binary is built from the mutated copy and `test/e2e/stdio` (tag `stdioe2e`) and `test/e2e/http` (tag `httpe2e`) run on it; a mutant they kill is KILLED with the module named (`KILLED ... by test/e2e/http`).

**A change that touches a package** (decision D48) keeps its conditions evaluated both ways as they were or better, runs gremlins on the files it changed, and triages every survivor: killed by a new test, or recorded as equivalent, with its reason, in the pull request, and in [What is left, and why](#what-is-left-and-why) when its kind is new there. The aim is not a literal zero, for the reasons above.

```bash
make coverage-conditions PKG=./internal/toolutil
make coverage-mutants PKG=./internal/toolutil CHANGED=auto MUTANT_REPORT=mutants.txt
make coverage-mutants-hand PKG=./internal/toolutil REPORT=mutants.txt
make coverage-mutants-hand PKG=./test/e2e/harness REPORT=mutants.txt HAND_TRANSPORT=1
```

`CHANGED=auto` takes the package's files changed against `origin/main` (else `main`; `CHANGED=<ref>` names another), `FILES="a.go b.go"` names them, and `MUTANT_BLOCK_FILES=3` splits them, or the whole package, into blocks. In this block mode gremlins runs one block at a time, each with a build cache of its own that is deleted when the block ends (each mutant builds in a fresh copy of the module, so a whole package once added some 20 GB to the shared cache), a block does not start with less than 6 GB free, and one report covers every block, per file and in total.

A mutant can make a loop endless and allocate on every pass, and its deadline does not stop it before it has taken the memory of the machine. On Linux, `make coverage-mutants` and `make coverage-mutants-hand` therefore give each process a mutant runs in at most 8 GiB of address space: such a mutant fails its test and reads KILLED. `MUTANT_MEMORY_MAX=4` sets another ceiling in GiB, and `0` sets none. The ceiling is per process, so two workers can use twice as much.

### Current figures

Unit tests cover 98.5% of the statements of `internal/...` and `cmd/...` (measured on 2026-12-22). The table gives the conditions of the main packages that their own tests evaluate both ways, as last measured in December 2026 with gobco v1.3.4. What is left in each is explained below.

| Package | Conditions evaluated both ways | Left |
| --- | ---: | ---: |
| `internal/arcane` | 463 of 472 | 9 |
| `internal/completions` | 174 of 174 | 0 |
| `internal/config` | 741 of 746 | 5 |
| `internal/openapi` | 586 of 604 | 18 |
| `internal/prompts` | 93 of 94 | 1 |
| `internal/resources` | 132 of 136 | 4 |
| `internal/toolutil` | 3083 of 3104 | 21 |
| `internal/tools/container` | 93 of 94 | 1 |
| `internal/tools/dynamic` | 185 of 188 | 3 |
| `internal/tools/livestream` | 246 of 248 | 2 |
| `internal/wiring` | 1010 of 1028 | 18 |

The mutants were measured with gremlins v0.8.0, over whole packages or over the files a change touched, and every mutant that gremlins did not kill was run again by hand. The tests kill every one that changes what the code does, except the known gaps listed below. The mutants that remain are equivalent: no test can tell them from the original code. A mutant that times out counts as detected, because it makes a test wait until its deadline. A mutant that does not compile (often a `+` between two strings turned into `-`) counts as neither.

A run is slow. With two workers on four shared cores, `internal/toolutil` and `internal/wiring` took more than an hour each, and most other packages take a few minutes.

### What is left, and why

**Equivalent mutants**, by kind:

- **Sorts by a key that never ties**, so `<` and `<=` give the same order: the catalog by action ID, the routes of an action, the operations of the OpenAPI document by path and method, the entries of the generated files by name.
- **A limit set to the value it already has**: `limit > maxLimit` in `find`, `seconds > MaxStreamSeconds` in the stream window, `ActionTimeout < Timeout` in `config`, lists cut to the length they already have, and the 1,000 at which `cmd/gen_site_stats` changes its rounding step, which both steps leave as it is.
- **An empty value that does nothing**: `len(x) > 0` against `>= 0` before a loop, a copy or a merge, such as the query of `Client.URL` in `arcane`, the parameter notes of an action and the conditions of a route. A field path that starts with a separator, in `toolutil`, is of this kind too: it names no argument, however it is split.
- **Capacity hints** in `make`, which change how memory is reserved and nothing else.
- **Positions and depths in the code and text scanners.** Two statements, or a figure and the word it follows, never start at the same place, a YAML mapping always has an even number of nodes, and a depth limit that exists to stop a cycle can move by one level.
- **Characters and paths refused either way**: DEL against `unicode.MaxASCII`, and `filepath.Separator` beside `/` on Linux, where both are the same byte.
- **Times that never decide**: the timeout of a dialer whose callers all set a shorter deadline, and the polling intervals of the test harness.
- **A guard whose division gives the same answer**: `measured > 0` against `>= 0` in `cmd/audit_tokens`. A figure divided by a measurement of zero is infinite or not a number, and neither is within the tolerance.
- **A guard whose fall-through gives the same answer**: `sameValue` in `toolutil` tells strings, numbers and other kinds apart first, and two values of different kinds are unequal without that step too.
- **A guard that always holds**: a text download in `toolutil` always has a content type and a size to show, so its `len(rest) > 0` is never false.
- **A list read only where both forms fill it alike**: `cmd/audit_e2e_coverage` lists the tests that called an action outside a cleanup, and reads the list only for an action without cleanup calls, where every recorded test has a call.
- **The brand generator** (`cmd/gen_brand`). Its only input is its fixed design, and a test compares all its output with the committed files, so a mutant that lives leaves every file as it was.

**Known gaps**, which are not equivalent:

- In `wiring`, a check at the end of stdin protects against a write that still holds the lock of stdout. A test would have to stop the scheduler at that instant.
- In `toolutil`, a progress notification sent at the exact instant its interval ends. The code reads the system clock, so a test cannot produce that instant.
- In `config`, a list of keys or tokens made only of commas (`ARCANE_API_KEY=,`), which no configuration means.

**Conditions with one outcome only:**

- **Errors that cannot happen**: writing to a buffer in memory, encoding a JSON value that was just decoded, compiling a schema that was compiled before.
- **Defensive checks** that production code never triggers: the stdio writer never receives an empty message, and the HTTP limits receive a request without a body only from a test.
- **Combinations refused earlier**: an action that is destructive but does not change state, which the catalog refuses, or a trusted unix proxy without a header, which the configuration refuses.
- **Other platforms**: conditions of the test harness on `runtime.GOOS` that are true only on Windows, where the `Cross-platform` workflow runs the tests.
- **A limit of the tool**: gobco does not record the panic branch of `SchemaFor`, although `TestSchemaFor_UnsupportedType_Panics` takes it.

A change that leaves a mutant or a condition of a new kind adds it to this list, in English and in Spanish.

## Fuzzing

The code that reads untrusted input has native Go fuzz targets, each asserting a property rather than only the absence of a panic: the stdio filter (every line is passed whole or answered, and the SDK never ends the session), the request-id recovery of HTTP refusals, the Markdown renderer on arbitrary JSON (no control byte, ANSI sequence, tag or link survives, tables keep their shape, the structured content is untouched), the OpenAPI schema derivation, the binding of arguments to path, query, headers, cookies and body (they decode back to the arguments), the progress-stream summary and the live-stream frames (SSE events, log lines, terminal sequences, `container.exec` framing). `make fuzz` runs each target for 30 seconds (`FUZZTIME=10m` for longer, `FUZZ=<name>` for some of them); plain `go test` replays only their seeds and the inputs committed under `testdata/fuzz`.

## Model evaluation

How well language models use these tools is measured against a corpus of natural-language tasks; see [Model evaluation](/arcane-mcp/testing/model-evaluation/).

## In CI

The CI workflow runs the unit tests with the race detector and the coverage gate, checks `go mod tidy`, compiles the e2e suite (`go vet -tags e2e`), runs the generator check, the 1:1 audit and the tool-reference check, cross-compiles for Linux, macOS and Windows on amd64 and arm64, runs golangci-lint and govulncheck, scans every lockfile with OSV-Scanner (any advisory not set aside in `osv-scanner.toml` with a reason and a review date fails it, and so does any malicious-package `MAL-` advisory, which nothing sets aside; `make check-dependency-vulns` runs the same scan locally), installs the hash-pinned tools of the PyPI upload as a release does (`scripts/upload-pypi.sh --install-only`), builds this documentation site and checks the built pages (headings, names of links and buttons, ARIA references to elements that exist, a Markdown version of each page, script policies, structured data, valid HTML), and checks the e2e coverage record and the model-evaluation corpus and record offline. It runs on every pull request and every push to `main`, and its last job, `CI verdict`, fails unless every other job passed; a job that judges only pull requests may be skipped on other runs. The `fuzz` workflow runs every fuzz target for 30 seconds on the same events and for 20 minutes once a week. The weekly `e2e` workflow runs the live suite twice, through the binary over stdio (output schemas on, as users run it) and over Streamable HTTP (validating the output schemas), each on a GitHub runner with its own Docker-in-Docker estate, and uploads each folded coverage record and output-schema report; a misfit to an output schema fails either leg. The release workflow calls it on the tagged commit and builds nothing until both legs pass. The weekly `vulns` workflow asks the advisory databases again when nobody pushes: govulncheck over the source and over the six release binaries built as the release builds them, the OSV scan, and Trivy over the published container image (`latest` resolved to its digest, for linux/amd64 and linux/arm64) and over the one built from the commit. The run's summary names each published digest and its verdict, and a registry that does not answer fails the run.

No test recovers a hardware fault (a nil dereference caught by `recover`): on Windows, Go's recovery from one can overwrite heap memory next to the goroutine stack on Intel hosts with AMX ([golang/go#81238](https://github.com/golang/go/issues/81238)), which once made the Windows run fail with garbled schema text in an unrelated test. Tests that check panic recovery panic in software instead (`panic(...)`, or a transport whose `RoundTrip` panics).

### The documentation site's headers

This site is a GitHub Pages build served through Cloudflare. Pages lets a site set none of its own response headers, and the build sets none either, so every security header comes from the Cloudflare response header rule for `docs.jmrp.io`, which only the owner can change. The `pages` workflow builds the site on every run and deploys it only when the repository variable `PAGES_ENABLED` is `true`, so a fork without a Pages site skips the deploy. After each deploy, the `headers` job of the `pages` workflow runs `go run ./cmd/audit_site_headers` on the published root and on one deep page (`es/reference/tools/`), with the workflow's read token only. A header that is missing or permissive fails the job, with the value to set as an error on the run. The site is already live by then, so a failure is a regression to fix in Cloudflare, not a deploy to roll back. A page that cannot be fetched is retried while the deploy propagates.

| Header | Value the rule sets | Refused |
| --- | --- | --- |
| `Content-Security-Policy` | `default-src 'self'; script-src 'self' 'unsafe-inline' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' data: https://img.shields.io https://cursor.com https://kiro.dev https://files.lmstudio.ai; font-src 'self' data:; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'; report-uri https://jmrp.io/csp-report` | No script directive, scripts from any host or `'unsafe-eval'`, plugins not `'none'`, no `frame-ancestors` or one that admits any host |
| `Strict-Transport-Security` | `max-age=31536000; includeSubDomains; preload` | No readable `max-age`, or under a year |
| `X-Content-Type-Options` | `nosniff` | Anything else |
| `X-Frame-Options` | `DENY` | A value that refuses no frame (`ALLOW-FROM`, `ALLOWALL` alone) |
| `Referrer-Policy` | `strict-origin-when-cross-origin` | `unsafe-url`, `no-referrer-when-downgrade`, or no policy a browser knows |
| `Permissions-Policy` | `camera=(), microphone=(), geolocation=(), payment=(), usb=()` | Empty, a member that does not parse, or a feature granted to every origin |

That policy has to allow every inline script, because Starlight writes some and one rule serves every site of the domain. So each built page also carries a policy of its own, in a `<meta>` element, that allows only the inline scripts it was built with, by hash; a browser enforces both. `pnpm run check` in `site/` fails on a page without it, or with a script it does not name.

All six were served on 2026-11-02 by the root, deep pages and the 404 page, so all six are required. `go run ./cmd/audit_site_headers` with no flags checks the published site from anywhere.

### The documentation site's structured data

Each page of this site describes itself in schema.org terms (JSON-LD): the page and its place in the site, the software and who maintains it, and on the [FAQ](/arcane-mcp/faq/) its questions and answers. The two home pages have the whole description of the software and of the maintainer, the same in both, with the software's texts in English and in Spanish; the others name them.

The build takes the maintainer's description from the document his own site publishes ([`person.jsonld`](https://github.com/jmrplens/jmrp.io/blob/main/public/identity/person.jsonld)), on GitHub, and keeps no copy. It asks again after a network error or a busy answer, and after four attempts, or with a document that is not the `Person` `https://jmrp.io/#person`, it fails and publishes nothing, so building the site needs access to `raw.githubusercontent.com`. The version is the newest release of the [changelog](/arcane-mcp/changelog/), and the figures are counted from the code.

`pnpm run check` in `site/` fails on a page whose data does not parse, refers to something the page does not describe, is about another page or in another language, or names another maintainer, and when two pages say different things of the software, the site or the maintainer. CI runs it on every pull request, and the `pages` workflow again before it publishes, because the maintainer's document may have changed since. `site/README.md` says where each value comes from.
