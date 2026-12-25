// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/cmd/audit_e2e_coverage/ledger"
	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
)

// recordSchemaVersion is the version of the committed record's shape. A
// record of another version is refused rather than half read, but for
// schema 1 (legacySchemaVersion), read as a record whose credit no audit
// record confirmed.
const recordSchemaVersion = 2

// legacySchemaVersion is the record from before the server's audit log
// confirmed each call: its succeeded cells were
// credited on the call's answer alone, so they read as call_only and its
// failure_only cells as error_only. Such a record is judged and rendered,
// but never written back: the next record CI folds replaces it.
const legacySchemaVersion = 1

// recordNote opens the committed document.
const recordNote = "What the live e2e suite exercised, per catalog action and tool surface, in one full run " +
	"against the Docker-in-Docker Arcane estate. Folded from test/e2e/.ledger.json by `make e2e-coverage-record`; " +
	"statuses and the pages site/src/content/docs/{,es/}testing/e2e-coverage.md are redrawn from it by " +
	"`make gen-e2e-coverage-page`; `make check-e2e-coverage` checks it offline. See cmd/audit_e2e_coverage/doc.go."

// Cell states: facts of the run, the first that applies (as
// gitlab-mcp-server credits a cell).
const (
	// stateAsserted: a call that had to succeed (Must) did, in a test that
	// passed, and the server's audit record confirmed it ran that action
	// on that surface.
	stateAsserted = "asserted"
	// stateCallOnly: a call outside a cleanup succeeded in a test that
	// passed, but none was an asserted one: a plain Call whose result the
	// scenario read itself, or a Must no audit record confirmed.
	stateCallOnly = "call_only"
	// stateTestFailed: such a call succeeded, but only in tests that failed.
	stateTestFailed = "test_failed"
	// statePreviewOnly: safe mode previewed the action (the audit record's
	// outcome), and no call ran it.
	statePreviewOnly = "preview_only"
	// stateCleanupOnly: only end-of-scenario cleanups succeeded.
	stateCleanupOnly = "cleanup_only"
	// stateErrorOnly: calls were made and all failed (mustFail says whether
	// a MustFail asked for that).
	stateErrorOnly = "error_only"
	stateNotCalled = "not_called"
)

// cellStates lists the cell states in the order the pages show them.
var cellStates = []string{stateAsserted, stateCallOnly, stateTestFailed, statePreviewOnly, stateCleanupOnly, stateErrorOnly, stateNotCalled}

// exercisedStates are the states that say the action ran and answered.
var exercisedStates = map[string]bool{stateAsserted: true, stateCallOnly: true}

// Action statuses: derived from the cells and the declarations.
const (
	// statusCovered: asserted on all three surfaces (the level the floor
	// counts).
	statusCovered = "covered"
	// statusExercised: on every surface asserted or called, not asserted on
	// all three.
	statusExercised    = "exercised"
	statusPartial      = "partial"
	statusPreviewOnly  = "preview_only"
	statusErrorOnly    = "error_only"
	statusCleanupOnly  = "cleanup_only"
	statusEnvironment  = "environment"
	statusUntested     = "untested"
	statusNotExercised = "not_exercised"
)

// statuses lists the action statuses in the order the pages show them.
var statuses = []string{
	statusCovered, statusExercised, statusPartial, statusPreviewOnly, statusCleanupOnly, statusErrorOnly, statusEnvironment, statusUntested, statusNotExercised,
}

// gapStatuses are the statuses no declaration accounts for: an action not
// exercised on every surface. An exercised action is no gap; the asserted
// floor (floor.go) is what holds the asserted credit.
var gapStatuses = map[string]bool{statusPartial: true, statusPreviewOnly: true, statusCleanupOnly: true, statusErrorOnly: true, statusNotExercised: true}

// record is the committed coverage record.
type record struct {
	recordHead
	Actions map[string]*actionRecord `json:"actions"`
	// legacy marks a schema 1 record read in schema 2's terms
	// (legacySchemaVersion): never written back.
	legacy bool
}

// recordHead is everything in the record but the actions.
type recordHead struct {
	SchemaVersion int         `json:"schemaVersion"`
	Note          string      `json:"note"`
	Run           runInfo     `json:"run"`
	Tests         testSummary `json:"tests"`
	Summary       summary     `json:"summary"`
}

