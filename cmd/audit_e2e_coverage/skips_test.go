// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/cmd/audit_e2e_coverage/ledger"
)

func TestUnit_CheckSkips(t *testing.T) {
	ext := skipDeclaration{Test: "TestA", Because: "demo down", Category: skipCategoryExternalService, Intermittent: true, Reason: "r"}
	steady := skipDeclaration{Test: "TestB/meta", Because: "not here", Category: skipCategoryExternalService, Reason: "r"}
	tests := []struct {
		name      string
		skips     []skippedTest
		decls     []skipDeclaration
		funcs     []string
		findings  []string
		notes     []string
		noFinding bool
	}{
		{
			name:  "an intermittent skip of a subtest, excused and noted",
			skips: []skippedTest{{Test: "TestA/dynamic", Reason: "the demo down since noon"}},
			decls: []skipDeclaration{ext}, funcs: []string{"TestA"},
			notes:     []string{"skip-intermittent: TestA/dynamic skipped in this record (the demo down since noon), excused as intermittent (external-service)"},
			noFinding: true,
		},
		{
			name:  "the test itself, by its full name",
			skips: []skippedTest{{Test: "TestB/meta", Reason: "it is not here"}},
			decls: []skipDeclaration{steady}, noFinding: true,
		},
		{
			name:     "an undeclared skip",
			skips:    []skippedTest{{Test: "TestC/meta", Reason: "guard"}},
			findings: []string{`skip-undeclared: TestC/meta skipped ("guard"): make the scenario run, or declare the skip`},
		},
		{
			name:     "another reason, another test, a longer name are not excused",
			skips:    []skippedTest{{Test: "TestA/meta", Reason: "something else"}, {Test: "TestAB/meta", Reason: "demo down"}, {Test: "TestB", Reason: "not here"}},
			decls:    []skipDeclaration{ext},
			findings: []string{"skip-undeclared: TestA/meta", "skip-undeclared: TestAB/meta", "skip-undeclared: TestB skipped"},
		},
		{
			name:     "a steady declaration nothing matched is stale; an intermittent one is not",
			decls:    []skipDeclaration{ext, steady},
			findings: []string{`skip-stale: skipDeclarations excuses TestB/meta skipping ("not here")`},
		},
		{
			name: "declarations without a category, a fragment or a reason, or of a test the suite lacks",
			decls: []skipDeclaration{
				{Test: "TestA", Because: "x", Category: "flaky", Reason: "r", Intermittent: true},
				{Test: "TestA/meta", Category: skipCategoryExternalService, Reason: "r", Intermittent: true},
				{Test: "TestA/individual", Because: "x", Category: skipCategoryExternalService, Intermittent: true},
				{Test: "TestGone/meta", Because: "x", Category: skipCategoryExternalService, Reason: "r", Intermittent: true},
			},
			funcs: []string{"TestA"},
			findings: []string{
				`skip-declaration: the declaration of TestA needs a known category ("flaky")`,
				`skip-declaration: the declaration of TestA/meta needs a known category ("external-service")`,
				`skip-declaration: the declaration of TestA/individual needs a known category ("external-service")`,
				"skip-declaration: skipDeclarations names TestGone, which the suite does not have",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &record{}
			rec.Tests.Skips = tt.skips
			v := &verdict{}
			checkSkips(v, rec, tt.decls, tt.funcs)
			if tt.noFinding && len(v.Findings) > 0 {
				t.Errorf("findings:\n%s", strings.Join(v.Findings, "\n"))
			}
			wantLines(t, "findings", v.Findings, tt.findings, len(tt.findings) > 0)
			wantLines(t, "notes", v.Notes, tt.notes, true)
		})
	}
}

// wantLines checks that got holds each of want (as substrings), and with
// exact also no more lines than want.
func wantLines(t *testing.T, what string, got, want []string, exact bool) {
	t.Helper()
	all := strings.Join(got, "\n")
	for _, w := range want {
		if !strings.Contains(all, w) {
			t.Errorf("%s lack %q:\n%s", what, w, all)
		}
	}
	if exact && len(got) != len(want) {
		t.Errorf("%s = %d, want %d:\n%s", what, len(got), len(want), all)
	}
}

