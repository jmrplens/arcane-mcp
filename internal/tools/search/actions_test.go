// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package search_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/search"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range search.Specs() {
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

// TestSpecs_OneReadAction: the domain holds only search.resources, a GET
// that lists rows and changes nothing (Arcane v3.3.0 searchResources), so
// it asks no confirmation whatever its arguments.
func TestSpecs_OneReadAction(t *testing.T) {
	specs := search.Specs()
	if len(specs) != 1 {
		t.Fatalf("search declares %d actions, want 1", len(specs))
	}
	s := spec(t, search.ActionResources)
	if s.Mutating || s.Destructive {
		t.Errorf("search.resources mutating=%v destructive=%v, want a read", s.Mutating, s.Destructive)
	}
	if s.Since != "v3.3.0" {
		t.Errorf("search.resources since %q, want v3.3.0", s.Since)
	}
	for _, args := range []map[string]any{{}, {"query": "x", "environments": []any{"0"}}, {"query": "x", "types": []any{"user"}, "limit": 50}} {
		if s.DestructiveFor(args) {
			t.Errorf("DestructiveFor(%v) = true, want false", args)
		}
	}
}

// TestUsage_ArcaneV331 pins the facts the help states from Arcane v3.3.1's
// search handler and service: the caller's own list permissions, the
// environment cap, the 20 s budget, the per-type limit and the rate limit.
func TestUsage_ArcaneV331(t *testing.T) {
	s := spec(t, search.ActionResources)
	for _, want := range []string{
		"Since Arcane v3.3.0",
		"a type the caller may not list is left out without an error",
		"allEnvironmentsLimit setting, 64 by default",
		"manager-wide types always",
		"failedEnvironments",
		"limit caps the rows of each type",
		"stops after 20 seconds",
		"60 calls a minute",
	} {
		if !strings.Contains(s.Usage, want) {
			t.Errorf("usage lacks %q:\n%s", want, s.Usage)
		}
	}
	notes := map[string][]string{
		"query":        {"1 to 200 characters"},
		"environments": {"0 is this manager", "only the manager-wide types are searched"},
		"types":        {"container", "swarm-service", "podman-quadlet", "api-key", "An unknown name finds nothing and is not an error"},
		"limit":        {"1 to 50, 8 when left out"},
	}
	for param, wants := range notes {
		n, ok := s.ParamNotes[param]
		if !ok {
			t.Errorf("no note for %s", param)
			continue
		}
		for _, want := range wants {
			if !strings.Contains(n.Description, want) {
				t.Errorf("%s note lacks %q: %q", param, want, n.Description)
			}
		}
	}
	if len(s.NextSteps) == 0 || !strings.Contains(strings.Join(s.NextSteps, " "), "environmentId as environmentId") {
		t.Errorf("next steps do not say how to open a row: %q", s.NextSteps)
	}
}

func TestServedText_D47(t *testing.T) {
	for _, s := range search.Specs() {
		texts := append([]string{s.Usage, s.NoNextSteps, s.Title, s.Description}, s.Aliases...)
		texts = append(texts, s.NextSteps...)
		for _, n := range s.ParamNotes {
			texts = append(texts, n.Description)
		}
		for _, text := range texts {
			if r := d47(text); r != -1 {
				t.Errorf("%s serves %q outside D47 in %q", s.ID, r, text)
			}
		}
	}
}