// runInfo is the provenance of the run the record was folded from.
type runInfo struct {
	// Date is the day the run started (UTC), which the age note reads.
	Date            string `json:"date"`
	Started         string `json:"started"`
	Finished        string `json:"finished"`
	DurationSeconds int    `json:"durationSeconds"`
	Commit          string `json:"commit"`
	// Dirty says the working tree had uncommitted changes to tracked files.
	Dirty         bool   `json:"dirty"`
	ArcaneVersion string `json:"arcaneVersion"`
	GoVersion     string `json:"goVersion"`
	// Invocations is how many go test runs wrote the ledger; Filters their
	// -run / -skip patterns, if any.
	Invocations int      `json:"invocations"`
	Filters     []string `json:"filters,omitempty"`
	// TimedOut says an invocation was cut by go test's -timeout: the
	// ledger holds what its watchdog saved shortly before (ledger.Saver).
	TimedOut bool `json:"timedOut,omitempty"`
	// Transport is how the scenarios reached arcane-mcp: stdio or http
	// through the real binary, inproc in the test process. A record makes
	// a claim about the binary only over stdio or http (-check-record).
	Transport string `json:"transport,omitempty"`
	// Host is the machine whose Docker ran the estate; host-dependent
	// declarations (declarations.go) are judged against it.
	Host *ledger.Host `json:"host,omitempty"`
	// CI is the GitHub Actions run the record comes from: required of the
	// committed (canonical) record, D59.
	CI *ledger.CIRun `json:"ci,omitempty"`
}

// testSummary is how the scenario subtests ended.
type testSummary struct {
	Subtests int           `json:"subtests"`
	Passed   int           `json:"passed"`
	Failed   int           `json:"failed"`
	Skipped  int           `json:"skipped"`
	Skips    []skippedTest `json:"skips,omitempty"`
	// Failures names every failed test, parents that hold shared fixtures
	// included.
	Failures []string `json:"failures,omitempty"`
}

// skippedTest is one subtest that skipped, with its reason.
type skippedTest struct {
	Test   string `json:"test"`
	Reason string `json:"reason"`
}

// summary is the headline counts, derived like the statuses.
type summary struct {
	Actions int `json:"actions"`
	Domains int `json:"domains"`
	// Statuses counts actions per status.
	Statuses map[string]int `json:"statuses"`
	// Surfaces counts cells per surface and state.
	Surfaces map[string]map[string]int `json:"surfaces"`
	// Levels counts actions by where they are asserted, as
	// gitlab-mcp-server's report does.
	Levels levels `json:"levels"`
}

// levels counts actions by the surfaces their cells are asserted on: L1 on
// any, L2 on the dynamic one (the default surface), L3 on all three (the
// covered status, which the floor holds).
type levels struct {
	L1 int `json:"l1"`
	L2 int `json:"l2"`
	L3 int `json:"l3"`
}

// actionRecord is one catalog action.
type actionRecord struct {
	Domain   string           `json:"domain"`
	Status   string           `json:"status"`
	Reason   string           `json:"reason,omitempty"`
	Surfaces map[string]*cell `json:"surfaces"`
}

// cell is one action on one surface.
type cell struct {
	State string `json:"state"`
	// MustFail says a MustFail call failed as the scenario expected (the
	// failure path was exercised), whatever the state.
	MustFail bool `json:"mustFail,omitempty"`
	// Tests are the top-level tests behind the state.
	Tests []string `json:"tests,omitempty"`
	// Error is the last error text of an error_only cell.
	Error string `json:"error,omitempty"`
	// Unconfirmed says a call that had to succeed did, in a passing test,
	// with no audit record to confirm it: the harness could not read the
	// server's log, or the server logged another action. It is not
	// credited as asserted.
	Unconfirmed bool `json:"unconfirmed,omitempty"`
}

// catalogInfo is what the record needs of the catalog.
type catalogInfo struct {
	ids    []string
	domain map[string]string
}

// has reports whether id is a catalog action.
func (c catalogInfo) has(id string) bool {
	_, ok := c.domain[id]
	return ok
}

// hasDomain reports whether the catalog has an action of domain.
func (c catalogInfo) hasDomain(domain string) bool {
	for _, d := range c.domain {
		if d == domain {
			return true
		}
	}
	return false
}

// foldOptions relax the refusals of fold.
type foldOptions struct {
	allowPartial  bool
	allowFailures bool
}

