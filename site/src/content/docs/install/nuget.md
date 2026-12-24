---
title: NuGet
description: Run arcane-mcp with dnx or install it as a .NET tool — the jmrplens-arcane-mcp pointer and runtime packages, a client entry, pinning, verifying and updating.
---

The NuGet package `jmrplens-arcane-mcp` is a .NET tool whose command is the release binary, not .NET code: a pointer package plus one package per runtime identifier, the layout the .NET 10 SDK uses for platform-specific tools. `dnx` and `dotnet tool install` pick the package for your system and run the binary directly; no .NET runtime runs while the server does.

The package ids carry the owner prefix `jmrplens-`, as the PyPI distribution does; the command the tool installs keeps the name `arcane-mcp`. No NuGet package named `arcane-mcp` or `arcane-mcp.<rid>` belongs to this server: run only `jmrplens-arcane-mcp`.

## Requirements

The .NET 10 SDK or later (`dnx` and the platform-specific tool layout are new in .NET 10; the tool targets `net10.0`, so the .NET 11 SDK installs it too). On macOS, macOS 13 or later, which the darwin binaries need.

| Package | Binary |
| --- | --- |
| `jmrplens-arcane-mcp.linux-x64`, `jmrplens-arcane-mcp.linux-arm64` | `arcane-mcp-linux-amd64`, `-arm64` |
| `jmrplens-arcane-mcp.osx-x64`, `jmrplens-arcane-mcp.osx-arm64` | `arcane-mcp-darwin-amd64`, `-arm64` |
| `jmrplens-arcane-mcp.win-x64`, `jmrplens-arcane-mcp.win-arm64` | `arcane-mcp-windows-amd64.exe`, `-arm64.exe` |

There are no `linux-musl` packages: the SDK falls back from `linux-musl-x64` to `linux-x64`, and the static binary runs on Alpine.

## Run or install

```bash
ARCANE_URL=https://arcane.example.com ARCANE_API_KEY=… dnx jmrplens-arcane-mcp
```

Or install it once, which puts an `arcane-mcp` command in `~/.dotnet/tools`:

```bash
dotnet tool install -g jmrplens-arcane-mcp
arcane-mcp --version
```

`dnx` reads its own options anywhere on the command line, so arguments for the server go after `--`: `dnx jmrplens-arcane-mcp -- --version`.

## Configure your client

```json
{
  "mcpServers": {
    "arcane": {
      "command": "dnx",
      "args": ["jmrplens-arcane-mcp@X.Y.Z", "--yes"],
      "env": {
        "ARCANE_URL": "https://arcane.example.com",
        "ARCANE_API_KEY": "<your Arcane API key>"
      }
    }
  }
}
```

`--yes` lets `dnx` download the package without asking for a confirmation, which a client cannot give; without it, some .NET 10 SDKs refuse to start a package they have not downloaded yet. After a global install, the command can be `arcane-mcp`, by its absolute path (`~/.dotnet/tools/arcane-mcp`, `%USERPROFILE%\.dotnet\tools\arcane-mcp.exe` on Windows) if the client does not see your shell's `PATH`. Every client's entry is on [Client setup](/arcane-mcp/install/clients/).

## Pin a version

Name the version, `jmrplens-arcane-mcp@X.Y.Z`, as the entry above does (`dotnet tool install -g jmrplens-arcane-mcp --version X.Y.Z` for an installed tool). NuGet has no dist-tags: the highest version is the default, and a backport never displaces the newest release.

## Verify it

The binary in each runtime package is the release asset listed in the signed `checksums.txt`, so GitHub's build provenance verifies it. `dnx` runs it from the NuGet cache:

```bash
gh attestation verify ~/.nuget/packages/jmrplens-arcane-mcp.linux-x64/X.Y.Z/tools/any/linux-x64/arcane-mcp \
  -R jmrplens/arcane-mcp --signer-workflow jmrplens/arcane-mcp/.github/workflows/release.yml
```

A `dotnet tool install -g` keeps its copy under `~/.dotnet/tools/.store/` instead (`find ~/.dotnet/tools/.store -type f -name arcane-mcp` finds it); verify that file the same way. The packages themselves are attested by the release workflow as packed (nuget.org adds its repository signature on top). The rest is under [Verifying a release](/arcane-mcp/operations/security/#verifying-a-release).

## Update and uninstall

The server never updates itself.

```bash
dotnet tool update -g jmrplens-arcane-mcp
dotnet tool uninstall -g jmrplens-arcane-mcp
```

With `dnx`, change the version in the client's entry; the packages stay in the NuGet cache (`~/.nuget/packages`) until you clear it (`dotnet nuget locals global-packages --clear` clears all of it).
