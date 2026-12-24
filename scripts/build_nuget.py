#!/usr/bin/env python3
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

"""Build the NuGet distribution of arcane-mcp from the release's raw binaries.

Seven packages of a .NET tool whose command is a native executable, the
layout the .NET 10 SDK uses for platform-specific tools (tool settings
version 2): the pointer package `jmrplens-arcane-mcp`, whose
tools/net10.0/any/DotnetToolSettings.xml names one package per runtime
identifier, and six packages `jmrplens-arcane-mcp.<rid>` that each carry one
release binary under tools/any/<rid>/ with a settings file that runs it
directly (Runner="executable"). `dnx jmrplens-arcane-mcp` and `dotnet tool
install` read the pointer, fetch the package for the host and run the
binary; nothing in the packages is .NET code. The ids carry the owner prefix,
as the PyPI distribution does (arcane-mcp there is another project's); the
tool's command keeps the name arcane-mcp. The pointer also carries
.mcp/server.json (the McpServer package type nuget.org renders) and the
README with the mcp-name line the MCP Registry looks for.

    python3 scripts/build_nuget.py --binaries <dir> --version <x.y.z> [--commit <sha>] [--out <dir>]

<dir> holds the release assets under their published names
(arcane-mcp-linux-amd64, ..., THIRD_PARTY_NOTICES, checksums.txt): the
release-dist artifact, or dist/assets after `make release-snapshot`. Every
binary and the notices are checked against <dir>/checksums.txt (the list
cosign signs) before they are packed; --allow-unverified skips that, for a
tree without one (never in CI). --commit writes the commit the release was
built from into each nuspec's <repository>, which nuget.org shows beside the
source link; without it the element names the repository alone.

Output (default dist/nuget, emptied first): <out>/packages/ holds the seven
.nupkg files and nothing else (it is what the push takes); <out>/manifest.json
records the version, the commit (null without one), whether the binaries were verified, and the packages in
push order (the six runtime packages, then the pointer), with each binary's
asset and SHA-256, for validate_nuget.py and the push.

Reproducible: entries in a fixed order, a fixed timestamp (1980-01-01),
fixed modes and creator system, no data descriptors, zip64 or comment (so
nuget.org's repository signature can be added and stripped without touching
anything else), and the same zlib give byte-identical packages.

Every package carries LICENSE and THIRD_PARTY_NOTICES at its root beside the
nuspec's MIT expression. Standard library only: a .nupkg is a zip with an
OPC content-types part and a nuspec, so packing needs no .NET SDK.
"""

import argparse
import hashlib
import json
import os
import re
import shutil
import sys
import zipfile
from xml.sax.saxutils import escape

ID = "jmrplens-arcane-mcp"  # the pointer; the runtime packages are ID.<rid>
COMMAND = "arcane-mcp"  # the tool's command, the binary's name in every channel
MCP_NAME = "io.github.jmrplens/arcane-mcp"
AUTHORS = "José M. Requena Plens"
REPO = "https://github.com/jmrplens/arcane-mcp"
DOCS = "https://docs.jmrp.io/arcane-mcp/"
ROOT = os.path.normpath(os.path.join(os.path.dirname(os.path.abspath(__file__)), ".."))

# The pointer's settings live under tools/<tfm>/any/: the SDK reads the
# tool's target framework from that path even though nothing here targets one.
TOOL_FRAMEWORK = "net10.0"

# The six release targets (the same as npm's and PyPI's), as (release asset,
# .NET runtime identifier). The SDK picks the package whose identifier best
# matches the host through the runtime identifier graph, in which
# linux-musl-x64 falls back to linux-x64: the Linux binaries are static, so
# that package runs on Alpine too.
PLATFORMS = [
    ("arcane-mcp-linux-amd64", "linux-x64"),
    ("arcane-mcp-linux-arm64", "linux-arm64"),
    ("arcane-mcp-darwin-amd64", "osx-x64"),
    ("arcane-mcp-darwin-arm64", "osx-arm64"),
    ("arcane-mcp-windows-amd64.exe", "win-x64"),
    ("arcane-mcp-windows-arm64.exe", "win-arm64"),
]

NOTICES = "THIRD_PARTY_NOTICES"
ZIP_DATE = (1980, 1, 1, 0, 0, 0)
UNIX = 3
NUSPEC_NS = "http://schemas.microsoft.com/packaging/2013/05/nuspec.xsd"

