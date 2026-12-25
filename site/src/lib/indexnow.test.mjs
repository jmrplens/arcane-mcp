// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { copyFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

import { changed, live, manifest, submit } from "../../scripts/indexnow.mjs";

const site = "https://docs.jmrp.io/arcane-mcp/";
const faq = `${site}faq/`;
const twin = ({ title = "FAQ", description = "Answers", day = "2026-12-24", text = "Yes." } = {}) =>
	`# ${title}\n\n${description}\n\nSource: ${faq}\nUpdated: ${day}\n\n---\n\n${text}\n`;

/** A directory whose dist is a build with the home page and an FAQ. */
function build(t, markdown = twin(), pages = [site, faq], html = "") {
	const root = realpathSync(mkdtempSync(join(tmpdir(), "indexnow-")));
	t.after(() => rmSync(root, { recursive: true }));
	const dist = join(root, "dist");
	mkdirSync(join(dist, "faq"), { recursive: true });
	writeFileSync(join(dist, "sitemap-index.xml"), `<sitemap><loc>${site}sitemap-0.xml</loc></sitemap>`);
	writeFileSync(join(dist, "sitemap-0.xml"), pages.map((url) => `<url><loc>${url}</loc></url>`).join(""));
	writeFileSync(join(dist, "index.md"), `# Home\n\nd\n\nSource: ${site}\n\n---\n\nText\n`);
	writeFileSync(join(dist, "faq/index.md"), markdown);
	writeFileSync(join(dist, "faq/index.html"), html);
	return root;
}

/** The manifest of that build. */
const built = (...args) => manifest(join(build(...args), "dist"));

test("a page changes with its title, its description and its text", (t) => {
	const before = built(t);
	assert.deepEqual(Object.keys(before), [site, faq]);
	for (const edit of [{ title: "Questions" }, { description: "More" }, { text: "No." }, { text: "Yes.\nUpdated: today" }]) {
		assert.deepEqual(changed(built(t, twin(edit)), before), [faq], JSON.stringify(edit));
	}
});

test("a page does not change with its date or its HTML", (t) => {
	const html = '<script src="/_astro/new.js"></script><script type="application/ld+json">{"@type":"Person"}</script>';
	assert.deepEqual(changed(built(t, twin({ day: "2027-01-01" }), [site, faq], html), built(t)), []);
});

test("a sitemap with no page stops, so that no page is sent as gone", (t) => {
	assert.throws(() => built(t, twin(), []), /no page/);
});

test("new, changed and gone pages are sent, and with `all` every page", () => {
	const now = { [site]: "1", [faq]: "2", [`${site}new/`]: "3" };
	const before = { [site]: "1", [faq]: "old", [`${site}gone/`]: "4" };
	assert.deepEqual(changed(now, before), [faq, `${site}new/`, `${site}gone/`]);
	assert.deepEqual(changed(now, before, true), [site, faq, `${site}new/`, `${site}gone/`]);
	assert.deepEqual(changed(now, {}), Object.keys(now));
});

const foreign = [
	"https://evil.example/arcane-mcp/",
	"https://docs.jmrp.io/gitlab-mcp-server/",
	"https://docs.jmrp.io/arcane-mcp/../gitlab-mcp-server/",
	"https://docs.jmrp.io/arcane-mcp/%2e%2e/gitlab-mcp-server/",
	"https://docs.jmrp.io/arcane-mcp/\n::error::x",
	"0",
];

test("only this site's pages are listed or sent, whatever the live manifest names", async () => {
	assert.deepEqual(changed({ [faq]: "1" }, Object.fromEntries(foreign.map((url) => [url, "x"]))), [faq]);
	const sent = [];
	const post = async (_, { body }) => {
		sent.push(JSON.parse(body).urlList);
		return { ok: true };
	};
	await submit([...foreign, faq], "k", { post });
	await submit(foreign, "k", { post });
	assert.deepEqual(sent, [[faq]]);
});

test("a live manifest that cannot be read makes every page new", async () => {
	const pages = { [site]: "1", [faq]: "2" };
	const answers = {
		404: async () => new Response(JSON.stringify(pages), { status: 404 }),
		"no JSON": async () => new Response("<html>"),
		null: async () => new Response("null"),
		"a list": async () => new Response("[1]"),
		"a text": async () => new Response('"text"'),
		"too long": async () => Response.json({ ...pages, [`${site}${"x".repeat(100_000)}/`]: "3" }),
		"no network": async () => {
			throw new TypeError("fetch failed");
		},
	};
	for (const [name, get] of Object.entries(answers)) {
		assert.deepEqual(changed(pages, await live(get)), [site, faq], name);
	}
	let asked;
	const get = async (url, { signal }) => {
		asked = url;
		assert.ok(signal instanceof AbortSignal, "no time limit");
		return Response.json(pages);
	};
	assert.deepEqual(await live(get), pages);
	assert.match(asked, /^https:\/\/docs\.jmrp\.io\/arcane-mcp\/indexnow\.json\?\d+$/);
});

