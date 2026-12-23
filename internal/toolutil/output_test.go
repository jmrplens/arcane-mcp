// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// responseFor answers every request with body as contentType.
func responseFor(contentType, disposition, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if contentType != "" {
			w.Header().Set("Content-Type", contentType)
		}
		if disposition != "" {
			w.Header().Set("Content-Disposition", disposition)
		}
		_, _ = io.WriteString(w, body)
	}
}

// The values ReadResponse and ExecuteREST build fit the schemas written for
// them: a text and a binary download, an empty answer, a progress stream,
// a HEAD, an undeclared JSON answer.
func TestBuiltValues_FitTheirSchemas(t *testing.T) {
	cases := []struct {
		name    string
		op      string
		h       http.HandlerFunc
		schema  map[string]any
		args    map[string]any
		members []string
	}{
		{
			"text download", "download-container-logs", responseFor("text/plain", `attachment; filename="web.log"`, "line\n"),
			toolutil.DownloadOutputSchema(),
			map[string]any{"containerId": "c1"},
			[]string{"content", "contentType", "bytes", "truncated", "filename"},
		},
		{
			"binary download", "download-container-logs", responseFor("application/gzip", "", "\x1f\x8b\x00\x01"),
			toolutil.DownloadOutputSchema(),
			map[string]any{"containerId": "c1"},
			[]string{"encoding", "bytes", "contentType"},
		},
		{
			"empty download", "download-container-logs", responseFor("application/gzip", "", ""),
			toolutil.DownloadOutputSchema(),
			map[string]any{"containerId": "c1"},
			[]string{"status", "httpStatus"},
		},
		{
			"progress stream", "pull-image", responseFor("application/x-json-stream", "", `{"status":"Pulling","activityId":"a1"}`+"\n"+`{"done":true}`+"\n"),
			toolutil.ProgressOutputSchema(),
			map[string]any{"imageName": "nginx"},
			[]string{"status", "events", "activityId", "tail"},
		},
		{
			"ended progress stream", "pull-image", responseFor("application/x-json-stream", "", "raw line\n"),
			toolutil.ProgressOutputSchema(),
			map[string]any{"imageName": "nginx"},
			[]string{"status", "note", "tail"},
		},
		{
			"HEAD", "system-health", responseFor("", "", ""),
			toolutil.StatusOutputSchema(), nil,
			[]string{"status", "httpStatus"},
		},
		{
			"undeclared JSON answer", "downloadAgentMTLSCA", responseFor("application/json", "", `{"success":true,"message":"no CA"}`),
			toolutil.AnswerOutputSchema(),
			map[string]any{},
			[]string{"message"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, deps := newArcaneServer(t, tc.h)
			res, err := toolutil.ExecuteREST(context.Background(), deps, opSpec(t, tc.op), tc.args)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range tc.members {
				if _, ok := res.Data[m]; !ok {
					t.Errorf("the value lacks %s: %v", m, res.Data)
				}
				if _, ok := jsontree.Obj(t, tc.schema, "properties")[m]; !ok {
					t.Errorf("the schema does not document %s", m)
				}
			}
			fitsWholly(t, tc.schema, res.Data)
			if v := openapi.Check(toolutil.DispatchOutputSchema(), res.Data); len(v) > 0 {
				t.Errorf("%v does not fit the dispatch schema: %v", res.Data, v)
			}
		})
	}
}

// fitsWholly fails t when value does not fit schema or has a member schema
// does not declare.
func fitsWholly(t *testing.T, schema, value map[string]any) {
	t.Helper()
	if v := openapi.Check(schema, value); len(v) > 0 {
		t.Errorf("%v does not fit: %v", value, v)
	}
	for k := range value {
		if _, declared := jsontree.Obj(t, schema, "properties")[k]; !declared {
			t.Errorf("member %s of %v is not in the schema", k, value)
		}
	}
}

