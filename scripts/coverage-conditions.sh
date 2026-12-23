#!/usr/bin/env bash
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# Condition coverage of one package with gobco: every boolean condition, and
# every operand of &&, || and !, that no test evaluated both ways.
#
# Usage: scripts/coverage-conditions.sh <package> [tags]
#   GOBCO_GATE=all     fail (exit 3) on any condition not evaluated both ways
#   GOBCO_TEST_FLAGS   extra go test flags, one word each (-timeout=30m)
#
# Exit status: 0 measured; 3 measured and the gate failed; 1 or 2 nothing was
# measured (go cannot load the package, its tests fail, gobco reports 0/0).
# Ported from jmrplens/gitlab-mcp-server; arcane-mcp builds on linux only, so
# its per-platform gate (GOBCO_GATE=beyond:GOOS/GOARCH) is not carried over.
set -euo pipefail
export LC_ALL=C

if ! command -v gobco >/dev/null 2>&1; then
  echo "gobco: not on PATH; install it with: go install github.com/rillig/gobco@v1.3.4, the version conditions.yml pins (and put \$(go env GOPATH)/bin, or your GOBIN, on PATH)" >&2
  exit 2
fi

PKG=${1:?usage: coverage-conditions.sh <package> [tags]}
TAGS=${2:-}
tag_args=()
gobco_args=()
if [ -n "$TAGS" ]; then
  tag_args=(-tags "$TAGS")
  gobco_args=("-test=-tags=$TAGS")
fi
read -r -a test_flags <<<"${GOBCO_TEST_FLAGS:-}"
for flag in ${test_flags[@]+"${test_flags[@]}"}; do
  gobco_args+=("-test=$flag")
done

GATE=${GOBCO_GATE:-}
if [ -n "$GATE" ] && [ "$GATE" != all ]; then
  echo "gobco: GOBCO_GATE=$GATE is not 'all' (or empty); refusing to measure" >&2
  exit 2
fi

# gobco parses every *.go file of the directory and ignores build constraints,
# so the files the go command leaves out (the e2e-tagged ones without
# TAGS=e2e, a dot or underscore file) have to be removed from a staged copy.
listing=$(go list -e ${tag_args[@]+"${tag_args[@]}"} -f '{{.Dir}}
{{with .Module}}{{.Dir}}{{end}}
{{len .TestGoFiles}} {{len .XTestGoFiles}}
{{join .GoFiles " "}} {{join .TestGoFiles " "}} {{join .XTestGoFiles " "}}
{{join .TestGoFiles " "}}
{{with .Error}}{{.}}{{end}}' "$PKG")
{
  IFS= read -r pkgdir
  IFS= read -r moddir
  read -r tests xtests
  read -r -a built
  read -r -a internal_tests || true
  listerr=$(cat)
} <<<"$listing"
if [ -n "$listerr" ]; then
  echo "gobco: go cannot load $PKG under build tags ${TAGS:-(none)}: $listerr; refusing to measure (a package behind a tag is measured with TAGS=<tag>)" >&2
  exit 1
fi
if [ "$tests $xtests" = "0 0" ]; then
  echo "gobco: $PKG has no test files under build tags ${TAGS:-(none)}, so gobco would measure nothing; refusing to measure" >&2
  exit 1
fi

listed() {
  local want=$1 name
  shift
  for name in "$@"; do
    [ "$name" != "$want" ] || return 0
  done
  return 1
}

# gobco instruments a file only when a go/build context holding GOOS and
# GOARCH alone accepts its constraint, so a kept file behind a tag (e2e) would
# be compiled but silently left out of the report. Those constraint lines are
# blanked in the copy, line for line, so reported positions stay the original's.
platform_names=" unix $(go tool dist list | tr '/' '\n' | sort -u | tr '\n' ' ')"
beyond_platform() {
  local name
  while IFS= read -r name; do
    case "$platform_names" in
      *" $name "*) ;;
      *) return 0 ;;
    esac
  done < <(awk '/^package[ \t]/ { exit }
    /^\/\/go:build[ \t]/ {
      sub(/^\/\/go:build[ \t]+/, "")
      n = split($0, names, /[^A-Za-z0-9_.]+/)
      for (i = 1; i <= n; i++) if (names[i] != "") print names[i]
    }' "$1")
  return 1
}

