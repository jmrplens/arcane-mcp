# jmrplens-arcane-mcp

**Not published yet.** This is the page the package will show on PyPI from the first release on. Until then the name `jmrplens-arcane-mcp` is not this project's: do not install it, because whoever registers it first would receive your Arcane API key.

A [Model Context Protocol](https://modelcontextprotocol.io/) server that exposes every capability of [Arcane](https://github.com/getarcaneapp/arcane), the Docker management UI, as MCP tools: containers, images, Compose projects, volumes, networks, Swarm, environments, registries, templates and more.

An independent community project, not affiliated with or endorsed by the Arcane project.

This package carries the prebuilt static `arcane-mcp` binary in one wheel per platform (Linux, glibc or musl, macOS and Windows, on x86-64 and arm64), the way `ruff` and `uv` ship theirs: the installer picks the wheel for your system and puts the binary on your `PATH` as the `arcane-mcp` command. Nothing is compiled and nothing is downloaded at install time.

The distribution is named `jmrplens-arcane-mcp` because the name `arcane-mcp` on PyPI belongs to an unrelated project: do not install `arcane-mcp` from PyPI for this server. The command keeps the name `arcane-mcp`.

mcp-name: io.github.jmrplens/arcane-mcp

## Run it

With [uv](https://docs.astral.sh/uv/):

```bash
ARCANE_URL=https://arcane.example.com ARCANE_API_KEY=… uvx --from jmrplens-arcane-mcp arcane-mcp
```

In an MCP client:

```json
{
  "mcpServers": {
    "arcane": {
      "command": "uvx",
      "args": ["--from", "jmrplens-arcane-mcp", "arcane-mcp"],
      "env": {
        "ARCANE_URL": "https://arcane.example.com",
        "ARCANE_API_KEY": "<your Arcane API key>"
      }
    }
  }
}
```

`uvx --from jmrplens-arcane-mcp arcane-mcp` runs the binary itself, with no Python between your client and the server. The shorter `uvx jmrplens-arcane-mcp` (what the MCP Registry entry's `uvx` runtime hint implies) runs a small Python launcher of that name, which hands over to the same binary: it replaces itself with the binary on Linux and macOS, and stays as its parent on Windows.

Pin a version (`uvx --from jmrplens-arcane-mcp==X.Y.Z arcane-mcp`) for anything you depend on. `pipx install jmrplens-arcane-mcp`, `uv tool install jmrplens-arcane-mcp` or `pip install jmrplens-arcane-mcp` put the `arcane-mcp` command on your `PATH` instead; `pipx run --spec jmrplens-arcane-mcp arcane-mcp` runs it without installing, and `python -m arcane_mcp` runs the same binary.

Over stdio it needs `ARCANE_URL` and an Arcane API key (`ARCANE_API_KEY`). It serves a low-token `dynamic` surface by default (two tools, `arcane_find_action` and `arcane_execute_action`); `ARCANE_MCP_TOOL_SURFACE=meta` or `individual` exposes one tool per domain or per action. `ARCANE_MCP_READ_ONLY=true` hides every action that changes anything and `ARCANE_MCP_SAFE_MODE=true` previews changes instead of making them; destructive actions always need confirmation. `ARCANE_MCP_HTTP_ADDR=:8080` serves Streamable HTTP on `/mcp` instead of stdio.

## Verify what you run

The `arcane-mcp` command a wheel installs is the release binary byte for byte (listed in the release's signed `checksums.txt`), so GitHub's build provenance attestation for that release asset verifies it with the [GitHub CLI](https://cli.github.com/):

```bash
# pip, pipx or uv tool install: the command on your PATH is the binary
gh attestation verify "$(command -v arcane-mcp)" -R jmrplens/arcane-mcp \
  --signer-workflow jmrplens/arcane-mcp/.github/workflows/release.yml

# uvx: the binary sits in uv's cache, and the package says where
gh attestation verify "$(uvx --from jmrplens-arcane-mcp python -c 'import arcane_mcp; print(arcane_mcp.find_binary())')" \
  -R jmrplens/arcane-mcp --signer-workflow jmrplens/arcane-mcp/.github/workflows/release.yml
```

Each file on PyPI also carries PyPI's own publish attestation (PEP 740), shown on its page.

## Links

- Documentation and every setting: <https://docs.jmrp.io/arcane-mcp/>
- Source, issues and releases: <https://github.com/jmrplens/arcane-mcp>
- Privacy: no telemetry, nothing stored; data goes only between your client, the server and your Arcane (<https://github.com/jmrplens/arcane-mcp/blob/main/PRIVACY.md>)

MIT licensed.
