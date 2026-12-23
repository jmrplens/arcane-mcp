// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/cmd/audit_e2e_coverage/ledger"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

// Exit statuses: findings and failures to run are told apart.
const (
	exitOK       = 0
	exitFindings = 1
	exitUsage    = 2
)

// recordRelPath is the committed record, relative to the repository root.
const recordRelPath = "test/e2e/coverage-record.json"

// localRecordRelPath is where -local folds a development run (git-ignored):
// the committed record is CI's (D59).
const localRecordRelPath = "test/e2e/coverage-record.local.json"

// options is one invocation.
type options struct {
	root, ledgerPath, untestedPath, recordPath, suite, floorPath string

	record, render, static, checkRecord, checkPage, list bool
	// forbidV3Sync fails on any leftover of the Arcane v3 sync (v3sync.go).
	forbidV3Sync                bool
	allowPartial, allowFailures bool
	// local marks a development record: folded beside the committed one,
	// without pages, and judged without the canonical rules.
	local bool
	// adopt takes the canonical record from a GitHub Actions run.
	adopt     bool
	adoptOpts adoptOptions

	// catalog, env and skips replace the real catalog and declarations in
	// tests; capabilities replaces the served prompts, resources and
	// completions, and modeTests the required HTTP mode scenarios (none
	// are judged with a test catalog unless they are set).
	catalog      *catalogInfo
	capabilities *capabilityInfo
	modeTests    []string
	env          []environmentSkip
	skips        []skipDeclaration
	now          func() time.Time
}

func main() {
	os.Exit(realMain(os.Args[1:], os.Stdout, os.Stderr))
}

// realMain is main without the process.
func realMain(args []string, stdout, stderr io.Writer) int {
	opts, code := parseFlags(args, stderr)
	if code != exitOK {
		return code
	}
	return run(opts, stdout, stderr)
}

