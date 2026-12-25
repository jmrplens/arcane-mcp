# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# Documentation quality gates (D35). Included by the Makefile's `-include mk/*.mk`.
#
#   make audit-doc-names   # action IDs and tool names in prose exist, catalog figures are current (part of make check)
#   make audit-tokens      # tools/list footprint vs the figures the docs quote (part of make check)
#   make gen-site-stats    # site/src/data/stats.json, the site's figures, counted from the code
#   make check-site-stats  # fail when it is stale (part of make check)
#   make lint-md           # markdownlint over every .md/.mdx (needs Node; docs-ci.yml runs it)
#   make audit-site-headers  # the published site's security headers (network; pages.yml runs it after each deploy, not part of make check)

MARKDOWNLINT_CLI2_VERSION := 0.24.2

.PHONY: audit-doc-names audit-tokens gen-site-stats check-site-stats lint-md audit-site-headers

check: audit-doc-names audit-tokens check-site-stats

audit-doc-names:
	go run ./cmd/audit_doc_names

audit-tokens:
	go run ./cmd/audit_tokens

gen-site-stats:
	go run ./cmd/gen_site_stats

check-site-stats:
	go run ./cmd/gen_site_stats -check

audit-site-headers:
	go run ./cmd/audit_site_headers

lint-md:
	npx --yes markdownlint-cli2@$(MARKDOWNLINT_CLI2_VERSION) "**/*.{md,mdx}"
