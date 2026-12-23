#!/usr/bin/env python3
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

"""Build the PyPI distribution of arcane-mcp from the release's raw binaries.

One platform wheel per release binary, the model ruff, uv and ziglang use:
the binary sits in the wheel's .data/scripts directory, which the wheel
specification obliges the installer to put on the environment's scripts path
(bin/ or Scripts/) with the execute bit set, so the `arcane-mcp` command IS
the release binary and no Python runs between a client and the server. A
small `arcane_mcp` module adds `python -m arcane_mcp` and find_binary().

The distribution is jmrplens-arcane-mcp: the name arcane-mcp on PyPI belongs
to an unrelated project. The command and the import package keep the
unprefixed name. One console-script entry point, jmrplens-arcane-mcp, runs
arcane_mcp:main, which hands over to the binary (exec on POSIX): `uvx
<distribution>` and the MCP Registry's runtimeHint look for a command named
after the distribution. `uvx --from jmrplens-arcane-mcp arcane-mcp` runs the
binary with no Python in between.

    python3 scripts/build_pypi.py --binaries <dir> --version <x.y.z> [--out <dir>]

<dir> holds the release assets under their published names
(arcane-mcp-linux-amd64, ..., THIRD_PARTY_NOTICES, checksums.txt): the
release-dist artifact, or dist/assets after `make release-snapshot`. Every
binary and the notices are checked against <dir>/checksums.txt (the list
cosign signs) before they go into a wheel; --allow-unverified skips that,
for a tree without one (never in CI).

Output (default dist/pypi, emptied first): <out>/wheels/ holds the six
wheels and nothing else (it is what the upload takes); <out>/manifest.json
records the version, whether the binaries were verified, and each wheel's
file name, platform tag, asset and binary SHA-256, for validate_pypi.py.

Reproducible: entries in a fixed order, a fixed timestamp (1980-01-01),
fixed modes and creator system, so the same binaries give byte-identical
wheels (with the same zlib, which does the compression).

Licence metadata follows core metadata 2.4 (PEP 639): License-Expression
MIT and a License-File for LICENSE and THIRD_PARTY_NOTICES under
.dist-info/licenses/; no legacy License field or License :: classifier,
which PyPI refuses beside an expression.

Standard library only.
"""

import argparse
import base64
import hashlib
import json
import os
import re
import shutil
import sys
import zipfile

NAME = "jmrplens-arcane-mcp"  # the distribution (arcane-mcp on PyPI is another project)
DIST = "jmrplens_arcane_mcp"  # the normalised distribution name in file names
COMMAND = "arcane-mcp"  # the binary's command name, the same in every channel
PACKAGE = "arcane_mcp"
MCP_NAME = "io.github.jmrplens/arcane-mcp"
REPO = "https://github.com/jmrplens/arcane-mcp"
DOCS = "https://docs.jmrp.io/arcane-mcp/"
ROOT = os.path.normpath(os.path.join(os.path.dirname(os.path.abspath(__file__)), ".."))

# The six release targets (the same as npm's), as (release asset, wheel
# platform tag). The Linux binaries are static (CGO off, no PT_INTERP), so
# each Linux wheel carries a compressed tag set that pip and uv match on
# glibc (manylinux 2.17, the manylinux2014 floor) and on musl (musllinux
# 1.1) alike, the way ziglang ships its static binary; validate_pypi.py
# checks the binary really is static. The macOS tag is the minimum system
# Go writes into the binary (LC_BUILD_VERSION), which validate_pypi.py reads
# back, so a Go upgrade that raises it fails validation instead of shipping
# a wheel that claims too much.
PLATFORMS = [
    ("arcane-mcp-linux-amd64", "manylinux_2_17_x86_64.manylinux2014_x86_64.musllinux_1_1_x86_64"),
    ("arcane-mcp-linux-arm64", "manylinux_2_17_aarch64.manylinux2014_aarch64.musllinux_1_1_aarch64"),
    ("arcane-mcp-darwin-amd64", "macosx_13_0_x86_64"),
    ("arcane-mcp-darwin-arm64", "macosx_13_0_arm64"),
    ("arcane-mcp-windows-amd64.exe", "win_amd64"),
    ("arcane-mcp-windows-arm64.exe", "win_arm64"),
]

NOTICES = "THIRD_PARTY_NOTICES"
ZIP_DATE = (1980, 1, 1, 0, 0, 0)
UNIX = 3  # ZipInfo.create_system: the mode bits in external_attr are Unix ones

