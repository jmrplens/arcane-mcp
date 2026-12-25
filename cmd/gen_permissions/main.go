// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command gen_permissions maintains api/permissions.yaml, the access every
// catalog action needs in Arcane (D59): the permission(s), a global
// administrator, any signed-in caller, or none, read from where Arcane's
// source registers the action's route (cmd/internal/arcanescan), and
// Arcane's permission vocabulary with the built-in roles that hold each
// permission (a program run inside Arcane's module, pkg/authz only).
//
//	go run ./cmd/gen_permissions -arcane ../arcane          # write, from a checkout
//	go run ./cmd/gen_permissions -arcane ../arcane -check   # fail if it would change
//	go run ./cmd/gen_permissions                            # no checkout: write the Go table only
//	go run ./cmd/gen_permissions -check                     # no checkout: hold the files to the catalog
//
// The server reads neither YAML file: the generator also writes them as a
// Go table, internal/tools/zz_generated_access.go, which every mode keeps
// or holds to the YAML (so no YAML parser is linked into the binary).
// Without a checkout and without -check it writes only that table, from
// the committed files, after holding them to the catalog: the step after a
// note is edited by hand.
//
// With a checkout (the release sync, the weekly drift workflow) it also
// holds api/permission-notes.yaml to the source: every place a handler or
// service checks a permission itself is answered by a reviewed note or
// review, every cited file:line is such a place, and every route
// middleware the scan does not understand is reviewed. Without one (make
// check) it checks what needs no source: one entry per action, no stale
// entry, the routes, access and permissions coherent with the vocabulary,
// the OpenAPI document and extra-routes.yaml, the notes well formed, and
// the file exactly as the generator writes it.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/cmd/internal/arcanescan"
	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
)

func main() {
	os.Exit(realMain(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}

type options struct {
	root    string
	arcane  string
	version string
	goCmd   string
	export  string
	check   bool
}

// realMain is main without the process, returning the exit code.
func realMain(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gen_permissions", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var o options
	fs.BoolVar(&o.check, "check", false, "report a stale or wrong permissions.yaml instead of writing it")
	fs.StringVar(&o.root, "root", ".", "repository root")
	fs.StringVar(&o.arcane, "arcane", "", "checkout of getarcaneapp/arcane (the directory holding backend/); without it, -check holds the committed file to the catalog only")
	fs.StringVar(&o.version, "version", "", "the Arcane release the checkout is at (default: api/ARCANE_VERSION)")
	fs.StringVar(&o.goCmd, "go", "go", "the go command that runs the permission dumper inside Arcane's module")
	fs.StringVar(&o.export, "export", "", "with -arcane, Arcane's own permission export to hold the scan to, route by route: a file (arcane permissions -o <file>), or \"source\" to build it from the checkout")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if err := run(ctx, o, stdout); err != nil {
		_, _ = fmt.Fprintln(stderr, "gen_permissions:", err)
		return 1
	}
	return 0
}

// repo is what the generator reads from the repository's api/ directory,
// and the committed Go table.
type repo struct {
	dir       string
	root      string
	table     []byte
	inv       *inventory.Inventory
	vendored  string
	notes     *inventory.PermissionNotes
	committed []byte
}

func readRepo(root string) (*repo, error) {
	dir := filepath.Join(root, "api")
	read := func(name string) ([]byte, error) {
		b, err := os.ReadFile(filepath.Clean(filepath.Join(dir, name)))
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		return b, nil
	}
	files := map[string][]byte{}
	for _, name := range []string{"arcane.openapi.json", "actions.yaml", "extra-routes.yaml", "coverage-allowlist.yaml", "ARCANE_VERSION", "permission-notes.yaml"} {
		b, err := read(name)
		if err != nil {
			return nil, err
		}
		files[name] = b
	}
	spec, err := openapi.Parse(files["arcane.openapi.json"])
	if err != nil {
		return nil, err
	}
	inv, err := inventory.LoadFrom(spec, files["actions.yaml"], files["extra-routes.yaml"], files["coverage-allowlist.yaml"])
	if err != nil {
		return nil, err
	}
	notes, err := inventory.ParsePermissionNotes(files["permission-notes.yaml"])
	if err != nil {
		return nil, err
	}
	committed, err := os.ReadFile(filepath.Clean(filepath.Join(dir, "permissions.yaml")))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read permissions.yaml: %w", err)
	}
	table, err := os.ReadFile(filepath.Clean(filepath.Join(root, tablePath)))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", tablePath, err)
	}
	return &repo{dir: dir, root: root, table: table, inv: inv, vendored: strings.TrimSpace(string(files["ARCANE_VERSION"])), notes: notes, committed: committed}, nil
}

