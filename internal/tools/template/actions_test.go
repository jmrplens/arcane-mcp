// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package template_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/template"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// spec returns the template action id from the domain's own declarations.
func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range template.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// d47 reports the first rune of s outside D47 text (printable ASCII, no
// semicolon), or -1.
func d47(s string) rune {
	for _, r := range s {
		if r < 0x20 || r > 0x7e || r == ';' {
			return r
		}
	}
	return -1
}

// TestDestructive_TemplateActions holds the classification read at Arcane
// v3.2.1 (backend/internal/template/service.go): update replaces the
// compose or env text only when it is sent (UpdateTemplate merges the
// submitted fields), a download overwrites an earlier local copy of the
// same remote template (resolveDownloadTarget), and the deletes and the
// default save remove or overwrite what Arcane keeps no copy of. Creating
// a template or a registry, and changing a registry (its old values stay
// readable in template.registry_list), destroy nothing.
func TestDestructive_TemplateActions(t *testing.T) {
	id := map[string]any{"id": "bd6d6cb5-2c2b-4746-b580-2f6ad579bbfb"}
	cases := []struct {
		id   string
		args map[string]any
		want bool
	}{
		{template.ActionUpdate, map[string]any{"id": "x", "content": "services: {}\n"}, true},
		{template.ActionUpdate, map[string]any{"id": "x", "envContent": ""}, true},
		{template.ActionUpdate, map[string]any{"id": "x", "envContent": nil}, true},
		{template.ActionUpdate, map[string]any{"id": "x", "name": "n", "description": "d"}, false},
		{template.ActionUpdate, map[string]any{"id": "x"}, false},
		{template.ActionDownload, map[string]any{"id": "remote:r:uptime-kuma"}, true},
		{template.ActionDelete, id, true},
		{template.ActionDefaultSave, map[string]any{"composeContent": "", "envContent": ""}, true},
		{template.ActionRegistryDelete, id, true},
		{template.ActionCreate, map[string]any{"name": "n", "content": "c"}, false},
		{template.ActionRegistryCreate, map[string]any{"url": "https://templates.example.com/r.json"}, false},
		{template.ActionRegistryUpdate, map[string]any{"id": "x", "url": "https://templates.example.com/r.json", "enabled": false}, false},
		{template.ActionGet, id, false},
		{template.ActionContent, id, false},
		{template.ActionList, map[string]any{}, false},
		{template.ActionListAll, map[string]any{}, false},
		{template.ActionDefaultGet, map[string]any{}, false},
		{template.ActionRegistryList, map[string]any{}, false},
		{template.ActionRegistryFetch, map[string]any{"url": "https://templates.example.com/r.json"}, false},
	}
	for _, c := range cases {
		if got := spec(t, c.id).DestructiveFor(c.args); got != c.want {
			t.Errorf("%s %v destructive = %v, want %v", c.id, c.args, got, c.want)
		}
	}
	if !spec(t, template.ActionUpdate).ConditionallyDestructive() {
		t.Errorf("%s should be destructive only for some calls", template.ActionUpdate)
	}
	for _, id := range []string{template.ActionDownload, template.ActionDelete, template.ActionDefaultSave, template.ActionRegistryDelete} {
		if spec(t, id).ConditionallyDestructive() {
			t.Errorf("%s should be destructive on every call", id)
		}
	}
	for _, id := range []string{template.ActionUpdate, template.ActionDownload} {
		if s := spec(t, id); !s.Mutating {
			t.Errorf("%s should stay mutating", id)
		}
	}
}

