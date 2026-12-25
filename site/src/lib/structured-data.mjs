// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// The schema.org description of a page, for its <head> (JSON-LD).
//
// The home pages describe the software and the site. Every other page is an
// article about it, with its place in the site. A node names only what the
// repository holds: the release registries are the ones the install pages use,
// and the feature list is the home page's own figures.
const SITE = "https://docs.jmrp.io/arcane-mcp/";
const REPOSITORY = "https://github.com/jmrplens/arcane-mcp";

// The maintainer, by the identifier his own site gives him.
const PERSON = {
	"@type": "Person",
	"@id": "https://jmrp.io/#person",
	name: "José M. Requena Plens",
	url: "https://jmrp.io",
};
const WEBSITE = { "@type": "WebSite", "@id": `${SITE}#website`, name: "Arcane MCP Server", url: SITE };
const SOFTWARE = {
	"@type": "SoftwareApplication",
	"@id": `${SITE}#software`,
	name: "arcane-mcp",
	url: SITE,
};

/**
 * @param {{
 *   route: string, locale: string, title: string, description: string,
 *   updated?: string, features?: string[],
 *   trail: { name: string, route: string }[],
 * }} page route is the path below the base; trail, the pages above this one,
 *   the home page first; features, on a home page only
 * @returns {object} one JSON-LD document
 */
export function structuredData({ route, locale, title, description, updated, features, trail }) {
	const url = SITE + route;
	const about = {
		name: title,
		description,
		inLanguage: locale,
		url,
		...(updated ? { dateModified: updated } : {}),
		isPartOf: WEBSITE,
		about: features ? { "@id": SOFTWARE["@id"] } : SOFTWARE,
		encoding: { "@type": "MediaObject", encodingFormat: "text/markdown", contentUrl: `${url}index.md` },
	};
	const nodes = features
		? [
				{ "@type": "WebPage", "@id": `${url}#webpage`, ...about },
				{
					...SOFTWARE,
					description,
					applicationCategory: "DeveloperApplication",
					operatingSystem: "Linux, macOS, Windows",
					license: "https://spdx.org/licenses/MIT",
					isAccessibleForFree: true,
					offers: { "@type": "Offer", price: "0", priceCurrency: "EUR" },
					downloadUrl: `${REPOSITORY}/releases/latest`,
					featureList: features,
					author: PERSON,
					sameAs: [
						REPOSITORY,
						"https://www.npmjs.com/package/@jmrp.io/arcane-mcp",
						"https://pypi.org/project/jmrplens-arcane-mcp/",
						"https://www.nuget.org/packages/jmrplens-arcane-mcp",
					],
				},
				{
					"@type": "SoftwareSourceCode",
					"@id": `${REPOSITORY}#source`,
					name: "arcane-mcp",
					codeRepository: REPOSITORY,
					programmingLanguage: "Go",
					license: "https://spdx.org/licenses/MIT",
					targetProduct: { "@id": SOFTWARE["@id"] },
				},
			]
		: [
				{
					"@type": "TechArticle",
					"@id": `${url}#article`,
					headline: title,
					mainEntityOfPage: url,
					author: PERSON,
					...about,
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
			];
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
