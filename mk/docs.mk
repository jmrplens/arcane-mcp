# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# Documentation quality gates (D35). Included by the Makefile's `-include mk/*.mk`.
#
#   make audit-doc-names   # action IDs and tool names in prose exist, catalog figures are current (part of make check)
#   make audit-tokens      # tools/list footprint vs the figures the docs quote (part of make check)
#   make lint-md           # markdownlint over every .md/.mdx (needs Node; docs-ci.yml runs it)
#   make audit-site-headers  # the published site's security headers (network; pages.yml runs it after each deploy, not part of make check)

MARKDOWNLINT_CLI2_VERSION := 0.24.2

.PHONY: audit-doc-names audit-tokens lint-md audit-site-headers

check: audit-doc-names audit-tokens

audit-doc-names:
	go run ./cmd/audit_doc_names

audit-tokens:
	go run ./cmd/audit_tokens

audit-site-headers:
	go run ./cmd/audit_site_headers

lint-md:
	npx --yes markdownlint-cli2@$(MARKDOWNLINT_CLI2_VERSION) "**/*.{md,mdx}"
