# Test data from other projects

The JSON schemas here are published by other projects. They are copied
unchanged, so that the tests in `test/release` can validate this project's
manifests offline. They are not part of the release binaries. This
repository's MIT licence does not cover them: each keeps the licence of its
project, whose text is beside it.

| File | Origin | Version | Licence |
| --- | --- | --- | --- |
| `winget/manifest.version.1.28.0.json`, `winget/manifest.installer.1.28.0.json`, `winget/manifest.defaultLocale.1.28.0.json` | [microsoft/winget-cli](https://github.com/microsoft/winget-cli), `schemas/JSON/manifests/v1.28.0/` | Manifest schema 1.28.0, as in tag `v1.30.320` | MIT, `LICENSE.winget-cli` |
| `mcpb-manifest-v0.3.schema.json` | [modelcontextprotocol/mcpb](https://github.com/modelcontextprotocol/mcpb), `schemas/` | Manifest schema 0.3, as in commit `d66d732877559cc1bb2f3621803cfa7d04c3af7c` | MIT and Apache-2.0, `LICENSE.mcp` |
| `server.schema.2025-12-11.json` | The [MCP Registry](https://github.com/modelcontextprotocol/registry), as published in [modelcontextprotocol/static](https://github.com/modelcontextprotocol/static), `schemas/2025-12-11/server.schema.json` | 2025-12-11, as in commit `0879d12c63893aad3899a36da0c159c09e689c39` of `static` | MIT and Apache-2.0, `LICENSE.mcp` |
| `agent-plugins/mcp.schema.json`, `agent-plugins/plugin.schema.json` | [agentplugins/agent-plugins-spec](https://github.com/agentplugins/agent-plugins-spec), `schemas/1.0.0/` | 1.0.0, as in tag `v1.0.0` | Apache-2.0, `LICENSE.agent-plugins` |

The licence texts are copied unchanged too:

- `LICENSE.winget-cli` is `LICENSE` of winget-cli at the tag above.
- `LICENSE.mcp` is `LICENSE` of mcpb at the commit above. The registry and
  static repositories have the same file, byte for byte. It says that the MCP
  projects are moving from MIT to Apache-2.0, and it holds both texts. The
  mcpb schema is older than that text: up to tag `v2.1.2` mcpb published it
  under MIT with the notice `Copyright 2025 Anthropic, PBC.`
- `LICENSE.agent-plugins` is `LICENSES/Apache-2.0.txt` of agent-plugins-spec at
  the tag above. Its `LICENSE.md` puts schemas under that licence.

`provenance/` holds files from the GitHub CLI, with a README and a licence text
of its own.

When you update a schema, compare its project's licence with the copy here and
correct this table in the same change.
