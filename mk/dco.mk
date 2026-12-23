# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# Developer Certificate of Origin (D58). Included by the Makefile's `-include mk/*.mk`.
#
#   make check-dco                       # the branch's commits against origin/main
#   make check-dco DCO_BASE=<rev>        # ... against another base
#
# check-dco: fail when a commit of DCO_BASE..DCO_HEAD (origin/main..HEAD by
# default) carries no Signed-off-by trailer naming its author, the sign-off
# that certifies the Developer Certificate of Origin for it. A merge commit
# that brings no change of its own is not judged, and a declared bot's commits
# (cmd/audit_dco/bots.go) are exempt in a pull request that bot opened, which
# DCO_OPENED_BY names by its GitHub login. It reads git and nothing else, so
# run it before pushing; CI's dco job runs it on every pull request with the
# event's base and head, and DCO_FLAGS=-annotate. Not part of make check: its
# answer depends on the branch, not on the tree.

.PHONY: check-dco

DCO_BASE ?= origin/main
DCO_HEAD ?= HEAD
check-dco:
	go run ./cmd/audit_dco/ -base "$(DCO_BASE)" -head "$(DCO_HEAD)" -opened-by "$(DCO_OPENED_BY)" $(DCO_FLAGS)
