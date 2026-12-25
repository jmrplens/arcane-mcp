# arcane-mcp: agent quick reference

MCP server in Go (1.27.5) that exposes every capability of
[Arcane](https://github.com/getarcaneapp/arcane) (Docker management) as
catalog actions over three tool surfaces: `dynamic` (default:
`arcane_find_action` / `arcane_execute_action`), `meta` (`arcane_<domain>`)
and `individual` (`arcane_<domain>_<action>`). Architecture follows
jmrplens/gitlab-mcp-server (catalog-first).

## Read first

| Where | Why |
| --- | --- |
| `docs/architecture.md` | Catalog, surfaces, execution, parity checks |
| `docs/decisions.md` | The design decisions the code cites (`D5`, `D7`, ...) |
| `docs/help-metadata.md` | How to write an action's parameter notes, example call and next steps (D59) |
| `docs/domain-overviews.md` | How to write a domain's overview and sample questions for the tool reference (`internal/domaindocs`) |
| `docs/http.md` | HTTP mode: request path and layer order, refusals, per-key state, adding a limit |
| `test/e2e/README.md` | The Docker-in-Docker estate and its gotchas |
| `site/README.md` | Bilingual docs site rules |

## Hard invariants

- **1:1 parity.** Every Arcane OpenAPI operation and non-OpenAPI route maps
  to one catalog action or is allowlisted with a reason
  (`api/coverage-allowlist.yaml`). `make audit-1to1` gates CI.
- **Catalog-first.** Actions are declared in `api/actions.yaml` (+
  `api/extra-routes.yaml`), generated into
  `internal/tools/<pkg>/zz_generated_actions.go` by `make generate`, and
  refined in the hand-owned `internal/tools/<pkg>/actions.go` overlay. Never
  register MCP tools anywhere else, never edit `zz_generated_*`.
- **Safety.** Anything that deletes or replaces state is destructive
  (`confirm: true`); read-only and safe mode are enforced in the catalog and
  `toolutil.Dispatch`, the one path every surface uses.
- **No secrets in the repo.** `.estate.json`, `.edge.env`, `.env` are
  ignored; API keys are passed through the environment only.
- English for every committed artefact except the Spanish twin pages of the
  site; conventional commits, each signed off by its author (`git commit -s`,
  the Developer Certificate of Origin; `make check-dco`).
- **A copyright and license header in every source file.** Each source
  file opens with `Copyright (c) 2026 José M. Requena Plens` and
  `SPDX-License-Identifier: MIT` as comments of its language, a Go file with
  a blank line before its package clause or build constraint.
  `make fix-file-headers` writes them into a new file and
  `make check-file-headers` (in `make check`) is the gate; generators write
  them themselves; `docs/file-headers.md` says which files and where.
- **Touched packages (D48).** Keep `make coverage-conditions PKG=...` as it
  was or better, run `make coverage-mutants PKG=... CHANGED=auto` (block mode)
  and triage every survivor with `make coverage-mutants-hand`: a new test, or
  an equivalent recorded with its reason in the pull request, and in the list
  of what is left on the testing page (`site/src/content/docs/testing.md`)
  when its kind is new there.

## Commands

```bash
make check                 # generated code, tool reference, 1:1 audit, vet, unit tests
make cover                 # coverage as CI computes it (gate: 90%)
make lint                  # golangci-lint --build-tags e2e,stdioe2e,httpe2e
make generate              # after editing api/*.yaml
make inventory             # docs/capabilities.md
make gen-tool-reference    # site/src/content/docs/{,es/}reference/tools
make gen-site-stats        # site/src/data/stats.json, the figures the site shows
make e2e-up && make test-e2e && make audit-e2e && make e2e-down   # one estate per machine: do not run two at once
ARCANE_URL=http://<arcane> make update-spec   # new Arcane release: use a disposable Arcane, never a production one
```

## Adding or changing an action

1. Arcane changed → `make update-spec`, name new operations in
   `api/actions.yaml` (`list/get/create/update/delete`, never `remove`), set
   `destructive`/`mutating` overrides, `make generate`.
2. Behaviour the generic executor cannot handle → a `Handler` (and
   `InputSchema`) in the domain overlay; shared stream helpers live in
   `internal/tools/livestream`.
3. Usage notes, aliases and related actions in the overlay, and the
   hand-written help (D59): parameter notes, an example call and next steps
   (`docs/help-metadata.md`; `make discovery DOMAIN=<domain>` lists what is
   missing, `make discovery-baseline DOMAIN=<domain>` shrinks that domain's
   `docs/discovery-baseline/<domain>.json`, `make check-discovery` holds
   every file); regenerate the reference and inventory.
4. Unit tests (httptest) and an e2e scenario on all three surfaces; update
   `test/e2e/untested.yaml` only for what genuinely cannot run, with a reason.
