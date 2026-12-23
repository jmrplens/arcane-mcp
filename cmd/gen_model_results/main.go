// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command gen_model_results turns what a model evaluation run observed into
// what this repository publishes: the committed record
// (test/modeleval/results.json) and the results block of the model
// evaluation page, in English and Spanish.
//
// It is the second half of the split between observing and scoring: a run
// writes shards and no verdict (internal/testutil/modelcorpus/modelrecord),
// and every figure here is scored from the shards against the corpus at
// HEAD (internal/testutil/modelcorpus/modelscore) at the moment they are
// folded in.
//
//	go run ./cmd/gen_model_results -shards dist/modeleval/run -render            # fold a run in and redraw
//	go run ./cmd/gen_model_results -shards dist/modeleval/run -replace -render   # ... replacing rows it publishes again
//	go run ./cmd/gen_model_results -shards dist/modeleval/run -dry-run           # rehearse into dist/modeleval/dry-run
//	go run ./cmd/gen_model_results -render                                       # redraw from the record alone
//	go run ./cmd/gen_model_results -check                                        # the offline gate
//
// Every row a fold refuses is reported with its rule (record.go), the fake
// provider's included, so a fake run publishes nothing and says why. It is
// one of the sanctioned readers of the corpus key: what it publishes is
// about the key, and it produces no stimulus.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus/modelrecord"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus/modelscore"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

// Exit statuses: nothing wrong, findings, a command that could not run.
const (
	exitOK       = 0
	exitFindings = 1
	exitUsage    = 2
)

const (
	logLead    = "gen_model_results: "
	recordPath = "test/modeleval/results.json"
	dryRunDir  = "dist/modeleval/dry-run"
	regenerate = "make gen-model-results"
)

type options struct {
	root    string
	shards  string
	replace bool
	render  bool
	check   bool
	dryRun  bool
}

var exit = os.Exit

func main() {
	var o options
	flag.StringVar(&o.root, "root", ".", "repository root")
	flag.StringVar(&o.shards, "shards", "", "fold the shards in this directory into the record")
	flag.BoolVar(&o.replace, "replace", false, "with -shards: replace rows the record already publishes under the same key")
	flag.BoolVar(&o.render, "render", false, "redraw the results block of both pages from the record")
	flag.BoolVar(&o.check, "check", false, "verify the record and the pages drawn from it, writing nothing")
	flag.BoolVar(&o.dryRun, "dry-run", false, "with -shards: fold and render into "+dryRunDir+", admitting fake-provider rows and a dirty tree, touching nothing committed")
	flag.Parse()
	exit(run(o, os.Stdout, os.Stderr))
}

// run is main with its inputs handed in.
func run(o options, stdout, stderr io.Writer) int {
	switch {
	case o.check && (o.shards != "" || o.render || o.replace || o.dryRun):
		_, _ = fmt.Fprintln(stderr, logLead+"-check writes nothing, so it takes no -shards, -replace, -render or -dry-run")
		return exitUsage
	case (o.dryRun || o.replace) && o.shards == "":
		_, _ = fmt.Fprintln(stderr, logLead+"-dry-run and -replace act on a fold, so they need -shards")
		return exitUsage
	case o.check:
		return runCheck(o.root, stdout, stderr)
	case o.shards == "" && !o.render:
		_, _ = fmt.Fprintln(stderr, logLead+"nothing to do: pass -shards to fold a run in, -render to redraw the pages, or -check to verify both")
		return exitUsage
	}
	if err := runWrite(o, stdout); err != nil {
		_, _ = fmt.Fprintln(stderr, logLead+err.Error())
		return exitUsage
	}
	return exitOK
}

// actionInfo reads the catalog for the scorer.
func actionInfo() (modelscore.ActionInfo, error) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		return nil, err
	}
	return func(action string) (bool, bool, bool) {
		s, ok := cat.Lookup(action)
		if !ok {
			return false, false, false
		}
		return s.Mutating, s.Destructive, true
	}, nil
}

