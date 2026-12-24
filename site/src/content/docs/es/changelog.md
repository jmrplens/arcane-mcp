---
title: Registro de cambios
description: Qué trae cada versión de arcane-mcp, para quien lo ejecuta, empezando por la v3.0.0, la primera, y cómo se registran las siguientes.
---

Esta página es para quien instala y ejecuta arcane-mcp. Describe cada versión por lo que te permite hacer y por lo que quizá tengas que cambiar, no commit a commit. Las notas detalladas, commit a commit, están en cada [versión de GitHub](https://github.com/jmrplens/arcane-mcp/releases).

## Sin publicar

## v3.0.0 (2026-12-24)

Mientras [Instalación](/arcane-mcp/es/install/overview/) diga que no hay nada publicado, esta versión sigue en preparación y aún no está lista para instalarse.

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
- Primero sale la versión en GitHub y después los demás canales, algunos más tarde. [Instalación](/arcane-mcp/es/install/overview/) indica cuáles se pueden usar y cómo. Mientras esa página diga que no hay nada publicado, no instales `jmrplens-arcane-mcp` desde PyPI ni NuGet: el nombre no es de este proyecto hasta que su primer paquete esté allí. El proyecto de PyPI llamado `arcane-mcp` es ajeno a este.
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
