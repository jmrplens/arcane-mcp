#!/usr/bin/env python3
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

"""Validate the NuGet distribution build_nuget.py assembled, offline, before
anything is pushed (a pushed NuGet version can be unlisted, never replaced).

    python3 scripts/validate_nuget.py <out-dir> [--version <x.y.z>] [--binaries <dir>] [--smoke] [--dotnet <path>]

Checks:
  - <out-dir>/manifest.json is build_nuget.py's, for --version, built from
    binaries held to checksums.txt, listing the six runtime packages and
    then the pointer (push order); <out-dir>/packages holds those seven
    .nupkg files and nothing else;
  - each package holds exactly the expected entries, all regular files with
    fixed modes (the binary 0755) and the fixed timestamp, is a well-formed
    OPC container whose relationship names its nuspec, and is laid out so
    nuget.org's repository signature can be added and stripped without
    touching anything else (no data descriptor, no zip64, no comment, no
    .signature.p7s);
  - each nuspec has the package's id and version, its package types
    (DotnetTool and McpServer for the pointer, DotnetToolRidPackage for the
    others), the MIT expression with the licenseUrl nuget.org requires
    beside it, LICENSE's copyright line, the release's notes page, the
    readme and icon it names, and this repository's URL with the commit
    manifest.json records (no commit attribute when it records none);
  - the pointer's DotnetToolSettings.xml (version 2) declares the command
    and maps the six runtime identifiers to the six packages; its README is
    nuget/README.md (mcp-name line included); its .mcp/server.json is the
    registry entry with this package at this version;
  - each runtime package's settings run its binary directly
    (Runner="executable"); the binary is the one build_nuget.py recorded
    (and the release asset in --binaries, when given), of the format and
    CPU its runtime identifier names, static on Linux, with the minimum
    macOS the PyPI tags hold (validate_pypi.py's checks);
  - every package carries the repository's LICENSE and the release's
    THIRD_PARTY_NOTICES at its root;
  - with --binaries, a second build from the same assets gives
    byte-identical packages;
  - --smoke (needs the .NET 10 SDK or later): `dotnet tool install` from the
    packages into a throwaway tool path, with a throwaway package cache,
    home and data directory and no other source; the installed command must be the release binary byte
    for byte and answer `--version` and an MCP initialize and tools/list
    over stdio; then `dotnet dnx` (what `dnx` runs) from the same packages
    must answer `-- --version` and the same MCP exchange.
Exit 1 with every problem listed. Standard library only.
"""

import argparse
import hashlib
import json
import os
import platform
import shutil
import stat
import struct
import subprocess
import sys
import tempfile
import xml.etree.ElementTree as ET
import zipfile

sys.dont_write_bytecode = True  # no __pycache__ beside the scripts
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import build_nuget  # noqa: E402  (names, platforms, the nuspec namespace)
import build_pypi  # noqa: E402  (the wheel tag each binary is held to)
import validate_pypi  # noqa: E402  (binary format checks, the MCP exchange)

ID = build_nuget.ID
COMMAND = build_nuget.COMMAND
ROOT = build_nuget.ROOT
NOTICES = build_nuget.NOTICES
NS = "{" + build_nuget.NUSPEC_NS + "}"
PYPI_TAGS = dict(build_pypi.PLATFORMS)

problems = []


def problem(msg):
    problems.append(msg)


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def read(path, mode="rb"):
    # Text is UTF-8 whatever the platform (Windows would read cp1252).
    with open(path, mode, encoding=None if "b" in mode else "utf-8") as fh:
        return fh.read()


# --- archive layout -------------------------------------------------------

