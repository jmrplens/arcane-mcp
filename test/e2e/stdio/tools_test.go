// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build stdioe2e

package stdioe2e

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/dynamic"
	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// listTools returns every tool the server publishes, following pagination.
func listTools(t *testing.T, cs *mcp.ClientSession) []*mcp.Tool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var out []*mcp.Tool
	for tool, err := range cs.Tools(ctx, nil) {
		if err != nil {
			t.Fatalf("tools/list: %v", err)
		}
		out = append(out, tool)
	}
	return out
}

// wantTools is the sorted tool list the catalog built with opts predicts for
// surface.
func wantTools(t *testing.T, surface string, opts actioncatalog.Options) []string {
	t.Helper()
	cat, err := tools.BuildCatalog(opts)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	switch surface {
	case "dynamic":
		names = []string{dynamic.ExecuteToolName, dynamic.FindToolName}
	case "meta":
		for _, d := range cat.Domains() {
			names = append(names, actioncatalog.MetaToolName(d))
		}
	case "individual":
		for _, s := range cat.Actions() {
			names = append(names, actioncatalog.IndividualToolName(s.ID))
		}
	}
	slices.Sort(names)
	return names
}

func toolNames(list []*mcp.Tool) []string {
	names := make([]string, len(list))
	for i, tool := range list {
		names[i] = tool.Name
	}
	slices.Sort(names)
	return names
}

// TestToolsList_MatchesTheCatalog checks that each surface publishes over
// stdio exactly the tools the catalog predicts, with read-only and
// exclusions applied, and that every tool carries a usable input schema.
func TestToolsList_MatchesTheCatalog(t *testing.T) {
	f := fake(t)
	for _, variant := range []struct {
		name string
		opts actioncatalog.Options
	}{
		{"default", actioncatalog.Options{}},
		{"read-only", actioncatalog.Options{ReadOnly: true}},
		{"exclude", actioncatalog.Options{Exclude: []string{"container", "image.delete", "arcane_volume_prune"}}},
	} {
		for _, surface := range surfacecall.Surfaces {
			t.Run(variant.name+"/"+surface, func(t *testing.T) {
				cfg := config(f)
				cfg.Surface, cfg.ReadOnly, cfg.Exclude = surface, variant.opts.ReadOnly, variant.opts.Exclude
				rc := connect(t, cfg)
				list := listTools(t, rc.Session)
				got, want := toolNames(list), wantTools(t, surface, variant.opts)
				if !slices.Equal(got, want) {
					t.Fatalf("%d tools, the catalog predicts %d; first difference: %s", len(got), len(want), firstDiff(got, want))
				}
				for _, tool := range list {
					if tool.InputSchema == nil || tool.Description == "" {
						t.Errorf("%s has no input schema or description", tool.Name)
					}
					if variant.opts.ReadOnly && tool.Name != dynamic.ExecuteToolName && (tool.Annotations == nil || !tool.Annotations.ReadOnlyHint) {
						t.Errorf("%s is not annotated read-only in read-only mode", tool.Name)
					}
				}
			})
		}
	}
}

func firstDiff(got, want []string) string {
	for i := range min(len(got), len(want)) {
		if got[i] != want[i] {
			return "got " + got[i] + ", want " + want[i]
		}
	}
	if len(got) > len(want) {
		return "extra " + got[len(want)]
	}
	if len(want) > len(got) {
		return "missing " + want[len(got)]
	}
	return "none"
}

