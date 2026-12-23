# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# Native Go fuzzing. Included by the Makefile's `-include mk/*.mk`.
#
#   make fuzz                          # every target, FUZZTIME each (30s)
#   make fuzz FUZZTIME=10m             # a longer run
#   make fuzz FUZZ=FuzzReadSSE         # the targets whose name matches (a regexp)
#   make fuzz FUZZ=./internal/openapi:FuzzParse   # exactly one target
#   make fuzz FUZZFLAGS='-parallel 2'  # extra go test flags (fewer workers)
#   make fuzz-list                     # the targets, as the JSON list CI uses
#
# The targets are every `func FuzzXxx(f *testing.F)` under cmd/ and
# internal/, found by name, so a new one joins `make fuzz` and the CI matrix
# (.github/workflows/fuzz.yml) without editing either. go test fuzzes one
# target of one package at a time, so they run one after another; a failing
# target does not stop the others, and the run fails at the end. A failure
# writes its input to the package's testdata/fuzz/<Target>/: commit it with
# the fix and plain `go test` replays it from then on, as it replays every
# f.Add seed (without fuzzing).

.PHONY: fuzz fuzz-list

FUZZTIME  ?= 30s
FUZZ      ?= .
FUZZFLAGS ?=

# ./internal/wiring:FuzzStdioTransport, one per target, sorted.
FUZZ_TARGETS = $(shell grep -rEo --include='*_test.go' '^func Fuzz[A-Za-z0-9_]*[(]f [*]testing[.]F[)]' cmd internal \
	| sed -E 's|^(.*)/[^/]*:func (Fuzz[A-Za-z0-9_]*)[^A-Za-z0-9_].*$$|./\1:\2|' | sort -u \
	| awk -F: -v want='$(FUZZ)' 'index(want, ":") ? $$0 == want : $$2 ~ want')

## fuzz: run each fuzz target for FUZZTIME (FUZZ narrows by name).
fuzz:
	@test -n "$(strip $(FUZZ_TARGETS))" || { echo "no fuzz target matches '$(FUZZ)'"; exit 2; }
	@failed=""; \
	for t in $(FUZZ_TARGETS); do \
		pkg=$${t%%:*}; name=$${t##*:}; \
		echo "== $$name ($$pkg, $(FUZZTIME))"; \
		go test $$pkg -run '^$$' -fuzz "^$$name\$$" -fuzztime=$(FUZZTIME) $(FUZZFLAGS) || failed="$$failed $$name"; \
	done; \
	if [ -n "$$failed" ]; then echo "fuzz targets failed:$$failed"; exit 1; fi

## fuzz-list: the fuzz targets as a JSON array of "package:Target".
fuzz-list:
	@printf '['; sep=""; for t in $(FUZZ_TARGETS); do printf '%s"%s"' "$$sep" "$$t"; sep=","; done; printf ']\n'
