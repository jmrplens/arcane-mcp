// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Tells IndexNow (Bing, Yandex and others) which pages a deploy changed.
// pages.yml runs it twice:
//
//   node scripts/indexnow.mjs list     after the build: gives the job's output
//     `urls` the pages that are new, changed or gone since the site now live,
//     and leaves dist/indexnow.json, which the next build compares with
//   node scripts/indexnow.mjs submit   after the deploy: sends them
//
// What a page says is its Markdown twin (index.md: title, description, text)
// without its date. An asset's new hash or the maintainer's data is not in
// it, so neither makes a page look changed.
//
// It uses Node alone: the job that holds the key installs nothing.
import { createHash } from "node:crypto";
import { appendFileSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import { fileURLToPath } from "node:url";

const SITE = "https://docs.jmrp.io/arcane-mcp/";
const MANIFEST = "indexnow.json";
const API = "https://api.indexnow.org/IndexNow";

/** Whether an address, as written, is one of this site's. */
const ours = (url) => URL.canParse(url) && new URL(url).href === url && url.startsWith(SITE);

/**
 * Each page of the built sitemap with a digest of what it says.
 * @param {string} dist
 * @returns {Record<string, string>}
 */
export function manifest(dist) {
	const read = (url, name = "") => readFileSync(join(dist, url.slice(SITE.length), name), "utf8");
	const locs = (xml) => [...xml.matchAll(/<loc>([^<]+)<\/loc>/g)].map(([, url]) => url);
	const pages = locs(read(SITE, "sitemap-index.xml")).flatMap((sitemap) => locs(read(sitemap)));
	// Without this every live page would be sent as gone.
	if (!pages.length) throw new Error("the sitemap lists no page");
	return Object.fromEntries(
		pages.map((url) => {
			const said = read(url, "index.md").replace(/^(Source: .*)\nUpdated: .*$/m, "$1");
			return [url, createHash("sha256").update(said).digest("hex")];
		}),
	);
}

/** The manifest now live, or an empty one, which makes every page new. */
export async function live(get = fetch) {
	try {
		// The query gets past a copy in the CDN's cache.
		const response = await get(`${SITE}${MANIFEST}?${Date.now()}`, { signal: AbortSignal.timeout(30_000) });
		if (!response.ok) throw new Error(`HTTP ${response.status}`);
		const text = await response.text();
		// Its addresses go to the later job in one environment variable, which
		// Linux holds to 128 KiB: longer, and that job could not start.
		if (text.length > 100_000) throw new Error("it is too long");
		return Object(JSON.parse(text));
	} catch (error) {
		console.log(`No manifest to compare with (${error.message}): every page is new.`);
		return {};
	}
}

/**
 * The pages to send: new, changed and gone, or with `all` every page and
 * those gone.
 * @param {Record<string, string>} built
 * @param {Record<string, string>} before
 */
export const changed = (built, before, all = false) =>
	[...new Set([...Object.keys(built), ...Object.keys(before)])].filter(
		(url) => ours(url) && (all || built[url] !== before[url]),
	);

/**
 * Sends the pages, in three attempts.
 * @param {string[]} urls
 * @param {string} key
 * @returns {Promise<string | undefined>} why it could not, without the key
 */
export async function submit(urls, key, { post = fetch, wait = sleep } = {}) {
	const urlList = urls.filter(ours);
	if (!urlList.length) return undefined;
	const { host, origin } = new URL(SITE);
	// The key's file is at the root of the domain, served by another repository.
	const body = JSON.stringify({ host, key, keyLocation: `${origin}/${key}.txt`, urlList });
	const headers = { "content-type": "application/json; charset=utf-8" };
	let problem;
	for (const pause of [0, 10_000, 30_000]) {
		if (pause) await wait(pause);
		try {
			const response = await post(API, { method: "POST", headers, body, signal: AbortSignal.timeout(30_000) });
			if (response.ok) return undefined;
			problem = `HTTP ${response.status}`;
		} catch (error) {
			problem = error.cause?.code ?? error.name;
		}
	}
	return problem;
}

// Not import.meta.main: an older Node, such as a runner's own, may lack it.
if (process.argv[1] === fileURLToPath(import.meta.url)) {
	const { GITHUB_OUTPUT, INDEXNOW_ALL, INDEXNOW_KEY, URLS } = process.env;
	if (process.argv[2] === "list") {
		const dist = fileURLToPath(new URL("../dist/", import.meta.url));
		const built = manifest(dist);
		const urls = changed(built, await live(), INDEXNOW_ALL === "true");
		console.log([`${urls.length} pages to send`, ...urls].join("\n"));
		// The manifest last: without it the next build sends every page.
		if (GITHUB_OUTPUT) appendFileSync(GITHUB_OUTPUT, `urls=${JSON.stringify(urls)}\n`);
		writeFileSync(join(dist, MANIFEST), JSON.stringify(built));
	} else {
		const urls = JSON.parse(URLS || "[]");
		const problem = await submit(urls, INDEXNOW_KEY);
		if (problem) console.log(`::warning title=IndexNow::${urls.length} pages were not sent: ${problem}`);
		else console.log(`${urls.length} pages sent`);
	}
}
