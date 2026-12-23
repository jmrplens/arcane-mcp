// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"context"
	"errors"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// A successful call of an action with a ResourceLink ends with a
// resource_link built from its arguments; environmentId falls back to the
// server's default; a missing or null variable, a
// failure or no template gives none.
func TestDispatch_ResourceLink(t *testing.T) {
	tmpl := &toolutil.ResourceLinkTemplate{URI: "arcane://environment/{environmentId}/thing/{thingId}", Name: "arcane-thing", Title: "Thing", MIMEType: "application/json"}
	spec := func(link *toolutil.ResourceLinkTemplate, fail bool) *toolutil.ActionSpec {
		return &toolutil.ActionSpec{
			ID: "thing.get", Domain: "thing", Action: "get", InputSchema: map[string]any{"type": "object"},
			ResourceLink: link,
			Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
				if fail {
					return nil, errors.New("boom")
				}
				return &toolutil.Result{Data: map[string]any{"id": "t"}}, nil
			},
		}
	}
	tests := []struct {
		name    string
		spec    *toolutil.ActionSpec
		deps    *toolutil.Deps
		args    map[string]any
		wantURI string
	}{
		{"server default environment", spec(tmpl, false), &toolutil.Deps{EnvironmentID: "0"}, map[string]any{"thingId": "a b"}, "arcane://environment/0/thing/a%20b"},
		{"explicit environment", spec(tmpl, false), &toolutil.Deps{EnvironmentID: "0"}, map[string]any{"thingId": 7.0, "environmentId": "5"}, "arcane://environment/5/thing/7"},
		{"dot segment", spec(tmpl, false), &toolutil.Deps{EnvironmentID: "0"}, map[string]any{"thingId": "."}, "arcane://environment/0/thing/%2E"},
		{"dot-dot segment", spec(tmpl, false), &toolutil.Deps{EnvironmentID: "0"}, map[string]any{"thingId": ".."}, "arcane://environment/0/thing/%2E%2E"},
		{"three dots stay", spec(tmpl, false), &toolutil.Deps{EnvironmentID: "0"}, map[string]any{"thingId": "..."}, "arcane://environment/0/thing/..."},
		{"explicit empty environment", spec(tmpl, false), &toolutil.Deps{EnvironmentID: "0"}, map[string]any{"thingId": "x", "environmentId": ""}, ""},
		{"no environment anywhere", spec(tmpl, false), nil, map[string]any{"thingId": "x"}, ""},
		{"missing variable", spec(tmpl, false), &toolutil.Deps{EnvironmentID: "0"}, map[string]any{}, ""},
		{"null variable", spec(tmpl, false), &toolutil.Deps{EnvironmentID: "0"}, map[string]any{"thingId": nil}, ""},
		{"failure", spec(tmpl, true), &toolutil.Deps{EnvironmentID: "0"}, map[string]any{"thingId": "x"}, ""},
		{"no template", spec(nil, false), &toolutil.Deps{EnvironmentID: "0"}, map[string]any{"thingId": "x"}, ""},
		{"empty template", spec(&toolutil.ResourceLinkTemplate{}, false), &toolutil.Deps{EnvironmentID: "0"}, map[string]any{"thingId": "x"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := toolutil.Dispatch(context.Background(), tt.deps, toolutil.Policy{}, toolutil.Call{Spec: tt.spec, Args: tt.args})
			var link *mcp.ResourceLink
			for _, c := range res.Content {
				if l, ok := c.(*mcp.ResourceLink); ok {
					link = l
				}
			}
			switch {
			case tt.wantURI == "" && link != nil:
				t.Fatalf("unexpected link %+v", link)
			case tt.wantURI != "" && (link == nil || link.URI != tt.wantURI || link.Name != "arcane-thing" || link.Title != "Thing" || link.MIMEType != "application/json"):
				t.Fatalf("link %+v, want %s", link, tt.wantURI)
			}
		})
	}
}
