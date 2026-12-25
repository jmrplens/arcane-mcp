// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command audit_discovery reports the help metadata the catalog still lacks,
// action by action (D59: written by hand), and holds the catalog to a
// committed baseline that may only shrink.
//
// An action's open items are:
//
//   - param:<path>: an input property with no description, neither Arcane's,
//     nor the action's ParamNotes, nor a common default
//     (toolutil.CommonParamDescriptions), top-level ("param:name") or nested
//     ("param:config.restartPolicy", "param:mounts[].type", see
//     toolutil.SchemaParams); a property of a shared $defs schema is listed
//     once, under its first path;
//   - param-filler:<path>: a description this server did not write (Arcane's,
//     or a hand-written schema's tag) that the rules of a hand-written one
//     judge filler (toolutil.FillerProblem: too short, the name restated, an
//     ID without its producing action); a note on the path closes it. The
//     server's own environmentId text is not judged (no note may replace it),
//     Arcane's on the environment's own routes is;
//   - example: no Example, for an action that takes parameters;
//   - next-steps: neither NextSteps nor a NoNextSteps reason.
//
// The baseline is one file per domain, docs/discovery-baseline/<domain>.json,
// so the branch that writes one domain's help changes one file.
//
// Usage:
//
//	go run ./cmd/audit_discovery                          # totals and open items per domain
//	go run ./cmd/audit_discovery -domain passkey          # one domain's open items, action by action
//	go run ./cmd/audit_discovery -check                   # every baseline file against the catalog
//	go run ./cmd/audit_discovery -update                  # rewrite every baseline file
//	go run ./cmd/audit_discovery -update -domain passkey  # rewrite one domain's file
//
// -check is part of make check: it fails on a missing domain file, a file
// for no domain, an action listed in another domain's file, an item a file
// does not list, and a listed item that is done, so the baseline only
// ever shrinks.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// baselineDir holds the committed baseline, one file per domain, relative
// to the repository root.
const baselineDir = "docs/discovery-baseline"

// Item kinds.
const (
	itemExample   = "example"
	itemNextSteps = "next-steps"
	itemParam     = "param:"
	itemFiller    = "param-filler:"
)

// helpCatalog is the catalog's actions and domains, for the help rules.
func helpCatalog(specs []toolutil.ActionSpec) toolutil.HelpCatalog {
	ids, domains := map[string]bool{}, map[string]bool{}
	for i := range specs {
		ids[specs[i].ID] = true
		domains[specs[i].Domain] = true
	}
	return toolutil.HelpCatalog{Action: func(id string) bool { return ids[id] }, Domain: func(d string) bool { return domains[d] }}
}

