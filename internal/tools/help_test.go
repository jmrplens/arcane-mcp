// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tools_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Hand-written help (D59): every example call is one the action accepts,
// and every example and next step can be served (D47).

// exampleProblems reports an example the action's input schema refuses.
func exampleProblems(s *toolutil.ActionSpec) []string {
	if s.Example == nil {
		return nil
	}
	if err := s.ValidateArgs(s.Example); err != nil {
		return []string{fmt.Sprintf("%s: Example does not satisfy the input schema: %v", s.ID, err)}
	}
	return nil
}

// servedHelpProblems reports an example or a next step a gateway may
// refuse: anything but printable ASCII, or a ';' (D47).
func servedHelpProblems(s *toolutil.ActionSpec) []string {
	texts := append([]string(nil), s.NextSteps...)
	if s.Example != nil {
		raw, err := json.Marshal(s.Example)
		if err != nil {
			return []string{fmt.Sprintf("%s: Example does not encode: %v", s.ID, err)}
		}
		texts = append(texts, string(raw))
	}
	var out []string
	for _, t := range texts {
		for _, r := range t {
			if r < 0x20 || r >= 0x7f {
				out = append(out, fmt.Sprintf("%s: %q holds %q, served help is printable ASCII (D47)", s.ID, t, r))
				break
			}
		}
		if strings.ContainsRune(t, ';') {
			out = append(out, fmt.Sprintf("%s: %q holds ';' (D47)", s.ID, t))
		}
	}
	return out
}

// runOnRe matches two sentences with no space between them: a lower case
// word or a closing parenthesis, a period and a capital letter.
var runOnRe = regexp.MustCompile(`(?:(?:^|[\s(])([a-z]+)|\))\.[A-Z]\S*`)

// fieldRoots are the first names of the Docker field paths the help cites
// (spec.Name, version.Index), which read like two sentences run together.
var fieldRoots = []string{"endpoint", "spec", "version"}

// runOnProblems reports two sentences run together in the help of an
// action, the confirm note a person reads before approving a call included.
func runOnProblems(s *toolutil.ActionSpec) []string {
	texts := map[string]string{"Usage": s.Usage, "NextSteps": strings.Join(s.NextSteps, " ")}
	if s.ConfirmNote != nil {
		texts["ConfirmNote"] = s.ConfirmNote.Text
	}
	for param, note := range s.ParamNotes {
		texts["ParamNotes "+param] = note.Description
	}
	var out []string
	for _, where := range slices.Sorted(maps.Keys(texts)) {
		for _, m := range runOnRe.FindAllStringSubmatch(texts[where], -1) {
			if !slices.Contains(fieldRoots, m[1]) {
				out = append(out, fmt.Sprintf("%s: %s lacks the space between two sentences at %q", s.ID, where, strings.TrimSpace(m[0])))
			}
		}
	}
	return out
}

// TestHelp_AccountPasswordExamplesAgree: every example that gives the
// password of the account jdoe gives the same one, and auth.change_password
// changes it to another.
func TestHelp_AccountPasswordExamplesAgree(t *testing.T) {
	specs, err := tools.AllSpecs()
	if err != nil {
		t.Fatal(err)
	}
	examples := map[string]map[string]any{}
	for i := range specs {
		examples[specs[i].ID] = specs[i].Example
	}
	current := examples["auth.login"]["password"]
	if current == nil {
		t.Fatal("the example of auth.login has no password")
	}
	for _, p := range []struct{ id, param string }{
		{"auth.change_password", "currentPassword"}, {"passkey.step_up_password", "password"}, {"user.create", "password"},
	} {
		if got := examples[p.id][p.param]; got != current {
			t.Errorf("%s has %s %v, auth.login has %v", p.id, p.param, got, current)
		}
	}
	if next := examples["auth.change_password"]["newPassword"]; next == nil || next == current {
		t.Errorf("auth.change_password changes %v to %v", current, next)
	}
}

// TestFind_EveryExampleSatisfiesItsInputSchema holds every example call to
// its action's input schema, as gitlab-mcp-server's test of the same name.
func TestFind_EveryExampleSatisfiesItsInputSchema(t *testing.T) {
	specs, err := tools.AllSpecs()
	if err != nil {
		t.Fatal(err)
	}
	for i := range specs {
		for _, p := range append(exampleProblems(&specs[i]), servedHelpProblems(&specs[i])...) {
			t.Error(p)
		}
	}
}

func TestHelp_SentencesAreSpaced(t *testing.T) {
	specs, err := tools.AllSpecs()
	if err != nil {
		t.Fatal(err)
	}
	for i := range specs {
		for _, p := range runOnProblems(&specs[i]) {
			t.Error(p)
		}
	}
}

