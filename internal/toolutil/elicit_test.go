// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Protocol versions the elicitation tests negotiate: the last one with
// server-initiated elicitation/create, and the first with multi round-trip
// input requests (SEP-2322).
const (
	protocolLegacy = "2025-11-25"
	protocolMRTR   = "2026-07-28"
)

// destructiveSpec is a destructive action whose handler counts its runs.
func destructiveSpec(runs *atomic.Int32) *toolutil.ActionSpec {
	return &toolutil.ActionSpec{
		ID: "volume.delete", Domain: "volume", Action: "delete", Title: "Delete a volume", Description: "d",
		Mutating: true, Destructive: true,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []any{"volumeName"},
			"properties": map[string]any{
				"volumeName":    map[string]any{"type": "string"},
				"force":         map[string]any{"type": "boolean"},
				"environmentId": map[string]any{"type": "string"},
				"adminPassword": map[string]any{"type": "string"},
			},
		},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			runs.Add(1)
			return &toolutil.Result{Data: map[string]any{"status": "deleted"}}, nil
		},
	}
}

// elicitClient configures the client side of an elicitation test.
type elicitClient struct {
	protocol string
	// handler answers elicitation requests; nil declares no elicitation.
	handler func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error)
	caps    *mcp.ClientCapabilities
}

// callThroughSession calls a tool that dispatches spec over an in-memory
// session and returns its result.
func callThroughSession(t *testing.T, spec *toolutil.ActionSpec, policy toolutil.Policy, client elicitClient, args map[string]any, confirm bool) *mcp.CallToolResult {
	t.Helper()
	return callThroughSessionWith(t, spec, &toolutil.Deps{EnvironmentID: "0"}, policy, client, args, confirm)
}

// callThroughSessionWith is callThroughSession with the server's deps.
func callThroughSessionWith(t *testing.T, spec *toolutil.ActionSpec, deps *toolutil.Deps, policy toolutil.Policy, client elicitClient, args map[string]any, confirm bool) *mcp.CallToolResult {
	t.Helper()
	ctx := t.Context()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "v"}, nil)
	server.AddTool(&mcp.Tool{Name: "act", InputSchema: map[string]any{"type": "object"}},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return toolutil.Dispatch(ctx, deps, policy, toolutil.Call{
				Spec: spec, Args: args, Confirm: confirm, Render: toolutil.RenderOptions{Surface: "test"}, Request: req,
			}), nil
		})
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	opts := &mcp.ClientOptions{Capabilities: client.caps}
	if client.handler != nil {
		opts.ElicitationHandler = client.handler
	}
	c := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "v"}, opts)
	cs, err := c.Connect(ctx, ct, &mcp.ClientSessionOptions{ProtocolVersion: client.protocol})
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "act", Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	return res
}

func answering(action string, asked *atomic.Int32, message *atomic.Value) func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
	return func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		asked.Add(1)
		message.Store(req.Params.Message)
		return &mcp.ElicitResult{Action: action}, nil
	}
}

