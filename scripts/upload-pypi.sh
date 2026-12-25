#!/usr/bin/env bash
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# upload-pypi.sh uploads the six PyPI wheels of one release, each with its
# PEP 740 publish attestation, through PyPI trusted publishing.
#
# Usage:
#   scripts/upload-pypi.sh <wheel-dir> <version> [--dry-run]
#   scripts/upload-pypi.sh --install-only
#
# --install-only is the install of step 2 and nothing else: the tools start
# and say their version. ci.yml runs it on every change, so a lock that no
# longer installs is found before a release needs it.
#
# release.yml's upload-pypi job runs it on the wheels publish-pypi.yml built,
# validated and recorded the SHA-256 of (D37's handoff: the job holds the
# downloaded artifact to that output before this script runs). It replaces
# pypa/gh-action-pypi-publish, whose composite step writes a container action
# whose image is a registry tag (docker://ghcr.io/pypa/gh-action-pypi-publish:
# <ref>) the action's owner can move, in the job that holds the publishing
# identity (D44).
#
# What it does, in order:
#   1. holds <wheel-dir> to exactly six wheels of <version>
#      (jmrplens_arcane_mcp-<version>-py3-none-<tag>.whl, regular files,
#      nothing else: arcane-mcp on PyPI is another project);
#   2. installs twine and pypi-attestations, with everything they import,
#      into a throwaway venv from .github/requirements/pypi-upload.txt with
#      --require-hashes and --only-binary :all: (nothing resolved or built at
#      run time), and runs twine check --strict over the wheels;
#   3. --dry-run stops here: nothing is signed, minted or uploaded.
#      publish-pypi.yml runs that on every run, rehearsals included, so the
#      lock and the check are exercised before a tag needs them;
#   4. signs a publish attestation per wheel with the job's identity
#      (Sigstore, through pypi-attestations);
#   5. exchanges the job's OIDC token for a short-lived PyPI upload token the
#      way PyPI documents trusted publishing by hand: the audience from
#      https://pypi.org/_/oidc/audience, the job's token for it posted to
#      https://pypi.org/_/oidc/mint-token. The upload token is minted last,
#      after signing, so a signing failure mints nothing;
#   6. uploads wheels and attestations with twine --skip-existing (a re-run
#      completes a partial upload).
#
# Credentials: the two ACTIONS_ID_TOKEN_REQUEST_* variables are read first
# and removed from the environment before any child starts; the request
# credential reaches only the signer and the token request, the upload token
# only twine, and neither is ever a command-line argument. No PyPI API token
# is read anywhere (D37: trusted publishing only).
set -euo pipefail

REQUEST_URL="${ACTIONS_ID_TOKEN_REQUEST_URL:-}"
REQUEST_TOKEN="${ACTIONS_ID_TOKEN_REQUEST_TOKEN:-}"
unset ACTIONS_ID_TOKEN_REQUEST_URL ACTIONS_ID_TOKEN_REQUEST_TOKEN PYPI_TOKEN TWINE_PASSWORD TWINE_USERNAME

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# UPLOAD_PYPI_REQUIREMENTS exists for test/release only (a path that cannot
# be installed, so a test stops before any network). No workflow sets it; the
# lock is always the one committed beside the script.
REQUIREMENTS="${UPLOAD_PYPI_REQUIREMENTS:-$ROOT/.github/requirements/pypi-upload.txt}"

# install_tools puts the hash-pinned tools in a venv of the runner's python3
# and names its interpreter in PY.
install_tools() {
  VENVDIR="$(mktemp -d)"
  trap 'rm -rf "$VENVDIR"' EXIT
  python3 -m venv "$VENVDIR/venv"
  PY="$VENVDIR/venv/bin/python"
  "$PY" -m pip install --require-hashes --only-binary :all: --quiet --disable-pip-version-check -r "$REQUIREMENTS"
}

USAGE="Usage: $0 <wheel-dir> <version> [--dry-run] | --install-only"
if [ "${1:-}" = --install-only ]; then
  if [ $# -ne 1 ]; then
    echo "$USAGE" >&2
    exit 2
  fi
  install_tools
  "$PY" -m twine --version
  "$PY" -m pypi_attestations --version
  echo "upload-pypi: the hash-pinned tools install and start; nothing was checked, signed, minted or uploaded"
  exit 0
fi
WHEELDIR="${1:?$USAGE}"
VERSION="${2:?$USAGE}"
shift 2
DRY_RUN=0
while [ $# -gt 0 ]; do
  case "$1" in
    --dry-run) DRY_RUN=1 ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
  shift
done

case "$VERSION" in
  *[!0-9.]* | .* | *. | *..* | "")
    echo "ERROR: version $VERSION is not X.Y.Z" >&2
    exit 2
    ;;
esac

UPLOAD_URL="https://upload.pypi.org/legacy/"
AUDIENCE_URL="https://pypi.org/_/oidc/audience"
MINT_URL="https://pypi.org/_/oidc/mint-token"
PREFIX="jmrplens_arcane_mcp-${VERSION}-py3-none-"

if [ "$DRY_RUN" = 0 ] && { [ -z "$REQUEST_URL" ] || [ -z "$REQUEST_TOKEN" ]; }; then
  echo "ERROR: trusted publishing needs the job's OIDC identity, and ACTIONS_ID_TOKEN_REQUEST_URL or" \
    "ACTIONS_ID_TOKEN_REQUEST_TOKEN is not set: the job has to hold id-token: write" >&2
  exit 1
