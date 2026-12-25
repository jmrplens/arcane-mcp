// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// The English landing page. Its Spanish twin is es.ts; content.ts says how
// figures are written.
import type { HomeContent } from "./content.ts";

export const en: HomeContent = {
	locale: "en",
	figures: {
		label: "arcane-mcp in figures",
		items: [
			{
				value: "{actions}",
				label: "actions in the catalog",
				href: "/arcane-mcp/reference/tools/",
			},
			{
				value: "{domains}",
				label: "domains, from containers to backups",
				href: "/arcane-mcp/reference/tools/",
			},
			{
				value: "{tools.dynamic}",
				label: "tools a client loads by default",
				href: "/arcane-mcp/tool-surfaces/#dynamic-default",
			},
			{
				value: "~{tokens.dynamic}",
				label: "tokens those tools take in the context",
				href: "/arcane-mcp/tool-surfaces/",
			},
			{
				value: "{routes.operations}",
				label: "operations of Arcane's API covered",
				href: "/arcane-mcp/architecture/#parity-checks",
			},
			{
				value: "{e2e.covered}",
				label: "actions checked live on every surface",
				href: "/arcane-mcp/testing/e2e-coverage/",
			},
			{
				value: "{resources}",
				label: "resources and resource templates",
				href: "/arcane-mcp/reference/resources/",
			},
			{
				value: "{prompts}",
				label: "prompts for everyday workflows",
				href: "/arcane-mcp/reference/prompts/",
			},
		],
		note: 'Counted from the code, for Arcane {arcane}. The tokens are an estimate and cover the tool definitions only. The live check is the run recorded on {e2e.date} against Arcane {e2e.arcane}.',
	},
	what: {
		title: "What it is",
		body: [
			'<strong>arcane-mcp</strong> connects any <a href="https://modelcontextprotocol.io">Model Context Protocol</a> client (Claude Desktop, Claude Code, VS Code with GitHub Copilot and the rest) to an <a href="https://github.com/getarcaneapp/arcane">Arcane</a> server. You ask in plain words, and it is done through Arcane\'s own API, with Arcane\'s own permissions.',
			'It is one static binary for Linux, macOS and Windows, also published as a container image and as packages for the usual package managers. It speaks stdio to a client on your machine, or Streamable HTTP to several over the network.',
		],
		forWhom: {
			title: "Who it is for",
			items: [
				"People who run their Docker hosts with Arcane and would rather ask why a container keeps restarting than open five tabs.",
				"Anyone who already uses an MCP client and wants it to reach containers, images, Compose projects, Swarm, registries, GitOps and backups.",
				'Teams that want <a href="/arcane-mcp/operations/http-deployment/">one shared server</a> where each person acts with their own Arcane key.',
			],
		},
		isNot: {
			title: "What it is not",
			items: [
				"Not an Arcane product. It is an independent community project, not affiliated with or endorsed by the Arcane project. Arcane and Docker are names of their respective owners.",
				"Not a way around permissions. Arcane applies the roles of the key's user to every request.",
				'Not a telemetry source. Data moves only between your client, the server and your Arcane (<a href="/arcane-mcp/privacy/">Privacy</a>).',
			],
		},
	},
	use: {
		title: "What it looks like in use",
		lead: "One command to connect it, plain sentences after that.",
		install: {
			title: "Connect it to Claude Code",
			note: 'With Docker there is nothing to install. <code>--env</code> leaves the key in your shell history: <a href="/arcane-mcp/install/clients/#claude-code">Client setup</a> shows how to avoid that, and has the entry for every other client.',
			code: `claude mcp add arcane \\
  --env ARCANE_URL=https://arcane.example.com \\
  --env ARCANE_API_KEY=arc_... \\
  -- docker run -i --rm -e ARCANE_URL -e ARCANE_API_KEY \\
  ghcr.io/jmrplens/arcane-mcp:latest`,
		},
		ask: {
			title: "Then ask",
			note: 'From the <a href="/arcane-mcp/use-cases/">use cases</a>: the request, and what a correct answer does with it.',
			headers: ["You say", "What happens"],
			rows: [
				[
					"“Show me the last 20 lines of output from the container <code>web</code>.”",
					"<code>container.logs</code> reads the live log for a limited time and returns the lines.",
				],
				[
					"“The container <code>web</code> seems stuck; restart it.”",
					"<code>container.lifecycle</code> restarts it. An ordinary container loses nothing, so it does not ask. For one that a Podman unit runs from a Kubernetes manifest, or may run, it asks first.",
				],
				[
					"“Is an update waiting for any of the images the project <code>media</code> uses?”",
					"<code>project.list</code> finds the project and <code>updater.project_check</code> asks each image's registry. Nothing is pulled.",
				],
				[
					"“Clear out the anonymous volumes that no container is using any more.”",
					"<code>volume.prune</code> is destructive, so it waits for your approval, then reports the space it freed.",
				],
			],
		},
	},
	surfaces: {
		title: "One catalog, three tool surfaces",
		lead: "Every action is declared once. The surface decides how the client sees the catalog; the actions, their parameters and the safety rules are the same on all three.",
		headers: ["Surface", "Tools", "Tokens", "When to use it"],
		rows: [
			{
				name: "dynamic",
				summary: "the default: find an action, then run it",
				tools: "{tools.dynamic}",
				tokens: "~{tokens.dynamic}",
				when: "Any client, and above all one that limits the number of tools. The model searches the catalog and gets the schema of what it needs.",
			},
			{
				name: "meta",
				summary: "one tool per domain",
				tools: "{tools.meta}",
				tokens: "~{tokens.meta}",
				when: "Models that do better with a fixed list they can read up front.",
			},
			{
				name: "individual",
				summary: "one tool per action",
				tools: "{tools.individual}",
				tokens: "~{tokens.individual}",
				when: "Clients where you allow or approve tools one by one, and that can hold a list this long.",
			},
		],
		note: 'Tokens are what the tool definitions take in the model\'s context, estimated and rounded. <a href="/arcane-mcp/tool-surfaces/#how-to-choose">How to choose</a> compares the three.',
	},
	safety: {
		title: "Safe where it matters",
		lead: "Each action is marked by what a call can do, and the rules are enforced in one place, whatever the surface.",
		kinds: [
			{ value: "{kinds.read}", label: "actions only read" },
			{ value: "{kinds.write}", label: "change something" },
			{ value: "{kinds.destructive}", label: "can delete or replace something" },
		],
		items: [
			'<strong>Destructive calls wait for approval.</strong> They need <code>confirm: true</code>, or your answer in a client that can ask you (<a href="/arcane-mcp/safety/#confirmation-of-destructive-actions">Safety</a>).',
			'<strong><a href="/arcane-mcp/safety/#read-only-mode">Read-only mode</a></strong> removes every action that changes anything.',
			'<strong><a href="/arcane-mcp/safety/#safe-mode">Safe mode</a></strong> answers a change with a preview of the request instead of sending it.',
			'<strong><a href="/arcane-mcp/safety/#exclusions">Exclusions</a></strong> hide the actions or domains you choose. What still runs without asking is listed in <a href="/arcane-mcp/known-limits/">Known limits</a>.',
		],
	},
	checked: {
		title: "Held to the real Arcane",
		lead: "The catalog is generated from Arcane, and checks fail when the two drift apart.",
		items: [
			{
				title: "1:1 with the API",
				body: 'Each of the {routes.operations} operations, and {routes.extra} more routes Arcane serves outside its OpenAPI document, maps to an action. The ones left out, such as the SCIM routes only an identity provider can call and the web addresses a plugin serves itself, are listed with a reason, and <a href="/arcane-mcp/architecture/#parity-checks">an audit in CI</a> fails on any other.',
			},
			{
				title: "Tested against live servers",
				body: 'Every scenario runs on the three surfaces against disposable Arcane managers and agents, a Swarm and a Podman host. The last recorded run checked {e2e.covered} of {e2e.actions} actions on all three (<a href="/arcane-mcp/testing/e2e-coverage/">coverage</a>).',
			},
			{
				title: "Schemas from the source",
				body: "Input schemas come from Arcane's own OpenAPI document, which is generated from the code that routes the requests, so the model sees what Arcane validates.",
			},
			{
				title: "Streams become answers",
				body: 'Logs, stats, events and terminals are read for a limited time and return what arrived. Image pulls and project deployments are followed to the end (<a href="/arcane-mcp/streams-and-files/">Streams and files</a>).',
			},
		],
	},
	start: {
		title: "Start here",
		lead: "Three steps to an assistant that can work your Arcane.",
		steps: [
			{
				title: "Install it",
				body: "A release binary, Homebrew, Docker, npm, PyPI, NuGet or the Claude Desktop extension: whichever your machine already has.",
				href: "/arcane-mcp/install/overview/",
				link: "Compare the channels",
			},
			{
				title: "Point it at Arcane",
				body: "The address of your server and an API key are the whole configuration.",
				code: "ARCANE_URL=https://arcane.example\nARCANE_API_KEY=arc_...",
				href: "/arcane-mcp/getting-started/",
				link: "Getting started",
			},
			{
				title: "Choose its limits",
				body: "Start by looking only, and open it up when you trust it. One variable each.",
				code: "ARCANE_MCP_READ_ONLY=true\nARCANE_MCP_TOOL_SURFACE=dynamic",
				href: "/arcane-mcp/configuration/",
				link: "Configuration",
			},
		],
		more: 'Questions first? See the <a href="/arcane-mcp/faq/">FAQ</a>, or browse <a href="/arcane-mcp/reference/tools/">every action</a>, with its parameters and the Arcane route it calls.',
	},
};
