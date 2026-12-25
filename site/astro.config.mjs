// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

import { defineConfig } from "astro/config";
import starlight from "@astrojs/starlight";
import starlightLinksValidator from "starlight-links-validator";
import { unified } from "@astrojs/markdown-remark";
import { afterBuild } from "./src/lib/after-build.mjs";
import { canonicalPerson } from "./src/lib/canonical-person.mjs";
import { remarkFigures } from "./src/lib/figures.mjs";
import { rehypeWideTables } from "./src/lib/wide-tables.mjs";

const siteUrl = "https://docs.jmrp.io";
const basePath = "/arcane-mcp";
const repositoryUrl = "https://github.com/jmrplens/arcane-mcp";
// The Open Graph / Twitter card, rendered from site/public/og.svg by
// make gen-brand. Crawlers need an absolute URL.
const socialImageUrl = `${siteUrl}${basePath}/og-image.png`;
const socialImageAlt =
	"Arcane MCP Server card: the crate mark, a container cube split into three faces around one node, with the tagline Arcane for your AI assistant — one catalog, three MCP surfaces";

// Pages under es/ spell /arcane-mcp/es/... themselves (test/sitelinks checks
// it); this plugin is a safety net that rewrites any /arcane-mcp/path/ link
// left in a Spanish page to /arcane-mcp/es/path/ at build time.
function remarkLocaleLinks() {
	const prefix = `${basePath}/`;
	const esPrefix = `${basePath}/es/`;
	const localise = (url) =>
		typeof url === "string" &&
		url.startsWith(prefix) &&
		!url.startsWith(esPrefix)
			? url.replace(prefix, esPrefix)
			: url;
	return (tree, file) => {
		const filePath = (file.history?.[0] || "").replaceAll("\\", "/");
		if (!filePath.includes("/docs/es/")) return;
		(function visit(node) {
			if (node.type === "link" || node.type === "definition") {
				node.url = localise(node.url);
			}
			if (
				(node.type === "mdxJsxFlowElement" ||
					node.type === "mdxJsxTextElement") &&
				node.attributes
			) {
				for (const attr of node.attributes) {
					if (attr.name === "href" || attr.name === "link") {
						attr.value = localise(attr.value);
					}
				}
			}
			if (node.children) node.children.forEach(visit);
		})(tree);
	};
}

