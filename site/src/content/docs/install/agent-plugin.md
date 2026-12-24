---
title: Agent plugin
description: Install arcane-mcp as a plugin in Claude Code, which asks for your Arcane URL and API key, or in a host of the Agent Plugins format, and learn how the key reaches the server.
---

The repository is itself a plugin: one that starts the container image `ghcr.io/jmrplens/arcane-mcp:latest` as an MCP server over stdio. Claude Code reads it from `.claude-plugin/`, and hosts of the vendor-neutral [Agent Plugins](https://agent-plugins.org/) format read `plugin.json` and `mcp.json` at the root. The image is not published until the first release; see [Installation](/arcane-mcp/install/overview/).

## Requirements

Docker, or a compatible runtime with a `docker` command, on the machine where the client runs, and an Arcane URL and [API key](/arcane-mcp/configuration/). `ARCANE_URL` is read inside the container, where `localhost` is the container itself: use the host's name, or `host.docker.internal` with Docker Desktop.

## Claude Code

Add the repository as a marketplace, then install the plugin from it:

```bash
claude plugin marketplace add jmrplens/arcane-mcp
claude plugin install arcane-mcp@jmrplens-arcane-mcp
```

The plugin has two settings, both required: the Arcane URL and the API key, a field marked sensitive, which Claude Code keeps apart from the ordinary settings. Enter them inside Claude Code, with `/plugin configure arcane-mcp@jmrplens-arcane-mcp`. The install command also takes them (`--config`), but a key typed there stays in your shell's history.

## Agent Plugins hosts

[The format's list of compatible clients](https://agent-plugins.org/compatible-clients) names the hosts, among them VS Code, Cursor, GitHub Copilot and Codex. Installing is each host's own step. In VS Code, for example, run **Chat: Install Plugin from Source** and give it `https://github.com/jmrplens/arcane-mcp`.

`mcp.json` has no place to ask for the key: the format expands only `${PLUGIN_ROOT}` and `${PLUGIN_DATA}` and leaves any other placeholder as text. The entry forwards each variable by name (`-e ARCANE_URL -e ARCANE_API_KEY`), which copies it from the environment the host starts `docker` in, and the format lets a host pass on, leave out or filter its own environment. So either:

- set `ARCANE_URL` and `ARCANE_API_KEY` where your host takes its environment from, and start it again; or
- skip the plugin and add the server to the client's own configuration, which has a place for the values: [Client setup](/arcane-mcp/install/clients/) has the entry for each one.

When neither variable arrives, the server refuses to start and names what is missing in the host's MCP log.

## Other settings

Both forms also forward the optional settings, such as `ARCANE_MCP_READ_ONLY`, `ARCANE_MCP_SAFE_MODE` and `ARCANE_MCP_TOOL_SURFACE`, when they are set in the environment the client runs in; an unset one is not passed and the server uses its default. [Configuration](/arcane-mcp/configuration/) describes each. To run a binary instead of the image, use the client's own entry rather than the plugin.

## Update and remove

The plugin runs the image tag `latest`, and `docker run` downloads an image only when it is missing, so refresh it yourself after a release:

```bash
docker pull ghcr.io/jmrplens/arcane-mcp:latest
```

In Claude Code, `claude plugin marketplace update jmrplens-arcane-mcp` and `claude plugin update arcane-mcp@jmrplens-arcane-mcp` bring a newer plugin. To remove it:

```bash
claude plugin uninstall arcane-mcp@jmrplens-arcane-mcp
claude plugin marketplace remove jmrplens-arcane-mcp
```

In another host, remove the plugin where you installed it.
