// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package individual_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/individual"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// outputSession serves the individual surface under policy (output
// schemas on unless it turns them off), in front of a fake Arcane whose container list answers body, logging to log.
func outputSession(t *testing.T, policy toolutil.Policy, body string, log *bytes.Buffer) *mcp.ClientSession {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	client, err := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	policy.Audit.Logger = slog.New(slog.NewJSONHandler(log, nil))
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	if err = individual.Register(server, cat, &toolutil.Deps{Client: client, EnvironmentID: "0"}, policy); err != nil {
		t.Fatal(err)
	}
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cs.Close()
		_ = ss.Wait()
	})
	return cs
}

func toolsByName(t *testing.T, cs *mcp.ClientSession) map[string]*mcp.Tool {
	t.Helper()
	out := map[string]*mcp.Tool{}
	for tool, err := range cs.Tools(context.Background(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		out[tool.Name] = tool
	}
	return out
}

// TestOutputSchema_DeclaredOnEveryTool: every tool declares its action's
// schema with an object root, handlers, downloads and streams included, in
// safe mode too (a preview answers IsError); with the setting off, none
// does.
func TestOutputSchema_DeclaredOnEveryTool(t *testing.T) {
	var log bytes.Buffer
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, policy := range []toolutil.Policy{{}, {SafeMode: true}} {
		listed := toolsByName(t, outputSession(t, policy, `{}`, &log))
		if len(listed) != cat.Len() {
			t.Fatalf("%d tools, want %d", len(listed), cat.Len())
		}
		for name, tool := range listed {
			if schema, ok := tool.OutputSchema.(map[string]any); !ok || schema["type"] != "object" {
				t.Errorf("safe mode %t: %s output schema %v", policy.SafeMode, name, tool.OutputSchema)
			}
		}
		exec, _ := listed["arcane_container_exec"].OutputSchema.(map[string]any)
		props, _ := exec["properties"].(map[string]any)
		if _, ok := props["exitCode"]; !ok {
			t.Errorf("container.exec's schema is not the exec window's: %v", exec)
		}
	}
	for name, tool := range toolsByName(t, outputSession(t, toolutil.Policy{NoOutputSchemas: true}, `{}`, &log)) {
		if tool.OutputSchema != nil {
			t.Errorf("%s declares an output schema with ARCANE_MCP_OUTPUT_SCHEMAS=off", name)
		}
	}
}

// TestRegister_RefusesAnActionWithoutAnOutputSchema: projecting an action
// that declares none fails and adds no tool, unless output schemas are off.
func TestRegister_RefusesAnActionWithoutAnOutputSchema(t *testing.T) {
	cat, err := actioncatalog.Build([]toolutil.ActionSpec{{
		ID: "x.get", Domain: "x", Action: "get", OperationID: "op-get", Title: "Get x", Description: "Get x",
		InputSchema: map[string]any{"type": "object"},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			return &toolutil.Result{}, nil
		},
	}}, actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	err = individual.Register(server, cat, &toolutil.Deps{}, toolutil.Policy{})
	if err == nil || err.Error() != `individual tool "arcane_x_get" output schema is required` {
		t.Fatalf("Register = %v", err)
	}
	if err = individual.Register(server, cat, &toolutil.Deps{}, toolutil.Policy{NoOutputSchemas: true}); err != nil {
		t.Fatalf("with output schemas off: %v", err)
	}
	spec, _ := cat.Lookup("x.get")
	if schema, offErr := individual.OutputSchema(spec, toolutil.Policy{NoOutputSchemas: true}); schema != nil || offErr != nil {
		t.Fatalf("OutputSchema off = %v, %v", schema, offErr)
	}
}

func callList(t *testing.T, cs *mcp.ClientSession) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "arcane_container_list"})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("the call failed: %+v", res.Content)
	}
	return res
}

func allText(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

// TestOutputSchema_MisfitIsConformedAndKeptInTheText: a value of the wrong
// type is sent as null in structuredContent, the call still succeeds, the
// text names the pointer with Arcane's original value, and a warning is
// logged. A fitting result is left alone.
func TestOutputSchema_MisfitIsConformedAndKeptInTheText(t *testing.T) {
	var log bytes.Buffer
	cs := outputSession(t, toolutil.Policy{}, `{"success": true, "data": [{"id": "c1", "names": "not-a-list", "created": "yesterday"}]}`, &log)
	res := callList(t, cs)
	data, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"names":null`) || !strings.Contains(string(data), `"created":null`) || !strings.Contains(string(data), `"id":"c1"`) {
		t.Fatalf("structuredContent %s: want names and created null, id kept", data)
	}
	text := allText(res)
	for _, want := range []string{"**Output schema:** 2 part(s) of Arcane's answer do not match this tool's output schema", "```json", `"/items/0/created": "yesterday"`, `"/items/0/names": "not-a-list"`} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
	if !strings.Contains(log.String(), `"msg":"result does not fit the tool's output schema`) || !strings.Contains(log.String(), `"action":"container.list"`) {
		t.Errorf("no warning logged:\n%s", log.String())
	}

	log.Reset()
	fits := callList(t, outputSession(t, toolutil.Policy{}, `{"success": true, "data": [{"id": "c1", "names": ["web"]}]}`, &log))
	if strings.Contains(allText(fits), "Output schema") || strings.Contains(log.String(), "does not fit") {
		t.Errorf("a fitting result was adjusted:\n%s\n%s", allText(fits), log.String())
	}
}

// TestOutputSchema_NoteIsCapped: past the pointer limit the note says how
// many it lists, and a long original value is cut.
func TestOutputSchema_NoteIsCapped(t *testing.T) {
	var items []string
	for range 30 {
		items = append(items, `{"names": "`+strings.Repeat("x", 300)+`"}`)
	}
	var log bytes.Buffer
	res := callList(t, outputSession(t, toolutil.Policy{}, `{"success": true, "data": [`+strings.Join(items, ",")+`]}`, &log))
	text := allText(res)
	if !strings.Contains(text, "30 part(s)") || !strings.Contains(text, "(the first 20)") || !strings.Contains(text, "... (cut at 4000 bytes)") {
		t.Fatalf("note not capped:\n%s", text)
	}
}

// TestOutputSchema_OffLeavesTheValue: with output schemas off a misfit is
// sent as Arcane sent it, with no note and no warning.
func TestOutputSchema_OffLeavesTheValue(t *testing.T) {
	var log bytes.Buffer
	res := callList(t, outputSession(t, toolutil.Policy{NoOutputSchemas: true}, `{"success": true, "data": [{"id": "c1", "names": "not-a-list"}]}`, &log))
	data, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"names":"not-a-list"`) || strings.Contains(allText(res), "Output schema") || strings.Contains(log.String(), "does not fit") {
		t.Fatalf("the value was adjusted: %s\n%s\n%s", data, allText(res), log.String())
	}
}