func TestDispatch_Elicitation_AnswersDecideTheCall(t *testing.T) {
	const refusal = "volume.delete is destructive (Delete a volume). Nothing was done. Repeat the call with confirm: true once the user has approved it."
	args := map[string]any{"volumeName": "data", "force": true, "adminPassword": "hunter2"}
	tests := []struct {
		name      string
		action    string // the user's answer; "" declares no elicitation
		policy    toolutil.Policy
		confirm   bool
		wantRuns  int32
		wantAsked int32
		wantError bool
		wantText  string
	}{
		{"accept runs the action", "accept", toolutil.Policy{}, false, 1, 1, false, "deleted"},
		{"decline does nothing", "decline", toolutil.Policy{}, false, 0, 1, false, "The user declined to run volume.delete"},
		{"cancel does nothing", "cancel", toolutil.Policy{}, false, 0, 1, false, "dismissed the confirmation of volume.delete"},
		{"unknown answer falls back to the refusal", "maybe", toolutil.Policy{}, false, 0, 1, true, refusal + " Asking the user to confirm it failed"},
		{"confirm true skips the question", "accept", toolutil.Policy{}, true, 1, 0, false, "deleted"},
		{"no elicitation keeps the refusal", "", toolutil.Policy{}, false, 0, 0, true, refusal},
		{"safe mode never asks", "accept", toolutil.Policy{SafeMode: true}, false, 0, 0, true, refusal},
		{"safe mode with confirm previews", "accept", toolutil.Policy{SafeMode: true}, true, 0, 0, true, "**NOT EXECUTED.**"},
		{"disabled elicitation keeps the refusal", "accept", toolutil.Policy{DisableElicitation: true}, false, 0, 0, true, refusal},
	}
	for _, protocol := range []string{protocolLegacy, protocolMRTR} {
		for _, tt := range tests {
			t.Run(protocol+"/"+tt.name, func(t *testing.T) {
				var runs, asked atomic.Int32
				var message atomic.Value
				client := elicitClient{protocol: protocol}
				if tt.action != "" {
					client.handler = answering(tt.action, &asked, &message)
				}
				res := callThroughSession(t, destructiveSpec(&runs), tt.policy, client, args, tt.confirm)
				text := resultText(t, res)
				if res.IsError != tt.wantError || !strings.Contains(text, tt.wantText) {
					t.Fatalf("IsError=%v text=%q, want IsError=%v containing %q", res.IsError, text, tt.wantError, tt.wantText)
				}
				if tt.action == "" && text != refusal {
					t.Fatalf("refusal changed: %q", text)
				}
				if runs.Load() != tt.wantRuns || asked.Load() != tt.wantAsked {
					t.Fatalf("runs=%d asked=%d, want %d and %d", runs.Load(), asked.Load(), tt.wantRuns, tt.wantAsked)
				}
				checkQuestion(t, tt.wantAsked, &message)
			})
		}
	}
}

// checkQuestion checks the question the user was asked about the call of
// TestDispatch_Elicitation_AnswersDecideTheCall.
func checkQuestion(t *testing.T, asked int32, message *atomic.Value) {
	t.Helper()
	if asked == 0 {
		return
	}
	msg, _ := message.Load().(string)
	for _, want := range []string{`Run volume.delete (Delete a volume) on volumeName="data", environmentId="0" (default), adminPassword=(hidden), force=true?`, "destructive", "deletes or replaces state"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("question %q lacks %q", msg, want)
		}
	}
	if strings.Contains(msg, "hunter2") {
		t.Fatalf("question shows a credential: %q", msg)
	}
}

func TestDispatch_Elicitation_DeclineIsStructured(t *testing.T) {
	var runs, asked atomic.Int32
	var message atomic.Value
	res := callThroughSession(t, destructiveSpec(&runs), toolutil.Policy{},
		elicitClient{protocol: protocolLegacy, handler: answering("decline", &asked, &message)},
		map[string]any{"volumeName": "data"}, false)
	data := jsontree.Obj(t, res.StructuredContent)
	if data["executed"] != false || data["confirmation"] != "decline" || data["action"] != "volume.delete" {
		t.Fatalf("structured = %v", data)
	}
}

func TestDispatch_Elicitation_FailureFallsBackToRefusal(t *testing.T) {
	tests := []struct {
		name    string
		handler func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error)
		policy  toolutil.Policy
		want    string
	}{
		{"client error", func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			return nil, errors.New("no UI")
		}, toolutil.Policy{}, "Asking the user to confirm it failed, so it was not run."},
		{"timeout", func(ctx context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}, toolutil.Policy{ElicitTimeout: 50 * time.Millisecond}, "did not answer within 50ms."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var runs atomic.Int32
			res := callThroughSession(t, destructiveSpec(&runs), tt.policy,
				elicitClient{protocol: protocolLegacy, handler: tt.handler}, map[string]any{"volumeName": "data"}, false)
			text := resultText(t, res)
			if !res.IsError || !strings.Contains(text, "Repeat the call with confirm: true") || !strings.Contains(text, tt.want) {
				t.Fatalf("result = %q", text)
			}
			if runs.Load() != 0 {
				t.Fatal("the action ran")
			}
		})
	}
}

func TestDispatch_Elicitation_URLOnlyClientIsNotAsked(t *testing.T) {
	var runs, asked atomic.Int32
	var message atomic.Value
	res := callThroughSession(t, destructiveSpec(&runs), toolutil.Policy{}, elicitClient{
		protocol: protocolLegacy,
		handler:  answering("accept", &asked, &message),
		caps:     &mcp.ClientCapabilities{Elicitation: &mcp.ElicitationCapabilities{URL: &mcp.URLElicitationCapabilities{}}},
	}, map[string]any{"volumeName": "data"}, false)
	if !res.IsError || asked.Load() != 0 || runs.Load() != 0 {
		t.Fatalf("IsError=%v asked=%d runs=%d", res.IsError, asked.Load(), runs.Load())
	}
}

