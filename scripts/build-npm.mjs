// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// build-npm.mjs assembles the npm distribution from the release's raw
// binaries: one package per platform carrying its binary, and the launcher
// (@jmrp.io/arcane-mcp, npm/arcane-mcp in the repository) that depends on all
// six as optional dependencies. npm installs only the platform package whose
// os and cpu match, and no code runs at install time.
//
//   node scripts/build-npm.mjs --binaries <dir> --version <x.y.z> [--out <dir>]
//   node scripts/build-npm.mjs --bootstrap [--out <dir>]
//
// <dir> holds the release assets under their published names
// (arcane-mcp-linux-amd64, …, THIRD_PARTY_NOTICES, checksums.txt): the
// release-dist artifact, or dist/assets after `make release-snapshot`. Every
// binary and the notices are checked against <dir>/checksums.txt (the list
// cosign signs) before they are copied; --allow-unverified skips that, for a
// tree without one (never in CI).
//
// Output (default dist/npm): <out>/<key>/ for each platform and
// <out>/arcane-mcp/ for the launcher, a copy of npm/arcane-mcp with the
// version and the six pins stamped. The committed launcher is never
// rewritten. Every package carries LICENSE and THIRD_PARTY_NOTICES.
// <out>/manifest.json records the packages in publish order (platforms
// first) and each binary's SHA-256, for validate-npm.mjs and publish-npm.sh.
//
// --bootstrap writes seven placeholder packages (version 0.0.0-bootstrap.0,
// no binary, no bin) that only create the package names on npm, so trusted
// publishing can be configured before the first real release
// (site: development/release, "npm").

import { createHash } from "node:crypto";
import { chmodSync, copyFileSync, existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = join(dirname(fileURLToPath(import.meta.url)), "..");
const SCOPE = "@jmrp.io";
const NAME = "arcane-mcp";
const REPOSITORY = { type: "git", url: "git+https://github.com/jmrplens/arcane-mcp.git" };
export const BUGS = "https://github.com/jmrplens/arcane-mcp/issues";
// The links of .github/FUNDING.yml (`npm fund`); the committed launcher
// carries the same two (validate-npm.mjs holds every package to them).
export const FUNDING = [
  { type: "github", url: "https://github.com/sponsors/jmrplens" },
  { type: "ko-fi", url: "https://ko-fi.com/jmrplens" },
];
export const BOOTSTRAP_VERSION = "0.0.0-bootstrap.0";

// The matrix: npm's vocabulary (key, os, cpu) against the release asset's
// (Go's GOOS-GOARCH). No libc field: the binaries are static, so the Linux
// packages serve glibc and musl alike.
export const PLATFORMS = [
  { key: "linux-x64", os: "linux", cpu: "x64", asset: "arcane-mcp-linux-amd64", exe: false },
  { key: "linux-arm64", os: "linux", cpu: "arm64", asset: "arcane-mcp-linux-arm64", exe: false },
  { key: "darwin-x64", os: "darwin", cpu: "x64", asset: "arcane-mcp-darwin-amd64", exe: false },
  { key: "darwin-arm64", os: "darwin", cpu: "arm64", asset: "arcane-mcp-darwin-arm64", exe: false },
  { key: "win32-x64", os: "win32", cpu: "x64", asset: "arcane-mcp-windows-amd64.exe", exe: true },
  { key: "win32-arm64", os: "win32", cpu: "arm64", asset: "arcane-mcp-windows-arm64.exe", exe: true },
];

function parseArgs(argv) {
  const args = { binaries: null, version: null, out: join(root, "dist", "npm"), allowUnverified: false, bootstrap: false };
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === "--binaries") args.binaries = argv[++i];
    else if (arg === "--version") args.version = argv[++i];
    else if (arg === "--out") args.out = resolve(argv[++i]);
    else if (arg === "--allow-unverified") args.allowUnverified = true;
    else if (arg === "--bootstrap") args.bootstrap = true;
    else throw new Error(`unknown argument: ${arg}`);
  }
  if (!args.bootstrap) {
    if (!args.binaries) throw new Error("--binaries <dir> is required");
    if (!/^\d+\.\d+\.\d+$/.test(args.version ?? "")) throw new Error(`--version must be X.Y.Z, got ${args.version}`);
  }
  return args;
}

const sha256 = (path) => createHash("sha256").update(readFileSync(path)).digest("hex");

function readChecksums(dir) {
  const path = join(dir, "checksums.txt");
  if (!existsSync(path)) return null;
  const entries = new Map();
  for (const line of readFileSync(path, "utf8").split("\n")) {
    const m = line.trim().match(/^([0-9a-f]{64})\s+\*?(.+)$/);
    if (m) entries.set(m[2], m[1]);
  }
  return entries;
}

// verified returns the asset's path after holding it to checksums.txt.
function verified(dir, name, checksums) {
  const path = join(dir, name);
  if (!existsSync(path)) throw new Error(`${path} not found`);
  if (checksums) {
    const want = checksums.get(name);
    if (!want) throw new Error(`${name} is not listed in ${join(dir, "checksums.txt")}`);
    const got = sha256(path);
    if (got !== want) throw new Error(`${name} is sha256 ${got}, checksums.txt says ${want}`);
  }
  return path;
}

function writeJSON(path, value) {
  writeFileSync(path, `${JSON.stringify(value, null, 2)}\n`);
}

