// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command gen_actions writes the generated action declarations of every
// domain package under internal/tools from the vendored Arcane spec and the
// inventory files under api/.
//
// For each domain it writes internal/tools/<pkg>/zz_generated_actions.go,
// and the first time only, a hand-owned actions.go holding the domain's
// overlay. It also writes internal/tools/zz_generated_domains.go, which
// collects every domain's specs.
//
//	go run ./cmd/gen_actions          # write
//	go run ./cmd/gen_actions -check   # fail if anything is stale
package main

import (
	"bytes"
	"flag"
	"fmt"
	"go/format"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/cmd/internal/fileheader"
	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
)

const toolsDir = "internal/tools"

func main() {
	os.Exit(realMain(os.Args[1:], os.Stderr))
}

// realMain is main without the process, returning the exit code.
func realMain(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("gen_actions", flag.ContinueOnError)
	fs.SetOutput(stderr)
	check := fs.Bool("check", false, "report stale generated files instead of writing them")
	root := fs.String("root", ".", "repository root")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if err := run(*root, *check); err != nil {
		_, _ = fmt.Fprintln(stderr, "gen_actions:", err)
		return 1
	}
	return 0
}

type decl struct {
	ID, Domain, Action, OperationID string
	Method, Path                    string
	Title, Description              string
	Mutating, Destructive           bool
	Idempotent                      bool
	Extra                           bool
	ExtraKind                       string
	// Since is the first Arcane release of the action's routes, "" at the
	// floor (api/since.yaml, D49).
	Since string
}

func run(root string, check bool) error {
	inv, err := inventory.Load()
	if err != nil {
		return err
	}
	byDomain := declsByDomain(inv)
	out := &output{root: root, check: check}
	domains := inv.Domains()
	for _, domain := range domains {
		err = out.domain(domain, byDomain[domain])
		if err != nil {
			return err
		}
	}
	src, err := renderIndex(domains)
	if err != nil {
		return err
	}
	err = out.write(filepath.Join(toolsDir, "zz_generated_domains.go"), src)
	if err != nil {
		return err
	}
	if len(out.stale) > 0 {
		return fmt.Errorf("stale generated files (run go run ./cmd/gen_actions):\n  %s", strings.Join(out.stale, "\n  "))
	}
	return nil
}

// declsByDomain declares every OpenAPI operation but the allowlisted ones,
// and every extra (hand-written) action, grouped by domain.
func declsByDomain(inv *inventory.Inventory) map[string][]decl {
	byDomain := map[string][]decl{}
	for _, op := range inv.Operations() {
		m := inv.Mappings[op.ID]
		d := fromOperation(op, m)
		d.Since = inv.SinceOf(op.ID)
		byDomain[m.Domain] = append(byDomain[m.Domain], d)
	}
	for id, routes := range inv.ExtraActions() {
		r := routes[0]
		d := decl{
			ID: id, Domain: r.Domain, Action: r.Action, OperationID: r.ID,
			Method: r.Method, Path: r.Path, Extra: true, ExtraKind: r.Kind,
			Title:       "(hand-written)",
			Description: "(hand-written)",
		}
		ids := make([]string, len(routes))
		for i, rt := range routes {
			ids[i] = rt.ID
		}
		d.Since = inv.SinceOf(ids...)
		byDomain[r.Domain] = append(byDomain[r.Domain], d)
	}
	return byDomain
}

// output writes generated files under root or, in check mode, lists the
// ones that differ from what would be written.
type output struct {
	root  string
	check bool
	stale []string
}

