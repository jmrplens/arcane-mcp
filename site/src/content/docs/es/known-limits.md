---
title: Límites conocidos
description: Lo que arcane-mcp no hace, o hace con una salvedad, en un solo sitio —las llamadas que cambian cosas sin preguntar, los valores que no oculta, las versiones de Arcane que admite, las credenciales, los flujos, las descargas, las superficies, los plazos y lo que aún no se ha medido—, cada uno con un enlace a la página que lo explica.
---

Las salvedades de arcane-mcp se explican donde corresponde a cada una: seguridad, seguridad del despliegue, solución de problemas, superficies de herramientas y pruebas. Esta página las reúne, una línea por cada una, con un enlace a la explicación completa. Ninguna es un fallo; un límite con el que te encuentres y que no figure aquí puede serlo, así que [abre una incidencia](https://github.com/jmrplens/arcane-mcp/issues).

## Llamadas que cambian cosas sin preguntar

Las acciones destructivas esperan una aprobación (consulta [Confirmación de las acciones destructivas](/arcane-mcp/es/safety/#confirmación-de-las-acciones-destructivas)). Estas escrituras no la esperan, a propósito, aunque pueden detener servicios o perder datos:

- **`container.exec` y `container.attach`** ejecutan la orden, o envían la entrada, que indique quien llama. Exclúyelas con `ARCANE_MCP_EXCLUDE_TOOLS` si el asistente no debe tenerlas.
- **`project.export` con `stopProject`** detiene un proyecto en marcha mientras se leen sus volúmenes y lo vuelve a arrancar antes de responder.
- **`start` de `podman_quadlet.lifecycle`** sobre un quadlet que depende de un quadlet `.kube` (`Requires=`, `Wants=` y similares) ejecuta el manifiesto de ese quadlet: solo pregunta un nombre que termina en `.kube`.
- **`stop` de `podman_pod.lifecycle`** sobre el último pod en marcha de un quadlet `.kube` o de una unidad `podman-kube@` termina la unidad, que ejecuta `podman kube down`.
- **`up` de `project.deploy` sobre un proyecto gestionado por GitOps** elimina los contenedores huérfanos, como hace Arcane en cada despliegue de un proyecto así.

El modo de solo lectura retira todas las escrituras, y el modo seguro las previsualiza en lugar de enviarlas (consulta [Modo de solo lectura](/arcane-mcp/es/safety/#modo-de-solo-lectura) y [Modo seguro](/arcane-mcp/es/safety/#modo-seguro)).

## Valores que no oculta

- `container.get` oculta solo los valores de variables que Arcane marca como secretos. Otras acciones devuelven valores reales porque Arcane no marca nada en sus respuestas, entre ellas `project.get` (el fichero `.env` entero) y las configuraciones de Compose y de los servicios (consulta [Lo que ocultan las llamadas a herramientas](/arcane-mcp/es/operations/security/#lo-que-ocultan-las-llamadas-a-herramientas)).
- Los recursos ocultan más que las acciones que reflejan: un campo que un recurso deja fuera lo sigue devolviendo su acción (consulta [Lo que ocultan los recursos](/arcane-mcp/es/operations/security/#lo-que-ocultan-los-recursos)).
- Todo lo que devuelve una llamada llega al contexto del modelo, y el cliente puede registrarlo.

## Versiones de Arcane

- El catálogo de cada versión se genera a partir de una versión de Arcane, la que nombra el [registro de cambios](/arcane-mcp/es/changelog/). Arcane 2.x no se admite, un Arcane 3.x anterior se admite hasta donde lo permite el registro `since` de cada acción, y uno más reciente no se comprueba: lo que haya cambiado falla con el error del propio Arcane, y lo que haya añadido falta (consulta [¿Qué versiones de Arcane se admiten?](/arcane-mcp/es/faq/#qué-versiones-de-arcane-se-admiten)).
- Los plugins (Arcane v3.5.0, donde son una versión preliminar) se pueden listar, instalar, llamar y eliminar, y `plugin.page_get` devuelve el código de la página de un plugin, pero a las direcciones web que sirve el propio plugin (`/api/plugins/{pluginId}/...`) no se llega a través del servidor: son rutas que solo conoce el plugin, y una lectura no se distinguiría de un borrado. El método `$api` de `plugin.call` se rechaza: llama a la acción de la operación (consulta [Confirmación de las acciones destructivas](/arcane-mcp/es/safety/#confirmación-de-las-acciones-destructivas)).
- Las rutas del protocolo SCIM, con las que un proveedor de identidad gestiona usuarios y grupos, solo aceptan el token de ese proveedor y no son acciones. `scim.config`, `scim.token_rotate` y `scim.token_revoke` preparan la conexión, y las acciones de `user` y `group` gestionan las cuentas.
- `backup.restore` depende del host: funciona en equipos con cgroup v2 y puede fallar en los de cgroup v1 (consulta [¿Por qué hay acciones sin probar?](/arcane-mcp/es/faq/#por-qué-hay-acciones-sin-probar)).

## Credenciales

- Algunas operaciones de cuenta (passkeys, autenticación multifactor, tus propias claves de API) y algunas acciones WebSocket necesitan una sesión iniciada además de la clave, y una cuenta que exige un segundo factor no puede iniciar sesión a través del servidor (consulta [Operaciones que necesitan una sesión iniciada](/arcane-mcp/es/operations/troubleshooting/#operaciones-que-necesitan-una-sesión-iniciada)).
- Por HTTP, el inicio de sesión del operador nunca se presta a un cliente que trae su propia clave, y con varias instancias no lo recibe ningún cliente.
- El servidor tiene todos los derechos que la credencial tiene en Arcane, y ninguno más: dale la clave de un usuario con el rol más pequeño que cubra el trabajo (consulta [Credenciales y permisos del propio Arcane](/arcane-mcp/es/safety/#credenciales-y-permisos-del-propio-arcane)).

## Flujos, ficheros y plazos

- Los flujos en directo (logs, estadísticas, el canal de eventos, la salida de una orden) escuchan como mucho 120 segundos y devuelven lo que llegó, y algunos cortes de un flujo no se distinguen de su final normal (consulta [Los flujos en directo se convierten en acciones acotadas](/arcane-mcp/es/streams-and-files/#los-flujos-en-directo-se-convierten-en-acciones-acotadas)).
- Las descargas tienen el límite de `ARCANE_MCP_MAX_DOWNLOAD_BYTES` (4 MiB de forma predeterminada): el texto que lo supera se corta, y un fichero binario que lo supera vuelve solo como metadatos (consulta [Descargas](/arcane-mcp/es/streams-and-files/#descargas)).
- Una acción que dura más de `ARCANE_MCP_ACTION_TIMEOUT` (30 minutos de forma predeterminada) se cancela, pero Arcane puede terminar el trabajo que ya había empezado (consulta [Una llamada larga se corta](/arcane-mcp/es/operations/troubleshooting/#una-llamada-larga-se-corta)).

## Superficies y resultados

- La superficie `individual` registra %%actions%% herramientas, y algunos clientes limitan cuántas envían al modelo (consulta [Cómo elegir](/arcane-mcp/es/tool-surfaces/#cómo-elegir)).
- Una parte de la respuesta de Arcane que no encaja en el esquema de salida de su herramienta se envía como `null` en `structuredContent`, con el valor de Arcane en el texto (consulta [Cuando un resultado aun así no encaja](/arcane-mcp/es/reference/output-schemas/#cuando-un-resultado-aun-así-no-encaja)).
- En modo seguro, un modelo puede dar un cambio por hecho aunque no se haya enviado nada: la vista previa dice **NOT EXECUTED** (consulta [Un cambio se dio por hecho pero no ha pasado nada](/arcane-mcp/es/operations/troubleshooting/#un-cambio-se-dio-por-hecho-pero-no-ha-pasado-nada)).

## Aún sin medir

- Ningún modelo real se ha medido con el corpus de la [evaluación de modelos](/arcane-mcp/es/testing/model-evaluation/): no se publica lo bien que un modelo concreto usa el catálogo.
