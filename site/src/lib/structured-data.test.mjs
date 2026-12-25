// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

import { filled } from "../data/home/content.ts";
import { en } from "../data/home/en.ts";
import { es } from "../data/home/es.ts";
import stats from "../data/stats.json" with { type: "json" };
import { plainText, questions } from "./markdown.mjs";
import {
	dataProblems,
	featuresOf,
	graphOf,
	releaseOf,
	sharedProblems,
	structuredData,
	trailOf,
} from "./structured-data.mjs";

const titles = new Map([
	["index/", "Home page"],
	["testing/", "Testing"],
	["es/reference/tools/", "Referencia"],
]);

test("the trail of a page names only pages that exist", () => {
	assert.deepEqual(trailOf("testing/e2e-coverage/", titles), [
		{ name: "Home", route: "" },
		{ name: "Testing", route: "testing/" },
	]);
	assert.deepEqual(trailOf("install/npm/", titles), [{ name: "Home", route: "" }]);
	assert.deepEqual(trailOf("es/reference/tools/container/", titles), [
		{ name: "Inicio", route: "es/" },
		{ name: "Referencia", route: "es/reference/tools/" },
	]);
});

test("the release is the changelog's newest, dated by it and by the first", () => {
	const page = "## Unreleased\n\n## v3.1.0 (2027-02-01)\n\n### v9.0.0 (2027-01-01)\n\n## v3.0.0 (2026-12-24)\n";
	assert.deepEqual(releaseOf(page), { version: "3.1.0", last: "2027-02-01", first: "2026-12-24" });
	assert.throws(() => releaseOf("## Unreleased\n"), /names no release/);
});

test("the published changelog names its releases that way, in both languages", () => {
	const read = (path) => releaseOf(readFileSync(new URL(`../content/docs/${path}`, import.meta.url), "utf8"));
	assert.deepEqual(read("changelog.md"), read("es/changelog.md"));
});

