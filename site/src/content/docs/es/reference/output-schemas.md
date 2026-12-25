---
title: Esquemas de salida
description: El esquema de salida que declara cada herramienta de arcane-mcp, activo de forma predeterminada; de dónde sale cada uno, cómo se relaja, qué pasa cuando Arcane responde fuera de su propio documento, el interruptor ARCANE_MCP_OUTPUT_SCHEMAS y lo que cuestan los esquemas.
---

Una herramienta MCP puede declarar un **esquema de salida**: el JSON Schema del `structuredContent` que devuelve, para que un cliente conozca la forma de un resultado antes de llamarla. arcane-mcp declara uno en **todas las herramientas, de forma predeterminada**, como gitlab-mcp-server. `ARCANE_MCP_OUTPUT_SCHEMAS=off` los desactiva, para un cliente que los gestione mal (consulta [Configuración](/arcane-mcp/es/configuration/)), también el propio de `arcane_find_action`.

## Dónde se declaran

- **individual**: cada una de las %%actions%% herramientas declara el esquema de su acción. Una herramienta cuya acción no tuviera uno no podría listarse: el servidor se niega a arrancar sin él.
- **meta**: cada herramienta de dominio declara el mismo esquema de *despacho*, porque una herramienta ejecuta muchas acciones. Es un objeto abierto que documenta los miembros que puede llevar el valor de cualquier acción: `items` (una respuesta de lista), `value` (un valor suelto), `pagination` (`currentPage`, `itemsPerPage`, `totalItems`, `totalPages`, `grandTotalItems`), `cookies`, y `status` con `httpStatus` (una respuesta sin cuerpo). El esquema propio de la acción elegida está en `arcane://tools/{id}`.
- **dynamic**: `arcane_execute_action` declara el esquema de despacho. `arcane_find_action` declara el de su propio resultado (la lista de coincidencias, que el SDK de MCP deriva de su resultado tipado y con el que comprueba cada resultado), y cada una de sus cinco primeras coincidencias (las que llevan `inputSchema`) lleva también el `outputSchema` de la acción cuando ocupa como mucho 6 KiB de JSON. Uno mayor (46 de las 549 acciones: las seis de proyecto, `swarm_service.get`, las respuestas de usuario, inicio de sesión y passkeys, las de los proveedores de variables, y las demás de más de 6 KiB) se sustituye por `outputSchemaUri`, el recurso `arcane://tools/{id}` descrito abajo, y una `outputSchemaNote` que explica por qué, para que un resultado de búsqueda no multiplique su tamaño (consulta [Superficies de herramientas](/arcane-mcp/es/tool-surfaces/)). gitlab-mcp-server pone en línea el esquema de salida de cada coincidencia.
- **`arcane://tools/{id}`** lleva el `outputSchema` de la acción en todas las superficies, diga lo que diga `ARCANE_MCP_OUTPUT_SCHEMAS`, como documentación de su valor.
- En modo seguro las herramientas conservan sus esquemas. Una llamada que modifica algo responde allí con una vista previa, que es un resultado de error sin contenido estructurado, en todas las superficies (consulta [Modo seguro](/arcane-mcp/es/safety/#modo-seguro)), porque una vista previa no es el valor que describe el esquema. gitlab-mcp-server responde la vista previa como error solo en sus herramientas individuales, y como éxito bajo el esquema de despacho abierto en sus herramientas meta y dynamic. arcane-mcp da la misma respuesta en todas.

## De dónde sale cada esquema

El esquema describe `structuredContent`, que no es el cuerpo de la respuesta de Arcane. El servidor saca la carga útil del sobre `{success, data, pagination}` de Arcane (consulta [Formato de salida](/arcane-mcp/es/reference/output-format/)). Los campos de un objeto suben al nivel superior, una lista va bajo `items` y un valor suelto bajo `value`. `pagination` y los demás miembros del sobre (como `failedEnvironments`) quedan a su lado.

- **507 de las 549 acciones** responden con JSON que declara el documento OpenAPI de Arcane. Su esquema se deriva de ese documento. Ocho de ellas ejecutan un manejador propio que conserva la forma de la operación: `auth.logout` (solo elige la credencial), `container.get`, `container.edit` y `container.redeploy` (ocultan los valores que Arcane marca como secretos y añaden `secretEnvNote`), `event.list_recent` (cada filtro de tipo como su propio valor en la consulta), `podman_quadlet.update` (completa un texto más corto hasta el tamaño del archivo actual), `system.prune_all` (comprueba antes cada modo) y `system.upgrade_job_start` (une environmentIds en la ruta).
- **Las otras 42** devuelven un valor que construye el propio arcane-mcp, así que sus esquemas están escritos en el servidor a partir del código que construye esos valores:
  - **descargas** (el `content` de un texto, o el `contentType`, `bytes`, `filename` y `encoding` de un archivo binario adjunto al resultado);
  - **resúmenes de flujos de progreso** (`status`, `events`, `activityId`, `errors`, `tail`);
  - **ventanas de flujo**: líneas de log, muestras, eventos enviados por el servidor y la salida de un comando;
  - **respuestas sin cuerpo**: la comprobación de salud por HEAD, `plugin.registry_change` y `plugin.sign_in_provider_set` (`status`, `httpStatus`);
  - **unos pocos manejadores escritos a mano**: el intercambio de tokens, el disparo de webhooks y el comando de diagnóstico.

## Relajados a propósito

Arcane no siempre envía lo que declara su documento, y además el servidor funciona con otras versiones de Arcane. Un cliente puede rechazar un resultado que no encaje con el esquema de salida declarado, lo que convertiría en error una llamada que ha salido bien. Por eso cada esquema está relajado: declara el tipo de cada campo y nada que pueda romper una divergencia inofensiva.

- Todos los campos admiten también `null`, y ninguno es obligatorio.
- Los objetos aceptan campos que el esquema no recoge, así que un campo que añada un Arcane más nuevo no lo rompe.
- Se eliminan las restricciones de valor: `enum`, `format`, `pattern`, límites y longitudes. `oneOf` se lee como `anyOf`.
- La raíz es siempre un objeto, como exige MCP.

Es la única diferencia deliberada con gitlab-mcp-server en los propios esquemas. Sus esquemas son estrictos (campos obligatorios, objetos cerrados) porque salen de los mismos tipos de Go que rellena su propio código, y su biblioteca cliente descarta cualquier campo que añada GitLab. arcane-mcp transmite el JSON de Arcane tal como llega, de un programa que no escribe, y funciona con otras versiones de Arcane distintas de aquella para la que se construyó.

Donde se sabe que Arcane envía otro tipo, el esquema amplía ese campo. Arcane (de la v2.16.1 a la v3.5.0, cuya biblioteca compose-go, de la v2.16.1 a la v2.18.0, no cambia en este punto) envía los tamaños en bytes de compose (`mem_limit`, `mem_reservation`, `mem_swappiness`, `memswap_limit`, `shm_size`, el `shm_size` de una construcción, el `memory` de los recursos de despliegue, el `size` de un tmpfs) como cadenas, por ejemplo `"0"`, mientras su documento dice entero, así que esos campos aceptan un entero o una cadena.

## Cuando un resultado aun así no encaja

El servidor comprueba cada resultado correcto contra el esquema de su acción antes de enviarlo, en todas las superficies, y a través de una herramienta meta o de `arcane_execute_action` también contra el esquema de despacho, porque es el esquema que declaran esas herramientas. Si alguna parte sigue sin encajar, la llamada sigue siendo correcta:

- `structuredContent` lleva `null` en esa parte, así que encaja con el esquema declarado;
- el texto gana una breve nota **Output schema** con el JSON Pointer de cada parte ajustada y el valor original de Arcane en ella, para que no se pierda nada de lo que devolvió Arcane (hasta 20 partes, el JSON cortado en 4000 bytes);
- el servidor registra un aviso con la acción y los punteros ajustados.

La comprobación baja 64 pasos de esquema, unos 20 niveles de un objeto recursivo como un árbol de archivos de GitOps; las respuestas recursivas de Arcane listan un nivel cada vez, así que nada real llega a esa profundidad, y una parte por debajo se envía sin comprobar.

Con `ARCANE_MCP_OUTPUT_SCHEMAS=off`, los resultados se envían tal como los envió Arcane, sin comprobación.

gitlab-mcp-server lo hace de otra manera: registra sus herramientas por la vía tipada del SDK de MCP, que valida cada resultado contra el esquema de la herramienta y convierte un desajuste en un error. Allí un desajuste es un fallo de su propio código. Aquí sería una deriva de Arcane, que nunca debería costarle al llamante una llamada correcta, así que arcane-mcp comprueba los resultados por su cuenta y los ajusta en su lugar.

## Cómo se comprueban los esquemas

- En los tests unitarios, el esquema de cada acción tiene que aceptar su valor vacío y un valor completo, con la misma biblioteca de JSON Schema que usa el SDK de MCP, y ambos valores tienen que encajar también en el esquema de despacho. Cada esquema escrito a mano se contrasta además con los valores que construye su código, miembro a miembro. Todos los esquemas se contrastan además con las reglas en que se apoya el recurso del null: todos los tipos por debajo de la raíz admiten null, y solo aparecen las palabras clave que lee la comprobación del propio servidor (ni `enum`, ni `const`, ni `required`, ni `patternProperties`, ni objetos cerrados).
- La suite de extremo a extremo en vivo tiene un modo validador (`E2E_VALIDATE_OUTPUT=1`). Comprueba el `structuredContent` de cada llamada correcta contra el esquema de la acción (y, en las superficies meta y dynamic, contra el de despacho) y escribe en un informe lo que no encaja. Mientras se ejecuta, la suite desactiva los esquemas de salida en el servidor que maneja, para ver los valores de Arcane antes de que el servidor los ajuste. Sin él, la suite busca la nota que añade el servidor a un resultado que ha ajustado. En ambos casos un desajuste hace fallar la ejecución, así que la ejecución semanal en vivo, cuya pata stdio funciona con los esquemas activos y cuya pata http valida, y la versión que la llama se detienen ante uno ([Pruebas](/arcane-mcp/es/testing/#solo-lectura-modo-seguro-y-esquemas-de-salida)).
  - Resultados con los esquemas derivados, todos en Arcane 2, la línea de versiones a la que apuntaba el catálogo antes de Arcane v3:
    - Arcane v2.16.1: 2714 resultados comprobados en las tres superficies mostraron una divergencia, los tamaños en bytes de compose de arriba, en cuatro acciones (`project.compose`, `project.runtime`, `project.update`, `project.updates`). Los campos ampliados la cubren.
    - Arcane v2.17.0: 2843 resultados de 414 acciones no mostraron ninguna.
    - Arcane v2.17.1: 2892 resultados no mostraron ninguna, incluidos los campos de compose que añade (`umask`, `use_service_name_alias`).
    - Arcane v2.17.2: 2908 resultados de 455 acciones no mostraron ninguna.
    - Arcane v2.17.3: la misma ejecución, 2908 resultados, tampoco mostró ninguna.
  - Los esquemas escritos a mano se comprueban a partir de esta versión.

## Lo que cuestan

Los esquemas llevan descripciones y los esquemas de los componentes a los que hacen referencia, así que son grandes:

| Superficie | `tools/list` sin ellos | Con ellos |
| --- | --- | --- |
| individual | 1,38 MB | 2,78 MB |
| meta | 134 KB | 205 KB |
| dynamic | 4,9 KB | 7,5 KB |

Un cliente puede pasar también los esquemas de salida al modelo, así que las cifras de tokens de cada superficie los cuentan (consulta [Superficies de herramientas](/arcane-mcp/es/tool-surfaces/)).
