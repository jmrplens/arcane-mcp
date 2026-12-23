// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Publishes the repository's llms.txt, llms-medium.txt and llms-full.txt at
// the site's root (https://docs.jmrp.io/arcane-mcp/llms.txt ...), where
// llms.txt links them. cmd/gen_llms generates and checks them at the
// repository root (make check); this copies them into public/ before every
// build, so the published files are never a stale copy (public/llms*.txt is
// not committed).
import { copyFileSync, existsSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

// fileURLToPath, not URL.pathname: a path with a space or on Windows.
const repoRoot = fileURLToPath(new URL("../../", import.meta.url));
const publicDir = fileURLToPath(new URL("../public/", import.meta.url));
const files = ["llms.txt", "llms-medium.txt", "llms-full.txt"];

let missing = false;
for (const name of files) {
	const from = join(repoRoot, name);
	if (!existsSync(from)) {
		console.error(`missing ${name} at the repository root: run go run ./cmd/gen_llms`);
		missing = true;
		continue;
	}
	copyFileSync(from, join(publicDir, name));
}
if (missing) process.exit(1);
console.log(`published ${files.join(", ")}`);
