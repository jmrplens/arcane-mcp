#!/usr/bin/env bash
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# check-homebrew-formula.sh runs inside the ghcr.io/homebrew/brew image (make
# homebrew): `brew style` and `brew audit --strict` on the formula as
# the tap will hold it, then a real `brew install` and `brew test` of the same
# formula rendered with file:// URLs to the snapshot's assets (mounted at
# /assets, the repository at /repo), so nothing is downloaded from a release
# that does not exist yet.
#
# Usage (in the container): check-homebrew-formula.sh <formula.rb> <local-formula.rb>
set -euo pipefail

FORMULA="${1:?Usage: $0 <formula.rb> <local-formula.rb>}"
LOCAL="${2:?Usage: $0 <formula.rb> <local-formula.rb>}"
export HOMEBREW_NO_AUTO_UPDATE=1 HOMEBREW_NO_ANALYTICS=1 HOMEBREW_NO_ENV_HINTS=1 HOMEBREW_NO_INSTALL_FROM_API=1

brew --version | sed -n 1p
brew tap-new --no-git jmrplens/tap > /dev/null
cp "$FORMULA" "$(brew --repo jmrplens/tap)/Formula/arcane-mcp.rb"
# Homebrew loads a formula of a third-party tap only once it is trusted. The
# install below needs no such step: without a terminal, as here, `brew install`
# of a full name trusts it directly. In a terminal it asks once to confirm (y
# or n, and n aborts the install), unless --yes is given.
brew trust --formula jmrplens/tap/arcane-mcp
brew style jmrplens/tap/arcane-mcp
brew audit --strict --formula jmrplens/tap/arcane-mcp
echo "brew style and brew audit --strict: no offenses"

brew tap-new --no-git jmrplens/local > /dev/null
cp "$LOCAL" "$(brew --repo jmrplens/local)/Formula/arcane-mcp.rb"
brew install --formula jmrplens/local/arcane-mcp
brew test jmrplens/local/arcane-mcp
prefix="$(brew --prefix arcane-mcp)"
for f in bin/arcane-mcp LICENSE THIRD_PARTY_NOTICES; do
  [[ -e "$prefix/$f" ]] || { echo "check-homebrew-formula: $f is not installed in $prefix" >&2; exit 1; }
done
cmp "$prefix/bin/arcane-mcp" /assets/arcane-mcp-linux-"$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')"
echo "brew install and brew test: $("$prefix/bin/arcane-mcp" --version), the release binary byte for byte"