test("the pages are sent once, with the key's file at the root of the domain", async () => {
	const requests = [];
	const post = async (url, { method, headers, body, signal }) => {
		assert.ok(signal instanceof AbortSignal, "no time limit");
		requests.push({ url, method, type: headers["content-type"], body: JSON.parse(body) });
		return new Response("", { status: 202 });
	};
	assert.equal(await submit([faq], "k", { post }), undefined);
	const body = { host: "docs.jmrp.io", key: "k", keyLocation: "https://docs.jmrp.io/k.txt", urlList: [faq] };
	assert.deepEqual(requests, [
		{ url: "https://api.indexnow.org/IndexNow", method: "POST", type: "application/json; charset=utf-8", body },
	]);
});

test("a refusal and a network error are tried three times and reported without the key", async () => {
	const key = "the-key";
	const refusal = async () => new Response(key, { status: 403 });
	const failure = async () => {
		throw new TypeError(key, { cause: { code: "ECONNREFUSED" } });
	};
	const timeout = async () => {
		throw new DOMException(key, "TimeoutError");
	};
	for (const [answer, want] of [[refusal, "HTTP 403"], [failure, "ECONNREFUSED"], [timeout, "TimeoutError"]]) {
		const waits = [];
		let calls = 0;
		const post = () => (calls++, answer());
		assert.equal(await submit([faq], key, { post, wait: async (ms) => waits.push(ms) }), want);
		assert.equal(calls, 3);
		assert.deepEqual(waits, [10_000, 30_000]);
	}
	const answers = [500, 200];
	const post = async () => new Response("", { status: answers.shift() });
	assert.equal(await submit([faq], key, { post, wait: async () => {} }), undefined);
});

// Loaded before the script: every request gets the answer in the environment,
// its body is kept in the file `sent`, and a pause takes no time.
const offline = `
import { writeFileSync } from "node:fs";
import { syncBuiltinESMExports } from "node:module";
import timers from "node:timers/promises";
globalThis.fetch = async (url, { body }) => {
	if (body) writeFileSync("sent", body);
	return new Response(process.env.ANSWER, { status: Number(process.env.STATUS ?? 200) });
};
timers.setTimeout = async () => {};
syncBuiltinESMExports();
`;

/** Runs a command of the script, as pages.yml does, on the build in root. */
function run(root, command, env) {
	mkdirSync(join(root, "scripts"), { recursive: true });
	const script = join(root, "scripts/indexnow.mjs");
	copyFileSync(fileURLToPath(new URL("../../scripts/indexnow.mjs", import.meta.url)), script);
	const preload = `data:text/javascript,${encodeURIComponent(offline)}`;
	const { status, stdout, stderr } = spawnSync(process.execPath, ["--import", preload, script, command], {
		cwd: root,
		env,
		encoding: "utf8",
	});
	assert.equal(status, 0, stderr);
	return stdout + stderr;
}

test("`list` gives the job its output and leaves the manifest in the site", (t) => {
	const root = build(t);
	const pages = manifest(join(root, "dist"));
	const gone = `${site}gone/`;
	const env = { GITHUB_OUTPUT: join(root, "output"), ANSWER: JSON.stringify({ ...pages, [faq]: "old", [gone]: "4" }) };
	run(root, "list", { ...env, INDEXNOW_ALL: "false" });
	assert.deepEqual(JSON.parse(readFileSync(join(root, "dist/indexnow.json"), "utf8")), pages);
	run(root, "list", { ...env, INDEXNOW_ALL: "true" });
	const lines = [[faq, gone], [site, faq, gone]].map((urls) => `urls=${JSON.stringify(urls)}\n`);
	assert.equal(readFileSync(env.GITHUB_OUTPUT, "utf8"), lines.join(""));
});

test("`submit` sends the job's list, and a refusal is a warning without the key", (t) => {
	const root = build(t);
	const env = { INDEXNOW_KEY: "the-key", URLS: JSON.stringify([faq]), ANSWER: "the-key" };
	assert.equal(run(root, "submit", { ...env, URLS: "" }), "0 pages sent\n");
	assert.ok(!existsSync(join(root, "sent")));
	assert.equal(run(root, "submit", env), "1 pages sent\n");
	const { key, urlList } = JSON.parse(readFileSync(join(root, "sent"), "utf8"));
	assert.deepEqual([key, urlList], ["the-key", [faq]]);
	const refused = run(root, "submit", { ...env, STATUS: "403" });
	assert.equal(refused, "::warning title=IndexNow::1 pages were not sent: HTTP 403\n");
});
