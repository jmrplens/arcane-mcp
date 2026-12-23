---
title: NuGet
description: What the jmrplens-arcane-mcp .NET tool on NuGet will contain from the first release on, which systems it covers, and why not to install that id before then.
---

:::caution[Not published yet: do not install this id]
arcane-mcp will be on nuget.org as `jmrplens-arcane-mcp` from the first release on. Until then that id is not this project's, and nothing reserves it: whoever registers it first would receive the Arcane API key of everyone who runs it. This page gets its commands with the first release. Until then, build the server from source as [Getting started](/arcane-mcp/getting-started/#build-from-source) explains.
:::

The NuGet package will be a .NET tool whose command is the release binary, not .NET code: a pointer package plus one package per runtime identifier, the layout the .NET 10 SDK uses for platform-specific tools. The SDK picks the package for your system and runs the binary directly; no .NET runtime runs while the server does.

The package ids carry the owner prefix `jmrplens-`, as the PyPI distribution does; the command the tool installs keeps the name `arcane-mcp`. No NuGet package named `arcane-mcp` or `arcane-mcp.<rid>` belongs to this server.

## Requirements

The .NET 10 SDK or later (the platform-specific tool layout is new in .NET 10; the tool targets `net10.0`, so the .NET 11 SDK installs it too). On macOS, macOS 13 or later, which the darwin binaries need.

| Package | Binary |
| --- | --- |
| `jmrplens-arcane-mcp.linux-x64`, `jmrplens-arcane-mcp.linux-arm64` | `arcane-mcp-linux-amd64`, `-arm64` |
| `jmrplens-arcane-mcp.osx-x64`, `jmrplens-arcane-mcp.osx-arm64` | `arcane-mcp-darwin-amd64`, `-arm64` |
| `jmrplens-arcane-mcp.win-x64`, `jmrplens-arcane-mcp.win-arm64` | `arcane-mcp-windows-amd64.exe`, `-arm64.exe` |

There are no `linux-musl` packages: the SDK falls back from `linux-musl-x64` to `linux-x64`, and the static binary runs on Alpine.

## Run or install

The tool will run in two ways: straight from nuget.org, with nothing installed first, or installed once, which puts an `arcane-mcp` command in `~/.dotnet/tools`.

## Configure your client

Until the first release, use the entry of a binary built from source, on [Client setup](/arcane-mcp/install/clients/). Once the tool is installed, only the command changes: `arcane-mcp`, by its absolute path (`~/.dotnet/tools/arcane-mcp`, `%USERPROFILE%\.dotnet\tools\arcane-mcp.exe` on Windows) if the client does not see your shell's `PATH`.

## Pin a version

NuGet has no dist-tags: the highest version is the default, and a backport never displaces the newest release. Name the version in anything you depend on.

## Verify it

The binary in each runtime package is the release asset listed in the signed `checksums.txt`, so GitHub's build provenance verifies it. The packages themselves will be attested by the release workflow as packed (nuget.org adds its repository signature on top). How to check them is under [Verifying a release](/arcane-mcp/operations/security/#verifying-a-release).

## Update and uninstall

The server never updates itself: the .NET SDK that installed it updates and removes it.