// TestToolsCall_RoundTrip runs a read action that reaches Arcane through
// each surface: the request carries the configured key and environment, and
// the answer comes back as structured content.
func TestToolsCall_RoundTrip(t *testing.T) {
	f := fake(t)
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(t *testing.T) {
			cfg := config(f)
			cfg.Surface, cfg.EnvironmentID = surface, "env-"+surface
			rc := connect(t, cfg)
			before := len(f.Requests())
			res := call(t, rc.Caller, "container.list", nil, false)
			if res.IsError {
				t.Fatalf("container.list failed: %s", res.Text)
			}
			items, _ := res.Data["items"].([]any)
			if len(items) != 2 || !strings.Contains(res.Text, "web") {
				t.Errorf("container.list answered %d items: %s", len(items), res.Text)
			}
			reqs := f.Requests()[before:]
			if len(reqs) != 1 || reqs[0].Path != "/api/agents/env-"+surface+"/containers" || reqs[0].APIKey != testKey {
				t.Errorf("Arcane saw %+v, want one GET of env-%s's containers with the configured key", reqs, surface)
			}
			// An explicit environmentId wins over the configured default.
			res = call(t, rc.Caller, "container.get", map[string]any{"containerId": "c1", "environmentId": "other"}, false)
			if res.IsError || res.Data["id"] != "c1" {
				t.Errorf("container.get = %+v", res)
			}
			if last := f.Requests()[len(f.Requests())-1]; last.Path != "/api/agents/other/containers/c1" {
				t.Errorf("environmentId was not used: %s", last.Path)
			}
		})
	}
}

// TestToolsCall_FindActionIsLocal checks the dynamic surface's discovery
// tool over the wire: it answers from the catalog without calling Arcane.
func TestToolsCall_FindActionIsLocal(t *testing.T) {
	f := fake(t)
	rc := connect(t, config(f))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := rc.Session.CallTool(ctx, &mcp.CallToolParams{Name: dynamic.FindToolName, Arguments: map[string]any{"query": "list containers"}})
	if err != nil || res.IsError {
		t.Fatalf("arcane_find_action: %v %+v", err, res)
	}
	var text strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text.WriteString(tc.Text)
		}
	}
	if !strings.Contains(text.String(), "container.list") {
		t.Errorf("find did not offer container.list: %.300s", text.String())
	}
	if n := len(f.Requests()); n != 0 {
		t.Errorf("find called Arcane %d times", n)
	}
}

// TestDestructive_NeedsConfirm checks the confirm envelope on every
// surface: without confirm nothing reaches Arcane; with it the DELETE goes
// out.
func TestDestructive_NeedsConfirm(t *testing.T) {
	f := fake(t)
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(t *testing.T) {
			cfg := config(f)
			cfg.Surface = surface
			rc := connect(t, cfg)
			before := len(f.Requests())
			res := call(t, rc.Caller, "container.delete", map[string]any{"containerId": "c1"}, false)
			if !res.IsError || !strings.Contains(res.Text, "confirm: true") {
				t.Errorf("unconfirmed delete answered %+v", res)
			}
			if n := len(f.Requests()) - before; n != 0 {
				t.Errorf("an unconfirmed destructive call reached Arcane (%d requests)", n)
			}
			res = call(t, rc.Caller, "container.delete", map[string]any{"containerId": "c1"}, true)
			if res.IsError {
				t.Fatalf("confirmed delete failed: %s", res.Text)
			}
			reqs := f.Requests()[before:]
			if len(reqs) != 1 || reqs[0].Method != http.MethodDelete || reqs[0].Path != "/api/agents/0/containers/c1" {
				t.Errorf("Arcane saw %+v, want one DELETE of c1", reqs)
			}
		})
	}
}

// TestSafeMode_PreviewsInsteadOfRunning checks safe mode from the
// environment and from the flag: a mutating call answers with the request
// it would send, as an error result without structured content (D59), a
// read still runs.
func TestSafeMode_PreviewsInsteadOfRunning(t *testing.T) {
	f := fake(t)
	for _, how := range []string{"env", "flag"} {
		t.Run(how, func(t *testing.T) {
			cfg := config(f)
			var args []string
			if how == "env" {
				cfg.SafeMode = true
			} else {
				args = []string{"--safe-mode"}
			}
			rc := connect(t, cfg, args...)
			before := len(arcaneCalls(f))
			res := call(t, rc.Caller, "container.delete", map[string]any{"containerId": "c1"}, true)
			if !res.IsError || res.Data != nil || !strings.Contains(res.Text, "**NOT EXECUTED.**") || !strings.Contains(res.Text, "- **Request**: `DELETE /api/agents/0/containers/c1`") {
				t.Errorf("safe-mode delete answered %+v", res)
			}
			if read := call(t, rc.Caller, "container.list", nil, false); read.IsError {
				t.Errorf("a read failed in safe mode: %s", read.Text)
			}
			calls := arcaneCalls(f)[before:]
			if len(calls) != 1 || calls[0].Method != http.MethodGet {
				t.Errorf("Arcane saw %+v, want only the read", calls)
			}
		})
	}
}

