// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

import assert from "node:assert/strict";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

import { FileSystemConfigLoader, HtmlValidate } from "html-validate";

// A page in site/, so that the rules are those of site/.htmlvalidate.json.
const page = fileURLToPath(new URL("../../page.html", import.meta.url));

/** The ids that `pnpm run check` would report as missing in a page with this body. */
async function missing(body) {
	const report = await new HtmlValidate(new FileSystemConfigLoader()).validateString(body, page);
	const messages = report.results.flatMap((result) => result.messages);
	return messages.filter(({ ruleId }) => ruleId === "no-missing-references").map(({ context }) => context.value);
}

test("the check of the built pages finds a reference to an id that is not there", async () => {
	const body = (id) => `<h2 id="${id}">T</h2>
<section aria-labelledby="a"><p aria-describedby="a b">x</p></section>
<button type="button" aria-controls="a">x</button>
<label for="a">x</label>`;
	assert.deepEqual(await missing(body("a")), ["b"]);
	assert.deepEqual(await missing(body("z")), ["a", "a", "b", "a", "a"]);
});
