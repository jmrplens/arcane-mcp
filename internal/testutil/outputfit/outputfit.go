// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package outputfit lets a domain's tests hold a handler's value to the
// output schema the catalog declares for its action (internal/tools
// output_schemas.go, D59), and to the dispatch schema of the meta tools
// and arcane_execute_action.
package outputfit

import (
	"maps"
	"slices"
	"sync"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

var (
	once    sync.Once
	schemas map[string]map[string]any
	errLoad error
)

// Check fails tb when value, the structured value of action id, does not fit
// the action's output schema or the dispatch schema, or has a top-level
// member the action's schema does not declare: the schemas Check is used
// for describe every member their code builds, so a misspelled or missing
// property shows here, which the open schemas alone would let through.
func Check(tb testing.TB, id string, value map[string]any) {
	tb.Helper()
	schema := fit(tb, id, value)
	props, _ := schema["properties"].(map[string]any)
	for _, k := range slices.Sorted(maps.Keys(value)) {
		if _, declared := props[k]; !declared {
			tb.Errorf("%s: member %s of %v is not in its output schema", id, k, value)
		}
	}
}

// CheckTypes is Check without the declared-members rule, for a value that
// carries a member on purpose that Arcane never sends (a robustness
// fixture).
func CheckTypes(tb testing.TB, id string, value map[string]any) {
	tb.Helper()
	fit(tb, id, value)
}

// fit fails tb when value does not fit the action's output schema or the
// dispatch schema, and returns the action's schema.
func fit(tb testing.TB, id string, value map[string]any) map[string]any {
	tb.Helper()
	once.Do(func() {
		var specs []toolutil.ActionSpec
		specs, errLoad = tools.AllSpecs()
		schemas = make(map[string]map[string]any, len(specs))
		for _, s := range specs {
			schemas[s.ID] = s.OutputSchema
		}
	})
	if errLoad != nil {
		tb.Fatal(errLoad)
	}
	schema := schemas[id]
	if schema == nil {
		tb.Fatalf("%s declares no output schema", id)
	}
	if v := openapi.Check(schema, value); len(v) > 0 {
		tb.Errorf("%s: %v does not fit its output schema: %v", id, value, v)
	}
	if v := openapi.Check(toolutil.DispatchOutputSchema(), value); len(v) > 0 {
		tb.Errorf("%s: %v does not fit the dispatch schema: %v", id, value, v)
	}
	return schema
}
