// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func resultText(t *testing.T, r *mcp.CallToolResult) string {
	t.Helper()
	if len(r.Content) == 0 {
		t.Fatal("result has no content")
	}
	tc, ok := r.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content[0] = %T", r.Content[0])
	}
	return tc.Text
}

func TestDispatch_InvalidArgs_RejectedBeforeConfirmation(t *testing.T) {
	srv, deps := newArcaneServer(t, jsonHandler(200, `{"success":true}`))
	spec := opSpec(t, "delete-container")
	spec.Destructive = true
	res := toolutil.Dispatch(context.Background(), deps, toolutil.Policy{}, toolutil.Call{Spec: spec, Args: map[string]any{"bogus": 1}})
	text := resultText(t, res)
	if !res.IsError || !strings.Contains(text, "invalid params for test.delete_container") || !strings.Contains(text, "Required: containerId") {
		t.Fatalf("result = %q", text)
	}
	if strings.Contains(text, "confirm") {
		t.Fatalf("validation error mentions confirmation: %q", text)
	}
	if srv.count() != 0 {
		t.Fatal("Arcane was called")
	}
}

func TestDispatch_DestructiveWithoutConfirm_NeverRunsHandler(t *testing.T) {
	called := false
	spec := &toolutil.ActionSpec{
		ID: "volume.remove", Domain: "volume", Action: "remove", Title: "Remove a volume", Description: "d",
		Mutating: true, Destructive: true, InputSchema: map[string]any{"type": "object"},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			called = true
			return nil, nil //nolint:nilnil // Dispatch accepts a handler's (nil, nil) as an empty success; this test checks that normalization
		},
	}
	res := toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{SafeMode: true}, toolutil.Call{Spec: spec})
	text := resultText(t, res)
	if !res.IsError || !strings.Contains(text, "volume.remove is destructive (Remove a volume)") || !strings.Contains(text, "confirm: true") {
		t.Fatalf("result = %q", text)
	}
	if called {
		t.Fatal("handler ran without confirmation")
	}
	res = toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{Spec: spec, Confirm: true})
	if res.IsError || !called {
		t.Fatalf("confirmed call: IsError=%v called=%v", res.IsError, called)
	}
	if jsontree.Obj(t, res.StructuredContent)["status"] != "ok" {
		t.Fatalf("nil result not normalised: %v", res.StructuredContent)
	}
}

func TestDispatch_SafeMode_PreviewsResolvedRequest(t *testing.T) {
	srv, deps := newArcaneServer(t, jsonHandler(200, `{"success":true}`))
	deps.EnvironmentID = "5"
	tests := []struct {
		name        string
		spec        *toolutil.ActionSpec
		args        map[string]any
		wantRequest string
	}{
		{"generic operation", opSpec(t, "delete-container"), map[string]any{"containerId": "web/1"}, "DELETE /api/agents/5/containers/web%2F1"},
		{"hand-written handler", &toolutil.ActionSpec{
			ID: "container.exec", Domain: "container", Action: "exec", Title: "Exec", Description: "d", Mutating: true,
			Method: "GET", Path: "/agents/{id}/containers/{containerId}/exec", InputSchema: map[string]any{"type": "object"},
			Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
				return nil, errors.New("must not run")
			},
		}, map[string]any{}, "GET /api/agents/{id}/containers/{containerId}/exec"},
		{"unbuildable request", opSpec(t, "upload-chunk"), map[string]any{"kind": "image", "uploadId": "u", "index": 1}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := toolutil.Dispatch(context.Background(), deps, toolutil.Policy{SafeMode: true}, toolutil.Call{Spec: tt.spec, Args: tt.args, Confirm: true})
			data := previewOf(t, res, deps, tt.spec, tt.args)
			if tt.wantRequest != "" && !strings.Contains(resultText(t, res), "- **Request**: `"+tt.wantRequest+"`") {
				t.Fatalf("text lacks the request: %q", resultText(t, res))
			}
			if data["safeMode"] != true || data["executed"] != false || data["action"] != tt.spec.ID {
				t.Fatalf("preview = %v", data)
			}
			req, _ := data["request"].(string)
			if req != tt.wantRequest {
				t.Fatalf("request = %q, want %q", req, tt.wantRequest)
			}
		})
	}
	if srv.count() != 0 {
		t.Fatalf("safe mode reached Arcane %d times", srv.count())
	}
}

