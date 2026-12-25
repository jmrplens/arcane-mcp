// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// The schema.org description of a page, for its <head> (JSON-LD): one graph
// per page, in which every reference by @id finds its node.
//
// The two home pages are where the project is described: they have the whole
// nodes of the maintainer, the site, the software and its source code. Every
// other page is an article about the software and has a short node of the
// three it names, with their type, name and address: the maintainer's whole
// node would add some 17 kB to each.
//
// A node is one thing whatever page names it, so the two home pages write the
// same site, software and source code, to the byte: a text is there in both
// languages, each tagged with its own, and a list joined by commas or an
// address is the English one. What is in one language is the WebPage's.
//
// What another place already says is read there: the maintainer from his own
// document (canonical-person.mjs), the features and descriptions from the home
// pages, the version and its dates from the changelog, and the questions from
// the FAQ. The rest is the constants below, kept by hand: site/README.md,
// Structured data, says when each changes.
import { SUBJECTS } from "./canonical-person.mjs";
import { figure } from "./figures.mjs";
import { plainText } from "./markdown.mjs";
import { inline } from "./twin.mjs";

const SITE = "https://docs.jmrp.io/arcane-mcp/";
const REPOSITORY = "https://github.com/jmrplens/arcane-mcp";
const LICENSE = "https://opensource.org/license/MIT";
const NAME = "Arcane MCP Server";
const SYSTEMS = "Linux, macOS, Windows";
const LANGUAGE = "Go";
const REGISTRY_NAME = "io.github.jmrplens/arcane-mcp";

const WEBSITE = `${SITE}#website`;
// By the repository, as the maintainer's own list of projects identifies his
// software, so that both can speak of the same node.
const SOFTWARE = `${REPOSITORY}#software`;
const SOURCE = `${REPOSITORY}#source-code`;
// What the site called the software before that: no page may say it again.
const OLD_SOFTWARE = `${SITE}#software`;

const ref = (id) => ({ "@id": id });

const IMAGE = { "@type": "ImageObject", url: `${SITE}og-image.png`, width: 1200, height: 630 };

// What the software is about. Arcane is named by its own address.
const ABOUT = [{ "@type": "Thing", name: "Arcane", url: "https://getarcane.app/" }, ...SUBJECTS];

// The project's page on each registry and directory that has one.
const PAGES = [
	REPOSITORY,
	"https://www.npmjs.com/package/@jmrp.io/arcane-mcp",
	"https://pypi.org/project/jmrplens-arcane-mcp/",
	"https://www.nuget.org/packages/jmrplens-arcane-mcp",
	"https://hub.docker.com/r/jmrplens/arcane-mcp",
	`${REPOSITORY}/pkgs/container/arcane-mcp`,
	`https://registry.modelcontextprotocol.io/v0/servers/${encodeURIComponent(REGISTRY_NAME)}/versions`,
	"https://glama.ai/mcp/servers/jmrplens/arcane-mcp",
	"https://lobehub.com/mcp/jmrplens-arcane-mcp",
	"https://grok-build.directory/plugins/arcane-mcp",
	"https://pkg.go.dev/github.com/jmrplens/arcane-mcp/v3",
	`https://mcptoplist.com/server/${encodeURIComponent(REGISTRY_NAME)}`,
];

const KEYWORDS = "Model Context Protocol, MCP, Arcane, Docker, Docker Compose, Podman, AI assistants, self-hosting";

// What the software's node says in each language that no page has in this
// form. The description has to be, word for word, the one the maintainer's list
// of projects gives, and a script of that site compares them: it states a lower
// bound, which a test here holds to the figures, so that no release makes the
// two differ. The figures give the Arcane version.
const TEXT = {
	en: {
		description:
			"Model Context Protocol server for Arcane, the Docker management platform. It exposes every operation of Arcane's API, more than 500, as tools for AI assistants.",
		requirements: (major) =>
			`An Arcane ${major}.x server that arcane-mcp can reach, and an API key or a username and password for it.`,
	},
	es: {
		description:
			"Servidor Model Context Protocol para Arcane, la plataforma de gestión de Docker. Expone todas las operaciones de la API de Arcane, más de 500, como herramientas para asistentes de IA.",
		requirements: (major) =>
			`Un servidor Arcane ${major}.x al que arcane-mcp pueda llegar, y una clave de API suya o un usuario y su contraseña.`,
	},
};
const LANGUAGES = Object.keys(TEXT);

