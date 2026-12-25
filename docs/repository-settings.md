# Repository settings

Some of the project's rules are settings of the GitHub repository, not files
in it. No commit can apply them and no check in CI can read them, except for
one [environment](#pages-and-environments), because the token of a workflow
cannot have the Administration permission. This page
lists the settings the repository is meant to have, why, and the commands that
set and check them. It is a list for the maintainer: a setting is in place
only when its check says so.

The commands need [`gh`](https://cli.github.com/), signed in as the
administrator, and this variable:

```bash
R=jmrplens/arcane-mcp
```

The settings only a release needs (secrets, trusted publishers, the accounts
of each channel) are in
[Before the first release](https://docs.jmrp.io/arcane-mcp/development/release/#before-the-first-release).

## Pull requests and merges

Squash is the only merge method, so a pull request is one commit on `main`.
The squash message is the pull request's title and description. GitHub deletes
the branch after the merge. Commits made in GitHub's web interface are signed
off, because the `DCO sign-off` job needs it.

```bash
gh api -X PATCH "repos/$R" \
  -F allow_squash_merge=true -F allow_merge_commit=false -F allow_rebase_merge=false \
  -F allow_auto_merge=true -F allow_update_branch=true -F delete_branch_on_merge=true \
  -F web_commit_signoff_required=true -F has_wiki=false -F has_projects=false \
  -f squash_merge_commit_title=PR_TITLE -f squash_merge_commit_message=PR_BODY
```

Check:

```bash
gh api "repos/$R" --jq '{allow_squash_merge, allow_merge_commit, allow_rebase_merge, delete_branch_on_merge, web_commit_signoff_required}'
```

## Rulesets

There are four. They are created after the first push to `main`, once every
required check has run there. Two rulesets cover `main`, because a bypass
covers every rule of its ruleset: with one ruleset, the administrator's bypass
of the pull request rule would also allow rewriting `main`.

| Ruleset | Covers | Rules | Who may bypass it |
| --- | --- | --- | --- |
| Protect main | `main` | no deletion, no force-push, signed commits only | nobody |
| Review main | `main` | a pull request with every conversation resolved, squash only, the required checks, a branch up to date with `main` | the administrator |
| Create release tags | tags `v*` | no creation | the administrator |
| Protect tags | every tag | no deletion, no force-push | nobody |

The required checks are:

- `CI verdict`, the last job of `ci.yml`, which fails unless every other job
  of that workflow passed;
- `Test (ubuntu-latest)`, `Test (macos-latest)` and `Test (windows-latest)`,
  from `cross-platform.yml`;
- `markdownlint` and `Action IDs, tool names and token figures`, from
  `docs-ci.yml`.

Fuzzing, CodeQL, SonarCloud and the image build also run on pull requests, but
they are not required: the list of fuzz targets changes, CodeQL depends on a
variable, SonarCloud on a setting of its own organization and, for a fork's
pull request, on the maintainer's approval, and the image build runs only when
its files change.

`protect-main.json`:

```json
{
  "name": "Protect main",
  "target": "branch",
  "enforcement": "active",
  "conditions": {"ref_name": {"include": ["refs/heads/main"], "exclude": []}},
  "rules": [{"type": "deletion"}, {"type": "non_fast_forward"}, {"type": "required_signatures"}],
  "bypass_actors": []
}
```

`review-main.json` (`15368` is GitHub Actions, and role `5` is the repository
administrator):

```json
{
  "name": "Review main",
  "target": "branch",
  "enforcement": "active",
  "conditions": {"ref_name": {"include": ["refs/heads/main"], "exclude": []}},
  "rules": [
    {
      "type": "pull_request",
      "parameters": {
        "required_approving_review_count": 0,
        "dismiss_stale_reviews_on_push": false,
        "require_code_owner_review": false,
        "require_last_push_approval": false,
        "required_review_thread_resolution": true,
        "allowed_merge_methods": ["squash"]
      }
    },
    {
      "type": "required_status_checks",
      "parameters": {
        "strict_required_status_checks_policy": true,
        "do_not_enforce_on_create": false,
        "required_status_checks": [
          {"context": "CI verdict", "integration_id": 15368},
          {"context": "Test (ubuntu-latest)", "integration_id": 15368},
          {"context": "Test (macos-latest)", "integration_id": 15368},
          {"context": "Test (windows-latest)", "integration_id": 15368},
          {"context": "markdownlint", "integration_id": 15368},
          {"context": "Action IDs, tool names and token figures", "integration_id": 15368}
        ]
      }
    }
  ],
  "bypass_actors": [{"actor_id": 5, "actor_type": "RepositoryRole", "bypass_mode": "always"}]
}
```

`create-release-tags.json`:

```json
{
  "name": "Create release tags",
  "target": "tag",
  "enforcement": "active",
  "conditions": {"ref_name": {"include": ["refs/tags/v*"], "exclude": []}},
  "rules": [{"type": "creation"}],
  "bypass_actors": [{"actor_id": 5, "actor_type": "RepositoryRole", "bypass_mode": "always"}]
}
```

`protect-tags.json`:

```json
{
  "name": "Protect tags",
  "target": "tag",
  "enforcement": "active",
  "conditions": {"ref_name": {"include": ["~ALL"], "exclude": []}},
  "rules": [{"type": "deletion"}, {"type": "non_fast_forward"}],
  "bypass_actors": []
}
```

Set, once for each file:

```bash
gh api -X POST "repos/$R/rulesets" --input protect-main.json
```

Check:

```bash
gh api "repos/$R/rulesets" --jq '.[] | {id, name, target, enforcement}'
```

[GOVERNANCE.md](../GOVERNANCE.md#how-a-change-reaches-main) says how a change
reaches `main` under these rules. The bypass of `Review main` does not stop a
landing whose checks failed, so the maintainer waits for the required checks
of the exact commit before pushing it
(`gh pr checks <number> --required --watch`). GitHub then answers the push
with a "Bypassed rule violations" notice, which is expected.

## Security

- Private vulnerability reporting is on, so that the form
  [SECURITY.md](../SECURITY.md) links works.
- Secret scanning and push protection are on: GitHub refuses a push that holds
  a known kind of secret.
- Dependabot alerts and security updates are on. Version updates are set in
  `.github/dependabot.yml`.
- `codeql.yml` scans the code when the variable `CODEQL_ENABLED` is `true`.
  CodeQL's default setup stays off, because it conflicts with that workflow.
- `scorecard.yml` waits for the same variable. It publishes the OpenSSF
  Scorecard result that the README's badge shows, and uploads its findings to
  code scanning. It runs on `main` only, so it is never a required check.
- `sonar.yml` sends the analysis to SonarCloud without a stored token. That
  needs two settings there, not here: the project is bound to this repository,
  and the organization has "Enable secretless analysis for GitHub Actions" on.
  Without either, the `SonarCloud` job fails and names the one that is missing.
- `sonar-fork.yml` does the same for a pull request from a fork, once its
  `SonarCloud` run has ended and the maintainer has approved the commit in the
  environment `sonar-forks` ([below](#pages-and-environments)). It takes effect
  only from `main`. GitHub tells the maintainer that a run waits. The run's
  page, under `SonarCloud (forks)` in the Actions tab, has a summary with the
  pull request, its exact head commit and the changes up to that commit: read
  them, then approve or reject with "Review deployments". An approval covers
  that commit only. It is refused, and the run fails, when the pull request has
  been closed or has a newer commit. The newer one waits for an approval of its
  own once its `SonarCloud` run passes, and GitHub starts that run only when the
  pull request has no merge conflict with `main`. A run without an answer fails
  after 30 days: to have the commit analysed after that, close and reopen the
  pull request. The pull request shows none of these failures and only lacks
  SonarCloud's check. GitHub shows them on the commit of `main` that the run
  started from, usually the latest one: a `SonarCloud (forks)` job that failed
  or waits there says nothing about `main`. To stop analysing forks, delete the
  file with its entry in `cmd/audit_workflow_pins/policy.go`, its script and its
  test in `test/release`.

```bash
gh api -X PUT "repos/$R/private-vulnerability-reporting"
gh api -X PUT "repos/$R/vulnerability-alerts"
gh api -X PUT "repos/$R/automated-security-fixes"
printf '%s' '{"security_and_analysis":{"secret_scanning":{"status":"enabled"},"secret_scanning_push_protection":{"status":"enabled"}}}' \
  | gh api -X PATCH "repos/$R" --input -
gh variable set CODEQL_ENABLED -R "$R" --body true
```

Check:

```bash
gh api "repos/$R/private-vulnerability-reporting"
gh api -i "repos/$R/vulnerability-alerts" | head -1    # 204 when on, 404 when off
gh api "repos/$R/automated-security-fixes"
gh api "repos/$R" --jq .security_and_analysis
gh variable list -R "$R"
```

## Actions

A workflow's token is read-only unless a job asks for more, and it cannot
approve a pull request. The first pull request of a new contributor runs no
workflow until the maintainer approves the run.

```bash
gh api -X PUT "repos/$R/actions/permissions/workflow" \
  -f default_workflow_permissions=read -F can_approve_pull_request_reviews=false
gh api -X PUT "repos/$R/actions/permissions/fork-pr-contributor-approval" \
  -f approval_policy=first_time_contributors
```

Check:

```bash
gh api "repos/$R/actions/permissions/workflow"
gh api "repos/$R/actions/permissions/fork-pr-contributor-approval"
```

## Pages and environments

`pages.yml` publishes the documentation site, so the source of GitHub Pages is
GitHub Actions. It deploys only when the variable `PAGES_ENABLED` is `true`:
without it the site is built and the deployment is skipped. There are four
environments:

| Environment | Who may deploy to it | Used by |
| --- | --- | --- |
| `github-pages` | the branch `main` | `pages.yml` |
| `release` | tags `v*` | the jobs of a release; it holds the release's secrets |
| `release-rehearsal` | any | a rehearsal of the release; it holds no secret |
| `sonar-forks` | the branch `main`, once the maintainer approves | `sonar-fork.yml`; it holds no secret |

Create an environment before the workflow that names it reaches `main`. When a
job names one that does not exist, GitHub creates it with no protection, and
nothing waits.

```bash
gh api -X POST "repos/$R/pages" -f build_type=workflow
for name in github-pages release; do
  printf '%s' '{"deployment_branch_policy":{"protected_branches":false,"custom_branch_policies":true}}' \
    | gh api -X PUT "repos/$R/environments/$name" --input -
done
gh api -X POST "repos/$R/environments/github-pages/deployment-branch-policies" -f name=main -f type=branch
gh api -X POST "repos/$R/environments/release/deployment-branch-policies" -f name='v*' -f type=tag
gh api -X PUT "repos/$R/environments/release-rehearsal"
gh variable set PAGES_ENABLED -R "$R" --body true
```

`sonar-forks` waits for the maintainer. They may approve a run they started
themselves (`prevent_self_review` is false), because nobody else can:

```bash
printf '{"reviewers":[{"type":"User","id":%s}],"prevent_self_review":false,"deployment_branch_policy":{"protected_branches":false,"custom_branch_policies":true}}' \
  "$(gh api "users/${R%%/*}" --jq .id)" \
  | gh api -X PUT "repos/$R/environments/sonar-forks" --input -
gh api -X POST "repos/$R/environments/sonar-forks/deployment-branch-policies" -f name=main -f type=branch
```

If the variable was set after the first push to `main`, publish the site with
`gh workflow run pages.yml -R "$R"`.

After a deploy, `pages.yml` tells IndexNow which pages changed when the
repository has the secret `INDEXNOW_KEY`
([GOVERNANCE.md](../GOVERNANCE.md#secrets-and-credentials)); without it that
step is skipped. `gh secret set INDEXNOW_KEY -R "$R"` asks for the value.

Check:

```bash
gh variable get PAGES_ENABLED -R "$R"
gh secret list -R "$R"
gh api "repos/$R/pages" --jq .build_type
gh api "repos/$R/environments" --jq '.environments[].name'
for name in github-pages release sonar-forks; do
  gh api "repos/$R/environments/$name/deployment-branch-policies" --jq '.branch_policies[] | {name, type}'
done
gh api "repos/$R/environments/sonar-forks" \
  --jq '.protection_rules[] | select(.type == "required_reviewers") | {prevent_self_review, reviewers: [.reviewers[].reviewer.login]}'
```

The last environment is also the one setting of this page that a workflow
checks, since its token can read it. Every run of `sonar-fork.yml` that has a
pull request to analyse fails before the job with the identity unless the
maintainer is the only reviewer of `sonar-forks` and `main` its only branch.

## Releases

Immutable releases are on: nobody can replace a file of a published release or
move its tag. The setting covers only the releases published after it.

```bash
gh api -X PUT "repos/$R/immutable-releases"
gh api "repos/$R/immutable-releases"    # check
```
