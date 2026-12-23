// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package actioncatalog_test

import (
	"bytes"
	"context"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func noop(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
	return &toolutil.Result{}, nil
}

// spec is a valid hand-written action; mutating marks it as changing state.
func spec(id, operationID string, mutating bool) toolutil.ActionSpec {
	domain, action, _ := strings.Cut(id, ".")
	return toolutil.ActionSpec{
		ID: id, Domain: domain, Action: action, OperationID: operationID,
		Title: id, Description: id + ".", Mutating: mutating,
		InputSchema: map[string]any{"type": "object"}, Handler: noop,
	}
}

func ids(specs []*toolutil.ActionSpec) string {
	out := make([]string, len(specs))
	for i, s := range specs {
		out[i] = s.ID
	}
	return strings.Join(out, ",")
}

func sample() []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		spec("volume.list", "list-volumes", false),
		spec("container.restart", "restart-container", true),
		spec("container.list", "list-containers", false),
		spec("image.list", "list-images", false),
		spec("container.get", "get-container", false),
	}
}

func TestBuild_Unfiltered_SortedAndIndexed(t *testing.T) {
	cat, err := actioncatalog.Build(sample(), actioncatalog.Options{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if got := ids(cat.Actions()); got != "container.get,container.list,container.restart,image.list,volume.list" {
		t.Fatalf("Actions = %s", got)
	}
	if cat.Len() != 5 {
		t.Fatalf("Len = %d", cat.Len())
	}
	if got := strings.Join(cat.Domains(), ","); got != "container,image,volume" {
		t.Fatalf("Domains = %s", got)
	}
	if got := ids(cat.ByDomain("container")); got != "container.get,container.list,container.restart" {
		t.Fatalf("ByDomain(container) = %s", got)
	}
	if got := cat.ByDomain("nope"); got != nil {
		t.Fatalf("ByDomain(nope) = %v", got)
	}
}

func TestBuild_Invalid_ReturnsError(t *testing.T) {
	bad := spec("container.list", "list-containers", false)
	bad.Title = ""
	tests := []struct {
		name  string
		specs []toolutil.ActionSpec
		want  string
	}{
		{"invalid spec", []toolutil.ActionSpec{bad}, "actioncatalog: container.list: Title and Description are required"},
		{"duplicate ID", []toolutil.ActionSpec{spec("a.b", "o1", false), spec("a.b", "o2", false)}, `actioncatalog: duplicate action "a.b"`},
		{"same tool name", []toolutil.ActionSpec{spec("a_b.c", "o1", false), spec("a.b_c", "o2", false)}, `actioncatalog: a_b.c and a.b_c both render as tool "arcane_a_b_c"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cat, err := actioncatalog.Build(tt.specs, actioncatalog.Options{})
			if err == nil || err.Error() != tt.want || cat != nil {
				t.Fatalf("Build = %v, %v; want %q", cat, err, tt.want)
			}
		})
	}
}

func TestBuild_Exclude_EveryNameForm(t *testing.T) {
	const reason = "excluded by the server configuration (ARCANE_MCP_EXCLUDE_TOOLS)"
	tests := []struct {
		name    string
		exclude []string
		want    string
		gone    []string
	}{
		{"canonical ID", []string{"container.get"}, "container.list,container.restart,image.list,volume.list", []string{"container.get"}},
		{"domain", []string{"container"}, "image.list,volume.list", []string{"container.get", "container.list", "container.restart"}},
		{"meta tool", []string{"arcane_image"}, "container.get,container.list,container.restart,volume.list", []string{"image.list"}},
		{"individual tool, padded", []string{"  arcane_volume_list "}, "container.get,container.list,container.restart,image.list", []string{"volume.list"}},
		{"blank entries ignored", []string{"", "   "}, "container.get,container.list,container.restart,image.list,volume.list", nil},
		{"unknown names ignored", []string{"nothing"}, "container.get,container.list,container.restart,image.list,volume.list", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cat, err := actioncatalog.Build(sample(), actioncatalog.Options{Exclude: tt.exclude})
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			if got := ids(cat.Actions()); got != tt.want {
				t.Fatalf("Actions = %s, want %s", got, tt.want)
			}
			for _, id := range tt.gone {
				if r, ok := cat.Withheld(id); !ok || r != reason {
					t.Errorf("Withheld(%q) = %q, %v", id, r, ok)
				}
				if _, ok := cat.Lookup(id); ok {
					t.Errorf("Lookup(%q) found an excluded action", id)
				}
			}
		})
	}
}

func TestBuild_ReadOnly_WithholdsMutating(t *testing.T) {
	const reason = "the server runs in read-only mode (ARCANE_MCP_READ_ONLY)"
	for _, readOnly := range []bool{false, true} {
		cat, err := actioncatalog.Build(sample(), actioncatalog.Options{ReadOnly: readOnly})
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		_, found := cat.Lookup("container.restart")
		r, withheld := cat.Withheld("container.restart")
		if found == readOnly || withheld != readOnly || (readOnly && r != reason) {
			t.Fatalf("readOnly=%v: found=%v withheld=%v reason=%q", readOnly, found, withheld, r)
		}
		if _, ok := cat.Lookup("container.list"); !ok {
			t.Fatalf("readOnly=%v: read-only action missing", readOnly)
		}
	}
}

func TestBuild_ExcludedAndReadOnly_ExclusionReasonWins(t *testing.T) {
	cat, err := actioncatalog.Build(sample(), actioncatalog.Options{ReadOnly: true, Exclude: []string{"container.restart"}})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if r, _ := cat.Withheld("container.restart"); !strings.HasPrefix(r, "excluded") {
		t.Fatalf("reason = %q", r)
	}
}

func TestLookup_EverySurfaceName(t *testing.T) {
	cat, err := actioncatalog.Build(sample(), actioncatalog.Options{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	tests := []struct {
		name, want string
		ok         bool
	}{
		{"container.restart", "container.restart", true},
		{" container.restart ", "container.restart", true},
		{"arcane_container_restart", "container.restart", true},
		{"arcane_container.restart", "container.restart", true},
		{"restart-container", "container.restart", true},
		{"container.kill", "", false},
		{"", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, ok := cat.Lookup(tt.name)
			if ok != tt.ok || (ok && s.ID != tt.want) || (!ok && s != nil) {
				t.Fatalf("Lookup(%q) = %v, %v; want %q, %v", tt.name, s, ok, tt.want, tt.ok)
			}
		})
	}
	if _, ok := cat.Withheld("container.restart"); ok {
		t.Fatal("a served action reported as withheld")
	}
	if _, ok := cat.Withheld("nope"); ok {
		t.Fatal("an unknown action reported as withheld")
	}
}

func TestToolNames(t *testing.T) {
	if got := actioncatalog.MetaToolName("swarm_service"); got != "arcane_swarm_service" {
		t.Errorf("MetaToolName = %q", got)
	}
	if got := actioncatalog.IndividualToolName("swarm_service.scale"); got != "arcane_swarm_service_scale" {
		t.Errorf("IndividualToolName = %q", got)
	}
}

// TestBuild_Exclude_UnmatchedEntriesWarn checks that an exclusion entry
// naming nothing is reported and logged as a warning, and that every form
// that does exclude something is not. Not parallel: it swaps the default
// logger.
func TestBuild_Exclude_UnmatchedEntriesWarn(t *testing.T) {
	tests := []struct {
		name    string
		exclude []string
		want    []string
	}{
		{"every matching form", []string{"container.get", "image", "arcane_volume", "arcane_container_list"}, nil},
		{"a typo", []string{"containers", "image"}, []string{"containers"}},
		{"names that are aliases, not exclusion forms", []string{"arcane_container.get", "list-images", "  "}, []string{"arcane_container.get", "list-images"}},
		{"several, sorted, once each", []string{"zzz", "aaa", "zzz"}, []string{"aaa", "zzz"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var log bytes.Buffer
			prev := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
			t.Cleanup(func() { slog.SetDefault(prev) })
			cat, err := actioncatalog.Build(sample(), actioncatalog.Options{Exclude: tt.exclude})
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			if got := cat.UnmatchedExclusions(); !slices.Equal(got, tt.want) {
				t.Fatalf("UnmatchedExclusions = %q, want %q", got, tt.want)
			}
			if n := strings.Count(log.String(), "level=WARN"); n != len(tt.want) {
				t.Fatalf("%d warnings, want %d:\n%s", n, len(tt.want), log.String())
			}
			for _, e := range tt.want {
				if !strings.Contains(log.String(), "entry="+e) {
					t.Errorf("no warning names %q:\n%s", e, log.String())
				}
			}
		})
	}
}
