---
title: Publicación de versiones
description: Cómo se construye, firma, atestigua y publica una versión de arcane-mcp —el flujo de publicación, el ensayo, los artefactos, cómo verificarlos y qué hay que preparar en GitHub antes de la primera etiqueta.
---

Una versión se publica al subir una etiqueta `v*` sobre un commit de `main`; nada más publica. Entre una etiqueta y otra, el mecanismo de publicación está inactivo: se puede ensayar en GitHub sin publicar nada, y todo salvo la firma y las atestaciones se puede comprobar en local sin credenciales.

```bash
make release-check                          # goreleaser check, actionlint, comprobación de fijaciones y de avisos
make release-snapshot RELEASE_TAG=v3.0.0    # todos los artefactos en dist/, nada firmado ni publicado
make release-preflight                      # lo que decide preflight para la versión de VERSION (REHEARSAL=true: como en un ensayo)
make image-smoke                            # la imagen de contenedor para linux/amd64, pasada por la prueba de humo
make check-server-json                      # server.json frente al esquema y las reglas del registro (sin red)
make check-mcpb                             # los manifiestos de la extensión frente al esquema MCPB, y los dos scripts
make mcpb                                   # los paquetes .mcpb en dist/assets, tras make release-snapshot
make check-npm                              # el lanzador npm, las listas de plataformas y los dos scripts npm (sin red)
make npm                                    # los paquetes npm en dist/npm, validados y ejecutados desde sus tarballs
make check-pypi                             # la línea del README de PyPI, los dos scripts de wheels y el flujo (sin red)
make pypi                                   # las wheels de PyPI en dist/pypi, validadas, instaladas en un venv y ejecutadas
make check-nuget                            # la línea del README de NuGet, los dos scripts de paquetes y el flujo (sin red)
make nuget                                  # los paquetes de NuGet en dist/nuget, validados, instalados con dotnet tool y dnx y ejecutados
make check-homebrew                         # el generador de la fórmula, el ensayo del tap y el flujo (sin red)
make homebrew                               # la fórmula en dist/homebrew; con Docker, brew style, audit, install y test
make check-winget                           # los manifiestos de winget contra sus esquemas, y el flujo (sin red)
make winget                                 # los manifiestos de winget de la instantánea en dist/winget, contra los esquemas
```

