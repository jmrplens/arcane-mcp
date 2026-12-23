// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// notShown ends a refusal whose value is hidden.
const notShown = " (not shown: it may be a credential)"

// hideRefusedValue is the validator's message without the value it refused,
// when that value may be or hold a credential or a file's contents, and ""
// when the message can be shown as it is. The validator prints the whole
// value (type: VALUE has type "string", want "object"), so a credential
// sent with the wrong JSON type would come back in clear.
//
// The message opens with one "validating <schema path>: " per level. What
// decides is the argument those paths start from, by what its schema can
// hold (mayHoldSecret) and by what the call put in it (holdsSecret), never
// by the JSON type that arrived: an object sent as a JSON string is text to
// the validator, and its keys name nothing there.
//
// What replaces the value is the schema's own help: the type, the bound or
// the accepted values, and the property names an object accepts.
func hideRefusedValue(msg string, schema, args map[string]any) string {
	var where, argument string
	rest := msg
	for strings.HasPrefix(rest, "validating ") {
		where, rest, _ = strings.Cut(strings.TrimPrefix(rest, "validating "), ": ")
		if name, under := strings.CutPrefix(where, "/properties/"); under && argument == "" {
			argument, _, _ = strings.Cut(name, "/")
		}
	}
	if argument == "" {
		return "" // about the call's own argument names, not a value
	}
	props, _ := schema["properties"].(map[string]any)
	if !mayHoldSecret(schema, argument, props[argument], map[string]bool{}) && !holdsSecret(args[argument]) {
		return ""
	}
	keyword, detail, _ := strings.Cut(rest, ": ")
	node := schemaAt(schema, where)
	switch keyword {
	case "required":
		return msg // names from the schema, no value
	case "type":
		// The last " has type " is the validator's own: the value comes
		// before it.
		if i := strings.LastIndex(detail, " has type "); i >= 0 {
			return where + ": type: the value" + detail[i:] + notShown
		}
	case "enum":
		return where + ": enum: the value is none of " + JSONText(node[keyword], "") + notShown
	case "minLength", "maxLength", "pattern", "minimum", "maximum", "minItems", "maxItems":
		return where + ": the value does not fit " + keyword + " " + JSONText(node[keyword], "") + notShown
	}
	if strings.HasPrefix(rest, "unexpected additional properties ") {
		// The names are the caller's: one may be a value put in the wrong
		// place.
		accepted, _ := node["properties"].(map[string]any)
		return fmt.Sprintf("%s: unexpected additional properties%s, it accepts %s", where, notShown, strings.Join(SortedKeys(accepted), ", "))
	}
	return where + ": the value does not fit the schema" + notShown
}

// mayHoldSecret reports whether a value of the schema node, under name, can
// be or hold a credential or a file's contents: by a name or a writeOnly
// mark at any depth, references followed, or because the schema does not
// say what the value holds (an object open to any key, such as labels,
// driver options or settings, or a node without a type). seen holds the
// references already followed.
func mayHoldSecret(root map[string]any, name string, node any, seen map[string]bool) bool {
	sub, ok := node.(map[string]any)
	if !ok || secretName(name) || contentName(name) || webhookURLName(name) || sub["writeOnly"] == true {
		return true
	}
	if ref, isRef := sub["$ref"].(string); isRef {
		if seen[ref] {
			return false // judged where it was first met
		}
		seen[ref] = true
		return mayHoldSecret(root, "", schemaAt(root, strings.TrimPrefix(ref, "#")), seen)
	}
	types := typeNames(sub["type"])
	if len(types) == 0 ||
		slices.Contains(types, "object") && sub["additionalProperties"] != false ||
		slices.Contains(types, "array") && mayHoldSecret(root, "", sub["items"], seen) {
		return true
	}
	props, _ := sub["properties"].(map[string]any)
	for k, p := range props {
		if mayHoldSecret(root, k, p, seen) {
			return true
		}
	}
	return false
}

// typeNames are the types a schema's type keyword names, one or a list.
func typeNames(t any) []string {
	switch t := t.(type) {
	case string:
		return []string{t}
	case []any:
		out := make([]string, 0, len(t))
		for _, v := range t {
			if s, ok := v.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// schemaAt is the schema at a path of root as the validator writes it
// ("/$defs/Credential/properties/token"), or nil when there is none.
func schemaAt(root map[string]any, path string) map[string]any {
	node := root
	for part := range strings.SplitSeq(strings.TrimPrefix(path, "/"), "/") {
		node, _ = node[part].(map[string]any)
	}
	return node
}

// holdsSecret reports whether v holds, at any depth, a value under a
// credential-like or content name, in JSON sent as text too, or a URL with a
// login.
func holdsSecret(v any) bool {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if secretName(k) || contentName(k) || webhookURLName(k) || holdsSecret(val) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(t, holdsSecret)
	case string:
		if hideURLLogins(t) != t {
			return true
		}
		var inner any
		return json.Unmarshal([]byte(t), &inner) == nil && holdsSecret(inner)
	}
	return false
}
