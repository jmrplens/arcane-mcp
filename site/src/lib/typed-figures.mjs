// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Finds the numbers typed by hand in a landing page's text (src/data/home),
// where every figure is to be a {path} of ../data/stats.json. Comparing the
// two languages does not find one that is wrong in both.
const placeholder = /\{[a-zA-Z0-9.]+\}/g;

/** The fields that are a figure and nothing else. */
const figureFields = new Set(["value", "tools", "tokens"]);

/** The fields a number may be typed in: code samples and addresses. */
const verbatimFields = new Set(["code", "href"]);

/** Numbers that count nothing the site counts: a ratio, a sample request. */
const notFigures = /\b1:1\b|\b20 (?:lines of output|líneas de salida)\b/g;

/**
 * What is wrong with the numbers of a landing page, one line per field.
 * @param {unknown} node the page's content, or a part of it
 * @param {string} at where node is: "en", "en.figures.items.0.value"
 * @returns {string[]}
 */
export function typedFigures(node, at) {
	const name = at.split(".").at(-1) ?? "";
	if (typeof node === "string") {
		if (verbatimFields.has(name)) return [];
		const typed = node
			.replace(placeholder, "")
			.replace(/<[^>]*>/g, " ")
			.replace(notFigures, "");
		if (/\d/.test(typed)) return [`${at}: a number is typed in ${JSON.stringify(node)}`];
		if (figureFields.has(name) && node.search(placeholder) < 0) {
			return [`${at}: ${JSON.stringify(node)} names no {figure}`];
		}
		return [];
	}
	// Every leaf is text: the build does not check types, and a number or a
	// boolean has no entries to look into.
	if (node !== undefined && typeof node !== "object") {
		return [`${at}: ${node} is typed as a ${typeof node}, not as text`];
	}
	return Object.entries(node ?? {}).flatMap(([key, value]) => typedFigures(value, `${at}.${key}`));
}
