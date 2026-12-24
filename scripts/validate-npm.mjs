// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// validate-npm.mjs checks the npm distribution build-npm.mjs assembled,
// offline, before anything reaches the registry (a published npm version is
// permanent).
//
//   node scripts/validate-npm.mjs <out-dir> [--version <x.y.z>] [--binaries <dir>] [--smoke]
//
// Checks:
//   - the seven packages, in publish order (six platforms, then the
//     launcher), carry one version (and --version's, when given), the MIT
//     license, this repository's URL, its issues page, the funding links and
//     exactly the files they declare;
//   - each platform package confines itself to one os and one cpu and carries
//     its binary, executable, with the SHA-256 build-npm recorded (and the
//     release asset's in --binaries, when given);
//   - the launcher has the `arcane-mcp` bin, mcpName io.github.jmrplens/arcane-mcp
//     (what the MCP Registry checks), the six optional dependencies pinned to
//     its own version, and the README's mcp-name line;
//   - `npm pack` twice gives byte-identical tarballs whose file lists are the
//     declared ones; the tarballs are kept in <out-dir>/tarballs;
//   - --smoke installs the seven tarballs into a temporary prefix (offline,
//     --force so the other platforms' packages install too) and runs the
//     launcher there: `npx --offline --no-install arcane-mcp --version` (never
//     the unscoped npm name, another project's), then an MCP initialize and
//     tools/list over stdio with a dummy Arcane URL and key.
// Exit 1 with every problem listed.

import { execFileSync, execSync, spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, statSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import { BOOTSTRAP_VERSION, BUGS, FUNDING, PLATFORMS } from "./build-npm.mjs";

const SCOPE = "@jmrp.io";
const NAME = "arcane-mcp";
const REPO_URL = "git+https://github.com/jmrplens/arcane-mcp.git";
const MCP_NAME = "io.github.jmrplens/arcane-mcp";

// npmTool runs npm or npx. On Windows both are .cmd scripts, which Node
// starts only through a shell (since the fix for CVE-2024-27980), so there
// the arguments are quoted for cmd.exe (none holds a quote). The script's
// name stays unquoted: cmd.exe resolves %~dp0 of a quoted batch name found
// on PATH to the working directory, and npm.cmd would look for npm there.
function npmTool(tool, args, options) {
  if (process.platform !== "win32") return execFileSync(tool, args, options);
  return execSync([`${tool}.cmd`, ...args.map((a) => `"${a}"`)].join(" "), options);
}

const problems = [];
const problem = (msg) => problems.push(msg);
const sha256 = (path) => createHash("sha256").update(readFileSync(path)).digest("hex");
const readJSON = (path) => JSON.parse(readFileSync(path, "utf8"));
const same = (a, b) => JSON.stringify([...a].sort()) === JSON.stringify([...b].sort());

function parseArgs(argv) {
  const args = { out: null, version: null, binaries: null, smoke: false };
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === "--version") args.version = argv[++i];
    else if (arg === "--binaries") args.binaries = argv[++i];
    else if (arg === "--smoke") args.smoke = true;
    else if (!args.out && !arg.startsWith("--")) args.out = resolve(arg);
    else throw new Error(`unknown argument: ${arg}`);
  }
  if (!args.out) throw new Error("usage: validate-npm.mjs <out-dir> [--version <x.y.z>] [--binaries <dir>] [--smoke]");
  return args;
}

function checkCommon(pkg, dir, version) {
  if (pkg.version !== version) problem(`${pkg.name}: version ${pkg.version}, expected ${version}`);
  if (pkg.license !== "MIT") problem(`${pkg.name}: license ${pkg.license}`);
  if (pkg.repository?.url !== REPO_URL) problem(`${pkg.name}: repository.url ${pkg.repository?.url} (trusted publishing needs ${REPO_URL})`);
  if (pkg.bugs !== BUGS) problem(`${pkg.name}: bugs ${JSON.stringify(pkg.bugs)}, expected ${BUGS}`);
  if (JSON.stringify(pkg.funding) !== JSON.stringify(FUNDING)) problem(`${pkg.name}: funding ${JSON.stringify(pkg.funding)}, expected ${JSON.stringify(FUNDING)}`);
  for (const file of pkg.files ?? []) {
    if (!existsSync(join(dir, file))) problem(`${pkg.name}: declares ${file}, which is missing`);
  }
}

