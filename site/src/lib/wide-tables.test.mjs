// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

import { classify, rehypeWideTables } from "./wide-tables.mjs";

const prose = "x ".repeat(40).trim();

test("a table of records stacks, a table of short cells does not", () => {
	assert.equal(classify([["Field", "Required", "Notes"], ["a", "yes", prose]]), "narrow");
	assert.equal(classify([["Field", "Required", "Notes"], ["a", "yes", "short"]]), "");
	// Two columns of prose have room to wrap; the first cell is the heading.
	assert.equal(classify([["Field", "Notes"], ["a", prose]]), "");
	assert.equal(classify([["Field", "A", "B"], [prose, "a", "b"]]), "");
	assert.equal(classify([["Only"], ["x".repeat(40)]]), "");
});

test("a word too long for a phone is reason enough", () => {
	assert.equal(classify([["Resource", "What"], ["x".repeat(22), "b"]]), "narrow");
	assert.equal(classify([["Resource", "What"], ["x".repeat(21), "b"]]), "");
});

test("a table wider than the column stacks at every width", () => {
	// 720 px less one gap of 24 is 92.8 characters, 24 of them for the prose.
	assert.equal(classify([["A", "B"], ["x".repeat(68), prose]]), "narrow");
	assert.equal(classify([["A", "B"], ["x".repeat(69), prose]]), "always");
});

test("the table of domains keeps its columns on a desktop in both languages", () => {
	for (const locale of ["", "es/"]) {
		const page = new URL(`../content/docs/${locale}reference/tools/index.md`, import.meta.url);
		const text = readFileSync(page, "utf8").replace(/\[([^\]]*)\]\([^)]*\)/g, "$1").replace(/[`*]/g, "");
		const rows = [...text.matchAll(/^\| (.+) \|$/gm)].map(([, row]) => row.split(" | "));
		assert.ok(rows.length > 50, `${locale}: ${rows.length} rows`);
		// The second row is the one of dashes.
		assert.equal(classify(rows.toSpliced(1, 1)), "narrow", `${locale}reference/tools/`);
	}
});

const element = (tagName, ...children) => ({ type: "element", tagName, properties: {}, children });
const cells = (tag, ...texts) => element("tr", ...texts.map((value) => element(tag, { type: "text", value })));
const tableOf = (...rows) =>
	element("table", element("thead", cells("th", "Name", "Kind", "Notes")), element("tbody", ...rows));

test("the plugin wraps the table, labels its cells and restates its roles", () => {
	const table = tableOf(cells("td", "a", "read", prose));
	const tree = { type: "root", children: [element("section", table)] };
	rehypeWideTables()(tree);
	const [wrapper] = tree.children[0].children;
	assert.deepEqual(wrapper.properties.className, ["stacks"]);
	assert.equal(wrapper.children[0], table);
	const [head, body] = table.children;
	assert.equal(table.properties.role, "table");
	assert.equal(body.properties.role, "rowgroup");
	assert.deepEqual(head.children[0].children[1].properties, { role: "columnheader", scope: "col" });
	assert.equal(body.children[0].properties.role, "row");
	assert.deepEqual(
		body.children[0].children.map((cell) => cell.properties.dataLabel),
		["Name", "Kind", "Notes"],
	);
});

test("the plugin leaves other tables as they are", () => {
	for (const table of [tableOf(cells("td", "a", "read", "b")), tableOf()]) {
		const tree = { type: "root", children: [table] };
		rehypeWideTables()(tree);
		assert.equal(tree.children[0], table);
		assert.deepEqual(table.properties, {});
	}
});
