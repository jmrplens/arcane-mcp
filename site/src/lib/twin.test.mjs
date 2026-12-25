// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

import assert from "node:assert/strict";
import { test } from "node:test";

import stats from "../data/stats.json" with { type: "json" };
import { figure, fillMarkdown, fillText, remarkFigures } from "./figures.mjs";
import { lines } from "./markdown.mjs";
import { homeMarkdown, reduce, twin } from "./twin.mjs";
import { filled } from "../data/home/content.ts";
import { en } from "../data/home/en.ts";

const actions = String(stats.actions);

test("a figure is written as its language writes it", () => {
	assert.equal(figure("actions", "en"), actions);
	assert.equal(figure("tokens.meta", "en"), stats.tokens.meta.toLocaleString("en-US"));
	assert.equal(figure("tokens.meta", "es"), stats.tokens.meta.toLocaleString("es-ES"));
	assert.equal(figure("arcane", "es"), stats.arcane);
	assert.match(figure("e2e.date", "es"), /^\d{1,2} de [a-z]+ de \d{4}$/);
});

test("a figure the file does not have stops the build", () => {
	for (const path of ["nothing", "tokens", "tokens.nothing", "actions.length", "arcane.length", "constructor"]) {
		assert.throws(() => figure(path, "en"), new RegExp(`no figure ${path.replace(".", "\\.")}`));
	}
});

test("figures are written in text and left alone in code", () => {
	const source = "%%actions%% and `%%actions%%`\n\n```bat\nfor %%i in %%actions%%\n```\n\n%%actions%%";
	assert.equal(
		fillMarkdown(source, "en"),
		`${actions} and \`%%actions%%\`\n\n\`\`\`bat\nfor %%i in %%actions%%\n\`\`\`\n\n${actions}`,
	);
	assert.equal(fillText("50%% or 100%", "en"), "50%% or 100%");
});

test("the remark plugin writes text nodes, in the language of the file", () => {
	const tree = () => ({
		type: "root",
		children: [
			{ type: "paragraph", children: [{ type: "text", value: "%%tokens.meta%%" }] },
			{ type: "inlineCode", value: "%%actions%%" },
		],
	});
	const spanish = tree();
	remarkFigures()(spanish, { history: ["C:\\site\\src\\content\\docs\\es\\faq.md"] });
	assert.equal(spanish.children[0].children[0].value, figure("tokens.meta", "es"));
	assert.equal(spanish.children[1].value, "%%actions%%");
	const english = tree();
	remarkFigures()(english, { history: ["/site/src/content/docs/faq.md"] });
	assert.equal(english.children[0].children[0].value, figure("tokens.meta", "en"));
});

const blocks = (markdown, mdx) =>
	lines(markdown, mdx)
		.map(({ code }) => (code ? "c" : "-"))
		.join("");

test("a fence ends at one as long as its own", () => {
	assert.equal(blocks("a\n````md\n```\nb\n```\n````\nc"), "-ccccc-");
	assert.equal(blocks("```bash title=x\n~~~\n```\n```a``` is a span\nb"), "ccc--");
	assert.equal(blocks("- a\n\n  ```sh\n  b\n  ```\n\n> ```\n> c\n> ```\nd"), "--ccc-ccc-");
});

test("a fence of another container does not end a block", () => {
	const source = "~~~markdown\n> ~~~\n%%actions%%\n~~~\n%%actions%%";
	assert.equal(blocks(source), "cccc-");
	assert.equal(fillMarkdown(source, "en"), `~~~markdown\n> ~~~\n%%actions%%\n~~~\n${actions}`);
});

test("an indented block is code, except in an .mdx page", () => {
	const source = "Example:\n\n    %%actions%%\n\n%%actions%%";
	assert.equal(fillMarkdown(source, "en"), `Example:\n\n    %%actions%%\n\n${actions}`);
	assert.equal(blocks(source), "--c--");
	assert.equal(blocks(source, true), "-----");
	assert.equal(fillMarkdown("- a\n\n    %%actions%%", "en"), `- a\n\n    ${actions}`);
});

test("a code span can end on another line, not in another block", () => {
	assert.equal(
		fillMarkdown("Example: `first\n%%actions%%\nlast` %%actions%%", "en"),
		`Example: \`first\n%%actions%%\nlast\` ${actions}`,
	);
	assert.equal(fillMarkdown("a ` b\n\n%%actions%% ` c", "en"), `a \` b\n\n${actions} \` c`);
	const table = "| a | b |\n| --- | --- |\n| ` | x |\n| %%actions%% | ` |";
	assert.equal(fillMarkdown(table, "en"), table.replace("%%actions%%", actions));
	assert.deepEqual(
		lines("a `b\nc` d").map(({ text }) => text),
		["a ", " d"],
	);
});

const mdx = (source) => reduce(source, { locale: "en", mdx: true, name: "page" });
const md = (source) => reduce(source, { locale: "en", mdx: false, name: "page" });

