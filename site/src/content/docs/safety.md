---
title: Safety
description: How arcane-mcp guards Arcane — destructive-action confirmation (with MCP elicitation), read-only mode, safe mode, exclusions, the action deadline, the audit log and per-client API keys in HTTP mode.
---

arcane-mcp can do anything the credential it holds can do in Arcane, which includes deleting volumes, pruning images, restoring backups and managing users. These controls decide how much of that the assistant gets, and when it has to ask first. They live in the catalog and in the one dispatcher every surface calls, so they apply identically on the dynamic, meta and individual surfaces. The deployment side (who holds which credential, how the HTTP transport is hardened, the supply chain) is on [Security](/arcane-mcp/operations/security/), and every caveat, these included, is listed on [Known limits](/arcane-mcp/known-limits/).

Every call goes through the same steps, in this order:

1. refuse an action the instance's Arcane release is known not to have yet (see [An action needs a newer Arcane](/arcane-mcp/operations/troubleshooting/#an-action-needs-a-newer-arcane));
2. validate the arguments against the action's input schema;
3. for a destructive action without `confirm: true`, ask the user through MCP elicitation when the client supports it, otherwise refuse;
4. in safe mode, answer a mutating action with a preview;
5. run the action under the action deadline and render the result;
6. write one audit record.

## What counts as mutating and destructive

Each action is classified when the catalog is generated:

- **Read** — Arcane `GET` routes, plus the live-stream actions that only listen (logs, stats, the event feed).
- **Write (mutating)** — any other method: create, update, start, stop, pull, deploy…
- **Destructive** — `DELETE` routes and actions whose verb removes or irreversibly changes state: delete, remove, prune, kill, destroy, restore, purge, reset, wipe.

`api/actions.yaml` overrides the rule either way where the verb misleads; redeploys, for instance, are marked destructive there because they recreate containers, and the image update checks (`image_update.check_ref`, `image_update.check_by_id`) are `GET` routes marked mutating because they store their results, so read-only mode hides them and safe mode previews them. The [tool reference](/arcane-mcp/reference/tools/) shows each action's kind.

## Confirmation of destructive actions

A destructive action does nothing until it is approved. There are two ways to approve it: the call carries `confirm: true`, or the user accepts a confirmation question the server sends through MCP elicitation.

`confirm` is a top-level argument on every surface — beside `action` and `params` on dynamic and meta, beside the parameters on individual — so it cannot be smuggled in as an Arcane parameter. The tools' MCP annotations also set `destructiveHint`, which lets clients that support it ask the user before the call is even made.

