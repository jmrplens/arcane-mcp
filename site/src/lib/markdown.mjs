// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Reading and changing Markdown source with its code left alone. What is code
// is what the parser that builds the pages says it is (remark, with GFM, and
// with MDX for an .mdx page), so a page and its Markdown twin agree on it.
import remarkGfm from "remark-gfm";
import remarkMdx from "remark-mdx";
import remarkParse from "remark-parse";
import { unified } from "unified";

const parser = unified().use(remarkParse).use(remarkGfm).freeze();
const mdxParser = unified().use(remarkParse).use(remarkGfm).use(remarkMdx).freeze();

/** The nodes of some types, in the order of the source. */
function find(markdown, types, mdx = false) {
	const found = [];
	(function visit(node) {
		if (types.includes(node.type)) found.push(node);
		else node.children?.forEach(visit);
	})((mdx ? mdxParser : parser).parse(markdown));
	return found;
}

/**
 * The source with one function applied to the text of the nodes and another to
 * the text between them.
 */
function rewrite(markdown, nodes, inside, outside) {
	let out = "";
	let at = 0;
	for (const { position } of nodes) {
		out += outside(markdown.slice(at, position.start.offset));
		at = position.end.offset;
		out += inside(markdown.slice(position.start.offset, at));
	}
	return out + outside(markdown.slice(at));
}

const same = (text) => text;

/**
 * The lines of a document.
 * @param {string} markdown
 * @param {boolean} mdx whether it is the source of an .mdx page
 * @returns {{ line: string, code: boolean, text: string }[]} code: the line is
 *   in a code block, fences included; text: the line without its code spans
 */
export function lines(markdown, mdx = false) {
	const nodes = find(markdown, ["code", "inlineCode"], mdx);
	const blocks = nodes.filter(({ type }) => type === "code").map(({ position }) => position);
	const spans = nodes.filter(({ type }) => type === "inlineCode");
	const texts = rewrite(markdown, spans, (span) => span.replace(/[^\n]/g, ""), same).split("\n");
	return markdown.split("\n").map((line, i) => ({
		line,
		code: blocks.some(({ start, end }) => start.line <= i + 1 && i + 1 <= end.line),
		text: texts[i],
	}));
}

/**
 * A document with change applied to its text and not to its code. change gets
 * each stretch between two pieces of code, which can be many lines.
 * @param {string} markdown
 * @param {(text: string) => string} change
 */
export const outsideCode = (markdown, change) =>
	rewrite(markdown, find(markdown, ["code", "inlineCode"]), same, change);

const INLINE = new Set(["paragraph", "heading", "strong", "emphasis", "delete", "link"]);

/** The words of a node without its markup. One this does not know stops the build. */
function words(node) {
	const { type, value, children } = node;
	if (type === "text" || type === "inlineCode" || type === "code") return value;
	if (type === "break") return "\n";
	if (INLINE.has(type)) return children.map(words).join("");
	if (type === "root" || type === "listItem") return children.map(words).join("\n");
	if (type === "list") {
		return children.map((item, i) => `${node.ordered ? `${node.start + i}.` : "-"} ${words(item)}`).join("\n");
	}
	throw new Error(`src/lib/markdown.mjs has no plain text for a ${type} node`);
}

/**
 * Markdown as plain text: what schema.org takes for a text.
 * @param {string} markdown
 */
export const plainText = (markdown) => words(parser.parse(markdown));

/**
 * The questions of a page that is a list of them: each second-level heading,
 * and what follows it up to the next one, as plain text.
 * @param {string} markdown
 * @returns {{ question: string, answer: string }[]}
 */
export function questions(markdown) {
	const found = [];
	for (const node of parser.parse(markdown).children) {
		if (node.type === "heading" && node.depth === 2) found.push([words(node)]);
		else found.at(-1)?.push(words(node));
	}
	return found.map(([question, ...answer]) => ({ question, answer: answer.join("\n") }));
}

/**
 * A document without its HTML comments; one shown in code stays.
 * @param {string} markdown
 */
export const withoutComments = (markdown) =>
	rewrite(markdown, find(markdown, ["html"]), (html) => html.split(/<!--[\s\S]*?-->/).join(""), same);
