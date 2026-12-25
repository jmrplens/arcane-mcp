// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Fails when the two landing pages (src/data/home/en.ts and es.ts) are not
// twins: the same fields and as many items in each list, the same figures
// named in each text, the Spanish pages of the ones the English page links,
// and the same code samples. Nothing else would notice a missing item: the
// build does not check types. It fills every figure in too, so a path that
// stats.json does not have fails here with its name. It also refuses a number
// typed by hand, which can be as wrong in one language as in the other.
// Node runs the .ts files itself. Run before every build (see package.json).
import { filled } from "../src/data/home/content.ts";
import { en } from "../src/data/home/en.ts";
import { es } from "../src/data/home/es.ts";
import { typedFigures } from "../src/lib/typed-figures.mjs";

const base = "/arcane-mcp/";
const problems = [];

const figures = (text) => (text.match(/\{[a-zA-Z0-9.]+\}/g) ?? []).sort().join(" ");
const page = (url) => url.replace(/#.*$/, "");
const links = (text) => [...text.matchAll(/href="([^"]+)"/g)].map(([, url]) => url);
const toSpanish = (url) => (url.startsWith(base) ? url.replace(base, `${base}es/`) : url);

function compare(a, b, at) {
	if (typeof a !== typeof b || Array.isArray(a) !== Array.isArray(b)) {
		problems.push(`${at}: ${typeof a} in English, ${typeof b} in Spanish`);
	} else if (typeof a === "string") {
		if (figures(a) !== figures(b)) problems.push(`${at}: figures ${figures(a)} and ${figures(b)}`);
		const name = at.split(".").at(-1);
		const [urlsA, urlsB] = name === "href" ? [[a], [b]] : [links(a), links(b)];
		const want = urlsA.map((url) => page(toSpanish(url))).sort().join(" ");
		const got = urlsB.map(page).sort().join(" ");
		if (want !== got) problems.push(`${at}: links ${got || "none"}, want ${want || "none"}`);
		if (name === "code" && a !== b) problems.push(`${at}: the code samples differ`);
	} else {
		for (const key of new Set([...Object.keys(a), ...Object.keys(b)])) {
			if (at || key !== "locale") compare(a[key] ?? null, b[key] ?? null, at ? `${at}.${key}` : key);
		}
	}
}

compare(en, es, "");
filled(en);
filled(es);
const typed = [...typedFigures(en, "en"), ...typedFigures(es, "es")];
for (const problem of problems) console.error(`landing pages differ at ${problem}`);
for (const problem of typed) {
	console.error(`landing page ${problem}: write the {path} of a figure in src/data/stats.json`);
}
if (problems.length || typed.length) process.exit(1);
console.log("landing pages: English and Spanish are twins, and no figure is typed");
