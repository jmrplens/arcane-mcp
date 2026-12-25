// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

// Cases for conditions gobco reported as evaluated only one way, and for
// mutants gremlins reported as surviving (make coverage-conditions /
// coverage-mutants PKG=./internal/toolutil).

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func TestActionSpecValidate_IDCharacters_Classified(t *testing.T) {
	tests := []struct {
		name, domain, action string
		wantErr              bool
	}{
		{"digit", "container2", "list", false},
		{"range ends", "zone09", "list", false},
		{"underscore", "container", "list_all", false},
		{"above z", "contain~er", "list", true},
		{"between 9 and a", "contain:er", "list", true},
		{"below 0", "contain er", "list", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := validSpec()
			s.Domain, s.Action, s.ID = tt.domain, tt.action, tt.domain+"."+tt.action
			err := s.Validate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate(%q) = %v, wantErr %v", s.ID, err, tt.wantErr)
			}
			if tt.wantErr && !strings.Contains(err.Error(), "only lowercase letters") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestActionSpecValidate_DestructiveAndMutating_Valid(t *testing.T) {
	s := validSpec()
	s.Mutating, s.Destructive = true, true
	if err := s.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestDispatch_SafeModePreview_QueryAndBody(t *testing.T) {
	_, deps := newArcaneServer(t, jsonHandler(200, `{"success":true}`))
	long := strings.Repeat("x", 2100)
	tests := []struct {
		name                string
		spec                *toolutil.ActionSpec
		args                map[string]any
		wantQuery, wantBody string
	}{
		{
			"query without body", opSpec(t, "delete-container"),
			map[string]any{"containerId": "c1", "force": true},
			"force=true", "",
		},
		{
			"short JSON body", opSpec(t, "create-system-backup"),
			map[string]any{"destination": "d"},
			"", `{"destination":"d"}`,
		},
		{
			"long JSON body truncated", opSpec(t, "create-system-backup"),
			map[string]any{"destination": long},
			"", `{"destination":"` + long[:2000-len(`{"destination":"`)] + "...",
		},
		{
			"JSON body of exactly 2000 bytes kept whole", opSpec(t, "create-system-backup"),
			map[string]any{"destination": long[:1982]},
			"", `{"destination":"` + long[:1982] + `"}`,
		},
		{
			"octet-stream body not shown", opSpec(t, "upload-chunk"),
			map[string]any{"kind": "image", "uploadId": "u", "index": float64(1), "content": "raw"},
			"", "",
		},
		{
			"no route known", &toolutil.ActionSpec{
				ID: "x.run", Domain: "x", Action: "run", Title: "Run", Description: "d", Mutating: true,
				InputSchema: map[string]any{"type": "object"},
				Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
					return &toolutil.Result{}, nil
				},
			}, map[string]any{}, "", "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.spec.Destructive = false
			tt.spec.Mutating = true
			res := toolutil.Dispatch(context.Background(), deps, toolutil.Policy{SafeMode: true}, toolutil.Call{Spec: tt.spec, Args: tt.args})
			data := previewOf(t, res, deps, tt.spec, tt.args)
			q, hasQ := data["query"]
			if (tt.wantQuery != "") != hasQ || (hasQ && q != tt.wantQuery) {
				t.Errorf("query = %v (present %v), want %q", q, hasQ, tt.wantQuery)
			}
			b, hasB := data["body"]
			if (tt.wantBody != "") != hasB || (hasB && b != tt.wantBody) {
				t.Errorf("body = %v (present %v), want %q", b, hasB, tt.wantBody)
			}
			if tt.spec.Operation == nil && tt.spec.Method == "" {
				if _, ok := data["request"]; ok {
					t.Errorf("request = %v for an action with no route", data["request"])
				}
			}
		})
	}
}

func TestDescribeError_NotFound_ListHintOnlyWhenUseful(t *testing.T) {
	spec := &toolutil.ActionSpec{ID: "container.list", Domain: "container"}
	err := &arcane.APIError{Status: http.StatusNotFound}
	tests := []struct {
		name    string
		listFor func(string) string
		want    string
	}{
		{"no finder", nil, "does not exist."},
		{"finder knows nothing", func(string) string { return "" }, "does not exist."},
		{"finder names the failing action", func(string) string { return "container.list" }, "does not exist."},
		{"finder names another action", func(string) string { return "container.list_all" }, "does not exist. Use container.list_all to find valid IDs."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := toolutil.DescribeError(spec, err, tt.listFor)
			if !strings.HasSuffix(got, tt.want) {
				t.Fatalf("DescribeError = %q, want suffix %q", got, tt.want)
			}
		})
	}
}

