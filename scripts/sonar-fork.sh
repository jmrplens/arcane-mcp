#!/usr/bin/env bash
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# sonar-fork.sh finds and checks what sonar-fork.yml may analyse: the pull
# request from a fork behind the workflow run that started it (D44).
#
# Usage:
#   scripts/sonar-fork.sh check <coverage file to write>
#   scripts/sonar-fork.sh confirm <pull request's number>
#
# It runs from main. Everything the fork controls is data here: its branch
# name, its tree, and the artifact, which its own workflow run wrote.
#
# `check` runs before the approval, in a job whose token only reads:
#
#   1. The pull request is the open one into main whose head is the run's
#      commit, branch and repository, as GitHub's API tells it. With none (the
#      branch moved on, or the pull request is closed or goes elsewhere) there
#      is nothing to analyse: the script succeeds and sets no output. The same
#      when an open pull request from this repository has that commit:
#      SonarCloud's check belongs to the commit, and a fork that copies one
#      must not replace the result sonar.yml gave it.
#   2. The environment sonar-forks waits for the owner's approval, and only
#      main can enter it. GitHub creates an environment that a job names and
#      nobody set up, without protection, and the analysis would then start by
#      itself: docs/repository-settings.md has the commands that create it.
#   3. The tree of that commit holds no symbolic link and no submodule: the
#      scanner would follow a link out of the tree.
#   4. The artifact sonar-coverage of the run holds a Go coverage profile of
#      this module and nothing else. One member is read, by name, and no
#      archive path is ever written.
#
# Any other answer fails. Only then does it write the coverage file, the job's
# summary, which is what the owner reads before approving, and, to
# GITHUB_OUTPUT, `number` and `sha`.
#
# `confirm` runs after the approval, which can come up to 30 days later. It
# asks for the pull request again, by the rules of step 1, and fails unless it
# is still the approved one: closed since, moved on to another commit, or with
# a commit that a pull request from this repository has too, it is refused.
#
# Environment: GH_TOKEN (contents, actions and pull-requests: read), and what
# the runner sets: GITHUB_REPOSITORY, GITHUB_EVENT_PATH, GITHUB_OUTPUT and
# GITHUB_STEP_SUMMARY.
set -euo pipefail

# PR #10's artifact was 14 MB and its profile 150 MB.
max_archive=67108864
max_profile=536870912

fail() {
  echo "::error::$1"
  exit 1
}

# take writes at most limit bytes of a command's output to a file, and fails
# when there is more or the command does.
take() {
  local limit=$1 file=$2 what=$3 status=0
  shift 3
  "$@" | head -c "$((limit + 1))" > "$file" || status=$?
  (($(wc -c < "$file") <= limit)) || fail "$what is larger than $limit bytes"
  ((status == 0)) || fail "$what cannot be read"
}

# nothing ends a run that has nothing to analyse: in success before the
# approval, as a refusal after it.
nothing() {
  [[ "$mode" == check ]] || fail "$1 The approval is refused."
  echo "::notice::$1"
  exit 0
}

mode=${1:-}
[[ "$mode" =~ ^(check|confirm)$ && -n "${2:-}" ]] ||
  fail "usage: sonar-fork.sh check <coverage file to write> | confirm <pull request's number>"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
repo="repos/$GITHUB_REPOSITORY"

run=$(jq -r '.workflow_run.id' "$GITHUB_EVENT_PATH")
sha=$(jq -r '.workflow_run.head_sha' "$GITHUB_EVENT_PATH")
fork=$(jq -r '.workflow_run.head_repository.id' "$GITHUB_EVENT_PATH")
[[ "$run" =~ ^[0-9]+$ && "$sha" =~ ^[0-9a-f]{40}$ && "$fork" =~ ^[0-9]+$ ]] ||
  fail "the event names no workflow run of a fork's commit"

