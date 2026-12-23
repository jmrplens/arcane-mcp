// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tools_test

import (
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
)

// TestSetSinceForTests_MovesOnlyTheNamedActions: a release given to one
// action reaches that action's spec, every other action keeps the release
// it had, an ID the catalog lacks changes nothing, and a nil map restores
// the generated releases.
func TestSetSinceForTests_MovesOnlyTheNamedActions(t *testing.T) {
	before := sinceByID(t)
	var moved string
	for id := range before {
		if moved == "" || id < moved {
			moved = id
		}
	}
	const release = "v99.1.2"
	tools.SetSinceForTests(map[string]string{moved: release, "no_such.action": "v99.0.0"})
	t.Cleanup(func() { tools.SetSinceForTests(nil) })

	after := sinceByID(t)
	if len(after) != len(before) {
		t.Fatalf("%d actions after, %d before: an unknown ID added or removed one", len(after), len(before))
	}
	for id, got := range after {
		want := before[id]
		if id == moved {
			want = release
		}
		if got != want {
			t.Errorf("%s: Since %q, want %q", id, got, want)
		}
	}

	tools.SetSinceForTests(nil)
	if got := sinceByID(t)[moved]; got != before[moved] {
		t.Errorf("after the reset %s has Since %q, want %q", moved, got, before[moved])
	}
}

func sinceByID(t *testing.T) map[string]string {
	t.Helper()
	specs, err := tools.AllSpecs()
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]string, len(specs))
	for _, s := range specs {
		out[s.ID] = s.Since
	}
	return out
}