func TestRunOnProblems_Fire(t *testing.T) {
	const bad, good = "It stops.It starts.", "It stops (project.lifecycle) at version.Index or Spec.Name. It starts."
	tests := []struct {
		name string
		spec toolutil.ActionSpec
		want []string
	}{
		{"spaced", toolutil.ActionSpec{
			ID: "x.y", Usage: good, NextSteps: []string{good}, ConfirmNote: &toolutil.ConfirmNote{Text: good},
			ParamNotes: map[string]toolutil.ParamNote{"id": {Description: good}},
		}, nil},
		{"usage", toolutil.ActionSpec{ID: "x.y", Usage: bad}, []string{`x.y: Usage lacks the space between two sentences at "stops.It"`}},
		{"after a field path", toolutil.ActionSpec{ID: "x.y", Usage: good + " " + bad}, []string{`at "stops.It"`}},
		{"after a parenthesis", toolutil.ActionSpec{ID: "x.y", Usage: "It stops (all).It starts."}, []string{`at ").It"`}},
		{"next step", toolutil.ActionSpec{ID: "x.y", NextSteps: []string{good, bad}}, []string{"NextSteps lacks"}},
		{"confirm note", toolutil.ActionSpec{ID: "x.y", ConfirmNote: &toolutil.ConfirmNote{Text: bad}}, []string{"ConfirmNote lacks"}},
		{"parameter note", toolutil.ActionSpec{ID: "x.y", ParamNotes: map[string]toolutil.ParamNote{"id": {Description: bad}}}, []string{"ParamNotes id lacks"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expectProblems(t, runOnProblems(&tt.spec), tt.want...)
		})
	}
}

func TestHelpProblems_Fire(t *testing.T) {
	spec := func() *toolutil.ActionSpec {
		return &toolutil.ActionSpec{
			ID: "x.y", InputSchema: map[string]any{
				"type": "object", "additionalProperties": false, "required": []any{"id"},
				"properties": map[string]any{"id": map[string]any{"type": "string"}, "n": map[string]any{"type": "integer"}},
			},
		}
	}
	tests := []struct {
		name   string
		mutate func(*toolutil.ActionSpec)
		want   []string
	}{
		{"no example", func(*toolutil.ActionSpec) {}, nil},
		{"valid example", func(s *toolutil.ActionSpec) { s.Example = map[string]any{"id": "a", "n": 2} }, nil},
		{"missing required", func(s *toolutil.ActionSpec) { s.Example = map[string]any{"n": 2} }, []string{"x.y: Example does not satisfy the input schema"}},
		{"unknown parameter", func(s *toolutil.ActionSpec) { s.Example = map[string]any{"id": "a", "m": 1} }, []string{"Example does not satisfy"}},
		{"wrong type", func(s *toolutil.ActionSpec) { s.Example = map[string]any{"id": "a", "n": "two"} }, []string{"Example does not satisfy"}},
		{"semicolon in a next step", func(s *toolutil.ActionSpec) { s.NextSteps = []string{"a; b"} }, []string{`"a; b" holds ';'`}},
		{"non-ASCII in an example", func(s *toolutil.ActionSpec) { s.Example = map[string]any{"id": "caf\u00e9"} }, []string{"served help is printable ASCII"}},
		{"unencodable example", func(s *toolutil.ActionSpec) { s.Example = map[string]any{"id": func() {}} }, []string{"Example does not encode"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := spec()
			tt.mutate(s)
			var got []string
			if tt.name != "unencodable example" {
				got = exampleProblems(s)
			}
			got = append(got, servedHelpProblems(s)...)
			expectProblems(t, got, tt.want...)
		})
	}
}

// TestApplyParamHelp_EverySpec reports the notes of every action that
// cannot be applied, together.
func TestApplyParamHelp_EverySpec(t *testing.T) {
	good := toolutil.ActionSpec{ID: "x.a", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"q": map[string]any{}}}}
	bad := good
	bad.ID = "x.b"
	bad.ParamNotes = map[string]toolutil.ParamNote{"nope": {Description: "d"}}
	if err := tools.ApplyParamHelp([]toolutil.ActionSpec{good}, map[string]string{"q": "Text the results must hold."}); err != nil {
		t.Fatal(err)
	}
	err := tools.ApplyParamHelp([]toolutil.ActionSpec{good, bad, bad}, nil)
	if err == nil || strings.Count(err.Error(), `x.b: ParamNotes describes "nope"`) != 2 {
		t.Fatalf("err = %v", err)
	}
}