// TestReadOnly_WithholdsMutatingActions checks read-only mode from the
// environment and from the flag: a destructive action is neither listed nor
// runnable, a read still runs.
func TestReadOnly_WithholdsMutatingActions(t *testing.T) {
	f := fake(t)
	for _, how := range []string{"env", "flag"} {
		t.Run(how, func(t *testing.T) {
			cfg := config(f)
			cfg.Surface = "individual"
			var args []string
			if how == "env" {
				cfg.ReadOnly = true
			} else {
				args = []string{"--read-only"}
			}
			rc := connect(t, cfg, args...)
			names := toolNames(listTools(t, rc.Session))
			if slices.Contains(names, "arcane_container_delete") || !slices.Contains(names, "arcane_container_list") {
				t.Errorf("read-only tool list: delete listed=%v, list listed=%v",
					slices.Contains(names, "arcane_container_delete"), slices.Contains(names, "arcane_container_list"))
			}
			if res := call(t, rc.Caller, "container.list", nil, false); res.IsError {
				t.Errorf("a read failed in read-only mode: %s", res.Text)
			}
		})
	}
	t.Run("dynamic-execute", func(t *testing.T) {
		cfg := config(f)
		cfg.ReadOnly = true
		rc := connect(t, cfg)
		before := len(arcaneCalls(f))
		res := call(t, rc.Caller, "container.delete", map[string]any{"containerId": "c1"}, true)
		if !res.IsError || !strings.Contains(strings.ToLower(res.Text), "read-only") {
			t.Errorf("read-only execute of a destructive action answered %+v", res)
		}
		if n := len(arcaneCalls(f)) - before; n != 0 {
			t.Errorf("a withheld action reached Arcane (%d requests)", n)
		}
	})
}

// TestSession_RenewedAfter401 checks session authentication end to end:
// with only a username and password the server logs in, and when Arcane
// answers 401 (an expired token) it refreshes and replays the call once.
func TestSession_RenewedAfter401(t *testing.T) {
	f := fake(t)
	rc := connect(t, harness.ServerConfig{ArcaneURL: f.URL, Username: f.Username, Password: f.Password})
	if res := call(t, rc.Caller, "container.list", nil, false); res.IsError {
		t.Fatalf("first call: %s", res.Text)
	}
	if f.Logins() != 1 {
		t.Fatalf("logins = %d, want 1", f.Logins())
	}
	f.Expire()
	if res := call(t, rc.Caller, "container.list", nil, false); res.IsError {
		t.Fatalf("call after the token expired: %s", res.Text)
	}
	if f.Refreshes() != 1 || f.Logins() != 1 {
		t.Errorf("after a 401: refreshes = %d, logins = %d; want 1 and 1", f.Refreshes(), f.Logins())
	}
	var statuses []int
	for _, r := range arcaneCalls(f) {
		statuses = append(statuses, r.Status)
		if r.APIKey != "" || r.Bearer == "" {
			t.Errorf("a session request carried an API key or no bearer: %+v", r)
		}
	}
	if !slices.Equal(statuses, []int{200, 401, 200}) {
		t.Errorf("Arcane answered %v, want [200 401 200]", statuses)
	}
	t.Run("wrong-password", func(t *testing.T) {
		wrong := connect(t, harness.ServerConfig{ArcaneURL: f.URL, Username: f.Username, Password: "wrong"})
		res := call(t, wrong.Caller, "container.list", nil, false)
		if !res.IsError || !strings.Contains(res.Text, "401") && !strings.Contains(strings.ToLower(res.Text), "invalid username") {
			t.Errorf("a refused login answered %+v", res)
		}
	})
}
