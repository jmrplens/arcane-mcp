// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Checks the built site (dist/) for what no validator of HTML looks at and
// nobody would see missing in a browser:
//
//   - each page has one <h1>, first in its content, and no heading level is
//     skipped; every link and button has a name, every <nav> a label;
//   - each page has its Markdown twin (index.md beside index.html), links it,
//     and dates it as it dates itself; no twin has lost its page;
//   - no page or twin shows a figure's name (%%actions%%) in its text;
//   - each page allows its inline scripts by hash;
//   - each page has its structured data whole: one graph that parses, whose
//     references find their node, about that page and in its language, with
//     the maintainer by his own identifier; the FAQ's has the page's
//     questions; what a home page offers to be read aloud is on it; the 404
//     page has none;
//   - the pages say the same of each thing they share: the two home pages
//     write the software, its source code, the site and the maintainer the
//     same, to the byte, and no other page says anything else of them.
//
// Run after a build: pnpm run check (CI's site job does, and pages.yml
// before it publishes).
import { existsSync, readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { Parser, StaticConfigLoader } from "html-validate";
import { dayOf, scriptHashes } from "../src/lib/after-build.mjs";
import { PERSON_ID } from "../src/lib/canonical-person.mjs";
import { outsideCode } from "../src/lib/markdown.mjs";
import { dataProblems, graphOf, sharedProblems } from "../src/lib/structured-data.mjs";

const root = "https://docs.jmrp.io/arcane-mcp/";
const dist = fileURLToPath(new URL("../dist/", import.meta.url));
const problems = [];
const config = await new StaticConfigLoader().getConfigFor("index.html");

/** The text of the first element a CSS selector finds. It parses the page, so only the pages that ask pay. */
const textIn = (html) => {
	let tree;
	return (selector) => (tree ??= new Parser(config).parseHtml(html)).querySelector(selector)?.textContent;
};

/** A name for assistive technology, as far as the markup says. */
function named(attrs, inner) {
	const text = inner.replace(/<[^>]+>|&[a-z#0-9]+;/gi, " ").trim();
	return Boolean(text) || /\s(?:aria-label(?:ledby)?|title)="[^"]+"/.test(attrs) || /<img[^>]*\salt="[^"]+"/.test(inner);
}

function checkOutline(html, report) {
	const main = html.slice(html.indexOf("<main"), html.indexOf("</main>"));
	const levels = [...main.matchAll(/<h([1-6])[\s>]/g)].map(([, level]) => Number(level));
	if (levels[0] !== 1) report(`the first heading is h${levels[0]}, not h1`);
	if (levels.filter((level) => level === 1).length !== 1) report("there is not exactly one h1");
	levels.forEach((level, i) => {
		if (i && level > levels[i - 1] + 1) report(`h${level} follows h${levels[i - 1]}`);
	});
	for (const [, attrs] of html.matchAll(/<nav\b([^>]*)>/g)) {
		if (!/\saria-label(?:ledby)?=/.test(attrs)) report("a <nav> has no label");
	}
	for (const [tag, , attrs, inner] of html.matchAll(/<(a|button)(\b[^>]*)>([\s\S]*?)<\/\1>/g)) {
		if (!named(attrs, inner)) report(`no name on ${tag.slice(0, 100)}`);
	}
}

function checkTwin(html, route, report) {
	const file = join(dist, route, "index.md");
	if (!existsSync(file)) {
		report("no Markdown twin (index.md)");
		return;
	}
	if (!html.includes(`type="text/markdown" href="/arcane-mcp/${route}index.md"`)) report("its twin is not linked");
	const text = readFileSync(file, "utf8");
	const day = dayOf(html);
	const head = `\n\nSource: ${root}${route}\n${day ? `Updated: ${day}\n` : ""}\n---\n\n`;
	const at = text.indexOf(head);
	if (!/^# \S/.test(text) || at < 0 || !text.slice(at + head.length).trim()) {
		report("its twin does not open with title, description, source and date, or is empty");
	}
	outsideCode(text, (part) => {
		if (part.includes("%%")) report(`its twin shows a figure's name: ${part.trim().slice(0, 80)}`);
		if (/\]\(\//.test(part)) report(`its twin has a link without the site: ${part.trim().slice(0, 80)}`);
		return part;
	});
}

const files = readdirSync(dist, { recursive: true }).map((name) => String(name).replaceAll("\\", "/"));
const pages = files.filter((name) => name.endsWith(".html"));
const graphs = new Map();
for (const name of pages) {
	const html = readFileSync(join(dist, name), "utf8");
	const report = (problem) => problems.push(`${name}: ${problem}`);
	checkOutline(html, report);
	const policy = /<meta charset="utf-8"\/?><meta http-equiv="Content-Security-Policy" content="([^"]*)"/.exec(html)?.[1];
	if (!policy) report("no policy for its scripts");
	else if (scriptHashes(html).some((hash) => !policy.includes(hash))) report("its policy lacks one of its scripts");
	if (/%%[a-z]/.test(html.replace(/<(pre|code)\b[\s\S]*?<\/\1>/g, ""))) report("it shows a figure's name");
	if (name.endsWith("index.html")) {
		const route = name.replace(/index\.html$/, "");
		checkTwin(html, route, report);
		dataProblems(html, { route, personId: PERSON_ID, textAt: textIn(html) }).forEach(report);
		graphs.set(route, graphOf(html).graph);
	} else if (html.includes("application/ld+json")) report("it has structured data and is no page of the site");
}
problems.push(...sharedProblems(graphs, PERSON_ID));
for (const name of files.filter((file) => file.endsWith("index.md"))) {
	if (!pages.includes(name.replace(/md$/, "html"))) problems.push(`${name}: a twin with no page`);
}
if (pages.length < 100) problems.push(`only ${pages.length} pages in dist/: build the site first`);

for (const problem of problems) console.error(problem);
if (problems.length) process.exit(1);
console.log(`built site: ${pages.length} pages with their outline, names, twins, script policy and structured data in order`);