func run(ctx context.Context, o options, stdout io.Writer) error {
	r, err := readRepo(o.root)
	if err != nil {
		return err
	}
	if o.arcane == "" {
		p, checkErr := checkCommitted(r)
		if checkErr != nil {
			return checkErr
		}
		return r.syncTable(p, o.check, stdout)
	}
	version := o.version
	if version == "" {
		version = r.vendored
	}
	scan, err := arcanescan.Scan(o.arcane)
	if err != nil {
		return err
	}
	if o.export != "" {
		if exportErr := holdToExport(ctx, o, r.inv, scan, stdout); exportErr != nil {
			return exportErr
		}
	}
	vocab, err := arcanescan.LoadVocabulary(ctx, o.goCmd, o.arcane)
	if err != nil {
		return err
	}
	gen, err := generate(r.inv, scan, vocab, r.notes, version)
	if err != nil {
		return err
	}
	out := gen.Marshal()
	if o.check {
		if bytes.Equal(r.committed, out) {
			return r.syncTable(gen, true, stdout)
		}
		old, parseErr := inventory.ParsePermissions(r.committed)
		if parseErr != nil {
			old = &inventory.Permissions{}
		}
		for _, line := range diff(old, gen) {
			_, _ = fmt.Fprintln(stdout, line)
		}
		return fmt.Errorf("api/permissions.yaml differs from Arcane %s's source (run make gen-permissions)", version)
	}
	if !bytes.Equal(r.committed, out) {
		if err = os.WriteFile(filepath.Join(r.dir, "permissions.yaml"), out, 0o644); err != nil { //nolint:gosec // vendored source file, world-readable like the rest of the tree
			return fmt.Errorf("write permissions.yaml: %w", err)
		}
		_, _ = fmt.Fprintf(stdout, "permissions.yaml: %d actions, %d permissions, from Arcane %s\n", len(gen.Actions), len(gen.Vocabulary), version)
	}
	return r.syncTable(gen, false, stdout)
}

// syncTable writes the Go table of p, or with check fails when the committed
// one is not it.
func (r *repo) syncTable(p *inventory.Permissions, check bool, stdout io.Writer) error {
	src, err := renderTable(p, r.notes)
	if err != nil {
		return err
	}
	if bytes.Equal(r.table, src) {
		return nil
	}
	if check {
		return fmt.Errorf("%s is not api/permissions.yaml and api/permission-notes.yaml as cmd/gen_permissions writes them (run make gen-access-table)", tablePath)
	}
	if err = os.WriteFile(filepath.Join(r.root, tablePath), src, 0o644); err != nil { //nolint:gosec // source file, world-readable like the rest of the tree
		return fmt.Errorf("write %s: %w", tablePath, err)
	}
	_, _ = fmt.Fprintf(stdout, "%s: %d actions, %d notes\n", tablePath, len(p.Actions), len(r.notes.Notes))
	return nil
}

// checkCommitted holds the committed file to the catalog, without Arcane's
// source, and returns it.
func checkCommitted(r *repo) (*inventory.Permissions, error) {
	if r.committed == nil {
		return nil, errors.New("api/permissions.yaml is missing (run make gen-permissions)")
	}
	p, err := inventory.ParsePermissions(r.committed)
	if err != nil {
		return nil, err
	}
	if checkErr := r.inv.CheckPermissions(p, r.notes, r.vendored); checkErr != nil {
		return nil, checkErr
	}
	if !bytes.Equal(p.Marshal(), r.committed) {
		return nil, errors.New("api/permissions.yaml is not as cmd/gen_permissions writes it (edited by hand? run make gen-permissions)")
	}
	return p, nil
}

