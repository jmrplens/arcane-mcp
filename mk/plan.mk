# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# Private working files. Included by the Makefile's `-include mk/*.mk`.
#
#   make check-plan-untracked   # no private working file is tracked (part of make check)
#
# check-plan-untracked: fail when git tracks a file that belongs to one
# checkout only: plan/ (working notes), agents/, .claude/ and CLAUDE.local.md
# (settings of coding agents) and NOTES-*, in any letter case.
# .gitignore keeps the usual ones out, so such a file is tracked only if
# somebody forced it in. It reads git's index, so a file untracked with
# `git rm --cached` passes before the commit that removes it. No network and no
# Go build. Part of make check and of CI's generated job.

.PHONY: check-plan-untracked

check: check-plan-untracked

# git's own path patterns: without `glob`, a * also matches a slash.
PRIVATE_PATHS := ':(icase)plan' ':(icase)agents' ':(icase).claude' ':(icase)CLAUDE.local.md' \
	':(icase,glob)**/NOTES-*' ':(icase,glob)**/NOTES-*/**'

check-plan-untracked:
	@tracked="$$(git -c core.quotePath=false ls-files -- $(PRIVATE_PATHS))" || exit 1; \
	if [ -n "$$tracked" ]; then \
		echo "private working files are tracked; untrack them with git rm --cached:"; \
		echo "$$tracked" | sed 's/^/  /'; \
		exit 1; \
	fi; \
	echo "OK: no private working file is tracked."
