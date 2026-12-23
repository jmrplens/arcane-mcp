// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func TestFillerProblem(t *testing.T) {
	for _, tt := range []struct {
		name, description, want string
		known                   toolutil.HelpCatalog
	}{
		{"search", "Search query", "is 12 characters", known},
		{"search", "Text in names, tags.", "", known}, // exactly 20 characters
		{"search", "Text in names, tag.", "is 19 characters", known},
		{"search", "The search parameter value.", "only restates the name", known},
		{"containerId", "Identifier of the container to act on.", "does not name the action that produces the ID", known},
		{"containerId", "ID of the container, from `x.nope`.", "does not name the action that produces the ID", known},
		{"containerId", "ID of the container, from `x.nope` or `x.list`.", "", known},
		{"containerId", "ID of the container, from `x.nope`.", "", toolutil.HelpCatalog{}},
		{"search", "Text matched against the names of the items.", "", known},
		{"limit", "Number of items per page; any Unicode \u00e9 is fine here.", "", known},
	} {
		if got := toolutil.FillerProblem(tt.name, tt.description, tt.known); got != tt.want {
			t.Errorf("FillerProblem(%s, %q) = %q, want %q", tt.name, tt.description, got, tt.want)
		}
	}
}