// generate builds permissions.yaml from the scan and the vocabulary, and
// holds the notes to the scan. Every refusal is collected.
func generate(inv *inventory.Inventory, scan *arcanescan.Result, vocab *arcanescan.Vocabulary, notes *inventory.PermissionNotes, version string) (*inventory.Permissions, error) {
	var errs []error
	p := &inventory.Permissions{Arcane: version, Vocabulary: vocabulary(vocab), Actions: map[string]inventory.ActionAccess{}}
	errs = append(errs, checkRoles(scan, vocab)...)
	humaByID, dupErrs := humaOperations(scan)
	errs = append(errs, dupErrs...)
	extraByID := map[string]inventory.ExtraRoute{}
	for _, er := range inv.Extra {
		extraByID[er.ID] = er
	}
	rr := routeReader{inv: inv, notes: notes, scan: scan, humaByID: humaByID, extraByID: extraByID, usedMW: map[string]bool{}, conditional: map[string]conditionalRoute{}}
	for id, routeIDs := range inv.ActionRoutes() {
		found, routeErrs := rr.routesOf(id, routeIDs)
		errs = append(errs, routeErrs...)
		if len(found) != len(routeIDs) {
			continue
		}
		entry, err := entryOf(found, routeIDs)
		if err == nil {
			entry.Global = inv.GlobalOnly(entry.Permissions, routeIDs, p.Vocabulary)
			entry.Credentials = inventory.UsableCredentials(entry.Credentials, entry, p.Vocabulary)
			err = narrow(&entry, notes.CredentialsOf(id))
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", id, err))
			continue
		}
		p.Actions[id] = entry
	}
	usedMW, conditional := rr.usedMW, rr.conditional
	for _, m := range notes.Middlewares {
		if !usedMW[m.Name] {
			errs = append(errs, fmt.Errorf("permission-notes.yaml reviews middleware %q, which no catalog route has (a stale entry)", m.Name))
		}
	}
	errs = append(errs, checkSites(scan, notes)...)
	errs = append(errs, checkConditions(conditional, notes, p.Vocabulary)...)
	if len(errs) == 0 {
		errs = append(errs, inv.CheckPermissions(p, notes, version))
	}
	return p, errors.Join(errs...)
}

// routeReader finds the routes of each action in the scan, and keeps what
// they say beyond the action's entry: the middlewares they use and the
// routes that declare conditional permissions.
type routeReader struct {
	inv         *inventory.Inventory
	notes       *inventory.PermissionNotes
	scan        *arcanescan.Result
	humaByID    map[string]arcanescan.Route
	extraByID   map[string]inventory.ExtraRoute
	usedMW      map[string]bool
	conditional map[string]conditionalRoute
}

// routesOf is the scanned routes of action id, one per route found, with
// an error for each route not found and each middleware no note reviews.
func (rr *routeReader) routesOf(id string, routeIDs []string) ([]arcanescan.Route, []error) {
	var found []arcanescan.Route
	var errs []error
	for _, routeID := range routeIDs {
		rt, err := findRoute(rr.inv, routeID, rr.humaByID, rr.extraByID, rr.scan.Routes)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", id, err))
			continue
		}
		for _, name := range rt.Auth.Other {
			rr.usedMW[name] = true
			if !rr.notes.Middleware(name) {
				errs = append(errs, fmt.Errorf("%s: route %s (%s) has middleware %q, which permission-notes.yaml has not reviewed", id, routeID, rt.Source, name))
			}
		}
		found = append(found, rt)
		if len(rt.Auth.Conditions) > 0 {
			key := rt.Method + " " + rt.Path
			cr := rr.conditional[key]
			cr.route, cr.actions = rt, append(cr.actions, id)
			rr.conditional[key] = cr
		}
	}
	return found, errs
}

// conditionalRoute is a route with declared conditional permissions, and
// the catalog actions that call it.
type conditionalRoute struct {
	route   arcanescan.Route
	actions []string
}