// TestConfirmNotes: each destructive action says what it loses for good,
// and the read and create actions carry no note.
func TestConfirmNotes(t *testing.T) {
	cases := []struct {
		id   string
		args map[string]any
		want []string
	}{
		{template.ActionUpdate, map[string]any{"id": "x", "content": "c"}, []string{"keeps no earlier version", "files in its folder", "template.content first"}},
		{template.ActionDownload, map[string]any{"id": "remote:r:s"}, []string{"downloaded before", "keeps its id", "edits made to it with template.update are lost"}},
		{template.ActionDelete, map[string]any{"id": "x"}, []string{"every user of this manager", "loses its folder", "keeps no copy"}},
		{template.ActionDefaultSave, map[string]any{"composeContent": "", "envContent": ""}, []string{"every new project starts from", "every user of this manager", "no copy of the old text"}},
		{template.ActionRegistryDelete, map[string]any{"id": "x"}, []string{"remote templates leave the template lists", "template.download stay"}},
	}
	for _, c := range cases {
		note := spec(t, c.id).ConfirmNoteFor(c.args)
		for _, w := range c.want {
			if !strings.Contains(note, w) {
				t.Errorf("%s note lacks %q: %q", c.id, w, note)
			}
		}
	}
	if note := spec(t, template.ActionUpdate).ConfirmNoteFor(map[string]any{"id": "x", "name": "n"}); note != "" {
		t.Errorf("a rename shows a confirm note: %q", note)
	}
	for _, id := range []string{template.ActionCreate, template.ActionGet, template.ActionContent, template.ActionList, template.ActionListAll, template.ActionDefaultGet, template.ActionRegistryCreate, template.ActionRegistryUpdate, template.ActionRegistryList, template.ActionRegistryFetch} {
		if s := spec(t, id); s.ConfirmNote != nil {
			t.Errorf("%s has a confirm note: %q", id, s.ConfirmNote.Text)
		}
	}
}

// TestUsage_ArcaneV321 holds the usage notes to what Arcane v3.2.1 does
// (backend/internal/template/handler.go and service.go, types/base.go
// SubmittedFields, pkg/pagination, kit cache), checked live on the
// estate, and away from what v2.17.3 said: whole-record updates, a
// registry url that an empty string erases, and every create field to be
// sent.
func TestUsage_ArcaneV321(t *testing.T) {
	cases := []struct {
		id   string
		want []string
		not  []string
	}{
		{template.ActionList, []string{"name (the default, also for an unknown field)", "-1 for every template", "grandTotalItems counts every template", "after 5 minutes", "empties it"}, nil},
		{template.ActionListAll, []string{"skipped silently", "lastFetchError", "once a minute", "after 5 minutes"}, nil},
		{template.ActionGet, []string{"reloads every registry before it answers 404", "fails with that registry error instead", "400 for a refused address", "documentationUrl"}, nil},
		{template.ActionContent, []string{"a failed env fetch leaves envContent empty", "empty when the compose text does not parse", "isFolderTemplate", "fails with that registry error instead"}, nil},
		{template.ActionCreate, []string{"Only name is needed: left out or blank, the call is refused and nothing is saved", "may be left out"}, []string{"must be sent too", "500"}},
		{template.ActionUpdate, []string{"Changes only the fields sent", "keep their value when left out", "needs confirm=true", "must be left out or sent unchanged", "fails with 400"}, []string{"as a whole", "send all four"}},
		{template.ActionDelete, []string{"cannot be deleted (404)", "deletes its folder", "leaves that folder alone", "unknown id returns 404"}, nil},
		{template.ActionDefaultGet, []string{".swarm-stack.env.template", "reads as an empty string", "built-in default"}, nil},
		{template.ActionDefaultSave, []string{"every user of this manager", "Both are required", "Swarm stack defaults are not changed"}, nil},
		{template.ActionRegistryList, []string{"kept in memory", "a successful load clears it", "registry create, update or delete"}, nil},
		{template.ActionRegistryCreate, []string{"url is required", "enabled left out is true since Arcane v3.3.0", "a name and at least one template", "fails with 400, anything else with 500", "any URL is saved"}, []string{"must be sent"}},
		{template.ActionRegistryUpdate, []string{"Changes only the fields sent", "url cannot be emptied", "saved empty", "every lastFetchError", "only when the url changed and name or description is empty", "saved unchecked"}, []string{"send all four", "erases the stored URL", "A changed url whose fetch fails then fails"}},
		{template.ActionRegistryDelete, []string{"disappear from template.list_all at once", "local copies made with template.download are kept"}, nil},
		{template.ActionRegistryFetch, []string{"Failed to fetch registry", "Invalid JSON response", "more than 4 MiB", "32 MiB"}, nil},
		{template.ActionDownload, []string{"compose.yaml", ".env.example", "-2, -3", "Imported from <folder>/compose.yaml", "overwrites the same local copy", "every call needs confirm=true", "Template is already local", "templates:create"}, []string{"a new id"}},
	}
	for _, c := range cases {
		s := spec(t, c.id)
		for _, w := range c.want {
			if !strings.Contains(s.Usage, w) {
				t.Errorf("%s usage lacks %q: %s", c.id, w, s.Usage)
			}
		}
		for _, n := range c.not {
			if strings.Contains(s.Usage, n) {
				t.Errorf("%s usage still says %q", c.id, n)
			}
		}
	}
}

