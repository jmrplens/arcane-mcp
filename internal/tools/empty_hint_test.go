// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tools_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
)

// The main list actions say what can leave them empty, instead of the
// generic "No items.", and each text starts with the "No <things> match."
// sentence a model reads first.
func TestListActions_DeclareEmptyText(t *testing.T) {
	specs, err := tools.AllSpecs()
	if err != nil {
		t.Fatalf("AllSpecs: %v", err)
	}
	want := map[string]string{
		"container.list":   "No containers match.",
		"image.list":       "No images match.",
		"project.list":     "No projects match.",
		"volume.list":      "No volumes match.",
		"network.list":     "No networks match.",
		"environment.list": "No environments match.",
	}
	for i := range specs {
		prefix, ok := want[specs[i].ID]
		if !ok {
			continue
		}
		delete(want, specs[i].ID)
		if got := specs[i].Rendering.Empty; !strings.HasPrefix(got, prefix) {
			t.Errorf("%s: Rendering.Empty = %q, want it to start with %q", specs[i].ID, got, prefix)
		}
	}
	for id := range want {
		t.Errorf("%s is not declared", id)
	}
}
