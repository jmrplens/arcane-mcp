# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# File headers: the copyright and license lines (D58). Included by the Makefile's `-include mk/*.mk`.
#
#   make check-file-headers   # every source file opens with the header (part of make check)
#   make fix-file-headers     # write it into every source file missing it
#
# check-file-headers: fail when a source file of the repository (the files
# git holds and the untracked ones it would add, a local plan/ aside) does not open
# with the copyright and license header cmd/internal/fileheader spells, or
# carries another copyright or license notice. It reads git's file list, so it
# runs in a checkout. Part of make check and of CI's generated job.
#
# fix-file-headers: write the header into every source file that does not
# open with it and carries no other notice, after a shebang, an encoding
# declaration, a Dockerfile parser directive or a CSS @charset rule, and
# inside an Astro component's frontmatter. A file with another notice is left
# for a hand edit.

.PHONY: check-file-headers fix-file-headers

check: check-file-headers

check-file-headers:
	go run ./cmd/audit_file_headers/

fix-file-headers:
	go run ./cmd/audit_file_headers/ -fix
