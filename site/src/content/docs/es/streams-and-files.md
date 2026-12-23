---
title: Flujos y ficheros
description: Cómo convierte arcane-mcp los flujos WebSocket y SSE de Arcane en acciones acotadas, sigue los flujos de progreso hasta el final, devuelve descargas y envía subidas multipart y por fragmentos.
---

Una llamada a una herramienta MCP es una petición y una respuesta. Buena parte de Arcane no funciona así: los logs y las estadísticas llegan por WebSocket, el canal en directo es Server-Sent Events, las descargas de imágenes emiten progreso y las copias de seguridad son ficheros binarios. Esta página explica cómo cada una de esas cosas se convierte en algo que una llamada a una herramienta puede devolver.

## Los flujos en directo se convierten en acciones acotadas

Los flujos en directo son acciones que se conectan, **escuchan durante una ventana acotada** y devuelven lo que ha llegado. Toda ventana tiene un máximo de 120 segundos, y la salida recogida, el de `ARCANE_MCP_MAX_DOWNLOAD_BYTES`.

Un flujo que Arcane cierra con un código de error es un error, y también lo es un error que envía en lugar de datos, como los logs de un contenedor que no existe. Cuando no se puede contactar con un agente, o este rechaza el flujo, Arcane acepta primero la conexión y después la cierra sin dar un motivo: la acción lo dice e indica la causa habitual. En el entorno propio del manager, cuando la sesión termina o Arcane se apaga a mitad, el error da el motivo de Arcane y repite las últimas líneas de log o la última salida recibidas.

Algunos cortes no se distinguen de un final normal. Arcane termina un flujo de logs o de estadísticas acabado cortando la conexión, y un proxy, un reinicio o, en un entorno remoto, un túnel perdido o una sesión terminada pueden dejar el mismo rastro. La acción devuelve entonces las líneas o muestras que han llegado. El texto de un log vacío lo advierte, y también el de un log leído con `follow` que termina antes que su ventana. Un flujo de estadísticas que termina sin ninguna muestra es un error. `container.exec` y `container.attach` dan como error una conexión cortada.

### Logs

`container.logs`, `project.logs` y `swarm_service.logs` leen el flujo de logs WebSocket correspondiente.

| Parámetro | Predeterminado | Significado |
| --- | --- | --- |
| `containerId` / `projectId` / `serviceId` | — | Qué leer (obligatorio) |
| `tail` | `100` | Líneas desde el final del log, o `all` |
| `since` | — | Marca de tiempo RFC 3339, marca de tiempo Unix o duración relativa (`10m`) |
| `timestamps` | `false` | Antepone a cada línea su marca de tiempo |
| `follow` | `false` | Sigue escuchando líneas nuevas durante `seconds` tras las existentes |
| `seconds` | `5` | Tiempo máximo de escucha |
| `maxLines` | `1000` | Se detiene tras este número de líneas |

Por defecto la acción devuelve el final actual del log y se detiene. Con `follow: true` espera además líneas nuevas, algo útil para _«vigila los logs mientras lo reinicio»_. Para el log completo como fichero, usa `container.logs_download`.

`diagnostics.server_logs` devuelve las entradas recientes del log del propio servidor Arcane y escucha las nuevas durante `seconds` (2 por defecto) hasta `maxLines` (500 por defecto).

### Muestras de estadísticas y diagnóstico

`container.stats`, `container.stats_all`, `system.stats`, `diagnostics.snapshot` y `diagnostics.actors_stream` recogen `samples` mensajes (1 por defecto, 60 como máximo) y esperan como mucho `seconds` (10 por defecto). Una muestra responde a _«¿cuánta memoria está usando?»_; varias muestran una tendencia.

En `system.stats`, `diskUsage` y `diskTotal` son sumas de todos los discos que ve Arcane. `disks` los enumera uno a uno: ahí se ve si un disco concreto está lleno. `networkRxBytes` y `networkTxBytes`, como las tasas de red de `system.metrics`, son el tráfico del propio contenedor de Arcane, no el del host, salvo que ese contenedor use la red del host o su `HOST_PROC` apunte al `/proc` montado del host.

Para el pasado en lugar del presente, `system.metrics`, `container.metrics` y `project.metrics` devuelven el historial que registran Arcane v3.4.0 y posteriores (cada 30 segundos, guardado 7 días salvo que los ajustes digan otra cosa) de las últimas `1h`, `6h`, `24h` o `7d`. Son peticiones normales, no flujos.

### El canal en directo

