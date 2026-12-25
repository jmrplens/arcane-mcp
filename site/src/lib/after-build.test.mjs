// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

import { dayOf, finish, scriptHashes, withPolicy } from "./after-build.mjs";

const sha = (text) => `'sha256-${createHash("sha256").update(text).digest("base64")}'`;
const page = (body, foot = "") =>
	`<!DOCTYPE html><html><head><meta charset="utf-8"/><title>t</title></head><body>${body}<footer>${foot}</footer></body></html>`;

test("the scripts a browser runs are hashed as written, and no other", () => {
	const html = page(
		'<script> a() </script><script type="module">b()</script><script TYPE=module>c()\n</script\t\n x>' +
			'<script data-src="y" title="a > b">d()</script><script title="type=\'application/json\' src=x">e()</script>' +
			'<script src="/x.js"></script><script type="application/ld+json">{}</script><script-x>f()</script-x>',
	);
	assert.deepEqual(
		scriptHashes(html),
		[" a() ", "b()", "c()\n", "d()", "e()"].map(sha).sort(),
	);
});

test("the policy goes right after the charset and allows no inline script by name", () => {
	const out = withPolicy(page("<script>a()</script>"), "p");
	assert.ok(
		out.includes(
			`<meta charset="utf-8"/><meta http-equiv="Content-Security-Policy" content="script-src 'self' 'wasm-unsafe-eval' ${sha("a()")}"/><title>`,
		),
	);
	assert.ok(!out.includes("unsafe-inline"));
});

test("a page the policy cannot govern stops the build", () => {
	assert.throws(() => withPolicy("<head></head>", "p"), /p has no <meta charset/);
	assert.throws(() => withPolicy('<script>a()</script><meta charset="utf-8">', "p"), /script before/);
	assert.throws(() => withPolicy(withPolicy(page(""), "p"), "p"), /already has/);
});

test("a page's day is the one its footer shows", () => {
	const time = '<time datetime="2026-12-24T01:02:03.000Z">';
	assert.equal(dayOf(page("", time)), "2026-12-24");
	assert.equal(dayOf(page(time)), undefined);
});

test("the sitemap and the twin take the day of the page", () => {
	const dist = mkdtempSync(join(tmpdir(), "after-build-"));
	try {
		const root = "https://x/base/";
		mkdirSync(join(dist, "faq"));
		writeFileSync(join(dist, "index.html"), page(""));
		writeFileSync(join(dist, "404.html"), page(""));
		writeFileSync(join(dist, "faq/index.html"), page("", '<time datetime="2026-12-24T01:02:03.000Z">'));
		writeFileSync(join(dist, "index.md"), "# H\n\nd\n\nSource: x\n\n---\n");
		writeFileSync(join(dist, "faq/index.md"), "# F\n\nd\n\nSource: x\n\n---\n\nSource: y\n");
		writeFileSync(join(dist, "sitemap-0.xml"), `<url><loc>${root}</loc></url><url><loc>${root}faq/</loc></url>`);
		assert.deepEqual(finish(dist, root), { pages: 3, dated: 1 });
		const read = (name) => readFileSync(join(dist, name), "utf8");
		assert.equal(
			read("sitemap-0.xml"),
			`<url><loc>${root}</loc></url><url><loc>${root}faq/</loc><lastmod>2026-12-24</lastmod></url>`,
		);
		assert.equal(read("faq/index.md"), "# F\n\nd\n\nSource: x\nUpdated: 2026-12-24\n\n---\n\nSource: y\n");
		assert.equal(read("index.md"), "# H\n\nd\n\nSource: x\n\n---\n");
		assert.match(read("404.html"), /Content-Security-Policy/);
	} finally {
		rmSync(dist, { recursive: true });
	}
});
