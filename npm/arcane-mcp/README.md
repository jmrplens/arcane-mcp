# @jmrp.io/arcane-mcp

**Not published yet.** The commands on this page work from the first release on.

A [Model Context Protocol](https://modelcontextprotocol.io/) server that exposes every capability of [Arcane](https://github.com/getarcaneapp/arcane), the Docker management UI, as MCP tools: containers, images, Compose projects, volumes, networks, Swarm, environments, registries, templates and more.

An independent community project, not affiliated with or endorsed by the Arcane project.

This package is a thin launcher. The server is a prebuilt static binary in a per-platform package (`@jmrp.io/arcane-mcp-<os>-<cpu>`, for Linux, macOS and Windows on x64 and arm64); npm installs only the one for your system, nothing is compiled and nothing is downloaded at install time.

## Run it

```bash
ARCANE_URL=https://arcane.example.com ARCANE_API_KEY=… npx -y @jmrp.io/arcane-mcp
```

In an MCP client:

```json
{
  "mcpServers": {
    "arcane": {
      "command": "npx",
      "args": ["-y", "@jmrp.io/arcane-mcp"],
      "env": {
        "ARCANE_URL": "https://arcane.example.com",
        "ARCANE_API_KEY": "<your Arcane API key>"
      }
    }
  }
}
```

Pin a version (`@jmrp.io/arcane-mcp@X.Y.Z`) for anything you depend on. `npm install -g @jmrp.io/arcane-mcp` puts an `arcane-mcp` command on your `PATH` instead.

Over stdio it needs `ARCANE_URL` and an Arcane API key (`ARCANE_API_KEY`). It serves a low-token `dynamic` surface by default (two tools, `arcane_find_action` and `arcane_execute_action`); `ARCANE_MCP_TOOL_SURFACE=meta` or `individual` exposes one tool per domain or per action. `ARCANE_MCP_READ_ONLY=true` hides every action that changes anything and `ARCANE_MCP_SAFE_MODE=true` previews changes instead of making them; destructive actions always need confirmation. `ARCANE_MCP_HTTP_ADDR=:8080` serves Streamable HTTP on `/mcp` instead of stdio.

- Documentation and every setting: <https://docs.jmrp.io/arcane-mcp/>
- Source, issues and releases: <https://github.com/jmrplens/arcane-mcp>
- Privacy: no telemetry, nothing stored; data goes only between your client, the server and your Arcane (<https://github.com/jmrplens/arcane-mcp/blob/main/PRIVACY.md>)

Every version is published from the release workflow with npm provenance; the binaries are the release's, listed in its signed `checksums.txt`.

mcp-name: io.github.jmrplens/arcane-mcp

MIT licensed.
