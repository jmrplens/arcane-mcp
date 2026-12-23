# jmrplens-arcane-mcp

**Not published yet.** This is the page the package will show on nuget.org from the first release on. Until then the id `jmrplens-arcane-mcp` is not this project's: do not install it, because whoever registers it first would receive your Arcane API key.

A [Model Context Protocol](https://modelcontextprotocol.io/) server that exposes every capability of [Arcane](https://github.com/getarcaneapp/arcane), the Docker management UI, as MCP tools: containers, images, Compose projects, volumes, networks, Swarm, environments, registries, templates and more.

An independent community project, not affiliated with or endorsed by the Arcane project.

This is a .NET tool whose command is the prebuilt static `arcane-mcp` binary (written in Go), not .NET code: a pointer package plus one package per runtime identifier (`linux-x64`, `linux-arm64`, `osx-x64`, `osx-arm64`, `win-x64`, `win-arm64`), the layout the .NET 10 SDK uses for platform-specific tools. `dnx` and `dotnet tool install` pick the package for your system and run the binary directly. Nothing is compiled, no .NET runtime runs while the server does, and nothing is downloaded beyond the two packages.

The package ids carry the owner prefix `jmrplens-`, as the PyPI distribution `jmrplens-arcane-mcp` does; the command keeps the name `arcane-mcp`. No package named `arcane-mcp` on NuGet belongs to this project.

mcp-name: io.github.jmrplens/arcane-mcp

## Run it

With the .NET 10 SDK or later:

```bash
ARCANE_URL=https://arcane.example.com ARCANE_API_KEY=… dnx jmrplens-arcane-mcp
```

In an MCP client:

```json
{
  "mcpServers": {
    "arcane": {
      "command": "dnx",
      "args": ["jmrplens-arcane-mcp"],
      "env": {
        "ARCANE_URL": "https://arcane.example.com",
        "ARCANE_API_KEY": "<your Arcane API key>"
      }
    }
  }
}
```

Pin a version (`dnx jmrplens-arcane-mcp@X.Y.Z`) for anything you depend on. `dotnet tool install -g jmrplens-arcane-mcp` puts an `arcane-mcp` command on your `PATH` instead. `dnx` reads its own options anywhere on the command line, so arguments meant for the server go after `--` (`dnx jmrplens-arcane-mcp -- --version`). When its standard input is not a terminal, as when an MCP client starts it, `dnx` installs the tool without asking first.

Over stdio it needs `ARCANE_URL` and an Arcane API key (`ARCANE_API_KEY`). It serves a low-token `dynamic` surface by default (two tools, `arcane_find_action` and `arcane_execute_action`); `ARCANE_MCP_TOOL_SURFACE=meta` or `individual` exposes one tool per domain or per action. `ARCANE_MCP_READ_ONLY=true` hides every action that changes anything and `ARCANE_MCP_SAFE_MODE=true` previews changes instead of making them; destructive actions always need confirmation. `ARCANE_MCP_HTTP_ADDR=:8080` serves Streamable HTTP on `/mcp` instead of stdio.

The Linux binaries are static, so the Linux packages work on musl (Alpine) too.

## Verify what you run

The binary in each runtime package is the release asset byte for byte (listed in the release's signed `checksums.txt`), so GitHub's build provenance attestation for it verifies the copy in the NuGet cache with the [GitHub CLI](https://cli.github.com/):

```bash
gh attestation verify ~/.nuget/packages/jmrplens-arcane-mcp.linux-x64/<version>/tools/any/linux-x64/arcane-mcp \
  -R jmrplens/arcane-mcp --signer-workflow jmrplens/arcane-mcp/.github/workflows/release.yml
```

## Links

- Documentation and every setting: <https://docs.jmrp.io/arcane-mcp/>
- Source, issues and releases: <https://github.com/jmrplens/arcane-mcp>
- Privacy: no telemetry, nothing stored; data goes only between your client, the server and your Arcane (<https://github.com/jmrplens/arcane-mcp/blob/main/PRIVACY.md>)

MIT licensed.