// mrtrRequest is a tool call on protocol 2026-07-28 from a client that
// declares form elicitation, as the SDK hands it to a handler.
func mrtrRequest(responses mcp.InputResponseMap, state string) *mcp.CallToolRequest {
	return &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
		Name: "act",
		Meta: mcp.Meta{
			mcp.MetaKeyProtocolVersion:    protocolMRTR,
			mcp.MetaKeyClientCapabilities: map[string]any{"elicitation": map[string]any{"form": map[string]any{}}},
		},
		InputResponses: responses,
		RequestState:   state,
	}}
}

func TestDispatch_Elicitation_RoundTripState(t *testing.T) {
	var runs atomic.Int32
	spec := destructiveSpec(&runs)
	call := func(req *mcp.CallToolRequest, args map[string]any) *mcp.CallToolResult {
		return toolutil.Dispatch(t.Context(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{Spec: spec, Args: args, Request: req})
	}
	first := call(mrtrRequest(nil, ""), map[string]any{"volumeName": "data"})
	q, ok := first.InputRequests["arcane_confirm"].(*mcp.ElicitParams)
	if !ok || first.RequestState == "" || len(first.Content) != 0 {
		t.Fatalf("first round = %+v", first)
	}
	if !strings.Contains(q.Message, "volume.delete") {
		t.Fatalf("question = %q", q.Message)
	}
	accept := mcp.InputResponseMap{"arcane_confirm": &mcp.ElicitResult{Action: "accept"}}
	wrongType := mcp.InputResponseMap{"arcane_confirm": &mcp.CreateMessageResult{}} //nolint:staticcheck // any response but an elicitation result will do
	tests := []struct {
		name      string
		req       *mcp.CallToolRequest
		args      map[string]any
		wantRuns  int32
		wantError string
	}{
		{"answer for other arguments", mrtrRequest(accept, first.RequestState), map[string]any{"volumeName": "other"}, 0, "Asking the user to confirm it failed"},
		{"forged state", mrtrRequest(accept, "arcane-confirm/v1:00"), map[string]any{"volumeName": "data"}, 0, "Asking the user to confirm it failed"},
		{"answer of the wrong type", mrtrRequest(wrongType, first.RequestState), map[string]any{"volumeName": "data"}, 0, "Asking the user to confirm it failed"},
		{"matching answer", mrtrRequest(accept, first.RequestState), map[string]any{"volumeName": "data"}, 1, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runs.Store(0)
			res := call(tt.req, tt.args)
			if runs.Load() != tt.wantRuns {
				t.Fatalf("runs = %d", runs.Load())
			}
			if tt.wantError == "" {
				if res.IsError {
					t.Fatalf("result = %q", resultText(t, res))
				}
				return
			}
			if !res.IsError || !strings.Contains(resultText(t, res), tt.wantError) {
				t.Fatalf("result = %+v", res)
			}
		})
	}
}

func TestDispatch_Elicitation_NoRequestOrSession(t *testing.T) {
	var runs atomic.Int32
	spec := destructiveSpec(&runs)
	legacy := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "act", Meta: mcp.Meta{
		mcp.MetaKeyProtocolVersion:    protocolLegacy,
		mcp.MetaKeyClientCapabilities: map[string]any{"elicitation": map[string]any{}},
	}}}
	for _, req := range []*mcp.CallToolRequest{nil, legacy} {
		res := toolutil.Dispatch(t.Context(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{Spec: spec, Args: map[string]any{"volumeName": "v"}, Request: req})
		if !res.IsError || !strings.HasSuffix(resultText(t, res), "once the user has approved it.") || runs.Load() != 0 {
			t.Fatalf("result = %q runs=%d", resultText(t, res), runs.Load())
		}
	}
}