// fillerParams lists the paths of an action's parameters whose
// description this server did not write and FillerProblem judges filler,
// one path per property (as UndescribedParams). Not judged: a property a
// note describes (on any of its paths), a top-level one that holds its
// common default, and the top-level environmentId where the server writes
// its text (ServerDescribesEnvironment).
func fillerParams(s *toolutil.ActionSpec, known toolutil.HelpCatalog) []string {
	params := toolutil.SchemaParams(s.InputSchema)
	ours := map[string]bool{}
	for _, p := range params {
		if _, noted := s.ParamNotes[p.Path]; noted {
			ours[fmt.Sprintf("%p", p.Prop)] = true
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, p := range params {
		key := fmt.Sprintf("%p", p.Prop)
		if seen[key] || ours[key] {
			continue
		}
		seen[key] = true
		d := description(p)
		if d == "" || !p.Nested() && (p.Name == "environmentId" && s.ServerDescribesEnvironment() || d == toolutil.CommonParamDescriptions[p.Name]) {
			continue
		}
		if toolutil.FillerProblem(p.Name, d, known) != "" {
			out = append(out, p.Path)
		}
	}
	return out
}

// description is a parameter's own description, or the one of the schema
// its "$ref" names.
func description(p toolutil.SchemaParam) string {
	for _, n := range []map[string]any{p.Prop, p.Target} {
		if d, _ := n["description"].(string); strings.TrimSpace(d) != "" {
			return d
		}
	}
	return ""
}

func main() {
	os.Exit(realMain(os.Args[1:], os.Stdout, os.Stderr))
}

// realMain is main without the process, returning the exit code.
func realMain(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("audit_discovery", flag.ContinueOnError)
	flags.SetOutput(stderr)
	check := flags.Bool("check", false, "hold every baseline file to the catalog")
	update := flags.Bool("update", false, "rewrite the baseline files (only -domain's with -domain)")
	domain := flags.String("domain", "", "one domain: list its open items, or with -update rewrite its file")
	root := flags.String("root", ".", "repository root")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	specs, err := tools.AllSpecs()
	if err != nil {
		return failed(stderr, err)
	}
	items := openItems(specs)
	domains := catalogDomains(specs)
	dir := filepath.Join(*root, baselineDir)
	switch {
	case *update:
		return runUpdate(stdout, stderr, dir, items, domains, *domain)
	case *check:
		return runCheck(stdout, stderr, dir, items, domains)
	case *domain != "":
		if !slices.Contains(domains, *domain) {
			_, _ = fmt.Fprintf(stderr, "audit_discovery: %q is not a domain of the catalog\n", *domain)
			return 2
		}
		writeDomain(stdout, items, *domain)
		writeDeclared(stdout, specs, *domain)
		return 0
	}
	writeSummary(stdout, items)
	return 0
}

// failed reports the error that stopped the audit and returns its exit code.
func failed(stderr io.Writer, err error) int {
	_, _ = fmt.Fprintln(stderr, "audit_discovery:", err)
	return 1
}

// runUpdate rewrites the baseline files in dir, which must exist: every
// domain's, removing the entries of no domain, or only one domain's.
func runUpdate(stdout, stderr io.Writer, dir string, items map[string][]string, domains []string, only string) int {
	if only != "" && !slices.Contains(domains, only) {
		_, _ = fmt.Fprintf(stderr, "audit_discovery: %q is not a domain of the catalog\n", only)
		return 2
	}
	written, unknown := domains, []string(nil)
	if only != "" {
		written = []string{only}
	} else {
		var err error
		if unknown, err = unknownFiles(dir, domains); err != nil {
			return failed(stderr, err)
		}
	}
	byDomain := splitByDomain(items)
	for _, d := range written {
		path := filepath.Join(dir, d+".json")
		if err := os.WriteFile(path, encodeBaseline(byDomain[d]), 0o644); err != nil { //nolint:gosec // a committed, world-readable file
			return failed(stderr, err)
		}
	}
	for _, name := range unknown {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			return failed(stderr, err)
		}
	}
	_, _ = fmt.Fprintf(stdout, "audit_discovery: wrote %d file(s) in %s (%s)\n", len(written), baselineDir, totals(items))
	return 0
}

// runCheck holds every baseline file to the catalog.
func runCheck(stdout, stderr io.Writer, dir string, items map[string][]string, domains []string) int {
	problems, err := checkDir(dir, items, domains)
	if err != nil {
		return failed(stderr, err)
	}
	if len(problems) > 0 {
		for _, p := range problems {
			_, _ = fmt.Fprintln(stderr, p)
		}
		_, _ = fmt.Fprintf(stderr, "audit_discovery: %d problem(s) against %s\n", len(problems), baselineDir)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "audit_discovery: no new gaps (%s)\n", totals(items))
	return 0
}

// checkDir compares the baseline directory with the catalog's items. An
// error is a file it cannot read or decode; problems are what the owner of
// a domain must fix.
func checkDir(dir string, items map[string][]string, domains []string) ([]string, error) {
	var problems []string
	unknown, err := unknownFiles(dir, domains)
	if err != nil {
		return nil, err
	}
	for _, name := range unknown {
		problems = append(problems, fmt.Sprintf("%s/%s: not the baseline of a catalog domain: remove it (go run ./cmd/audit_discovery -update)", baselineDir, name))
	}
	byDomain := splitByDomain(items)
	for _, d := range domains {
		path := filepath.Join(dir, d+".json")
		data, readErr := os.ReadFile(path) //nolint:gosec // a committed baseline file
		if errors.Is(readErr, os.ErrNotExist) {
			problems = append(problems, fmt.Sprintf("%s/%s.json: missing: write it with go run ./cmd/audit_discovery -update -domain %s", baselineDir, d, d))
			continue
		}
		if readErr != nil {
			return nil, fmt.Errorf("read baseline: %w", readErr)
		}
		baseline, decodeErr := decodeBaseline(data)
		if decodeErr != nil {
			return nil, fmt.Errorf("%s/%s.json: %w", baselineDir, d, decodeErr)
		}
		for _, id := range slices.Sorted(maps.Keys(baseline)) {
			if domainOf(id) != d {
				problems = append(problems, fmt.Sprintf("%s/%s.json: lists %s, an action of another domain", baselineDir, d, id))
				delete(baseline, id)
			}
		}
		problems = append(problems, compare(byDomain[d], baseline)...)
	}
	return problems, nil
}

// unknownFiles lists the entries of dir that are not the file of a
// catalog domain. A missing directory holds none.
func unknownFiles(dir string, domains []string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read baseline directory: %w", err)
	}
	var out []string
	for _, e := range entries {
		d, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || e.IsDir() || !slices.Contains(domains, d) {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// catalogDomains are the domains of the catalog, sorted.
func catalogDomains(specs []toolutil.ActionSpec) []string {
	seen := map[string]bool{}
	for i := range specs {
		seen[specs[i].Domain] = true
	}
	return slices.Sorted(maps.Keys(seen))
}

// domainOf is the domain part of an action ID.
func domainOf(id string) string {
	d, _, _ := strings.Cut(id, ".")
	return d
}

// splitByDomain groups items by the domain of their action.
func splitByDomain(items map[string][]string) map[string]map[string][]string {
	out := map[string]map[string][]string{}
	for id, list := range items {
		d := domainOf(id)
		if out[d] == nil {
			out[d] = map[string][]string{}
		}
		out[d][id] = list
	}
	return out
}

// openItems lists each action's open items, sorted; an action with none is
// left out.
func openItems(specs []toolutil.ActionSpec) map[string][]string {
	known := helpCatalog(specs)
	out := map[string][]string{}
	for i := range specs {
		s := &specs[i]
		var items []string
		for _, path := range toolutil.UndescribedParams(s.InputSchema) {
			items = append(items, itemParam+path)
		}
		for _, path := range fillerParams(s, known) {
			items = append(items, itemFiller+path)
		}
		if props, _ := s.InputSchema["properties"].(map[string]any); s.Example == nil && len(props) > 0 {
			items = append(items, itemExample)
		}
		if len(s.NextSteps) == 0 && s.NoNextSteps == "" {
			items = append(items, itemNextSteps)
		}
		if len(items) > 0 {
			slices.Sort(items)
			out[s.ID] = items
		}
	}
	return out
}

// baselineFile is a domain baseline file's shape. It holds no totals: a
// total is the line every branch that writes help would rewrite.
type baselineFile struct {
	Note    string              `json:"note"`
	Actions map[string][]string `json:"actions"`
}

// counts tallies items by kind.
func counts(items map[string][]string) map[string]int {
	c := map[string]int{"actions": len(items), "params": 0, "nested": 0, "filler": 0, "examples": 0, "nextSteps": 0}
	for _, list := range items {
		for _, it := range list {
			switch {
			case strings.HasPrefix(it, itemFiller):
				c["filler"]++
			case it == itemExample:
				c["examples"]++
			case it == itemNextSteps:
				c["nextSteps"]++
			case strings.ContainsAny(it, ".[{"):
				c["nested"]++
			default:
				c["params"]++
			}
		}
	}
	return c
}

// totals is the one-line summary of counts.
func totals(items map[string][]string) string {
	c := counts(items)
	return fmt.Sprintf("%d actions with open items: %d undescribed parameters (%d top-level, %d nested), %d filler descriptions, %d missing examples, %d missing next-steps decisions",
		c["actions"], c["params"]+c["nested"], c["params"], c["nested"], c["filler"], c["examples"], c["nextSteps"])
}

// encodeBaseline is a domain's baseline file for its items, deterministic.
func encodeBaseline(items map[string][]string) []byte {
	if items == nil {
		items = map[string][]string{}
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	_ = enc.Encode(baselineFile{ //nolint:errchkjson // strings and string lists always encode
		Note: "Open help-metadata items of this domain's actions (D59), written by `make discovery-baseline`. " +
			"make check fails on an item not listed here and on a listed item that is done, so this file only shrinks. " +
			"See docs/help-metadata.md.",
		Actions: items,
	})
	return b.Bytes()
}

// decodeBaseline reads a baseline file.
func decodeBaseline(data []byte) (map[string][]string, error) {
	var f baselineFile
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	if dec.More() {
		return nil, errors.New("decode: data after the baseline object")
	}
	if f.Actions == nil {
		return nil, errors.New("no actions object")
	}
	for _, id := range slices.Sorted(maps.Keys(f.Actions)) {
		list := f.Actions[id]
		if len(slices.Compact(slices.Sorted(slices.Values(list)))) != len(list) {
			return nil, fmt.Errorf("%s lists an item twice", id)
		}
	}
	return f.Actions, nil
}

// compare holds the catalog's items to the baseline's: an item the
// baseline does not list is a regression, a listed item the catalog no
// longer has must leave the baseline (-update), so it only shrinks.
func compare(items, baseline map[string][]string) []string {
	var out []string
	for _, id := range slices.Sorted(maps.Keys(items)) {
		for _, it := range items[id] {
			if !slices.Contains(baseline[id], it) {
				out = append(out, fmt.Sprintf("%s: new gap %s: write it (docs/help-metadata.md), the baseline only shrinks", id, it))
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(baseline)) {
		for _, it := range baseline[id] {
			if !slices.Contains(items[id], it) {
				out = append(out, fmt.Sprintf("%s: %s is done or gone: run make discovery-baseline DOMAIN=%s to shrink the baseline", id, it, domainOf(id)))
			}
		}
	}
	return out
}

// writeSummary prints the totals and each domain's open items.
func writeSummary(w io.Writer, items map[string][]string) {
	_, _ = fmt.Fprintf(w, "%s\n\n", totals(items))
	byDomain := splitByDomain(items)
	_, _ = fmt.Fprintln(w, "domain: actions, undescribed parameters (top-level, nested), filler descriptions, missing examples, missing next-steps decisions")
	for _, d := range slices.Sorted(maps.Keys(byDomain)) {
		c := counts(byDomain[d])
		_, _ = fmt.Fprintf(w, "  %s: %d, %d (%d, %d), %d, %d, %d\n", d, c["actions"], c["params"]+c["nested"], c["params"], c["nested"], c["filler"], c["examples"], c["nextSteps"])
	}
}

// writeDeclared prints, for the reviewer of a domain's help, what its
// notes declare instead of the usual rules: the IDs marked external, with
// where they come from, and the paths whose example may hold "", with why.
func writeDeclared(w io.Writer, specs []toolutil.ActionSpec, domain string) {
	for i := range specs {
		s := &specs[i]
		if s.Domain != domain {
			continue
		}
		for _, path := range toolutil.SortedKeys(s.ParamNotes) {
			note := s.ParamNotes[path]
			if note.ExternalID != "" {
				_, _ = fmt.Fprintf(w, "%s: external ID %s: %s\n", s.ID, path, note.ExternalID)
			}
			if note.EmptyInExample != "" {
				_, _ = fmt.Fprintf(w, "%s: empty in example %s: %s\n", s.ID, path, note.EmptyInExample)
			}
		}
	}
}

// writeDomain prints one domain's open items, action by action.
func writeDomain(w io.Writer, items map[string][]string, domain string) {
	found := false
	for _, id := range slices.Sorted(maps.Keys(items)) {
		if domainOf(id) != domain {
			continue
		}
		found = true
		_, _ = fmt.Fprintf(w, "%s: %s\n", id, strings.Join(items[id], ", "))
	}
	if !found {
		_, _ = fmt.Fprintf(w, "%s: no open items\n", domain)
	}
}