def check_signable(label, data):
    """Refuse what nuget.org's repository signature would not leave intact:
    it appends a stored .signature.p7s entry and its directory record, and a
    verifier strips both to recover the attested bytes."""
    eocd = data.rfind(b"PK\x05\x06")
    if eocd < 0 or eocd + 22 > len(data):
        return problem("{}: no end-of-central-directory record".format(label))
    if len(data) != eocd + 22:
        problem("{}: an archive comment follows the end of the central directory".format(label))
    n_total, cd_size, cd_offset = struct.unpack_from("<HII", data, eocd + 10)
    if data[eocd - 20:eocd - 16] == b"PK\x06\x07" or 0xFFFFFFFF in (cd_size, cd_offset) or n_total == 0xFFFF:
        return problem("{}: the archive is in zip64 form".format(label))
    offset = cd_offset
    for _ in range(n_total):
        if data[offset:offset + 4] != b"PK\x01\x02":
            return problem("{}: broken central directory at offset {}".format(label, offset))
        flags = struct.unpack_from("<H", data, offset + 8)[0]
        name_len, extra_len, comment_len = struct.unpack_from("<HHH", data, offset + 28)
        local = struct.unpack_from("<I", data, offset + 42)[0]
        name = data[offset + 46:offset + 46 + name_len].decode("utf-8", "replace")
        offset += 46 + name_len + extra_len + comment_len
        local_flags = struct.unpack_from("<H", data, local + 6)[0] if data[local:local + 4] == b"PK\x03\x04" else 0
        if (flags | local_flags) & 0x0008:
            problem("{}: {} is written with a data descriptor".format(label, name))
        if extra_len:
            problem("{}: {} carries an extra field (zip64 or timestamps)".format(label, name))
        if name.lower() == ".signature.p7s":
            problem("{}: already carries .signature.p7s".format(label))


def check_entries(label, zf, expected, executable):
    infos = zf.infolist()
    names = [i.filename for i in infos]
    if names != expected:
        problem("{}: entries {}, expected {}".format(label, names, expected))
    for info in infos:
        mode = info.external_attr >> 16
        want = 0o100755 if info.filename == executable else 0o100644
        if mode != want or info.date_time != build_nuget.ZIP_DATE:
            problem("{}: {} has mode {:o} and time {}, expected {:o} and {}".format(
                label, info.filename, mode, info.date_time, want, build_nuget.ZIP_DATE))
    return {n: zf.read(n) for n in names}


def check_common(label, data, pkg_id, version, commit, package_types, notices):
    if b"/" + pkg_id.encode() + b".nuspec" not in data.get("_rels/.rels", b""):
        problem("{}: _rels/.rels does not name /{}.nuspec".format(label, pkg_id))
    try:
        meta = ET.fromstring(data.get(pkg_id + ".nuspec", b"")).find(NS + "metadata")
    except ET.ParseError as exc:
        return problem("{}: the nuspec does not parse: {}".format(label, exc))
    if meta is None:
        return problem("{}: the nuspec has no metadata".format(label))

    def text(tag):
        node = meta.find(NS + tag)
        return None if node is None else node.text

    want = {"id": pkg_id, "version": version, "licenseUrl": "https://licenses.nuget.org/MIT",
            "projectUrl": build_nuget.DOCS, "readme": "README.md", "icon": "icon.png",
            "authors": build_nuget.AUTHORS, "copyright": build_nuget.copyright_line(),
            "releaseNotes": build_nuget.release_notes(version)}
    for tag, value in want.items():
        if text(tag) != value:
            problem("{}: nuspec <{}> is {!r}, expected {!r}".format(label, tag, text(tag), value))
    lic = meta.find(NS + "license")
    if lic is None or lic.get("type") != "expression" or lic.text != "MIT":
        problem("{}: nuspec license must be the MIT expression".format(label))
    repo = meta.find(NS + "repository")
    if repo is None or repo.get("url") != build_nuget.REPO:
        problem("{}: nuspec repository is not {}".format(label, build_nuget.REPO))
    elif repo.get("commit") != commit:
        problem("{}: nuspec repository commit is {!r}, manifest.json records {!r}".format(label, repo.get("commit"), commit))
    types = sorted(t.get("name") for t in meta.iter(NS + "packageType"))
    if types != sorted(package_types):
        problem("{}: package types {}, expected {}".format(label, types, sorted(package_types)))
    if data.get("LICENSE") != read(os.path.join(ROOT, "LICENSE")):
        problem("{}: LICENSE is not the repository's".format(label))
    if data.get(NOTICES) != read(notices):
        problem("{}: {} is not {}".format(label, NOTICES, notices))
    if data.get("icon.png") != read(os.path.join(ROOT, "site", "public", "logo-512.png")):
        problem("{}: icon.png is not site/public/logo-512.png".format(label))