function copy(src, dst, mode) {
  copyFileSync(src, dst);
  chmodSync(dst, mode);
}

function platformPackage(p, version, dir, binary, notices) {
  rmSync(dir, { recursive: true, force: true });
  mkdirSync(dir, { recursive: true });
  const exe = p.exe ? `${NAME}.exe` : NAME;
  const files = binary ? [exe, "LICENSE", "THIRD_PARTY_NOTICES"] : ["LICENSE"];
  if (binary) {
    // 0755: npm keeps the mode in the tarball, and a binary packed without
    // the execute bit installs unrunnable.
    copy(binary, join(dir, exe), 0o755);
    copy(notices, join(dir, "THIRD_PARTY_NOTICES"), 0o644);
  }
  copy(join(root, "LICENSE"), join(dir, "LICENSE"), 0o644);
  writeJSON(join(dir, "package.json"), {
    name: `${SCOPE}/${NAME}-${p.key}`,
    version,
    description: binary
      ? `The arcane-mcp binary for ${p.os} ${p.cpu}, installed as an optional dependency of ${SCOPE}/${NAME}.`
      : `Placeholder that reserves the name; install ${SCOPE}/${NAME} instead.`,
    homepage: "https://docs.jmrp.io/arcane-mcp/",
    bugs: BUGS,
    repository: REPOSITORY,
    license: "MIT",
    funding: FUNDING,
    author: "José M. Requena Plens",
    os: [p.os],
    cpu: [p.cpu],
    files,
    preferUnplugged: true,
  });
  writeFileSync(
    join(dir, "README.md"),
    binary
      ? `# ${SCOPE}/${NAME}-${p.key}\n\nThe ${p.os}/${p.cpu} binary of [${SCOPE}/${NAME}](https://www.npmjs.com/package/${SCOPE}/${NAME}). ` +
          `Install that package (or run \`npx -y ${SCOPE}/${NAME}\`); npm adds this one on ${p.os}/${p.cpu}.\n`
      : `# ${SCOPE}/${NAME}-${p.key}\n\nA placeholder that reserves the name. Install ${SCOPE}/${NAME} instead.\n`,
  );
  return { name: `${SCOPE}/${NAME}-${p.key}`, dir, binary: binary ? exe : null, sha256: binary ? sha256(binary) : null };
}

function launcherPackage(version, dir, notices, bootstrap) {
  rmSync(dir, { recursive: true, force: true });
  mkdirSync(dir, { recursive: true });
  const committed = JSON.parse(readFileSync(join(root, "npm", NAME, "package.json"), "utf8"));
  copy(join(root, "LICENSE"), join(dir, "LICENSE"), 0o644);
  if (bootstrap) {
    writeJSON(join(dir, "package.json"), {
      name: committed.name,
      version,
      description: `Placeholder that reserves the name; the first release replaces it. ${committed.description}`,
      homepage: committed.homepage,
      bugs: BUGS,
      repository: { ...REPOSITORY, directory: `npm/${NAME}` },
      license: committed.license,
      funding: FUNDING,
      author: committed.author,
      files: ["LICENSE"],
    });
    writeFileSync(join(dir, "README.md"), `# ${committed.name}\n\nA placeholder that reserves the name. See ${committed.homepage}\n`);
    return { name: committed.name, dir, binary: null, sha256: null };
  }
  const pkg = {
    ...committed,
    version,
    optionalDependencies: Object.fromEntries(PLATFORMS.map((p) => [`${SCOPE}/${NAME}-${p.key}`, version])),
  };
  writeJSON(join(dir, "package.json"), pkg);
  copy(join(root, "npm", NAME, "cli.js"), join(dir, "cli.js"), 0o755);
  copy(join(root, "npm", NAME, "README.md"), join(dir, "README.md"), 0o644);
  copy(notices, join(dir, "THIRD_PARTY_NOTICES"), 0o644);
  return { name: pkg.name, dir, binary: null, sha256: null };
}

function main() {
  const args = parseArgs(process.argv.slice(2));
  const version = args.bootstrap ? BOOTSTRAP_VERSION : args.version;
  let checksums = null;
  let notices = null;
  if (!args.bootstrap) {
    checksums = readChecksums(args.binaries);
    if (!checksums && !args.allowUnverified) {
      throw new Error(`${join(args.binaries, "checksums.txt")} not found: refusing unverified binaries (--allow-unverified)`);
    }
    notices = verified(args.binaries, "THIRD_PARTY_NOTICES", checksums);
  }
  mkdirSync(args.out, { recursive: true });
  const packages = PLATFORMS.map((p) =>
    platformPackage(p, version, join(args.out, p.key), args.bootstrap ? null : verified(args.binaries, p.asset, checksums), notices),
  );
  // The launcher last: it must not reach the registry before the packages it pins.
  packages.push(launcherPackage(version, join(args.out, NAME), notices, args.bootstrap));
  writeJSON(join(args.out, "manifest.json"), {
    version,
    bootstrap: args.bootstrap,
    verified: Boolean(checksums),
    packages: packages.map((p) => ({ name: p.name, dir: p.dir.slice(args.out.length + 1), binary: p.binary, sha256: p.sha256 })),
  });
  process.stdout.write(`npm packages ${version} in ${args.out} (publish order):\n`);
  for (const p of packages) process.stdout.write(`  ${p.name}\n`);
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    main();
  } catch (err) {
    process.stderr.write(`build-npm: ${err.message}\n`);
    process.exit(1);
  }
}