// TestParamNotes_ArcaneV321 holds the parameter notes v3.2.1 needs: fields
// left out keep their value on update, url and name needed although the
// schema marks every body field optional, and enabled when left out (true
// since Arcane v3.3.0, #5279, false before).
func TestParamNotes_ArcaneV321(t *testing.T) {
	cases := []struct {
		id, param string
		want      []string
		not       []string
	}{
		{template.ActionCreate, "name", []string{"needed by Arcane although the schema marks it optional"}, nil},
		{template.ActionCreate, "content", []string{"x-arcane block becomes metadata.iconUrl", "Left out"}, nil},
		{template.ActionCreate, "envContent", []string{"Left out or empty, no env content is stored"}, nil},
		{template.ActionUpdate, "name", []string{"Left out, the name stays", "must be left out or equal the current name"}, nil},
		{template.ActionUpdate, "description", []string{"Left out, the description stays"}, nil},
		{template.ActionUpdate, "content", []string{"Left out, the compose text stays", "needs confirm=true"}, nil},
		{template.ActionUpdate, "envContent", []string{"left out it stays", "needs confirm=true"}, []string{"removes the stored env content"}},
		{template.ActionRegistryCreate, "url", []string{"Required although the schema marks it optional", "without user info"}, nil},
		{template.ActionRegistryCreate, "enabled", []string{"Left out it is true since Arcane v3.3.0"}, nil},
		{template.ActionRegistryUpdate, "url", []string{"Left out, the url stays", "an empty string fails with 400"}, []string{"erases the stored URL"}},
		{template.ActionRegistryUpdate, "name", []string{"Left out, the name stays", "stays empty otherwise"}, nil},
		{template.ActionRegistryUpdate, "enabled", []string{"Left out, it stays as it is"}, nil},
		{template.ActionList, "sort", []string{"An unknown field sorts by name"}, nil},
	}
	for _, c := range cases {
		note := spec(t, c.id).ParamNotes[c.param].Description
		for _, w := range c.want {
			if !strings.Contains(note, w) {
				t.Errorf("%s %s note lacks %q: %s", c.id, c.param, w, note)
			}
		}
		for _, n := range c.not {
			if strings.Contains(note, n) {
				t.Errorf("%s %s note still says %q", c.id, c.param, n)
			}
		}
	}
}

// TestServedText_D47: every text the overlay writes is printable ASCII
// without a semicolon.
func TestServedText_D47(t *testing.T) {
	for _, s := range template.Specs() {
		texts := []string{s.Usage, s.NoNextSteps}
		texts = append(texts, s.NextSteps...)
		for _, n := range s.ParamNotes {
			texts = append(texts, n.Description)
		}
		if s.ConfirmNote != nil {
			texts = append(texts, s.ConfirmNote.Text)
		}
		for _, text := range texts {
			if r := d47(text); r >= 0 {
				t.Errorf("%s has %q outside D47 text in %q", s.ID, r, text)
			}
		}
	}
}