func TestBuildRequest_NoEnvironmentAnywhere_MissingParameter(t *testing.T) {
	_, err := toolutil.BuildRequest(&toolutil.Deps{}, opSpec(t, "list-containers"), map[string]any{})
	if err == nil || !strings.Contains(err.Error(), `missing required parameter "environmentId"`) {
		t.Fatalf("err = %v", err)
	}
}

func TestBuildRequest_JSONBodyShapes(t *testing.T) {
	tests := []struct {
		name     string
		op       string
		args     map[string]any
		wantBody string
		wantCT   string
	}{
		{"required body left empty is sent as an object", "update-api-key", map[string]any{"id": "k1"}, `{}`, "application/json"},
		{"optional body left empty is not sent", "build-project-images", map[string]any{"projectId": "p"}, ``, ""},
		{"whole body passed as null is sent as null", "prune-images", map[string]any{"body": nil}, `null`, "application/json"},
		{"nil query value is skipped", "delete-container", map[string]any{"containerId": "c", "force": nil}, ``, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := toolutil.BuildRequest(&toolutil.Deps{EnvironmentID: "0"}, opSpec(t, tt.op), tt.args)
			if err != nil {
				t.Fatalf("BuildRequest: %v", err)
			}
			if string(req.Body) != tt.wantBody || req.ContentType != tt.wantCT {
				t.Fatalf("body = %q (%q), want %q (%q)", req.Body, req.ContentType, tt.wantBody, tt.wantCT)
			}
			if tt.op == "delete-container" && req.Query != nil {
				t.Fatalf("query = %v, want none", req.Query)
			}
		})
	}
}

func TestBuildRequest_UnknownLocations_Ignored(t *testing.T) {
	op := &openapi.Operation{
		ID: "synthetic", Method: http.MethodPost, Path: "/things",
		BodyContentType: "text/plain",
		Bindings:        []openapi.Binding{{Property: "x", In: "matrix", Wire: "x"}},
	}
	req, err := toolutil.BuildRequest(&toolutil.Deps{}, syntheticSpec(op), map[string]any{"x": "v"})
	if err != nil {
		t.Fatalf("BuildRequest: %v", err)
	}
	if req.Path != "/things" || req.Body != nil || req.ContentType != "" || req.Query != nil || len(req.Header) != 0 {
		t.Fatalf("req = %+v, want the bare route", req)
	}
}

func TestExecuteREST_NonJSONResponse_StreamsAndReadsDownload(t *testing.T) {
	_, deps := newArcaneServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("log line\n"))
	})
	res, err := toolutil.ExecuteREST(context.Background(), deps, opSpec(t, "download-container-logs"), map[string]any{"containerId": "c"})
	if err != nil {
		t.Fatalf("ExecuteREST: %v", err)
	}
	if res.Data["content"] != "log line\n" || res.Data["contentType"] != "text/plain" {
		t.Fatalf("data = %v", res.Data)
	}
}

