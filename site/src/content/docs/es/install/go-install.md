---
title: go install
description: "Compila arcane-mcp desde su módulo de Go con go install: requisitos, la ruta del módulo, dónde queda el binario, una entrada de cliente, fijar la versión, lo que no lleva y cómo actualizarlo."
---

`go install` descarga el módulo y compila el servidor en tu máquina. El resultado es el mismo programa que el binario de la versión, pero compilado por tu toolchain y no por el flujo de publicación, así que no lleva firma ni atestación, y la versión que comunica sale del módulo de Go y no de la compilación de la versión. A partir de la primera versión, `@latest` apunta a la etiqueta de versión más reciente. Hasta entonces, `@latest` compila el commit más reciente de `main` como pseudoversión, que no es una versión publicada (consulta [Instalación](/arcane-mcp/es/install/overview/)).

## Requisitos

Go 1.27.5 o posterior. Si ya tienes Go 1.21 o posterior, el `GOTOOLCHAIN=auto` predeterminado descarga la 1.27.5 cuando el módulo la pide; con un Go más antiguo, instala antes uno actual.

## Instalar

El módulo es `github.com/jmrplens/arcane-mcp/v3`, y la orden está en `cmd/arcane-mcp`:

```bash
CGO_ENABLED=0 go install github.com/jmrplens/arcane-mcp/v3/cmd/arcane-mcp@latest
arcane-mcp --version
```

El binario queda en `$(go env GOBIN)`, o en `$(go env GOPATH)/bin` (normalmente `~/go/bin`) si `GOBIN` no está definido. `CGO_ENABLED=0` da el binario estático que distribuye la versión; el servidor no usa código C, así que no cambia nada más.

`arcane-mcp --version` muestra la versión del módulo que compiló `go install`, sin la `v` inicial: `arcane-mcp 3.0.0 (none, unknown)` para `@v3.0.0`. La compilación de la versión graba la versión, el commit y la fecha con opciones del enlazador, que `go install` no define, así que el servidor lee la versión de la información de compilación que Go registra en todo binario; una descarga del módulo no registra commit ni fecha. Esa misma versión es la que el servidor comunica a los clientes MCP, en su tarjeta de servidor, en `/healthz` y en el `User-Agent` que envía a Arcane. `go version -m $(go env GOPATH)/bin/arcane-mcp` muestra también esa información. Un `go build` en un clon informa de la versión que Go da al checkout (una pseudoversión como `3.0.0-20260102030405-0123456789ab`, con `+dirty` si hay cambios sin confirmar) y del commit y su hora; `make build` graba los suyos con opciones del enlazador (`git describe` y la hora de la compilación).

## Configurar tu cliente

Usa la ruta absoluta: un cliente arrancado desde el escritorio no ve el `PATH` de tu shell.

```json
{
  "mcpServers": {
    "arcane": {
      "command": "/home/you/go/bin/arcane-mcp",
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

Indica una etiqueta de versión en lugar de `latest`: `go install github.com/jmrplens/arcane-mcp/v3/cmd/arcane-mcp@vX.Y.Z`. `@main` compila el estado de desarrollo actual, que no es una versión.

## Verificarlo

El toolchain de Go comprueba el código del módulo contra la base de datos de sumas de comprobación de Go (`sum.golang.org`), así que compilas lo mismo que cualquier otro usuario de esa versión. El binario, en cambio, es tuyo: las firmas y atestaciones de [Verificar una versión](/arcane-mcp/es/operations/security/#verificar-una-versión) cubren los binarios del flujo de publicación, no una compilación local. Para el binario firmado, usa el [binario publicado](/arcane-mcp/es/install/binary/) o un gestor de paquetes.

## Actualizar y desinstalar

Vuelve a ejecutar el mismo `go install …@latest` para actualizar; borra `$(go env GOPATH)/bin/arcane-mcp` (o el de `GOBIN`) para desinstalar. Para compilar desde un clon, consulta [Puesta en marcha](/arcane-mcp/es/getting-started/#compilar-desde-el-código-fuente).