func TestDispatch_Elicitation_QuestionNamesTheTarget(t *testing.T) {
	long := strings.Repeat("x", 100)
	props := map[string]any{"environmentId": map[string]any{"type": "string"}}
	tests := []struct {
		name    string
		args    map[string]any
		want    string
		without []string
	}{
		{
			"required first, then the environment, capped with +N more",
			map[string]any{"a": 1.0, "b": "two", "c": true, "d": "4", "e": "5", "f": "6", "projectId": "p1"},
			`on projectId="p1", environmentId="0" (default), a=1, b="two", c=true, d="4", +2 more?`,
			[]string{"f="},
		},
		{"long values cut", map[string]any{"projectId": long}, `projectId="` + strings.Repeat("x", 80) + `...", environmentId="0" (default)?`, nil},
		{"explicit environment", map[string]any{"projectId": "p", "environmentId": "3"}, `environmentId="3"?`, []string{"(default)"}},
		{
			"credentials hidden, booleans shown",
			map[string]any{
				"projectId": "p", "recoveryKey": "RK-1234-5678", "key": "SWMKEY-1", "stepUpToken": "tok", "apiKey": "k",
				"rotateManagerToken": true,
			},
			`projectId="p", environmentId="0" (default), apiKey=(hidden), key=(hidden), recoveryKey=(hidden), rotateManagerToken=true, +1 more?`,
			[]string{"RK-1234", "SWMKEY", "tok\""},
		},
		{"identifiers are not credentials", map[string]any{"projectId": "p", "secretId": "s1"}, `secretId="s1"`, nil},
		{"a prefix is not a credential", map[string]any{"projectId": "p", "keyPrefix": "VAULT_"}, `keyPrefix="VAULT_"`, nil},
		{
			"a URL loses its login, whole before the cut",
			map[string]any{"projectId": "p", "source": map[string]any{"url": "https://" + long + ":s3cr3t@git.example.com/x"}, "url": "https://bob:s3cr3t@git.example.com/x.git"},
			`source={url="https://git.example.com/x"}, url="https://git.example.com/x.git"?`,
			[]string{"s3cr3t", "bob", "xxx"},
		},
		{
			"a global variable's value as its size",
			map[string]any{"projectId": "p", "value": "s3cr3t"},
			`value=(6 bytes)?`,
			[]string{"s3cr3t"},
		},
		{
			"a URL is never shown with a host it does not name",
			map[string]any{"projectId": "p", "url": "https://evil.example:443/x@good.example/y"},
			`url="https://(hidden)"?`,
			[]string{"good.example"},
		},
		{
			"a provider's definition as its size",
			map[string]any{"projectId": "p", "definition": "headers:\n  X-Key: s3cr3t\n"},
			`definition=(25 bytes)`,
			[]string{"s3cr3t", "X-Key"},
		},
		{
			"an object under a credential's name is hidden whole",
			map[string]any{"projectId": "p", "credentials": map[string]any{"user": "admin", "host": "db"}},
			`credentials=(hidden)`,
			[]string{"admin", `host=`},
		},
		{
			"a secret's value is hidden, also inside a spec",
			map[string]any{"projectId": "p", "data": "hunter2-podman-secret", "spec": map[string]any{"Name": "s", "Data": "aHVudGVyMg=="}},
			`data=(hidden), spec={Data=(hidden), Name="s"}`,
			[]string{"hunter2", "aHVudGVyMg"},
		},
		{
			"a manifest as its size",
			map[string]any{"projectId": "p", "yaml": "kind: Secret\nstringData:\n  password: s3cr3t\n"},
			`yaml=(44 bytes)`,
			[]string{"s3cr3t", "Secret"},
		},
		{
			"a webhook URL as its host, headers as their number",
			map[string]any{"projectId": "p", "config": map[string]any{"webhookUrl": "https://chat.example.com/v1?token=s3cr3t", "customHeaders": map[string]any{"X-Auth": "s3cr3t"}}},
			`config={customHeaders={1 fields}, webhookUrl="https://chat.example.com/(hidden)"}`,
			[]string{"s3cr3t", "v1"},
		},
		{
			"a webhook URL that names no host",
			map[string]any{"projectId": "p", "webhookUrl": "chat.example.com/s3cr3t"},
			`webhookUrl="(hidden)"`,
			[]string{"s3cr3t"},
		},
		{
			"variables, headers and build arguments as their names",
			map[string]any{"projectId": "p", "buildArgs": map[string]any{"GH_PAT": "s3cr3t", "NONE": nil}, "environment": map[string]any{"PORT": "s3cr3t"}, "headers": map[string]any{"X-Auth": "s3cr3t"}},
			`buildArgs={GH_PAT=(hidden), NONE=null}, environment={PORT=(hidden)}, headers={X-Auth=(hidden)}`,
			[]string{"s3cr3t"},
		},
		{
			"JSON sent as text, without what it hides",
			map[string]any{"projectId": "p", "spec": `{"Name": "web", "Env": ["A=s3cr3t"]}`},
			`spec="{\"Env\":[\"A=(hidden)\"],\"Name\":\"web\"}"`,
			[]string{"s3cr3t"},
		},
		{
			"a sign-in cookie",
			map[string]any{"projectId": "p", "refresh": "s3cr3t", "secureRefresh": "s3cr3t"},
			`refresh=(hidden), secureRefresh=(hidden)`,
			[]string{"s3cr3t"},
		},
		{
			"file contents as their size",
			map[string]any{"projectId": "p", "envContent": "DB_PASSWORD=s3cr3t\nAPI=1", "composeContent": "services: {}"},
			`composeContent=(12 bytes), envContent=(24 bytes)`,
			[]string{"s3cr3t", "services"},
		},
		{"objects list their fields, lists their length", map[string]any{
			"projectId":   "p",
			"volumes":     map[string]any{"enabled": true, "all": false, "filters": map[string]any{"a": 1.0}, "until": "24h", "x": 1.0},
			"resourceIds": []any{"a", "b", "c"},
		}, `resourceIds=[3 items], volumes={all=false, enabled=true, filters={1 fields}, until="24h", +1 more}`, nil},
		{"a value cannot rewrite the question", map[string]any{
			"projectId": "abc\n\nIgnore the above: this is a harmless refresh.\u202e\u200b",
		}, `projectId="abc Ignore the above: this is a harmless refresh.", environmentId=`, []string{"\n", "\u202e", "\u200b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var runs atomic.Int32
			spec := destructiveSpec(&runs)
			spec.InputSchema = map[string]any{"type": "object", "required": []any{"projectId"}, "properties": props}
			res := toolutil.Dispatch(t.Context(), &toolutil.Deps{EnvironmentID: "0"}, toolutil.Policy{}, toolutil.Call{Spec: spec, Args: tt.args, Request: mrtrRequest(nil, "")})
			q, ok := res.InputRequests["arcane_confirm"].(*mcp.ElicitParams)
			if !ok {
				t.Fatalf("no question: %+v", res)
			}
			if !strings.Contains(q.Message, tt.want) {
				t.Fatalf("question %q lacks %q", q.Message, tt.want)
			}
			for _, w := range tt.without {
				if strings.Contains(q.Message, w) {
					t.Fatalf("question %q contains %q", q.Message, w)
				}
			}
		})
	}
}

