#!/usr/bin/env bash
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# Statement coverage of the arcane-mcp binary over an e2e run, as
# gitlab-mcp-server's COVER=1 reports it: the binary built with -cover writes
# counter files into GOCOVERDIR when it exits cleanly (a killed process
# writes none), and this merges them and prints the figure. Reported, never
# gated: no floor applies.
#
# Usage: scripts/e2e-cover-report.sh <GOCOVERDIR> [profile]
#   profile  where to write the merged text profile (go tool cover -html or
#            -func reads it); default <GOCOVERDIR>/e2e.cover.out
#
# It prints one line per package and the total. With GITHUB_STEP_SUMMARY set
# it appends the total there too. Exit status: 0 reported (or nothing to
# report: no counter files, said on stderr); 1 the data could not be read.
set -euo pipefail
export LC_ALL=C

dir=${1:?usage: scripts/e2e-cover-report.sh <GOCOVERDIR> [profile]}
profile=${2:-$dir/e2e.cover.out}

if ! compgen -G "$dir/covcounters.*" >/dev/null; then
  echo "e2e cover: no counter files in $dir: was the binary built with -cover, given GOCOVERDIR, and stopped cleanly?" >&2
  exit 0
fi
go tool covdata percent -i="$dir"
go tool covdata textfmt -i="$dir" -o="$profile"
total=$(go tool cover -func="$profile" | awk '/^total:/ {print $NF}')
line="e2e cover: the arcane-mcp binary's statements run by this e2e run: $total (reported, no floor; profile $profile)"
echo "$line"
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  echo "$line" >>"$GITHUB_STEP_SUMMARY"
fi
