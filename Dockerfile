# syntax=docker/dockerfile:1@sha256:572cebbc2b15e6f84c077742952674889cb63cd5e9b80abdffcbe587b6f19183
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

#
# arcane-mcp container image: a static binary on distroless, non-root.
# Published by .github/workflows/publish-image.yml (ghcr.io/jmrplens/arcane-mcp
# and docker.io/jmrplens/arcane-mcp); checked by .github/workflows/docker-ci.yml
# and scripts/smoke-test-image.sh. Base images are pinned by digest; bump the
# tag and the digest together.
#
#   docker build -t arcane-mcp:dev \
#     --build-arg VERSION="$(cat VERSION)" \
#     --build-arg COMMIT="$(git log -1 --format=%h)" \
#     --build-arg BUILD_DATE="$(TZ=UTC git log -1 --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ)" .
#
# VERSION, COMMIT and BUILD_DATE are what GoReleaser stamps into the release
# binaries (.goreleaser.yml): the version without its v, the short commit and
# the commit's date, so `arcane-mcp --version` reads the same in the image as
# in the release assets.

# --- Build stage: cross-compiled on the build platform, no emulation ---
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG VERSION=dev
ARG COMMIT=none
ARG BUILD_DATE=unknown
ARG TARGETOS
ARG TARGETARCH
# Static (CGO_ENABLED=0), so the binary needs no loader and runs on
# distroless/static for every architecture.
#
# No -trimpath, unlike the release binaries. .git is not in the build
# context, so Go cannot stamp the module version from a tag; what tells an
# SBOM scanner which release this is, is the -X ...version.Version=<version>
# recorded in the binary's build information, and -trimpath leaves -ldflags
# out of it (syft then reports the module as UNKNOWN instead of v<version>,
# and no advisory could be matched to the image). The cost is the builder's
# paths (/src, /go/pkg/mod) in the binary. scripts/smoke-test-image.sh checks
# that the build information records the version.
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build \
      -ldflags "-s -w -X github.com/jmrplens/arcane-mcp/v3/internal/version.Version=${VERSION} -X github.com/jmrplens/arcane-mcp/v3/internal/version.Commit=${COMMIT} -X github.com/jmrplens/arcane-mcp/v3/internal/version.Date=${BUILD_DATE}" \
      -o /out/arcane-mcp ./cmd/arcane-mcp

# --- Runtime stage: no shell, no package manager, non-root ---
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=builder /out/arcane-mcp /usr/local/bin/arcane-mcp
# The license, and the texts of everything the binary links (the same
# modules on every Linux target), travel with the binary.
COPY LICENSE THIRD_PARTY_NOTICES /usr/share/licenses/arcane-mcp/
# 65532 is distroless nonroot; hadolint (DL3066) wants a numeric user, which
# also lets Kubernetes runAsNonRoot verify it without a passwd lookup.
USER 65532:65532
# stdio by default (docker run -i); set ARCANE_MCP_HTTP_ADDR=:8080 (and
# publish the port) for Streamable HTTP on /mcp, with /healthz and /readyz.
# Plain HTTP on :8080 warns at startup unless ARCANE_MCP_HTTP_ALLOW_PLAINTEXT
# says what it is (true: something in front encrypts the hop).
EXPOSE 8080
# The binary probes its own listener (distroless has no shell or curl): the
# address, TLS and unix socket come from the container's environment, as the
# server reads them. A stdio container (no ARCANE_MCP_HTTP_ADDR) probes
# healthy, since it has no listener and lives exactly while its process does.
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 CMD ["/usr/local/bin/arcane-mcp","--probe"]
ENTRYPOINT ["/usr/local/bin/arcane-mcp"]

ARG VERSION=dev
ARG COMMIT=none
ARG BUILD_DATE=unknown
# The same values as the index annotations publish-image.yml writes.
LABEL org.opencontainers.image.title="arcane-mcp" \
      org.opencontainers.image.description="MCP server that exposes every Arcane (Docker management) capability as Model Context Protocol tools" \
      org.opencontainers.image.source="https://github.com/jmrplens/arcane-mcp" \
      org.opencontainers.image.url="https://github.com/jmrplens/arcane-mcp" \
      org.opencontainers.image.documentation="https://docs.jmrp.io/arcane-mcp/" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}" \
      org.opencontainers.image.created="${BUILD_DATE}" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.authors="jmrplens" \
      org.opencontainers.image.vendor="jmrplens" \
      io.modelcontextprotocol.server.name="io.github.jmrplens/arcane-mcp"
