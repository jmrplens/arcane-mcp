#!/usr/bin/env bash
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# Mutation testing of one package with gremlins, INVERT_LOGICAL on, so each
# operand of && and || has to matter to some test.
#
# Usage: scripts/coverage-mutants.sh <package> [budget] [floor] [ceiling]
#   budget   seconds each mutant may run (default 300); the coefficient gremlins
#            multiplies its own baseline by is derived from it
#   floor    the least budget or ceiling accepted (default 10): below the cost
#            of starting go test every mutant reads TIMED OUT having never run
#   ceiling  upper bound of a mutant's deadline (default 3600)
#   TAGS            build tags for both the baseline and gremlins (TAGS=e2e)
#   MUTANT_WORKERS  gremlins workers (default 2)
#   MUTANT_MIN_FREE_GB  free space required to start (default 6)
#   MUTANT_MEMORY_MAX   address space each process gremlins starts may use, in
#                   whole GiB (default 8; 0 for no ceiling). Linux only
#   GREMLINS_FLAGS  extra gremlins flags (not -t/--tags, -i, --coverpkg or
#                   --timeout-coefficient, which the baseline must agree with)
#
# Block mode, which runs gremlins on a few files at a time, each block with a
# build cache of its own that is deleted when the block ends:
#   MUTANT_BLOCK_FILES  files per block (0, the default: one block of every
#                       file selected; without FILES or CHANGED, block mode
#                       is off and the whole package is one gremlins run)
#   FILES               only these files of the package (names or paths,
#                       separated by spaces)
#   CHANGED             only the package's files changed against this git ref
#                       (committed, uncommitted and new); CHANGED=auto takes
#                       origin/main, else main
#   MUTANT_REPORT       also write the combined report to this file (the
#                       format make coverage-mutants-hand reads)
#
# A changed package's survivors are triaged with make coverage-mutants-hand
# (D48 in docs/decisions.md): each is killed by a new test or recorded as
# equivalent; not a literal zero. Ported from jmrplens/gitlab-mcp-server; its
# --integration/-coverpkg modes and its Windows path handling are not carried
# over.
set -euo pipefail
# bash's `time` prints the locale's decimal separator; awk reads only a dot.
export LC_ALL=C

if ! command -v gremlins >/dev/null 2>&1; then
  echo "gremlins: not on PATH; install it with: go install github.com/go-gremlins/gremlins/cmd/gremlins@v0.8.0, the version conditions.yml pins (and put \$(go env GOPATH)/bin, or your GOBIN, on PATH)" >&2
  exit 2
fi

PKG=${1:?usage: coverage-mutants.sh <package> [budget] [floor] [ceiling]}
BUDGET=${2:-300}
FLOOR=${3:-10}
CEILING=${4:-3600}
TAGS=${TAGS:-}
WORKERS=${MUTANT_WORKERS:-2}
# The report path is read from where the command ran, before the cd below.
if [ -n "${MUTANT_REPORT:-}" ]; then
  MUTANT_REPORT=$(realpath -m -- "$MUTANT_REPORT")
fi

