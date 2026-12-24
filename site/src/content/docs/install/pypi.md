---
title: PyPI
description: Run arcane-mcp with uvx, or install it with uv, pipx or pip — the jmrplens-arcane-mcp platform wheels that carry the release binary, a client entry, pinning, verifying and updating.
---

The PyPI project `jmrplens-arcane-mcp` is six platform wheels, one per release binary, the way `ruff` and `uv` ship theirs: the installer picks the wheel for your system and puts the binary on the environment's scripts path as the `arcane-mcp` command. That command is the release binary itself, byte for byte.

:::caution[The package name is jmrplens-arcane-mcp]
The PyPI project named `arcane-mcp` belongs to an unrelated project, not to this server. Install and run `jmrplens-arcane-mcp`; a command that fetches the unprefixed name from PyPI would run someone else's code with your Arcane API key in its environment. Only the distribution carries the prefix: the command it installs is `arcane-mcp`.
:::

## Requirements

Python 3.9 or later, with [uv](https://docs.astral.sh/uv/) for `uvx` (or pipx, or pip).

| Wheel | For |
| --- | --- |
| `manylinux_2_17_x86_64` / `musllinux_1_1_x86_64` (one wheel), and the `aarch64` twin | Linux on x86-64 or arm64, glibc or musl (Alpine) |
| `macosx_13_0_x86_64`, `macosx_13_0_arm64` | macOS 13 or later, Intel or Apple Silicon |
| `win_amd64`, `win_arm64` | Windows on x64 or arm64 |

There is no source distribution: building one would mean building the Go binary, which a Python installer cannot do.

## Run or install

```bash
ARCANE_URL=https://arcane.example.com ARCANE_API_KEY=… uvx --from jmrplens-arcane-mcp arcane-mcp
```

That runs the binary itself, with no Python between your client and the server. `uvx jmrplens-arcane-mcp` also works, and is what the MCP Registry entry's `uvx` runtime hint implies: the wheel has a small launcher of that name, which hands over to the same binary (it replaces itself with the binary on Linux and macOS, and stays as its parent on Windows).

Or install it once, which puts an `arcane-mcp` command on your `PATH`:

```bash
uv tool install jmrplens-arcane-mcp     # or: pipx install jmrplens-arcane-mcp
arcane-mcp --version
```

`pipx run --spec jmrplens-arcane-mcp arcane-mcp` runs it without installing. `pip install jmrplens-arcane-mcp` into a virtual environment works too, and `python -m arcane_mcp` runs the same binary (the wheel's small `arcane_mcp` module also has `find_binary()`, which returns the binary's path).

## Configure your client

```json
{
  "mcpServers": {
    "arcane": {
      "command": "uvx",
      "args": ["--from", "jmrplens-arcane-mcp==X.Y.Z", "arcane-mcp"],
      "env": {
        "ARCANE_URL": "https://arcane.example.com",
        "ARCANE_API_KEY": "<your Arcane API key>"
      }
    }
  }
}
```

After `uv tool install` or `pipx install`, the command can be `arcane-mcp`, by its absolute path (`uv tool dir --bin` or `pipx environment --value PIPX_BIN_DIR` shows the directory) if the client does not see your shell's `PATH`. Every client's entry is on [Client setup](/arcane-mcp/install/clients/).

## Pin a version

Name the version, `jmrplens-arcane-mcp==X.Y.Z`, as the entry above does (`uv tool install jmrplens-arcane-mcp==X.Y.Z` and `pipx install jmrplens-arcane-mcp==X.Y.Z` for an installed tool). PyPI has no dist-tags: an install without a version takes the highest one, and a backport never displaces the newest release.

## Verify it

The command a wheel installs is the release binary listed in the signed `checksums.txt`, so GitHub's build provenance for that asset verifies it:

```bash
# uv tool install, pipx or pip: the command on your PATH is the binary
gh attestation verify "$(command -v arcane-mcp)" -R jmrplens/arcane-mcp \
  --signer-workflow jmrplens/arcane-mcp/.github/workflows/release.yml

# uvx: the binary sits in uv's cache, and the package says where (X.Y.Z: your client entry's version)
gh attestation verify "$(uvx --from jmrplens-arcane-mcp==X.Y.Z python -c 'import arcane_mcp; print(arcane_mcp.find_binary())')" \
  -R jmrplens/arcane-mcp --signer-workflow jmrplens/arcane-mcp/.github/workflows/release.yml
```

Each file on PyPI also carries PyPI's own publish attestation (PEP 740), shown on its page. The rest is under [Verifying a release](/arcane-mcp/operations/security/#verifying-a-release).

## Update and uninstall

The server never updates itself.

```bash
uv tool upgrade jmrplens-arcane-mcp     # or: pipx upgrade jmrplens-arcane-mcp, pip install -U jmrplens-arcane-mcp
uv tool uninstall jmrplens-arcane-mcp   # or: pipx uninstall jmrplens-arcane-mcp, pip uninstall jmrplens-arcane-mcp
```

With `uvx`, change the version in the client's entry; `uv cache clean jmrplens-arcane-mcp` removes the cached copies.
