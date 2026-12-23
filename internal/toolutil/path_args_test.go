// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

const dotRule = `A path argument names one resource, so no part of it between "/" or "\" may be "." or "..", written plainly or percent-encoded`

func TestRejectDotSegmentArg_Table(t *testing.T) {
	refused := map[string]string{
		"..":        `".."`,
		".":         `"."`,
		"a/../b":    `".."`,
		`a\..\b`:    `".."`,
		"a/./b":     `"."`,
		"%2e%2e":    `".." once percent-decoded`,
		"%2E%2e/x":  `".." once percent-decoded`,
		"%2e%2e%2f": `".." once percent-decoded`,
		"a%5C.%5cb": `"." once percent-decoded`,
	}
	for value, seg := range refused {
		err := toolutil.RejectDotSegmentArg("imageId", value)
		want := `parameter "imageId" has the segment ` + seg + ` (dot segment refused, nothing was sent to Arcane). ` + dotRule
		if err == nil || err.Error() != want || !errors.Is(err, arcane.ErrDotSegment) {
			t.Errorf("%q: err = %v\nwant %s", value, err, want)
		}
	}
	for _, value := range []string{"library/nginx:latest", "sha256:0123abcd", "v1.2", "..a", "a..b", "...", ".env", "%252e%252e"} {
		if err := toolutil.RejectDotSegmentArg("imageId", value); err != nil {
			t.Errorf("%q refused: %v", value, err)
		}
	}
}

func TestBuildRequest_DotSegmentPathArg_Refused(t *testing.T) {
	spec := opSpec(t, "get-image")
	for _, value := range []string{"..", ".", "a/../b", `a\..\b`, "%2e%2e", "%2E%2e/x", "%2e%2e%2f"} {
		_, err := toolutil.BuildRequest(&toolutil.Deps{EnvironmentID: "0"}, spec, map[string]any{"imageId": value})
		if !errors.Is(err, arcane.ErrDotSegment) || !strings.HasPrefix(err.Error(), `parameter "imageId" has the segment `) {
			t.Errorf("imageId %q: err = %v", value, err)
		}
	}
	allowed := map[string]string{
		"library/nginx:latest": "/agents/0/images/library%2Fnginx:latest",
		"sha256:0123abcd":      "/agents/0/images/sha256:0123abcd",
		"v1.2":                 "/agents/0/images/v1.2",
		"..a":                  "/agents/0/images/..a",
		"a..b":                 "/agents/0/images/a..b",
	}
	for value, path := range allowed {
		req, err := toolutil.BuildRequest(&toolutil.Deps{EnvironmentID: "0"}, spec, map[string]any{"imageId": value})
		if err != nil || req.Path != path {
			t.Errorf("imageId %q: path %q err %v, want %q", value, req.Path, err, path)
		}
	}
	// The default environment is a path argument too.
	_, err := toolutil.BuildRequest(&toolutil.Deps{EnvironmentID: ".."}, spec, map[string]any{"imageId": "x"})
	if !errors.Is(err, arcane.ErrDotSegment) || !strings.Contains(err.Error(), `"environmentId"`) {
		t.Fatalf("default environment: err = %v", err)
	}
}

func TestExecuteREST_DotSegmentPathArg_NothingSent(t *testing.T) {
	srv, deps := newArcaneServer(t, jsonHandler(200, `{"success":true}`))
	spec := opSpec(t, "remove-volume")
	_, err := toolutil.ExecuteREST(context.Background(), deps, spec, map[string]any{"volumeName": ".."})
	if !errors.Is(err, arcane.ErrDotSegment) {
		t.Fatalf("err = %v, want ErrDotSegment", err)
	}
	if srv.count() != 0 {
		t.Fatalf("%d requests reached Arcane", srv.count())
	}
}

