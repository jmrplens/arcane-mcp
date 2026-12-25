// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// What is written into the built site from the built site itself, so nothing
// has to be kept in step:
//
//   - the date each page shows as its last update (Starlight takes it from
//     git) goes into the sitemap as <lastmod> and into the page's Markdown
//     twin. A page that shows none, such as the home page, gets none.
//   - each page allows its own inline scripts by hash.
//
// About the hashes. The site's response header, one rule for every site of
// docs.jmrp.io, has to allow 'unsafe-inline' scripts: Starlight writes its
// theme, tabs and sidebar code inline, and a static site cannot send a nonce.
// A browser enforces every policy a page has, so a <meta> policy that names
// the hashes of the scripts the page was built with stops one injected later.
// It holds script-src alone; the header decides the rest. A blocked script
// fails in the browser's console and nowhere else: after changing Starlight or
// an inline script, try the search, the theme, the language list, the tabs, a
// copy button and the menu in a real browser.
import { createHash } from "node:crypto";
import { existsSync, readFileSync, readdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

// 'wasm-unsafe-eval' is what Pagefind, the search, needs.
const SOURCES = ["'self'", "'wasm-unsafe-eval'"];
// The values of a start tag may hold a ">" between quotes.
const SCRIPT = /<script((?:\s(?:"[^"]*"|'[^']*'|[^"'>])*)?)>([\s\S]*?)<\/script\b[^>]*>/gi;
const RUNS = /^(?:|module|importmap|speculationrules|(?:text|application)\/(?:java|ecma)script)$/i;
const CHARSET = /<meta charset="utf-8"\s*\/?>/i;

/** A start tag's attribute, or undefined; text inside other values is not one. */
function attribute(attrs, name) {
	for (const [, key, double, single, bare] of attrs.matchAll(
		/([^\s"'=/]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"']+)))?/g,
	)) {
		if (key.toLowerCase() === name) return double ?? single ?? bare ?? "";
	}
	return undefined;
}

/**
 * The hash of each inline script a browser would run, as CSP writes it. A data
 * block, such as JSON-LD, never runs and needs none.
 * @param {string} html
 * @returns {string[]}
 */
export function scriptHashes(html) {
	const hashes = new Set();
	for (const [, attrs, body] of html.matchAll(SCRIPT)) {
		if (attribute(attrs, "src") !== undefined || !RUNS.test(attribute(attrs, "type") ?? "")) continue;
		hashes.add(`'sha256-${createHash("sha256").update(body).digest("base64")}'`);
	}
	return [...hashes].sort();
}

/**
 * The page with its policy, right after the charset: a policy governs only
 * what the parser meets after it. A page it cannot go into stops the build.
 * @param {string} html
 * @param {string} name for the error
 */
export function withPolicy(html, name) {
	if (/http-equiv=["']?content-security-policy/i.test(html)) {
		throw new Error(`${name} already has a CSP meta element`);
	}
	const charset = CHARSET.exec(html);
	if (!charset) throw new Error(`${name} has no <meta charset="utf-8">`);
	const at = charset.index + charset[0].length;
	if (/<script/i.test(html.slice(0, at))) throw new Error(`${name} has a script before its charset`);
	const policy = ["script-src", ...SOURCES, ...scriptHashes(html)].join(" ");
	return `${html.slice(0, at)}<meta http-equiv="Content-Security-Policy" content="${policy}"/>${html.slice(at)}`;
}

/** The day a page says it last changed, or undefined. */
export const dayOf = (html) =>
	/<time datetime="(\d{4}-\d{2}-\d{2})T/.exec(html.slice(html.lastIndexOf("<footer")))?.[1];

/**
 * A sitemap with the day of each page that has one.
 * @param {string} xml
 * @param {(url: string) => string | undefined} day
 */
export const withLastmod = (xml, day) =>
	xml.replace(/<loc>([^<]+)<\/loc>/g, (loc, url) => {
		const date = day(url);
		return date ? `${loc}<lastmod>${date}</lastmod>` : loc;
	});

/** A twin with the day of its page under its Source line. */
export const withUpdated = (markdown, day) =>
	markdown.replace(/^Source: .*$/m, (source) => (day ? `${source}\nUpdated: ${day}` : source));

/**
 * @param {string} dist the built site's directory
 * @param {string} root the site's address, ending in a slash
 */
export function finish(dist, root) {
	const files = readdirSync(dist, { recursive: true }).map((name) => String(name).replaceAll("\\", "/"));
	/** @type {Map<string, string | undefined>} */
	const days = new Map();
	for (const name of files.filter((file) => file.endsWith(".html"))) {
		const html = readFileSync(join(dist, name), "utf8");
		const route = name.replace(/index\.html$/, "");
		days.set(root + route, dayOf(html));
		writeFileSync(join(dist, name), withPolicy(html, name));
		const twin = join(dist, `${route}index.md`);
		if (route !== name && existsSync(twin)) {
			writeFileSync(twin, withUpdated(readFileSync(twin, "utf8"), dayOf(html)));
		}
	}
	for (const name of files.filter((file) => /^sitemap-\d+\.xml$/.test(file))) {
		const file = join(dist, name);
		writeFileSync(file, withLastmod(readFileSync(file, "utf8"), (url) => days.get(url)));
	}
	return { pages: days.size, dated: [...days.values()].filter(Boolean).length };
}

/**
 * The integration. It goes after Starlight's, which writes the sitemap and the
 * search index when the build is done, and must be the last to write HTML.
 * @param {string} root
 * @returns {import("astro").AstroIntegration}
 */
export const afterBuild = (root) => ({
	name: "after-build",
	hooks: {
		"astro:build:done": ({ dir, logger }) => {
			const { pages, dated } = finish(fileURLToPath(dir), root);
			logger.info(`${pages} pages allow their own inline scripts; ${dated} dated in the sitemap`);
		},
	},
});
