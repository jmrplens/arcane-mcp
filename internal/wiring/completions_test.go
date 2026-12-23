// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring_test

import (
	"context"
	"slices"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// connectServer starts a server built by wiring.NewServer and connects a
// client to it.
func connectServer(t *testing.T, server *mcp.Server) *mcp.ClientSession {
	t.Helper()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(context.Background(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "t"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cs.Close()
		_ = ss.Wait()
	})
	return cs
}

func completeValues(t *testing.T, cs *mcp.ClientSession, ref *mcp.CompleteReference, arg, value string) []string {
	t.Helper()
	res, err := cs.Complete(context.Background(), &mcp.CompleteParams{Ref: ref, Argument: mcp.CompleteParamsArgument{Name: arg, Value: value}})
	if err != nil {
		t.Fatalf("complete %s: %v", arg, err)
	}
	return res.Completion.Values
}

// TestNewServer_Completions_SameOnEverySurface checks that every surface
// advertises completions and completes a prompt argument and a template
// variable alike, with the server's key, in every mode.
func TestNewServer_Completions_SameOnEverySurface(t *testing.T) {
	cat := catalog(t)
	srv, calls := fakeArcane(t)
	prompt := &mcp.CompleteReference{Type: "ref/prompt", Name: "diagnose_container"}
	template := &mcp.CompleteReference{Type: "ref/resource", URI: "arcane://environment/{environmentId}/container/{containerId}"}
	for _, policy := range []toolutil.Policy{{}, {SafeMode: true}} {
		for _, surface := range surfacecall.Surfaces {
			t.Run(surface, func(t *testing.T) {
				c, err := surfacecall.Connect(context.Background(), surface, cat, deps(t, srv.URL), policy)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = c.Close() }()
				if c.Session.InitializeResult().Capabilities.Completions == nil {
					t.Error("completions capability not advertised")
				}
				before := len(*calls)
				if got := completeValues(t, c.Session, prompt, "containerId", "w"); !slices.Equal(got, []string{"web"}) {
					t.Errorf("prompt containerId = %q", got)
				}
				if got := completeValues(t, c.Session, template, "containerId", "c1"); !slices.Equal(got, []string{"c1"}) {
					t.Errorf("template containerId = %q", got)
				}
				// One server, one cache: the second completion reused the list.
				if n := len(*calls) - before; n != 1 {
					t.Errorf("Arcane calls = %d, want 1: %v", n, (*calls)[before:])
				}
			})
		}
	}
}

// TestNewServer_Completions_NotAdvertisedWithoutTargets checks that a server
// whose catalog leaves nothing to complete does not advertise the capability
// and answers completion/complete with method-not-found, and that read-only
// mode keeps completing (the lists are reads).
func TestNewServer_Completions_NotAdvertisedWithoutTargets(t *testing.T) {
	srv, _ := fakeArcane(t)
	for _, tc := range []struct {
		name string
		opts actioncatalog.Options
		want bool
	}{
		{"read-only", actioncatalog.Options{ReadOnly: true}, true},
		{"nothing to complete", actioncatalog.Options{Exclude: []string{
			"environment.list", "container.list", "project.list", "image.list", "volume.list",
			"swarm_service.list", "project.runtime", "vulnerability.summary",
		}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := wiring.Options{Catalog: tc.opts}
			cat, err := wiring.BuildCatalog(opts)
			if err != nil {
				t.Fatal(err)
			}
			server, err := wiring.NewServer(cat, deps(t, srv.URL), opts)
			if err != nil {
				t.Fatal(err)
			}
			cs := connectServer(t, server)
			if got := cs.InitializeResult().Capabilities.Completions != nil; got != tc.want {
				t.Errorf("completions advertised = %v, want %v", got, tc.want)
			}
			_, err = cs.Complete(context.Background(), &mcp.CompleteParams{
				Ref:      &mcp.CompleteReference{Type: "ref/prompt", Name: "environment_overview"},
				Argument: mcp.CompleteParamsArgument{Name: "environmentId"},
			})
			if (err == nil) != tc.want {
				t.Errorf("completion/complete error = %v", err)
			}
		})
	}
}