# The branch name is compared inside jq and goes nowhere else.
gh api --paginate "$repo/pulls?state=open&per_page=100" > "$work/pulls.json"
number=$(jq -r --slurpfile event "$GITHUB_EVENT_PATH" '
  $event[0].workflow_run as $run | .[]
  | select(.base.ref == "main" and .head.sha == $run.head_sha and .head.ref == $run.head_branch and .head.repo.id == $run.head_repository.id)
  | .number' "$work/pulls.json")
[[ -n "$number" ]] || nothing "No open pull request into main has this head: nothing to analyse."
[[ "$number" =~ ^[1-9][0-9]*$ ]] || fail "more than one pull request has this head"

# sonar.yml analyses a pull request from a branch of this repository, into any
# branch. Another fork's with this commit is no reason to stop: anyone could
# copy a commit to keep it from being analysed.
own=$(jq -r --arg sha "$sha" '.[] | select(.head.sha == $sha and .head.repo.id == .base.repo.id) | .number' "$work/pulls.json")
[[ -z "$own" ]] || nothing "A pull request from this repository has this commit too, and SonarCloud's check belongs to the commit: not analysed again."

if [[ "$mode" == confirm ]]; then
  [[ "$number" == "$2" ]] || fail "the approval was for another pull request"
  echo "Pull request #$number is open and still at $sha."
  exit 0
fi

# Before anything of the fork's is read, and in the job before the one that
# waits: without the protection that one would start by itself.
unprotected="the environment sonar-forks does not wait for the owner's approval, or a branch other than main can enter it: docs/repository-settings.md has the commands that set it up"
environment="$repo/environments/sonar-forks"
gh api "$environment" > "$work/environment.json" || fail "$unprotected"
gh api "$environment/deployment-branch-policies" > "$work/branches.json" || fail "$unprotected"
jq -e --arg owner "${GITHUB_REPOSITORY%%/*}" --slurpfile branches "$work/branches.json" '
  [.protection_rules[] | select(.type == "required_reviewers") | .reviewers[].reviewer.login] == [$owner]
  and .deployment_branch_policy.custom_branch_policies == true
  and [$branches[0].branch_policies[] | [.type, .name]] == [["branch", "main"]]
' "$work/environment.json" > /dev/null || fail "$unprotected"

# A commit names its tree by content: what is read here is what is scanned.
gh api "$repo/git/trees/$sha?recursive=1" > "$work/tree.json"
links=$(jq -r 'if .truncated == false then [.tree[] | select(.mode == "120000" or .mode == "160000")] | length else "unknown" end' "$work/tree.json")
[[ "$links" == 0 ]] || fail "symbolic links or submodules in the tree ($links): not analysed"

# A run that was started again has one artifact per attempt: the newest.
gh api "$repo/actions/runs/$run/artifacts?name=sonar-coverage&per_page=100" > "$work/artifacts.json"
artifact=$(jq -r '[.artifacts[] | select(.name == "sonar-coverage" and .expired == false) | .id] | max' "$work/artifacts.json")
[[ "$artifact" =~ ^[0-9]+$ ]] || fail "the run has no sonar-coverage artifact"
take "$max_archive" "$work/coverage.zip" "the artifact" gh api "$repo/actions/artifacts/$artifact/zip"
take "$max_profile" "$work/coverage.out" "the coverage in the artifact" unzip -p "$work/coverage.zip" coverage.out

# Every line is counted, so that no early exit of a pipe can pass for "none".
export LC_ALL=C
header='mode: (set|count|atomic)'
segment='[A-Za-z0-9_][A-Za-z0-9_.-]*'
block="github\.com/jmrplens/arcane-mcp(/v[0-9]+)?/(cmd|internal)(/$segment)*/$segment\.go"
block+=':[0-9]{1,9}\.[0-9]{1,9},[0-9]{1,9}\.[0-9]{1,9} [0-9]{1,9} [0-9]{1,10}'
first=$(head -n 1 "$work/coverage.out" | grep -acxE "$header" || true)
[[ "$first" == 1 ]] || fail "the coverage is not a Go coverage profile"
others=$(tail -n +2 "$work/coverage.out" | grep -acvxE "$block" || true)
[[ "$others" == 0 ]] || fail "the coverage has lines that are not coverage of this module"

mkdir -p "$(dirname "$2")"
mv "$work/coverage.out" "$2"

# What the owner approves. A number and a commit, both checked above: nothing
# the fork wrote, such as the title, enters the text.
url="https://github.com/$GITHUB_REPOSITORY"
cat >> "$GITHUB_STEP_SUMMARY" << EOF
### SonarCloud waits for an approval: pull request #$number

- Pull request: [#$number]($url/pull/$number)
- Head commit: [\`$sha\`]($url/pull/$number/commits/$sha)
- Everything it changes, at that commit: [main...${sha:0:12}]($url/compare/main...$sha)

Approving \`sonar-forks\` analyses this commit and no other. SonarCloud's analysers then read the fork's files in a job that can prove this repository's identity: approve only a change you have read. An approval is refused once the pull request is closed or has another head commit. Unanswered, the run fails after 30 days.
EOF
printf 'number=%s\nsha=%s\n' "$number" "$sha" >> "$GITHUB_OUTPUT"
echo "Pull request #$number at $sha: to be analysed once approved."
