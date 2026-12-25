// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Who maintains the project, for the structured data and the footer. The
// document that says so is on his own site's repository; every build reads it
// there, once, and the pages import the result as "virtual:canonical-person".
//
// There is no copy of it here, on purpose: a copy goes stale and then
// contradicts the original. So a build that cannot read the document stops. A
// network error, a timeout, a 429 or a 5xx is asked again after a pause; any
// other answer, and a document that is not his Person, is final.
//
// It is read from raw.githubusercontent.com and not from jmrp.io because a
// build runs on GitHub's runners, whose addresses the site's firewall may
// refuse, and the checkout comes from GitHub already.
import { setTimeout as pause } from "node:timers/promises";

const DOCUMENT = "https://raw.githubusercontent.com/jmrplens/jmrp.io/main/public/identity/person.jsonld";

/** Who the maintainer is, whatever his document says: every page refers to it. */
export const PERSON_ID = "https://jmrp.io/#person";

// Five attempts of ten seconds at most, 105 seconds with the pauses: GitHub
// answers 503 for longer than a few seconds when it does.
const PAUSES_MS = [2_000, 8_000, 15_000, 30_000];
const TIMEOUT_MS = 10_000;

/** A failure worth another attempt. */
class TransientError extends Error {}

async function readOnce(url, timeoutMs) {
	let response;
	try {
		response = await fetch(url, { signal: AbortSignal.timeout(timeoutMs) });
		if (response.ok) return await response.text();
	} catch (error) {
		// fetch says only "fetch failed" and keeps the reason in the cause.
		const reason = error.cause?.code ?? error.cause?.message;
		throw new TransientError(reason ? `${error.message} (${reason})` : error.message, { cause: error });
	}
	// Nothing reads this body, and left open it would hold the connection.
	await response.body?.cancel().catch(() => {});
	const { status } = response;
	throw new (status === 429 || status >= 500 ? TransientError : Error)(`HTTP ${status}`);
}

/** The document, if it is the maintainer's Person: an error page can be JSON too. */
function parsePerson(text) {
	const document = JSON.parse(text);
	const { "@type": type, "@id": id } = Object(document);
	if (type !== "Person" || id !== PERSON_ID) {
		throw new Error(`it is not the Person ${PERSON_ID} (@type ${JSON.stringify(type)}, @id ${JSON.stringify(id)})`);
	}
	return document;
}

/**
 * Reads the document, or throws the error that stops the build.
 * @param {string} url
 * @param {{ pausesMs?: number[], timeoutMs?: number, warn?: (message: string) => void }} [options]
 */
export async function fetchPerson(url, { pausesMs = PAUSES_MS, timeoutMs = TIMEOUT_MS, warn = console.warn } = {}) {
	for (let attempt = 1; ; attempt++) {
		try {
			return parsePerson(await readOnce(url, timeoutMs));
		} catch (error) {
			const wait = pausesMs[attempt - 1];
			if (error instanceof TransientError && wait !== undefined) {
				warn(`attempt ${attempt}: ${error.message}; trying again in ${wait} ms`);
				await pause(wait);
				continue;
			}
			// Not "document": Astro takes that word, or "window", in an error for
			// the browser's object, and adds a hint about client-side code.
			throw new Error(
				`cannot use the maintainer's identity file, ${url}: ${error.message} (attempt ${attempt}). ` +
					"The site is not built without it: see site/README.md, Structured data.",
				{ cause: error },
			);
		}
	}
}

// Each identifier was looked up in Wikidata.
const wikidata = (name, id) => ({ "@type": "Thing", name, "@id": `http://www.wikidata.org/entity/${id}` });

/** What the software is about, beside Arcane (structured-data.mjs). */
export const SUBJECTS = [wikidata("Model Context Protocol", "Q133436854"), wikidata("Docker", "Q15206305")];

// This project's topics, for the Person's knowsAbout, beside what the document
// already says.
const TOPICS = [
	...SUBJECTS,
	wikidata("Go", "Q37227"),
	wikidata("Docker Compose", "Q66317867"),
	wikidata("Podman", "Q70876440"),
	wikidata("containerization", "Q2079320"),
	wikidata("self-hosting", "Q65090673"),
];

/**
 * The document as a node of a graph: without its @context, which the graph
 * has, and with this project's topics after its own. A topic it names already,
 * by identifier or by name, stays as it has it.
 */
export function personNode({ "@context": _context, ...person }) {
	const own = person.knowsAbout ?? [];
	const keys = (topic) =>
		typeof topic === "string" ? [topic.toLowerCase()] : [topic["@id"], topic.name?.toLowerCase()].filter(Boolean);
	const known = new Set(own.flatMap(keys));
	return { ...person, knowsAbout: [...own, ...TOPICS.filter((topic) => !keys(topic).some((key) => known.has(key)))] };
}

const MODULE = "virtual:canonical-person";

/**
 * The integration: it reads the document as the build starts, so a failure is
 * the first thing the build says, and gives the pages the node as a module.
 * @returns {import("astro").AstroIntegration}
 */
export const canonicalPerson = () => ({
	name: "canonical-person",
	hooks: {
		"astro:config:setup": async ({ command, updateConfig, logger }) => {
			// The preview serves what is already built.
			if (command === "preview") return;
			const person = personNode(await fetchPerson(DOCUMENT, { warn: (message) => logger.warn(message) }));
			logger.info(`read ${person["@id"]}`);
			updateConfig({
				vite: {
					plugins: [
						{
							name: MODULE,
							resolveId: (id) => (id === MODULE ? `\0${MODULE}` : undefined),
							load: (id) => (id === `\0${MODULE}` ? `export default ${JSON.stringify(person)};` : undefined),
						},
					],
				},
			});
		},
	},
});