test("a comment shown in code stays, and the page's own goes", () => {
	const example = "```html\n<!-- keep this comment -->\n<p>\n```";
	assert.equal(md(`<!-- Generated -->\n\n${example}\n\n<!-- gone\n\nx -->\n\nEnd \`<!-- y -->\`.`), `${example}\n\nEnd \`<!-- y -->\`.`);
	assert.equal(md("a\n\n    <!-- keep -->"), "a\n\n    <!-- keep -->");
});

test("blank lines in code stay, and the ones left in the text are one", () => {
	const example = "```bash\ncat <<EOF\nA\n\n\nB\nEOF\n```";
	assert.equal(md(`\n\nx\n\n\n\n${example}\n\n\ny\n`), `x\n\n${example}\n\ny`);
	assert.equal(mdx(`<Steps>\n\n${example}\n\n</Steps>\n\ny`), `${example}\n\ny`);
	assert.equal(md("    a\n\n\n    b\n\nc"), "    a\n\n\n    b\n\nc");
});

test("components become the Markdown nearest to them", () => {
	const source = `import { Aside } from "@astrojs/starlight/components";

<Steps>
<Tabs syncKey="client">
<TabItem label="Claude Code">

\`\`\`bash
import x from <Token>
\`\`\`

</TabItem>
</Tabs>
</Steps>

<Aside type="caution">
	Mind \`<Token>\`.
	Twice.
</Aside>

After.`;
	assert.equal(
		mdx(source),
		"**Claude Code**\n\n```bash\nimport x from <Token>\n```\n\n> **Caution**\n>\n> Mind `<Token>`.\n> Twice.\n\nAfter.",
	);
});

test("an unknown component stops the build", () => {
	assert.throws(() => mdx("<FileTree>\n- a\n</FileTree>"), /page: .*<FileTree/);
	assert.throws(() => mdx("Text <Badge text='x' /> more"), /<Badge/);
	assert.equal(mdx("Text `<Badge\nor <Icon` more"), "Text `<Badge\nor <Icon` more");
	assert.throws(() => mdx('<Aside\n\ttype="tip"\n>\nx\n</Aside>'), /<Aside/);
});

test("directives are quotes, and a generator's comment is left out", () => {
	const page = { locale: "es", mdx: false, name: "page" };
	assert.equal(
		reduce("<!-- Generated by\nx -->\n\nA <Token>.\n\n:::caution[Título]\nUno.\n:::\n\n:::note\nDos.\n:::", page),
		"A <Token>.\n\n> **Título**\n>\n> Uno.\n\n> **Nota**\n>\n> Dos.",
	);
});

test("code in an aside only gets the prefix of the quote", () => {
	assert.equal(
		md(":::note\nText.\n\n```sh\necho 'a  \n\n\tb '\n```\n:::"),
		"> **Note**\n>\n> Text.\n>\n> ```sh\n> echo 'a  \n>\n> \tb '\n> ```",
	);
	const fenced = (indent) =>
		mdx(`<Aside type="tip">\n${indent}\`\`\`make\n${indent}a:  \n${indent}\tb \n${indent}\`\`\`\n</Aside>`);
	const want = "> **Tip**\n>\n> ```make\n> a:  \n> \tb \n> ```";
	assert.equal(fenced(""), want);
	assert.equal(fenced("\t"), want);
	// In a plain page the tab is what makes it code.
	assert.equal(md(":::note\nText.\n\n\tcode\n:::"), "> **Note**\n>\n> Text.\n>\n> \tcode");
	// Each block has the indent of its own first line.
	assert.equal(
		mdx("<Aside>\n\t```sh\n\ta\n\t```\n\n```make\n\tb\n```\n</Aside>"),
		"> **Note**\n>\n> ```sh\n> a\n> ```\n>\n> ```make\n> \tb\n> ```",
	);
});

test("a twin opens with its page, and its links work away from the site", () => {
	const text = twin({
		title: "T",
		description: "%%actions%% actions",
		route: "es/faq/",
		body: '[a](/arcane-mcp/es/x/#y) `[b](/arcane-mcp/c/)` <a href="/arcane-mcp/d/">\n\n[e]: /arcane-mcp/f/\n[g]: /arcane-mcp/h/',
		locale: "es",
	});
	assert.equal(
		text,
		`# T\n\n${actions} actions\n\nSource: https://docs.jmrp.io/arcane-mcp/es/faq/\n\n---\n\n` +
			'[a](https://docs.jmrp.io/arcane-mcp/es/x/#y) `[b](/arcane-mcp/c/)` <a href="https://docs.jmrp.io/arcane-mcp/d/">\n\n[e]: https://docs.jmrp.io/arcane-mcp/f/\n[g]: https://docs.jmrp.io/arcane-mcp/h/\n',
	);
});

test("the home page's twin has its sections and no HTML", () => {
	const home = filled(en);
	const text = homeMarkdown(home);
	for (const { title } of [home.what, home.use, home.surfaces, home.safety, home.checked, home.start]) {
		assert.ok(text.includes(`\n## ${title}\n`), title);
	}
	assert.ok(!/<\/?(?:a|code|strong)\b/.test(text));
	assert.ok(text.includes(home.start.steps[1].code));
	home.start.more = "<em>x</em>";
	assert.throws(() => homeMarkdown(home), /no Markdown for the HTML/);
});
