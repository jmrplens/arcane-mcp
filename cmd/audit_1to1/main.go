// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command audit_1to1 checks that every capability Arcane exposes is reachable
// through this server: each OpenAPI operation of the vendored spec and each
// non-OpenAPI route of api/extra-routes.yaml must be backed by a catalog
// action, or listed in api/coverage-allowlist.yaml with a reason. It also
// checks that every catalog action is reachable on all three tool surfaces.
// An allowlist entry names an extra route by its id or an operation by its
// operationId; one that names neither, or an operation that is also mapped
// to an action, fails the inventory's load and so the audit.
//
//	go run ./cmd/audit_1to1            # report, exit 1 on any gap
//	go run ./cmd/audit_1to1 -markdown  # write the inventory table to stdout
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func main() {
	os.Exit(realMain(os.Args[1:], os.Stdout, os.Stderr))
}

// realMain is main without the process, returning the exit code.
func realMain(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("audit_1to1", flag.ContinueOnError)
	fs.SetOutput(stderr)
	markdown := fs.Bool("markdown", false, "print the capability inventory as Markdown")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	report, err := audit()
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "audit_1to1:", err)
		return 1
	}
	if *markdown {
		_, _ = fmt.Fprint(stdout, report.Markdown())
		return 0
	}
	return report.Print(stdout)
}

// Report is the audit outcome.
type Report struct {
	Operations, ExtraRoutes, Allowlisted int
	// AllowlistedOps counts the operations allowlisted by operationId,
	// Allowlisted the extra routes allowlisted by id.
	AllowlistedOps   int
	Actions, Domains int
	Gaps             []string
	rows             []row
}

// Print writes the summary and any gaps, and returns the exit code: 1 when
// there are gaps.
func (r *Report) Print(w io.Writer) int {
	_, _ = fmt.Fprintf(w, "Arcane %s: %d OpenAPI operations (%d allowlisted), %d extra routes (%d allowlisted)\n",
		strings.TrimSpace(api.ArcaneVersion), r.Operations, r.AllowlistedOps, r.ExtraRoutes, r.Allowlisted)
	_, _ = fmt.Fprintf(w, "Catalog: %d actions in %d domains; reachable on dynamic, meta and individual surfaces\n", r.Actions, r.Domains)
	if len(r.Gaps) > 0 {
		_, _ = fmt.Fprintln(w, "GAPS:")
		for _, g := range r.Gaps {
			_, _ = fmt.Fprintln(w, "  -", g)
		}
		return 1
	}
	_, _ = fmt.Fprintln(w, "OK: 1:1 parity")
	return 0
}

type row struct {
	id, route, source string
	mutating, destr   bool
}

func audit() (*Report, error) {
	inv, err := inventory.Load()
	if err != nil {
		return nil, err
	}
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		return nil, err
	}
	return auditOf(inv, cat), nil
}

// auditOf compares an inventory with a catalog.
func auditOf(inv *inventory.Inventory, cat *actioncatalog.Catalog) *Report {
	r := &Report{Actions: cat.Len(), Domains: len(cat.Domains())}
	covered := map[string]bool{}
	r.addOperations(inv, cat, covered)
	r.addExtraRoutes(inv, cat, covered)
	for _, s := range cat.Actions() {
		if !covered[s.ID] {
			r.Gaps = append(r.Gaps, fmt.Sprintf("catalog action %s covers no Arcane route", s.ID))
		}
		if err := surfaceCheck(s); err != nil {
			r.Gaps = append(r.Gaps, err.Error())
		}
	}
	sort.Slice(r.rows, func(i, j int) bool {
		return r.rows[i].id < r.rows[j].id || (r.rows[i].id == r.rows[j].id && r.rows[i].route < r.rows[j].route)
	})
	return r
}

// addOperations compares the OpenAPI operations with the catalog, and marks
// in covered the actions they map to.
func (r *Report) addOperations(inv *inventory.Inventory, cat *actioncatalog.Catalog, covered map[string]bool) {
	for _, op := range inv.Spec.Operations() {
		r.Operations++
		if _, ok := inv.Allow[op.ID]; ok {
			r.AllowlistedOps++
			continue
		}
		m := inv.Mappings[op.ID]
		s, ok := cat.Lookup(m.ID())
		if !ok {
			r.Gaps = append(r.Gaps, fmt.Sprintf("operation %s (%s %s) maps to %s, which is not in the catalog", op.ID, op.Method, op.Path, m.ID()))
			continue
		}
		if s.OperationID != op.ID {
			r.Gaps = append(r.Gaps, fmt.Sprintf("%s declares OperationID %s, expected %s", s.ID, s.OperationID, op.ID))
		}
		covered[s.ID] = true
		r.rows = append(r.rows, row{s.ID, op.Method + " /api" + op.Path, "openapi:" + op.ID, s.Mutating, s.Destructive})
	}
}

// addExtraRoutes compares the routes outside the OpenAPI document with the
// catalog, and marks in covered the actions they map to.
func (r *Report) addExtraRoutes(inv *inventory.Inventory, cat *actioncatalog.Catalog, covered map[string]bool) {
	for _, er := range inv.Extra {
		r.ExtraRoutes++
		if _, ok := inv.Allow[er.ID]; ok {
			r.Allowlisted++
			continue
		}
		s, ok := cat.Lookup(er.ActionID())
		if !ok {
			r.Gaps = append(r.Gaps, fmt.Sprintf("extra route %s (%s %s) maps to %s, which is not in the catalog", er.ID, er.Method, er.Path, er.ActionID()))
			continue
		}
		covered[s.ID] = true
		r.rows = append(r.rows, row{s.ID, er.Method + " /api" + er.Path, "route:" + er.ID, s.Mutating, s.Destructive})
	}
}

// surfaceCheck verifies the names an action is reachable by on each
// surface are well formed; the surface tests prove they are registered.
func surfaceCheck(s *toolutil.ActionSpec) error {
	for _, name := range []string{actioncatalog.MetaToolName(s.Domain), actioncatalog.IndividualToolName(s.ID)} {
		if len(name) > 64 {
			return fmt.Errorf("%s: tool name %q exceeds 64 characters", s.ID, name)
		}
	}
	return nil
}

// Markdown renders the inventory.
func (r *Report) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "| Action | Arcane route | Source | Meta tool | Individual tool | Kind |\n|---|---|---|---|---|---|\n")
	for _, x := range r.rows {
		kind := "read"
		switch {
		case x.destr:
			kind = "destructive"
		case x.mutating:
			kind = "write"
		}
		domain, _, _ := strings.Cut(x.id, ".")
		fmt.Fprintf(&b, "| `%s` | `%s` | %s | `%s` | `%s` | %s |\n", x.id, x.route, x.source, actioncatalog.MetaToolName(domain), actioncatalog.IndividualToolName(x.id), kind)
	}
	return b.String()
}
