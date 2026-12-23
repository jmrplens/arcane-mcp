#!/usr/bin/env python3
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

"""Write and check arcane-mcp.intoto.jsonl, the release's SLSA build
provenance as a release asset (D29).

    python3 scripts/release_provenance.py write DIR [--bundle FILE ...]
    python3 scripts/release_provenance.py check DIR

DIR is a release-assets directory: checksums.txt, every file it names, and
the Claude Desktop extensions (*.mcpb), which checksums.txt cannot name.

write builds DIR/arcane-mcp.intoto.jsonl. At a tag, each --bundle is the
Sigstore bundle an actions/attest-build-provenance step wrote to its
bundle-path output (one JSON line each: the binaries' attestation, then the
extensions'), and the file is those lines, the JSON-lines form
`gh attestation verify --bundle` reads. Without --bundle (a rehearsal, which
mints nothing) it writes the statements the release would have signed: the
same subjects as bare in-toto statements with an empty predicate.

check holds the file to the release: every line is an in-toto v1 statement
of SLSA provenance v1 (bare, or the payload of a bundle's DSSE envelope), and
their subjects together are exactly the lines of checksums.txt plus the
SHA-256 of every .mcpb, with nothing missing and nothing over; then every
one of those files must be in DIR with that digest, so a checksums.txt with a
line added or changed, or a file that differs from it, fails. It does not
check signatures: at the tag the workflow runs `gh attestation verify
--bundle` on each file after this check.

Standard library only. Exit 1 with every problem listed.
"""

import argparse
import base64
import hashlib
import json
import os
import re
import sys

NAME = "arcane-mcp.intoto.jsonl"
STATEMENT = "https://in-toto.io/Statement/v1"
SLSA = "https://slsa.dev/provenance/v1"
SUM_LINE = re.compile(r"^([0-9a-f]{64})  (\S+)$")
# A release asset's name: one path segment of these characters, so a name in
# checksums.txt can never reach a file outside the directory being checked.
ASSET_NAME = re.compile(r"^[A-Za-z0-9._+-]+$")


