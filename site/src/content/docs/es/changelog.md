---
title: Registro de cambios
description: Qué trae cada versión de arcane-mcp, para quien lo ejecuta, empezando por la v3.0.0, la primera, y cómo se registran las siguientes.
---

Esta página es para quien instala y ejecuta arcane-mcp. Describe cada versión por lo que te permite hacer y por lo que quizá tengas que cambiar, no commit a commit. Las notas detalladas, commit a commit, están en cada [versión de GitHub](https://github.com/jmrplens/arcane-mcp/releases).

## Sin publicar

### Versión de Arcane

- Hecha para **Arcane v3.5.0** (antes, v3.4.2). Un Arcane 3.x anterior sigue funcionando: las acciones nuevas se rechazan allí indicando la versión que las añadió, y la ayuda indica las principales diferencias de una versión anterior.
- **549 acciones en 55 dominios**: 13 nuevas, y ninguna eliminada ni renombrada.

### Acciones nuevas

- **Plugins** (`plugin`, una versión preliminar en Arcane): lista los plugins de un entorno (`plugin.list`), lee la página de un plugin (`plugin.page_get`), ejecuta uno de sus comandos (`plugin.call`), consulta y cambia los registros (`plugin.store_list`, `plugin.registry_change`), importa, instala y desinstala (`plugin.import`, `plugin.install`, `plugin.uninstall`) y elige el plugin que inicia la sesión de los visitantes (`plugin.sign_in_provider_set`). Para prescindir de estas acciones, usa `ARCANE_MCP_EXCLUDE_TOOLS=plugin` ([Seguridad](/arcane-mcp/es/safety/#confirmación-de-las-acciones-destructivas) nombra las demás acciones que alcanzan un plugin).
- **SCIM** (`scim`): muestra la dirección y el token que necesita un proveedor de identidad (`scim.config`), y crea o revoca ese token (`scim.token_rotate`, que necesita `ARCANE_USERNAME` y `ARCANE_PASSWORD`, y `scim.token_revoke`). El ajuste que activa SCIM es `scimEnabled` de `settings.authentication_update`. El token también aparece en `api_key.list`: borrarlo allí con `api_key.delete` deja fuera al proveedor de identidad, y la pregunta lo dice.
- **`git_repository.credential_public_key`** da la clave pública de una credencial SSH guardada, para registrarla en el servidor Git.

### Confirmación

- Instalar un plugin y ejecutar un comando de un plugin preguntan siempre, también en la primera instalación, porque las dos cosas ejecutan código de un tercero. `job.run` y `job.run_lifecycle` preguntan también con la programación de un plugin (un `jobId` que empieza por `plugin-`). Consulta [Seguridad](/arcane-mcp/es/safety/#confirmación-de-las-acciones-destructivas).
- La pregunta muestra ahora siempre los valores que deciden qué se aprueba, por muchos argumentos que tenga la llamada: el registro y el SHA-256 de un plugin, el comando de `plugin.call`, la imagen de `container.edit`, la URL de un repositorio Git o de un registro, y [alguno más](/arcane-mcp/es/safety/#notas-que-acompañan-a-una-confirmación).

### Lo que cambia en Arcane v3.5.0

- **Ajustes**: `settings.environment_update` rechaza los intervalos de los trabajos de un entorno (`autoUpdateInterval`, `pollingInterval` y ocho más). Cámbialos con `job.schedules_update`.
- **Proyectos**: Arcane se niega a desplegar o actualizar el proyecto en el que se ejecuta (usa `system.upgrade`), y a destruir o renombrar un proyecto cuyo directorio contiene otro. `project.lifecycle` con `updateservices` deja en su imagen local un servicio cuyo `pull_policy` es `never`. Los ficheros Compose pueden usar `${ARCANE_AGENT_NAME}`, el nombre del entorno, y `${ARCANE_AGENT_IP}`, que en un entorno remoto es la dirección desde la que llega la conexión de su agente.
- **GitOps**: una variable que escribió una sincronización y que borras sigue borrada. `project.update` la quita de la sincronización en el momento, y tras una edición fuera de Arcane lo hace la siguiente ejecución. Un proyecto archivado ya no se escribe cuando su sincronización tiene `syncDirectory`.
- **Espacio de trabajo de compilación**: cuando falla un cambio de `build.workspace_update`, se deshacen los anteriores. No edita un fichero mayor que el ajuste `projectWorkspaceMaxFileSizeMb`.
- **Imágenes y contenedores**: `image.prune` elimina las imágenes una a una, omite las que Docker no deja eliminar y conserva las imágenes auxiliares de Arcane. La ayuda dice ahora qué compara `until` (en el almacén clásico de Docker, la fecha en que se construyó la imagen, no la de su descarga) y que una imagen base con varias etiquetas puede perderlas todas. `container.delete` con `volumes=true` elimina también las políticas de copia de los volúmenes con nombre que borra.
- **Swarm**: un `swarm_stack.deploy` fallido conserva la fuente anterior, o ninguna si el stack es nuevo. `swarm_stack.down` y `swarm_stack.force_update` sobre un stack sin nada que tocar, y el cambio de nombre o de modo de un servicio, se rechazan con 400 y el motivo. `Labels` es opcional al crear una config o un secret, y las listas admiten nuevas claves de orden.
- **Entornos**: `environment.sync` envía también los plugins que distribuye el gestor, y responde 503 con el motivo cuando no se llega al agente. `environment.delete` elimina también los proveedores de variables limitados a ese entorno.
- **Notificaciones**: claves nuevas `autoPriority` para ntfy, Gotify y Pushover e `insecureSkipVerify` para Matrix. En ntfy, `password: null` borra la contraseña guardada y un host en blanco significa `ntfy.sh`.
- **Copias de seguridad**: mientras S3 está desactivado, la retención conserva las copias en S3. La actividad de una copia del sistema que incluye el gestor también termina como fallida si no se pudo preguntar a un agente, aunque la copia del propio gestor haya terminado bien, y la de una selección que no coincide con ningún entorno lo dice.
- **Rechazos más claros**: un ID de repositorio desconocido en `git_repository.test`, `branches` y `browse_files` responde 404. Un ID de política de copia desconocido o repetido y una copia subida que no es un archivo comprimido válido responden 400.
- **Tu perfil**: `auth.profile_update` admite la disposición de la barra lateral de la interfaz web (`sidebarLayout`) y los widgets del panel que muestran un plugin.

### Mejor ayuda y mejores pistas

- La ayuda dice con qué permisos se ejecuta un webhook: los actuales del usuario o de la clave de API que lo creó, o que cambió por última vez los objetivos de un webhook de proyectos o de GitOps. Cuando esa clave se borra o caduca, o ese usuario se borra, se desactiva o se queda sin el permiso, `webhook.trigger` sigue respondiendo que lo acepta, pero la acción no se ejecuta. En ese caso, vuelve a fijar los objetivos de un webhook de proyectos o de GitOps con `webhook.update`, y borra cualquier otro webhook y créalo de nuevo, con una clave que dure.
- Un 403 que viene de Docker o de un proxy de su socket, y no de Arcane, lo dice en lugar de señalar tus permisos de Arcane, con o sin motivo en la respuesta.
- Un 503 de un plugin que comprueba las acciones antes de ejecutarlas nombra ese plugin.

## v3.0.0 (2026-12-24)

La primera versión: un servidor MCP que pone al alcance de un asistente todas las capacidades de [Arcane](https://github.com/getarcaneapp/arcane), la plataforma de gestión de Docker. La versión mayor sigue a la de Arcane, así que no hay ninguna arcane-mcp 1.x ni 2.x, nada desde lo que actualizar ni nada que migrar.

### Versión de Arcane

- Hecha para **Arcane v3.4.2**, la versión de la que se genera su catálogo y contra la que se prueba.
- Un Arcane 3.x anterior funciona hasta donde lo permite su API: una acción que aún no tiene se rechaza indicando la versión que la añadió. Uno más reciente no se comprueba, y Arcane 2.x no se admite. Si difiere la versión mayor o la menor (3.3 o 3.5, por ejemplo), el servidor registra un aviso al arrancar. Consulta [¿Qué versiones de Arcane se admiten?](/arcane-mcp/es/faq/#qué-versiones-de-arcane-se-admiten).

### Qué puede hacer

- **536 acciones en 53 dominios**: contenedores, imágenes, proyectos Compose, volúmenes, redes, Swarm, pods y quadlets de Podman, entornos y agentes, registros, plantillas, GitOps, compilaciones, actualizaciones, copias de seguridad, análisis de vulnerabilidades, usuarios, roles, ajustes, eventos y diagnóstico. Todas están en la [referencia de herramientas](/arcane-mcp/es/reference/tools/), con sus parámetros y si modifican o destruyen algo.
- **Tres [superficies de herramientas](/arcane-mcp/es/tool-surfaces/)** sobre las mismas acciones: `dynamic` (la predeterminada: 2 herramientas que buscan y ejecutan una acción, unos 900 tokens), `meta` (53 herramientas, una por dominio) e `individual` (536 herramientas, una por acción).
- **[Flujos en directo y operaciones largas](/arcane-mcp/es/streams-and-files/)**: los logs, las estadísticas, los eventos y las órdenes ejecutadas en un contenedor se leen durante un tiempo limitado y devuelven lo que llegó. Las descargas de imágenes, las compilaciones y los despliegues se siguen hasta el final, con notificaciones de progreso para los clientes que las piden.
- **[Prompts](/arcane-mcp/es/reference/prompts/), [recursos](/arcane-mcp/es/reference/resources/) y [autocompletado](/arcane-mcp/es/reference/completions/)**: siete flujos de trabajo paso a paso, el estado de Docker en JSON, cuatro guías y sugerencias tomadas de tu Arcane mientras escribes.
- **Resultados y errores que ayudan a seguir**: texto legible junto al valor estructurado, un [esquema de salida](/arcane-mcp/es/reference/output-schemas/) en cada herramienta, el permiso de Arcane que necesita cada acción y errores que dicen qué comprobar.

### Seguridad

- **Las acciones destructivas necesitan aprobación.** Sin `confirm: true`, no se ejecuta nada hasta que aceptas: un cliente con elicitación MCP te pregunta directamente, y cualquier otro recibe un rechazo que indica al modelo que repita la llamada con `confirm: true` cuando la hayas aprobado. Con ese argumento el servidor no pregunta nada, sea cual sea el cliente, y confía en que el modelo te haya preguntado. Algunas acciones solo necesitan aprobación con los argumentos que destruyen o sustituyen algo. Consulta [Seguridad](/arcane-mcp/es/safety/#confirmación-de-las-acciones-destructivas).
- **El modo de solo lectura** retira todas las acciones que cambian algo, **el modo seguro** responde con una vista previa en lugar de ejecutarlas y **las exclusiones** ocultan acciones concretas o dominios enteros.
- **Secretos**: las vistas previas, las preguntas de confirmación y las llamadas rechazadas ocultan las credenciales enviadas en los argumentos destinados a ellas, y `container.get` oculta las variables que Arcane marca como secretas salvo que se pidan. Otros resultados pueden contener secretos: consulta [Lo que ocultan las llamadas a herramientas](/arcane-mcp/es/operations/security/#lo-que-ocultan-las-llamadas-a-herramientas).
- **Un registro de auditoría por llamada**, nunca con los valores de los argumentos. Sin telemetría y sin guardar nada en disco ([Privacidad](/arcane-mcp/es/privacy/)).

### Transportes y autenticación

- **stdio**, para un cliente que arranca él mismo el servidor, y **Streamable HTTP** (`--http`), para uso remoto o compartido, con sesiones o sin estado. Consulta [Despliegue HTTP](/arcane-mcp/es/operations/http-deployment/).
- **Ante Arcane**: una clave de API, un usuario y contraseña, o ambas cosas. Unas pocas operaciones de cuenta solo aceptan una sesión iniciada.
- **Ante el servidor por HTTP**: un token Bearer compartido, o la clave de API de Arcane de cada usuario como Bearer. Con su propia clave, cada usuario actúa con sus propios permisos en Arcane. Ninguna de las dos cosas es obligatoria: sin ellas, cualquiera que alcance la dirección puede usar el servidor, con la credencial de Arcane del propio servidor si la tiene, así que mantenlo en una red de confianza. Consulta [Modo HTTP](/arcane-mcp/es/configuration/#modo-http).
- **Varias instancias de Arcane** desde un solo servidor, y un [modo endpoint](/arcane-mcp/es/configuration/#modo-endpoint) en el que cada cliente indica su propio Arcane. Un servidor HTTP arrancado sin `ARCANE_URL` funciona en ese modo, abierto a quien llegue a él.
- **Endurecimiento de HTTP**: TLS en el propio servidor o un socket unix, hosts y orígenes permitidos, límites de claves, sesiones, peticiones y autenticaciones fallidas, y sondas de estado y disponibilidad.

### Clientes

[Configuración de clientes](/arcane-mcp/es/install/clients/) tiene las entradas para Claude Desktop, Claude Code, VS Code, Cursor, Windsurf, Zed, Cline, Continue, LM Studio, Kiro, Gemini CLI, Codex, JetBrains AI Assistant y Goose. Cualquier otro cliente que hable MCP por stdio o Streamable HTTP también puede usar el servidor.

### Paquetes

- La versión se compila como binarios estáticos para Linux, macOS y Windows en amd64 y arm64, una imagen de contenedor para `linux/amd64` y `linux/arm64`, una extensión de Claude Desktop, un plugin para agentes que ejecuta la imagen y paquetes para npm, PyPI, NuGet, Homebrew y winget.
- [Instalación](/arcane-mcp/es/install/overview/) compara los canales y explica cómo usar cada uno. [winget](/arcane-mcp/es/install/winget/) llega más tarde: los revisores de Microsoft tienen que fusionar antes su primera versión.
- En PyPI y NuGet el paquete es `jmrplens-arcane-mcp`. El proyecto de PyPI llamado `arcane-mcp` es ajeno a este.
- Los ficheros de la versión van acompañados de un `checksums.txt` firmado, un SBOM por binario y la procedencia de la compilación. Consulta [Verificar una versión](/arcane-mcp/es/operations/security/#verificar-una-versión).

### Límites conocidos

- Algunas escrituras que pueden detener un servicio o perder datos se ejecutan sin preguntar, entre ellas `container.exec` y `project.export` con `stopProject`.
- Un `updater.run` manual también actualiza los contenedores excluidos de las actualizaciones automáticas, como hace Arcane. Su confirmación lo dice, y `automatic: true` los deja como están.
- Los flujos se leen durante 120 segundos como mucho, y las descargas tienen un límite de 4 MiB, que puedes cambiar.
- Una cuenta que exige un segundo factor no puede iniciar sesión a través del servidor: usa una clave de API.
- Todavía no se ha medido ningún modelo real con el corpus de [evaluación](/arcane-mcp/es/testing/model-evaluation/).

[Límites conocidos](/arcane-mcp/es/known-limits/) tiene la lista completa.

## Cómo se registran las versiones

Esta página se escribe a mano, en inglés y en español, y las notas de las versiones de GitHub se generan.

- **Aquí**, cada cambio que notarías (una capacidad nueva, un ajuste nuevo, un valor por defecto distinto, algo que ahora detiene el servidor al arrancar, la corrección de un comportamiento visible) se añade en **Sin publicar** en el mismo cambio que lo introduce. Cuando se etiqueta una versión, esa sección recibe el número de versión y la fecha como encabezado (`## v3.0.0 (2026-12-24)`), y encima empieza una nueva sección **Sin publicar** vacía; el flujo de publicación rechaza una etiqueta cuya versión no tenga esa sección en alguno de los dos idiomas. Los cambios que te piden algo (un ajuste renombrado, un valor que ahora se rechaza) van bajo un apartado **Cambios de comportamiento** al principio de la sección de la versión.
- **En GitHub**, las notas de cada versión se generan a partir de los mensajes de commit, agrupadas en novedades, correcciones, seguridad y documentación, junto con los artefactos y cómo verificarlos.

Por qué las dos: las notas generadas son completas, pero siguen a los commits, que también cubren pruebas, CI y trabajo interno, y solo están en inglés. Este sitio es bilingüe, y quien decide si actualizar necesita un resumen breve por capacidades y una lista clara de lo que tiene que cambiar, algo que solo una persona escribe bien. Se mantienen por separado para que ninguna de las dos tenga que renunciar a nada.