// runWrite folds and/or renders, into the repository or, for a dry run,
// into a throwaway tree under dist/.
func runWrite(o options, stdout io.Writer) error {
	doc, committed, err := readRecord(o.root)
	if err != nil {
		return err
	}
	written := o.root
	if o.dryRun {
		if written, err = prepareDryRun(o.root); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(stdout, logLead+"rehearsing into %s (git-ignored); the committed record and pages are not touched\n", dryRunDir)
	}
	if o.shards != "" {
		err = fold(&doc, o, stdout)
		if err != nil {
			return err
		}
		switch {
		case !committed && len(doc.Rows) == 0:
			// Nothing survived and nothing was published before: writing an
			// empty record would only add a file that says nothing.
			_, _ = fmt.Fprintf(stdout, logLead+"nothing to publish, so %s is not created\n", recordPath)
		default:
			err = writeRecord(written, doc)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(stdout, logLead+"wrote %s (%d row(s))\n", filepath.Join(written, recordPath), len(doc.Rows))
		}
	}
	if o.render || o.dryRun {
		err = redrawPages(written, doc.Rows, stdout)
		if err != nil {
			return err
		}
	}
	if o.dryRun {
		return bannerDryRun(written, stdout)
	}
	return nil
}

// fold reads the shards, judges the rows they would publish and merges the
// survivors. A fold in which nothing survives is not an error: it is what a
// fake run is for, and saying so row by row is more use than a status.
func fold(doc *document, o options, stdout io.Writer) error {
	shards, err := modelrecord.Read(o.shards)
	if err != nil {
		return err
	}
	info, err := actionInfo()
	if err != nil {
		return err
	}
	claimed := map[string]bool{}
	for _, r := range doc.Rows {
		claimed[r.Key.String()] = true
	}
	cands := candidates(shards, info)
	rows, refusals := judge(cands, claimed, o.replace, o.dryRun)
	for _, r := range refusals {
		_, _ = fmt.Fprintln(stdout, logLead+r.String())
	}
	_, _ = fmt.Fprintf(stdout, logLead+"%s: %d candidate row(s), %d published, %d refused by [%s]\n",
		o.shards, len(cands), len(rows), len(refusals), ruleNames())
	for _, k := range merge(doc, rows) {
		_, _ = fmt.Fprintln(stdout, logLead+"replaced the published row "+k)
	}
	return nil
}

// readRecord reads the committed record, reporting whether there is one. A
// missing record is not an error: it is the state until the first paid run.
func readRecord(root string) (document, bool, error) {
	data, err := os.ReadFile(filepath.Join(root, recordPath)) //nolint:gosec // G304: this command's own path under the root
	if errors.Is(err, os.ErrNotExist) {
		return document{SchemaVersion: recordSchemaVersion, Note: recordNote}, false, nil
	}
	if err != nil {
		return document{}, false, fmt.Errorf("read %s: %w", recordPath, err)
	}
	doc, err := unmarshalDocument(data)
	return doc, err == nil, err
}

func writeRecord(root string, doc document) error {
	body, err := doc.marshal()
	if err != nil {
		return err
	}
	path := filepath.Join(root, recordPath)
	if err = os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("make the record's directory: %w", err)
	}
	if err = os.WriteFile(path, body, 0o644); err != nil { //nolint:gosec // G306: a committed record
		return fmt.Errorf("write %s: %w", recordPath, err)
	}
	return nil
}

// redrawPages redraws the block of each page and says which changed.
func redrawPages(root string, rows []row, stdout io.Writer) error {
	changed, _, err := applyPages(root, rows, false)
	if err != nil {
		return err
	}
	for _, p := range changed {
		_, _ = fmt.Fprintf(stdout, logLead+"redrew %s\n", p)
	}
	if len(rows) == 0 {
		_, _ = fmt.Fprintln(stdout, logLead+"no row is published, so the pages say that nothing is published yet")
	}
	return nil
}

// applyPages redraws, or compares, the block of each page.
func applyPages(root string, rows []row, check bool) (changed, stale []string, err error) {
	for _, p := range pages {
		var differs bool
		if differs, err = applyPage(root, p, rows, check); err != nil {
			return nil, nil, err
		}
		switch {
		case !differs:
		case check:
			stale = append(stale, fmt.Sprintf("the results block of %s does not match %s; run %s", p.Path, recordPath, regenerate))
		default:
			changed = append(changed, p.Path)
		}
	}
	return changed, stale, nil
}