# A Default for every extension the packages hold, the empty one (the Linux
# and macOS binaries, LICENSE, THIRD_PARTY_NOTICES) included: NuGet does not
# read it, but the OPC container must be well formed.
CONTENT_TYPES = """<?xml version="1.0" encoding="utf-8"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
  <Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml" />
  <Default Extension="nuspec" ContentType="application/octet" />
  <Default Extension="xml" ContentType="application/octet" />
  <Default Extension="json" ContentType="application/octet" />
  <Default Extension="md" ContentType="application/octet" />
  <Default Extension="png" ContentType="application/octet" />
  <Default Extension="exe" ContentType="application/octet" />
  <Default Extension="" ContentType="application/octet" />
</Types>
"""

RELS = """<?xml version="1.0" encoding="utf-8"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Type="http://schemas.microsoft.com/packaging/2010/07/manifest" Target="/{id}.nuspec" Id="R1" />
</Relationships>
"""

POINTER_DESCRIPTION = (
    "MCP server for Arcane (Docker management): every Arcane capability as Model Context Protocol tools. "
    "A .NET tool whose command is the native " + COMMAND + " binary; run it with dnx " + ID + "."
)
RID_DESCRIPTION = (
    "The {rid} binary of the " + ID + " .NET tool, selected by the " + ID + " package on {rid} hosts. "
    "Install or run " + ID + " instead."
)
RID_README = """# {id} ({rid})

The `{rid}` executable of [{id}](https://www.nuget.org/packages/{id}), a Model Context Protocol server for Arcane. The `{id}` tool package selects this package on `{rid}` hosts; run or install that one (the command is `{command}`):

```bash
dnx {id}
dotnet tool install -g {id}
```

Documentation: {docs}
"""


def fail(msg):
    sys.exit("build_nuget: " + msg)


def sha256_file(path):
    with open(path, "rb") as fh:
        return hashlib.sha256(fh.read()).hexdigest()


def read_checksums(directory):
    path = os.path.join(directory, "checksums.txt")
    if not os.path.isfile(path):
        return None
    entries = {}
    with open(path, encoding="utf-8") as fh:
        for line in fh:
            m = re.match(r"^([0-9a-f]{64})\s+\*?(.+)$", line.strip())
            if m:
                entries[m.group(2)] = m.group(1)
    return entries


def verified(directory, name, checksums):
    """Return the asset's path after holding it to checksums.txt."""
    path = os.path.join(directory, name)
    if not os.path.isfile(path):
        fail("{} not found".format(path))
    if checksums is not None:
        want = checksums.get(name)
        if want is None:
            fail("{} is not listed in {}".format(name, os.path.join(directory, "checksums.txt")))
        got = sha256_file(path)
        if got != want:
            fail("{} is sha256 {}, checksums.txt says {}".format(name, got, want))
    return path


def copyright_line():
    """The copyright line of LICENSE, the one text both must agree on."""
    with open(os.path.join(ROOT, "LICENSE"), encoding="utf-8") as fh:
        m = re.search(r"(?m)^Copyright \(c\) .+$", fh.read())
    if m is None:
        fail("LICENSE has no 'Copyright (c)' line")
    return m.group(0)


def release_notes(version):
    return "{}/releases/tag/v{}".format(REPO, version)


def nuspec(pkg_id, version, commit, description, package_types, icon):
    types ="".join('      <packageType name="{}" />\n'.format(t) for t in package_types)
    return (
        '<?xml version="1.0" encoding="utf-8"?>\n'
        '<package xmlns="{ns}">\n'
        "  <metadata>\n"
        "    <id>{id}</id>\n"
        "    <version>{version}</version>\n"
        "    <authors>{authors}</authors>\n"
        "    <description>{description}</description>\n"
        '    <license type="expression">MIT</license>\n'
        # nuget.org refuses an expression licence without the deprecated
        # licenseUrl pointing at the expression's page (aka.ms/invalidNuGetLicenseUrl).
        "    <licenseUrl>https://licenses.nuget.org/MIT</licenseUrl>\n"
        "    <projectUrl>{docs}</projectUrl>\n"
        '    <repository type="git" url="{repo}"{commit} />\n'
        "    <releaseNotes>{notes}</releaseNotes>\n"
        "    <copyright>{copyright}</copyright>\n"
        "    <readme>README.md</readme>\n"
        "{icon}"
        "    <tags>mcp mcp-server model-context-protocol arcane docker compose dotnet-tool</tags>\n"
        "    <packageTypes>\n"
        "{types}"
        "    </packageTypes>\n"
        "  </metadata>\n"
        "</package>\n"
    ).format(ns=NUSPEC_NS, id=pkg_id, version=version, authors=escape(AUTHORS), description=escape(description),
             docs=DOCS, repo=REPO, commit=' commit="{}"'.format(commit) if commit else "",
             notes=release_notes(version), copyright=escape(copyright_line()), icon="    <icon>icon.png</icon>\n" if icon else "", types=types)