// Dispatch conforms a successful result to the action's schema, whatever
// the surface (the render options name it), and leaves it alone with
// output schemas off, on an error, and when it fits.
func TestDispatch_ConformsToTheActionsSchema(t *testing.T) {
	schema := toolutil.OutputObject("w", map[string]any{"count": toolutil.Nullable("integer", "n")})
	spec := handlerSpec(func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
		return &toolutil.Result{Data: map[string]any{"count": "three", "name": "w"}}, nil
	})
	spec.OutputSchema = schema
	for _, surface := range []toolutil.Surface{toolutil.SurfaceDynamic, toolutil.SurfaceMeta, toolutil.SurfaceIndividual} {
		var log bytes.Buffer
		policy := toolutil.Policy{Audit: toolutil.AuditOptions{Logger: slog.New(slog.NewTextHandler(&log, nil))}}
		res := toolutil.Dispatch(context.Background(), &toolutil.Deps{}, policy, toolutil.Call{Spec: spec, Render: toolutil.RenderOptions{Surface: surface}})
		data := jsontree.Obj(t, res.StructuredContent)
		if res.IsError || data["count"] != nil || data["name"] != "w" {
			t.Fatalf("%s: structured %v", surface, data)
		}
		if text := resultText(t, res); !strings.Contains(text, "**Output schema:** 1 part(s)") || !strings.Contains(text, `"/count": "three"`) {
			t.Errorf("%s: text = %q", surface, text)
		}
		if !strings.Contains(log.String(), "result does not fit") {
			t.Errorf("%s: no warning", surface)
		}
	}
	res := toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{NoOutputSchemas: true}, toolutil.Call{Spec: spec})
	if jsontree.Obj(t, res.StructuredContent)["count"] != "three" || strings.Contains(resultText(t, res), "Output schema") {
		t.Errorf("off: %v", res.StructuredContent)
	}
	spec.OutputSchema = nil
	res = toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{Spec: spec})
	if jsontree.Obj(t, res.StructuredContent)["count"] != "three" {
		t.Errorf("no schema: %v", res.StructuredContent)
	}
}

func TestDeclaredOutputSchema(t *testing.T) {
	spec := &toolutil.ActionSpec{OutputSchema: toolutil.StatusOutputSchema()}
	if toolutil.DeclaredOutputSchema(spec, toolutil.Policy{}) == nil {
		t.Error("on: nil")
	}
	if toolutil.DeclaredOutputSchema(spec, toolutil.Policy{NoOutputSchemas: true}) != nil {
		t.Error("off: a schema")
	}
}

// The dispatch schema is an open object that documents what Unwrap adds.
func TestDispatchOutputSchema(t *testing.T) {
	s := toolutil.DispatchOutputSchema()
	if s["type"] != "object" || s["additionalProperties"] != nil {
		t.Fatalf("root %v", s)
	}
	props := jsontree.Obj(t, s, "properties")
	for _, m := range []string{"items", "value", "pagination", "cookies", "status", "httpStatus"} {
		if _, ok := props[m]; !ok {
			t.Errorf("does not document %s", m)
		}
	}
	page := jsontree.Obj(t, props, "pagination", "properties")
	for _, m := range []string{"currentPage", "itemsPerPage", "totalItems", "totalPages", "grandTotalItems"} {
		if _, ok := page[m]; !ok {
			t.Errorf("pagination does not document %s", m)
		}
	}
	if v := openapi.Check(s, map[string]any{"items": []any{1}, "pagination": map[string]any{"totalPages": 2}, "cookies": map[string]any{"a": "b"}, "other": 1}); len(v) > 0 {
		t.Errorf("a list answer does not fit: %v", v)
	}
	if v := openapi.Check(s, map[string]any{"items": "x"}); len(v) == 0 {
		t.Error("items that are not a list fit")
	}
}