# FILE_HEADER opens each Python module the wheel carries, as make
# check-file-headers holds every source file of the tree (cmd/internal/fileheader):
# no gate reads the wheel, so test/release holds it to this script's own
# header. One line, since the gate reads each line of this script alone.
FILE_HEADER = "# Copyright (c) 2026 José M. Requena Plens\n# SPDX-License-Identifier: MIT\n\n"

INIT = FILE_HEADER + '''\
"""The arcane-mcp binary this wheel installed.

The binary is the `arcane-mcp` command itself (the wheel puts it on the
environment's scripts path); this module only adds `python -m arcane_mcp`
and find_binary() for programmatic use.
"""

import os
import subprocess
import sys
import sysconfig

__version__ = "{version}"

_BINARY = "arcane-mcp.exe" if os.name == "nt" else "arcane-mcp"


def find_binary():
    """Return the path of the installed arcane-mcp binary."""
    candidates = [
        sysconfig.get_path("scripts"),
        os.path.dirname(sys.executable),
    ]
    user = sysconfig.get_preferred_scheme("user") if hasattr(sysconfig, "get_preferred_scheme") else None
    if user:
        candidates.append(sysconfig.get_path("scripts", user))
    for directory in candidates:
        if directory:
            path = os.path.join(directory, _BINARY)
            if os.path.isfile(path):
                return path
    raise FileNotFoundError("the arcane-mcp binary is not installed next to " + sys.executable)


def main():
    """Run the binary with this process's arguments, stdio and environment."""
    path = find_binary()
    argv = [path] + sys.argv[1:]
    if os.name == "nt":
        try:
            raise SystemExit(subprocess.call(argv))
        except KeyboardInterrupt:
            raise SystemExit(130) from None
    os.execv(path, argv)
'''

MAIN = FILE_HEADER + '''\
from arcane_mcp import main

main()
'''

# The command named after the distribution, for `uvx jmrplens-arcane-mcp` and
# the registry's runtimeHint; it cannot collide with the binary, whose name
# is COMMAND.
ENTRY_POINTS = "[console_scripts]\n{} = {}:main\n".format(NAME, PACKAGE)


def fail(msg):
    sys.exit("build_pypi: " + msg)


def sha256_file(path):
    with open(path, "rb") as fh:
        return hashlib.sha256(fh.read()).hexdigest()


def read_checksums(directory):
    """Map each name in <directory>/checksums.txt to its SHA-256, or None
    when there is no such file."""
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


def metadata(version, readme):
    headers = [
        ("Metadata-Version", "2.4"),
        ("Name", NAME),
        ("Version", version),
        ("Summary", "MCP server for Arcane (Docker management): every Arcane capability as Model Context Protocol tools"),
        ("Author-email", "José M. Requena Plens <mail@jmrp.eu>"),
        ("License-Expression", "MIT"),
        ("License-File", "LICENSE"),
        ("License-File", NOTICES),
        ("Keywords", "mcp,model-context-protocol,arcane,docker,compose,mcp-server"),
        ("Project-URL", "Homepage, " + DOCS),
        ("Project-URL", "Documentation, " + DOCS),
        ("Project-URL", "Repository, " + REPO),
        ("Project-URL", "Changelog, " + REPO + "/releases"),
        ("Project-URL", "Issues, " + REPO + "/issues"),
        ("Project-URL", "Security, " + REPO + "/security/policy"),
        ("Classifier", "Development Status :: 4 - Beta"),
        ("Classifier", "Environment :: Console"),
        ("Classifier", "Intended Audience :: Developers"),
        ("Classifier", "Intended Audience :: System Administrators"),
        ("Classifier", "Operating System :: MacOS"),
        ("Classifier", "Operating System :: Microsoft :: Windows"),
        ("Classifier", "Operating System :: POSIX :: Linux"),
        ("Classifier", "Programming Language :: Go"),
        ("Classifier", "Topic :: System :: Systems Administration"),
        ("Requires-Python", ">=3.9"),
        ("Description-Content-Type", "text/markdown"),
    ]
    return "".join("{}: {}\n".format(k, v) for k, v in headers) + "\n" + readme


def wheel_file(tag):
    return (
        "Wheel-Version: 1.0\n"
        "Generator: arcane-mcp scripts/build_pypi.py\n"
        "Root-Is-Purelib: false\n"
        + "".join("Tag: py3-none-{}\n".format(t) for t in tag.split("."))
    )


