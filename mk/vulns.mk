# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# Dependency vulnerability scan (D53): every lockfile git tracks against
# OSV.dev, as ci.yml's dependency-vulns job and the weekly vulns.yml run it.

.PHONY: check-dependency-vulns

# The pinned OSV-Scanner release; ci.yml and vulns.yml carry the same pin
# (test/release holds the three equal). Bump the version with the SHA-256 of
# osv-scanner_linux_amd64 from the release's osv-scanner_SHA256SUMS, once the
# release is 7 days old.
OSV_SCANNER_VERSION ?= 2.7.1
OSV_SCANNER_SHA256 ?= fb7dab19a8bd9bbe5c3189f09d4b7ee1820c9553a23bac202648a56efd2f6ee8
OSV_SCANNER_CACHE ?= $(or $(XDG_CACHE_HOME),$(HOME)/.cache)/arcane-mcp/osv-scanner-$(OSV_SCANNER_VERSION)

## check-dependency-vulns: scan go.mod, site/pnpm-lock.yaml and the pip lock
## with OSV-Scanner (needs the network). On Linux amd64 the pinned release is
## downloaded once and checked against its SHA-256; elsewhere, or to use your
## own build, set OSV_SCANNER=/path/to/osv-scanner. Needs bash, git and jq.
check-dependency-vulns:
	@set -eu; \
	if [ -n "$${OSV_SCANNER:-}" ]; then bin="$$OSV_SCANNER"; else \
	  bin="$(OSV_SCANNER_CACHE)/osv-scanner"; \
	  if [ "$$(uname -s)/$$(uname -m)" != "Linux/x86_64" ]; then \
	    echo "check-dependency-vulns: the pinned download is linux_amd64; set OSV_SCANNER=/path/to/osv-scanner $(OSV_SCANNER_VERSION)" >&2; exit 2; fi; \
	  if ! echo "$(OSV_SCANNER_SHA256)  $$bin" | sha256sum -c - >/dev/null 2>&1; then \
	    mkdir -p "$(OSV_SCANNER_CACHE)"; \
	    curl -fsSL --proto '=https' --tlsv1.2 --retry 3 -o "$$bin.tmp" \
	      "https://github.com/google/osv-scanner/releases/download/v$(OSV_SCANNER_VERSION)/osv-scanner_linux_amd64"; \
	    echo "$(OSV_SCANNER_SHA256)  $$bin.tmp" | sha256sum -c - >/dev/null; \
	    chmod +x "$$bin.tmp"; mv "$$bin.tmp" "$$bin"; fi; \
	fi; \
	OSV_SCANNER="$$bin" bash scripts/osv-scan.sh