func TestDispatch_SafeModeReadOnlyAction_Executes(t *testing.T) {
	srv, deps := newArcaneServer(t, jsonHandler(200, `{"success":true,"data":[{"id":"a"}]}`))
	res := toolutil.Dispatch(context.Background(), deps, toolutil.Policy{SafeMode: true}, toolutil.Call{Spec: opSpec(t, "list-containers")})
	if res.IsError || srv.count() != 1 {
		t.Fatalf("IsError=%v hits=%d", res.IsError, srv.count())
	}
	if !strings.Contains(resultText(t, res), "1 item(s)") {
		t.Fatalf("text = %q", resultText(t, res))
	}
}

func TestDispatch_ExtraContent_Appended(t *testing.T) {
	blob := &mcp.EmbeddedResource{Resource: &mcp.ResourceContents{URI: "arcane://download/x", Blob: []byte{1}}}
	spec := &toolutil.ActionSpec{
		ID: "a.b", Domain: "a", Action: "b", InputSchema: map[string]any{"type": "object"},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			return &toolutil.Result{Extra: []mcp.Content{blob}}, nil
		},
	}
	res := toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{Spec: spec})
	got, isRes := res.Content[len(res.Content)-1].(*mcp.EmbeddedResource)
	if len(res.Content) != 2 || !isRes || got.Resource != blob.Resource || got.Annotations == nil || got.Annotations.Audience[0] != "user" {
		t.Fatalf("content = %v", res.Content)
	}
	if m, ok := res.StructuredContent.(map[string]any); !ok || len(m) != 0 {
		t.Fatalf("structured = %v, want empty object", res.StructuredContent)
	}
}

func TestDispatch_APIErrors_DescribedWithHints(t *testing.T) {
	listFor := func(domain string) string { return domain + ".list" }
	tests := []struct {
		name    string
		status  int
		body    string
		listFor func(string) string
		want    []string
		notWant string
	}{
		{"401", 401, `{"title":"Unauthorized"}`, listFor, []string{"401 Unauthorized", "Check ARCANE_API_KEY"}, ""},
		{"403", 403, `{"title":"Forbidden"}`, listFor, []string{"role.user_assignments_set"}, ""},
		{"404 with list action", 404, `{"title":"Not Found"}`, listFor, []string{"does not exist. Use test.list to find valid IDs."}, ""},
		{"404 without finder", 404, `{"title":"Not Found"}`, nil, []string{"does not exist."}, "use "},
		{"404 list is self", 404, `{"title":"Not Found"}`, func(string) string { return "test.get_image" }, []string{"does not exist."}, "use "},
		{"422", 422, `{"title":"Unprocessable Entity","errors":[{"message":"bad","location":"path.imageId"}]}`, nil, []string{"path.imageId: bad", "Required: imageId.", "Accepted: environmentId, imageId."}, ""},
		{"400", 400, `{"title":"Bad Request"}`, nil, []string{"Accepted: environmentId, imageId."}, ""},
		{"500 no hint", 500, `{"title":"Internal Server Error"}`, listFor, []string{"test.get_image failed: arcane: GET /agents/0/images/x: 500"}, "Hint"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, deps := newArcaneServer(t, jsonHandler(tt.status, tt.body))
			spec := opSpec(t, "get-image")
			res := toolutil.Dispatch(context.Background(), deps, toolutil.Policy{}, toolutil.Call{Spec: spec, Args: map[string]any{"imageId": "x"}, ListActionFor: tt.listFor})
			text := resultText(t, res)
			if !res.IsError {
				t.Fatalf("not an error: %q", text)
			}
			for _, w := range tt.want {
				if !strings.Contains(text, w) {
					t.Errorf("text %q missing %q", text, w)
				}
			}
			if tt.notWant != "" && strings.Contains(text, tt.notWant) {
				t.Errorf("text %q contains %q", text, tt.notWant)
			}
		})
	}
}

