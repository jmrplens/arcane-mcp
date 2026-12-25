// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/dynamic"
)

// Catalog figures written by hand ("461 actions in 52 domains", "every
// operation (442 in Arcane v2.17.1)", "52 meta-tools or 461 individual
// tools") drift when the catalog grows. The figure check finds them in the
// documents and in the registry and marketplace listings and holds each to
// the catalog it describes. A figure that is about something else (a
// client's tool limit, a measurement of a past run) is listed, with its
// reason, in figureAllowlist.

// figureKind is what a figure counts.
type figureKind string

const (
	kindActions       figureKind = "actions"
	kindPodmanActions figureKind = "Podman actions"
	kindDomains       figureKind = "domains"
	kindOperations    figureKind = "Arcane operations"
	kindTools         figureKind = "tools of a surface"
)

// counts is what the catalog holds, per kind; tools has one value per
// surface (dynamic, meta, individual).
type counts map[figureKind][]int

// catalogCounts counts cat and the Arcane operations of spec.
func catalogCounts(cat *actioncatalog.Catalog, spec *openapi.Spec) counts {
	actions, domains := len(cat.Actions()), len(cat.Domains())
	podman := 0
	for _, d := range cat.Domains() {
		if strings.HasPrefix(d, "podman") {
			podman += len(cat.ByDomain(d))
		}
	}
	dynamicTools := len([]string{dynamic.FindToolName, dynamic.ExecuteToolName})
	return counts{
		kindActions:       {actions},
		kindPodmanActions: {podman},
		kindDomains:       {domains},
		kindOperations:    {len(spec.Operations())},
		kindTools:         {dynamicTools, domains, actions},
	}
}

// figureRule finds one way of writing a figure: the first submatch is the
// number.
type figureRule struct {
	re   *regexp.Regexp
	kind figureKind
	// pages restricts the rule to Markdown pages (an example's JSON).
	pages bool
	// notSuffix skips a match that ends so: it is another rule's.
	notSuffix string
}

var figureRules = []figureRule{
	{re: regexp.MustCompile(`\b(\d+) (?:Podman actions|acciones de Podman)\b`), kind: kindPodmanActions},
	{re: regexp.MustCompile(`\b(\d+) (?:actions|acciones)\b(?: de Podman)?`), kind: kindActions, notSuffix: " de Podman"},
	{re: regexp.MustCompile(`\b(\d+) (?:domains|dominios)\b`), kind: kindDomains},
	{re: regexp.MustCompile(`\b(\d+) (?:Arcane )?(?:OpenAPI )?(?:operations|operaciones)\b`), kind: kindOperations},
	// "Every Arcane OpenAPI operation (442 in Arcane v2.17.1)", "cada
	// operación del documento OpenAPI de Arcane v2.17.1 (442)".
	{re: regexp.MustCompile(`(?i)\boperat(?:ion|ions)\b[^()"\x60\n]{0,45}\((\d+)\b|\boperaci(?:ón|ones)\b[^()"\x60\n]{0,45}\((\d+)\b`), kind: kindOperations},
	{re: regexp.MustCompile(`\b(\d+) (?:individual tools|herramientas individuales)\b`), kind: kindActions}, //nolint:misspell // Spanish: "herramientas individuales"
	{re: regexp.MustCompile(`\b(\d+) (?:meta-tools|meta-herramientas|metaherramientas)\b`), kind: kindDomains},
	{re: regexp.MustCompile(`\b(\d+)[ -](?:tools?|herramientas)\b`), kind: kindTools},
	{re: regexp.MustCompile(`(?:per domain|por dominio) \((\d+)\)|\b(\d+): (?:one|una) (?:per|por) (?:domain|dominio)\b|\b(\d+) (?:descriptions|descripciones)\b`), kind: kindDomains},
	{re: regexp.MustCompile(`(?:per action|por acción) \((\d+)\)|\b(\d+): (?:one|una) (?:per|por) (?:action|acción)\b`), kind: kindActions},
	{re: regexp.MustCompile(`"count": (\d+)`), kind: kindActions, pages: true},
}

// figureFinding is a figure the catalog does not hold.
type figureFinding struct {
	source string
	line   int
	phrase string
	kind   figureKind
	want   []int
}

func (f figureFinding) String() string {
	want := make([]string, len(f.want))
	for i, w := range f.want {
		want[i] = strconv.Itoa(w)
	}
	return fmt.Sprintf("%s:%d: figure %q: the catalog has %s %s", f.source, f.line, f.phrase, strings.Join(want, " or "), f.kind)
}

// releasedSection opens the section of a release in the changelog, whose
// figures are those of that release's catalog. The Unreleased section above
// it describes this one.
var releasedSection = regexp.MustCompile(`^## v\d`)

