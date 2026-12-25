// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"iter"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/completions"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// The capability gate of -static: beside its actions, the server
// serves prompts, resources, resource templates and completions, and the
// live suite exercises each of them by name (test/e2e/suite
// capabilities_test.go keeps a table per kind and checks it against what
// the server lists). -static fails on a capability the server serves that
// no table of that file names (capabilityTables): a prompt by its name, a
// resource by its URI, a template by its URI template, a completion target as
// completions.Handler.Targets spells it ("prompt <name>: <argument>",
// "resource <template>: <variable>").

// capabilityInfo is what the server serves beside its tools, on the default
// surface and mode (read-only mode serves a subset).
type capabilityInfo struct {
	prompts, resources, templates, completions []string
}

// capabilityKinds names each kind in findings, with its list.
func (c capabilityInfo) kinds() []capabilityKind {
	return []capabilityKind{
		{"prompt", c.prompts},
		{"resource", c.resources},
		{"resource template", c.templates},
		{"completion target", c.completions},
	}
}

// capabilityKind is one kind of capability and the names served.
type capabilityKind struct {
	name  string
	names []string
}

// loadCapabilities lists the capabilities of a server on the real catalog.
func loadCapabilities() (capabilityInfo, error) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		return capabilityInfo{}, fmt.Errorf("capabilities: %w", err)
	}
	return capabilitiesOf(cat)
}

// capabilitiesOf lists the capabilities of a dynamic-surface server on cat,
// in memory, as a client sees them.
func capabilitiesOf(cat *actioncatalog.Catalog) (capabilityInfo, error) {
	ctx := context.Background()
	server, err := wiring.NewServer(cat, nil, wiring.Options{Surface: "dynamic"})
	if err != nil {
		return capabilityInfo{}, fmt.Errorf("capabilities: %w", err)
	}
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		return capabilityInfo{}, fmt.Errorf("capabilities: %w", err)
	}
	defer func() { _ = ss.Close() }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "audit_e2e_coverage", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		return capabilityInfo{}, fmt.Errorf("capabilities: %w", err)
	}
	defer func() { _ = cs.Close() }()
	var c capabilityInfo
	var errs [3]error
	c.prompts, errs[0] = collect(cs.Prompts(ctx, nil), func(p *mcp.Prompt) string { return p.Name })
	c.resources, errs[1] = collect(cs.Resources(ctx, nil), func(r *mcp.Resource) string { return r.URI })
	c.templates, errs[2] = collect(cs.ResourceTemplates(ctx, nil), func(r *mcp.ResourceTemplate) string { return r.URITemplate })
	if err = errors.Join(errs[:]...); err != nil {
		return capabilityInfo{}, fmt.Errorf("capabilities: %w", err)
	}
	if h := completions.New(cat, nil, completions.Options{}); h != nil {
		c.completions = h.Targets()
	}
	return c, nil
}

// collect is the name of every item of a listing.
func collect[T any](seq iter.Seq2[T, error], name func(T) string) ([]string, error) {
	var out []string
	for item, err := range seq {
		if err != nil {
			return nil, err
		}
		out = append(out, name(item))
	}
	return out, nil
}

// capabilityFile is the scenario file whose tables name the capabilities,
// and capabilityTables the package-level variables and constants there that
// hold them: a capability is named only by a string literal inside one of
// them, so a stray literal elsewhere in the suite names nothing.
const capabilityFile = "capabilities_test.go"

var capabilityTables = map[string]bool{
	"capPrompts": true, "capCompletions": true, "capTemplates": true,
	"capResources": true, "capGuides": true, "capManifest": true,
}

// suiteLiterals maps every string literal inside the capability tables of
// the suite's capabilityFile to where it is written (file:line).
func suiteLiterals(p *parsed) map[string][]string {
	out := map[string][]string{}
	for _, f := range p.files {
		if filepath.Base(p.fset.Position(f.Pos()).Filename) != capabilityFile {
			continue
		}
		for _, vs := range packageValues(f) {
			for i, name := range vs.Names {
				if capabilityTables[name.Name] && i < len(vs.Values) {
					tableLiterals(p.fset, vs.Values[i], out)
				}
			}
		}
	}
	return out
}

// packageValues returns the variables and constants f declares at package
// level, one specification each.
func packageValues(f *ast.File) []*ast.ValueSpec {
	var out []*ast.ValueSpec
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gd.Specs {
			if vs, isValue := spec.(*ast.ValueSpec); isValue {
				out = append(out, vs)
			}
		}
	}
	return out
}

// tableLiterals adds every string literal of a table's value to out.
func tableLiterals(fset *token.FileSet, value ast.Expr, out map[string][]string) {
	ast.Inspect(value, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		s, err := strconv.Unquote(lit.Value)
		if err != nil {
			return true
		}
		pos := fset.Position(lit.Pos())
		out[s] = append(out[s], fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line))
		return true
	})
}

// judgeCapabilities adds to r a finding for every capability in c that no
// table of the suite's capabilityFile in dir names, and a note with the
// totals.
func judgeCapabilities(r *staticResult, dir string, c capabilityInfo) error {
	files, err := parseDir(dir)
	if err != nil {
		return err
	}
	lits := suiteLiterals(files)
	total, named := 0, 0
	for _, k := range c.kinds() {
		for _, name := range slices.Sorted(slices.Values(k.names)) {
			total++
			if len(lits[name]) > 0 {
				named++
				continue
			}
			r.Findings = append(r.Findings, fmt.Sprintf("capability-unnamed: %s %q is served but no table of test/e2e/suite/capabilities_test.go names it: add it to its table there and exercise it", k.name, name))
		}
	}
	r.Notes = append(r.Notes, fmt.Sprintf("capabilities: %d/%d named (%d prompts, %d resources, %d resource templates, %d completion targets)",
		named, total, len(c.prompts), len(c.resources), len(c.templates), len(c.completions)))
	return nil
}

// staticCapabilities runs the capability gate for o: on the real catalog's
// server, or on o.capabilities in tests; a test catalog without
// capabilities has none to judge.
func (o options) staticCapabilities(r *staticResult) error {
	c := o.capabilities
	if c == nil {
		if o.catalog != nil {
			return nil
		}
		loaded, err := loadCapabilities()
		if err != nil {
			return err
		}
		c = &loaded
	}
	return judgeCapabilities(r, o.path(o.suite), *c)
}
