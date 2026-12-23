// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"errors"
	"iter"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// capSuite writes a suite whose capabilities_test.go holds src, beside
// another file holding other, and returns its directory.
func capSuite(t *testing.T, src, other string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string]string{capabilityFile: src, "other_test.go": other} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("package suite\n\n"+body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// testCaps is a small set of capabilities, one or two of each kind.
var testCaps = capabilityInfo{
	prompts:     []string{"diagnose", "cleanup"},
	resources:   []string{"arcane://tools", "arcane://version"},
	templates:   []string{"arcane://tools/{id}"},
	completions: []string{"prompt diagnose: containerId"},
}

// TestJudgeCapabilities: a capability is named only by a string literal
// equal to it, interpreted or raw, inside one of capabilities_test.go's
// tables (capabilityTables); a literal elsewhere in that file, in another
// file of the suite, in the value of another name of a table's
// declaration, in a comment, a literal that only contains it, another
// kind of literal, or a table without a value does not name it. Each
// unnamed one is a finding of its kind, and the note counts them.
func TestJudgeCapabilities(t *testing.T) {
	dir := capSuite(t,
		"// cleanup is only in a comment\n"+
			"var capPrompts = []string{\"diagnose\", \"cleanup x\"}\n"+
			"const capManifest = `arcane://tools`\n"+
			"var capCompletions = []string{\"prompt diagnose: containerId\"}\n"+
			"var capTemplates, other = []string{}, \"arcane://tools/{id}\"\n"+
			"var notATable = \"arcane://version\"\n"+
			"var capGuides []string\n"+
			"var capResources = []any{1}\n"+
			"func f() { _ = \"cleanup\" }\n"+
			"var n = 'c'\n"+
			"var cleanup = 1\n",
		"var capPrompts2 = []string{\"cleanup\"}\nvar capResources = []string{\"arcane://version\"}\n")
	r := &staticResult{}
	if err := judgeCapabilities(r, dir, testCaps); err != nil {
		t.Fatal(err)
	}
	want := []string{
		`capability-unnamed: prompt "cleanup" is served but no table of test/e2e/suite/capabilities_test.go names it: add it to its table there and exercise it`,
		`capability-unnamed: resource "arcane://version" is served but no table of test/e2e/suite/capabilities_test.go names it: add it to its table there and exercise it`,
		`capability-unnamed: resource template "arcane://tools/{id}" is served but no table of test/e2e/suite/capabilities_test.go names it: add it to its table there and exercise it`,
	}
	if !slices.Equal(r.Findings, want) {
		t.Errorf("findings:\n%s\nwant:\n%s", strings.Join(r.Findings, "\n"), strings.Join(want, "\n"))
	}
	if !slices.Equal(r.Notes, []string{"capabilities: 3/6 named (2 prompts, 2 resources, 1 resource templates, 1 completion targets)"}) {
		t.Errorf("notes = %q", r.Notes)
	}
	if err := judgeCapabilities(&staticResult{}, filepath.Join(dir, "none"), testCaps); err == nil || !strings.Contains(err.Error(), "read suite") {
		t.Errorf("a missing suite: %v", err)
	}
}

// TestSuiteLiterals records where each literal of a table is written, once
// per occurrence, and nothing of the other declarations.
func TestSuiteLiterals(t *testing.T) {
	files, err := parseDir(capSuite(t, "var capGuides = \"x\"\n\nvar capResources = []string{\"x\", `y`}\n\ntype z struct{}\n\nvar other = \"w\"\n", "var capGuides2 = \"v\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	got := suiteLiterals(files)
	if !slices.Equal(got["x"], []string{"capabilities_test.go:3", "capabilities_test.go:5"}) || !slices.Equal(got["y"], []string{"capabilities_test.go:5"}) || len(got) != 2 {
		t.Errorf("literals = %v", got)
	}
}

// TestLoadCapabilities lists the real server's capabilities: the seven
// prompts, the guides and the manifest among the resources, the data and
// manifest templates, and the completion targets of both kinds.
func TestLoadCapabilities(t *testing.T) {
	c, err := loadCapabilities()
	if err != nil {
		t.Fatal(err)
	}
	if len(c.prompts) != 7 || !slices.Contains(c.prompts, "rollback_service") {
		t.Errorf("prompts = %v", c.prompts)
	}
	for _, want := range []string{"arcane://tools", "arcane://guides/deploy-compose-project", "arcane://environments", "arcane://version"} {
		if !slices.Contains(c.resources, want) {
			t.Errorf("resources %v lack %s", c.resources, want)
		}
	}
	for _, want := range []string{"arcane://tools/{id}", "arcane://environment/{environmentId}/container/{containerId}"} {
		if !slices.Contains(c.templates, want) {
			t.Errorf("templates %v lack %s", c.templates, want)
		}
	}
	for _, want := range []string{"prompt security_report: severity", "resource arcane://environment/{environmentId}/projects: environmentId"} {
		if !slices.Contains(c.completions, want) {
			t.Errorf("completion targets %v lack %s", c.completions, want)
		}
	}
}

// TestStatic_Capabilities runs -static over a suite: with the test
// catalog alone no capability is judged; with capabilities set, an unnamed
// one fails the run and is printed; the real suite names every capability
// of the real server.
func TestStatic_Capabilities(t *testing.T) {
	for _, tt := range []struct {
		name string
		caps *capabilityInfo
		code int
		want string
	}{
		{"test catalog, no capabilities", nil, exitOK, ""},
		{"an unnamed prompt", &capabilityInfo{prompts: []string{"never-named"}}, exitFindings, `capability-unnamed: prompt "never-named"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			o := options{root: ".", suite: "testdata/suite", untestedPath: "testdata/untested.yaml", static: true, catalog: testdataCatalog("gamma.unused"), capabilities: tt.caps, env: []environmentSkip{}}
			var out bytes.Buffer
			code, err := o.execute(&out)
			if err != nil {
				t.Fatal(err)
			}
			if tt.want != "" && (code != tt.code || !strings.Contains(out.String(), tt.want)) {
				t.Errorf("exit %d, want %d:\n%s", code, tt.code, out.String())
			}
			if tt.want == "" && strings.Contains(out.String(), "capabilities:") {
				t.Errorf("capabilities judged with a test catalog:\n%s", out.String())
			}
		})
	}
	var out bytes.Buffer
	code, err := options{root: "../..", suite: suiteDir, untestedPath: "test/e2e/untested.yaml", static: true}.execute(&out)
	m := regexp.MustCompile(`note: capabilities: (\d+)/(\d+) named`).FindStringSubmatch(out.String())
	if err != nil || code != exitOK || m == nil || m[1] != m[2] {
		t.Errorf("the real suite: exit %d, %v:\n%s", code, err, out.String())
	}
}

// TestCapabilitiesOf_NothingToComplete: a catalog whose actions feed no
// prompt serves no prompt and completes nothing, but still the manifest.
func TestCapabilitiesOf_NothingToComplete(t *testing.T) {
	cat, err := actioncatalog.Build([]toolutil.ActionSpec{{
		ID: "probe.get", Domain: "probe", Action: "get", OperationID: "op-probe-get",
		Title: "Get probe", Description: "A synthetic action.", InputSchema: map[string]any{"type": "object"},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			return &toolutil.Result{}, nil
		},
	}}, actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c, err := capabilitiesOf(cat)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.prompts) != 0 || len(c.completions) != 0 || !slices.Contains(c.resources, "arcane://tools") || !slices.Contains(c.templates, "arcane://tools/{id}") {
		t.Errorf("capabilities = %+v", c)
	}
}

// TestCollect stops at a listing's error.
func TestCollect(t *testing.T) {
	boom := errors.New("boom")
	seq := iter.Seq2[string, error](func(yield func(string, error) bool) {
		if yield("a", nil) {
			yield("", boom)
		}
	})
	if got, err := collect(seq, strings.ToUpper); !errors.Is(err, boom) || got != nil {
		t.Errorf("collect = %v, %v", got, err)
	}
	ok := iter.Seq2[string, error](func(yield func(string, error) bool) { yield("a", nil) })
	if got, err := collect(ok, strings.ToUpper); err != nil || !slices.Equal(got, []string{"A"}) {
		t.Errorf("collect = %v, %v", got, err)
	}
}
