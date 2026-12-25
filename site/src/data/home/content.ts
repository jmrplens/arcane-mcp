// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// The shape of a landing page, and how its figures are filled in.
//
// The two pages are one object each, en.ts and es.ts, of the one type below;
// src/components/home/Home.astro lays either out. No figure is typed in
// them: a text names the one it needs, {actions} or {tokens.dynamic}, by its
// path in ../stats.json, which cmd/gen_site_stats counts from the code
// (make gen-site-stats). scripts/check-home.mjs, run by every build, fails
// when the two differ in shape or in the figures and pages they name, and
// when either has a number typed in it.
import { figure } from "../../lib/figures.mjs";

/** A figure of the strip or of a panel: its value and what it counts. */
export interface Figure {
	value: string;
	label: string;
	href?: string;
}

/**
 * Text with inline HTML (links, <code>, <strong>) where the field says so.
 * It is written in this repository, never taken from a reader.
 */
type Html = string;

export interface HomeContent {
	locale: "en" | "es";
	figures: { label: string; items: Figure[]; note: Html };
	what: {
		title: string;
		body: Html[];
		forWhom: { title: string; items: Html[] };
		isNot: { title: string; items: Html[] };
	};
	use: {
		title: string;
		lead: Html;
		install: { title: string; note: Html; code: string };
		ask: { title: string; note: Html; headers: [string, string]; rows: [Html, Html][] };
	};
	surfaces: {
		title: string;
		lead: Html;
		headers: [string, string, string, string];
		rows: { name: string; summary: string; tools: string; tokens: string; when: Html }[];
		note: Html;
	};
	safety: { title: string; lead: Html; kinds: Figure[]; items: Html[] };
	checked: { title: string; lead: Html; items: { title: string; body: Html }[] };
	start: {
		title: string;
		lead: Html;
		steps: { title: string; body: Html; code?: string; href: string; link: string }[];
		more: Html;
	};
}

const placeholder = /\{([a-zA-Z0-9.]+)\}/g;

/** Replaces each {path} of text with that figure, written as locale does. */
export function fill(text: string, locale: HomeContent["locale"]): string {
	return text.replace(placeholder, (_, path: string) => figure(path, locale));
}

/** The whole page with its figures filled in. */
export function filled(content: HomeContent): HomeContent {
	const walk = (node: unknown): unknown => {
		if (typeof node === "string") return fill(node, content.locale);
		if (Array.isArray(node)) return node.map(walk);
		if (node && typeof node === "object") {
			return Object.fromEntries(Object.entries(node).map(([key, value]) => [key, walk(value)]));
		}
		return node;
	};
	return walk(content) as HomeContent;
}