function checkPlatform(entry, p, dir, version, bootstrap, binaries) {
  const pkg = readJSON(join(dir, "package.json"));
  const want = `${SCOPE}/${NAME}-${p.key}`;
  if (pkg.name !== want || entry.name !== want) problem(`package ${p.key} is named ${pkg.name}, expected ${want}`);
  checkCommon(pkg, dir, version);
  if (!same(pkg.os ?? [], [p.os]) || !same(pkg.cpu ?? [], [p.cpu])) problem(`${want}: os ${pkg.os} cpu ${pkg.cpu}, expected ${p.os}/${p.cpu}`);
  if (pkg.bin || pkg.scripts || pkg.dependencies) problem(`${want}: a platform package carries no bin, scripts or dependencies`);
  if (bootstrap) return;
  const exe = p.exe ? `${NAME}.exe` : NAME;
  if (!same(pkg.files ?? [], [exe, "LICENSE", "THIRD_PARTY_NOTICES"])) problem(`${want}: files ${pkg.files}`);
  const binary = join(dir, exe);
  if (!existsSync(binary)) return problem(`${want}: ${exe} missing`);
  if ((statSync(binary).mode & 0o111) === 0) problem(`${want}: ${exe} is not executable`);
  const digest = sha256(binary);
  if (digest !== entry.sha256) problem(`${want}: ${exe} is sha256 ${digest}, build-npm recorded ${entry.sha256}`);
  if (binaries && digest !== sha256(join(binaries, p.asset))) problem(`${want}: ${exe} is not the release asset ${p.asset}`);
}

function checkLauncher(dir, version, bootstrap) {
  const pkg = readJSON(join(dir, "package.json"));
  if (pkg.name !== `${SCOPE}/${NAME}`) problem(`launcher is named ${pkg.name}`);
  checkCommon(pkg, dir, version);
  if (bootstrap) return;
  if (pkg.mcpName !== MCP_NAME) problem(`launcher: mcpName ${pkg.mcpName}, expected ${MCP_NAME}`);
  if (JSON.stringify(pkg.bin) !== JSON.stringify({ [NAME]: "cli.js" })) problem(`launcher: bin ${JSON.stringify(pkg.bin)}`);
  if (!same(pkg.files ?? [], ["cli.js", "README.md", "LICENSE", "THIRD_PARTY_NOTICES"])) problem(`launcher: files ${pkg.files}`);
  const want = Object.fromEntries(PLATFORMS.map((p) => [`${SCOPE}/${NAME}-${p.key}`, version]));
  if (JSON.stringify(pkg.optionalDependencies) !== JSON.stringify(want)) {
    problem(`launcher: optionalDependencies ${JSON.stringify(pkg.optionalDependencies)}, expected the six at ${version}`);
  }
  if (pkg.dependencies || pkg.scripts) problem("launcher: no dependencies or scripts (nothing runs at install time)");
  if (!readFileSync(join(dir, "README.md"), "utf8").includes(`mcp-name: ${MCP_NAME}`)) problem("launcher: README lacks the mcp-name line");
  if ((statSync(join(dir, "cli.js")).mode & 0o111) === 0) problem("launcher: cli.js is not executable");
}

// pack packs dir into dest and returns npm's report of the tarball. npm 11
// prints an array of reports, npm 12 an object keyed by package name; both
// hold the one package packed here.
function pack(dir, dest) {
  mkdirSync(dest, { recursive: true });
  const out = npmTool("npm", ["pack", dir, "--json", "--pack-destination", dest, "--ignore-scripts"], {
    encoding: "utf8",
    stdio: ["ignore", "pipe", "pipe"],
  });
  const report = JSON.parse(out);
  return Array.isArray(report) ? report[0] : Object.values(report)[0];
}

function checkTarballs(out, entries) {
  const first = join(out, "tarballs");
  const second = mkdtempSync(join(tmpdir(), "arcane-mcp-npm-"));
  rmSync(first, { recursive: true, force: true });
  const tarballs = [];
  try {
    for (const entry of entries) {
      const dir = join(out, entry.dir);
      const report = pack(dir, first);
      pack(dir, second);
      const declared = readJSON(join(dir, "package.json")).files;
      const packed = report.files.map((f) => f.path);
      if (!same(packed, [...new Set([...declared, "package.json", "README.md"])])) {
        problem(`${entry.name}: the tarball holds ${packed}, not the declared files`);
      }
      if (sha256(join(first, report.filename)) !== sha256(join(second, report.filename))) {
        problem(`${entry.name}: two packs of the same directory differ`);
      }
      tarballs.push(join(first, report.filename));
      process.stdout.write(`  ${report.filename}  ${report.size} bytes, ${report.entryCount} files\n`);
    }
  } finally {
    rmSync(second, { recursive: true, force: true });
  }
  return tarballs;
}

