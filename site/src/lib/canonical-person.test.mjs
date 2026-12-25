// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

import assert from "node:assert/strict";
import { createServer } from "node:http";
import { test } from "node:test";

import { fetchPerson, PERSON_ID, personNode } from "./canonical-person.mjs";

const person = { "@type": "Person", "@id": PERSON_ID };
const answer = (status, body = "") => (response) => response.writeHead(status).end(body);
const ok = answer(200, JSON.stringify(person));

/** A server that gives its nth request the nth answer, and the last one from then on. */
async function serve(t, ...answers) {
	const seen = { requests: 0, warnings: [] };
	const server = createServer((_request, response) => {
		answers[Math.min(seen.requests++, answers.length - 1)](response);
	});
	await new Promise((listening) => server.listen(0, "127.0.0.1", listening));
	t.after(() => {
		server.closeAllConnections();
		server.close();
	});
	const url = `http://127.0.0.1:${server.address().port}/person.jsonld`;
	seen.read = (timeoutMs = 10_000) =>
		fetchPerson(url, { pausesMs: [1, 1, 1], timeoutMs, warn: (message) => seen.warnings.push(message) });
	return seen;
}

for (const [name, first, timeoutMs] of [
	["a 503", answer(503)],
	["a 429", answer(429)],
	["a dropped connection", (response) => response.destroy()],
	[
		"a body cut short",
		(response) => {
			response.writeHead(200, { "content-length": 1000 });
			response.write("{", () => response.destroy());
		},
	],
	["no answer in time", () => {}, 1_000],
]) {
	test(`the document is asked for again after ${name}`, async (t) => {
		const seen = await serve(t, first, ok);
		assert.deepEqual(await seen.read(timeoutMs), person);
		assert.equal(seen.requests, 2);
		assert.equal(seen.warnings.length, 1);
	});
}

test("a host that keeps failing stops the build, with its last answer", async (t) => {
	const seen = await serve(t, answer(500), answer(503));
	await assert.rejects(seen.read(), (error) => {
		assert.match(error.message, /identity file, http:\S+: HTTP 503 \(attempt 4\)\. The site is not built/);
		// Either word makes Astro end the output with a hint about browser code.
		assert.doesNotMatch(error.message, /document|window/);
		return true;
	});
	assert.equal(seen.requests, 4);
});

for (const [name, only, message] of [
	["a 404", answer(404), /HTTP 404 \(attempt 1\)/],
	["a page that is not JSON", answer(200, "<html>"), /JSON.* \(attempt 1\)/],
	["JSON that is no object", answer(200, "null"), /it is not the Person \S+ \(@type undefined/],
	["a node of another type", answer(200, JSON.stringify({ ...person, "@type": "Thing" })), /\(@type "Thing", @id "\S+#person"\)/],
	["a Person without an identifier", answer(200, '{"@type":"Person"}'), /\(@type "Person", @id undefined\)/],
	[
		"somebody else's Person",
		answer(200, '{"@type":"Person","@id":"https://example.org/#me"}'),
		/not the Person https:\/\/jmrp\.io\/#person \(@type "Person", @id "https:\/\/example\.org\/#me"\)/,
	],
]) {
	test(`${name} is final`, async (t) => {
		const seen = await serve(t, only, ok);
		await assert.rejects(seen.read(), message);
		assert.equal(seen.requests, 1);
	});
}

test("the node keeps the document's topics first and adds the ones it lacks", () => {
	const docker = { "@type": "Thing", name: "Docker engine", "@id": "http://www.wikidata.org/entity/Q15206305" };
	const node = personNode({ "@context": "https://schema.org", ...person, email: "a@example.org", knowsAbout: [docker, "go"] });
	assert.equal(node["@context"], undefined);
	assert.equal(node.email, "a@example.org");
	assert.deepEqual(node.knowsAbout.slice(0, 2), [docker, "go"]);
	const names = node.knowsAbout.slice(2).map(({ name }) => name);
	assert.ok(names.includes("Model Context Protocol"));
	assert.ok(!names.includes("Docker") && !names.includes("Go"));
	assert.ok(personNode(person).knowsAbout.length > names.length);
});
