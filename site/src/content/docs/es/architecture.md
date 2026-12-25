---
title: Arquitectura
description: Cómo está construido arcane-mcp —un catálogo generado a partir del documento OpenAPI del propio Arcane, tres superficies proyectadas desde él, un único despachador y los manejadores de las rutas que quedan fuera de la especificación.
---

arcane-mcp sigue el diseño basado en catálogo de [gitlab-mcp-server](https://github.com/jmrplens/gitlab-mcp-server), adaptado a una API que publica un contrato legible por máquina.

## Un catálogo, tres superficies

Cada capacidad de Arcane se declara una sola vez, como un `toolutil.ActionSpec` con un ID canónico `dominio.acción` (`container.lifecycle`, `swarm_service.scale`). Las superficies son proyecciones de ese catálogo, nunca registros paralelos, así que no pueden divergir:

| Superficie | Paquete | Herramientas | Forma de llamada |
| --- | --- | --- | --- |
| dynamic (predeterminada) | `internal/tools/dynamic` | `arcane_find_action`, `arcane_execute_action` | `{"action":"container.lifecycle","params":{...},"confirm":false}` |
| meta | `internal/tools/meta` | `arcane_<dominio>` | `{"action":"lifecycle","params":{"action":"restart",...},"confirm":false}` |
| individual | `internal/tools/individual` | `arcane_<dominio>_<acción>` | `{...parámetros, "confirm":false}` |

Las tres llaman a `toolutil.Dispatch`, que aplica las mismas reglas en el mismo orden: valida los argumentos contra el esquema de entrada de la acción; ante una acción destructiva sin `confirm: true`, pregunta al usuario mediante elicitación MCP si el cliente lo admite y el modo seguro está desactivado y, si no, la rechaza; responde con una vista previa en modo seguro (un resultado de error); ejecuta dentro del plazo por acción (`ARCANE_MCP_ACTION_TIMEOUT`), presenta el resultado y hace que encaje con el [esquema de salida](/arcane-mcp/es/reference/output-schemas/) que declara la herramienta; escribe un registro de auditoría. Los errores se devuelven como resultados de herramienta con `isError` y un siguiente paso, nunca como errores de protocolo.

`internal/wiring` construye el servidor para la superficie configurada; `internal/tools/manifest` añade los recursos `arcane://tools` y `arcane://tools/{id}`, `internal/resources` los recursos con el estado de Docker y las guías de trabajo ([Recursos](/arcane-mcp/es/reference/resources/)), `internal/prompts` los prompts de flujo de trabajo ([Prompts](/arcane-mcp/es/reference/prompts/)), e `internal/completions` las sugerencias para sus argumentos y para las variables de las plantillas de recurso, sacadas de las acciones de listado del catálogo con el mismo cliente y guardadas en caché unos segundos ([Autocompletado](/arcane-mcp/es/reference/completions/)). El modo de solo lectura y las exclusiones se aplican una sola vez, cuando `actioncatalog.Build` filtra el catálogo, de modo que ninguna superficie tiene que acordarse de ellos.

```text
api/arcane.openapi.json ─┐
api/extra-routes.yaml ───┼─► cmd/gen_actions ─► internal/tools/<dominio>/zz_generated_actions.go
api/actions.yaml ────────┘                       + capa escrita a mano (actions.go)
                                                        │
                                          internal/tools.BuildCatalog
                                                        │
                        ┌───────────────────────────────┼───────────────────────────────┐
                    dynamic                            meta                         individual
         find / execute (2 herramientas)   una herramienta por dominio     una herramienta por acción
```

## De dónde sale el catálogo

```text
api/arcane.openapi.json      el documento OpenAPI del propio Arcane (generado por Huma), incorporado al repositorio
api/actions.yaml             operationId → dominio.acción, más correcciones de seguridad
api/extra-routes.yaml        rutas que Arcane sirve fuera de OpenAPI (sacadas de su código)
api/coverage-allowlist.yaml  rutas y operaciones que no se exponen a propósito, con el motivo
api/permissions.yaml         el acceso que cada acción necesita en Arcane, generado a partir de su código
api/permission-notes.yaml    lo que los manejadores de Arcane comprueban además de su ruta, revisado a mano
        │
        ▼  go run ./cmd/gen_actions
internal/tools/<paquete>/zz_generated_actions.go   constantes de ID + declaraciones
internal/tools/<paquete>/actions.go                capa propia, escrita a mano
internal/tools/zz_generated_domains.go             la lista de dominios
internal/tools/zz_generated_access.go              los dos ficheros de permisos como tabla Go (cmd/gen_permissions)
        │
        ▼  internal/tools.BuildCatalog
actioncatalog.Catalog  (validado, filtrado por solo lectura / exclusiones)
```

- **La API REST de Arcane se declara con Huma**, así que el documento OpenAPI que sirve se genera a partir del mismo código que enruta las peticiones. Está incorporado en `api/`, y de él se deriva el esquema de entrada de cada acción.
- **Las declaraciones generadas** contienen el ID, el operationId, la ruta, el resumen y la descripción de Arcane, y la clasificación como modificadora, destructiva o idempotente. `api/actions.yaml` da nombre a cada operación y corrige la clasificación cuando un verbo engaña.
- **Los esquemas de entrada no se escriben a mano**: `internal/openapi` deriva el de cada acción a partir de la operación al construir el catálogo. Los parámetros de ruta, consulta, cabecera y cookie y las propiedades del cuerpo JSON se convierten en un único objeto plano; los componentes referenciados se copian bajo `$defs`. El parámetro de ruta `{id}` de `/agents/{id}/...` (Arcane v3 sirve ahí cada entorno) pasa a ser un `environmentId` opcional que toma por defecto `ARCANE_ENVIRONMENT_ID`; en las rutas del propio entorno (`/agents/{id}`: consultar, actualizar, borrar) sigue siendo obligatorio, para que un borrado nunca caiga en el valor por defecto.
- **Las rutas fuera del documento OpenAPI** —WebSockets, pprof, el disparador de webhooks, el intercambio de tokens federados— se enumeraron a partir del código de Arcane y se declaran en `api/extra-routes.yaml`, cada una con todos los parámetros que Arcane lee en ella (una entrada de la acción, un valor fijo o una omisión con su motivo), a los que un test ciñe las acciones. Las que no se exponen (el protocolo de los agentes, el relé de telemetría del navegador, ayudas que solo existen para pruebas, las direcciones web que sirve el propio plugin, las rutas del propio documento OpenAPI) figuran con su motivo en `api/coverage-allowlist.yaml`, que también puede nombrar una operación OpenAPI por su operationId: la gemela HEAD de la comprobación de salud, dos gemelas de pprof y el protocolo SCIM, que solo abre el token de un proveedor de identidad. Una entrada que no nombra ni una ruta ni una operación hace fallar la auditoría.
- **Las capas escritas a mano** (`actions.go` en cada paquete de dominio) añaden lo que una especificación no puede saber: notas de uso que distinguen acciones vecinas (`project.lifecycle` frente a `project.destroy`), alias (`docker ps`), acciones relacionadas y manejadores para las acciones con comportamiento propio. Aplicar una capa falla ante un ID que ya no existe, así que un cambio de nombre en Arcane no puede dejar atrás un ajuste obsoleto.

- **El acceso que necesita cada acción** se lee del propio código de Arcane, allí donde registra la ruta de la acción: un permiso (o varios, cada uno concedido de forma global o por entorno, con los roles predefinidos que lo tienen), un administrador global, un usuario con sesión o ninguna autenticación; y qué credenciales pueden tener éxito con ella (una clave de API de usuario, un token de acceso de entorno, una sesión iniciada: las acciones de passkeys, por ejemplo, solo aceptan una sesión, y un token de acceso de entorno, al que Arcane solo da los permisos de entorno de su propio entorno, no figura donde hace falta un administrador, un permiso global o una concesión global). Un permiso de entorno en una ruta cuya ruta no nombra ningún entorno necesita una concesión global, y los datos lo indican. `cmd/gen_permissions` lo escribe en `api/permissions.yaml` y, para lo que un manejador comprueba además de su ruta (los permisos que puede llevar una clave de API, el destino de un webhook...), `api/permission-notes.yaml` guarda una nota revisada a mano. Cuando el valor de un argumento elige el permiso que comprueba Arcane (las operaciones de ciclo de vida fusionadas, el `action` de `container.lifecycle`), la entrada enumera el permiso de cada valor. Con una copia del código, el análisis del código de Arcane se contrasta ruta a ruta con la exportación `arcane permissions` del propio Arcane sobre esa misma copia, y cada permiso condicional que declara Arcane (una sincronización GitOps en modo copia de seguridad necesita `gitops:backup`) debe nombrarlo una nota. Una comprobación que hace un manejador además de su ruta se asocia a su nota por fichero y línea: una comprobación nueva o desplazada falla hasta que se revisa, pero un permiso cambiado en el sitio, en una línea ya citada, no se detecta, así que una sincronización de versión revisa también los cambios en las líneas citadas. Una función auxiliar de comprobación que Arcane pasa como valor (como `ImageService.CheckImageAccess`) se sigue hasta una variable local, un campo de estructura o un argumento de llamada no variádico de su firma, donde una llamada que elige el permiso es una comprobación que revisar; cada estructura, función, método y campo hasta el que se sigue debe estar declarado en el backend fuera de `pkg/authz`. En cualquier otro sitio (devuelta, en un mapa, un slice o un canal, en una variable de paquete, tras un parámetro variádico o de otro tipo como `any`, en `pkg/authz` o en un módulo junto al backend) el análisis la rechaza, y rechaza una función o un método de `pkg/authz` o de un módulo junto al backend que recibe la firma de una función auxiliar cuando se usa como valor, una comprobación como `PermissionSet.Allows` usada fuera de una llamada y la importación con punto de un paquete del backend. El análisis no tiene tipos, así que algunas formas aún se le escapan: un método cuyo nombre comparte otro método no es una función auxiliar (una comprobación que hace él mismo se cita, pero no una función auxiliar a la que pasa su permiso, como en `requireBackupAccess` de las copias de seguridad de volúmenes de Arcane v3.2.0, ni quienes lo llaman), un método de comprobación cuyo nombre es también el de un campo de estructura (`IsGlobalAdmin`) usado como valor, una función de un paquete ajeno al código de Arcane que recibe la firma de una función auxiliar, guardada en un campo o un parámetro que le pasa una, y quienes llaman a una función literal que pasa su propio parámetro a una comprobación (la comprobación dentro de la literal sí se cita). Una llamada a través de cualquier campo o valor con la firma de una función auxiliar se lee como esa función, lo que puede añadir comprobaciones que revisar. El servidor lee ambos a través de una tabla Go generada y los asocia a cada acción; construir el catálogo falla ante una acción sin entrada. Todas las superficies lo sirven con la acción, con una sola redacción para todas (`toolutil.Access`): lo llevan la descripción individual, la línea de la descripción meta, cada coincidencia de `arcane_find_action` y `arcane://tools`; `arcane://tools/{id}` como datos; la referencia de herramientas, en sus líneas de acceso; y la respuesta a un 403 nombra el permiso, dónde debe concederse y cómo lo concede un administrador. Consulta [Lo que una acción necesita en Arcane](/arcane-mcp/es/tool-surfaces/#lo-que-una-acción-necesita-en-arcane).

## Ejecución

La mayoría de las acciones pasan por el ejecutor genérico `toolutil.ExecuteREST`: los argumentos se vuelven a asociar a la plantilla de ruta, la cadena de consulta, las cabeceras, las cookies y el cuerpo (JSON, multipart con objetos de fichero o un octet-stream en bruto) mediante las asociaciones con las que se construyó el esquema. Después, `toolutil.ReadResponse` da forma a la respuesta:

| Arcane responde | La acción devuelve |
| --- | --- |
| JSON `{success, data, pagination}` | `data` como contenido estructurado (las listas bajo `items`), con `pagination` al lado |
| progreso `application/x-json-stream` (pull, build, up, redeploy) | se consume hasta el final; estado, ID de actividad, errores y últimas líneas de progreso |
| una descarga de texto (logs, YAML, PEM) | el texto, limitado por `ARCANE_MCP_MAX_DOWNLOAD_BYTES` |
| una descarga binaria (tarballs, copias de seguridad, perfiles) | metadatos más un recurso blob incrustado |

Los manejadores escritos a mano (`internal/tools/livestream` y las capas de cada dominio) cubren las rutas que quedan fuera de OpenAPI: logs y estadísticas por WebSocket, el terminal de contenedores tras `container.exec`, el canal SSE, los flujos de diagnóstico, pprof, el disparador anónimo de webhooks y el intercambio de tokens federados RFC 8693. [Flujos y ficheros](/arcane-mcp/es/streams-and-files/) describe qué devuelve cada uno.

## Autenticación

`internal/arcane.Client` envía `X-API-Key` cuando hay una clave de API configurada. Con `ARCANE_USERNAME`/`ARCANE_PASSWORD` inicia sesión, guarda los tokens de acceso y de renovación y, ante un 401, renueva (o vuelve a iniciar sesión) y repite la petición una vez. Las operaciones cuya seguridad OpenAPI solo admite una sesión Bearer (passkeys, MFA) usan la sesión aunque haya una clave de API configurada.

En modo HTTP el servidor mantiene un servidor MCP por cada clave de Arcane distinta (la `X-Arcane-API-Key` del cliente o la del propio servidor), todos compartiendo un único catálogo construido.

## Comprobaciones de paridad

| Comprobación | Qué demuestra |
| --- | --- |
| `go run ./cmd/gen_actions -check` | Las declaraciones generadas coinciden con la especificación incorporada y con los ficheros de inventario |
| `go run ./cmd/audit_1to1` | Cada operación OpenAPI y cada ruta adicional corresponde a una acción del catálogo (o a la lista de excepciones), y cada acción cubre una ruta |
| tests de `internal/wiring` | Cada acción está registrada en las superficies meta e individual y la resuelve el execute dinámico; la misma llamada da el mismo resultado en las tres |
| `test/e2e` | Los escenarios se ejecutan contra instancias reales de Arcane, cada uno como un subtest por superficie |
| `go run ./cmd/gen_tool_reference -check` | La [referencia de herramientas](/arcane-mcp/es/reference/tools/) de este sitio coincide con el catálogo |
| `go run ./cmd/gen_site_stats -check` | Las cifras que muestra este sitio se cuentan a partir del catálogo, de un servidor en cada superficie y del registro de cobertura e2e; las páginas las nombran y la compilación las escribe |
| `make check-permissions` | Una entrada por acción en `api/permissions.yaml`, coherente con sus rutas, con el vocabulario de permisos de Arcane, con el documento OpenAPI y con las rutas adicionales; las notas se pueden servir; la tabla Go es la de los dos ficheros |
| `make audit-routes` (necesita el código de Arcane) | Cada ruta que registra el código de Arcane está en el documento OpenAPI incorporado o en `api/extra-routes.yaml`, con el mismo método y la misma ruta, y cada una de ellas sigue registrada |
| `make check-permissions-source` (necesita el código de Arcane) | `api/permissions.yaml` es lo que registra el código, y cada sitio donde un manejador comprueba un permiso por su cuenta tiene respuesta en `api/permission-notes.yaml` |
| `go run ./cmd/audit_discovery -check` | La ayuda escrita a mano (descripciones de parámetros a cualquier profundidad, llamadas de ejemplo, una decisión sobre los siguientes pasos) nunca retrocede: cada elemento pendiente figura en `docs/discovery-baseline/<dominio>.json`, un fichero por dominio, que solo puede reducirse. Al construir el catálogo se rechaza la ayuda que incumple sus reglas: un ejemplo que su esquema no acepta o que es un marcador de posición, una descripción demasiado corta, que repite el nombre del parámetro o que, para un ID, no nombra la acción que lo produce |

Las dos comprobaciones que necesitan el código de Arcane leen una copia indicada en `ARCANE_SRC` o clonan Arcane en la versión incorporada dentro de la caché del usuario. Se ejecutan en cada sincronización con una versión nueva y una vez por semana en el flujo `upstream-drift.yml`, en la versión incorporada (donde deben pasar) y en la rama main de Arcane, donde un fallo enumera lo que cambiará la próxima versión: rutas nuevas, movidas o eliminadas, y registros que hay que enseñar a leer al analizador del código. El analizador solo lee las formas que sabe resolver y rechaza las demás: desde la rama main de Arcane de diciembre de 2026 sigue también una operación construida por una función literal que guarda una variable local (las operaciones SCIM), con los parámetros de la función ligados a los argumentos de la llamada, y un registro repetido sobre un slice de valores simples, como una lista de métodos, donde la variable del bucle vale cada elemento solo allí donde las reglas de ámbito de Go la hacen esa variable, y en ningún sitio si el cuerpo del bucle puede cambiarla. Se rechazan una función literal asignada más de una vez, variádica, que retorna en más de un sitio o que comparte una variable local con su función, la llamada a un valor de función que guarda un parámetro y una operación cuyo `Hidden` no sabe calcular.

## Actualizar a una nueva versión de Arcane

```bash
ARCANE_URL=http://<nuevo arcane> make update-spec   # descarga el nuevo documento OpenAPI
make generate                                        # se niega hasta que cada operación nueva tenga nombre en api/actions.yaml
make audit-1to1                                      # todas las rutas cubiertas
make audit-routes ARCANE_SRC=<copia>                 # la especificación y las rutas adicionales frente al código de Arcane
make gen-permissions ARCANE_SRC=<copia>              # el acceso que necesita cada acción
make gen-tool-reference                              # actualiza la referencia de este sitio
make gen-site-stats                                  # y las cifras que muestra
```

Después, ejecuta la [batería de extremo a extremo](/arcane-mcp/es/testing/) contra un entorno de la nueva versión. Cuando adoptes el registro de CI de esa ejecución (`make e2e-coverage-adopt`), vuelve a ejecutar `make gen-site-stats`, porque el sitio también muestra las cifras del registro.
