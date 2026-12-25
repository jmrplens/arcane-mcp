# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# e2e coverage record (cmd/audit_e2e_coverage). Included by the Makefile's
# `-include mk/*.mk`.
#
#   make e2e-up && make test-e2e && make e2e-coverage-record && make e2e-down
#   make e2e-coverage-adopt [E2E_ADOPT_COMMIT=<sha> | E2E_ADOPT_RUN=<id>]
#   make gen-site-stats            # after an adoption: the site shows the record's figures
#   make check-e2e-coverage        # offline: no estate, no network
#
# The live suite writes test/e2e/.ledger.json (git-ignored). The committed
# artefacts are test/e2e/coverage-record.json and the two pages
# site/src/content/docs/{,es/}testing/e2e-coverage.md drawn from it; the
# committed record is CI's (D59): the stdio leg of e2e.yml on a GitHub runner
# (cgroup v2), taken with e2e-coverage-adopt. A run here folds to a local
# record beside it (test/e2e/coverage-record.local.json, git-ignored).

.PHONY: check-v3-sync e2e-coverage-record e2e-coverage-adopt check-e2e-coverage-local gen-e2e-coverage-page check-e2e-coverage check-e2e-coverage-static

# Extra flags for the fold, e.g. E2E_COVERAGE_FLAGS=-allow-failures to record
# a run in which a flaky subtest failed (the record then says so and
# check-e2e-coverage reports it).
E2E_COVERAGE_FLAGS ?=

# Fold the ledger of the last full live run here into the local record and
# judge it without the canonical rules. Refuses a run filtered with -run/-skip
# or with failing subtests (see E2E_COVERAGE_FLAGS).
e2e-coverage-record:
	go run ./cmd/audit_e2e_coverage -record -local $(E2E_COVERAGE_FLAGS)
	go run ./cmd/audit_e2e_coverage -check-record -local

# Judge the local record again (after editing declarations, say).
check-e2e-coverage-local:
	go run ./cmd/audit_e2e_coverage -check-record -local

# Take CI's record into the tree: the e2e-coverage-stdio artifact of the
# newest completed e2e.yml run of E2E_ADOPT_COMMIT (default HEAD; a full SHA,
# or one abbreviated to at least 7 hex digits, resolved to the one commit it
# names in this repository or, failing that, on GitHub, and refused when it
# names several or none), or of the run E2E_ADOPT_RUN names (a release run's E2E gate, say). Needs
# GITHUB_TOKEN (artifacts are served only to an authenticated caller). Only
# a run that succeeded is adopted: by commit, the newest completed run must
# have succeeded (otherwise the adoption is refused with its conclusion, never
# taken from an older green run), and a named run must have succeeded. The
# record is held to the run, judged as the committed record, and written with
# both pages only when nothing is found.
E2E_ADOPT_RUN ?=
E2E_ADOPT_COMMIT ?= $(shell git rev-parse HEAD 2>/dev/null)
e2e-coverage-adopt:
	go run ./cmd/audit_e2e_coverage -adopt $(if $(E2E_ADOPT_RUN),-adopt-run $(E2E_ADOPT_RUN),-adopt-commit $(E2E_ADOPT_COMMIT))

# Reclassify the committed record under the current test/e2e/untested.yaml
# and host-dependent declarations, and redraw both pages from it. Offline:
# run it after editing untested.yaml or the page generator.
gen-e2e-coverage-page:
	go run ./cmd/audit_e2e_coverage -render

# The offline gate: the static scan of test/e2e/suite against the catalog and
# untested.yaml, the record against the catalog, the declarations and the
# suite, and both pages against a fresh rendering of the record.
check-e2e-coverage:
	go run ./cmd/audit_e2e_coverage -check

# The static scan alone (what each scenario names), for a tree whose record
# is still to be refreshed.
check-e2e-coverage-static:
	go run ./cmd/audit_e2e_coverage -static

# The leftovers of the Arcane v3 sync (v3-sync skips and untested
# entries). CI fails on any on main, on pull requests into main and on
# release tags; elsewhere this lists them (and exits 1 while there are some).
check-v3-sync:
	go run ./cmd/audit_e2e_coverage -forbid-v3-sync
