# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# Release core, container image, MCP Registry and .mcpb, npm, PyPI, NuGet, Homebrew and winget, post-publish verification. Included by the Makefile's `-include mk/*.mk`.
#
#   make check-workflow-pins        # every uses: pinned by SHA (part of make check)
#   make gen-third-party-notices    # rewrite THIRD_PARTY_NOTICES after a module change
#   make check-third-party-notices  # exit 1 when it is stale (part of make check)
#   make release-check              # goreleaser check, actionlint, the two checks above
#   make release-snapshot           # every release artefact in dist/, nothing signed
#   make release-snapshot RELEASE_TAG=v3.0.0   # ... built as that version (a rehearsal)
#   make release-preflight          # what preflight decides for v$(cat VERSION)
#
# release-check and release-snapshot need GoReleaser (and syft for the SBOMs,
# actionlint optionally) on PATH, at the versions the release workflow pins
# (.github/workflows/release.yml; test/release holds the two lists equal).
# Nothing here signs or publishes: the signature and the attestations need the
# workflow's OIDC identity, so they only exist in a release run on GitHub.

GORELEASER_VERSION := v2.20.6
COSIGN_VERSION     := v3.1.6
SYFT_VERSION       := v1.58.0

.PHONY: check-workflow-pins gen-third-party-notices check-third-party-notices \
        release-check release-snapshot release-preflight

# make check gains the two offline release checks (prerequisites add up
# across makefiles; the recipe stays the Makefile's).
check: check-third-party-notices check-workflow-pins

check-workflow-pins:
	go run ./cmd/audit_workflow_pins

gen-third-party-notices:
	go run ./cmd/gen_third_party_notices

check-third-party-notices:
	go run ./cmd/gen_third_party_notices -check

# goreleaser --version prints "GitVersion:" and the version with its v
# (GitVersion:    v2.20.6); a release built locally with another one is not
# the release the workflow builds.
GORELEASER_VERSION_CHECK = goreleaser --version 2>/dev/null | grep -q "^GitVersion: *v\{0,1\}$(GORELEASER_VERSION:v%=%)$$" \
	  || echo "warning: goreleaser on PATH is not $(GORELEASER_VERSION), the version the release workflow uses"

release-check: check-workflow-pins check-third-party-notices
	@$(GORELEASER_VERSION_CHECK)
	goreleaser check
	bash -n scripts/release-order.sh
	@if command -v actionlint >/dev/null 2>&1; then actionlint; else echo "actionlint not on PATH: workflows not linted"; fi

release-snapshot:
	@$(GORELEASER_VERSION_CHECK)
	GOMODCACHE="$$(go env GOMODCACHE)" RELEASE_TAG=$(RELEASE_TAG) goreleaser release --snapshot --clean --skip=sign,publish --parallelism=1

release-preflight:
	git tag --list 'v*' | scripts/release-order.sh "v$$(tr -d '[:space:]' < VERSION)"

# Container image: the image publish-image.yml builds, for one platform,
# loaded into the local daemon and run through scripts/smoke-test-image.sh.
# Needs Docker with buildx, jq and curl; pushes nothing.
#
#   make image-lint                 # hadolint Dockerfile (hadolint on PATH)
#   make image-build                # IMAGE (arcane-mcp:dev) for IMAGE_PLATFORM (linux/amd64)
#   make image-smoke                # build, then the smoke test
#   make image-smoke IMAGE_PLATFORM=linux/arm64   # needs QEMU binfmt to run
#
# IMAGE_BUILD_FLAGS passes extra `docker buildx build` flags (a proxy CA, a
# different -f ...). The stamps are the ones publish-image.yml computes.
IMAGE             ?= arcane-mcp:dev
IMAGE_PLATFORM    ?= linux/amd64
IMAGE_BUILD_FLAGS ?=
IMAGE_VERSION     := $(shell tr -d '[:space:]' < VERSION 2>/dev/null)

.PHONY: image-lint image-build image-smoke

image-lint:
	hadolint Dockerfile

image-build:
	docker buildx build --platform $(IMAGE_PLATFORM) --load -t $(IMAGE) \
	  --build-arg VERSION=$(IMAGE_VERSION) \
	  --build-arg COMMIT="$$(git log -1 --format=%h)" \
	  --build-arg BUILD_DATE="$$(TZ=UTC git log -1 --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ)" \
	  $(IMAGE_BUILD_FLAGS) .

