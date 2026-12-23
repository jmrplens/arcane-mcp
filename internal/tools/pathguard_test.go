// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tools_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// dotCollisions are the non-GET routes of the vendored spec where ".." in
// one path argument resolves to another route of the same method (D51): a
// proxy that resolves dot segments would turn the first into the second.
var dotCollisions = map[string]string{
	"DELETE /agents/{id}/backups/{backupId}":                    "DELETE /agents/{id}",
	"DELETE /agents/{id}/containers/{containerId}":              "DELETE /agents/{id}",
	"DELETE /agents/{id}/images/{imageId}":                      "DELETE /agents/{id}",
	"POST /agents/{id}/jobs/{jobId}/runs/{runId}":               "POST /agents/{id}/jobs/{jobId}",
	"DELETE /agents/{id}/networks/{networkId}":                  "DELETE /agents/{id}",
	"DELETE /agents/{id}/projects/{projectId}":                  "DELETE /agents/{id}",
	"PATCH /agents/{id}/projects/{projectId}":                   "PATCH /agents/{id}",
	"PATCH /agents/{id}/settings":                               "PATCH /settings",
	"DELETE /agents/{id}/volumes/{volumeName}":                  "DELETE /agents/{id}",
	"POST /agents/{id}/volumes/{volumeName}/backups/upload":     "POST /agents/{id}/backups/{backupId}",
	"POST /agents/{id}/volumes/{volumeName}/backups/{backupId}": "POST /agents/{id}/backups/{backupId}",
	"DELETE /agents/{id}/webhooks/{webhookId}":                  "DELETE /agents/{id}",
	"PATCH /agents/{id}/webhooks/{webhookId}":                   "PATCH /agents/{id}",
	"POST /backups/s3/{id}":                                     "POST /backups",
}

func pathBindings(s *toolutil.ActionSpec) []openapi.Binding {
	if s.Operation == nil {
		return nil
	}
	var out []openapi.Binding
	for _, b := range s.Operation.Bindings {
		if b.In == openapi.InPath {
			out = append(out, b)
		}
	}
	return out
}

// TestCatalog_DotSegmentPathArgs_NeverSent passes ".." in each path argument
// of every action the generic executor runs, and checks that the call is
// refused and that no request reaches Arcane. For every action with a path
// argument, a handler's included, the dispatcher's argument check refuses it.
func TestCatalog_DotSegmentPathArgs_NeverSent(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		t.Errorf("request reached Arcane: %s %s", r.Method, r.URL.EscapedPath())
	}))
	t.Cleanup(srv.Close)
	client, err := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
	if err != nil {
		t.Fatalf("arcane.New: %v", err)
	}
	deps := &toolutil.Deps{Client: client, EnvironmentID: "0"}
	specs, err := tools.AllSpecs()
	if err != nil {
		t.Fatalf("AllSpecs: %v", err)
	}
	generic, checked := 0, 0
	routes := map[string]bool{}
	for i := range specs {
		s := &specs[i]
		bindings := pathBindings(s)
		for _, target := range bindings {
			args := map[string]any{}
			for _, b := range bindings {
				args[b.Property] = "x"
			}
			args[target.Property] = ".."
			if err = s.PathArgsError(args); !errors.Is(err, arcane.ErrDotSegment) {
				t.Errorf("%s %s: PathArgsError = %v", s.ID, target.Property, err)
			}
			checked++
			if s.Handler != nil {
				continue
			}
			if _, err = toolutil.ExecuteREST(context.Background(), deps, s, args); !errors.Is(err, arcane.ErrDotSegment) {
				t.Errorf("%s %s: ExecuteREST = %v", s.ID, target.Property, err)
			}
			generic++
			routes[s.Operation.Method+" "+s.Operation.Path] = true
		}
	}
	t.Logf("%d path arguments checked, %d of them run on the generic executor", checked, generic)
	if hits.Load() != 0 {
		t.Fatalf("%d requests reached Arcane", hits.Load())
	}
	if generic < 400 || checked < generic {
		t.Fatalf("only %d generic and %d checked path arguments: is the catalog loaded?", generic, checked)
	}
	for route := range dotCollisions {
		if !routes[route] {
			t.Errorf("collision route %s is not run by the generic executor in this test", route)
		}
	}
}