def pointer_settings():
    packages = "".join(
        '    <RuntimeIdentifierPackage RuntimeIdentifier="{rid}" Id="{id}.{rid}" />\n'.format(rid=rid, id=ID)
        for _, rid in PLATFORMS)
    return (
        '<?xml version="1.0" encoding="utf-8"?>\n'
        '<DotNetCliTool Version="2">\n'
        "  <Commands>\n"
        '    <Command Name="{command}" />\n'
        "  </Commands>\n"
        "  <RuntimeIdentifierPackages>\n"
        "{packages}"
        "  </RuntimeIdentifierPackages>\n"
        "</DotNetCliTool>\n"
    ).format(command=COMMAND, packages=packages)


def rid_settings(exe):
    return (
        '<?xml version="1.0" encoding="utf-8"?>\n'
        '<DotNetCliTool Version="2">\n'
        "  <Commands>\n"
        '    <Command Name="{command}" EntryPoint="{exe}" Runner="executable" />\n'
        "  </Commands>\n"
        "</DotNetCliTool>\n"
    ).format(command=COMMAND, exe=exe)


def mcp_server_json(server, version):
    """The .mcp/server.json nuget.org reads: the repository's registry entry
    with only this package, stamped with the version being packed."""
    entries = [p for p in server.get("packages", []) if p.get("registryType") == "nuget" and p.get("identifier") == ID]
    if len(entries) != 1:
        fail("server.json must declare exactly one nuget package {}".format(ID))
    entry = dict(entries[0], version=version)
    doc = {}
    for key in ("$schema", "name", "title", "description"):
        if key in server:
            doc[key] = server[key]
    doc["version"] = version
    for key in ("repository", "websiteUrl", "icons"):
        if key in server:
            doc[key] = server[key]
    doc["packages"] = [entry]
    return json.dumps(doc, indent=2, ensure_ascii=False) + "\n"


def add(zf, arcname, data, executable=False):
    if isinstance(data, str):
        data = data.encode("utf-8")
    info = zipfile.ZipInfo(arcname, date_time=ZIP_DATE)
    info.create_system = UNIX
    # A regular file with the execute bits: the SDK extracts the entry with
    # this mode, and a binary without them is a tool that cannot run.
    info.external_attr = (0o100755 if executable else 0o100644) << 16
    info.compress_type = zipfile.ZIP_DEFLATED
    zf.writestr(info, data, compresslevel=9)


def opc(zf, pkg_id):
    add(zf, "[Content_Types].xml", CONTENT_TYPES)
    add(zf, "_rels/.rels", RELS.format(id=pkg_id))


def build_rid(out, version, commit, asset,rid, binary, licenses, icon):
    pkg_id = "{}.{}".format(ID, rid)
    exe = COMMAND + (".exe" if asset.endswith(".exe") else "")
    name = "{}.{}.nupkg".format(pkg_id, version)
    with zipfile.ZipFile(os.path.join(out, name), "w") as zf:
        opc(zf, pkg_id)
        add(zf, pkg_id + ".nuspec", nuspec(pkg_id, version, commit, RID_DESCRIPTION.format(rid=rid), ("DotnetToolRidPackage",), icon))
        add(zf, "tools/any/{}/DotnetToolSettings.xml".format(rid), rid_settings(exe))
        add(zf, "tools/any/{}/{}".format(rid, exe), binary, executable=True)
        add(zf, "README.md", RID_README.format(id=ID, rid=rid, command=COMMAND, docs=DOCS))
        add(zf, "icon.png", icon)
        for license_name, text in licenses:
            add(zf, license_name, text)
    return name