**`container.exec` is not confirmed.** It runs whatever command the caller names inside a running container, which can delete data as surely as any destructive action, but it is a write, not a destructive action, so it never asks for `confirm: true` or an elicitation answer. The command is already what the caller asked for, and confirming every exec would ask twice for it. Read-only mode removes it and safe mode previews it like any other write, and [exclusions](#exclusions) remove it on its own (`ARCANE_MCP_EXCLUDE_TOOLS=container.exec`). This is a deliberate choice, made on 2026-11-05. `container.attach` is treated the same: its `input` goes to the standard input of the container's main process, so what it does is up to that process.

**`project.export` with `stopProject` is not confirmed.** With `volumes` and `stopProject: true`, Arcane stops a running project while it reads those volumes' data and starts it again before the call answers, so its services are down for the length of the export. That is a write, not a destructive action: nothing is removed, and the project ends as it began. `project.transfer` asks instead, because a move or a copy with volumes keeps its source down for a background copy to another environment. Arcane refuses `stopProject` for the project that runs Arcane itself, and needs `projects:down` and `projects:deploy` for it. The owner kept this on 2026-12-21. Read-only mode removes `project.export`, safe mode previews it, and leaving `stopProject` out (the default) exports without stopping anything, the volumes' data read while it may change.

**`container.lifecycle` asks before it stops or restarts a container of a `.kube` quadlet or a `podman-kube@` unit.** On a Podman host Arcane sends `stop` and `restart` of a running container to a systemd unit when the container's `PODMAN_SYSTEMD_UNIT` label names a unit systemd has loaded and that unit owns the container's conmon process, which an exited container no longer has. Arcane does not check that the unit is a quadlet's (it leaves out only `podman-compose@` units), and Podman's own `podman-kube@` template sets that label on every container it plays, as a `.kube` quadlet does. For either, the unit is the whole manifest's, whichever container of its pods is named. Its stop runs `podman kube down`, which removes every pod of the manifest and deletes the Podman secrets named like the `Secret`s it declares, or whose ID starts with such a name, whoever created them. For a `.kube` quadlet with `KubeDownForce=true` in `[Kube]` it also removes, data included, the volumes named like the manifest's `PersistentVolumeClaim`s and like the claims, `ConfigMap`s and `Secret`s its `Pod` documents mount (the volumes of a `Deployment`, `DaemonSet` or `Job` template are not read), or the single volume whose name starts with such a name when no volume has that name; a `podman-kube@` unit runs it without `--force`, so its volumes stay. A restart then plays the manifest again with `podman kube play --replace`. `start` reaches the unit only for a container that is already running, which changes nothing. The arguments of `container.lifecycle` (a container ID) do not say which unit runs the container, so before a `stop` or `restart` without `confirm: true` the server reads it (see [When it depends on what Arcane answers](#when-it-depends-on-what-arcane-answers)). `podman_quadlet.lifecycle` on a `.kube` quadlet itself asks first too. A `kill` goes to Podman, not to the unit, but the unit waits on the manifest's service container (named by a 12-character hash and `-service`, listed like any container), and Podman stops a pod it played from a manifest once the last of its containers other than the infra one exits, and stops the service container once none of its pods runs. So killing the service container, or that last container in the last running pod of a `.kube` quadlet, or of a pod Podman's own `podman-kube@` unit runs, ends the unit the same way. A `podman-kube@` unit runs `podman kube down` as `ExecStop`, which systemd skips when it counts the unit's main process as failed, so after a kill of its service container the secrets may stay. A `kill` asks first, as for any container, and its question says so. `system.containers_lifecycle` with `stopall` stops every container, a quadlet's through its unit, so it takes every such unit down too: a `.kube` quadlet's or a `podman-kube@` unit's runs `podman kube down`, and a `.container` quadlet's removes its container with its anonymous volumes. It asks first, and its question says both.

**`podman.kube_play` always asks.** A document of kind `Secret` in the manifest, also as an item of a `List`, makes Podman delete the Podman secret of that name (or whose ID starts with it), whoever created it, and store the manifest's instead, with or without `replace`. An immutable secret is kept and the call fails. With `replace` Podman also force-removes the pods and containers that already hold the manifest's names, running or not. This server does not inspect the manifest, so every call needs approval, whatever its arguments, and the question says what a play can replace. Before it plays anything, Podman decodes every document of the manifest in full (and every item of a `List`), reads each one's kind and sorts them, so a document that is not valid YAML, or whose kind cannot be read, stops the call before anything is played. It then plays `Secret`s, `PersistentVolumeClaim`s and the other kinds before `Pod`s, `Deployment`s, `DaemonSet`s and `Job`s, and decodes each document into its kind's fields only when it plays it. A document that fails there fails the call after the ones before it were played, and the endpoint Arcane calls undoes nothing, so a call that fails may already have replaced secrets, created volumes and removed or created pods. A check that read the manifest to ask only for `replace` or a `Secret` was built and dropped before release: five reviews each found a manifest it misjudged, so the owner chose one approval per play instead (2026-12-07).

**Starting a quadlet can start a `.kube` quadlet it depends on, unconfirmed.** `podman_quadlet.lifecycle` asks for a `start` only when the name ends in `.kube`. systemd also starts the units the started one depends on (`Requires=`, `Wants=`, `BindsTo=` or `Upholds=`, where Podman turns a quadlet name such as `db.kube` into its service), so starting `web.container` with `Requires=db.kube` plays `db.kube`'s manifest, replacing its pods and secrets, without approval. The check reads the name of the quadlet started, not the units it depends on, and the action's usage says so.

**Stopping the last running pod of a `.kube` quadlet is not confirmed.** A `.kube` quadlet plays its manifest with a service container that its unit waits on. When a `podman_pod.lifecycle` `stop` leaves none of the manifest's pods running, Podman stops that service container, the unit stops, and its stop runs `podman kube down`, with the losses described above for `container.lifecycle`. Arcane passes the stop to Podman as for any pod. The arguments of `podman_pod.lifecycle` (a pod name or ID) do not say which quadlet runs the pod, so its `stop` runs without approval, and the action's usage says so. A `kill`, and `podman_pod.delete` of the last of the manifest's pods, reach the same path; they ask first, as they do for any pod, and their questions name it. The same holds for a pod Podman's own `podman-kube@` unit runs, which plays its manifest with a service container too: its stop runs `podman kube down` without `--force`, so the secrets go (those named like the manifest's `Secret`s, or whose ID starts with such a name) and the volumes stay.

**Installing a plugin, calling its commands and running its schedules ask.** An Arcane plugin (since Arcane v3.5.0) is native code written by a third party. `plugin.install` runs it inside the Arcane container of the manager and of every enabled agent, and the permissions it declares limit only what it does through Arcane's API, not what its process can do, so every install asks, a first one included. The question names the registry and the SHA-256 the code comes from and every grant the call makes. Among them are the paths of the plugin that open without a login: one that ends in `/` opens everything below it, and `/` alone opens the whole plugin. `plugin.call` asks every time, because Arcane does not say what a plugin's command does, and so does `job.run` for a plugin's schedule. `environment.sync` does not ask: it installs and starts on an agent the plugins already installed on the manager for every agent. The method `$api` of `plugin.call`, with which a plugin's page runs any Arcane operation, is refused before any question: each operation has an action of its own, with its own confirmation. To leave the plugin actions out, [exclude](#exclusions) their domain (`ARCANE_MCP_EXCLUDE_TOOLS=plugin`). `job.run` and `job.run_lifecycle` can then still run a plugin's schedule once approved, and `environment.sync` still delivers plugins to an agent, so to run no plugin code at all from this server exclude those too (`ARCANE_MCP_EXCLUDE_TOOLS=plugin,job.run,job.run_lifecycle,environment.sync`). Arcane itself goes on running the plugins it has.

### When it depends on the arguments

A few Arcane routes take the operation, or an option that destroys, as an argument, so one action mixes harmless and destructive calls. For those, only the destructive calls need approval; the rest run like any write:

| Action | Needs approval when | Runs without it |
| --- | --- | --- |
| `container.lifecycle` | `action` is `kill` (the process ends at once, without a graceful shutdown), or `stop` or `restart` of a container of a `.kube` quadlet or a `podman-kube@` unit, or of one the server cannot tell about ([below](#when-it-depends-on-what-arcane-answers)) | `start`, `pause`, `unpause`, and `stop` and `restart` of any other container |
| `podman_pod.lifecycle` | `action` is `kill` | `start`, `stop`, `restart`, `pause`, `unpause`, even a `stop` that ends a `.kube` quadlet's unit (see above) |
| `podman_quadlet.lifecycle` | `action` is `stop` or `restart` (a `.container` quadlet's unit deletes its container and anonymous volumes when it stops), or `name` ends in `.kube` (that unit plays its manifest with `podman kube play --replace` when it starts, replacing the pods and the Podman secrets the manifest names) | `start` of a quadlet of another type, even when it starts a `.kube` quadlet it depends on (see above) |
| `settings.environment_update` | `body` carries `githubToken`, `depotToken` or `trivyServerToken`, with any value (a value replaces the stored secret, which no action reads back, and an empty one clears it, except that an empty `depotToken` keeps it) | a `body` without those keys |
| `settings.authentication_update` | `body` carries `oidcClientSecret` or `ldapBindPassword`, with any value (a value replaces the stored secret, an empty one clears it, which Arcane refuses while that provider stays on) | a `body` without those keys |
| `settings.update` | `body` sets `apnsEnabled` to `false` (turning mobile push off deletes every user's registered devices and the queued pushes) | any other manager key, and `apnsEnabled` set to `true` |
| `podman.auto_update_run` | `dryRun` is absent or `false` | `dryRun: true` (it only reports) |
| `updater.run` | `dryRun` is absent or `false` | `dryRun: true` (it only reports) |
| `project.deploy` | `action` is `redeploy`, or `recreateVolumes`, `forceRecreate` or `removeOrphans` is `true` (volumes recreated with their data lost, containers recreated or removed) | `up` and `pull` with all three absent or `false`; on a GitOps-managed project Arcane removes orphans on every deploy, so a plain up still removes them without approval |
| `project.transfer` | `mode` is `move` (the source project is taken down once the target succeeds), or `includeVolumes` is `true` (the source is taken down while its volumes are copied) | `mode` `copy` with `includeVolumes` absent or `false` |
| `project.lifecycle` | `action` is `down` (containers and networks removed) or `updateservices` (services recreated on newer images) | `restart`, `archive`, `unarchive` |
| `job.run`, `job.run_lifecycle` | `jobId` is `scheduled-prune` (a prune of the whole environment), `auto-update` (containers recreated) or `auto-patch` (containers recreated on patched images when that is turned on, which the arguments do not tell), or starts with `gitops-sync:` (that GitOps sync runs, which can redeploy its project) or `plugin-` (a scheduled command of an installed plugin runs) | every other job, the `volume-backup:` and `system-backup:` children included |
| `updater.patch_decide` | `action` is `approve` or `rollback` (the workload's containers are recreated on another image) | `reject` (the proposal is only marked) |
| `webhook.create`, `webhook.update` | `targetMode` is `all` or `repository` (one request from outside then acts on every matching project or GitOps sync, future ones included), or an update sends `repositoryId` (a webhook that follows a repository then runs every sync of another one) | `targetMode` absent or `selected`, and an update that only enables a webhook or drops its `branch`, `skipDisabled` or `changedFilesOnly` filter, which stays within what the stored mode was approved for |
| `variable.provider_update` | `credentials`, `presetId`, `definition` or `inputs` is sent (each can replace or drop stored credentials no action reads back), or `path`, `keyPrefix`, `enabled`, `allEnvironments` or `environmentIds` (projects can stop getting the provider's values, or get them under other names), or `injectIntoContainers` is `false` (its variables leave the environment of every service and job in scope at the next deploy, and are only substituted into Compose files) | only `name`, or `injectIntoContainers` set to `true` |
| `git_repository.update` | `token`, `sshKey`, `signingKey`, `signingKeyPassphrase` or `credentialId` is sent, with any value (a secret sent replaces or clears the stored one, and binding a saved credential erases the repository's own) | any other field |
| `git_repository.credential_update` | `username`, `token`, `sshKey` or `sshKeyPassphrase` is sent (it replaces the stored one for every repository that uses the credential) | a new `name` alone |
| `swarm_node.role_change` | `action` is `demote` (the node stops being a manager) | `promote` |
| `system.containers_lifecycle` | `action` is `stopall` (every container of the environment stops) | `startall`, `startstopped` |

The judgement is made on the validated arguments (and, for one action, on [what Arcane answers](#when-it-depends-on-what-arcane-answers)), the same way on every surface, before elicitation, safe mode and the audit log see the call. A value is compared trimmed and without regard to letter case (`Kill` is `kill`), and a rule on a family of IDs, such as the `gitops-sync:<syncId>` children of a job, matches every value that starts with its prefix, compared the same way. A rule can also look at one key of an object argument, such as a setting in `body`: the key is matched exactly, as Arcane reads it, and a `body` that is not an object needs approval. Where no list of values can say it, as for a quadlet name that ends in `.kube`, the rule reads the argument itself, and a value it cannot read needs approval. Such a rule needs approval for an absent argument only when its text says "or is absent". An absent argument counts as the value Arcane uses by default, and a value the rule cannot compare fails safe: it needs approval. What does not change: such an action still carries `destructiveHint` (a hint must not promise less than a call can do), its individual tool keeps the `confirm` argument, read-only mode still hides it (it changes state either way), and its usage note and the [tool reference](/arcane-mcp/reference/tools/) say which values need `confirm`. A refused call says so, naming only the rules that call meets: "podman_pod.lifecycle is destructive when action is kill, as in this call". A rule met only because the value cannot be compared names that instead ("body.mode holds a value this check cannot compare", "body is not an object this check can look into"), never a value the call does not have. The approval question lists first the argument that made the call destructive (as `name=null` when it was passed as null), and every key of an object such a rule judged (a secret's value still shows as hidden).

### When it depends on what Arcane answers

One action needs more than its arguments: `container.lifecycle` with `stop` or `restart`, which on a Podman host can take a whole manifest down (see [above](#confirmation-of-destructive-actions)). The arguments are judged first. If they do not already need approval, the server reads what the call would reach:

1. **The container** (`containers:read`). Without a `PODMAN_SYSTEMD_UNIT` label, as on a Docker host, nothing else is read and the call runs. A label that names a `podman-kube@` unit asks. A `podman-compose@` unit does not, since Arcane leaves those alone.
2. **The quadlet list** (`podman-quadlets:list`), for any other label, because the unit of `web.kube` and that of `web.container` are both `web.service`. The unit of a `.kube` quadlet asks. That of another quadlet runs without asking, and so does a unit in no quadlet list.
3. **The pod list** (`podman-pods:list`), only when the quadlet list does not tell: Podman before 5.8 has none, one template quadlet breaks it on 5.8, the key may lack the permission, or two files make the same unit. A container that is in no pod and is not named like a manifest's service container (12 hexadecimal characters and `-service`) is no manifest's, and runs without asking. Any other asks.

When a read fails the way the stop itself would, the call fails with that error and its usual hint, nothing is asked, and the stop is not sent: no answer from Arcane (it is down, the name does not resolve, or the destination guard of HTTP endpoint mode refused the address), a credential Arcane refuses (401), or an answer about the whole environment (it does not exist, is disabled, or Arcane cannot reach its agent or Docker daemon). The error says that the action was not sent. When another read fails and the rest does not settle it, the call asks: the server says that it could not tell, which read failed, and the permission that read needs when Arcane refused its access (403, since the key may hold the stop's permission without the read's). A read that runs out of time asks as well, since Arcane may only be slow. The three reads together get at most 15 seconds. The refusal then says "may be destructive in this call" and not "is destructive in this call". A container Arcane does not find is not asked about, and the call returns Arcane's own 404.

A call with `confirm: true` is not checked outside safe mode, since the answer could not change anything, and the user's answer to the question is not checked again. In safe mode a confirmed call is checked, so that the preview is right.

What the check does not see:

- **A unit that plays a manifest and is no quadlet's** (written by hand, or whose quadlet file was removed): its containers do not ask.
- **It asks without need** in a few cases: a `.container` quadlet that joins a pod (`Pod=`) where the quadlet list cannot be read, a caller without `podman-pods:list` there, a container that has already exited, whose stop never reaches the unit, and a container somebody labeled `podman-kube@` by hand.
- **It is as fresh as its reads.** A container replaced between the read and the stop is not read again.
- **Other actions** that end or run such a unit are not checked: `podman_pod.lifecycle` with `stop`, and the start of a quadlet that depends on a `.kube` one, described above.

### Clients that support elicitation

When the client declared the elicitation capability (form mode) at initialization, a destructive call without `confirm: true` does not fail: the server asks the user directly, in the client's own interface, before anything reaches Arcane. The question names the action, what it acts on and what accepting means:

```text
Run volume.delete (Delete a volume) on volumeName="data", environmentId="0" (default), force=true?
This is destructive: it deletes or replaces state in Arcane and may not be reversible.
Accept to run it now, or decline to do nothing.
```

- **Accept** runs the action and returns its result as usual.
- **Decline** or **dismiss** returns a result that is not an error and says nothing was done, so the model does not retry on its own:

  ```text
  The user declined to run volume.delete (Delete a volume) when asked to confirm it.
  Nothing was done. Do not retry it unless the user asks again.
  ```

- The question shows what will be sent: every argument, first the one a rule of the table above found destructive (shown as `name=null` when passed as null, which other arguments passed as null are not), then required ones, then the environment (marked `(default)` when the call relies on it), at most six with `+N more` for the rest. Objects list their fields, at most four with `+N more`, but always every key such a rule judged, first (`body={trivyServerToken=(hidden), autoUpdate="true", ...}`), lists their length (`resourceIds=[3 items]`).
- Values are shown so they cannot rewrite the question: each string is folded onto one line, stripped of terminal sequences and control and bidi characters, cut at 80 characters and quoted, with any remaining invisible character escaped. File contents (`composeContent`, `envContent`…), the `value` of a global variable and strings over 200 bytes are shown as their size (`envContent=(124 bytes)`).
- A URL is shown without its login: `https://user:password@git.example.com/app.git` reads `https://git.example.com/app.git`. When the server cannot tell where the login ends, because an `@` comes after a `/`, `?` or `#`, it shows `https://(hidden)`, so that the question never names a host the URL does not. A webhook's URL (`webhookUrl`), whose path or query is the credential, shows only its scheme and host: `https://chat.example.com/(hidden)`.
- The value of an argument whose name suggests a credential (containing key, token, secret, password, recovery, credential or passphrase, such as `recoveryKey` or `stepUpToken`) is shown as `(hidden)`, and so are a few that carry one under another name: a secret's `data`, sign-in codes and what a browser sign-in carries (`refresh`, `secureRefresh`, `state`, `oidcState`). Environment variables, build arguments (`buildArgs`) and request headers (`customHeaders`) show their names or their number, never their values. Booleans are always shown (`rotateManagerToken=true` says what happens, not a secret), and names ending in `Id` or `Name` (`secretId`) identify something and are shown.
- `confirm: true` still skips the question: the model was told to ask the user before setting it.
- If the client does not answer within 5 minutes, or the elicitation request fails, the server falls back to the refusal below with a note saying why, and nothing runs.
- On protocol 2026-07-28 and later, where a server may not send requests of its own while serving a call, the question travels in the call's result as an input request (multi round-trip requests) and the client retries the call with the answer. The answer is bound to the action and its arguments: it does not approve a different call. What binds it is a keyed value, so whoever sees only the result cannot use it to test guesses of a hidden argument. When the server acts with an API key that Arcane generated, the value's key comes from that key and the Arcane URL, and any replica with the same ones accepts the answer. With a login (`ARCANE_USERNAME`, `ARCANE_PASSWORD`) or a static key an administrator chose (`ADMIN_STATIC_API_KEY`), which could be weak enough to guess from the value, its key is random and belongs to the running server process: another replica, or the same server after a restart, refuses the answer and runs nothing. What counts is the version the session speaks, not the one a client asks for: the `initialize` handshake never settles on 2026-07-28, so a client whose `initialize` asks for it speaks 2025-11-25 and is asked through elicitation/create, within the timeout above, even when its calls then claim 2026-07-28 in their `_meta` (over HTTP the SDK refuses such a call). So no call waits on a confirmation longer than that timeout, on any transport: the server either returns the question in the result or asks it itself within the timeout. A question returned in the result has no deadline of its own: the server is not waiting on it, and a retry that carries an accept runs the action whenever it comes.
- `ARCANE_MCP_ELICITATION=off` turns the question off; every client then gets the refusal.

### Clients without elicitation

Without the capability (or with elicitation turned off), the server answers:

```text
container.delete is destructive (Delete container). Nothing was done.
Repeat the call with confirm: true once the user has approved it.
```

The model then asks the user in the conversation and repeats the call with `confirm: true`.

### Notes that come with a confirmation

When a call does more than its arguments show, its action carries a note that is added, word for word and the same on every surface, to the confirmation question, to the refusal above and to the safe-mode preview (as `confirmNote`). It appears only for calls that need approval, and only when its condition holds:

| Action | Shown when | Note |
| --- | --- | --- |
| `updater.run` | `dryRun` and `automatic` are absent or `false` | The run also recreates containers that have a pending update but are kept out of automatic updates: those with the label com.getarcaneapp.arcane.updater=false, those in the autoUpdateExcludedContainers setting and, when the autoUpdateMode setting is include, those not included. This holds with or without resourceIds. Pass automatic=true to leave them alone. |
| `updater.container_update` | always | The container is updated even when it is kept out of automatic updates: by the label com.getarcaneapp.arcane.updater=false, by the autoUpdateExcludedContainers setting, or, when the autoUpdateMode setting is include, because it is not included. |
| `system.upgrade_job_start` | always | This upgrades Arcane on every environment environmentIds lists, and when it lists 0 the manager itself last, which restarts. Then every ID listed, as in `environmentIds: "259558cc", "0".` |
| `plugin.install` | always | The plugin is third-party native code. Installing it runs it inside the Arcane container of the manager and of every enabled agent, with the rights of that process: the permissions limit only its calls to Arcane's API. Approve it only if you trust this plugin and its author. The code comes from the registry at registryUrl when the call has both registryUrl and sha256, and otherwise from a package already on the manager. Anyone who reaches Arcane can open the paths in publicRoutes without a login, and a path that ends in / opens everything below it (/ alone opens the whole plugin). For a plugin that is already enabled, a call without sha256 ignores the grants listed here and applies those of Arcane's plugin settings file. Then those two arguments and every permission, background permission and public route the call grants. |
| `user.ldap_sync` | always | Arcane users that came from LDAP and are no longer in the directory are deleted, or disabled when the ldapSoftDeleteUsers setting is on. |

Arcane's manual updater runs ignore those opt-outs (since v2.17.1, and still in v3: only `automatic=true` honours them); the note keeps an approval from silently covering containers the user excluded. An upgrade job restarts the manager when it lists 0, and its note names every environment it upgrades, so the user approves the IDs and not a count. An LDAP sync reaches further than its arguments show, so its note says how far.

A note also repeats the arguments that decide what is approved, when the call gives them, because the question names at most six arguments and cuts long ones: `registryUrl` and `sha256` of `plugin.install`, `pluginId` and `method` of `plugin.call`, `jobId` of `job.run` and `job.run_lifecycle`, `image` of `container.edit`, `url` of `git_repository.update` and `registry.update`, `mode`, `repositoryId` and `branch` of `gitops.create`, `prune` of `swarm_stack.deploy`, `removeOverride` of `project.update`, `selectAll` of `backup.restore` and `volume_backup.restore`, and `id`, `enabled`, `allEnvironments`, `injectIntoContainers` and `environmentIds` of `variable.provider_update`. There a value, or each entry of a list, is shown up to 300 characters, enough for any host name, and the note says when something was left out. A URL loses its login but keeps the host a connection would use. When an `@` after the host leaves a doubt, the part of the URL that could hold a login is shown as `(hidden)`. A letter that is not ASCII, which can look like another one, is shown as its code point (`\u043e`).

## Hidden values and copied markers

`container.get` hides the values of the variables Arcane marks as secret (`secretEnvKeys`) unless the call passes `includeSecretValues: true`, and data resources hide more than that. In place of a hidden value the server writes a text of its own that says where to read it: `(hidden: container.get with includeSecretValues true shows it)` or `[redacted: use <action>]`. [What tool calls hide](/arcane-mcp/operations/security/#what-tool-calls-hide) says what is hidden and what is not.

An assistant that copies such an answer into a write would store that text over the real value. So a call to an action that changes something is refused when any of its arguments holds one of those texts, at any depth, whole or cut after its opening words. Nothing is sent to Arcane, the user is not asked to confirm, safe mode shows no preview, and the audit reason is `invalid_args`. The refusal names the argument, not its value:

```text
invalid params for container.edit: environment holds a marker this server writes in place of a value it hides, not the value itself. Nothing was done. Send the real value: container.get with includeSecretValues true returns those hidden in config.env, container.edit_config returns a container's whole environment, and any other marker names the action that returns the value.
```

- `container.edit` keeps the variables when `environment` is left out. To change one, start from the list `container.edit_config` returns, which has the real values.
- A file that really contains one of those texts, such as documentation of arcane-mcp, is refused too when it is sent as text. File content sent as `contentBase64` is not looked into, so it goes through.
- The check knows only this server's texts. It cannot see that a variable was left out of the list, or that the assistant wrote a mask of its own (`***`).
- Reads are not checked, since they write nothing.

## Read-only mode

`ARCANE_MCP_READ_ONLY=true` (or `--read-only`) removes every mutating action from the catalog before any surface is built. The assistant does not see them: they are not in `arcane_find_action` results, meta tool enums, the individual tool list or `arcane://tools`. If the model names one anyway, on the dynamic surface (`arcane_execute_action`) or the meta surface (`arcane_image` with action `prune`), it is told why it is unavailable (on the individual surface the tool simply does not exist, so the client gets its unknown-tool error and no audit record is written):

```text
action "image.prune" is not available: the server runs in read-only mode (ARCANE_MCP_READ_ONLY)
```

Use it for assistants that should observe and diagnose, never change. Pair it with an Arcane API key of a user whose role cannot write either, so the limit holds even outside this server.

## Safe mode

`ARCANE_MCP_SAFE_MODE=true` (or `--safe-mode`) keeps mutating actions visible but does not send them. A mutating call, after validation and confirmation, is answered with a preview of what would have been sent. The preview is an **error result** (`isError: true`) with no structured content, on every surface: the action did not run, so it produced none of the value its [output schema](/arcane-mcp/reference/output-schemas/) describes, and a client must not read the preview as the action's result. The tool keeps its output schema. gitlab-mcp-server answers the preview the same way on its individual tools, and as a success on its meta and dynamic tools, whose dispatch schema is open; arcane-mcp answers it as an error everywhere, so a preview reads the same on every surface.

The text renders the preview for the model and for people: a "Safe mode preview" heading, a bold **NOT EXECUTED** line, the request line, the query, whether the call is destructive and its [confirmation note](#notes-that-come-with-a-confirmation) if any, then the parameters and the body as JSON blocks:

```markdown
## Safe mode preview: Run container lifecycle action (container.lifecycle)

**NOT EXECUTED.** Safe mode is on (ARCANE_MCP_SAFE_MODE or --safe-mode): this mutating action was not sent to Arcane. Nothing changed.

- **Request**: `POST /api/agents/0/containers/web-1`
- **Query**: `action=restart`
- **Destructive**: no
```

JSON bodies (up to 2,000 characters) and query strings are included, with credential-like values (passwords, keys, tokens, a secret's `data`) shown as `(hidden)`, file contents and an inline Dockerfile as their size, a webhook's URL as its host and other URLs without their login, as in the confirmation question. Environment variables, build arguments and request headers keep their names and lose their values (`DB_PASSWORD=(hidden)`), and the Dockerfile instructions of `container.commit` (`changes`) are hidden whole. An object sent as JSON text is treated the same way. The server finds these values by the name of the argument and by the form of a URL, so any other text is shown as it was sent. A secret appears in the preview when it is written:

- inside a command (`--token=...`);
- in a label with an ordinary name, such as the user list of a proxy's basic authentication;
- in an option of a volume, secret or network driver, such as the `password=` that `volume.create` takes in `options` to mount a CIFS share;
- in a cache option of `image.build` (`cacheTo`, `cacheFrom`), such as the `secret_access_key=` of an S3 cache;
- in the path or the query of a URL that is not a webhook's.

Read actions run normally. Safe mode never asks the user through elicitation: a destructive call without `confirm: true` is refused exactly as on a client without elicitation, and with `confirm: true` it is previewed. Safe mode is useful for trying prompts against a production Arcane, and for reviewing what an assistant would do before granting it write access.

## Exclusions

`ARCANE_MCP_EXCLUDE_TOOLS` (or `--exclude-tools`) removes chosen actions, as a comma-separated list of any of:

| Entry | Removes |
| --- | --- |
| `image.prune` | one action, by canonical ID |
| `arcane_image_prune` | one action, by individual tool name |
| `swarm_node` | a whole domain |
| `arcane_swarm_node` | a whole domain, by meta tool name |

```bash
ARCANE_MCP_EXCLUDE_TOOLS=user,role,api_key,settings,volume.delete
```

Excluded actions disappear from every surface and from `arcane://tools`, exactly like read-only mode, and a call that names one on the dynamic or meta surface is answered with `excluded by the server configuration (ARCANE_MCP_EXCLUDE_TOOLS)`.

## Credentials and Arcane's own permissions

Everything above narrows what the server offers. The outer limit is always the Arcane credential: the server acts as the user who owns the API key, and Arcane enforces that user's roles on every request. Every action says what it needs in Arcane (a permission and where it must be granted, a global administrator, any signed-in caller or nothing; see [What an action needs in Arcane](/arcane-mcp/tool-surfaces/#what-an-action-needs-in-arcane)), and a 403 comes back with a hint that names the permission the action needs, the built-in roles that hold it and how an administrator grants it. Give the assistant a key from a user with the least role it needs: the tool reference lists the permission of every action.

The credential travels only where Arcane needs it. Public routes (login, token refresh, OIDC and passkey logins, version, health, app images and avatars) are called without it, since Arcane authenticates nobody there; `settings.public` keeps it, because Arcane checks the caller before forwarding to a remote environment. `environment.pair` and `notification.dispatch` send only the environment key passed in their `apiKey` parameter, never the server's, and `environment.enroll` sends only the enrollment token (and, when an agent re-enrolls, its agent token) passed in its parameters.

## Per-client API keys in HTTP mode

In Streamable HTTP mode one server can serve several people, each acting as themselves:

- A client may send its own Arcane key in the **`X-Arcane-API-Key`** header. The server then builds a separate Arcane client for that key (one per distinct key, reused across requests), and every action runs with that key's permissions.
- A per-client key is never mixed with the operator's session: when a client brings its own key, the server's `ARCANE_USERNAME`/`ARCANE_PASSWORD` are not used for that client.
- Without the header the server falls back to `ARCANE_API_KEY` (or the configured username and password). If none is configured, the request is refused — so a deployment with no server-wide credential serves only clients that bring their own.
- **`ARCANE_MCP_HTTP_TOKEN`** guards the endpoint itself: every request to `/mcp` must carry `Authorization: Bearer <token>`, compared in constant time. `/healthz` stays open for probes.
- **`ARCANE_MCP_HTTP_AUTH=apikey`** replaces both: the Bearer token is the caller's own Arcane key, checked against Arcane before it is served, with no shared token and no server-wide credential to fall back to. In both modes a client address that keeps failing authentication is refused for a while, and each key can be rate-limited. See [HTTP authentication](/arcane-mcp/configuration/#http-authentication).

The listener speaks plain HTTP; terminate TLS in front of it before the bearer token and Arcane keys cross any network you do not trust.

## Action deadline

Each action runs under an overall deadline, `ARCANE_MCP_ACTION_TIMEOUT` (`30m` by default, or `ARCANE_MCP_TIMEOUT` when that is longer; an explicit value shorter than `ARCANE_MCP_TIMEOUT` is refused at startup). Ordinary requests are already bounded by `ARCANE_MCP_TIMEOUT` (`60s`), which stays in force inside the deadline; the deadline catches what that does not: progress streams (image pull and build, project up, pull and redeploy), downloads and actions that make several requests. A call that runs out of time is cancelled and answered with an error that names the deadline; Arcane may still finish work it had already started, so check its state before retrying.

## Logs and audit trail

Logs go to standard error only, at `ARCANE_MCP_LOG_LEVEL` (`info` by default). Standard output carries the stdio protocol and nothing else.

Every tool call leaves one audit record at `info` level, on every surface:

```text
level=INFO msg="tool call" surface=meta tool=arcane_volume action=volume.delete outcome=ok confirmed=user duration=412ms
level=INFO msg="tool call" surface=dynamic tool=arcane_execute_action action=container.get outcome=error duration=35ms status=404 key=3f9a1c0b7e21
```

| Field | Meaning |
| --- | --- |
| `surface`, `tool`, `action` | Where the call arrived and the catalog action it resolved to (for a call refused as `read_only` or `excluded`, the withheld action; absent when the name matched no action) |
| `outcome` | `ok`, `error` (the action failed, or the read that decides whether it needs confirmation failed as the action would, and it was not sent), `refused` (not run), `declined` (the user said no), `previewed` (safe mode), `pending` (a confirmation question was sent in the result; the retried call leaves its own record), `panic` (the action panicked; the server's recovery answers the call and logs the panic) |
| `reason` | Why a call was refused or declined: `invalid_args`, `needs_confirmation`, `elicitation_failed`, `unknown_action`, `read_only` and `excluded` (an action read-only mode or `ARCANE_MCP_EXCLUDE_TOOLS` withholds), `bad_arguments`, `older_arcane` (the instance runs an Arcane release older than the action), `decline`, `cancel`; or why it failed: `action_deadline` (`ARCANE_MCP_ACTION_TIMEOUT`), `request_timeout` (one request's `ARCANE_MCP_TIMEOUT`), `cancelled` (the client cancelled) |
| `detail` | With `elicitation_failed`, why asking failed (the elicitation error, which can come from the client) |
| `destructive` | Only for an action whose confirmation depends on its arguments (see [When it depends on the arguments](#when-it-depends-on-the-arguments)): whether this call counted as destructive, also when the server [could not tell](#when-it-depends-on-what-arcane-answers). Absent when nothing judged the call: a refusal before that, a read that failed as the action would, and a `container.lifecycle` `stop` or `restart` sent with `confirm: true` outside safe mode |
| `confirmed` | How a destructive action that ran (including one that failed or panicked) was approved: `flag` (`confirm: true`) or `user` (elicitation); absent on previews. A `container.lifecycle` `stop` or `restart` sent with `confirm: true` logs `flag` whatever the container |
| `duration`, `status` | Time spent, including the wait for the user; Arcane's HTTP status when it answered with an error |
| `key` | In HTTP mode, a fingerprint of the Arcane API key the call ran with (the first 12 hex digits of its HMAC-SHA-256 under a key drawn when the process starts, so the log cannot confirm a guessed key, and a fingerprint matches only within one process), never the key |

Argument values are never logged. `ARCANE_MCP_AUDIT_LOG_ARG_NAMES=on` adds the names of the arguments passed (`args=containerId,force`); `ARCANE_MCP_AUDIT_LOG=off` turns the records off, as does a `ARCANE_MCP_LOG_LEVEL` above `info`.