def file_sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as fh:
        for chunk in iter(lambda: fh.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def read_checksums(directory):
    """checksums.txt as (sha256, name) pairs, in its order; a line that is
    not `<sha256>  <name>` is an error."""
    pairs = []
    with open(os.path.join(directory, "checksums.txt"), encoding="utf-8") as fh:
        for n, line in enumerate(fh, 1):
            line = line.rstrip("\n")
            if not line:
                continue
            m = SUM_LINE.match(line)
            if not m:
                raise ValueError(f"checksums.txt:{n}: not '<sha256>  <name>': {line!r}")
            name = m.group(2)
            if not ASSET_NAME.match(name) or name in (".", ".."):
                raise ValueError(f"checksums.txt:{n}: {name!r} is not a release asset name (letters, digits, '._+-', no path)")
            pairs.append((m.group(1), name))
    return pairs


def bundles(directory):
    """The .mcpb extensions in DIR as (sha256, name) pairs, sorted by name."""
    return [(file_sha256(os.path.join(directory, f)), f)
            for f in sorted(os.listdir(directory)) if f.endswith(".mcpb")]


def statement(pairs):
    return {
        "_type": STATEMENT,
        "subject": [{"name": name, "digest": {"sha256": digest}} for digest, name in pairs],
        "predicateType": SLSA,
        "predicate": {},
    }


def write(directory, bundle_files):
    out = os.path.join(directory, NAME)
    lines = []
    if bundle_files:
        for path in bundle_files:
            with open(path, encoding="utf-8") as fh:
                text = fh.read().strip()
            if not text or "\n" in text:
                raise ValueError(f"{path}: an attestation bundle is one line of JSON")
            json.loads(text)
            lines.append(text)
    else:
        lines = [json.dumps(statement(read_checksums(directory)), separators=(",", ":")),
                 json.dumps(statement(bundles(directory)), separators=(",", ":"))]
    with open(out, "w", encoding="utf-8") as fh:
        fh.write("\n".join(lines) + "\n")
    print(f"{NAME}: {len(lines)} {'signed bundles' if bundle_files else 'unsigned statements (rehearsal)'}")


def statement_of(line, n):
    """The in-toto statement a line carries: a bundle's DSSE payload or a
    bare statement. Anything else is a ValueError naming the line."""
    try:
        doc = json.loads(line)
        if isinstance(doc, dict) and "dsseEnvelope" in doc:
            doc = json.loads(base64.b64decode(doc["dsseEnvelope"]["payload"], validate=True))
    except (ValueError, TypeError, KeyError, AttributeError) as exc:
        raise ValueError(f"{NAME}:{n}: not JSON, or a bundle whose DSSE payload is not base64 JSON ({exc})") from None
    if not isinstance(doc, dict) or doc.get("_type") != STATEMENT or doc.get("predicateType") != SLSA:
        raise ValueError(f"{NAME}:{n}: not an in-toto v1 statement of SLSA provenance v1")
    return doc


def subject_of(s, n):
    """One subject as (sha256, name); a malformed one is a ValueError."""
    digest = s.get("digest") if isinstance(s, dict) else None
    sha = digest.get("sha256") if isinstance(digest, dict) else None
    name = s.get("name") if isinstance(s, dict) else None
    if not isinstance(sha, str) or not isinstance(name, str):
        raise ValueError(f"{NAME}:{n}: a subject is not {{name, digest: {{sha256}}}}: {json.dumps(s)[:200]}")
    return sha, name


def named_subjects(text):
    """Every subject of every line as (sha256, name) pairs."""
    named = []
    for n, line in enumerate(text.splitlines(), 1):
        if not line.strip():
            continue
        subjects = statement_of(line, n).get("subject")
        if not isinstance(subjects, list):
            raise ValueError(f"{NAME}:{n}: the statement's subject is not a list")
        named.extend(subject_of(s, n) for s in subjects)
    return named


def subject_problems(named, shipped):
    """What differs between the subjects a provenance names and the files a
    release ships, both as (sha256, name) pairs."""
    problems = []
    for digest, name in sorted(set(shipped) - set(named), key=lambda p: p[1]):
        problems.append(f"{name} ({digest}) ships but no statement names it with that digest")
    for digest, name in sorted(set(named) - set(shipped), key=lambda p: p[1]):
        problems.append(f"a statement names {name} ({digest}), which the release does not ship")
    if len(named) != len(set(named)):
        problems.append("a subject is named twice")
    return problems


def check(directory):
    try:
        shipped = read_checksums(directory) + bundles(directory)
        with open(os.path.join(directory, NAME), encoding="utf-8") as fh:
            named = named_subjects(fh.read())
    except (OSError, ValueError, KeyError) as exc:
        return [str(exc)]
    problems = subject_problems(named, shipped)
    for digest, name in shipped:
        path = os.path.join(directory, name)
        if not os.path.isfile(path):
            problems.append(f"{name} is named but not in {directory}")
        elif file_sha256(path) != digest:
            problems.append(f"{name} in {directory} is not the file its digest names ({digest})")
    if not problems:
        print(f"{NAME}: its statements name the {len(shipped)} files the release ships, each found with its digest")
    return problems


def main(argv=None):
    p = argparse.ArgumentParser(description="Write and check the release's provenance asset.")
    sub = p.add_subparsers(dest="cmd", required=True)
    w = sub.add_parser("write")
    w.add_argument("dir")
    w.add_argument("--bundle", action="append", default=[], help="an attestation's bundle-path (one per attest step)")
    c = sub.add_parser("check")
    c.add_argument("dir")
    args = p.parse_args(argv)
    if args.cmd == "write":
        try:
            write(args.dir, args.bundle)
        except (OSError, ValueError) as exc:
            sys.exit(f"release_provenance: {exc}")
        return
    problems = check(args.dir)
    if problems:
        print(f"release_provenance: {NAME} does not match the release:", file=sys.stderr)
        for problem in problems:
            print("  x " + problem, file=sys.stderr)
        sys.exit(1)


if __name__ == "__main__":
    main()
