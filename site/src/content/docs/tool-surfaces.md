---
title: Tool surfaces
description: The three ways arcane-mcp presents its catalog to an MCP client — dynamic, meta and individual — with their call shapes, how to choose, and the arcane://tools resources.
---

Every Arcane capability is declared once, as a catalog action with a canonical ID `domain.action` (`container.lifecycle`, `swarm_service.scale`). A **tool surface** decides how that catalog appears in the client's tool list. The three surfaces are projections of the same catalog, never parallel registrations: whichever you pick, every action is reachable, takes the same parameters, follows the same [safety rules](/arcane-mcp/safety/) and returns the same result.

Pick one with `ARCANE_MCP_TOOL_SURFACE` or `--tool-surface`.

| Surface | Tools | Call shape |
| --- | --- | --- |
| `dynamic` (default) | 2: `arcane_find_action`, `arcane_execute_action` | `{"action": "container.lifecycle", "params": {...}, "confirm": false}` |
| `meta` | %%tools.meta%%: one per domain, `arcane_<domain>` | `{"action": "lifecycle", "params": {...}, "confirm": false}` |
| `individual` | %%actions%%: one per action, `arcane_<domain>_<action>` | `{...params, "confirm": false}` |

What each surface's tool definitions cost in the model's context: dynamic **4.4 KB (~%%tokens.dynamic%% tokens)**, meta **181 KB (~%%tokens.meta%% tokens)**, individual **3.1 MB (~%%tokens.individual%% tokens)**. These are the name, description, input schema and [output schema](/arcane-mcp/reference/output-schemas/) of every tool, which is what a client may pass to a model (titles, annotations and icons are not), as `cmd/audit_tokens` measures them on the full catalog; tokens are its estimate, within a few percent of the GPT tokenizers. The token figures are that measurement, rounded, in a generated file that `make check` compares with the catalog, and it also fails when a size drifts more than 15%.

Those figures are the tool list only. On the default surface each `arcane_find_action` call has a cost of its own: its top five matches carry the action's input schema and, when it is at most 6 KiB of JSON, its [output schema](/arcane-mcp/reference/output-schemas/), both in `structuredContent` and in the text block, which holds the same matches as compact JSON, as MCP asks of a tool that returns structured content, so the text costs about what `structuredContent` does. A larger output schema is not inline: the match carries `outputSchemaUri` instead, the `arcane://tools/{id}` resource that serves it, and an `outputSchemaNote` that says why. That is 46 of the 549 actions: the six project actions, whose schemas are about 30 KB each, `swarm_service.get`, the user, login and passkey answers, the variable provider answers, and the others over 6 KiB. The call's result is the same either way. Over a set of 30 realistic queries the largest `structuredContent` is about 61 KB (55 KB without output schemas, 115 KB with every output schema inline); `project compose` is about 20 KB (17 KB without them, 115 KB with them all inline) and `list containers` 34 KB (21 KB). The search reads action names, titles, descriptions, usage notes, aliases, tags and parameter names, never a schema, so the matches and their order are the same with output schemas, without them or bounded. gitlab-mcp-server puts every match's output schema inline. arcane-mcp bounds it because Arcane's project schemas alone would make one find result several times larger without helping the model choose or call the action. `cmd/audit_tokens` does not count this per-call cost.

## dynamic (default)

Two tools, whatever the size of the catalog.