image-smoke: image-build
	scripts/smoke-test-image.sh $(IMAGE_VERSION) $(IMAGE)=$(IMAGE_PLATFORM)

# MCP Registry entry and Claude Desktop extension.
#
#   make check-server-json   # server.json against the vendored registry schema and rules (offline)
#   make check-mcpb          # mcpb/manifest.json and its per-OS forms against the MCPB schema,
#                            # and build-mcpb.sh + update-server-json-sha.sh on stand-in binaries
#   make mcpb                # the four .mcpb bundles in dist/assets from `make release-snapshot`
#                            # (run that first, with RELEASE_TAG=v$(cat VERSION))
#
# All three are offline; the two checks are also part of `go test ./...`.
.PHONY: check-server-json check-mcpb mcpb

check-server-json:
	go test ./test/release -count=1 -run 'TestServerJSON'

check-mcpb:
	go test ./test/release -count=1 -run 'TestMCPB|TestLaunchScript|TestBuildAndStamp'

mcpb:
	@test -f dist/artifacts.json || { echo "run make release-snapshot RELEASE_TAG=v$(IMAGE_VERSION) first"; exit 1; }
	mkdir -p dist/assets
	jq -r '.[] | select(.type == "Binary" and (.name | startswith("arcane-mcp-"))) | [.name, .path] | @tsv' dist/artifacts.json \
	  | while IFS="$$(printf '\t')" read -r name path; do cp "$$path" "dist/assets/$$name"; done
	scripts/build-mcpb.sh $(IMAGE_VERSION) dist/assets

# npm: @jmrp.io/arcane-mcp and its six platform packages.
#
#   make check-npm   # the committed launcher, the platform lists, both scripts on
#                    # stand-in binaries, the workflow wiring (offline; part of go test ./...)
#   make npm         # the seven packages in dist/npm from `make release-snapshot`
#                    # (RELEASE_TAG=v$(cat VERSION)), validated, packed and run from an
#                    # offline install of the tarballs (needs Node >= 18 and npm)
.PHONY: check-npm npm

check-npm:
	go test ./test/release -count=1 -run 'TestNPM|TestPublishNPM|TestReleaseWorkflow_NPM'

npm:
	@test -f dist/artifacts.json || { echo "run make release-snapshot RELEASE_TAG=v$(IMAGE_VERSION) first"; exit 1; }
	mkdir -p dist/assets
	jq -r '.[] | select(.type == "Binary" and (.name | startswith("arcane-mcp-"))) | [.name, .path] | @tsv' dist/artifacts.json \
	  | while IFS="$$(printf '\t')" read -r name path; do cp "$$path" "dist/assets/$$name"; done
	cp dist/checksums.txt THIRD_PARTY_NOTICES dist/assets/
	node scripts/build-npm.mjs --binaries dist/assets --version $(IMAGE_VERSION) --out dist/npm
	node scripts/validate-npm.mjs dist/npm --version $(IMAGE_VERSION) --binaries dist/assets --smoke

# PyPI: the jmrplens-arcane-mcp platform wheels (command arcane-mcp).
#
#   make check-pypi   # the README line, both scripts on stand-in binaries (reproducible
#                     # wheels, every check, the refusals), the workflow wiring (offline;
#                     # part of go test ./...)
#   make pypi         # the six wheels in dist/pypi from `make release-snapshot`
#                     # (RELEASE_TAG=v$(cat VERSION)), validated and installed into a
#                     # fresh virtual environment with pip --no-index and run (needs python3)
.PHONY: check-pypi pypi

check-pypi:
	go test ./test/release -count=1 -run 'TestPyPI|TestPublishPyPI|TestReleaseWorkflow_PyPI|TestReleaseWorkflow_UploadPyPI'

pypi:
	@test -f dist/artifacts.json || { echo "run make release-snapshot RELEASE_TAG=v$(IMAGE_VERSION) first"; exit 1; }
	mkdir -p dist/assets
	jq -r '.[] | select(.type == "Binary" and (.name | startswith("arcane-mcp-"))) | [.name, .path] | @tsv' dist/artifacts.json \
	  | while IFS="$$(printf '\t')" read -r name path; do cp "$$path" "dist/assets/$$name"; done
	cp dist/checksums.txt THIRD_PARTY_NOTICES dist/assets/
	python3 scripts/build_pypi.py --binaries dist/assets --version $(IMAGE_VERSION) --out dist/pypi
	python3 scripts/validate_pypi.py dist/pypi --version $(IMAGE_VERSION) --binaries dist/assets --smoke