export default defineConfig({
	site: siteUrl,
	base: basePath,
	trailingSlash: "always",
	markdown: {
		processor: unified({
			remarkPlugins: [remarkLocaleLinks, remarkFigures],
			rehypePlugins: [rehypeWideTables],
		}),
	},
	integrations: [
		canonicalPerson(),
		starlight({
			title: "Arcane MCP Server",
			description:
				"Open source Model Context Protocol server for Arcane, the Docker management platform: every Arcane capability as MCP tools, on three tool surfaces.",
			plugins: [
				starlightLinksValidator({
					errorOnRelativeLinks: false,
					errorOnFallbackPages: true,
				}),
			],
			// Brand assets are written by cmd/gen_brand (make gen-brand); see
			// docs/brand.md. The header mark has one variant per theme.
			logo: {
				light: "./src/assets/logo-light.svg",
				dark: "./src/assets/logo.svg",
				alt: "arcane-mcp",
			},
			favicon: "/favicon.svg",
			// brand.css first: the other sheets are written in its tokens.
			customCss: [
				"./src/styles/brand.css",
				"./src/styles/typography.css",
				"./src/styles/tables.css",
				"./src/styles/sidebar.css",
				"./src/styles/splash-menu.css",
				"./src/styles/home.css",
			],
			components: {
				Head: "./src/components/Head.astro",
				Header: "./src/components/Header.astro",
				Footer: "./src/components/Footer.astro",
			},
			routeMiddleware: "./src/routeData.ts",
			head: [
				{
					tag: "link",
					attrs: {
						rel: "apple-touch-icon",
						href: `${basePath}/favicon.png`,
					},
				},
				{
					tag: "link",
					attrs: { rel: "manifest", href: `${basePath}/manifest.json` },
				},
				{
					tag: "meta",
					attrs: { name: "theme-color", content: "#0d1117" },
				},
				{ tag: "meta", attrs: { property: "og:image", content: socialImageUrl } },
				{ tag: "meta", attrs: { property: "og:image:alt", content: socialImageAlt } },
				{ tag: "meta", attrs: { property: "og:image:type", content: "image/png" } },
				{ tag: "meta", attrs: { property: "og:image:width", content: "1200" } },
				{ tag: "meta", attrs: { property: "og:image:height", content: "630" } },
				{ tag: "meta", attrs: { name: "twitter:card", content: "summary_large_image" } },
				{ tag: "meta", attrs: { name: "twitter:image", content: socialImageUrl } },
				{ tag: "meta", attrs: { name: "twitter:image:alt", content: socialImageAlt } },
			],
			social: [{ icon: "github", label: "GitHub", href: repositoryUrl }],
			editLink: { baseUrl: `${repositoryUrl}/edit/main/site/` },
			lastUpdated: true,
			defaultLocale: "root",
			locales: {
				root: { label: "English", lang: "en" },
				es: { label: "Español", lang: "es" },
			},
			sidebar: [
				{
					label: "Start here",
					translations: { es: "Primeros pasos" },
					items: [
						{
							slug: "getting-started",
							label: "Getting started",
							translations: { es: "Puesta en marcha" },
						},
						{
							slug: "configuration",
							label: "Configuration",
							translations: { es: "Configuración" },
						},
						{
							slug: "install/clients",
							label: "Client setup",
							translations: { es: "Configuración de clientes" },
						},
						{
							slug: "use-cases",
							label: "Use cases",
							translations: { es: "Casos de uso" },
						},
						{
							slug: "faq",
							label: "FAQ",
							translations: { es: "Preguntas frecuentes" },
						},
						{
							slug: "changelog",
							label: "Changelog",
							translations: { es: "Registro de cambios" },
						},
					],
				},
				{
					label: "Installation",
					translations: { es: "Instalación" },
					items: [
						{
							slug: "install/overview",
							label: "Overview",
							translations: { es: "Visión general" },
						},
						{
							slug: "install/binary",
							label: "Release binary",
							translations: { es: "Binario publicado" },
						},
						{
							slug: "install/homebrew",
							label: "Homebrew",
							translations: { es: "Homebrew" },
						},
						{
							slug: "install/winget",
							label: "winget",
							translations: { es: "winget" },
						},
						{
							slug: "install/docker",
							label: "Docker",
							translations: { es: "Docker" },
						},
						{
							slug: "install/npm",
							label: "npm",
							translations: { es: "npm" },
						},
						{
							slug: "install/pypi",
							label: "PyPI",
							translations: { es: "PyPI" },
						},
						{
							slug: "install/nuget",
							label: "NuGet",
							translations: { es: "NuGet" },
						},
						{
							slug: "install/mcpb",
							label: "Claude Desktop extension",
							translations: { es: "Extensión de Claude Desktop" },
						},
						{
							slug: "install/agent-plugin",
							label: "Agent plugin",
							translations: { es: "Plugin para agentes" },
						},
						{
							slug: "install/go-install",
							label: "go install",
							translations: { es: "go install" },
						},
					],
				},
				{
					label: "Guides",
					translations: { es: "Guías" },
					items: [
						{
							slug: "tool-surfaces",
							label: "Tool surfaces",
							translations: { es: "Superficies de herramientas" },
						},
						{
							slug: "safety",
							label: "Safety",
							translations: { es: "Seguridad" },
						},
						{
							slug: "known-limits",
							label: "Known limits",
							translations: { es: "Límites conocidos" },
						},
						{
							slug: "privacy",
							label: "Privacy",
							translations: { es: "Privacidad" },
						},
						{
							slug: "streams-and-files",
							label: "Streams and files",
							translations: { es: "Flujos y ficheros" },
						},
						{
							slug: "reference/output-format",
							label: "Output format",
							translations: { es: "Formato de salida" },
						},
						{
							slug: "reference/resources",
							label: "Resources",
							translations: { es: "Recursos" },
						},
						{
							slug: "reference/prompts",
							label: "Prompts",
							translations: { es: "Prompts" },
						},
						{
							slug: "reference/completions",
							label: "Completions",
							translations: { es: "Autocompletado" },
						},
						{
							slug: "reference/icons",
							label: "Icons",
							translations: { es: "Iconos" },
						},
						{
							slug: "reference/output-schemas",
							label: "Output schemas",
							translations: { es: "Esquemas de salida" },
						},
					],
				},
				{
					label: "Operations",
					translations: { es: "Operación" },
					items: [
						{
							slug: "operations/http-deployment",
							label: "HTTP deployment",
							translations: { es: "Despliegue HTTP" },
						},
						{
							slug: "operations/security",
							label: "Security",
							translations: { es: "Seguridad del despliegue" },
						},
						{
							slug: "operations/troubleshooting",
							label: "Troubleshooting",
							translations: { es: "Solución de problemas" },
						},
					],
				},
				{
					label: "Internals",
					translations: { es: "Funcionamiento interno" },
					items: [
						{
							slug: "architecture",
							label: "Architecture",
							translations: { es: "Arquitectura" },
						},
						{
							slug: "testing",
							label: "Testing",
							translations: { es: "Pruebas" },
						},
						{
							slug: "testing/e2e-coverage",
							label: "E2E coverage",
							translations: { es: "Cobertura e2e" },
						},
						{
							slug: "testing/model-evaluation",
							label: "Model evaluation",
							translations: { es: "Evaluación con modelos" },
						},
						{
							slug: "development/release",
							label: "Releasing",
							translations: { es: "Publicación de versiones" },
						},
						{
							slug: "development/directories",
							label: "Directories and install buttons",
							translations: { es: "Directorios y botones de instalación" },
						},
					],
				},
				{
					// One page per catalog domain, written by
					// cmd/gen_tool_reference; listed from the directory so a
					// domain the catalog gains needs no edit here.
					label: "Tool reference",
					translations: { es: "Referencia de herramientas" },
					collapsed: true,
					items: [{ autogenerate: { directory: "reference/tools" } }],
				},
			],
		}),
		afterBuild(`${siteUrl}${basePath}/`),
	],
});