func TestPathArgsError_OnlyGivenPathArguments(t *testing.T) {
	if err := (&toolutil.ActionSpec{}).PathArgsError(map[string]any{"x": ".."}); err != nil {
		t.Fatalf("no operation: %v", err)
	}
	spec := syntheticSpec(&openapi.Operation{ID: "op", Method: http.MethodGet, Path: "/a/{p}/{q}", Bindings: []openapi.Binding{
		{Property: "query", Wire: "query", In: openapi.InQuery},
		{Property: "p", Wire: "p", In: openapi.InPath},
		{Property: "q", Wire: "q", In: openapi.InPath},
	}})
	ok := []map[string]any{
		{"query": "..", "p": "x", "q": "y"},
		{"p": nil, "q": "v1.2"},
		{},
	}
	for _, args := range ok {
		if err := spec.PathArgsError(args); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
	err := spec.PathArgsError(map[string]any{"p": "x", "q": "%2E"})
	if !errors.Is(err, arcane.ErrDotSegment) || !strings.HasPrefix(err.Error(), `parameter "q" has the segment "." once percent-decoded`) {
		t.Fatalf("err = %v", err)
	}
	if err = spec.PathArgsError(map[string]any{"p": "..", "q": "."}); err == nil || !strings.HasPrefix(err.Error(), `parameter "p" has the segment ".."`) {
		t.Fatalf("first refusal: %v", err)
	}
}

// gatewaySafe reports the first problem D47 forbids in served text.
func gatewaySafe(t *testing.T, text string) {
	t.Helper()
	for _, r := range text {
		if (r < 0x20 && r != '\n') || r > 0x7e || r == ';' {
			t.Fatalf("served text has %q: %s", r, text)
		}
	}
}

// A dot-segment path argument is refused with the argument validation: no
// confirmation question, no safe-mode preview, nothing sent.
func TestDispatch_DotSegmentPathArg_RefusedAsInvalidArgs(t *testing.T) {
	srv, deps := newArcaneServer(t, jsonHandler(200, `{"success":true}`))
	spec := opSpec(t, "remove-volume")
	spec.ID, spec.Destructive = "volume.delete", true
	// The shape of ValidateArgs' refusal: "invalid params for X: <reason>. <hint>".
	want := `invalid params for volume.delete: parameter "volumeName" has the segment ".." (dot segment refused, nothing was sent to Arcane). ` + dotRule + ". " + spec.ParamsHint()
	if !strings.HasSuffix(want, "Required: volumeName. Accepted: environmentId, force, volumeName.") {
		t.Fatalf("hint: %s", want)
	}
	for _, policy := range []toolutil.Policy{{}, {SafeMode: true}, {DisableElicitation: true}} {
		for _, confirm := range []bool{false, true} {
			var log auditLog
			policy.Audit = log.options()
			res := toolutil.Dispatch(context.Background(), deps, policy, toolutil.Call{
				Spec: spec, Args: map[string]any{"volumeName": ".."}, Confirm: confirm,
				Request: &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "arcane_volume_delete"}},
			})
			text := resultText(t, res)
			if !res.IsError || text != want {
				t.Fatalf("policy %+v confirm %v: %s", policy, confirm, text)
			}
			gatewaySafe(t, text)
			rec := log.only(t)
			if rec["outcome"] != "refused" || rec["reason"] != "invalid_args" {
				t.Fatalf("audit %v", rec)
			}
		}
	}
	if srv.count() != 0 {
		t.Fatalf("%d requests reached Arcane", srv.count())
	}
}

// A path a handler builds by hand is refused by the client's own check, and
// the call is described and audited as an argument to correct.
func TestDispatch_HandlerBuiltDotPath_RefusedAsArgument(t *testing.T) {
	srv, deps := newArcaneServer(t, jsonHandler(200, `{"success":true}`))
	var runs atomic.Int32
	spec := &toolutil.ActionSpec{
		ID: "webhook.trigger", Domain: "webhook", Action: "trigger", Title: "Trigger", Description: "d",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{"token": map[string]any{"type": "string"}}},
		Handler: toolutil.RequestHandler(func(_ *toolutil.Deps, args map[string]any) (arcane.Request, error) {
			runs.Add(1)
			token, _ := args["token"].(string)
			return arcane.Request{Method: http.MethodPost, Path: "/webhooks/trigger/" + token}, nil
		}),
	}
	var log auditLog
	res := toolutil.Dispatch(context.Background(), deps, toolutil.Policy{Audit: log.options()}, toolutil.Call{Spec: spec, Args: map[string]any{"token": "%2e%2e"}})
	text := resultText(t, res)
	want := `webhook.trigger failed: arcane: dot segment refused, nothing was sent to Arcane: the request path has the segment ".." once percent-decoded` +
		"\nHint: correct the argument the request path is built from and repeat the call."
	if !res.IsError || text != want {
		t.Fatalf("text\n got %s\nwant %s", text, want)
	}
	gatewaySafe(t, text)
	if rec := log.only(t); rec["outcome"] != "refused" || rec["reason"] != "invalid_args" {
		t.Fatalf("audit %v", rec)
	}
	if runs.Load() != 1 || srv.count() != 0 {
		t.Fatalf("runs %d, requests %d", runs.Load(), srv.count())
	}
}

func TestDescribeError_DotSegment_ArgumentHint(t *testing.T) {
	spec := &toolutil.ActionSpec{ID: "image.get"}
	err := toolutil.RejectDotSegmentArg("imageId", "..")
	got := toolutil.DescribeError(spec, err, nil)
	if !strings.HasPrefix(got, `image.get failed: parameter "imageId" has the segment ".."`) ||
		!strings.HasSuffix(got, "\nHint: correct the argument the request path is built from and repeat the call.") {
		t.Fatalf("got %s", got)
	}
}
