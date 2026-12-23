// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestRequiredModes: the real list by default, a test's list when set,
// none with a test catalog alone.
func TestRequiredModes(t *testing.T) {
	if got := (options{}).requiredModes(); !slices.Equal(got, httpModeTests) || len(got) != 5 {
		t.Errorf("default = %v", got)
	}
	if got := (options{catalog: testdataCatalog()}).requiredModes(); got != nil {
		t.Errorf("test catalog = %v", got)
	}
	if got := (options{catalog: testdataCatalog(), modeTests: []string{"TestX"}}).requiredModes(); !slices.Equal(got, []string{"TestX"}) {
		t.Errorf("set = %v", got)
	}
}

// TestJudgeModesStatic: a required scenario the suite does not declare is
// a finding, a declared one is not.
func TestJudgeModesStatic(t *testing.T) {
	r := &staticResult{TestFuncs: []string{"TestA"}}
	judgeModesStatic(r, []string{"TestA", "TestB"})
	if len(r.Findings) != 1 || !strings.HasPrefix(r.Findings[0], "mode-missing: the suite has no TestB,") {
		t.Errorf("findings = %v", r.Findings)
	}
}

// modeRecord is a record whose one action's cells credit tests.
func modeRecord(cells map[string]*cell) *record {
	return &record{Actions: map[string]*actionRecord{"alpha.list": {Surfaces: cells}}}
}

// TestJudgeModesRecord: a record that credits none of the mode scenarios
// gets a note; one that credits some fails on each missing one; only an
// asserted cell credits its tests (one whose tests failed, or whose calls
// no audit record confirmed, does not); nothing is judged without required
// modes.
func TestJudgeModesRecord(t *testing.T) {
	required := []string{"TestA", "TestB", "TestC"}
	for _, tt := range []struct {
		name     string
		cells    map[string]*cell
		findings []string
		note     bool
	}{
		{"none credited", map[string]*cell{"dynamic": {State: stateAsserted, Tests: []string{"TestOther"}}, "meta": nil}, nil, true},
		{"all credited", map[string]*cell{
			"dynamic": {State: stateAsserted, Tests: []string{"TestA", "TestB"}}, "meta": {State: stateAsserted, Tests: []string{"TestC"}},
		}, nil, false},
		{"one failed, one missing", map[string]*cell{
			"dynamic": {State: stateAsserted, Tests: []string{"TestA"}}, "meta": {State: stateTestFailed, Tests: []string{"TestB"}}, "individual": {State: stateCallOnly, Tests: []string{"TestC"}},
		}, []string{
			"mode-unrecorded: the record credits no asserted call of TestB, the live scenario of a required HTTP mode (the floor counts 0 of 3 credited): run it and fold a new record",
			"mode-unrecorded: the record credits no asserted call of TestC, the live scenario of a required HTTP mode (the floor counts 0 of 3 credited): run it and fold a new record",
		}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			v := &verdict{}
			judgeModesRecord(v, modeRecord(tt.cells), required, 0, false)
			if !slices.Equal(v.Findings, tt.findings) {
				t.Errorf("findings = %q, want %q", v.Findings, tt.findings)
			}
			if got := len(v.Notes) == 1 && strings.HasPrefix(v.Notes[0], "modes: the record credits no call of the HTTP mode scenarios (3)"); got != tt.note {
				t.Errorf("notes = %q", v.Notes)
			}
		})
	}
	v := &verdict{}
	judgeModesRecord(v, modeRecord(nil), nil, 3, false)
	if len(v.Findings)+len(v.Notes) != 0 {
		t.Errorf("no required modes: %+v", v)
	}
}

// TestStatic_Modes: -static fails on a required mode scenario the suite
// lacks; the real suite declares every one.
func TestStatic_Modes(t *testing.T) {
	o := options{root: ".", suite: "testdata/suite", untestedPath: "testdata/untested.yaml", static: true, catalog: testdataCatalog("gamma.unused"), modeTests: []string{"TestHTTPMode_Nope"}, env: []environmentSkip{}}
	var out bytes.Buffer
	code, err := o.execute(&out)
	if err != nil || code != exitFindings || !strings.Contains(out.String(), "mode-missing: the suite has no TestHTTPMode_Nope") {
		t.Errorf("exit %d, %v:\n%s", code, err, out.String())
	}
	out.Reset()
	code, err = options{root: "../..", suite: suiteDir, untestedPath: "test/e2e/untested.yaml", static: true}.execute(&out)
	if err != nil || code != exitOK || strings.Contains(out.String(), "mode-missing") {
		t.Errorf("the real suite: exit %d, %v:\n%s", code, err, out.String())
	}
}

