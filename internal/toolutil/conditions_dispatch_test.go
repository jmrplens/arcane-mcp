// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

// Cases for the Dispatch conditions gobco reported as evaluated only one way,
// and the mutants gremlins reported as surviving (D48).

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// handlerSpec is a read action run by fn.
func handlerSpec(fn toolutil.Handler) *toolutil.ActionSpec {
	return &toolutil.ActionSpec{
		ID: "x.run", Domain: "x", Action: "run", Title: "Run", Description: "d",
		InputSchema: map[string]any{"type": "object"}, Handler: fn,
	}
}

func TestDescribeError_Unauthorized_NamesOnlyTheKeyParameter(t *testing.T) {
	spec := &toolutil.ActionSpec{ID: "x.pair", Domain: "x", Operation: &openapi.Operation{Path: "/x", Bindings: []openapi.Binding{
		{Property: "stepUpToken", In: openapi.InHeader, Wire: "X-Step-Up-Token"},
		{Property: "apiKey", In: openapi.InHeader, Wire: "X-API-Key"},
	}}}
	got := toolutil.DescribeError(spec, &arcane.APIError{Status: http.StatusUnauthorized}, nil)
	if !strings.Contains(got, "refused the apiKey parameter") || strings.Contains(got, "stepUpToken") {
		t.Fatalf("DescribeError = %q", got)
	}
}

func TestDescribeErrorWith_Unreachable_TheStatusReadItselfFailed(t *testing.T) {
	ae := &arcane.APIError{Status: 503, Message: "Agent is not connected"}
	got := toolutil.DescribeErrorWith(&toolutil.ActionSpec{ID: "environment.get", Domain: "environment"}, ae, toolutil.ErrorHints{})
	if !strings.Contains(got, "Check the environment with `environment.test` (it probes the connection), and retry") || strings.Contains(got, "`environment.get`") {
		t.Fatalf("DescribeErrorWith = %q", got)
	}
}

func TestDispatch_SafeModePreview_HidesCredentialParams(t *testing.T) {
	spec := handlerSpec(func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
		t.Error("safe mode ran the action")
		return &toolutil.Result{}, nil
	})
	spec.Mutating = true
	args := map[string]any{
		"apiKey": "k-123", "password": nil, "rotateToken": true,
		"items": []any{map[string]any{"secret": "s-456", "name": "n"}, "plain"},
	}
	res := toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{SafeMode: true}, toolutil.Call{Spec: spec, Args: args})
	params := jsontree.Obj(t, previewOf(t, res, &toolutil.Deps{}, spec, args), "params")
	if text := resultText(t, res); strings.Contains(text, "k-123") || strings.Contains(text, "s-456") || !strings.Contains(text, `"apiKey": "(hidden)"`) {
		t.Errorf("text = %q", text)
	}
	if params["apiKey"] != "(hidden)" || params["password"] != nil || params["rotateToken"] != true {
		t.Errorf("params = %v", params)
	}
	items := jsontree.Arr(t, params, "items")
	if first := jsontree.Obj(t, items[0]); first["secret"] != "(hidden)" || first["name"] != "n" || items[1] != "plain" {
		t.Errorf("items = %v", items)
	}
}

// A call whose own context ends before the action deadline is a request
// timeout, not the action deadline.
func TestDispatch_CallerDeadlineBeforeTheActionDeadline(t *testing.T) {
	var buf bytes.Buffer
	policy := toolutil.Policy{ActionTimeout: time.Hour, Audit: toolutil.AuditOptions{Logger: slog.New(slog.NewTextHandler(&buf, nil))}}
	spec := handlerSpec(func(ctx context.Context, _ *toolutil.Deps, _ *toolutil.ActionSpec, _ map[string]any) (*toolutil.Result, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	res := toolutil.Dispatch(ctx, &toolutil.Deps{}, policy, toolutil.Call{Spec: spec, Args: map[string]any{}})
	if !res.IsError || strings.Contains(resultText(t, res), "action deadline") {
		t.Fatalf("result = %q", resultText(t, res))
	}
	if !strings.Contains(buf.String(), "reason=request_timeout") {
		t.Errorf("audit = %s", buf.String())
	}
}

func TestDispatch_Audit_RequestWithoutParams_NoToolName(t *testing.T) {
	var buf bytes.Buffer
	policy := toolutil.Policy{Audit: toolutil.AuditOptions{Logger: slog.New(slog.NewTextHandler(&buf, nil))}}
	spec := handlerSpec(func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
		return &toolutil.Result{}, nil
	})
	toolutil.Dispatch(context.Background(), &toolutil.Deps{}, policy, toolutil.Call{Spec: spec, Args: map[string]any{}, Request: &mcp.CallToolRequest{}})
	if !strings.Contains(buf.String(), `tool=""`) || !strings.Contains(buf.String(), "outcome=ok") {
		t.Errorf("audit = %s", buf.String())
	}
}

func TestReadResponse_ProgressStream_PercentOnlyWithAWholeDetail(t *testing.T) {
	body := `{"id":"a","status":"Extracting","progressDetail":{"total":100}}
{"id":"b","status":"Extracting","progressDetail":{"current":5,"total":0}}
{"progressDetail":{"current":1,"total":2}}
{"id":"c","status":"Waiting","progressDetail":{"current":1}}
{"done":true}
`
	ctx, n := progressCtx(0)
	if _, err := readStream(ctx, body); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(n.messages(), "|"), "a Extracting|b Extracting|working|c Waiting|done|completed (5 event(s))"; got != want {
		t.Fatalf("messages = %q, want %q", got, want)
	}
}

func TestSchemaFor_UnsupportedType_Panics(t *testing.T) {
	defer func() {
		r := recover()
		if msg, _ := r.(string); !strings.Contains(msg, "toolutil: reflect schema of chan int") {
			t.Fatalf("recover = %v", r)
		}
	}()
	toolutil.SchemaFor[chan int]()
}

func TestDispatch_SafeModePreview_ActionWithoutTitle_HeadedByItsID(t *testing.T) {
	spec := handlerSpec(func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
		return &toolutil.Result{}, nil
	})
	spec.Mutating, spec.Title = true, ""
	res := toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{SafeMode: true}, toolutil.Call{Spec: spec, Args: map[string]any{}})
	if text := resultText(t, res); !strings.HasPrefix(text, "## Safe mode preview: x.run\n") {
		t.Fatalf("text = %q", text)
	}
}

// TestDescribeError_DestinationRefused: a request the endpoint mode's guard
// refused says nothing was sent and who decides (D56), and is not read as an
// Arcane answer.
func TestDescribeError_DestinationRefused(t *testing.T) {
	err := fmt.Errorf("arcane: GET /agents/0/containers: dial tcp 10.0.0.5:3552: %w", arcane.ErrDestinationRefused)
	got := toolutil.DescribeError(&toolutil.ActionSpec{ID: "container.list", Domain: "container"}, err, nil)
	if !strings.Contains(got, "nothing was sent") || !strings.Contains(got, "ARCANE_MCP_HTTP_ARCANE_NETWORKS") || strings.Contains(got, ";") {
		t.Fatalf("DescribeError = %q", got)
	}
}
