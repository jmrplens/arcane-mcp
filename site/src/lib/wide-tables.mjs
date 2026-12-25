// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Finds the tables that do not fit where they are read and lets them stack.
//
// Starlight gives a table that is too wide a scroll bar of its own, so on a
// phone the text column of a parameter table is a few words wide or off the
// screen, and the configuration table is cut even on a desktop. The rows of
// those tables are records (one variable, one parameter), and a record reads
// well as a block of label and value. src/styles/tables.css turns them into
// that when the column is narrower than usual. CSS cannot ask whether a table
// needs it, nor name a cell's column, so this rehype plugin, taken from
// gitlab-mcp-server's site, does both while the page is built:
//
//   - it wraps the table in <div class="stacks">, or "stacks stacks-always"
//     when it cannot fit the full column either;
//   - it puts the column's heading on each cell, as data-label;
//   - it writes the ARIA role each element already has, because `display:
//     block` on a table's elements takes their roles away.
//
// A table whose cells are all short is a comparison (the e2e coverage matrix):
// it keeps its columns, and its scroll bar where it needs one.

// The numbers are gitlab-mcp-server's, which measured them on pages of the same
// Starlight, column and type size; only the gap is this site's own.
const COLUMN_PX = 45 * 16; // Starlight's --sl-content-width
const CHAR_PX = 7.5;
const GAP_PX = 24; // between two columns, as src/styles/tables.css sets it
/** Longest cell, in characters, up to which a table needs no help. */
const SHORT = 60;
/** What a column of prose takes before it wraps, in characters. */
const COMFORTABLE = 24;
/** A word this long makes its column too wide for a phone by itself. */
const UNBREAKABLE = 22;

const longestWord = (text) => Math.max(...text.split(/\s+/).map((word) => word.length));

/**
 * Whether a table should stack: "" never, "narrow" when the column is
 * narrower than usual, "always" when the usual one does not hold it either.
 * @param {string[][]} rows the text of each cell, the header row first
 * @returns {"" | "narrow" | "always"}
 */
export function classify(rows) {
	const columns = rows[0].map((_, i) => rows.map((row) => row[i] ?? ""));
	if (columns.length < 2) return "";
	const words = columns.map((cells) => Math.max(...cells.map(longestWord)));
	if (Math.max(...words) < UNBREAKABLE) {
		const longest = Math.max(...rows.slice(1).flatMap((row) => row.slice(1).map((cell) => cell.length)));
		if (columns.length < 3 || longest < SHORT) return "";
	}
	const chars = columns.map((cells, i) =>
		Math.max(words[i], Math.min(COMFORTABLE, Math.max(...cells.map((cell) => cell.length)))),
	);
	const width = chars.reduce((sum, n) => sum + n * CHAR_PX, GAP_PX * (columns.length - 1));
	return width > COLUMN_PX ? "always" : "narrow";
}

const textOf = (node) => node.value ?? (node.children ?? []).map(textOf).join("");
const elements = (node, ...names) => node.children.filter((child) => names.includes(child.tagName));

/** The wrapper of one table, or undefined when it stays as it is. */
function stacked(table) {
	const groups = elements(table, "thead", "tbody");
	const rows = groups.flatMap((group) => elements(group, "tr"));
	if (rows.length < 2) return undefined;
	const text = rows.map((row) => elements(row, "th", "td").map((cell) => textOf(cell).trim()));
	const verdict = classify(text);
	if (!verdict) return undefined;

	table.properties.role = "table";
	for (const group of groups) group.properties.role = "rowgroup";
	rows.forEach((row, r) => {
		row.properties.role = "row";
		elements(row, "th", "td").forEach((cell, c) => {
			if (r === 0) Object.assign(cell.properties, { role: "columnheader", scope: "col" });
			else Object.assign(cell.properties, { role: "cell", dataLabel: text[0][c] });
		});
	});
	const className = verdict === "always" ? ["stacks", "stacks-always"] : ["stacks"];
	return { type: "element", tagName: "div", properties: { className }, children: [table] };
}

export function rehypeWideTables() {
	return function visit(node) {
		node.children?.forEach((child, i) => {
			if (child.tagName === "table") node.children[i] = stacked(child) ?? child;
			else visit(child);
		});
	};
}