func parseFlags(args []string, stderr io.Writer) (o options, code int) {
	fs := flag.NewFlagSet("audit_e2e_coverage", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var check bool
	fs.StringVar(&o.root, "root", ".", "repository root")
	fs.StringVar(&o.ledgerPath, "ledger", "test/e2e/.ledger.json", "ledger written by the live suite (with -record)")
	fs.StringVar(&o.untestedPath, "untested", "test/e2e/untested.yaml", "actions the estate cannot exercise, with reasons")
	fs.StringVar(&o.recordPath, "record-path", recordRelPath, "the committed coverage record")
	fs.StringVar(&o.floorPath, "floor", floorRelPath, "the asserted floor the canonical record must reach (raised by -adopt)")
	fs.StringVar(&o.suite, "suite", suiteDir, "the e2e suite's directory (with -static)")
	fs.BoolVar(&o.record, "record", false, "fold the ledger of the last live run into the record, then redraw the pages")
	fs.BoolVar(&o.render, "render", false, "reclassify the record under the current declarations and redraw the pages, offline")
	fs.BoolVar(&o.static, "static", false, "scan the suite's sources for the actions each scenario names")
	fs.BoolVar(&o.checkRecord, "check-record", false, "judge the committed record against the catalog, the declarations and the suite")
	fs.BoolVar(&o.checkPage, "check-page", false, "compare the committed pages with a fresh rendering of the record")
	fs.BoolVar(&check, "check", false, "the offline gate: -static -check-record -check-page")
	fs.BoolVar(&o.forbidV3Sync, "forbid-v3-sync", false, "fail on any leftover of the Arcane v3 sync: a v3-sync skip, a skipV3Sync call, a v3-sync: untested entry (CI on main; runs alone)")
	fs.BoolVar(&o.list, "list", false, "print every action's status (from the record) and the tests that name it (from the scan)")
	fs.BoolVar(&o.allowPartial, "allow-partial", false, "with -record, accept a ledger from a run filtered with -run or -skip")
	fs.BoolVar(&o.allowFailures, "allow-failures", false, "with -record, accept a ledger whose run had failing subtests")
	fs.BoolVar(&o.local, "local", false, "a development record: -record folds to "+localRecordRelPath+" without pages, -check-record skips the canonical rules (CI, stdio, cgroup v2)")
	fs.BoolVar(&o.adopt, "adopt", false, "take the canonical record from a GitHub Actions run (GITHUB_TOKEN), judge it, and write it with the pages")
	fs.StringVar(&o.adoptOpts.commit, "adopt-commit", "", "with -adopt, the commit whose newest completed e2e.yml run to take (it must have succeeded): its SHA, full or abbreviated (at least 7 hex digits naming one commit, locally or on GitHub)")
	fs.Int64Var(&o.adoptOpts.runID, "adopt-run", 0, "with -adopt, the run to take (any workflow whose job uploaded the artifact; it must have succeeded)")
	fs.StringVar(&o.adoptOpts.artifact, "adopt-artifact", defaultArtifact, "with -adopt, the artifact holding the record")
	fs.StringVar(&o.adoptOpts.repo, "repo", defaultRepo, "with -adopt, the repository (owner/name)")
	fs.StringVar(&o.adoptOpts.api, "api", defaultAPI, "with -adopt, the GitHub API base URL")
	if err := fs.Parse(args); err != nil {
		return o, exitUsage
	}
	if fs.NArg() > 0 {
		printf(stderr, "audit_e2e_coverage: unexpected arguments: %v\n", fs.Args())
		return o, exitUsage
	}
	if check {
		o.static, o.checkRecord, o.checkPage = true, true, true
	}
	if o.local && (o.render || o.checkPage || o.adopt) {
		printf(stderr, "audit_e2e_coverage: -local is a development record without pages: it does not go with -render, -check-page, -check or -adopt\n")
		return o, exitUsage
	}
	if o.adopt && (o.record || o.render) {
		printf(stderr, "audit_e2e_coverage: -adopt writes the record itself: it does not go with -record or -render\n")
		return o, exitUsage
	}
	if o.local && o.recordPath == recordRelPath {
		o.recordPath = localRecordRelPath
	}
	if o.forbidV3Sync && o.anyMode() {
		printf(stderr, "audit_e2e_coverage: -forbid-v3-sync runs alone\n")
		return o, exitUsage
	}
	if !o.anyMode() && !o.forbidV3Sync {
		printf(stderr, "audit_e2e_coverage: nothing to do: give -record, -render, -check (or -static, -check-record, -check-page), -list or -forbid-v3-sync\n")
		return o, exitUsage
	}
	return o, exitOK
}

// anyMode reports whether a mode other than -forbid-v3-sync was asked for.
func (o options) anyMode() bool {
	return o.record || o.render || o.static || o.checkRecord || o.checkPage || o.list || o.adopt
}

// path resolves a path against the root.
func (o options) path(p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(o.root, p)
}

// run executes the modes in order: fold, reclassify, scan, judge.
func run(o options, stdout, stderr io.Writer) int {
	status, err := o.execute(stdout)
	if err != nil {
		printf(stderr, "audit_e2e_coverage: %v\n", err)
		return exitUsage
	}
	return status
}

// execute is run's work: it returns the exit status, or an error for a
// usage or I/O failure.
func (o options) execute(stdout io.Writer) (int, error) {
	cat, err := o.catalogInfo()
	if err != nil {
		return exitUsage, err
	}
	untested, err := loadUntested(o.path(o.untestedPath))
	if err != nil {
		return exitUsage, err
	}
	if o.forbidV3Sync {
		return o.checkV3Sync(stdout, untested)
	}
	env, decl := o.declarations(untested)
	if o.adopt {
		return o.adoptRecord(cat, decl, untested, env, stdout)
	}
	var rec *record
	if o.record || o.render {
		if rec, err = o.recordOrRender(cat, decl, stdout); err != nil {
			return exitUsage, err
		}
	}

	status := exitOK
	var static *staticResult
	if o.needsScan() {
		if static, err = scanSuite(o.path(o.suite), cat, untested, env); err != nil {
			return exitUsage, err
		}
	}
	if o.static {
		failed, staticErr := o.printStatic(stdout, static, cat)
		if staticErr != nil {
			return exitUsage, staticErr
		}
		if failed {
			status = exitFindings
		}
	}
	if rec == nil && o.needsRecord() {
		if rec, err = loadRecord(o.path(o.recordPath)); err != nil {
			return exitUsage, err
		}
		if rec.legacy {
			// Read in schema 2's terms: its statuses are recomputed.
			classify(rec, decl)
		}
	}
	clean, err := o.judge(stdout, rec, cat, decl, static)
	if err != nil {
		return exitUsage, err
	}
	if !clean {
		status = exitFindings
	}
	if o.list {
		printList(stdout, rec, static, cat)
	}
	return status, nil
}

// declarations are the environment skips (o.env in tests) and every
// declaration the record is judged by (o.skips in tests).
func (o options) declarations(untested []untestedEntry) ([]environmentSkip, declarations) {
	env := o.env
	if env == nil {
		env = environmentSkips
	}
	decl := newDeclarations(untested, env)
	decl.skips = o.skips
	if o.skips == nil {
		decl.skips = skipDeclarations
	}
	return env, decl
}

// printStatic is -static: the scan's verdict with the capability gate and
// the required HTTP mode scenarios added, printed; failed reports findings.
func (o options) printStatic(stdout io.Writer, static *staticResult, cat catalogInfo) (bool, error) {
	if err := o.staticCapabilities(static); err != nil {
		return false, err
	}
	judgeModesStatic(static, o.requiredModes())
	printStatic(stdout, static, cat)
	return static.failed(), nil
}

// floorFile is the floor file's path (floorRelPath unless -floor names
// another).
func (o options) floorFile() string {
	if o.floorPath == "" {
		return o.path(floorRelPath)
	}
	return o.path(o.floorPath)
}

// needsScan reports whether a mode reads the suite's sources.
func (o options) needsScan() bool { return o.static || o.list || o.checkRecord }

// needsRecord reports whether a mode reads the record.
func (o options) needsRecord() bool { return o.checkRecord || o.checkPage || o.list }

// recordOrRender is -record (fold the ledger into a new record) or -render
// (reclassify the committed record); either writes the record and its
// pages.
func (o options) recordOrRender(cat catalogInfo, decl declarations, stdout io.Writer) (*record, error) {
	if o.record {
		return o.foldLedger(cat, decl, stdout)
	}
	rec, err := loadRecord(o.path(o.recordPath))
	if err != nil {
		return nil, err
	}
	err = o.writeRecord(rec, cat, decl, stdout)
	if err != nil {
		return nil, err
	}
	return rec, nil
}

// judge runs -check-record and -check-page, when given, and reports whether
// neither found anything.
func (o options) judge(stdout io.Writer, rec *record, cat catalogInfo, decl declarations, static *staticResult) (bool, error) {
	clean := !o.checkRecord || o.judgeRecord(stdout, rec, cat, decl, static)
	if o.checkPage {
		fresh, err := o.checkPages(stdout, rec, cat)
		if err != nil {
			return false, err
		}
		clean = clean && fresh
	}
	return clean, nil
}

// judgeRecord is -check-record: it prints the verdict and reports whether
// the record has no findings.
func (o options) judgeRecord(stdout io.Writer, rec *record, cat catalogInfo, decl declarations, static *staticResult) bool {
	now := time.Now
	if o.now != nil {
		now = o.now
	}
	v := checkRecord(rec, cat, decl, static, now())
	if !o.local {
		checkCanonical(v, rec)
	}
	floor, err := loadFloor(o.floorFile())
	if err != nil {
		v.failf("record-floor: %v", err)
	} else {
		checkFloor(v, rec, floor, o.local)
		judgeModesRecord(v, rec, o.requiredModes(), floor.Modes, o.local)
	}
	printVerdict(stdout, "record", v)
	if len(v.Findings) > 0 {
		return false
	}
	printf(stdout, "e2e record: %d/%d actions asserted on all three surfaces, floor %d (%s, %s, over %s, cgroup v%s); %s\n",
		rec.Summary.Statuses[statusCovered], rec.Summary.Actions, floor.Covered, rec.Run.Date, shortCommit(rec.Run.Commit),
		rec.Run.Transport, rec.Run.Host.CgroupVersion, statusLine(rec))
	return true
}

// checkPages is -check-page: it lists the pages that differ from a fresh
// rendering of the record and reports whether there are none.
func (o options) checkPages(stdout io.Writer, rec *record, cat catalogInfo) (bool, error) {
	stale, err := syncPages(o.root, rec, cat, true)
	if err != nil {
		return false, err
	}
	for _, p := range stale {
		printf(stdout, "page-stale: %s does not match the record: make gen-e2e-coverage-page\n", p)
	}
	return len(stale) == 0, nil
}

// catalogInfo builds the catalog the record is judged against.
func (o options) catalogInfo() (catalogInfo, error) {
	if o.catalog != nil {
		return *o.catalog, nil
	}
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		return catalogInfo{}, err
	}
	info := catalogInfo{domain: map[string]string{}}
	for _, s := range cat.Actions() {
		info.ids = append(info.ids, s.ID)
		info.domain[s.ID] = s.Domain
	}
	sort.Strings(info.ids)
	return info, nil
}

