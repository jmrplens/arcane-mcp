#!/usr/bin/env python3
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

"""Validate the PyPI distribution build_pypi.py assembled, offline, before
anything reaches PyPI (a file name PyPI has seen can never be uploaded
again, even after a deletion).

    python3 scripts/validate_pypi.py <out-dir> [--version <x.y.z>] [--binaries <dir>] [--smoke]

Checks:
  - <out-dir>/manifest.json is build_pypi.py's, for --version, built from
    binaries held to checksums.txt; <out-dir>/wheels holds the six wheels
    of that version (one per release target) and nothing else;
  - each wheel holds exactly the expected entries, all regular files with
    fixed modes (the binary 0755) and the fixed timestamp, and a RECORD
    whose hashes and sizes are the entries';
  - WHEEL is platlib and lists the file name's tags; METADATA is core
    metadata 2.4 with License-Expression MIT, no legacy License field or
    License :: classifier, LICENSE and THIRD_PARTY_NOTICES as License-File
    and under .dist-info/licenses/ (the repository's LICENSE and the
    release's notices), the issue tracker and security policy URLs, and
    pypi/README.md as the description, mcp-name line included;
  - the binary in each wheel is the one build_pypi.py recorded (and the
    release asset in --binaries, when given), of the format and CPU its tag
    names; a Linux binary is static (no PT_INTERP, no PT_DYNAMIC), which is
    what lets one wheel claim manylinux and musllinux; a macOS binary's
    minimum system (LC_BUILD_VERSION) is the one its tag claims;
  - with --binaries, a second build from the same assets gives
    byte-identical wheels;
  - `twine check --strict` passes, when twine is importable here (the
    upload action runs its own);
  - --smoke installs the host's wheel into a fresh virtual environment with
    `pip --no-index` and checks the installed command is the release binary
    byte for byte, then runs `arcane-mcp --version`, the console script
    `jmrplens-arcane-mcp --version`, `python -m arcane_mcp --version`, and an
    MCP initialize and tools/list over stdio through each of the first two,
    with a dummy Arcane URL and key;
    when uv is on PATH, also `uvx --offline --from <wheel> arcane-mcp
    --version` and the same with jmrplens-arcane-mcp (the two documented ways
    to run it).
Exit 1 with every problem listed. Standard library only.
"""

import argparse
import base64
import email.parser
import hashlib
import importlib.util
import json
import os
import platform
import shutil
import stat
import struct
import subprocess
import sys
import tempfile
import threading
import venv
import zipfile

sys.dont_write_bytecode = True  # no __pycache__ beside the scripts
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import build_pypi  # noqa: E402  (the platform list and names live there)

NAME = build_pypi.NAME
DIST = build_pypi.DIST
COMMAND = build_pypi.COMMAND
ROOT = build_pypi.ROOT
MCP_NAME = build_pypi.MCP_NAME
NOTICES = build_pypi.NOTICES

problems = []


def problem(msg):
    problems.append(msg)


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def read(path, mode="rb"):
    # Text is UTF-8 whatever the platform (Windows would read cp1252).
    with open(path, mode, encoding=None if "b" in mode else "utf-8") as fh:
        return fh.read()


# --- binary formats -------------------------------------------------------

ELF_MACHINES = {"x86_64": 0x3E, "aarch64": 0xB7}
MACHO_CPUS = {"x86_64": 0x01000007, "arm64": 0x0100000C}
PE_MACHINES = {"win_amd64": 0x8664, "win_arm64": 0xAA64}
PT_DYNAMIC, PT_INTERP = 2, 3
LC_VERSION_MIN_MACOSX, LC_BUILD_VERSION = 0x24, 0x32


def check_elf(label, tag, data):
    if data[:4] != b"\x7fELF" or data[4] != 2 or data[5] != 1:
        return problem("{}: not a little-endian 64-bit ELF binary".format(label))
    arch = "aarch64" if "aarch64" in tag else "x86_64"
    machine = struct.unpack_from("<H", data, 18)[0]
    if machine != ELF_MACHINES[arch]:
        problem("{}: ELF machine 0x{:x}, the tag {} wants 0x{:x}".format(label, machine, tag, ELF_MACHINES[arch]))
    phoff = struct.unpack_from("<Q", data, 32)[0]
    phentsize, phnum = struct.unpack_from("<HH", data, 54)
    for i in range(phnum):
        off = phoff + i * phentsize
        if off + 4 > len(data):
            return problem("{}: truncated program headers".format(label))
        ptype = struct.unpack_from("<I", data, off)[0]
        if ptype in (PT_INTERP, PT_DYNAMIC):
            return problem("{}: dynamically linked ({}), but its wheel claims manylinux and musllinux; "
                           "only a static binary runs on both".format(label, "PT_INTERP" if ptype == PT_INTERP else "PT_DYNAMIC"))