# awk reads the leading digits of anything, so 2h would silently be 2.
for knob in "MUTANT_BUDGET=$BUDGET" "MUTANT_BUDGET_FLOOR=$FLOOR" "MUTANT_DEADLINE_MAX=$CEILING"; do
  if ! [[ ${knob#*=} =~ ^[0-9]+([.][0-9]+)?$ ]]; then
    echo "gremlins: ${knob} is not a number of seconds" >&2
    exit 1
  fi
done
if ! [[ $WORKERS =~ ^[1-9][0-9]*$ ]]; then
  echo "gremlins: MUTANT_WORKERS=$WORKERS is not a positive whole number" >&2
  exit 1
fi
# A leading zero would make bash read the number as octal; more than 1 PiB
# bounds nothing and in the end overflows the arithmetic.
MEMORY_MAX=${MUTANT_MEMORY_MAX:-8}
if ! [[ $MEMORY_MAX =~ ^(0|[1-9][0-9]{0,6})$ ]] || [ "$MEMORY_MAX" -gt 1048576 ]; then
  echo "gremlins: MUTANT_MEMORY_MAX=$MEMORY_MAX is not a whole number of GiB, without leading zeros, up to 1048576 (0 for no ceiling)" >&2
  exit 1
fi
# Each worker holds a copy of the module and its build output; on a shared
# disk a run that fills it breaks everyone's builds, so it is refused below
# MUTANT_MIN_FREE_GB (default 6) of free space.
min_free=${MUTANT_MIN_FREE_GB:-6}
free_kb=$(df -Pk "${TMPDIR:-/tmp}" | awk 'NR==2 {print $4}')
if [ "$free_kb" -lt $((min_free * 1024 * 1024)) ]; then
  echo "gremlins: less than ${min_free} GB free under ${TMPDIR:-/tmp}; refusing to start (MUTANT_MIN_FREE_GB sets the threshold)" >&2
  exit 1
fi
budget=$(awk -v w="$BUDGET" -v f="$FLOOR" 'BEGIN{print (w+0 < f+0) ? f : w}')
[ "$budget" = "$BUDGET" ] || echo "gremlins: MUTANT_BUDGET=${BUDGET}s is under the ${FLOOR}s floor; using ${budget}s"
ceiling=$(awk -v w="$CEILING" -v f="$FLOOR" 'BEGIN{print (w+0 < f+0) ? f : w}')
[ "$ceiling" = "$CEILING" ] || echo "gremlins: MUTANT_DEADLINE_MAX=${CEILING}s is under the ${FLOOR}s floor; using ${ceiling}s"

# The baseline must time the command gremlins times, so the flags that change
# that command are refused here and taken from TAGS instead.
read -r -a gremlins_flags <<<"${GREMLINS_FLAGS:-}"
for word in ${gremlins_flags[@]+"${gremlins_flags[@]}"}; do
  case "$word" in
    -t* | --tags* | -i | --integration* | --coverpkg* | --timeout-coefficient* | --timeout_coefficient*)
      echo "gremlins: GREMLINS_FLAGS: $word changes what the baseline has to time; use TAGS=<tags> for tags, and leave the coefficient to the budget" >&2
      exit 1
      ;;
  esac
done
tag_args=()
gremlins_tags=()
if [ -n "$TAGS" ]; then
  tag_args=(-tags "$TAGS")
  gremlins_tags=(--tags "$TAGS")
fi

# -trimpath: everything runs in a snapshot of the module in a new temporary
# directory (below), and without it that directory is part of the compile
# key, so no run could reuse what an earlier one compiled and each would add
# its own copy of the module's packages to the build cache. -count=1:
# gremlins multiplies the coefficient by its own coverage run, which the test
# cache would answer instantly. GOROOT: -trimpath drops the toolchain root
# from test binaries.
export GOFLAGS="${GOFLAGS:-} -trimpath -count=1"
GOROOT=$(go env GOROOT)
export GOROOT
root=$(go list -m -f '{{.Dir}}')

listing=$(go list -e ${tag_args[@]+"${tag_args[@]}"} -f '{{.Name}}
{{.Dir}}
{{len .TestGoFiles}} {{len .XTestGoFiles}}
{{join .GoFiles " "}}
{{with .Error}}{{.}}{{end}}' "$PKG")
{
  IFS= read -r pkgname
  IFS= read -r pkgdir
  read -r tests xtests
  read -r -a gofiles || true
  listerr=$(cat)
} <<<"$listing"
if [ -n "$listerr" ]; then
  echo "gremlins: go cannot load $PKG under build tags ${TAGS:-(none)}: $listerr; refusing to measure" >&2
  exit 1
fi
if [ "$tests $xtests" = "0 0" ]; then
  echo "gremlins: $PKG has no test files under build tags ${TAGS:-(none)}, so no mutant could be killed; refusing to measure" >&2
  exit 1
fi

# Block mode: the files to mutate (all, FILES or CHANGED) in blocks of
# MUTANT_BLOCK_FILES.
BLOCK_FILES=${MUTANT_BLOCK_FILES:-0}
if ! [[ $BLOCK_FILES =~ ^[0-9]+$ ]]; then
  echo "gremlins: MUTANT_BLOCK_FILES=$BLOCK_FILES is not a whole number" >&2
  exit 1
fi
in_package() {
  local want=$1 name
  for name in ${gofiles[@]+"${gofiles[@]}"}; do
    [ "$name" != "$want" ] || return 0
  done
  return 1
}
selected=()
blockmode=""
if [ -n "${FILES:-}" ]; then
  blockmode=1
  read -r -a wanted <<<"$FILES"
  for f in "${wanted[@]}"; do
    name=$(basename "$f")
    if ! in_package "$name"; then
      echo "gremlins: FILES: $f is not a non-test .go file of $PKG built under tags ${TAGS:-(none)}" >&2
      exit 1
    fi
    selected+=("$name")
  done
elif [ -n "${CHANGED:-}" ]; then
  blockmode=1
  ref=$CHANGED
  if [ "$ref" = auto ]; then
    ref=main
    git -C "$pkgdir" rev-parse --verify --quiet origin/main >/dev/null && ref=origin/main
  fi
  if ! git -C "$pkgdir" rev-parse --verify --quiet "$ref" >/dev/null; then
    echo "gremlins: CHANGED=$CHANGED: no git ref $ref" >&2
    exit 1
  fi
  while IFS= read -r name; do
    case "$name" in */* | *_test.go | "") continue ;; esac
    if in_package "$name"; then selected+=("$name"); fi
  done < <({ git -C "$pkgdir" diff --name-only --relative "$ref" -- . ; git -C "$pkgdir" ls-files --others --exclude-standard -- . ; } | sort -u)
  if [ "${#selected[@]}" -eq 0 ]; then
    echo "gremlins: no file of $PKG changed against $ref; nothing to measure"
    exit 0
  fi
  echo "gremlins: files of $PKG changed against $ref: ${selected[*]}"
elif [ "$BLOCK_FILES" -gt 0 ]; then
  blockmode=1
  selected=(${gofiles[@]+"${gofiles[@]}"})
fi

staged=""
workdir=""
out=""
profile=""
cleanup() {
  if [ -n "$staged" ] && [ -d "$staged" ]; then rm -rf "$staged"; fi
  if [ -n "$workdir" ] && [ -d "$workdir" ]; then rm -rf "$workdir"; fi
  if [ -n "$out" ]; then rm -f "$out"; fi
  if [ -n "$profile" ]; then rm -f "$profile"; fi
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# Everything below runs in a snapshot of the module outside the tree: gremlins
# (v0.8.0 and later) runs go test in the module itself, laying each mutant
# over the original file with -overlay, so an edit or a checkout in the tree
# during the run would change the code the mutants are measured against (and
# a tree written to during its coverage run makes gremlins fall back to one
# worker); and the staged copy of a package main would otherwise sit in the
# tree where any concurrent `go build ./...` or `go vet ./...` would read it.
# The snapshot leaves out .git, node_modules and dist. GNU tar exits 1 when a
# file changed while it was read, which is no reason to stop.
realroot=$root
workdir=$(mktemp -d)
snap="$workdir/$(basename "$realroot")"
mkdir "$snap"
(cd "$realroot" && { tar -cf - --exclude=./.git --exclude=node_modules --exclude=./dist --warning=no-file-changed . || [ $? -eq 1 ]; }) |
  (cd "$snap" && tar -xf -)
root=$snap
if [ "$pkgdir" = "$realroot" ]; then
  pkgdir=$snap
else
  pkgdir="$snap/${pkgdir#"$realroot"/}"
fi

# gremlins finds the package to test by walking up from the mutated file to a
# directory whose name ends in the package clause's name, else the module
# root. For `package main` under cmd/<name> that is the root, which has no Go
# files: go test exits 1 and every mutant reads KILLED unrun. Such a package
# is measured through a copy beside it named <dir>.mutants-<name>, which keeps
# every internal/ import and every ../ path legal; packages below it are not
# copied.
stage=""
case "$(basename "$pkgdir")" in
  *"$pkgname") ;;
  *) stage=1 ;;
esac


dir=$pkgdir
if [ -n "$stage" ]; then
  name="$(basename "$pkgdir").mutants-${pkgname}"
  staged_at="$(dirname "$pkgdir")/$name"
  if [ -e "$staged_at" ]; then
    echo "gremlins: ${staged_at#"$root"/} is already there (a previous run did not clean up); remove it and try again" >&2
    exit 1
  fi
  nested=$(cd "$pkgdir" && go list -e ${tag_args[@]+"${tag_args[@]}"} -f '{{.Dir}}' ./... | grep -vxF "$pkgdir" || true)
  echo "gremlins: $PKG is package $pkgname in a directory not ending in \"$pkgname\"; measuring a staged copy at ${staged_at#"$root"/}"
  staged=$staged_at
  mkdir "$staged"
  shopt -s dotglob nullglob
  for entry in "$pkgdir"/*; do
    if [ -n "$nested" ] && grep -qxF "$entry" <<<"$nested"; then
      continue
    fi
    cp -R "$entry" "$staged/"
  done
  shopt -u dotglob nullglob
  dir=$staged
fi
if [ "$dir" = "$root" ]; then
  scan=./...
  each=.
else
  scan="./${dir#"$root"/}/..."
  each="./${dir#"$root"/}"
fi

out=$(mktemp)
profile=$(mktemp)
baseline() {
  (cd "$root" && go test ${tag_args[@]+"${tag_args[@]}"} -cover -coverprofile "$profile" "$scan") >"$out" 2>&1
}

# A failing suite is refused: gremlins reads a failing run as a killed mutant,
# so every mutant of a broken package would read KILLED. The untimed run also
# warms the build cache the way gremlins' own run will find it.
(cd "$root" && go mod download)
if ! baseline; then
  cat "$out" >&2
  echo "gremlins: $PKG${staged:+ (staged copy)} does not pass its tests under -trimpath, so every mutant would read as killed; refusing to measure" >&2
  exit 1
fi
# The command gremlins runs per mutant, once unmutated: it compiles without
# coverage counters, which the run above does not, and it is a gate too.
if ! (cd "$root" && go test ${tag_args[@]+"${tag_args[@]}"} -failfast "$each") >"$out" 2>&1; then
  cat "$out" >&2
  echo "gremlins: $PKG fails go test -failfast $each, the command run per mutant; refusing to measure" >&2
  exit 1
fi

# gremlins sets each deadline to coefficient × its own coverage run with no
# floor, so on a fast package the default leaves every mutant TIMED OUT. The
# coefficient is the budget's multiple of the baseline (at least 8, at most
# 6000), held to the ceiling's multiple.
TIMEFORMAT=%3R
status=0
base=$({ time baseline; } 2>&1) || status=$?
if [ "$status" != 0 ]; then
  cat "$out" >&2
  echo "gremlins: $PKG passed its tests and then failed the timed run (flaky); refusing to measure" >&2
  exit 1
fi
if ! awk -v b="$base" 'BEGIN{exit !(b ~ /^[0-9]+\.[0-9]+$/ && b + 0 > 0)}'; then
  echo "gremlins: the timed baseline reads '$base', not a positive number of seconds" >&2
  exit 1
fi
read -r coeff cap <<<"$(awk -v b="$base" -v f="$budget" -v m="$ceiling" 'BEGIN{
  c = int(f / b) + 1; if (c < 8) c = 8; if (c > 6000) c = 6000
  k = int(m / b); if (k > 6000) k = 6000
  print c, k
}')"
if [ "$cap" -lt 2 ]; then
  echo "gremlins: the ${ceiling}s ceiling does not hold two ${base}s baselines; raise MUTANT_DEADLINE_MAX" >&2
  exit 1
fi
[ "$coeff" -le "$cap" ] || coeff=$cap
deadline=$(awk -v b="$base" -v c="$coeff" 'BEGIN{printf "%.1f", b * c}')
echo "gremlins: $PKG coverage run takes ${base}s, so -timeout-coefficient $coeff: about ${deadline}s per mutant (budget ${budget}s, ceiling ${ceiling}s, ${WORKERS} workers)"

# gremlins walks the whole directory, so a package with sub-packages (or
# testdata .go fixtures) would be measured with them. --exclude-files matches
# paths relative to the target, so "/" keeps exactly the package's own files.
excluded=""
for word in ${gremlins_flags[@]+"${gremlins_flags[@]}"}; do
  case "$word" in -E* | --exclude-files* | --exclude_files*) excluded=1 ;; esac
done
[ -n "$excluded" ] || gremlins_flags+=(--exclude-files=/)

# gremlins keeps its work directory (the coverage profile, the per-worker
# overlay files and mutated sources, and the go command's GOTMPDIR) under
# TMPDIR and leaves it behind when it is interrupted, so it gets a TMPDIR
# inside the workdir the EXIT trap removes. Not exec, for the same trap.
mkdir "$workdir/tmp"
cd "$root"

# The deadline bounds how long a mutant runs, not what it allocates: one that
# makes a loop endless can take the memory of the whole machine first. So
# gremlins, and every go command and test binary it starts, runs under an
# address-space limit: such a mutant dies with "out of memory", its test
# fails and gremlins reports it KILLED. The limit is per process, so N workers
# can hold N times as much. It is set in a subshell of its own (the baselines
# run no mutant and keep the caller's limit), and a tighter limit the caller
# set is kept.
memory_kib=""
if [ "$MEMORY_MAX" != 0 ]; then
  held=$(ulimit -Sv)
  if [ "$(uname -s)" != Linux ]; then
    echo "gremlins: no memory ceiling on $(uname -s): MUTANT_MEMORY_MAX relies on Linux to enforce ulimit -v"
  elif [ "$held" != unlimited ] && [ "$held" -le $((MEMORY_MAX * 1024 * 1024)) ]; then
    echo "gremlins: keeping the inherited limit of $((held / 1024)) MiB of address space per process, no higher than MUTANT_MEMORY_MAX=$MEMORY_MAX GiB"
  else
    memory_kib=$((MEMORY_MAX * 1024 * 1024))
    echo "gremlins: each process gremlins starts may use ${MEMORY_MAX} GiB of address space (MUTANT_MEMORY_MAX)"
  fi
fi
under_ceiling() (
  if [ -n "$memory_kib" ]; then ulimit -Sv "$memory_kib" || exit 1; fi
  exec "$@"
)

if [ -z "$blockmode" ]; then
  TMPDIR="$workdir/tmp" under_ceiling gremlins unleash --invert-logical --workers "$WORKERS" --timeout-coefficient "$coeff" \
    ${gremlins_tags[@]+"${gremlins_tags[@]}"} ${gremlins_flags[@]+"${gremlins_flags[@]}"} "$each"
  exit $?
fi

# Block mode. Each mutant recompiles its package and the test binary with the
# mutated file laid over the original by -overlay; that output is never
# reused, yet it lands in the build cache: a whole package of them filled the
# shared cache by gigabytes (measured with gremlins v0.6.0, which copied the
# module per worker; every overlay build still adds its own entries). So each
# block, and only block mode, runs with a GOCACHE of its own, made under the
# workdir (the same
# filesystem as TMPDIR), warmed by one go test so gremlins' own timing run
# compiles nothing, and deleted as soon as the block ends. It is the one
# exception to the shared cache: a cache that lives for one block and goes
# at once. The free-space floor is checked again before each block.
regex_escape() { sed 's/[][\.^$*+?(){}|]/\\&/g' <<<"$1"; }
size=$BLOCK_FILES
[ "$size" -gt 0 ] || size=${#selected[@]}
nblocks=$(( (${#selected[@]} + size - 1) / size ))
combined="$workdir/combined.txt"
: >"$combined"
status=0
for ((b = 0; b < nblocks; b++)); do
  block=("${selected[@]:b*size:size}")
  free_kb=$(df -Pk "$workdir" | awk 'NR==2 {print $4}')
  if [ "$free_kb" -lt $((min_free * 1024 * 1024)) ]; then
    echo "gremlins: less than ${min_free} GB free before block $((b + 1))/$nblocks; stopping (MUTANT_MIN_FREE_GB sets the threshold)" >&2
    status=1
    break
  fi
  others=()
  for name in ${gofiles[@]+"${gofiles[@]}"}; do
    keep=""
    for x in "${block[@]}"; do [ "$x" != "$name" ] || keep=1; done
    [ -n "$keep" ] || others+=("$(regex_escape "$name")")
  done
  flags=(--exclude-files=/)
  if [ "${#others[@]}" -gt 0 ]; then
    flags+=("--exclude-files=^($(IFS='|'; echo "${others[*]}"))\$")
  fi
  echo "gremlins: block $((b + 1))/$nblocks: ${block[*]} ($(df -Ph "$workdir" | awk 'NR==2 {print $4}') free)"
  cache=$(mktemp -d "$workdir/gocache.XXXXXX")
  log="$workdir/block-$b.txt"
  if ! GOCACHE="$cache" go test ${tag_args[@]+"${tag_args[@]}"} -failfast "$each" >/dev/null 2>&1; then
    echo "gremlins: block $((b + 1)): the package's tests fail with a fresh cache; refusing to measure" >&2
    rm -rf "$cache"
    status=1
    break
  fi
  set +e
  GOCACHE="$cache" TMPDIR="$workdir/tmp" under_ceiling gremlins unleash --invert-logical --workers "$WORKERS" --timeout-coefficient "$coeff" \
    ${gremlins_tags[@]+"${gremlins_tags[@]}"} ${gremlins_flags[@]+"${gremlins_flags[@]}"} "${flags[@]}" "$each" 2>&1 | tee "$log"
  run=${PIPESTATUS[0]}
  set -e
  rm -rf "$cache"
  # Exit 19 (gremlins v0.8.0 and later) says the block ran and the tests
  # judged none of its mutants: each one TIMED OUT, ERRORED or NOT VIABLE.
  # That is a result of the block, which its lines and the summary carry,
  # so the next block still runs; the run's status reports it at the end.
  if [ "$run" -eq 19 ]; then
    echo "gremlins: block $((b + 1)): no mutant reached a verdict (exit 19)" >&2
    status=19
  elif [ "$run" -ne 0 ]; then
    echo "gremlins: block $((b + 1)) exited $run" >&2
    status=$run
    break
  fi
  grep -E '^ *(KILLED|LIVED|NOT COVERED|TIMED OUT|NOT VIABLE|ERRORED|SKIPPED) ' "$log" >>"$combined" || true
  echo "gremlins: block $((b + 1)) done ($(df -Ph "$workdir" | awk 'NR==2 {print $4}') free after deleting its cache)"
done

# One report for every block: the mutant lines gremlins printed (the format
# make coverage-mutants-hand reads), then the figures per file and in total.
{
  cat "$combined"
  echo
  echo "Block-mode summary for $PKG (${#selected[@]} file(s) in $nblocks block(s)):"
  awk '
    match($0, /(KILLED|LIVED|NOT COVERED|TIMED OUT|NOT VIABLE|ERRORED|SKIPPED) [A-Z_]+ at [^:]+/) {
      line = substr($0, RSTART, RLENGTH)
      st = line; sub(/ [A-Z_]+ at .*/, "", st)
      file = line; sub(/.* at /, "", file)
      n[file, st]++; tot[st]++; files[file] = 1
    }
    END {
      printf "%-28s %7s %6s %12s %10s %11s %8s\n", "file", "killed", "lived", "not covered", "timed out", "not viable", "errored"
      for (f in files) printf "%-28s %7d %6d %12d %10d %11d %8d\n", f, n[f, "KILLED"], n[f, "LIVED"], n[f, "NOT COVERED"], n[f, "TIMED OUT"], n[f, "NOT VIABLE"], n[f, "ERRORED"]
      printf "Killed: %d, Lived: %d, Not covered: %d\nTimed out: %d, Not viable: %d, Errored: %d\n", tot["KILLED"], tot["LIVED"], tot["NOT COVERED"], tot["TIMED OUT"], tot["NOT VIABLE"], tot["ERRORED"]
    }' "$combined"
} >"$workdir/report.txt"
sed -n '/^Block-mode summary/,$p' "$workdir/report.txt"
if [ -n "${MUTANT_REPORT:-}" ]; then
  cp "$workdir/report.txt" "$MUTANT_REPORT"
  echo "gremlins: combined report written to $MUTANT_REPORT"
fi
exit "$status"