// foldLedger is -record.
func (o options) foldLedger(cat catalogInfo, decl declarations, stdout io.Writer) (*record, error) {
	l, err := ledger.Load(o.path(o.ledgerPath))
	if err != nil {
		return nil, fmt.Errorf("%w (run make test-e2e first)", err)
	}
	rec, notes, err := fold(l, cat, foldOptions{allowPartial: o.allowPartial, allowFailures: o.allowFailures})
	if err != nil {
		return nil, err
	}
	for _, n := range notes {
		printf(stdout, "note: %s\n", n)
	}
	return rec, o.writeRecord(rec, cat, decl, stdout)
}

// writeRecord classifies the record and writes it with both pages; a
// legacy record (schema 1) gets its pages only, never written back.
func (o options) writeRecord(rec *record, cat catalogInfo, decl declarations, stdout io.Writer) error {
	classify(rec, decl)
	if !rec.legacy {
		data, err := encodeRecord(rec)
		if err != nil {
			return err
		}
		if writeErr := writeFile(o.path(o.recordPath), data); writeErr != nil {
			return writeErr
		}
	}
	what := "the pages"
	if o.local {
		what = "no pages (a local record; the pages show the committed one)"
	} else if _, err := syncPages(o.root, rec, cat, false); err != nil {
		return err
	}
	written := o.recordPath
	if rec.legacy {
		written = "nothing to " + o.recordPath + " (a schema 1 record is read, never written back)"
	}
	printf(stdout, "e2e record: wrote %s and %s: %d/%d actions asserted on all three surfaces; %s\n",
		written, what, rec.Summary.Statuses[statusCovered], rec.Summary.Actions, statusLine(rec))
	for _, n := range intermittentNotes(rec, decl) {
		printf(stdout, "note (record): %s\n", n)
	}
	return nil
}

