// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// fakeGets answers the three get routes and nothing else.
func fakeGets(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.EscapedPath() {
		case "/api/agents/3":
			_, _ = w.Write([]byte(`{"success":true,"data":{"id":"3","name":"lab"}}`))
		case "/api/agents/0/containers/web%2F1", "/api/agents/3/containers/c1":
			_, _ = w.Write([]byte(`{"success":true,"data":{"id":"c1","name":"web"}}`))
		case "/api/agents/0/projects/p1":
			_, _ = w.Write([]byte(`{"success":true,"data":{"id":"p1","name":"stack"}}`))
		default:
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"title":"Not Found","status":404}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A get result ends with a resource_link to the data resource of the same
// object, on every surface, with the structured content unchanged, and the
// link reads; a failed get has none, and so has an action without a
// resource.
func TestCall_GetResults_LinkTheirResource(t *testing.T) {
	srv := fakeGets(t)
	tests := []struct {
		id   string
		args map[string]any
		uri  string
		name string
	}{
		{"environment.get", map[string]any{"environmentId": "3"}, "arcane://environment/3", "arcane-environment"},
		{"container.get", map[string]any{"containerId": "web/1"}, "arcane://environment/0/container/web%2F1", "arcane-container"},
		{"container.get", map[string]any{"containerId": "c1", "environmentId": "3"}, "arcane://environment/3/container/c1", "arcane-container"},
		{"project.get", map[string]any{"projectId": "p1"}, "arcane://environment/0/project/p1", "arcane-project"},
		{"project.get", map[string]any{"projectId": "missing"}, "", ""},
		{"container.list", map[string]any{}, "", ""},
	}
	for _, tt := range tests {
		var structured []any
		for _, surface := range surfacecall.Surfaces {
			t.Run(tt.id+"/"+tt.uri+"/"+surface, func(t *testing.T) {
				if id := checkGetLink(t, surface, srv.URL, tt.id, tt.args, tt.uri, tt.name); id != nil {
					structured = append(structured, id)
				}
			})
		}
		for _, id := range structured {
			if id != structured[0] || id == nil {
				t.Errorf("%s: structured content differs between surfaces: %v", tt.id, structured)
			}
		}
	}
}

// checkGetLink calls id on surface and checks its resource_link: none when
// uri is empty, else exactly one, last, with uri and name, that reads. It
// returns the structured content's id, for the comparison across surfaces.
func checkGetLink(t *testing.T, surface, arcaneURL, id string, args map[string]any, uri, name string) any {
	t.Helper()
	c, err := surfacecall.Connect(context.Background(), surface, catalog(t), deps(t, arcaneURL), toolutil.Policy{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	res, err := c.Call(context.Background(), id, args, false)
	if err != nil {
		t.Fatal(err)
	}
	var links []*mcp.ResourceLink
	for _, content := range res.Raw.Content {
		if l, ok := content.(*mcp.ResourceLink); ok {
			links = append(links, l)
		}
	}
	if uri == "" {
		if len(links) != 0 {
			t.Fatalf("unexpected links %+v", links[0])
		}
		return nil
	}
	if res.IsError || len(links) != 1 {
		t.Fatalf("error=%v links=%d: %s", res.IsError, len(links), res.Text)
	}
	l := links[0]
	if l.URI != uri || l.Name != name || l.MIMEType != "application/json" || l.Title == "" || l.Description != "" {
		t.Fatalf("link %+v", l)
	}
	if _, isLink := res.Raw.Content[len(res.Raw.Content)-1].(*mcp.ResourceLink); !isLink {
		t.Error("the link is not the last content block")
	}
	read, err := c.Session.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: l.URI})
	if err != nil || len(read.Contents) != 1 || !strings.Contains(read.Contents[0].Text, `"id"`) {
		t.Fatalf("reading the link: %v %+v", err, read)
	}
	return res.Data["id"]
}