# NuGet: the jmrplens-arcane-mcp .NET tool (command arcane-mcp), a pointer package
# and six runtime packages.
#
#   make check-nuget   # the README line, both scripts on stand-in binaries (reproducible
#                      # packages, every check, the refusals), the workflow wiring (offline;
#                      # part of go test ./...)
#   make nuget         # the seven packages in dist/nuget from `make release-snapshot`
#                      # (RELEASE_TAG=v$(cat VERSION)), validated, installed with
#                      # `dotnet tool install` and run through `dotnet dnx` (needs python3 and
#                      # the .NET SDK $(DOTNET_SDK_VERSION), the one the workflows pin: DOTNET=<path>)
DOTNET_SDK_VERSION := 11.0.101
DOTNET             ?= dotnet

.PHONY: check-nuget nuget

check-nuget:
	go test ./test/release -count=1 -run 'TestNuGet|TestPublishNuGet|TestReleaseWorkflow_NuGet|TestReleaseWorkflow_UploadNuGet|TestReleaseWorkflow_VerifyPublished'

nuget:
	@test -f dist/artifacts.json || { echo "run make release-snapshot RELEASE_TAG=v$(IMAGE_VERSION) first"; exit 1; }
	@$(DOTNET) --version 2>/dev/null | grep -qx '$(DOTNET_SDK_VERSION)' \
	  || echo "warning: the workflows validate with the .NET SDK $(DOTNET_SDK_VERSION)"
	mkdir -p dist/assets
	jq -r '.[] | select(.type == "Binary" and (.name | startswith("arcane-mcp-"))) | [.name, .path] | @tsv' dist/artifacts.json \
	  | while IFS="$$(printf '\t')" read -r name path; do cp "$$path" "dist/assets/$$name"; done
	cp dist/checksums.txt THIRD_PARTY_NOTICES dist/assets/
	python3 scripts/build_nuget.py --binaries dist/assets --version $(IMAGE_VERSION) --out dist/nuget
	python3 scripts/validate_nuget.py dist/nuget --version $(IMAGE_VERSION) --binaries dist/assets --smoke --dotnet "$(DOTNET)"

# Homebrew and winget. Nothing here touches the tap or winget-pkgs.
#
#   make check-homebrew   # the formula renderer, the tap dry run on a stand-in clone, the
#                         # workflow wiring (offline; part of go test ./...)
#   make check-winget     # the manifests rendered from stand-in checksums against the vendored
#                         # winget schemas, the workflow wiring (offline; part of go test ./...)
#   make homebrew         # the formula for `make release-snapshot` (RELEASE_TAG=v$(cat VERSION))
#                         # in dist/homebrew; with Docker, brew style, brew audit --strict, then
#                         # brew install and brew test of it from file:// URLs, in the pinned
#                         # ghcr.io/homebrew/brew image (HOMEBREW_DOCKER_FLAGS: a proxy CA bundle, ...)
#   make winget           # the snapshot's manifests in dist/winget, checked against the schemas
#
# The image comes from ghcr.io: Docker Hub's homebrew/brew has had no release since 4.6.20
# (2025-11-03), so its `latest` tag says nothing about newer ones.
HOMEBREW_IMAGE        := ghcr.io/homebrew/brew:7.0.21@sha256:3f1d6ee0083487832c9949b57e282a6c42d6a6ffd6f95bc43b2e7a175197922c
HOMEBREW_DOCKER_FLAGS ?=

.PHONY: check-homebrew check-winget homebrew winget

check-homebrew:
	go test ./test/release -count=1 -run 'TestHomebrew|TestPublishHomebrew|TestReleaseWorkflow_HomebrewAndWinget'

check-winget:
	go test ./test/release -count=1 -run 'TestWinget|TestPublishWinget|TestReleaseWorkflow_HomebrewAndWinget'

