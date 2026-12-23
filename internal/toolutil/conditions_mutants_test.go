// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

// Cases for the mutants gremlins reported as surviving (D48;
// make coverage-mutants PKG=./internal/toolutil), checked by hand.

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Every notification of a two-stage series carries its own total: shifted
// by the first stage when known, 0 when unknown.
func TestProgress_TotalsOfASecondStage(t *testing.T) {
	n := &notes{}
	p := toolutil.NewProgress(n, 42, -1)
	ctx := context.Background()
	p.Update(ctx, 1, 4, "a")
	p.Done(ctx, 3, 4, "first done")
	p.Update(ctx, 1, 10, "b")
	p.Update(ctx, 2, 0, "c")
	p.Done(ctx, 3, 10, "second done")
	var got []string
	for _, x := range n.all() {
		got = append(got, fmt.Sprintf("%g/%g", x.Progress, x.Total))
	}
	if want := []string{"1/4", "3/4", "4/13", "5/0", "6/13"}; !slices.Equal(got, want) {
		t.Fatalf("progress/total = %q, want %q", got, want)
	}
}

func TestOverlayApply_NoDestructiveWhen_KeepsTheSpecs(t *testing.T) {
	when := []toolutil.DestructiveCondition{{Param: "action", Values: []any{"kill"}}}
	out, err := toolutil.Overlay{"a.x": {Title: "X2"}}.Apply([]toolutil.ActionSpec{{ID: "a.x", Title: "X", DestructiveWhen: when}})
	if err != nil {
		t.Fatal(err)
	}
	if len(out[0].DestructiveWhen) != 1 || out[0].Title != "X2" {
		t.Fatalf("spec = %+v", out[0])
	}
}

// Every action a sentence names counts: none is repeated as a related
// action, any of them marks it for safe mode, and each must be declared.
func TestNextSteps_SentencesNamingTwoActions(t *testing.T) {
	spec := &toolutil.ActionSpec{
		ID: "container.get", Domain: "container", Action: "get",
		NextSteps:      []string{"Read `container.logs`, then `project.redeploy`."},
		RelatedActions: []string{"project.redeploy", "container.list"},
	}
	opts := surfaceOptions(toolutil.SurfaceDynamic)
	opts.SafeMode = true
	got := toolutil.NextSteps(spec, data(map[string]any{"id": "c1"}), opts)
	want := []string{"Read `container.logs`, then `project.redeploy`. (safe mode: preview only)", "`container.list`: List containers"}
	if !slices.Equal(got, want) {
		t.Fatalf("NextSteps = %q, want %q", got, want)
	}
	err := toolutil.ValidateRendering([]toolutil.ActionSpec{{ID: "a.x", NextSteps: []string{"Use `a.x`, then `a.missing`."}}})
	if err == nil || !strings.Contains(err.Error(), `"a.missing"`) {
		t.Fatalf("ValidateRendering = %v", err)
	}
	err = toolutil.ValidateRendering([]toolutil.ActionSpec{{ID: "a.x", Rendering: toolutil.RenderHint{Empty: "None yet: create one with `a.x`, or see `a.gone`."}}})
	if err == nil || !strings.Contains(err.Error(), `empty-list text names "a.gone"`) {
		t.Fatalf("ValidateRendering of an empty-list text = %v", err)
	}
}

func TestRender_ListBoundaries(t *testing.T) {
	spec := &toolutil.ActionSpec{ID: "x.list", Domain: "x", Action: "list"}
	fields := func(n int) map[string]any {
		item := map[string]any{"id": "1"}
		for i := range n {
			item[fmt.Sprintf("f%02d", i)] = "v"
		}
		return item
	}
	tests := []struct {
		name    string
		items   []any
		want    []string
		without []string
	}{
		{"exactly twelve hidden fields, all named", []any{fields(15)}, []string{"Fields not shown in the table: f03, f04, f05, f06, f07, f08, f09, f10, f11, f12, f13, f14. "}, []string{"more)"}},
		{"thirteen hidden fields, one counted", []any{fields(16)}, []string{"f14 (+1 more)."}, nil},
		{"filled up to four columns, no more", []any{fields(5)}, []string{"| id | f00 | f01 | f02 |\n"}, []string{"| f03 |"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := toolutil.Render(spec, &toolutil.Result{Data: map[string]any{"items": tt.items}})
			for _, w := range tt.want {
				if !strings.Contains(out, w) {
					t.Errorf("Render:\n%s\nwant %q", out, w)
				}
			}
			for _, w := range tt.without {
				if strings.Contains(out, w) {
					t.Errorf("Render:\n%s\nwant no %q", out, w)
				}
			}
		})
	}
	if out := toolutil.Render(spec, &toolutil.Result{Data: map[string]any{"items": []any{"a"}}}); out != "## x.list\n\n1 item(s)\n\n- a\n" {
		t.Errorf("a list with nothing else = %q", out)
	}
}

func TestRender_ObjectLayoutBoundaries(t *testing.T) {
	spec := &toolutil.ActionSpec{ID: "x.get"}
	big := []any{map[string]any{"a": 1.0}, map[string]any{"b": 2.0}}
	ten := []any{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10"}
	tests := []struct {
		name string
		data map[string]any
		want string
	}{
		{"only a JSON block: no blank line before it", map[string]any{"arr": big}, "## x.get\n\n```json\n{"},
		{"a text, then the JSON block after a blank line", map[string]any{"text": "a\nb", "arr": big}, "a\nb\n```\n\n```json\n"},
		{"ten scalars inline", map[string]any{"ten": ten}, "- **ten**: 1, 2, 3, 4, 5, 6, 7, 8, 9, 10\n"},
		{"eleven scalars as JSON", map[string]any{"eleven": append(slices.Clone(ten), "11")}, "```json\n{\n  \"eleven\": ["},
		{"content and type without a size: an object", map[string]any{"content": "x", "contentType": "text/plain"}, "- **content**: x\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if out := toolutil.Render(spec, &toolutil.Result{Data: tt.data}); !strings.Contains(out, tt.want) {
				t.Errorf("Render = %q, want %q in it", out, tt.want)
			}
		})
	}
}