def record_hash(data):
    return "sha256=" + base64.urlsafe_b64encode(hashlib.sha256(data).digest()).decode("ascii").rstrip("=")


def add(zf, records, arcname, data, executable=False):
    if isinstance(data, str):
        data = data.encode("utf-8")
    info = zipfile.ZipInfo(arcname, date_time=ZIP_DATE)
    info.create_system = UNIX
    # S_IFREG as well as the permission bits: pip sets the execute bit only
    # on an entry whose mode says regular file and executable.
    info.external_attr = (0o100755 if executable else 0o100644) << 16
    info.compress_type = zipfile.ZIP_DEFLATED
    zf.writestr(info, data, compresslevel=9)
    if records is not None:
        records.append("{},{},{}".format(arcname, record_hash(data), len(data)))


def build_wheel(out, version, asset, tag, binary, readme, licenses):
    name = "{}-{}-py3-none-{}.whl".format(DIST, version, tag)
    dist_info = "{}-{}.dist-info".format(DIST, version)
    scripts = "{}-{}.data/scripts".format(DIST, version)
    exe = COMMAND + (".exe" if asset.endswith(".exe") else "")
    records = []
    with zipfile.ZipFile(os.path.join(out, name), "w") as zf:
        add(zf, records, PACKAGE + "/__init__.py", INIT.format(version=version))
        add(zf, records, PACKAGE + "/__main__.py", MAIN)
        add(zf, records, scripts + "/" + exe, binary, executable=True)
        add(zf, records, dist_info + "/METADATA", metadata(version, readme))
        add(zf, records, dist_info + "/WHEEL", wheel_file(tag))
        add(zf, records, dist_info + "/entry_points.txt", ENTRY_POINTS)
        for license_name, text in licenses:
            add(zf, records, dist_info + "/licenses/" + license_name, text)
        record = dist_info + "/RECORD"
        records.append(record + ",,")
        add(zf, None, record, "\n".join(records) + "\n")
    return name


def main():
    parser = argparse.ArgumentParser(description="Build the arcane-mcp wheels from the release binaries.")
    parser.add_argument("--binaries", required=True, help="directory with the release assets and checksums.txt")
    parser.add_argument("--version", required=True, help="release version, X.Y.Z")
    parser.add_argument("--out", default=os.path.join(ROOT, "dist", "pypi"), help="output directory (emptied first)")
    parser.add_argument("--allow-unverified", action="store_true", help="build without checksums.txt (never in CI)")
    args = parser.parse_args()

    if not re.fullmatch(r"(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)", args.version):
        fail("--version must be X.Y.Z, got {!r}".format(args.version))
    with open(os.path.join(ROOT, "pypi", "README.md"), encoding="utf-8") as fh:
        readme = fh.read()
    if not re.search(r"(?m)^mcp-name: " + re.escape(MCP_NAME) + r"$", readme):
        fail("pypi/README.md lacks the line 'mcp-name: {}' the MCP Registry looks for".format(MCP_NAME))

    checksums = read_checksums(args.binaries)
    if checksums is None and not args.allow_unverified:
        fail("{} not found: refusing unverified binaries (--allow-unverified)".format(
            os.path.join(args.binaries, "checksums.txt")))
    with open(os.path.join(ROOT, "LICENSE"), "rb") as fh:
        licenses = [("LICENSE", fh.read())]
    with open(verified(args.binaries, NOTICES, checksums), "rb") as fh:
        licenses.append((NOTICES, fh.read()))

    binaries = []
    for asset, tag in PLATFORMS:
        with open(verified(args.binaries, asset, checksums), "rb") as fh:
            binaries.append((asset, tag, fh.read()))

    if os.path.isdir(args.out):
        shutil.rmtree(args.out)
    wheels_dir = os.path.join(args.out, "wheels")
    os.makedirs(wheels_dir)
    wheels = []
    for asset, tag, binary in binaries:
        name = build_wheel(wheels_dir, args.version, asset, tag, binary, readme, licenses)
        wheels.append({"file": name, "tag": tag, "asset": asset, "sha256": hashlib.sha256(binary).hexdigest()})
    with open(os.path.join(args.out, "manifest.json"), "w", encoding="utf-8") as fh:
        json.dump({"version": args.version, "verified": checksums is not None, "wheels": wheels}, fh, indent=2)
        fh.write("\n")
    print("PyPI wheels {} in {}:".format(args.version, wheels_dir))
    for w in wheels:
        print("  " + w["file"])


if __name__ == "__main__":
    main()
