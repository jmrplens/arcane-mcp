---
title: Known limits
description: What arcane-mcp does not do, or does with a caveat, in one place — the calls that change things without asking, the values it does not hide, the Arcane releases it serves, credentials, streams, downloads, surfaces, deadlines and what is not measured yet — each with a link to the page that explains it.
---

The caveats of arcane-mcp are explained where each belongs: safety, security, troubleshooting, tool surfaces and testing. This page gathers them, one line each, with a link to the full explanation. None of them is a bug; a limit you meet that is not listed here may be one, so please [open an issue](https://github.com/jmrplens/arcane-mcp/issues).

## Calls that change things without asking

Destructive actions wait for approval (see [Confirmation of destructive actions](/arcane-mcp/safety/#confirmation-of-destructive-actions)). These writes do not, by design, although they can stop services or lose data:

- **`container.exec` and `container.attach`** run the command, or send the input, the caller names. Exclude them with `ARCANE_MCP_EXCLUDE_TOOLS` if the assistant should not have them.
- **`project.export` with `stopProject`** stops a running project while its volumes are read and starts it again before it answers.
- **`podman_quadlet.lifecycle` `start`** of a quadlet that depends on a `.kube` quadlet (`Requires=`, `Wants=` and the like) plays that quadlet's manifest: only a name that ends in `.kube` asks.
- **`podman_pod.lifecycle` `stop`** of the last running pod of a `.kube` quadlet or a `podman-kube@` unit ends the unit, which runs `podman kube down`.
- **`project.deploy` `up` on a GitOps-managed project** removes orphaned containers, as Arcane does on every deploy of such a project.

Read-only mode removes every write, and safe mode previews them instead of sending them (see [Read-only mode](/arcane-mcp/safety/#read-only-mode) and [Safe mode](/arcane-mcp/safety/#safe-mode)).

## Values it does not hide

- `container.get` hides only the variable values Arcane marks as secret. Other actions return real values because Arcane marks nothing in their answers, among them `project.get` (the whole `.env` file) and the Compose and service configurations (see [What tool calls hide](/arcane-mcp/operations/security/#what-tool-calls-hide)).
- Resources hide more than the actions they mirror: a field a resource leaves out is still returned by its action (see [What resources hide](/arcane-mcp/operations/security/#what-resources-hide)).
- Everything a call returns reaches the model's context, and the client may log it.

## Arcane releases

- Each release's catalog is generated from one Arcane release, the one the [changelog](/arcane-mcp/changelog/) names. Arcane 2.x is not served, an older Arcane 3.x is served as far as each action's `since` record allows, and a newer one is not checked: what it changed fails with Arcane's own error, and what it added is missing (see [Which Arcane versions are supported?](/arcane-mcp/faq/#which-arcane-versions-are-supported)).
- Plugins (Arcane v3.5.0, where they are a preview) can be listed, installed, called and removed, and `plugin.page_get` returns the source of a plugin's page, but the web addresses a plugin serves itself (`/api/plugins/{pluginId}/...`) are not reachable through the server: they are paths only the plugin knows, and a read could not be told from a delete. The method `$api` of `plugin.call` is refused: call the action of the operation instead (see [Confirmation of destructive actions](/arcane-mcp/safety/#confirmation-of-destructive-actions)).
- The SCIM protocol routes, with which an identity provider manages users and groups, accept only that provider's token and are not actions. `scim.config`, `scim.token_rotate` and `scim.token_revoke` set the connection up, and the `user` and `group` actions manage the accounts.
- `backup.restore` depends on the host: it works on hosts with cgroup v2 and can fail on cgroup v1 ones (see [Why are some actions not tested?](/arcane-mcp/faq/#why-are-some-actions-not-tested)).

## Credentials

- A few account operations (passkeys, multi-factor authentication, your own API keys) and some WebSocket actions need a logged-in session as well as the key, and an account that requires a second factor cannot log in through the server (see [Operations that need a logged-in session](/arcane-mcp/operations/troubleshooting/#operations-that-need-a-logged-in-session)).
- Over HTTP, the operator's login is never lent to a client that brings its own key, and with several instances no client gets it.
- The server has every right the credential has in Arcane, and no more: give it the key of a user with the smallest role that covers the work (see [Credentials and Arcane's own permissions](/arcane-mcp/safety/#credentials-and-arcanes-own-permissions)).

## Streams, files and deadlines

- Live streams (logs, stats, the event feed, a command's output) listen for at most 120 seconds and return what arrived, and some breaks in a stream cannot be told from its normal end (see [Live streams become bounded actions](/arcane-mcp/streams-and-files/#live-streams-become-bounded-actions)).
- Downloads are capped at `ARCANE_MCP_MAX_DOWNLOAD_BYTES` (4 MiB by default): text over the cap is cut, and a binary file over it comes back as metadata only (see [Downloads](/arcane-mcp/streams-and-files/#downloads)).
- An action that runs past `ARCANE_MCP_ACTION_TIMEOUT` (30 minutes by default) is cancelled, but Arcane may finish work it had started (see [A long call is cut off](/arcane-mcp/operations/troubleshooting/#a-long-call-is-cut-off)).

## Surfaces and results

- The `individual` surface registers %%actions%% tools, and some clients limit how many tools they send to the model (see [How to choose](/arcane-mcp/tool-surfaces/#how-to-choose)).
- A part of Arcane's answer that does not fit its tool's output schema is sent as `null` in `structuredContent`, with Arcane's value in the text (see [When a result still does not fit](/arcane-mcp/reference/output-schemas/#when-a-result-still-does-not-fit)).
- In safe mode a model may report a change as done although nothing was sent: the preview says **NOT EXECUTED** (see [A change was reported but nothing happened](/arcane-mcp/operations/troubleshooting/#a-change-was-reported-but-nothing-happened)).

## Not measured yet

- No real model has been measured with the [model evaluation](/arcane-mcp/testing/model-evaluation/) corpus: how well a given model uses the catalog is not published.
