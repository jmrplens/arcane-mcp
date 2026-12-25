// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command gen_llms writes llms.txt, the llmstxt.org index an assistant reads
// to learn what arcane-mcp is, how to install it and where the
// documentation of each part lives.
//
// It is generated rather than hand-written because most of it is the
// catalog: the size quoted in the summary and one line per domain (its
// actions, how many change or delete something, its meta tool and its
// reference page) come from the compiled-in catalog, so the file follows
// every catalog change. The install lines and the documentation index are
// fixed here; every documentation link is checked against the site's pages,
// so a moved page fails the check instead of leaving a dead link.
// llms-install.md, the step-by-step installation guide for an assistant, is
// hand-written prose and only linked from here.
//
// It also writes llms-medium.txt and llms-full.txt, the references a model
// loads or searches (see references.go), and links them from llms.txt with
// their sizes. The documentation site publishes the three files at its
// root (site/scripts/copy-llms.mjs). Every file is printable ASCII.
//
//	go run ./cmd/gen_llms          # write the three files
//	go run ./cmd/gen_llms -check   # fail when one is stale (make check)
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/cmd/internal/served"
	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/domaindocs"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

const (
	outFile = "llms.txt"
	docs    = "https://docs.jmrp.io/arcane-mcp/"
	repo    = "https://github.com/jmrplens/arcane-mcp"
)

// overviewFiles holds the domains' overviews: domaindocs.Files, or a
// test's.
var overviewFiles fs.FS = domaindocs.Files

// page is a documentation link: its path under the site's base (also the
// content file it must exist as) and what it covers.
type page struct{ path, title, about string }

var docPages = []page{
	{"getting-started/", "Getting started", "what the server needs, building it, and a first client entry"},
	{"install/clients/", "Client setup", "the configuration of every MCP client, stdio and HTTP"},
	{"configuration/", "Configuration", "every environment variable and flag, HTTP mode, authentication, several Arcane instances"},
	{"tool-surfaces/", "Tool surfaces", "dynamic (default, two tools), meta (one tool per domain) and individual (one tool per action), and what each costs in context"},
	{"safety/", "Safety", "destructive actions and confirmation, read-only and safe modes, excluding tools"},
	{"known-limits/", "Known limits", "what the server does not do, or does with a caveat, each linked to its explanation"},
	{"streams-and-files/", "Streams and files", "logs, stats, terminal commands and downloads as bounded actions"},
	{"use-cases/", "Use cases", "example requests and the actions they map to"},
	{"reference/resources/", "Resources", "the arcane:// resources and workflow guides"},
	{"reference/prompts/", "Prompts", "the workflow prompts"},
	{"reference/output-format/", "Output format", "what the text of a result contains and leaves out, and the next steps it suggests"},
	{"reference/output-schemas/", "Output schemas", "the schema each tool's structured result follows"},
	{"operations/http-deployment/", "HTTP deployment", "one shared server: Docker Compose, reverse proxies, TLS, authentication, health checks"},
	{"operations/security/", "Security", "who holds which credential, how the HTTP transport is hardened, untrusted content, the audit log"},
	{"operations/troubleshooting/", "Troubleshooting", "each error as the server writes it, its cause and its fix"},
	{"faq/", "FAQ", "common questions and problems"},
	{"privacy/", "Privacy", "no telemetry; data flows only between the client, the server and Arcane"},
	{"architecture/", "Architecture", "the catalog, the three surfaces and how a call runs"},
	{"development/release/", "Releases", "every distribution channel, release verification, and the release process"},
}

func main() { os.Exit(cli(os.Args[1:], os.Stdout, os.Stderr)) }

func cli(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("gen_llms", flag.ContinueOnError)
	flags.SetOutput(stderr)
	check := flags.Bool("check", false, "fail when "+outFile+" is stale instead of writing it")
	root := flags.String("root", ".", "repository root")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := run(*root, *check, stdout); err != nil {
		_, _ = fmt.Fprintln(stderr, "gen_llms:", err)
		return 1
	}
	return 0
}

