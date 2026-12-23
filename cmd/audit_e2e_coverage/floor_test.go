// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/cmd/audit_e2e_coverage/ledger"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
)

// writeFloor writes a floor file of covered under root.
func writeFloor(t *testing.T, root string, covered int) {
	t.Helper()
	writeTestFile(t, filepath.Join(root, floorRelPath), `{"note": "x", "covered": `+strconv.Itoa(covered)+"}\n")
}

// readFloor reads the floor under root.
func readFloor(t *testing.T, root string) assertedFloor {
	t.Helper()
	f, err := loadFloor(filepath.Join(root, floorRelPath))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// asLegacy turns a folded record into the schema 1 record it would have
// been before the audit-confirmed credit: succeeded and failure_only cells.
func asLegacy(rec *record) *record {
	rec.SchemaVersion = legacySchemaVersion
	for _, ar := range rec.Actions {
		for _, c := range ar.Surfaces {
			switch c.State {
			case stateAsserted, stateCallOnly:
				c.State, c.Unconfirmed = "succeeded", false
			case stateErrorOnly:
				c.State = "failure_only"
			}
		}
	}
	return rec
}

func TestUnit_LoadFloor(t *testing.T) {
	dir := t.TempDir()
	if f, err := loadFloor(filepath.Join(dir, "none.json")); err != nil || f.Covered != 0 || f.Note != floorNote {
		t.Fatalf("a missing floor = %+v, %v", f, err)
	}
	tests := []struct{ name, body, want string }{
		{"not JSON", "{", "decode floor"},
		{"below zero", `{"covered": -1}`, "covered is -1, below zero"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(dir, tt.name+".json")
			writeTestFile(t, path, tt.body)
			if _, err := loadFloor(path); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
	if _, err := loadFloor(dir); err == nil || !strings.Contains(err.Error(), "floor") {
		t.Fatalf("a directory read as a floor: %v", err)
	}
	writeTestFile(t, filepath.Join(dir, "ok.json"), `{"note": "n", "covered": 3}`)
	if f, err := loadFloor(filepath.Join(dir, "ok.json")); err != nil || f.Covered != 3 {
		t.Fatalf("floor = %+v, %v", f, err)
	}
}

func TestUnit_CheckFloor(t *testing.T) {
	tests := []struct {
		name               string
		floor              int
		local, legacy      bool
		wantFinding, wantN string
	}{
		{"canonical at the floor", 1, false, false, "", ""},
		{"local at the floor", 1, true, false, "", ""},
		{"canonical below", 2, false, false, "record-floor: the record asserts 1 actions on all three surfaces, below the floor of 2 (test/e2e/coverage-floor.json)", ""},
		{"local below", 2, true, false, "", "record-floor: the record asserts 1 actions on all three surfaces, below the floor of 2 the canonical record must reach"},
		{"canonical above", 0, false, false, "", "record-floor-raise: the record asserts 1 actions on all three surfaces, above the floor of 0"},
		{"local above", 0, true, false, "", ""},
		{"legacy before the first adoption", 0, false, true, "", "record-legacy: the record predates the audit-confirmed credit (schema 1): it asserts nothing, so the floor of 0 is not applied"},
		{"legacy once the floor rose", 5, false, true, "record-legacy: the record predates the audit-confirmed credit (schema 1) and asserts nothing, below the floor of 5 (test/e2e/coverage-floor.json): adopt a schema 2 record", ""},
		{"legacy, local, once the floor rose", 1, true, true, "record-legacy: the record predates the audit-confirmed credit (schema 1) and asserts nothing, below the floor of 1", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec, _ := foldedRecord(t)
			rec.legacy = tt.legacy
			v := &verdict{}
			checkFloor(v, rec, assertedFloor{Covered: tt.floor}, tt.local)
			findings, notes := strings.Join(v.Findings, "\n"), strings.Join(v.Notes, "\n")
			if (tt.wantFinding == "") != (findings == "") || !strings.Contains(findings, tt.wantFinding) {
				t.Errorf("findings = %q, want %q", findings, tt.wantFinding)
			}
			if (tt.wantN == "") != (notes == "") || !strings.Contains(notes, tt.wantN) {
				t.Errorf("notes = %q, want %q", notes, tt.wantN)
			}
		})
	}
}

func TestUnit_RaiseFloor_OnlyUp(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, floorRelPath)
	rec, _ := foldedRecord(t) // one action covered
	if n, raised, err := raiseFloor(path, rec, nil); err != nil || !raised || n != 1 {
		t.Fatalf("raise from nothing = %d, %v, %v", n, raised, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"covered": 1`) || !strings.Contains(string(raw), "It only rises") || !strings.HasSuffix(string(raw), "}\n") {
		t.Fatalf("floor file:\n%s", raw)
	}
	writeFloor(t, root, 4)
	if n, raised, raiseErr := raiseFloor(path, rec, nil); raiseErr != nil || raised || n != 4 || readFloor(t, root).Covered != 4 {
		t.Fatalf("a record below the floor lowered it: %d, %v, %v", n, raised, raiseErr)
	}
	writeFloor(t, root, 0)
	rec.legacy = true
	if n, raised, raiseErr := raiseFloor(path, rec, nil); raiseErr != nil || raised || n != 0 || readFloor(t, root).Covered != 0 {
		t.Fatalf("a legacy record moved the floor: %d, %v, %v", n, raised, raiseErr)
	}
	writeTestFile(t, path, "{")
	if _, _, err = raiseFloor(path, rec, nil); err == nil {
		t.Fatal("a broken floor was raised")
	}
	blocked := filepath.Join(t.TempDir(), "file")
	writeTestFile(t, blocked, "")
	rec.legacy = false
	if _, _, err = raiseFloor(filepath.Join(blocked, "floor.json"), rec, nil); err == nil {
		t.Fatal("a floor under a file was written")
	}
}

// TestUnit_Run_FloorHoldsTheCommittedRecord: -check-record fails a record
// below the floor, and a local check only notes it.
func TestUnit_Run_FloorHoldsTheCommittedRecord(t *testing.T) {
	f := newFixture(t, mostlyCoveredLedger())
	writeTestFile(t, filepath.Join(f.root, "test", "e2e", "untested.yaml"), "untested:\n  - {id: delta.never, reason: never}\n")
	if code, out, errOut := f.run(t, func(o *options) { o.record = true }); code != exitOK {
		t.Fatalf("record: %d\n%s%s", code, out, errOut)
	}
	writeFloor(t, f.root, 8)
	code, out, _ := f.run(t, func(o *options) { o.checkRecord = true })
	if code != exitFindings || !strings.Contains(out, "record-floor: the record asserts 7 actions on all three surfaces, below the floor of 8") {
		t.Fatalf("below the floor: %d\n%s", code, out)
	}
	code, out, _ = f.run(t, func(o *options) { o.checkRecord, o.local = true, true })
	if code != exitOK || !strings.Contains(out, "below the floor of 8 the canonical record must reach") {
		t.Fatalf("a local record below the floor: %d\n%s", code, out)
	}
	writeFloor(t, f.root, 7)
	if code, out, _ = f.run(t, func(o *options) { o.checkRecord = true }); code != exitOK || !strings.Contains(out, "floor 7") {
		t.Fatalf("at the floor: %d\n%s", code, out)
	}
	// -floor names another file, relative to the root.
	writeTestFile(t, filepath.Join(f.root, "other.json"), `{"covered": 9}`)
	if code, out, _ = f.run(t, func(o *options) { o.checkRecord, o.floorPath = true, "other.json" }); code != exitFindings || !strings.Contains(out, "below the floor of 9") {
		t.Fatalf("-floor: %d\n%s", code, out)
	}
	writeTestFile(t, filepath.Join(f.root, floorRelPath), "{")
	if code, out, _ = f.run(t, func(o *options) { o.checkRecord = true }); code != exitFindings || !strings.Contains(out, "record-floor: decode floor") {
		t.Fatalf("a broken floor: %d\n%s", code, out)
	}
}

// TestUnit_Run_LegacyRecord: the committed schema 1 record is checked and
// rendered in schema 2's terms, asserts nothing, and is never written back.
func TestUnit_Run_LegacyRecord(t *testing.T) {
	f := newFixture(t, nil)
	writeTestFile(t, filepath.Join(f.root, "test", "e2e", "untested.yaml"), "untested:\n  - {id: delta.never, reason: never}\n")
	rec := asLegacy(ciRecord(t, shaABC))
	rec.Run.CI = &ledger.CIRun{Repository: "jmrplens/arcane-mcp", RunID: "7"}
	raw, err := encodeRecord(rec)
	if err != nil {
		t.Fatal(err)
	}
	recordPath := filepath.Join(f.root, recordRelPath)
	writeTestFile(t, recordPath, string(raw))
	writeFloor(t, f.root, 0)

	code, out, errOut := f.run(t, func(o *options) { o.render = true })
	if code != exitOK || !strings.Contains(out, "wrote nothing to test/e2e/coverage-record.json (a schema 1 record is read, never written back)") ||
		!strings.Contains(out, "0/9 actions asserted on all three surfaces; 7 exercised") {
		t.Fatalf("render: %d\n%s%s", code, out, errOut)
	}
	if after, _ := os.ReadFile(recordPath); !bytes.Equal(after, raw) {
		t.Fatal("the legacy record was written back")
	}
	for _, loc := range pageLocales {
		page, readErr := os.ReadFile(filepath.Join(f.root, loc.path))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if !strings.Contains(string(page), "## "+loc.summaryHeading+"\n\n"+loc.legacy+"\n\n**0 ") {
			t.Errorf("%s lacks the legacy sentence before the summary's lead", loc.path)
		}
	}
	code, out, errOut = f.run(t, func(o *options) { o.checkRecord, o.checkPage = true, true })
	if code != exitOK || !strings.Contains(out, "record-legacy: the record predates the audit-confirmed credit (schema 1)") ||
		!strings.Contains(out, "0/9 actions asserted on all three surfaces, floor 0") {
		t.Fatalf("check: %d\n%s%s", code, out, errOut)
	}
	// The attack: once an adoption raised the floor, a revert to the old
	// record must not pass.
	writeFloor(t, f.root, 7)
	if code, out, _ = f.run(t, func(o *options) { o.checkRecord = true }); code != exitFindings || !strings.Contains(out, "record-legacy: the record predates the audit-confirmed credit (schema 1) and asserts nothing, below the floor of 7") {
		t.Fatalf("a legacy record above a raised floor: %d\n%s", code, out)
	}
	if loaded, _ := loadRecord(recordPath); loaded.Actions["alpha.list"].Surfaces["meta"].State != stateCallOnly || loaded.Actions["beta.list"] == nil {
		t.Fatalf("legacy states not read in schema 2's terms: %+v", loaded.Actions["alpha.list"].Surfaces["meta"])
	}
}

func TestUnit_DecodeRecord_Schemas(t *testing.T) {
	if _, err := decodeRecord([]byte(`{"schemaVersion": 3}`)); err == nil || !strings.Contains(err.Error(), "schema 3 and this command reads 2 (and 1)") {
		t.Fatalf("schema 3: %v", err)
	}
	rec, err := decodeRecord([]byte(`{"schemaVersion": 1, "actions": {"a.b": {"surfaces": {"meta": {"state": "failure_only"}, "dynamic": {"state": "not_called"}, "individual": null}}}}`))
	if err != nil || !rec.legacy || rec.Actions["a.b"].Surfaces["meta"].State != stateErrorOnly || rec.Actions["a.b"].Surfaces["dynamic"].State != stateNotCalled {
		t.Fatalf("schema 1 = %+v, %v", rec, err)
	}
	if rec, err = decodeRecord([]byte(`{"schemaVersion": 2}`)); err != nil || rec.legacy || rec.Actions == nil {
		t.Fatalf("schema 2 = %+v, %v", rec, err)
	}
}

func TestUnit_Adopt_RaisesTheFloor(t *testing.T) {
	f := newFakeGitHub(t)
	f.addRun(t, 41, shaABC, ciRecord(t, shaABC), defaultArtifact)
	code, out, errOut, fx := adoptFixture(t, f, func(o *options) { o.adoptOpts.runID = 41 })
	if code != exitOK || !strings.Contains(out, "e2e adopt: raised the asserted floor to 7 (test/e2e/coverage-floor.json)") {
		t.Fatalf("code %d\n%s%s", code, out, errOut)
	}
	if readFloor(t, fx.root).Covered != 7 {
		t.Fatalf("floor = %+v", readFloor(t, fx.root))
	}
}

func TestUnit_Adopt_FloorRefusals(t *testing.T) {
	tests := []struct {
		name     string
		rec      func(*testing.T) *record
		floor    string
		wantCode int
		want     string
	}{
		{"below the floor", func(t *testing.T) *record { t.Helper(); return ciRecord(t, shaABC) }, `{"covered": 8}`, exitFindings, "e2e adopt: below the floor: dispatch e2e.yml again on the commit once the cause is fixed"},
		{
			"a legacy record", func(t *testing.T) *record { t.Helper(); return asLegacy(ciRecord(t, shaABC)) }, `{"covered": 0}`, exitFindings,
			"record-legacy: the record of run 42 is schema 1, before the audit-confirmed credit",
		},
		{"a broken floor", func(t *testing.T) *record { t.Helper(); return ciRecord(t, shaABC) }, "{", exitUsage, "decode floor"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeGitHub(t)
			f.addRun(t, 42, shaABC, tt.rec(t), defaultArtifact)
			var root string
			code, out, errOut, fx := adoptFixture(t, f, func(o *options) {
				o.adoptOpts.runID = 42
				root = o.root
				writeTestFile(t, filepath.Join(root, floorRelPath), tt.floor)
			})
			if code != tt.wantCode || !strings.Contains(out+errOut, tt.want) {
				t.Fatalf("code %d, want %d %q\n%s%s", code, tt.wantCode, tt.want, out, errOut)
			}
			if _, err := os.Stat(filepath.Join(fx.root, recordRelPath)); err == nil {
				t.Fatal("a refused adoption wrote the record")
			}
		})
	}
}

// TestUnit_Fold_PreviewOnly: a call safe mode previewed (an error result,
// the preview, whose audit outcome is previewed) makes a preview_only cell,
// unless the action also ran there.
func TestUnit_Fold_PreviewOnly(t *testing.T) {
	preview := func(l *ledger.Ledger, surface string) {
		test := "TestModes_SafeMode/" + surface
		l.Call(test, "beta.list", surface, ledger.KindCall, false, "NOT EXECUTED")
		l.Dispatched(test, "beta.list", surface, ledger.KindCall, ledger.OutcomePreviewed, false)
	}
	l := runLedger()
	for _, surface := range surfacecall.Surfaces {
		preview(l, surface)
	}
	l.Call("TestAlpha/dynamic", "beta.list", "dynamic", ledger.KindCall, true, "")
	l.Dispatched("TestAlpha/dynamic", "beta.list", "dynamic", ledger.KindCall, ledger.OutcomeOK, true)
	// An error without a preview stays error_only.
	l.Call("TestAlpha/dynamic", "delta.never", "dynamic", ledger.KindCall, false, "x")
	rec, _, err := fold(l, *testdataCatalog(), foldOptions{})
	if err != nil {
		t.Fatal(err)
	}
	classify(rec, newDeclarations([]untestedEntry{{ID: "beta.broken", Reason: "bug"}}, nil))
	checkActions(t, rec, map[string]wantAction{
		"beta.list":   {statusPartial, [3]string{stateCallOnly, statePreviewOnly, statePreviewOnly}},
		"delta.never": {statusCleanupOnly, [3]string{stateErrorOnly, stateCleanupOnly, stateNotCalled}},
	})
	if c := rec.Actions["beta.list"].Surfaces["meta"]; c.Unconfirmed || !slices.Equal(c.Tests, []string{"TestModes_SafeMode"}) {
		t.Errorf("preview cell = %+v", c)
	}
	l = runLedger()
	for _, surface := range surfacecall.Surfaces {
		preview(l, surface)
	}
	if rec, _, err = fold(l, *testdataCatalog(), foldOptions{}); err != nil {
		t.Fatal(err)
	}
	classify(rec, newDeclarations(nil, nil))
	if rec.Actions["beta.list"].Status != statusPreviewOnly {
		t.Errorf("beta.list = %s, want preview_only", rec.Actions["beta.list"].Status)
	}
}

// An exercised action (asserted on some surfaces, called on the rest) is no
// gap: untested.yaml may not list it, and a host-dependent declaration of
// it is unused, as for a covered one.
func TestUnit_CheckStatuses_Exercised(t *testing.T) {
	rec, decl := foldedRecord(t)
	if rec.Actions["alpha.get"].Status != statusExercised {
		t.Fatalf("alpha.get = %s, want exercised", rec.Actions["alpha.get"].Status)
	}
	decl.untested["alpha.get"] = "listed"
	decl.environment = append(decl.environment, environmentSkip{Action: "alpha.get", ErrorContains: "x", Reason: "host"})
	v := &verdict{}
	checkStatuses(v, rec, decl)
	findings, notes := strings.Join(v.Findings, "\n"), strings.Join(v.Notes, "\n")
	if !strings.Contains(findings, "untested-covered: untested.yaml lists alpha.get") || strings.Contains(findings, "coverage-gap: alpha.get") {
		t.Errorf("findings:\n%s", findings)
	}
	if !strings.Contains(notes, "environment-unused: alpha.get is declared unreachable on some hosts") {
		t.Errorf("notes:\n%s", notes)
	}
}

// danglingFloor is a floor path that reads as missing (a floor of zero) but
// cannot be written: a symbolic link into a directory that does not exist.
func danglingFloor(t *testing.T, root string) string {
	t.Helper()
	path := filepath.Join(root, floorRelPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "missing", "floor.json"), path); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	return path
}

func TestUnit_RaiseFloor_WriteFails(t *testing.T) {
	rec, _ := foldedRecord(t)
	if _, _, err := raiseFloor(danglingFloor(t, t.TempDir()), rec, nil); err == nil || !strings.Contains(err.Error(), "write") {
		t.Fatalf("err = %v", err)
	}
}

// Adoption at the floor leaves it alone; a floor it cannot write is an I/O
// error after the record is written.
func TestUnit_Adopt_FloorKeptOrUnwritable(t *testing.T) {
	f := newFakeGitHub(t)
	f.addRun(t, 43, shaABC, ciRecord(t, shaABC), defaultArtifact)
	code, out, errOut, fx := adoptFixture(t, f, func(o *options) {
		o.adoptOpts.runID = 43
		writeTestFile(t, filepath.Join(o.root, floorRelPath), `{"covered": 7}`)
	})
	if code != exitOK || strings.Contains(out, "raised the asserted floor") || readFloor(t, fx.root).Covered != 7 {
		t.Fatalf("at the floor: code %d\n%s%s", code, out, errOut)
	}
	code, out, errOut, _ = adoptFixture(t, f, func(o *options) {
		o.adoptOpts.runID = 43
		danglingFloor(t, o.root)
	})
	if code != exitUsage || !strings.Contains(out+errOut, "write") {
		t.Fatalf("an unwritable floor: code %d\n%s%s", code, out, errOut)
	}
}

// Deleting the committed floor does not remove it: the canonical check
// fails, a local one does not, and adoption writes the first one.
func TestUnit_Run_FloorMissing(t *testing.T) {
	f := newFixture(t, mostlyCoveredLedger())
	writeTestFile(t, filepath.Join(f.root, "test", "e2e", "untested.yaml"), "untested:\n  - {id: delta.never, reason: never}\n")
	if code, out, errOut := f.run(t, func(o *options) { o.record = true }); code != exitOK {
		t.Fatalf("record: %d\n%s%s", code, out, errOut)
	}
	if err := os.Remove(filepath.Join(f.root, floorRelPath)); err != nil {
		t.Fatal(err)
	}
	code, out, _ := f.run(t, func(o *options) { o.checkRecord = true })
	if code != exitFindings || !strings.Contains(out, "record-floor: test/e2e/coverage-floor.json is missing") {
		t.Fatalf("canonical: %d\n%s", code, out)
	}
	if code, out, _ = f.run(t, func(o *options) { o.checkRecord, o.local = true, true }); code != exitOK || strings.Contains(out, "is missing") {
		t.Fatalf("local: %d\n%s", code, out)
	}
	if fl, err := loadFloor(filepath.Join(f.root, floorRelPath)); err != nil || !fl.missing || fl.Covered != 0 {
		t.Fatalf("loadFloor of a missing file = %+v, %v", fl, err)
	}
	g := newFakeGitHub(t)
	g.addRun(t, 44, shaABC, ciRecord(t, shaABC), defaultArtifact)
	code, out, errOut, fx := adoptFixture(t, g, func(o *options) {
		o.adoptOpts.runID = 44
		if err := os.Remove(filepath.Join(o.root, floorRelPath)); err != nil {
			t.Fatal(err)
		}
	})
	if code != exitOK || !strings.Contains(out, "raised the asserted floor to 7") || readFloor(t, fx.root).Covered != 7 {
		t.Fatalf("adopt without a floor: %d\n%s%s", code, out, errOut)
	}
}

// The attack on a failed test: its only success a cleanup, and an ok record
// counted as asserted. A failed test asserts nothing, so the cell is not
// asserted.
func TestUnit_CellOf_FailedTestNeverAsserts(t *testing.T) {
	l := ledger.New()
	test := "TestX/meta"
	l.Call(test, "a.b", "meta", ledger.KindMust, false, "boom")
	l.Call(test, "a.b", "meta", ledger.KindCleanup, true, "")
	l.Dispatched(test, "a.b", "meta", ledger.KindMust, ledger.OutcomeOK, true)
	l.TestDone(test, ledger.StatusFail, "")
	if c := cellOf(l, l.Actions["a.b"]["meta"]); c.State == stateAsserted {
		t.Fatalf("a failed test asserted: %+v", c)
	}
}

// The hint names what an outside outage can take from a healthy run.
func TestUnit_OutageHint(t *testing.T) {
	decl := newDeclarations(nil, []environmentSkip{{Action: "a.b", Intermittent: true}, {Action: "c.d"}})
	decl.skips = []skipDeclaration{{Test: "TestX", Intermittent: true}, {Test: "TestY"}}
	if got := outageHint(decl); !strings.Contains(got, "(a.b, TestX depend on one)") || !strings.Contains(got, "rather than lowering the floor") {
		t.Fatalf("hint = %q", got)
	}
	if got := outageHint(newDeclarations(nil, nil)); !strings.Contains(got, "once the cause is fixed") {
		t.Fatalf("hint without intermittents = %q", got)
	}
	// The real declarations name the outside service and the intermittent
	// in-process scenario.
	actual := newDeclarations(nil, environmentSkips)
	actual.skips = skipDeclarations
	if got := outageHint(actual); !strings.Contains(got, "template.download") || !strings.Contains(got, "TestCapabilities_Elicitation") {
		t.Fatalf("real hint = %q", got)
	}
}

// A record at the floor refused for another reason gets no outage hint.
func TestUnit_Adopt_NoHintAtTheFloor(t *testing.T) {
	f := newFakeGitHub(t)
	rec := ciRecord(t, shaABC)
	rec.Run.Transport = "inproc"
	f.addRun(t, 45, shaABC, rec, defaultArtifact)
	code, out, errOut, _ := adoptFixture(t, f, func(o *options) {
		o.adoptOpts.runID = 45
		writeTestFile(t, filepath.Join(o.root, floorRelPath), `{"covered": 7}`)
	})
	if code != exitFindings || !strings.Contains(out, "record-transport") || strings.Contains(out, "below the floor") {
		t.Fatalf("code %d\n%s%s", code, out, errOut)
	}
}