test("the features are the home page's, as plain text with its figures", () => {
	const [english, spanish] = [en, es].map((home) => featuresOf(filled(home)));
	assert.equal(english.length, spanish.length);
	for (const feature of [...english, ...spanish]) assert.doesNotMatch(feature, /[<`{}]|\*\*|\]\(/);
	assert.match(english[0], /^\d+ actions/);
	assert.ok(english.some((feature) => /^meta \(.*\): \d+ tools$/.test(feature)));
});

test("a page of questions is read as plain text", () => {
	const page =
		"Before.\n\n## Is `it` *safe*?\n\nYes, see [Safety](/x/).\n\n1. One\n2. Two **big**\n   - deep\n\n### Part\n\n```\ncode\n```\n\n## And?\n\nNo\\\nmore.\n";
	assert.deepEqual(questions(page), [
		{ question: "Is it safe?", answer: "Yes, see Safety.\n1. One\n2. Two big\n- deep\nPart\ncode" },
		{ question: "And?", answer: "No\nmore." },
	]);
	assert.throws(() => plainText("| a |\n| - |\n| b |\n"), /no plain text for a table/);
});

const person = {
	"@type": "Person",
	"@id": "https://example.org/#person",
	name: "N",
	url: "https://example.org/",
	sameAs: ["https://example.com/n"],
	owns: [{ "@id": "https://example.com/other#software" }],
};
const home = {
	descriptions: { en: "All of it", es: "Todo" },
	features: { en: ["536 actions", "7 prompts"], es: ["536 acciones", "7 prompts"] },
	version: "3.1.0",
	first: "2026-12-24",
	last: "2027-02-01",
};
const spanishHome = { route: "es/", locale: "es", title: "Título", description: "Descripción", home };
/** A value's text in each language, which it has to give once per language. */
const texts = (value) => Object.fromEntries(value.map((text) => [text["@language"], text["@value"]]));
const pageOf = (page) =>
	structuredData({ locale: "en", title: "T", description: "D", person, trail: [{ name: "Home", route: "" }], ...page });
const nodeOf = (page, type) => pageOf(page)["@graph"].find((node) => node["@type"] === type);

test("a home page has the whole nodes, with their texts in both languages", () => {
	const software = nodeOf({ route: "", home }, "SoftwareApplication");
	assert.equal(software["@id"], "https://github.com/jmrplens/arcane-mcp#software");
	assert.equal(software.softwareVersion, "3.1.0");
	assert.equal(software.datePublished, "2026-12-24");
	assert.equal(software.dateModified, "2027-02-01");
	assert.equal(software.programmingLanguage, "Go");
	assert.equal(software.codeRepository, "https://github.com/jmrplens/arcane-mcp");
	assert.equal(software.identifier.value, "io.github.jmrplens/arcane-mcp");
	assert.ok(software.sameAs.includes("https://registry.modelcontextprotocol.io/v0/servers/io.github.jmrplens%2Farcane-mcp/versions"));
	assert.equal(software.offers.priceCurrency, "USD");
	assert.equal(software.installUrl, "https://docs.jmrp.io/arcane-mcp/install/overview/");
	assert.deepEqual(software.featureList, [
		{ "@value": "536 actions", "@language": "en" },
		{ "@value": "7 prompts", "@language": "en" },
		{ "@value": "536 acciones", "@language": "es" },
		{ "@value": "7 prompts", "@language": "es" },
	]);
	const requirements = texts(software.softwareRequirements);
	assert.match(requirements.en, /^An Arcane \d+\.x server/);
	assert.match(requirements.es, /^Un servidor Arcane \d+\.x /);
	assert.equal(software.aggregateRating, undefined);
	assert.equal(software.publisher, undefined);
	assert.deepEqual(texts(nodeOf({ route: "", home }, "WebSite").description), home.descriptions);
	assert.equal(nodeOf({ route: "", home }, "Person"), person);
	assert.equal(nodeOf({ route: "", home }, "TechArticle"), undefined);
});

test("what is in one language is the home page's own", () => {
	const page = nodeOf(spanishHome, "WebPage");
	assert.deepEqual([page.inLanguage, page.name, page.description], ["es", "Título", "Descripción"]);
	assert.equal(page.datePublished, "2026-12-24");
	assert.ok(page.speakable.cssSelector.length);
});

test("the software exposes more operations than its description says, in both languages", () => {
	const { en: english, es: spanish } = texts(nodeOf({ route: "", home }, "SoftwareApplication").description);
	const bounds = [/ operation of Arcane's API, more than (\d+), /.exec(english), / API de Arcane, más de (\d+), /.exec(spanish)];
	const [bound, twin] = bounds.map((found) => Number(found?.[1]));
	assert.equal(bound, twin);
	assert.ok(stats.routes.operations > bound, `${stats.routes.operations} operations, not more than ${bound}`);
});

test("the two home pages write each node they share the same, to the byte", () => {
	const [english, spanish] = [{ route: "", home }, spanishHome].map((page) => pageOf(page)["@graph"]);
	const shared = english.filter((node) => spanish.some((other) => other["@id"] === node["@id"]));
	assert.deepEqual(
		shared.map((node) => node["@type"]),
		["WebSite", "SoftwareApplication", "SoftwareSourceCode", "Person"],
	);
	for (const node of shared) {
		const other = spanish.find((twin) => twin["@id"] === node["@id"]);
		assert.equal(JSON.stringify(other), JSON.stringify(node), node["@id"]);
	}
});

test("an inner page is an article with its trail and short nodes of the rest", () => {
	const article = nodeOf({ route: "safety/", updated: "2026-12-24T00:00:00.000Z" }, "TechArticle");
	assert.equal(article.dateModified, "2026-12-24T00:00:00.000Z");
	assert.equal(article.encoding.contentUrl, "https://docs.jmrp.io/arcane-mcp/safety/index.md");
	assert.equal(nodeOf({ route: "safety/" }, "TechArticle").dateModified, undefined);
	assert.deepEqual(
		nodeOf({ route: "safety/" }, "BreadcrumbList").itemListElement.map(({ position, name, item }) => [position, name, item]),
		[
			[1, "Home", "https://docs.jmrp.io/arcane-mcp/"],
			[2, "T", "https://docs.jmrp.io/arcane-mcp/safety/"],
		],
	);
	assert.deepEqual(Object.keys(nodeOf({ route: "safety/" }, "Person")), ["@type", "@id", "name", "url"]);
	assert.equal(nodeOf({ route: "safety/" }, "FAQPage"), undefined);
});

test("the tool reference documents an API, its neighbours do not", () => {
	for (const route of ["reference/tools/", "es/reference/tools/container/"]) {
		assert.ok(nodeOf({ route }, "APIReference"), route);
	}
	assert.ok(nodeOf({ route: "reference/output-format/" }, "TechArticle"));
});

const faq = [{ question: "Is it?", answer: "Yes." }];
const htmlOf = (data, { lang = "en", body = "" } = {}) =>
	`<html lang="${lang}"><head><script type="application/ld+json">${JSON.stringify(data)}</script></head><body><h2 id="starlight__on-this-page">On this page</h2>${body}</body></html>`;
const problemsOf = (html, route, textAt = () => "text") => dataProblems(html, { route, personId: person["@id"], textAt });

test("the check accepts what the site writes", () => {
	assert.deepEqual(problemsOf(htmlOf(pageOf({ route: "", home })), ""), []);
	assert.deepEqual(problemsOf(htmlOf(pageOf({ route: "safety/" })), "safety/"), []);
	assert.deepEqual(problemsOf(htmlOf(pageOf({ route: "faq/", faq }), { body: '<h2 id="is-it">Is it?</h2>' }), "faq/"), []);
});

test("the check finds what is missing, wrong or left over", () => {
	/** The problems of the page after one change to its nodes. */
	const after = (change, page = { route: "safety/" }, options) => {
		const data = structuredClone(pageOf(page));
		change(data["@graph"], data);
		return problemsOf(htmlOf(data, options), page.route).join("\n");
	};
	const none = () => {};
	const drop = (type) => (graph) => graph.splice(graph.findIndex((node) => node["@type"] === type), 1);

	assert.match(problemsOf("<html></html>", "")[0], /has 0 JSON-LD blocks/);
	assert.match(problemsOf('<script type="application/ld+json">{</script>', "")[0], /does not parse/);
	assert.match(after((_, data) => delete data["@graph"]), /no @graph/);
	assert.match(after((graph) => delete graph[0]["@id"]), /no @id or no @type/);
	assert.match(after((graph) => graph.push(graph[0])), /same @id/);
	assert.match(after(drop("WebSite")), /#article refers to \S+#website, which is not in the page/);
	assert.match(after(drop("Person")), /its Person is undefined/);
	assert.match(after((graph) => (graph.at(-1)["@id"] = "https://example.org/#me")), /its Person is https:\S+#me/);
	assert.match(after((graph) => delete graph.at(-1).sameAs, { route: "", home }), /not whole/);
	assert.match(after((graph) => (graph.at(-1).owns = [{ "@id": "#here" }]), { route: "", home }), /refers to #here/);
	assert.match(after((graph) => (graph[0].url += "x/")), /it describes \S+\/x\//);
	assert.match(after(none, { route: "safety/" }, { lang: "es" }), /says en of a page in es/);
	assert.match(after((graph) => (graph[0].description = "%%actions%% actions")), /unfinished text: %%actions/);
	assert.match(after((graph) => (graph[0].headline = "")), /empty value/);
	assert.match(
		after((graph) => (graph[0].about = { "@id": "https://docs.jmrp.io/arcane-mcp/#software" })),
		/names the software https:\S+arcane-mcp\/#software, not https:\S+arcane-mcp#software/,
	);
	const unread = (found) => problemsOf(htmlOf(pageOf({ route: "", home })), "", found);
	assert.deepEqual(unread((selector) => (selector === "h1" ? "T" : undefined)), [
		"nothing to read aloud at .hero .tagline",
		"nothing to read aloud at .home .prose > p:first-child",
	]);
	assert.match(unread(() => " ")[0], /nothing to read aloud at h1/);
	assert.match(after(none, { route: "faq/", faq }), /answers 1 of the page's 0 questions/);
	assert.match(after(none, { route: "faq/" }, { body: '<h2 id="is-it">Is it?</h2>' }), /answers 0 of the page's 1/);
});

test("the check across pages holds them to one description of each thing", () => {
	/** The problems of three pages after one change to the nodes of one of them. */
	const after = (route, change) => {
		const pages = [{ route: "", home }, spanishHome, { route: "safety/" }];
		const graphs = new Map(pages.map((page) => [page.route, graphOf(htmlOf(pageOf(page))).graph]));
		change?.(graphs.get(route), graphs);
		return sharedProblems(graphs, person["@id"]).join("\n");
	};
	const software = (graph) => graph.find((node) => node["@type"] === "SoftwareApplication");
	const id = String.raw`https://github\.com/jmrplens/arcane-mcp#software`;

	assert.equal(after(), "");
	assert.match(after("es/", (graph) => (software(graph).keywords = "k")), new RegExp(`^/es/ and / differ on ${id}: keywords$`));
	assert.match(after("es/", (graph) => delete software(graph).license), new RegExp(`^/es/ and / differ on ${id}: license$`));
	assert.match(after("es/", (graph) => (software(graph).more = 1)), new RegExp(`^/es/ and / differ on ${id}: more$`));
	assert.match(
		after("es/", (graph) => {
			const node = software(graph);
			const { name } = node;
			delete node.name;
			node.name = name;
		}),
		new RegExp(`^/es/ and / write ${id} in another order$`),
	);
	assert.match(after("es/", (graph) => graph.splice(graph.indexOf(software(graph)), 1)), new RegExp(`^/es/ has no node ${id}$`));
	assert.match(after("", (_, graphs) => graphs.delete("")), /^\/ has no node /);
	assert.match(after("safety/", (graph) => (software(graph).name = "arcane-mcp")), new RegExp(`^/safety/ and / differ on ${id}: name$`));
});