// smoke installs every tarball offline and runs the launcher from the prefix.
async function smoke(tarballs, version) {
  const prefix = mkdtempSync(join(tmpdir(), "arcane-mcp-npm-smoke-"));
  try {
    npmTool("npm", ["init", "-y"], { cwd: prefix, stdio: "ignore" });
    npmTool("npm", ["install", "--offline", "--force", "--no-audit", "--no-fund", "--ignore-scripts", ...tarballs], {
      cwd: prefix,
      stdio: ["ignore", "ignore", "pipe"],
    });
    const printed = npmTool("npx", ["--offline", "--no-install", NAME, "--version"], { cwd: prefix, encoding: "utf8" }).trim();
    if (!printed.startsWith(`${NAME} ${version} (`)) problem(`npx ${NAME} --version printed "${printed}"`);
    else process.stdout.write(`  npx ${NAME} --version: ${printed}\n`);
    const answers = await initialize(join(prefix, "node_modules", ".bin", NAME));
    const info = answers.get(1)?.result?.serverInfo;
    if (info?.name !== NAME || info?.version !== version) problem(`initialize through the launcher answered ${JSON.stringify(info)}`);
    const tools = (answers.get(2)?.result?.tools ?? []).map((t) => t.name).sort();
    if (!same(tools, ["arcane_execute_action", "arcane_find_action"])) problem(`tools/list through the launcher answered ${tools}`);
    if (!problems.length) process.stdout.write(`  initialize and tools/list through the launcher: ${info.name} ${info.version}, ${tools.length} tools\n`);
  } finally {
    rmSync(prefix, { recursive: true, force: true });
  }
}

// initialize runs bin over stdio and returns its answers by id, closing its
// input once both have arrived (the server ends the session at end of input).
function initialize(bin) {
  return new Promise((done, fail) => {
    const child = spawn(bin, [], {
      env: { ...process.env, ARCANE_URL: "http://arcane.invalid:3552", ARCANE_API_KEY: "npm-smoke-test" },
      stdio: ["pipe", "pipe", "ignore"],
    });
    const answers = new Map();
    let buffer = "";
    const timer = setTimeout(() => {
      child.kill("SIGTERM");
      fail(new Error("no answer to initialize and tools/list within 20s"));
    }, 20000);
    child.stdout.on("data", (chunk) => {
      buffer += chunk;
      let nl;
      while ((nl = buffer.indexOf("\n")) >= 0) {
        const line = buffer.slice(0, nl);
        buffer = buffer.slice(nl + 1);
        try {
          const msg = JSON.parse(line);
          if (msg.id !== undefined) answers.set(msg.id, msg);
        } catch {
          // not JSON-RPC; ignore
        }
        if (answers.has(1) && answers.has(2)) child.stdin.end();
      }
    });
    child.on("exit", () => {
      clearTimeout(timer);
      done(answers);
    });
    const send = (msg) => child.stdin.write(`${JSON.stringify(msg)}\n`);
    send({ jsonrpc: "2.0", id: 1, method: "initialize", params: { protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "validate-npm", version: "0" } } });
    send({ jsonrpc: "2.0", method: "notifications/initialized" });
    send({ jsonrpc: "2.0", id: 2, method: "tools/list" });
  });
}

async function main() {
  const args = parseArgs(process.argv.slice(2));
  const manifest = readJSON(join(args.out, "manifest.json"));
  const version = manifest.version;
  if (args.version && args.version !== version) problem(`the packages are ${version}, expected ${args.version}`);
  if (manifest.bootstrap !== (version === BOOTSTRAP_VERSION)) problem(`manifest: bootstrap ${manifest.bootstrap} with version ${version}`);
  const entries = manifest.packages;
  const order = [...PLATFORMS.map((p) => `${SCOPE}/${NAME}-${p.key}`), `${SCOPE}/${NAME}`];
  if (JSON.stringify(entries.map((e) => e.name)) !== JSON.stringify(order)) problem(`publish order ${entries.map((e) => e.name)}`);
  PLATFORMS.forEach((p, i) => checkPlatform(entries[i], p, join(args.out, entries[i].dir), version, manifest.bootstrap, args.binaries));
  checkLauncher(join(args.out, entries.at(-1).dir), version, manifest.bootstrap);
  process.stdout.write(`npm packages ${version}:\n`);
  const tarballs = checkTarballs(args.out, entries);
  if (args.smoke && !manifest.bootstrap && !problems.length) await smoke(tarballs, version);
  if (problems.length) {
    for (const p of problems) process.stderr.write(`validate-npm: ${p}\n`);
    process.exit(1);
  }
  process.stdout.write("validate-npm: ok\n");
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main().catch((err) => {
    process.stderr.write(`validate-npm: ${err.message}\n`);
    process.exit(1);
  });
}