def macos_min(data):
    """The minimum macOS a 64-bit Mach-O binary declares, as (major, minor)."""
    ncmds = struct.unpack_from("<I", data, 16)[0]
    off = 32
    for _ in range(ncmds):
        cmd, size = struct.unpack_from("<II", data, off)
        if cmd == LC_BUILD_VERSION:
            minos = struct.unpack_from("<I", data, off + 12)[0]
            return (minos >> 16, (minos >> 8) & 0xFF)
        if cmd == LC_VERSION_MIN_MACOSX:
            minos = struct.unpack_from("<I", data, off + 8)[0]
            return (minos >> 16, (minos >> 8) & 0xFF)
        if size == 0:
            break
        off += size
    return None


def check_macho(label, tag, data):
    if data[:4] != b"\xcf\xfa\xed\xfe":
        return problem("{}: not a 64-bit Mach-O binary".format(label))
    _, major, minor, arch = tag.split("_", 3)
    cpu = struct.unpack_from("<I", data, 4)[0]
    if cpu != MACHO_CPUS[arch]:
        problem("{}: Mach-O CPU 0x{:x}, the tag {} wants 0x{:x}".format(label, cpu, tag, MACHO_CPUS[arch]))
    found = macos_min(data)
    if found != (int(major), int(minor)):
        problem("{}: the binary declares macOS {} as its minimum, the tag {} claims {}.{}; "
                "update build_pypi.py's PLATFORMS".format(label, found, tag, major, minor))


def check_pe(label, tag, data):
    if data[:2] != b"MZ":
        return problem("{}: not a PE binary".format(label))
    off = struct.unpack_from("<I", data, 0x3C)[0]
    if data[off:off + 4] != b"PE\0\0":
        return problem("{}: MZ without a PE header".format(label))
    machine = struct.unpack_from("<H", data, off + 4)[0]
    if machine != PE_MACHINES[tag]:
        problem("{}: PE machine 0x{:x}, the tag {} wants 0x{:x}".format(label, machine, tag, PE_MACHINES[tag]))


def check_binary(label, tag, data):
    try:
        if tag.startswith("manylinux"):
            check_elf(label, tag, data)
        elif tag.startswith("macosx"):
            check_macho(label, tag, data)
        else:
            check_pe(label, tag, data)
    except (struct.error, IndexError):
        problem("{}: the binary is truncated".format(label))


# --- the wheel ------------------------------------------------------------

def record_hash(data):
    return "sha256=" + base64.urlsafe_b64encode(hashlib.sha256(data).digest()).decode("ascii").rstrip("=")


