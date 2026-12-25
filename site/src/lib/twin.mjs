// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// The Markdown twin of a page: the same words without the navigation, for a
// reader that wants the text (an assistant, curl). It is served at the page's
// own path with index.md at the end, and the page's head links it.
//
// A plain Markdown page is its own source with the figures written in and the
// links made absolute. An .mdx page also loses its imports, and each component
// becomes the Markdown nearest to it. A component this file does not know
// stops the build, so a page cannot lose a part of itself here in silence.
import { fillMarkdown } from "./figures.mjs";
import { lines, outsideCode, withoutComments } from "./markdown.mjs";

const ORIGIN = "https://docs.jmrp.io";

// Starlight's titles for an aside that names none.
const ASIDES = {
	en: { note: "Note", tip: "Tip", caution: "Caution", danger: "Danger" },
	es: { note: "Nota", tip: "Consejo", caution: "Precaución", danger: "Peligro" },
};

const TAG = /^\s*<(\/?)([A-Z]\w*)([^>]*)>\s*$/;
const DIRECTIVE = /^\s*:::(?:(note|tip|caution|danger)(?:\[(.*)\])?)?\s*$/;
// Components that only lay out what is inside them.
const LAYOUT = new Set(["Steps", "Tabs"]);

const attribute = (attrs, name) => new RegExp(`\\s${name}="([^"]*)"`).exec(attrs)?.[1];

/**
 * The body of a page as plain Markdown: components, directives, imports,
 * comments and runs of blank lines reduced. Code is left as written.
 * @param {string} source
 * @param {{ locale: "en" | "es", mdx: boolean, name: string }} page
 */
export function reduce(source, { locale, mdx, name }) {
	const out = [];
	let quoted = false;
	const push = (line) => out.push(quoted ? `> ${line.replace(/^\t/, "")}`.trimEnd() : line);
	const quote = (type, title) => {
		push(`> **${title ?? ASIDES[locale][type]}**`);
		quoted = true;
		push("");
	};
	// Whether the code block being read is indented by a tab, as an .mdx page
	// writes what is inside a component; null outside a block.
	let tabbed = null;
	for (const { line, code, text } of lines(mdx ? source : withoutComments(source), mdx)) {
		if (code) {
			tabbed ??= mdx && line.startsWith("\t");
			// In a quote a code line only gets the prefix: its spaces are content.
			if (quoted) out.push(line ? `> ${tabbed ? line.replace(/^\t/, "") : line}` : ">");
			else out.push(line);
			continue;
		}
		tabbed = null;
		if (!quoted && !line.trim()) {
			// Blank lines left side by side by what was dropped are one.
			if (out.at(-1) !== "") push("");
			continue;
		}
		const directive = DIRECTIVE.exec(line);
		if (directive) {
			if (directive[1]) quote(directive[1], directive[2]);
			else quoted = false;
			continue;
		}
		if (mdx) {
			if (/^import\s.*\sfrom\s/.test(line)) continue;
			const [tag, close, component, attrs] = TAG.exec(line) ?? [];
			if (tag && component === "Aside") {
				if (close) quoted = false;
				else quote(attribute(attrs, "type") ?? "note", attribute(attrs, "title"));
				continue;
			}
			if (tag && component === "TabItem") {
				if (!close) push(`**${attribute(attrs, "label")}**`);
				continue;
			}
			if (tag && LAYOUT.has(component)) continue;
			const unknown = /<\/?[A-Z]\w*/.exec(text);
			if (unknown) throw new Error(`${name}: src/lib/twin.mjs has no Markdown for ${unknown[0]}`);
		}
		push(line);
	}
	// Not trim(): the first line's indent may be that of a code block.
	return out.join("\n").replace(/^\n+/, "").trimEnd();
}

/** Markdown with the site's own links, Markdown or HTML, made absolute. */
const absolute = (markdown) =>
	outsideCode(markdown, (text) =>
		text
			.replace(/(\]\(|^\s*\[[^\]]+\]:\s*)\/arcane-mcp\//gm, `$1${ORIGIN}/arcane-mcp/`)
			.replace(/(href=")\/arcane-mcp\//g, `$1${ORIGIN}/arcane-mcp/`),
	);

/** The HTML the landing pages' text uses, as Markdown. */
export function inline(html) {
	const text = html
		.replace(/<code>(.*?)<\/code>/g, "`$1`")
		.replace(/<strong>(.*?)<\/strong>/g, "**$1**")
		.replace(/<a href="([^"]*)">(.*?)<\/a>/g, "[$2]($1)");
	const left = outsideCode(text, (part) => part.replace(/[^<]/g, ""));
	if (left.includes("<")) throw new Error(`src/lib/twin.mjs has no Markdown for the HTML in: ${html}`);
	return text;
}

const list = (items) => items.map((item) => `- ${inline(item)}`).join("\n");
const table = (headers, rows) =>
	[headers, headers.map(() => "---"), ...rows].map((row) => `| ${row.join(" | ")} |`).join("\n");
const fence = (code) => `\`\`\`bash\n${code}\n\`\`\``;

/**
 * A landing page as Markdown, in the order Home.astro lays it out.
 * @param {import("../data/home/content.ts").HomeContent} home filled in
 */
export function homeMarkdown({ figures, what, use, surfaces, safety, checked, start }) {
	const counts = (items) =>
		items.map(({ value, label, href }) => `- ${value} ${href ? `[${label}](${href})` : label}`).join("\n");
	return [
		`## ${figures.label}`,
		counts(figures.items),
		inline(figures.note),
		`## ${what.title}`,
		...what.body.map(inline),
		`### ${what.forWhom.title}`,
		list(what.forWhom.items),
		`### ${what.isNot.title}`,
		list(what.isNot.items),
		`## ${use.title}`,
		inline(use.lead),
		`### ${use.install.title}`,
		inline(use.install.note),
		fence(use.install.code),
		`### ${use.ask.title}`,
		inline(use.ask.note),
		table(use.ask.headers, use.ask.rows.map((row) => row.map(inline))),
		`## ${surfaces.title}`,
		inline(surfaces.lead),
		table(
			surfaces.headers,
			surfaces.rows.map((row) => [`\`${row.name}\`: ${row.summary}`, row.tools, row.tokens, inline(row.when)]),
		),
		inline(surfaces.note),
		`## ${safety.title}`,
		inline(safety.lead),
		counts(safety.kinds),
		list(safety.items),
		`## ${checked.title}`,
		inline(checked.lead),
		...checked.items.flatMap(({ title, body }) => [`### ${title}`, inline(body)]),
		`## ${start.title}`,
		inline(start.lead),
		...start.steps.flatMap((step) => [
			`### ${step.title}`,
			inline(step.body),
			...(step.code ? [fence(step.code)] : []),
			`[${step.link}](${step.href})`,
		]),
		inline(start.more),
	].join("\n\n");
}

/**
 * The whole twin. The date of the page goes under Source after the build
 * (after-build.mjs), read from the page itself.
 * @param {{ title: string, description: string, route: string, body: string, locale: string }} page
 *   route is the page's path below the base: "", "es/", "faq/"
 */
export const twin = ({ title, description, route, body, locale }) =>
	`# ${title}\n\n${fillMarkdown(description, locale)}\n\nSource: ${ORIGIN}/arcane-mcp/${route}\n\n---\n\n${absolute(fillMarkdown(body, locale))}\n`;
