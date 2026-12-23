// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"fmt"
	"strings"
)

// Parameter paths (D59) name an input property at any depth, so a
// hand-written note can describe a nested field and the discovery audit can
// list one:
//
//	name                    a top-level property
//	config.restartPolicy    a property of the object "config"
//	mounts[].type           a property of each item of the array "mounts"
//	labels{}.value          a property of each value of the map "labels"
//	                        (an object whose additionalProperties is a schema)
//
// A step through a "$ref" ("#/$defs/Name") is invisible in the path: the
// path names properties as a caller writes them in the arguments. The
// separators ".", "[]" and "{}" never occur in a property name of the
// catalog (a test holds every catalog schema to that), so a path reads one
// way only.

// SchemaParam is one named property of an input schema, top-level or
// nested.
type SchemaParam struct {
	// Path is the property's path (see above).
	Path string
	// Name is the property's own name, the path's last segment.
	Name string
	// Prop is the property's schema as written in its parent, where a
	// description and examples go. It may be a "$ref".
	Prop map[string]any
	// Target is Prop with its "$ref" followed: the schema the value must
	// satisfy. Prop when it holds no "$ref".
	Target map[string]any
	// Required reports whether the parent object requires the property.
	Required bool
}

// Nested reports whether the parameter is not a top-level property.
func (p SchemaParam) Nested() bool {
	return strings.ContainsAny(p.Path, ".[{")
}

// Described reports whether the parameter has a description: its own, or
// the one of the schema its "$ref" names.
func (p SchemaParam) Described() bool {
	return p.Description() != ""
}

// Description is the parameter's description: its own, or the one of the
// schema its "$ref" names, or "".
func (p SchemaParam) Description() string {
	for _, n := range []map[string]any{p.Prop, p.Target} {
		if d, _ := n["description"].(string); strings.TrimSpace(d) != "" {
			return d
		}
	}
	return ""
}

// SchemaParams lists every named property of schema, top-level and
// nested, depth first in name order. A property inside a "$defs" schema
// that several paths reach is listed once per path (its Prop is the same
// map each time). A "$ref" already being followed is not followed again,
// so a recursive schema ends.
func SchemaParams(schema map[string]any) []SchemaParam {
	var out []SchemaParam
	walkObject(schema, schema, "", map[string]bool{}, &out)
	return out
}

// walkObject lists the properties of the object schema node (after its
// "$ref"), under prefix, and descends into each.
func walkObject(root, node map[string]any, prefix string, onStack map[string]bool, out *[]SchemaParam) {
	props, _ := node["properties"].(map[string]any)
	required := map[string]bool{}
	for _, r := range RequiredParams(node) {
		required[r] = true
	}
	for _, name := range SortedKeys(props) {
		prop, ok := props[name].(map[string]any)
		if !ok {
			continue
		}
		target, ref := followRef(root, prop)
		p := SchemaParam{Path: prefix + name, Name: name, Prop: prop, Target: target, Required: required[name]}
		*out = append(*out, p)
		if ref != "" {
			if onStack[ref] {
				continue
			}
			onStack[ref] = true
		}
		walkValue(root, target, p.Path, onStack, out)
		if ref != "" {
			delete(onStack, ref)
		}
	}
}

// walkValue descends into the schema of a value at path: its properties,
// its items ("[]") or its map values ("{}").
func walkValue(root, node map[string]any, path string, onStack map[string]bool, out *[]SchemaParam) {
	walkObject(root, node, path+".", onStack, out)
	for _, step := range []struct{ key, sep string }{{"items", "[]"}, {"additionalProperties", "{}"}} {
		child, ok := node[step.key].(map[string]any)
		if !ok {
			continue
		}
		target, ref := followRef(root, child)
		if ref != "" {
			if onStack[ref] {
				continue
			}
			onStack[ref] = true
		}
		walkValue(root, target, path+step.sep, onStack, out)
		if ref != "" {
			delete(onStack, ref)
		}
	}
}

// followRef returns the schema a node's "$ref" names in root's "$defs",
// and the ref, or the node itself and "" when it holds no reference this
// walker follows.
func followRef(root, node map[string]any) (target map[string]any, ref string) {
	ref, _ = node["$ref"].(string)
	name, ok := strings.CutPrefix(ref, "#/$defs/")
	if !ok {
		return node, ""
	}
	defs, _ := root["$defs"].(map[string]any)
	target, found := defs[name].(map[string]any)
	if !found {
		return node, ""
	}
	return target, ref
}

// UndescribedParams lists the paths of schema's parameters without a
// description. A property that several paths reach (inside a shared
// "$defs" schema) is listed once, under the first of its paths in
// SchemaParams' order: one note on any of them describes it.
func UndescribedParams(schema map[string]any) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range SchemaParams(schema) {
		key := fmt.Sprintf("%p", p.Prop)
		if seen[key] {
			continue
		}
		seen[key] = true
		if !p.Described() {
			out = append(out, p.Path)
		}
	}
	return out
}
