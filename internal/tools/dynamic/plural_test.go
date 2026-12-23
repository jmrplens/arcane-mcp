// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package dynamic_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

// pluralOverrides gives the plural noun for domains where pluralize would
// produce a word nobody types. Each entry says why.
var pluralOverrides = map[string]string{
	// GitOps names a practice, a mass noun: "gitopses" is not a word, and a
	// model asks for "list gitops" (the action's title is "List GitOps syncs").
	"gitops": "gitops",
}

// pluralKnownMisses lists domains whose "list <plural>" query does not rank
// <domain>.list first today, each with the reason. The test fails when an
// entry starts ranking first, so a ranking fix forces the list to shrink.
// Empty: every domain with a list action ranks it first.
var pluralKnownMisses = map[string]string{}

// pluralize builds the natural English plural of one noun: consonant + y
// becomes -ies, a noun ending in s, x, ch or sh takes -es, any other takes -s.
func pluralize(w string) string {
	switch {
	case len(w) > 1 && strings.HasSuffix(w, "y") && !strings.ContainsRune("aeiou", rune(w[len(w)-2])):
		return w[:len(w)-1] + "ies"
	case strings.HasSuffix(w, "s"), strings.HasSuffix(w, "x"),
		strings.HasSuffix(w, "ch"), strings.HasSuffix(w, "sh"):
		return w + "es"
	}
	return w + "s"
}

// domainPlural turns a domain into the plural phrase a user types: the
// words of a multi-word domain are kept and only the last is pluralized
// (volume_backup becomes "volume backups").
func domainPlural(domain string) string {
	if p, ok := pluralOverrides[domain]; ok {
		return p
	}
	words := strings.Split(domain, "_")
	words[len(words)-1] = pluralize(words[len(words)-1])
	return strings.Join(words, " ")
}

func TestPluralize_Rules(t *testing.T) {
	tests := []struct{ in, want string }{
		{"container", "containers"},
		{"activity", "activities"},
		{"registry", "registries"},
		{"key", "keys"},
		{"day", "days"},
		{"status", "statuses"},
		{"box", "boxes"},
		{"branch", "branches"},
		{"mesh", "meshes"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			if got := pluralize(tt.in); got != tt.want {
				t.Errorf("pluralize(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
	if got := domainPlural("volume_backup"); got != "volume backups" {
		t.Errorf(`domainPlural("volume_backup") = %q, want "volume backups"`, got)
	}
}

// listDomains returns, in catalog order, every domain with a list action.
func listDomains(t *testing.T) []string {
	t.Helper()
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatalf("BuildCatalog: %v", err)
	}
	var out []string
	for _, d := range cat.Domains() {
		if _, ok := cat.Lookup(d + ".list"); ok {
			out = append(out, d)
		}
	}
	return out
}

func TestFind_ListPluralDomain_RanksDomainListFirst(t *testing.T) {
	r := registry(t)
	domains := listDomains(t)
	// Guard against a derivation that silently finds nothing: the catalog
	// had 34 domains with a list action when this test was written.
	if len(domains) < 30 {
		t.Fatalf("only %d domains with a list action; catalog derivation is broken", len(domains))
	}
	for name, table := range map[string]map[string]string{"pluralOverrides": pluralOverrides, "pluralKnownMisses": pluralKnownMisses} {
		for d := range table {
			if !slices.Contains(domains, d) {
				t.Errorf("%s has %q, which is not a domain with a list action: remove the entry", name, d)
			}
		}
	}
	first := 0
	for _, d := range domains {
		query := "list " + domainPlural(d)
		want := d + ".list"
		t.Run(d, func(t *testing.T) {
			got := topIDs(t, r, query, 3)
			ranksFirst := len(got) > 0 && got[0] == want
			if ranksFirst {
				first++
			}
			reason, known := pluralKnownMisses[d]
			switch {
			case known && ranksFirst:
				t.Errorf("Find(%q) now ranks %s first; remove %q from pluralKnownMisses (was: %s)", query, want, d, reason)
			case !known && !ranksFirst:
				t.Errorf("Find(%q) top 3 = %v, want %s first", query, got, want)
			}
		})
	}
	t.Logf("%d/%d domains rank <domain>.list first for \"list <plural>\"", first, len(domains))
}