// TestAllSpecs_OrderAndEnvironmentDescription returns the actions in ID
// order, every sub-resource's environmentId described as the server's
// configured environment.
func TestAllSpecs_OrderAndEnvironmentDescription(t *testing.T) {
	specs, err := tools.AllSpecs()
	if err != nil {
		t.Fatal(err)
	}
	envDesc := func(id string) string {
		for i := range specs {
			if specs[i].ID == id {
				p, _ := toolutil.SchemaProperties(specs[i].InputSchema)["environmentId"].(map[string]any)
				d, _ := p["description"].(string)
				return d
			}
		}
		t.Fatalf("no %s", id)
		return ""
	}
	for i := 1; i < len(specs); i++ {
		if specs[i-1].ID >= specs[i].ID {
			t.Fatalf("not in ID order at %d: %s then %s", i, specs[i-1].ID, specs[i].ID)
		}
	}
	if d := envDesc("container.list"); !strings.Contains(d, "defaults to the server's configured environment") {
		t.Errorf("container.list environmentId = %q", d)
	}
	if d := envDesc("environment.tunnel_restart"); !strings.Contains(d, "defaults to the server's configured environment") {
		t.Errorf("environment.tunnel_restart environmentId = %q", d)
	}
}

// TestCatalog_PropertyNamesFitPaths holds every property name of the
// catalog's input schemas, at every depth, free of the separators of a
// parameter path (".", "[]", "{}"), so a path names one property only.
func TestCatalog_PropertyNamesFitPaths(t *testing.T) {
	specs, err := tools.AllSpecs()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for i := range specs {
		for _, p := range toolutil.SchemaParams(specs[i].InputSchema) {
			n++
			if strings.ContainsAny(p.Name, ".[]{}") || p.Name == "" {
				t.Errorf("%s: property %q cannot be named by a path", specs[i].ID, p.Name)
			}
		}
	}
	if n < 2000 {
		t.Errorf("only %d parameters walked: the walker misses nested ones", n)
	}
}

// The user parameters' common defaults (D59):
// userId takes the common text wherever Arcane's "User ID" stands and no
// note says more (the role notes do), timeFormat and locale take it on
// auth.profile_update (Arcane gives none) and quote it in the user notes,
// whose example replaces Arcane's en-US (not a web UI code).
func TestCatalog_UserCommonDefaults(t *testing.T) {
	specs, err := tools.AllSpecs()
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]*toolutil.ActionSpec{}
	for i := range specs {
		byID[specs[i].ID] = &specs[i]
	}
	prop := func(id, name string) map[string]any {
		s, ok := byID[id]
		if !ok {
			t.Fatalf("no %s", id)
		}
		p, _ := toolutil.SchemaProperties(s.InputSchema)[name].(map[string]any)
		return p
	}
	common := toolutil.CommonParamDescriptions
	// Arcane v3.2.1 applies every field present in the body, null included
	// (SubmittedFields, types/base.go:139-149, user/handler.go:156-189):
	// only a field left out keeps its value.
	keeps := " Left out, the current one stays."
	for _, c := range []struct{ id, name, want string }{
		{"user.get", "userId", common["userId"]},
		{"user.update", "userId", common["userId"]},
		{"user.delete", "userId", common["userId"]},
		{"user.avatar", "userId", common["userId"]},
		{"auth.profile_update", "timeFormat", common["timeFormat"]},
		{"auth.profile_update", "locale", common["locale"]},
		{"user.create", "timeFormat", common["timeFormat"]},
		{"user.create", "locale", common["locale"]},
		{"user.update", "timeFormat", common["timeFormat"] + keeps},
		{"user.update", "locale", common["locale"] + keeps},
	} {
		if d := prop(c.id, c.name)["description"]; d != c.want {
			t.Errorf("%s %s = %q, want %q", c.id, c.name, d, c.want)
		}
	}
	for _, id := range []string{"role.user_assignments_get", "role.user_assignments_set"} {
		if d, _ := prop(id, "userId")["description"].(string); d == common["userId"] || !strings.Contains(d, "`user.list`") {
			t.Errorf("%s userId = %q, want the role note", id, d)
		}
	}
	for _, id := range []string{"user.create", "user.update", "auth.profile_update"} {
		if ex := fmt.Sprint(prop(id, "locale")["examples"]); ex != "[de]" {
			t.Errorf("%s locale examples = %s, want [de]", id, ex)
		}
	}
}

// registry.create's example is a generic registry: Arcane v3 requires no
// field of it, so the aws* fields are left out (no EmptyInExample since
// v3.0.1, which made them optional).
func TestCatalog_RegistryCreateExample(t *testing.T) {
	specs, err := tools.AllSpecs()
	if err != nil {
		t.Fatal(err)
	}
	for i := range specs {
		s := &specs[i]
		if s.ID != "registry.create" {
			continue
		}
		for _, k := range toolutil.SortedKeys(s.ParamNotes) {
			if s.ParamNotes[k].EmptyInExample != "" {
				t.Errorf("EmptyInExample on %s", k)
			}
		}
		if s.Example["registryType"] != "generic" || s.Example["token"] == "" || s.Example["awsRegion"] != nil {
			t.Errorf("example = %v", s.Example)
		}
		return
	}
	t.Fatal("no registry.create")
}
