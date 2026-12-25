---
title: Changelog
description: What each arcane-mcp release brings, for the people who run it, starting with v3.0.0, the first release, and how later releases are recorded.
---

This page is for the people who install and run arcane-mcp. It describes each release by what it lets you do and what you may have to change, not commit by commit. The commit-level notes are on each [GitHub release](https://github.com/jmrplens/arcane-mcp/releases).

## Unreleased

### Arcane version

- Made for **Arcane v3.5.0** (v3.4.2 before). An older Arcane 3.x still works: the new actions are refused there with the release that added them, and the help names the main differences of an older release.
- **549 actions in 55 domains**: 13 new ones, and none removed or renamed.

### New actions

- **Plugins** (`plugin`, a preview in Arcane): list the plugins of an environment (`plugin.list`), read a plugin's page (`plugin.page_get`), run one of its commands (`plugin.call`), browse and change the registries (`plugin.store_list`, `plugin.registry_change`), import, install and uninstall (`plugin.import`, `plugin.install`, `plugin.uninstall`), and choose the plugin that signs visitors in (`plugin.sign_in_provider_set`). To leave these actions out, set `ARCANE_MCP_EXCLUDE_TOOLS=plugin` ([Safety](/arcane-mcp/safety/#confirmation-of-destructive-actions) names the other actions that reach a plugin).
- **SCIM** (`scim`): show the address and the token an identity provider needs (`scim.config`), and make or revoke that token (`scim.token_rotate`, which needs `ARCANE_USERNAME` and `ARCANE_PASSWORD`, and `scim.token_revoke`). The setting that turns SCIM on is `scimEnabled` of `settings.authentication_update`. The token is also in `api_key.list`: deleting it there with `api_key.delete` cuts the identity provider off, and the question says so.
- **`git_repository.credential_public_key`** gives the public key of a saved SSH credential, to register on the Git host.

### Confirmation

- Installing a plugin and running a plugin's command always ask, a first install included, because both run code written by a third party. `job.run` and `job.run_lifecycle` ask for a plugin's schedule too (a `jobId` that starts with `plugin-`). See [Safety](/arcane-mcp/safety/#confirmation-of-destructive-actions).
- The question now always shows the values that decide what is approved, however many arguments the call has: the registry and SHA-256 of a plugin, the command of `plugin.call`, the image of `container.edit`, the URL of a Git repository or a registry, and [a few more](/arcane-mcp/safety/#notes-that-come-with-a-confirmation).

### What Arcane v3.5.0 changes

- **Settings**: `settings.environment_update` refuses an environment's job intervals (`autoUpdateInterval`, `pollingInterval` and eight more). Change them with `job.schedules_update`.
- **Projects**: Arcane refuses to deploy or update the project it runs in (use `system.upgrade`), and to destroy or rename a project whose directory holds another one. `project.lifecycle` with `updateservices` leaves a service whose `pull_policy` is `never` on its local image. Compose files can use `${ARCANE_AGENT_NAME}`, the environment's name, and `${ARCANE_AGENT_IP}`, which for a remote environment is the address its agent's connection comes from.
- **GitOps**: a variable that a sync wrote and you delete stays deleted. `project.update` takes it out of the sync at once, and after an edit outside Arcane the next run does. An archived project is no longer written when its sync has `syncDirectory`.
- **Build workspace**: when a change of `build.workspace_update` fails, the ones before it are undone. It refuses to edit a file larger than the `projectWorkspaceMaxFileSizeMb` setting.
- **Images and containers**: `image.prune` removes images one by one, skips those Docker refuses and keeps Arcane's own helper images. The help now says what `until` compares (on Docker's classic image store the date the image was built, not when it was pulled) and that a base image with several tags can lose them all. `container.delete` with `volumes=true` also removes the backup policies of the named volumes it deletes.
- **Swarm**: a failed `swarm_stack.deploy` keeps the previous source, or none for a new stack. `swarm_stack.down` and `swarm_stack.force_update` on a stack with nothing to act on, and a change of a service's name or mode, are refused with 400 and the reason. `Labels` is optional when creating a config or a secret, and the lists take new sort keys.
- **Environments**: `environment.sync` also sends the plugins the manager distributes, and answers 503 with the reason when the agent cannot be reached. `environment.delete` also removes the variable providers scoped to that environment alone.
- **Notifications**: new keys `autoPriority` for ntfy, Gotify and Pushover and `insecureSkipVerify` for Matrix. For ntfy, `password: null` clears the stored password and a blank host means `ntfy.sh`.
- **Backups**: while S3 is off, retention keeps the S3 copies. The activity of a system backup that includes the manager also ends as failed when an agent could not be asked, although the manager's own backup succeeded, and that of a selection that matches no environment says so.
- **Clearer refusals**: an unknown repository ID in `git_repository.test`, `branches` and `browse_files` answers 404. A backup policy ID that is unknown or sent twice and an uploaded backup that is not a valid archive answer 400.
- **Your profile**: `auth.profile_update` takes the layout of the web interface's sidebar (`sidebarLayout`) and dashboard widgets that show a plugin.

### Better help and hints

- The help says whose permissions a webhook runs with: the current ones of the user or API key that created it, or that last changed the targets of a project or GitOps webhook. When that key is deleted or expires, or that user is deleted, disabled or left without the permission, `webhook.trigger` still answers accepted but the action does not run. Then set the targets of a project or GitOps webhook again with `webhook.update`, and delete any other webhook and create it again, with a key that lasts.
- A 403 that comes from Docker or a socket proxy, not from Arcane, says so instead of pointing to your Arcane permissions, with or without a reason in the answer.
- A 503 from a plugin that checks actions before they run names the plugin.

## v3.0.0 (2026-12-24)

The first release: an MCP server that gives an assistant every capability of [Arcane](https://github.com/getarcaneapp/arcane), the Docker management platform. The major version follows Arcane's, so there is no arcane-mcp 1.x or 2.x, nothing to upgrade from and nothing to migrate.

### Arcane version

- Made for **Arcane v3.4.2**, the release its catalog is generated from and tested against.
- An older Arcane 3.x works as far as its API allows: an action it does not have yet is refused with the release that added it. A newer one is not checked, and Arcane 2.x is not supported. A different major or minor version (3.3 or 3.5, for example) is logged as a warning at startup. See [Which Arcane versions are supported?](/arcane-mcp/faq/#which-arcane-versions-are-supported).

### What it can do

- **536 actions in 53 domains**: containers, images, Compose projects, volumes, networks, Swarm, Podman pods and quadlets, environments and agents, registries, templates, GitOps, builds, updates, backups, vulnerability scans, users, roles, settings, events and diagnostics. Each one is in the [tool reference](/arcane-mcp/reference/tools/), with its parameters and whether it changes or destroys anything.
- **Three [tool surfaces](/arcane-mcp/tool-surfaces/)** over the same actions: `dynamic` (the default: 2 tools that find and run an action, about 900 tokens), `meta` (53 tools, one per domain) and `individual` (536 tools, one per action).
- **[Live streams and long operations](/arcane-mcp/streams-and-files/)**: logs, stats, events and commands run in a container are read for a limited time and return what arrived. Image pulls, builds and deployments are followed to the end, with progress notifications for clients that ask for them.
- **[Prompts](/arcane-mcp/reference/prompts/), [resources](/arcane-mcp/reference/resources/) and [completions](/arcane-mcp/reference/completions/)**: seven step-by-step workflows, Docker state as JSON, four guides, and suggestions taken from your Arcane as you type.
- **Results and errors made to be acted on**: readable text beside the structured value, an [output schema](/arcane-mcp/reference/output-schemas/) on every tool, the Arcane permission each action needs, and errors that say what to check.

### Safety

- **Destructive actions need approval.** Without `confirm: true`, nothing runs until you accept: a client with MCP elicitation asks you directly, and any other gets a refusal that tells the model to repeat the call with `confirm: true` once you have approved it. With that argument the server asks nothing, whatever the client, and relies on the model having asked you. Some actions need approval only with the arguments that destroy or replace something. See [Safety](/arcane-mcp/safety/#confirmation-of-destructive-actions).
- **Read-only mode** removes every action that changes something, **safe mode** answers with a preview instead of running it, and **exclusions** hide chosen actions or whole domains.
- **Secrets**: previews, confirmation questions and refused calls hide credentials sent in the arguments meant for them, and `container.get` hides the variables Arcane marks as secret unless asked. Other results can contain secrets: see [What tool calls hide](/arcane-mcp/operations/security/#what-tool-calls-hide).
- **An audit record per call**, never with argument values. No telemetry, and nothing stored on disk ([Privacy](/arcane-mcp/privacy/)).

### Transports and authentication

- **stdio**, for a client that starts the server itself, and **Streamable HTTP** (`--http`), for remote or shared use, with sessions or stateless. See [HTTP deployment](/arcane-mcp/operations/http-deployment/).
- **To Arcane**: an API key, a username and password, or both. A few account operations accept only a logged-in session.
- **To the server over HTTP**: a shared bearer token, or each user's own Arcane API key as the bearer. With their own keys, users act with their own permissions in Arcane. Neither is required: with neither, anyone who reaches the address can use the server, with its own Arcane credential when it has one, so keep it on a trusted network. See [HTTP mode](/arcane-mcp/configuration/#http-mode).
- **Several Arcane instances** from one server, and an [endpoint mode](/arcane-mcp/configuration/#endpoint-mode) in which each client names its own Arcane. An HTTP server started without `ARCANE_URL` runs in that mode, open to whoever reaches it.
- **HTTP hardening**: TLS on the listener or a unix socket, allowed hosts and origins, limits on keys, sessions, requests and failed authentications, and health and readiness probes.

### Clients

[Client setup](/arcane-mcp/install/clients/) has the entries for Claude Desktop, Claude Code, VS Code, Cursor, Windsurf, Zed, Cline, Continue, LM Studio, Kiro, Gemini CLI, Codex, JetBrains AI Assistant and Goose. Any other client that speaks MCP over stdio or Streamable HTTP can use the server too.

### Packages

- The release is built as static binaries for Linux, macOS and Windows on amd64 and arm64, a container image for `linux/amd64` and `linux/arm64`, a Claude Desktop extension, an agent plugin that runs the image, and packages for npm, PyPI, NuGet, Homebrew and winget.
- [Installation](/arcane-mcp/install/overview/) compares the channels and says how to use each one. [winget](/arcane-mcp/install/winget/) follows later: its first version has to be merged by Microsoft's reviewers.
- On PyPI and NuGet the package is `jmrplens-arcane-mcp`. The PyPI project named `arcane-mcp` is an unrelated one.
- The release files come with a signed `checksums.txt`, an SBOM per binary and build provenance. See [Verifying a release](/arcane-mcp/operations/security/#verifying-a-release).

### Known limits

- Some writes that can stop a service or lose data run without asking, `container.exec` and `project.export` with `stopProject` among them.
- A manual `updater.run` also updates containers kept out of automatic updates, as Arcane does. Its confirmation says so, and `automatic: true` leaves them alone.
- Streams are read for at most 120 seconds, and downloads are capped at 4 MiB, a limit you can change.
- An account that requires a second factor cannot log in through the server: use an API key.
- No real model has been measured with the [evaluation](/arcane-mcp/testing/model-evaluation/) corpus yet.

[Known limits](/arcane-mcp/known-limits/) has the full list.

## How releases are recorded

This page is written by hand, in English and Spanish, and the GitHub release notes are generated.

- **Here**, every change you would notice (a new capability, a new setting, a different default, something that now stops the server at startup, a fix to behaviour you could see) is added under **Unreleased** in the same change that makes it. When a version is tagged, that section gets the version number and date as its heading (`## v3.0.0 (2026-12-24)`), and a new empty **Unreleased** starts above it; the release workflow refuses a tag whose version has no such section in either language. Changes that ask something of you (a setting renamed, a value now refused) go under a **Behaviour changes** heading at the top of the release's section.
- **On GitHub**, each release's notes are generated from the commit messages, grouped into features, fixes, security and documentation, with the assets and how to verify them.

Why both: the generated notes are complete but follow commits, which also cover tests, CI and internal work, and they are in English only. This site is bilingual, and someone deciding whether to upgrade needs a short summary by capability and a clear list of what they must change, which only a person can write well. The two are kept apart so that neither has to compromise.
