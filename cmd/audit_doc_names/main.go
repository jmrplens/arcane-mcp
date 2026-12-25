// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command audit_doc_names checks that the action IDs and tool names written
// in prose exist. Without it, a renamed or removed action leaves its old name
// behind in a usage note, a guide, a prompt or a documentation page, and a
// model or a reader is sent to an action the server does not have.
//
// It reads two kinds of text:
//
//   - served prose: every action's Usage note, the workflow guides and the
//     prompts as each surface renders them, and the server instructions of
//     each surface;
//   - documents: README.md, docs/*.md and every page of the documentation
//     site (site/src/content/docs, English and Spanish, .md and .mdx), with
//     the text of its landing pages (site/src/data, .ts).
//
// In them it finds
//
//   - dotted action IDs, domain.action, whose domain is a catalog domain
//     (container.list): the ID must be a catalog action;
//   - tool names, arcane_<...> in lower case: the name must be a tool of some
//     surface (arcane_find_action, arcane_execute_action, arcane_<domain>,
//     arcane_<domain>_<action>).
//
// File names (image.png, settings.json) and host names (project.example.com)
// are not IDs. What is written on purpose and is not a catalog name is
// listed, with its reason, in allowlist.go.
//
// It also holds the catalog figures written by hand ("461 actions in 52
// domains", "442 operations", "52 meta-tools", "one tool per action (461)")
// in the documents and in the registry and marketplace listings (server.json,
// plugin.json, lhm.plugin.json, the package READMEs, llms.txt...) to the
// catalog and the vendored OpenAPI document; pages a generator writes are
// left to its own check (figures.go).
//
// Usage:
//
//	go run ./cmd/audit_doc_names            # exit 1 on any unknown name
//	go run ./cmd/audit_doc_names -root DIR  # another checkout
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/prompts"
	"github.com/jmrplens/arcane-mcp/v3/internal/resources"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/dynamic"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// names is what the catalog serves.
type names struct {
	domains map[string]bool
	ids     map[string]bool
	tools   map[string]bool
}

func catalogNames(cat *actioncatalog.Catalog) names {
	n := names{domains: map[string]bool{}, ids: map[string]bool{}, tools: map[string]bool{
		dynamic.FindToolName: true, dynamic.ExecuteToolName: true,
	}}
	for _, d := range cat.Domains() {
		n.domains[d] = true
		n.tools[actioncatalog.MetaToolName(d)] = true
	}
	for _, s := range cat.Actions() {
		n.ids[s.ID] = true
		n.tools[actioncatalog.IndividualToolName(s.ID)] = true
	}
	return n
}

// text is one piece of prose and where it comes from.
type text struct {
	source string // a file path, or "usage container.list"
	body   string
}

// finding is one unknown name.
type finding struct {
	source string
	line   int
	kind   string // "action ID" or "tool name"
	name   string
}

func (f finding) String() string {
	return fmt.Sprintf("%s:%d: unknown %s %q", f.source, f.line, f.kind, f.name)
}

var (
	// dotted is a candidate action ID: two snake_case words joined by a dot,
	// not part of a longer dotted or hyphenated token on the left.
	dotted = regexp.MustCompile(`(^|[^A-Za-z0-9_.\-@$])([a-z][a-z0-9_]*)\.([a-z][a-z0-9_]*)`)
	// toolName is a candidate tool name.
	toolName = regexp.MustCompile(`(^|[^A-Za-z0-9_\-./])(arcane_[a-z0-9_]+)`)
)

// fileExtensions follow a dot in file names that share a word with a domain
// (image.png, settings.json, project.yaml).
var fileExtensions = map[string]bool{
	"go": true, "md": true, "mdx": true, "yaml": true, "yml": true, "json": true, "png": true,
	"svg": true, "jpg": true, "webp": true, "ts": true, "js": true, "mjs": true, "sh": true,
	"txt": true, "toml": true, "env": true, "html": true, "css": true, "xml": true, "pem": true,
	"crt": true, "key": true, "log": true, "tar": true, "gz": true, "zip": true, "db": true,
	"sql": true, "conf": true, "ini": true, "lock": true,
}

