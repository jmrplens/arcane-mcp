---
title: Superficies de herramientas
description: Las tres formas en que arcane-mcp presenta su catálogo a un cliente MCP —dynamic, meta e individual—, sus formas de llamada, cómo elegir y los recursos arcane://tools.
---

Cada capacidad de Arcane se declara una sola vez, como una acción del catálogo con un ID canónico `dominio.acción` (`container.lifecycle`, `swarm_service.scale`). La **superficie de herramientas** decide cómo aparece ese catálogo en la lista de herramientas del cliente. Las tres superficies son proyecciones del mismo catálogo, nunca registros paralelos: elijas la que elijas, todas las acciones son alcanzables, aceptan los mismos parámetros, siguen las mismas [reglas de seguridad](/arcane-mcp/es/safety/) y devuelven el mismo resultado.

Se elige con `ARCANE_MCP_TOOL_SURFACE` o `--tool-surface`.

| Superficie | Herramientas | Forma de llamada |
| --- | --- | --- |
| `dynamic` (predeterminada) | 2: `arcane_find_action`, `arcane_execute_action` | `{"action": "container.lifecycle", "params": {...}, "confirm": false}` |
| `meta` | %%tools.meta%%: una por dominio, `arcane_<dominio>` | `{"action": "lifecycle", "params": {...}, "confirm": false}` |
| `individual` | %%actions%%: una por acción, `arcane_<dominio>_<acción>` | `{...parámetros, "confirm": false}` |

Lo que cuestan las definiciones de herramientas de cada superficie en el contexto del modelo: dynamic **4,4 KB (~%%tokens.dynamic%% tokens)**, meta **181 KB (~%%tokens.meta%% tokens)**, individual **3,1 MB (~%%tokens.individual%% tokens)**. Son el nombre, la descripción, el esquema de entrada y el [esquema de salida](/arcane-mcp/es/reference/output-schemas/) de cada herramienta, que es lo que un cliente puede pasar al modelo (los títulos, las anotaciones y los iconos no), tal como los mide `cmd/audit_tokens` sobre el catálogo completo; los tokens son su estimación, a pocos puntos porcentuales de los tokenizadores de GPT. Las cifras de tokens son esa medida, redondeada, en un fichero generado que `make check` compara con el catálogo, y que también falla cuando un tamaño se aleja más de un 15%.

Esas cifras son solo la lista de herramientas. En la superficie predeterminada cada llamada a `arcane_find_action` tiene su propio coste: sus cinco primeras coincidencias llevan el esquema de entrada de la acción y, cuando ocupa como mucho 6 KiB de JSON, su [esquema de salida](/arcane-mcp/es/reference/output-schemas/), tanto en `structuredContent` como en el bloque de texto, que lleva las mismas coincidencias como JSON compacto, como pide MCP a una herramienta que devuelve contenido estructurado, así que el texto cuesta más o menos lo mismo que `structuredContent`. Un esquema de salida mayor no va en línea: la coincidencia lleva en su lugar `outputSchemaUri`, el recurso `arcane://tools/{id}` que lo sirve, y una `outputSchemaNote` que explica por qué. Son 46 de las 549 acciones: las seis de proyecto, cuyos esquemas ocupan unos 30 KB cada uno, `swarm_service.get`, las respuestas de usuario, inicio de sesión y passkeys, las de los proveedores de variables, y las demás de más de 6 KiB. El resultado de la llamada es el mismo en ambos casos. En un conjunto de 30 consultas realistas, el `structuredContent` más grande ocupa unos 61 KB (55 KB sin esquemas de salida, 115 KB con todos en línea); `project compose` ocupa unos 20 KB (17 KB sin ellos, 115 KB con todos en línea) y `list containers` 34 KB (21 KB). La búsqueda lee los nombres de las acciones, títulos, descripciones, notas de uso, alias, etiquetas y nombres de parámetros, nunca un esquema, así que las coincidencias y su orden son los mismos con esquemas de salida, sin ellos o acotados. gitlab-mcp-server pone en línea el esquema de salida de cada coincidencia. arcane-mcp lo acota porque solo los esquemas de proyecto de Arcane multiplicarían el tamaño de un resultado de búsqueda sin ayudar al modelo a elegir ni a llamar la acción. `cmd/audit_tokens` no cuenta este coste por llamada.

## dynamic (predeterminada)

Dos herramientas, sea cual sea el tamaño del catálogo.

