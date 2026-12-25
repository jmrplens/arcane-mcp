// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// The Markdown twin of every page, at the page's path with index.md at the
// end: /arcane-mcp/faq/index.md, and /arcane-mcp/index.md for the home page.
// src/lib/twin.mjs writes them; scripts/check-dist.mjs holds each page of a
// build to having one.
import type { APIRoute, GetStaticPaths } from "astro";
import { getCollection, type CollectionEntry } from "astro:content";
import { filled } from "../data/home/content.ts";
import { en } from "../data/home/en.ts";
import { es } from "../data/home/es.ts";
import { homeMarkdown, reduce, twin } from "../lib/twin.mjs";

type Entry = CollectionEntry<"docs">;

export const getStaticPaths = (async () => {
	const entries = await getCollection("docs");
	return entries.map((entry: Entry) => {
		// "faq", "reference/tools", and "index" or "es" for the home pages.
		const route = entry.id === "index" ? "" : `${entry.id}/`;
		return { params: { path: `${route}index` }, props: { entry, route } };
	});
}) satisfies GetStaticPaths;

export const GET: APIRoute<{ entry: Entry; route: string }> = ({ props: { entry, route } }) => {
	const locale = route.startsWith("es/") ? "es" : "en";
	const { title, description = "", hero } = entry.data;
	const body = hero
		? [
				hero.tagline ?? "",
				hero.actions.map(({ text, link }) => `- [${text}](${link})`).join("\n"),
				homeMarkdown(filled(locale === "es" ? es : en)),
			].join("\n\n")
		: reduce(entry.body ?? "", {
				locale,
				mdx: entry.filePath?.endsWith(".mdx") ?? false,
				name: entry.id,
			});
	return new Response(twin({ title, description, route, body, locale }), {
		headers: { "content-type": "text/markdown; charset=utf-8" },
	});
};
