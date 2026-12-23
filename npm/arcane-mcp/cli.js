#!/usr/bin/env node
// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// cli.js runs the prebuilt arcane-mcp binary for this platform.
//
// The binary ships in a per-platform package (@jmrp.io/arcane-mcp-<os>-<cpu>,
// an optional dependency of this one); npm installs only the package whose
// os and cpu match, and no code runs at install time. This launcher finds it
// and runs it:
//   - stdio is inherited untouched (the server speaks MCP over it) and argv is
//     passed on as given;
//   - on POSIX, SIGTERM, SIGINT and SIGHUP are passed on to the server, which
//     then shuts down cleanly (and drains HTTP requests) instead of being
//     orphaned; under npm (npx, an npm script) the launcher also watches its
//     parent, because a signal sent to npx stops at npm's shell and the
//     launcher is only reparented, never signalled;
//   - the server's exit code, or the signal that ended it, becomes the
//     launcher's, so clients and supervisors see the real outcome.
// On Windows there are no POSIX signals: Ctrl+C and closing the console
// reach the server directly.
//
// The binaries are static (CGO off), so the Linux packages run on glibc and
// musl (Alpine) alike.
"use strict";

const { spawn } = require("node:child_process");
const { writeSync } = require("node:fs");
const os = require("node:os");

const NAME = "arcane-mcp";
const SCOPE = "@jmrp.io";
const SUPPORTED = ["linux-x64", "linux-arm64", "darwin-x64", "darwin-arm64", "win32-x64", "win32-arm64"];
const FORWARDED = process.platform === "win32" ? [] : ["SIGTERM", "SIGINT", "SIGHUP"];
const PARENT_POLL_MS = 1000;

function fail(message) {
  writeSync(2, `${NAME}: ${message}\n`);
  process.exit(1);
}

const key = `${process.platform}-${process.arch}`;
if (!SUPPORTED.includes(key)) {
  fail(
    `unsupported platform ${process.platform}/${process.arch}. ` +
      "Prebuilt binaries exist for Linux, macOS and Windows on x64 and arm64; " +
      "elsewhere use the container image (ghcr.io/jmrplens/arcane-mcp) or build from source " +
      "(https://github.com/jmrplens/arcane-mcp).",
  );
}

const pkg = `${SCOPE}/${NAME}-${key}`;
const exe = process.platform === "win32" ? `${NAME}.exe` : NAME;
let binary;
try {
  // require.resolve walks the node_modules this launcher was loaded from, so it
  // finds the package in a flat, nested or hoisted install and under npx.
  binary = require.resolve(`${pkg}/${exe}`);
} catch {
  // The usual cause is an install that skipped optional dependencies
  // (--omit=optional, or a lockfile written on another system).
  fail(
    `the ${pkg} package is not installed. It is the optional dependency that carries ` +
      "the binary for this platform: install again without --omit=optional (or delete " +
      "node_modules and the lockfile and reinstall).",
  );
}

// Handlers first, so a signal that arrives while the server starts is passed
// on; Node runs them on a later turn of the event loop, when `child` is set.
let child = null;
for (const signal of FORWARDED) {
  process.on(signal, () => {
    if (child) child.kill(signal);
  });
}

child = spawn(binary, process.argv.slice(2), { stdio: "inherit" });

if (FORWARDED.length > 0 && process.env.npm_lifecycle_event) {
  const parent = process.ppid;
  const watch = setInterval(() => {
    if (process.ppid === parent) return;
    clearInterval(watch);
    child.kill("SIGTERM");
  }, PARENT_POLL_MS);
  watch.unref();
}

child.on("error", (err) => {
  // The binary could not be started (or, rarely, a signal not delivered: a
  // running server still ends with "exit" below). Written to the descriptor
  // directly, so the stderr pipe the server shares stays as it is.
  if (child.pid === undefined) fail(`could not start ${binary}: ${err.message}`);
  writeSync(2, `${NAME}: ${err.message}\n`);
});

child.on("exit", (code, signal) => {
  if (signal) {
    // Die of the same signal (its handler removed first, so the launcher does
    // not catch its own), or, if that does not end it, exit 128 + signal.
    process.removeAllListeners(signal);
    process.kill(process.pid, signal);
    const number = os.constants.signals[signal];
    process.exit(number ? 128 + number : 1);
  }
  process.exit(code === null ? 1 : code);
});
