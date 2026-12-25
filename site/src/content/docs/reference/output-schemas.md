---
title: Output schemas
description: The output schema every arcane-mcp tool declares, on by default. Where each one comes from, how it is relaxed, what happens when Arcane answers off its own document, the ARCANE_MCP_OUTPUT_SCHEMAS off switch, and what the schemas cost.
---

An MCP tool may declare an **output schema**: the JSON Schema of the `structuredContent` it returns, so a client knows the shape of a result before it calls. arcane-mcp declares one on **every tool, by default**, as gitlab-mcp-server does. `ARCANE_MCP_OUTPUT_SCHEMAS=off` turns them off, for a client that mishandles them (see [Configuration](/arcane-mcp/configuration/)), `arcane_find_action`'s own included.

## Where they are declared

- **individual**: every one of the %%actions%% tools declares its action's schema. A tool whose action had none could not be listed: the server refuses to start without one.
- **meta**: every domain tool declares the same *dispatch* schema, because one tool runs many actions. It is an open object that documents the members any action's value may carry: `items` (a list answer), `value` (a single value), `pagination` (`currentPage`, `itemsPerPage`, `totalItems`, `totalPages`, `grandTotalItems`), `cookies`, and `status` with `httpStatus` (an answer without a body). The chosen action's own schema is in `arcane://tools/{id}`.
- **dynamic**: `arcane_execute_action` declares the dispatch schema. `arcane_find_action` declares the schema of its own result (the list of matches, which the MCP SDK derives from its typed result and checks each result against), and each of its top five matches (the ones that carry `inputSchema`) carries the action's `outputSchema` too when it is at most 6 KiB of JSON. A larger one (46 of the 549 actions: the six project actions, `swarm_service.get`, the user, login and passkey answers, the variable provider answers, and the others over 6 KiB) is replaced by `outputSchemaUri`, the `arcane://tools/{id}` resource below, and an `outputSchemaNote` that says why, so one find result does not grow several times over (see [Tool surfaces](/arcane-mcp/tool-surfaces/)). gitlab-mcp-server puts every match's output schema inline.
- **`arcane://tools/{id}`** carries the action's `outputSchema` on every surface, whatever `ARCANE_MCP_OUTPUT_SCHEMAS` says, as documentation of its value.
- In safe mode tools keep their schemas. A mutating call there answers with a preview, which is an error result without structured content, on every surface (see [Safe mode](/arcane-mcp/safety/#safe-mode)), because a preview is not the value the schema describes. gitlab-mcp-server answers the preview as an error on its individual tools only, and as a success under the open dispatch schema on its meta and dynamic tools. arcane-mcp gives the same answer everywhere.

## Where each schema comes from

The schema describes `structuredContent`, which is not Arcane's response body. The server takes the payload out of Arcane's `{success, data, pagination}` envelope (see [Output format](/arcane-mcp/reference/output-format/)). An object's fields come to the top, a list goes under `items` and a single value under `value`. `pagination` and the envelope's other members (such as `failedEnvironments`) sit beside them.

- **507 of the 549 actions** answer with JSON that Arcane's OpenAPI document declares. Their schema is derived from that document. Eight of them run a handler of their own that keeps the operation's shape: `auth.logout` (it only chooses the credential), `container.get`, `container.edit` and `container.redeploy` (they hide the values Arcane marks as secret, and add `secretEnvNote`), `event.list_recent` (each type filter as its own query value), `podman_quadlet.update` (it pads a shorter text to the current file), `system.prune_all` (it checks every mode first) and `system.upgrade_job_start` (it joins environmentIds into the path).
- **The other 42** return a value that arcane-mcp builds itself, so their schemas are written in the server from the code that builds those values:
  - **downloads** (`content` of a text, or `contentType`, `bytes`, `filename` and `encoding` of a binary file attached to the result);
  - **progress-stream summaries** (`status`, `events`, `activityId`, `errors`, `tail`);
  - **stream windows**: log lines, samples, server-sent events and a command's output;
  - **answers without a body**: the HEAD health check, `plugin.registry_change` and `plugin.sign_in_provider_set` (`status`, `httpStatus`);
  - **a few hand-written handlers**: the token exchange, the webhook trigger and the diagnostics command.

## Relaxed on purpose

Arcane does not always send what its document declares, and the server also runs against other Arcane releases. A client may refuse a result that does not match a declared output schema, which would turn a successful call into an error. So each schema is relaxed: it states the type of each field and nothing a harmless divergence could break.

- Every field also admits `null`, and no field is required.
- Objects accept fields the schema does not list, so a field a newer Arcane adds does not break it.
- Value constraints are dropped: `enum`, `format`, `pattern`, bounds and lengths. `oneOf` reads as `anyOf`.
- The root is always an object, as MCP requires.

This is the one deliberate difference from gitlab-mcp-server in the schemas themselves. Its schemas are strict (required fields, closed objects) because they come from the same Go types its own code fills in, and its client library drops any field GitLab adds. arcane-mcp passes on Arcane's JSON as it comes, from a program it does not write, and runs against other Arcane releases than the one it was built for.

Where Arcane is known to send another type, the schema widens that field. Arcane (from v2.16.1 to v3.5.0, whose compose-go library, v2.16.1 to v2.18.0, is unchanged on this point) sends compose byte sizes (`mem_limit`, `mem_reservation`, `mem_swappiness`, `memswap_limit`, `shm_size`, a build's `shm_size`, deploy resources' `memory`, a tmpfs `size`) as strings such as `"0"`, while its document says integer, so those fields accept an integer or a string.

## When a result still does not fit

The server checks every successful result against its action's schema before sending it, on every surface, and through a meta tool or `arcane_execute_action` against the dispatch schema as well, since that is the schema those tools declare. If some part still does not fit, the call stays successful:

- `structuredContent` carries `null` in that part, so it matches the declared schema;
- the text gains a short **Output schema** note with the JSON Pointer of each adjusted part and Arcane's original value there, so nothing Arcane returned is lost (up to 20 parts, the JSON cut at 4000 bytes);
- the server logs a warning naming the action and the adjusted pointers.

The check goes 64 schema steps deep, about 20 levels of a recursive object such as a GitOps file tree; Arcane's recursive answers list one level at a time, so nothing real reaches that depth, and a part below it is sent unchecked.

With `ARCANE_MCP_OUTPUT_SCHEMAS=off`, results are sent as Arcane sent them, with no check.

gitlab-mcp-server does this differently: it registers its tools through the MCP SDK's typed path, which validates each result against the tool's schema and turns a misfit into an error. A misfit there is a bug in its own code. Here it would be Arcane's drift, which should never cost the caller a successful call, so arcane-mcp checks results itself and conforms them instead.

## How the schemas are checked

- In the unit tests, every action's schema has to accept its zero value and a fully populated value, with the same JSON Schema library the MCP SDK uses, and both values have to fit the dispatch schema too. Each hand-written schema is also held to the values its code builds, member for member. Every schema is also held to the rules the null fallback rests on: every type below the root admits null, and only the keywords the server's own check reads appear (no `enum`, `const`, `required`, `patternProperties` or closed objects).
- The live end-to-end suite has a validator mode (`E2E_VALIDATE_OUTPUT=1`). It checks the `structuredContent` of every successful call against the action's schema (and, on the meta and dynamic surfaces, the dispatch schema) and writes what does not fit to a report. While it runs, the suite turns output schemas off in the server it drives, so that it sees Arcane's values before the server conforms them. Without it, the suite looks for the note the server adds to a result it conformed. Either way a misfit fails the run, so the weekly live run, whose stdio leg runs schemas on and whose http leg validates, and the release that calls it stop on one ([Testing](/arcane-mcp/testing/#read-only-safe-mode-and-output-schemas)).
  - Results on the derived schemas, all of them on Arcane 2, the release line the catalog targeted before Arcane v3:
    - Arcane v2.16.1: 2714 results checked across the three surfaces showed one divergence, the compose byte sizes above, in four actions (`project.compose`, `project.runtime`, `project.update`, `project.updates`). The widened fields cover it.
    - Arcane v2.17.0: 2843 results of 414 actions showed none.
    - Arcane v2.17.1: 2892 results showed none, including the compose fields it adds (`umask`, `use_service_name_alias`).
    - Arcane v2.17.2: 2908 results of 455 actions showed none.
    - Arcane v2.17.3: the same run, 2908 results, showed none.
  - The hand-written schemas are checked from this release on.

## What they cost

The schemas carry descriptions and the referenced component schemas, so they are large:

| Surface | `tools/list` without them | With them |
| --- | --- | --- |
| individual | 1.38 MB | 2.78 MB |
| meta | 134 KB | 205 KB |
| dynamic | 4.9 KB | 7.5 KB |

A client may pass output schemas to the model as well, so the token figures quoted for each surface count them (see [Tool surfaces](/arcane-mcp/tool-surfaces/)).