def settings(label, raw):
    try:
        root = ET.fromstring(raw)
    except ET.ParseError as exc:
        problem("{}: DotnetToolSettings.xml does not parse: {}".format(label, exc))
        return None
    if root.tag != "DotNetCliTool" or root.get("Version") != "2":
        problem("{}: DotnetToolSettings.xml is not a version 2 DotNetCliTool".format(label))
        return None
    return root


def check_rid(path, version, commit, entry, binaries, notices):
    label = os.path.basename(path)
    rid, pkg_id = entry["rid"], entry["id"]
    exe = COMMAND + (".exe" if rid.startswith("win") else "")
    binary_arc = "tools/any/{}/{}".format(rid, exe)
    expected = ["[Content_Types].xml", "_rels/.rels", pkg_id + ".nuspec",
                "tools/any/{}/DotnetToolSettings.xml".format(rid), binary_arc,
                "README.md", "icon.png", "LICENSE", NOTICES]
    raw = read(path)
    check_signable(label, raw)
    with zipfile.ZipFile(path) as zf:
        data = check_entries(label, zf, expected, binary_arc)
    check_common(label, data, pkg_id, version, commit, ["DotnetToolRidPackage"], notices)
    root = settings(label, data.get("tools/any/{}/DotnetToolSettings.xml".format(rid), b""))
    if root is not None:
        cmds = [(c.get("Name"), c.get("EntryPoint"), c.get("Runner")) for c in root.iter("Command")]
        if cmds != [(COMMAND, exe, "executable")] or root.find("RuntimeIdentifierPackages") is not None:
            problem("{}: settings declare {}, expected one command {} running {} directly".format(label, cmds, COMMAND, exe))
    binary = data.get(binary_arc)
    if binary is None:
        return
    if sha256(binary) != entry["sha256"]:
        problem("{}: the binary is sha256 {}, build_nuget.py recorded {}".format(label, sha256(binary), entry["sha256"]))
    if binaries and sha256(binary) != sha256(read(os.path.join(binaries, entry["asset"]))):
        problem("{}: the binary is not the release asset {}".format(label, entry["asset"]))
    before = len(validate_pypi.problems)
    validate_pypi.check_binary(label, PYPI_TAGS[entry["asset"]], binary)
    problems.extend(validate_pypi.problems[before:])


def check_pointer(path, version, commit, notices):
    label = os.path.basename(path)
    settings_arc = "tools/{}/any/DotnetToolSettings.xml".format(build_nuget.TOOL_FRAMEWORK)
    expected = ["[Content_Types].xml", "_rels/.rels", ID + ".nuspec", settings_arc, ".mcp/server.json",
                "README.md", "icon.png", "LICENSE", NOTICES]
    raw = read(path)
    check_signable(label, raw)
    with zipfile.ZipFile(path) as zf:
        data = check_entries(label, zf, expected, None)
    check_common(label, data, ID, version, commit, ["DotnetTool", "McpServer"], notices)
    root = settings(label, data.get(settings_arc, b""))
    if root is not None:
        cmds = [(c.get("Name"), c.get("EntryPoint"), c.get("Runner")) for c in root.iter("Command")]
        if cmds != [(COMMAND, None, None)]:
            problem("{}: the pointer declares {}, expected the command {} alone".format(label, cmds, COMMAND))
        rids = [(p.get("RuntimeIdentifier"), p.get("Id")) for p in root.iter("RuntimeIdentifierPackage")]
        want = [(rid, "{}.{}".format(ID, rid)) for _, rid in build_nuget.PLATFORMS]
        if rids != want:
            problem("{}: RuntimeIdentifierPackages {}, expected {}".format(label, rids, want))
    readme = data.get("README.md", b"").decode("utf-8")
    if readme != read(os.path.join(ROOT, "nuget", "README.md"), "r"):
        problem("{}: README.md is not nuget/README.md".format(label))
    if "\nmcp-name: {}\n".format(build_nuget.MCP_NAME) not in readme:
        problem("{}: README.md lacks the line 'mcp-name: {}'".format(label, build_nuget.MCP_NAME))
    try:
        doc = json.loads(data.get(".mcp/server.json", b"{}"))
    except ValueError as exc:
        return problem("{}: .mcp/server.json is not JSON: {}".format(label, exc))
    with open(os.path.join(ROOT, "server.json"), encoding="utf-8") as fh:
        if doc != json.loads(build_nuget.mcp_server_json(json.load(fh), version)):
            problem("{}: .mcp/server.json is not server.json's nuget entry at {}".format(label, version))
    pkgs = doc.get("packages", [])
    if doc.get("name") != build_nuget.MCP_NAME or doc.get("version") != version or len(pkgs) != 1 \
            or pkgs[0].get("identifier") != ID or pkgs[0].get("version") != version:
        problem("{}: .mcp/server.json must name {} with the one nuget package {} at {}".format(
            label, build_nuget.MCP_NAME, ID, version))


