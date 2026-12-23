// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/cmd/audit_e2e_coverage/ledger"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
)

// testHost is a host description with the given cgroup version.
func testHost(cgroup string) *ledger.Host {
	return &ledger.Host{OS: "Ubuntu 24.04 LTS", Kernel: "6.8.0-1017-azure", Arch: "x86_64", Docker: "29.0.1", CgroupVersion: cgroup}
}

// fakeCatalog is a catalog of the given IDs, the domain before the dot.
func fakeCatalog(ids ...string) *catalogInfo {
	c := &catalogInfo{domain: map[string]string{}}
	for _, id := range ids {
		c.ids = append(c.ids, id)
		c.domain[id] = strings.SplitN(id, ".", 2)[0]
	}
	slices.Sort(c.ids)
	return c
}

// testdataCatalog is the catalog the testdata suite is scanned against.
func testdataCatalog(extra ...string) *catalogInfo {
	return fakeCatalog(append([]string{
		"alpha.list", "alpha.delete", "alpha.get", "beta.get", "beta.list", "beta.broken", "gamma.get", "delta.never",
	}, extra...)...)
}

func TestUnit_ScanSuite_FindingsNotesAndAttribution(t *testing.T) {
	untested := []untestedEntry{
		{ID: "beta.broken", Reason: "r"},
		{ID: "delta.never", Reason: "r"},
		{ID: "ghost.x", Reason: "r"},
		{ID: "delta.never", Reason: "again"},
		{ID: "alpha.get"},
	}
	env := []environmentSkip{{Action: "ghost.y", ErrorContains: "x", Reason: "r"}}
	res, err := scanSuite("testdata/suite", *testdataCatalog("gamma.unused"), untested, env)
	if err != nil {
		t.Fatal(err)
	}
	wantFindings := []string{
		`unknown-action: Must("alpha.nope")`,
		`untested-asserted: helperMust("beta.broken")`,
		"unreferenced-action: no scenario names gamma.unused",
		"untested-unknown: untested.yaml lists ghost.x",
		"untested-duplicate: untested.yaml lists delta.never twice",
		"untested-reason: untested.yaml lists alpha.get without a reason",
		"environment-unknown: environmentSkips declares ghost.y",
	}
	all := strings.Join(res.Findings, "\n")
	for _, w := range wantFindings {
		if !strings.Contains(all, w) {
			t.Errorf("findings lack %q:\n%s", w, all)
		}
	}
	if len(res.Findings) != len(wantFindings) {
		t.Errorf("findings = %d, want %d:\n%s", len(res.Findings), len(wantFindings), all)
	}
	if !res.failed() {
		t.Error("failed() = false")
	}
	if len(res.Dynamic) != 2 || !strings.Contains(res.Dynamic[0]+res.Dynamic[1], "Must(c.id, ...) in TestAlpha") ||
		!strings.Contains(res.Dynamic[0]+res.Dynamic[1], "MustFail(*ast.CallExpr, ...) in TestBeta") {
		t.Errorf("dynamic = %v", res.Dynamic)
	}
	if len(res.Notes) != 2 {
		t.Errorf("notes = %v", res.Notes)
	}
	attribution := map[string][]string{
		"alpha.list": {"TestAlpha"}, "beta.get": {"TestAlpha", "TestBeta"}, "beta.list": {"TestBeta"}, "gamma.get": nil,
	}
	for id, want := range attribution {
		if got := res.Tests[id]; !slices.Equal(got, want) {
			t.Errorf("tests of %s = %v, want %v", id, got, want)
		}
	}
	if !slices.Equal(res.TestFuncs, []string{"TestAlpha", "TestBeta"}) {
		t.Errorf("test funcs = %v", res.TestFuncs)
	}
	if len(res.References["gamma.get"]) != 1 {
		t.Errorf("package-level reference missed: %v", res.References)
	}
}