// The note lists 20 parts at most and cuts its JSON at 4000 bytes; without
// a logger of its own the warning goes to the default one.
func TestDispatch_ConformNoteIsCapped(t *testing.T) {
	items := make([]any, 30)
	for i := range items {
		items[i] = map[string]any{"n": strings.Repeat("x", 300)}
	}
	schema := toolutil.OutputObject("w", map[string]any{"items": toolutil.NullableArray(toolutil.OutputObject("i", map[string]any{"n": toolutil.Nullable("integer", "n")}), "i")})
	spec := handlerSpec(func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
		return &toolutil.Result{Data: map[string]any{"items": items}}, nil
	})
	spec.OutputSchema = schema
	var log bytes.Buffer
	defer slog.SetDefault(slog.Default())
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	res := toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{Spec: spec})
	text := resultText(t, res)
	if !strings.Contains(text, "30 part(s)") || !strings.Contains(text, "(the first 20)") || !strings.Contains(text, "... (cut at 4000 bytes)") {
		t.Fatalf("note not capped:\n%s", text)
	}
	if !strings.Contains(log.String(), "result does not fit") {
		t.Fatalf("no warning on the default logger: %s", log.String())
	}
}

// Through a meta tool or arcane_execute_action the result is held to the
// dispatch schema those tools declare as well: a status the action's open
// schema leaves undeclared, sent as a number, is nulled there and noted,
// while the individual tool, whose schema is the action's own, sends it as
// it came.
func TestDispatch_ConformsToTheDispatchSchemaOnMultiplexingTools(t *testing.T) {
	spec := handlerSpec(func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
		return &toolutil.Result{Data: map[string]any{"status": 3, "name": "w"}}, nil
	})
	spec.OutputSchema = toolutil.OutputObject("w", map[string]any{"name": toolutil.Nullable("string", "n")})
	for _, tc := range []struct {
		surface toolutil.Surface
		nulled  bool
	}{{"", true}, {toolutil.SurfaceDynamic, true}, {toolutil.SurfaceMeta, true}, {toolutil.SurfaceIndividual, false}} {
		var log bytes.Buffer
		policy := toolutil.Policy{Audit: toolutil.AuditOptions{Logger: slog.New(slog.NewTextHandler(&log, nil))}}
		res := toolutil.Dispatch(context.Background(), &toolutil.Deps{}, policy, toolutil.Call{Spec: spec, Render: toolutil.RenderOptions{Surface: tc.surface}})
		data := jsontree.Obj(t, res.StructuredContent)
		text := resultText(t, res)
		if tc.nulled {
			if data["status"] != nil || data["name"] != "w" || !strings.Contains(text, `"/status": 3`) || !strings.Contains(log.String(), "/status: expected string|null") {
				t.Errorf("%q: structured %v, text %q, log %s", tc.surface, data, text, log.String())
			}
			continue
		}
		if data["status"] != 3 || strings.Contains(text, "Output schema") || strings.Contains(log.String(), "does not fit") {
			t.Errorf("%q: structured %v, text %q, log %s", tc.surface, data, text, log.String())
		}
	}
}

// The note's limits are exclusive: one adjusted part is listed without
// "(the first ...)", and a JSON block of exactly 4000 bytes is not cut.
func TestDispatch_ConformNoteAtItsLimits(t *testing.T) {
	// {"/x": "<value>"} indented is 14 bytes around the value.
	value := strings.Repeat("a", 4000-14)
	spec := handlerSpec(func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
		return &toolutil.Result{Data: map[string]any{"x": value}}, nil
	})
	spec.OutputSchema = toolutil.OutputObject("w", map[string]any{"x": toolutil.Nullable("integer", "n")})
	policy := toolutil.Policy{Audit: toolutil.AuditOptions{Logger: slog.New(slog.DiscardHandler)}}
	text := resultText(t, toolutil.Dispatch(context.Background(), &toolutil.Deps{}, policy, toolutil.Call{Spec: spec, Render: toolutil.RenderOptions{Surface: toolutil.SurfaceIndividual}}))
	if !strings.Contains(text, "1 part(s)") || strings.Contains(text, "(the first") {
		t.Errorf("one part listed as a selection:\n%.300s", text)
	}
	if !strings.Contains(text, "{\n  \"/x\": \""+value+"\"\n}\n```") || strings.Contains(text, "cut at") {
		t.Errorf("a block of exactly 4000 bytes was cut:\n%.300s", text[len(text)-300:])
	}
}