// errUnconfirmed is a ledger whose calls no audit record confirmed.
var errUnconfirmed = errors.New("the ledger was written by a suite that did not read the server's audit records (ledger version 2 or older), so no call can be credited as asserted; delete test/e2e/.ledger.json and run make test-e2e")

// timeoutFailure is the entry of tests.failures for a run cut by go test's
// -timeout.
const timeoutFailure = "(go test -timeout)"

// errNoRun is a ledger without run provenance.
var errNoRun = errors.New("the ledger records no run: it was written by a suite older than ledger version 2, or by no suite at all; run make test-e2e")

// fold turns the ledger of a live run into a record (not yet classified).
// The notes it returns are ledger actions the catalog does not have.
func fold(l *ledger.Ledger, cat catalogInfo, opts foldOptions) (*record, []string, error) {
	if len(l.Runs) == 0 {
		return nil, nil, errNoRun
	}
	if !l.Confirming() {
		return nil, nil, errUnconfirmed
	}
	run, err := runOf(l.Runs)
	if err != nil {
		return nil, nil, err
	}
	if len(run.Filters) > 0 && !opts.allowPartial {
		return nil, nil, fmt.Errorf("the ledger comes from a filtered run (%s): a partial run is not a coverage claim about the tests it left out; run make test-e2e, or pass -allow-partial",
			strings.Join(run.Filters, "; "))
	}
	tests := testsOf(l)
	run.TimedOut = slices.ContainsFunc(l.Runs, func(r ledger.Run) bool { return r.TimedOut })
	if run.TimedOut {
		// The tests it cut are failed in the ledger already (ledger.Saver);
		// this names the cut itself, which a test list alone does not show.
		tests.Failures = append(tests.Failures, timeoutFailure)
	}
	if len(tests.Failures) > 0 && !opts.allowFailures {
		return nil, nil, fmt.Errorf("tests failed (%s): fix them and run again, or pass -allow-failures",
			strings.Join(tests.Failures, ", "))
	}
	rec := &record{
		SchemaVersion: recordSchemaVersion, Note: recordNote, Run: run, Tests: tests,
		Actions: map[string]*actionRecord{},
	}
	for _, id := range cat.ids {
		ar := &actionRecord{Domain: cat.domain[id], Surfaces: map[string]*cell{}}
		for _, surface := range surfacecall.Surfaces {
			ar.Surfaces[surface] = cellOf(l, l.Actions[id][surface])
		}
		rec.Actions[id] = ar
	}
	var notes []string
	for id := range l.Actions {
		if !cat.has(id) {
			notes = append(notes, fmt.Sprintf("the ledger records %s, which the catalog does not have; left out of the record", id))
		}
	}
	sort.Strings(notes)
	return rec, notes, nil
}

// runOf folds the provenance of every go test run that wrote the ledger.
func runOf(runs []ledger.Run) (runInfo, error) {
	info := runInfo{Invocations: len(runs)}
	var first, last time.Time
	var total time.Duration
	for i, r := range runs {
		start, end, err := runTimes(r)
		if err != nil {
			return runInfo{}, err
		}
		total += end.Sub(start)
		if i == 0 || start.Before(first) {
			first = start
		}
		if i == 0 || end.After(last) {
			last = end
		}
		info.Filters = append(info.Filters, runFilters(r)...)
		if i > 0 {
			if mixErr := sameRecord(info, r); mixErr != nil {
				return runInfo{}, mixErr
			}
		}
		info.Commit, info.ArcaneVersion, info.GoVersion = r.Commit, r.ArcaneVersion, r.GoVersion
		info.Transport, info.Host, info.CI = r.Transport, hostOf(r.Host), r.CI
		info.Dirty = info.Dirty || r.Dirty
	}
	info.Date = first.UTC().Format(time.DateOnly)
	info.Started = first.UTC().Format(time.RFC3339)
	info.Finished = last.UTC().Format(time.RFC3339)
	info.DurationSeconds = int(total.Seconds())
	return info, nil
}

// runTimes parses when a run started and finished.
func runTimes(r ledger.Run) (start, end time.Time, err error) {
	start, err = time.Parse(time.RFC3339, r.Started)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("run %s: start %q: %w", r.ID, r.Started, err)
	}
	end, err = time.Parse(time.RFC3339, r.Finished)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("run %s: end %q: %w", r.ID, r.Finished, err)
	}
	return start, end, nil
}

