// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

// Cases for the elicitation conditions gobco reported as evaluated only one
// way, and the mutants gremlins reported as surviving (D48).

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// question returns the confirmation question Dispatch asks a 2026-07-28
// client for spec with args.
func question(t *testing.T, deps *toolutil.Deps, spec *toolutil.ActionSpec, args map[string]any) string {
	t.Helper()
	res := toolutil.Dispatch(t.Context(), deps, toolutil.Policy{}, toolutil.Call{Spec: spec, Args: args, Request: mrtrRequest(nil, "")})
	q, ok := res.InputRequests["arcane_confirm"].(*mcp.ElicitParams)
	if !ok {
		t.Fatalf("no question: %+v", res)
	}
	return q.Message
}

func TestElicitation_QuestionValueShapes(t *testing.T) {
	long := strings.Repeat("y", 201)
	tests := []struct {
		name    string
		args    map[string]any
		want    []string
		without []string
	}{
		{"a null argument is left out", map[string]any{"projectId": "p", "x": nil}, []string{`on projectId="p", environmentId="0" (default)?`}, []string{"x="}},
		{"a string of 201 bytes is its size", map[string]any{"projectId": "p", "note": long}, []string{"note=(201 bytes)"}, []string{"yyy"}},
		{"a string of 200 bytes is shown", map[string]any{"projectId": "p", "note": long[:200]}, []string{`note="` + long[:80] + `..."`}, []string{"bytes"}},
		{"an empty object", map[string]any{"projectId": "p", "o": map[string]any{}}, []string{"o={}"}, nil},
		{"a null field of an object", map[string]any{"projectId": "p", "spec": map[string]any{"a": nil}}, []string{"spec={a=null}"}, nil},
		{"Go integers as numbers", map[string]any{"projectId": "p", "n": 3, "m": int64(-4)}, []string{"m=-4, n=3"}, []string{`"3"`, `"-4"`}},
		{"another scalar quoted", map[string]any{"projectId": "p", "big": json.Number("12345678901234567890")}, []string{`big="12345678901234567890"`}, nil},
		{"a name ending in ID is an identifier", map[string]any{"projectId": "p", "keyID": "k-1"}, []string{`keyID="k-1"`}, []string{"(hidden)"}},
		{"a manifest is its size", map[string]any{"projectId": "p", "manifest": "kind: Secret"}, []string{"manifest=(12 bytes)"}, []string{"Secret"}},
		{
			"object keys: plain ones as they are, others quoted",
			map[string]any{"projectId": "p", "o": map[string]any{
				"Az_09-.": 1.0, "": 2.0, "a b": 3.0, "é": 4.0,
			}},
			[]string{`o={""=2, Az_09-.=1, "a b"=3, "é"=4}`},
			nil,
		},
		{
			"object keys past z, between Z and a, and below 0",
			map[string]any{"projectId": "p", "o": map[string]any{
				"a{": 1.0, "a[": 2.0, "a/": 3.0, "a:": 4.0,
			}},
			[]string{`o={"a/"=3, "a:"=4, "a["=2, "a{"=1}`},
			nil,
		},
		{
			"object keys just outside a-z and A-Z",
			map[string]any{"projectId": "p", "o": map[string]any{
				"a@": 1.0, "a`": 2.0, "aZ": 3.0, "a_b": 4.0,
			}},
			[]string{"o={\"a@\"=1, aZ=3, a_b=4, \"a`\"=2}"},
			nil,
		},
		{
			"object keys with - and . alone",
			map[string]any{"projectId": "p", "o": map[string]any{"a-b": 1.0, "a.b": 2.0}},
			[]string{"o={a-b=1, a.b=2}"},
			nil,
		},
		{
			"exactly six parameters are all shown",
			map[string]any{"projectId": "p", "b": "2", "c": "3", "d": "4", "e": "5"},
			[]string{`b="2", c="3", d="4", e="5"?`},
			[]string{"more"},
		},
		{
			"a value of exactly 80 characters is not cut",
			map[string]any{"projectId": strings.Repeat("z", 80)},
			[]string{`projectId="` + strings.Repeat("z", 80) + `",`},
			[]string{"..."},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var runs atomic.Int32
			spec := destructiveSpec(&runs)
			spec.InputSchema = map[string]any{"type": "object", "required": []any{"projectId"}, "properties": map[string]any{"environmentId": map[string]any{"type": "string"}}}
			msg := question(t, &toolutil.Deps{EnvironmentID: "0"}, spec, tt.args)
			for _, w := range tt.want {
				if !strings.Contains(msg, w) {
					t.Errorf("question %q lacks %q", msg, w)
				}
			}
			for _, w := range tt.without {
				if strings.Contains(msg, w) {
					t.Errorf("question %q contains %q", msg, w)
				}
			}
		})
	}
}

