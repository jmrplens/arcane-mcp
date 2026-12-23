# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# Ratchets a pull request may not loosen. Included by the Makefile's `-include mk/*.mk`.
#
#   make check-ratchets                    # HEAD against its merge base with origin/main
#   make check-ratchets RATCHET_BASE=main  # ... with another base
#
# check-ratchets (cmd/audit_ratchets): compare the tree at RATCHET_HEAD with
# the tree at the merge base of RATCHET_BASE and RATCHET_HEAD, both read from
# git (so commit first): the e2e floor's "covered" and "modes"
# (test/e2e/coverage-floor.json) may not fall, and the number of open domain
# overviews (internal/domaindocs/domains, go run ./cmd/gen_tool_reference
# -open) may not grow. CI's ratchets job runs it on every pull request with the
# event's base and head, and RATCHET_FLAGS=-annotate. Not part of make check:
# its answer depends on the branch, not on the tree. In CI the head's own
# tool runs (this file, cmd/audit_ratchets and the ci.yml job are the pull
# request's), so the job catches changes nobody noticed; review of diffs to
# those three is the guard against a deliberate one.

.PHONY: check-ratchets

RATCHET_BASE ?= origin/main
RATCHET_HEAD ?= HEAD
check-ratchets:
	go run ./cmd/audit_ratchets/ -base "$(RATCHET_BASE)" -head "$(RATCHET_HEAD)" $(RATCHET_FLAGS)
