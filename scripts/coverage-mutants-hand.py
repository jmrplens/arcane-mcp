#!/usr/bin/env python3
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

"""Re-run gremlins' surviving mutants by hand.

gremlins runs a mutant only where Go's coverage profile has a block, and the
profile has none for constant and package-level variable initializers (nor,
before gremlins v0.7.0, for the expressions of a `case` clause): every mutant
there reads NOT COVERED although the tests run that code. Mutants that live are worth a
second look too, in a run of their own. So each survivor is applied alone,
in a scratch copy of the module, and the package's tests are run on it
(go test -count=1 -failfast, which runs go vet too).

A mutant is applied as gremlins applies it: scripts/coverage-mutants-hand-
apply.go sets the operator on the AST node at the position and prints the
file with go/printer, which adds the parentheses the new precedence needs.

Input: a gremlins report, as its text output (the lines "LIVED <MUTATOR> at
<file>:<line>:<col>") or its JSON (-o), or a list of
<file>:<line>:<col>:<MUTATOR> lines. File names are relative to the package
directory (gremlins' text output) or to the module root; absolute names and
names with ".." are refused.

With --transport, a mutant the package's tests leave alive is also run
against the transport modules, as make test-e2e-transport runs them: the
binary is built from the mutated copy (CGO_ENABLED=0 go build -trimpath
./cmd/arcane-mcp) and handed as E2E_SERVER_BINARY to test/e2e/stdio (tag
stdioe2e) and then test/e2e/http (tag httpe2e). Some code, such as the e2e
harness's launcher and the binary's transports, is run only by those
modules; a mutant they kill is KILLED with the module named.

Output, one line per mutant: KILLED, LIVED, NOT VIABLE (it does not build or
go vet refuses it) or NOT APPLIED (no node of that mutator at the position),
then a summary. The exit status is 0 when the runs completed, whatever they
found.

usage: coverage-mutants-hand.py --pkg ./internal/config --report out.txt
       [--status "LIVED,NOT COVERED"] [--jobs 2] [--timeout 600] [--transport]

MUTANT_MEMORY_MAX is the address space each process may use, in whole GiB (8
by default, 0 for no ceiling), as in coverage-mutants.sh: a mutant that
allocates without end fails its test (KILLED) instead of taking the memory of
the machine. Linux only.

Standard library only. The scratch copies hold the files git tracks or would
track (git ls-files --cached --others --exclude-standard), so git-ignored
files such as .env or test/e2e/.estate.json are never copied; they live in a
temporary directory removed at the end, also on Ctrl-C.
"""
import argparse
import json
import os
import queue
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import threading

TEXT = re.compile(r"(LIVED|NOT COVERED|KILLED|TIMED OUT|NOT VIABLE) (\w+) at (\S+?):(\d+):(\d+)")
LIST = re.compile(r"^\s*(\S+?):(\d+):(\d+):(\w+)\s*$")
HELPER = os.path.join("scripts", "coverage-mutants-hand-apply.go")


def hold_memory():
    """Holds this process, and so every one it starts, to MUTANT_MEMORY_MAX
    GiB of address space, keeping a tighter limit it inherited. Returns what
    is wrong with the value, or an empty string."""
    value = os.environ.get("MUTANT_MEMORY_MAX") or "8"
    if not re.fullmatch(r"0|[1-9][0-9]{0,6}", value) or int(value) > 1048576:
        return (f"MUTANT_MEMORY_MAX={value} is not a whole number of GiB, without leading zeros, "
                "up to 1048576 (0 for no ceiling)")
    if value == "0":
        return ""
    if not sys.platform.startswith("linux"):
        print(f"no memory ceiling on {sys.platform}: MUTANT_MEMORY_MAX relies on Linux to enforce it")
        return ""
    import resource  # not on Windows
    wanted = int(value) << 30
    soft, hard = resource.getrlimit(resource.RLIMIT_AS)
    if soft == resource.RLIM_INFINITY or soft > wanted:
        resource.setrlimit(resource.RLIMIT_AS, (wanted, hard))
    return ""


def read_report(path, statuses):
    """Returns (file, line, col, mutator) of each wanted mutant."""
    with open(path, encoding="utf-8") as f:
        raw = f.read()
    out = []
    try:
        doc = json.loads(raw)
    except ValueError:
        doc = None
    if isinstance(doc, dict):
        for f in doc.get("files", []):
            for m in f.get("mutations", []):
                if m.get("status", "").upper().replace("_", " ") in statuses:
                    out.append((f["file_name"], int(m["line"]), int(m["column"]), m["type"]))
        return out
    for line in raw.splitlines():
        m = TEXT.search(line)
        if m:
            if m.group(1) in statuses:
                out.append((m.group(3), int(m.group(4)), int(m.group(5)), m.group(2)))
            continue
        m = LIST.match(line)
        if m:
            out.append((m.group(1), int(m.group(2)), int(m.group(3)), m.group(4)))
    return out