// runFilters spells the go test flags that kept a run from being a full one.
func runFilters(r ledger.Run) []string {
	var out []string
	if r.Filter != "" {
		out = append(out, "-run "+r.Filter)
	}
	if r.SkipFilter != "" {
		out = append(out, "-skip "+r.SkipFilter)
	}
	return out
}

// sameRecord refuses a run that cannot share a record with the runs folded
// into info so far: another transport, another host or another CI run.
func sameRecord(info runInfo, r ledger.Run) error {
	if r.Transport != info.Transport {
		return fmt.Errorf("the ledger mixes runs over %s and over %s: one record is one transport; delete test/e2e/.ledger.json and run make test-e2e again",
			transportName(info.Transport), transportName(r.Transport))
	}
	if !sameHost(hostOf(r.Host), info.Host) {
		return errors.New("the ledger mixes runs on different hosts: one record is one host; delete test/e2e/.ledger.json and run make test-e2e again")
	}
	if !sameCI(r.CI, info.CI) {
		return errors.New("the ledger mixes runs of different CI runs, or CI and local runs: delete test/e2e/.ledger.json and run make test-e2e again")
	}
	return nil
}

// transportName spells a run's transport for a message.
func transportName(t string) string {
	if t == "" {
		return "an unrecorded transport"
	}
	return t
}

// hostOf is a run's host as the record keeps it: the kernel cut to its
// major and minor version, whatever an older ledger recorded.
func hostOf(h *ledger.Host) *ledger.Host {
	if h == nil {
		return nil
	}
	cp := *h
	cp.Kernel = ledger.KernelSeries(cp.Kernel)
	return &cp
}

// sameCI reports whether two invocations belong to the same CI run (or
// both to none).
func sameCI(a, b *ledger.CIRun) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Repository == b.Repository && a.RunID == b.RunID && a.RunAttempt == b.RunAttempt
}

// sameHost reports whether two runs describe the same host.
func sameHost(a, b *ledger.Host) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// testsOf counts the scenario subtests (names with a '/': a parent test that
// only holds shared fixtures is not a scenario run) by status.
func testsOf(l *ledger.Ledger) testSummary {
	var s testSummary
	names := make([]string, 0, len(l.Tests))
	for name := range l.Tests {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		r := l.Tests[name]
		if !strings.Contains(name, "/") {
			// A parent that only holds shared fixtures: its failure and its
			// skip are listed (the skip gate judges the skip), but it is not
			// a scenario subtest.
			switch r.Status {
			case ledger.StatusFail:
				s.Failures = append(s.Failures, name)
			case ledger.StatusSkip:
				s.Skips = append(s.Skips, skippedTest{Test: name, Reason: r.Reason})
			}
			continue
		}
		s.Subtests++
		switch r.Status {
		case ledger.StatusFail:
			s.Failed++
			s.Failures = append(s.Failures, name)
		case ledger.StatusSkip:
			s.Skipped++
			s.Skips = append(s.Skips, skippedTest{Test: name, Reason: r.Reason})
		default:
			s.Passed++
		}
	}
	return s
}

// cellTests sorts an entry's tests by what their calls showed.
type cellTests struct {
	asserted, passing, failing, previews, cleanups, callers []string
	// unconfirmed: a passing test's Must succeeded with no audit record to
	// confirm it.
	unconfirmed bool
}

// add files one test's counts; failed says the test failed.
func (ct *cellTests) add(test string, counts *ledger.Counts, failed bool) {
	if counts.Calls > counts.Cleanups {
		ct.callers = append(ct.callers, test)
	}
	own := counts.Successes - counts.Cleanups
	switch {
	case failed:
		// A failed test asserts nothing, whatever its records said.
		if own > 0 {
			ct.failing = append(ct.failing, test)
		}
	case counts.Asserted > 0:
		ct.asserted = append(ct.asserted, test)
	case own > 0:
		ct.passing = append(ct.passing, test)
	}
	// A Must's success is a success outside a cleanup, so this implies
	// own > 0.
	if !failed && counts.MustSuccesses > counts.Asserted {
		ct.unconfirmed = true
	}
	if counts.Previews > 0 {
		ct.previews = append(ct.previews, test)
	}
	if counts.Cleanups > 0 {
		ct.cleanups = append(ct.cleanups, test)
	}
}

