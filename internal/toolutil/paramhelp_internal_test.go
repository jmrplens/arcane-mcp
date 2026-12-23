// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"reflect"
	"slices"
	"testing"
)

// defsRoot has a chain a -> b -> c, a cycle d <-> e, a definition nothing
// refers to and a reference to a definition it does not have.
func defsRoot() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"plain":   map[string]any{"type": "string"},
			"chained": map[string]any{"$ref": "#/$defs/a"},
			"cyclic":  map[string]any{"type": "array", "items": map[string]any{"$ref": "#/$defs/d"}},
			"missing": map[string]any{"$ref": "#/$defs/nowhere"},
			"remote":  map[string]any{"$ref": "https://example.com/s.json"},
			"named":   map[string]any{"type": "object", "properties": map[string]any{"$ref": map[string]any{"type": "string"}}},
			// Data shaped like a reference is not one.
			"literal": map[string]any{"type": "string", "const": "#/$defs/unused"},
			// A reference outside the document is not followed, even to a
			// definition that happens to carry its text as a name.
			"relative": map[string]any{"$ref": "other.json"},
		},
		"$defs": map[string]any{
			"a":          map[string]any{"type": "object", "properties": map[string]any{"b": map[string]any{"$ref": "#/$defs/b"}}},
			"b":          map[string]any{"anyOf": []any{map[string]any{"$ref": "#/$defs/c"}, map[string]any{"type": "null"}}},
			"c":          map[string]any{"type": "string"},
			"d":          map[string]any{"type": "object", "properties": map[string]any{"e": map[string]any{"$ref": "#/$defs/e"}}},
			"e":          map[string]any{"type": "object", "properties": map[string]any{"d": map[string]any{"$ref": "#/$defs/d"}}},
			"unused":     map[string]any{"type": "integer"},
			"other.json": map[string]any{"type": "integer"},
		},
	}
}

func defNames(m map[string]any) []string {
	names := SortedKeys(m)
	slices.Sort(names)
	return names
}

func TestReachableDefs(t *testing.T) {
	root := defsRoot()
	props, _ := root["properties"].(map[string]any)
	for _, tc := range []struct {
		prop string
		want []string
	}{
		{"plain", []string{}},
		{"chained", []string{"a", "b", "c"}},
		{"cyclic", []string{"d", "e"}},
		{"missing", []string{}},
		{"remote", []string{}},
		{"named", []string{}},
		{"literal", []string{}},
		{"relative", []string{}},
	} {
		node, _ := props[tc.prop].(map[string]any)
		got := reachableDefs(root, node)
		if names := defNames(got); !slices.Equal(names, tc.want) {
			t.Errorf("%s: reaches %v, want %v", tc.prop, names, tc.want)
		}
		defs, _ := root["$defs"].(map[string]any)
		for name, def := range got {
			if !reflect.DeepEqual(def, defs[name]) {
				t.Errorf("%s: %s is not root's definition", tc.prop, name)
			}
		}
	}
	// The root itself reaches what its properties reach, never through its
	// own $defs: an unused definition is left out.
	if names := defNames(reachableDefs(root, root)); !slices.Equal(names, []string{"a", "b", "c", "d", "e"}) {
		t.Errorf("root reaches %v", names)
	}
	// A root without $defs reaches nothing.
	if got := reachableDefs(map[string]any{}, map[string]any{"$ref": "#/$defs/a"}); len(got) != 0 {
		t.Errorf("no $defs: %v", got)
	}
}

func TestValidateAgainst_ResolvesThroughReachableDefs(t *testing.T) {
	root := defsRoot()
	props, _ := root["properties"].(map[string]any)
	chained, _ := props["chained"].(map[string]any)
	if err := validateAgainst(root, chained, map[string]any{"b": "text"}); err != nil {
		t.Fatalf("a valid value through a -> b -> c: %v", err)
	}
	if err := validateAgainst(root, chained, map[string]any{"b": 3.0}); err == nil {
		t.Fatal("a number where c wants a string was accepted")
	}
	missing, _ := props["missing"].(map[string]any)
	if err := validateAgainst(root, missing, "x"); err == nil {
		t.Fatal("a reference to a definition root does not have resolved")
	}
	if err := validateAgainst(root, root, map[string]any{"chained": map[string]any{"b": nil}, "cyclic": []any{map[string]any{}}}); err == nil {
		// "missing" is not in the value, but its reference cannot resolve:
		// the whole root is refused as before.
		t.Fatal("the root with an unresolvable reference resolved")
	}
}

func TestValidateAgainst_CachesByContent(t *testing.T) {
	node := map[string]any{"type": "string", "minLength": 3.0, "description": "cache test " + t.Name()}
	root := map[string]any{"type": "object"}
	first := validateAgainst(root, node, "ab")
	if first == nil {
		t.Fatal("a two-character string passed minLength 3")
	}
	key, err := validationKey(copyJSON(node), "ab")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { validationCache.Delete(key) }) // the test stores a wrong outcome below
	cached, ok := validationCache.Load(key)
	if !ok {
		t.Fatal("the outcome was not cached")
	}
	if outcome, _ := cached.(validationOutcome); outcome.err == nil || outcome.err.Error() != first.Error() {
		t.Fatalf("cached %+v, returned %v", cached, first)
	}
	// A cached outcome is what is returned: replace it and ask again.
	validationCache.Store(key, validationOutcome{})
	if err = validateAgainst(root, node, "ab"); err != nil {
		t.Fatalf("the cached outcome was not used: %v", err)
	}
	// Another value or another schema is another key.
	if err = validateAgainst(root, node, "a"); err == nil {
		t.Fatal("a one-character string passed minLength 3")
	}
	other := copyJSON(node)
	other["minLength"] = 1.0
	if err = validateAgainst(root, other, "ab"); err != nil {
		t.Fatalf("minLength 1: %v", err)
	}
	// A value JSON cannot encode is validated, never cached.
	if _, err = validationKey(node, func() {}); err == nil {
		t.Fatal("a function encoded")
	}
	if err = validateAgainst(root, node, func() {}); err == nil {
		t.Fatal("a function validated as a string")
	}
}
