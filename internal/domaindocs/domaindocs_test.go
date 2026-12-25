// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package domaindocs_test

import (
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/jmrplens/arcane-mcp/v3/internal/domaindocs"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

var catalog = sync.OnceValues(func() (*actioncatalog.Catalog, error) {
	return tools.BuildCatalog(actioncatalog.Options{})
})

func realCatalog(t *testing.T) *actioncatalog.Catalog {
	t.Helper()
	cat, err := catalog()
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

// written is a valid overview of the container domain.
const written = `{
	"overview": {"en": ["Containers, from ` + "`container.list`" + `. See [Projects](/arcane-mcp/reference/tools/project/)."],
	              "es": ["Contenedores, de ` + "`container.list`" + `. Consulta [Proyectos](/arcane-mcp/es/reference/tools/project/)."]},
	"questions": {"en": ["One?", "Two?", "Three?"], "es": ["¿Una?", "¿Dos?", "¿Tres?"]}
}`

// filesWith is every catalog domain open, but the ones given.
func filesWith(cat *actioncatalog.Catalog, files map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for _, d := range cat.Domains() {
		fsys["domains/"+d+".json"] = &fstest.MapFile{Data: []byte(`{"open": true}`)}
	}
	for name, data := range files {
		if data == "" {
			delete(fsys, name)
			continue
		}
		fsys[name] = &fstest.MapFile{Data: []byte(data)}
	}
	return fsys
}

// The committed files hold every domain, and the four worked examples are
// written.
func TestLoadOverviews_Committed(t *testing.T) {
	cat := realCatalog(t)
	overviews, err := domaindocs.Load(domaindocs.Files, cat)
	if err != nil {
		t.Fatal(err)
	}
	if len(overviews) != len(cat.Domains()) {
		t.Fatalf("%d overviews for %d domains", len(overviews), len(cat.Domains()))
	}
	for _, d := range []string{"container", "image", "project", "gitops"} {
		if overviews[d].Open {
			t.Errorf("%s is open", d)
		}
	}
}

// Each rule of a domain's file, with the message that names it.
func TestLoadOverviews_Rules(t *testing.T) {
	cat := realCatalog(t)
	q3en, q3es := `["a?", "b?", "c?"]`, `["a?", "b?", "c?"]`
	tests := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"valid", map[string]string{"domains/container.json": written}, ""},
		{"missing domain", map[string]string{"domains/container.json": ""}, `domains/container.json is missing: write the overview, or {"open": true} for an open item`},
		{"no such domain", map[string]string{"domains/nope.json": `{"open": true}`}, "domains/nope.json: nope is not a domain of the catalog"},
		{"bad JSON", map[string]string{"domains/container.json": `{"open": tru}`}, "domains/container.json: invalid character"},
		{"unknown field", map[string]string{"domains/container.json": `{"open": true, "intro": 1}`}, `unknown field "intro"`},
		{"open with text", map[string]string{"domains/container.json": `{"open": true, "questions": {"en": []}}`}, "an open item holds no overview or questions"},
		{"open with an overview", map[string]string{"domains/container.json": `{"open": true, "overview": {"en": []}}`}, "an open item holds no overview or questions"},
		{"an action named twice", map[string]string{"domains/container.json": "{\"overview\": {\"en\": [\"`container.list` and `container.list`\"], \"es\": [\"`container.list`\"]}, \"questions\": {\"en\": " + q3en + ", \"es\": " + q3es + "}}"}, ""},
		{"empty overview", map[string]string{"domains/container.json": `{"overview": {"en": [], "es": ["x"]}, "questions": {"en": ` + q3en + `, "es": ` + q3es + `}}`}, "overview.en is empty"},
		{"too few questions", map[string]string{"domains/container.json": `{"overview": {"en": ["x"], "es": ["x"]}, "questions": {"en": ["a?", "b?"], "es": ` + q3es + `}}`}, "questions.en has 2 questions, want 3 to 6"},
		{"too many questions", map[string]string{"domains/container.json": `{"overview": {"en": ["x"], "es": ["x"]}, "questions": {"en": ["1","2","3","4","5","6","7"], "es": ` + q3es + `}}`}, "questions.en has 7 questions, want 3 to 6"},
		{"six questions", map[string]string{"domains/container.json": `{"overview": {"en": ["x"], "es": ["x"]}, "questions": {"en": ["1","2","3","4","5","6"], "es": ["1","2","3","4","5","6"]}}`}, ""},
		{"untranslated", map[string]string{"domains/container.json": `{"overview": {"en": ["x", "y"], "es": ["x"]}, "questions": {"en": ` + q3en + `, "es": ` + q3es + `}}`}, "the English and Spanish texts differ in paragraphs or questions"},
		{"untranslated questions", map[string]string{"domains/container.json": `{"overview": {"en": ["x"], "es": ["x"]}, "questions": {"en": ["1","2","3","4"], "es": ` + q3es + `}}`}, "the English and Spanish texts differ in paragraphs or questions"},
		{"blank text", map[string]string{"domains/container.json": `{"overview": {"en": [" "], "es": ["x"]}, "questions": {"en": ` + q3en + `, "es": ` + q3es + `}}`}, "en holds an empty text"},
		{"non-ASCII English", map[string]string{"domains/container.json": `{"overview": {"en": ["caf\u00e9"], "es": ["x"]}, "questions": {"en": ` + q3en + `, "es": ` + q3es + `}}`}, `holds 'é': write printable ASCII`},
		{"non-ASCII first letter", map[string]string{"domains/container.json": `{"overview": {"en": ["\u00e9lan"], "es": ["x"]}, "questions": {"en": ` + q3en + `, "es": ` + q3es + `}}`}, `holds 'é': write printable ASCII`},
		{"control character", map[string]string{"domains/container.json": `{"overview": {"en": ["a\tb"], "es": ["x"]}, "questions": {"en": ` + q3en + `, "es": ` + q3es + `}}`}, `holds '\t'`},
		{"DEL", map[string]string{"domains/container.json": `{"overview": {"en": ["a\u007fb"], "es": ["x"]}, "questions": {"en": ` + q3en + `, "es": ` + q3es + `}}`}, `holds '\x7f'`},
		{"semicolon in English", map[string]string{"domains/container.json": `{"overview": {"en": ["a; b"], "es": ["x"]}, "questions": {"en": ` + q3en + `, "es": ` + q3es + `}}`}, `en text "a; b" holds a semicolon: write a full stop, a colon or a comma (D47)`},
		{"semicolon in a Spanish question", map[string]string{"domains/container.json": `{"overview": {"en": ["x"], "es": ["x"]}, "questions": {"en": ` + q3en + `, "es": ["a?", "b;", "c?"]}}`}, `es text "b;" holds a semicolon`},
		{"tilde is ASCII", map[string]string{"domains/container.json": `{"overview": {"en": ["a~b c"], "es": ["x"]}, "questions": {"en": ` + q3en + `, "es": ` + q3es + `}}`}, ""},
		{"no such action", map[string]string{"domains/container.json": "{\"overview\": {\"en\": [\"`container.fly`\"], \"es\": [\"`container.fly`\"]}, \"questions\": {\"en\": " + q3en + ", \"es\": " + q3es + "}}"}, "en names container.fly, which is not an action"},
		{"second action missing", map[string]string{"domains/container.json": "{\"overview\": {\"en\": [\"`container.list` then `container.fly`\"], \"es\": [\"`container.list` y `container.fly`\"]}, \"questions\": {\"en\": " + q3en + ", \"es\": " + q3es + "}}"}, "en names container.fly, which is not an action"},
		{"different second actions", map[string]string{"domains/container.json": "{\"overview\": {\"en\": [\"`container.list` then `container.get`\"], \"es\": [\"`container.list` y `container.kill`\"]}, \"questions\": {\"en\": " + q3en + ", \"es\": " + q3es + "}}"}, "the English text names [container.get container.list] and the Spanish [container.kill container.list]"},
		{"second link of the other language", map[string]string{"domains/container.json": `{"overview": {"en": ["[A](/arcane-mcp/faq/) [B](/arcane-mcp/es/faq/)"], "es": ["[A](/arcane-mcp/es/faq/)"]}, "questions": {"en": ` + q3en + `, "es": ` + q3es + `}}`}, "en links /arcane-mcp/es/faq/, a page of the other language"},
		{"different actions", map[string]string{"domains/container.json": "{\"overview\": {\"en\": [\"`container.list`\"], \"es\": [\"`container.get`\"]}, \"questions\": {\"en\": " + q3en + ", \"es\": " + q3es + "}}"}, "the English text names [container.list] and the Spanish [container.get]"},
		{"Spanish link in English", map[string]string{"domains/container.json": `{"overview": {"en": ["[P](/arcane-mcp/es/faq/)"], "es": ["[P](/arcane-mcp/es/faq/)"]}, "questions": {"en": ` + q3en + `, "es": ` + q3es + `}}`}, "en links /arcane-mcp/es/faq/, a page of the other language"},
		{"English link in Spanish", map[string]string{"domains/container.json": `{"overview": {"en": ["[P](/arcane-mcp/faq/)"], "es": ["[P](/arcane-mcp/faq/)"]}, "questions": {"en": ` + q3en + `, "es": ` + q3es + `}}`}, "es links /arcane-mcp/faq/, a page of the other language"},
		{"link to no domain", map[string]string{"domains/container.json": `{"overview": {"en": ["[P](/arcane-mcp/reference/tools/nope/)"], "es": ["[P](/arcane-mcp/es/reference/tools/nope/)"]}, "questions": {"en": ` + q3en + `, "es": ` + q3es + `}}`}, "en links the reference page of nope, which is not a domain"},
		{"link to the index", map[string]string{"domains/container.json": `{"overview": {"en": ["[P](/arcane-mcp/reference/tools/#x)"], "es": ["[P](/arcane-mcp/es/reference/tools/)"]}, "questions": {"en": ` + q3en + `, "es": ` + q3es + `}}`}, ""},
		{"another language", map[string]string{"domains/container.json": `{"overview": {"en": ["x"], "es": ["x"], "fr": ["x"]}, "questions": {"en": ` + q3en + `, "es": ` + q3es + `, "de": []}}`}, "overview.fr is not a language of the site"},
		{"another language of questions", map[string]string{"domains/container.json": `{"overview": {"en": ["x"], "es": ["x"]}, "questions": {"en": ` + q3en + `, "es": ` + q3es + `, "de": []}}`}, "questions.de is not a language of the site"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := domaindocs.Load(filesWith(cat, tt.files), cat)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

// A domain's file that cannot be read is named in the error.
func TestLoadOverviews_Unreadable(t *testing.T) {
	cat := realCatalog(t)
	fsys := filesWith(cat, map[string]string{"domains/container.json": ""})
	fsys["domains/container.json/inner"] = &fstest.MapFile{Data: []byte("{}")} // a directory where the file should be
	_, err := domaindocs.Load(fsys, cat)
	if err == nil || !strings.Contains(err.Error(), "read domains/container.json: ") {
		t.Fatalf("err = %v", err)
	}
}

// Open lists the open domains, sorted.
func TestOpen(t *testing.T) {
	cat := realCatalog(t)
	overviews, err := domaindocs.Load(filesWith(cat, map[string]string{"domains/container.json": written}), cat)
	if err != nil {
		t.Fatal(err)
	}
	got := domaindocs.Open(overviews)
	if len(got) != len(cat.Domains())-1 || got[0] > got[1] || strings.Contains(strings.Join(got, ","), "container") {
		t.Errorf("Open = %v", got)
	}
}