def check_reproducible(out, version, commit, binaries, files):
    second = tempfile.mkdtemp(prefix="arcane-mcp-nuget-")
    try:
        result = subprocess.run(
            [sys.executable, os.path.join(ROOT, "scripts", "build_nuget.py"), "--binaries", binaries,
             "--version", version, "--out", second] + (["--commit", commit] if commit else []), capture_output=True, text=True, check=False)
        if result.returncode != 0:
            return problem("a second build failed: " + result.stderr.strip())
        for name in files:
            if read(os.path.join(out, "packages", name)) != read(os.path.join(second, "packages", name)):
                problem("{}: a second build from the same binaries differs".format(name))
    finally:
        shutil.rmtree(second, ignore_errors=True)


# --- smoke test -----------------------------------------------------------

def host_rid():
    machine = platform.machine().lower()
    arch = "arm64" if machine in ("arm64", "aarch64") else "x64" if machine in ("x86_64", "amd64") else None
    system = {"Linux": "linux", "Darwin": "osx", "Windows": "win"}.get(platform.system())
    return "{}-{}".format(system, arch) if arch and system else None


def smoke(out, version, entries, dotnet):
    rid = host_rid()
    entry = next((e for e in entries if e["rid"] == rid), None)
    if entry is None:
        print("  smoke test skipped: no package for {} {}".format(platform.system(), platform.machine()))
        return
    source = os.path.abspath(os.path.join(out, "packages"))
    tmp = tempfile.mkdtemp(prefix="arcane-mcp-nuget-smoke-")
    try:
        # A throwaway package cache, CLI home and home, and --source replacing
        # every feed: what is installed is these packages, never nuget.org's.
        # HOME and XDG_DATA_HOME too: NuGet keeps its user settings under the
        # home and its migration marker under XDG_DATA_HOME (else
        # ~/.local/share), and DOTNET_CLI_HOME moves neither.
        home = os.path.join(tmp, "home")
        env = dict(os.environ, NUGET_PACKAGES=os.path.join(tmp, "packages"), DOTNET_CLI_HOME=home, HOME=home,
                   XDG_DATA_HOME=os.path.join(tmp, "data"),
                   DOTNET_NOLOGO="1", DOTNET_CLI_TELEMETRY_OPTOUT="1", DOTNET_SKIP_FIRST_TIME_EXPERIENCE="1",
                   DOTNET_GENERATE_ASPNET_CERTIFICATE="false")
        tools = os.path.join(tmp, "tools")
        result = subprocess.run([dotnet, "tool", "install", ID, "--version", version, "--tool-path", tools,
                                 "--source", source], capture_output=True, text=True, env=env, check=False)
        if result.returncode != 0:
            return problem("dotnet tool install failed: {}{}".format(result.stdout, result.stderr))
        command = os.path.join(tools, COMMAND + (".exe" if os.name == "nt" else ""))
        if not os.path.isfile(command):
            return problem("dotnet tool install left no {} command".format(COMMAND))
        if os.name != "nt" and not os.stat(command).st_mode & stat.S_IXUSR:
            problem("the installed {} is not executable".format(COMMAND))
        if sha256(read(os.path.realpath(command))) != entry["sha256"]:
            problem("the installed {} is not the release binary".format(COMMAND))
        want = "{} {} (".format(COMMAND, version)
        mcp_env = dict(env, ARCANE_URL="http://arcane.invalid:3552", ARCANE_API_KEY="nuget-smoke-test")
        for label, argv in (("dotnet tool install", [command]),
                            ("dnx", [dotnet, "dnx", "{}@{}".format(ID, version), "--source", source])):
            extra = ["--"] if label == "dnx" else []
            printed = subprocess.run(argv + extra + ["--version"], capture_output=True, text=True, env=env,
                                     stdin=subprocess.DEVNULL, check=False).stdout.strip()
            if not printed.startswith(want):
                problem("{}: --version printed {!r}".format(label, printed))
                continue
            print("  {}: --version: {}".format(label, printed))
            before = len(validate_pypi.problems)
            answers = validate_pypi.exchange(argv, mcp_env)
            problems.extend(validate_pypi.problems[before:])
            info = answers.get(1, {}).get("result", {}).get("serverInfo", {})
            names = sorted(t.get("name") for t in answers.get(2, {}).get("result", {}).get("tools", []))
            if info.get("name") != COMMAND or info.get("version") != version:
                problem("{}: initialize answered serverInfo {}".format(label, info))
            elif names != ["arcane_execute_action", "arcane_find_action"]:
                problem("{}: tools/list answered {}".format(label, names))
            else:
                print("  {}: initialize and tools/list: {} {}, {} tools".format(label, info["name"], info["version"], len(names)))
    finally:
        shutil.rmtree(tmp, ignore_errors=True)


