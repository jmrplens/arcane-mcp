# Installing arcane-mcp (guide for AI assistants)

arcane-mcp is an MCP server for [Arcane](https://github.com/getarcaneapp/arcane), the Docker management platform. It runs as a local stdio command started by the MCP client. These steps install it for a user; the full documentation is at <https://docs.jmrp.io/arcane-mcp/>, and [llms.txt](llms.txt) indexes it.

## 1. Ask the user for two values

- **`ARCANE_URL`**: the address of their Arcane server, for example `https://arcane.example.com` or `http://192.168.1.10:3552`.
- **`ARCANE_API_KEY`**: an Arcane API key, created in Arcane on the **Account** page (a personal key) or under **System → API Keys** (a key with its own grants). Every action runs with that key's permissions.

Never write the API key into a file that is committed to a repository. Put it in the client's own configuration, which stays on the user's machine, or let the client prompt for it.

Ask whether the assistant may change things in Arcane. If not, also set `ARCANE_MCP_READ_ONLY=true` (only read-only actions are served); `ARCANE_MCP_SAFE_MODE=true` instead turns every change into a preview. Destructive actions need `confirm: true`, or the user's answer in a client with MCP elicitation.

## 2. Choose how to run it

Look at <https://github.com/jmrplens/arcane-mcp/releases> first. **While it lists no version, build from source.** With git, `make` and Go 1.27.5 (an older Go fetches it with `GOTOOLCHAIN=go1.27.5`):

```bash
git clone https://github.com/jmrplens/arcane-mcp
cd arcane-mcp
make build
```

Use the absolute path of `dist/arcane-mcp` as the command, with no arguments. The commands below do not work until then.

Once it lists a version, use the first one the user's machine already has:

| Available | Command | Arguments |
| --- | --- | --- |
| Docker | `docker` | `run -i --rm -e ARCANE_URL -e ARCANE_API_KEY ghcr.io/jmrplens/arcane-mcp:latest` |
| Node.js 18+ | `npx` | `-y @jmrp.io/arcane-mcp` |
| Homebrew | `brew install jmrplens/tap/arcane-mcp`, then the command `arcane-mcp` | none |
| winget | `winget install --id jmrplens.arcane-mcp -e`, then the command `arcane-mcp` | none |

On PyPI and NuGet (which needs the .NET 10+ SDK) the package is `jmrplens-arcane-mcp`, from the first release on. Do not install that name while the Releases page is empty: it is not this project's until then, and whoever registers it first would receive the user's Arcane API key. Never fetch the unprefixed name `arcane-mcp` from PyPI: it belongs to an unrelated project, which would receive the key too.

Or, from the first release on, download the binary for the user's system from <https://github.com/jmrplens/arcane-mcp/releases/latest> (`arcane-mcp-<os>-<arch>`, `.exe` on Windows) and use its absolute path as the command.

With Docker, the container only receives the variables named with `-e`, and `ARCANE_URL` must be reachable from inside the container: `localhost` there is the container itself, so use the host's LAN name, `host.docker.internal` (Docker Desktop) or add `--network host` (Linux).

## 3. Add it to the client

Most clients take an entry of this shape in their MCP configuration (`mcpServers` in Claude Desktop, Cursor, Windsurf, Cline and others; VS Code uses `servers` in `.vscode/mcp.json`):

```json
{
  "mcpServers": {
    "arcane": {
      "command": "/absolute/path/to/arcane-mcp/dist/arcane-mcp",
      "args": [],
      "env": {
        "ARCANE_URL": "https://arcane.example.com",
        "ARCANE_API_KEY": "<the user's Arcane API key>"
      }
    }
  }
}
```

From the first release on, `command` and `args` can be those of the row chosen in step 2. Claude Code registers it with one command, which does not carry the key (the server reads it from the environment Claude Code runs in):

```bash
claude mcp add arcane --transport stdio -- /absolute/path/to/arcane-mcp/dist/arcane-mcp
```

The configuration of every client is at <https://docs.jmrp.io/arcane-mcp/install/clients/>.

## 4. Check it works

Restart or reload the client. The server offers two tools, `arcane_find_action` and `arcane_execute_action`. Ask it to list the Arcane environments: it finds the `environment.list` action and runs it. An error naming `ARCANE_URL` or a `401` from Arcane means the URL or the key is wrong; `arcane-mcp --help` (or the same `docker run` with `--help` at the end) lists every setting.
