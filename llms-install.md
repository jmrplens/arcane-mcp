# Installing arcane-mcp (guide for AI assistants)

arcane-mcp is an MCP server for [Arcane](https://github.com/getarcaneapp/arcane), the Docker management platform. It runs as a local stdio command started by the MCP client. These steps install it for a user; the full documentation is at <https://docs.jmrp.io/arcane-mcp/>, and [llms.txt](llms.txt) indexes it.

## 1. Ask the user for two values

- **`ARCANE_URL`**: the address of their Arcane server, for example `https://arcane.example.com` or `http://192.168.1.10:3552`.
- **`ARCANE_API_KEY`**: an Arcane API key, created in Arcane on the **Account** page (a personal key) or under **System → API Keys** (a key with its own grants). Every action runs with that key's permissions.

Never write the API key into a file that is committed to a repository. Put it in the client's own configuration, which stays on the user's machine, or let the client prompt for it.

Ask whether the assistant may change things in Arcane. If not, also set `ARCANE_MCP_READ_ONLY=true` (only read-only actions are served); `ARCANE_MCP_SAFE_MODE=true` instead turns every change into a preview. Destructive actions need `confirm: true`, or the user's answer in a client with MCP elicitation.

## 2. Choose how to run it

Use the first one the user's machine already has:

| Available | Command | Arguments |
| --- | --- | --- |
| Docker | `docker` | `run -i --rm -e ARCANE_URL -e ARCANE_API_KEY ghcr.io/jmrplens/arcane-mcp:latest` |
| Node.js 18+ | `npx` | `-y @jmrp.io/arcane-mcp` |
| uv | `uvx` | `--from jmrplens-arcane-mcp arcane-mcp` |
| .NET 10+ SDK | `dnx` | `jmrplens-arcane-mcp --yes` |
| Homebrew | `brew install jmrplens/tap/arcane-mcp`, then the command `arcane-mcp` | none |
| winget (not available yet) | `winget install --id jmrplens.arcane-mcp -e`, then the command `arcane-mcp` | none |

winget finds the package only once Microsoft's reviewers have merged its first version. Until then, use another row or, on Windows, the binary below.

On PyPI and NuGet the package is `jmrplens-arcane-mcp`. Never fetch the unprefixed name `arcane-mcp` from PyPI: it belongs to an unrelated project, which would receive the user's Arcane API key.

Or download the binary for the user's system from <https://github.com/jmrplens/arcane-mcp/releases/latest> (`arcane-mcp-<os>-<arch>`, `.exe` on Windows) and use its absolute path as the command.

With Docker, the container only receives the variables named with `-e`, and `ARCANE_URL` must be reachable from inside the container: `localhost` there is the container itself, so use the host's LAN name, `host.docker.internal` (Docker Desktop) or add `--network host` (Linux).

## 3. Add it to the client

Most clients take an entry of this shape in their MCP configuration (`mcpServers` in Claude Desktop, Cursor, Windsurf, Cline and others; VS Code uses `servers` in `.vscode/mcp.json`):

```json
{
  "mcpServers": {
    "arcane": {
      "command": "docker",
      "args": ["run", "-i", "--rm", "-e", "ARCANE_URL", "-e", "ARCANE_API_KEY", "ghcr.io/jmrplens/arcane-mcp:latest"],
      "env": {
        "ARCANE_URL": "https://arcane.example.com",
        "ARCANE_API_KEY": "<the user's Arcane API key>"
      }
    }
  }
}
```

Replace `command` and `args` with those of the row chosen in step 2; an option set in step 1 needs its value in `env` and, with Docker, its own `-e NAME` in `args`. Claude Code registers the server with one command, which does not carry the key (it is forwarded from the environment Claude Code runs in). This is the Docker row; for another one, put its command and arguments after `--`, such as `uvx --from jmrplens-arcane-mcp arcane-mcp`:

```bash
claude mcp add arcane --transport stdio -- docker run -i --rm -e ARCANE_URL -e ARCANE_API_KEY ghcr.io/jmrplens/arcane-mcp:latest
```

The configuration of every client is at <https://docs.jmrp.io/arcane-mcp/install/clients/>.

## 4. Check it works

Restart or reload the client. The server offers two tools, `arcane_find_action` and `arcane_execute_action`. Ask it to list the Arcane environments: it finds the `environment.list` action and runs it. An error naming `ARCANE_URL` or a `401` from Arcane means the URL or the key is wrong; `arcane-mcp --help` (or the same `docker run` with `--help` at the end) lists every setting.
