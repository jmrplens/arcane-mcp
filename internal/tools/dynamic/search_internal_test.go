// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package dynamic

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// stem's cases at their length bounds: a word one letter shorter than a
// case needs keeps its suffix.
func TestStem_Bounds(t *testing.T) {
	for in, want := range map[string]string{
		"series": "sery", "lies": "lie", // -ies needs more than 4 letters
		"passes": "pass", "sses": "sse", // -sses likewise
		"boxes": "box", "branches": "branch", "wishes": "wish", "xes": "xes", // -es after x, ch, sh, more than 3 letters
		"containers": "container", "abs": "abs", "class": "class", "status": "status", // -s, not -ss or -us
		"go": "go",
	} {
		if got := stem(in); got != want {
			t.Errorf("stem(%q) = %q, want %q", in, got, want)
		}
	}
}

// The scores of a one-word query that names a domain, rule by rule: the
// bare resource earns its list +20 (not the +15 of domain and verb, which
// needs a matched action word), and with no action word matched the action
// words the query did not name cost nothing.
func TestSearch_DomainOnlyScores(t *testing.T) {
	spec := func(id string) *toolutil.ActionSpec {
		domain, action, _ := strings.Cut(id, ".")
		return &toolutil.ActionSpec{ID: id, Domain: domain, Action: action, Title: id}
	}
	docs := []*docIndex{newDocIndex(spec("frob.list")), newDocIndex(spec("frob.aaa_bbb"))}
	got := map[string]int{}
	for _, s := range search(docs, "frob") {
		got[s.spec.ID] = s.score
	}
	// frob.list: domain 10 + one query word 4 + bare resource 20 + plain verb 1.
	// frob.aaa_bbb: domain 10 + 4, its two unnamed action words free.
	if got["frob.list"] != 35 || got["frob.aaa_bbb"] != 14 {
		t.Fatalf("scores = %v, want frob.list 35 and frob.aaa_bbb 14", got)
	}
}

// A query spelled exactly as one of an action's aliases earns +20 over a
// query that only shares its words.
func TestSearch_WholeAliasBonus(t *testing.T) {
	s := &toolutil.ActionSpec{ID: "w.zap", Domain: "w", Action: "zap", Title: "t", Aliases: []string{"Halt Widgets"}}
	d := newDocIndex(s)
	whole := search([]*docIndex{d}, "halt widget")
	part := search([]*docIndex{d}, "halt widget now")
	if len(whole) != 1 || len(part) != 1 || whole[0].score != part[0].score+20 {
		t.Fatalf("whole alias %v, a query with one more word %v", whole, part)
	}
}