// adoptRecord is -adopt: it takes the record of a GitHub Actions run,
// reclassifies it under the current declarations, judges it as the committed
// record (the scan included), and writes it with the pages only when the
// judgement finds nothing.
func (o options) adoptRecord(cat catalogInfo, decl declarations, untested []untestedEntry, env []environmentSkip, stdout io.Writer) (int, error) {
	a := o.adoptOpts
	if a.token == "" {
		a.token = os.Getenv("GITHUB_TOKEN")
	}
	if a.token == "" {
		return exitUsage, errNoToken
	}
	if a.client == nil {
		a.client = &http.Client{Timeout: 2 * time.Minute}
	}
	if a.dir == "" {
		a.dir = o.root
	}
	if a.runID == 0 && a.commit != "" {
		full, where, err := a.resolveCommit()
		if err != nil {
			return exitUsage, err
		}
		if where != "" {
			printf(stdout, "e2e adopt: commit %s is %s (%s)\n", a.commit, full, where)
		}
		a.commit = full
	}
	rec, run, err := fetchCIRecord(a)
	if err != nil {
		return exitUsage, err
	}
	printf(stdout, "e2e adopt: run %d (%s, attempt %d) of commit %s, artifact %s\n", run.ID, run.Path, run.RunAttempt, shortCommit(run.HeadSHA), a.artifact)
	if rec.legacy {
		printf(stdout, "record-legacy: the record of run %d is schema %d, before the audit-confirmed credit: it asserts nothing; nothing written (adopt a run of a later commit)\n", run.ID, legacySchemaVersion)
		return exitFindings, nil
	}
	classify(rec, decl)
	static, err := scanSuite(o.path(o.suite), cat, untested, env)
	if err != nil {
		return exitUsage, err
	}
	now := time.Now
	if o.now != nil {
		now = o.now
	}
	v := checkRecord(rec, cat, decl, static, now())
	checkCanonical(v, rec)
	floor, err := loadFloor(o.floorFile())
	if err != nil {
		return exitUsage, err
	}
	// Adoption writes the floor, so a missing file is its first one.
	floor.missing = false
	checkFloor(v, rec, floor, false)
	judgeModesRecord(v, rec, o.requiredModes(), floor.Modes, false)
	printVerdict(stdout, "record", v)
	if len(v.Findings) > 0 {
		printf(stdout, "e2e adopt: the record of run %d has findings; nothing written\n", run.ID)
		if rec.Summary.Statuses[statusCovered] < floor.Covered {
			printf(stdout, "e2e adopt: %s\n", outageHint(decl))
		}
		return exitFindings, nil
	}
	if writeErr := o.writeRecord(rec, cat, decl, stdout); writeErr != nil {
		return exitUsage, writeErr
	}
	covered, raised, err := raiseFloor(o.floorFile(), rec, o.requiredModes())
	if err != nil {
		return exitUsage, err
	}
	if raised {
		printf(stdout, "e2e adopt: raised the asserted floor to %d (%s)\n", covered, floorRelPath)
	}
	return exitOK, nil
}