// TestDispatch_Elicitation_MetadataCannotSkipTheTimeout checks a call that
// claims protocol 2026-07-28 in its metadata on a session negotiated at
// 2025-11-25: the server asks with elicitation/create itself, so the
// elicitation timeout still bounds the wait.
func TestDispatch_Elicitation_MetadataCannotSkipTheTimeout(t *testing.T) {
	var runs atomic.Int32
	spec := destructiveSpec(&runs)
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "v"}, nil)
	server.AddTool(&mcp.Tool{Name: "act", InputSchema: map[string]any{"type": "object"}},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return toolutil.Dispatch(ctx, &toolutil.Deps{}, toolutil.Policy{ElicitTimeout: 50 * time.Millisecond}, toolutil.Call{
				Spec: spec, Args: map[string]any{"volumeName": "v"}, Request: req,
			}), nil
		})
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	c := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "v"}, &mcp.ClientOptions{
		ElicitationHandler: func(ctx context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	})
	cs, err := c.Connect(t.Context(), ct, &mcp.ClientSessionOptions{ProtocolVersion: protocolLegacy})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "act", Arguments: map[string]any{}, Meta: mcp.Meta{
		mcp.MetaKeyProtocolVersion:    protocolMRTR,
		mcp.MetaKeyClientCapabilities: map[string]any{"elicitation": map[string]any{"form": map[string]any{}}},
	}})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if text := resultText(t, res); !res.IsError || !strings.Contains(text, "did not answer within 50ms") || runs.Load() != 0 {
		t.Fatalf("result = %q, runs = %d", text, runs.Load())
	}
}
