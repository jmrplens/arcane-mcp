// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package domaindocs holds what the catalog cannot say about a domain:
// what it is for and what a reader would ask of it, hand-written in English
// and Spanish, one file per domain under domains/. cmd/gen_tool_reference
// renders it at the top of each domain's reference page and cmd/gen_llms
// quotes the English overview in llms-medium.txt.
package domaindocs

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

// Files holds one file per domain, as gitlab-mcp-server's domains.json
// holds one entry per group:
//
//	{
//	  "overview":  {"en": ["paragraph", ...], "es": ["párrafo", ...]},
//	  "questions": {"en": ["question", ...], "es": ["pregunta", ...]}
//	}
//
// A domain whose overview is not written yet has a file that says so,
// {"open": true}: an open item (Open lists them) that a later change fills.
// One file per domain lets the domains be written in parallel branches
// without conflicts. The build fails on a catalog domain without a file, a
// file for no domain, and on a written overview that breaks the rules
// below (overviewProblems).
//
//go:embed domains/*.json
var Files embed.FS

// BasePath is the documentation site's base, which every link into the
// site starts with.
const BasePath = "/arcane-mcp"

// Overview is one domain's hand-written overview and sample questions, by
// language ("en", "es").
type Overview struct {
	Open      bool                `json:"open,omitempty"`
	Overview  map[string][]string `json:"overview,omitempty"`
	Questions map[string][]string `json:"questions,omitempty"`
}

// Bounds of the sample questions of a domain.
const (
	minQuestions = 3
	maxQuestions = 6
)

// Langs are the languages an overview is written in, the site's.
var Langs = []string{"en", "es"}

var (
	// actionInText is an action ID in backticks.
	actionInText = regexp.MustCompile("`([a-z][a-z0-9_]*\\.[a-z][a-z0-9_]*)`")
	// siteLink is a link into the site, with its path after the base.
	siteLink = regexp.MustCompile(`\]\(` + regexp.QuoteMeta(BasePath) + `/([^)#]*)`)
)

// Load reads every domain's file of files (Files, or a test's) and holds it
// to the catalog.
func Load(files fs.FS, cat *actioncatalog.Catalog) (map[string]Overview, error) {
	names, err := fs.Glob(files, "domains/*.json")
	if err != nil {
		return nil, fmt.Errorf("list domain overviews: %w", err)
	}
	domains := cat.Domains()
	out := map[string]Overview{}
	seen := map[string]bool{}
	var errs []error
	for _, name := range names {
		domain := strings.TrimSuffix(path.Base(name), ".json")
		if !slices.Contains(domains, domain) {
			errs = append(errs, fmt.Errorf("%s: %s is not a domain of the catalog", name, domain))
			continue
		}
		seen[domain] = true
		raw, readErr := fs.ReadFile(files, name)
		if readErr != nil {
			errs = append(errs, fmt.Errorf("read %s: %w", name, readErr))
			continue
		}
		var o Overview
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if decErr := dec.Decode(&o); decErr != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, decErr))
			continue
		}
		for _, p := range overviewProblems(o, cat) {
			errs = append(errs, fmt.Errorf("%s: %s", name, p))
		}
		out[domain] = o
	}
	for _, d := range domains {
		if !seen[d] {
			errs = append(errs, fmt.Errorf("domains/%s.json is missing: write the overview, or {\"open\": true} for an open item", d))
		}
	}
	return out, errors.Join(errs...)
}

// overviewProblems holds one domain's file to the rules: an open item holds
// nothing else; a written one has its paragraphs and 3 to 6 questions in
// every language, as many in each; the English text is printable ASCII
// (llms-medium.txt quotes it) and no text holds a semicolon (D47, so the
// English overview can be served as it is); every action named in backticks exists and
// both languages name the same ones; every link into the site stays in its
// language and a reference page it links names a domain.
func overviewProblems(o Overview, cat *actioncatalog.Catalog) []string {
	if o.Open {
		if o.Overview != nil || o.Questions != nil {
			return []string{"an open item holds no overview or questions: drop \"open\" once they are written"}
		}
		return nil
	}
	var probs []string
	for _, lang := range Langs {
		probs = append(probs, languageProblems(o, lang, cat)...)
	}
	if len(o.Overview["en"]) != len(o.Overview["es"]) || len(o.Questions["en"]) != len(o.Questions["es"]) {
		probs = append(probs, "the English and Spanish texts differ in paragraphs or questions: translate one into the other")
	}
	if en, es := namedActions(o, "en"), namedActions(o, "es"); !slices.Equal(en, es) {
		probs = append(probs, fmt.Sprintf("the English text names %v and the Spanish %v: name the same actions", en, es))
	}
	probs = append(probs, strayLanguages("overview", o.Overview)...)
	return append(probs, strayLanguages("questions", o.Questions)...)
}