`stream.snapshot` se suscribe al canal SSE multiplexado de Arcane (`GET /api/stream`) y devuelve los eventos recibidos.

| Parámetro | Predeterminado | Significado |
| --- | --- | --- |
| `channels` | los cinco | Separados por comas: `environments`, `activities`, `events`, `version`, `arcane-upgrade` (trabajos de actualización). `activities` exige `activities:list` y `arcane-upgrade`, `system:read`; un canal que la credencial no puede leer se descarta sin error |
| `limit` | — | Máximo de actividades en cada instantánea del canal de actividades |
| `seconds` | `5` | Tiempo de escucha |
| `maxEvents` | `100` | Se detiene tras este número de eventos |

Para el historial, en lugar de lo que está pasando ahora, usa `event.list` o `activity.list`.

### Ejecutar un comando en un contenedor

`container.exec` ejecuta un comando a través del terminal de contenedores de Arcane y devuelve su salida y su código de salida:

```json
{
  "action": "container.exec",
  "params": { "containerId": "db", "command": "df -h /var/lib/postgresql" }
}
```

| Parámetro | Predeterminado | Significado |
| --- | --- | --- |
| `containerId` | — | ID o nombre del contenedor (obligatorio) |
| `command` | — | Línea de comandos de shell (obligatoria) |
| `shell` | `/bin/sh` | Shell que la ejecuta |
| `seconds` | `30` | Tiempo máximo, como mucho 120 |

El terminal es un TTY interactivo, así que el servidor primero lo silencia (prompts vacíos, sin edición de línea, `stty -echo`) y después ejecuta el comando en una subshell delimitada por marcadores que el eco de la línea escrita no puede contener. El resultado es `{output, exitCode, completed}`; si se agota el tiempo, `completed` es false y una nota avisa de que la salida puede estar incompleta. Los comandos que esperan entrada se detienen al agotarse el tiempo. `cols` y `rows` fijan el tamaño del terminal, para los comandos que ajustan su salida a él (`ps`, `ls`, `top -b`); si se omiten, se usa el tamaño por defecto de Docker. `container.exec` es una acción de escritura: el modo de solo lectura la retira y el modo seguro muestra su vista previa. Si el terminal se rompe, el error dice si el comando ha podido ejecutarse.

### Escribir al proceso principal de un contenedor

`container.attach` se une al proceso con el que se inició el contenedor, como hace `docker attach`, mientras que `container.exec` abre una shell nueva a su lado. Sirve para las consolas: la de un servidor de juegos o la de un intérprete interactivo. Necesita Arcane v3.4.0 o posterior.

```json
{
  "action": "container.attach",
  "params": { "containerId": "minecraft", "input": "list\n", "seconds": 5 }
}
```

| Parámetro | Predeterminado | Significado |
| --- | --- | --- |
| `containerId` | — | ID o nombre del contenedor (obligatorio) |
| `input` | — | Texto que se envía una vez, tal cual: termínalo con un salto de línea si el proceso lee por líneas |
| `seconds` | `10` | Tiempo que observa, como mucho 120 |

Sin `input` solo observa. El resultado es `{output, inputSent, stopped}`, donde `output` es lo que el proceso ha escrito durante la llamada, no antes: para eso, lee `container.logs`. El proceso sigue en marcha cuando termina la ventana. La entrada necesita un contenedor creado con `openStdin`, y la acción se niega a enviarla a cualquier otro, cuyo proceso nunca la vería. Con `stdinOnce`, Docker cierra la entrada del proceso al terminar la sesión. `container.attach` es una acción de escritura, como `container.exec`.

### Comandos de diagnóstico

`diagnostics.run_command` envía un comando por el WebSocket de diagnóstico: `leakScan`, una búsqueda de fugas de goroutines. Las rutas de pprof son acciones aparte (`diagnostics.pprof_*`).

## Los flujos de progreso se siguen hasta el final

Algunas rutas de Arcane responden con un flujo de líneas JSON de progreso en lugar de un único documento: `image.pull`, `image.build`, `project.deploy` (up, redeploy y pull) y `project.build`. La acción lee el flujo hasta que Arcane lo cierra y devuelve un resumen: el estado final, el ID de la actividad, los errores notificados por el camino y las últimas líneas de progreso. El modelo recibe _«nginx:1.27 descargada, terminado»_ en lugar de miles de actualizaciones de capas.

Estas peticiones no las corta `ARCANE_MCP_TIMEOUT`, porque una descarga grande puede tardar minutos con toda legitimidad.

## Notificaciones de progreso

