#!/usr/bin/env python3
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

"""Read a release back from every place that serves it and hold what is
served to the release's signed checksums.txt.

    python3 scripts/verify_published.py <version> <checksums.txt> [options]

Run by release.yml's verify-published job after every channel has
published, in a job holding no write permission and no OIDC identity.
checksums.txt is the release's own, its cosign signature verified first (in
the workflow). The script downloads anonymously:

  - the GitHub release: every asset checksums.txt names, from the release's
    download URLs, each one hashed (and, with --mcpb-dir, each .mcpb bundle,
    which checksums.txt cannot name, compared with the build's copy), and the
    provenance asset arcane-mcp.intoto.jsonl, whose statements must name
    exactly those files with those digests (scripts/release_provenance.py;
    its signatures are verified by the workflow with gh attestation verify);
  - npm: the launcher @jmrp.io/arcane-mcp at this version (its
    optionalDependencies must pin the six platform packages to it) and the
    six platform packages, whose binary and THIRD_PARTY_NOTICES must be the
    signed ones; every one of the seven tarballs must be the file
    publish-npm validated (--npm-sha256), so a package.json with an added
    install script or a changed cli.js (the code npx runs) fails, and must
    match the dist.integrity (sha512) npm lists for it;
  - PyPI: the six wheels of jmrplens-arcane-mcp, the binary in each and its notices
    against checksums.txt, and each wheel file against the digests
    publish-pypi recorded after validating them (--wheels-sha256);
  - NuGet: the pointer jmrplens-arcane-mcp listed at this version, the six runtime
    packages' binaries against checksums.txt, and all seven packages, with
    nuget.org's repository signature (.signature.p7s) removed the way NuGet
    defines an unsigned package, against the digests publish-nuget recorded
    (--packages-sha256), which are what upload-nuget attested.

The container image is checked by the workflow itself (its digest, its
signature, and the same index on Docker Hub): its binary is built apart from
the release binaries, so checksums.txt has nothing to say about it.

Retries: a registry that has not finished publishing answers 404 (or, for
nuget.org, an index without the version), so downloads are retried, every
allowance a wall-clock deadline counted from the start of the run: GitHub,
npm and PyPI until --retry-budget seconds, NuGet until --nuget-deadline
(nuget.org validates each push for minutes while the others are read), and
no request at all after --hard-deadline, each request timing out after 60
seconds or the time left before it, whichever is shorter. A host that hangs
therefore ends in the problem list before the hard deadline (in release.yml
15, 40 and 45 minutes, inside the job's 50). --retry-budget 0 waits for
nothing (a run days later). A digest that does not match is never retried:
it is the finding this exists to make.

The base URLs (--release-url, --npm-url, --pypi-url, --nuget-url) default to
the real services; scripts/fake_registries.py serves the same paths from
local directories, which the tests and the release rehearsal use.

Standard library only. Exit 1 with every problem listed.
"""

import argparse
import base64
import hashlib
import io
import json
import os
import re
import struct
import sys
import tarfile
import time
import urllib.error
import urllib.parse
import urllib.request
import zipfile

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
sys.dont_write_bytecode = True  # leave no __pycache__ beside the scripts
import release_provenance  # noqa: E402 - the sibling script, standard library only

REPO = "jmrplens/arcane-mcp"
NPM_SCOPE = "@jmrp.io"
NAME = "arcane-mcp"  # the binary and the npm launcher (under NPM_SCOPE)
# PyPI and NuGet carry the owner prefix: arcane-mcp on PyPI is another
# project, and the NuGet ids follow (build_pypi.py's NAME, build_nuget.py's ID).
PYPI_NAME = "jmrplens-arcane-mcp"
NUGET_ID = "jmrplens-arcane-mcp"
NOTICES = "THIRD_PARTY_NOTICES"

