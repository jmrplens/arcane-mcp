#!/usr/bin/env python3
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

"""Render the winget manifests of arcane-mcp (jmrplens.arcane-mcp) for one
release, from the release's checksums.txt.

    python3 scripts/build_winget.py --checksums <checksums.txt> --version <x.y.z> [--out <dir>]

Writes the three manifests of schema 1.28.0 (the version komac 2.17.2
writes) under <out>/manifests/j/jmrplens/arcane-mcp/<version>/, the layout
of microsoft/winget-pkgs: the version manifest, the installer manifest (two
portable installers, the raw release binaries arcane-mcp-windows-amd64.exe
and -arm64.exe, by release URL and the SHA-256 checksums.txt lists, with the
command arcane-mcp) and the en-US default locale. Default <out>: dist/winget
(emptied first).

These are what the rehearsal and `make winget` validate against the
vendored winget schemas (test/release), and what the owner can submit for
the very first version (`komac submit`, site: development/release,
"winget"); later versions are submitted by `komac update`, which derives
them from the previous version in winget-pkgs. Standard library only; the
same inputs give the same bytes.
"""

import argparse
import os
import re
import shutil
import sys

ID = "jmrplens.arcane-mcp"
SCHEMA = "1.28.0"
REPO = "https://github.com/jmrplens/arcane-mcp"
ROOT = os.path.normpath(os.path.join(os.path.dirname(os.path.abspath(__file__)), ".."))
INSTALLERS = [("x64", "arcane-mcp-windows-amd64.exe"), ("arm64", "arcane-mcp-windows-arm64.exe")]
PUBLISHER = "José M. Requena Plens"
SHORT = "MCP server exposing every Arcane (Docker management) capability as tools"
DESCRIPTION = (
    "A Model Context Protocol server for Arcane, the Docker management UI: containers, images, Compose "
    "projects, volumes, networks, Swarm, environments, registries and templates as tools for MCP clients, "
    "over stdio or Streamable HTTP. A single static binary; configure it with ARCANE_URL and ARCANE_API_KEY."
)
TAGS = ["arcane", "docker", "docker-compose", "mcp", "mcp-server", "model-context-protocol"]


def fail(msg):
    sys.exit("build_winget: " + msg)


def header(kind):
    return "# Created by scripts/build_winget.py ({}).\n# yaml-language-server: $schema=https://aka.ms/winget-manifest.{}.{}.schema.json\n\n".format(
        REPO, kind, SCHEMA)


def quote(value):
    """A YAML double-quoted scalar (JSON's escaping is valid YAML)."""
    return '"' + value.replace("\\", "\\\\").replace('"', '\\"') + '"'


def main():
    parser = argparse.ArgumentParser(description="Render the arcane-mcp winget manifests.")
    parser.add_argument("--checksums", required=True, help="the release's checksums.txt")
    parser.add_argument("--version", required=True, help="release version, X.Y.Z")
    parser.add_argument("--out", default=os.path.join(ROOT, "dist", "winget"), help="output directory (emptied first)")
    args = parser.parse_args()
    if not re.fullmatch(r"(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)", args.version):
        fail("--version must be X.Y.Z, got {!r}".format(args.version))

    sums = {}
    with open(args.checksums, encoding="utf-8") as fh:
        for line in fh:
            m = re.match(r"^([0-9a-f]{64})\s+\*?(.+)$", line.strip())
            if m:
                sums[m.group(2)] = m.group(1)
    with open(os.path.join(ROOT, "LICENSE"), encoding="utf-8") as fh:
        copyright_line = next((l.strip() for l in fh if l.startswith("Copyright")), None)
    if not copyright_line:
        fail("LICENSE has no Copyright line")

    v = args.version
    base = "{}/releases/download/v{}/".format(REPO, v)
    common = "PackageIdentifier: {}\nPackageVersion: {}\n".format(ID, v)
    installers = ""
    for arch, asset in INSTALLERS:
        if asset not in sums:
            fail("{} is not listed in {}".format(asset, args.checksums))
        installers += "- Architecture: {}\n  InstallerUrl: {}\n  InstallerSha256: {}\n".format(
            arch, base + asset, sums[asset].upper())
    manifests = {
        ID + ".yaml": header("version") + common + "DefaultLocale: en-US\nManifestType: version\nManifestVersion: {}\n".format(SCHEMA),
        ID + ".installer.yaml": header("installer") + common
        + "InstallerType: portable\nCommands:\n- arcane-mcp\nInstallers:\n" + installers
        + "ManifestType: installer\nManifestVersion: {}\n".format(SCHEMA),
        ID + ".locale.en-US.yaml": header("defaultLocale") + common
        + "PackageLocale: en-US\n"
        + "Publisher: {}\n".format(quote(PUBLISHER))
        + "PublisherUrl: https://github.com/jmrplens\n"
        + "PublisherSupportUrl: {}/issues\n".format(REPO)
        + "PrivacyUrl: https://docs.jmrp.io/arcane-mcp/privacy/\n"
        + "Author: {}\n".format(quote(PUBLISHER))
        + "PackageName: arcane-mcp\n"
        + "PackageUrl: https://docs.jmrp.io/arcane-mcp/\n"
        + "License: MIT\n"
        + "LicenseUrl: {}/blob/v{}/LICENSE\n".format(REPO, v)
        + "Copyright: {}\n".format(quote(copyright_line))
        + "ShortDescription: {}\n".format(quote(SHORT))
        + "Description: {}\n".format(quote(DESCRIPTION))
        + "Moniker: arcane-mcp\n"
        + "Tags:\n" + "".join("- {}\n".format(t) for t in TAGS)
        + "ReleaseNotesUrl: {}/releases/tag/v{}\n".format(REPO, v)
        + "Documentations:\n- DocumentLabel: Documentation\n  DocumentUrl: https://docs.jmrp.io/arcane-mcp/\n"
        + "ManifestType: defaultLocale\nManifestVersion: {}\n".format(SCHEMA),
    }
    if os.path.isdir(args.out):
        shutil.rmtree(args.out)
    target = os.path.join(args.out, "manifests", "j", "jmrplens", "arcane-mcp", v)
    os.makedirs(target)
    for name, text in manifests.items():
        with open(os.path.join(target, name), "w", encoding="utf-8", newline="\n") as fh:
            fh.write(text)
    print("winget manifests for {} {} in {}:".format(ID, v, target))
    for name in manifests:
        print("  " + name)


if __name__ == "__main__":
    main()