Cuando un cliente envía una llamada a una herramienta con un token de progreso (`_meta.progressToken` de MCP), las operaciones largas anteriores también informan de su avance mientras se ejecutan, mediante `notifications/progress`: los flujos de progreso por línea (_«abc123 Downloading: 45%»_ cuando Docker da el tamaño de la capa), las ventanas de logs, estadísticas y canal en directo por mensaje recibido, y `container.exec` y `container.attach` por fragmento de salida. Las notificaciones se limitan a dos por segundo como máximo, y una final cierra cada llamada (_«completed (121 event(s))»_, _«collected 12 log line(s): stream closed by Arcane»_). Funciona igual en las tres superficies de herramientas. Una llamada sin token no recibe notificaciones, y el resultado es el mismo en ambos casos.

## Descargas

Las rutas que devuelven un fichero —descargas de logs, ficheros Compose y de plantillas, paquetes y certificados mTLS, archivos de copia de seguridad, perfiles de pprof— se devuelven según su contenido:

| Contenido | Se devuelve como |
| --- | --- |
| Texto (`text/*`, JSON, YAML, XML, PEM, o un cuerpo sin tipo y sin bytes NUL) | El texto en `content`, con `filename`, `contentType`, `bytes` y `truncated` |
| Binario, dentro del límite | Los mismos metadatos más un **recurso incrustado** MCP (`arcane://download/<fichero>`) con los bytes en base64 |
| Binario, por encima del límite | Solo metadatos, con una nota para subir `ARCANE_MCP_MAX_DOWNLOAD_BYTES` |

El texto que supera el límite se trunca en `ARCANE_MCP_MAX_DOWNLOAD_BYTES` (4 MiB por defecto) y lo indica. Sube el límite para copias de seguridad grandes, teniendo en cuenta que todo lo que se devuelve acaba en el contexto del modelo.

## Subidas

### Campos de fichero multipart

Cuando una ruta de Arcane recibe `multipart/form-data`, sus campos de fichero se convierten en **objetos de fichero** en el esquema de la acción:

```json
{
  "filename": "compose.yaml",
  "content": "services:\n  web:\n    image: nginx:1.27\n"
}
```

Pasa el contenido como texto UTF-8 en `content` o en base64 en `contentBase64`, exactamente uno de los dos. Los campos de fichero de tipo lista (como `files` de `project.create`) reciben una lista de esos objetos. Los demás campos del formulario son parámetros normales. Los caracteres de control y el UTF-8 no válido de `filename` se envían codificados con porcentajes (un retroceso pasa a ser `%08`), porque una cabecera multipart no puede llevarlos; Arcane recibe entonces el nombre codificado.

### Cuerpos en bruto

Las rutas cuyo cuerpo es `application/octet-stream` aceptan el mismo par en el nivel superior: `content` para texto y `contentBase64` para binario.

### Sesiones de subida por fragmentos

Arcane mueve los ficheros grandes (archivos de imagen, copias de seguridad de volúmenes, ficheros del espacio de trabajo de build, archivos de proyecto) mediante sesiones de subida por fragmentos, y el catálogo las expone como el dominio `upload`:

1. `upload.session_create` con `kind` (`image`, `volume-backup`, `build-workspace` o `project-archive`), `filename` y `size` → un `uploadId`;
2. `upload.chunk_put` para cada fragmento (`index`, más `content` o `contentBase64`); reenviar un fragmento es idempotente;
3. la acción que lo consume, con el `uploadId`: por ejemplo `image.upload` (carga un archivo de `docker save`), `volume_backup.upload` (restaura un volumen), `build.workspace_upload` (un fichero del espacio de trabajo de build) o `project.import` (un proyecto a partir de su archivo).

`upload.session_get` informa del progreso y `upload.session_delete` abandona una sesión.

Las acciones de archivo que añadió Arcane v3.1.0 van en sentido contrario: `project.export` y `volume.export` empaquetan los ficheros de un proyecto o el contenido de un volumen en una sesión de subida completa de su propio entorno y la devuelven, lista para `project.import` o `volume_backup.upload` allí mismo. Desde Arcane v3.4.0 el archivo de un volumen se queda en su entorno, porque solo se puede volver a leer el de un proyecto. Para llevar este a otro entorno, `upload.chunk_get` lee cada fragmento (un blob incrustado, limitado por `ARCANE_MCP_MAX_DOWNLOAD_BYTES`) y `upload.chunk_put` lo escribe en una sesión creada en el destino. A través de un asistente esto conviene para ficheros de tamaño moderado: cada fragmento pasa por el contexto del modelo en base64.
