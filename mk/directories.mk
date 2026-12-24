# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# Directory listings and install buttons. Included by the Makefile's `-include mk/*.mk`.
#
#   make gen-lhm-manifest       # lhm.plugin.json's tools, prompts and resources from the dynamic surface
#   make gen-llms               # llms.txt, llms-medium.txt and llms-full.txt from the catalog, the overviews and the site's pages
#   make check-lhm-manifest     # fail when lhm.plugin.json is stale (part of make check)
#   make check-llms             # fail when any of the three llms files is stale (part of make check)
#   make audit-install-buttons  # decode every install button and mcp.json, check them against
#                               # server.json and internal/config (part of make check)
#   make audit-package-names    # fail when a file tells a reader to install a package name
#                               # this project does not publish (part of make check)
#
# The manifests themselves (plugin.json, mcp.json, .plugin/plugin.json, .claude-plugin/, glama.json) are
# checked by test/release (schemas, VERSION, the catalog's size), part of go test ./...
.PHONY: gen-lhm-manifest gen-llms check-lhm-manifest check-llms audit-install-buttons audit-package-names

check: check-lhm-manifest check-llms audit-install-buttons audit-package-names

gen-lhm-manifest:
	go run ./cmd/gen_lhm_manifest

gen-llms:
	go run ./cmd/gen_llms

check-lhm-manifest:
	go run ./cmd/gen_lhm_manifest -check

check-llms:
	go run ./cmd/gen_llms -check

audit-install-buttons:
	go run ./cmd/audit_install_buttons

audit-package-names:
	go run ./cmd/audit_package_names

# LobeHub Marketplace: a manual step on a maintainer's machine after a release (the CLI needs an
# interactive `lhm login` and `lhm github connect` once; site: development/directories).
# Never run in CI. The CLI needs Node.js 22 or later.
LOBEHUB_MARKET_CLI_VERSION := 0.0.50

.PHONY: publish-lobehub

publish-lobehub: check-lhm-manifest
	@command -v node >/dev/null || { echo "publish-lobehub: Node.js 22 or later is needed"; exit 1; }
	@major=$$(node -p 'process.versions.node.split(".")[0]'); \
	  [ "$$major" -ge 22 ] || { echo "publish-lobehub: Node.js 22 or later is needed, found $$(node -v)"; exit 1; }
	@want=$$(cat VERSION); got=$$(node -p 'require("./lhm.plugin.json").version'); \
	  [ "$$want" = "$$got" ] || { echo "publish-lobehub: VERSION is $$want, lhm.plugin.json says $$got"; exit 1; }
	npx -y @lobehub/market-cli@$(LOBEHUB_MARKET_CLI_VERSION) plugin update --dir "$(CURDIR)"