homebrew:
	@test -f dist/checksums.txt || { echo "run make release-snapshot RELEASE_TAG=v$(IMAGE_VERSION) first"; exit 1; }
	mkdir -p dist/assets dist/homebrew/local
	jq -r '.[] | select(.type == "Binary" and (.name | startswith("arcane-mcp-"))) | [.name, .path] | @tsv' dist/artifacts.json \
	  | while IFS="$$(printf '\t')" read -r name path; do cp "$$path" "dist/assets/$$name"; done
	cp dist/checksums.txt THIRD_PARTY_NOTICES dist/assets/
	bash scripts/update-homebrew-tap.sh dist/checksums.txt $(IMAGE_VERSION) --render dist/homebrew/arcane-mcp.rb
	RELEASE_BASE_URL=file:///assets LICENSE_URL=file:///repo/LICENSE \
	  bash scripts/update-homebrew-tap.sh dist/checksums.txt $(IMAGE_VERSION) --render dist/homebrew/local/arcane-mcp.rb
	@if command -v docker >/dev/null 2>&1; then \
	  docker run --rm $(HOMEBREW_DOCKER_FLAGS) -v "$(CURDIR)/dist/homebrew:/f:ro" -v "$(CURDIR)/dist/assets:/assets:ro" -v "$(CURDIR):/repo:ro" \
	    $(HOMEBREW_IMAGE) bash /repo/scripts/check-homebrew-formula.sh /f/arcane-mcp.rb /f/local/arcane-mcp.rb; \
	else echo "docker not found: the formula was rendered and parsed (ruby -c), not audited or installed"; fi

winget:
	@test -f dist/checksums.txt || { echo "run make release-snapshot RELEASE_TAG=v$(IMAGE_VERSION) first"; exit 1; }
	python3 scripts/build_winget.py --checksums dist/checksums.txt --version $(IMAGE_VERSION) --out dist/winget
	WINGET_MANIFESTS="$(CURDIR)/dist/winget" WINGET_CHECKSUMS="$(CURDIR)/dist/checksums.txt" go test ./test/release -count=1 -run 'TestWingetManifests'

# Post-publish verification: scripts/verify_published.py reads every channel back.
#
#   make check-verify-published   # the script against stand-in packages built by the real build
#                                 # scripts and served by scripts/fake_registries.py, the workflow
#                                 # wiring (offline; part of go test ./...)
#   make verify-published         # what a rehearsal runs: the snapshot's packages (after make npm,
#                                 # make pypi and make nuget) served by local stand-ins and checked
#                                 # against the snapshot's checksums.txt
#   python3 scripts/verify_published.py X.Y.Z checksums.txt --retry-budget 0   # a published release, any time
.PHONY: check-verify-published verify-published

check-verify-published:
	go test ./test/release -count=1 -run 'TestVerifyPublished|TestReleaseWorkflow_VerifyPublished|TestPublishNPM_Workflow_HandsOn'

verify-published:
	@for d in dist/npm/tarballs dist/pypi/wheels dist/nuget/packages; do test -d $$d || { echo "$$d is missing: run make npm, make pypi and make nuget first"; exit 1; }; done
	cp dist/*.tar.gz dist/*.zip dist/*.sbom.json dist/checksums.txt dist/assets/
	python3 scripts/release_provenance.py write dist/assets
	python3 scripts/release_provenance.py check dist/assets
	@set -e; cd dist; \
	  (cd npm/tarballs && sha256sum -- *.tgz) > npm.sha256; (cd pypi/wheels && sha256sum -- *.whl) > pypi.sha256; (cd nuget/packages && sha256sum -- *.nupkg) > nuget.sha256; \
	  python3 ../scripts/fake_registries.py --release assets --npm npm/tarballs --pypi pypi/wheels --nuget nuget/packages --sign-nuget > fake.url & pid=$$!; \
	  trap 'kill $$pid' EXIT; for _ in $$(seq 1 50); do [ -s fake.url ] && break; sleep 0.2; done; base=$$(head -n 1 fake.url); \
	  python3 ../scripts/verify_published.py $(IMAGE_VERSION) assets/checksums.txt --release-url $$base/release --npm-url $$base/npm \
	    --pypi-url $$base/pypi --nuget-url $$base/nuget --npm-sha256 npm.sha256 --wheels-sha256 pypi.sha256 --packages-sha256 nuget.sha256 --mcpb-dir assets --retry-budget 0
