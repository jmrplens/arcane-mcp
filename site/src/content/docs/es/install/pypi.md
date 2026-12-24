---
title: PyPI
description: Ejecuta arcane-mcp con uvx, o instálalo con uv, pipx o pip —los wheels de plataforma de jmrplens-arcane-mcp que llevan el binario de la versión, una entrada de cliente, fijar la versión, verificarla y actualizarla—.
---

El proyecto de PyPI `jmrplens-arcane-mcp` son seis wheels de plataforma, uno por binario de la versión, como distribuyen los suyos `ruff` y `uv`: el instalador elige el wheel de tu sistema y pone el binario en la ruta de scripts del entorno como la orden `arcane-mcp`. Esa orden es el propio binario de la versión, byte a byte.

:::caution[El paquete se llama jmrplens-arcane-mcp]
El proyecto de PyPI llamado `arcane-mcp` pertenece a un proyecto ajeno, no a este servidor. Instala y ejecuta `jmrplens-arcane-mcp`; una orden que descargue de PyPI el nombre sin prefijo ejecutaría código de otra persona con tu clave de API de Arcane en su entorno. Solo la distribución lleva el prefijo: la orden que instala es `arcane-mcp`.
:::

## Requisitos

Python 3.9 o posterior, con [uv](https://docs.astral.sh/uv/) para `uvx` (o pipx, o pip).

| Wheel | Para |
| --- | --- |
| `manylinux_2_17_x86_64` / `musllinux_1_1_x86_64` (un único wheel), y su gemelo `aarch64` | Linux en x86-64 o arm64, con glibc o musl (Alpine) |
| `macosx_13_0_x86_64`, `macosx_13_0_arm64` | macOS 13 o posterior, Intel o Apple Silicon |
| `win_amd64`, `win_arm64` | Windows en x64 o arm64 |

No hay distribución de código fuente: construirla supondría compilar el binario de Go, algo que un instalador de Python no puede hacer.

## Ejecutar o instalar

```bash
ARCANE_URL=https://arcane.example.com ARCANE_API_KEY=… uvx --from jmrplens-arcane-mcp arcane-mcp
```

Eso ejecuta el propio binario, sin Python entre tu cliente y el servidor. `uvx jmrplens-arcane-mcp` también funciona, y es lo que implica la pista de ejecución `uvx` de la entrada del MCP Registry: el wheel trae un pequeño lanzador con ese nombre que cede el paso al mismo binario (en Linux y macOS se sustituye por el binario; en Windows queda como su proceso padre).

O instálalo una vez, lo que pone una orden `arcane-mcp` en tu `PATH`:

```bash
uv tool install jmrplens-arcane-mcp     # o: pipx install jmrplens-arcane-mcp
arcane-mcp --version
```

`pipx run --spec jmrplens-arcane-mcp arcane-mcp` lo ejecuta sin instalarlo. `pip install jmrplens-arcane-mcp` en un entorno virtual también funciona, y `python -m arcane_mcp` ejecuta el mismo binario (el pequeño módulo `arcane_mcp` del wheel tiene además `find_binary()`, que devuelve la ruta del binario).

## Configurar tu cliente

```json
{
  "mcpServers": {
    "arcane": {
      "command": "uvx",
      "args": ["--from", "jmrplens-arcane-mcp==X.Y.Z", "arcane-mcp"],
      "env": {
        "ARCANE_URL": "https://arcane.example.com",
        "ARCANE_API_KEY": "<your Arcane API key>"
      }
    }
  }
}
```

Tras `uv tool install` o `pipx install`, la orden puede ser `arcane-mcp`, con su ruta absoluta (`uv tool dir --bin` o `pipx environment --value PIPX_BIN_DIR` muestran el directorio) si el cliente no ve el `PATH` de tu shell. La entrada de cada cliente está en [Configuración de clientes](/arcane-mcp/es/install/clients/).

## Fijar una versión

Indica la versión, `jmrplens-arcane-mcp==X.Y.Z`, como hace la entrada de arriba (`uv tool install jmrplens-arcane-mcp==X.Y.Z` y `pipx install jmrplens-arcane-mcp==X.Y.Z` para una herramienta instalada). PyPI no tiene etiquetas de distribución: una instalación sin versión toma la más alta, y una versión de mantenimiento anterior nunca desplaza a la más reciente.

## Verificarlo

La orden que instala un wheel es el binario de la versión que aparece en el `checksums.txt` firmado, así que la procedencia de compilación de GitHub para ese artefacto lo verifica:

```bash
# uv tool install, pipx o pip: la orden de tu PATH es el binario
gh attestation verify "$(command -v arcane-mcp)" -R jmrplens/arcane-mcp \
  --signer-workflow jmrplens/arcane-mcp/.github/workflows/release.yml

# uvx: el binario está en la caché de uv, y el paquete dice dónde (X.Y.Z: la versión de la entrada de tu cliente)
gh attestation verify "$(uvx --from jmrplens-arcane-mcp==X.Y.Z python -c 'import arcane_mcp; print(arcane_mcp.find_binary())')" \
  -R jmrplens/arcane-mcp --signer-workflow jmrplens/arcane-mcp/.github/workflows/release.yml
```

Cada fichero de PyPI lleva además la atestación de publicación del propio PyPI (PEP 740), que se muestra en su página. El resto está en [Verificar una versión](/arcane-mcp/es/operations/security/#verificar-una-versión).

## Actualizar y desinstalar

El servidor nunca se actualiza solo.

```bash
uv tool upgrade jmrplens-arcane-mcp     # o: pipx upgrade jmrplens-arcane-mcp, pip install -U jmrplens-arcane-mcp
uv tool uninstall jmrplens-arcane-mcp   # o: pipx uninstall jmrplens-arcane-mcp, pip uninstall jmrplens-arcane-mcp
```

Con `uvx`, cambia la versión en la entrada del cliente; `uv cache clean jmrplens-arcane-mcp` elimina las copias en caché.