// cellOf judges one ledger entry.
func cellOf(l *ledger.Ledger, e *ledger.Entry) *cell {
	if e == nil || e.Calls == 0 {
		return &cell{State: stateNotCalled}
	}
	var ct cellTests
	for _, test := range e.SortedTests() {
		r := l.Tests[test]
		ct.add(test, e.Tests[test], r != nil && r.Status == ledger.StatusFail)
	}
	c := &cell{MustFail: e.ExpectedFailures > 0, Unconfirmed: ct.unconfirmed}
	asserted, passing, failing, previews, cleanups, callers := ct.asserted, ct.passing, ct.failing, ct.previews, ct.cleanups, ct.callers
	switch {
	case len(asserted) > 0:
		c.State, c.Tests = stateAsserted, topLevel(asserted)
	case len(passing) > 0:
		c.State, c.Tests = stateCallOnly, topLevel(passing)
	case len(e.Tests) == 0 && e.Successes > e.Cleanups:
		// A version 1 ledger knows no tests, nor what the server logged.
		c.State = stateCallOnly
	case len(failing) > 0:
		c.State, c.Tests = stateTestFailed, topLevel(failing)
	case len(previews) > 0:
		c.State, c.Tests = statePreviewOnly, topLevel(previews)
	case e.Cleanups > 0:
		c.State, c.Tests = stateCleanupOnly, topLevel(cleanups)
	default:
		c.State, c.Tests, c.Error = stateErrorOnly, topLevel(callers), e.LastError
	}
	return c
}

// topLevel maps full test names to their sorted, unique top-level tests.
func topLevel(tests []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range tests {
		if top := ledger.TopLevel(t); !seen[top] {
			seen[top] = true
			out = append(out, top)
		}
	}
	sort.Strings(out)
	return out
}

// classify sets every action's status and reason from its cells and the
// declarations, and recomputes the summary.
func classify(rec *record, decl declarations) {
	for id, ar := range rec.Actions {
		ar.Status, ar.Reason = statusOf(id, ar, decl, rec.Run.Host)
	}
	rec.Summary = summarize(rec)
}

// cellTally is what the cells of one action add up to.
type cellTally struct {
	asserted, exercised int // the surfaces in each state; asserted ones are exercised too
	// Whether some surface got no further than a preview, an error or a
	// cleanup.
	previewOnly, errorOnly, cleanupOnly bool
	// excused is whether a declaration covers every surface that was not
	// exercised, and reason the one of the last of them.
	excused bool
	reason  string
}

// tallyCells adds up the cells of one action in a run on host.
func tallyCells(id string, ar *actionRecord, decl declarations, host *ledger.Host) cellTally {
	t := cellTally{excused: true}
	for _, surface := range surfacecall.Surfaces {
		c := ar.Surfaces[surface]
		if c != nil && exercisedStates[c.State] {
			t.exercised++
			if c.State == stateAsserted {
				t.asserted++
			}
			continue
		}
		if c != nil {
			t.previewOnly = t.previewOnly || c.State == statePreviewOnly
			t.errorOnly = t.errorOnly || c.State == stateErrorOnly
			t.cleanupOnly = t.cleanupOnly || c.State == stateCleanupOnly
		}
		if e, ok := decl.environmentFor(id, c, host); ok {
			t.reason = e.Reason
		} else {
			t.excused = false
		}
	}
	return t
}

// statusOf derives one action's status in a run on host.
func statusOf(id string, ar *actionRecord, decl declarations, host *ledger.Host) (status, reason string) {
	t := tallyCells(id, ar, decl, host)
	all := len(surfacecall.Surfaces)
	switch {
	case t.asserted == all:
		return statusCovered, ""
	case t.exercised == all:
		return statusExercised, ""
	case decl.untested[id] != "":
		return statusUntested, decl.untested[id]
	case t.excused:
		return statusEnvironment, t.reason
	case t.exercised > 0:
		return statusPartial, ""
	case t.previewOnly:
		return statusPreviewOnly, ""
	case t.cleanupOnly:
		return statusCleanupOnly, ""
	case t.errorOnly:
		return statusErrorOnly, ""
	default:
		return statusNotExercised, ""
	}
}

// summarize counts statuses and cell states.
func summarize(rec *record) summary {
	s := summary{Actions: len(rec.Actions), Statuses: map[string]int{}, Surfaces: map[string]map[string]int{}}
	domains := map[string]bool{}
	for _, surface := range surfacecall.Surfaces {
		s.Surfaces[surface] = map[string]int{}
		for _, st := range cellStates {
			s.Surfaces[surface][st] = 0
		}
	}
	for _, st := range statuses {
		s.Statuses[st] = 0
	}
	for _, ar := range rec.Actions {
		domains[ar.Domain] = true
		s.count(ar)
	}
	s.Domains = len(domains)
	return s
}

