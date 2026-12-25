// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command audit_routes holds the catalog's picture of Arcane's surface to
// Arcane's own source (D59): every route a checkout of
// getarcaneapp/arcane registers (cmd/internal/arcanescan) must be an
// operation of the vendored OpenAPI document or a route of
// api/extra-routes.yaml (implemented, or allowlisted in
// api/coverage-allowlist.yaml with a reason), and every one of those must
// be registered there.
//
//	go run ./cmd/audit_routes -arcane ../arcane
//
// A finding is one of:
//
//   - a Huma operation in neither the vendored spec nor extra-routes.yaml
//     (an operation registered only in agent mode, or hidden from the
//     document, is declared there like any route outside the document);
//   - an operation whose method or path differs from the vendored spec's;
//   - an operation of the vendored spec, or a route of extra-routes.yaml,
//     that the source does not register (gone upstream, or registered in a
//     way the scan cannot read: then the scan is taught it);
//   - an Echo route in no entry of extra-routes.yaml (an entry whose path
//     has a {variable} covers a segment the source writes out, as
//     /playwright/{helper} covers each helper);
//   - an extra route registered in another file than its source names;
//   - an operationId registered twice.
//
// A registration the scan cannot read (a shape it was not taught) is a
// finding too, and the audit goes on with what it read. Routes Huma serves
// by itself (its OpenAPI document and schemas, served_by: huma) are not
// looked for. It needs the checkout, so it runs in the release
// sync and the weekly drift workflow, not in make check, where
// cmd/audit_1to1 holds the catalog to the vendored files.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/cmd/internal/arcanescan"
	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
)

func main() {
	os.Exit(realMain(os.Args[1:], os.Stdout, os.Stderr))
}

// realMain is main without the process, returning the exit code.
func realMain(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("audit_routes", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "repository root")
	arcane := fs.String("arcane", "", "checkout of getarcaneapp/arcane (the directory holding backend/)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *arcane == "" {
		_, _ = fmt.Fprintln(stderr, "audit_routes: -arcane <checkout of getarcaneapp/arcane> is required")
		return 2
	}
	inv, err := loadInventory(*root)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "audit_routes:", err)
		return 1
	}
	scan, err := arcanescan.Scan(*arcane)
	if scan == nil {
		_, _ = fmt.Fprintln(stderr, "audit_routes:", err)
		return 1
	}
	report := audit(inv, scan)
	report.addUnread(err)
	_, _ = fmt.Fprintln(stdout, report.summary())
	for _, f := range report.findings {
		_, _ = fmt.Fprintln(stdout, "FAIL", f)
	}
	if len(report.findings) > 0 {
		return 1
	}
	return 0
}

func loadInventory(root string) (*inventory.Inventory, error) {
	dir := filepath.Join(root, "api")
	files := map[string][]byte{}
	for _, name := range []string{"arcane.openapi.json", "actions.yaml", "extra-routes.yaml", "coverage-allowlist.yaml"} {
		b, err := os.ReadFile(filepath.Clean(filepath.Join(dir, name)))
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		files[name] = b
	}
	spec, err := openapi.Parse(files["arcane.openapi.json"])
	if err != nil {
		return nil, err
	}
	return inventory.LoadFrom(spec, files["actions.yaml"], files["extra-routes.yaml"], files["coverage-allowlist.yaml"])
}

type report struct {
	huma, echo, specOps, extra, servedByHuma int
	findings                                 []string
}

// addUnread makes each registration the scan could not read a finding,
// so the audit still compares what it did read: a new shape upstream
// (Arcane's main, in the weekly drift run) is reported with the drift it
// hides, never as the whole answer. The routes such a registration stands
// for are then missing from the scan, so the spec operations they serve
// are reported too.
func (r *report) addUnread(err error) {
	if err == nil {
		return
	}
	var errs []error
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		errs = joined.Unwrap()
	} else {
		errs = []error{err}
	}
	for _, e := range errs {
		r.findings = append(r.findings, "the scan cannot read "+strings.TrimPrefix(e.Error(), "arcanescan: "))
	}
	sort.Strings(r.findings)
}

func (r *report) summary() string {
	return fmt.Sprintf("Arcane's source registers %d Huma operations and %d Echo routes; the vendored spec has %d operations, extra-routes.yaml %d routes (%d served by Huma itself, not looked for): %d findings",
		r.huma, r.echo, r.specOps, r.extra, r.servedByHuma, len(r.findings))
}

func audit(inv *inventory.Inventory, scan *arcanescan.Result) report {
	var r report
	specOps := inv.Spec.Operations()
	r.specOps, r.extra = len(specOps), len(inv.Extra)
	byID := r.addRoutes(inv, scan.Routes)
	for _, op := range specOps {
		if _, ok := byID[op.ID]; !ok {
			r.findings = append(r.findings, fmt.Sprintf("operation %s (%s %s) of the vendored spec is not registered in the source", op.ID, op.Method, op.Path))
		}
	}
	for _, er := range inv.Extra {
		if er.ServedBy == inventory.ServedByHuma {
			r.servedByHuma++
			continue
		}
		if f := extraFinding(scan.Routes, er); f != "" {
			r.findings = append(r.findings, f)
		}
	}
	sort.Strings(r.findings)
	return r
}

