# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# Condition coverage (gobco) and mutation testing (gremlins), one package at a
# time, on top of the statement-coverage gate of `make cover`. Ported from
# jmrplens/gitlab-mcp-server; the reasons for each step are in the scripts.
#
# Install the tools once, at the versions conditions.yml pins (the scripts
# look for them on PATH; coverage-mutants.sh reads gremlins v0.8.0's exit
# codes and statuses):
#   go install github.com/rillig/gobco@v1.3.4
#   go install github.com/go-gremlins/gremlins/cmd/gremlins@v0.8.0
#
# The Makefile's own PKG is the module path, so these targets require PKG to
# come from the command line or the environment.

.PHONY: coverage-conditions coverage-mutants coverage-mutants-hand

## coverage-conditions: conditions of PKG never evaluated both ways (gobco).
# make coverage-conditions PKG=./internal/toolutil [TAGS=e2e] [GOBCO_GATE=all]
# Exit 3 from the script means the gate failed (make then reports status 2).
coverage-conditions:
	@case "$(origin PKG)" in command\ line|environment) ;; *) echo "usage: make coverage-conditions PKG=./internal/toolutil [TAGS=e2e] [GOBCO_GATE=all]"; exit 2;; esac
	@scripts/coverage-conditions.sh $(PKG) $(TAGS)

## coverage-mutants: mutation-test PKG (gremlins, INVERT_LOGICAL on).
# make coverage-mutants PKG=./internal/toolutil [MUTANT_WORKERS=2] [TAGS=e2e]
#   [MUTANT_BLOCK_FILES=3] [FILES="a.go b.go" | CHANGED=auto|<ref>] [MUTANT_REPORT=out.txt]
# Block mode (MUTANT_BLOCK_FILES, FILES or CHANGED) runs a few files at a time,
# each block with a build cache of its own deleted when it ends, and prints one
# combined report; D48's review rule runs CHANGED=auto. MUTANT_BUDGET is
# the per-mutant budget in seconds the timeout coefficient is derived from;
# the floor keeps it above the cost of starting go test; the ceiling bounds a
# hanging mutant. MUTANT_MEMORY_MAX=<GiB> (8 by default, 0 for none; Linux)
# bounds the memory of each process a mutant runs in, here and in
# coverage-mutants-hand: the scripts read it from the environment, where make
# puts what its command line sets.
MUTANT_BUDGET ?= 300
MUTANT_BUDGET_FLOOR ?= 10
MUTANT_DEADLINE_MAX ?= 3600
MUTANT_WORKERS ?= 2
coverage-mutants:
	@case "$(origin PKG)" in command\ line|environment) ;; *) echo "usage: make coverage-mutants PKG=./internal/toolutil [MUTANT_WORKERS=2] [TAGS=e2e]"; exit 2;; esac
	@MUTANT_WORKERS=$(MUTANT_WORKERS) TAGS=$(TAGS) MUTANT_BLOCK_FILES="$(MUTANT_BLOCK_FILES)" FILES="$(FILES)" CHANGED="$(CHANGED)" MUTANT_REPORT="$(MUTANT_REPORT)" \
		scripts/coverage-mutants.sh $(PKG) $(MUTANT_BUDGET) $(MUTANT_BUDGET_FLOOR) $(MUTANT_DEADLINE_MAX)

## coverage-mutants-hand: re-run gremlins' survivors of PKG by hand.
# make coverage-mutants-hand PKG=./internal/config REPORT=gremlins.txt [HAND_STATUS="LIVED,NOT COVERED"] [MUTANT_WORKERS=2] [HAND_TRANSPORT=1]
# REPORT is the output of make coverage-mutants (or its JSON); each LIVED and
# NOT COVERED mutant is applied alone in a scratch copy and the package's
# tests run on it (see the script for why gremlins' figures need this).
# HAND_TRANSPORT=1 runs a mutant those tests leave alive against the
# transport modules too (test/e2e/stdio and test/e2e/http, the binary built
# from the mutated copy, as make test-e2e-transport does): code such as the
# e2e harness's launcher is run only by them.
HAND_STATUS ?= LIVED,NOT COVERED
HAND_TRANSPORT ?=
coverage-mutants-hand:
	@case "$(origin PKG)" in command\ line|environment) ;; *) echo "usage: make coverage-mutants-hand PKG=./internal/config REPORT=gremlins.txt [MUTANT_WORKERS=2]"; exit 2;; esac
	@test -n "$(REPORT)" || { echo "usage: make coverage-mutants-hand PKG=./internal/config REPORT=gremlins.txt [MUTANT_WORKERS=2]"; exit 2; }
	@python3 scripts/coverage-mutants-hand.py --pkg $(PKG) --report $(REPORT) --status "$(HAND_STATUS)" --jobs $(MUTANT_WORKERS) $(if $(HAND_TRANSPORT),--transport)