# The six targets in each channel's vocabulary, against the release asset.
# The same tables live in scripts/build-npm.mjs, build_pypi.py and
# build_nuget.py; test/release holds them equal.
NPM_ASSETS = {
    "linux-x64": "arcane-mcp-linux-amd64",
    "linux-arm64": "arcane-mcp-linux-arm64",
    "darwin-x64": "arcane-mcp-darwin-amd64",
    "darwin-arm64": "arcane-mcp-darwin-arm64",
    "win32-x64": "arcane-mcp-windows-amd64.exe",
    "win32-arm64": "arcane-mcp-windows-arm64.exe",
}
WHEEL_ASSETS = {
    "manylinux_2_17_x86_64": "arcane-mcp-linux-amd64",
    "manylinux_2_17_aarch64": "arcane-mcp-linux-arm64",
    "macosx_13_0_x86_64": "arcane-mcp-darwin-amd64",
    "macosx_13_0_arm64": "arcane-mcp-darwin-arm64",
    "win_amd64": "arcane-mcp-windows-amd64.exe",
    "win_arm64": "arcane-mcp-windows-arm64.exe",
}
NUGET_ASSETS = {
    "linux-x64": "arcane-mcp-linux-amd64",
    "linux-arm64": "arcane-mcp-linux-arm64",
    "osx-x64": "arcane-mcp-darwin-amd64",
    "osx-arm64": "arcane-mcp-darwin-arm64",
    "win-x64": "arcane-mcp-windows-amd64.exe",
    "win-arm64": "arcane-mcp-windows-arm64.exe",
}

TIMEOUT = 60
RETRY_BUDGET = 900.0
RETRY_DELAY = 20.0
NUGET_DEADLINE = 2400.0
HARD_DEADLINE = 2700.0
BINARIES = (NAME, NAME + ".exe")


class FetchError(Exception):
    """A download that never succeeded, with the attempts it took to know."""

    def __init__(self, url, attempts, cause):
        detail = f"HTTP {cause.code}" if isinstance(cause, urllib.error.HTTPError) else str(getattr(cause, "reason", cause))
        super().__init__(f"{url}: {detail} (still failing after {attempts} attempt(s))")


class Budget:
    """An allowance of waiting between attempts that ends at an instant
    (seconds from when it is made); a wait is allowed only if it ends by then."""

    def __init__(self, seconds, delay, clock=time.monotonic, sleep=time.sleep):
        self.seconds, self.delay, self.waits = float(seconds), float(delay), 0
        self._clock, self._sleep = clock, sleep
        self.end = clock() + self.seconds

    def remaining(self):
        return max(0.0, self.end - self._clock())

    def wait(self):
        if self.delay <= 0 or self.remaining() < self.delay:
            return False
        self.waits += 1
        self._sleep(self.delay)
        return True


# hard is the instant after which no request is made (set by main); each
# request's timeout is the shorter of TIMEOUT and the time left before it.
hard = Budget(HARD_DEADLINE, 0)


def fetch(url, budget):
    """GET url, retrying any failure while budget allows (a 404 minutes after
    an upload is propagation lag)."""
    request = urllib.request.Request(url, headers={"User-Agent": "arcane-mcp-release-verify"})
    attempts = 0
    while True:
        attempts += 1
        left = hard.remaining()
        if left <= 0:
            raise FetchError(url, attempts, OSError("the run's hard deadline passed before this request"))
        try:
            with urllib.request.urlopen(request, timeout=min(TIMEOUT, left)) as response:  # noqa: S310 - configured hosts
                return response.read()
        except (urllib.error.URLError, OSError) as exc:
            if budget is None or not budget.wait():
                raise FetchError(url, attempts, exc) from exc
            print(f"  .. {url}: not served yet; retrying (attempt {attempts + 1})", flush=True)


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def read_sums(path):
    """`<sha256>  <name>` lines (sha256sum's format) as a name -> digest map."""
    sums = {}
    with open(path, encoding="utf-8") as fh:
        for line in fh:
            m = re.match(r"^([0-9a-fA-F]{64})\s+\*?(\S.*)$", line.strip())
            if m:
                sums[m.group(2)] = m.group(1).lower()
    return sums