// write writes one generated file (path is relative to the root).
func (o *output) write(path string, content []byte) error {
	full := filepath.Join(o.root, path)
	if o.check {
		old, err := os.ReadFile(filepath.Clean(full))
		if err != nil || !bytes.Equal(old, content) {
			o.stale = append(o.stale, path)
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil { //nolint:gosec // source tree directories are world-readable
		return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	if err := os.WriteFile(full, content, 0o644); err != nil { //nolint:gosec // generated sources are world-readable like the rest of the tree
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// domain writes one domain's generated declarations, and its hand-owned
// files when they do not exist yet: those are written once and never
// regenerated.
func (o *output) domain(domain string, decls []decl) error {
	sort.Slice(decls, func(i, j int) bool { return decls[i].ID < decls[j].ID })
	pkg := inventory.PackageName(domain)
	src, err := renderDomain(pkg, domain, decls)
	if err != nil {
		return fmt.Errorf("%s: %w", domain, err)
	}
	err = o.write(filepath.Join(toolsDir, pkg, "zz_generated_actions.go"), src)
	if err != nil {
		return err
	}
	for name, content := range map[string][]byte{
		"actions.go": renderOverlayScaffold(pkg, domain),
		"doc.go":     renderDoc(pkg, domain),
	} {
		rel := filepath.Join(toolsDir, pkg, name)
		if _, err = os.Stat(filepath.Join(o.root, rel)); !os.IsNotExist(err) {
			continue
		}
		if o.check {
			o.stale = append(o.stale, rel+" (missing)")
			continue
		}
		if err = os.WriteFile(filepath.Join(o.root, rel), content, 0o644); err != nil { //nolint:gosec // hand-owned source, world-readable like the rest of the tree
			return fmt.Errorf("write %s: %w", rel, err)
		}
	}
	return nil
}

func fromOperation(op *openapi.Operation, m inventory.Mapping) decl {
	d := decl{
		ID: m.ID(), Domain: m.Domain, Action: m.Action, OperationID: op.ID,
		Method: op.Method, Path: op.Path,
		Title:       firstNonEmpty(m.Title, op.Summary, op.ID),
		Description: firstNonEmpty(m.Description, op.Description, op.Summary, op.ID),
	}
	// GET and HEAD read (D10): a HEAD answers with a status and no body.
	d.Mutating = op.Method != http.MethodGet && op.Method != http.MethodHead
	if m.Mutating != nil {
		d.Mutating = *m.Mutating
	}
	d.Destructive = d.Mutating && (op.Method == http.MethodDelete || destructiveVerb(m.Action))
	if m.Destructive != nil {
		d.Destructive = *m.Destructive
	}
	if d.Destructive {
		d.Mutating = true
	}
	d.Idempotent = !d.Mutating || op.Method == http.MethodPut || op.Method == http.MethodDelete
	return d
}

// destructiveVerb reports actions whose name says they remove or
// irreversibly change state. api/actions.yaml overrides it either way.
func destructiveVerb(action string) bool {
	for w := range strings.SplitSeq(action, "_") {
		switch w {
		case "delete", "remove", "prune", "kill", "destroy", "restore", "purge", "reset", "wipe":
			return true
		}
	}
	return false
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func constName(action string) string {
	var b strings.Builder
	b.WriteString("Action")
	for part := range strings.SplitSeq(action, "_") {
		if part == "" {
			continue
		}
		b.WriteString(strings.ToUpper(part[:1]) + part[1:])
	}
	return b.String()
}

func renderDomain(pkg, domain string, decls []decl) ([]byte, error) {
	shared, err := newSharedLiterals(decls)
	if err != nil {
		return nil, fmt.Errorf("name the shared values: %w", err)
	}
	var b bytes.Buffer
	b.WriteString(fileheader.Go)
	fmt.Fprintf(&b, "// Code generated by cmd/gen_actions. DO NOT EDIT.\n\n")
	fmt.Fprintf(&b, "package %s\n\n", pkg)
	fmt.Fprintf(&b, "import \"github.com/jmrplens/arcane-mcp/v3/internal/toolutil\"\n\n")
	fmt.Fprintf(&b, "// Domain is the canonical domain of this package's actions.\nconst Domain = %q\n\n", domain)
	fmt.Fprintf(&b, "// Canonical action IDs.\nconst (\n")
	for _, d := range decls {
		fmt.Fprintf(&b, "\t%s = %q\n", constName(d.Action), d.ID)
	}
	fmt.Fprintf(&b, ")\n\n")
	shared.write(&b)
	writeHandWritten(&b, decls)
	fmt.Fprintf(&b, "// generatedSpecs returns the declarations derived from the Arcane spec\n// and api/actions.yaml. Operation and InputSchema are attached when the\n// catalog is built.\nfunc generatedSpecs() []toolutil.ActionSpec {\n\treturn []toolutil.ActionSpec{\n")
	for _, d := range decls {
		writeSpec(&b, d, shared)
	}
	fmt.Fprintf(&b, "\t}\n}\n")
	src, err := format.Source(b.Bytes())
	if err != nil {
		return nil, fmt.Errorf("format: %w\n%s", err, b.String())
	}
	return src, nil
}

// writeHandWritten writes the handWritten list of a domain: the actions
// whose routes are outside the OpenAPI document. Nothing for a domain
// without any.
func writeHandWritten(b *bytes.Buffer, decls []decl) {
	if !slices.ContainsFunc(decls, func(d decl) bool { return d.Extra }) {
		return
	}
	fmt.Fprintf(b, "// handWritten lists the actions this package must give a Handler and\n// InputSchema in its overlay: their routes are outside the OpenAPI document.\nvar handWritten = []string{\n")
	for _, d := range decls {
		if d.Extra {
			fmt.Fprintf(b, "\t%s, // %s %s (%s)\n", constName(d.Action), d.Method, d.Path, d.ExtraKind)
		}
	}
	fmt.Fprintf(b, "}\n\n")
}

// writeSpec writes the ActionSpec literal of one declaration, with the
// constants of shared for the path and the release that have one. An extra
// route has no title, description or flags here: its overlay writes them.
func writeSpec(b *bytes.Buffer, d decl, shared sharedLiterals) {
	fmt.Fprintf(b, "\t\t{\n")
	fmt.Fprintf(b, "\t\t\tID: %s, Domain: Domain, Action: %q,\n", constName(d.Action), d.Action)
	fmt.Fprintf(b, "\t\t\tOperationID: %q, Method: %q, Path: %s,\n", d.OperationID, d.Method, shared.expr(d.Path))
	if d.Since != "" {
		fmt.Fprintf(b, "\t\t\tSince: %s,\n", shared.expr(d.Since))
	}
	if !d.Extra {
		fmt.Fprintf(b, "\t\t\tTitle: %s,\n", strconv.Quote(d.Title))
		fmt.Fprintf(b, "\t\t\tDescription: %s,\n", strconv.Quote(d.Description))
		fmt.Fprintf(b, "\t\t\tMutating: %t, Destructive: %t, Idempotent: %t,\n", d.Mutating, d.Destructive, d.Idempotent)
	}
	fmt.Fprintf(b, "\t\t},\n")
}

func renderOverlayScaffold(pkg, domain string) []byte {
	src := fileheader.Go + fmt.Sprintf(`package %s

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// overlay refines the generated declarations of the %s domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{}

// Specs returns the %s domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
`, pkg, domain, domain)
	out, err := format.Source([]byte(src))
	if err != nil {
		panic(err)
	}
	return out
}

// renderDoc is the package comment of a domain package. It lives in a
// hand-owned file because linters ignore comments in generated files.
func renderDoc(pkg, domain string) []byte {
	return []byte(fileheader.Go + fmt.Sprintf("// Package %s holds the catalog actions of Arcane's %s domain: the\n// declarations generated in zz_generated_actions.go and the hand-written\n// overlay in actions.go.\npackage %s\n", pkg, domain, pkg))
}

func renderIndex(domains []string) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(fileheader.Go)
	fmt.Fprintf(&b, "// Code generated by cmd/gen_actions. DO NOT EDIT.\n\npackage tools\n\nimport (\n")
	fmt.Fprintf(&b, "\t\"github.com/jmrplens/arcane-mcp/v3/internal/toolutil\"\n\n")
	for _, d := range domains {
		fmt.Fprintf(&b, "\t%q\n", "github.com/jmrplens/arcane-mcp/v3/internal/tools/"+inventory.PackageName(d))
	}
	fmt.Fprintf(&b, ")\n\n// domainSpecs returns every domain package's declarations, by domain.\nfunc domainSpecs() map[string][]toolutil.ActionSpec {\n\treturn map[string][]toolutil.ActionSpec{\n")
	for _, d := range domains {
		fmt.Fprintf(&b, "\t\t%s.Domain: %s.Specs(),\n", inventory.PackageName(d), inventory.PackageName(d))
	}
	fmt.Fprintf(&b, "\t}\n}\n")
	src, err := format.Source(b.Bytes())
	if err != nil {
		return nil, fmt.Errorf("format domain index: %w", err)
	}
	return src, nil
}