**`arcane_find_action`** searches the catalog locally — it makes no call to Arcane — and returns the best matches with their ID, title, description, usage note, required parameters, whether they mutate or destroy, what Arcane requires of the credential (`access`, see [What an action needs in Arcane](#what-an-action-needs-in-arcane)), related actions and a `schemaUri`. The top five matches carry their full input schema, their output schema (`outputSchema`, or `outputSchemaUri` when it is over 6 KiB, see above) and an example call where one is written; the rest a one-line summary of each parameter. `arcane_execute_action` declares the dispatch output schema described under [Output schemas](/arcane-mcp/reference/output-schemas/).

```json
{ "query": "restart container", "limit": 10 }
```

`query` is plain words, a resource and a verb (`list containers`, `pull image`, `swarm service scale`), at most 256 characters; `limit` defaults to 10 and is capped at 50.

**`arcane_execute_action`** runs one action by canonical ID. The action's parameters go inside `params`; `confirm` stays at the top level.

```json
{
  "action": "container.lifecycle",
  "params": { "containerId": "web-1", "action": "restart", "environmentId": "0" },
  "confirm": false
}
```

`action` also accepts another surface's name for the action (`arcane_container_lifecycle`, `arcane_container.lifecycle`) or Arcane's operationId. An unknown name is answered with the closest IDs; an action removed by read-only mode or an exclusion is answered with the reason.

## meta

One tool per domain: `arcane_container`, `arcane_image`, `arcane_project`, `arcane_swarm_service`… Each tool's description lists its actions with their required parameters, marks them `[read-only]` or `[destructive]` and ends each line with what Arcane requires of the credential (`[containers:delete]`); its `action` property is an enum of the domain's actions, and it declares the dispatch output schema (an open object documenting `items`, `pagination` and the other members every result may carry).

```json
{ "action": "lifecycle", "params": { "containerId": "web-1", "action": "restart" } }
```

sent to `arcane_container`. `action` also accepts the canonical ID (`container.lifecycle`) as long as it belongs to the tool's domain. Any other top-level key, such as an `environmentId` beside `params`, is refused before anything runs: the action's parameters go inside `params`. An action of the domain removed by read-only mode or an exclusion is answered with the reason, as on dynamic. A domain excluded as a whole has no meta tool, so a call to it gets the client's unknown-tool error, as on individual (read-only mode leaves no domain empty).

## individual

One tool per action: `arcane_container_lifecycle`, `arcane_image_pull`, `arcane_project_deploy`… Each tool carries its action's full input and output schemas, the MCP annotations `readOnlyHint`, `destructiveHint` and `idempotentHint`, and a description that says what Arcane requires of the credential. Parameters go at the top level; destructive tools add a `confirm` boolean to their schema. An action removed by read-only mode or an exclusion has no tool, so a call to its name gets the client's unknown-tool error.

```json
{ "containerId": "web-1", "action": "restart" }
```

## How to choose

| If… | Use |
| --- | --- |
| You want the smallest tool list, or the client caps the number of tools | `dynamic` |
| The model works better with a fixed, browsable list it can read up front | `meta` |
| You want per-tool allow-lists or approvals in the client, or the clearest annotations per call | `individual` |

- **dynamic** costs one extra round trip the first time an action is used (find, then execute), but keeps the context small: two tool definitions instead of hundreds.
- **meta** puts ~%%tools.meta%% descriptions in the context. The model sees every action name up front; for an action's full schema it reads `arcane://tools/<id>`, and a call with wrong parameters is answered with the accepted and required ones before anything reaches Arcane.
- **individual** registers %%actions%% tools. Some clients limit how many tools they send to the model; check yours before choosing it. Combine it with [exclusions](/arcane-mcp/safety/#exclusions) to trim the list.

Whatever the surface, the server's instructions tell the client that destructive actions need `confirm: true` and that `environmentId` defaults to the configured environment where an action's description says so (elsewhere it is a filter, sent only when given).

## The `arcane://tools` resources

The server publishes the catalog it serves as two MCP resources, adapted to the active surface:

- **`arcane://tools`** lists every action with its ID, title, the tool that runs it on this surface, a ready-to-adapt call line, its mutating and destructive flags and what Arcane requires of the credential:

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

- **`arcane://tools/{id}`** returns one action in full: description, usage note, Arcane route, operationId, required parameters, the complete input schema, the [output schema](/arcane-mcp/reference/output-schemas/), related actions, an example call and next steps where they are written, and `requires`, the access as data (see below). For an action that read-only mode or an exclusion removed, it returns the reason instead.

The resources reflect the filtered catalog, so with `--read-only` the count drops and mutating actions disappear from the list.

The server also publishes Docker state (environments, containers, projects, images) and workflow guides as resources, the same on every surface: see [Resources](/arcane-mcp/reference/resources/).

## What an action needs in Arcane

arcane-mcp has no permissions of its own: Arcane decides, for the credential the request carries, whether an action may run. So that the assistant knows before it calls, every action says what Arcane requires of that credential, as read from Arcane's own source where it registers the action's route (and, for what a handler checks beyond its route, a note reviewed by hand). It is one of four:

- **a permission**, or several, each granted in the environment the call acts on (or globally), or only globally: a global permission such as `environments:create`, or an environment permission on a route whose path names no environment;
- **a global administrator**, a user holding every permission globally, as the built-in `role_admin` granted globally does;
- **any signed-in caller**, when the route checks no permission;
- **no authentication**, for the public routes.

It also says which credentials can succeed when they are fewer than one would assume: the passkey actions and `api_key.my_create` take a logged-in session only (`ARCANE_USERNAME` and `ARCANE_PASSWORD`), `notification.dispatch` an environment access token only. An environment access token holds only the environment permissions of its own environment, so it never runs an action that needs an administrator or a global grant. One permission per action is served, with its note where the handler adds a requirement (sorting containers by CPU or memory also needs `containers:read`, for instance).

Some work runs later, with the rights of whoever set it up rather than those of the call that starts it. A project or GitOps webhook runs its targets with the permissions of the user or API key that created it or last changed its targets, so its targets fail once that key is deleted or expires, or that user is deleted, disabled or left without the permission, until someone sets them again with `webhook.update`. A container, updater or provider webhook runs with its creator's permissions too: when they no longer allow the action, the trigger is still accepted, the action does not run, and only a `webhook.trigger` event in `event.list` says so. `webhook.update` cannot repair such a webhook, so delete it and create it again with a key that lasts. `webhook.trigger` itself needs no credential. A variable provider of the container kind runs its image on the manager, so creating or changing one, or testing settings not yet saved, also needs `containers:create` in the local environment (0), whatever environments the provider serves.

A few actions take an argument whose value chooses the permission Arcane checks: `container.lifecycle`'s `action` needs `containers:kill` for `kill` and `containers:start` for `start`, `project.lifecycle`, `job.run`, `network.container_attachment` and the Podman and Swarm node lifecycles likewise. Their access names the permission of each value (`Needs the Arcane permission its action argument chooses, in the environment it acts on: containers:kill for kill, containers:pause for pause or unpause, ...`), the meta bracket lists those permissions joined by `or` with `(by action)`, `arcane://tools/{id}` adds `requires.byArgument` (the `argument`, and its `values`, each with the `permissions` it needs and the built-in `roles` that hold them all), and the answer to a 403 names only the permission of the value the call passed.

Where each surface shows it:

| Where | What | Example (`container.delete`) |
| --- | --- | --- |
| individual tool description | one sentence, then the note | `Needs the Arcane permission containers:delete in the environment it acts on.` |
| meta tool description | a bracket at the end of the action's line (`(global)` for a global grant, `see note` when there is a note) | `- delete: Delete container (containerId) [destructive] [containers:delete]` |
| `arcane_find_action` match, `arcane://tools` | `access`, the sentence and the note | as on individual |
| `arcane://tools/{id}` | `requires`: `class` (`permission`, `admin`, `authenticated`, `public`), `permissions` (each with `scope`, `grant` and the built-in `roles` that hold it), `roles` (those that hold them all), `credentials` (`api_key`, `environment_token`, `session`), `note`, and `byArgument` where an argument chooses the permission | `{"class": "permission", "permissions": [{"name": "containers:delete", "scope": "environment", "grant": "environment", "roles": ["role_admin", "role_editor", "role_no_shell_editor"]}], ...}` |
| [tool reference](/arcane-mcp/reference/tools/) | the Access, Credentials and Access note lines of each action | |
| the answer to a 403 | the permission and where it must be granted, the built-in roles that hold it, the note, and the actions that grant it (`role.user_assignments_set` for a user, `api_key.update` for a scoped API key) when the server offers them | see [403](/arcane-mcp/operations/troubleshooting/#403-the-credential-lacks-a-permission) |

A public action such as `oidc.config` says `Needs no Arcane authentication.` (`[no auth]` on meta). The two tools of the dynamic surface keep their fixed descriptions: the access arrives with each match.

What is served describes Arcane as this release of arcane-mcp was built against (the Arcane release its [changelog](/arcane-mcp/changelog/) names); it is not a check of your credential, which only Arcane makes. An API key with fewer grants than its user, or a role you created yourself, is still judged by Arcane at call time.

## Results

A successful call returns the complete value as `structuredContent` and a Markdown rendering of it as text, the same on every surface. The values of a container's secret variables are the one thing it hides until asked (`container.get` with `includeSecretValues: true`, see [What tool calls hide](/arcane-mcp/operations/security/#what-tool-calls-hide)). A list is a table of the fields that identify and describe each item, under the count and pagination (`3 item(s) - 12 total, page 1 of 4`); one object is a field list with nested values in a JSON block; a downloaded text is the text itself. When a table leaves something out, the text says so: it names the fields not shown and the action that returns one item in full (for example `container.get`), and a page of more than 50 items says how many rows were cut and how to page through the rest with `start` and `limit`. Clients that read `structuredContent` always have every field.

## Errors

Failures come back as tool results with `isError` set, never as protocol errors, and carry a next step: the accepted and required parameters when arguments fail validation (checked locally, before Arcane is called), the list action that finds a valid ID after a 404, the credential to check after a 401 (unless Arcane's own words say it refused an argument instead, as `auth.change_password` answers a wrong `currentPassword`: the hint then names that argument and not the server's credentials), or, after a 403, the permission the action needs, where it must be granted, the built-in roles that hold it and how an administrator grants it. When Arcane could not reach the environment's Docker daemon or agent (it then answers 404, 500, 502 or 503 with its own words for it), the hint says so instead of calling the resource missing, and points at `environment.test` and `environment.get` where the server offers them. A safe-mode preview is an error result too, without structured content: it is not the action's result (see [Safe mode](/arcane-mcp/safety/#safe-mode)).