class Verifier:
    def __init__(self, args, digests, budget, deadline):
        self.args, self.digests, self.budget, self.deadline = args, digests, budget, deadline
        self.problems = []
        self.checked = 0

    def problem(self, msg):
        self.problems.append(msg)

    def ok(self, msg):
        self.checked += 1
        print("  ok  " + msg)

    def compare(self, label, data, asset, where):
        want = self.digests.get(asset)
        if want is None:
            return self.problem(f"{label}: checksums.txt does not name {asset}")
        got = sha256(data)
        if got != want:
            self.problem(f"{label}: {where} carries sha256 {got}, but the signed checksums.txt says {asset} is {want}")
        else:
            self.ok(f"{label:<28} {asset}")

    # --- GitHub release -------------------------------------------------

    def release(self):
        base = self.args.release_url.rstrip("/")
        shipped = [(digest, name) for name, digest in self.digests.items()]
        for asset in sorted(self.digests):
            try:
                data = fetch(f"{base}/{asset}", self.budget)
            except FetchError as exc:
                self.problem(f"release {asset}: {exc}")
                continue
            self.compare("release", data, asset, f"{base}/{asset}")
        if self.args.mcpb_dir:
            for name in sorted(f for f in os.listdir(self.args.mcpb_dir) if f.endswith(".mcpb")):
                with open(os.path.join(self.args.mcpb_dir, name), "rb") as fh:
                    want = sha256(fh.read())
                try:
                    got = sha256(fetch(f"{base}/{name}", self.budget))
                except FetchError as exc:
                    self.problem(f"release {name}: {exc}")
                    continue
                if got != want:
                    self.problem(f"release {name}: served sha256 {got}, the build made {want}")
                else:
                    self.ok(f"{'release':<28} {name} (the build's bundle)")
                shipped.append((want, name))
        self.provenance(base, shipped)

    def provenance(self, base, shipped):
        """The release's provenance asset names exactly the files it ships."""
        try:
            named = release_provenance.named_subjects(fetch(f"{base}/{release_provenance.NAME}", self.budget).decode("utf-8"))
        except FetchError as exc:
            return self.problem(f"release {release_provenance.NAME}: {exc}")
        except ValueError as exc:  # release_provenance turns every malformed line into one
            return self.problem(f"release {release_provenance.NAME}: {exc}")
        if not self.args.mcpb_dir:
            named = [(d, n) for d, n in named if not n.endswith(".mcpb")]
        problems = release_provenance.subject_problems(named, shipped)
        for problem in problems:
            self.problem(f"release {release_provenance.NAME}: {problem}")
        if not problems:
            self.ok(f"{'release':<28} {release_provenance.NAME} names the {len(shipped)} files with their digests")

    # --- npm --------------------------------------------------------------

    def npm_meta(self, name):
        url = f"{self.args.npm_url.rstrip('/')}/{urllib.parse.quote(name, safe='@')}/{self.args.version}"
        return json.loads(fetch(url, self.budget))

    def npm_tarball(self, name, handoff):
        """Download one package's tarball, hold it to dist.integrity and to the
        digest publish-npm validated, and return its metadata and bytes."""
        meta = self.npm_meta(name)
        tarball = meta["dist"]["tarball"]
        blob = fetch(tarball, self.budget)
        integrity = meta["dist"].get("integrity", "")
        if integrity.startswith("sha512-"):
            got = "sha512-" + base64.b64encode(hashlib.sha512(blob).digest()).decode()
            if got != integrity:
                self.problem(f"npm {name}: {tarball} is {got}, npm lists {integrity}")
        else:
            self.problem(f"npm {name}: npm lists no sha512 integrity for {tarball}")
        if handoff is not None:
            filename = f"{name.lstrip('@').replace('/', '-')}-{self.args.version}.tgz"
            if handoff.get(filename) != sha256(blob):
                self.problem(f"npm {name}: {tarball} is sha256 {sha256(blob)}, publish-npm validated {handoff.get(filename)} ({filename})")
            else:
                self.ok(f"{'npm tarball':<28} {filename} (the validated file)")
        return meta, tarball, blob

    def npm(self):
        handoff = read_sums(self.args.npm_sha256) if self.args.npm_sha256 else None
        launcher = f"{NPM_SCOPE}/{NAME}"
        try:
            meta, _, _ = self.npm_tarball(launcher, handoff)
            pins = meta.get("optionalDependencies") or {}
            want = {f"{launcher}-{k}": self.args.version for k in NPM_ASSETS}
            if pins != want:
                self.problem(f"npm {launcher}: optionalDependencies {pins}, want the six platform packages at {self.args.version}")
            else:
                self.ok(f"npm {launcher:<24} pins the six platform packages")
        except (FetchError, ValueError, KeyError) as exc:
            self.problem(f"npm {launcher}: {exc}")
        for key, asset in NPM_ASSETS.items():
            name = f"{launcher}-{key}"
            try:
                _, tarball, blob = self.npm_tarball(name, handoff)
                binary = notices = None
                with tarfile.open(fileobj=io.BytesIO(blob), mode="r:gz") as tar:
                    for member in tar.getmembers():
                        if member.isfile() and member.name in ("package/" + b for b in BINARIES):
                            binary = tar.extractfile(member).read()
                        elif member.isfile() and member.name == "package/" + NOTICES:
                            notices = tar.extractfile(member).read()
            except (FetchError, ValueError, KeyError, tarfile.TarError) as exc:
                self.problem(f"npm {name}: {exc}")
                continue
            if binary is None:
                self.problem(f"npm {name}: {tarball} carries no {NAME} binary")
            else:
                self.compare(f"npm {key}", binary, asset, tarball)
            self.notices(f"npm {key}", notices, tarball)

    def notices(self, label, data, where):
        if data is None:
            return self.problem(f"{label}: {where} carries no {NOTICES}")
        self.compare(label + " notices", data, NOTICES, where)

    # --- PyPI -------------------------------------------------------------

    def pypi(self):
        handoff = read_sums(self.args.wheels_sha256) if self.args.wheels_sha256 else None
        url = f"{self.args.pypi_url.rstrip('/')}/{PYPI_NAME}/{self.args.version}/json"
        try:
            files = [u for u in json.loads(fetch(url, self.budget)).get("urls", []) if u.get("packagetype") == "bdist_wheel"]
        except (FetchError, ValueError) as exc:
            return self.problem(f"pypi: {exc}")
        seen = set()
        norm = PYPI_NAME.replace("-", "_")
        for entry in files:
            filename = entry.get("filename", "")
            asset = next((a for frag, a in WHEEL_ASSETS.items() if frag in filename), None)
            if asset is None:
                self.problem(f"pypi {filename}: no release target has this platform tag")
                continue
            seen.add(asset)
            try:
                blob = fetch(entry["url"], self.budget)
                with zipfile.ZipFile(io.BytesIO(blob)) as zf:
                    names = zf.namelist()
                    scripts = f"{norm}-{self.args.version}.data/scripts/"
                    binary = next((zf.read(n) for n in names if n.startswith(scripts) and os.path.basename(n) in BINARIES), None)
                    notices_name = f"{norm}-{self.args.version}.dist-info/licenses/{NOTICES}"
                    notices = zf.read(notices_name) if notices_name in names else None
            except (FetchError, KeyError, zipfile.BadZipFile) as exc:
                self.problem(f"pypi {filename}: {exc}")
                continue
            if binary is None:
                self.problem(f"pypi {filename}: carries no binary under {scripts}")
            else:
                self.compare(f"pypi {asset}", binary, asset, filename)
            self.notices(f"pypi {asset}", notices, filename)
            served = entry.get("digests", {}).get("sha256")
            if served and served != sha256(blob):
                self.problem(f"pypi {filename}: PyPI lists sha256 {served}, the downloaded file is {sha256(blob)}")
            if handoff is not None:
                if handoff.get(filename) != sha256(blob):
                    self.problem(f"pypi {filename}: sha256 {sha256(blob)}, publish-pypi validated {handoff.get(filename)}")
                else:
                    self.ok(f"{'pypi wheel':<28} {filename} (the validated file)")
        missing = sorted(set(WHEEL_ASSETS.values()) - seen)
        if missing:
            self.problem(f"pypi: no wheel for {', '.join(missing)}")

    # --- NuGet ------------------------------------------------------------

    def nuget_url(self, pkg_id):
        pid, ver = pkg_id.lower(), self.args.version.lower()
        return f"{self.args.nuget_url.rstrip('/')}/{pid}/{ver}/{pid}.{ver}.nupkg"

    def nuget_listed(self):
        url = f"{self.args.nuget_url.rstrip('/')}/{NUGET_ID}/index.json"
        attempts = 0
        while True:
            attempts += 1
            try:
                versions = [v.lower() for v in json.loads(fetch(url, self.deadline)).get("versions", [])]
            except (FetchError, ValueError) as exc:
                self.problem(f"nuget {NUGET_ID}: {exc}")
                return False
            if self.args.version.lower() in versions:
                self.ok(f"nuget {NUGET_ID:<22} lists {self.args.version}")
                return True
            if not self.deadline.wait():
                self.problem(f"nuget {NUGET_ID}: {self.args.version} is not listed (after {attempts} attempt(s))")
                return False
            print(f"  .. nuget {NUGET_ID}: {self.args.version} not listed yet; retrying (attempt {attempts + 1})", flush=True)

    def nuget(self):
        handoff = read_sums(self.args.packages_sha256) if self.args.packages_sha256 else None
        if not self.nuget_listed():
            return
        ids = [NUGET_ID] + [f"{NUGET_ID}.{rid}" for rid in NUGET_ASSETS]
        for pkg_id in ids:
            url = self.nuget_url(pkg_id)
            try:
                blob = fetch(url, self.deadline)
            except FetchError as exc:
                self.problem(f"nuget {pkg_id}: {exc}")
                continue
            rid = pkg_id[len(NUGET_ID) + 1:]
            if rid:
                try:
                    with zipfile.ZipFile(io.BytesIO(blob)) as zf:
                        binary = next((zf.read(n) for n in zf.namelist()
                                       if n.startswith(f"tools/any/{rid}/") and os.path.basename(n) in BINARIES), None)
                except zipfile.BadZipFile as exc:
                    self.problem(f"nuget {pkg_id}: {exc}")
                    continue
                if binary is None:
                    self.problem(f"nuget {pkg_id}: carries no binary under tools/any/{rid}/")
                else:
                    self.compare(f"nuget {rid}", binary, NUGET_ASSETS[rid], url)
            if handoff is not None:
                filename = f"{pkg_id}.{self.args.version}.nupkg"
                try:
                    got = sha256(unsigned(blob))
                except ValueError as exc:
                    self.problem(f"nuget {pkg_id}: cannot remove the repository signature: {exc}")
                    continue
                if handoff.get(filename) != got:
                    self.problem(f"nuget {pkg_id}: unsigned sha256 {got}, publish-nuget validated {handoff.get(filename)}")
                else:
                    self.ok(f"{'nuget package':<28} {filename} (the validated and attested file)")