// checkConditions holds the notes to the conditional permissions Arcane
// declares (MetaPermissionConditions, an Echo table route's Conditions):
// each is a permission of the vocabulary that the note of an action
// calling the route names, so no requirement Arcane exports goes unserved.
func checkConditions(routes map[string]conditionalRoute, notes *inventory.PermissionNotes, vocab map[string]inventory.PermissionInfo) []error {
	var errs []error
	for _, key := range keysOfSorted(routes) {
		cr := routes[key]
		sort.Strings(cr.actions)
		for _, c := range cr.route.Auth.Conditions {
			if _, known := vocab[c.Permission]; !known {
				errs = append(errs, fmt.Errorf("route %s (%s) declares %s for %s %s=%s, which Arcane's vocabulary does not define", key, cr.route.Source, c.Permission, c.In, c.Field, c.Value))
				continue
			}
			named := slices.ContainsFunc(cr.actions, func(id string) bool {
				return namesPermission(notes.NoteOf(id), c.Permission)
			})
			if !named {
				errs = append(errs, fmt.Errorf("route %s (%s) declares %s when %s %s is %s, which the note of none of %v names (permission-notes.yaml)", key, cr.route.Source, c.Permission, c.In, c.Field, c.Value, cr.actions))
			}
		}
	}
	return errs
}

// namesPermission reports whether text names perm as a word: not as the
// start of a longer name (gitops:backup in gitops:backups).
func namesPermission(text, perm string) bool {
	for i := 0; ; {
		j := strings.Index(text[i:], perm)
		if j < 0 {
			return false
		}
		end := i + j + len(perm)
		if end == len(text) || !isNameByte(text[end]) {
			if i+j == 0 || !isNameByte(text[i+j-1]) {
				return true
			}
		}
		i = end
	}
}

