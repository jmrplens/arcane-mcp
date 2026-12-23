// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package openapi_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
)

func TestASCIIProse(t *testing.T) {
	tests := []struct{ in, want string }{
		{"plain", "plain"},
		{"List OIDC group \u2192 role mappings", "List OIDC group -> role mappings"},
		{"token \u2014 store it", "token - store it"},
		{"a\u2013b \u2190 c\u2026 \u2018x\u2019 \u201cy\u201d 2\u00d73\u00a0\u2022", "a-b <- c... 'x' \"y\" 2x3 *"},
		{"caf\u00e9", "caf\u00e9"},
		// Nothing but typographic characters, no ASCII byte at all.
		{"\u2014\u2026", "-..."},
		{"", ""},
	}
	for _, tt := range tests {
		if got := openapi.ASCIIProse(tt.in); got != tt.want {
			t.Errorf("ASCIIProse(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestNoSemicolons(t *testing.T) {
	tests := []struct {
		name, in string
		values   []string
		want     string
	}{
		{"no semicolon", "plain, text.", nil, "plain, text."},
		{"lowercase starts a sentence", "Recovery codes; shown only once", nil, "Recovery codes. Shown only once"},
		{"hyphenated word", "Upload one chunk; re-sending is idempotent", nil, "Upload one chunk. Re-sending is idempotent"},
		{"uppercase kept", "New secret value; Podman replaces it", nil, "New secret value. Podman replaces it"},
		{"quote kept", "'global' for org perms; 'env' for env perms", nil, "'global' for org perms. 'env' for env perms"},
		{"after a closed parenthesis", "roles (Admin/Viewer); built-ins are fixed", nil, "roles (Admin/Viewer). Built-ins are fixed"},
		{"inside parentheses", "loops (loader mode; animated icon only)", nil, "loops (loader mode, animated icon only)"},
		{"enum value keeps its spelling", "Layout of the editor; auto keeps detection", []string{"auto", "tree"}, "Layout of the editor, auto keeps detection"},
		{"non-value word", "Layout of the editor; tree view", []string{"auto"}, "Layout of the editor. Tree view"},
		{"identifier keeps its spelling", "Large file; downloadUrl serves it", nil, "Large file, downloadUrl serves it"},
		{"snake case identifier", "Mapped; env_var wins", nil, "Mapped, env_var wins"},
		{"no space after", "a;b", nil, "a,b"},
		{"at the end", "trailing; ", nil, "trailing. "},
		{"newline after", "one;\ntwo", nil, "one.\nTwo"},
		{"several", "a; b; (c; d); e", nil, "a. B. (c, d). E"},
		{"unbalanced close", "x) y; z", nil, "x) y. Z"},
		{"a sentence that starts with a", "first; and second", nil, "first. And second"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := openapi.NoSemicolons(tt.in, tt.values...); got != tt.want {
				t.Errorf("NoSemicolons(%q, %q) = %q, want %q", tt.in, tt.values, got, tt.want)
			}
		})
	}
}

// Parse spells the prose of the document in ASCII (summaries, descriptions
// and titles of operations, parameters, bodies, responses and components),
// rewrites its semicolons, and keeps every value as it is, byte for byte.
func TestParse_FoldsProseKeepsValues(t *testing.T) {
	doc := `{
	  "paths": {"/things/{id}": {"post": {
	    "operationId": "make-thing", "summary": "Make a thing \u2192 now; soon", "description": "Long \u2014 text; more",
	    "parameters": [
	      {"name": "id", "in": "path", "required": true, "description": "The id \u2014 any; really", "schema": {"type": "string"}},
	      {"name": "kind", "in": "query", "description": "Kind; fast is quick", "schema": {"type": "string", "enum": ["fast", "a;b"], "default": "a;b", "description": "Kind; fast is quick"}}
	    ],
	    "requestBody": {"required": true, "content": {"application/json": {"schema": {"$ref": "#/components/schemas/Thing"}}}},
	    "responses": {"200": {"content": {"application/json": {"schema": {"type": "object", "properties": {"token": {"type": "string", "description": "Token \u2014 keep it; once"}}}}}}}
	  }}},
	  "components": {"schemas": {"Thing": {"type": "object", "title": "A thing \u2026", "properties": {
	    "mode": {"type": "string", "description": "Mode \u2192 how", "enum": ["a\u2192b"], "default": "a\u2192b", "pattern": "^\u2192$"},
	    "layout": {"type": "string", "description": "Layout; auto keeps it; tree (or flat; any) shows all", "enum": ["auto", "x; y"], "const": "c; d", "default": "e; f", "examples": ["g; h"], "example": "i; j", "pattern": "^k;l$"},
	    "description": {"type": "string", "description": "Its description \u2014 a field"}
	  }}}}
	}`
	spec, err := openapi.Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	op, ok := spec.Operation("make-thing")
	if !ok {
		t.Fatal("operation missing")
	}
	if op.Summary != "Make a thing -> now. Soon" || op.Description != "Long - text. More" {
		t.Errorf("summary %q, description %q", op.Summary, op.Description)
	}
	in := marshal(t, op.InputSchema())
	out := marshal(t, op.OutputSchema())
	thing, _ := spec.Component("Thing")
	comp := marshal(t, thing)
	all := strings.ReplaceAll(string(in)+string(out)+string(comp), `\u003e`, ">")
	for _, want := range []string{
		"The id - any. Really", "Kind, fast is quick", "Mode -> how", "Its description - a field", "Token - keep it. Once", "A thing ...",
		"Layout, auto keeps it. Tree (or flat, any) shows all",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("schemas lack %q:\n%s", want, all)
		}
	}
	if got := strings.Count(string(comp), `a\u2192b`) + strings.Count(string(comp), "a\u2192b"); got != 2 {
		t.Errorf("enum and default changed (%d left): %s", got, comp)
	}
	if !strings.Contains(string(comp), "^\u2192$") && !strings.Contains(string(comp), `^\u2192$`) {
		t.Errorf("pattern changed: %s", comp)
	}
	for _, want := range []string{`["auto","x; y"]`, `"const":"c; d"`, `"default":"e; f"`, `["g; h"]`, `"example":"i; j"`, `"pattern":"^k;l$"`} {
		if !strings.Contains(string(comp), want) {
			t.Errorf("value %s changed: %s", want, comp)
		}
	}
	for _, want := range []string{`["fast","a;b"]`, `"default":"a;b"`} {
		if !strings.Contains(string(in), want) {
			t.Errorf("parameter value %s changed: %s", want, in)
		}
	}
}

// marshal is json.Marshal that fails the test on an error.
func marshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