def unsigned(blob):
    """A served package as it was before nuget.org signed it: NuGet appends a
    stored .signature.p7s entry after the last local entry and its directory
    record after the last record, and defines the unsigned package as what
    removing both gives back. A package without one is returned unchanged."""
    eocd = blob.rfind(b"PK\x05\x06")
    if eocd < 0 or eocd + 22 > len(blob):
        raise ValueError("no end-of-central-directory record")
    disk, cd_disk, n_disk, n_total, cd_size, cd_offset, comment_len = struct.unpack_from("<HHHHIIH", blob, eocd + 4)
    if eocd + 22 + comment_len != len(blob):
        raise ValueError("bytes follow the end-of-central-directory record")
    records, offset = [], cd_offset
    for _ in range(n_total):
        if blob[offset:offset + 4] != b"PK\x01\x02":
            raise ValueError(f"no central directory record at offset {offset}")
        name_len, extra_len, comment = struct.unpack_from("<HHH", blob, offset + 28)
        local = struct.unpack_from("<I", blob, offset + 42)[0]
        name = blob[offset + 46:offset + 46 + name_len].decode("utf-8", "replace")
        size = 46 + name_len + extra_len + comment
        records.append((name, offset, size, local))
        offset += size
    if offset != cd_offset + cd_size:
        raise ValueError("the central directory is not the size its end record says")
    signatures = [r for r in records if r[0] == ".signature.p7s"]
    if not signatures:
        return blob
    if len(signatures) > 1:
        raise ValueError("more than one .signature.p7s")
    _, at, size, local = signatures[0]
    if any(r[3] > local for r in records):
        raise ValueError(".signature.p7s is not the last local entry")
    directory = blob[cd_offset:at] + blob[at + size:cd_offset + cd_size]
    end = struct.pack("<4sHHHHIIH", b"PK\x05\x06", disk, cd_disk, n_disk - 1, n_total - 1, cd_size - size, local, comment_len)
    return blob[:local] + directory + end + blob[eocd + 22:]