func TestDescribeError_NonAPIError_NoHint(t *testing.T) {
	spec := &toolutil.ActionSpec{ID: "a.b"}
	got := toolutil.DescribeError(spec, fmt.Errorf("wrapped: %w", errors.New("dial failed")), nil)
	if got != "a.b failed: wrapped: dial failed" {
		t.Fatalf("DescribeError = %q", got)
	}
	got = toolutil.DescribeError(spec, fmt.Errorf("ctx: %w", &arcane.APIError{Method: "GET", Path: "/x", Status: http.StatusUnauthorized}), nil)
	if !strings.Contains(got, "Hint: Arcane rejected the credentials") {
		t.Fatalf("wrapped API error not recognized: %q", got)
	}
}

func TestToolResult_NilResult_StatusOK(t *testing.T) {
	res := toolutil.ToolResult(&toolutil.ActionSpec{ID: "a.b"}, nil)
	if jsontree.Obj(t, res.StructuredContent)["status"] != "ok" || res.IsError {
		t.Fatalf("res = %+v", res)
	}
}

func TestErrorResult(t *testing.T) {
	res := toolutil.ErrorResult("boom")
	if !res.IsError || resultText(t, res) != "boom" {
		t.Fatalf("res = %+v", res)
	}
}

// A safe-mode preview, which a client may show or log, hides credential
// values in the echoed parameters and in the request body, as the
// confirmation question does.
func TestDispatch_SafeMode_PreviewHidesCredentials(t *testing.T) {
	_, deps := newArcaneServer(t, jsonHandler(200, `{"success":true}`))
	for _, tc := range []struct {
		op   string
		args map[string]any
		leak string
	}{
		{"update-podman-secret", map[string]any{"secretId": "s", "data": "hunter2-podman", "labels": map[string]any{"a": "b"}}, "hunter2"},
		{"change-password", map[string]any{"currentPassword": "old-pw-123", "newPassword": "new-pw-456"}, "-pw-"},
	} {
		t.Run(tc.op, func(t *testing.T) {
			spec := opSpec(t, tc.op)
			res := toolutil.Dispatch(context.Background(), deps, toolutil.Policy{SafeMode: true}, toolutil.Call{Spec: spec, Args: tc.args, Confirm: true})
			raw, err := json.Marshal(previewOf(t, res, deps, spec, tc.args))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), tc.leak) || strings.Contains(resultText(t, res), tc.leak) {
				t.Fatalf("preview leaks %q: %s", tc.leak, raw)
			}
			if !strings.Contains(string(raw), "(hidden)") {
				t.Fatalf("preview hides nothing: %s", raw)
			}
			if tc.op == "update-podman-secret" && !strings.Contains(string(raw), `\"labels\":{\"a\":\"b\"}`) {
				t.Fatalf("preview body lost the non-secret fields: %s", raw)
			}
		})
	}
}

// previewOf checks that res is a safe-mode preview, an error result with
// the NOT EXECUTED line and no structured content (D59), and returns what
// the preview of spec called with args says (toolutil.PreviewData).
func previewOf(t *testing.T, res *mcp.CallToolResult, deps *toolutil.Deps, spec *toolutil.ActionSpec, args map[string]any) map[string]any {
	t.Helper()
	text := resultText(t, res)
	if !res.IsError || res.StructuredContent != nil || !strings.Contains(text, "**NOT EXECUTED.**") {
		t.Fatalf("not a preview (IsError %v, structured %v): %q", res.IsError, res.StructuredContent, text)
	}
	if args == nil {
		args = map[string]any{}
	}
	return toolutil.PreviewData(deps, spec, args)
}