func TestElicitation_QuestionWithoutTarget(t *testing.T) {
	tests := []struct {
		name string
		deps *toolutil.Deps
		want string
	}{
		{"no arguments and no environment", &toolutil.Deps{EnvironmentID: "0"}, "Run volume.delete (Delete a volume)? This is destructive"},
		{"an environment the server has no deps for", nil, "Run volume.delete (Delete a volume)? This is destructive"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var runs atomic.Int32
			spec := destructiveSpec(&runs)
			props := map[string]any{}
			if tt.deps == nil {
				props["environmentId"] = map[string]any{"type": "string"}
			}
			spec.InputSchema = map[string]any{"type": "object", "properties": props}
			if msg := question(t, tt.deps, spec, map[string]any{}); !strings.HasPrefix(msg, tt.want) {
				t.Errorf("question = %q, want it to start %q", msg, tt.want)
			}
		})
	}
}

func TestElicitation_DeclaredModes_DecideWhetherToAsk(t *testing.T) {
	tests := []struct {
		name  string
		modes map[string]any
		asked bool
	}{
		{"form and URL", map[string]any{"form": map[string]any{}, "url": map[string]any{}}, true},
		{"form only", map[string]any{"form": map[string]any{}}, true},
		{"neither mode (forms, for compatibility)", map[string]any{}, true},
		{"URL only", map[string]any{"url": map[string]any{}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var runs atomic.Int32
			req := mrtrRequest(nil, "")
			req.Params.Meta[mcp.MetaKeyClientCapabilities] = map[string]any{"elicitation": tt.modes}
			res := toolutil.Dispatch(t.Context(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{Spec: destructiveSpec(&runs), Args: map[string]any{"volumeName": "v"}, Request: req})
			if _, asked := res.InputRequests["arcane_confirm"]; asked != tt.asked || runs.Load() != 0 {
				t.Fatalf("asked = %v, want %v (result %+v)", asked, tt.asked, res)
			}
		})
	}
}

func TestElicitation_NilAnswer_Fails(t *testing.T) {
	var runs atomic.Int32
	spec := destructiveSpec(&runs)
	args := map[string]any{"volumeName": "data"}
	first := toolutil.Dispatch(t.Context(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{Spec: spec, Args: args, Request: mrtrRequest(nil, "")})
	nilAnswer := mcp.InputResponseMap{"arcane_confirm": (*mcp.ElicitResult)(nil)}
	res := toolutil.Dispatch(t.Context(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{Spec: spec, Args: args, Request: mrtrRequest(nilAnswer, first.RequestState)})
	if !res.IsError || !strings.Contains(resultText(t, res), "Asking the user to confirm it failed") || runs.Load() != 0 {
		t.Fatalf("result = %+v runs=%d", res, runs.Load())
	}
}

// When the call's own context ends before the user answers, the question
// failed, but the server's elicitation timeout did not run out: the refusal
// says the question failed, not that the user took too long.
func TestElicitation_CallDeadlineBeforeTheTimeout_IsAFailureNotATimeout(t *testing.T) {
	var runs atomic.Int32
	spec := destructiveSpec(&runs)
	ctx := t.Context()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "v"}, nil)
	server.AddTool(&mcp.Tool{Name: "act", InputSchema: map[string]any{"type": "object"}},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
			defer cancel()
			return toolutil.Dispatch(short, &toolutil.Deps{}, toolutil.Policy{ElicitTimeout: time.Hour}, toolutil.Call{
				Spec: spec, Args: map[string]any{"volumeName": "v"}, Request: req,
			}), nil
		})
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	c := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "v"}, &mcp.ClientOptions{
		ElicitationHandler: func(ctx context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			<-ctx.Done() // never answers; the server gives up
			return nil, ctx.Err()
		},
	})
	cs, err := c.Connect(ctx, ct, &mcp.ClientSessionOptions{ProtocolVersion: protocolLegacy})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "act", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	text := resultText(t, res)
	if !res.IsError || !strings.Contains(text, "Asking the user to confirm it failed") || strings.Contains(text, "did not answer within") || runs.Load() != 0 {
		t.Fatalf("result = %q runs=%d", text, runs.Load())
	}
}
