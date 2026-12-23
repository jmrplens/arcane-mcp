// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package sincefixture_test

import (
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/sincefixture"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
)

// Apply moves exactly its actions to Newer, from the floor; every other
// action keeps its generated release.
func TestApply_MovesOnlyItsActions(t *testing.T) {
	before := since(t)
	for _, id := range sincefixture.Actions {
		if before[id] != "" {
			t.Fatalf("%s is no longer at the floor (Since %q): pick another fixture action", id, before[id])
		}
	}
	sincefixture.Apply()
	t.Cleanup(func() { tools.SetSinceForTests(nil) })
	after := since(t)
	for id, release := range after {
		want := before[id]
		for _, moved := range sincefixture.Actions {
			if id == moved {
				want = sincefixture.Newer
			}
		}
		if release != want {
			t.Errorf("%s: Since %q, want %q", id, release, want)
		}
	}
}

func since(t *testing.T) map[string]string {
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