def safe_name(name):
    """Refuses a name that could point outside a copy."""
    if os.path.isabs(name) or ".." in name.replace("\\", "/").split("/"):
        raise ValueError(f"refusing file name {name!r}: absolute or with ..")
    return name


def source_path(copy, pkg, name):
    """The mutated file in a copy (relative to the package, else the module),
    checked to lie inside the copy."""
    top = os.path.realpath(copy)
    for p in (os.path.join(copy, pkg, safe_name(name)), os.path.join(copy, name)):
        real = os.path.realpath(p)
        if os.path.commonpath([top, real]) != top:
            raise ValueError(f"refusing {name!r}: it resolves outside the scratch copy")
        if os.path.isfile(real):
            return real
    raise FileNotFoundError(name)


# The transport modules, as make test-e2e-transport runs them: (build tag,
# package).
TRANSPORT_MODULES = (("stdioe2e", "test/e2e/stdio"), ("httpe2e", "test/e2e/http"))


def go_test(copy, pkg, timeout, tags="", env=None):
    """Runs the package's tests in copy (with the build tags, if any); the
    whole process group is killed on a timeout, test binary included.
    Returns (exit status or None, output)."""
    args = ["go", "test", "-count=1", "-failfast"] + (["-tags", tags] if tags else []) + ["./" + pkg]
    return run_group(args, copy, timeout, env)


# The process groups running now, which an interrupt kills (see main), and
# whether it has: no process starts after it.
RUNNING = set()
RUNNING_LOCK = threading.Lock()
INTERRUPTED = [False]


def run_group(args, cwd, timeout, env=None):
    """Runs args in cwd in a process group of its own, killed whole on a
    timeout. Returns (exit status or None, output)."""
    with RUNNING_LOCK:
        if INTERRUPTED[0]:
            return 1, ""
        proc = subprocess.Popen(args, cwd=cwd, env=env,
                                stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
                                start_new_session=True)
        RUNNING.add(proc.pid)
    try:
        out, _ = proc.communicate(timeout=timeout)
        return proc.returncode, out
    except subprocess.TimeoutExpired:
        os.killpg(proc.pid, signal.SIGKILL)
        proc.communicate()
        return None, ""
    finally:
        with RUNNING_LOCK:
            RUNNING.discard(proc.pid)


def kill_running():
    """Kills every process group run_group started that is still running."""
    with RUNNING_LOCK:
        INTERRUPTED[0] = True
        pids = list(RUNNING)
    for pid in pids:
        try:
            os.killpg(pid, signal.SIGKILL)
        except ProcessLookupError:
            pass


def transport_run(copy, timeout):
    """Builds the binary from the mutated copy and runs the transport modules
    on it. Returns (verdict, note): KILLED naming the module that failed (or
    timed out), NOT VIABLE when the binary does not build, LIVED otherwise."""
    binary = os.path.join(copy, ".mutant-bin", "arcane-mcp" + (".exe" if os.name == "nt" else ""))
    env = dict(os.environ, CGO_ENABLED="0")
    status, _ = run_group(["go", "build", "-trimpath", "-o", binary, "./cmd/arcane-mcp"], copy, timeout, env)
    if status != 0:
        return "NOT VIABLE", "the binary does not build" if status is not None else f"the binary's build timed out after {timeout}s"
    env = dict(os.environ, E2E_SERVER_BINARY=binary)
    for tag, module in TRANSPORT_MODULES:
        status, out = go_test(copy, module, timeout, tag, env)
        if status is None:
            return "KILLED", f"by {module}: timed out after {timeout}s"
        if status != 0:
            if "[build failed]" in out:
                return "NOT VIABLE", f"{module} does not build"
            return "KILLED", f"by {module}"
    return "LIVED", ""