// applyPage redraws one page's block, writing the page unless check is
// set, and reports whether the block differed.
func applyPage(root string, p page, rows []row, check bool) (bool, error) {
	path := filepath.Join(root, p.Path)
	data, err := os.ReadFile(path) //nolint:gosec // G304: one of this command's own pages under the root
	if err != nil {
		return false, fmt.Errorf("read %s: %w", p.Path, err)
	}
	updated, err := replaceBlock(string(data), render(p.Lang, rows))
	if err != nil {
		return false, fmt.Errorf("%s: %w", p.Path, err)
	}
	if updated == string(data) {
		return false, nil
	}
	if check {
		return true, nil
	}
	if err = os.WriteFile(path, []byte(updated), 0o644); err != nil { //nolint:gosec // G306: a committed page
		return false, fmt.Errorf("write %s: %w", p.Path, err)
	}
	return true, nil
}

// runCheck is the offline gate: the record against the rules, the pages
// against the record. No record passes with a note.
func runCheck(root string, stdout, stderr io.Writer) int {
	doc, committed, err := readRecord(root)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, logLead+err.Error())
		return exitFindings
	}
	var findings []string
	if !committed {
		_, _ = fmt.Fprintf(stdout, logLead+"note: no %s, so nothing is published yet\n", recordPath)
	} else {
		f, notes := review(doc)
		findings = append(findings, f...)
		for _, n := range notes {
			_, _ = fmt.Fprintln(stdout, logLead+"note: "+n)
		}
	}
	_, stale, err := applyPages(root, doc.Rows, true)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, logLead+err.Error())
		return exitFindings
	}
	findings = append(findings, stale...)
	for _, f := range findings {
		_, _ = fmt.Fprintln(stderr, logLead+f)
	}
	if len(findings) > 0 {
		return exitFindings
	}
	_, _ = fmt.Fprintf(stdout, logLead+"%s and the pages drawn from it agree (%d row(s))\n", recordPath, len(doc.Rows))
	return exitOK
}

// prepareDryRun builds the throwaway tree: a copy of the record, if there
// is one, and of both pages, so the rehearsal draws the blocks the
// repository actually carries. An earlier rehearsal is removed first.
func prepareDryRun(root string) (string, error) {
	scratch := filepath.Join(root, dryRunDir)
	if err := os.RemoveAll(scratch); err != nil {
		return "", fmt.Errorf("clear %s: %w", dryRunDir, err)
	}
	paths := []string{recordPath}
	for _, p := range pages {
		paths = append(paths, p.Path)
	}
	for _, rel := range paths {
		body, err := os.ReadFile(filepath.Join(root, rel)) //nolint:gosec // G304: this command's own paths
		if errors.Is(err, os.ErrNotExist) && rel == recordPath {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("read %s to rehearse it: %w", rel, err)
		}
		dst := filepath.Join(scratch, rel)
		if err = os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
			return "", fmt.Errorf("make the dry-run directory: %w", err)
		}
		if err = os.WriteFile(dst, body, 0o600); err != nil { //nolint:gosec // G703: one of this command's own paths, joined under its own dist directory
			return "", fmt.Errorf("copy %s: %w", rel, err)
		}
	}
	return scratch, nil
}

// bannerDryRun marks every rehearsed page as a rehearsal.
func bannerDryRun(scratch string, stdout io.Writer) error {
	for _, p := range pages {
		path := filepath.Join(scratch, p.Path)
		body, err := os.ReadFile(path) //nolint:gosec // G304: a page this command just wrote under dist/
		if err != nil {
			return fmt.Errorf("read the rehearsed %s: %w", p.Path, err)
		}
		if err = os.WriteFile(path, []byte(withBanner(string(body), p.Lang.banner)), 0o600); err != nil { //nolint:gosec // G703: a page this command just wrote under its own dist directory
			return fmt.Errorf("mark the rehearsed %s: %w", p.Path, err)
		}
		_, _ = fmt.Fprintf(stdout, logLead+"rehearsed %s\n", filepath.Join(dryRunDir, p.Path))
	}
	return nil
}
