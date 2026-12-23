// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// firstPages is what a client that reads only the first page of each list
// (and ignores nextCursor) sees, with the cursors it was given.
type firstPages struct {
	tools, resources, templates, prompts int
	cursors                              []string
}

func readFirstPages(t *testing.T, cs *mcp.ClientSession) firstPages {
	t.Helper()
	ctx := context.Background()
	var p firstPages
	tl, err := cs.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("tools/list: %v", err)
	}
	rl, err := cs.ListResources(ctx, &mcp.ListResourcesParams{})
	if err != nil {
		t.Fatalf("resources/list: %v", err)
	}
	tpl, err := cs.ListResourceTemplates(ctx, &mcp.ListResourceTemplatesParams{})
	if err != nil {
		t.Fatalf("resources/templates/list: %v", err)
	}
	pl, err := cs.ListPrompts(ctx, &mcp.ListPromptsParams{})
	if err != nil {
		t.Fatalf("prompts/list: %v", err)
	}
	p.tools, p.resources, p.templates, p.prompts = len(tl.Tools), len(rl.Resources), len(tpl.ResourceTemplates), len(pl.Prompts)
	for _, c := range []string{tl.NextCursor, rl.NextCursor, tpl.NextCursor, pl.NextCursor} {
		if c != "" {
			p.cursors = append(p.cursors, c)
		}
	}
	return p
}

// Every list fits on its first page on every surface: a client that ignores
// nextCursor still sees the whole catalog (on the individual surface, one
// tool per action), every resource, template and prompt.
func TestNewServer_FirstPageHoldsEveryList(t *testing.T) {
	cat := catalog(t)
	srv, _ := fakeArcane(t)
	tests := []struct {
		surface   string
		wantTools int
	}{
		{config.SurfaceDynamic, 2},
		{config.SurfaceMeta, len(cat.Domains())},
		{config.SurfaceIndividual, cat.Len()},
	}
	for _, tt := range tests {
		t.Run(tt.surface, func(t *testing.T) {
			server, err := wiring.NewServer(cat, deps(t, srv.URL), wiring.Options{Surface: tt.surface})
			if err != nil {
				t.Fatal(err)
			}
			cs := connectServer(t, server)
			p := readFirstPages(t, cs)
			if len(p.cursors) > 0 {
				t.Fatalf("a list continues past its first page (cursors %q)", p.cursors)
			}
			if p.tools != tt.wantTools {
				t.Errorf("first tools/list page has %d tools, want %d", p.tools, tt.wantTools)
			}
			if p.resources == 0 || p.templates == 0 || p.prompts == 0 {
				t.Errorf("first pages: %d resources, %d templates, %d prompts", p.resources, p.templates, p.prompts)
			}
		})
	}
}

// A catalog larger than the SDK's default page still lists every tool on
// the first page.
func TestNewServer_FirstPageGrowsWithTheCatalog(t *testing.T) {
	const n = mcp.DefaultPageSize + 50
	specs := make([]toolutil.ActionSpec, n)
	for i := range specs {
		action := fmt.Sprintf("a%04d", i)
		specs[i] = toolutil.ActionSpec{
			ID: "big." + action, Domain: "big", Action: action, OperationID: "op-" + action,
			Title: "Action " + action, Description: "A synthetic action.",
			InputSchema: map[string]any{"type": "object"},
			Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
				return &toolutil.Result{}, nil
			},
			OutputSchema: toolutil.AnswerOutputSchema(),
		}
	}
	cat, err := actioncatalog.Build(specs, actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	server, err := wiring.NewServer(cat, &toolutil.Deps{EnvironmentID: "0"}, wiring.Options{Surface: config.SurfaceIndividual})
	if err != nil {
		t.Fatal(err)
	}
	res, err := connectServer(t, server).ListTools(context.Background(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tools) != n || res.NextCursor != "" {
		t.Fatalf("first page: %d tools, nextCursor %q; want %d and none", len(res.Tools), res.NextCursor, n)
	}
}
