// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"maps"
	"strings"
	"testing"
)

// declsWith returns one declaration per path, all of one release.
func declsWith(since string, paths ...string) []decl {
	decls := make([]decl, 0, len(paths))
	for _, p := range paths {
		decls = append(decls, decl{Domain: "x", Action: "get", ID: "x.get", Path: p, Since: since})
	}
	return decls
}

// A value gets a constant from its third declaration on, however often it
// comes after that, and an action without a Since counts for no release.
func TestNewSharedLiterals_NamesWhatRepeats(t *testing.T) {
	const object, list = "/groups/{id}", "/groups"
	tests := []struct {
		name  string
		decls []decl
		want  sharedLiterals
	}{
		{"nothing", nil, sharedLiterals{}},
		{"twice", declsWith("v3.2.0", object, object), sharedLiterals{}},
		{"path three times", declsWith("", object, object, object, list), sharedLiterals{object: "pathGroupsId"}},
		{"path and release more often", declsWith("v3.2.0", object, object, object, object), sharedLiterals{object: "pathGroupsId", "v3.2.0": "sinceV320"}},
		{"release alone", declsWith("v3.2.0", object, list, "/groups/{id}/members"), sharedLiterals{"v3.2.0": "sinceV320"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := newSharedLiterals(tt.decls)
			if err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(got, tt.want) {
				t.Errorf("shared = %v, want %v", got, tt.want)
			}
		})
	}
}

// Two paths whose names would be the same stop the generator, which would
// otherwise write one constant twice.
func TestNewSharedLiterals_SameName_ReturnsError(t *testing.T) {
	decls := declsWith("", "/a/b", "/a/b", "/a/b", "/a-b", "/a-b", "/a-b")
	_, err := newSharedLiterals(decls)
	if err == nil || err.Error() != `"/a/b" and "/a-b" both make the constant pathAB` {
		t.Fatalf("err = %v", err)
	}
	if _, err = renderDomain("x", "x", decls); err == nil || !strings.Contains(err.Error(), "name the shared values: ") {
		t.Fatalf("renderDomain err = %v", err)
	}
}

// The generated file declares each shared value once, in the order of the
// values, and its declarations use the constant. Any other value stays as it
// is, and a domain where nothing repeats has no block.
func TestRenderDomain_SharedLiterals(t *testing.T) {
	src, err := renderDomain("x", "x", append(declsWith("v3.2.0", "/b/{id}", "/b/{id}", "/b/{id}", "/a", "/a", "/a"), declsWith("v3.3.0", "/c")...))
	if err != nil {
		t.Fatal(err)
	}
	got := string(src)
	block := "// Values that several actions share.\nconst (\n\tpathA     = \"/a\"\n\tpathBId   = \"/b/{id}\"\n\tsinceV320 = \"v3.2.0\"\n)\n\n"
	if !strings.Contains(got, block) {
		t.Errorf("no block\n%s\nin\n%s", block, got)
	}
	for want, n := range map[string]int{
		"Path: pathA,": 3, "Path: pathBId,": 3, `Path: "/c",`: 1,
		"sinceV320,": 6, `"v3.3.0",`: 1, `"v3.2.0"`: 1,
	} {
		if c := strings.Count(got, want); c != n {
			t.Errorf("%s stands %d times, want %d", want, c, n)
		}
	}
	var b bytes.Buffer
	sharedLiterals{}.write(&b)
	if b.Len() != 0 {
		t.Errorf("a domain without shared values writes %q", b.String())
	}
}