// scanFigures returns the figures in t that disagree with c.
func scanFigures(t text, c counts, allow func(source, phrase string) bool) []figureFinding {
	page := strings.HasSuffix(t.source, ".md") || strings.HasSuffix(t.source, ".mdx")
	var out []figureFinding
	for i, line := range currentLines(t) {
		for _, r := range figureRules {
			if r.pages && !page {
				continue
			}
			for _, phrase := range r.wrong(line, c[r.kind]) {
				if !allow(t.source, phrase) {
					out = append(out, figureFinding{source: t.source, line: i + 1, phrase: phrase, kind: r.kind, want: c[r.kind]})
				}
			}
		}
	}
	return out
}

// currentLines returns the lines of t that describe this catalog: all of
// them, but in a changelog those above the first released section, since
// releases are listed newest first and only history follows.
func currentLines(t text) []string {
	lines := strings.Split(t.body, "\n")
	if strings.HasSuffix(t.source, "/changelog.md") {
		if i := slices.IndexFunc(lines, releasedSection.MatchString); i >= 0 {
			return lines[:i]
		}
	}
	return lines
}

// wrong returns the phrases of line in which r reads a figure that is none
// of want.
func (r figureRule) wrong(line string, want []int) []string {
	var out []string
	for _, m := range r.re.FindAllStringSubmatch(line, -1) {
		n, ok := firstNumber(m[1:])
		if !ok || (r.notSuffix != "" && strings.HasSuffix(m[0], r.notSuffix)) || slices.Contains(want, n) {
			continue
		}
		out = append(out, m[0])
	}
	return out
}

// firstNumber is the first non-empty submatch, as a number.
func firstNumber(groups []string) (int, bool) {
	for _, g := range groups {
		if g != "" {
			n, err := strconv.Atoi(g)
			return n, err == nil
		}
	}
	return 0, false
}

// listings are the registry and marketplace descriptions, and the other
// files outside docs/ and the site that describe the server to people.
var listings = []string{
	"server.json", "plugin.json", ".plugin/plugin.json", "lhm.plugin.json", "glama.json", "mcp.json",
	"mcpb/manifest.json", "npm/arcane-mcp/package.json", "npm/arcane-mcp/README.md", "pypi/README.md",
	"nuget/README.md", "llms-install.md",
}

// llms.txt is not among them: cmd/gen_llms writes it from the catalog, per
// domain counts included, and make check holds it.

// listingTexts reads the listings that exist under root.
func listingTexts(root string) ([]text, error) {
	var out []text
	for _, rel := range listings {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel))) //nolint:gosec // repository files
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", rel, err)
		}
		out = append(out, text{source: rel, body: string(data)})
	}
	return out, nil
}

// generated reports a page written by a generator, whose figures its own
// check holds (the tool reference, the e2e coverage page, the capability
// inventory): its marker is near the top.
func generated(t text) bool {
	head := t.body
	if lines := strings.SplitN(head, "\n", 16); len(lines) == 16 {
		head = strings.Join(lines[:15], "\n")
	}
	return strings.Contains(head, "Generated by")
}

// figureAllowlist holds figures that are not catalog figures, with the
// reason, keyed by the phrase as written; "*" in sources allows it
// everywhere.
var figureAllowlist = map[string]struct {
	reason  string
	sources []string
}{
	"128 tools": {
		reason:  "VS Code's limit of tools per chat request, not a catalog figure",
		sources: []string{"site/src/content/docs/install/clients.mdx", "site/src/content/docs/faq.md"},
	},
	"128 herramientas": {
		reason:  "VS Code's limit of tools per chat request, not a catalog figure",
		sources: []string{"site/src/content/docs/es/install/clients.mdx", "site/src/content/docs/es/faq.md"},
	},
	"414 actions": {
		reason:  "the actions one validator run on Arcane v2.17.0 checked, a measurement of that run",
		sources: []string{"site/src/content/docs/reference/output-schemas.md"},
	},
	"414 acciones": {
		reason:  "the actions one validator run on Arcane v2.17.0 checked, a measurement of that run",
		sources: []string{"site/src/content/docs/es/reference/output-schemas.md"},
	},
	"455 actions": {
		reason:  "the actions the validator runs on Arcane v2.17.2 and v2.17.3 checked, a measurement of those runs",
		sources: []string{"site/src/content/docs/reference/output-schemas.md"},
	},
	"455 acciones": {
		reason:  "the actions the validator runs on Arcane v2.17.2 and v2.17.3 checked, a measurement of those runs",
		sources: []string{"site/src/content/docs/es/reference/output-schemas.md"},
	},
}

// figureAllowed reports whether phrase may appear in source.
func figureAllowed(source, phrase string) bool {
	e, ok := figureAllowlist[phrase]
	return ok && (slices.Contains(e.sources, "*") || slices.Contains(e.sources, source))
}

// openAPIDocument is the vendored Arcane document the catalog is built from;
// a variable so a test can hand over one that does not parse.
var openAPIDocument = api.OpenAPI

// parseSpec parses openAPIDocument.
func parseSpec() (*openapi.Spec, error) {
	spec, err := openapi.Parse(openAPIDocument)
	if err != nil {
		return nil, fmt.Errorf("parse the vendored OpenAPI document: %w", err)
	}
	return spec, nil
}
