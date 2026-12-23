# arcane-mcp

**Not published yet.** The commands on this page work from the first release on.

An [MCP](https://modelcontextprotocol.io/) server that exposes every capability of [Arcane](https://github.com/getarcaneapp/arcane), the Docker management UI, as Model Context Protocol tools: containers, images, Compose projects, volumes, networks, Swarm, environments, registries, templates and more, each Arcane API operation reachable as one catalog action.

An independent community project, not affiliated with or endorsed by the Arcane project.

- Source, issues and releases: <https://github.com/jmrplens/arcane-mcp>
- Documentation: <https://docs.jmrp.io/arcane-mcp/>
- The same image is published as `ghcr.io/jmrplens/arcane-mcp` and `docker.io/jmrplens/arcane-mcp`.

## Tags

| Tag | Meaning |
| --- | --- |
| `X.Y.Z` | One release; never moves |
| `X.Y` | The newest release of that minor line |
| `latest` | The newest release |

Each tag is a multi-platform image for `linux/amd64` and `linux/arm64`: a static binary on `gcr.io/distroless/static-debian13:nonroot`, running as a non-root user, with no shell. Pin a version tag (or a digest) in anything you depend on.

## Run it over stdio (an MCP client starts the container)

```json
{
  "mcpServers": {
    "arcane": {
      "command": "docker",
      "args": ["run", "-i", "--rm", "-e", "ARCANE_URL", "-e", "ARCANE_API_KEY", "jmrplens/arcane-mcp:latest"],
      "env": {
        "ARCANE_URL": "https://arcane.example.com",
        "ARCANE_API_KEY": "<your Arcane API key>"
      }
    }
  }
}
```

Keep `-i` and never add `-t`. `ARCANE_URL` must be reachable from inside the container: `localhost` there is the container itself, so use the host's name, `host.docker.internal` (Docker Desktop) or `--network host` (Linux).

## Run it as a Streamable HTTP server

```bash
export ARCANE_MCP_HTTP_TOKEN=$(openssl rand -hex 32)
docker run -d --name arcane-mcp -p 127.0.0.1:8080:8080 \
  -e ARCANE_URL=https://arcane.example.com \
  -e ARCANE_MCP_HTTP_ADDR=:8080 \
  -e ARCANE_MCP_HTTP_TOKEN \
  jmrplens/arcane-mcp:latest
```

Clients connect to `http://127.0.0.1:8080/mcp` with `Authorization: Bearer <token>` and their own Arcane key in `X-Arcane-API-Key`. `/healthz` answers while the process runs, `/readyz` once Arcane answers. Put a TLS-terminating reverse proxy in front of it for anything beyond localhost.

## Safety

Destructive actions need an explicit confirmation; `ARCANE_MCP_READ_ONLY=true` exposes only read-only actions and `ARCANE_MCP_SAFE_MODE=true` previews changes instead of making them. Every setting: <https://docs.jmrp.io/arcane-mcp/configuration/>

## Verify the image

Images are signed keyless with cosign by the release workflow and carry SLSA build provenance and SPDX SBOM attestations:

```bash
cosign verify jmrplens/arcane-mcp:X.Y.Z \
  --certificate-identity "https://github.com/jmrplens/arcane-mcp/.github/workflows/publish-image.yml@refs/tags/vX.Y.Z" \
  --certificate-oidc-issuer "https://token.actions.githubusercontent.com"
gh attestation verify oci://ghcr.io/jmrplens/arcane-mcp:X.Y.Z --repo jmrplens/arcane-mcp
```

The license and the third-party notices are in `/usr/share/licenses/arcane-mcp/` inside the image. MIT licensed.