def run_one(apply, copy, pkg, mutant, timeout, transport=False):
    name, line, col, kind = mutant
    path = source_path(copy, pkg, name)
    with open(path, encoding="utf-8") as f:
        src = f.read()
    try:
        r = subprocess.run([apply, path, str(line), str(col), kind], capture_output=True, text=True, check=False)
        if r.returncode == 3:
            return "NOT APPLIED", r.stderr.strip()
        if r.returncode != 0:
            raise OSError(r.stderr.strip())
        status, out = go_test(copy, pkg, timeout)
        if status is None:
            return "KILLED", f"timed out after {timeout}s"
        if status == 0:
            return transport_run(copy, timeout) if transport else ("LIVED", "")
        if "[build failed]" in out:
            return "NOT VIABLE", ""
        return "KILLED", ""
    finally:
        with open(path, "w", encoding="utf-8") as f:
            f.write(src)


def copy_module(root, files, dest):
    for rel in files:
        src = os.path.join(root, rel)
        if not os.path.isfile(src) or os.path.islink(src):
            continue
        dst = os.path.join(dest, rel)
        os.makedirs(os.path.dirname(dst), exist_ok=True)
        shutil.copy2(src, dst)


def main():
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    ap.add_argument("--pkg", required=True, help="package directory, ./internal/config style")
    ap.add_argument("--report", required=True, help="gremlins text or JSON report, or file:line:col:MUTATOR lines")
    ap.add_argument("--status", default="LIVED,NOT COVERED", help="statuses of a report to re-run (default: LIVED,NOT COVERED)")
    ap.add_argument("--jobs", type=int, default=2, help="mutants run at once, each in its own copy (default 2)")
    ap.add_argument("--timeout", type=int, default=600, help="seconds per mutant's tests (default 600)")
    ap.add_argument("--transport", action="store_true",
                    help="run a mutant the package's tests leave alive against the transport modules too "
                         "(test/e2e/stdio and test/e2e/http, with the binary built from the mutated copy)")
    args = ap.parse_args()
    problem = hold_memory()
    if problem:
        print(problem, file=sys.stderr)
        return 2
    statuses = {s.strip().upper() for s in args.status.split(",") if s.strip()}
    mutants = read_report(args.report, statuses)
    if not mutants:
        print(f"no mutant with status {sorted(statuses)} in {args.report}")
        return 0
    root = subprocess.run(["go", "list", "-m", "-f", "{{.Dir}}"], capture_output=True, text=True, check=True).stdout.strip()
    pkg = os.path.relpath(os.path.abspath(args.pkg), root)
    if pkg.startswith(".."):
        print(f"--pkg {args.pkg} is not inside the module at {root}", file=sys.stderr)
        return 2
    files = subprocess.run(["git", "ls-files", "-z", "--cached", "--others", "--exclude-standard"],
                           cwd=root, capture_output=True, text=True, check=True).stdout.split("\0")
    files = [f for f in files if f]
    jobs = max(1, min(args.jobs, len(mutants)))
    work = tempfile.mkdtemp(prefix="mutants-hand-")
    apply = os.path.join(work, "apply")
    counts = {}
    lock = threading.Lock()
    stop = threading.Event()
    todo = queue.Queue()
    for m in mutants:
        todo.put(m)

    def worker(n):
        copy = os.path.join(work, str(n))
        copy_module(root, files, copy)
        while not stop.is_set():
            try:
                m = todo.get_nowait()
            except queue.Empty:
                return
            try:
                verdict, note = run_one(apply, copy, pkg, m, args.timeout, args.transport)
            except (OSError, ValueError, UnicodeError) as e:
                verdict, note = "SKIPPED", str(e)
            if stop.is_set():
                return  # interrupted: its tests were killed, no verdict
            with lock:
                counts[verdict] = counts.get(verdict, 0) + 1
                print(f"{verdict} {m[3]} {m[0]}:{m[1]}:{m[2]}" + (f"  {note}" if note else ""), flush=True)

    threads = []
    try:
        subprocess.run(["go", "build", "-o", apply, HELPER], cwd=root, check=True)
        threads = [threading.Thread(target=worker, args=(n,), daemon=True) for n in range(jobs)]
        for t in threads:
            t.start()
        for t in threads:
            while t.is_alive():
                t.join(0.5)
    except KeyboardInterrupt:
        # The tests of the mutants in progress are killed; each worker then
        # restores its file, reports nothing for that mutant and takes no
        # other, and the copies go once they have.
        stop.set()
        print("interrupted: stopping the mutants in progress (their tests are killed, no verdict)", file=sys.stderr, flush=True)
        kill_running()
        for t in threads:
            t.join()
        return 130
    finally:
        shutil.rmtree(work, ignore_errors=True)
    print("hand-run: " + ", ".join(f"{k.lower()} {v}" for k, v in sorted(counts.items())))
    return 0


if __name__ == "__main__":
    sys.exit(main())