// scan returns the unknown names in t.
func scan(t text, n names, allow func(source, name string) bool) []finding {
	var out []finding
	reference := strings.Contains(filepath.ToSlash(t.source), referencePages)
	for i, line := range strings.Split(t.body, "\n") {
		if reference {
			line = maskParamPath(line)
		}
		for _, id := range actionIDs(line, n.domains) {
			if !n.ids[id] && !allow(t.source, id) {
				out = append(out, finding{source: t.source, line: i + 1, kind: "action ID", name: id})
			}
		}
		for _, name := range toolNames(line) {
			if !n.tools[name] && !allow(t.source, name) {
				out = append(out, finding{source: t.source, line: i + 1, kind: "tool name", name: name})
			}
		}
	}
	return out
}

// actionIDs returns the words of line written as an action ID of one of
// domains, known or not: a file name or a longer dotted name is none.
func actionIDs(line string, domains map[string]bool) []string {
	var out []string
	for _, m := range dotted.FindAllStringSubmatchIndex(line, -1) {
		domain, action := line[m[4]:m[5]], line[m[6]:m[7]]
		if domains[domain] && !fileExtensions[action] && !continuesName(line[m[7]:]) {
			out = append(out, domain+"."+action)
		}
	}
	return out
}

// toolNames returns the words of line written as a tool name, known or not.
func toolNames(line string) []string {
	var out []string
	for _, m := range toolName.FindAllStringSubmatchIndex(line, -1) {
		name := line[m[4]:m[5]]
		if strings.HasPrefix(line[m[5]:], "*") || strings.HasPrefix(line[m[5]:], "<") || strings.HasSuffix(name, "_") {
			continue // a pattern: arcane_<domain>, arcane_container_*
		}
		out = append(out, name)
	}
	return out
}

// referencePages is where cmd/gen_tool_reference writes the tool reference
// (site/src/content/docs/{,es/}reference/tools/).
const referencePages = "reference/tools/"

// paramRow is a row of a parameter table of the tool reference, as
// cmd/gen_tool_reference's writeParams renders it: the parameter's path in
// backticks, its type, whether it is required ("yes", "no", "sí"), its
// default or allowed values, then its description. The path names input
// fields (auth.token, config.restartPolicy), never an action, even when
// its first segment is a domain's name, and the values are the schema's
// (an event type such as container.start). The description follows the
// help's rule (D59, docs/help-metadata.md): an action is named in
// backticks, and the catalog build checks those; any other dotted word in
// it is a value or a field (BuildKit's network.host entitlement), never an
// action ID.
var paramRow = regexp.MustCompile("^\\| `[^`]+` \\| (?:string|integer|number|boolean|array|object|any)(?: or (?:string|integer|number|boolean|array|object|any))* \\| (?:yes|no|sí) \\| ")

// maskParamPath blanks, in a reference parameter row, the path, the type,
// the values and the description's text outside backticks, so only the
// actions the description names in backticks are read; any other line is
// returned as it is. Blanking keeps the columns.
func maskParamPath(line string) string {
	m := paramRow.FindStringIndex(line)
	if m == nil {
		return line
	}
	// The values cell ends at the first pipe that is not escaped (a value
	// holding one is written \|).
	desc := len(line)
	for i := m[1]; i < len(line); i++ {
		if line[i] == '|' && line[i-1] != '\\' {
			desc = i + 1
			break
		}
	}
	out := []byte(strings.Repeat(" ", desc) + line[desc:])
	inCode := false
	for i := desc; i < len(out); i++ {
		if out[i] == '`' {
			inCode = !inCode
			continue
		}
		if !inCode {
			out[i] = ' '
		}
	}
	return string(out)
}

// continuesName reports a dotted word that goes on: a host name
// (project.example.com), a longer dotted path (image.list.foo) or a wildcard
// (container.*).
func continuesName(rest string) bool {
	if rest == "" {
		return false
	}
	if rest[0] == '*' || rest[0] == '-' {
		return true
	}
	return len(rest) > 1 && rest[0] == '.' && isWordByte(rest[1])
}

func isWordByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_'
}

// servedTexts is every piece of prose the server sends.
func servedTexts(cat *actioncatalog.Catalog) ([]text, error) {
	var out []text
	for _, s := range cat.Actions() {
		if s.Usage != "" {
			out = append(out, text{source: "usage " + s.ID, body: s.Usage})
		}
	}
	for _, surface := range []string{config.SurfaceDynamic, config.SurfaceMeta, config.SurfaceIndividual} {
		out = append(out, text{
			source: "instructions " + surface,
			body:   wiring.Instructions(wiring.Options{Surface: surface}, "0"),
		})
		for _, g := range resources.Guides {
			out = append(out, text{source: "guide " + g.Slug + " " + surface, body: resources.GuideText(g, surface)})
		}
		for _, p := range prompts.Served(cat) {
			body, err := promptText(cat, p, surface)
			if err != nil {
				return nil, fmt.Errorf("prompt %s: %w", p.Name, err)
			}
			out = append(out, text{source: "prompt " + p.Name + " " + surface, body: body})
		}
	}
	return out, nil
}

