// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func TestSchemaParams_Paths(t *testing.T) {
	var got []string
	for _, p := range toolutil.SchemaParams(nestedSpec().InputSchema) {
		got = append(got, fmt.Sprintf("%s name=%s required=%v nested=%v described=%v", p.Path, p.Name, p.Required, p.Nested(), p.Described()))
	}
	want := []string{
		"config name=config required=true nested=false described=false",
		"config.name name=name required=true nested=true described=false",
		"config.policy name=policy required=false nested=true described=true", // its $defs schema has a description
		"config.policy.maxRetries name=maxRetries required=false nested=true described=false",
		"extra name=extra required=false nested=false described=false",
		"extra[].type name=type required=false nested=true described=false",
		"labels name=labels required=false nested=false described=false",
		"labels{}.value name=value required=false nested=true described=false",
		"mounts name=mounts required=false nested=false described=false",
		"mounts[].type name=type required=false nested=true described=false",
	}
	if !slices.Equal(got, want) {
		t.Errorf("params =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestSchemaParams_RecursionAndOddRefs(t *testing.T) {
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"tree":    map[string]any{"$ref": "#/$defs/Node"},
			"branch":  map[string]any{"$ref": "#/$defs/Node"},
			"list":    map[string]any{"type": "array", "items": map[string]any{"$ref": "#/$defs/Node"}},
			"remote":  map[string]any{"$ref": "https://example.com/schema.json"},
			"missing": map[string]any{"$ref": "#/$defs/Nope"},
			"odd":     "not a schema",
		},
		"$defs": map[string]any{"Node": map[string]any{"type": "object", "properties": map[string]any{
			"name":     map[string]any{"type": "string", "description": "Name of the node."},
			"children": map[string]any{"type": "array", "items": map[string]any{"$ref": "#/$defs/Node"}},
			"parent":   map[string]any{"$ref": "#/$defs/Node"},
		}}},
	}
	var got []string
	for _, p := range toolutil.SchemaParams(schema) {
		got = append(got, p.Path)
	}
	want := []string{
		"branch", "branch.children", "branch.name", "branch.parent",
		"list", "list[].children", "list[].name", "list[].parent",
		"missing", "remote",
		"tree", "tree.children", "tree.name", "tree.parent",
	}
	if !slices.Equal(got, want) {
		t.Errorf("paths = %v, want %v", got, want)
	}
	// One property of a shared $defs schema is listed once, under its
	// first path.
	if undescribed := toolutil.UndescribedParams(schema); !slices.Equal(undescribed, []string{"branch", "branch.children", "branch.parent", "list", "missing", "remote", "tree"}) {
		t.Errorf("undescribed = %v", undescribed)
	}
	if none := toolutil.SchemaParams(nil); len(none) != 0 {
		t.Errorf("a nil schema has params: %v", none)
	}
}
