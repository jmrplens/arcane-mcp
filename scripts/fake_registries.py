#!/usr/bin/env python3
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

"""Serve local directories the way GitHub releases, npm, PyPI and nuget.org
serve a release, for scripts/verify_published.py: its tests, and the release
rehearsal, which has built every package but published none.

    python3 scripts/fake_registries.py [--release DIR] [--npm DIR] [--pypi DIR] [--nuget DIR] [--sign-nuget]

Paths (BASE is printed on the first line of stdout, then it serves until
killed):

  BASE/release/<asset>                          a file of --release
  BASE/npm/<name>/<version>                     npm's version document, built from the
                                                package.json inside each .tgz of --npm, with
                                                its dist.integrity (sha512)
  BASE/npm-tarballs/<file>.tgz                  the tarball
  BASE/pypi/<name>/<version>/json               PyPI's JSON API for the wheels of --pypi
  BASE/pypi-files/<file>.whl                    the wheel
  BASE/nuget/<id>/index.json                    the flat container's version list
  BASE/nuget/<id>/<version>/<id>.<version>.nupkg  the package

--sign-nuget appends a stored .signature.p7s entry to every package it
serves, as nuget.org's repository signature does, so the verifier's removal
of it is exercised. Standard library only; it binds 127.0.0.1 only.
"""

import argparse
import base64
import hashlib
import http.server
import io
import json
import os
import re
import sys
import tarfile
import threading
import urllib.parse
import zipfile


def sign(blob):
    """Append a stored .signature.p7s entry, last, as nuget.org does."""
    out = io.BytesIO(blob)
    with zipfile.ZipFile(out, "a") as zf:
        info = zipfile.ZipInfo(".signature.p7s", date_time=(2026, 1, 1, 0, 0, 0))
        info.compress_type = zipfile.ZIP_STORED
        zf.writestr(info, b"fake repository signature")
    return out.getvalue()


class Registries:
    def __init__(self, release=None, npm=None, pypi=None, nuget=None, sign_nuget=False):
        self.release, self.pypi, self.nuget, self.sign_nuget = release, pypi, nuget, sign_nuget
        self.npm = {}  # (name, version) -> (file, package.json)
        self.npm_dir = npm
        if npm:
            for f in sorted(os.listdir(npm)):
                if f.endswith(".tgz"):
                    with tarfile.open(os.path.join(npm, f), "r:gz") as tar:
                        pkg = json.load(tar.extractfile("package/package.json"))
                    self.npm[(pkg["name"], pkg["version"])] = (f, pkg)

    def route(self, base, path):
        """Return (status, body) for a request path."""
        parts = [urllib.parse.unquote(p) for p in path.strip("/").split("/")]
        if parts[0] == "release" and self.release and len(parts) == 2:
            return self.file(self.release, parts[1])
        if parts[0] == "npm" and len(parts) == 3:
            entry = self.npm.get((parts[1], parts[2]))
            if entry is None:
                return 404, b"not found"
            f, pkg = entry
            with open(os.path.join(self.npm_dir, f), "rb") as fh:
                integrity = "sha512-" + base64.b64encode(hashlib.sha512(fh.read()).digest()).decode()
            doc = dict(pkg, dist={"tarball": f"{base}/npm-tarballs/{urllib.parse.quote(f)}", "integrity": integrity})
            return 200, json.dumps(doc).encode()
        if parts[0] == "npm-tarballs" and self.npm_dir and len(parts) == 2:
            return self.file(self.npm_dir, parts[1])
        if parts[0] == "pypi" and self.pypi and len(parts) == 4 and parts[3] == "json":
            norm = parts[1].replace("-", "_")
            urls = []
            for f in sorted(os.listdir(self.pypi)):
                if f.startswith(f"{norm}-{parts[2]}-") and f.endswith(".whl"):
                    with open(os.path.join(self.pypi, f), "rb") as fh:
                        digest = hashlib.sha256(fh.read()).hexdigest()
                    urls.append({"filename": f, "packagetype": "bdist_wheel", "url": f"{base}/pypi-files/{f}",
                                 "digests": {"sha256": digest}})
            if not urls:
                return 404, b"not found"
            return 200, json.dumps({"urls": urls}).encode()
        if parts[0] == "pypi-files" and self.pypi and len(parts) == 2:
            return self.file(self.pypi, parts[1])
        if parts[0] == "nuget" and self.nuget:
            return self.nuget_route(parts[1:])
        return 404, b"not found"

    def nuget_route(self, parts):
        packages = {}
        for f in os.listdir(self.nuget):
            m = re.match(r"^(.+?)\.(\d+\.\d+\.\d+)\.nupkg$", f)
            if m:
                packages.setdefault(m.group(1).lower(), {})[m.group(2)] = f
        if len(parts) == 2 and parts[1] == "index.json" and parts[0] in packages:
            return 200, json.dumps({"versions": sorted(packages[parts[0]])}).encode()
        if len(parts) == 3:
            f = packages.get(parts[0], {}).get(parts[1])
            if f and parts[2] == f"{parts[0]}.{parts[1]}.nupkg":
                status, body = self.file(self.nuget, f)
                return status, sign(body) if self.sign_nuget and status == 200 else body
        return 404, b"not found"

    @staticmethod
    def file(directory, name):
        path = os.path.join(directory, name)
        if os.path.basename(name) != name or not os.path.isfile(path):
            return 404, b"not found"
        with open(path, "rb") as fh:
            return 200, fh.read()


def serve(registries, port=0):
    """Start the server on 127.0.0.1 in a thread; return it and its base URL."""
    holder = {}

    class Handler(http.server.BaseHTTPRequestHandler):
        def do_GET(self):  # noqa: N802 - the handler's API
            status, body = registries.route(holder["base"], urllib.parse.urlsplit(self.path).path)
            self.send_response(status)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def log_message(self, *args):
            pass

    server = http.server.ThreadingHTTPServer(("127.0.0.1", port), Handler)
    holder["base"] = f"http://127.0.0.1:{server.server_address[1]}"
    threading.Thread(target=server.serve_forever, daemon=True).start()
    return server, holder["base"]


def main():
    p = argparse.ArgumentParser(description="Serve local release artefacts as the real registries do.")
    for name in ("release", "npm", "pypi", "nuget"):
        p.add_argument(f"--{name}", metavar="DIR")
    p.add_argument("--sign-nuget", action="store_true")
    p.add_argument("--port", type=int, default=0)
    args = p.parse_args()
    server, base = serve(Registries(args.release, args.npm, args.pypi, args.nuget, args.sign_nuget), args.port)
    print(base, flush=True)
    try:
        threading.Event().wait()
    except KeyboardInterrupt:
        server.shutdown()
    sys.exit(0)


if __name__ == "__main__":
    main()