func TestUnit_ScanSuite_CleanSuite(t *testing.T) {
	res, err := scanSuite("testdata/suite", *testdataCatalog("alpha.nope"), []untestedEntry{{ID: "delta.never", Reason: "r"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.failed() {
		t.Fatalf("findings on a clean suite: %v", res.Findings)
	}
}

func TestUnit_ScanSuite_Errors(t *testing.T) {
	broken := t.TempDir()
	if err := os.WriteFile(filepath.Join(broken, "x.go"), []byte("package x\nfunc {"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(broken, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	tests := []struct{ name, dir, want string }{
		{"missing", filepath.Join(t.TempDir(), "none"), "read suite"},
		{"empty", t.TempDir(), "no Go files"},
		{"syntax error", broken, "parse suite"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := scanSuite(tt.dir, *fakeCatalog("a.b"), nil, nil); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

// runLedger builds a ledger of a full run over the testdata catalog.
func runLedger() *ledger.Ledger {
	l := ledger.New()
	l.AddRun(ledger.Run{
		ID: "r1", Started: "2026-10-15T10:00:00Z", Finished: "2026-10-15T10:13:05Z",
		Commit: "0123456789abcdef", ArcaneVersion: "v2.16.1", GoVersion: "go1.27.2",
		Transport: "stdio", Host: testHost("2"),
	})
	for _, surface := range surfacecall.Surfaces {
		test := "TestAlpha/" + surface
		l.Call(test, "alpha.list", surface, ledger.KindMust, true, "")
		l.Dispatched(test, "alpha.list", surface, ledger.KindMust, ledger.OutcomeOK, true)
		l.Call(test, "alpha.get", surface, ledger.KindMustFail, false, "404")
		l.Call(test, "alpha.get", surface, ledger.KindMust, true, "")
		if surface != "individual" {
			// No audit record confirms alpha.get on individual: called, not
			// asserted, so the action is exercised, not covered.
			l.Dispatched(test, "alpha.get", surface, ledger.KindMust, ledger.OutcomeOK, true)
		}
		l.Call(test, "beta.get", surface, ledger.KindMustFail, false, "not found")
		l.Call(test, "gamma.get", surface, ledger.KindCall, false, "failed to fetch compose from somewhere")
		l.TestDone(test, ledger.StatusPass, "")
		skipped := "TestBeta/" + surface
		l.SkipReason(skipped, "no network")
		l.TestDone(skipped, ledger.StatusSkip, "")
	}
	l.Call("TestAlpha/dynamic", "alpha.delete", "dynamic", ledger.KindMust, true, "")
	l.Call("TestAlpha/meta", "alpha.delete", "meta", ledger.KindCleanup, true, "")
	l.Call("TestAlpha/dynamic", "beta.broken", "dynamic", ledger.KindCall, false, "bug")
	l.Call("TestAlpha/meta", "delta.never", "meta", ledger.KindCleanup, true, "")
	l.Call("TestGone/dynamic", "ghost.z", "dynamic", ledger.KindMust, true, "")
	l.TestDone("TestGamma", ledger.StatusPass, "")
	return l
}

func TestUnit_Fold_CellsAndStatuses(t *testing.T) {
	cat := *testdataCatalog()
	rec, notes, err := fold(runLedger(), cat, foldOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "ghost.z") {
		t.Fatalf("notes = %v", notes)
	}
	env := []environmentSkip{{Action: "gamma.get", ErrorContains: "failed to fetch compose", Reason: "host"}}
	classify(rec, newDeclarations([]untestedEntry{{ID: "beta.broken", Reason: "bug"}}, env))
	checkActions(t, rec, map[string]wantAction{
		"alpha.list":   {statusCovered, [3]string{stateAsserted, stateAsserted, stateAsserted}},
		"alpha.get":    {statusExercised, [3]string{stateAsserted, stateAsserted, stateCallOnly}},
		"alpha.delete": {statusPartial, [3]string{stateCallOnly, stateCleanupOnly, stateNotCalled}},
		"beta.get":     {statusErrorOnly, [3]string{stateErrorOnly, stateErrorOnly, stateErrorOnly}},
		"gamma.get":    {statusEnvironment, [3]string{stateErrorOnly, stateErrorOnly, stateErrorOnly}},
		"beta.broken":  {statusUntested, [3]string{stateErrorOnly, stateNotCalled, stateNotCalled}},
		"beta.list":    {statusNotExercised, [3]string{stateNotCalled, stateNotCalled, stateNotCalled}},
		"delta.never":  {statusCleanupOnly, [3]string{stateNotCalled, stateCleanupOnly, stateNotCalled}},
	})
	checkFoldDetails(t, rec)
}

// wantAction is an action's expected status and cell states, in
// surfacecall.Surfaces order.
type wantAction struct {
	status string
	cells  [3]string
}

// checkActions checks each named action's status and cells.
func checkActions(t *testing.T, rec *record, want map[string]wantAction) {
	t.Helper()
	for id, w := range want {
		ar := rec.Actions[id]
		if ar.Status != w.status {
			t.Errorf("%s status = %s, want %s", id, ar.Status, w.status)
		}
		for i, surface := range surfacecall.Surfaces {
			if got := ar.Surfaces[surface].State; got != w.cells[i] {
				t.Errorf("%s on %s = %s, want %s", id, surface, got, w.cells[i])
			}
		}
	}
}

// checkFoldDetails checks what TestUnit_Fold_CellsAndStatuses's record
// carries besides the statuses: cell details, reasons, tests, run, summary.
func checkFoldDetails(t *testing.T, rec *record) {
	t.Helper()
	if c := rec.Actions["alpha.get"].Surfaces["meta"]; !c.MustFail || !slices.Equal(c.Tests, []string{"TestAlpha"}) {
		t.Errorf("alpha.get meta = %+v", c)
	}
	if c := rec.Actions["gamma.get"].Surfaces["dynamic"]; c.Error == "" || c.MustFail {
		t.Errorf("gamma.get dynamic = %+v", c)
	}
	if rec.Actions["gamma.get"].Reason != "host" || rec.Actions["beta.broken"].Reason != "bug" {
		t.Errorf("reasons = %q, %q", rec.Actions["gamma.get"].Reason, rec.Actions["beta.broken"].Reason)
	}
	if rec.Tests.Subtests != 6 || rec.Tests.Passed != 3 || rec.Tests.Skipped != 3 || rec.Tests.Skips[0].Reason != "no network" {
		t.Errorf("tests = %+v", rec.Tests)
	}
	if rec.Run.DurationSeconds != 785 || rec.Run.Date != "2026-10-15" || rec.Run.Invocations != 1 {
		t.Errorf("run = %+v", rec.Run)
	}
	checkFoldAsserted(t, rec)
}

// checkFoldAsserted checks the asserted credit of that record: the
// unconfirmed flags, the summary's states and levels.
func checkFoldAsserted(t *testing.T, rec *record) {
	t.Helper()
	if !rec.Actions["alpha.get"].Surfaces["individual"].Unconfirmed || rec.Actions["alpha.get"].Surfaces["meta"].Unconfirmed || !rec.Actions["alpha.delete"].Surfaces["dynamic"].Unconfirmed {
		t.Errorf("unconfirmed flags: alpha.get %+v, alpha.delete %+v", rec.Actions["alpha.get"].Surfaces, rec.Actions["alpha.delete"].Surfaces)
	}
	if rec.Summary.Statuses[statusCovered] != 1 || rec.Summary.Statuses[statusExercised] != 1 || rec.Summary.Domains != 4 ||
		rec.Summary.Surfaces["dynamic"][stateAsserted] != 2 || rec.Summary.Surfaces["dynamic"][stateCallOnly] != 1 ||
		rec.Summary.Levels != (levels{L1: 2, L2: 2, L3: 1}) {
		t.Errorf("summary = %+v", rec.Summary)
	}
}

func TestUnit_Fold_TestFailedAndLegacy(t *testing.T) {
	l := runLedger()
	l.Call("TestAlpha/meta", "beta.list", "meta", ledger.KindMust, true, "")
	l.TestDone("TestAlpha/meta", ledger.StatusFail, "")
	l.TestDone("TestSetup", ledger.StatusFail, "")
	if _, _, err := fold(l, *testdataCatalog(), foldOptions{}); err == nil || !strings.Contains(err.Error(), "tests failed (TestAlpha/meta, TestSetup)") {
		t.Fatalf("failing run folded: %v", err)
	}
	rec, _, err := fold(l, *testdataCatalog(), foldOptions{allowFailures: true})
	if err != nil {
		t.Fatal(err)
	}
	// Its Must succeeded unconfirmed, but in a failed test: not a claim.
	if rec.Actions["beta.list"].Surfaces["meta"].Unconfirmed {
		t.Error("a failed test's success is marked unconfirmed")
	}
	if got := rec.Actions["beta.list"].Surfaces["meta"].State; got != stateTestFailed {
		t.Errorf("beta.list meta = %s, want test_failed", got)
	}
	// Only failed calls in the failed test: the failure path, not a test failure.
	if got := rec.Actions["beta.get"].Surfaces["meta"].State; got != stateErrorOnly {
		t.Errorf("beta.get meta = %s, want error_only", got)
	}
	if rec.Tests.Failed != 1 || rec.Tests.Passed != 2 {
		t.Errorf("tests = %+v", rec.Tests)
	}
	legacy, err := ledger.Decode([]byte(`{"alpha.list":{"dynamic":{"calls":1,"successes":1}},"alpha.get":{"meta":{"calls":2,"successes":0}}}`))
	if err != nil {
		t.Fatal(err)
	}
	legacy.AddRun(ledger.Run{Started: "2026-10-15T10:00:00Z", Finished: "2026-10-15T10:00:01Z"})
	if _, _, err = fold(legacy, *testdataCatalog(), foldOptions{}); !errors.Is(err, errUnconfirmed) {
		t.Fatalf("a version 1 ledger folded: %v", err)
	}
	// A version 1 entry (no tests) in a confirming ledger: called, never
	// asserted, since nothing says what the server logged.
	cell := cellOf(ledger.New(), &ledger.Entry{Calls: 1, Successes: 1})
	if cell.State != stateCallOnly {
		t.Errorf("an entry without tests = %+v", cell)
	}
	if cell = cellOf(ledger.New(), &ledger.Entry{Calls: 1}); cell.State != stateErrorOnly {
		t.Errorf("a failed entry without tests = %+v", cell)
	}
}

// TestUnit_Fold_TimedOut: a ledger the watchdog saved (ledger.Saver) folds
// only with -allow-failures; the record says the run timed out, names the
// cut and the test it cut among the failures, and credits nothing to that
// test.
func TestUnit_Fold_TimedOut(t *testing.T) {
	l := runLedger()
	// TestDelta/meta was still running when the watchdog fired.
	l.Call("TestDelta/meta", "beta.list", "meta", ledger.KindMust, true, "")
	l.Dispatched("TestDelta/meta", "beta.list", "meta", ledger.KindMust, ledger.OutcomeOK, true)
	path := filepath.Join(t.TempDir(), "ledger.json")
	s := &ledger.Saver{Path: path}
	prov := ledger.Run{ID: "r2", Started: "2026-10-15T10:20:00Z", Transport: "stdio", Host: testHost("2")}
	if _, err := s.Checkpoint(l, prov, time.Date(2026, 10, 15, 10, 30, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	saved, err := ledger.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = fold(saved, *testdataCatalog(), foldOptions{}); err == nil ||
		!strings.Contains(err.Error(), "tests failed (TestDelta/meta, TestGone/dynamic, "+timeoutFailure+")") {
		// TestGone/dynamic made a call in runLedger and never ended either.
		t.Fatalf("a timed-out run folded without -allow-failures: %v", err)
	}
	rec, _, err := fold(saved, *testdataCatalog(), foldOptions{allowFailures: true})
	if err != nil {
		t.Fatal(err)
	}
	if !rec.Run.TimedOut || rec.Tests.Failed != 2 || !slices.Contains(rec.Tests.Failures, timeoutFailure) {
		t.Fatalf("run = %+v, tests = %+v", rec.Run, rec.Tests)
	}
	if got := rec.Actions["beta.list"].Surfaces["meta"].State; got != stateTestFailed {
		t.Errorf("beta.list meta = %s, want test_failed", got)
	}
	decl := newDeclarations(nil, nil)
	classify(rec, decl)
	v := checkRecord(rec, *testdataCatalog(), decl, nil, time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC))
	if findings := strings.Join(v.Findings, "\n"); !strings.Contains(findings, "record-timeout") || !strings.Contains(findings, "record-failures") {
		t.Fatalf("findings of a timed-out record:\n%s", findings)
	}
	// A run that finished says nothing of a timeout.
	if rec, _, err = fold(runLedger(), *testdataCatalog(), foldOptions{}); err != nil || rec.Run.TimedOut {
		t.Fatalf("a finished run = %+v, %v", rec, err)
	}
}

// TestUnit_Fold_CellTests: the tests a cell names are those behind its
// state: the callers of a failure_only cell, the cleaners of a cleanup_only
// one; and the run ends when its last invocation does.
func TestUnit_Fold_CellTests(t *testing.T) {
	l := runLedger()
	l.Call("TestBeta/meta", "delta.never", "meta", ledger.KindCall, false, "x")
	l.AddRun(ledger.Run{ID: "r9", Started: "2026-10-15T10:20:00Z", Finished: "2026-10-15T10:30:00Z", Transport: "stdio", Host: testHost("2")})
	rec, _, err := fold(l, *testdataCatalog(), foldOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if c := rec.Actions["gamma.get"].Surfaces["dynamic"]; !slices.Equal(c.Tests, []string{"TestAlpha"}) {
		t.Errorf("failure_only gamma.get dynamic = %+v", c)
	}
	if c := rec.Actions["delta.never"].Surfaces["meta"]; c.State != stateCleanupOnly || !slices.Equal(c.Tests, []string{"TestAlpha"}) {
		t.Errorf("cleanup_only delta.never meta = %+v", c)
	}
	if rec.Run.Started != "2026-10-15T10:00:00Z" || rec.Run.Finished != "2026-10-15T10:30:00Z" || rec.Run.DurationSeconds != 785+600 {
		t.Errorf("run = %+v", rec.Run)
	}
}

func TestUnit_Fold_Refusals(t *testing.T) {
	filtered := runLedger()
	filtered.AddRun(ledger.Run{
		ID: "r2", Started: "2026-10-15T09:00:00Z", Finished: "2026-10-15T09:01:00Z", Filter: "TestA", SkipFilter: "TestB", Dirty: true,
		Transport: "stdio", Host: testHost("2"),
	})
	mixedTransport := runLedger()
	mixedTransport.AddRun(ledger.Run{ID: "r3", Started: "2026-10-15T11:00:00Z", Finished: "2026-10-15T11:01:00Z", Host: testHost("2")})
	mixedHost := runLedger()
	mixedHost.AddRun(ledger.Run{ID: "r4", Started: "2026-10-15T11:00:00Z", Finished: "2026-10-15T11:01:00Z", Transport: "stdio", Host: testHost("1")})
	noHost := runLedger()
	noHost.AddRun(ledger.Run{ID: "r5", Started: "2026-10-15T11:00:00Z", Finished: "2026-10-15T11:01:00Z", Transport: "stdio"})
	tests := []struct {
		name    string
		l       *ledger.Ledger
		opts    foldOptions
		wantErr string
	}{
		{"no run", ledger.New(), foldOptions{}, "records no run"},
		{"filtered", filtered, foldOptions{}, "-run TestA; -skip TestB"},
		{"bad start", withRun(ledger.Run{Started: "x", Finished: "2026-10-15T10:00:00Z"}), foldOptions{}, "start"},
		{"bad end", withRun(ledger.Run{Started: "2026-10-15T10:00:00Z", Finished: "y"}), foldOptions{}, "end"},
		{"mixed transports", mixedTransport, foldOptions{}, "the ledger mixes runs over stdio and over an unrecorded transport"},
		{"mixed hosts", mixedHost, foldOptions{}, "the ledger mixes runs on different hosts"},
		{"host lost", noHost, foldOptions{}, "the ledger mixes runs on different hosts"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, _, err := fold(tt.l, *testdataCatalog(), tt.opts); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
	rec, _, err := fold(filtered, *testdataCatalog(), foldOptions{allowPartial: true})
	if err != nil {
		t.Fatal(err)
	}
	if rec.Run.Invocations != 2 || !rec.Run.Dirty || rec.Run.Started != "2026-10-15T09:00:00Z" || rec.Run.DurationSeconds != 845 {
		t.Fatalf("run = %+v", rec.Run)
	}
	if rec.Run.Finished != "2026-10-15T10:13:05Z" {
		t.Fatalf("run finished = %s: the end of the latest invocation, not of the last one recorded", rec.Run.Finished)
	}
	want := *testHost("2")
	want.Kernel = "6.8" // the record keeps the kernel's major and minor version only
	if rec.Run.Transport != "stdio" || rec.Run.Host == nil || *rec.Run.Host != want {
		t.Fatalf("run transport/host = %q, %+v", rec.Run.Transport, rec.Run.Host)
	}
}

func withRun(r ledger.Run) *ledger.Ledger {
	l := ledger.New()
	l.AddRun(r)
	return l
}

// foldedRecord is the classified record of runLedger.
func foldedRecord(t *testing.T) (*record, declarations) {
	t.Helper()
	rec, _, err := fold(runLedger(), *testdataCatalog(), foldOptions{})
	if err != nil {
		t.Fatal(err)
	}
	decl := newDeclarations([]untestedEntry{{ID: "beta.broken", Reason: "bug"}},
		[]environmentSkip{{Action: "gamma.get", ErrorContains: "failed to fetch compose", Reason: "host | <b>"}})
	classify(rec, decl)
	return rec, decl
}

func TestUnit_EncodeRecord_RoundTrips(t *testing.T) {
	rec, _ := foldedRecord(t)
	raw, err := encodeRecord(rec)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "\n        \"dynamic\": {\"state\":\"asserted\",\"tests\":[\"TestAlpha\"]}") {
		t.Fatalf("cells are not one per line:\n%s", raw)
	}
	back, err := decodeRecord(raw)
	if err != nil {
		t.Fatal(err)
	}
	again, err := encodeRecord(back)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, again) {
		t.Fatal("encode(decode(x)) != x")
	}
	for _, bad := range []string{`{`, `{"schemaVersion":7}`} {
		if _, err = decodeRecord([]byte(bad)); err == nil {
			t.Errorf("decoded %s", bad)
		}
	}
	if r, decErr := decodeRecord([]byte(`{"schemaVersion":1}`)); decErr != nil || r.Actions == nil {
		t.Errorf("empty record: %v %v", r, decErr)
	}
}

func TestUnit_CheckRecord_Findings(t *testing.T) {
	now := time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC)
	static := &staticResult{
		References: map[string][]string{"alpha.list": {"x"}, "alpha.get": {"x"}},
		TestFuncs:  []string{"TestBeta"},
	}
	tests := []struct {
		name         string
		mutate       func(*record, *declarations, *catalogInfo)
		static       *staticResult
		now          time.Time
		wantFindings []string
		wantNotes    []string
	}{
		{
			name:         "gaps of the recorded run",
			wantFindings: []string{"coverage-gap: alpha.delete is partial", "coverage-gap: beta.get is error_only", "coverage-gap: beta.list is not_exercised"},
		},
		{
			name: "catalog drift both ways",
			mutate: func(_ *record, _ *declarations, c *catalogInfo) {
				*c = *fakeCatalog("alpha.list", "omega.new")
			},
			wantFindings: []string{"omega.new is in the catalog but not in the record", "the record holds alpha.get, which the catalog no longer has"},
		},
		{
			name: "domain and shape",
			mutate: func(r *record, _ *declarations, c *catalogInfo) {
				c.domain["alpha.list"] = "other"
				r.Actions["alpha.get"].Surfaces["meta"] = nil
				r.Actions["beta.get"].Surfaces["meta"].State = "weird"
			},
			wantFindings: []string{`files alpha.list under domain "alpha"`, "alpha.get has no meta cell", `unknown state "weird"`},
		},
		{
			name: "declarations moved",
			mutate: func(r *record, d *declarations, _ *catalogInfo) {
				d.untested["alpha.list"] = "listed"
				d.untested["alpha.delete"] = "listed"
				delete(d.untested, "beta.broken")
				r.Actions["beta.broken"].Surfaces["meta"].State = stateCallOnly
			},
			wantFindings: []string{"untested-covered: untested.yaml lists alpha.list", "record-classification: alpha.delete is partial in the record but untested", "beta.broken is untested in the record but partial"},
			wantNotes:    []string{"untested-partial: untested.yaml lists alpha.delete"},
		},
		{
			name: "summary edited",
			mutate: func(r *record, _ *declarations, _ *catalogInfo) {
				r.Summary.Statuses[statusCovered] = 99
			},
			wantFindings: []string{"record-summary"},
		},
		{
			name: "run provenance",
			mutate: func(r *record, _ *declarations, _ *catalogInfo) {
				r.Run.Filters = []string{"-run X"}
				r.Tests.Failed, r.Tests.Failures = 1, []string{"TestAlpha/meta"}
				r.Run.Commit = ""
			},
			wantFindings: []string{"record-partial", "record-failures: tests failed in the recorded run: [TestAlpha/meta]", "record-provenance"},
		},
		{
			name:         "run cut by go test's -timeout",
			mutate:       func(r *record, _ *declarations, _ *catalogInfo) { r.Run.TimedOut = true },
			wantFindings: []string{"record-timeout: go test's -timeout cut the recorded run"},
		},
		{
			name:         "run in process",
			mutate:       func(r *record, _ *declarations, _ *catalogInfo) { r.Run.Transport = "inproc" },
			wantFindings: []string{"record-transport: the recorded run went over inproc, not through the arcane-mcp binary (stdio or http)"},
		},
		{
			name:         "run without a transport",
			mutate:       func(r *record, _ *declarations, _ *catalogInfo) { r.Run.Transport = "" },
			wantFindings: []string{"record-transport: the record does not say how the scenarios reached arcane-mcp"},
		},
		{
			name:         "run without a host",
			mutate:       func(r *record, _ *declarations, _ *catalogInfo) { r.Run.Host = nil },
			wantFindings: []string{"record-host"},
		},
		{
			name:         "host without a cgroup version",
			mutate:       func(r *record, _ *declarations, _ *catalogInfo) { r.Run.Host.CgroupVersion = "" },
			wantFindings: []string{"record-host"},
		},
		{
			name:         "bad date",
			mutate:       func(r *record, _ *declarations, _ *catalogInfo) { r.Run.Date = "someday" },
			wantFindings: []string{"record-date"},
		},
		{
			name:      "old record",
			now:       now.Add(100 * 24 * time.Hour),
			wantNotes: []string{"record-age"},
		},
		{
			name:         "suite moved under the record",
			static:       static,
			wantFindings: []string{"record-unreferenced: the record credits alpha.delete"},
			wantNotes:    []string{"record-test-gone: the record names TestAlpha"},
		},
		{
			name: "environment declaration unused",
			mutate: func(_ *record, d *declarations, _ *catalogInfo) {
				d.environment = append(d.environment, environmentSkip{Action: "alpha.list", ErrorContains: "x"})
			},
			wantNotes: []string{"environment-unused: alpha.list is declared unreachable on some hosts"},
		},
		{
			name: "cgroup declaration unused on its host",
			mutate: func(r *record, d *declarations, _ *catalogInfo) {
				r.Run.Host.CgroupVersion = "1"
				d.environment = append(d.environment, environmentSkip{Action: "alpha.list", ErrorContains: "x", CgroupVersion: "1"})
			},
			wantNotes: []string{"environment-unused: alpha.list is declared unreachable on cgroup v1 hosts, and succeeded everywhere in the recorded run on one"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec, decl := foldedRecord(t)
			cat := *testdataCatalog()
			if tt.mutate != nil {
				tt.mutate(rec, &decl, &cat)
			}
			at := now
			if !tt.now.IsZero() {
				at = tt.now
			}
			v := checkRecord(rec, cat, decl, tt.static, at)
			findings, notes := strings.Join(v.Findings, "\n"), strings.Join(v.Notes, "\n")
			for _, w := range tt.wantFindings {
				if !strings.Contains(findings, w) {
					t.Errorf("findings lack %q:\n%s", w, findings)
				}
			}
			for _, w := range tt.wantNotes {
				if !strings.Contains(notes, w) {
					t.Errorf("notes lack %q:\n%s", w, notes)
				}
			}
		})
	}
}

func TestUnit_RenderPage_OneRun(t *testing.T) {
	rec, _ := foldedRecord(t)
	page := string(renderPage(pageLocales[0], rec, *testdataCatalog()))
	for _, w := range []string{
		"| Duration | 13 min 5 s |\n",
		"| **Total** | **8** | **1** | **1** | **1** | **0** | **1** | **1** | **1** | **1** | **1** |",
		"| `gamma.get` | host-dependent | `dynamic`: error only<br>",
	} {
		if !strings.Contains(page, w) {
			t.Errorf("page lacks %q:\n%s", w, page)
		}
	}
	rec.Actions["alpha.delete"].Surfaces["dynamic"].MustFail = true
	if page = string(renderPage(pageLocales[0], rec, *testdataCatalog())); strings.Contains(page, "`dynamic`: call only (expected failure)") {
		t.Error("a succeeded cell is shown as an expected failure")
	}
}

// A domain of the record that the current catalog no longer has (a record
// folded before an Arcane release removed the domain) is named without a
// link, in both languages: its tool reference page is gone, and the site's
// link check refuses a link to it.
func TestUnit_RenderPage_DomainGoneFromCatalog(t *testing.T) {
	rec, _ := foldedRecord(t)
	cat := fakeCatalog("alpha.list", "alpha.delete", "alpha.get", "beta.get", "beta.list", "beta.broken", "delta.never")
	for _, loc := range pageLocales {
		page := string(renderPage(loc, rec, *cat))
		if !strings.Contains(page, "\n| `gamma` | 1 |") || strings.Contains(page, "/reference/tools/gamma/") {
			t.Errorf("%s: gamma, gone from the catalog, is linked or missing:\n%s", loc.path, page)
		}
		if !strings.Contains(page, "| [`alpha`]("+loc.base+"/reference/tools/alpha/) | 3 |") {
			t.Errorf("%s: alpha, still in the catalog, lost its link:\n%s", loc.path, page)
		}
	}
}

func TestUnit_RenderPage_BothLanguages(t *testing.T) {
	rec, _ := foldedRecord(t)
	rec.Run.Dirty, rec.Run.Invocations = true, 2
	tests := []struct {
		loc  pageLocale
		want []string
	}{
		{pageLocales[0], []string{
			"title: \"E2E coverage\"", "**1 of 8 actions** in 4 domains are asserted on all three surfaces, and 1 more were exercised", "| Commit | `0123456789ab` |",
			"with uncommitted changes", "13 min 5 s (2 `go test` runs)", "| [`alpha`](/arcane-mcp/reference/tools/alpha/) | 3 | 1 | 1 | 1 | – |",
			"| `gamma.get` | host-dependent |", `host \| &lt;b&gt;`, "`dynamic`: error only (expected failure)",
			"| `TestBeta/dynamic` | no network |", "**2 actions** have a failure path asserted",
			"| Transport | stdio: the `arcane-mcp` binary over its stdin and stdout |",
			"**L1** 2 actions asserted on at least one surface, **L2** 2 on the dynamic surface (the default one), **L3** 1 on all three",
			"| Host | Ubuntu 24.04 LTS, kernel 6.8, x86_64, Docker 29.0.1, cgroup v2 |",
		}},
		{pageLocales[1], []string{
			"title: \"Cobertura e2e\"", "**1 de 8 acciones** de 4 dominios están comprobadas", "con cambios sin confirmar",
			"| `gamma.get` | depende del entorno |", "(2 ejecuciones de `go test`)", "| Cubierta | Ejercitada | Parcial |",
			"[Pruebas](/arcane-mcp/es/testing/)", "**L1** 2 acciones comprobadas en al menos una superficie, **L2** 2 en la superficie dinámica", "| [`alpha`](/arcane-mcp/es/reference/tools/alpha/) | 3 |",
			"| Transporte | stdio: el binario `arcane-mcp` por su entrada y su salida estándar |", "| Equipo | Ubuntu 24.04 LTS, kernel 6.8,",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.loc.path, func(t *testing.T) {
			page := string(renderPage(tt.loc, rec, *testdataCatalog()))
			for _, w := range tt.want {
				if !strings.Contains(page, w) {
					t.Errorf("page lacks %q:\n%s", w, page)
				}
			}
			spanish := tt.loc.base != basePath
			for _, l := range strings.Split(page, "](/arcane-mcp/")[1:] {
				if strings.HasPrefix(l, "es/") != spanish {
					t.Errorf("link /arcane-mcp/%s is in the wrong locale", strings.SplitN(l, ")", 2)[0])
				}
			}
		})
	}
	empty := &record{Actions: map[string]*actionRecord{}}
	empty.Summary = summarize(empty)
	page := string(renderPage(pageLocales[0], empty, *testdataCatalog()))
	if !strings.Contains(page, "## Actions not asserted on every surface\n\nNone.") || !strings.Contains(page, "## Skipped subtests\n\nNone.") ||
		!strings.Contains(page, "| Transport | not recorded |\n| Host | not recorded |") {
		t.Errorf("empty record page:\n%s", page)
	}
	loc := pageLocales[1]
	if got := loc.transport("inproc"); got != "inproc: el servidor construido dentro del proceso de test, no el binario" {
		t.Errorf("inproc = %q", got)
	}
	if got := loc.transport("smoke|x"); got != `smoke\|x` {
		t.Errorf("unknown transport = %q", got)
	}
	if got := loc.host(&ledger.Host{}); got != "sin registrar" {
		t.Errorf("empty host = %q", got)
	}
	if got := loc.host(&ledger.Host{Docker: "28.5.0", CgroupVersion: "1"}); got != "Docker 28.5.0, cgroup v1" {
		t.Errorf("partial host = %q", got)
	}
}

func TestUnit_Helpers_Format(t *testing.T) {
	if formatDuration(42) != "42 s" || formatDuration(3725) != "62 min 5 s" || formatDuration(59) != "59 s" || formatDuration(60) != "1 min 0 s" {
		t.Error("formatDuration")
	}
	if shortCommit("abc") != "abc" || capitalize("") != "" || capitalize("épsilon") != "Épsilon" {
		t.Error("shortCommit/capitalize")
	}
	if countCell(0) != "–" || countCell(3) != "3" {
		t.Error("countCell")
	}
	if yamlString("a \"b\"\n\\") != `"a \"b\" \\"` {
		t.Errorf("yamlString = %s", yamlString("a \"b\"\n\\"))
	}
}

// fixture is a repository root with the testdata suite, an untested.yaml
// and, optionally, a ledger.
type fixture struct {
	root string
	opts options
}

func newFixture(t *testing.T, l *ledger.Ledger) *fixture {
	t.Helper()
	root := t.TempDir()
	untested := "untested:\n  - id: beta.broken\n    reason: \"bug\"\n"
	if err := os.MkdirAll(filepath.Join(root, "test", "e2e"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "test", "e2e", "untested.yaml"), []byte(untested), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, floorRelPath), []byte(`{"covered": 0}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if l != nil {
		data, err := l.Encode()
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(root, "test", "e2e", ".ledger.json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	suite, err := filepath.Abs("testdata/suite")
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{root: root, opts: options{
		root: root, ledgerPath: "test/e2e/.ledger.json", untestedPath: "test/e2e/untested.yaml",
		recordPath: recordRelPath, suite: suite, catalog: testdataCatalog("alpha.nope"),
		env:   []environmentSkip{{Action: "gamma.get", ErrorContains: "failed to fetch compose", Reason: "host"}},
		skips: []skipDeclaration{},
		now:   func() time.Time { return time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC) },
	}}
}

func (f *fixture) run(t *testing.T, mutate func(*options)) (code int, stdout, stderr string) {
	t.Helper()
	o := f.opts
	mutate(&o)
	var out, errb bytes.Buffer
	code = run(o, &out, &errb)
	return code, out.String(), errb.String()
}

// mostlyCoveredLedger is a ledger in which every action succeeded except
// delta.never (untested) and gamma.get (host-dependent).
func mostlyCoveredLedger() *ledger.Ledger {
	l := ledger.New()
	l.AddRun(ledger.Run{
		ID: "r", Started: "2026-10-15T10:00:00Z", Finished: "2026-10-15T10:10:00Z", Commit: "abc", ArcaneVersion: "v2.16.1",
		Transport: "stdio", Host: testHost("2"), CI: &ledger.CIRun{Repository: "jmrplens/arcane-mcp", RunID: "42"},
	})
	for _, id := range testdataCatalog("alpha.nope").ids {
		for _, surface := range surfacecall.Surfaces {
			switch id {
			case "delta.never":
			case "gamma.get":
				l.Call("TestBeta/"+surface, id, surface, ledger.KindCall, false, "failed to fetch compose")
			default:
				l.Call("TestAlpha/"+surface, id, surface, ledger.KindMust, true, "")
				l.Dispatched("TestAlpha/"+surface, id, surface, ledger.KindMust, ledger.OutcomeOK, true)
			}
		}
	}
	return l
}

func TestUnit_Run_RecordRenderCheck(t *testing.T) {
	f := newFixture(t, mostlyCoveredLedger())
	if err := os.WriteFile(filepath.Join(f.root, "test", "e2e", "untested.yaml"),
		[]byte("untested:\n  - {id: delta.never, reason: never}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := f.run(t, func(o *options) { o.record = true })
	if code != exitOK || !strings.Contains(out, "7/9 actions asserted on all three surfaces") || !strings.Contains(out, "1 environment, 1 untested") {
		t.Fatalf("record: code %d\n%s%s", code, out, errOut)
	}
	for _, loc := range pageLocales {
		if _, err := os.Stat(filepath.Join(f.root, loc.path)); err != nil {
			t.Fatalf("page not written: %v", err)
		}
	}

	code, out, errOut = f.run(t, func(o *options) { o.static, o.checkRecord, o.checkPage = true, true, true })
	if code != exitOK || !strings.Contains(out, "e2e record: 7/9 actions asserted on all three surfaces, floor 0 (2026-10-15, abc, over stdio, cgroup v2)") {
		t.Fatalf("check: code %d\n%s%s", code, out, errOut)
	}

	// Editing a page by hand is caught; -render puts it back.
	page := filepath.Join(f.root, pageLocales[1].path)
	if err := os.WriteFile(page, []byte("edited"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, _ = f.run(t, func(o *options) { o.checkPage = true }); code != exitFindings || !strings.Contains(out, "page-stale: "+pageLocales[1].path) {
		t.Fatalf("stale page: code %d\n%s", code, out)
	}
	if code, out, errOut = f.run(t, func(o *options) { o.render = true }); code != exitOK {
		t.Fatalf("render: code %d\n%s%s", code, out, errOut)
	}
	if code, _, _ = f.run(t, func(o *options) { o.checkPage = true }); code != exitOK {
		t.Fatal("render did not refresh the page")
	}

	// Dropping an untested.yaml entry reclassifies offline.
	if err := os.WriteFile(filepath.Join(f.root, "test", "e2e", "untested.yaml"), []byte("untested: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, _ = f.run(t, func(o *options) { o.checkRecord = true }); code != exitFindings || !strings.Contains(out, "record-classification: delta.never") {
		t.Fatalf("stale classification: code %d\n%s", code, out)
	}

	code, out, _ = f.run(t, func(o *options) { o.list = true })
	if code != exitOK || !strings.Contains(out, "alpha.list") || !strings.Contains(out, "dyn=asserted") {
		t.Fatalf("list: code %d\n%s", code, out)
	}
}

func TestUnit_Run_Failures(t *testing.T) {
	tests := []struct {
		name     string
		ledger   *ledger.Ledger
		mutate   func(*options)
		prepare  func(*testing.T, string)
		wantCode int
		wantOut  string
		wantErr  string
	}{
		{"no ledger", nil, func(o *options) { o.record = true }, nil, exitUsage, "", "run make test-e2e first"},
		{"ledger refused", ledger.New(), func(o *options) { o.record = true }, nil, exitUsage, "", "records no run"},
		{"no record to render", nil, func(o *options) { o.render = true }, nil, exitUsage, "", "read record"},
		{"no record to check", nil, func(o *options) { o.checkPage = true }, nil, exitUsage, "", "read record"},
		{"static findings", nil, func(o *options) { o.static = true; o.catalog = testdataCatalog() }, nil, exitFindings, "unknown-action", ""},
		{"bad suite", nil, func(o *options) { o.static = true; o.suite = "/nonexistent" }, nil, exitUsage, "", "read suite"},
		{"bad untested", nil, func(o *options) { o.static = true }, func(t *testing.T, root string) {
			t.Helper()
			writeTestFile(t, filepath.Join(root, "test", "e2e", "untested.yaml"), "untested: [")
		}, exitUsage, "", "decode"},
		{"unreadable untested", nil, func(o *options) { o.static = true }, func(t *testing.T, root string) {
			t.Helper()
			p := filepath.Join(root, "test", "e2e", "untested.yaml")
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(p, 0o750); err != nil {
				t.Fatal(err)
			}
		}, exitUsage, "", "read"},
		{"missing untested is empty", nil, func(o *options) { o.static = true; o.catalog = testdataCatalog("alpha.nope") }, func(t *testing.T, root string) {
			t.Helper()
			if err := os.Remove(filepath.Join(root, "test", "e2e", "untested.yaml")); err != nil {
				t.Fatal(err)
			}
		}, exitFindings, "unreferenced-action: no scenario names delta.never", ""},
		{"record findings", runLedger(), func(o *options) { o.checkRecord = true }, func(t *testing.T, root string) {
			t.Helper()
			rec, _, err := fold(runLedger(), *testdataCatalog("alpha.nope"), foldOptions{})
			if err != nil {
				t.Fatal(err)
			}
			classify(rec, newDeclarations(nil, nil))
			raw, err := encodeRecord(rec)
			if err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, filepath.Join(root, recordRelPath), string(raw))
		}, exitFindings, "coverage-gap", ""},
		{"render into a file", runLedger(), func(o *options) { o.render = true }, func(t *testing.T, root string) {
			t.Helper()
			rec, _, err := fold(runLedger(), *testdataCatalog("alpha.nope"), foldOptions{})
			if err != nil {
				t.Fatal(err)
			}
			raw, err := encodeRecord(rec)
			if err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, filepath.Join(root, recordRelPath), string(raw))
			writeTestFile(t, filepath.Join(root, "site", "src", "content", "docs", "testing"), "a file where the pages' directory goes")
		}, exitUsage, "", "create"},
		{"record into a file", runLedger(), func(o *options) {
			o.record = true
			o.allowFailures = true
			o.recordPath = "test/e2e/untested.yaml/x.json"
		}, nil, exitUsage, "", "create"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, tt.ledger)
			if tt.prepare != nil {
				tt.prepare(t, f.root)
			}
			code, out, errOut := f.run(t, tt.mutate)
			if code != tt.wantCode {
				t.Fatalf("code = %d, want %d\n%s%s", code, tt.wantCode, out, errOut)
			}
			if !strings.Contains(out, tt.wantOut) || !strings.Contains(errOut, tt.wantErr) {
				t.Fatalf("stdout %q / stderr %q, want %q / %q", out, errOut, tt.wantOut, tt.wantErr)
			}
		})
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestUnit_RealMain_Flags(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantCode int
		wantErr  string
	}{
		{"nothing to do", nil, exitUsage, "nothing to do"},
		{"bad flag", []string{"-nope"}, exitUsage, "flag provided but not defined"},
		{"stray argument", []string{"-static", "extra"}, exitUsage, "unexpected arguments"},
		{"real suite scans clean", []string{"-root", "../..", "-static"}, exitOK, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errb bytes.Buffer
			if code := realMain(tt.args, &out, &errb); code != tt.wantCode {
				t.Fatalf("code = %d, want %d\n%s%s", code, tt.wantCode, out.String(), errb.String())
			}
			if !strings.Contains(errb.String(), tt.wantErr) {
				t.Fatalf("stderr = %q, want %q", errb.String(), tt.wantErr)
			}
		})
	}
	o, code := parseFlags([]string{"-check"}, &bytes.Buffer{})
	if code != exitOK || !o.static || !o.checkRecord || !o.checkPage {
		t.Fatalf("-check = %+v", o)
	}
	// An absolute path in the platform's own form (/abs is not one on Windows).
	abs := t.TempDir()
	if got := (options{root: "r"}).path(abs); got != abs {
		t.Fatalf("path(%s) = %s", abs, got)
	}
	if got, want := (options{root: "r"}).path("x/y"), filepath.Join("r", "x", "y"); got != want {
		t.Fatalf("path(x/y) = %s, want %s", got, want)
	}
}

// TestUnit_Classify_HostDependent: a declaration limited to a cgroup version
// excuses its error only on a run whose host reports that version; elsewhere,
// or on an undescribed host, the same error is a coverage gap.
func TestUnit_Classify_HostDependent(t *testing.T) {
	env := []environmentSkip{{Action: "gamma.get", ErrorContains: "failed to fetch compose", CgroupVersion: "1", Reason: "cgroup v1"}}
	cases := []struct {
		name string
		host *ledger.Host
		want string
	}{
		{"cgroup v1 host", testHost("1"), statusEnvironment},
		{"cgroup v2 host", testHost("2"), statusErrorOnly},
		{"undescribed host", nil, statusErrorOnly},
		{"host without a cgroup version", testHost(""), statusErrorOnly},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec, _, err := fold(runLedger(), *testdataCatalog(), foldOptions{})
			if err != nil {
				t.Fatal(err)
			}
			rec.Run.Host = c.host
			classify(rec, newDeclarations(nil, env))
			ar := rec.Actions["gamma.get"]
			if ar.Status != c.want {
				t.Fatalf("gamma.get = %s, want %s", ar.Status, c.want)
			}
			if wantReason := map[bool]string{true: "cgroup v1"}[c.want == statusEnvironment]; ar.Reason != wantReason {
				t.Fatalf("reason = %q, want %q", ar.Reason, wantReason)
			}
		})
	}
}

// TestUnit_CheckRecord_Silent: what must not raise a finding or a note.
func TestUnit_CheckRecord_Silent(t *testing.T) {
	now := time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		mutate func(*record, *declarations)
		quiet  string
	}{
		{"over http", func(r *record, _ *declarations) { r.Run.Transport = "http" }, "record-transport"},
		{"over stdio", func(*record, *declarations) {}, "record-transport"},
		{"cgroup v1 declaration on a cgroup v2 host", func(_ *record, d *declarations) {
			d.environment = append(d.environment, environmentSkip{Action: "alpha.list", ErrorContains: "x", CgroupVersion: "1"})
		}, "environment-unused"},
		{"cgroup declaration on an undescribed host", func(r *record, d *declarations) {
			r.Run.Host = nil
			d.environment = append(d.environment, environmentSkip{Action: "alpha.list", ErrorContains: "x", CgroupVersion: "2"})
		}, "environment-unused"},
		{"intermittent declaration", func(_ *record, d *declarations) {
			d.environment = append(d.environment, environmentSkip{Action: "alpha.list", ErrorContains: "x", Intermittent: true})
		}, "environment-unused"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec, decl := foldedRecord(t)
			tt.mutate(rec, &decl)
			v := checkRecord(rec, *testdataCatalog(), decl, nil, now)
			if all := strings.Join(append(v.Findings, v.Notes...), "\n"); strings.Contains(all, tt.quiet) {
				t.Fatalf("raised %s:\n%s", tt.quiet, all)
			}
		})
	}
}

// TestUnit_EnvironmentSkips_Real: the shipped declarations are well formed,
// and backup.restore is excused only on cgroup v1 hosts, by Arcane's error.
func TestUnit_EnvironmentSkips_Real(t *testing.T) {
	decl := newDeclarations(nil, environmentSkips)
	errText := "backup.restore failed: arcane: POST /backups/system-x/restore: 500 Internal Server Error: inspect Arcane container: " +
		"Error response from daemon: No such container: d9be1ff06471"
	c := &cell{State: stateErrorOnly, Error: errText}
	if _, ok := decl.environmentFor("backup.restore", c, testHost("1")); !ok {
		t.Error("backup.restore's cgroup v1 error is not excused on a cgroup v1 host")
	}
	if _, ok := decl.environmentFor("backup.restore", c, testHost("2")); ok {
		t.Error("backup.restore's error is excused on a cgroup v2 host")
	}
	other := &cell{State: stateErrorOnly, Error: "backup.restore failed: 500: restore helper exited 1"}
	if _, ok := decl.environmentFor("backup.restore", other, testHost("1")); ok {
		t.Error("another backup.restore error is excused")
	}
	for _, e := range environmentSkips {
		if e.Reason == "" || e.ErrorContains == "" {
			t.Errorf("%s: declaration without reason or error", e.Action)
		}
	}
}

func TestUnit_ScanSuite_EnvironmentHost(t *testing.T) {
	env := []environmentSkip{
		{Action: "gamma.get", ErrorContains: "x", CgroupVersion: "v2", Reason: "r"},
		{Action: "gamma.get", ErrorContains: "y", CgroupVersion: "2", Reason: "r"},
		{Action: "gamma.get", ErrorContains: "z", CgroupVersion: "1", Reason: "r"},
	}
	res, err := scanSuite("testdata/suite", *testdataCatalog("alpha.nope"), []untestedEntry{{ID: "delta.never", Reason: "r"}}, env)
	if err != nil {
		t.Fatal(err)
	}
	if all := strings.Join(res.Findings, "\n"); len(res.Findings) != 1 ||
		!strings.Contains(all, `environment-host: environmentSkips limits gamma.get to cgroup version "v2": want 1, 2 or nothing`) {
		t.Fatalf("findings = %v", res.Findings)
	}
}

func TestUnit_SameHost(t *testing.T) {
	v1, v2 := testHost("1"), testHost("2")
	cases := []struct {
		name string
		a, b *ledger.Host
		want bool
	}{
		{"both undescribed", nil, nil, true},
		{"first undescribed", nil, v1, false},
		{"second undescribed", v1, nil, false},
		{"equal", v1, testHost("1"), true},
		{"different", v1, v2, false},
	}
	for _, c := range cases {
		if got := sameHost(c.a, c.b); got != c.want {
			t.Errorf("%s: sameHost = %v, want %v", c.name, got, c.want)
		}
	}
}

// TestUnit_ScanSuite_HelperShapes scans the testdata suite plus helpers of
// shapes it lacks, beside a file and a directory the scan must skip: an id
// parameter after another string, a helper that reaches Must after a call
// that already made it one, a dynamic call inside a method, a T.Call with an
// unknown literal, a three-argument call that is no verb, and a literal that
// is not shaped like an action.
func TestUnit_ScanSuite_HelperShapes(t *testing.T) {
	dir := t.TempDir()
	files, err := filepath.Glob("testdata/suite/*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("testdata: %v %v", files, err)
	}
	for _, f := range files {
		raw, readErr := os.ReadFile(f)
		if readErr != nil {
			t.Fatal(readErr)
		}
		writeTestFile(t, filepath.Join(dir, filepath.Base(f)), string(raw))
	}
	writeTestFile(t, filepath.Join(dir, "notes.txt"), "not Go")
	if err = os.Mkdir(filepath.Join(dir, "sub.go"), 0o750); err != nil {
		t.Fatal(err)
	}
	// After main_test.go, so helperRaw is known when helperTwice is read.
	writeTestFile(t, filepath.Join(dir, "zz_extra_test.go"), `package suite

import (
	"strings"
	"testing"
)

func helperNamed(t *T, name string, id string) { t.Must(id, nil) }

func helperTwice(t *T, id string) { helperRaw(t, id); t.Must(id, nil) }

func (t *T) wrap(id2 string) { t.Must(id2, nil) }

func TestExtra(t *testing.T) {
	var tt *T
	helperNamed(tt, "x", "delta.never")
	helperTwice(tt, "delta.never")
	tt.Call("alpha.nope2", nil, false)
	_ = strings.SplitN(tt.Name(), ".", 2)
	tt.Must("Not An Action", nil)
	for _, id := range []string{"alpha.list"} {
		tt.Must(id, nil)
	}
}
`)
	res, err := scanSuite(dir, *testdataCatalog("alpha.nope"), []untestedEntry{{ID: "delta.never", Reason: "r"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`zz_extra_test.go:18: unknown-action: Call("alpha.nope2")`,
		`zz_extra_test.go:16: untested-asserted: helperNamed("delta.never")`,
		`zz_extra_test.go:17: untested-asserted: helperTwice("delta.never")`,
	}
	if len(res.Findings) != len(want) {
		t.Fatalf("findings = %d, want %d:\n%s", len(res.Findings), len(want), strings.Join(res.Findings, "\n"))
	}
	for i, w := range want {
		if !strings.HasPrefix(res.Findings[i], w) {
			t.Errorf("finding %d = %q, want prefix %q", i, res.Findings[i], w)
		}
	}
	for _, w := range []string{"Must(id2, ...) in T.wrap", "Must(id, ...) in TestExtra"} {
		if !slices.ContainsFunc(res.Dynamic, func(d string) bool { return strings.HasSuffix(d, w) }) {
			t.Errorf("dynamic lacks %q: %v", w, res.Dynamic)
		}
	}
	if len(res.Dynamic) != 4 {
		t.Errorf("dynamic = %v", res.Dynamic)
	}

	// T.Call is a verb by its shape even where the suite does not declare it.
	bare := t.TempDir()
	writeTestFile(t, filepath.Join(bare, "a_test.go"), "package suite\n\nfunc TestOnly(tt *T) { tt.Call(\"alpha.nope2\", nil, false) }\n")
	res, err = scanSuite(bare, *fakeCatalog("alpha.list"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(res.Findings, func(f string) bool { return strings.HasPrefix(f, `a_test.go:3: unknown-action: Call("alpha.nope2")`) }) {
		t.Errorf("bare suite findings = %v", res.Findings)
	}
}

// TestUnit_CheckRecord_Exact pins what the findings and notes of
// checkRecord say and how often, beyond the substrings of
// TestUnit_CheckRecord_Findings.
func TestUnit_CheckRecord_Exact(t *testing.T) {
	now := time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC)
	t.Run("gap cells and no untested-partial", func(t *testing.T) {
		rec, decl := foldedRecord(t)
		v := checkRecord(rec, *testdataCatalog(), decl, nil, now)
		all := strings.Join(append(v.Findings, v.Notes...), "\n")
		if !strings.Contains(all, "coverage-gap: alpha.delete is partial in the recorded run (dynamic call_only, meta cleanup_only, individual not_called)") {
			t.Errorf("gap cells:\n%s", all)
		}
		if strings.Contains(all, "untested-partial") || strings.Contains(all, "record-age") {
			t.Errorf("unexpected notes:\n%s", all)
		}
	})
	t.Run("a reason changed alone", func(t *testing.T) {
		rec, decl := foldedRecord(t)
		decl.environment[0].Reason = "another reason"
		v := checkRecord(rec, *testdataCatalog(), decl, nil, now)
		if !strings.Contains(strings.Join(v.Findings, "\n"), "record-classification: gamma.get is environment in the record but environment") {
			t.Errorf("findings = %v", v.Findings)
		}
	})
	t.Run("age", func(t *testing.T) {
		rec, decl := foldedRecord(t)
		date := time.Date(2026, 10, 15, 0, 0, 0, 0, time.UTC)
		if v := checkRecord(rec, *testdataCatalog(), decl, nil, date.Add(recordNoteAge)); slices.ContainsFunc(v.Notes, func(n string) bool { return strings.HasPrefix(n, "record-age") }) {
			t.Errorf("a record exactly 90 days old is announced: %v", v.Notes)
		}
		v := checkRecord(rec, *testdataCatalog(), decl, nil, date.Add(recordNoteAge+time.Second))
		if !slices.Contains(v.Notes, "record-age: the record was measured on 2026-10-15, more than 90 days ago: refresh it with a live run") {
			t.Errorf("notes = %v", v.Notes)
		}
	})
	t.Run("tests gone, each once, the unattributed never", func(t *testing.T) {
		rec, decl := foldedRecord(t)
		rec.Actions["alpha.list"].Surfaces["meta"].Tests = []string{"TestBeta", ledger.Unattributed}
		static := &staticResult{References: map[string][]string{}, TestFuncs: []string{"TestBeta"}}
		for id := range rec.Actions {
			static.References[id] = []string{"x"}
		}
		v := checkRecord(rec, *testdataCatalog(), decl, static, now)
		gone := 0
		for _, n := range v.Notes {
			if strings.HasPrefix(n, "record-test-gone") {
				gone++
				if n != "record-test-gone: the record names TestAlpha, which the suite no longer has" {
					t.Errorf("note = %q", n)
				}
			}
		}
		if gone != 1 {
			t.Errorf("record-test-gone notes = %d, want 1: %v", gone, v.Notes)
		}
	})
}

func TestUnit_SummaryEqual(t *testing.T) {
	base := func() summary {
		return summary{
			Actions: 2, Domains: 1, Statuses: map[string]int{statusCovered: 2},
			Surfaces: map[string]map[string]int{"dynamic": {stateCallOnly: 2}},
		}
	}
	if !summaryEqual(base(), base()) {
		t.Fatal("equal summaries differ")
	}
	for name, mutate := range map[string]func(*summary){
		"actions":         func(s *summary) { s.Actions = 3 },
		"domains":         func(s *summary) { s.Domains = 2 },
		"a status more":   func(s *summary) { s.Statuses[statusPartial] = 0 },
		"a surface more":  func(s *summary) { s.Surfaces["meta"] = map[string]int{} },
		"a state more":    func(s *summary) { s.Surfaces["dynamic"][stateNotCalled] = 0 },
		"a state's count": func(s *summary) { s.Surfaces["dynamic"][stateCallOnly] = 1 },
		"a status count":  func(s *summary) { s.Statuses[statusCovered] = 1 },
		"a level":         func(s *summary) { s.Levels.L1 = 1 },
	} {
		b := base()
		mutate(&b)
		if summaryEqual(base(), b) {
			t.Errorf("%s: summaries compare equal", name)
		}
	}
}

// TestUnit_EnvironmentFor_Guards: a missing cell, or a declaration for
// another action, never excuses a cell.
func TestUnit_EnvironmentFor_Guards(t *testing.T) {
	decl := newDeclarations(nil, []environmentSkip{{Action: "other.get", ErrorContains: "boom", Reason: "r"}, {Action: "gamma.get", ErrorContains: "boom", Reason: "r"}})
	if _, ok := decl.environmentFor("gamma.get", nil, testHost("2")); ok {
		t.Error("a missing cell is excused")
	}
	if _, ok := decl.environmentFor("delta.get", &cell{State: stateErrorOnly, Error: "boom"}, testHost("2")); ok {
		t.Error("another action's declaration excuses delta.get")
	}
	if e, ok := decl.environmentFor("gamma.get", &cell{State: stateErrorOnly, Error: "a boom"}, nil); !ok || e.Action != "gamma.get" {
		t.Errorf("gamma.get = %+v, %v", e, ok)
	}
}

// TestUnit_RealMain_EachModeAlone: every mode is enough on its own, and
// -render with -check-page judges the record it just wrote; without an
// injected clock the real one is used.
func TestUnit_RealMain_EachModeAlone(t *testing.T) {
	for _, flag := range []string{"-record", "-render", "-static", "-check-record", "-check-page", "-list"} {
		o, code := parseFlags([]string{flag}, &bytes.Buffer{})
		if code != exitOK {
			t.Errorf("%s alone: code %d (%+v)", flag, code, o)
		}
	}
	f := newFixture(t, mostlyCoveredLedger())
	writeTestFile(t, filepath.Join(f.root, "test", "e2e", "untested.yaml"), "untested:\n  - {id: delta.never, reason: never}\n")
	if code, out, errOut := f.run(t, func(o *options) { o.record = true }); code != exitOK {
		t.Fatalf("record: %d %s%s", code, out, errOut)
	}
	code, out, errOut := f.run(t, func(o *options) { o.render, o.checkPage, o.checkRecord, o.static, o.now = true, true, true, true, nil })
	if code != exitOK || !strings.Contains(out, "e2e static: 8/9 actions named by 2 Test functions; 2 dynamic call sites; 0 findings") {
		t.Fatalf("render and check: code %d\n%s%s", code, out, errOut)
	}
}

// TestUnit_EnvironmentSkips_TemplateTransient: template.download is excused
// for a 5xx, a failed request or a failed name lookup of the template host,
// never for a 404 or an error the ledger cut before its status; the suite
// accepts exactly the same errors.
func TestUnit_EnvironmentSkips_TemplateTransient(t *testing.T) {
	decl := newDeclarations(nil, environmentSkips)
	const head = "template.download failed: arcane: POST /templates/remote:aa84a363-d952-4ed2-bbfa-ece074a8005a:actual/download: " +
		"500 Internal Server Error: Failed to download template: failed to fetch template content for download: " +
		"failed to fetch compose content from https://registry.getarcane.app/templates/actual/compose.yaml: "
	cases := []struct {
		name, tail string
		excused    bool
	}{
		{"502", "HTTP status 502 for URL https://registry.getarcane.app/templates/actual/compose.yaml", true},
		{"503", "HTTP status 503 for URL https://registry.getarcane.app/templates/actual/compose.yaml", true},
		{"timeout", `failed to fetch https://registry.getarcane.app/templates/actual/compose.yaml: Get "https://registry.getarcane.app/templates/actual/compose.yaml": context deadline exceeded`, true},
		{"name lookup", "Remote URL is not allowed: lookup registry.getarcane.app on 127.0.0.11:53: no such host", true},
		{"404", "HTTP status 404 for URL https://registry.getarcane.app/templates/actual/compose.yaml", false},
		{"blocked address", "Remote URL is not allowed: blocked IP address 10.0.0.1", false},
	}
	for _, c := range cases {
		l := ledger.New()
		l.Call("TestProjects_Templates/dynamic", "template.download", "dynamic", ledger.KindCall, false, head+c.tail)
		errText := l.Actions["template.download"]["dynamic"].LastError
		_, ok := decl.environmentFor("template.download", &cell{State: stateErrorOnly, Error: errText}, testHost("2"))
		if ok != c.excused {
			t.Errorf("%s: excused = %v, want %v (%d bytes kept)", c.name, ok, c.excused, len(errText))
		}
	}
	cut := head[:len(head)-40] + "…"
	if _, ok := decl.environmentFor("template.download", &cell{State: stateErrorOnly, Error: cut}, testHost("2")); ok {
		t.Error("an error cut before its status is excused")
	}
	suite, err := os.ReadFile(filepath.Join("..", "..", "test", "e2e", "suite", "projects_templates_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range environmentSkips {
		if e.Action == "template.download" && !strings.Contains(string(suite), "regexp.MustCompile(`"+e.ErrorMatches.String()+"`)") {
			t.Errorf("TestProjects_Templates does not accept the errors the declaration excuses: %s", e.ErrorMatches)
		}
	}
}

// TestUnit_IntermittentNotes: every record and every check names what an
// intermittent declaration excused, and only that.
func TestUnit_IntermittentNotes(t *testing.T) {
	now := time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC)
	rec, decl := foldedRecord(t)
	if notes := intermittentNotes(rec, decl); len(notes) != 0 {
		t.Fatalf("a declaration that is not intermittent noted: %v", notes)
	}
	decl.environment[0].Intermittent = true
	want := "environment-intermittent: gamma.get excused as intermittent in this record (dynamic error_only, meta error_only, individual error_only)"
	if notes := intermittentNotes(rec, decl); len(notes) != 1 || !strings.HasPrefix(notes[0], want) {
		t.Fatalf("notes = %v", notes)
	}
	if v := checkRecord(rec, *testdataCatalog(), decl, nil, now); !slices.ContainsFunc(v.Notes, func(n string) bool { return strings.HasPrefix(n, want) }) {
		t.Fatalf("check notes = %v", v.Notes)
	}
	// Succeeded on one surface, excused on the others: still noted.
	rec.Actions["gamma.get"].Surfaces["dynamic"] = &cell{State: stateCallOnly, Tests: []string{"TestAlpha"}}
	classify(rec, decl)
	if notes := intermittentNotes(rec, decl); rec.Actions["gamma.get"].Status != statusEnvironment || len(notes) != 1 ||
		!strings.HasPrefix(notes[0], "environment-intermittent: gamma.get excused as intermittent in this record (dynamic call_only, meta error_only") {
		t.Fatalf("status %s, notes = %v", rec.Actions["gamma.get"].Status, notes)
	}
	f := newFixture(t, mostlyCoveredLedger())
	writeTestFile(t, filepath.Join(f.root, "test", "e2e", "untested.yaml"), "untested:\n  - {id: delta.never, reason: never}\n")
	code, out, errOut := f.run(t, func(o *options) {
		o.record = true
		o.env = []environmentSkip{{Action: "gamma.get", ErrorContains: "failed to fetch compose", Intermittent: true, Reason: "host"}}
	})
	if code != exitOK || !strings.Contains(out, "note (record): environment-intermittent: gamma.get excused as intermittent") {
		t.Fatalf("record: code %d\n%s%s", code, out, errOut)
	}
}