// TestJudgeModesRecord_Floor: once the floor counts credited mode
// scenarios, a canonical record that credits none fails on every one; a
// local record that credits none gets a note; one that credits all passes.
func TestJudgeModesRecord_Floor(t *testing.T) {
	required := []string{"TestA", "TestB"}
	none := modeRecord(map[string]*cell{"dynamic": {State: stateAsserted, Tests: []string{"TestOther"}}})
	v := &verdict{}
	judgeModesRecord(v, none, required, 2, false)
	if len(v.Findings) != 2 || !strings.Contains(v.Findings[0], "mode-unrecorded: the record credits no asserted call of TestA") || !strings.Contains(v.Findings[0], "(the floor counts 2 of 2 credited)") {
		t.Errorf("canonical, none credited: %q", v.Findings)
	}
	v = &verdict{}
	judgeModesRecord(v, none, required, 2, true)
	if len(v.Findings) != 0 || len(v.Notes) != 1 || !strings.Contains(v.Notes[0], "which the adopted record credits 2 of") {
		t.Errorf("local, none credited: %+v", v)
	}
	v = &verdict{}
	judgeModesRecord(v, modeRecord(map[string]*cell{"dynamic": {State: stateAsserted, Tests: []string{"TestA", "TestB"}}}), required, 2, false)
	if len(v.Findings)+len(v.Notes) != 0 {
		t.Errorf("all credited: %+v", v)
	}
}

// TestRaiseFloor_Modes: adoption raises the floor's mode count to the
// scenarios the record credits, never lowers it, and a legacy record moves
// nothing; the actions' floor is reported as before.
func TestRaiseFloor_Modes(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, floorRelPath)
	writeFloor(t, root, 5)
	rec := modeRecord(map[string]*cell{"dynamic": {State: stateAsserted, Tests: []string{"TestA", "TestB"}}})
	if n, raised, err := raiseFloor(path, rec, []string{"TestA", "TestB", "TestC"}); err != nil || raised || n != 5 || readFloor(t, root).Modes != 2 || readFloor(t, root).Covered != 5 {
		t.Fatalf("raise modes = %d, %v, %v, floor %+v", n, raised, err, readFloor(t, root))
	}
	// A record crediting as many as the floor leaves the file as it is.
	old := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if _, raised, err := raiseFloor(path, rec, []string{"TestA", "TestB", "TestC"}); err != nil || raised {
		t.Fatalf("an equal record: %v, %v", raised, err)
	}
	if info, err := os.Stat(path); err != nil || !info.ModTime().Equal(old) {
		t.Fatalf("an equal record rewrote the floor file: %v, %v", info.ModTime(), err)
	}
	less := modeRecord(map[string]*cell{"dynamic": {State: stateAsserted, Tests: []string{"TestA"}}})
	if _, _, err := raiseFloor(path, less, []string{"TestA", "TestB", "TestC"}); err != nil || readFloor(t, root).Modes != 2 {
		t.Fatalf("a record crediting fewer lowered the modes: %+v, %v", readFloor(t, root), err)
	}
	all := modeRecord(map[string]*cell{"dynamic": {State: stateAsserted, Tests: []string{"TestA", "TestB", "TestC"}}})
	all.legacy = true
	if _, _, err := raiseFloor(path, all, []string{"TestA", "TestB", "TestC"}); err != nil || readFloor(t, root).Modes != 2 {
		t.Fatalf("a legacy record raised the modes: %+v, %v", readFloor(t, root), err)
	}
	writeTestFile(t, path, `{"covered": 1, "modes": -1}`)
	if _, err := loadFloor(path); err == nil || !strings.Contains(err.Error(), "modes is -1, below zero") {
		t.Fatalf("a negative mode floor: %v", err)
	}
}

// TestJudgeModesRecord_BelowFloor: a canonical record crediting every
// required mode scenario, but fewer than the floor counts (a scenario
// removed from the list), fails with mode-floor; a local one gets a note.
func TestJudgeModesRecord_BelowFloor(t *testing.T) {
	rec := modeRecord(map[string]*cell{"dynamic": {State: stateAsserted, Tests: []string{"TestA", "TestB"}}})
	v := &verdict{}
	judgeModesRecord(v, rec, []string{"TestA", "TestB"}, 3, false)
	if len(v.Findings) != 1 || !strings.HasPrefix(v.Findings[0], "mode-floor: the record credits 2 HTTP mode scenarios, below the floor of 3 (test/e2e/coverage-floor.json): a mode scenario was removed") {
		t.Errorf("canonical: %q", v.Findings)
	}
	v = &verdict{}
	judgeModesRecord(v, rec, []string{"TestA", "TestB"}, 3, true)
	if len(v.Findings) != 0 || len(v.Notes) != 1 || !strings.Contains(v.Notes[0], "credits 2 HTTP mode scenarios, below the 3") {
		t.Errorf("local: %+v", v)
	}
	for _, local := range []bool{false, true} {
		v = &verdict{}
		judgeModesRecord(v, rec, []string{"TestA", "TestB"}, 2, local)
		if len(v.Findings)+len(v.Notes) != 0 {
			t.Errorf("at the floor (local %v): %+v", local, v)
		}
	}
	// A local record crediting none, below the floor, gets the note of a
	// record crediting none, not the one of a removed scenario.
	v = &verdict{}
	judgeModesRecord(v, modeRecord(nil), []string{"TestA", "TestB"}, 3, true)
	if len(v.Findings) != 0 || len(v.Notes) != 1 || !strings.Contains(v.Notes[0], "which the adopted record credits 3 of") {
		t.Errorf("local, none credited: %+v", v)
	}
}
