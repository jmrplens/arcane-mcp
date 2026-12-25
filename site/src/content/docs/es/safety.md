---
title: Seguridad
description: Cómo protege arcane-mcp a Arcane —confirmación de acciones destructivas (con elicitación MCP), modo de solo lectura, modo seguro, exclusiones, el plazo por acción, el registro de auditoría y claves de API por cliente en modo HTTP.
---

arcane-mcp puede hacer todo lo que la credencial que tiene puede hacer en Arcane, y eso incluye borrar volúmenes, limpiar imágenes, restaurar copias de seguridad y gestionar usuarios. Estos controles deciden cuánto de todo eso recibe el asistente y cuándo tiene que preguntar antes. Viven en el catálogo y en el único despachador al que llaman todas las superficies, así que se aplican igual en las superficies dynamic, meta e individual. La parte del despliegue (quién tiene cada credencial, cómo se endurece el transporte HTTP, la cadena de suministro) está en [Seguridad del despliegue](/arcane-mcp/es/operations/security/), y todas las salvedades, también estas, figuran en [Límites conocidos](/arcane-mcp/es/known-limits/).

Cada llamada pasa por los mismos pasos, en este orden:

1. rechazar una acción que se sabe que la versión de Arcane de la instancia todavía no tiene (consulta [Una acción necesita un Arcane más reciente](/arcane-mcp/es/operations/troubleshooting/#una-acción-necesita-un-arcane-más-reciente));
2. validar los argumentos contra el esquema de entrada de la acción;
3. ante una acción destructiva sin `confirm: true`, preguntar al usuario mediante elicitación MCP si el cliente lo admite y, si no, rechazarla;
4. en modo seguro, responder a una acción que modifica con una vista previa;
5. ejecutar la acción dentro del plazo por acción y presentar el resultado;
6. escribir un registro de auditoría.

## Qué cuenta como modificación y como destrucción

Cada acción se clasifica al generar el catálogo:

- **Lectura** — las rutas `GET` de Arcane, más las acciones de flujos en directo que solo escuchan (logs, estadísticas, el canal de eventos).
- **Escritura (modifica)** — cualquier otro método: crear, actualizar, arrancar, parar, descargar, desplegar…
- **Destructiva** — las rutas `DELETE` y las acciones cuyo verbo elimina o cambia algo de forma irreversible: delete, remove, prune, kill, destroy, restore, purge, reset, wipe.

`api/actions.yaml` corrige la regla en cualquier sentido cuando el verbo engaña; los redespliegues, por ejemplo, se marcan ahí como destructivos porque recrean los contenedores, y las comprobaciones de actualización de imágenes (`image_update.check_ref`, `image_update.check_by_id`) son rutas `GET` marcadas como de escritura porque guardan sus resultados, así que el modo solo lectura las oculta y el modo seguro las previsualiza. La [referencia de herramientas](/arcane-mcp/es/reference/tools/) muestra el tipo de cada acción.

## Confirmación de las acciones destructivas

Una acción destructiva no hace nada hasta que se aprueba. Hay dos formas de aprobarla: que la llamada lleve `confirm: true`, o que el usuario acepte la pregunta de confirmación que el servidor le envía mediante elicitación MCP.

`confirm` es un argumento de nivel superior en todas las superficies —junto a `action` y `params` en dynamic y meta, junto a los parámetros en individual—, así que no puede colarse como parámetro de Arcane. Las anotaciones MCP de las herramientas activan además `destructiveHint`, lo que permite a los clientes que lo admiten preguntar al usuario antes incluso de hacer la llamada.

**`container.exec` no pide confirmación.** Ejecuta la orden que indique quien llama dentro de un contenedor en marcha, y esa orden puede borrar datos igual que cualquier acción destructiva, pero es una escritura, no una acción destructiva, así que nunca pide `confirm: true` ni una respuesta de elicitación. La orden ya es lo que quien llama ha pedido, y confirmar cada ejecución supondría preguntarle dos veces lo mismo. El modo solo lectura la elimina y el modo seguro la previsualiza como cualquier otra escritura, y las [exclusiones](#exclusiones) la eliminan por sí sola (`ARCANE_MCP_EXCLUDE_TOOLS=container.exec`). Es una elección deliberada, tomada el 2026-11-05. Con `container.attach` ocurre lo mismo: su `input` va a la entrada estándar del proceso principal del contenedor, así que lo que haga depende de ese proceso.

**`project.export` con `stopProject` no se confirma.** Con `volumes` y `stopProject: true`, Arcane detiene un proyecto en marcha mientras lee los datos de esos volúmenes y lo vuelve a arrancar antes de responder, así que sus servicios están parados mientras dura la exportación. Es una escritura, no una acción destructiva: no se elimina nada y el proyecto termina como empezó. `project.transfer` sí pregunta, porque un traslado o una copia con volúmenes mantiene parado su origen durante una copia en segundo plano a otro entorno. Arcane rechaza `stopProject` para el proyecto que ejecuta el propio Arcane, y para él exige `projects:down` y `projects:deploy`. El propietario lo mantuvo el 2026-12-21. El modo de solo lectura retira `project.export`, el modo seguro lo previsualiza, y sin `stopProject` (lo predeterminado) se exporta sin detener nada, leyendo los datos de los volúmenes mientras pueden cambiar.

**`container.lifecycle` pregunta antes de detener o reiniciar un contenedor de un quadlet `.kube` o de una unidad `podman-kube@`.** En un host Podman, Arcane envía el `stop` y el `restart` de un contenedor en marcha a una unidad de systemd cuando la etiqueta `PODMAN_SYSTEMD_UNIT` del contenedor nombra una unidad que systemd tiene cargada y esa unidad es la dueña del proceso conmon del contenedor, que un contenedor detenido ya no tiene. Arcane no comprueba que la unidad sea la de un quadlet (solo deja fuera las unidades `podman-compose@`), y la plantilla `podman-kube@` del propio Podman pone esa etiqueta en cada contenedor que reproduce, igual que un quadlet `.kube`. En los dos casos la unidad es la de todo el manifiesto, sea cual sea el contenedor de sus pods que se nombre. Su parada ejecuta `podman kube down`, que elimina todos los pods del manifiesto y borra los secretos de Podman con el nombre de los `Secret` que declara, o cuyo ID empieza por uno de esos nombres, los haya creado quien los haya creado. Para un quadlet `.kube` con `KubeDownForce=true` en `[Kube]` también elimina, con sus datos, los volúmenes con el nombre de los `PersistentVolumeClaim` del manifiesto y de los claims, `ConfigMap` y `Secret` que montan sus documentos `Pod` (los volúmenes de la plantilla de un `Deployment`, `DaemonSet` o `Job` no se leen), o el único volumen cuyo nombre empieza por uno de esos nombres cuando ningún volumen tiene ese nombre; una unidad `podman-kube@` lo ejecuta sin `--force`, así que sus volúmenes se quedan. Un reinicio vuelve a reproducir después el manifiesto con `podman kube play --replace`. `start` llega a la unidad solo con un contenedor que ya está en marcha, y entonces no cambia nada. Los argumentos de `container.lifecycle` (un ID de contenedor) no dicen qué unidad ejecuta el contenedor, así que antes de un `stop` o un `restart` sin `confirm: true` el servidor lo lee (consulta [Cuando depende de lo que responde Arcane](#cuando-depende-de-lo-que-responde-arcane)). `podman_quadlet.lifecycle` sobre el propio quadlet `.kube` también pregunta antes. Un `kill` va a Podman, no a la unidad, pero la unidad espera por el contenedor de servicio del manifiesto (con un hash de 12 caracteres y `-service` por nombre, y listado como cualquier contenedor), y Podman detiene un pod que reprodujo desde un manifiesto en cuanto termina el último de sus contenedores distintos del de infraestructura, y detiene el contenedor de servicio en cuanto no queda ninguno de sus pods en marcha. Así que matar el contenedor de servicio, o ese último contenedor en el último pod en marcha de un quadlet `.kube`, o de un pod que ejecuta la unidad `podman-kube@` del propio Podman, termina la unidad del mismo modo. Una unidad `podman-kube@` ejecuta `podman kube down` como `ExecStop`, que systemd se salta cuando da por fallido el proceso principal de la unidad, así que tras un kill de su contenedor de servicio los secretos pueden quedarse. Un `kill` pregunta antes, como con cualquier contenedor, y su pregunta lo indica. `system.containers_lifecycle` con `stopall` detiene todos los contenedores, los de un quadlet a través de su unidad, así que también termina todas esas unidades: la de un quadlet `.kube` o la de una unidad `podman-kube@` ejecuta `podman kube down`, y la de un quadlet `.container` elimina su contenedor con sus volúmenes anónimos. Pregunta antes, y su pregunta dice las dos cosas.

**`podman.kube_play` pregunta siempre.** Un documento de tipo `Secret` en el manifiesto, también como elemento de una `List`, hace que Podman borre el secreto de Podman de ese nombre (o cuyo ID empieza por él), lo haya creado quien lo haya creado, y guarde en su lugar el del manifiesto, con o sin `replace`. Un secreto inmutable se conserva y la llamada falla. Con `replace` Podman además elimina a la fuerza los pods y contenedores que ya tienen los nombres del manifiesto, estén en marcha o no. Este servidor no examina el manifiesto, así que toda llamada necesita aprobación, sean cuales sean sus argumentos, y la pregunta dice lo que una aplicación puede sustituir. Antes de aplicar nada, Podman decodifica entero cada documento del manifiesto (y cada elemento de una `List`), lee el kind de cada uno y los ordena, así que un documento que no es YAML válido, o cuyo kind no se puede leer, detiene la llamada antes de aplicar nada. Después aplica los `Secret`, los `PersistentVolumeClaim` y los demás tipos antes que los `Pod`, `Deployment`, `DaemonSet` y `Job`, y decodifica cada documento en los campos de su tipo solo cuando lo aplica. Un documento que falla ahí hace fallar la llamada después de aplicar los anteriores, y el endpoint al que llama Arcane no deshace nada, así que una llamada que falla puede haber sustituido ya secretos, creado volúmenes y eliminado o creado pods. Una comprobación que leía el manifiesto para preguntar solo con `replace` o con un `Secret` se construyó y se descartó antes de publicarse: cinco revisiones encontraron cada una un manifiesto que juzgaba mal, así que el propietario eligió una aprobación por aplicación (2026-12-07).

**Arrancar un quadlet puede arrancar un quadlet `.kube` del que depende, sin confirmación.** `podman_quadlet.lifecycle` pide confirmación para un `start` solo cuando el nombre termina en `.kube`. systemd también arranca las unidades de las que depende la que arranca (`Requires=`, `Wants=`, `BindsTo=` o `Upholds=`, donde Podman convierte el nombre de un quadlet como `db.kube` en su servicio), así que arrancar `web.container` con `Requires=db.kube` reproduce el manifiesto de `db.kube`, y sustituye sus pods y sus secretos, sin aprobación. La comprobación lee el nombre del quadlet que se arranca, no las unidades de las que depende, y el uso de la acción lo indica.

**Detener el último pod en marcha de un quadlet `.kube` no pide confirmación.** Un quadlet `.kube` reproduce su manifiesto con un contenedor de servicio por el que espera su unidad. Cuando un `stop` de `podman_pod.lifecycle` deja sin ningún pod en marcha al manifiesto, Podman detiene ese contenedor de servicio, la unidad se detiene, y su parada ejecuta `podman kube down`, con las pérdidas descritas arriba para `container.lifecycle`. Arcane pasa la parada a Podman como con cualquier pod. Los argumentos de `podman_pod.lifecycle` (un nombre o ID de pod) no dicen qué quadlet ejecuta el pod, así que su `stop` se ejecuta sin aprobación, y el uso de la acción lo indica. Un `kill`, y `podman_pod.delete` del último de los pods del manifiesto, llegan al mismo camino; preguntan antes, como con cualquier pod, y sus preguntas lo nombran. Lo mismo vale para un pod que ejecuta la unidad `podman-kube@` del propio Podman, que también reproduce su manifiesto con un contenedor de servicio: su parada ejecuta `podman kube down` sin `--force`, así que los secretos se borran (los que tienen el nombre de los `Secret` del manifiesto, o cuyo ID empieza por uno de esos nombres) y los volúmenes se quedan.

**Instalar un plugin, llamar a sus comandos y ejecutar sus programaciones pide confirmación.** Un plugin de Arcane (desde Arcane v3.5.0) es código nativo escrito por un tercero. `plugin.install` lo ejecuta dentro del contenedor de Arcane del gestor y de cada agente habilitado, y los permisos que declara limitan solo lo que hace a través de la API de Arcane, no lo que puede hacer su proceso, así que toda instalación pregunta, también la primera. La pregunta nombra el registro y el SHA-256 de los que procede el código y todo lo que concede la llamada. Entre ello están las rutas del plugin que se abren sin iniciar sesión: una que termina en `/` abre todo lo que hay debajo, y `/` sola abre el plugin entero. `plugin.call` pregunta siempre, porque Arcane no dice qué hace un comando de un plugin, y también `job.run` con la programación de un plugin. `environment.sync` no pregunta: instala y arranca en un agente los plugins que ya están instalados en el gestor para todos los agentes. El método `$api` de `plugin.call`, con el que la página de un plugin ejecuta cualquier operación de Arcane, se rechaza antes de preguntar: cada operación tiene su propia acción, con su propia confirmación. Para prescindir de las acciones de plugins, [excluye](#exclusiones) su dominio (`ARCANE_MCP_EXCLUDE_TOOLS=plugin`). Aun así, `job.run` y `job.run_lifecycle` pueden ejecutar la programación de un plugin una vez aprobada, y `environment.sync` sigue llevando plugins a un agente, así que para no ejecutar ningún código de plugins desde este servidor exclúyelas también (`ARCANE_MCP_EXCLUDE_TOOLS=plugin,job.run,job.run_lifecycle,environment.sync`). Arcane, por su cuenta, sigue ejecutando los plugins que tiene.

### Cuando depende de los argumentos

Algunas rutas de Arcane reciben la operación, o una opción que destruye, como argumento, así que una misma acción mezcla llamadas inofensivas y destructivas. En esas, solo las llamadas destructivas necesitan aprobación; el resto se ejecutan como cualquier escritura:

| Acción | Necesita aprobación cuando | Se ejecuta sin ella |
| --- | --- | --- |
| `container.lifecycle` | `action` es `kill` (el proceso termina al momento, sin una parada ordenada), o `stop` o `restart` de un contenedor de un quadlet `.kube` o de una unidad `podman-kube@`, o de uno del que el servidor no puede saberlo ([más abajo](#cuando-depende-de-lo-que-responde-arcane)) | `start`, `pause`, `unpause`, y `stop` y `restart` de cualquier otro contenedor |
| `podman_pod.lifecycle` | `action` es `kill` | `start`, `stop`, `restart`, `pause`, `unpause`, incluso un `stop` que termina la unidad de un quadlet `.kube` (ver arriba) |
| `podman_quadlet.lifecycle` | `action` es `stop` o `restart` (la unidad de un quadlet `.container` borra su contenedor y sus volúmenes anónimos al pararse), o `name` termina en `.kube` (esa unidad reproduce su manifiesto con `podman kube play --replace` al arrancar, y sustituye los pods y los secretos de Podman que nombra el manifiesto) | `start` de un quadlet de otro tipo, aunque arranque un quadlet `.kube` del que depende (ver arriba) |
| `settings.environment_update` | `body` lleva `githubToken`, `depotToken` o `trivyServerToken`, con cualquier valor (un valor sustituye el secreto guardado, que ninguna acción vuelve a leer, y uno vacío lo borra, salvo un `depotToken` vacío, que lo conserva) | un `body` sin esas claves |
| `settings.authentication_update` | `body` lleva `oidcClientSecret` o `ldapBindPassword`, con cualquier valor (un valor sustituye el secreto guardado y uno vacío lo borra, cosa que Arcane rechaza mientras ese proveedor sigue activo) | un `body` sin esas claves |
| `settings.update` | `body` pone `apnsEnabled` a `false` (desactivar las notificaciones push borra los dispositivos registrados de todos los usuarios y los push en cola) | cualquier otra clave del manager, y `apnsEnabled` a `true` |
| `podman.auto_update_run` | `dryRun` falta o es `false` | `dryRun: true` (solo informa) |
| `updater.run` | `dryRun` falta o es `false` | `dryRun: true` (solo informa) |
| `project.deploy` | `action` es `redeploy`, o `recreateVolumes`, `forceRecreate` o `removeOrphans` es `true` (volúmenes recreados con pérdida de sus datos, contenedores recreados o eliminados) | `up` y `pull` con los tres ausentes o `false`; en un proyecto gestionado por GitOps Arcane elimina los huérfanos en cada despliegue, así que un up normal los elimina igualmente sin aprobación |
| `project.transfer` | `mode` es `move` (el proyecto de origen se baja cuando el destino termina bien) o `includeVolumes` es `true` (el origen se baja mientras se copian sus volúmenes) | `mode` `copy` con `includeVolumes` ausente o `false` |
| `project.lifecycle` | `action` es `down` (se eliminan contenedores y redes) o `updateservices` (servicios recreados con imágenes nuevas) | `restart`, `archive`, `unarchive` |
| `job.run`, `job.run_lifecycle` | `jobId` es `scheduled-prune` (una limpieza de todo el entorno), `auto-update` (contenedores recreados) o `auto-patch` (contenedores recreados con imágenes parcheadas cuando está activado, cosa que los argumentos no dicen), o empieza por `gitops-sync:` (se ejecuta esa sincronización GitOps, que puede volver a desplegar su proyecto) o por `plugin-` (se ejecuta un comando programado de un plugin instalado) | cualquier otro trabajo, incluidos los hijos `volume-backup:` y `system-backup:` |
| `updater.patch_decide` | `action` es `approve` o `rollback` (los contenedores de la carga de trabajo se recrean con otra imagen) | `reject` (la propuesta solo queda marcada) |
| `webhook.create`, `webhook.update` | `targetMode` es `all` o `repository` (una sola petición desde fuera actúa entonces sobre todos los proyectos o sincronizaciones GitOps que coincidan, incluidos los futuros), o una actualización envía `repositoryId` (un webhook que sigue a un repositorio ejecuta entonces todas las sincronizaciones de otro) | `targetMode` ausente o `selected`, y una actualización que solo activa el webhook o quita su filtro `branch`, `skipDisabled` o `changedFilesOnly`, que no sale de lo que se aprobó con el modo guardado |
| `variable.provider_update` | se envía `credentials`, `presetId`, `definition` o `inputs` (cada uno puede sustituir o descartar credenciales guardadas que ninguna acción vuelve a leer), o `path`, `keyPrefix`, `enabled`, `allEnvironments` o `environmentIds` (puede haber proyectos que dejen de recibir los valores del proveedor o que los reciban con otros nombres), o `injectIntoContainers` es `false` (sus variables salen del entorno de todos los servicios y trabajos de su ámbito en el siguiente despliegue, y solo se sustituyen en los ficheros de Compose) | solo `name`, o `injectIntoContainers` a `true` |
| `git_repository.update` | se envía `token`, `sshKey`, `signingKey`, `signingKeyPassphrase` o `credentialId`, con cualquier valor (un secreto enviado sustituye o borra el guardado, y enlazar una credencial guardada borra los del propio repositorio) | cualquier otro campo |
| `git_repository.credential_update` | se envía `username`, `token`, `sshKey` o `sshKeyPassphrase` (sustituye el valor guardado en todos los repositorios que usan la credencial) | solo un `name` nuevo |
| `swarm_node.role_change` | `action` es `demote` (el nodo deja de ser manager) | `promote` |
| `system.containers_lifecycle` | `action` es `stopall` (se paran todos los contenedores del entorno) | `startall`, `startstopped` |

La decisión se toma sobre los argumentos ya validados (y, en una acción, sobre [lo que responde Arcane](#cuando-depende-de-lo-que-responde-arcane)), igual en todas las superficies, antes de que la elicitación, el modo seguro y el registro de auditoría vean la llamada. Un valor se compara sin espacios alrededor y sin distinguir mayúsculas de minúsculas (`Kill` es `kill`), y una regla sobre una familia de ID, como los hijos `gitops-sync:<syncId>` de un trabajo, coincide con todo valor que empiece por su prefijo, comparado del mismo modo. Una regla también puede mirar una clave de un argumento objeto, como un ajuste dentro de `body`: la clave se compara exactamente, como la lee Arcane, y un `body` que no es un objeto necesita aprobación. Donde ninguna lista de valores puede expresarlo, como en el nombre de un quadlet que termina en `.kube`, la regla lee el propio argumento, y un valor que no puede leer necesita aprobación. Una regla así pide aprobación por un argumento ausente solo cuando su texto dice "or is absent". Un argumento ausente cuenta como el valor que Arcane usa por defecto, y un valor que la regla no puede comparar se trata con prudencia: necesita aprobación. Lo que no cambia: esa acción conserva `destructiveHint` (una indicación no debe prometer menos de lo que una llamada puede hacer), su herramienta individual mantiene el argumento `confirm`, el modo de solo lectura la sigue ocultando (modifica el estado en cualquier caso), y su nota de uso y la [referencia de herramientas](/arcane-mcp/es/reference/tools/) dicen qué valores necesitan `confirm`. Una llamada rechazada lo indica, y nombra solo las reglas que cumple esa llamada: "podman_pod.lifecycle is destructive when action is kill, as in this call". Una regla que se cumple solo porque el valor no se puede comparar dice eso en su lugar ("body.mode holds a value this check cannot compare", "body is not an object this check can look into"), nunca un valor que la llamada no tiene. La pregunta de aprobación muestra primero el argumento que hizo destructiva la llamada (como `name=null` cuando se pasó como nulo), y todas las claves de un objeto que juzgó una de esas reglas (el valor de un secreto sigue apareciendo oculto).

### Cuando depende de lo que responde Arcane

Una acción necesita más que sus argumentos: `container.lifecycle` con `stop` o `restart`, que en un host Podman puede echar abajo un manifiesto entero (consulta [más arriba](#confirmación-de-las-acciones-destructivas)). Primero se juzgan los argumentos. Si no piden ya aprobación, el servidor lee a qué llegaría la llamada:

1. **El contenedor** (`containers:read`). Sin una etiqueta `PODMAN_SYSTEMD_UNIT`, como en un host Docker, no se lee nada más y la llamada se ejecuta. Una etiqueta que nombra una unidad `podman-kube@` pregunta. Una unidad `podman-compose@` no, porque Arcane las deja aparte.
2. **La lista de quadlets** (`podman-quadlets:list`), con cualquier otra etiqueta, porque la unidad de `web.kube` y la de `web.container` son las dos `web.service`. La unidad de un quadlet `.kube` pregunta. La de otro quadlet se ejecuta sin preguntar, igual que una unidad que no está en ninguna lista de quadlets.
3. **La lista de pods** (`podman-pods:list`), solo cuando la lista de quadlets no lo aclara: Podman anterior a 5.8 no la tiene, un solo quadlet plantilla la rompe en 5.8, a la clave le puede faltar el permiso o dos ficheros crean la misma unidad. Un contenedor que no está en ningún pod ni se llama como el contenedor de servicio de un manifiesto (12 caracteres hexadecimales y `-service`) no es de ningún manifiesto, y se ejecuta sin preguntar. Cualquier otro pregunta.

Cuando una lectura falla como fallaría la propia parada, la llamada falla con ese error y su pista habitual, no se pregunta nada y la parada no se envía: sin respuesta de Arcane (está caído, el nombre no se resuelve o la protección de destinos del modo de endpoint HTTP rechazó la dirección), una credencial que Arcane rechaza (401) o una respuesta sobre todo el entorno (no existe, está desactivado o Arcane no llega a su agente o a su demonio de Docker). El error dice que la acción no se envió. Cuando falla otra lectura y el resto no lo aclara, la llamada pregunta: el servidor dice que no pudo saberlo, qué lectura falló y el permiso que necesita esa lectura cuando Arcane le negó el acceso (403, porque la clave puede tener el permiso de la parada sin el de la lectura). Una lectura que se queda sin tiempo también pregunta, porque Arcane puede estar solo lento. Las tres lecturas juntas tienen 15 segundos como máximo. El rechazo dice entonces "may be destructive in this call" y no "is destructive in this call". Por un contenedor que Arcane no encuentra no se pregunta, y la llamada devuelve el 404 del propio Arcane.

Una llamada con `confirm: true` no se comprueba fuera del modo seguro, porque la respuesta no cambiaría nada, y la respuesta del usuario a la pregunta no se vuelve a comprobar. En modo seguro una llamada confirmada sí se comprueba, para que la vista previa sea correcta.

Lo que la comprobación no ve:

- **Una unidad que reproduce un manifiesto y no es la de un quadlet** (escrita a mano, o cuyo fichero de quadlet se eliminó): sus contenedores no preguntan.
- **Pregunta sin necesidad** en unos pocos casos: un quadlet `.container` que se une a un pod (`Pod=`) donde no se puede leer la lista de quadlets, quien llama sin `podman-pods:list` en ese mismo caso, un contenedor que ya ha terminado, cuya parada nunca llega a la unidad, y un contenedor al que alguien puso a mano la etiqueta `podman-kube@`.
- **Es tan reciente como sus lecturas.** Un contenedor sustituido entre la lectura y la parada no se vuelve a leer.
- **Otras acciones** que terminan o ejecutan una unidad así no se comprueban: `podman_pod.lifecycle` con `stop`, y el arranque de un quadlet que depende de uno `.kube`, descritos más arriba.

### Clientes que admiten elicitación

Cuando el cliente declaró la capacidad de elicitación (modo formulario) al inicializar, una llamada destructiva sin `confirm: true` no falla: el servidor pregunta directamente al usuario, en la propia interfaz del cliente, antes de que nada llegue a Arcane. La pregunta nombra la acción, sobre qué actúa y qué supone aceptar:

```text
Run volume.delete (Delete a volume) on volumeName="data", environmentId="0" (default), force=true?
This is destructive: it deletes or replaces state in Arcane and may not be reversible.
Accept to run it now, or decline to do nothing.
```

- **Aceptar** ejecuta la acción y devuelve su resultado como siempre.
- **Rechazar** o **descartar** devuelve un resultado que no es un error y dice que no se hizo nada, para que el modelo no lo reintente por su cuenta:

  ```text
  The user declined to run volume.delete (Delete a volume) when asked to confirm it.
  Nothing was done. Do not retry it unless the user asks again.
  ```

- La pregunta muestra lo que se va a enviar: todos los argumentos, primero el que una regla de la tabla anterior encontró destructivo (como `name=null` cuando se pasó como nulo, cosa que no ocurre con otros argumentos pasados como nulo), después los obligatorios y después el entorno (marcado `(default)` cuando la llamada depende de él), seis como máximo con `+N more` para el resto. Los objetos enumeran sus campos, cuatro como máximo con `+N more`, pero siempre todas las claves que juzgó una de esas reglas, en primer lugar (`body={trivyServerToken=(hidden), autoUpdate="true", ...}`), y las listas, su longitud (`resourceIds=[3 items]`).
- Los valores se muestran de forma que no puedan reescribir la pregunta: cada cadena se pliega en una sola línea, se le quitan las secuencias de terminal y los caracteres de control y bidireccionales, se recorta a 80 caracteres y se pone entre comillas, con cualquier carácter invisible que quede escapado. El contenido de ficheros (`composeContent`, `envContent`…), el `value` de una variable global y las cadenas de más de 200 bytes se muestran como su tamaño (`envContent=(124 bytes)`).
- Una URL se muestra sin sus credenciales de acceso: `https://user:password@git.example.com/app.git` se lee `https://git.example.com/app.git`. Cuando el servidor no puede saber dónde terminan, porque hay una `@` después de una `/`, `?` o `#`, muestra `https://(hidden)`, para que la pregunta nunca nombre un host que no es el de la URL. La URL de un webhook (`webhookUrl`), cuya ruta o consulta es la credencial, muestra solo su esquema y su host: `https://chat.example.com/(hidden)`.
- El valor de un argumento cuyo nombre sugiere una credencial (que contiene key, token, secret, password, recovery, credential o passphrase, como `recoveryKey` o `stepUpToken`) se muestra como `(hidden)`, igual que el de unos pocos que llevan una con otro nombre: el `data` de un secreto, los códigos de inicio de sesión y lo que lleva un inicio de sesión del navegador (`refresh`, `secureRefresh`, `state`, `oidcState`). Las variables de entorno, los argumentos de construcción (`buildArgs`) y las cabeceras de petición (`customHeaders`) muestran sus nombres o cuántos son, nunca sus valores. Los booleanos se muestran siempre (`rotateManagerToken=true` dice qué ocurre, no es un secreto), y los nombres que terminan en `Id` o `Name` (`secretId`) identifican algo y se muestran.
- `confirm: true` sigue saltándose la pregunta: al modelo se le indicó que preguntara al usuario antes de ponerlo.
- Si el cliente no responde en 5 minutos, o la petición de elicitación falla, el servidor vuelve al rechazo de abajo con una nota que explica el motivo, y no se ejecuta nada.
- Con el protocolo 2026-07-28 y posteriores, en los que un servidor no puede enviar peticiones propias mientras atiende una llamada, la pregunta viaja en el resultado de la llamada como petición de entrada (peticiones de varios intercambios) y el cliente repite la llamada con la respuesta. La respuesta queda ligada a la acción y a sus argumentos: no aprueba una llamada distinta. La liga un valor calculado con una clave, así que quien vea solo el resultado no puede usarlo para probar valores de un argumento oculto. Cuando el servidor actúa con una clave de API generada por Arcane, la clave de ese valor sale de ella y de la URL de Arcane, y cualquier réplica que tenga las mismas acepta la respuesta. Con un inicio de sesión (`ARCANE_USERNAME`, `ARCANE_PASSWORD`) o una clave estática elegida por un administrador (`ADMIN_STATIC_API_KEY`), que podrían ser tan débiles como para adivinarse a partir del valor, su clave es aleatoria y pertenece al proceso del servidor en marcha: otra réplica, o el mismo servidor tras un reinicio, rechaza la respuesta y no ejecuta nada. Cuenta la versión que habla la sesión, no la que pide el cliente: el saludo `initialize` nunca acuerda 2026-07-28, así que un cliente cuyo `initialize` la pide habla 2025-11-25 y recibe la pregunta por elicitation/create, dentro del plazo de arriba, aunque sus llamadas declaren después 2026-07-28 en su `_meta` (por HTTP el SDK rechaza esa llamada). Así, ninguna llamada espera una confirmación más de ese plazo, en ningún transporte: el servidor o devuelve la pregunta en el resultado o la hace él mismo dentro del plazo. Una pregunta devuelta en el resultado no tiene plazo propio: el servidor no la espera, y un reintento que lleve una aceptación ejecuta la acción cuando llegue.
- `ARCANE_MCP_ELICITATION=off` desactiva la pregunta; todos los clientes reciben entonces el rechazo.

### Clientes sin elicitación

Sin esa capacidad (o con la elicitación desactivada), el servidor responde:

```text
container.delete is destructive (Delete container). Nothing was done.
Repeat the call with confirm: true once the user has approved it.
```

El modelo pregunta entonces al usuario en la conversación y repite la llamada con `confirm: true`.

### Notas que acompañan a una confirmación

Cuando una llamada hace más de lo que muestran sus argumentos, su acción lleva una nota que se añade, palabra por palabra e igual en todas las superficies, a la pregunta de confirmación, a la negativa anterior y a la vista previa del modo seguro (como `confirmNote`). Solo aparece en las llamadas que necesitan aprobación, y solo cuando se cumple su condición. La nota está en inglés, como el resto de mensajes del servidor:

| Acción | Se muestra cuando | Nota |
| --- | --- | --- |
| `updater.run` | `dryRun` y `automatic` faltan o son `false` | La ejecución también recrea los contenedores que tienen una actualización pendiente pero están fuera de las actualizaciones automáticas: los que llevan la etiqueta `com.getarcaneapp.arcane.updater=false`, los del ajuste `autoUpdateExcludedContainers` y, cuando el ajuste `autoUpdateMode` es include, los no incluidos. Vale con o sin `resourceIds`. Pasa `automatic=true` para dejarlos en paz. |
| `updater.container_update` | siempre | El contenedor se actualiza aunque esté fuera de las actualizaciones automáticas: por la etiqueta `com.getarcaneapp.arcane.updater=false`, por el ajuste `autoUpdateExcludedContainers` o, cuando el ajuste `autoUpdateMode` es include, porque no está incluido. |
| `system.upgrade_job_start` | siempre | Se actualiza Arcane en cada entorno que lista `environmentIds`, y si lista 0 el propio gestor el último, que se reinicia. Después, cada ID de la lista, como en `environmentIds: "259558cc", "0".` |
| `plugin.install` | siempre | El plugin es código nativo de un tercero. Instalarlo lo ejecuta dentro del contenedor de Arcane del gestor y de cada agente habilitado, con los derechos de ese proceso: los permisos limitan solo sus llamadas a la API de Arcane. Apruébalo solo si confías en el plugin y en su autor. El código procede del registro de `registryUrl` cuando la llamada lleva `registryUrl` y `sha256`, y si no, de un paquete que ya está en el gestor. Cualquiera que llegue a Arcane puede abrir las rutas de `publicRoutes` sin iniciar sesión, y una ruta que termina en `/` abre todo lo que hay debajo (`/` sola abre el plugin entero). Con un plugin que ya está activado, una llamada sin `sha256` ignora los permisos y rutas que se listan aquí y aplica los del fichero de ajustes de plugins de Arcane. Después, esos dos argumentos y cada permiso, permiso en segundo plano y ruta pública que concede la llamada. |
| `user.ldap_sync` | siempre | Los usuarios de Arcane que vinieron de LDAP y ya no están en el directorio se borran, o se desactivan si el ajuste `ldapSoftDeleteUsers` está activo. |

Las ejecuciones manuales del actualizador de Arcane ignoran esas renuncias (desde la v2.17.1, y sigue así en v3: solo `automatic=true` las respeta); la nota evita que una aprobación abarque sin aviso contenedores que el usuario había excluido. Un trabajo de actualización reinicia el gestor si lista 0, y su nota nombra cada entorno que actualiza, para que el usuario apruebe los ID y no un recuento. Una sincronización LDAP llega más lejos de lo que muestran sus argumentos, así que su nota dice hasta dónde.

Una nota repite además los argumentos que deciden qué se aprueba, cuando la llamada los da, porque la pregunta nombra seis argumentos como máximo y corta los largos: `registryUrl` y `sha256` de `plugin.install`, `pluginId` y `method` de `plugin.call`, `jobId` de `job.run` y `job.run_lifecycle`, `image` de `container.edit`, `url` de `git_repository.update` y `registry.update`, `mode`, `repositoryId` y `branch` de `gitops.create`, `prune` de `swarm_stack.deploy`, `removeOverride` de `project.update`, `selectAll` de `backup.restore` y `volume_backup.restore`, e `id`, `enabled`, `allEnvironments`, `injectIntoContainers` y `environmentIds` de `variable.provider_update`. Ahí un valor, o cada elemento de una lista, se muestra hasta los 300 caracteres, suficientes para cualquier nombre de host, y la nota dice si se ha omitido algo. Una URL pierde sus credenciales de acceso, pero conserva el host que usaría una conexión. Cuando una `@` después del host deja dudas, la parte de la URL que podría contener credenciales se muestra como `(hidden)`. Una letra que no es ASCII, que puede parecerse a otra, se muestra como su código (`\u043e`).

## Valores ocultos y marcas copiadas

`container.get` oculta los valores de las variables que Arcane marca como secretas (`secretEnvKeys`) salvo que la llamada pase `includeSecretValues: true`, y los recursos de datos ocultan más que eso. En lugar de un valor oculto, el servidor escribe un texto propio que dice dónde leerlo: `(hidden: container.get with includeSecretValues true shows it)` o `[redacted: use <action>]`. [Lo que ocultan las llamadas a herramientas](/arcane-mcp/es/operations/security/#lo-que-ocultan-las-llamadas-a-herramientas) dice qué se oculta y qué no.

Un asistente que copia una respuesta así en una escritura guardaría ese texto encima del valor real. Por eso una llamada a una acción que cambia algo se rechaza cuando alguno de sus argumentos contiene uno de esos textos, a cualquier profundidad, entero o cortado tras sus primeras palabras. No se envía nada a Arcane, no se pide confirmación al usuario, el modo seguro no muestra ninguna vista previa y el motivo de auditoría es `invalid_args`. El rechazo nombra el argumento, no su valor:

```text
invalid params for container.edit: environment holds a marker this server writes in place of a value it hides, not the value itself. Nothing was done. Send the real value: container.get with includeSecretValues true returns those hidden in config.env, container.edit_config returns a container's whole environment, and any other marker names the action that returns the value.
```

- `container.edit` conserva las variables cuando se omite `environment`. Para cambiar una, parte de la lista que devuelve `container.edit_config`, que tiene los valores reales.
- Un archivo que contiene de verdad uno de esos textos, como la documentación de arcane-mcp, también se rechaza cuando se envía como texto. El contenido de un archivo enviado como `contentBase64` no se examina, así que pasa.
- La comprobación solo conoce los textos de este servidor. No puede ver que falta una variable en la lista ni que el asistente escribió una máscara propia (`***`).
- Las lecturas no se comprueban, porque no escriben nada.

## Modo de solo lectura

`ARCANE_MCP_READ_ONLY=true` (o `--read-only`) elimina del catálogo todas las acciones que modifican antes de construir ninguna superficie. El asistente no las ve: no aparecen en los resultados de `arcane_find_action`, en los enums de las meta-herramientas, en la lista de herramientas individuales ni en `arcane://tools`. Si el modelo nombra una de todos modos, en la superficie dynamic (`arcane_execute_action`) o en la meta (`arcane_image` con la acción `prune`), se le explica por qué no está disponible (en la superficie individual la herramienta sencillamente no existe, así que el cliente recibe su error de herramienta desconocida y no se escribe ningún registro de auditoría):

```text
action "image.prune" is not available: the server runs in read-only mode (ARCANE_MCP_READ_ONLY)
```

Úsalo para asistentes que deban observar y diagnosticar, nunca cambiar. Combínalo con una clave de API de un usuario cuyo rol tampoco pueda escribir, para que el límite se mantenga incluso fuera de este servidor.

## Modo seguro

`ARCANE_MCP_SAFE_MODE=true` (o `--safe-mode`) mantiene visibles las acciones que modifican, pero no las envía. Una llamada que modifica, tras la validación y la confirmación, recibe como respuesta una vista previa de lo que se habría enviado. La vista previa es un **resultado de error** (`isError: true`) sin contenido estructurado, en todas las superficies: la acción no se ejecutó, así que no produjo nada del valor que describe su [esquema de salida](/arcane-mcp/es/reference/output-schemas/), y un cliente no debe tomar la vista previa por el resultado de la acción. La herramienta conserva su esquema de salida. gitlab-mcp-server responde así la vista previa en sus herramientas individuales, y como éxito en sus herramientas meta y dynamic, cuyo esquema de despacho es abierto; arcane-mcp la responde como error en todas, para que una vista previa se lea igual en cualquier superficie.

El texto presenta la vista previa para el modelo y para las personas: un encabezado «Safe mode preview», una línea en negrita **NOT EXECUTED**, la línea de la petición, la consulta, si la llamada es destructiva y su [nota de confirmación](#notas-que-acompañan-a-una-confirmación) si la tiene, y después los parámetros y el cuerpo como bloques JSON:

```markdown
## Safe mode preview: Run container lifecycle action (container.lifecycle)

**NOT EXECUTED.** Safe mode is on (ARCANE_MCP_SAFE_MODE or --safe-mode): this mutating action was not sent to Arcane. Nothing changed.

- **Request**: `POST /api/agents/0/containers/web-1`
- **Query**: `action=restart`
- **Destructive**: no
```

Se incluyen los cuerpos JSON (hasta 2.000 caracteres) y las cadenas de consulta, con los valores que parecen credenciales (contraseñas, claves, tokens, el `data` de un secreto) mostrados como `(hidden)`, el contenido de ficheros y un Dockerfile en línea como su tamaño, la URL de un webhook como su host y las demás URL sin sus credenciales de acceso, igual que en la pregunta de confirmación. Las variables de entorno, los argumentos de construcción y las cabeceras de petición conservan el nombre y pierden el valor (`DB_PASSWORD=(hidden)`), y las instrucciones de Dockerfile de `container.commit` (`changes`) se ocultan enteras. Un objeto enviado como texto JSON se trata igual. El servidor encuentra estos valores por el nombre del argumento y por la forma de una URL, así que cualquier otro texto se muestra tal como se envió. Un secreto aparece en la vista previa cuando está escrito:

- dentro de un comando (`--token=...`);
- en una etiqueta con un nombre corriente, como la lista de usuarios de la autenticación básica de un proxy;
- en una opción de un driver de volumen, de secreto o de red, como el `password=` que `volume.create` recibe en `options` para montar un recurso CIFS;
- en una opción de caché de `image.build` (`cacheTo`, `cacheFrom`), como el `secret_access_key=` de una caché en S3;
- en la ruta o en la consulta de una URL que no es la de un webhook.

Las acciones de lectura se ejecutan con normalidad. El modo seguro nunca pregunta al usuario mediante elicitación: una llamada destructiva sin `confirm: true` se rechaza exactamente igual que en un cliente sin elicitación, y con `confirm: true` se previsualiza. El modo seguro sirve para probar peticiones contra un Arcane de producción y para revisar qué haría un asistente antes de darle permiso de escritura.

## Exclusiones

`ARCANE_MCP_EXCLUDE_TOOLS` (o `--exclude-tools`) retira las acciones que elijas, como una lista separada por comas de cualquiera de estas entradas:

| Entrada | Retira |
| --- | --- |
| `image.prune` | una acción, por su ID canónico |
| `arcane_image_prune` | una acción, por su nombre de herramienta individual |
| `swarm_node` | un dominio entero |
| `arcane_swarm_node` | un dominio entero, por su nombre de meta-herramienta |

```bash
ARCANE_MCP_EXCLUDE_TOOLS=user,role,api_key,settings,volume.delete
```

Las acciones excluidas desaparecen de todas las superficies y de `arcane://tools`, igual que en el modo de solo lectura, y una llamada que nombre alguna en la superficie dynamic o meta recibe `excluded by the server configuration (ARCANE_MCP_EXCLUDE_TOOLS)`.

## Credenciales y permisos del propio Arcane

Todo lo anterior reduce lo que ofrece el servidor. El límite exterior es siempre la credencial de Arcane: el servidor actúa como el usuario propietario de la clave de API, y Arcane aplica los roles de ese usuario en cada petición. Cada acción dice lo que necesita en Arcane (un permiso y dónde debe concederse, un administrador global, cualquier usuario autenticado o nada; consulta [Lo que una acción necesita en Arcane](/arcane-mcp/es/tool-surfaces/#lo-que-una-acción-necesita-en-arcane)), y un 403 vuelve con una pista que nombra el permiso que necesita la acción, los roles predefinidos que lo tienen y cómo lo concede un administrador. Da al asistente una clave de un usuario con el rol mínimo que necesite: la referencia de herramientas recoge el permiso de cada acción.

La credencial solo viaja donde Arcane la necesita. Las rutas públicas (inicio de sesión, renovación del token, inicios de sesión con OIDC y passkey, versión, estado, imágenes de la aplicación y avatares) se llaman sin ella, porque Arcane no autentica a nadie en ellas; `settings.public` la conserva, porque Arcane comprueba quién llama antes de reenviar a un entorno remoto. `environment.pair` y `notification.dispatch` envían solo la clave del entorno indicada en su parámetro `apiKey`, nunca la del servidor, y `environment.enroll` envía solo el token de inscripción (y, cuando un agente se vuelve a inscribir, su token de agente) indicado en sus parámetros.

## Claves de API por cliente en modo HTTP

En modo Streamable HTTP un único servidor puede atender a varias personas, cada una actuando como sí misma:

- Un cliente puede enviar su propia clave de Arcane en la cabecera **`X-Arcane-API-Key`**. El servidor crea entonces un cliente de Arcane aparte para esa clave (uno por clave distinta, reutilizado entre peticiones), y todas las acciones se ejecutan con los permisos de esa clave.
- Una clave por cliente nunca se mezcla con la sesión del operador: cuando un cliente aporta su propia clave, el `ARCANE_USERNAME`/`ARCANE_PASSWORD` del servidor no se usa para ese cliente.
- Sin la cabecera, el servidor recurre a `ARCANE_API_KEY` (o al usuario y la contraseña configurados). Si no hay ninguno, la petición se rechaza; así, un despliegue sin credencial global solo atiende a clientes que traen la suya.
- **`ARCANE_MCP_HTTP_TOKEN`** protege el propio endpoint: cada petición a `/mcp` debe llevar `Authorization: Bearer <token>`, que se compara en tiempo constante. `/healthz` queda abierto para las sondas.
- **`ARCANE_MCP_HTTP_AUTH=apikey`** sustituye a ambos: el token Bearer es la propia clave de Arcane de quien llama, comprobada contra Arcane antes de atenderla, sin token compartido ni credencial global del servidor a la que recurrir. En los dos modos, una dirección de cliente que falla la autenticación una y otra vez queda rechazada durante un tiempo, y cada clave puede tener un límite de ritmo. Consulta [Autenticación HTTP](/arcane-mcp/es/configuration/#autenticación-http).

El servidor habla HTTP sin cifrar; termina TLS delante de él antes de que el token bearer y las claves de Arcane crucen una red en la que no confíes.

## Plazo por acción

Cada acción se ejecuta dentro de un plazo global, `ARCANE_MCP_ACTION_TIMEOUT` (`30m` por defecto, o `ARCANE_MCP_TIMEOUT` si es mayor; un valor explícito menor que `ARCANE_MCP_TIMEOUT` impide arrancar). Las peticiones normales ya están acotadas por `ARCANE_MCP_TIMEOUT` (`60s`), que sigue vigente dentro del plazo; el plazo cubre lo que aquel no cubre: los flujos de progreso (descarga y construcción de imágenes, up, pull y redespliegue de proyectos), las descargas y las acciones que hacen varias peticiones. Una llamada que se queda sin tiempo se cancela y recibe un error que nombra el plazo; Arcane puede terminar aun así el trabajo que ya había empezado, así que comprueba su estado antes de reintentar.

## Logs y registro de auditoría

Los logs van solo a la salida de error, con el nivel `ARCANE_MCP_LOG_LEVEL` (`info` por defecto). La salida estándar transporta el protocolo stdio y nada más.

Cada llamada a una herramienta deja un registro de auditoría de nivel `info`, en todas las superficies:

```text
level=INFO msg="tool call" surface=meta tool=arcane_volume action=volume.delete outcome=ok confirmed=user duration=412ms
level=INFO msg="tool call" surface=dynamic tool=arcane_execute_action action=container.get outcome=error duration=35ms status=404 key=3f9a1c0b7e21
```

| Campo | Significado |
| --- | --- |
| `surface`, `tool`, `action` | Por dónde llegó la llamada y la acción del catálogo a la que corresponde (en una llamada rechazada como `read_only` o `excluded`, la acción retenida; ausente si el nombre no corresponde a ninguna acción) |
| `outcome` | `ok`, `error` (la acción falló, o la lectura que decide si pide confirmación falló como fallaría la acción, que no se envió), `refused` (no se ejecutó), `declined` (el usuario dijo que no), `previewed` (modo seguro), `pending` (se envió una pregunta de confirmación en el resultado; la llamada repetida deja su propio registro), `panic` (la acción provocó un pánico; la recuperación del servidor responde a la llamada y registra el pánico) |
| `reason` | Por qué se rechazó o declinó una llamada: `invalid_args`, `needs_confirmation`, `elicitation_failed`, `unknown_action`, `read_only` y `excluded` (una acción que retiene el modo de solo lectura o `ARCANE_MCP_EXCLUDE_TOOLS`), `bad_arguments`, `older_arcane` (la instancia ejecuta una versión de Arcane más antigua que la acción), `decline`, `cancel`; o por qué falló: `action_deadline` (`ARCANE_MCP_ACTION_TIMEOUT`), `request_timeout` (el `ARCANE_MCP_TIMEOUT` de una petición), `cancelled` (el cliente la canceló) |
| `detail` | Con `elicitation_failed`, por qué falló la pregunta (el error de elicitación, que puede venir del cliente) |
| `destructive` | Solo en una acción cuya confirmación depende de sus argumentos (consulta [Cuando depende de los argumentos](#cuando-depende-de-los-argumentos)): si esta llamada contó como destructiva, también cuando el servidor [no pudo saberlo](#cuando-depende-de-lo-que-responde-arcane). Ausente cuando nada juzgó la llamada: un rechazo anterior, una lectura que falló como fallaría la acción, y un `stop` o `restart` de `container.lifecycle` enviado con `confirm: true` fuera del modo seguro |
| `confirmed` | Cómo se aprobó una acción destructiva que se ejecutó (también si falló o provocó un pánico): `flag` (`confirm: true`) o `user` (elicitación); ausente en las vistas previas. Un `stop` o `restart` de `container.lifecycle` enviado con `confirm: true` registra `flag` sea cual sea el contenedor |
| `duration`, `status` | Tiempo empleado, incluida la espera al usuario; el estado HTTP de Arcane cuando respondió con un error |
| `key` | En modo HTTP, una huella de la clave de API de Arcane con la que se ejecutó la llamada (los 12 primeros dígitos hexadecimales de su HMAC-SHA-256 con una clave generada al arrancar el proceso, así que el log no permite confirmar una clave adivinada y una huella solo coincide dentro de un mismo proceso), nunca la clave |

Los valores de los argumentos no se registran nunca. `ARCANE_MCP_AUDIT_LOG_ARG_NAMES=on` añade los nombres de los argumentos pasados (`args=containerId,force`); `ARCANE_MCP_AUDIT_LOG=off` desactiva los registros, igual que un `ARCANE_MCP_LOG_LEVEL` por encima de `info`.
