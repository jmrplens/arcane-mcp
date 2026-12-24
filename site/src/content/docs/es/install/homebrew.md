---
title: Homebrew
description: Instala arcane-mcp en macOS o Linux desde el tap de Homebrew jmrplens/tap, averigua dónde queda el binario, apunta tu cliente MCP a él y actualízalo con brew upgrade.
---

La fórmula es `Formula/arcane-mcp.rb` en el tap [`jmrplens/homebrew-tap`](https://github.com/jmrplens/homebrew-tap), y el flujo de publicación la reescribe en cada versión nueva a partir del `checksums.txt` firmado de la versión. Es una fórmula de binario: elige el binario de la versión para tu sistema y tu CPU, lo comprueba contra el SHA-256 fijado en la fórmula y lo instala como `arcane-mcp`, con `LICENSE` y `THIRD_PARTY_NOTICES` en su prefijo. No se compila nada ni se instala nada más. [Instalación](/arcane-mcp/es/install/overview/) compara los canales.

## Requisitos

[Homebrew](https://brew.sh/) en macOS 13 o posterior (Apple Silicon o Intel) o Linux (x86-64 o arm64). Windows no tiene Homebrew; usa el [binario publicado](/arcane-mcp/es/install/binary/), o [winget](/arcane-mcp/es/install/winget/) cuando esté disponible.

## Instalar

```bash
brew install jmrplens/tap/arcane-mcp
arcane-mcp --version
```

El nombre completo añade el tap `jmrplens/tap` por el camino, así que no hace falta un paso `brew tap` aparte. La primera vez, Homebrew pregunta en una terminal si confías en la fórmula, porque el tap no es uno de los suyos: responde `y`, o pasa `--yes` en un script. La prueba de la propia fórmula ejecuta `arcane-mcp --version`, y `brew info arcane-mcp` muestra la versión instalada y las advertencias de la fórmula.

## Configurar tu cliente

Homebrew instala en su prefijo: `/opt/homebrew` en Apple Silicon, `/usr/local` en macOS con Intel y `/home/linuxbrew/.linuxbrew` en Linux (`brew --prefix` muestra el tuyo). Los clientes arrancados desde el escritorio no siempre ven el directorio `bin` de Homebrew, así que dales la ruta absoluta:

```json
{
  "mcpServers": {
    "arcane": {
      "command": "/opt/homebrew/bin/arcane-mcp",
      "env": {
        "ARCANE_URL": "https://arcane.example.com",
        "ARCANE_API_KEY": "<your Arcane API key>"
      }
    }
  }
}
```

La entrada de cada cliente está en [Configuración de clientes](/arcane-mcp/es/install/clients/).

## Fijar una versión

El tap sirve una única versión, la más reciente (nunca se escribe en él una versión de mantenimiento anterior, así que `brew upgrade` nunca va hacia atrás). Homebrew no puede instalar una versión anterior desde él. Para quedarte en la versión que tienes, `brew pin arcane-mcp`; `brew unpin arcane-mcp` vuelve a dejar pasar las actualizaciones. Para una versión anterior concreta, usa el [binario publicado](/arcane-mcp/es/install/binary/).

## Verificarlo

Homebrew comprueba la descarga contra el SHA-256 de la fórmula, que el flujo de publicación copió de `checksums.txt` tras verificar su firma de cosign y que es el fichero que sirve la versión. El `$(brew --prefix)/bin/arcane-mcp` instalado es el binario de la versión byte a byte, así que las comprobaciones de [Verificar una versión](/arcane-mcp/es/operations/security/#verificar-una-versión) (`gh attestation verify` sobre esa ruta) también le valen.

## Actualizar y desinstalar

El binario nunca se actualiza solo; lo hace Homebrew.

```bash
brew update
brew upgrade arcane-mcp
brew uninstall arcane-mcp
brew untap jmrplens/tap   # opcional: olvidar el tap (también sirve otras fórmulas)
```

La fórmula tiene un bloque `livecheck` sobre la última versión de GitHub, así que `brew livecheck arcane-mcp` te dice si el tap se ha quedado atrás.
