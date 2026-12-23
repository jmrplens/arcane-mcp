# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# Arcane's source against this repository's picture of it (D59).
# Included by the Makefile's `-include mk/*.mk`.
#
#   make check-permissions         # offline, part of make check: permissions.yaml, the notes and the Go table held to the catalog and to each other
#   make gen-access-table          # offline: rewrite internal/tools/zz_generated_access.go from the committed YAML (after editing a note)
#   make gen-permissions           # needs Arcane's source: regenerate api/permissions.yaml and the table
#   make check-permissions-source  # needs Arcane's source: fail if they would change, or a note no longer matches the source
#   make audit-routes              # needs Arcane's source: the vendored spec and extra-routes.yaml against Arcane's registrations
#   make audit-upstream            # needs Arcane's source: audit-routes, then check-permissions-source
#
# The targets that need Arcane's source read it from ARCANE_SRC, a checkout
# of getarcaneapp/arcane (the directory holding backend/). Without
# ARCANE_SRC they clone Arcane at ARCANE_REF (default: the vendored release,
# api/ARCANE_VERSION) into ARCANE_SRC_CACHE with make arcane-src, which needs
# the network and git; gen-permissions and check-permissions-source also run
# go inside Arcane's backend module (the permission dumper, and Arcane's own
# CLI built without its frontend for `arcane permissions`, which the scan is
# held to route by route), so its dependencies are downloaded as for any
# build. Write only
# from the vendored release: a file generated at another ref names that ref
# and make check refuses it. The weekly upstream-drift workflow runs the
# checks at the tag and at main.

.PHONY: check-permissions gen-access-table gen-permissions check-permissions-source audit-routes audit-upstream arcane-src

ARCANE_VERSION_PINNED := $(shell cat api/ARCANE_VERSION 2>/dev/null)
ARCANE_REF ?= $(ARCANE_VERSION_PINNED)
ARCANE_REPO ?= https://github.com/getarcaneapp/arcane.git
ARCANE_SRC_CACHE ?= $(or $(XDG_CACHE_HOME),$(HOME)/.cache)/arcane-mcp/arcane-$(ARCANE_REF)
ARCANE_SRC ?=
arcane_src = $(or $(ARCANE_SRC),$(ARCANE_SRC_CACHE))
arcane_src_dep = $(if $(ARCANE_SRC),,arcane-src)

check: check-permissions

check-permissions:
	go run ./cmd/gen_permissions -check

gen-access-table:
	go run ./cmd/gen_permissions

gen-permissions: $(arcane_src_dep)
	go run ./cmd/gen_permissions -arcane "$(arcane_src)" -export source

check-permissions-source: $(arcane_src_dep)
	go run ./cmd/gen_permissions -arcane "$(arcane_src)" -export source -check

audit-routes: $(arcane_src_dep)
	go run ./cmd/audit_routes -arcane "$(arcane_src)"

audit-upstream: audit-routes check-permissions-source

## arcane-src: a shallow clone of getarcaneapp/arcane at ARCANE_REF (a tag or
## a branch) in ARCANE_SRC_CACHE, fetched again on every run so a branch is
## current; the checkout is only read.
arcane-src:
	@set -eu; dir="$(ARCANE_SRC_CACHE)"; \
	if [ ! -d "$$dir/.git" ]; then \
	  mkdir -p "$$(dirname "$$dir")"; \
	  git -c advice.detachedHead=false clone --quiet --depth 1 --branch "$(ARCANE_REF)" "$(ARCANE_REPO)" "$$dir"; \
	else \
	  git -C "$$dir" fetch --quiet --depth 1 origin "$(ARCANE_REF)"; \
	  git -C "$$dir" checkout --quiet --detach FETCH_HEAD; \
	fi; \
	echo "arcane-src: $(ARCANE_REF) at $$(git -C "$$dir" rev-parse HEAD) in $$dir"
