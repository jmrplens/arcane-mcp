---
title: go install
description: "Build arcane-mcp from its Go module with go install: requirements, the module path, where the binary lands, a client entry, pinning, what it does not carry, and updating."
---

`go install` downloads the module and builds the server on your machine. The result is the same program as the release binary, but built by your toolchain rather than the release workflow, so it carries no signature or attestation, and the version it reports comes from the Go module rather than the release build. From the first release, `@latest` resolves to the newest release tag. Until then, `@latest` builds the newest commit of `main` as a pseudo-version, which is not a release (see [Installation](/arcane-mcp/install/overview/)).

## Requirements

Go 1.27.5 or later. With Go 1.21 or later already installed, the default `GOTOOLCHAIN=auto` downloads 1.27.5 when the module asks for it; with an older Go, install a current one first.

## Install

The module is `github.com/jmrplens/arcane-mcp/v3`, and the command lives in `cmd/arcane-mcp`:

```bash
CGO_ENABLED=0 go install github.com/jmrplens/arcane-mcp/v3/cmd/arcane-mcp@latest
arcane-mcp --version
```

The binary lands in `$(go env GOBIN)`, or `$(go env GOPATH)/bin` (usually `~/go/bin`) when `GOBIN` is unset. `CGO_ENABLED=0` gives the static binary the release ships; the server uses no C code, so it changes nothing else.

`arcane-mcp --version` prints the module version `go install` built, without its leading `v`: `arcane-mcp 3.0.0 (none, unknown)` for `@v3.0.0`. The release build stamps the version, commit and date in with linker flags, which `go install` does not set, so the server reads the version from the build information Go records in every binary; a module download records no commit or date. The same version is the one the server reports to MCP clients, in its server card, in `/healthz` and in the `User-Agent` it sends to Arcane. `go version -m $(go env GOPATH)/bin/arcane-mcp` shows that build information too. A `go build` in a clone reports Go's version for the checkout (a pseudo-version such as `3.0.0-20260102030405-0123456789ab`, with `+dirty` for uncommitted changes) and the commit and its time; `make build` stamps its own with linker flags (`git describe` and the build time).

## Configure your client

Use the absolute path: a client started from the desktop does not see your shell's `PATH`.

```json
{
  "mcpServers": {
    "arcane": {
      "command": "/home/you/go/bin/arcane-mcp",
      "env": {
        "ARCANE_URL": "https://arcane.example.com",
        "ARCANE_API_KEY": "<your Arcane API key>"
      }
    }
  }
}
```

Every client's entry is on [Client setup](/arcane-mcp/install/clients/).

## Pin a version

Name a release tag instead of `latest`: `go install github.com/jmrplens/arcane-mcp/v3/cmd/arcane-mcp@vX.Y.Z`. `@main` builds the current development state, which is not a release.

## Verify it

The Go toolchain checks the module's source against the Go checksum database (`sum.golang.org`), so you build what every other user of that version builds. The binary itself is yours: the release signatures and attestations under [Verifying a release](/arcane-mcp/operations/security/#verifying-a-release) cover the release workflow's binaries, not a local build. For the signed binary, use the [release binary](/arcane-mcp/install/binary/) or a package manager.

## Update and uninstall

Run the same `go install …@latest` again to update; delete `$(go env GOPATH)/bin/arcane-mcp` (or the one in `GOBIN`) to uninstall. To build from a clone instead, see [Getting started](/arcane-mcp/getting-started/#build-from-source).
