---
title: PyPI
description: Qué contendrá el paquete jmrplens-arcane-mcp de PyPI a partir de la primera versión, qué sistemas cubre y por qué no hay que instalar ese nombre antes.
---

:::caution[Aún no está publicado: no instales este nombre]
arcane-mcp estará en PyPI como `jmrplens-arcane-mcp` a partir de la primera versión. Hasta entonces ese nombre no es de este proyecto y nada lo reserva: quien lo registre antes recibiría la clave de API de Arcane de todo el que lo ejecute. Las órdenes de esta página llegarán con la primera versión. Mientras tanto, compila el servidor desde el código fuente como explica [Puesta en marcha](/arcane-mcp/es/getting-started/#compilar-desde-el-código-fuente).
:::

El proyecto de PyPI serán seis wheels de plataforma, uno por binario de la versión, como distribuyen los suyos `ruff` y `uv`: el instalador elige el wheel de tu sistema y pone el binario en la ruta de scripts del entorno como la orden `arcane-mcp`. Esa orden es el propio binario de la versión, byte a byte.

:::caution[El nombre arcane-mcp de PyPI es de otro proyecto]
El proyecto de PyPI llamado `arcane-mcp` pertenece a un proyecto ajeno, no a este servidor. No lo instales nunca para este servidor: ejecutaría código de otra persona con tu clave de API de Arcane en su entorno. Solo la distribución lleva el prefijo `jmrplens-`: la orden que instala es `arcane-mcp`.
:::

## Requisitos

Python 3.9 o posterior, con [uv](https://docs.astral.sh/uv/), pipx o pip.

| Wheel | Para |
| --- | --- |
| `manylinux_2_17_x86_64` / `musllinux_1_1_x86_64` (un único wheel), y su gemelo `aarch64` | Linux en x86-64 o arm64, con glibc o musl (Alpine) |
| `macosx_13_0_x86_64`, `macosx_13_0_arm64` | macOS 13 o posterior, Intel o Apple Silicon |
| `win_amd64`, `win_arm64` | Windows en x64 o arm64 |

No hay distribución de código fuente: construirla supondría compilar el binario de Go, algo que un instalador de Python no puede hacer.

## Ejecutar o instalar

El wheel se podrá usar de dos maneras: directamente desde PyPI, sin instalar nada antes, o instalado una vez, lo que pone una orden `arcane-mcp` en tu `PATH`. En ambos casos se ejecuta el propio binario, sin Python entre tu cliente y el servidor. El wheel trae además un pequeño módulo `arcane_mcp`: `python -m arcane_mcp` ejecuta el mismo binario y `find_binary()` devuelve su ruta.

## Configurar tu cliente

Hasta la primera versión, usa la entrada de un binario compilado desde el código fuente, que está en [Configuración de clientes](/arcane-mcp/es/install/clients/). Con el paquete instalado solo cambia la orden: `arcane-mcp`, con su ruta absoluta si el cliente no ve el `PATH` de tu shell.

## Fijar una versión

PyPI no tiene etiquetas de distribución: una instalación sin versión toma la más alta, y una versión de mantenimiento anterior nunca desplaza a la más reciente. Indica la versión en todo aquello de lo que dependas.

## Verificarlo

La orden que instala un wheel es el binario de la versión que aparece en el `checksums.txt` firmado, así que la procedencia de compilación de GitHub para ese artefacto lo verifica. Cada fichero de PyPI llevará además la atestación de publicación del propio PyPI (PEP 740), que se muestra en su página. Cómo comprobar ambas cosas está en [Verificar una versión](/arcane-mcp/es/operations/security/#verificar-una-versión).

## Actualizar y desinstalar

El servidor nunca se actualiza solo: lo actualiza y lo elimina la herramienta que lo instaló (uv, pipx o pip).
