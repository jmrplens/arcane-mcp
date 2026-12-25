---
title: Directories and install buttons
description: The manifests MCP directories read, the one-click install buttons and how they are checked, and what the owner submits by hand to each listing.
---

Beyond the package channels (see [Releasing](/arcane-mcp/development/release/)), MCP clients and directories discover servers through a few manifests in the repository and through the install buttons in the README. The release workflow publishes the MCP Registry entry; most of the other listings below need one step by the owner, and each exists only once that step is done.

## The manifests

| File | Read by | Kept current by |
| --- | --- | --- |
| `server.json` | The MCP Registry (and the directories that mirror it) | `publish-registry.yml`, on every newest release ([MCP Registry](/arcane-mcp/development/release/#mcp-registry)) |
| `glama.json` | [Glama](https://glama.ai/mcp/servers): names `jmrplens` as the maintainer who may claim the listing | Hand-written; a test checks its shape |
| `plugin.json`, `mcp.json` | Agent Plugins 1.0 hosts (agent-plugins.org): the plugin and its MCP server, the container image with every variable `server.json` declares forwarded | Hand-written; `test/release` validates both against the vendored Agent Plugins schemas and holds the name, version (`VERSION`), description and links to the other manifests |
| `.plugin/plugin.json`, `.plugin/plugin.schema.json` | Hosts still on the older Open Plugins layout (a `logo` and `mcpServers: ./mcp.json`) | Hand-written; validated against its own schema and held equal to `plugin.json` |
| `.claude-plugin/plugin.json`, `.claude-plugin/marketplace.json` | Claude Code: the plugin, which asks for the Arcane URL and the API key and runs `mcp.json`'s container entry, and the marketplace `jmrplens-arcane-mcp` that offers it from this repository ([Agent plugin](/arcane-mcp/install/agent-plugin/)) | Hand-written; `test/release` holds the identity to `plugin.json`, the docker arguments to `mcp.json` and the two prompts to the required variables. Run `claude plugin validate .` after changing them |
| `lhm.plugin.json` | The [LobeHub Marketplace](https://lobehub.com/mcp): its capability badges come from the manifest's `tools`, `prompts` and `resources`, since it cannot introspect a binary or an image; `artifacts` and `deploymentOptions` name the image and the npm and PyPI packages and how to start each | `cmd/gen_lhm_manifest` writes the three arrays from a real `tools/list`, `prompts/list` and `resources/list` on the default surface; `make check` fails when they are stale. The rest is hand-written, and `test/release` holds the package names to `server.json` |
| `llms.txt` | Assistants and tools that read the [llms.txt](https://llmstxt.org/) index | `cmd/gen_llms` writes it from the catalog (one line per domain) and checks every documentation link against the site's pages; `make check` fails when it is stale |
| `llms-medium.txt`, `llms-full.txt` | Assistants and retrievers that follow `llms.txt`'s links: the medium reference lists every action in one line with the domain overviews (to load whole), the full one adds each action's usage note, access, example, parameters and schemas (to search) | `cmd/gen_llms` writes both from the catalog and `internal/domaindocs`, in printable ASCII; `make check` fails when they are stale, and the site's build copies the three `llms` files to its root (`site/scripts/copy-llms.mjs`) |
| `llms-install.md` | Assistants asked to install the server (the convention Cline introduced) | Hand-written |

Every description that quotes the catalog's size (`"<N> actions in <M> domains"`) is checked against the catalog, and every `version` against `VERSION`, so a release bumps them with `VERSION`.

## Install buttons

The README's install table has one-click buttons for VS Code and VS Code Insiders (which prompt for `ARCANE_URL` and, masked, for `ARCANE_API_KEY`), Cursor, LM Studio and Kiro (which register placeholders to edit), all registering the container image `ghcr.io/jmrplens/arcane-mcp:latest` with `-e ARCANE_URL -e ARCANE_API_KEY`, plus the three per-system `.mcpb` bundles for Claude Desktop and the Claude Code command. A button's configuration travels inside its URL, so no text search sees it, and each client reads it differently: VS Code's redirect and Kiro take percent-encoded JSON, Cursor and LM Studio base64, and VS Code alone takes prompt definitions, from a top-level `inputs` parameter beside `config` (insiders.vscode.dev forwards only `name`, that parameter and the entry's fields; prompts nested in `config` are dropped). `cmd/audit_install_buttons` (`make check`) reads every button in the README, `docs/`, `llms-install.md` and the site's sources by its endpoint's rules, and `mcp.json`, and holds them to a known endpoint and the name `arcane`, to the image `server.json` declares, to variables that `server.json` declares and `internal/config` reads (the two required ones always forwarded, the env block setting exactly the forwarded ones), to top-level prompts in VS Code (the key masked) and placeholders elsewhere, to one argument list for every button, and to `.mcpb` downloads from this repository's releases that `server.json` declares.

## Package names

A registry gives a name to whoever claims it first, and the PyPI project named `arcane-mcp` belongs to an unrelated project: a page that told a reader to fetch that name with `uvx` would run someone else's code with their Arcane API key in its environment. `cmd/audit_package_names` (`make check`) therefore reads the repository's text files, whatever their extension and without one too: those git tracks and the new ones it would add, not the ones it ignores, and not `testdata` folders, `_test.go` files, the audit's own folder or files with a NUL byte. In them it looks for the package names handed to an installer or runner: `uvx`, `uv tool`, `uv run --with`, `uv pip install`, `pipx`, `pip install`, `dnx`, `dotnet tool`, `npx`, `bunx`, `npm install` and `npm exec`, `pnpm` and `yarn` (`dlx` and `add`), `brew install` and `winget install`, with the values of `--from`, `--with`, `--spec`, `--package` and `--id`. It also reads the names in registry addresses and badges (pypi.org, nuget.org and its flat container, `~/.nuget/packages`, npmjs.com and the npm registry, shields.io, and images on ghcr.io, docker.io and quay.io).

A command line may go on after a backslash at the end of a line. After an option the audit does not know, the next word may be its value or the package, so it reads that word and the one after it. A client entry counts when its `command` is `uvx`, `dnx`, `npx`, `bunx` or `pipx` and `args` is the next key, in JSON, TOML or YAML (a list in brackets or one item a line); a quoted argument is one, with the commas and brackets in it. It does not read a command split in another way (PowerShell's backtick, a command and its arguments in one array), an entry whose `args` come before `command` or after another key, what follows a bare `--`, or a name built from a variable.

Every name that contains `arcane` (for an image, `arcane-mcp`) must be one this project publishes:

- the PyPI distribution `server.json` declares, compared the way PyPI normalises names;
- the NuGet tool and its six runtime packages (`<id>.<rid>`);
- the npm launcher and its six platform packages (`<id>-<platform>`);
- the images;
- a formula of a tap under the owner's GitHub account (`jmrplens/tap/arcane-mcp`, or the local tap `scripts/check-homebrew-formula.sh` creates);
- the winget identifier `jmrplens.arcane-mcp`.

`npx --no-install` runs what is installed beside it and fetches nothing, so it is not judged. `server.json`'s own names must sit in a namespace the owner holds: the npm scope `@jmrp.io/`, the `jmrplens` namespace of the image registries and, on PyPI and NuGet, which have no namespaces, the prefix `jmrplens-`.

## Badges in the README

The row at the top of the README answers what a reader checks first: the release, CI, SonarCloud's coverage and quality gate, and the OpenSSF Scorecard. The **Packages and listings** section, near the end, holds one row for the packages and one for the directories: Glama, LobeHub and the Grok Build Directory.

A badge shows only once the page it links to exists: one for a listing that does not exist renders as an error. LobeHub and the Grok Build Directory refuse automated requests, so open their pages in a browser to check. Until the page exists, the badge waits in an HTML comment, as those of pkg.go.dev and MCP Toplist do above the packages. The SonarCloud badges read the analysis of `main` that `sonar.yml` publishes without a stored token, and the Scorecard badge reads the results that `scorecard.yml` publishes on every push to `main` and once a week.

## Listings the owner submits

The text of a listing on a website (its description, with the counts it quotes) is refreshed by hand from time to time, not at each release.

Once a listing has its own page, add its address to `PAGES` in `site/src/lib/structured-data.mjs`: this site's [structured data](/arcane-mcp/testing/#the-documentation-sites-structured-data) says that page is about the same software.

1. **MCP Registry:** nothing to do; `publish-registry.yml` publishes every newest release.
2. **[Glama](https://glama.ai/mcp/servers/jmrplens/arcane-mcp):** Glama created the listing by itself. It was then claimed, signed in to GitHub as `jmrplens` (Glama checks the claim against `glama.json`), and given a build configuration, with which Glama starts the server and scores it. The README's badge shows that score.
3. **[LobeHub Marketplace](https://lobehub.com/mcp/jmrplens-arcane-mcp):** the first listing was made from a machine with Node.js 22 or later, with `npx -y @lobehub/market-cli@0.3.0 login`, `npx -y @lobehub/market-cli@0.3.0 github connect` (both interactive) and `npx -y @lobehub/market-cli@0.3.0 plugin publish https://github.com/jmrplens/arcane-mcp`. It needs that version: the GitHub connection 0.0.50 asks for no longer publishes. After each later release, `make publish-lobehub` (it checks the manifest and runs `plugin update`). The listing is `jmrplens-arcane-mcp`.
4. **[Grok Build Directory](https://grok-build.directory/plugins/arcane-mcp):** the new home of Cursor Directory. The repository was submitted there, signed in with GitHub.
5. **MCP Toplist:** it lists servers from the MCP Registry, so the first registry publish should be enough; show its badge once the server's page there opens (the badge image can answer before the page does).
6. **Claude Desktop's extension directory:** a separate submission form for the `.mcpb` extension. It asks for a privacy policy ([Privacy](/arcane-mcp/privacy/)) and for test credentials: a reachable Arcane and an API key the reviewers can use. Whether to run such an Arcane, and what that key may do (a read-only key on a throwaway instance), is the owner's decision; until then, the extension is offered from the releases only.