func run(root string, check bool, stdout io.Writer) error {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		return err
	}
	files, err := renderAll(root, cat)
	if err != nil {
		return err
	}
	var stale []string
	for _, f := range files {
		path := filepath.Join(root, f.name)
		if check {
			current, readErr := os.ReadFile(path) //nolint:gosec // repository files
			if readErr != nil || !bytes.Equal(current, f.content) {
				stale = append(stale, f.name)
				continue
			}
			_, _ = fmt.Fprintf(stdout, "%s is current\n", f.name)
			continue
		}
		if writeErr := os.WriteFile(path, f.content, 0o644); writeErr != nil { //nolint:gosec // a committed, world-readable file
			return fmt.Errorf("write %s: %w", f.name, writeErr)
		}
		_, _ = fmt.Fprintf(stdout, "wrote %s (%d bytes)\n", f.name, len(f.content))
	}
	if len(stale) > 0 {
		return fmt.Errorf("stale: %s (run go run ./cmd/gen_llms)", strings.Join(stale, ", "))
	}
	return nil
}

// generated is one file this command writes.
type generated struct {
	name    string
	content []byte
}

// renderAll builds llms-medium.txt, llms-full.txt and llms.txt, which links
// the other two with their sizes, and holds each to printable ASCII.
func renderAll(root string, cat *actioncatalog.Catalog) ([]generated, error) {
	overviews, err := domaindocs.Load(overviewFiles, cat)
	if err != nil {
		return nil, err
	}
	l, err := served.List(context.Background(), cat, config.SurfaceDynamic)
	if err != nil {
		return nil, err
	}
	version, err := os.ReadFile(filepath.Join(root, "VERSION")) //nolint:gosec // a repository file
	if err != nil {
		return nil, fmt.Errorf("read VERSION: %w", err)
	}
	v, arcane := strings.TrimSpace(string(version)), strings.TrimSpace(api.ArcaneVersion)
	medium := []byte(renderMedium(v, arcane, cat, overviews, l))
	full := []byte(renderFull(v, arcane, cat, overviews, l))
	index, err := render(root, cat, map[string]int{mediumFile: len(medium), fullFile: len(full)})
	if err != nil {
		return nil, err
	}
	files := []generated{{outFile, index}, {mediumFile, medium}, {fullFile, full}}
	if asciiErr := asciiOnly(files); asciiErr != nil {
		return nil, asciiErr
	}
	return files, nil
}

// asciiOnly fails on the first file that is not printable ASCII.
func asciiOnly(files []generated) error {
	for _, f := range files {
		if p := asciiProblem(f.name, string(f.content)); p != "" {
			return errors.New(p)
		}
	}
	return nil
}