func TestReadResponse_Cookies_DeletionsAndCollisions(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		setCookies []string
		want       any
	}{
		{"only deletions", `{"success":true,"data":{"a":1}}`, []string{"s=; Max-Age=0"}, nil},
		{"value kept beside a deletion", `{"success":true,"data":{"a":1}}`, []string{"s=; Max-Age=0", "t=v"}, map[string]any{"t": "v"}},
		{"payload already has cookies", `{"success":true,"data":{"cookies":"mine"}}`, []string{"t=v"}, "mine"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := response(200, "application/json", tt.body)
			defer func() { _ = resp.Body.Close() }()
			for _, c := range tt.setCookies {
				resp.Header.Add("Set-Cookie", c)
			}
			res, err := toolutil.ReadResponse(context.Background(), nil, resp)
			if err != nil {
				t.Fatalf("ReadResponse: %v", err)
			}
			got, ok := res.Data["cookies"]
			if tt.want == nil {
				if ok {
					t.Fatalf("cookies = %v, want none", got)
				}
				return
			}
			if toJSON(t, got) != toJSON(t, tt.want) {
				t.Fatalf("cookies = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestReadResponse_EnvelopeFailureMessages(t *testing.T) {
	tests := []struct {
		name, body, want string
	}{
		{"top-level error", `{"success":false,"error":"boom"}`, "arcane reported failure: boom"},
		{"top-level message", `{"success":false,"message":"m"}`, "arcane reported failure: m"},
		{"empty error falls to message", `{"success":false,"error":"","message":"m"}`, "arcane reported failure: m"},
		{"data error", `{"success":false,"data":{"error":"inner"}}`, "arcane reported failure: inner"},
		{"empty data error falls to data message", `{"success":false,"data":{"error":"","message":"dm"}}`, "arcane reported failure: dm"},
		{"nothing readable", `{"success":false,"data":{"error":""}}`, `arcane reported failure: {"data":{"error":""},"success":false}`},
		{"data not an object", `{"success":false,"data":"x"}`, `arcane reported failure: {"data":"x","success":false}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := readWith(nil, 200, "application/json", tt.body)
			if err == nil || err.Error() != tt.want {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestReadResponse_EnvelopeExtraKeys(t *testing.T) {
	res, err := readWith(nil, 200, "application/json", `{"success":true,"data":{"id":"a","total":1},"total":2,"warning":"w"}`)
	if err != nil {
		t.Fatalf("ReadResponse: %v", err)
	}
	// A key of the payload wins over the same key of the envelope.
	if toJSON(t, res.Data) != `{"id":"a","total":1,"warning":"w"}` {
		t.Fatalf("data = %v", res.Data)
	}
	res, err = readWith(nil, 200, "application/json", `{"success":true}`)
	if err != nil || toJSON(t, res.Data) != `{"status":"ok"}` {
		t.Fatalf("bare success = %v, %v", res, err)
	}
	res, err = readWith(nil, 200, "application/json", `{"success":true,"message":"done"}`)
	if err != nil || toJSON(t, res.Data) != `{"message":"done"}` {
		t.Fatalf("success with message = %v, %v", res, err)
	}
	res, err = readWith(nil, 200, "application/json", `{"success":true,"data":null}`)
	if err != nil || toJSON(t, res.Data) != `{}` {
		t.Fatalf("null data = %v, %v", res, err)
	}
}

func TestReadResponse_MediaTypes_Classified(t *testing.T) {
	big := strings.Repeat("a", 9000)
	bigWithLateNUL := big + "\x00"
	tests := []struct {
		name, ct, body string
		extra          []string
		wantText       bool
	}{
		{"octet-stream that is text", "application/octet-stream", "log line\n", nil, true},
		{"octet-stream with NUL", "application/octet-stream", "a\x00b", nil, false},
		{"large octet-stream with NUL past the sniffed head", "application/octet-stream", bigWithLateNUL, nil, true},
		{"xml", "application/xml", "<a/>", nil, true},
		{"yaml", "application/yaml", "a: 1", nil, true},
		{"x509 certificate", "application/x-x509-ca-cert", "-----BEGIN CERTIFICATE-----", nil, true},
		{"pem chain", "application/pem-certificate-chain", "-----BEGIN CERTIFICATE-----", nil, true},
		{"pem file", "application/x-pem-file", "-----BEGIN CERTIFICATE-----", nil, true},
		{"zip is binary", "application/zip", "PK\x03\x04", nil, false},
		{"text that is not UTF-8", "text/plain", "\xff\xfe", nil, false},
		{"JSON attachment", "application/json", `{"a":1}`, []string{"Content-Disposition", `attachment; filename="a.json"`}, true},
		{"untyped text", "", "plain words", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := readWith(nil, 200, tt.ct, tt.body, tt.extra...)
			if err != nil {
				t.Fatalf("ReadResponse: %v", err)
			}
			_, isText := res.Data["content"]
			if isText != tt.wantText {
				t.Fatalf("content present = %v, want %v (data %v)", isText, tt.wantText, res.Data)
			}
			if !isText && res.Data["encoding"] != "base64" {
				t.Fatalf("binary download not base64: %v", res.Data)
			}
		})
	}
}

func TestReadResponse_DownloadLimit_Boundary(t *testing.T) {
	deps := &toolutil.Deps{MaxDownloadBytes: 4}
	tests := []struct {
		name, body    string
		wantTruncated bool
		wantContent   string
	}{
		{"exactly the limit", "abcd", false, "abcd"},
		{"one over the limit", "abcde", true, "abcd"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := readWith(deps, 200, "text/plain", tt.body)
			if err != nil {
				t.Fatalf("ReadResponse: %v", err)
			}
			if res.Data["truncated"] != tt.wantTruncated || res.Data["content"] != tt.wantContent || res.Data["bytes"] != len(tt.wantContent) {
				t.Fatalf("data = %v", res.Data)
			}
			if _, hasNote := res.Data["note"]; hasNote != tt.wantTruncated {
				t.Fatalf("note present = %v, want %v", hasNote, tt.wantTruncated)
			}
		})
	}
	res, err := readWith(&toolutil.Deps{MaxDownloadBytes: 0}, 200, "text/plain", "abc")
	if err != nil || res.Data["truncated"] != false {
		t.Fatalf("zero limit falls back to the default: %v, %v", res, err)
	}
}

const endedNote = "The stream ended without Arcane's completion marker. Check the outcome (activity.get with activityId, or the resource itself)."

func TestReadResponse_ProgressEvents_Conditions(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		want    map[string]any
		wantErr string
	}{
		{
			"first activity id wins",
			`{"activityId":"a1"}` + "\n" + `{"activityId":"a2","done":true}`,
			map[string]any{"status": "completed", "activityId": "a1", "events": float64(2), "tail": []any{"done"}},
			"",
		},
		{
			"done false is not completion",
			`{"status":"pulling","done":false}`,
			map[string]any{"status": "ended", "events": float64(1), "tail": []any{"pulling"}, "note": endedNote},
			"",
		},
		{
			"error object without message, errorDetail without message",
			`{"error":{"code":1},"errorDetail":{"code":2},"status":"s"}` + "\n" + `{"done":true}`,
			map[string]any{"status": "completed", "events": float64(2), "tail": []any{"s", "done"}},
			"",
		},
		{
			"errorDetail message",
			`{"errorDetail":{"message":"denied"}}`,
			nil, `"errors":["denied"]`,
		},
		{
			"empty strings and non-activity type",
			`{"id":"","status":"st","type":"progress"}` + "\n" + `{"type":"activity","status":"hidden"}` + "\n" + `{"done":true}`,
			map[string]any{"status": "completed", "events": float64(3), "tail": []any{"st progress", "done"}},
			"",
		},
		{
			"empty text fields with the completion marker",
			`{"status":"","done":true}`,
			map[string]any{"status": "completed", "events": float64(1), "tail": []any{"done"}},
			"",
		},
		{
			"repeated lines collapsed",
			`{"status":"a"}` + "\n" + `{"status":"a"}` + "\n" + `{"status":"b"}` + "\n" + `{"done":true}`,
			map[string]any{"status": "completed", "events": float64(4), "tail": []any{"a", "b", "done"}},
			"",
		},
		{
			"event with no text",
			`{"progress":1}` + "\n" + `{"done":true}`,
			map[string]any{"status": "completed", "events": float64(2), "tail": []any{"done"}},
			"",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := readWith(nil, 200, "application/x-json-stream", tt.body)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ReadResponse: %v", err)
			}
			var got map[string]any
			if err = json.Unmarshal([]byte(toJSON(t, res.Data)), &got); err != nil {
				t.Fatal(err)
			}
			if toJSON(t, got) != toJSON(t, tt.want) {
				t.Fatalf("data = %s, want %s", toJSON(t, got), toJSON(t, tt.want))
			}
		})
	}
}

func TestReadResponse_ProgressTail_Boundary(t *testing.T) {
	tests := []struct {
		lines, wantTail int
	}{
		{19, 19},
		{20, 20},
		{21, 20},
	}
	for _, tt := range tests {
		var b strings.Builder
		for i := range tt.lines {
			b.WriteString(`{"status":"s` + string(rune('A'+i)) + `"}` + "\n")
		}
		res, err := readWith(nil, 200, "application/x-ndjson", b.String())
		if err != nil {
			t.Fatalf("ReadResponse: %v", err)
		}
		tail, _ := res.Data["tail"].([]string)
		if len(tail) != tt.wantTail || tail[len(tail)-1] != "s"+string(rune('A'+tt.lines-1)) {
			t.Fatalf("%d lines: tail = %v, want %d ending with the last", tt.lines, tail, tt.wantTail)
		}
	}
}

func TestCollectWS_ParentDeadlineBeforeWindow_ReturnsContextError(t *testing.T) {
	conn := wsDial(t, waitClientClose)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, reason, err := toolutil.CollectWS(ctx, conn, toolutil.CollectOptions{Window: time.Minute})
	if err == nil || !strings.Contains(err.Error(), "stream collection cancelled") || reason != "" {
		t.Fatalf("reason=%q err=%v, want the caller's deadline", reason, err)
	}
}

func TestCollectWS_Limits_Boundary(t *testing.T) {
	tests := []struct {
		name      string
		opts      toolutil.CollectOptions
		want      toolutil.StopReason
		wantCount int
	}{
		{"bytes exactly at the limit", toolutil.CollectOptions{Window: time.Minute, MaxBytes: 4}, toolutil.StopMaxBytes, 2},
		{"messages exactly at the limit", toolutil.CollectOptions{Window: time.Minute, MaxMessages: 1}, toolutil.StopMaxMessages, 1},
		{"no limits", toolutil.CollectOptions{Window: time.Minute}, toolutil.StopClosed, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn := wsDial(t, func(ctx context.Context, c *websocket.Conn) {
				send(ctx, c, websocket.MessageText, "ab", "cd", "ef")
				_ = c.Close(websocket.StatusNormalClosure, "")
			})
			msgs, reason, err := toolutil.CollectWS(context.Background(), conn, tt.opts)
			if err != nil || reason != tt.want || len(msgs) != tt.wantCount {
				t.Fatalf("msgs=%d reason=%q err=%v, want %d %q", len(msgs), reason, err, tt.wantCount, tt.want)
			}
		})
	}
}

func TestToolResult_NilData_EmptyObject(t *testing.T) {
	res := toolutil.ToolResult(&toolutil.ActionSpec{ID: "a.b"}, &toolutil.Result{Extra: []mcp.Content{&mcp.TextContent{Text: "x"}}})
	if data, ok := res.StructuredContent.(map[string]any); !ok || len(data) != 0 || len(res.Content) != 2 {
		t.Fatalf("result = %+v", res)
	}
}

func TestBuildRequest_HeaderOtherThanAPIKey_NotAnonymous(t *testing.T) {
	req, err := toolutil.BuildRequest(&toolutil.Deps{}, opSpec(t, "disable-passkey-mfa"), map[string]any{"stepUpToken": "st"})
	if err != nil {
		t.Fatalf("BuildRequest: %v", err)
	}
	if req.Anonymous {
		t.Fatal("a step-up token header made the request anonymous")
	}
}