def build_pointer(out, version, commit, readme, server_doc, licenses, icon):
    name = "{}.{}.nupkg".format(ID, version)
    with zipfile.ZipFile(os.path.join(out, name), "w") as zf:
        opc(zf, ID)
        add(zf, ID + ".nuspec", nuspec(ID, version, commit, POINTER_DESCRIPTION, ("DotnetTool", "McpServer"), icon))
        add(zf, "tools/{}/any/DotnetToolSettings.xml".format(TOOL_FRAMEWORK), pointer_settings())
        add(zf, ".mcp/server.json", server_doc)
        add(zf, "README.md", readme)
        add(zf, "icon.png", icon)
        for license_name, text in licenses:
            add(zf, license_name, text)
    return name


def main():
    parser = argparse.ArgumentParser(description="Build the arcane-mcp NuGet packages from the release binaries.")
    parser.add_argument("--binaries", required=True, help="directory with the release assets and checksums.txt")
    parser.add_argument("--version", required=True, help="release version, X.Y.Z")
    parser.add_argument("--commit", help="the release's commit (40 hex digits), recorded in every nuspec")
    parser.add_argument("--out", default=os.path.join(ROOT, "dist", "nuget"), help="output directory (emptied first)")
    parser.add_argument("--allow-unverified", action="store_true", help="build without checksums.txt (never in CI)")
    args = parser.parse_args()

    if not re.fullmatch(r"(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)", args.version):
        fail("--version must be X.Y.Z, got {!r}".format(args.version))
    if args.commit is not None and not re.fullmatch(r"[0-9a-f]{40}", args.commit):
        fail("--commit must be a full commit SHA, got {!r}".format(args.commit))
    with open(os.path.join(ROOT, "nuget", "README.md"), encoding="utf-8") as fh:
        readme = fh.read()
    if not re.search(r"(?m)^mcp-name: " + re.escape(MCP_NAME) + r"$", readme):
        fail("nuget/README.md lacks the line 'mcp-name: {}' the MCP Registry looks for".format(MCP_NAME))
    with open(os.path.join(ROOT, "server.json"), encoding="utf-8") as fh:
        server_doc = mcp_server_json(json.load(fh), args.version)
    with open(os.path.join(ROOT, "site", "public", "logo-512.png"), "rb") as fh:
        icon = fh.read()

    checksums = read_checksums(args.binaries)
    if checksums is None and not args.allow_unverified:
        fail("{} not found: refusing unverified binaries (--allow-unverified)".format(
            os.path.join(args.binaries, "checksums.txt")))
    with open(os.path.join(ROOT, "LICENSE"), "rb") as fh:
        licenses = [("LICENSE", fh.read())]
    with open(verified(args.binaries, NOTICES, checksums), "rb") as fh:
        licenses.append((NOTICES, fh.read()))
    binaries = []
    for asset, rid in PLATFORMS:
        with open(verified(args.binaries, asset, checksums), "rb") as fh:
            binaries.append((asset, rid, fh.read()))

    if os.path.isdir(args.out):
        shutil.rmtree(args.out)
    packages_dir = os.path.join(args.out, "packages")
    os.makedirs(packages_dir)
    packages = []
    for asset, rid, binary in binaries:
        name = build_rid(packages_dir, args.version, args.commit, asset, rid, binary, licenses, icon)
        packages.append({"file": name, "id": "{}.{}".format(ID, rid), "rid": rid, "asset": asset,
                         "sha256": hashlib.sha256(binary).hexdigest()})
    name = build_pointer(packages_dir, args.version, args.commit, readme, server_doc, licenses, icon)
    packages.append({"file": name, "id": ID, "rid": None, "asset": None, "sha256": None})
    with open(os.path.join(args.out, "manifest.json"), "w", encoding="utf-8") as fh:
        json.dump({"version": args.version, "commit": args.commit, "verified": checksums is not None,
                   "packages": packages}, fh, indent=2)
        fh.write("\n")
    print("NuGet packages {} in {} (push order):".format(args.version, packages_dir))
    for p in packages:
        print("  " + p["file"])


if __name__ == "__main__":
    main()