def main(argv=None, clock=time.monotonic, sleep=time.sleep):
    p = argparse.ArgumentParser(description="Verify what every channel serves against the signed checksums.txt.")
    p.add_argument("version", help="X.Y.Z")
    p.add_argument("checksums", help="the release's checksums.txt, its signature verified")
    p.add_argument("--release-url", help="where the release's assets download from")
    p.add_argument("--npm-url", default="https://registry.npmjs.org")
    p.add_argument("--pypi-url", default="https://pypi.org/pypi")
    p.add_argument("--nuget-url", default="https://api.nuget.org/v3-flatcontainer")
    p.add_argument("--npm-sha256", metavar="FILE", help="publish-npm's digests of the tarballs it validated")
    p.add_argument("--wheels-sha256", metavar="FILE", help="publish-pypi's digests of the wheels it validated")
    p.add_argument("--packages-sha256", metavar="FILE", help="publish-nuget's digests of the packages it validated")
    p.add_argument("--mcpb-dir", metavar="DIR", help="the build's .mcpb bundles, to compare with the release's")
    for channel in ("release", "npm", "pypi", "nuget"):
        p.add_argument(f"--skip-{channel}", action="store_true", help=f"do not check {channel}")
    p.add_argument("--retry-budget", type=float, default=RETRY_BUDGET,
                   help="seconds from the start until which GitHub, npm and PyPI may be retried (0 disables every retry)")
    p.add_argument("--retry-delay", type=float, default=RETRY_DELAY, help="pause between attempts")
    p.add_argument("--nuget-deadline", type=float, default=NUGET_DEADLINE,
                   help="seconds from the start until which NuGet may be waited for (0 with --retry-budget 0)")
    p.add_argument("--hard-deadline", type=float, default=HARD_DEADLINE,
                   help="seconds from the start after which no request is made at all")
    args = p.parse_args(argv)
    if not re.fullmatch(r"\d+\.\d+\.\d+", args.version):
        sys.exit(f"verify_published: version must be X.Y.Z, got {args.version!r}")
    if args.release_url is None:
        args.release_url = f"https://github.com/{REPO}/releases/download/v{args.version}"
    global hard  # noqa: PLW0603 - one instant for the whole run
    hard = Budget(args.hard_deadline, 0, clock=clock, sleep=sleep)
    budget = Budget(args.retry_budget, args.retry_delay, clock=clock, sleep=sleep)
    deadline = Budget(args.nuget_deadline if args.retry_budget > 0 else 0, args.retry_delay, clock=clock, sleep=sleep)
    digests = read_sums(args.checksums)
    targets = set(NPM_ASSETS.values()) | {NOTICES}
    if not targets <= set(digests):
        sys.exit(f"verify_published: {args.checksums} lacks {sorted(targets - set(digests))}")
    print(f"Verifying arcane-mcp {args.version} against {len(digests)} entries of {args.checksums}")
    v = Verifier(args, digests, budget, deadline)
    for channel in ("release", "npm", "pypi", "nuget"):
        if getattr(args, "skip_" + channel):
            print(f"  ..  {channel}: skipped")
        else:
            getattr(v, channel)()
    if v.problems:
        print(f"\nFAILED ({len(v.problems)}):")
        for problem in v.problems:
            print("  x " + problem)
        print(f"\nWaits: {budget.waits} for GitHub, npm and PyPI; {deadline.waits} for NuGet "
              f"({int(hard.remaining())}s were left before the hard deadline). "
              "A download that never came back is a version not served yet or never published; "
              "a digest that differs is a wrong file, and waiting cannot fix it.")
        sys.exit(1)
    print(f"\nverify_published: {v.checked} checks passed; every channel serves what the release signed.")


if __name__ == "__main__":
    main()