/** One value per text, each tagged with its language: English, then Spanish. */
const inBoth = (textsOf) =>
	LANGUAGES.flatMap((language) => [textsOf(language)].flat().map((text) => ({ "@value": text, "@language": language })));

// What a voice assistant may read aloud of a home page: its name, the line
// under it and the first paragraph. check-dist finds each in the built page.
const SPEAKABLE = ["h1", ".hero .tagline", ".home .prose > p:first-child"];

/**
 * The newest release and its date, and the date of the first, from the
 * changelog page: "## v3.0.0 (2026-12-24)". The release workflow refuses a tag
 * whose commit lacks that heading; VERSION and server.json may already name a
 * release that is only being prepared.
 * @param {string} changelog the page's source
 * @returns {{ version: string, first: string, last: string }}
 */
export function releaseOf(changelog) {
	const releases = [...changelog.matchAll(/^## v(\d+\.\d+\.\d+(?:-[\w.]+)?) \((\d{4}-\d{2}-\d{2})\)$/gm)];
	if (!releases.length) throw new Error("the changelog page names no release: ## vX.Y.Z (YYYY-MM-DD)");
	const [, version, last] = releases[0];
	return { version, last, first: releases.at(-1)[2] };
}

/**
 * What the software does, as the home page says it: its figures, its tool
 * surfaces, what it runs on and its safety rules.
 * @param {import("../data/home/content.ts").HomeContent} home filled in
 */
export const featuresOf = ({ figures, surfaces, what, safety }) => [
	...figures.items.map(({ value, label }) => `${value} ${label}`),
	...surfaces.rows.map(
		({ name, summary, tools }) => `${name} (${summary}): ${tools} ${surfaces.headers[1].toLowerCase()}`,
	),
	...[what.body.at(-1), ...safety.items].map((html) => plainText(inline(html))),
];

/**
 * @param {{
 *   route: string, locale: "en" | "es", title: string, description: string, updated?: string,
 *   person: { "@id": string, name: string, url: string },
 *   home?: {
 *     descriptions: { en: string, es: string }, features: { en: string[], es: string[] },
 *     version: string, first: string, last: string,
 *   },
 *   trail?: { name: string, route: string }[],
 *   faq?: { question: string, answer: string }[],
 * }} page route is the path below the base; person, the maintainer's whole
 *   node; home, on a home page only, the same on both: what each of the two
 *   says of itself, and the releases; trail, on any other, the pages above it,
 *   the home page first; faq, what the page answers, if it is a FAQ
 * @returns {object} one JSON-LD document
 */
export function structuredData({ route, locale, title, description, updated, person, home, trail = [], faq }) {
	const url = SITE + route;
	const maintainer = ref(person["@id"]);
	// No publisher: the maintainer's list of projects names none for the
	// software, and its script takes one here for a contradiction.
	const people = { author: maintainer, creator: maintainer, maintainer };
	const page = {
		name: title,
		description,
		inLanguage: locale,
		url,
		...(updated ? { dateModified: updated } : {}),
		author: maintainer,
		publisher: maintainer,
		isPartOf: ref(WEBSITE),
		about: ref(SOFTWARE),
		encoding: { "@type": "MediaObject", encodingFormat: "text/markdown", contentUrl: `${url}index.md` },
	};
	const website = { "@type": "WebSite", "@id": WEBSITE, name: NAME, url: SITE };
	const software = { "@type": "SoftwareApplication", "@id": SOFTWARE, name: NAME, url: REPOSITORY };
	const nodes = [];
	if (home) {
		// Nothing below but the WebPage may depend on the page's language.
		const major = /\d+/.exec(figure("arcane", "en"))[0];
		Object.assign(website, {
			description: inBoth((language) => home.descriptions[language]),
			inLanguage: LANGUAGES,
			image: IMAGE,
			publisher: maintainer,
			about: ref(SOFTWARE),
		});
		Object.assign(software, {
			alternateName: "arcane-mcp",
			identifier: { "@type": "PropertyValue", propertyID: "MCP Registry", value: REGISTRY_NAME },
			description: inBoth((language) => TEXT[language].description),
			applicationCategory: "DeveloperApplication",
			applicationSubCategory: "Container Management",
			operatingSystem: SYSTEMS,
			programmingLanguage: LANGUAGE,
			codeRepository: REPOSITORY,
			softwareVersion: home.version,
			datePublished: home.first,
			dateModified: home.last,
			softwareRequirements: inBoth((language) => TEXT[language].requirements(major)),
			featureList: inBoth((language) => home.features[language]),
			keywords: KEYWORDS,
			about: ABOUT,
			image: IMAGE,
			license: LICENSE,
			isAccessibleForFree: true,
			offers: {
				"@type": "Offer",
				price: "0",
				priceCurrency: "USD",
				availability: "https://schema.org/InStock",
				url: `${REPOSITORY}/releases`,
				seller: maintainer,
			},
			installUrl: `${SITE}install/overview/`,
			downloadUrl: `${REPOSITORY}/releases/latest`,
			softwareHelp: ref(WEBSITE),
			discussionUrl: `${REPOSITORY}/issues`,
			releaseNotes: `${SITE}changelog/`,
			...people,
			sameAs: PAGES,
		});
		nodes.push(
			{
				"@type": "WebPage",
				"@id": `${url}#webpage`,
				...page,
				// The first release's: until then the page was a draft, though served.
				datePublished: home.first,
				primaryImageOfPage: IMAGE,
				speakable: { "@type": "SpeakableSpecification", cssSelector: SPEAKABLE },
			},
			website,
			software,
			{
				"@type": "SoftwareSourceCode",
				"@id": SOURCE,
				name: `${NAME}, source code`,
				url: REPOSITORY,
				codeRepository: REPOSITORY,
				programmingLanguage: LANGUAGE,
				runtimePlatform: SYSTEMS,
				version: home.version,
				license: LICENSE,
				targetProduct: ref(SOFTWARE),
				...people,
			},
			person,
		);
	} else {
		// The generated reference documents calls: what each takes and returns.
		const reference = /^(?:es\/)?reference\/tools\//.test(route);
		nodes.push(
			{
				"@type": reference ? "APIReference" : "TechArticle",
				"@id": `${url}#article`,
				headline: title,
				mainEntityOfPage: url,
				image: IMAGE,
				...page,
			},
			{
				"@type": "BreadcrumbList",
				"@id": `${url}#breadcrumb`,
				itemListElement: [...trail, { name: title, route }].map((step, i) => ({
					"@type": "ListItem",
					position: i + 1,
					name: step.name,
					item: SITE + step.route,
				})),
			},
			website,
			software,
			{ "@type": person["@type"], "@id": person["@id"], name: person.name, url: person.url },
		);
	}
	if (faq) {
		nodes.push({
			"@type": "FAQPage",
			"@id": `${url}#faq`,
			name: title,
			inLanguage: locale,
			url,
			isPartOf: ref(`${url}#article`),
			about: ref(SOFTWARE),
			mainEntity: faq.map(({ question, answer }) => ({
				"@type": "Question",
				name: question,
				acceptedAnswer: { "@type": "Answer", text: answer },
			})),
		});
	}
	return { "@context": "https://schema.org", "@graph": nodes };
}

/**
 * The pages above a route: the home page, then each page whose path the route
 * continues. A path part with no page of its own (install/) is left out.
 * @param {string} route "es/reference/tools/container/"
 * @param {Map<string, string>} titles route to title, for every page
 */
export function trailOf(route, titles) {
	const home = route.startsWith("es/") ? "es/" : "";
	const trail = [{ name: home ? "Inicio" : "Home", route: home }];
	const parts = route.slice(home.length).split("/").filter(Boolean);
	for (let i = 1; i < parts.length; i++) {
		const above = `${home}${parts.slice(0, i).join("/")}/`;
		const name = titles.get(above);
		if (name) trail.push({ name, route: above });
	}
	return trail;
}

const OPEN = '<script type="application/ld+json">';

/** Every value of a document: a visit per object and per text in it. */
function walk(value, visit) {
	visit(value);
	if (Object(value) === value) for (const inner of Object.values(value)) walk(inner, visit);
}

/**
 * The nodes of a built page, or what keeps them from being read.
 * @param {string} html
 * @returns {{ graph: object[], problem?: string }}
 */
export function graphOf(html) {
	const parts = html.split(OPEN).slice(1);
	if (parts.length !== 1) return { graph: [], problem: `it has ${parts.length} JSON-LD blocks, not one` };
	try {
		const graph = JSON.parse(parts[0].slice(0, parts[0].indexOf("</script>")))["@graph"];
		return Array.isArray(graph) ? { graph } : { graph: [], problem: "its JSON-LD has no @graph" };
	} catch (error) {
		return { graph: [], problem: `its JSON-LD does not parse: ${error.message}` };
	}
}

/**
 * Where the pages of the site say different things of one node. The two home
 * pages have to write each shared node the same, to the byte; any other page
 * says less of it, and nothing else.
 * @param {Map<string, object[]>} graphs route to nodes, for every page
 * @param {string} personId
 * @returns {string[]}
 */
export function sharedProblems(graphs, personId) {
	const problems = [];
	const whole = new Map((graphs.get("") ?? []).map((node) => [node["@id"], node]));
	for (const id of [WEBSITE, SOFTWARE, SOURCE, personId]) {
		for (const route of ["", "es/"]) {
			if (!graphs.get(route)?.some((node) => node["@id"] === id)) problems.push(`/${route} has no node ${id}`);
		}
	}
	for (const [route, graph] of graphs) {
		for (const node of graph) {
			const other = whole.get(node["@id"]);
			if (!other) continue;
			const same = (key) => JSON.stringify(node[key]) === JSON.stringify(other[key]);
			const keys = Object.keys(route === "es/" ? { ...other, ...node } : node).filter((key) => !same(key));
			if (keys.length) problems.push(`/${route} and / differ on ${node["@id"]}: ${keys.join(", ")}`);
			else if (route === "es/" && JSON.stringify(node) !== JSON.stringify(other)) {
				problems.push(`/${route} and / write ${node["@id"]} in another order`);
			}
		}
	}
	return problems;
}

/**
 * What is wrong with the structured data of a built page.
 * @param {string} html
 * @param {{ route: string, personId: string, textAt: (selector: string) => string | undefined }} page
 *   textAt gives the text of the first element of the page a CSS selector finds
 * @returns {string[]}
 */
export function dataProblems(html, { route, personId, textAt }) {
	const { graph, problem } = graphOf(html);
	if (problem) return [problem];

	const problems = [];
	if (html.includes(OLD_SOFTWARE)) problems.push(`it names the software ${OLD_SOFTWARE}, not ${SOFTWARE}`);
	const ids = graph.map((node) => node["@id"]);
	if (ids.some((id) => !id) || graph.some((node) => !node["@type"])) problems.push("a node has no @id or no @type");
	if (new Set(ids).size !== ids.length) problems.push("two nodes have the same @id");

	const home = route === "" || route === "es/";
	const nodeOf = (...types) => graph.find((node) => types.includes(node["@type"]));
	const person = nodeOf("Person");
	if (person?.["@id"] !== personId) problems.push(`its Person is ${person?.["@id"]}, not ${personId}`);
	if (home && !person?.sameAs?.length) problems.push("the maintainer's node is not whole");
	const document = nodeOf("WebPage", "TechArticle", "APIReference");
	if (document?.url !== SITE + route) problems.push(`it describes ${document?.url}`);
	const language = /<html[^>]*\slang="([^"]*)"/.exec(html)?.[1];
	if (document?.inLanguage !== language) problems.push(`it says ${document?.inLanguage} of a page in ${language}`);
	for (const selector of document?.speakable?.cssSelector ?? []) {
		if (!textAt(selector)?.trim()) problems.push(`nothing to read aloud at ${selector}`);
	}
	// Starlight's own heading of the table of contents is not a question.
	const headings = html.split('<h2 id="').slice(1).filter((rest) => !rest.startsWith("starlight__"));
	const asked = /^(?:es\/)?faq\/$/.test(route) ? headings.length : 0;
	const answered = nodeOf("FAQPage")?.mainEntity.length ?? 0;
	if (asked !== answered) problems.push(`it answers ${answered} of the page's ${asked} questions`);

	for (const node of graph) {
		walk(node, (value) => {
			if (value === null || value === "") problems.push(`${node["@id"]} has an empty value`);
			if (typeof value === "string" && /%%[a-z]|\bundefined\b|\[object |^:::/m.test(value)) {
				problems.push(`${node["@id"]} has an unfinished text: ${value.slice(0, 80)}`);
			}
			const id = Object(value)["@id"];
			if (!id || Object.keys(value).length > 1 || ids.includes(id)) return;
			// The maintainer's document names his other projects, which are
			// nodes of other sites: a whole address is all they can be here.
			if (node !== person || !/^https?:\/\/[^/]/.test(id)) problems.push(`${node["@id"]} refers to ${id}, which is not in the page`);
		});
	}
	return problems;
}
