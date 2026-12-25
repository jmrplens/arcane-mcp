// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/prompts"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

// TestScan_ToolPatterns_EachMarkAlone pins each of the three marks of a
// tool-name pattern on its own: a name followed by "*", one followed by "<",
// and one that ends with "_" is a pattern, while the same name without the
// mark is checked.
func TestScan_ToolPatterns_EachMarkAlone(t *testing.T) {
	n := testNames(t)
	none := func(string, string) bool { return false }
	tests := []struct {
		name, line string
		want       int
	}{
		{"star", "arcane_nonexistent*", 0},
		{"angle", "arcane_nonexistent<x>", 0},
		{"underscore", "arcane_nonexistent_ prefix", 0},
		{"none", "arcane_nonexistent here", 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := scan(text{source: "doc.md", body: tc.line}, n, none); len(got) != tc.want {
				t.Fatalf("scan(%q) = %v, want %d finding(s)", tc.line, got, tc.want)
			}
		})
	}
}

func TestIsWordByte_RangeEdges(t *testing.T) {
	for _, c := range []struct {
		b    byte
		want bool
	}{
		{'a', true},
		{'z', true},
		{'A', true},
		{'Z', true},
		{'0', true},
		{'9', true},
		{'_', true},
		{'`', false},
		{'{', false},
		{'@', false},
		{'[', false},
		{'/', false},
		{':', false},
		{'-', false},
		{'.', false},
		{' ', false},
		{0x80, false},
	} {
		if got := isWordByte(c.b); got != c.want {
			t.Errorf("isWordByte(%q) = %v, want %v", c.b, got, c.want)
		}
	}
}

// TestServedTexts_UsageAndPromptMessages checks that every usage note with
// text is read (and none without), and that prompts are read with their
// messages, not only their descriptions.
func TestServedTexts_UsageAndPromptMessages(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	texts, err := servedTexts(cat)
	if err != nil {
		t.Fatal(err)
	}
	withUsage, usages, promptMessages := 0, 0, 0
	for _, s := range cat.Actions() {
		if s.Usage != "" {
			withUsage++
		}
	}
	for _, tx := range texts {
		switch {
		case strings.HasPrefix(tx.source, "usage "):
			usages++
			if tx.body == "" {
				t.Errorf("%s: an empty usage note was read", tx.source)
			}
		case strings.HasPrefix(tx.source, "prompt ") && strings.Contains(tx.body, "\n{"):
			promptMessages++
		}
	}
	if withUsage == 0 || usages != withUsage {
		t.Errorf("read %d usage notes, the catalog has %d", usages, withUsage)
	}
	if promptMessages == 0 {
		t.Error("no prompt was read with its messages")
	}
}

// TestServedTexts_PromptDoesNotBuild_ErrorNamesIt checks that a prompt that
// refuses the sample values stops the audit with its name, rather than going
// unread. The prompt declares one argument twice, a severity and then plain
// text, so the sample of the second is no severity.
func TestServedTexts_PromptDoesNotBuild_ErrorNamesIt(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	all := prompts.All
	t.Cleanup(func() { prompts.All = all })
	prompts.All = []prompts.Prompt{{Name: "broken", Args: []prompts.Arg{{Name: "level", Kind: prompts.KindSeverity}, {Name: "level"}}}}
	texts, err := servedTexts(cat)
	if texts != nil || err == nil || !strings.HasPrefix(err.Error(), "prompt broken: ") {
		t.Fatalf("servedTexts = %d texts, %v; want an error that names the prompt", len(texts), err)
	}
}