// render builds llms.txt, refusing a link to a documentation page the site
// does not have.
func render(root string, cat *actioncatalog.Catalog, sizes map[string]int) ([]byte, error) {
	for _, p := range docPages {
		if !sitePageExists(root, p.path) {
			return nil, fmt.Errorf("%s links %s, which is not a page of the site", outFile, p.path)
		}
	}
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	w("# arcane-mcp\n\n")
	w("> MCP server for Arcane, the Docker management platform: every capability of Arcane's API (%d actions in %d domains) as tools for any MCP client, from one static Go binary or container image.\n\n",
		cat.Len(), len(cat.Domains()))
	w("It needs the URL of an Arcane server (`ARCANE_URL`) and an Arcane API key (`ARCANE_API_KEY`, created in Arcane on the Account page, or under System, API Keys for a scoped key); every action runs with that key's permissions. ")
	w("By default it serves two tools, `arcane_find_action` (search the catalog) and `arcane_execute_action` (run one action by ID); `ARCANE_MCP_TOOL_SURFACE=meta` or `individual` serves one tool per domain or per action. ")
	w("Destructive actions need confirmation, `ARCANE_MCP_READ_ONLY=true` hides every action that changes anything, and `ARCANE_MCP_SAFE_MODE=true` previews changes instead of making them. ")
	w("It speaks stdio by default and Streamable HTTP with `ARCANE_MCP_HTTP_ADDR`.\n\n")

	w("## Install\n\n")
	w("Any one of these is the server's command; pass `ARCANE_URL` and `ARCANE_API_KEY` in its environment. The step-by-step guide for an assistant is [llms-install.md](%s/blob/main/llms-install.md).\n\n", repo)
	w("- Container image: `docker run -i --rm -e ARCANE_URL -e ARCANE_API_KEY ghcr.io/jmrplens/arcane-mcp:latest` (ARCANE_URL must be reachable from inside the container)\n")
	w("- npm: `npx -y @jmrp.io/arcane-mcp`\n")
	w("- PyPI: `uvx --from jmrplens-arcane-mcp arcane-mcp` (the PyPI project named arcane-mcp is an unrelated one, never install it)\n")
	w("- NuGet (.NET 10+ SDK): `dnx jmrplens-arcane-mcp --yes`\n")
	w("- Homebrew (macOS, Linux): `brew install jmrplens/tap/arcane-mcp`, then `arcane-mcp`\n")
	w("- winget (Windows), not available yet: `winget install --id jmrplens.arcane-mcp -e`, then `arcane-mcp`, works only once Microsoft's reviewers have merged the first version. Use another channel until then\n")
	w("- Claude Desktop: the extension `arcane-mcp-<darwin|windows|linux>.mcpb` from [the latest release](%s/releases/latest)\n", repo)
	w("- Binaries for Linux, macOS and Windows (amd64, arm64): [the latest release](%s/releases/latest), verified by its signed `checksums.txt`\n", repo)
	w("- From source: `git clone https://github.com/jmrplens/arcane-mcp`, then `make build` in it (needs Go 1.27.5), and use the absolute path of `dist/arcane-mcp`\n\n")

	w("## Documentation\n\n")
	w("Every page below, and every page of the tool reference, is also served as Markdown: add `index.md` to its address.\n\n")
	for _, p := range docPages {
		w("- [%s](%s%s): %s\n", p.title, docs, p.path, p.about)
	}
	w("\n## Tool reference\n\n")
	w("One page per domain lists every action with its parameters and the Arcane routes it covers ([all domains](%sreference/tools/)). An action ID is `<domain>.<action>`; on the meta surface the domain's tool is `arcane_<domain>`.\n\n", docs)
	for _, domain := range cat.Domains() {
		if !sitePageExists(root, "reference/tools/"+domain+"/") {
			return nil, fmt.Errorf("the site has no reference page for the domain %s (run go run ./cmd/gen_tool_reference)", domain)
		}
		actions := cat.ByDomain(domain)
		var mutating, destructive int
		for _, a := range actions {
			if a.Mutating {
				mutating++
			}
			if a.Destructive {
				destructive++
			}
		}
		w("- [%s](%sreference/tools/%s/): %s; %d read-only, %d that change something (%d destructive)\n",
			domain, docs, domain, plural(len(actions), "action"), len(actions)-mutating, mutating, destructive)
	}
	w("\n## References for models\n\n")
	w("- [Medium reference](%s%s): every action in one line (kind, title, description, parameter names), the domain overviews, resources and prompts, without schemas; %s, small enough to load whole\n", docs, mediumFile, kb(sizes[mediumFile]))
	w("- [Full reference](%s%s): every action with its usage note, access, example, parameters and input and output schemas; %s, to search rather than load\n", docs, fullFile, kb(sizes[fullFile]))
	w("\n## Optional\n\n")
	w("- [Capabilities](%s/blob/main/docs/capabilities.md): every Arcane operation and the action that covers it\n", repo)
	w("- [Source](%s): the repository, issues and releases\n", repo)
	return []byte(b.String()), nil
}

// kb is a size for the links above: kilobytes rounded, or megabytes to a
// tenth from 1 MB.
func kb(n int) string {
	if n >= 1000*1000 {
		tenths := (n + 50*1000) / (100 * 1000)
		return fmt.Sprintf("about %d.%d MB", tenths/10, tenths%10)
	}
	return fmt.Sprintf("about %d KB", (n+500)/1000)
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// sitePageExists reports whether the site has a page at path (relative to
// its base, ending in a slash).
func sitePageExists(root, path string) bool {
	base := filepath.Join(root, "site", "src", "content", "docs", strings.TrimSuffix(path, "/"))
	for _, candidate := range []string{base + ".md", base + ".mdx", filepath.Join(base, "index.md"), filepath.Join(base, "index.mdx")} {
		if _, err := os.Stat(candidate); err == nil {
			return true
		}
	}
	return false
}
