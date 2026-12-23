// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

// The counts are the corpus's own, read from its cases and keys, and the
// destructive marks follow the kinds: no read, write or decline step asks
// for confirmation, and every destructive case has at least one step that
// does.
func TestBreadth_CountsAndDestructiveMarks(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := newBreadth(cat)
	if err != nil {
		t.Fatal(err)
	}
	keys := modelcorpus.Keys()
	want := map[modelcorpus.Kind]kindCount{}
	steps := 0
	for _, s := range modelcorpus.Stimuli() {
		k := want[s.Kind]
		k.cases++
		k.steps += len(keys[s.ID].Steps)
		want[s.Kind] = k
		steps += len(keys[s.ID].Steps)
	}
	if b.cases != len(modelcorpus.Stimuli()) || b.steps != steps {
		t.Errorf("cases, steps = %d, %d, want %d, %d", b.cases, b.steps, len(modelcorpus.Stimuli()), steps)
	}
	for kind, w := range want {
		got := b.byKind[kind]
		if got.cases != w.cases || got.steps != w.steps {
			t.Errorf("%s: cases, steps = %d, %d, want %d, %d", kind, got.cases, got.steps, w.cases, w.steps)
		}
	}
	for _, kind := range []modelcorpus.Kind{modelcorpus.KindRead, modelcorpus.KindWrite, modelcorpus.KindDecline} {
		if n := b.byKind[kind].destructive; n != 0 {
			t.Errorf("%s: %d destructive steps, want none", kind, n)
		}
	}
	marked := checkRowMarks(t, b.rows)
	total := 0
	for _, k := range b.byKind {
		total += k.destructive
	}
	if total != marked || b.byKind[modelcorpus.KindDestructive].destructive < want[modelcorpus.KindDestructive].cases {
		t.Errorf("destructive steps = %d by kind, %d marked, want them equal and at least one per destructive case (%d)",
			total, marked, want[modelcorpus.KindDestructive].cases)
	}
}

// checkRowMarks holds that every row has one mark per step and that every
// destructive case has a marked step; it returns how many steps are marked.
func checkRowMarks(t *testing.T, rows []caseRow) int {
	t.Helper()
	marked := 0
	for _, r := range rows {
		if len(r.destructive) != len(r.key.Steps) {
			t.Errorf("%s: %d marks for %d steps", r.stimulus.ID, len(r.destructive), len(r.key.Steps))
		}
		hit := false
		for _, d := range r.destructive {
			if d {
				hit = true
				marked++
			}
		}
		if r.stimulus.Kind == modelcorpus.KindDestructive && !hit {
			t.Errorf("%s: a destructive case with no destructive step", r.stimulus.ID)
		}
	}
	return marked
}

// A step renders its action, its arguments in parentheses only when it has
// some, and the destructive mark only when the step's own mark is set.
func TestCaseRow_KeyText(t *testing.T) {
	row := caseRow{
		key: modelcorpus.Key{Steps: []modelcorpus.Step{
			{Action: "network.list"},
			{Action: "network.delete", Args: []modelcorpus.Arg{{Name: "id", Required: true}, {Name: "force"}}},
		}},
		destructive: []bool{false, true},
	}
	got := row.keyText()
	if !strings.Contains(got, "`network.list`") || strings.Contains(got, "`network.list` (") || strings.Contains(got, "()") {
		t.Errorf("a step without arguments: %q", got)
	}
	if !strings.Contains(got, "`network.delete` (id, force?) **destructive**") || strings.Count(got, "**destructive**") != 1 {
		t.Errorf("the destructive step: %q", got)
	}
}