def check_wheel(path, version, entry, binaries):
    label = os.path.basename(path)
    tag = entry["tag"]
    dist_info = "{}-{}.dist-info".format(DIST, version)
    exe = COMMAND + (".exe" if tag.startswith("win") else "")
    script = "{}-{}.data/scripts/{}".format(DIST, version, exe)
    expected = [
        "arcane_mcp/__init__.py",
        "arcane_mcp/__main__.py",
        script,
        dist_info + "/METADATA",
        dist_info + "/WHEEL",
        dist_info + "/entry_points.txt",
        dist_info + "/licenses/LICENSE",
        dist_info + "/licenses/" + NOTICES,
        dist_info + "/RECORD",
    ]
    with zipfile.ZipFile(path) as zf:
        infos = zf.infolist()
        names = [i.filename for i in infos]
        if names != expected:
            problem("{}: entries {}, expected {}".format(label, names, expected))
        for info in infos:
            mode = info.external_attr >> 16
            want = 0o100755 if info.filename == script else 0o100644
            if mode != want or info.date_time != build_pypi.ZIP_DATE:
                problem("{}: {} has mode {:o} and time {}, expected {:o} and {}".format(
                    label, info.filename, mode, info.date_time, want, build_pypi.ZIP_DATE))
        data = {n: zf.read(n) for n in names}

    record = data.get(dist_info + "/RECORD", b"").decode("utf-8")
    rows = {}
    for line in record.splitlines():
        arc, digest, size = line.rsplit(",", 2)
        rows[arc] = (digest, size)
    if sorted(rows) != sorted(names):
        problem("{}: RECORD lists {}, the wheel holds {}".format(label, sorted(rows), sorted(names)))
    for arc in names:
        if arc.endswith("/RECORD"):
            if rows.get(arc) != ("", ""):
                problem("{}: RECORD names itself with a hash".format(label))
            continue
        if rows.get(arc) != (record_hash(data[arc]), str(len(data[arc]))):
            problem("{}: RECORD disagrees with {}".format(label, arc))

    wheel = email.parser.HeaderParser().parsestr(data.get(dist_info + "/WHEEL", b"").decode("utf-8"))
    if wheel.get("Root-Is-Purelib") != "false" or wheel.get("Wheel-Version") != "1.0":
        problem("{}: WHEEL must be version 1.0 and platlib".format(label))
    want_tags = ["py3-none-" + t for t in tag.split(".")]
    if (wheel.get_all("Tag") or []) != want_tags:
        problem("{}: WHEEL tags {}, the file name says {}".format(label, wheel.get_all("Tag"), want_tags))

    check_metadata(label, version, data.get(dist_info + "/METADATA", b"").decode("utf-8"))

    # One console script, named after the distribution (what `uvx <name>`
    # and the registry's runtimeHint run): never one named like the binary,
    # which it would replace on the scripts path.
    want_entry_points = "[console_scripts]\n{} = arcane_mcp:main\n".format(NAME)
    if data.get(dist_info + "/entry_points.txt", b"").decode("utf-8") != want_entry_points:
        problem("{}: entry_points.txt is {!r}, expected {!r}".format(
            label, data.get(dist_info + "/entry_points.txt", b"").decode("utf-8"), want_entry_points))

    if data.get(dist_info + "/licenses/LICENSE") != read(os.path.join(ROOT, "LICENSE")):
        problem("{}: licenses/LICENSE is not the repository's LICENSE".format(label))
    notices = os.path.join(binaries, NOTICES) if binaries else os.path.join(ROOT, NOTICES)
    if data.get(dist_info + "/licenses/" + NOTICES) != read(notices):
        problem("{}: licenses/{} is not {}".format(label, NOTICES, notices))

    init = data.get("arcane_mcp/__init__.py", b"").decode("utf-8")
    if '__version__ = "{}"'.format(version) not in init:
        problem("{}: arcane_mcp.__version__ is not {}".format(label, version))

    binary = data.get(script)
    if binary is None:
        return
    if sha256(binary) != entry["sha256"]:
        problem("{}: the binary is sha256 {}, build_pypi.py recorded {}".format(label, sha256(binary), entry["sha256"]))
    if binaries and sha256(binary) != sha256(read(os.path.join(binaries, entry["asset"]))):
        problem("{}: the binary is not the release asset {}".format(label, entry["asset"]))
    check_binary(label, tag, binary)


def check_metadata(label, version, text):
    headers = email.parser.HeaderParser().parsestr(text)
    want = {
        "Metadata-Version": "2.4",
        "Name": NAME,
        "Version": version,
        "License-Expression": "MIT",
        "Description-Content-Type": "text/markdown",
        "Requires-Python": ">=3.9",
    }
    for key, value in want.items():
        if headers.get(key) != value:
            problem("{}: METADATA {} is {!r}, expected {!r}".format(label, key, headers.get(key), value))
    if headers.get("License") is not None:
        problem("{}: METADATA has the legacy License field, which PyPI refuses beside License-Expression".format(label))
    for classifier in headers.get_all("Classifier") or []:
        if classifier.startswith("License ::"):
            problem("{}: METADATA has the classifier {!r} beside License-Expression".format(label, classifier))
    if (headers.get_all("License-File") or []) != ["LICENSE", NOTICES]:
        problem("{}: License-File {}, expected LICENSE and {}".format(label, headers.get_all("License-File"), NOTICES))
    urls = {}
    for value in headers.get_all("Project-URL") or []:
        key, _, url = value.partition(",")
        urls[key.strip()] = url.strip()
    for key, url in (("Issues", build_pypi.REPO + "/issues"), ("Security", build_pypi.REPO + "/security/policy"),
                     ("Repository", build_pypi.REPO)):
        if urls.get(key) != url:
            problem("{}: Project-URL {} is {!r}, expected {!r}".format(label, key, urls.get(key), url))
    _, _, description = text.partition("\n\n")
    readme = read(os.path.join(ROOT, "pypi", "README.md"), "r")
    if description != readme:
        problem("{}: the description is not pypi/README.md".format(label))
    if "\nmcp-name: {}\n".format(MCP_NAME) not in description:
        problem("{}: the description lacks the line 'mcp-name: {}'".format(label, MCP_NAME))


