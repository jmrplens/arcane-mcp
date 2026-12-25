// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Starlight route middleware: the menu of the landing pages, and the figures
// of a page's description.
//
// Starlight builds a page of the `splash` template (the two landing pages and
// the 404) without a sidebar, and renders the menu button only on a page that
// has one, so those would be the only pages without a way into the
// navigation. Only the flag is changed: the tree is computed for every page
// already. src/styles/splash-menu.css and the script in
// src/components/Header.astro make the menu a drawer there at every width.
//
// Frontmatter does not go through the Markdown plugins, so a description's
// %%figures%% (src/lib/figures.mjs) are written in here, in the head tags
// Starlight has already made from it.
import { defineRouteMiddleware } from "@astrojs/starlight/route-data";
import { fillText } from "./lib/figures.mjs";

export const onRequest = defineRouteMiddleware((context) => {
	const route = context.locals.starlightRoute;
	if (route.entry.data.template === "splash") route.hasSidebar = true;
	for (const { attrs } of route.head) {
		if (typeof attrs?.content === "string") attrs.content = fillText(attrs.content, route.lang);
	}
});