`release-check` y `release-snapshot` necesitan [GoReleaser](https://goreleaser.com/) y [syft](https://github.com/anchore/syft) en el `PATH`, en las versiones que fija `.github/workflows/release.yml` (`mk/release.mk` nombra las mismas, y un test comprueba que ambas listas coinciden); los dos avisan cuando el GoReleaser del `PATH` es de otra versión. `actionlint` es opcional, pero tiene que ser reciente: la 1.7.12 funciona, mientras que la 1.7.7 señala errores en flujos válidos y hace fallar el objetivo.

## El flujo de publicación

`.github/workflows/release.yml` se ejecuta al subir una etiqueta `v*` o al lanzarlo a mano:

| Trabajo | Qué hace |
| --- | --- |
| `preflight` | Determina la versión: la etiqueta subida o, al lanzarlo a mano, el fichero `VERSION` (la entrada opcional `tag` debe coincidir con él). `scripts/release-order.sh` rechaza todo lo que no sea un `vMAYOR.MENOR.PARCHE` simple, un `VERSION` que no coincida y una etiqueta cuya versión no tenga sección en la página del [registro de cambios](/arcane-mcp/es/changelog/) en inglés o en español (un encabezado `## vX.Y.Z`, seguido opcionalmente de la fecha: `## v3.0.0 (2026-11-20)`; en un ensayo, la falta de sección es un aviso y la ejecución sigue), y decide si la etiqueta es la versión estable más reciente (una inferior es una corrección de una rama anterior). Una etiqueta subida debe apuntar a un commit de `main`. |
| `gate` | Llama a `ci.yml` sobre el commit etiquetado: tests y cobertura, e2e de transporte, código generado y paridad, compilación cruzada, lint, govulncheck, la instalación de las herramientas de la subida a PyPI fijadas con hashes (`pypi-upload-tools`) y el análisis de dependencias con OSV-Scanner (`dependency-vulns`), así que un aviso recién publicado o una caída de OSV.dev retienen la etiqueta hasta que se corrige, se aparta en `osv-scanner.toml` o OSV.dev vuelve a responder. |
| `e2e` | Llama a `e2e.yml` sobre el commit etiquetado, junto a `gate`: el entorno Docker-in-Docker de instancias reales de Arcane y la batería en vivo, cada escenario en las tres superficies de herramientas a través del binario compilado, en dos ramas paralelas, por stdio y por Streamable HTTP ([Pruebas](/arcane-mcp/es/testing/#la-batería-de-extremo-a-extremo)). `build` espera a las dos, así que nunca se construye una versión de un árbol que la batería en vivo no haya pasado. Eso incluye los esquemas de salida: un resultado que no encaja con el esquema de su acción hace fallar la pata stdio, donde el servidor lo ajusta, o la pata http, que valida los valores de Arcane, y así bloquea la versión hasta que se corrija el esquema o su excepción ([Pruebas](/arcane-mcp/es/testing/#solo-lectura-modo-seguro-y-esquemas-de-salida)). Bastante más de una hora por rama, en paralelo con `gate`, dentro de los límites de `e2e.yml` (`go test -timeout 150m`, un trabajo de 180 minutos). El registro de cobertura de cada rama es un artefacto de la ejecución (`e2e-coverage-stdio`, `e2e-coverage-http`). También se ejecuta en un ensayo. |
| `build` | GoReleaser (`.goreleaser.yml`) construye todos los artefactos en una versión en **borrador** y firma `checksums.txt`; después el trabajo verifica esa firma, comprueba que el binario informa de la versión publicada, atestigua la procedencia de cada artefacto y los guarda como el artefacto de flujo `release-dist`. También empaqueta las extensiones de Claude Desktop a partir de los binarios sueltos, las adjunta al borrador y atestigua su procedencia; después escribe las dos atestaciones en `arcane-mcp.intoto.jsonl`, comprueba que nombra exactamente los ficheros que publica la versión, verifica cada fichero contra él y lo adjunta al borrador (ver [Verificar una versión](#verificar-una-versión)). |
| `reproduce` | Recompila cada binario desde una descarga limpia del commit que compiló `build` (historial completo, la cadena de herramientas de `go.mod`, sin caché de Actions, los artefactos descargados fuera de la copia) con la receta que declara `.goreleaser.yml`, monta el binario universal de macOS con las dos recompilaciones de darwin en el orden de las porciones publicado, y compara los siete byte a byte con `checksums.txt` (`cmd/reproduce_release`). Se ejecuta también en un ensayo; `publish` lo espera. |
| `publish` | El último paso: convierte el borrador en la versión publicada, marcada como **Latest** solo cuando preflight dice que es la estable más reciente. |
| `publish-image` | Después de `publish`: `publish-image.yml` construye, prueba, sube, firma y atestigua la imagen de contenedor (ver [Imágenes de contenedor](#imágenes-de-contenedor)). |
| `publish-npm` | Después de `publish`: `publish-npm.yml` construye, valida y publica los paquetes npm (ver [npm](#npm)). |
| `publish-pypi`, `upload-pypi` | Después de `publish`: `publish-pypi.yml` construye y valida las wheels de PyPI, y `upload-pypi` las sube (ver [PyPI](#pypi)). |
| `publish-nuget`, `upload-nuget` | Después de `publish`: `publish-nuget.yml` construye y valida los paquetes de NuGet, y `upload-nuget` los atestigua y los sube (ver [NuGet](#nuget)). |
| `verify-published` | Después de todos los que publican: vuelve a leer cada canal y lo contrasta con el `checksums.txt` firmado, sin permisos de escritura (ver [Verificar lo que se publicó](#verificar-lo-que-se-publicó)). |
| `publish-homebrew` | Después de `verify-published`, solo la versión más reciente: `publish-homebrew.yml` confirma la fórmula en el tap `jmrplens/homebrew-tap` (ver [Homebrew](#homebrew)). |
| `publish-winget` | Después de `verify-published`: `publish-winget.yml` valida los manifiestos de winget y abre la pull request de la versión en `microsoft/winget-pkgs` (ver [winget](#winget)). |
| `publish-registry` | Después de `verify-published`: `publish-registry.yml` sella `server.json` y lo publica en el MCP Registry (ver [MCP Registry](#mcp-registry)). |

El borrador oculta las versiones a medias: ni instaladores ni gestores de paquetes ven una versión cuyos artefactos aún se están subiendo y, con las versiones inmutables, una versión se publica una sola vez y completa. Por eso cualquier trabajo que añada un artefacto a la versión (los paquetes `.mcpb`, por ejemplo) debe terminar antes de `publish`.

### Ensayo

Lanza el flujo a mano (Actions → Release → Run workflow, o `gh workflow run release.yml --ref <rama>`). Un lanzamiento manual es siempre un ensayo: ejecuta `preflight`, `gate`, la batería en vivo (`e2e`) y `build` sobre la referencia elegida, con la versión que indica `VERSION`, en el entorno `release-rehearsal`. Una página del registro de cambios sin la sección de la versión solo produce un aviso aquí, para poder ensayar `main` antes de elegir la versión, pero la etiqueta se rechazaría. GoReleaser se ejecuta como instantánea con `--skip=publish,sign`, así que no hay versión en GitHub, ni etiqueta, ni firma o atestación en un registro de transparencia público, ni subida de imagen; `publish` se omite, `publish-image` construye y prueba la imagen sin iniciar sesión en ningún registro, `publish-npm` construye, valida y empaqueta los paquetes npm, `publish-pypi` y `publish-nuget` construyen y validan las wheels y los paquetes de NuGet (`publish-pypi` ejecuta además el script de subida a PyPI con `--dry-run`; `upload-pypi` y `upload-nuget` se omiten), `verify-published` vuelve a leer los paquetes de la propia ejecución desde sustitutos locales de los registros, `publish-homebrew` confirma la fórmula en un clon local del tap y la muestra, `publish-winget` valida los manifiestos y ejecuta komac en seco, y `publish-registry` sella `server.json` con los paquetes del ensayo y pide al registro que lo valide (solo lectura). Los artefactos quedan siete días en el artefacto `release-dist` de la ejecución, y el resumen del trabajo los lista con su tamaño.

### Enganches de canal

Cada canal de distribución (imágenes de contenedor, MCP Registry y `.mcpb`, npm, PyPI, NuGet, Homebrew, winget) es un flujo reutilizable propio, `.github/workflows/publish-<canal>.yml` con `on: workflow_call`, llamado desde `release.yml` con las entradas `release_tag`, `version`, `newest`, `rehearsal` y `artifact`. Todos existen ya; PyPI y NuGet suben desde un trabajo del propio `release.yml`, porque su publicación de confianza rechaza el token de un flujo reutilizable. Homebrew y winget anuncian una versión en repositorios ajenos a este, así que ambos esperan a `verify-published`, la verificación posterior a la publicación de todos los canales. Los artefactos de la propia versión (los paquetes `.mcpb`) los adjunta `build`, antes de `publish`, porque una versión inmutable no admite ninguno después; los canales van después de `publish` y, en un ensayo, toman su entrada del artefacto `release-dist` y no publican nada.

## Artefactos

| Artefacto | Qué es |
| --- | --- |
| `arcane-mcp-<so>-<arquitectura>` (`.exe` en Windows) | Binarios sueltos para linux, darwin y windows en amd64 y arm64, los ficheros que consumen los gestores de paquetes |
| `arcane-mcp-darwin-universal` | Un único binario de macOS para ambas arquitecturas |
| `arcane-mcp_<versión>_<so>_<arquitectura>.tar.gz` (`.zip` en Windows) | Archivos con el binario, `LICENSE`, `README.md` y `THIRD_PARTY_NOTICES` |
| `<binario>.sbom.json` | SBOM SPDX de cada binario suelto (syft, con las licencias leídas de la caché de módulos) |
| `THIRD_PARTY_NOTICES` | Textos de licencia, aviso y patentes de la biblioteca estándar de Go y de cada módulo que enlazan los binarios, y la licencia del documento OpenAPI de Arcane que llevan incrustado |
| `checksums.txt` | SHA-256 de todos los artefactos anteriores |
| `checksums.txt.sigstore.json` | Firma cosign sin claves de `checksums.txt` (paquete Sigstore: firma y certificado) |
| `arcane-mcp-{darwin,windows,linux}.mcpb`, `arcane-mcp.mcpb` | Extensiones de Claude Desktop, una por sistema y una para los tres (ver [Extensión de Claude Desktop](#extensión-de-claude-desktop)); no figuran en `checksums.txt` (se construyen después de que GoReleaser lo firme), las cubre su propia atestación de procedencia y, a las tres por sistema, el SHA-256 de `server.json` |
| `arcane-mcp.intoto.jsonl` | La procedencia de compilación SLSA de todos los ficheros anteriores como artefacto de la versión: una línea por atestación (los ficheros de `checksums.txt` y después las extensiones), cada una el paquete Sigstore que escribió el paso de atestación, en la forma que lee `gh attestation verify --bundle` |

Los binarios son estáticos (`CGO_ENABLED=0`), se compilan con `-trimpath` y llevan la versión, el commit abreviado y la fecha **del commit** (`arcane-mcp --version`), con las fechas de fichero fijadas a la del commit. Dos compilaciones del mismo commit dan binarios, archivos y avisos idénticos byte a byte. Cada ejecución de publicación lo demuestra para los binarios: el trabajo `reproduce` los recompila desde una descarga limpia y compara cada uno con `checksums.txt` (`go run ./cmd/reproduce_release -published <directorio con checksums.txt y el binario universal> -tag vX.Y.Z` hace lo mismo desde cualquier copia limpia del commit, con la cadena de herramientas que selecciona `go.mod`; un fichero sin seguimiento en la copia hace que Go marque `vcs.modified=true` y que todos los binarios difieran. El commit abreviado que llevan los binarios es el `%h` de git, cuya longitud crece con el número de objetos del repositorio, así que una copia posterior puede abreviar el mismo commit de otra forma: el comando encuentra la longitud de la versión recompilando el primer binario con el commit abreviado de 7 a 16 caracteres hasta que uno coincide, y solo puede coincidir un prefijo del commit de la copia. En una etiqueta, el trabajo verifica antes `checksums.txt` contra su firma cosign). El binario universal se monta como lo dispone GoReleaser (una cabecera fat big-endian y cada porción en el siguiente múltiplo de 2^14), en el orden de porciones que lleva el publicado, así que solo tienen que coincidir las dos recompilaciones de darwin. GoReleaser compila una plataforma cada vez (`--parallelism=1`) porque el binario universal apila las dos compilaciones de darwin en el orden en que terminaron. Los documentos SBOM difieren en su fecha de creación y su espacio de nombres, no en su contenido.

`THIRD_PARTY_NOTICES` está en el repositorio y lo genera `cmd/gen_third_party_notices` a partir de lo que enlaza `./cmd/arcane-mcp` en cada plataforma de publicación (`go list -deps`), no de `go.mod`, que también lista módulos que solo usan los tests y las herramientas. La licencia del documento OpenAPI de Arcane, que los binarios llevan incrustado, sale de `api/LICENSE.arcane`. `make check` falla si está desactualizado; tras cambiar una dependencia, ejecuta `make gen-third-party-notices`.

## Verificar una versión

```bash
cosign verify-blob \
  --bundle checksums.txt.sigstore.json \
  --certificate-identity "https://github.com/jmrplens/arcane-mcp/.github/workflows/release.yml@refs/tags/vX.Y.Z" \
  --certificate-oidc-issuer "https://token.actions.githubusercontent.com" \
  checksums.txt
sha256sum --check --ignore-missing checksums.txt

gh attestation verify arcane-mcp-linux-amd64 --repo jmrplens/arcane-mcp \
  --signer-workflow jmrplens/arcane-mcp/.github/workflows/release.yml
```

La procedencia es además un artefacto de la versión, `arcane-mcp.intoto.jsonl`, así que una descarga se puede verificar contra el propio fichero de la versión en lugar del almacén de atestaciones de GitHub (sin `gh auth login`; la raíz de confianza pública de Sigstore se sigue descargando):

```bash
gh attestation verify arcane-mcp-linux-amd64 --bundle arcane-mcp.intoto.jsonl --repo jmrplens/arcane-mcp \
  --cert-identity "https://github.com/jmrplens/arcane-mcp/.github/workflows/release.yml@refs/tags/vX.Y.Z"
```

Antes de adjuntarlo, el trabajo de construcción lo contrasta con la versión (`scripts/release_provenance.py`): sus declaraciones deben nombrar exactamente las líneas de `checksums.txt` y el SHA-256 de cada `.mcpb`, sin que falte ni sobre ninguno, cada uno de esos ficheros debe tener ese resumen, y después cada fichero se verifica contra el paquete con la identidad del flujo de publicación en la etiqueta. Un ensayo escribe los mismos sujetos como declaraciones sin firmar y ejecuta las mismas comprobaciones de sujetos y resúmenes, así que un `checksums.txt` con una línea añadida o un fichero que difiere de él también falla ahí; solo las firmas esperan a una etiqueta.

### Verificar lo que se publicó

Las comprobaciones anteriores prueban lo que hizo la construcción. Tras una versión real, el trabajo `verify-published` vuelve a leer cada canal desde donde lo obtienen los usuarios y lo contrasta con el `checksums.txt` firmado de la versión, en un trabajo sin permisos de escritura, sin secretos y sin identidad OIDC (solo `contents: read`):

1. el `checksums.txt` que sirve la versión, contrastado con su firma cosign (identidad `release.yml@refs/tags/vX.Y.Z`): la referencia de todo lo demás;
2. la imagen: el digest de `ghcr.io/jmrplens/arcane-mcp:X.Y.Z` debe llevar la firma de `publish-image.yml` e imprimir esta versión, y Docker Hub, cuando tenga la etiqueta, debe servir el mismo índice (el binario de la imagen se construye aparte de los binarios de la versión, así que `checksums.txt` no puede nombrarlo);
3. `scripts/verify_published.py`, solo biblioteca estándar y anónimo:
   - **versión de GitHub:** cada artefacto que nombra `checksums.txt`, descargado y con su hash, cada paquete `.mcpb` comparado con la copia de la construcción, y `arcane-mcp.intoto.jsonl`, cuyas declaraciones deben nombrar exactamente esos ficheros con esos resúmenes (antes del script, el trabajo descarga además cada artefacto y lo verifica contra ese fichero con `gh attestation verify --bundle`);
   - **npm:** el lanzador en esta versión fija a ella los seis paquetes de plataforma, el binario y `THIRD_PARTY_NOTICES` de cada paquete de plataforma son los firmados, y los siete tarballs son exactamente los ficheros que validó `publish-npm` (su salida `npm_sha256`; `publish-npm.sh` vuelve a empaquetar para publicar, y los paquetes son reproducibles byte a byte), así que un script de instalación añadido o un `cli.js` cambiado fallan, con el `dist.integrity` (sha512) de npm contrastado con cada descarga;
   - **PyPI:** cada una de las seis wheels lleva el binario y los avisos firmados, y es exactamente el fichero que validó `publish-pypi` (su salida `wheels_sha256`);
   - **NuGet:** el puntero aparece en esta versión, cada paquete de runtime lleva el binario firmado, y los siete paquetes, quitada la firma de repositorio de nuget.org (`.signature.p7s`) como NuGet define un paquete sin firmar, son los ficheros que validó `publish-nuget` y atestiguó `upload-nuget` (su salida `packages_sha256`).

El MCP Registry, el tap de Homebrew y winget esperan a este trabajo, así que una caída de cualquier registro los retrasa a los tres hasta que se vuelva a ejecutar (a propósito: anuncian la versión solo cuando todos los canales la sirven), porque cada uno anuncia la versión a personas y servicios ajenos a este repositorio: ninguno debe nombrar paquetes que no se hayan vuelto a leer y resultado ser los bytes firmados. Eso le cuesta a la publicación en el registro el tiempo de la verificación (minutos; la validación de NuGet es lo largo), que un listado puede permitirse.

Un registro que aún no ha terminado de publicar responde 404 (nuget.org solo lista una versión tras validar su subida), así que las descargas se reintentan, con 30 segundos entre intentos, contra plazos de reloj contados desde el inicio del paso: GitHub, npm y PyPI hasta los 15 minutos, NuGet hasta los 40, y ninguna petición después de los 45, cada una con un tiempo máximo de 60 segundos, de modo que incluso un servidor que no responde acaba en la lista de problemas dentro de los 50 minutos que puede durar el trabajo. Un digest que no coincide nunca se reintenta: el trabajo falla en el acto y nombra el canal, el fichero y los dos digests.

**Un fallo** significa que un canal sirve algo distinto de lo que firmó la versión, o que nunca lo sirvió. Nada anuncia la versión (el registro, el tap y winget se omiten), pero lo ya publicado se queda: una versión equivocada de npm, PyPI o NuGet no se puede sustituir, solo marcar como obsoleta, retirar u ocultar, y el arreglo es una versión nueva. Un fallo que solo dice que una descarga nunca volvió (la espera agotada) es retraso o una caída: **vuelve a ejecutar los trabajos fallidos** desde la página de la ejecución, lo que repite `verify-published` y después los trabajos que esperan a él. El script también se ejecuta a mano cuando se quiera, contra cualquier versión publicada: `python3 scripts/verify_published.py X.Y.Z checksums.txt --retry-budget 0` (el paso de la imagen es del flujo).

**En un ensayo** no se publica nada, así que el trabajo sirve los paquetes de la propia ejecución (los artefactos `release-dist`, `npm-packages`, `pypi-wheels` y `nuget-packages`) desde sustitutos locales de los registros (`scripts/fake_registries.py`, que añade una firma de repositorio a cada paquete de NuGet como hace nuget.org) y ejecuta la misma comparación contra el `checksums.txt` de la instantánea; la imagen y la firma de las sumas no se comprueban, y lo dice. En local, `make verify-published` hace lo mismo tras `make release-snapshot`, `make npm`, `make pypi`, `make nuget` y `make mcpb`; `make check-verify-published` ejecuta el script contra paquetes sustitutos construidos con los scripts de construcción reales (parte de `go test ./...`).

## Imágenes de contenedor

`publish-image.yml` publica `ghcr.io/jmrplens/arcane-mcp` y, cuando existen los secretos `DOCKERHUB_USERNAME` y `DOCKERHUB_TOKEN`, `docker.io/jmrplens/arcane-mcp` (sin ellos Docker Hub se omite con un aviso). La imagen es el binario estático sobre `gcr.io/distroless/static-debian13:nonroot`, construido desde el `Dockerfile` para `linux/amd64` y `linux/arm64`, con la licencia y `THIRD_PARTY_NOTICES` en `/usr/share/licenses/arcane-mcp/`, las etiquetas OCI e `io.modelcontextprotocol.server.name=io.github.jmrplens/arcane-mcp`. Su binario lleva los mismos datos que los binarios de la versión (`arcane-mcp --version` da la versión sin la `v`, el commit abreviado y la fecha del commit).

| Etiqueta | Cuándo |
| --- | --- |
| `X.Y.Z` | En cada versión |
| `X.Y`, `latest` | Solo en la versión estable más reciente; una corrección de una rama anterior no mueve ninguna |

Dos trabajos, para que el que ejecuta las herramientas de construcción nunca tenga la identidad de firma y una firma fallida se reintente sobre el digest ya subido sin reconstruir:

- **build**: cada plataforma se construye, se carga y se pasa por `scripts/smoke-test-image.sh` (arm64 con QEMU); después una única construcción multiarquitectura, con el SBOM y la procedencia de BuildKit dentro del índice, se sube a ambos registros a la vez, de modo que el digest es el mismo en los dos. syft escribe un SBOM SPDX por plataforma, y el trabajo falla si no nombra el servidor como `v<versión>`. En la versión más reciente, la descripción de Docker Hub se sustituye por `docker/README.md`.
- **sign-attest**: firma sin claves con cosign el índice y sus manifiestos de plataforma en ambos registros, y atestigua la procedencia SLSA y los SBOM del índice y de ambas plataformas, adjuntos en ghcr.io y guardados en el almacén de atestaciones de GitHub.

La construcción de la imagen conserva `-ldflags` en la información de compilación del binario (sin `-trimpath`), porque ahí leen los analizadores de SBOM la versión del servidor: el contexto de construcción no incluye `.git` y, con `-trimpath`, syft da el módulo como `UNKNOWN`.

La prueba de humo no necesita Arcane ni credenciales. Para cada imagen comprueba `--version`, las etiquetas y el usuario sin privilegios, la versión en la información de compilación, los ficheros de licencia, un `initialize` y un `tools/list` de MCP por stdio, y `/healthz` más un `initialize` por Streamable HTTP. `docker-ci.yml` ejecuta hadolint y la prueba de humo para ambas plataformas en cada pull request que toca la imagen; en local, `make image-smoke` (añade `IMAGE_PLATFORM=linux/arm64` donde QEMU esté registrado).

```bash
cosign verify ghcr.io/jmrplens/arcane-mcp:X.Y.Z \
  --certificate-identity "https://github.com/jmrplens/arcane-mcp/.github/workflows/publish-image.yml@refs/tags/vX.Y.Z" \
  --certificate-oidc-issuer "https://token.actions.githubusercontent.com"
gh attestation verify oci://ghcr.io/jmrplens/arcane-mcp:X.Y.Z --repo jmrplens/arcane-mcp \
  --signer-workflow jmrplens/arcane-mcp/.github/workflows/publish-image.yml
```

El certificado nombra `publish-image.yml`, no `release.yml`: un flujo reutilizable firma con su propia identidad.

Distroless no tiene shell ni cliente HTTP, así que el `HEALTHCHECK` de la imagen ejecuta el propio binario: `arcane-mcp --probe` pide `/healthz` al servidor que describe el entorno del contenedor, y un contenedor stdio se da por sano (consulta [Escucha, sondas y parada](/arcane-mcp/es/configuration/#escucha-sondas-y-parada)).

## Extensión de Claude Desktop

`scripts/build-mcpb.sh` empaqueta cuatro paquetes `.mcpb` a partir de los binarios sueltos de la versión, `mcpb/manifest.json`, `mcpb/platform.jq`, `mcpb/linux/launch.sh`, el icono de 512×512 (`site/public/logo-512.png`), `LICENSE` y `THIRD_PARTY_NOTICES`:

| Paquete | Contiene |
| --- | --- |
| `arcane-mcp-darwin.mcpb` | el binario universal de macOS |
| `arcane-mcp-windows.mcpb` | el ejecutable de Windows amd64 (Windows sobre Arm lo ejecuta emulado) |
| `arcane-mcp-linux.mcpb` | `launch.sh` y los dos binarios de Linux; el lanzador elige uno según `uname -m` |
| `arcane-mcp.mcpb` | los tres, una sola descarga para cualquier sistema |

Un manifiesto elige su orden solo por sistema operativo, así que el manifiesto de cada paquete por sistema (derivado por `mcpb/platform.jq`) lista solo su plataforma, y Claude Desktop lo rechaza en otro sistema con un mensaje claro. Los ajustes de la extensión son la URL y la clave de API de Arcane (obligatorias; la clave es un campo sensible), el entorno por defecto, la superficie de herramientas, los modos de solo lectura y seguro, omitir la verificación TLS, el nivel de registro y los iconos; cada uno llega al servidor como su variable de entorno y cada uno tiene un valor por defecto, porque el servidor toma una superficie o un entorno vacíos como un error. Las entradas se escriben en un orden, con unos permisos y unas fechas fijos, de modo que los mismos binarios dan paquetes idénticos byte a byte; después el script relee cada archivo y comprueba sus entradas, los bits de ejecución y cada ruta que nombra su manifiesto. `make check-mcpb` valida el manifiesto universal y los tres derivados frente al esquema de manifiesto MCPB (v0.3, incluido en `test/release/testdata`), comprueba cada ajuste frente a `server.json` y ejecuta ambos scripts con binarios de prueba.

## npm

`npx -y @jmrp.io/arcane-mcp` ejecuta el servidor sin instalar nada más. El lanzador `@jmrp.io/arcane-mcp` (`npm/arcane-mcp`: `package.json`, `cli.js`, `README.md`) depende de seis paquetes por plataforma como dependencias opcionales, y npm instala solo el que coincide en `os` y `cpu`:

| Paquete | Binario |
| --- | --- |
| `@jmrp.io/arcane-mcp-linux-x64`, `-linux-arm64` | `arcane-mcp-linux-amd64`, `-arm64` |
| `@jmrp.io/arcane-mcp-darwin-x64`, `-darwin-arm64` | `arcane-mcp-darwin-amd64`, `-arm64` |
| `@jmrp.io/arcane-mcp-win32-x64`, `-win32-arm64` | `arcane-mcp-windows-amd64.exe`, `-arm64.exe` |

No se ejecuta nada al instalar y no se descarga nada más que los paquetes. `cli.js` localiza el paquete de la plataforma, ejecuta su binario heredando la entrada y la salida estándar, le reenvía SIGTERM, SIGINT y SIGHUP (y lo detiene si muere el shell de npx) y termina con su código de salida o su señal; en una plataforma sin paquete indica cuáles existen. Los binarios son estáticos, así que los paquetes de Linux funcionan también con musl (Alpine). El lanzador lleva `mcpName: io.github.jmrplens/arcane-mcp`, que el MCP Registry comprueba antes de aceptar la entrada npm de `server.json`.

`publish-npm.yml`:

1. toma los binarios sueltos del artefacto `release-dist` y, fuera de un ensayo, verifica la firma cosign de `checksums.txt`;
2. construye los siete paquetes con `scripts/build-npm.mjs`, que contrasta cada binario y `THIRD_PARTY_NOTICES` con `checksums.txt` y estampa la versión en una copia del lanzador del repositorio;
3. los valida con `scripts/validate-npm.mjs`: nombres, una sola versión, MIT, la URL del repositorio que exige la publicación de confianza, `os`/`cpu`, los binarios y su bit de ejecución, el `bin`, el `mcpName` y las seis versiones fijadas del lanzador, la lista de ficheros de cada tarball, tarballs idénticos byte a byte en dos empaquetados y, desde una instalación sin red de los siete tarballs, `npx --offline --no-install arcane-mcp --version` en esa instalación (que ejecuta el lanzador instalado y nunca descarga el nombre sin ámbito de npm, que es de otro proyecto) y un `initialize` y un `tools/list` de MCP a través del lanzador;
4. los publica con `scripts/publish-npm.sh`: primero los seis paquetes por plataforma y al final el lanzador, con `--provenance`, bajo la etiqueta `latest` en la versión más reciente y `release-X.Y` en una corrección de una rama anterior; una versión que ya está en npm se omite, así que repetir la ejecución completa una publicación a medias. Un ensayo solo empaqueta.

La publicación usa la publicación de confianza de npm: no existe ningún token de npm. npm contrasta el token OIDC del trabajo con el publicador de confianza de cada paquete, que nombra el flujo que llama (`release.yml`, no `publish-npm.yml`) y el entorno `release`. Necesita npm 11.5.1 o posterior (el flujo instala una 12.x fijada, comprobada contra el SHA-512 que publica el registro) y un repositorio público para la procedencia.

### Primera publicación (una vez, a mano)

Solo se puede configurar un publicador de confianza en un paquete que ya existe, así que los siete nombres se crean una vez con paquetes provisionales (`0.0.0-bootstrap.0`: un README y la licencia, sin binario), y la primera versión real, con procedencia, la publica el flujo. Desde una copia de `main`, con sesión iniciada en npm como dueño del ámbito `@jmrp.io`:

```bash
npm login
node scripts/build-npm.mjs --bootstrap --out /tmp/arcane-mcp-npm-bootstrap
node scripts/validate-npm.mjs /tmp/arcane-mcp-npm-bootstrap
bash scripts/publish-npm.sh /tmp/arcane-mcp-npm-bootstrap 0.0.0-bootstrap.0 --tag bootstrap
```

Después, para cada uno de los siete paquetes (`@jmrp.io/arcane-mcp` y `@jmrp.io/arcane-mcp-{linux-x64,linux-arm64,darwin-x64,darwin-arm64,win32-x64,win32-arm64}`), en npmjs.com → el paquete → Settings:

1. **Trusted publisher → GitHub Actions:** organización o usuario `jmrplens`, repositorio `arcane-mcp`, nombre del flujo `release.yml`, entorno `release`, acción permitida **npm publish**. Un publicador de confianza nuevo caduca si no ha publicado nada en dos días, y uno caducado ya no se puede usar ni editar, así que configura los siete el mismo día de la etiqueta, tras un ensayo en verde; si una versión se reintenta después de ese plazo, borra cada uno caducado y vuelve a crearlo.
2. **Publishing access:** exigir autenticación en dos pasos y no admitir tokens, de modo que el flujo sea la única forma de publicar.

npm puede apuntar `latest` al paquete provisional hasta que la primera versión lo mueva. Tras esa versión, retira los provisionales:

```bash
for p in arcane-mcp arcane-mcp-linux-x64 arcane-mcp-linux-arm64 arcane-mcp-darwin-x64 arcane-mcp-darwin-arm64 arcane-mcp-win32-x64 arcane-mcp-win32-arm64; do
  npm deprecate "@jmrp.io/$p@0.0.0-bootstrap.0" "placeholder; install a released version"
  npm dist-tag rm "@jmrp.io/$p" bootstrap
done
```

## PyPI

`uvx --from jmrplens-arcane-mcp arcane-mcp` ejecuta el servidor sin instalar nada más (igual que `uvx jmrplens-arcane-mcp`, `pipx run --spec jmrplens-arcane-mcp arcane-mcp`, `uv tool install jmrplens-arcane-mcp` y `pip install jmrplens-arcane-mcp`). El proyecto de PyPI es `jmrplens-arcane-mcp`: el nombre `arcane-mcp` en PyPI pertenece a un proyecto ajeno (comprobado el 2026-12-22: su API JSON describe otro programa, con versiones propias), así que la distribución lleva el prefijo del propietario, como `jmrplens-gitlab-mcp-server` en gitlab-mcp-server. Solo la distribución lleva el prefijo: la orden y el paquete de importación conservan el nombre `arcane-mcp` (`arcane_mcp`). Cada una de las seis wheels lleva un binario de la versión en su directorio `.data/scripts`, como distribuyen los suyos `ruff`, `uv` y `ziglang`: el instalador lo coloca en la ruta de scripts del entorno con el bit de ejecución, así que la orden `arcane-mcp` es el propio binario de la versión, byte a byte, sin ningún proceso de Python en medio (su stdio, sus señales y su código de salida son los suyos). Un único punto de entrada de consola, `jmrplens-arcane-mcp`, ejecuta `arcane_mcp:main`, que cede el paso al binario: `uvx <nombre>` y la pista de ejecución `uvx` del registro buscan una orden con el nombre de la distribución, y un punto de entrada llamado `arcane-mcp` chocaría con el binario. `uvx --from jmrplens-arcane-mcp arcane-mcp`, que muestran las páginas de instalación, ejecuta el binario sin Python en medio. Un pequeño módulo `arcane_mcp` añade `python -m arcane_mcp` (que ejecuta el binario en lugar del proceso o, en Windows, lo lanza y devuelve su código de salida) y `arcane_mcp.find_binary()`.

| Etiqueta de plataforma de la wheel | Binario |
| --- | --- |
| `manylinux_2_17_x86_64.manylinux2014_x86_64.musllinux_1_1_x86_64` (y su gemela `aarch64`) | `arcane-mcp-linux-amd64` (`-arm64`) |
| `macosx_13_0_x86_64`, `macosx_13_0_arm64` | `arcane-mcp-darwin-amd64`, `-arm64` |
| `win_amd64`, `win_arm64` | `arcane-mcp-windows-amd64.exe`, `-arm64.exe` |

Los binarios de Linux son estáticos (sin intérprete de programa ni sección dinámica), así que una sola wheel con un conjunto de etiquetas comprimido sirve a sistemas con glibc y con musl (Alpine), como hace `ziglang`; `manylinux_2_17` (manylinux2014) es la política manylinux más antigua que sigue mantenida; el binario estático no necesita nada de glibc. La etiqueta de macOS es el sistema mínimo que Go escribe en los binarios (macOS 13), que la validación vuelve a leer de cada binario, de modo que una actualización de Go que lo suba hace fallar la validación en lugar de publicar una wheel que promete demasiado. No hay distribución de código fuente: construirla supondría compilar el binario de Go, cosa que un instalador de Python no puede hacer, y ni PyPI ni el MCP Registry la necesitan (el registro lee la línea `mcp-name: io.github.jmrplens/arcane-mcp` de la descripción de la versión, que las wheels llevan desde `pypi/README.md`).

`publish-pypi.yml`:

1. toma los binarios sueltos del artefacto `release-dist` y, fuera de un ensayo, verifica la firma cosign de `checksums.txt`;
2. construye las seis wheels con `scripts/build_pypi.py` (solo biblioteca estándar), que contrasta cada binario y `THIRD_PARTY_NOTICES` con `checksums.txt` y escribe las entradas en un orden fijo, con fechas y permisos fijos, de modo que los mismos binarios dan wheels idénticas byte a byte;
3. las valida con `scripts/validate_pypi.py`: los seis nombres de fichero y sus etiquetas, las entradas, sus permisos y el `RECORD`, los metadatos (2.4, `License-Expression: MIT`, `LICENSE` y `THIRD_PARTY_NOTICES` como `License-File`, las URL de incidencias y de seguridad, `pypi/README.md` como descripción), cada binario frente a `checksums.txt` y frente a su etiqueta (formato, CPU, enlazado estático en Linux, macOS mínimo), una segunda construcción idéntica byte a byte, `twine check --strict` si twine está instalado y, por último, la wheel del sistema instalada en un entorno virtual nuevo con `pip --no-index`: la orden instalada debe ser el binario de la versión, y `arcane-mcp --version`, `jmrplens-arcane-mcp --version`, `python -m arcane_mcp --version` y un `initialize` y un `tools/list` de MCP por cada una de las dos primeras deben responder (además de `uvx --offline --from <wheel> arcane-mcp --version` y lo mismo con `jmrplens-arcane-mcp` si uv está en el `PATH`);
4. guarda sus SHA-256 como la salida `wheels_sha256` del flujo;
5. ejecuta la primera mitad del script de subida, `scripts/upload-pypi.sh dist/pypi/wheels <versión> --dry-run`, en todas las ejecuciones, ensayos incluidos: instala twine y pypi-attestations desde el fichero bloqueado con hashes `.github/requirements/pypi-upload.txt` y ejecuta `twine check --strict` sobre las seis wheels, de modo que el bloqueo y la comprobación se ponen a prueba antes de que una etiqueta los necesite;
6. entrega las wheels como el artefacto `pypi-wheels`. No las sube.

La publicación de confianza de PyPI no acepta un token emitido dentro de un flujo reutilizable (pypa/gh-action-pypi-publish#166; pypa aconseja dejar el trabajo de publicación en el flujo de nivel superior), así que `release.yml` sube las wheels en su propio trabajo `upload-pypi`, que solo tiene `id-token: write` (y `contents: read`, para el script y su fichero bloqueado), solo se ejecuta al subir una etiqueta, en el entorno `release`, descarga la etiqueta sin credenciales, contrasta el artefacto descargado con los resúmenes de `wheels_sha256` mediante `sha256sum -c` (cualquier trabajo de la ejecución que tenga el token de runtime podría sustituir un artefacto, pero no la salida de otro trabajo, así que lo que se sube es lo que se validó) y ejecuta `scripts/upload-pypi.sh`. El script exige que el directorio contenga exactamente las seis wheels de la versión, instala twine y pypi-attestations en un entorno virtual desechable del `python3` del runner desde `.github/requirements/pypi-upload.txt` (`--require-hashes --only-binary :all:`: nada se resuelve ni se compila al ejecutar), firma una atestación de publicación PEP 740 por wheel con la identidad del flujo, cambia después el token OIDC del trabajo por un token de subida de corta duración como documenta PyPI la publicación de confianza a mano (`https://pypi.org/_/oidc/audience` y luego `https://pypi.org/_/oidc/mint-token`) y sube wheels y atestaciones con `twine upload --skip-existing --attestations` (repetir la ejecución completa una subida a medias). Sustituyó a `pypa/gh-action-pypi-publish`, cuyo paso compuesto ejecuta una imagen de contenedor nombrada por una etiqueta de registro (`docker://ghcr.io/pypa/gh-action-pypi-publish:<ref>`), que el SHA fijado de la acción no fija. No existe ningún token de PyPI. El fichero bloqueado se compila con `pip-compile --generate-hashes` (su cabecera nombra la orden), así que la entrada pip de Dependabot para `/.github/requirements` lo vuelve a compilar tras su periodo de espera de 7 días, con las dependencias transitivas y sus hashes. Para mover una versión a mano, edita `.github/requirements/pypi-upload.in` y vuelve a compilarlo con Python 3.12 y pip 26 o posterior, con `PIP_UPLOADED_PRIOR_TO` en siete días antes del día en que lo ejecutes (el periodo de espera de las dependencias), como muestra el fichero `.in`. Los artefactos de la ejecución duran siete días: repetir `upload-pypi` después exige repetir también `publish-pypi`, como ocurre con `release-dist` en todos los canales. PyPI no tiene etiquetas de distribución: pip instala la versión más alta, así que una corrección de una rama anterior nunca desplaza a la versión más reciente.

`make pypi`, después de `make release-snapshot RELEASE_TAG=v$(cat VERSION)`, construye y valida las wheels a partir de la instantánea igual que el flujo (necesita `python3`; la prueba de humo ejecuta la wheel de la máquina en la que corre).

### Publicador de confianza (una vez, a mano)

El proyecto no existía antes de la primera versión, así que su publicador de confianza se crea como publicador *pendiente*, que crea el proyecto en la primera subida: sin token y sin primera subida a mano. En pypi.org, con la sesión del propietario (PyPI exige autenticación en dos pasos): Account → Publishing → Add a new pending publisher → GitHub, con nombre del proyecto en PyPI `jmrplens-arcane-mcp`, propietario `jmrplens`, repositorio `arcane-mcp`, nombre del flujo `release.yml` y entorno `release`. Un publicador pendiente no reserva el nombre: si alguien registra `jmrplens-arcane-mcp` antes, el publicador pendiente deja de valer y el canal necesitará otro nombre. No crees nunca un publicador para `arcane-mcp`, que es de otro proyecto. Tras la primera versión, la página Publishing del proyecto muestra el publicador como activo; no crees tokens de API para el proyecto.

## NuGet

`dnx jmrplens-arcane-mcp` ejecuta el servidor con el SDK de .NET 10 o posterior y nada más (igual que `dotnet tool install -g jmrplens-arcane-mcp`, que deja la orden `arcane-mcp` en el `PATH`). Los identificadores llevan el prefijo del propietario, el mismo nombre que la distribución de PyPI: los identificadores sin prefijo estaban sin reclamar, así que cualquiera podía registrarlos antes de la primera subida y servir su propio paquete a quien leyera estas páginas. Los paquetes forman una herramienta de .NET cuya orden es el binario de la versión, con la estructura que usa el SDK de .NET 10 para herramientas específicas de plataforma: el paquete puntero `jmrplens-arcane-mcp`, cuyo `tools/net10.0/any/DotnetToolSettings.xml` (versión 2) nombra un paquete por identificador de runtime, y seis paquetes de runtime `jmrplens-arcane-mcp.<rid>`, cada uno con un binario de la versión en `tools/any/<rid>/` y un fichero de configuración que lo ejecuta directamente (`Runner="executable"`). El SDK elige el paquete del sistema, así que la orden es el binario de la versión, byte a byte, sin ningún runtime de .NET en medio. El puntero lleva además `.mcp/server.json` (el tipo de paquete `McpServer`, con el que nuget.org muestra una configuración MCP) y `nuget/README.md`, con la línea `mcp-name: io.github.jmrplens/arcane-mcp` que el MCP Registry lee del README de la versión.

| Paquete | Binario |
| --- | --- |
| `jmrplens-arcane-mcp.linux-x64`, `jmrplens-arcane-mcp.linux-arm64` | `arcane-mcp-linux-amd64`, `-arm64` |
| `jmrplens-arcane-mcp.osx-x64`, `jmrplens-arcane-mcp.osx-arm64` | `arcane-mcp-darwin-amd64`, `-arm64` |
| `jmrplens-arcane-mcp.win-x64`, `jmrplens-arcane-mcp.win-arm64` | `arcane-mcp-windows-amd64.exe`, `-arm64.exe` |

El SDK elige mediante el grafo de identificadores de runtime, en el que `linux-musl-x64` recurre a `linux-x64`; los binarios de Linux son estáticos, así que Alpine recibe el paquete `linux-x64` y funciona (comprobado en la imagen `mcr.microsoft.com/dotnet/sdk:10.0-alpine`). La entrada de un cliente pasa `--yes`: sin él, algunos SDK de .NET 10 se niegan a arrancar un paquete que aún no han descargado cuando su entrada estándar no es un terminal. Los argumentos para el servidor van después de `--` (`dnx jmrplens-arcane-mcp -- --version`), porque `dnx` lee sus propias opciones en cualquier punto de la línea.

`publish-nuget.yml`:

1. toma los binarios sueltos del artefacto `release-dist` y, fuera de un ensayo, verifica la firma cosign de `checksums.txt`;
2. instala dos SDK de .NET en versiones exactas, cada uno contrastado con el SHA-512 que publica Microsoft: el más reciente, el que fijan los flujos y `make nuget`, y el más antiguo que prometen las páginas de instalación, de la versión de .NET a la que apunta la herramienta (`test/release` obliga a que las páginas, el framework de la herramienta y este SDK coincidan);
3. construye los siete paquetes con `scripts/build_nuget.py` (solo biblioteca estándar), que contrasta cada binario y `THIRD_PARTY_NOTICES` con `checksums.txt` y escribe las entradas en un orden fijo, con fechas y permisos fijos, de modo que los mismos binarios dan paquetes idénticos byte a byte;
4. los valida con `scripts/validate_nuget.py`: los siete nombres de fichero y el orden de subida, las entradas y sus permisos, las partes OPC, una estructura a la que la firma de repositorio de nuget.org se puede añadir y quitar sin tocar nada más (sin descriptores de datos, zip64 ni comentario), cada nuspec (id, versión, tipos de paquete, la expresión MIT con el `licenseUrl` que nuget.org exige a su lado, readme, icono, copyright, enlace a las notas de la versión y el repositorio con el commit en el que se construyeron los paquetes), la configuración de herramienta del puntero y de cada paquete de runtime, `.mcp/server.json` frente a `server.json`, cada binario frente a `checksums.txt` y frente a su identificador de runtime (formato, CPU, enlazado estático en Linux, macOS mínimo), una segunda construcción idéntica byte a byte y, por último, para la plataforma del ejecutor, `dotnet tool install` solo desde los paquetes (la orden instalada debe ser el binario de la versión) y `dotnet dnx`, que deben responder a `--version` y a un `initialize` y un `tools/list` de MCP, una vez con cada SDK;
5. entrega los paquetes como el artefacto `nuget-packages`, y sus SHA-256 como la salida `packages_sha256` del flujo. No los sube; un ensayo lista las subidas que haría.

La publicación de confianza de nuget.org no funciona desde un flujo reutilizable (NuGet/login#6 y, para un flujo reutilizable del mismo repositorio, NuGet/login#9: nuget.org compara la política con el `job_workflow_ref` del token, que nombra el flujo llamado y no `release.yml`; NuGetGallery#11000), así que `release.yml` sube los paquetes en su propio trabajo `upload-nuget`, que solo se ejecuta al subir una etiqueta, en el entorno `release`, solo tiene `id-token: write` y `attestations: write`, no descarga el repositorio y solo ejecuta acciones fijadas y el SDK fijado: contrasta el artefacto descargado con los resúmenes de `packages_sha256` mediante `sha256sum -c` (como hace `upload-pypi`, así que lo que se sube es lo que se validó), atestigua los siete paquetes tal como se empaquetaron (procedencia SLSA; nuget.org añade encima una firma de repositorio, que quien verifica quita primero), cambia el token OIDC del trabajo por una clave de API de una hora con `NuGet/login`, sube los seis paquetes de runtime antes que el puntero que los nombra, con `--skip-duplicate` y la clave leída de `NUGET_API_KEY` en lugar de pasarla en la línea de órdenes, (repetir la ejecución completa una subida a medias), y ahí termina; después `verify-published`, sin permisos de escritura, espera hasta 40 minutos a que nuget.org liste la versión (valida cada subida antes, lo que tarda minutos) y comprueba lo que sirve, y el MCP Registry, que descarga el README, espera a ese trabajo. No se guarda ninguna clave de API de NuGet. Como en PyPI, repetir `upload-nuget` después de los siete días que duran los artefactos exige repetir también `publish-nuget`. NuGet no tiene etiquetas de distribución: la versión más alta es la predeterminada, así que una corrección de una rama anterior nunca desplaza a la versión más reciente.

`make nuget`, después de `make release-snapshot RELEASE_TAG=v$(cat VERSION)`, construye y valida los paquetes a partir de la instantánea igual que el flujo (necesita `python3` y el SDK de .NET que fijan los flujos; `DOTNET=<ruta>` indica uno que no esté en el `PATH`).

### Política de publicación de confianza (una vez, a mano)

Las políticas de nuget.org pertenecen a una cuenta, no a un paquete, así que no hace falta que exista nada antes ni hay primera subida a mano. En nuget.org, con la sesión de `jmrplens`: tu nombre de usuario → Trusted Publishing → Create, con propietario del paquete `jmrplens`, propietario del repositorio `jmrplens`, repositorio `arcane-mcp`, fichero del flujo `release.yml` (solo el nombre) y entorno `release`. La política permite a ese flujo subir cualquier paquete de la cuenta, y por eso nombra el entorno. No crees claves de API para estos paquetes; los identificadores `jmrplens-arcane-mcp` y `jmrplens-arcane-mcp.<rid>` estaban libres el 2026-12-22, y nada los reservó hasta que la primera versión los subió.

## Homebrew

`brew install jmrplens/tap/arcane-mcp` instala el servidor en macOS y Linux. La fórmula `Formula/arcane-mcp.rb` vive en el tap existente `jmrplens/homebrew-tap` y la escribe `scripts/update-homebrew-tap.sh`: para cada sistema (`on_macos`, `on_linux`) y CPU (`on_arm`, `on_intel`) descarga el binario suelto de la versión y lo fija a su SHA-256 de `checksums.txt`, lo instala como `arcane-mcp`, deja en el keg `LICENSE` (del árbol de la etiqueta, fijado al fichero de este repositorio) y `THIRD_PARTY_NOTICES` (un artefacto de la versión, fijado a su suma), y su bloque `test` ejecuta `arcane-mcp --version`. No lleva línea `version`: Homebrew 6.0.14 y posteriores leen la versión de la etiqueta en la URL de la publicación, y `brew audit --strict` rechaza una que la repita. Requiere macOS 13 (Ventura) o posterior (`depends_on macos: :ventura`, dentro de `on_macos`: en el nivel superior Homebrew lo lee como solo para macOS y se niega a instalar en Linux), el mínimo que Go escribe en los binarios de darwin; en Linux no hay tal requisito. Windows no tiene Homebrew; tiene winget. El commit en el tap es de `github-actions[bot]` y no va firmado: el flujo no tiene ninguna clave de firma.

`publish-homebrew.yml` se ejecuta solo para la versión más reciente (el tap sirve una única versión, y una corrección de una rama anterior bajaría de versión a todo `brew upgrade`; el script además se niega a escribir una versión anterior sobre otra más nueva). Verifica la firma cosign de `checksums.txt` y que es exactamente el fichero que sirve la versión, después genera la fórmula, la comprueba con `ruby -c`, la confirma en un clon del tap y la sube con una clave de despliegue SSH (`TAP_DEPLOY_KEY_B64`, en el entorno `release`; la clave de host Ed25519 de GitHub está fijada en el flujo, no se escanea). Sin el secreto, el trabajo avisa y no sube nada; el fichero de la clave se borra al terminar el paso, sea cual sea el resultado. El tap se comparte con las versiones de otros proyectos, así que una subida rechazada porque el tap ha avanzado se rebasa una vez sobre su `main` y se repite; volver a ejecutar una versión antigua después de publicada otra más nueva deja la fórmula como está y termina con un aviso. Un ensayo clona el tap en solo lectura por HTTPS, confirma en local y muestra el commit; la clave nunca le llega.

`make homebrew`, después de `make release-snapshot RELEASE_TAG=v$(cat VERSION)`, genera la fórmula de la instantánea en `dist/homebrew` y, si hay Docker, ejecuta `scripts/check-homebrew-formula.sh` en la imagen `ghcr.io/homebrew/brew` fijada por digest: `brew style` y `brew audit --strict` sobre la fórmula tal como la tendrá el tap, y después `brew install` y `brew test` de la misma fórmula con URL `file://` a los artefactos de la instantánea, y una comprobación de que la orden instalada es el binario de la versión byte a byte (`HOMEBREW_DOCKER_FLAGS` pasa opciones extra a `docker run`, como el certificado de la CA de un proxy).

### La clave de despliegue del tap (una vez, a mano)

1. Crea un par de claves solo para este repositorio: `ssh-keygen -t ed25519 -N "" -C "arcane-mcp release" -f tap_deploy_key`.
2. En `jmrplens/homebrew-tap` → Settings → Deploy keys → Add deploy key: el contenido de `tap_deploy_key.pub`, título `arcane-mcp release`, con **Allow write access** marcado.
3. En este repositorio → Settings → Environments → `release` → Add secret: `TAP_DEPLOY_KEY_B64`, la salida de `base64 -w0 tap_deploy_key` (`base64 -i tap_deploy_key` en macOS). Después borra los dos ficheros locales.
4. Añade `arcane-mcp` a la lista de fórmulas del `README.md` del tap (el flujo solo escribe `Formula/arcane-mcp.rb`). La fórmula se sube a la rama `main` del tap.

## winget

Cuando Microsoft haya fusionado la primera versión, ya enviada ([microsoft/winget-pkgs#516460](https://github.com/microsoft/winget-pkgs/pull/516460)) y a la espera de un revisor, `winget install jmrplens.arcane-mcp` instala el servidor en Windows (x64 y arm64) desde `microsoft/winget-pkgs`, como paquete portable: el binario suelto de la versión `arcane-mcp-windows-<arch>.exe`, que se ejecuta como `arcane-mcp`. Se envían todas las versiones estables, incluidas las correcciones de ramas anteriores: winget-pkgs conserva todas las versiones e instala la más alta.

`publish-winget.yml` tiene dos trabajos:

1. `manifests` verifica la firma cosign de `checksums.txt`, genera los tres manifiestos de la versión (esquema 1.28.0, el que escribe komac) con `scripts/build_winget.py`, los comprueba contra los esquemas de winget incluidos en `test/release/testdata/winget` y los guarda como el artefacto `winget-manifests`;
2. `submit` instala komac en una versión fijada, contrastada con su SHA-256 (komac no publica firma), sincroniza la bifurcación `jmrplens/winget-pkgs` con el original (komac crea su rama en ella, y una bifurcación desfasada falla) y ejecuta `komac update jmrplens.arcane-mcp --version X.Y.Z --urls <las dos URL de la versión> --submit`, que abre la pull request de la versión desde la bifurcación; después borra las ramas ya fusionadas de la bifurcación. Toda escritura usa `WINGET_TOKEN` (en el entorno `release`); sin él, el trabajo avisa y no envía nada.

`komac update` añade una versión a un paquete que winget-pkgs ya tiene, así que hasta que se fusione la primera versión el trabajo `submit` avisa de que falta el paquete y no envía nada; la primera versión se envía a mano (más abajo). Un ensayo genera y valida los manifiestos y, cuando el paquete ya existe, ejecuta `komac update --dry-run` con la última versión publicada (la ensayada no está publicada), con el token propio del trabajo. `make winget` genera los manifiestos de la instantánea en `dist/winget` y los comprueba contra los esquemas.

### La primera versión de winget y el token (una vez, a mano)

1. **Token:** un token de acceso personal clásico de `jmrplens` con los permisos `repo` y `workflow` (komac crea la rama en la bifurcación y la pull request en `microsoft/winget-pkgs`, algo que un token de grano fino no puede hacer en un repositorio que no es suyo), guardado como `WINGET_TOKEN` en el entorno `release`. Un token así puede escribir en todos los repositorios de `jmrplens`, incluidos los privados y los archivos de flujos de trabajo, y el flujo se lo entrega a komac; una cuenta de máquina dueña de la bifurcación de `winget-pkgs`, con su propio token, lo limitaría a la bifurcación. La bifurcación `jmrplens/winget-pkgs` debe existir (komac también la crea la primera vez).
2. **Primera versión**, una vez publicada la primera versión en GitHub, desde cualquier máquina con komac 2.17.2 y ese token en `GITHUB_TOKEN` (komac pregunta lo que no puede detectar; responde que el instalador es portable, con la orden `arcane-mcp`):

   ```bash
   V=3.0.0   # la primera versión
   BASE=https://github.com/jmrplens/arcane-mcp/releases/download/v$V
   komac new jmrplens.arcane-mcp --version "$V" \
     --urls "$BASE/arcane-mcp-windows-amd64.exe" "$BASE/arcane-mcp-windows-arm64.exe" \
     --package-locale en-US --publisher "José M. Requena Plens" --publisher-url https://github.com/jmrplens \
     --publisher-support-url https://github.com/jmrplens/arcane-mcp/issues --author "José M. Requena Plens" \
     --package-name arcane-mcp --package-url https://docs.jmrp.io/arcane-mcp/ --moniker arcane-mcp \
     --license MIT --license-url "https://github.com/jmrplens/arcane-mcp/blob/v$V/LICENSE" \
     --copyright "Copyright (c) 2026 José M. Requena Plens" \
     --short-description "MCP server exposing every Arcane (Docker management) capability as tools" \
     --description "A Model Context Protocol server for Arcane, the Docker management UI: containers, images, Compose projects, volumes, networks, Swarm, environments, registries and templates as tools for MCP clients, over stdio or Streamable HTTP. A single static binary; configure it with ARCANE_URL and ARCANE_API_KEY." \
     --release-notes-url "https://github.com/jmrplens/arcane-mcp/releases/tag/v$V" \
     --submit
   ```

   Mejor aún, envía tal cual el artefacto `winget-manifests` de la ejecución de la versión: `komac submit manifests/j/jmrplens/arcane-mcp/$V` desde dentro de él (antes con `--dry-run`). Contiene los mismos campos, ya comprobados contra los esquemas, y tres para los que `komac new` no tiene opción: la política de privacidad, el enlace a la documentación y las etiquetas. Si usas la orden de arriba, compara lo que muestra komac con el artefacto. Cuando Microsoft fusione la pull request, el flujo enviará todas las versiones siguientes.

## MCP Registry

`server.json` es la entrada del registro `io.github.jmrplens/arcane-mcp`: los tres paquetes por sistema (URL del artefacto de la versión y SHA-256), la imagen en `ghcr.io` y `docker.io`, fijada por digest, el lanzador npm `@jmrp.io/arcane-mcp` (que se ejecuta con `npx`), el paquete de PyPI `jmrplens-arcane-mcp` (que se ejecuta con `uvx`, mediante su punto de entrada de consola de ese nombre) y la herramienta de NuGet `jmrplens-arcane-mcp` (que se ejecuta con `dnx`, con `registryBaseUrl` `https://api.nuget.org/v3/index.json`). Los paquetes por sistema declaran las variables que tiene su formulario de ajustes, y los demás esas y seis más (exclusiones, elicitación, los dos plazos, el límite de descarga y el registro de auditoría), cada una con el valor por defecto del propio servidor. No hay entrada `remotes`: las instancias de Arcane viven en redes privadas, así que no hay ningún servidor alojado al que apuntar. El fichero del repositorio es una plantilla con marcadores a cero; `publish-registry.yml`, solo en la versión estable más reciente:

1. toma los paquetes del artefacto `release-dist` y comprueba que son los bytes publicados en la versión;
2. obtiene el digest de `ghcr.io/jmrplens/arcane-mcp:<versión>`, comprueba que lleva la firma de `publish-image.yml` y declara Docker Hub solo si sirve el mismo índice;
3. sella una copia con `scripts/update-server-json-sha.sh`, que rechaza un conjunto que no tenga exactamente un paquete por sistema o en el que quede algún marcador;
4. comprueba el fichero sellado frente al esquema del registro (2025-12-11, incluido en el repositorio) y sus reglas (`make check-server-json` con `SERVER_JSON`);
5. lo publica con `mcp-publisher` (fijado, con SHA-256 y firma verificados), iniciando sesión con el token OIDC de GitHub del flujo, que demuestra el espacio de nombres `io.github.jmrplens`; no interviene ningún secreto.

El registro descarga cada paquete que lista cuando acepta una versión, así que la entrada solo se puede publicar cuando el repositorio y el paquete de ghcr.io sean públicos. En un ensayo el digest es de prueba y `mcp-publisher validate` sustituye a la publicación. El fichero sellado se guarda como el artefacto de flujo `server-json`; la plantilla del repositorio no se reescribe.

### Introspección sin Arcane

Los registros y directorios (Glama, por ejemplo, que construye el `Dockerfile`) arrancan el servidor para listar sus herramientas sin acceso a ningún Arcane. El catálogo es estático, así que `initialize`, `tools/list`, `prompts/list` y `resources/list` responden con cualquier URL, alcanzable o no; por stdio hace falta una clave de API, pero no se comprueba hasta que se ejecuta una herramienta:

```bash
export ARCANE_URL=http://arcane.invalid:3552 ARCANE_API_KEY=introspection
arcane-mcp                       # stdio
docker run -i --rm -e ARCANE_URL -e ARCANE_API_KEY ghcr.io/jmrplens/arcane-mcp:latest
ARCANE_MCP_HTTP_ADDR=:8080 arcane-mcp   # Streamable HTTP en /mcp; /healthz responde ok
```

Una llamada a una herramienta falla entonces con un error que dice que no se puede contactar con Arcane, que es la respuesta esperada.

## Acciones fijadas y el control de la cadena de suministro

Cada `uses:` de `.github/workflows/` indica un SHA de commit completo con la versión en un comentario (`actions/checkout@<sha> # v7`), de modo que mover una etiqueta no puede cambiar lo que se ejecuta en un trabajo que tiene un token de escritura o la identidad de firma; Dependabot actualiza a la vez el SHA y el comentario. `cmd/audit_workflow_pins` (`make check-workflow-pins`, parte de `make check` y de la CI) falla ante cualquier otra referencia, y vigila ocho reglas más. Lee cada flujo con sus alias de YAML resueltos, así que un bloque `permissions` o `env` con alias cuenta como escrito.

- **Ninguna credencial olvidada.** Cada `actions/checkout` fija `persist-credentials: false`. Un trabajo que de verdad publica con el token del checkout se declara en `cmd/audit_workflow_pins/policy.go` con su motivo; hoy no hay ninguno. Un checkout tampoco trae el código de un fork, salvo como datos: `actions/checkout` rechaza un commit de un fork en una ejecución que tiene el token o los secretos de este repositorio, salvo que el paso fije `allow-unsafe-pr-checkout`. La auditoría rechaza esa entrada en todo trabajo que `policy.go` no declare con su motivo, y un trabajo declarado solo ejecuta acciones publicadas: ninguna acción local o de contenedor, y ningún `run:` a partir de ese checkout. Hay uno declarado, el trabajo `sonarcloud` de `sonar-fork.yml`, que analiza con SonarCloud las solicitudes de cambios de los forks, cada commit solo después de que el responsable lo apruebe en el entorno `sonar-forks`.
- **Periodo de espera.** Cada entrada de `.github/dependabot.yml` espera al menos 7 días tras una versión antes de proponerla.
- **Nada de código resuelto al ejecutar en un trabajo con credenciales.** Un trabajo tiene credenciales cuando su token tiene cualquier permiso en `write` (o `write-all`, o ningún bloque `permissions`), o cuando el trabajo o el `env` del flujo leen un secreto que `policy.go` no declara de solo lectura. Un trabajo así no ejecuta, ni en sus bloques `run:` ni en los `scripts/*.sh` que estos nombran (ni en los que nombran esos), `npx`, `npm exec`, `pnpm dlx`, `yarn dlx` ni `bunx` sin una versión exacta, ni `@latest`, ni una descarga pasada a un shell o un intérprete (por nombre o por ruta, tras `sudo` o `env`, o mediante `$(…)` o `<(…)`), ni `go install` o `go run` con algo que no sea una versión exacta, ni `pip install` sin `--require-hashes`, ni `uvx` o `uv tool run` sin una versión exacta, ni `docker run`, `docker pull` o `docker create` de una imagen escrita sin resumen (una imagen guardada en una `$variable` no se juzga), ni `make`, directamente o tras `sh -c`, `bash -c`, `xargs` o `timeout` (sus recetas no se siguen, así que no se pueden juzgar: un trabajo así escribe las órdenes). De un paso `goreleaser/goreleaser-action` se lee su configuración (`--config`/`-f` en `args`, o los nombres de fichero propios de GoReleaser en `workdir`): sus ganchos y la orden de cada firma, SBOM y publicador se juzgan igual, y una configuración que no se puede leer es un hallazgo. No se leen ahí: los ganchos de `universal_binaries` y `archives`, `dockers`/`kos` (sus imágenes base) ni `includes`; `.goreleaser.yml` no usa ninguno.
- **Ninguna imagen por etiqueta en un trabajo con credenciales.** Sus imágenes de `container:` y `services:` indican un resumen (`nombre:etiqueta@sha256:…`). `docker/setup-qemu-action` recibe `image:` y `docker/setup-buildx-action` un `image=` en `driver-opts` (salvo que su controlador no arranque un constructor) fijados por resumen, porque sus valores por defecto son etiquetas (`tonistiigi/binfmt:latest`, que se arranca con `--privileged`, y `moby/buildkit:buildx-stable-1`). Las acciones que ejecutan una imagen que su SHA fijado no fija se rechazan ahí (`pypa/gh-action-pypi-publish`). `policy.go` declara una excepción, `ossf/scorecard-action` en `scorecard.yml`, porque la API de resultados de OpenSSF no acepta un paso que nombre esa imagen por su resumen. El control exige a ese trabajo un token que no escriba nada salvo su identidad OIDC, `cache-mode: none` y que no lea ningún secreto. Esa identidad nombra `scorecard.yml`, así que las órdenes de `cosign` y `gh attestation verify` que dan estas páginas, que nombran `release.yml` o `publish-image.yml` como firmante, no la aceptan; una que solo nombrara el repositorio sí la aceptaría. Dependabot no lee estas entradas: `publish-image.yml` y `docker-ci.yml` anotan la etiqueta junto al resumen, para actualizarlo a mano con `docker buildx imagetools inspect <imagen>:<etiqueta>`.
- **Ninguna caché de Actions en un trabajo con credenciales, hasta donde el control conoce las acciones.** Cualquier ejecución del repositorio puede escribir en la caché de Actions. En un trabajo así se rechaza `actions/cache` (también restore y save); setup-go fija `cache: false`, setup-node `package-manager-cache: false` y ningún `cache:`, setup-python ningún `cache:`, setup-qemu-action `cache-image: false` y setup-buildx-action `cache-binary: false`; y ninguna entrada de un paso nombra una caché de BuildKit `type=gha` (`cache-from` y `cache-to` de build-push-action). Una caché que otra acción abra por su cuenta no se ve.
- **Formas que las demás reglas leerían mal.** Un bloque `permissions` que no es ni un mapa ni un escalar (que se considera capaz de escribir), una clave de fusión de YAML (`<<`) y un alias anidado en sí mismo son hallazgos.
- **Las herramientas descargadas se fijan y se comprueban, hasta donde el control sabe leer.** En todos los trabajos:
  - Un fichero que un bloque `run:` guarda con `curl` o `wget` debe aparecer, en el mismo paso, en una línea `sha256sum`/`sha512sum -c` o en `cosign verify-blob` (o `gh attestation verify`, `minisign -V`, `gpg --verify`).
  - Una descarga pasada por tubería a algo que no sea un lector de texto (`tar`, `tee`, un intérprete) se rechaza, porque nada puede comprobarla antes.
  - Una instalación global de npm/pnpm debe ser de un fichero local comprobado.
  - `pip` necesita `--require-hashes`. Las instalaciones con `gem`, `cargo`, `pipx` y `uv tool` se rechazan.
  - `go install` indica una versión exacta, que fija la base de datos de sumas de verificación de Go.
  - Los valores de `env` cuyo nombre acaba en `_VERSION` son versiones exactas.
  - Las acciones que instalan herramientas reciben una versión exacta: golangci-lint se instala con `go install`. setup-go y setup-node la toman de `go.mod` y `site/.node-version`, pero ninguna comprueba un hash de la herramienta que descarga.
- **Las condiciones nombran los eventos con los que se ejecuta su flujo, y ningún paso `actions/checkout` bajo `pull_request_target`** (portado de la auditoría de la cadena de suministro de gitlab-mcp-server). Un `if:` de un trabajo o de un paso que compara `github.event_name` con un evento con el que el flujo no se ejecuta es un hallazgo: con `==` nunca se cumple, así que el trabajo o el paso se salta y la ejecución sigue informando de éxito, y con `!=` siempre se cumple, así que no excluye nada (un paso apartado así de `pull_request` se ejecutaría en `pull_request_target` con los secretos). La comparación se lee con el contexto a cualquiera de los dos lados y los nombres se comparan sin distinguir mayúsculas, como compara GitHub las cadenas. Un flujo se ejecuta con los eventos que nombra su `on:`, salvo `workflow_call`: un flujo llamado ve el contexto `github` de quien lo llama, así que ahí `github.event_name` es el evento del llamante, nunca `workflow_call`. Un flujo que nombra `workflow_call` se ejecuta además con los eventos de cada flujo de aquí que lo llama (`uses: ./.github/workflows/<fichero>`), a través de cualquier cadena de llamadas; por eso `ci.yml` y los `publish-*.yml` a los que llama `release.yml` pueden comparar con `push` y `workflow_dispatch`. Un llamante de otro repositorio no se ve, así que un flujo reutilizable al que nada de aquí llama se ejecuta solo con sus propios eventos. Un flujo que se ejecuta con `pull_request_target`, directamente o a través de un llamante, tiene un token de escritura y los secretos del repositorio en la solicitud de cambios de un fork, así que no tiene ningún paso `actions/checkout`: ahí uno con cualquier referencia, incluida la de la rama base, es un hallazgo. Solo se lee el `if:` de trabajos y pasos: una comparación en otra clave (`timeout-minutes`, `env`, `environment`, una entrada de `with:`) elige un valor, no si algo se ejecuta, y no se juzga.

Lo que el control no lee:

- los objetivos de make fuera de los trabajos con credenciales (dentro, `make` se rechaza, salvo que se llegue a él de un modo que el control no lee, como una variable que guarda su nombre), los scripts de Node y Python de `scripts/` y los scripts alcanzados mediante `$(dirname "$0")`;
- lo que importan los paquetes de un `go run` o `go build` (solo se juzga la versión);
- una orden guardada en una variable o una función y ejecutada después;
- el código de las acciones, incluidas las acciones compuestas locales (`uses: ./…`);
- versiones fijadas en nombres de `env` que no acaban en `_VERSION`;
- una comparación de `github.event_name` fuera del `if:` de un trabajo o de un paso, o escrita de otro modo (`contains(…, github.event_name)`, `github['event_name']`, una entrada o una variable), ni los llamantes de un flujo reutilizable que están en otros repositorios;
- un flujo reutilizable llamado por su referencia completa (`owner/repo/.github/workflows/r.yml@<sha>`, incluso uno de este repositorio): no se sigue, así que un `actions/checkout` en él bajo un llamante con `pull_request_target` no se ve;
- el `if:` del propio trabajo que llama: un flujo reutilizable hereda juntos los eventos de todos sus llamantes, así que un trabajo llamante con `if: github.event_name == 'push'` no los restringe;
- lo que hace una acción publicada con el árbol de un fork en un trabajo declarado (`test/release` comprueba `sonar-fork.yml` paso a paso en su lugar);
- bajo `pull_request_target` o `workflow_run`, lo que no sea un paso `actions/checkout` y descargue el código de la solicitud de cambios: un bloque `run:` (`git clone`, `git fetch`, `gh pr checkout`) o una acción compuesta local que lo haga no se ve.

Funciona sin red. Una comprobación cuenta cuando nombra el fichero. Si la suma de verificación es la correcta, o si viene del mismo servidor que el fichero, queda para la revisión.

Las herramientas que descargan los trabajos de publicación se fijan así: GoReleaser y cosign mediante sus acciones (que verifican la descarga), syft contra su SHA-256 y sus sumas de verificación firmadas, mcp-publisher contra su SHA-256 y su firma, komac contra su SHA-256, npm contra el SHA-512 que publica el registro, y el SDK de .NET contra el SHA-512 que publica Microsoft. Dependabot no gestiona estas versiones; se actualizan a mano, con la nueva suma de verificación tomada de las que publica el propio proyecto.

## Antes de la primera versión

La primera versión fue la **v3.0.0**, alineada con la versión mayor de Arcane (no se publica ninguna 2.x de arcane-mcp; la [política de seguridad](https://github.com/jmrplens/arcane-mcp/blob/main/SECURITY.md#supported-versions) indica qué versiones reciben correcciones). `VERSION` y los ficheros de versión (`server.json`, `mcpb/manifest.json`, `npm/arcane-mcp/package.json` y sus versiones fijadas, `plugin.json`, `.plugin/plugin.json`, `.claude-plugin/plugin.json`, `lhm.plugin.json`) tienen todos la misma versión; el registro de cambios describe cada versión bajo `## vX.Y.Z` y su fecha, el encabezado que el flujo de publicación exige (corrige la fecha, en inglés y en español, si la etiqueta se sube otro día). La ruta del módulo de Go es `github.com/jmrplens/arcane-mcp/v3`, como Go exige para una etiqueta `v3`, así que `go install github.com/jmrplens/arcane-mcp/v3/cmd/arcane-mcp@latest` encuentra la versión más reciente.

Lo que configura cada paso solo está en vigor cuando se ha hecho y comprobado. Los ajustes que no dependen de una versión, con las órdenes que los aplican y los comprueban, están en [Repository settings](https://github.com/jmrplens/arcane-mcp/blob/main/docs/repository-settings.md) (en inglés).

La v3.0.0 está publicada. La lista se conserva porque cada versión posterior se apoya en lo que preparan los pasos 1 a 13 y repite los pasos 14 y 15. No indica qué pasos se han hecho.

En GitHub:

1. **Entornos.** `release`, con una regla de despliegue que solo admita etiquetas `v*`; `release-rehearsal`, sin secretos. Los canales posteriores añaden sus secretos y publicadores de confianza solo a `release`.
2. **Settings → General → Releases:** activar las versiones inmutables.
3. **Rulesets:** solo el administrador puede crear etiquetas `v*`, y nadie puede borrar ni forzar una etiqueta ([los cuatro rulesets](https://github.com/jmrplens/arcane-mcp/blob/main/docs/repository-settings.md#rulesets)).
4. **Actions → General:** los permisos de los flujos siguen siendo de solo lectura por defecto (cada trabajo pide lo que necesita).
5. **Settings → General → Pull Requests:** exige que los colaboradores firmen (sign-off) los commits hechos en la web (`gh api -X PATCH repos/jmrplens/arcane-mcp -F web_commit_signoff_required=true`), para que GitHub firme con la identidad de su autor un commit hecho en su interfaz web, como una sugerencia de revisión aplicada. El trabajo `DCO sign-off` de la CI hace fallar una pull request con un commit sin el `Signed-off-by` de su autor ([CONTRIBUTING.md](https://github.com/jmrplens/arcane-mcp/blob/main/CONTRIBUTING.md#developer-certificate-of-origin)), y un commit web no se puede hacer con `git commit --signoff`.
6. **Docker Hub** (opcional): crea el repositorio `jmrplens/arcane-mcp` y un token de acceso con permisos de lectura, escritura y borrado, y guárdalos como `DOCKERHUB_USERNAME` y `DOCKERHUB_TOKEN` en el entorno `release`. Hazlo antes de la etiqueta: una versión que se publica sin los dos secretos omite Docker Hub con solo un aviso, y su entrada en el MCP Registry no incluye entonces la imagen de Docker Hub. Tras la primera subida, haz público el paquete `arcane-mcp` de ghcr.io y vincúlalo al repositorio.
7. **MCP Registry y la extensión de Claude Desktop:** no hay que crear nada (el espacio de nombres lo demuestra el token OIDC del flujo), pero ambos necesitan que el paquete de ghcr.io sea público. Que la extensión aparezca en el directorio de Claude Desktop es un formulario aparte (pide una política de privacidad, que es [Privacidad](/arcane-mcp/es/privacy/), y credenciales de prueba para un Arcane accesible).
8. **npm:** la primera publicación, una sola vez, y el publicador de confianza de cada paquete (ver [Primera publicación](#primera-publicación-una-vez-a-mano)). Ambos van antes de la etiqueta: `verify-published` y, tras él, los trabajos del MCP Registry, Homebrew y winget solo se ejecutan cuando el de npm ha terminado bien.
9. **PyPI:** el publicador de confianza pendiente de `jmrplens-arcane-mcp` (ver [Publicador de confianza](#publicador-de-confianza-una-vez-a-mano)). En la primera versión, la API JSON de PyPI aún puede responder 404 para el proyecto recién creado cuando se ejecuta `publish-registry`; el trabajo reintenta esa respuesta durante unos minutos y, si aun así falla, vuelve a ejecutar `publish-registry`.
10. **NuGet:** la política de publicación de confianza de la cuenta `jmrplens` (ver [Política de publicación de confianza](#política-de-publicación-de-confianza-una-vez-a-mano)).
11. **Homebrew:** la clave de despliegue del tap y la entrada del README (ver [La clave de despliegue del tap](#la-clave-de-despliegue-del-tap-una-vez-a-mano)).
12. **winget:** `WINGET_TOKEN` y la primera versión a mano, cuando ya esté publicada en GitHub (ver [La primera versión de winget y el token](#la-primera-versión-de-winget-y-el-token-una-vez-a-mano)). Hasta que Microsoft la fusione, el README, `llms-install.md`, la sección de instalación que escribe `cmd/gen_llms`, el registro de cambios, esta página, Puesta en marcha y las páginas de instalación (Instalación, winget, Homebrew y la extensión de Claude Desktop) dicen que winget aún no está disponible: cámbialos, en inglés y en español, cuando se fusione.
13. **Directorios:** los listados que se envían a mano, cuando haya una versión publicada (ver [Directorios y botones de instalación](/arcane-mcp/es/development/directories/)).
14. **La etiqueta.** Los README de los paquetes (npm, PyPI, NuGet y `docker/README.md`) no deben decir «Not published yet», porque npm, PyPI, nuget.org y Docker Hub muestran el README del commit etiquetado; `test/release` rechaza esa línea. Ensaya una vez desde `main` y revisa el artefacto; después sube `VERSION` en un commit de `main` (con los ficheros que llevan la versión: `server.json`, `mcpb/manifest.json`, `npm/arcane-mcp/package.json`, `plugin.json`, `.plugin/plugin.json`, `.claude-plugin/plugin.json` y `lhm.plugin.json`; `make check` nombra cualquiera que se quede atrás) que además renombre **Sin publicar** en la página del registro de cambios, en inglés y en español, a `## vX.Y.Z (AAAA-MM-DD)` bajo una nueva sección **Sin publicar** vacía (preflight rechaza la etiqueta si no; `make release-preflight` lo muestra antes de subirla), etiqueta ese commit como `vX.Y.Z` y sube la etiqueta.
15. **Después de la publicación.** Comprueba que `verify-published` ha pasado. Cuando una versión añade un canal o un nombre de paquete, el README, estas páginas, `llms-install.md` y `cmd/gen_llms` dan su orden de instalación solo después de que ese trabajo haya pasado: mientras un nombre no está registrado, quien lo registre antes recibiría las claves de API de los lectores que lo instalen.

La firma (Sigstore) y las atestaciones de procedencia no necesitan secretos: usan la identidad OIDC del flujo (`id-token: write`). Ambas están pensadas para un repositorio público: las atestaciones en un repositorio privado requieren GitHub Enterprise Cloud, y una firma sin claves registra los nombres del repositorio y del flujo en el registro de transparencia público de Sigstore.