def main():
    parser = argparse.ArgumentParser(description="Validate the arcane-mcp NuGet packages offline.")
    parser.add_argument("out", help="build_nuget.py's output directory")
    parser.add_argument("--version", help="the expected version")
    parser.add_argument("--binaries", help="the release assets the packages were built from")
    parser.add_argument("--smoke", action="store_true", help="install the tool and run it through dnx (.NET 10 SDK or later)")
    parser.add_argument("--dotnet", default="dotnet", help="the dotnet executable for --smoke")
    args = parser.parse_args()

    manifest = json.loads(read(os.path.join(args.out, "manifest.json"), "r"))
    version, commit = manifest.get("version"), manifest.get("commit")
    if args.version and args.version != version:
        problem("the packages are {}, expected {}".format(version, args.version))
    if manifest.get("verified") is not True:
        problem("the packages were built from binaries not held to checksums.txt (--allow-unverified)")
    entries = manifest.get("packages", [])
    want_ids = ["{}.{}".format(ID, rid) for _, rid in build_nuget.PLATFORMS] + [ID]
    expected = ["{}.{}.nupkg".format(i, version) for i in want_ids]
    if [e.get("id") for e in entries] != want_ids or [e.get("file") for e in entries] != expected:
        problem("manifest lists {}, expected {} in this order (runtime packages first)".format(
            [e.get("file") for e in entries], expected))
        entries = []
    present = sorted(os.listdir(os.path.join(args.out, "packages")))
    if present != sorted(expected):
        problem("packages/ holds {}, expected exactly {}".format(present, sorted(expected)))
    notices = os.path.join(args.binaries, NOTICES) if args.binaries else os.path.join(ROOT, NOTICES)

    print("NuGet packages {}:".format(version))
    for entry in entries:
        path = os.path.join(args.out, "packages", entry["file"])
        if not os.path.isfile(path):
            continue
        if entry["rid"]:
            check_rid(path, version, commit, entry, args.binaries, notices)
        else:
            check_pointer(path, version, commit, notices)
        print("  {}  {} bytes".format(entry["file"], os.path.getsize(path)))
    if args.binaries and not problems:
        check_reproducible(args.out, version, commit, args.binaries, expected)
        if not problems:
            print("  a second build from the same binaries is byte-identical")
    if args.smoke and not problems:
        if shutil.which(args.dotnet) is None:
            problem("--smoke needs the .NET 10 SDK or later: {} is not on PATH (--dotnet)".format(args.dotnet))
        else:
            smoke(args.out, version, entries, shutil.which(args.dotnet))
    if problems:
        for p in problems:
            sys.stderr.write("validate_nuget: {}\n".format(p))
        sys.exit(1)
    print("validate_nuget: ok")


if __name__ == "__main__":
    main()