// count adds one action's status, cell states and levels to s.
func (s *summary) count(ar *actionRecord) {
	s.Statuses[ar.Status]++
	asserted := 0
	for _, surface := range surfacecall.Surfaces {
		if c := ar.Surfaces[surface]; c != nil {
			s.Surfaces[surface][c.State]++
			if c.State == stateAsserted {
				asserted++
			}
		}
	}
	if asserted > 0 {
		s.Levels.L1++
	}
	if c := ar.Surfaces[config.SurfaceDynamic]; c != nil && c.State == stateAsserted {
		s.Levels.L2++
	}
	if asserted == len(surfacecall.Surfaces) {
		s.Levels.L3++
	}
}

// encodeRecord renders the record as JSON: the header indented, then one
// line per action surface, so a refresh diffs line by line.
func encodeRecord(rec *record) ([]byte, error) {
	raw, err := json.MarshalIndent(rec.recordHead, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode record: %w", err)
	}
	raw = bytes.TrimSuffix(raw, []byte("\n}"))
	var b bytes.Buffer
	b.Write(raw)
	b.WriteString(",\n  \"actions\": {")
	ids := make([]string, 0, len(rec.Actions))
	for id := range rec.Actions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for i, id := range ids {
		if i > 0 {
			b.WriteString(",")
		}
		err = encodeAction(&b, id, rec.Actions[id])
		if err != nil {
			return nil, err
		}
	}
	b.WriteString("\n  }\n}\n")
	return b.Bytes(), nil
}

// encodeAction writes one action of the record, a line per surface.
func encodeAction(b *bytes.Buffer, id string, ar *actionRecord) error {
	fmt.Fprintf(b, "\n    %s: {\n      \"domain\": %s,\n      \"status\": %s,", quote(id), quote(ar.Domain), quote(ar.Status))
	if ar.Reason != "" {
		fmt.Fprintf(b, "\n      \"reason\": %s,", quote(ar.Reason))
	}
	b.WriteString("\n      \"surfaces\": {")
	for i, surface := range sortedKeys(ar.Surfaces) {
		c, err := json.Marshal(ar.Surfaces[surface])
		if err != nil {
			return fmt.Errorf("encode record: %w", err)
		}
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(b, "\n        %s: %s", quote(surface), c)
	}
	b.WriteString("\n      }\n    }")
	return nil
}

// quote is a JSON string.
func quote(s string) string {
	b, err := json.Marshal(s)
	if err != nil { // a Go string always encodes; strconv's quoting is the closest fallback
		return strconv.Quote(s)
	}
	return string(b)
}

// sortedKeys returns a map's keys, sorted.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// decodeRecord reads a committed record.
func decodeRecord(raw []byte) (*record, error) {
	var rec record
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil, fmt.Errorf("decode record: %w", err)
	}
	switch rec.SchemaVersion {
	case recordSchemaVersion:
	case legacySchemaVersion:
		readLegacy(&rec)
	default:
		return nil, fmt.Errorf("the record is at schema %d and this command reads %d (and %d): fold a new one with make e2e-coverage-record",
			rec.SchemaVersion, recordSchemaVersion, legacySchemaVersion)
	}
	if rec.Actions == nil {
		rec.Actions = map[string]*actionRecord{}
	}
	return &rec, nil
}

// legacyStates maps a schema 1 record's cell states to schema 2's.
var legacyStates = map[string]string{"succeeded": stateCallOnly, "failure_only": stateErrorOnly}

// readLegacy reads a schema 1 record in schema 2's terms: what it called
// succeeded no audit record confirmed, so it is call_only; its statuses and
// summary are recomputed by the caller's classify.
func readLegacy(rec *record) {
	rec.legacy = true
	for _, ar := range rec.Actions {
		for _, c := range ar.Surfaces {
			if c != nil && legacyStates[c.State] != "" {
				c.State = legacyStates[c.State]
			}
		}
	}
}

// loadRecord reads the record file.
func loadRecord(path string) (*record, error) {
	raw, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("read record (fold one with make e2e-coverage-record after make test-e2e): %w", err)
	}
	return decodeRecord(raw)
}

// writeFile writes generated content (world-readable: it is committed).
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // committed sources are world-readable
		return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil { //nolint:gosec // committed sources are world-readable
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
