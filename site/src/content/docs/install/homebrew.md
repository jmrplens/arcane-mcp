---
title: Homebrew
description: Install arcane-mcp on macOS or Linux from the jmrplens/tap Homebrew tap, find where the binary lands, point your MCP client at it, and upgrade with brew upgrade.
---

The formula is `Formula/arcane-mcp.rb` in the [`jmrplens/homebrew-tap`](https://github.com/jmrplens/homebrew-tap) tap, rewritten by the release workflow for every new release from the release's signed `checksums.txt`. It is a binary formula: it picks the release binary for your system and CPU, checks it against the SHA-256 pinned in the formula and installs it as `arcane-mcp`, with `LICENSE` and `THIRD_PARTY_NOTICES` in its prefix. Nothing compiles and nothing else is pulled in. [Installation](/arcane-mcp/install/overview/) compares the channels.

## Requirements

[Homebrew](https://brew.sh/) on macOS 13 or later (Apple Silicon or Intel) or Linux (x86-64 or arm64). Windows has no Homebrew; use the [release binary](/arcane-mcp/install/binary/), or [winget](/arcane-mcp/install/winget/) once it is available.

## Install

```bash
brew install jmrplens/tap/arcane-mcp
arcane-mcp --version
```

The fully qualified name taps `jmrplens/tap` on the way, so there is no separate `brew tap` step. The first time, Homebrew asks in a terminal whether to trust the formula, because the tap is not one of its own: answer `y`, or pass `--yes` in a script. The formula's own test runs `arcane-mcp --version`, and `brew info arcane-mcp` shows the installed version and the formula's caveats.

## Configure your client

Homebrew installs into its prefix: `/opt/homebrew` on Apple Silicon, `/usr/local` on Intel macOS, `/home/linuxbrew/.linuxbrew` on Linux (`brew --prefix` prints yours). Clients started from the desktop do not always see Homebrew's `bin` directory, so give them the absolute path:

```json
{
  "mcpServers": {
    "arcane": {
      "command": "/opt/homebrew/bin/arcane-mcp",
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

The tap serves one version, the newest release (a backport is never written to it, so `brew upgrade` never goes back). Homebrew cannot install an older version from it. To stay on the version you have, `brew pin arcane-mcp`; `brew unpin arcane-mcp` lets upgrades through again. For an exact older version, use the [release binary](/arcane-mcp/install/binary/).

## Verify it

Homebrew checks the download against the SHA-256 in the formula, which the release workflow copied from `checksums.txt` after verifying its cosign signature and that it is the file the release serves. The installed `$(brew --prefix)/bin/arcane-mcp` is the release binary byte for byte, so the checks under [Verifying a release](/arcane-mcp/operations/security/#verifying-a-release) (`gh attestation verify` on that path) apply to it as well.

## Upgrade and uninstall

The binary never updates itself; Homebrew does.

```bash
brew update
brew upgrade arcane-mcp
brew uninstall arcane-mcp
brew untap jmrplens/tap   # optional: forget the tap (it also serves other formulae)
```

The formula has a `livecheck` block on GitHub's latest release, so `brew livecheck arcane-mcp` tells you when the tap is behind.
