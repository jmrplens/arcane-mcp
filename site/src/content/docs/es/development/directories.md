---
title: Directorios y botones de instalación
description: Los manifiestos que leen los directorios de MCP, los botones de instalación con un clic y cómo se comprueban, y lo que el propietario envía a mano a cada listado.
---

Además de los canales de paquetes (ver [Publicación de versiones](/arcane-mcp/es/development/release/)), los clientes y directorios de MCP descubren servidores mediante unos cuantos manifiestos del repositorio y mediante los botones de instalación del README. El flujo de publicación publica la entrada del MCP Registry; casi todos los demás listados de abajo necesitan un paso del propietario, y cada uno existe solo cuando se ha dado ese paso.

## Los manifiestos

| Fichero | Lo lee | Se mantiene al día con |
| --- | --- | --- |
| `server.json` | El MCP Registry (y los directorios que lo replican) | `publish-registry.yml`, en cada versión más reciente ([MCP Registry](/arcane-mcp/es/development/release/#mcp-registry)) |
| `glama.json` | [Glama](https://glama.ai/mcp/servers): nombra a `jmrplens` como mantenedor que puede reclamar el listado | Escrito a mano; un test comprueba su forma |
| `plugin.json`, `mcp.json` | Los anfitriones de Agent Plugins 1.0 (agent-plugins.org): el plugin y su servidor MCP, la imagen de contenedor con todas las variables que declara `server.json` reenviadas | Escritos a mano; `test/release` valida ambos contra los esquemas de Agent Plugins incluidos y mantiene el nombre, la versión (`VERSION`), la descripción y los enlaces iguales a los de los demás manifiestos |
| `.plugin/plugin.json`, `.plugin/plugin.schema.json` | Los anfitriones que siguen con la estructura antigua de Open Plugins (un `logo` y `mcpServers: ./mcp.json`) | Escritos a mano; se validan contra su propio esquema y se mantienen iguales a `plugin.json` |
| `.claude-plugin/plugin.json`, `.claude-plugin/marketplace.json` | Claude Code: el plugin, que pide la URL de Arcane y la clave de API y ejecuta la entrada de contenedor de `mcp.json`, y el marketplace `jmrplens-arcane-mcp` que lo ofrece desde este repositorio ([Plugin para agentes](/arcane-mcp/es/install/agent-plugin/)) | Escritos a mano; `test/release` mantiene la identidad igual a la de `plugin.json`, los argumentos de docker iguales a los de `mcp.json` y las dos preguntas ligadas a las variables obligatorias. Ejecuta `claude plugin validate .` después de cambiarlos |
| `lhm.plugin.json` | El [LobeHub Marketplace](https://lobehub.com/mcp): sus distintivos de capacidades salen de los `tools`, `prompts` y `resources` del manifiesto, porque no puede inspeccionar un binario ni una imagen; `artifacts` y `deploymentOptions` nombran la imagen y los paquetes de npm y PyPI y cómo arrancar cada uno | `cmd/gen_lhm_manifest` escribe las tres listas a partir de un `tools/list`, `prompts/list` y `resources/list` reales de la superficie predeterminada; `make check` falla cuando están desfasadas. El resto se escribe a mano, y `test/release` mantiene los nombres de los paquetes iguales a los de `server.json` |
| `llms.txt` | Los asistentes y herramientas que leen el índice [llms.txt](https://llmstxt.org/) | `cmd/gen_llms` lo escribe a partir del catálogo (una línea por dominio) y comprueba cada enlace a la documentación contra las páginas del sitio; `make check` falla cuando está desfasado |
| `llms-medium.txt`, `llms-full.txt` | Los asistentes y sistemas de recuperación que siguen los enlaces de `llms.txt`: la referencia media enumera cada acción en una línea con los resúmenes de los dominios (para cargarla entera), la completa añade la nota de uso, el acceso, el ejemplo, los parámetros y los esquemas de cada acción (para buscar en ella) | `cmd/gen_llms` escribe ambas a partir del catálogo y de `internal/domaindocs`, en ASCII imprimible; `make check` falla cuando están desfasadas, y la compilación del sitio copia los tres ficheros `llms` a su raíz (`site/scripts/copy-llms.mjs`) |
| `llms-install.md` | Los asistentes a los que se pide instalar el servidor (la convención que introdujo Cline) | Escrito a mano |

Cada descripción que cita el tamaño del catálogo (`"<N> actions in <M> domains"`) se comprueba contra el catálogo, y cada `version` contra `VERSION`, así que una versión los actualiza junto con `VERSION`.

## Botones de instalación

La tabla de instalación del README tiene botones de un clic para VS Code y VS Code Insiders (que piden `ARCANE_URL` y, oculta, `ARCANE_API_KEY`), Cursor, LM Studio y Kiro (que registran marcadores para editar), todos registrando la imagen de contenedor `ghcr.io/jmrplens/arcane-mcp:latest` con `-e ARCANE_URL -e ARCANE_API_KEY`, además de los tres paquetes `.mcpb` por sistema para Claude Desktop y la orden de Claude Code. La configuración de un botón viaja dentro de su URL, así que ninguna búsqueda de texto la ve, y cada cliente la lee de una forma: la redirección de VS Code y Kiro toman JSON codificado en porcentaje, Cursor y LM Studio base64, y solo VS Code toma definiciones de avisos, de un parámetro `inputs` de primer nivel junto a `config` (insiders.vscode.dev solo reenvía `name`, ese parámetro y los campos de la entrada; los avisos anidados en `config` se pierden). `cmd/audit_install_buttons` (`make check`) lee cada botón del README, de `docs/`, de `llms-install.md` y de las fuentes del sitio según las reglas de su destino, y `mcp.json`, y los contrasta con un destino conocido y el nombre `arcane`, con la imagen que declara `server.json`, con variables que `server.json` declara e `internal/config` lee (las dos obligatorias siempre reenviadas y el bloque env fijando exactamente las reenviadas), con avisos de primer nivel en VS Code (la clave oculta) y marcadores en los demás, con una única lista de argumentos para todos los botones y con descargas de `.mcpb` de las versiones de este repositorio que declara `server.json`.

## Nombres de paquete

Un registro da un nombre a quien lo reclama primero, y el proyecto de PyPI llamado `arcane-mcp` es de un proyecto ajeno: una página que dijera al lector que descargue ese nombre con `uvx` ejecutaría código de otro con su clave de API de Arcane en el entorno. Por eso `cmd/audit_package_names` (`make check`) lee los ficheros de texto del repositorio, sea cual sea su extensión y también sin ella: los que git sigue y los nuevos que añadiría, no los que ignora, y tampoco las carpetas `testdata`, los ficheros `_test.go`, la carpeta de la propia auditoría ni los ficheros con un byte NUL. En ellos busca los nombres de paquete que se pasan a un instalador o ejecutor: `uvx`, `uv tool`, `uv run --with`, `uv pip install`, `pipx`, `pip install`, `dnx`, `dotnet tool`, `npx`, `bunx`, `npm install` y `npm exec`, `pnpm` y `yarn` (`dlx` y `add`), `brew install` y `winget install`, con los valores de `--from`, `--with`, `--spec`, `--package` e `--id`. También lee los nombres de las direcciones y distintivos de los registros (pypi.org, nuget.org y su contenedor plano, `~/.nuget/packages`, npmjs.com y el registro de npm, shields.io, y las imágenes de ghcr.io, docker.io y quay.io).

Una línea de órdenes puede continuar tras una barra invertida al final de la línea. Tras una opción que la auditoría no conoce, la palabra siguiente puede ser su valor o el paquete, así que lee esa palabra y la que le sigue. Una entrada de cliente cuenta cuando su `command` es `uvx`, `dnx`, `npx`, `bunx` o `pipx` y `args` es la clave siguiente, en JSON, TOML o YAML (una lista entre corchetes o un elemento por línea); un argumento entre comillas es uno solo, con las comas y los corchetes que lleve. No lee una orden partida de otra forma (el acento grave de PowerShell, una orden y sus argumentos en una misma lista), una entrada cuyo `args` va antes de `command` o después de otra clave, lo que sigue a un `--` suelto ni un nombre construido a partir de una variable.

Cada nombre que contiene `arcane` (en una imagen, `arcane-mcp`) tiene que ser uno que este proyecto publica:

- la distribución de PyPI que declara `server.json`, comparada como PyPI normaliza los nombres;
- la herramienta de NuGet y sus seis paquetes de ejecución (`<id>.<rid>`);
- el lanzador de npm y sus seis paquetes por plataforma (`<id>-<plataforma>`);
- las imágenes;
- una fórmula de un tap de la cuenta de GitHub del propietario (`jmrplens/tap/arcane-mcp`, o el tap local que crea `scripts/check-homebrew-formula.sh`);
- el identificador de winget `jmrplens.arcane-mcp`.

`npx --no-install` ejecuta lo que está instalado a su lado y no descarga nada, así que no se juzga. Los nombres del propio `server.json` tienen que estar en un espacio de nombres del propietario: el ámbito de npm `@jmrp.io/`, el espacio `jmrplens` de los registros de imágenes y, en PyPI y NuGet, que no tienen espacios de nombres, el prefijo `jmrplens-`.

## Distintivos del README

La fila de arriba del README responde a lo primero que mira quien llega: la versión publicada, la CI, la cobertura y el control de calidad de SonarCloud, y la puntuación de OpenSSF Scorecard. La sección **Packages and listings**, casi al final, tiene una fila para los paquetes y otra para los directorios: Glama, LobeHub y Grok Build Directory.

Un distintivo solo se muestra cuando existe la página a la que enlaza: el de un listado que no existe se muestra como un error. LobeHub y Grok Build Directory rechazan las peticiones automáticas, así que comprueba sus páginas abriéndolas en un navegador. Hasta que exista la página, el distintivo espera en un comentario HTML, como los de pkg.go.dev y MCP Toplist encima de los paquetes. Los distintivos de SonarCloud leen el análisis de `main` que `sonar.yml` publica sin ningún token guardado, y el de Scorecard lee los resultados que `scorecard.yml` publica en cada push a `main` y una vez por semana.

## Listados que envía el propietario

El texto de un listado en una web (su descripción, con las cifras que cita) se actualiza a mano de vez en cuando, no en cada versión.

Cuando un listado tenga su propia página, añade su dirección a `PAGES` en `site/src/lib/structured-data.mjs`: los [datos estructurados](/arcane-mcp/es/testing/#los-datos-estructurados-del-sitio-de-documentación) de este sitio dicen que esa página trata del mismo software.

1. **MCP Registry:** nada que hacer; `publish-registry.yml` publica cada versión más reciente.
2. **[Glama](https://glama.ai/mcp/servers/jmrplens/arcane-mcp):** Glama creó el listado por su cuenta. Después se reclamó con la sesión de GitHub de `jmrplens` (Glama comprueba la reclamación contra `glama.json`) y se le dio una configuración de compilación, con la que Glama arranca el servidor y lo puntúa. El distintivo del README muestra esa puntuación.
3. **[LobeHub Marketplace](https://lobehub.com/mcp/jmrplens-arcane-mcp):** el primer listado se hizo desde una máquina con Node.js 22 o posterior, con `npx -y @lobehub/market-cli@0.3.0 login`, `npx -y @lobehub/market-cli@0.3.0 github connect` (ambas interactivas) y `npx -y @lobehub/market-cli@0.3.0 plugin publish https://github.com/jmrplens/arcane-mcp`. Hace falta esa versión: la conexión con GitHub que pide la 0.0.50 ya no sirve para publicar. Tras cada versión posterior, `make publish-lobehub` (comprueba el manifiesto y ejecuta `plugin update`). El listado es `jmrplens-arcane-mcp`.
4. **[Grok Build Directory](https://grok-build.directory/plugins/arcane-mcp):** la nueva dirección de Cursor Directory. El repositorio se envió allí, con la sesión de GitHub.
5. **MCP Toplist:** lista los servidores del MCP Registry, así que la primera publicación en el registro debería bastar; muestra su distintivo cuando se abra allí la página del servidor (la imagen del distintivo puede responder antes que la página).
6. **Directorio de extensiones de Claude Desktop:** un formulario de envío aparte para la extensión `.mcpb`. Pide una política de privacidad ([Privacidad](/arcane-mcp/es/privacy/)) y credenciales de prueba: un Arcane accesible y una clave de API que puedan usar los revisores. Si mantener ese Arcane, y qué puede hacer esa clave (una clave de solo lectura en una instancia desechable), lo decide el propietario; hasta entonces, la extensión se ofrece solo desde las versiones publicadas.
