---
title: Instalación
description: Todas las formas de instalar arcane-mcp —el binario de la versión, Homebrew, winget, Docker, npm, PyPI, NuGet, la extensión de Claude Desktop, un plugin para agentes o go install—, qué necesita cada una, cómo se actualiza y cómo llega una versión a cada canal.
---

:::caution[Aún no hay nada publicado]
arcane-mcp todavía no se ha publicado: no existe ninguna versión en GitHub, ni imagen, paquete, fórmula o extensión. Las órdenes de estas páginas están escritas para la primera versión y funcionan a partir de ella. No instales antes `jmrplens-arcane-mcp` desde PyPI ni NuGet: hasta la primera versión ese nombre no es de este proyecto, y quien lo registre antes recibiría tu clave de API. Por ahora, compila el servidor desde el código fuente como explica [Puesta en marcha](/arcane-mcp/es/getting-started/#compilar-desde-el-código-fuente).
:::

arcane-mcp es un único binario estático de Go sin dependencias en tiempo de ejecución. Todos los canales de abajo entregan ese binario, o un contenedor que lo envuelve, y la misma orden `arcane-mcp`, así que la elección depende de lo que ya tengas en la máquina y de cómo quieras recibir las actualizaciones, no de las funciones. Elijas el que elijas, por stdio el servidor necesita dos valores: `ARCANE_URL` y una clave de API de Arcane en `ARCANE_API_KEY` (consulta [Configuración](/arcane-mcp/es/configuration/)).

## Elige un canal

| Canal | Qué obtienes | Necesita | Actualización | Plataformas |
| --- | --- | --- | --- | --- |
| [Binario publicado](/arcane-mcp/es/install/binary/) | El binario de la versión en GitHub, suelto o en un archivo | Nada | Descargar la versión nueva | Linux, macOS 13 o posterior, Windows; amd64 y arm64, más un binario de macOS para ambas |
| [Homebrew](/arcane-mcp/es/install/homebrew/) | El binario de la versión, instalado por una fórmula del tap `jmrplens/tap` | Homebrew | `brew upgrade` | macOS 13 o posterior y Linux; Apple Silicon, Intel, arm64 y x86-64 |
| [winget](/arcane-mcp/es/install/winget/) | El ejecutable de la versión como paquete portable con la orden `arcane-mcp` | winget | `winget upgrade` | Windows; x64 y arm64 |
| [Docker](/arcane-mcp/es/install/docker/) | Una imagen de contenedor en GHCR, también en Docker Hub cuando se publique allí | Docker o un entorno compatible | Descargar una etiqueta más nueva | Imágenes `linux/amd64` y `linux/arm64` |
| [npm](/arcane-mcp/es/install/npm/) | Un paquete lanzador más un paquete de plataforma con el binario | Node.js 18 o posterior | `npm update -g`, o una versión más nueva para `npx` | Linux (glibc y musl), macOS 13 o posterior, Windows; x64 y arm64 |
| [PyPI](/arcane-mcp/es/install/pypi/) | Un wheel que pone el binario en la ruta de scripts del entorno | Python 3.9 o posterior (uv o pipx, opcionales) | Con la herramienta que lo instaló: uv, pipx o pip | Linux (glibc y musl), macOS 13 o posterior, Windows; x86-64 y arm64 |
| [NuGet](/arcane-mcp/es/install/nuget/) | Una herramienta .NET cuya orden es el binario, un paquete por identificador de runtime | El SDK de .NET 10 o posterior | Con el SDK de .NET | Linux (glibc y musl), macOS 13 o posterior, Windows; x64 y arm64 |
| [Extensión de Claude Desktop](/arcane-mcp/es/install/mcpb/) | Un paquete `.mcpb` por sistema operativo, con un formulario de ajustes | Claude Desktop 0.10.0 o posterior | Instalar el paquete nuevo | macOS 13 o posterior (Apple Silicon e Intel), Windows (x64), Linux (x86-64 y arm64) |
| [Plugin para agentes](/arcane-mcp/es/install/agent-plugin/) | Un plugin para Claude Code, y para los anfitriones de Agent Plugins, que ejecuta la imagen de contenedor | Docker o un entorno compatible, y un cliente que admita plugins | Descargar la imagen de nuevo | Las de la imagen: `linux/amd64` y `linux/arm64` |
| [go install](/arcane-mcp/es/install/go-install/) | Un binario compilado en tu máquina a partir del módulo | Go 1.27.5 o posterior (Go 1.21 o posterior la descarga) | Volver a ejecutar `go install` | Donde compile Go |

:::note[El servidor nunca se actualiza solo]
Nunca busca actualizaciones ni sustituye su propio binario, en ningún canal. Las actualizaciones llegan por lo que lo instaló: un gestor de paquetes, una etiqueta de imagen más nueva, una extensión más nueva o una descarga nueva. `arcane-mcp --version` muestra la versión, el commit y la fecha de compilación, así que siempre puedes ver qué tienes.
:::

## ¿Cuál elijo?

- **Quieres lo mínimo y ningún runtime.** El binario publicado. Homebrew y winget instalan el mismo binario y se ocupan de las actualizaciones.
- **Tu cliente ya arranca servidores con `npx`, `uvx` o `dnx`.** El paquete de npm, PyPI o NuGet, cuando la primera versión lo publique: no hay que instalar nada antes.
- **Prefieres no poner nada en el host, o despliegas para un equipo.** Docker, por stdio para un cliente o como servicio HTTP (consulta [Despliegue HTTP](/arcane-mcp/es/operations/http-deployment/)).
- **Usas Claude Desktop.** La extensión: un fichero y un formulario de ajustes que guarda la clave de API en un campo marcado como sensible.
- **Compilas tus propias herramientas con Go.** `go install`, o un clon y `make build` como en [Puesta en marcha](/arcane-mcp/es/getting-started/#compilar-desde-el-código-fuente).

## Después de instalar

Todos los canales acaban en el mismo sitio: tu cliente MCP arranca `arcane-mcp` (o la orden `docker`, `npx`, `uvx` o `dnx` que lo envuelve) con `ARCANE_URL` y `ARCANE_API_KEY` en su entorno. La mayoría de las páginas de canal tienen la entrada stdio de su orden; [Configuración de clientes](/arcane-mcp/es/install/clients/) tiene la entrada de cada cliente, por stdio y por HTTP.

- Las aplicaciones de escritorio no heredan el `PATH` de tu shell. Cuando una página dice que uses la ruta absoluta de la orden es porque un cliente arrancado desde el escritorio podría no encontrarla de otro modo.
- El servidor también lee `~/.arcane-mcp.env` (y el fichero que nombra `ARCANE_MCP_ENV_FILE` o `--env-file`), lo que deja la clave fuera de la configuración del cliente. Un `.env` en su directorio de trabajo nunca se lee, y un contenedor no ve ninguno de los dos. Consulta [Ficheros de configuración](/arcane-mcp/es/configuration/#ficheros-de-configuración).

Después, pregúntale a tu asistente algo como *«¿Qué contenedores están en marcha en Arcane?»*. En la superficie `dynamic`, la predeterminada, llama a `arcane_find_action` y luego a `arcane_execute_action` con `container.list`.

## Cómo llega una versión a cada canal

Los binarios de la versión, Homebrew, winget, npm, PyPI, NuGet y la extensión de Claude Desktop llevan los binarios que compiló GoReleaser para la versión, byte a byte; la imagen de contenedor tiene una compilación propia a partir de la misma etiqueta. El flujo de publicación los publica en este orden:

1. **La versión de GitHub** se crea como borrador con los binarios, los archivos, los SBOM, `checksums.txt` y su firma de cosign, y los paquetes de Claude Desktop, empaquetados en el mismo trabajo a partir de los mismos binarios. Todos los artefactos se atestiguan antes de que el borrador se convierta en la versión, así que una versión que puedas ver nunca está a medias.
2. **La imagen de contenedor, npm, PyPI y NuGet** se publican después, cada uno con un trabajo propio. Los trabajos de los paquetes toman los binarios de la versión, los comprueban contra el `checksums.txt` firmado y solo entonces construyen y publican.
3. **Homebrew** recibe la fórmula nueva solo para la versión más reciente (el tap sirve una única versión); **winget** recibe un pull request a `microsoft/winget-pkgs` por cada versión estable, que los revisores de Microsoft fusionan a su ritmo.
4. **La entrada del MCP Registry**, `io.github.jmrplens/arcane-mcp`, se publica cuando ya están la imagen, npm, PyPI y NuGet. Enumera las tres extensiones por sistema con su SHA-256, la imagen con su digest y los paquetes de npm, PyPI y NuGet.

Cómo comprobar lo que has descargado, canal por canal, está en [Verificar una versión](/arcane-mcp/es/operations/security/#verificar-una-versión); cómo se construye cada canal, en [Publicación de versiones](/arcane-mcp/es/development/release/).
