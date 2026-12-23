# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# Transport-level end-to-end tests: the real arcane-mcp binary driven the way
# an MCP client drives it. Included by the Makefile's `-include mk/*.mk`.
#
#   make test-e2e-stdio            # offline: no Arcane, no credentials, no Docker
#   make test-e2e-http             # offline: no Arcane, no credentials, no Docker
#   make test-e2e-transport        # both
#   make lint-e2e-transport        # golangci-lint over the two transport suites' build tags
#
#   make e2e-up && make test-e2e-live-stdio && make e2e-down
#   make e2e-up && make test-e2e-live-http && make e2e-down
#
# The offline suites (test/e2e/stdio, tag stdioe2e; test/e2e/http, tag
# httpe2e) start the binary against a fake Arcane inside the test. The live
# targets are make test-e2e (the Makefile) with E2E_TRANSPORT=stdio, its
# default, or E2E_TRANSPORT=http: the whole live suite (test/e2e/suite)
# through the binary (see test/e2e/harness/caller.go), from an empty ledger.
#
# Each target builds the binary once into E2E_TRANSPORT_DIR and passes it on
# as E2E_SERVER_BINARY; the directory is removed afterwards.
#
# E2E_COVER=1 builds the binary with -cover and hands the servers GOCOVERDIR
# (the harness passes it to every child); after the run
# scripts/e2e-cover-report.sh merges what the servers wrote as they exited
# and prints the binary's statement coverage, per package and in total, and
# writes the merged profile to E2E_COVER_PROFILE (git-ignored). A figure
# only: no floor (as gitlab-mcp-server's COVER=1).

.PHONY: test-e2e-stdio test-e2e-http test-e2e-transport test-e2e-live-stdio test-e2e-live-http lint-e2e-transport

ifndef E2E_TRANSPORT_DIR
E2E_TRANSPORT_DIR := $(shell mktemp -u /tmp/arcane-mcp-transport.XXXXXX)
endif
E2E_TRANSPORT_TIMEOUT ?= 10m
E2E_COVER ?=
E2E_COVER_PROFILE ?= test/e2e/.cover.out

# $(call e2e_transport_run,<go test arguments>[,<environment>]): build once,
# run, clean up, keep go test's exit status.
define e2e_transport_run
	@mkdir -p $(E2E_TRANSPORT_DIR)/cover
	@CGO_ENABLED=0 go build -trimpath $(if $(E2E_COVER),-cover) -o $(E2E_TRANSPORT_DIR)/arcane-mcp ./cmd/arcane-mcp || { rm -rf $(E2E_TRANSPORT_DIR); exit 1; }
	@$(2) $(if $(E2E_COVER),GOCOVERDIR=$(E2E_TRANSPORT_DIR)/cover) E2E_SERVER_BINARY=$(E2E_TRANSPORT_DIR)/arcane-mcp go test $(1); status=$$?; \
		$(if $(E2E_COVER),scripts/e2e-cover-report.sh $(E2E_TRANSPORT_DIR)/cover $(E2E_COVER_PROFILE) || status=1;) \
		rm -rf $(E2E_TRANSPORT_DIR); exit $$status
endef

## test-e2e-stdio: the stdio transport module (real binary over pipes; offline).
test-e2e-stdio:
	$(call e2e_transport_run,-tags stdioe2e -count=1 -timeout $(E2E_TRANSPORT_TIMEOUT) ./test/e2e/stdio/)

## test-e2e-http: the Streamable HTTP transport module (real binary with --http; offline).
test-e2e-http:
	$(call e2e_transport_run,-tags httpe2e -count=1 -timeout $(E2E_TRANSPORT_TIMEOUT) ./test/e2e/http/)

test-e2e-transport: test-e2e-stdio test-e2e-http

## test-e2e-live-stdio: the live suite through the binary over stdio, as make test-e2e (needs make e2e-up).
test-e2e-live-stdio:
	$(MAKE) test-e2e E2E_TRANSPORT=stdio

## test-e2e-live-http: the live suite through the binary over Streamable HTTP (needs make e2e-up).
test-e2e-live-http:
	$(MAKE) test-e2e E2E_TRANSPORT=http

## lint-e2e-transport: golangci-lint with only the two transport tags, on the transport suites (make lint passes `e2e,stdioe2e,httpe2e` on the whole module).
lint-e2e-transport:
	golangci-lint run --allow-parallel-runners --build-tags stdioe2e,httpe2e ./test/e2e/stdio/... ./test/e2e/http/...