func TestProgress_Message_ExactlyTheLimit_NotCut(t *testing.T) {
	ctx, n := progressCtx(0)
	in := strings.Repeat("é", 200)
	toolutil.ProgressFrom(ctx).Update(ctx, 1, 0, in)
	if msg := n.messages()[0]; msg != in {
		t.Fatalf("message = %q, want it whole", msg)
	}
}

func TestEscapeInline_SequenceAndSpanBoundaries(t *testing.T) {
	tests := []struct{ in, want string }{
		{"x\x1b[1@y", "xy"},
		{"x\x1b[1~y", "xy"},
		{"x\x1b[?25hy", "xy"},
		{"x\x1b[2 qy", "xy"},
		{"`x`y", "`` `x`y ``"},
		{"x`y`", "`` x`y` ``"},
		{"a <", "a <"},
		{"a <zb> c", `a \<zb> c`},
		{"a !*b*! c", `a !\*b\*! c`},
		{"x a!_b_!c y", `x a!\_b\_!c y`},
		{"a _ b_ c", "a _ b_ c"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			if got := toolutil.EscapeInline(tt.in); got != tt.want {
				t.Errorf("EscapeInline(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// An underscore between word bytes (the bounds of each range, and the last
// byte of a multi-byte character) is no emphasis; one that ends a name is.
func TestRender_FieldKeys_WordByteBounds(t *testing.T) {
	keys := map[string]any{"a._b": 0.5, "ab_": 1.0, "Ā_x": 2.0, "a_a": 3.0, "z_z": 4.0, "A_A": 5.0, "Z_Z": 6.0, "0_0": 7.0, "9_9": 8.0}
	out := toolutil.Render(&toolutil.ActionSpec{ID: "x.get"}, &toolutil.Result{Data: keys})
	want := "- **0_0**: 7\n- **9_9**: 8\n- **A_A**: 5\n- **Z_Z**: 6\n- **`a._b`**: 0.5\n- **a_a**: 3\n- **`ab_`**: 1\n- **z_z**: 4\n- **Ā_x**: 2\n"
	if !strings.HasSuffix(out, want) {
		t.Errorf("Render = %q, want it to end %q", out, want)
	}
}

func TestRender_ListOfStrings_OrderedMarkersAtTheDigitBounds(t *testing.T) {
	out := toolutil.Render(&toolutil.ActionSpec{ID: "x.list"}, &toolutil.Result{Data: map[string]any{"items": []any{"0. a", "9. b"}}})
	if !strings.HasSuffix(out, "- \\0. a\n- \\9. b\n") {
		t.Errorf("Render = %q", out)
	}
}

func TestRender_Cell_ExactlyTheLimit_NotCut(t *testing.T) {
	long := strings.Repeat("é", 80)
	items := []any{map[string]any{"id": "1", "note": long}, map[string]any{"id": "2", "note": long + "x"}}
	out := toolutil.Render(&toolutil.ActionSpec{ID: "x.list"}, &toolutil.Result{Data: map[string]any{"items": items}})
	if !strings.Contains(out, "| 1 | "+long+" |") || strings.Contains(out, long+"x") {
		t.Errorf("Render:\n%s", out)
	}
}

// A collection that fails sends no final progress notification.
func TestCollectWS_Failure_NoFinalProgress(t *testing.T) {
	conn := wsDial(t, func(_ context.Context, c *websocket.Conn) { _ = c.CloseNow() })
	ctx, n := progressCtx(0)
	if _, _, err := toolutil.CollectWS(ctx, conn, toolutil.CollectOptions{Window: time.Minute, Unit: "line"}); err == nil {
		t.Fatal("CollectWS succeeded")
	}
	if got := n.messages(); len(got) != 0 {
		t.Fatalf("progress = %q, want none", got)
	}
}

// A location names one binding: its kind and its wire name both count, and
// a binding of another kind with the same wire name is not it.
func TestDescribeError_FieldLines_SameWireNameInAnotherPlace(t *testing.T) {
	spec := syntheticSpec(&openapi.Operation{ID: "s", Bindings: []openapi.Binding{
		{Property: "containerId", In: openapi.InPath, Wire: "id"},
		{Property: "start", In: openapi.InQuery, Wire: "start"},
		{Property: "bodyName", In: openapi.InBody, Wire: "name"},
		{Property: "bodyId", In: openapi.InBody, Wire: "id"},
		{Property: "pathName", In: openapi.InPath, Wire: "name"},
		{Property: "limitProp", In: openapi.InQuery, Wire: "limit"},
	}})
	tests := []struct{ location, want string }{
		{"body.id", "- bodyId (body.id): bad"},
		{"path.name", "- pathName (path.name): bad"},
		{"query.limit", "- limitProp (query.limit): bad"},
	}
	for _, tt := range tests {
		t.Run(tt.location, func(t *testing.T) {
			got := toolutil.DescribeError(spec, &arcane.APIError{Method: "POST", Path: "/x", Status: 422, Errors: []arcane.ProblemDetail{{Message: "bad", Location: tt.location}}}, nil)
			if !strings.Contains(got, tt.want) {
				t.Errorf("text %q\nmissing %q", got, tt.want)
			}
		})
	}
}
