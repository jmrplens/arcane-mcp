// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

import assert from "node:assert/strict";
import { test } from "node:test";

import { en } from "../data/home/en.ts";
import { es } from "../data/home/es.ts";
import { typedFigures } from "./typed-figures.mjs";

const fields = (node) => typedFigures(node, "en").map((problem) => problem.split(":")[0]);

test("the landing pages type no figure", () => {
	assert.deepEqual(typedFigures(en, "en"), []);
	assert.deepEqual(typedFigures(es, "es"), []);
});

test("the same wrong number in both languages is found in each", () => {
	for (const page of [en, es]) {
		const wrong = structuredClone(page);
		wrong.figures.items[0].value = "540";
		wrong.surfaces.rows[0].tools = "3";
		wrong.surfaces.rows[1].tokens = "~500";
		wrong.safety.kinds[0].value = "300";
		assert.deepEqual(fields(wrong), [
			"en.figures.items.0.value",
			"en.surfaces.rows.0.tools",
			"en.surfaces.rows.1.tokens",
			"en.safety.kinds.0.value",
		]);
	}
});

test("a figure field needs a figure of the file, and only that", () => {
	assert.deepEqual(typedFigures({ value: "~{tokens.dynamic}" }, "en"), []);
	assert.deepEqual(fields({ value: "many" }), ["en.value"]);
	assert.deepEqual(fields({ value: "{actions} of 540" }), ["en.value"]);
});

test("a figure that is no text is refused, whatever the field", () => {
	assert.deepEqual(typedFigures({ value: 540 }, "en"), ["en.value: 540 is typed as a number, not as text"]);
	assert.deepEqual(fields({ items: [{ label: 0 }], href: 1, code: 2 }), ["en.items.0.label", "en.href", "en.code"]);
	assert.deepEqual(fields({ value: "{actions}", href: undefined, note: null }), []);
	const wrong = structuredClone(en);
	wrong.figures.items[0].value = 540;
	assert.deepEqual(fields(wrong), ["en.figures.items.0.value"]);
});

test("a number is found in prose too, through its markup", () => {
	assert.deepEqual(fields({ lead: "All <strong>540</strong> actions" }), ["en.lead"]);
	assert.deepEqual(fields({ items: ["fine", "covers 20 lines"] }), ["en.items.1"]);
	assert.deepEqual(fields({ body: "1:1, and 11:1" }), ["en.body"]);
});

test("code, addresses, ratios and the sample request may have numbers", () => {
	const page = {
		code: "PORT=8080",
		href: "/a/#v2",
		title: "1:1 with the API",
		note: 'See <a href="/a/#v2">it</a>, {e2e.covered} of {e2e.actions}.',
		row: "the last 20 lines of output",
	};
	assert.deepEqual(typedFigures(page, "en"), []);
});