def check_reproducible(out, version, binaries, files):
    second = tempfile.mkdtemp(prefix="arcane-mcp-pypi-")
    try:
        result = subprocess.run(
            [sys.executable, os.path.join(ROOT, "scripts", "build_pypi.py"), "--binaries", binaries,
             "--version", version, "--out", second],
            capture_output=True, text=True, check=False)
        if result.returncode != 0:
            return problem("a second build failed: " + result.stderr.strip())
        for name in files:
            if read(os.path.join(out, "wheels", name)) != read(os.path.join(second, "wheels", name)):
                problem("{}: a second build from the same binaries differs".format(name))
    finally:
        shutil.rmtree(second, ignore_errors=True)


def twine_check(paths):
    if importlib.util.find_spec("twine") is None:
        print("  twine is not installed here: twine check skipped (the upload action runs its own)")
        return
    result = subprocess.run([sys.executable, "-m", "twine", "check", "--strict"] + paths,
                            capture_output=True, text=True, check=False)
    if result.returncode != 0:
        problem("twine check --strict: " + (result.stdout + result.stderr).strip())
    else:
        print("  twine check --strict: passed")


# --- smoke test -----------------------------------------------------------

def host_tag():
    machine = platform.machine().lower()
    arm = machine in ("arm64", "aarch64")
    if not arm and machine not in ("x86_64", "amd64"):
        return None
    for asset, tag in build_pypi.PLATFORMS:
        goos = {"Linux": "linux", "Darwin": "darwin", "Windows": "windows"}.get(platform.system())
        if goos and asset.startswith("arcane-mcp-{}-{}".format(goos, "arm64" if arm else "amd64")):
            return tag
    return None


def exchange(command, env):
    """Run command over stdio, send initialize and tools/list, and return
    the answers by id (stdin is closed once both have arrived: the server
    ends the session at end of input)."""
    proc = subprocess.Popen(command, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                            stderr=subprocess.DEVNULL, env=env)
    answers = {}

    def reader():
        for line in proc.stdout:
            try:
                msg = json.loads(line)
            except ValueError:
                continue
            if "id" in msg:
                answers[msg["id"]] = msg
            if 1 in answers and 2 in answers:
                proc.stdin.close()

    thread = threading.Thread(target=reader, daemon=True)
    thread.start()
    for msg in (
        {"jsonrpc": "2.0", "id": 1, "method": "initialize",
         "params": {"protocolVersion": "2025-06-18", "capabilities": {},
                    "clientInfo": {"name": "validate-pypi", "version": "0"}}},
        {"jsonrpc": "2.0", "method": "notifications/initialized"},
        {"jsonrpc": "2.0", "id": 2, "method": "tools/list"},
    ):
        proc.stdin.write((json.dumps(msg) + "\n").encode("utf-8"))
    proc.stdin.flush()
    thread.join(20)
    if thread.is_alive():
        proc.kill()
        problem("no answer to initialize and tools/list within 20s")
    proc.wait(10)
    return answers


def smoke(out, version, entries):
    tag = host_tag()
    if tag is None:
        print("  smoke test skipped: no wheel for {} {}".format(platform.system(), platform.machine()))
        return
    entry = next(e for e in entries if e["tag"] == tag)
    wheel = os.path.join(out, "wheels", entry["file"])
    tmp = tempfile.mkdtemp(prefix="arcane-mcp-pypi-smoke-")
    try:
        env_dir = os.path.join(tmp, "venv")
        venv.create(env_dir, with_pip=True)
        bindir = os.path.join(env_dir, "Scripts" if os.name == "nt" else "bin")
        python = os.path.join(bindir, "python")
        subprocess.run([python, "-m", "pip", "install", "--quiet", "--no-index", "--no-deps",
                        "--disable-pip-version-check", wheel], check=True)
        suffix = ".exe" if os.name == "nt" else ""
        command = os.path.join(bindir, COMMAND + suffix)
        if not os.path.isfile(command):
            return problem("pip installed no {} command".format(COMMAND))
        if os.name != "nt" and not os.stat(command).st_mode & stat.S_IXUSR:
            problem("pip installed {} without the execute bit".format(command))
        if sha256(read(command)) != entry["sha256"]:
            problem("the installed {} is not the release binary".format(COMMAND))
        launcher = os.path.join(bindir, NAME + suffix)
        if not os.path.isfile(launcher):
            return problem("pip installed no {} command".format(NAME))
        want = "{} {} (".format(COMMAND, version)
        for label, argv in (("{} --version".format(COMMAND), [command, "--version"]),
                            ("{} --version".format(NAME), [launcher, "--version"]),
                            ("python -m arcane_mcp --version", [python, "-m", "arcane_mcp", "--version"])):
            printed = subprocess.run(argv, capture_output=True, text=True, check=False).stdout.strip()
            if not printed.startswith(want):
                problem("{} printed {!r}".format(label, printed))
            else:
                print("  {}: {}".format(label, printed))
        env = dict(os.environ, ARCANE_URL="http://arcane.invalid:3552", ARCANE_API_KEY="pypi-smoke-test")
        # A client may start either: the launcher has to hand stdin and stdout
        # on to the binary, which --version alone does not show.
        for label, argv in ((COMMAND, [command]), (NAME, [launcher])):
            check_session(label, exchange(argv, env), version)
        uvx(wheel, want, tmp)
    finally:
        shutil.rmtree(tmp, ignore_errors=True)


