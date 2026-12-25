# Contributing to arcane-mcp

Thanks for helping. This file covers how to build, test and change the
project; [AGENTS.md](AGENTS.md) is the short reference for its invariants and
[docs/architecture.md](docs/architecture.md) explains the design
([docs/http.md](docs/http.md) the HTTP transport).

## Requirements

- Go 1.27.5 (`GOTOOLCHAIN=go1.27.5` works with an older host Go).
- [golangci-lint](https://golangci-lint.run/) v2 for `make lint`.
- Docker with Compose, only for the e2e estate.
- Node 26 (26.15.0 or later, `site/.node-version`) and pnpm, only for the documentation site (`site/`).

## Build and test

```bash
make build    # dist/arcane-mcp
make check    # generated code and tool reference current, 1:1 audit, go vet, unit tests
make lint     # golangci-lint --build-tags e2e,stdioe2e,httpe2e (must report 0 issues)
make cover    # coverage.out, as CI computes it (CI fails below 90%)
make fuzz     # every fuzz target for 30 s (FUZZTIME=10m, FUZZ=<name>)
```

Unit tests use `httptest`; they never need a running Arcane.

The e2e suite runs against a disposable Docker-in-Docker estate of real
Arcane instances (two managers and four agents, one of them on a Swarm node
and one on Podman), described in [test/e2e/README.md](test/e2e/README.md):

```bash
make e2e-up       # start and provision the estate
make test-e2e     # the live suite (behind the e2e build tag)
make audit-e2e    # which catalog actions the run exercised
make e2e-down     # remove everything, volumes included
```

## Conditions and mutants of a touched package

A change that touches a package keeps its condition coverage and triages its
mutants (decision D48 in [docs/decisions.md](docs/decisions.md)). Install gobco and gremlins once
(see `mk/coverage.mk`), then:

```bash
make coverage-conditions PKG=./internal/toolutil   # as it was or better
make coverage-mutants PKG=./internal/toolutil CHANGED=auto MUTANT_REPORT=mutants.txt
make coverage-mutants-hand PKG=./internal/toolutil REPORT=mutants.txt
```

`CHANGED=auto` mutates only the package's files changed against `origin/main`
(else `main`), in blocks (`MUTANT_BLOCK_FILES=3` sets the size; `FILES="a.go
b.go"` names them), each block with a build cache of its own that is deleted
when it ends. Every mutant the last command still reports as LIVED is either
killed by a new test or recorded as equivalent, with its reason, in the pull
request, and in the list of what is left on the
[testing page](site/src/content/docs/testing.md) when its kind is new there.
The aim is not a literal zero: gremlins never runs mutants in `case`
expressions or constant/variable initializers, and equivalent mutants exist.

## Adding or changing an action

The catalog is the only place tools come from (catalog-first):

1. Declare the action in `api/actions.yaml` (or `api/extra-routes.yaml` for a
   route outside Arcane's OpenAPI document). Names use
   `list/get/create/update/delete`, never `remove`. Anything that deletes or
   replaces state is `destructive` and needs `confirm: true` from callers.
2. Run `make generate`. It writes
   `internal/tools/<domain>/zz_generated_actions.go`; never edit a
   `zz_generated_*` file by hand.
3. Refine the action in the domain's hand-written `actions.go` overlay:
   usage notes, aliases, related actions, and a `Handler` only when the
   generic executor cannot do the job.
4. Regenerate the derived files: `make gen-tool-reference` (site reference,
   English and Spanish), `make gen-site-stats` (the figures it shows)
   and `make inventory` (`docs/capabilities.md`).
5. Add unit tests and an e2e scenario that runs the action on all three
   surfaces. List it in `test/e2e/untested.yaml` only when it genuinely
   cannot run, with the reason.

Every Arcane operation must stay mapped to an action or be allowlisted with
a reason in `api/coverage-allowlist.yaml`; `make audit-1to1` enforces this
in CI. For a new Arcane release, follow
[Upgrading to a new Arcane release](https://docs.jmrp.io/arcane-mcp/architecture/#upgrading-to-a-new-arcane-release)
(`ARCANE_URL=... make update-spec`, then `make generate`), with the URL of a
disposable Arcane of that release, never a production one.

## Documentation

User documentation lives in the bilingual site under `site/` (see
[site/README.md](site/README.md)): every English page has a Spanish twin under
`site/src/content/docs/es/`, and both change together. Everything else that
is committed is written in English.

## Copyright and license headers

Every source file opens with these two lines, written as comments of its
language:

```go
// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT
```

A shebang, an encoding declaration, a Dockerfile parser directive or a CSS
`@charset` rule stays above them, an Astro component carries them inside its
frontmatter, and a Go file keeps a blank line after them. `make
fix-file-headers` writes them into a new file, `make check-file-headers` (part
of `make check`) fails a file without them, and a generator that writes source
writes them itself (`cmd/gen_actions`). A file somebody else wrote keeps its
own notice and is not stamped with this one.
[docs/file-headers.md](docs/file-headers.md) lists the files and where each
kind carries the lines.

## Commits and pull requests

- [Conventional Commits](https://www.conventionalcommits.org/):
  `feat(tools): ...`, `fix(e2e): ...`, `docs(site): ...`, `chore: ...`.
- No AI attribution in commit messages (no `Co-Authored-By` or
  "Generated with" trailers).
- Every commit is signed off by its author (`git commit -s`), which certifies
  the [Developer Certificate of Origin](#developer-certificate-of-origin) for
  it; `make check-dco` says which are not.
- Never commit secrets: API keys are passed through the environment, and
  `.env`, `test/e2e/.estate.json` and `test/e2e/.edge.env` are git-ignored.
- Before opening a pull request, `make check` and `make lint` pass; the pull
  request template lists the rest.
- A pull request does not loosen a ratchet: the e2e floor's `covered` and
  `modes` (`test/e2e/coverage-floor.json`) only rise, by
  `make e2e-coverage-adopt`, and the number of open domain overviews
  (`go run ./cmd/gen_tool_reference -open`) only falls. Run
  `make gen-site-stats` after an adoption: the site shows the record's
  figures, and `make check` fails while they are stale. CI's `Ratchets` job
  compares both with the merge base of the pull request's base and head;
  `make check-ratchets` does it before you push (commit first: it reads git).
- SonarCloud analyses the pull requests into `main`. For one from a fork the
  result comes later than the other checks, or not at all: the analysis starts
  when the `SonarCloud` workflow has measured the coverage and the maintainer
  has approved that commit, and each new push needs a new approval. It is not a
  required check. A fork's pull request with symbolic links or submodules is not
  analysed, and a change it makes to `sonar-project.properties` counts only
  once it is on `main`.
- A pull request becomes one commit on `main`. GOVERNANCE.md says
  [how a change reaches `main`](GOVERNANCE.md#how-a-change-reaches-main) and
  which checks it needs.

## Reporting an issue

Choose the template that fits when you open an
[issue](https://github.com/jmrplens/arcane-mcp/issues/new/choose):

- **Bug report**, when arcane-mcp does something wrong.
- **Feature request**, for something it does not do yet.
- **Documentation**, when a page is wrong, missing or hard to follow.

If the same request fails when you send it to Arcane without arcane-mcp, the
bug is in Arcane: report it to
[getarcaneapp/arcane](https://github.com/getarcaneapp/arcane/issues). Report a
vulnerability only in private, as [SECURITY.md](SECURITY.md) says.

## Developer Certificate of Origin

Every commit in a pull request is signed off: its message ends with a
`Signed-off-by:` trailer naming the commit's author, with the name and email
the commit is authored under. The sign-off is how the author certifies the
[Developer Certificate of Origin](https://developercertificate.org/) 1.1 for
that commit, which in short says that the contribution is theirs to submit
under the project's [MIT license](LICENSE): they wrote it, or it is based on
earlier work under a compatible open source license that they may submit with
their changes, or it was given to them by somebody who certified one of those
and they have not changed it; and that the contribution and its sign-off are
public and kept, and may be redistributed under the license. The
certificate's own text is the one that applies.

```bash
git commit -s -m "fix(config): refuse an empty ARCANE_URL"
```

`-s` (`--signoff`) writes the trailer from your git identity, so it names you
when you are the author:

```text
Signed-off-by: Jane Doe <jane@example.org>
```

To sign off commits already on your branch where they stand, rebase it on its
own base and push it again: `git rebase --keep-base --signoff origin/main`,
then `git push --force-with-lease`. A commit somebody else authored is signed
off by that person. A sign-off is not a signature: signing commits with a GPG
or SSH key is welcome, and it does not replace the trailer.

`make check-dco` judges the commits of your branch against `origin/main`
before you push (`DCO_BASE=<rev>` names another base), and the `DCO sign-off`
job of CI judges every pull request the same way, from the base commit its
event names to its head. It reads the trailer the way git does
(`git log`'s `%(trailers)`), and passes a commit when one of its
`Signed-off-by` trailers names its author, the name and the email compared
without regard to case; a commit with no trailer, or whose trailers name only
other people, fails. A merge commit that brings no change of its own (its
tree is the one git's own merge of its parents makes, as for GitHub's Update
branch button) is not judged; a merge that resolves a conflict or changes
anything while merging is judged like any other commit, so conclude it with
`git commit -s`. Dependabot's commits are exempt in the pull requests
Dependabot opens (`cmd/audit_dco/bots.go`), because an app cannot certify
anything and what it commits is a dependency bump; the same commit in a pull
request somebody else opened is judged like any other.

Only what a branch adds to `main` is judged. A commit
pushed to `main` without a pull request is judged by nothing in CI, so run
`make check-dco` before such a push; the release workflow pushes nothing to
`main`. A fix developed in a security advisory's temporary private fork
reaches `main` from a pull request of that fork, merged from the advisory, and
GitHub runs no check on it there, so run `make check-dco` on the fork's branch
before the advisory is merged.

A pull request merged by squashing gives `main` one commit whose message is,
by default, the pull request description, which is not judged: with GitHub's
default squash message, GitHub copies the `Signed-off-by` lines of the pull
request's commits below the description, while a message written by hand at
the merge carries only the trailers it holds, so it should end with those
lines. The repository requires sign-off for commits made in GitHub's web
interface (an applied review suggestion), so GitHub signs such a commit off
with its author's identity.

Security issues are reported privately; see [SECURITY.md](SECURITY.md).
By contributing you agree to follow the [Code of Conduct](CODE_OF_CONDUCT.md).