fi

# 1. Exactly the six wheels of $VERSION, as regular files, and nothing else
# (a hidden file included): every file here is uploaded, and a published file
# name is burned forever.
if [ ! -d "$WHEELDIR" ]; then
  echo "ERROR: $WHEELDIR is not a directory" >&2
  exit 1
fi
WHEELS=()
shopt -s nullglob dotglob
for file in "$WHEELDIR"/*; do
  name="${file##*/}"
  case "$name" in
    "$PREFIX"*.whl) ;;
    *)
      echo "ERROR: $WHEELDIR holds $name, which is not a wheel of $VERSION" >&2
      exit 1
      ;;
  esac
  if [ -L "$file" ] || [ ! -f "$file" ]; then
    echo "ERROR: $name is not a regular file" >&2
    exit 1
  fi
  WHEELS+=("$file")
done
shopt -u nullglob dotglob
if [ "${#WHEELS[@]}" -ne 6 ]; then
  echo "ERROR: $WHEELDIR holds ${#WHEELS[@]} wheels of $VERSION, not 6" >&2
  exit 1
fi

# 2. The hash-pinned tools, and the wheels held to twine's check.
install_tools
"$PY" -m twine check --strict "${WHEELS[@]}"

if [ "$DRY_RUN" = 1 ]; then
  echo "upload-pypi: dry run complete: ${#WHEELS[@]} wheels checked with the hash-pinned twine; nothing was signed, minted or uploaded"
  exit 0
fi

# json_member prints the string member $1 of the JSON object on standard
# input, or fails saying what PyPI answered instead. Values travel through
# pipes and standard output only.
json_member() {
  python3 -c '
import json
import sys

name = sys.argv[1]
try:
    document = json.load(sys.stdin)
except ValueError as exc:
    sys.exit(f"ERROR: the answer is not JSON: {exc}")
document = document if isinstance(document, dict) else {}
value = document.get(name)
if isinstance(value, str) and value:
    print(value)
    sys.exit(0)
errors = document.get("errors")
if isinstance(errors, list) and errors:
    reasons = "; ".join("%s: %s" % (e.get("code"), e.get("description")) for e in errors if isinstance(e, dict))
    sys.exit("ERROR: %s: %s" % (document.get("message", "the request was refused"), reasons))
sys.exit("ERROR: the answer carries no " + name)
' "$1"
}

# curl_https: one request to an https URL, no other protocol, no redirect;
# an HTTP error fails with the answer still written, so json_member says why.
curl_https() {
  curl --silent --show-error --fail-with-body --proto '=https' --max-time 30 "$@"
}

# mask hides a token from the job's log (GitHub Actions only).
mask() {
  if [ "${GITHUB_ACTIONS:-}" = "true" ]; then
    echo "::add-mask::$1"
  fi
}

# 4. One publish attestation per wheel, signed with the job's identity.
ACTIONS_ID_TOKEN_REQUEST_URL="$REQUEST_URL" ACTIONS_ID_TOKEN_REQUEST_TOKEN="$REQUEST_TOKEN" \
  "$PY" -m pypi_attestations sign "${WHEELS[@]}"
ATTESTATIONS=()
for wheel in "${WHEELS[@]}"; do
  if [ ! -f "$wheel.publish.attestation" ]; then
    echo "ERROR: pypi-attestations wrote no $wheel.publish.attestation" >&2
    exit 1
  fi
  ATTESTATIONS+=("$wheel.publish.attestation")
done

# 5. The upload token, minted from the job's OIDC token.
AUDIENCE="$(curl_https "$AUDIENCE_URL" | json_member audience)"
case "$AUDIENCE" in
  *[!A-Za-z0-9._:-]*)
    echo "ERROR: $AUDIENCE_URL answered $AUDIENCE, which is not an audience" >&2
    exit 1
    ;;
esac
case "$REQUEST_URL" in
  *\?*) SEPARATOR="&" ;;
  *) SEPARATOR="?" ;;
esac
OIDC_TOKEN="$(printf 'header = "Authorization: bearer %s"\n' "$REQUEST_TOKEN" |
  curl_https --config - "$REQUEST_URL${SEPARATOR}audience=$AUDIENCE" | json_member value)"
mask "$OIDC_TOKEN"
case "$OIDC_TOKEN" in
  *[!A-Za-z0-9._-]*)
    echo "ERROR: the job's OIDC token is not a JWT" >&2
    exit 1
    ;;
esac
UPLOAD_TOKEN="$(printf '{"token": "%s"}' "$OIDC_TOKEN" |
  curl_https --header "Content-Type: application/json" --data-binary @- "$MINT_URL" | json_member token)"
mask "$UPLOAD_TOKEN"

# 6. The upload.
TWINE_USERNAME="__token__" TWINE_PASSWORD="$UPLOAD_TOKEN" \
  "$PY" -m twine upload --non-interactive --skip-existing --attestations --repository-url "$UPLOAD_URL" \
  "${WHEELS[@]}" "${ATTESTATIONS[@]}"
echo "upload-pypi: uploaded version $VERSION, each wheel with its publish attestation"