// languageProblems holds what a written overview says in lang to the rules
// of one language: its paragraphs, how many questions, and every text.
func languageProblems(o Overview, lang string, cat *actioncatalog.Catalog) []string {
	var probs []string
	paras, questions := o.Overview[lang], o.Questions[lang]
	if len(paras) == 0 {
		probs = append(probs, fmt.Sprintf("overview.%s is empty (or write {\"open\": true})", lang))
	}
	if len(questions) < minQuestions || len(questions) > maxQuestions {
		probs = append(probs, fmt.Sprintf("questions.%s has %d questions, want %d to %d", lang, len(questions), minQuestions, maxQuestions))
	}
	for _, t := range append(slices.Clone(paras), questions...) {
		probs = append(probs, textProblems(lang, t, cat)...)
	}
	return probs
}

// strayLanguages are the problems of a file's member field ("overview" or
// "questions") that has texts in a language the site does not.
func strayLanguages(field string, texts map[string][]string) []string {
	var probs []string
	for lang := range texts {
		if !slices.Contains(Langs, lang) {
			probs = append(probs, field+"."+lang+" is not a language of the site")
		}
	}
	return probs
}

// textProblems holds one paragraph or question of lang to the rules.
func textProblems(lang, t string, cat *actioncatalog.Catalog) []string {
	var probs []string
	if strings.TrimSpace(t) == "" {
		probs = append(probs, lang+" holds an empty text")
	}
	// D47: no semicolon in text the server may serve, so the English
	// overview can be served without a second pass (the Spanish one is
	// only on the site, held to it so the translation keeps the original's
	// punctuation).
	if strings.Contains(t, ";") {
		probs = append(probs, fmt.Sprintf("%s text %.40q holds a semicolon: write a full stop, a colon or a comma (D47)", lang, t))
	}
	if lang == "en" {
		if i := strings.IndexFunc(t, notPrintableASCII); i >= 0 {
			r, _ := utf8.DecodeRuneInString(t[i:])
			probs = append(probs, fmt.Sprintf("the English text %.40q holds %q: write printable ASCII", t, r))
		}
	}
	for _, m := range actionInText.FindAllStringSubmatch(t, -1) {
		if _, ok := cat.Lookup(m[1]); !ok {
			probs = append(probs, fmt.Sprintf("%s names %s, which is not an action", lang, m[1]))
		}
	}
	return append(probs, linkProblems(lang, t, cat)...)
}

// notPrintableASCII reports whether r is outside printable ASCII.
func notPrintableASCII(r rune) bool { return r < 0x20 || r > 0x7e }

// linkProblems holds the links into the site of one text of lang to the
// rules: each stays in its language, and a reference page names a domain.
func linkProblems(lang, t string, cat *actioncatalog.Catalog) []string {
	var probs []string
	for _, m := range siteLink.FindAllStringSubmatch(t, -1) {
		target := m[1]
		if strings.HasPrefix(target, "es/") != (lang == "es") {
			probs = append(probs, fmt.Sprintf("%s links %s/%s, a page of the other language", lang, BasePath, target))
		}
		target = strings.TrimPrefix(target, "es/")
		if d, ok := strings.CutPrefix(target, "reference/tools/"); ok && d != "" && !slices.Contains(cat.Domains(), strings.TrimSuffix(d, "/")) {
			probs = append(probs, fmt.Sprintf("%s links the reference page of %s, which is not a domain", lang, strings.TrimSuffix(d, "/")))
		}
	}
	return probs
}

// namedActions are the actions an overview's lang texts name, sorted, once.
func namedActions(o Overview, lang string) []string {
	var ids []string
	for _, t := range append(slices.Clone(o.Overview[lang]), o.Questions[lang]...) {
		for _, m := range actionInText.FindAllStringSubmatch(t, -1) {
			if !slices.Contains(ids, m[1]) {
				ids = append(ids, m[1])
			}
		}
	}
	slices.Sort(ids)
	return ids
}

// Open are the domains whose overview is an open item, sorted.
func Open(overviews map[string]Overview) []string {
	var out []string
	for d, o := range overviews {
		if o.Open {
			out = append(out, d)
		}
	}
	slices.Sort(out)
	return out
}