// addRoutes counts the routes the source registers, reports those the
// inventory does not describe and the operations registered twice, and
// returns the Huma ones by operation ID.
func (r *report) addRoutes(inv *inventory.Inventory, routes []arcanescan.Route) map[string]arcanescan.Route {
	byID := map[string]arcanescan.Route{}
	for _, rt := range routes {
		if rt.Kind == arcanescan.KindEcho {
			r.echo++
			if !anyExtra(inv.Extra, rt) {
				r.findings = append(r.findings, fmt.Sprintf("Echo route %s %s (%s) is in no entry of extra-routes.yaml", rt.Method, rt.Path, rt.Source))
			}
			continue
		}
		r.huma++
		if prev, dup := byID[rt.OperationID]; dup {
			r.findings = append(r.findings, fmt.Sprintf("operation %s is registered twice (%s, %s)", rt.OperationID, prev.Source, rt.Source))
		}
		byID[rt.OperationID] = rt
		if f := humaFinding(inv, rt); f != "" {
			r.findings = append(r.findings, f)
		}
	}
	return byID
}

// humaFinding is what is wrong with a Huma operation the source registers:
// a method or path other than the vendored spec's, or neither in the spec
// (hidden operations are never there) nor in extra-routes.yaml.
func humaFinding(inv *inventory.Inventory, rt arcanescan.Route) string {
	if op, inSpec := inv.Spec.Operation(rt.OperationID); inSpec && !rt.Hidden {
		if op.Method != rt.Method || op.Path != rt.Path {
			return fmt.Sprintf("operation %s is %s %s in the vendored spec but %s %s in the source (%s)", rt.OperationID, op.Method, op.Path, rt.Method, rt.Path, rt.Source)
		}
		return ""
	}
	if anyExtra(inv.Extra, rt) {
		return ""
	}
	what := "in neither the vendored spec nor extra-routes.yaml"
	if rt.Hidden {
		what = "hidden from the OpenAPI document (Hidden: true) and not in extra-routes.yaml"
	}
	return fmt.Sprintf("operation %s (%s %s, %s) is %s", rt.OperationID, rt.Method, rt.Path, rt.Source, what)
}

// extraFinding is what is wrong with a route of extra-routes.yaml: not
// registered, or registered in another file than its source: names.
func extraFinding(routes []arcanescan.Route, er inventory.ExtraRoute) string {
	matches := registrations(routes, er)
	if len(matches) == 0 {
		return fmt.Sprintf("extra route %s (%s %s) is not registered in the source (gone upstream? remove it, and its allowlist entry)", er.ID, er.Method, er.Path)
	}
	if !sameFile(matches, er.Source) {
		return fmt.Sprintf("extra route %s names source %s, the source registers it in %s", er.ID, er.Source, files(matches))
	}
	return ""
}

// anyExtra reports whether a route of extra-routes.yaml covers rt.
func anyExtra(extra []inventory.ExtraRoute, rt arcanescan.Route) bool {
	for _, er := range extra {
		if er.Method == rt.Method && (er.Path == rt.Path || covers(er.Path, rt.Path)) {
			return true
		}
	}
	return false
}

// registrations are the scanned routes that an extra route stands for: the
// ones with its method and path, or else the ones its path covers.
func registrations(routes []arcanescan.Route, er inventory.ExtraRoute) []arcanescan.Route {
	var exact, covered []arcanescan.Route
	for _, rt := range routes {
		if rt.Method != er.Method {
			continue
		}
		switch {
		case rt.Path == er.Path:
			exact = append(exact, rt)
		case covers(er.Path, rt.Path):
			covered = append(covered, rt)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return covered
}

// covers reports whether pattern, whose {variable} segments match any one
// segment, matches path segment by segment.
func covers(pattern, path string) bool {
	ps, ss := strings.Split(pattern, "/"), strings.Split(path, "/")
	if len(ps) != len(ss) {
		return false
	}
	for i := range ps {
		if ps[i] != ss[i] && (!strings.HasPrefix(ps[i], "{") || !strings.HasSuffix(ps[i], "}")) {
			return false
		}
	}
	return true
}

func sameFile(routes []arcanescan.Route, source string) bool {
	for _, rt := range routes {
		file, _, _ := strings.Cut(rt.Source, ":")
		if file == source {
			return true
		}
	}
	return false
}

func files(routes []arcanescan.Route) string {
	set := map[string]bool{}
	for _, rt := range routes {
		file, _, _ := strings.Cut(rt.Source, ":")
		set[file] = true
	}
	out := make([]string, 0, len(set))
	for f := range set {
		out = append(out, f)
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}
