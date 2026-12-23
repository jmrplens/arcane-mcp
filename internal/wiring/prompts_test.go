// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/prompts"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// listPrompts returns the prompt names a client sees, sorted.
func listPrompts(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	var out []string
	for p, err := range cs.Prompts(context.Background(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, p.Name)
	}
	slices.Sort(out)
	return out
}

// getPromptText returns the instruction message of prompt name.
func getPromptText(t *testing.T, cs *mcp.ClientSession, name string, args map[string]string) string {
	t.Helper()
	res, err := cs.GetPrompt(context.Background(), &mcp.GetPromptParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("prompts/get %s: %v", name, err)
	}
	tc, ok := res.Messages[0].Content.(*mcp.TextContent)
	if !ok {
		t.Fatalf("%s: first message is %T", name, res.Messages[0].Content)
	}
	return tc.Text
}

// TestNewServer_Prompts_SameOnEverySurface checks that every surface lists
// every prompt and that a prompt names its actions the way that surface
// calls them, with the server's default environment.
func TestNewServer_Prompts_SameOnEverySurface(t *testing.T) {
	cat := catalog(t)
	srv, _ := fakeArcane(t)
	want := prompts.Names()
	slices.Sort(want)
	spelled := map[string]string{
		config.SurfaceDynamic:    "`project.lifecycle` (destructive when action is down or updateservices)",
		config.SurfaceMeta:       "`arcane_project` (action `lifecycle`) (destructive when action is down or updateservices)",
		config.SurfaceIndividual: "`arcane_project_lifecycle` (destructive when action is down or updateservices)",
	}
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(t *testing.T) {
			c, err := surfacecall.Connect(context.Background(), surface, cat, deps(t, srv.URL), toolutil.Policy{})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = c.Close() }()
			if got := listPrompts(t, c.Session); !slices.Equal(got, want) {
				t.Errorf("prompts on %s = %v, want %v", surface, got, want)
			}
			msg := getPromptText(t, c.Session, "update_project_images", map[string]string{"projectId": "shop"})
			for _, w := range []string{spelled[surface], `default environment ("0")`, `"shop"`} {
				if !strings.Contains(msg, w) {
					t.Errorf("update_project_images on %s lacks %q:\n%s", surface, w, msg)
				}
			}
		})
	}
}

// TestNewServer_Prompts_FollowTheModes checks that read-only mode drops the
// prompts that only lead to changes and that safe mode marks the actions it
// would preview.
func TestNewServer_Prompts_FollowTheModes(t *testing.T) {
	srv, _ := fakeArcane(t)
	connect := func(t *testing.T, opts wiring.Options) *mcp.ClientSession {
		t.Helper()
		cat, err := wiring.BuildCatalog(opts)
		if err != nil {
			t.Fatal(err)
		}
		server, err := wiring.NewServer(cat, deps(t, srv.URL), opts)
		if err != nil {
			t.Fatal(err)
		}
		st, ct := mcp.NewInMemoryTransports()
		ss, err := server.Connect(context.Background(), st, nil)
		if err != nil {
			t.Fatal(err)
		}
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "t"}, nil).Connect(context.Background(), ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = cs.Close()
			_ = ss.Wait()
		})
		return cs
	}
	t.Run("read-only", func(t *testing.T) {
		cs := connect(t, wiring.Options{Catalog: actioncatalog.Options{ReadOnly: true}})
		got := listPrompts(t, cs)
		if slices.Contains(got, "rollback_service") || slices.Contains(got, "backup_volume") || !slices.Contains(got, "environment_overview") {
			t.Errorf("read-only prompts = %v", got)
		}
		if msg := getPromptText(t, cs, "cleanup_disk", nil); strings.Contains(msg, "image.prune") || !strings.Contains(msg, "Read-only mode is on") {
			t.Errorf("read-only cleanup_disk:\n%s", msg)
		}
	})
	t.Run("safe-mode", func(t *testing.T) {
		cs := connect(t, wiring.Options{Policy: toolutil.Policy{SafeMode: true}})
		if msg := getPromptText(t, cs, "cleanup_disk", nil); !strings.Contains(msg, "`image.prune` (destructive, safe mode: preview only)") {
			t.Errorf("safe-mode cleanup_disk:\n%s", msg)
		}
	})
	t.Run("excluded", func(t *testing.T) {
		cs := connect(t, wiring.Options{Catalog: actioncatalog.Options{Exclude: []string{"swarm_service"}}})
		if got := listPrompts(t, cs); slices.Contains(got, "rollback_service") {
			t.Errorf("prompts with swarm_service excluded = %v", got)
		}
	})
}

func TestInstructions_MentionPrompts(t *testing.T) {
	got := wiring.Instructions(wiring.Options{}, "")
	if !strings.Contains(got, "prompts/list") || !strings.Contains(got, "diagnose_container") {
		t.Errorf("instructions do not mention prompts: %s", got)
	}
}
