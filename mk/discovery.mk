# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# Hand-written help metadata (D59): parameter descriptions, example calls and
# next steps, per action. Included by the Makefile's `-include mk/*.mk`.
#
#   make check-discovery     # no new gap, and the baseline holds no fixed one (part of make check)
#   make discovery-baseline DOMAIN=passkey  # rewrite docs/discovery-baseline/passkey.json after closing gaps
#   make discovery-baseline  # rewrite every domain's file (and remove files of no domain)
#   make discovery DOMAIN=passkey  # one domain's open items (all domains without DOMAIN)

.PHONY: check-discovery discovery-baseline discovery

check: check-discovery

check-discovery:
	go run ./cmd/audit_discovery -check

discovery-baseline:
	go run ./cmd/audit_discovery -update $(if $(DOMAIN),-domain $(DOMAIN))

discovery:
	go run ./cmd/audit_discovery $(if $(DOMAIN),-domain $(DOMAIN))
