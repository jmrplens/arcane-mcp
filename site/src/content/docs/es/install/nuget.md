---
title: NuGet
description: Qué contendrá la herramienta .NET jmrplens-arcane-mcp de NuGet a partir de la primera versión, qué sistemas cubre y por qué no hay que instalar ese identificador antes.
---

:::caution[Aún no está publicado: no instales este identificador]
arcane-mcp estará en nuget.org como `jmrplens-arcane-mcp` a partir de la primera versión. Hasta entonces ese identificador no es de este proyecto y nada lo reserva: quien lo registre antes recibiría la clave de API de Arcane de todo el que lo ejecute. Las órdenes de esta página llegarán con la primera versión. Mientras tanto, compila el servidor desde el código fuente como explica [Puesta en marcha](/arcane-mcp/es/getting-started/#compilar-desde-el-código-fuente).
:::

El paquete de NuGet será una herramienta .NET cuya orden es el binario de la versión, no código .NET: un paquete de entrada más un paquete por identificador de runtime, la estructura que usa el SDK de .NET 10 para las herramientas específicas de plataforma. El SDK elige el paquete de tu sistema y ejecuta el binario directamente; no se ejecuta ningún runtime de .NET mientras funciona el servidor.

Los identificadores de los paquetes llevan el prefijo del propietario, `jmrplens-`, como la distribución de PyPI; la orden que instala la herramienta conserva el nombre `arcane-mcp`. Ningún paquete de NuGet llamado `arcane-mcp` ni `arcane-mcp.<rid>` pertenece a este servidor.

## Requisitos

El SDK de .NET 10 o posterior (la estructura de herramientas específicas de plataforma es nueva en .NET 10; la herramienta apunta a `net10.0`, así que el SDK de .NET 11 también la instala). En macOS, macOS 13 o posterior, que es lo que necesitan los binarios de darwin.

| Paquete | Binario |
| --- | --- |
| `jmrplens-arcane-mcp.linux-x64`, `jmrplens-arcane-mcp.linux-arm64` | `arcane-mcp-linux-amd64`, `-arm64` |
| `jmrplens-arcane-mcp.osx-x64`, `jmrplens-arcane-mcp.osx-arm64` | `arcane-mcp-darwin-amd64`, `-arm64` |
| `jmrplens-arcane-mcp.win-x64`, `jmrplens-arcane-mcp.win-arm64` | `arcane-mcp-windows-amd64.exe`, `-arm64.exe` |

No hay paquetes `linux-musl`: el SDK pasa de `linux-musl-x64` a `linux-x64`, y el binario estático funciona en Alpine.

## Ejecutar o instalar

La herramienta se podrá usar de dos maneras: directamente desde nuget.org, sin instalar nada antes, o instalada una vez, lo que pone una orden `arcane-mcp` en `~/.dotnet/tools`.

## Configurar tu cliente

Hasta la primera versión, usa la entrada de un binario compilado desde el código fuente, que está en [Configuración de clientes](/arcane-mcp/es/install/clients/). Con la herramienta instalada solo cambia la orden: `arcane-mcp`, con su ruta absoluta (`~/.dotnet/tools/arcane-mcp`, `%USERPROFILE%\.dotnet\tools\arcane-mcp.exe` en Windows) si el cliente no ve el `PATH` de tu shell.

## Fijar una versión

NuGet no tiene etiquetas de distribución: la versión más alta es la predeterminada, y una versión de mantenimiento anterior nunca desplaza a la más reciente. Indica la versión en todo aquello de lo que dependas.

## Verificarlo

El binario de cada paquete de runtime es el artefacto de la versión que aparece en el `checksums.txt` firmado, así que la procedencia de compilación de GitHub lo verifica. Los propios paquetes los atestiguará el flujo de publicación tal como se empaquetan (nuget.org les añade encima su firma de repositorio). Cómo comprobarlos está en [Verificar una versión](/arcane-mcp/es/operations/security/#verificar-una-versión).

## Actualizar y desinstalar

El servidor nunca se actualiza solo: lo actualiza y lo elimina el SDK de .NET que lo instaló.
