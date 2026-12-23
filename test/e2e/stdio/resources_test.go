// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build stdioe2e

package stdioe2e

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/resources"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

// readJSON reads uri and decodes its single JSON content.
func readJSON(t *testing.T, cs *mcp.ClientSession, uri string) (map[string]any, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		return nil, err
	}
	if len(res.Contents) != 1 || res.Contents[0].MIMEType != "application/json" {
		t.Fatalf("%s: contents %+v", uri, res.Contents)
	}
	var out map[string]any
	if err = json.Unmarshal([]byte(res.Contents[0].Text), &out); err != nil {
		t.Fatalf("%s is not JSON: %v", uri, err)
	}
	return out, nil
}

// TestResources_Manifest checks the catalog resources over stdio on every
// surface: arcane://tools lists what the catalog holds with the active
// surface's tool names, the arcane://tools/{id} template answers one action,
// an unknown ID is a resource-not-found error, and a read-only server says
// why an action is withheld.
func TestResources_Manifest(t *testing.T) {
	f := fake(t)
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	wantTool := map[string]string{
		"dynamic":    "arcane_execute_action",
		"meta":       "arcane_container",
		"individual": "arcane_container_delete",
	}
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(t *testing.T) {
			cfg := config(f)
			cfg.Surface = surface
			rc := connect(t, cfg)
			checkListings(t, rc.Session)
			checkManifest(t, rc.Session, surface, cat.Len(), wantTool[surface])
		})
	}
	t.Run("read-only-withheld", func(t *testing.T) {
		cfg := config(f)
		cfg.ReadOnly = true
		rc := connect(t, cfg)
		one, readErr := readJSON(t, rc.Session, "arcane://tools/container.delete")
		if readErr != nil {
			t.Fatal(readErr)
		}
		if one["withheld"] == nil || one["withheld"] == "" {
			t.Errorf("a withheld action does not say why: %v", one)
		}
	})
}

// checkListings checks resources/list and resources/templates/list: the
// manifest, every data resource and every guide, and nothing else.
func checkListings(t *testing.T, cs *mcp.ClientSession) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	listed, err := cs.ListResources(ctx, nil)
	if err != nil {
		t.Fatalf("resources/list: %v", err)
	}
	templated, err := cs.ListResourceTemplates(ctx, nil)
	if err != nil {
		t.Fatalf("resources/templates/list: %v", err)
	}
	got := map[string]string{}
	for _, r := range listed.Resources {
		got[r.URI] = r.MIMEType
	}
	for _, r := range templated.ResourceTemplates {
		got[r.URITemplate] = r.MIMEType
	}
	want := map[string]string{"arcane://tools": "application/json", "arcane://tools/{id}": "application/json"}
	for _, r := range resources.Data {
		want[r.URI] = resources.JSONType
	}
	for _, g := range resources.Guides {
		want[g.URI()] = resources.MarkdownType
	}
	if !maps.Equal(got, want) {
		t.Fatalf("resources and templates = %v, want %v", got, want)
	}
}

// TestResources_Data reads data resources over stdio through the fake
// Arcane: the containers list and one container come back as JSON fetched
// with the configured key, an Arcane 404 is a resource-not-found error, and
// a guide reads as Markdown.
func TestResources_Data(t *testing.T) {
	f := fake(t)
	rc := connect(t, config(f))
	list, err := readJSON(t, rc.Session, "arcane://environment/0/containers")
	if err != nil {
		t.Fatal(err)
	}
	if items, _ := list["items"].([]any); len(items) != 2 {
		t.Errorf("containers = %v", list)
	}
	one, err := readJSON(t, rc.Session, "arcane://environment/0/container/c1")
	if err != nil || one["id"] != "c1" {
		t.Fatalf("container = %v, %v", one, err)
	}
	_, err = readJSON(t, rc.Session, "arcane://environment/0/project/nope")
	if werr, ok := errors.AsType[*jsonrpc.Error](err); !ok || werr.Code != resourceNotFound {
		t.Errorf("unknown project: err = %v, want code %d", err, resourceNotFound)
	}
	reqs := f.Requests()
	seen := 0
	for _, r := range reqs {
		if strings.HasPrefix(r.Path, "/api/agents/0/") {
			seen++
			if r.APIKey != testKey {
				t.Errorf("%s sent key %q, want the configured one", r.Path, r.APIKey)
			}
		}
	}
	if seen != 3 {
		t.Errorf("Arcane saw %d resource requests, want 3: %+v", seen, reqs)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	guide, err := rc.Session.ReadResource(ctx, &mcp.ReadResourceParams{URI: resources.Guides[0].URI()})
	if err != nil || guide.Contents[0].MIMEType != resources.MarkdownType || !strings.HasPrefix(guide.Contents[0].Text, "# ") {
		t.Fatalf("guide = %+v, %v", guide, err)
	}
}

// checkManifest reads the list, one action and an unknown action.
func checkManifest(t *testing.T, cs *mcp.ClientSession, surface string, actions int, tool string) {
	t.Helper()
	list, err := readJSON(t, cs, "arcane://tools")
	if err != nil {
		t.Fatal(err)
	}
	entries, _ := list["actions"].([]any)
	if list["surface"] != surface || list["count"] != float64(actions) || len(entries) != actions {
		t.Errorf("arcane://tools: surface %v, count %v, %d actions; want %s and %d", list["surface"], list["count"], len(entries), surface, actions)
	}
	one, err := readJSON(t, cs, "arcane://tools/container.delete")
	if err != nil {
		t.Fatal(err)
	}
	if one["id"] != "container.delete" || one["destructive"] != true || one["tool"] != tool ||
		one["route"] != "DELETE /api/agents/{id}/containers/{containerId}" || one["inputSchema"] == nil {
		t.Errorf("arcane://tools/container.delete = %v", one)
	}
	_, err = readJSON(t, cs, "arcane://tools/container.nope")
	werr, ok := errors.AsType[*jsonrpc.Error](err)
	if !ok || werr.Code != resourceNotFound {
		t.Errorf("unknown action: err = %v, want code %d", err, resourceNotFound)
	}
}

// resourceNotFound is the JSON-RPC code of an unknown resource: -32602
// (invalid params), as the MCP specification asks since SEP-2164.
const resourceNotFound = jsonrpc.CodeInvalidParams
