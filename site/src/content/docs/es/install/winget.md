---
title: winget
description: Instala arcane-mcp en Windows con winget como paquete portable, apunta tu cliente MCP a él, fija una versión y actualízalo con winget upgrade.
---

El paquete `jmrplens.arcane-mcp` del repositorio comunitario del Administrador de paquetes de Windows (`microsoft/winget-pkgs`) es un paquete portable: winget descarga el ejecutable de la versión para tu CPU, comprueba su SHA-256 y lo deja disponible como la orden `arcane-mcp`. La primera versión se envía a mano; después, el flujo de publicación envía cada versión estable como pull request, y cada una se puede instalar cuando los revisores de Microsoft la fusionan, lo que puede tardar unos días.

:::caution[Aún no está disponible]
Los revisores de Microsoft tienen que fusionar la primera versión del paquete para que winget lo encuentre, así que las órdenes de esta página todavía no funcionan. Mientras tanto, usa el [binario publicado](/arcane-mcp/es/install/binary/) u otro canal de [Instalación](/arcane-mcp/es/install/overview/).
:::

## Requisitos

Windows 10 u 11 con winget (el Instalador de aplicación), en x64 o arm64.

## Instalar

```powershell
winget install --id jmrplens.arcane-mcp -e
arcane-mcp --version
```

`-e` (`--exact`) busca el ID exacto. Un paquete portable se instala por usuario en `%LOCALAPPDATA%\Microsoft\WinGet\Packages`, y winget pone un enlace `arcane-mcp` en `%LOCALAPPDATA%\Microsoft\WinGet\Links`, que añade a tu `PATH`; abre un terminal nuevo para que el cambio surta efecto.

## Configurar tu cliente

Un cliente arrancado antes de la instalación, o uno que no lea el `PATH` del usuario, puede no encontrar `arcane-mcp`; en ese caso, dale la ruta completa del enlace (si ese fichero no está ahí, `where.exe arcane-mcp` muestra la ruta):

```json
{
  "mcpServers": {
    "arcane": {
      "command": "C:\\Users\\you\\AppData\\Local\\Microsoft\\WinGet\\Links\\arcane-mcp.exe",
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

winget-pkgs guarda todas las versiones, incluidas las de mantenimiento. Instala una concreta con `--version` y aléjala de `winget upgrade --all` con un anclaje:

```powershell
winget install --id jmrplens.arcane-mcp -e --version X.Y.Z
winget pin add --id jmrplens.arcane-mcp
```

## Verificarlo

winget comprueba la descarga contra el SHA-256 del manifiesto, que el flujo de publicación escribió a partir del `checksums.txt` firmado de la versión. El ejecutable instalado es el artefacto de la versión byte a byte, así que `gh attestation verify` sobre él y las demás comprobaciones de [Verificar una versión](/arcane-mcp/es/operations/security/#verificar-una-versión) le valen.

## Actualizar y desinstalar

El binario nunca se actualiza solo; lo hace winget.

```powershell
winget upgrade --id jmrplens.arcane-mcp -e
winget uninstall --id jmrplens.arcane-mcp -e
```