func isNameByte(c byte) bool {
	return c == '-' || c == ':' || c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// humaOperations are the source's Huma operations by id, and an error for
// each id registered twice.
func humaOperations(scan *arcanescan.Result) (map[string]arcanescan.Route, []error) {
	var errs []error
	byID := map[string]arcanescan.Route{}
	for _, rt := range scan.Routes {
		if rt.Kind != arcanescan.KindHuma {
			continue
		}
		if prev, dup := byID[rt.OperationID]; dup {
			errs = append(errs, fmt.Errorf("operation %s is registered twice in Arcane's source (%s, %s)", rt.OperationID, prev.Source, rt.Source))
		}
		byID[rt.OperationID] = rt
	}
	return byID, errs
}

// findRoute is the scanned registration of a route of the catalog: the
// Huma operation by its id, an extra route by its method and path (an Echo
// route, or a hidden Huma operation).
func findRoute(inv *inventory.Inventory, routeID string, humaByID map[string]arcanescan.Route, extraByID map[string]inventory.ExtraRoute, all []arcanescan.Route) (arcanescan.Route, error) {
	if op, ok := inv.Spec.Operation(routeID); ok {
		rt, found := humaByID[routeID]
		if !found {
			return rt, fmt.Errorf("operation %s is not registered in Arcane's source", routeID)
		}
		if rt.Method != op.Method || rt.Path != op.Path {
			return rt, fmt.Errorf("operation %s is %s %s in the vendored spec but %s %s in Arcane's source (%s)", routeID, op.Method, op.Path, rt.Method, rt.Path, rt.Source)
		}
		return rt, nil
	}
	er := extraByID[routeID]
	for _, rt := range all {
		if rt.Method == er.Method && rt.Path == er.Path {
			return rt, nil
		}
	}
	return arcanescan.Route{}, fmt.Errorf("extra route %s (%s %s) is not registered in Arcane's source", routeID, er.Method, er.Path)
}

func entryOf(found []arcanescan.Route, routeIDs []string) (inventory.ActionAccess, error) {
	first := found[0]
	perms, argument, values := permissionsOf(first.Auth)
	class := first.Auth.Class()
	if cPerms, cArgument, cValues, ok := conditionArgument(first.Auth); ok {
		perms, argument, values, class = cPerms, cArgument, cValues, arcanescan.ClassPermission
	}
	entry := inventory.ActionAccess{Access: class, Permissions: perms, Argument: argument, Values: values, Credentials: first.Auth.Credentials, Routes: routeIDs}
	for _, rt := range found {
		if rt.Auth.Class() != first.Auth.Class() || describe(rt.Auth) != describe(first.Auth) {
			return entry, fmt.Errorf("its routes need different access: %s at %s, %s at %s", describe(first.Auth), first.Source, describe(rt.Auth), rt.Source)
		}
		if strings.Join(rt.Auth.Credentials, " ") != strings.Join(first.Auth.Credentials, " ") {
			return entry, fmt.Errorf("its routes take different credentials: %v at %s, %v at %s", first.Auth.Credentials, first.Source, rt.Auth.Credentials, rt.Source)
		}
		entry.Sources = append(entry.Sources, rt.Source)
	}
	if entry.Access == arcanescan.ClassAgent {
		return entry, fmt.Errorf("its route needs Arcane's agent token (RequireSudo, %s): no user credential can call it, so it cannot be a catalog action", first.Source)
	}
	return entry, nil
}

// narrow restricts an entry's credentials to the ones its note says the
// handler takes, which must be some of the ones its routes admit.
func narrow(entry *inventory.ActionAccess, to []string) error {
	if to == nil {
		return nil
	}
	for _, c := range to {
		if !slices.Contains(entry.Credentials, c) {
			return fmt.Errorf("its note narrows the credentials to %v, but its routes take %v", to, entry.Credentials)
		}
	}
	entry.Credentials = to
	return nil
}

func describe(a arcanescan.Auth) string {
	perms, argument, values := permissionsOf(a)
	s := a.Class()
	if len(perms) > 0 {
		s += " " + strings.Join(perms, "+")
	}
	if argument != "" {
		parts := make([]string, 0, len(values))
		for _, v := range keysOfSorted(values) {
			parts = append(parts, v+"="+strings.Join(values[v], "+"))
		}
		s += " by " + argument + " (" + strings.Join(parts, " ") + ")"
	}
	return s
}

// permissionsOf is what a route's access needs: its permissions, and when
// the value of an argument chooses among different ones (one entry per
// argument value, D59), that argument with each value's permissions (the
// route's own and the value's). permissions is then their union. A choice
// where every value needs the same permissions is written as plain
// permissions: the argument changes nothing a caller needs.
func permissionsOf(a arcanescan.Auth) (perms []string, argument string, values map[string][]string) {
	if len(a.ActionPermissions) == 0 {
		return a.Permissions, "", nil
	}
	values = map[string][]string{}
	union, distinct := map[string]bool{}, map[string]bool{}
	for _, p := range a.Permissions {
		union[p] = true
	}
	for v, p := range a.ActionPermissions {
		set := slices.Clone(a.Permissions)
		if !slices.Contains(set, p) {
			set = append(set, p)
		}
		sort.Strings(set)
		values[v] = set
		union[p] = true
		distinct[strings.Join(set, " ")] = true
	}
	perms = keysOfSorted(union)
	if len(distinct) < 2 {
		return perms, "", nil
	}
	return perms, a.ActionParam, values
}

// conditionArgument is the access of a route whose handler needs a
// permission chosen by the value of one path argument, as Arcane
// declares it (MetaPermissionConditions on the upload routes' kind, v3.1.1):
// one entry per value, D59's per-argument model, with the route's own
// permissions in each. ok is false for a route with an action argument
// already (permissionsOf), with no condition, with conditions on a body or
// query field (composeVolume being set, a list of stream channels: values
// no enum of the operation names) or on more than one argument, or whose
// values all need the same permissions.
func conditionArgument(a arcanescan.Auth) (perms []string, argument string, values map[string][]string, ok bool) {
	if len(a.ActionPermissions) > 0 || len(a.Conditions) == 0 {
		return nil, "", nil, false
	}
	values = map[string][]string{}
	union, distinct := map[string]bool{}, map[string]bool{}
	for _, p := range a.Permissions {
		union[p] = true
	}
	for _, c := range a.Conditions {
		if c.In != "path" || (argument != "" && c.Field != argument) {
			return nil, "", nil, false
		}
		argument = c.Field
		set := values[c.Value]
		if set == nil {
			set = slices.Clone(a.Permissions)
		}
		if !slices.Contains(set, c.Permission) {
			set = append(set, c.Permission)
		}
		sort.Strings(set)
		values[c.Value] = set
		union[c.Permission] = true
	}
	for _, set := range values {
		distinct[strings.Join(set, " ")] = true
	}
	if len(distinct) < 2 {
		return nil, "", nil, false
	}
	return keysOfSorted(union), argument, values, true
}

func keysOfSorted[V any](m map[string]V) []string {
	out := keysOf(m)
	sort.Strings(out)
	return out
}

func vocabulary(v *arcanescan.Vocabulary) map[string]inventory.PermissionInfo {
	out := map[string]inventory.PermissionInfo{}
	for _, p := range v.Permissions {
		scope := inventory.ScopeGlobal
		if p.Scope == "env" {
			scope = inventory.ScopeEnvironment
		}
		out[p.Name] = inventory.PermissionInfo{Scope: scope, ResourceTypes: slices.Clone(p.ResourceTypes)}
	}
	for role, perms := range v.Roles {
		for _, perm := range perms {
			info := out[perm]
			if !slices.Contains(info.Roles, role) {
				info.Roles = append(info.Roles, role)
			}
			out[perm] = info
		}
	}
	for name, info := range out {
		sort.Strings(info.Roles)
		out[name] = info
	}
	return out
}

// checkRoles refuses a built-in role the dumper does not map: Arcane's
// BuiltInRole* constants must be exactly the dumper's roles. A role whose
// permissions Arcane's source lists in place must hold exactly those, and
// each role the dumper lists by hand must have such a list to be held to.
func checkRoles(scan *arcanescan.Result, vocab *arcanescan.Vocabulary) []error {
	var errs []error
	ids := map[string]bool{}
	for name, id := range scan.RoleConstants {
		ids[id] = true
		if _, ok := vocab.Roles[id]; !ok {
			errs = append(errs, fmt.Errorf("arcane's pkg/authz defines built-in role %s = %q, which the permission dumper does not map (cmd/internal/arcanescan/vocab.go)", name, id))
		}
	}
	for id := range vocab.Roles {
		if !ids[id] {
			errs = append(errs, fmt.Errorf("the permission dumper maps role %q, which Arcane's pkg/authz no longer defines", id))
		}
	}
	for id, list := range scan.RoleLists {
		if got, want := sortedSet(vocab.Roles[id]), sortedSet(list); !slices.Equal(got, want) {
			errs = append(errs, fmt.Errorf("the permission dumper gives built-in role %s %v, but Arcane's source gives it %v (cmd/internal/arcanescan/vocab.go)", id, got, want))
		}
	}
	for _, id := range arcanescan.HandListedRoles {
		if _, read := scan.RoleLists[id]; ids[id] && !read {
			errs = append(errs, fmt.Errorf("the permission dumper lists the permissions of built-in role %s by hand, and Arcane's source no longer lists them where the scan reads them (cmd/internal/arcanescan/roles.go)", id))
		}
	}
	return errs
}

// sortedSet is list sorted, each value once.
func sortedSet(list []string) []string {
	return slices.Compact(slices.Sorted(slices.Values(list)))
}

// checkSites holds the notes to the in-handler sites the scan found: each
// site cited, each citation a site, but a note that narrows credentials,
// whose sources are where the handler or its service takes fewer (no
// permission check): those must only be lines of a file the scan read.
func checkSites(scan *arcanescan.Result, notes *inventory.PermissionNotes) []error {
	var errs []error
	cited := notes.Cited()
	at := map[string]arcanescan.Site{}
	for _, s := range scan.Sites {
		at[s.Source] = s
		if _, ok := cited[s.Source]; !ok {
			errs = append(errs, fmt.Errorf("in-handler check at %s (%s: %s) is answered by no note or review in permission-notes.yaml", s.Source, s.Func, s.Expr))
		}
	}
	narrowing := map[string]bool{}
	for _, n := range notes.Notes {
		if len(n.Credentials) == 0 {
			continue
		}
		for _, src := range n.Sources {
			narrowing[src] = true
		}
	}
	keys := make([]string, 0, len(cited))
	for k := range cited {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if _, ok := at[k]; ok {
			continue
		}
		file, line, _ := strings.Cut(k, ":")
		n, _ := strconv.Atoi(line)
		switch {
		case narrowing[k] && n <= scan.Lines[file]:
		case narrowing[k]:
			errs = append(errs, fmt.Errorf("permission-notes.yaml: %s cites %s, which is no line of a Go file of Arcane's source (moved or removed: review it again)", strings.Join(cited[k], ", "), k))
		default:
			errs = append(errs, fmt.Errorf("permission-notes.yaml: %s cites %s, where Arcane's source has no in-handler check (moved or removed: review it again)", strings.Join(cited[k], ", "), k))
		}
	}
	return errs
}

// permissionText is a permission's scope and roles, and the resource types
// a resource-scoped grant can carry it on when there are any.
func permissionText(p inventory.PermissionInfo) string {
	s := fmt.Sprintf("%s %v", p.Scope, p.Roles)
	if len(p.ResourceTypes) > 0 {
		s += fmt.Sprintf(" on %v", p.ResourceTypes)
	}
	return s
}

// diff lists what the generated file changes in the committed one.
func diff(old, gen *inventory.Permissions) []string {
	var out []string
	if old.Arcane != gen.Arcane {
		out = append(out, fmt.Sprintf("release: %s -> %s", old.Arcane, gen.Arcane))
	}
	for _, name := range union(keysOf(old.Vocabulary), keysOf(gen.Vocabulary)) {
		o, inOld := old.Vocabulary[name]
		g, inGen := gen.Vocabulary[name]
		switch {
		case !inOld:
			out = append(out, fmt.Sprintf("permission %s: new (%s, roles %v)", name, g.Scope, g.Roles))
		case !inGen:
			out = append(out, fmt.Sprintf("permission %s: gone", name))
		case o.Scope != g.Scope || strings.Join(o.Roles, " ") != strings.Join(g.Roles, " ") || strings.Join(o.ResourceTypes, " ") != strings.Join(g.ResourceTypes, " "):
			out = append(out, fmt.Sprintf("permission %s: %s -> %s", name, permissionText(o), permissionText(g)))
		}
	}
	for _, id := range union(keysOf(old.Actions), keysOf(gen.Actions)) {
		o, inOld := old.Actions[id]
		g, inGen := gen.Actions[id]
		switch {
		case !inOld:
			out = append(out, fmt.Sprintf("action %s: new, %s", id, accessText(g)))
		case !inGen:
			out = append(out, fmt.Sprintf("action %s: gone", id))
		case accessText(o) != accessText(g):
			out = append(out, fmt.Sprintf("action %s: %s -> %s", id, accessText(o), accessText(g)))
		case strings.Join(o.Sources, " ") != strings.Join(g.Sources, " "):
			out = append(out, fmt.Sprintf("action %s: registered at %v (was %v)", id, g.Sources, o.Sources))
		}
	}
	return out
}

func accessText(a inventory.ActionAccess) string {
	s := a.Access
	if len(a.Permissions) > 0 {
		s += " " + strings.Join(a.Permissions, "+")
	}
	if a.Argument != "" {
		parts := make([]string, 0, len(a.Values))
		for _, v := range keysOfSorted(a.Values) {
			parts = append(parts, v+"="+strings.Join(a.Values[v], "+"))
		}
		s += " by " + a.Argument + " (" + strings.Join(parts, " ") + ")"
	}
	return s
}

func keysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func union(a, b []string) []string {
	set := map[string]bool{}
	for _, s := range append(append([]string(nil), a...), b...) {
		set[s] = true
	}
	out := make([]string, 0, len(set))
	for s := range set {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
