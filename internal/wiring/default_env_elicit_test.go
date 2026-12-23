// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// TestElicitation_FilterEnvironmentIsNoDefault holds the confirmation
// question to what the call does. event.delete_all takes environmentId as a
// query filter that the server sends only when given: left out, Arcane
// deletes the events of every environment, so the question must not say the
// call runs on the configured environment, and the action's description
// must not promise that default. container.delete, whose environment is an
// /agents/{id}/... path segment, does default, and says so.
func TestElicitation_FilterEnvironmentIsNoDefault(t *testing.T) {
	cat := catalog(t)
	srv, calls := fakeArcane(t)
	tests := []struct {
		id      string
		args    map[string]any
		want    []string
		notWant []string
	}{
		{"event.delete_all", map[string]any{}, []string{"every event of every environment"}, []string{"(default)", `environmentId="0"`}},
		{"container.delete", map[string]any{"containerId": "c1"}, []string{`environmentId="0" (default)`}, nil},
	}
	for _, surface := range []string{config.SurfaceDynamic, config.SurfaceMeta, config.SurfaceIndividual} {
		for _, tt := range tests {
			t.Run(surface+"/"+tt.id, func(t *testing.T) {
				before := len(*calls)
				got := declinedQuestion(t, cat, deps(t, srv.URL), surface, tt.id, tt.args)
				if after := len(*calls); after != before {
					t.Fatalf("a declined call reached Arcane: %v", (*calls)[before:])
				}
				for _, w := range tt.want {
					if !strings.Contains(got, w) {
						t.Errorf("question lacks %q: %s", w, got)
					}
				}
				if w, has := containsAny(got, tt.notWant); has {
					t.Errorf("question has %q: %s", w, got)
				}
			})
		}
	}

	spec, ok := cat.Lookup("event.delete_all")
	if !ok {
		t.Fatal("event.delete_all is not in the catalog")
	}
	if spec.ServerDescribesEnvironment() {
		t.Error("event.delete_all's environmentId is a filter, yet the server describes it as defaulting")
	}
}

// containsAny returns the first of subs that s contains.
func containsAny(s string, subs []string) (string, bool) {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return sub, true
		}
	}
	return "", false
}

// declinedQuestion calls action id on surface without confirm through an
// in-memory session whose client declines the confirmation question, and
// returns that question.
func declinedQuestion(t *testing.T, cat *actioncatalog.Catalog, d *toolutil.Deps, surface, id string, args map[string]any) string {
	t.Helper()
	server, err := wiring.NewServer(cat, d, wiring.Options{Surface: surface})
	if err != nil {
		t.Fatal(err)
	}
	var (
		mu       sync.Mutex
		question string
	)
	client := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "c"}, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			mu.Lock()
			defer mu.Unlock()
			question = req.Params.Message
			return &mcp.ElicitResult{Action: "decline"}, nil
		},
	})
	st, ct := mcp.NewInMemoryTransports()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close(); _ = ss.Wait() })

	domain, action, _ := strings.Cut(id, ".")
	p := &mcp.CallToolParams{}
	switch surface {
	case config.SurfaceDynamic:
		p.Name, p.Arguments = "arcane_execute_action", map[string]any{"action": id, "params": args}
	case config.SurfaceMeta:
		p.Name, p.Arguments = actioncatalog.MetaToolName(domain), map[string]any{"action": action, "params": args}
	default:
		p.Name, p.Arguments = actioncatalog.IndividualToolName(id), args
	}
	if _, err = cs.CallTool(ctx, p); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if question == "" {
		t.Fatal("no confirmation question was asked")
	}
	return question
}