**`arcane_find_action`** busca en el catálogo de forma local —no hace ninguna llamada a Arcane— y devuelve las mejores coincidencias con su ID, título, descripción, nota de uso, parámetros obligatorios, si modifican o destruyen algo, lo que Arcane exige a la credencial (`access`, consulta [Lo que una acción necesita en Arcane](#lo-que-una-acción-necesita-en-arcane)), acciones relacionadas y un `schemaUri`. Las cinco primeras incluyen su esquema de entrada completo, su esquema de salida (`outputSchema`, o `outputSchemaUri` cuando pasa de 6 KiB, ver arriba) y una llamada de ejemplo donde la hay; el resto, un resumen de una línea por parámetro. `arcane_execute_action` declara el esquema de salida de despacho que se describe en [Esquemas de salida](/arcane-mcp/es/reference/output-schemas/).

```json
{ "query": "restart container", "limit": 10 }
```

`query` son palabras sencillas, un recurso y un verbo (`list containers`, `pull image`, `swarm service scale`), de 256 caracteres como máximo; `limit` vale 10 por defecto y como mucho 50. El índice de búsqueda está en inglés, como el catálogo.

**`arcane_execute_action`** ejecuta una acción por su ID canónico. Los parámetros de la acción van dentro de `params`; `confirm` se queda en el nivel superior.

```json
{
  "action": "container.lifecycle",
  "params": { "containerId": "web-1", "action": "restart", "environmentId": "0" },
  "confirm": false
}
```

`action` también acepta el nombre que la acción tiene en otra superficie (`arcane_container_lifecycle`, `arcane_container.lifecycle`) o el operationId de Arcane. A un nombre desconocido se responde con los IDs más parecidos; a una acción retirada por el modo de solo lectura o por una exclusión, con el motivo.

## meta

Una herramienta por dominio: `arcane_container`, `arcane_image`, `arcane_project`, `arcane_swarm_service`… La descripción de cada herramienta enumera sus acciones con sus parámetros obligatorios, las marca como `[read-only]` o `[destructive]` y termina cada línea con lo que Arcane exige a la credencial (`[containers:delete]`); su propiedad `action` es un enum con las acciones del dominio, y declara el esquema de salida de despacho (un objeto abierto que documenta `items`, `pagination` y los demás miembros que puede llevar cualquier resultado).

```json
{ "action": "lifecycle", "params": { "containerId": "web-1", "action": "restart" } }
```

enviado a `arcane_container`. `action` también acepta el ID canónico (`container.lifecycle`) siempre que pertenezca al dominio de la herramienta. Cualquier otra clave de primer nivel, como un `environmentId` junto a `params`, se rechaza antes de ejecutar nada: los parámetros de la acción van dentro de `params`. A una acción del dominio retirada por el modo de solo lectura o por una exclusión se responde con el motivo, como en dynamic. Un dominio excluido por completo no tiene meta-herramienta, así que una llamada a ella recibe el error de herramienta desconocida del cliente, como en individual (el modo de solo lectura no deja ningún dominio vacío).

## individual

Una herramienta por acción: `arcane_container_lifecycle`, `arcane_image_pull`, `arcane_project_deploy`… Cada herramienta lleva los esquemas de entrada y de salida completos de su acción, las anotaciones MCP `readOnlyHint`, `destructiveHint` e `idempotentHint` y una descripción que dice lo que Arcane exige a la credencial. Los parámetros van en el nivel superior; las herramientas destructivas añaden un booleano `confirm` a su esquema. Una acción retirada por el modo de solo lectura o por una exclusión no tiene herramienta, así que una llamada a su nombre recibe el error de herramienta desconocida del cliente.

```json
{ "containerId": "web-1", "action": "restart" }
```

## Cómo elegir

| Si… | Usa |
| --- | --- |
| Quieres la lista de herramientas más corta, o el cliente limita su número | `dynamic` |
| El modelo trabaja mejor con una lista fija que puede leer de antemano | `meta` |
| Quieres listas de permitidos o aprobaciones por herramienta en el cliente, o las anotaciones más claras en cada llamada | `individual` |

- **dynamic** cuesta un viaje de ida y vuelta adicional la primera vez que se usa una acción (buscar y luego ejecutar), pero mantiene el contexto pequeño: dos definiciones de herramienta en lugar de cientos.
- **meta** pone unas %%tools.meta%% descripciones en el contexto. El modelo ve de antemano el nombre de cada acción; para el esquema completo lee `arcane://tools/<id>`, y una llamada con parámetros erróneos recibe los aceptados y los obligatorios antes de que nada llegue a Arcane.
- **individual** registra %%actions%% herramientas. Algunos clientes limitan cuántas envían al modelo; compruébalo en el tuyo antes de elegirla. Combínala con [exclusiones](/arcane-mcp/es/safety/#exclusiones) para recortar la lista.

Sea cual sea la superficie, las instrucciones del servidor indican al cliente que las acciones destructivas necesitan `confirm: true` y que `environmentId` toma por defecto el entorno configurado donde la descripción de una acción lo dice (en las demás es un filtro, que solo se envía si se da).

## Los recursos `arcane://tools`

El servidor publica el catálogo que sirve como dos recursos MCP, adaptados a la superficie activa:

- **`arcane://tools`** enumera todas las acciones con su ID, su título, la herramienta que la ejecuta en esta superficie, una línea de llamada lista para adaptar, sus indicadores de modificación y destrucción y lo que Arcane exige a la credencial:

  ```json
  {
    "surface": "meta",
    "count": 549,
    "actions": [
      {
        "id": "container.delete",
        "title": "Delete container",
        "tool": "arcane_container",
        "call": "arcane_container {\"action\":\"delete\",\"params\":{...},\"confirm\":true}",
        "mutating": true,
        "destructive": true,
        "access": "Needs the Arcane permission containers:delete in the environment it acts on."
      }
    ]
  }
  ```

- **`arcane://tools/{id}`** devuelve una acción completa: descripción, nota de uso, ruta de Arcane, operationId, parámetros obligatorios, el esquema de entrada completo, el [esquema de salida](/arcane-mcp/es/reference/output-schemas/), las acciones relacionadas, una llamada de ejemplo y los siguientes pasos donde están escritos, y `requires`, el acceso como datos (consulta más abajo). Para una acción retirada por el modo de solo lectura o por una exclusión, devuelve el motivo.

Los recursos reflejan el catálogo filtrado: con `--read-only` el recuento baja y las acciones que modifican desaparecen de la lista.

El servidor publica también como recursos el estado de Docker (entornos, contenedores, proyectos, imágenes) y guías de trabajo, iguales en todas las superficies: consulta [Recursos](/arcane-mcp/es/reference/resources/).

## Lo que una acción necesita en Arcane

arcane-mcp no tiene permisos propios: Arcane decide, para la credencial que lleva la petición, si una acción puede ejecutarse. Para que el asistente lo sepa antes de llamar, cada acción dice lo que Arcane exige a esa credencial, tal como se lee del propio código de Arcane allí donde registra la ruta de la acción (y, para lo que un manejador comprueba además de su ruta, una nota revisada a mano). Es una de cuatro cosas:

- **un permiso**, o varios, cada uno concedido en el entorno sobre el que actúa la llamada (o globalmente), o solo globalmente: un permiso global como `environments:create`, o un permiso de entorno en una ruta que no nombra ningún entorno;
- **un administrador global**, un usuario que tiene todos los permisos de forma global, como da el rol predefinido `role_admin` concedido globalmente;
- **cualquier usuario autenticado**, cuando la ruta no comprueba ningún permiso;
- **ninguna autenticación**, en las rutas públicas.

También dice qué credenciales pueden funcionar cuando son menos de las que cabría suponer: las acciones de passkeys y `api_key.my_create` solo aceptan una sesión iniciada (`ARCANE_USERNAME` y `ARCANE_PASSWORD`), `notification.dispatch` solo un token de acceso de entorno. Un token de acceso de entorno solo tiene los permisos de entorno de su propio entorno, así que nunca ejecuta una acción que necesite un administrador o una concesión global. Se sirve un permiso por acción, con su nota cuando el manejador añade un requisito (ordenar contenedores por CPU o memoria también necesita `containers:read`, por ejemplo).

Parte del trabajo se ejecuta más tarde, con los derechos de quien lo configuró y no con los de la llamada que lo pone en marcha. Un webhook de proyectos o de GitOps ejecuta sus objetivos con los permisos del usuario o la clave de API que lo creó o que cambió sus objetivos por última vez, así que sus objetivos fallan cuando esa clave se borra o caduca, o ese usuario se borra, se desactiva o se queda sin el permiso, hasta que alguien los vuelve a fijar con `webhook.update`. Un webhook de contenedor, de actualizador o de proveedor se ejecuta también con los permisos de quien lo creó: cuando ya no permiten la acción, el disparo se acepta igualmente, la acción no se ejecuta y solo lo dice un evento `webhook.trigger` en `event.list`. `webhook.update` no puede reparar un webhook así: bórralo y créalo de nuevo con una clave que dure. `webhook.trigger` en sí no necesita credencial. Un proveedor de variables de tipo contenedor ejecuta su imagen en el gestor, así que crearlo o cambiarlo, o probar ajustes aún sin guardar, también necesita `containers:create` en el entorno local (0), sean cuales sean los entornos a los que sirve.

Unas pocas acciones reciben un argumento cuyo valor elige el permiso que comprueba Arcane: el `action` de `container.lifecycle` necesita `containers:kill` para `kill` y `containers:start` para `start`, y lo mismo `project.lifecycle`, `job.run`, `network.container_attachment` y los ciclos de vida de Podman y de los nodos de Swarm. Su acceso nombra el permiso de cada valor (`Needs the Arcane permission its action argument chooses, in the environment it acts on: containers:kill for kill, containers:pause for pause or unpause, ...`), el corchete de meta enumera esos permisos unidos por `or` con `(by action)`, `arcane://tools/{id}` añade `requires.byArgument` (el `argument` y sus `values`, cada uno con los `permissions` que necesita y los `roles` predefinidos que los tienen todos) y la respuesta a un 403 nombra solo el permiso del valor que pasó la llamada.

Dónde lo muestra cada superficie:

| Dónde | Qué | Ejemplo (`container.delete`) |
| --- | --- | --- |
| descripción de la herramienta individual | una frase y después la nota | `Needs the Arcane permission containers:delete in the environment it acts on.` |
| descripción de la meta-herramienta | un corchete al final de la línea de la acción (`(global)` para una concesión global, `see note` cuando hay nota) | `- delete: Delete container (containerId) [destructive] [containers:delete]` |
| coincidencia de `arcane_find_action`, `arcane://tools` | `access`, la frase y la nota | como en individual |
| `arcane://tools/{id}` | `requires`: `class` (`permission`, `admin`, `authenticated`, `public`), `permissions` (cada uno con `scope`, `grant` y los `roles` predefinidos que lo tienen), `roles` (los que los tienen todos), `credentials` (`api_key`, `environment_token`, `session`), `note` y `byArgument` cuando un argumento elige el permiso | `{"class": "permission", "permissions": [{"name": "containers:delete", "scope": "environment", "grant": "environment", "roles": ["role_admin", "role_editor", "role_no_shell_editor"]}], ...}` |
| [referencia de herramientas](/arcane-mcp/es/reference/tools/) | las líneas Acceso, Credenciales y Nota de acceso de cada acción | |
| la respuesta a un 403 | el permiso y dónde debe concederse, los roles predefinidos que lo tienen, la nota y las acciones que lo conceden (`role.user_assignments_set` para un usuario, `api_key.update` para una clave de API con permisos propios) cuando el servidor las ofrece | consulta [403](/arcane-mcp/es/operations/troubleshooting/#403-a-la-credencial-le-falta-un-permiso) |

Una acción pública como `oidc.config` dice `Needs no Arcane authentication.` (`[no auth]` en meta). Las dos herramientas de la superficie dinámica conservan sus descripciones fijas: el acceso llega con cada coincidencia.

Lo que se sirve describe el Arcane con el que se construyó esta versión de arcane-mcp (la versión de Arcane que indica su [registro de cambios](/arcane-mcp/es/changelog/)); no es una comprobación de tu credencial, que solo hace Arcane. Una clave de API con menos permisos que su usuario, o un rol creado por ti, los sigue juzgando Arcane en el momento de la llamada.

## Resultados

Una llamada correcta devuelve el valor completo como `structuredContent` y una representación en Markdown como texto, igual en todas las superficies. Los valores de las variables secretas de un contenedor son lo único que oculta hasta que se piden (`container.get` con `includeSecretValues: true`, consulta [Lo que ocultan las llamadas a herramientas](/arcane-mcp/es/operations/security/#lo-que-ocultan-las-llamadas-a-herramientas)). Un listado es una tabla con los campos que identifican y describen cada elemento, bajo el recuento y la paginación (`3 item(s) - 12 total, page 1 of 4`); un objeto es una lista de campos con los valores anidados en un bloque JSON; un texto descargado es el propio texto. Cuando una tabla omite algo, el texto lo dice: nombra los campos que no muestra y la acción que devuelve un elemento completo (por ejemplo `container.get`), y una página de más de 50 elementos indica cuántas filas se han recortado y cómo recorrer el resto con `start` y `limit`. Los clientes que leen `structuredContent` tienen siempre todos los campos.

## Errores

Los fallos vuelven como resultados de herramienta con `isError` activado, nunca como errores de protocolo, y proponen un siguiente paso: los parámetros aceptados y obligatorios cuando los argumentos no superan la validación (que se hace localmente, antes de llamar a Arcane), la acción de listado que encuentra un ID válido tras un 404, la credencial que revisar tras un 401 (salvo que las propias palabras de Arcane digan que rechazó un argumento, como responde `auth.change_password` a un `currentPassword` incorrecto: la pista nombra entonces ese argumento y no las credenciales del servidor) o, tras un 403, el permiso que necesita la acción, dónde debe concederse, los roles predefinidos que lo tienen y cómo lo concede un administrador. Cuando Arcane no ha podido llegar al daemon de Docker o al agente del entorno (entonces responde 404, 500, 502 o 503 con sus propias palabras para ello), la pista lo dice en lugar de dar el recurso por inexistente, y remite a `environment.test` y `environment.get` cuando el servidor las ofrece. Una vista previa del modo seguro también es un resultado de error, sin contenido estructurado: no es el resultado de la acción (consulta [Modo seguro](/arcane-mcp/es/safety/#modo-seguro)).