// statusLine spells the status counts other than covered.
func statusLine(rec *record) string {
	var parts []string
	for _, st := range statuses[1:] {
		parts = append(parts, fmt.Sprintf("%d %s", rec.Summary.Statuses[st], strings.ReplaceAll(st, "_", " ")))
	}
	return strings.Join(parts, ", ")
}

func printStatic(w io.Writer, r *staticResult, cat catalogInfo) {
	for _, f := range r.Findings {
		printf(w, "%s\n", f)
	}
	for _, n := range r.Notes {
		printf(w, "note: %s\n", n)
	}
	referenced := 0
	for _, id := range cat.ids {
		if len(r.References[id]) > 0 {
			referenced++
		}
	}
	printf(w, "e2e static: %d/%d actions named by %d Test functions; %d dynamic call sites; %d findings\n",
		referenced, len(cat.ids), len(r.TestFuncs), len(r.Dynamic), len(r.Findings))
}

func printVerdict(w io.Writer, what string, v *verdict) {
	for _, f := range v.Findings {
		printf(w, "%s\n", f)
	}
	notes := append([]string(nil), v.Notes...)
	sort.Strings(notes)
	for _, n := range notes {
		printf(w, "note (%s): %s\n", what, n)
	}
}

func printList(w io.Writer, rec *record, static *staticResult, cat catalogInfo) {
	for _, id := range cat.ids {
		status, states := "absent from the record", ""
		if ar := rec.Actions[id]; ar != nil {
			status = ar.Status
			var parts []string
			for _, surface := range surfacecall.Surfaces {
				if c := ar.Surfaces[surface]; c != nil {
					parts = append(parts, surface[:3]+"="+c.State)
				}
			}
			states = strings.Join(parts, " ")
		}
		printf(w, "%-46s %-14s %-60s %s\n", id, status, states, strings.Join(static.Tests[id], ","))
	}
}

// printf writes to a report stream; a failed write to stdout or stderr has
// nowhere better to be reported.
func printf(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}