// promptText is the description of p and the messages it builds on surface,
// with a sample value for each of its arguments.
func promptText(cat *actioncatalog.Catalog, p prompts.Prompt, surface string) (string, error) {
	given := map[string]string{}
	for _, a := range p.Args {
		given[a.Name] = "x1"
		if a.Kind == prompts.KindSeverity {
			given[a.Name] = "HIGH"
		}
	}
	res, err := p.Build(cat, prompts.Options{Surface: surface}, given)
	if err != nil {
		return "", err
	}
	var body strings.Builder
	body.WriteString(p.Description)
	for _, m := range res.Messages {
		if b, encErr := m.Content.MarshalJSON(); encErr == nil {
			body.WriteString("\n" + string(b))
		}
	}
	return body.String(), nil
}

// siteTexts are the directories that hold the documentation site's prose,
// under site/src, with the file extensions it is written in.
var siteTexts = []struct {
	dir        string
	extensions []string
}{
	{"content/docs", []string{".md", ".mdx"}},
	{"data", []string{".ts"}},
}

// documentTexts reads README.md, docs/*.md and the site's texts under root.
func documentTexts(root string) ([]text, error) {
	var paths []string
	for _, pattern := range []string{"README.md", filepath.Join("docs", "*.md")} {
		m, err := filepath.Glob(filepath.Join(root, pattern))
		if err != nil {
			return nil, fmt.Errorf("glob %s: %w", pattern, err)
		}
		paths = append(paths, m...)
	}
	for _, site := range siteTexts {
		dir := filepath.Join(root, "site", "src", filepath.FromSlash(site.dir))
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() && slices.Contains(site.extensions, filepath.Ext(path)) {
				paths = append(paths, path)
			}
			return nil
		})
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("walk %s: %w", dir, err)
		}
	}
	sort.Strings(paths)
	out := make([]text, 0, len(paths))
	for _, p := range paths {
		data, readErr := os.ReadFile(p) //nolint:gosec // repository files
		if readErr != nil {
			return nil, fmt.Errorf("read %s: %w", p, readErr)
		}
		rel, _ := filepath.Rel(root, p)
		out = append(out, text{source: filepath.ToSlash(rel), body: string(data)})
	}
	return out, nil
}

// run audits root and reports every unknown name to out.
func run(root string, out io.Writer) (int, error) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		return 0, fmt.Errorf("build catalog: %w", err)
	}
	served, err := servedTexts(cat)
	if err != nil {
		return 0, err
	}
	docs, err := documentTexts(root)
	if err != nil {
		return 0, err
	}
	listed, err := listingTexts(root)
	if err != nil {
		return 0, err
	}
	spec, err := parseSpec()
	if err != nil {
		return 0, err
	}
	n, c := catalogNames(cat), catalogCounts(cat, spec)
	var findings []fmt.Stringer
	for _, t := range append(served, docs...) {
		for _, f := range scan(t, n, allowed) {
			findings = append(findings, f)
		}
	}
	for _, t := range append(docs, listed...) {
		if generated(t) {
			continue
		}
		for _, f := range scanFigures(t, c, figureAllowed) {
			findings = append(findings, f)
		}
	}
	w := bufio.NewWriter(out)
	for _, f := range findings {
		_, _ = fmt.Fprintln(w, f)
	}
	_ = w.Flush()
	return len(findings), nil
}

func cli(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("audit_doc_names", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "repository root")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	n, err := run(*root, stdout)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "audit_doc_names:", err)
		return 1
	}
	if n > 0 {
		_, _ = fmt.Fprintf(stderr, "audit_doc_names: %d unknown action ID(s) or tool name(s), or catalog figure(s) the catalog does not hold; fix the text, or list an intentional example in cmd/audit_doc_names/allowlist.go (names) or figures.go (figures)\n", n)
		return 1
	}
	return 0
}

// exit is os.Exit behind a variable so a test can reach main.
var exit = os.Exit

func main() { exit(cli(os.Args[1:], os.Stdout, os.Stderr)) }