left_out=()
shopt -s nullglob dotglob
for path in "$pkgdir"/*.go; do
  name=${path##*/}
  if [ -f "$path" ] && ! listed "$name" ${built[@]+"${built[@]}"}; then
    left_out+=("$name")
  fi
done
shopt -u nullglob dotglob
constrained=()
for name in ${built[@]+"${built[@]}"}; do
  if beyond_platform "$pkgdir/$name"; then
    constrained+=("$name")
  fi
done

# gobco type-checks the external test package against the package compiled
# without its test files, so an export_test.go (package X, exposing internals
# to package X_test) leaves the external tests undefined names and gobco
# panics. The copy renames such files to non-test files; their own
# conditions, if any, are then reported too.
exported=()
if [ "$xtests" != 0 ]; then
  for name in ${internal_tests[@]+"${internal_tests[@]}"}; do
    case "$name" in export*_test.go | *_export_test.go) exported+=("$name") ;; esac
  done
fi

workdir=""
report=""
cleanup() {
  if [ -n "$workdir" ] && [ -d "$workdir" ]; then rm -rf "$workdir"; fi
  if [ -n "$report" ]; then rm -f "$report"; fi
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
report=$(mktemp)

# The copy is of the whole module, outside the tree, so import paths, relative
# testdata paths and directory names stay the original's.
target=$pkgdir
if [ "${#left_out[@]}" -gt 0 ] || [ "${#constrained[@]}" -gt 0 ] || [ "${#exported[@]}" -gt 0 ]; then
  echo "gobco: measuring $PKG in a staged copy of the module${left_out[*]:+ without ${left_out[*]} (not built here, not measured)}${constrained[*]:+; constraint lines blanked in ${constrained[*]}}${exported[*]:+; ${exported[*]} built as non-test files}"
  workdir=$(mktemp -d)
  module="$workdir/$(basename "$moddir")"
  mkdir "$module"
  (cd "$moddir" && tar -cf - --exclude=./.git --exclude=node_modules --exclude=./dist --exclude=./site .) |
    (cd "$module" && tar -xf -)
  target=$module
  [ "$pkgdir" = "$moddir" ] || target="$module/${pkgdir#"$moddir"/}"
  for name in ${left_out[@]+"${left_out[@]}"}; do
    rm -f "$target/$name"
  done
  for name in ${constrained[@]+"${constrained[@]}"}; do
    awk '!body && /^package[ \t]/ { body = 1 } !body && /^\/\/go:build[ \t]/ { print ""; next } { print }' \
      "$target/$name" >"$target/$name.blanked"
    mv "$target/$name.blanked" "$target/$name"
  done
  for name in ${exported[@]+"${exported[@]}"}; do
    mv "$target/$name" "$target/${name%_test.go}_gobco.go"
  done
fi

# gobco prints its figures even when its go test fails, so a failure is said
# out loud: those figures are not a measurement.
(cd "$target" && gobco ${gobco_args[@]+"${gobco_args[@]}"}) | tee "$report" || {
  status=$?
  echo "gobco: gobco exited $status on $PKG, so any figure above is not a measurement: its go test failed, or it could not instrument the package" >&2
  exit "$status"
}

# 0/0 is what gobco prints when no test wrote its counts or it instrumented
# nothing; both read like a package with nothing left to test.
if ! grep -qE '^Condition coverage: [0-9]+/[1-9][0-9]*$' "$report"; then
  echo "gobco: the report above measured no condition of $PKG (0/0 or no figure); refusing to pass it on as a measurement" >&2
  exit 1
fi

[ -n "$GATE" ] || exit 0

held=()
while IFS= read -r line; do
  held+=("$line")
done < <(grep -E '^[^:]+\.go:[0-9]+:[0-9]+: condition .*(but never (true|false)|was never evaluated)$' "$report" || true)
if [ "${#held[@]}" -gt 0 ]; then
  echo "gobco: GOBCO_GATE=all: ${#held[@]} condition(s) of $PKG were not evaluated both ways:" >&2
  printf '  %s\n' "${held[@]}" >&2
  exit 3
fi
echo "gobco: GOBCO_GATE=all: every condition of $PKG was evaluated both ways"
