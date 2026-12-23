// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Fails when an English page has no Spanish twin under es/, or the reverse.
// Run before every build (see package.json).
import { readdirSync, statSync } from "node:fs";
import { join, relative } from "node:path";

const root = new URL("../src/content/docs/", import.meta.url).pathname;
const esRoot = join(root, "es");

function pages(dir, skip) {
	const out = [];
	for (const name of readdirSync(dir)) {
		const full = join(dir, name);
		if (full === skip) continue;
		if (statSync(full).isDirectory()) out.push(...pages(full, skip));
		else if (/\.mdx?$/.test(name)) out.push(relative(root, full));
	}
	return out;
}

// Twins may differ in extension (.md / .mdx); compare without it.
const strip = (p) => p.replace(/\.mdx?$/, "");
const en = new Set(pages(root, esRoot).map(strip));
const es = new Set(pages(esRoot, null).map((p) => strip(relative("es", p))));

const missingEs = [...en].filter((p) => !es.has(p)).sort();
const missingEn = [...es].filter((p) => !en.has(p)).sort();
for (const p of missingEs) console.error(`missing Spanish twin: es/${p}`);
for (const p of missingEn) console.error(`Spanish page without English original: es/${p}`);
if (missingEs.length || missingEn.length) process.exit(1);
console.log(`i18n parity: ${en.size} pages, each with its Spanish twin`);
