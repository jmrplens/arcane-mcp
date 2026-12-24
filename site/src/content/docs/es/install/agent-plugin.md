---
title: Plugin para agentes
description: Instala arcane-mcp como plugin en Claude Code, que pide la URL de tu Arcane y tu clave de API, o en un anfitrión del formato Agent Plugins, y descubre cómo llega la clave al servidor.
---

El propio repositorio es un plugin: uno que arranca la imagen de contenedor `ghcr.io/jmrplens/arcane-mcp:latest` como servidor MCP por stdio. Claude Code lo lee de `.claude-plugin/`, y los anfitriones del formato neutral [Agent Plugins](https://agent-plugins.org/) leen `plugin.json` y `mcp.json` en la raíz. La imagen no se publica hasta la primera versión; consulta [Instalación](/arcane-mcp/es/install/overview/).

## Requisitos

Docker, o un entorno compatible con una orden `docker`, en la máquina donde se ejecuta el cliente, y la URL y una [clave de API](/arcane-mcp/es/configuration/) de Arcane. `ARCANE_URL` se lee dentro del contenedor, donde `localhost` es el propio contenedor: usa el nombre del host, o `host.docker.internal` con Docker Desktop.

## Claude Code

Añade el repositorio como marketplace y después instala el plugin desde él:

```bash
claude plugin marketplace add jmrplens/arcane-mcp
claude plugin install arcane-mcp@jmrplens-arcane-mcp
```

El plugin tiene dos ajustes, ambos obligatorios: la URL de Arcane y la clave de API, un campo marcado como sensible, que Claude Code guarda aparte de los ajustes normales. Introdúcelos dentro de Claude Code, con `/plugin configure arcane-mcp@jmrplens-arcane-mcp`. La orden de instalación también los admite (`--config`), pero una clave escrita ahí queda en el historial de tu shell.

## Anfitriones de Agent Plugins

[La lista de clientes compatibles del formato](https://agent-plugins.org/compatible-clients) nombra los anfitriones, entre ellos VS Code, Cursor, GitHub Copilot y Codex. Instalarlo es un paso propio de cada anfitrión. En VS Code, por ejemplo, ejecuta **Chat: Install Plugin from Source** y dale `https://github.com/jmrplens/arcane-mcp`.

`mcp.json` no tiene dónde pedir la clave: el formato solo sustituye `${PLUGIN_ROOT}` y `${PLUGIN_DATA}` y deja cualquier otro marcador como texto. La entrada reenvía cada variable por su nombre (`-e ARCANE_URL -e ARCANE_API_KEY`), lo que la copia del entorno en el que el anfitrión arranca `docker`, y el formato permite que un anfitrión pase, omita o filtre su propio entorno. Así que puedes:

- definir `ARCANE_URL` y `ARCANE_API_KEY` donde tu anfitrión toma su entorno y volver a arrancarlo; o
- prescindir del plugin y añadir el servidor a la configuración del propio cliente, que sí tiene un sitio para los valores: [Configuración de clientes](/arcane-mcp/es/install/clients/) tiene la entrada de cada uno.

Cuando no llega ninguna de las dos variables, el servidor se niega a arrancar y dice qué falta en el log MCP del anfitrión.

## Otros ajustes

Las dos formas reenvían también los ajustes opcionales, como `ARCANE_MCP_READ_ONLY`, `ARCANE_MCP_SAFE_MODE` y `ARCANE_MCP_TOOL_SURFACE`, cuando están definidos en el entorno en el que se ejecuta el cliente; uno sin definir no se pasa y el servidor usa su valor por defecto. [Configuración](/arcane-mcp/es/configuration/) describe cada uno. Para ejecutar un binario en vez de la imagen, usa la entrada del propio cliente y no el plugin.

## Actualizar y eliminar

El plugin ejecuta la etiqueta `latest` de la imagen, y `docker run` solo descarga una imagen cuando falta, así que renuévala tú después de cada versión:

```bash
docker pull ghcr.io/jmrplens/arcane-mcp:latest
```

En Claude Code, `claude plugin marketplace update jmrplens-arcane-mcp` y `claude plugin update arcane-mcp@jmrplens-arcane-mcp` traen un plugin más nuevo. Para eliminarlo:

```bash
claude plugin uninstall arcane-mcp@jmrplens-arcane-mcp
claude plugin marketplace remove jmrplens-arcane-mcp
```

En otro anfitrión, elimina el plugin donde lo instalaste.
