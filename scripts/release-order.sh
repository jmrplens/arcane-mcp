#!/usr/bin/env bash
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# release-order.sh decides, for the tag a release is cut from, whether it may
# be released at all and whether it is the newest release. The release
# workflow's preflight job runs it before anything is built or published
# (.github/workflows/release.yml), and `make release-preflight` runs it locally.
#
# Usage: release-order.sh <tag>   (the tags the repository holds on stdin)
#
#   <tag>     the tag being released (a push) or rehearsed (a dispatch), vX.Y.Z
#   stdin     the repository's tags, one per line, as `git tag --list 'v*'` or
#             `git ls-remote --tags --refs origin 'v*'` prints them (the last
#             field of a line is read and a refs/tags/ prefix dropped); the
#             tag being released does not have to be among them
#   VERSION_FILE  the file holding the version this tree releases (VERSION)
#   CHANGELOG_EN, CHANGELOG_ES  the changelog page and its Spanish twin
#             (site/src/content/docs/changelog.md and es/changelog.md, found
#             from this script's directory)
#   REHEARSAL     "true" in a rehearsal (the release workflow sets it): a
#             missing changelog section is then a warning, not a refusal
#
# It prints, for $GITHUB_OUTPUT and nothing else on stdout:
#
#   release_tag=vX.Y.Z   the tag
#   version=X.Y.Z        the tag without its v, which VERSION must hold
#   newest=true|false    no stable tag in the list is higher than this one
#
# Refused (exit 1, an ::error:: line on stderr, nothing on stdout):
#   * a tag that is not a plain vMAJOR.MINOR.PATCH: a prerelease or build
#     suffix would move every "newest release" pointer (the GitHub release
#     marked Latest, the image's :latest, npm's latest dist-tag...) to it;
#   * a VERSION file that does not hold the tag's version, because the
#     channels that read VERSION and those that read the tag would publish
#     two different versions;
#   * a changelog page, English or Spanish, without a section for the
#     version: a "## vX.Y.Z" heading, optionally followed by a space and
#     the date ("## v3.0.0 (2026-11-20)"). The GitHub release notes link the
#     page, and the people who run the server read what a release changes
#     there, not in the generated notes. In a rehearsal (REHEARSAL=true)
#     the same message is a ::warning:: and the run goes on, so main can be
#     rehearsed before the first version is chosen and written down.
#
# A stable tag lower than one already released is a backport: it is
# released under its own version, with newest=false, so the jobs that move a
# pointer to the newest release leave it where it is. Versions are compared
# with sort -V (v0.10.0 is above v0.9.0); prerelease tags in the list are
# ignored.
set -euo pipefail

TAG="${1:?Usage: $0 <tag>   (the tags the repository holds on stdin)}"
VERSION_FILE="${VERSION_FILE:-VERSION}"
STABLE_TAG='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'

if ! [[ "$TAG" =~ $STABLE_TAG ]]; then
  echo "::error::${TAG} is not a release version: a release tag is vMAJOR.MINOR.PATCH (no leading zeros, no prerelease or build suffix)" >&2
  exit 1
fi

if [ ! -r "$VERSION_FILE" ]; then
  echo "::error::${VERSION_FILE} is missing: it holds the version this tree releases" >&2
  exit 1
fi
FILE_VERSION="$(tr -d '[:space:]' < "$VERSION_FILE")"
if [ "$FILE_VERSION" != "${TAG#v}" ]; then
  echo "::error::${VERSION_FILE} says ${FILE_VERSION:-nothing} but the tag is ${TAG}: bump ${VERSION_FILE} in a commit on main and tag that commit" >&2
  exit 1
fi

repo_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CHANGELOG_EN="${CHANGELOG_EN:-${repo_dir}/site/src/content/docs/changelog.md}"
CHANGELOG_ES="${CHANGELOG_ES:-${repo_dir}/site/src/content/docs/es/changelog.md}"
section="^## ${TAG//./\\.}([[:space:]].*)?$"
# changelog_problem reports what a release tag would be refused for.
changelog_problem() {
  if [ "${REHEARSAL:-}" = "true" ]; then
    echo "::warning::$1 (a tag would be refused here; this rehearsal goes on)" >&2
  else
    echo "::error::$1" >&2
    exit 1
  fi
}
for changelog in "$CHANGELOG_EN" "$CHANGELOG_ES"; do
  if [ ! -r "$changelog" ]; then
    changelog_problem "${changelog} is missing: the changelog page needs a section for ${TAG}"
  elif ! grep -Eq "$section" <(tr -d '\r' < "$changelog"); then
    changelog_problem "${changelog} has no \"## ${TAG}\" section: rename its Unreleased section to \"## ${TAG} (YYYY-MM-DD)\" and start a new empty Unreleased above it, in English and Spanish, before tagging"
  fi
done

highest="$TAG"
while read -r line || [ -n "$line" ]; do
  [ -n "$line" ] || continue
  name="${line##*[[:space:]]}"
  name="${name#refs/tags/}"
  if [[ "$name" =~ $STABLE_TAG ]]; then
    highest="$(printf '%s\n%s\n' "$highest" "$name" | sort -V | tail -n 1)"
  fi
done

echo "release_tag=${TAG}"
echo "version=${TAG#v}"
if [ "$highest" = "$TAG" ]; then
  echo "newest=true"
else
  echo "newest=false"
  echo "${TAG} is a backport: ${highest} is newer, so the pointers to the newest release stay on it" >&2
fi
