# Governance

How arcane-mcp is run: who decides, how a decision is recorded, and what the
project depends on to continue. [CONTRIBUTING.md](CONTRIBUTING.md) covers how a
change is made, [SECURITY.md](SECURITY.md) how a vulnerability is reported and
handled, and [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) the behaviour expected
everywhere the project works.

## Model

arcane-mcp has a single maintainer, who makes the final decision on every
change, every release and every question of direction. There is no committee,
no vote and no company behind it. It is an independent project, not
affiliated with the Arcane project.

## Roles

| Role | Held by | Responsibilities |
| --- | --- | --- |
| Maintainer | José M. Requena Plens ([@jmrplens](https://github.com/jmrplens)), the only code owner (`CODEOWNERS`) | Decides and records design decisions; reviews and merges every change; cuts each release; handles vulnerability reports as SECURITY.md says; keeps dependencies current; holds the accounts listed under [Continuity](#continuity) |
| Contributor | Anyone who opens an issue or a pull request | Follows CONTRIBUTING.md and the Code of Conduct; signs off every commit, which certifies the Developer Certificate of Origin for it; keeps the checks of their pull request passing; answers its review |
| Security reporter | Anyone who reports a vulnerability | Reports privately and keeps the report private for as long as SECURITY.md sets out |

Automation is not a role. Dependabot, the workflows and any automated
reviewer act within the permissions the repository gives them, and none of
them merges a change or publishes a release on its own: a release starts only
from a version tag the maintainer pushes.

## How decisions are made and recorded

- The design decisions the code and the documents cite (`D5`, `D7`, ...) are
  in [`docs/decisions.md`](docs/decisions.md), each with its reason. A change
  that takes or changes one updates that file in the same pull request.
- Every other choice is made and explained in the issue or the pull request
  it belongs to.
- A vulnerability is the exception: it is handled in private, as SECURITY.md
  describes, until its fix is published.

The project was developed privately before 23 December 2026, and its history
was squashed into one commit when it was published. The pull requests and the
CI runs from before that date are not public.

## Roadmap

There is no separate roadmap document. Plans are opened as
[issues](https://github.com/jmrplens/arcane-mcp/issues), and what is done is
on the [changelog](https://docs.jmrp.io/arcane-mcp/changelog/).

## How a change reaches `main`

Every change reaches `main` as one commit, from a pull request. The
repository's rulesets hold these rules (they are created right after the
repository's first push, because they need a finished CI run to name its
checks):

- **Nobody rewrites `main`.** No one, the maintainer included, can delete it,
  force-push to it or push an unsigned commit to it. A wrong change is undone
  by another change.
- **The required checks pass** on the pull request's last commit, with the
  branch up to date with `main`, and every review conversation is resolved.
  No approval is required, because the project has one maintainer.
- **Squash is the only merge method**, so a pull request is one commit on
  `main`.
- **Only the administrator creates a `v*` tag**, and nobody deletes a tag or
  force-pushes over it.

The administrator may bypass the pull request and check rules, because the
maintainer usually lands a pull request from a local checkout: one commit,
signed with the maintainer's key, that holds the pull request's files. It is
pushed to the pull request's branch, waits there for the required checks and
is then pushed to `main`. GitHub then marks the pull request as merged. A
pull request with unsigned commits is always landed this way, because GitHub
can refuse to squash them under the signature rule.

[docs/repository-settings.md](docs/repository-settings.md) lists the rulesets,
the required checks and the other settings, with the commands that set and
check them.

## Secrets and credentials

The project's automation uses the credentials below. The stored ones are the
same secrets gitlab-mcp-server uses for the same purposes. Those of a release
are kept in the repository's `release` environment, which only the release jobs
of a tag push enter; `INDEXNOW_KEY` is a secret of the repository. While one is
not defined, the job that reads it skips that part and the rest of the run goes
on. Publishing
to npm, PyPI, nuget.org and the MCP Registry needs none, since each trusts the
release workflow's OIDC identity, signing is keyless, and the image reaches
GHCR with the job's own token.

| Secret | What it is | Read by |
| --- | --- | --- |
| `DOCKERHUB_USERNAME`, `DOCKERHUB_TOKEN` | The Docker Hub account and an access token that pushes the image and its description | The `build` and `sign-attest` jobs of `publish-image.yml`, called by `release.yml` |
| `TAP_DEPLOY_KEY_B64` | The private half of a deploy key with write access to `jmrplens/homebrew-tap` | The `homebrew` job of `publish-homebrew.yml`, called by `release.yml` |
| `WINGET_TOKEN` | A GitHub token of the maintainer's that pushes branches to the `jmrplens/winget-pkgs` fork and opens pull requests against `microsoft/winget-pkgs` | The `submit` job of `publish-winget.yml`, called by `release.yml` |
| `INDEXNOW_KEY` | The key that lets the site tell IndexNow (Bing, Yandex and others) which pages changed. It opens nothing else, and the protocol makes it public: `docs.jmrp.io` serves it in a file at its root, from another repository | The `indexnow` job of `pages.yml` |
| None: not stored | A short-lived SonarCloud token that can only analyse this project. SonarCloud issues it to each run in exchange for the job's GitHub OIDC token | The `sonarcloud` jobs of `sonar.yml` and, for a fork's pull request, `sonar-fork.yml`. Neither runs code of the repository or of the fork |

gitlab-mcp-server's other secrets have no counterpart here: arcane-mcp's
release pushes no version stamp to `main` (`RELEASE_DEPLOY_KEY_B64`) and has no
GitLab.com mirror (`GITLAB_MIRROR_SSH_KEY`, `GITLAB_API_TOKEN`).

- **Storage.** A secret is kept as an encrypted GitHub Actions secret and
  nowhere in the tree. Once set, GitHub shows its value to no one; it hands it
  to a job that names it and masks it in that job's log.
- **Access.** Only the repository admin role, which the maintainer alone
  holds, can set, replace or delete a secret. No workflow runs on
  `pull_request_target`, so GitHub gives a fork's pull request no secret and
  no OIDC token. `sonar-fork.yml`, which starts from `main` when the pull
  request's tests end, analyses it with this repository's OIDC identity, and
  only after the maintainer approves that commit in the environment
  `sonar-forks`. It reads the fork's files as data and runs none of them, and
  it reads no secret.
- **Rotation.** There is no fixed schedule. A secret is replaced before the
  credential behind it expires at its issuer; at once when it may have been
  exposed, because it appeared anywhere outside the secret or an account or a
  machine that held it was compromised; when what it must be allowed to do
  changes; and when a maintainer joins or leaves. To replace one, issue the
  new credential where it comes from, set it with
  `gh secret set <NAME> --env release`, run the job
  that reads it or rehearse the release, and only then revoke the old one.
  `INDEXNOW_KEY` is set without `--env release`, once the root of
  `docs.jmrp.io` serves the new key's file; removing the old file revokes the
  old key, for gitlab-mcp-server too.
- **Revocation.** A credential is revoked where it was issued (a deploy key in
  the settings of the repository it opens, a token on Docker Hub or GitHub),
  not only deleted here, since deleting the secret leaves any copy
  taken of it valid. A secret found committed is treated as exposed and
  revoked and replaced at once: rewriting the history does not withdraw a copy
  already fetched. SonarCloud's token expires by itself. Turning off
  secretless analysis in the SonarCloud organization stops new ones.

## Continuity

What does not depend on any one person:

- The code is MIT licensed, and everything needed to build, test and release
  it is in the repository: the Makefile, the workflows, `docs/` and the
  [release page](https://docs.jmrp.io/arcane-mcp/development/release/) of the
  documentation.
- npm, PyPI, NuGet and the MCP Registry accept releases from the release
  workflow's OIDC identity, and signing is keyless, so publishing to them
  needs no token a person holds: whoever controls the repository controls
  those publishes.

What depends on the maintainer today:

| What | Needed for |
| --- | --- |
| The GitHub account that owns the repository | Merging, release tags, settings and secrets |
| The npm scope `@jmrp.io`, and the PyPI and NuGet accounts that own the packages | Managing the trusted publishers and the owners of the packages |
| The Docker Hub account and its token | The image on Docker Hub (the GHCR image is pushed with the workflow's own token) |
| The Homebrew tap `jmrplens/homebrew-tap` and the winget fork, with their credentials | The formula and the winget manifests |
| The `jmrp.io` domain, and its DNS at Cloudflare | The documentation site, `docs.jmrp.io`, and the security headers the Cloudflare rule adds to it, which the `headers` job of `pages.yml` checks after each deploy |
| The SonarCloud organization, and its project bound to the repository | The SonarCloud analysis |

Each item above is held in the maintainer's name, and the repository has no
other collaborator, so the project's bus factor is 1.

The keys are in a lockbox. A person the maintainer trusts has emergency access
to the maintainer's password manager, which holds every credential and key the
project depends on: the GitHub account that owns the repository, with its
two-factor recovery; the npm, PyPI, NuGet and Docker Hub accounts, the
Homebrew tap and the `io.github.jmrplens` namespace of the MCP Registry;
Cloudflare and the `jmrp.io` domain; and SonarCloud. If the maintainer cannot continue, that
access lets the project create and close issues, accept changes and publish a
release within a week, following the
[release page](https://docs.jmrp.io/arcane-mcp/development/release/) of the
documentation. Neither the person nor any secret is named here.

## When a second maintainer joins

A contributor who has made significant contributions over time and reviewed
other people's changes may be invited to become a maintainer. The invitation
and its acceptance are a pull request that adds the new maintainer to
[Roles](#roles) and to `CODEOWNERS`, with the roles they take.

With two maintainers:

- A maintainer's pull request is reviewed by the other maintainer before it
  is merged.
- Decisions are made by agreement between the maintainers, in the issue or
  pull request. When they cannot agree, the maintainer who founded the project
  decides and says why in the same thread.
- Each item under [Continuity](#continuity) is reachable by both. A repository
  under a personal account has only one administrator, and only the
  administrator may create a release tag
  ([How a change reaches `main`](#how-a-change-reaches-main)). Sharing
  release access therefore means moving the repository out of the personal
  account or letting a second role create release tags.

This document is changed by a pull request, like any other file.
