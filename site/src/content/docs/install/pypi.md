---
title: PyPI
description: What the jmrplens-arcane-mcp package on PyPI will contain from the first release on, which systems it covers, and why not to install that name before then.
---

:::caution[Not published yet: do not install this name]
arcane-mcp will be on PyPI as `jmrplens-arcane-mcp` from the first release on. Until then that name is not this project's, and nothing reserves it: whoever registers it first would receive the Arcane API key of everyone who runs it. This page gets its commands with the first release. Until then, build the server from source as [Getting started](/arcane-mcp/getting-started/#build-from-source) explains.
:::

The PyPI project will be six platform wheels, one per release binary, the way `ruff` and `uv` ship theirs: the installer picks the wheel for your system and puts the binary on the environment's scripts path as the `arcane-mcp` command. That command is the release binary itself, byte for byte.

:::caution[The name arcane-mcp on PyPI is another project]
The PyPI project named `arcane-mcp` belongs to an unrelated project, not to this server. Never install it for this server: it would run someone else's code with your Arcane API key in its environment. Only the distribution carries the prefix `jmrplens-`: the command it installs is `arcane-mcp`.
:::

## Requirements

Python 3.9 or later, with [uv](https://docs.astral.sh/uv/), pipx or pip.

| Wheel | For |
| --- | --- |
| `manylinux_2_17_x86_64` / `musllinux_1_1_x86_64` (one wheel), and the `aarch64` twin | Linux on x86-64 or arm64, glibc or musl (Alpine) |
| `macosx_13_0_x86_64`, `macosx_13_0_arm64` | macOS 13 or later, Intel or Apple Silicon |
| `win_amd64`, `win_arm64` | Windows on x64 or arm64 |

There is no source distribution: building one would mean building the Go binary, which a Python installer cannot do.

## Run or install

The wheel will run in two ways: straight from PyPI, with nothing installed first, or installed once, which puts an `arcane-mcp` command on your `PATH`. Either way the binary runs itself, with no Python between your client and the server. The wheel also has a small `arcane_mcp` module: `python -m arcane_mcp` runs the same binary, and `find_binary()` returns its path.

## Configure your client

Until the first release, use the entry of a binary built from source, on [Client setup](/arcane-mcp/install/clients/). Once the package is installed, only the command changes: `arcane-mcp`, by its absolute path if the client does not see your shell's `PATH`.

## Pin a version

PyPI has no dist-tags: an install without a version takes the highest one, and a backport never displaces the newest release. Name the version in anything you depend on.

## Verify it

The command a wheel installs is the release binary listed in the signed `checksums.txt`, so GitHub's build provenance for that asset verifies it. Each file on PyPI will also carry PyPI's own publish attestation (PEP 740), shown on its page. How to check both is under [Verifying a release](/arcane-mcp/operations/security/#verifying-a-release).

## Update and uninstall

The server never updates itself: the tool that installed it (uv, pipx or pip) updates and removes it.