def check_session(label, answers, version):
    info = answers.get(1, {}).get("result", {}).get("serverInfo", {})
    tools = sorted(t.get("name") for t in answers.get(2, {}).get("result", {}).get("tools", []))
    if info.get("name") != COMMAND or info.get("version") != version:
        problem("{}: initialize answered serverInfo {}".format(label, info))
    elif tools != ["arcane_execute_action", "arcane_find_action"]:
        problem("{}: tools/list answered {}".format(label, tools))
    else:
        print("  {}: initialize and tools/list from the venv: {} {}, {} tools".format(
            label, info["name"], info["version"], len(tools)))


def uvx(wheel, want, tmp):
    uv = shutil.which("uv")
    if uv is None:
        print("  uv is not on PATH: uvx check skipped")
        return
    env = dict(os.environ, UV_CACHE_DIR=os.path.join(tmp, "uv-cache"), UV_TOOL_DIR=os.path.join(tmp, "uv-tools"),
               UV_PYTHON_DOWNLOADS="never", UV_NO_CONFIG="1")
    # The binary by its own name (what the docs show), then the console
    # script named after the distribution (what `uvx jmrplens-arcane-mcp` and
    # the registry's runtimeHint run).
    for command in (COMMAND, NAME):
        result = subprocess.run([uv, "tool", "run", "--offline", "--from", wheel, command, "--version"],
                                capture_output=True, text=True, env=env, check=False)
        printed = result.stdout.strip()
        if not printed.startswith(want):
            problem("uvx --from <wheel> {} --version printed {!r} ({})".format(command, printed, result.stderr.strip()))
        else:
            print("  uvx --offline --from <wheel> {} --version: {}".format(command, printed))


def main():
    parser = argparse.ArgumentParser(description="Validate the arcane-mcp wheels offline.")
    parser.add_argument("out", help="build_pypi.py's output directory")
    parser.add_argument("--version", help="the expected version")
    parser.add_argument("--binaries", help="the release assets the wheels were built from")
    parser.add_argument("--smoke", action="store_true", help="install the host's wheel into a venv and run it")
    args = parser.parse_args()

    manifest = json.loads(read(os.path.join(args.out, "manifest.json"), "r"))
    version = manifest.get("version")
    if args.version and args.version != version:
        problem("the wheels are {}, expected {}".format(version, args.version))
    if manifest.get("verified") is not True:
        problem("the wheels were built from binaries not held to checksums.txt (--allow-unverified)")
    entries = manifest.get("wheels", [])
    expected = ["{}-{}-py3-none-{}.whl".format(DIST, version, tag) for _, tag in build_pypi.PLATFORMS]
    if [e.get("file") for e in entries] != expected or [e.get("asset") for e in entries] != [a for a, _ in build_pypi.PLATFORMS]:
        problem("manifest lists {}, expected {}".format([e.get("file") for e in entries], expected))
    present = sorted(os.listdir(os.path.join(args.out, "wheels")))
    if present != sorted(expected):
        problem("wheels/ holds {}, expected exactly {}".format(present, sorted(expected)))

    print("PyPI wheels {}:".format(version))
    for entry in entries:
        path = os.path.join(args.out, "wheels", entry["file"])
        if os.path.isfile(path):
            check_wheel(path, version, entry, args.binaries)
            print("  {}  {} bytes".format(entry["file"], os.path.getsize(path)))
    if args.binaries and not problems:
        check_reproducible(args.out, version, args.binaries, [e["file"] for e in entries])
        if not problems:
            print("  a second build from the same binaries is byte-identical")
    if not problems:
        twine_check([os.path.join(args.out, "wheels", e["file"]) for e in entries])
    if args.smoke and not problems:
        smoke(args.out, version, entries)
    if problems:
        for p in problems:
            sys.stderr.write("validate_pypi: {}\n".format(p))
        sys.exit(1)
    print("validate_pypi: ok")


if __name__ == "__main__":
    main()
