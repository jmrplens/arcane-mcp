// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package resources

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// The tests in this file close the conditions gobco showed evaluated one way
// only and the mutants gremlins showed living (make coverage-conditions /
// coverage-mutants PKG=./internal/resources).

// An empty value in a redacted position has nothing to hide: it is kept as
// it is and adds no path to the note, whatever its shape.
func TestRedact_EmptyValuesInRedactedPositions_KeptWithoutANote(t *testing.T) {
	tests := []struct {
		name  string
		value map[string]any
	}{
		{"empty list where an object of labels belongs", map[string]any{"labels": []any{}}},
		{"empty object where a command belongs", map[string]any{"config": map[string]any{"cmd": map[string]any{}}}},
		{"empty list where a command belongs", map[string]any{"config": map[string]any{"cmd": []any{}}}},
		{"empty string where a command belongs", map[string]any{"config": map[string]any{"cmd": ""}}},
		{"null where a command belongs", map[string]any{"config": map[string]any{"cmd": nil}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := redact("container.get", tt.value)
			if _, noted := got[RedactedKey]; noted {
				t.Errorf("redact = %v: an empty value gained a note", got)
			}
			if !reflect.DeepEqual(got, tt.value) {
				t.Errorf("redact = %v, want %v unchanged", got, tt.value)
			}
		})
	}
	// The same position holding something is replaced, so the cases above
	// pass for the emptiness and not for the position.
	got := redact("container.get", map[string]any{"config": map[string]any{"cmd": map[string]any{"k": "v"}}})
	if cfg, _ := got["config"].(map[string]any); cfg["cmd"] != Marker("container.get") {
		t.Errorf("a non-empty command object = %v, want the marker", got)
	}
}

func TestRun_DepsWithoutClient_InternalError(t *testing.T) {
	spec := &toolutil.ActionSpec{ID: "x.get", Domain: "x", Action: "get", InputSchema: map[string]any{"type": "object"}}
	r := &reader{res: DataResource{URI: "arcane://x", Action: "x.get"}, spec: spec, deps: &toolutil.Deps{}}
	_, err := r.read(context.Background(), &mcp.ReadResourceRequest{Params: &mcp.ReadResourceParams{URI: "arcane://x"}})
	if werr, ok := errors.AsType[*jsonrpc.Error](err); !ok || werr.Code != jsonrpc.CodeInternalError || werr.Message != "this server has no Arcane client" {
		t.Fatalf("err = %v", err)
	}
}

func TestRun_NilResult_EmptyObject(t *testing.T) {
	spec := &toolutil.ActionSpec{
		ID: "x.get", Domain: "x", Action: "get", InputSchema: map[string]any{"type": "object"},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			return nil, nil //nolint:nilnil // a nil result is the case under test
		},
	}
	r := &reader{res: DataResource{URI: "arcane://x", Action: "x.get"}, spec: spec, deps: testDeps(t, "http://127.0.0.1:1", "k")}
	got, err := r.read(context.Background(), &mcp.ReadResourceRequest{Params: &mcp.ReadResourceParams{URI: "arcane://x"}})
	if err != nil || got.Contents[0].Text != "{}" {
		t.Fatalf("read = %+v, %v", got, err)
	}
}

func TestErrorData_StatusOnlyWhenThereIsOne(t *testing.T) {
	tests := []struct {
		status int
		want   string
	}{
		{0, `{"uri":"arcane://x"}`},
		{404, `{"status":404,"uri":"arcane://x"}`},
	}
	for _, tt := range tests {
		if got := string(errorData("arcane://x", tt.status)); got != tt.want {
			t.Errorf("errorData(%d) = %s, want %s", tt.status, got, tt.want)
		}
	}
}