// The real declarations name tests of the suite and the reasons those tests
// give when they skip.
func TestUnit_SkipDeclarations_Real(t *testing.T) {
	dir := filepath.Join("..", "..", "test", "e2e", "suite")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var src strings.Builder
	for _, e := range entries {
		raw, readErr := os.ReadFile(filepath.Join(dir, e.Name()))
		if readErr != nil {
			t.Fatal(readErr)
		}
		src.Write(raw)
	}
	for _, d := range skipDeclarations {
		top, _, _ := strings.Cut(d.Test, "/")
		if !strings.Contains(src.String(), "func "+top+"(t *testing.T)") {
			t.Errorf("%s: no such test in the suite", d.Test)
		}
		if !strings.Contains(src.String(), d.Because) {
			t.Errorf("%s: no skip of the suite says %q", d.Test, d.Because)
		}
		if !skipCategories[d.Category] || d.Reason == "" {
			t.Errorf("%s: category %q, reason %q", d.Test, d.Category, d.Reason)
		}
	}
}

// -check-record applies the declarations it is given; the command's own run
// takes the real ones.
func TestUnit_Run_SkipGate(t *testing.T) {
	f := newFixture(t, mostlyCoveredLedger())
	writeTestFile(t, filepath.Join(f.root, "test", "e2e", "untested.yaml"), "untested:\n  - {id: delta.never, reason: never}\n")
	if code, out, errOut := f.run(t, func(o *options) { o.record = true }); code != exitOK {
		t.Fatalf("record: %d\n%s%s", code, out, errOut)
	}
	path := filepath.Join(f.root, recordRelPath)
	rec, err := loadRecord(path)
	if err != nil {
		t.Fatal(err)
	}
	rec.Tests.Skips = []skippedTest{{Test: "TestAlpha/meta", Reason: "the demo is down"}}
	raw, err := encodeRecord(rec)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, string(raw))
	code, out, _ := f.run(t, func(o *options) { o.checkRecord = true })
	if code != exitFindings || !strings.Contains(out, `skip-undeclared: TestAlpha/meta skipped ("the demo is down")`) {
		t.Fatalf("undeclared: %d\n%s", code, out)
	}
	code, out, _ = f.run(t, func(o *options) {
		o.checkRecord = true
		o.skips = []skipDeclaration{{Test: "TestAlpha", Because: "demo", Category: skipCategoryExternalService, Intermittent: true, Reason: "r"}}
	})
	if code != exitOK || !strings.Contains(out, "skip-intermittent: TestAlpha/meta") {
		t.Fatalf("declared: %d\n%s", code, out)
	}
	code, out, _ = f.run(t, func(o *options) { o.checkRecord, o.skips = true, nil })
	if code != exitFindings || !strings.Contains(out, "skip-declaration: skipDeclarations names TestCapabilities_Elicitation, which the suite does not have") {
		t.Fatalf("the real declarations against the testdata suite: %d\n%s", code, out)
	}
}

// A skipped top-level test (a sweep's parent, or a test the static rule
// missed) is listed with the skips, so the gate judges it, without counting
// as a scenario subtest.
func TestUnit_TestsOf_SkippedParent(t *testing.T) {
	l := runLedger()
	l.SkipReason("TestWhole", "no fixture")
	l.TestDone("TestWhole", ledger.StatusSkip, "")
	l.TestDone("TestOther", ledger.StatusPass, "")
	s := testsOf(l)
	found := false
	for _, sk := range s.Skips {
		if sk.Test == "TestWhole" {
			found = sk.Reason == "no fixture"
		}
		if sk.Test == "TestOther" {
			t.Errorf("a passing parent listed as skipped")
		}
	}
	if !found {
		t.Fatalf("skips = %+v", s.Skips)
	}
	rec := &record{}
	rec.Tests = s
	v := &verdict{}
	checkSkips(v, rec, nil, nil)
	if !strings.Contains(strings.Join(v.Findings, "\n"), `skip-undeclared: TestWhole skipped ("no fixture")`) {
		t.Fatalf("findings = %v", v.Findings)
	}
}
