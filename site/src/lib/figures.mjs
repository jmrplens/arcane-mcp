// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// The figures of src/data/stats.json, which cmd/gen_site_stats counts from the
// code (make gen-site-stats), and how a page writes one instead of typing it:
//
//   - a Markdown page, in its text or its description: %%actions%%,
//     %%tokens.meta%%, the figure's path in the file between %% signs. The
//     build replaces them (remarkFigures and src/routeData.ts), and so does a
//     page's Markdown twin. Code is left as written.
//   - the landing pages' text (src/data/home): {actions}, see content.ts there.
//
// A path the file does not have stops the build.
import stats from "../data/stats.json" with { type: "json" };
import { outsideCode } from "./markdown.mjs";

const isoDate = /^\d{4}-\d{2}-\d{2}$/;
const token = /%%([a-z][a-zA-Z0-9.]*)%%/g;

/**
 * One figure, written as the locale writes numbers and dates.
 * @param {string} path
 * @param {string} locale "en" or "es"
 * @returns {string}
 */
export function figure(path, locale) {
	/** @type {unknown} */
	let value = stats;
	for (const key of path.split(".")) {
		value = Object(value) === value && Object.hasOwn(value, key) ? value[key] : undefined;
	}
	const spanish = locale === "es";
	if (typeof value === "number") return value.toLocaleString(spanish ? "es-ES" : "en-US");
	if (typeof value !== "string") throw new Error(`stats.json has no figure ${path}`);
	if (!isoDate.test(value)) return value;
	return new Date(value).toLocaleDateString(spanish ? "es-ES" : "en-GB", {
		day: "numeric",
		month: "long",
		year: "numeric",
		timeZone: "UTC",
	});
}

/**
 * A line of text with its %%figures%% written in.
 * @param {string} text
 * @param {string} locale
 */
export const fillText = (text, locale) => text.replace(token, (_, path) => figure(path, locale));

/**
 * Markdown source with the figures outside code written in.
 * @param {string} markdown
 * @param {string} locale
 */
export const fillMarkdown = (markdown, locale) =>
	outsideCode(markdown, (text) => fillText(text, locale));

/** The remark plugin: the same, on the tree a page is built from. */
export function remarkFigures() {
	return (tree, file) => {
		const path = (file.history?.[0] ?? "").replaceAll("\\", "/");
		const locale = path.includes("/docs/es/") ? "es" : "en";
		(function visit(node) {
			if (node.type === "text") node.value = fillText(node.value, locale);
			node.children?.forEach(visit);
		})(tree);
	};
}
