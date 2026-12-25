// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// The Spanish landing page, the twin of en.ts; content.ts says how figures
// are written.
import type { HomeContent } from "./content.ts";

export const es: HomeContent = {
	locale: "es",
	figures: {
		label: "arcane-mcp en cifras",
		items: [
			{
				value: "{actions}",
				label: "acciones en el catálogo",
				href: "/arcane-mcp/es/reference/tools/",
			},
			{
				value: "{domains}",
				label: "dominios, de los contenedores a las copias de seguridad",
				href: "/arcane-mcp/es/reference/tools/",
			},
			{
				value: "{tools.dynamic}",
				label: "herramientas que carga un cliente de forma predeterminada",
				href: "/arcane-mcp/es/tool-surfaces/#dynamic-predeterminada",
			},
			{
				value: "~{tokens.dynamic}",
				label: "tokens que ocupan esas herramientas en el contexto",
				href: "/arcane-mcp/es/tool-surfaces/",
			},
			{
				value: "{routes.operations}",
				label: "operaciones de la API de Arcane cubiertas",
				href: "/arcane-mcp/es/architecture/#comprobaciones-de-paridad",
			},
			{
				value: "{e2e.covered}",
				label: "acciones comprobadas en vivo en todas las superficies",
				href: "/arcane-mcp/es/testing/e2e-coverage/",
			},
			{
				value: "{resources}",
				label: "recursos y plantillas de recursos",
				href: "/arcane-mcp/es/reference/resources/",
			},
			{
				value: "{prompts}",
				label: "prompts para tareas habituales",
				href: "/arcane-mcp/es/reference/prompts/",
			},
		],
		note: 'Contado a partir del código, para Arcane {arcane}. Los tokens son una estimación y solo cubren las definiciones de las herramientas. La comprobación en vivo es la ejecución registrada el {e2e.date} contra Arcane {e2e.arcane}.',
	},
	what: {
		title: "Qué es",
		body: [
			'<strong>arcane-mcp</strong> conecta cualquier cliente de <a href="https://modelcontextprotocol.io">Model Context Protocol</a> (Claude Desktop, Claude Code, VS Code con GitHub Copilot y el resto) con un servidor <a href="https://github.com/getarcaneapp/arcane">Arcane</a>. Lo pides con tus palabras y se hace a través de la propia API de Arcane, con los permisos de Arcane.',
			'Es un único binario estático para Linux, macOS y Windows, publicado también como imagen de contenedor y como paquete para los gestores habituales. Habla stdio con un cliente de tu equipo, o Streamable HTTP con varios a través de la red.',
		],
		forWhom: {
			title: "Para quién es",
			items: [
				"Para quien gestiona sus hosts Docker con Arcane y prefiere preguntar por qué un contenedor no deja de reiniciarse a abrir cinco pestañas.",
				"Para quien ya usa un cliente MCP y quiere que llegue a contenedores, imágenes, proyectos Compose, Swarm, registros, GitOps y copias de seguridad.",
				'Para equipos que quieren <a href="/arcane-mcp/es/operations/http-deployment/">un servidor compartido</a> en el que cada persona actúe con su propia clave de Arcane.',
			],
		},
		isNot: {
			title: "Qué no es",
			items: [
				"No es un producto de Arcane. Es un proyecto independiente de la comunidad: no está afiliado al proyecto Arcane ni cuenta con su respaldo. Arcane y Docker son nombres de sus respectivos propietarios.",
				"No es una forma de saltarse los permisos. Arcane aplica en cada petición los roles del usuario de la clave.",
				'No envía telemetría. Los datos solo circulan entre tu cliente, el servidor y tu Arcane (<a href="/arcane-mcp/es/privacy/">Privacidad</a>).',
			],
		},
	},
	use: {
		title: "Cómo se usa",
		lead: "Una orden para conectarlo y, después, frases corrientes.",
		install: {
			title: "Conéctalo a Claude Code",
			note: 'Con Docker no hay nada que instalar. <code>--env</code> deja la clave en el historial de la shell: en <a href="/arcane-mcp/es/install/clients/#claude-code">Configuración de clientes</a> se explica cómo evitarlo y está la entrada de todos los demás clientes.',
			code: `claude mcp add arcane \\
  --env ARCANE_URL=https://arcane.example.com \\
  --env ARCANE_API_KEY=arc_... \\
  -- docker run -i --rm -e ARCANE_URL -e ARCANE_API_KEY \\
  ghcr.io/jmrplens/arcane-mcp:latest`,
		},
		ask: {
			title: "Y pregunta",
			note: 'De los <a href="/arcane-mcp/es/use-cases/">casos de uso</a>: la petición y lo que hace con ella una respuesta correcta.',
			headers: ["Tú dices", "Qué ocurre"],
			rows: [
				[
					"«Enséñame las últimas 20 líneas de salida del contenedor <code>web</code>».",
					"<code>container.logs</code> lee el log en directo durante un tiempo limitado y devuelve las líneas.",
				],
				[
					"«El contenedor <code>web</code> parece atascado; reinícialo».",
					"<code>container.lifecycle</code> lo reinicia. Un contenedor corriente no pierde nada, así que no pregunta. Con uno que una unidad de Podman ejecuta, o puede ejecutar, a partir de un manifiesto de Kubernetes, pregunta antes.",
				],
				[
					"«¿Hay alguna actualización pendiente para las imágenes que usa el proyecto <code>media</code>?».",
					"<code>project.list</code> encuentra el proyecto y <code>updater.project_check</code> consulta el registro de cada imagen. No se descarga nada.",
				],
				[
					"«Elimina los volúmenes anónimos que ya no usa ningún contenedor».",
					"<code>volume.prune</code> es destructiva, así que espera tu aprobación y después dice cuánto espacio ha liberado.",
				],
			],
		},
	},
	surfaces: {
		title: "Un catálogo, tres superficies de herramientas",
		lead: "Cada acción se declara una sola vez. La superficie decide cómo ve el cliente el catálogo; las acciones, sus parámetros y las reglas de seguridad son los mismos en las tres.",
		headers: ["Superficie", "Herramientas", "Tokens", "Cuándo usarla"],
		rows: [
			{
				name: "dynamic",
				summary: "la predeterminada: buscar una acción y ejecutarla",
				tools: "{tools.dynamic}",
				tokens: "~{tokens.dynamic}",
				when: "Con cualquier cliente, y sobre todo con uno que limite el número de herramientas. El modelo busca en el catálogo y recibe el esquema de lo que necesita.",
			},
			{
				name: "meta",
				summary: "una herramienta por dominio",
				tools: "{tools.meta}",
				tokens: "~{tokens.meta}",
				when: "Con modelos que trabajan mejor con una lista fija que pueden leer de antemano.",
			},
			{
				name: "individual",
				summary: "una herramienta por acción",
				tools: "{tools.individual}",
				tokens: "~{tokens.individual}",
				when: "Con clientes en los que permites o apruebas las herramientas una a una y que admiten una lista tan larga.",
			},
		],
		note: 'Los tokens son lo que ocupan las definiciones de las herramientas en el contexto del modelo, estimados y redondeados. En <a href="/arcane-mcp/es/tool-surfaces/#cómo-elegir">Cómo elegir</a> se comparan las tres.',
	},
	safety: {
		title: "Seguro donde importa",
		lead: "Cada acción está marcada según lo que puede hacer una llamada, y las reglas se aplican en un único sitio, sea cual sea la superficie.",
		kinds: [
			{ value: "{kinds.read}", label: "acciones solo leen" },
			{ value: "{kinds.write}", label: "cambian algo" },
			{ value: "{kinds.destructive}", label: "pueden borrar o sustituir algo" },
		],
		items: [
			'<strong>Las llamadas destructivas esperan aprobación.</strong> Exigen <code>confirm: true</code>, o tu respuesta en un cliente que pueda preguntarte (<a href="/arcane-mcp/es/safety/#confirmación-de-las-acciones-destructivas">Seguridad</a>).',
			'<strong>El <a href="/arcane-mcp/es/safety/#modo-de-solo-lectura">modo de solo lectura</a></strong> retira todas las acciones que cambian algo.',
			'<strong>El <a href="/arcane-mcp/es/safety/#modo-seguro">modo seguro</a></strong> responde a un cambio con una vista previa de la petición en lugar de enviarla.',
			'<strong>Las <a href="/arcane-mcp/es/safety/#exclusiones">exclusiones</a></strong> ocultan las acciones o los dominios que elijas. Lo que aun así se ejecuta sin preguntar está en <a href="/arcane-mcp/es/known-limits/">Límites conocidos</a>.',
		],
	},
	checked: {
		title: "Contrastado con el Arcane real",
		lead: "El catálogo se genera a partir de Arcane, y las comprobaciones fallan cuando los dos se separan.",
		items: [
			{
				title: "1:1 con la API",
				body: 'Cada una de las {routes.operations} operaciones, y {routes.extra} rutas más que Arcane sirve fuera de su documento OpenAPI, corresponde a una acción. Las que quedan fuera, como las rutas SCIM que solo puede llamar un proveedor de identidad y las direcciones web que sirve un plugin, están anotadas con su motivo, y <a href="/arcane-mcp/es/architecture/#comprobaciones-de-paridad">una auditoría en CI</a> falla con cualquier otra.',
			},
			{
				title: "Probado con servidores en marcha",
				body: 'Cada escenario se ejecuta en las tres superficies contra gestores y agentes Arcane desechables, un Swarm y un host Podman. La última ejecución registrada comprobó {e2e.covered} de {e2e.actions} acciones en las tres (<a href="/arcane-mcp/es/testing/e2e-coverage/">cobertura</a>).',
			},
			{
				title: "Esquemas sacados del origen",
				body: "Los esquemas de entrada salen del documento OpenAPI del propio Arcane, que se genera a partir del código que enruta las peticiones, así que el modelo ve lo que Arcane valida.",
			},
			{
				title: "Los flujos se convierten en respuestas",
				body: 'Los logs, las estadísticas, los eventos y los terminales se leen durante un tiempo limitado y devuelven lo que llegó. Las descargas de imágenes y los despliegues de proyectos se siguen hasta el final (<a href="/arcane-mcp/es/streams-and-files/">Flujos y ficheros</a>).',
			},
		],
	},
	start: {
		title: "Empieza aquí",
		lead: "Tres pasos para tener un asistente que maneje tu Arcane.",
		steps: [
			{
				title: "Instálalo",
				body: "Un binario publicado, Homebrew, Docker, npm, PyPI, NuGet o la extensión de Claude Desktop: lo que tu equipo ya tenga.",
				href: "/arcane-mcp/es/install/overview/",
				link: "Compara los canales",
			},
			{
				title: "Dile dónde está Arcane",
				body: "La dirección de tu servidor y una clave de API son toda la configuración.",
				code: "ARCANE_URL=https://arcane.example\nARCANE_API_KEY=arc_...",
				href: "/arcane-mcp/es/getting-started/",
				link: "Puesta en marcha",
			},
			{
				title: "Elige sus límites",
				body: "Empieza dejándole solo mirar y dale más cuando te fíes. Una variable para cada cosa.",
				code: "ARCANE_MCP_READ_ONLY=true\nARCANE_MCP_TOOL_SURFACE=dynamic",
				href: "/arcane-mcp/es/configuration/",
				link: "Configuración",
			},
		],
		more: '¿Tienes dudas antes? Consulta las <a href="/arcane-mcp/es/faq/">preguntas frecuentes</a>, o recorre <a href="/arcane-mcp/es/reference/tools/">todas las acciones</a>, con sus parámetros y la ruta de Arcane que llaman.',
	},
};
