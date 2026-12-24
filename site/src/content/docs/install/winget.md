---
title: winget
description: Install arcane-mcp on Windows with winget as a portable package, point your MCP client at it, pin a version, and upgrade with winget upgrade.
---

The package `jmrplens.arcane-mcp` in the Windows Package Manager's community repository (`microsoft/winget-pkgs`) is a portable package: winget downloads the raw release executable for your CPU, checks its SHA-256, and makes it available as the `arcane-mcp` command. The first version is submitted by hand; after that, the release workflow submits every stable release as a pull request, and each one can be installed once Microsoft's reviewers merge it, which can take a few days.

:::caution[Not available yet]
Microsoft's reviewers have to merge the package's first version before winget finds it, so the commands on this page do not work yet. Until then, use the [release binary](/arcane-mcp/install/binary/) or another channel on [Installation](/arcane-mcp/install/overview/).
:::

## Requirements

Windows 10 or 11 with winget (the App Installer), on x64 or arm64.

## Install

```powershell
winget install --id jmrplens.arcane-mcp -e
arcane-mcp --version
```

`-e` (`--exact`) matches the ID exactly. A portable package is installed per user under `%LOCALAPPDATA%\Microsoft\WinGet\Packages`, and winget puts an `arcane-mcp` link in `%LOCALAPPDATA%\Microsoft\WinGet\Links`, which it adds to your `PATH`; open a new terminal for the change to apply.

## Configure your client

A client started before the install, or one that does not read the user `PATH`, may not find `arcane-mcp`; then give it the link's full path (if that file is not there, `where.exe arcane-mcp` prints the path):

```json
{
  "mcpServers": {
    "arcane": {
      "command": "C:\\Users\\you\\AppData\\Local\\Microsoft\\WinGet\\Links\\arcane-mcp.exe",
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

winget-pkgs keeps every version, backports included. Install a given one with `--version`, and keep `winget upgrade --all` away from it with a pin:

```powershell
winget install --id jmrplens.arcane-mcp -e --version X.Y.Z
winget pin add --id jmrplens.arcane-mcp
```

## Verify it

winget checks the download against the SHA-256 in the manifest, which the release workflow wrote from the release's signed `checksums.txt`. The installed executable is the release asset byte for byte, so `gh attestation verify` on it and the other checks under [Verifying a release](/arcane-mcp/operations/security/#verifying-a-release) apply.

## Upgrade and uninstall

The binary never updates itself; winget does.

```powershell
winget upgrade --id jmrplens.arcane-mcp -e
winget uninstall --id jmrplens.arcane-mcp -e
```
