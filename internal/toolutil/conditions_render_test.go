// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

// Cases for the rendering conditions gobco reported as evaluated only one
// way, and the mutants gremlins reported as surviving (D48).

import (
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func TestEscapeInline_EdgeShapes(t *testing.T) {
	tests := []struct{ in, want string }{
		{"a\u2029b", "a b"},
		{"x\x1b[3\r1my", "x 1my"},
		{"x\x1b ([31my", "x31my"},
		{"x\x1b ]0;t\x07y", "x0;ty"},
		{"x\x1b]0;t\x1b", "x"},
		{"x\x1b/Ay", "xy"},
		{"x\x1b/[31my", "x31my"},
		{"x\x1b]0;t\x1bxy\nz", "x z"},
		{"a <{b} c", "a <{b} c"},
		{"a <Ab> c", `a \<Ab> c`},
		{"a <Zz> c", `a \<Zz> c`},
		{"a .*b*. c", `a .\*b\*. c`},
		{"a (*b*) c", `a (\*b\*) c`},
		{"a *(b)* c", `a \*(b)\* c`},
		{"a x*b*y c", `a x\*b\*y c`},
		{"a (_b_) c", `a (\_b\_) c`},
		{"a x_b_y c", "a x_b_y c"},
		{"a _(b)_ c", `a \_(b)\_ c`},
		{"a b_(c)_ d", "a b_(c)_ d"},
		{"a ._(b)_. c", `a .\_(b)\_. c`},
		{"a (_(b)_) c", `a (\_(b)\_) c`},
		{"", ""},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			if got := toolutil.EscapeInline(tt.in); got != tt.want {
				t.Errorf("EscapeInline(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// Field keys are escaped as names: an underscore at a word edge counts, one
// between word characters (letters of any case and script, digits) does not.
func TestRender_FieldKeys_UnderscoreBetweenWordCharacters(t *testing.T) {
	spec := &toolutil.ActionSpec{ID: "x.get", Domain: "x", Action: "get"}
	tests := []struct{ key, want string }{
		{"a_.", "- **`a_.`**: v"},
		{"é_x", "- **é_x**: v"},
		{"A_b", "- **A_b**: v"},
		{"1_b", "- **1_b**: v"},
		{"x_A", "- **x_A**: v"},
		{"x_1", "- **x_1**: v"},
		{"x_é", "- **x_é**: v"},
		{"a_ b", `- **a\_ b**: v`},
		{"x_^", "- **`x_^`**: v"},
		{"x_~", "- **`x_~`**: v"},
	}
	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			out := toolutil.Render(spec, &toolutil.Result{Data: map[string]any{tt.key: "v"}})
			if !strings.Contains(out, tt.want+"\n") {
				t.Errorf("Render:\n%s\nwant the line %q", out, tt.want)
			}
		})
	}
}

// A list item that would open a heading is kept literal; seven hashes are
// not a heading.
func TestRender_ListOfStrings_HeadingMarkers(t *testing.T) {
	spec := &toolutil.ActionSpec{ID: "x.list", Domain: "x", Action: "list"}
	out := toolutil.Render(spec, &toolutil.Result{Data: map[string]any{"items": []any{"####### x", "###### x", "#######", "# x"}}})
	for _, w := range []string{"\n- ####### x\n", "\n- \\###### x\n", "\n- #######\n", "\n- \\# x\n"} {
		if !strings.Contains(out, w) {
			t.Errorf("Render:\n%s\nwant %q", out, w)
		}
	}
}

func TestRender_DataShapes(t *testing.T) {
	tests := []struct {
		name    string
		spec    *toolutil.ActionSpec
		data    map[string]any
		want    []string
		without []string
	}{
		{"items that are not a list are a field", &toolutil.ActionSpec{ID: "x.get"}, map[string]any{"items": "three", "n": 1.0}, []string{"- **items**: three"}, []string{"item(s)"}},
		{"content and type without a size are an object", &toolutil.ActionSpec{ID: "x.get"}, map[string]any{"content": "a\nb", "contentType": "text/plain"}, []string{"- **contentType**: text/plain"}, nil},
		{"a download whose filename is not a string keeps it as a field", &toolutil.ActionSpec{ID: "x.get"}, map[string]any{"content": "a", "contentType": "text/plain", "bytes": 1.0, "filename": 5.0}, []string{"- **filename**: 5"}, []string{"File:"}},
		{"a null identity field is left out", &toolutil.ActionSpec{ID: "x.get"}, map[string]any{"id": nil, "name": "n", "x": "y"}, []string{"- **name**: n"}, []string{"**id**"}},
		{"Go numeric types are scalars", &toolutil.ActionSpec{ID: "x.get"}, map[string]any{"a": float32(1.5), "b": int32(-2), "c": uint(3), "d": uint64(4)}, []string{"- **a**: 1.5", "- **b**: -2", "- **c**: 3", "- **d**: 4"}, []string{"```"}},
		{
			"a get that names itself as related is not its own full view",
			&toolutil.ActionSpec{ID: "x.get", Domain: "x", Action: "get", RelatedActions: []string{"x.get"}},
			map[string]any{"items": []any{map[string]any{"id": "1", "name": "n", "deep": map[string]any{"a": map[string]any{"b": "c"}}}}},
			[]string{"item(s)"},
			[]string{"returns one item in full"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := toolutil.Render(tt.spec, &toolutil.Result{Data: tt.data})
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
}

func TestRef_IndividualWithoutToolNames_IsCanonical(t *testing.T) {
	tests := []struct {
		name string
		opts toolutil.RenderOptions
		want string
	}{
		{"individual without a namer", toolutil.RenderOptions{Surface: toolutil.SurfaceIndividual}, "`container.get`"},
		{"meta without a namer", toolutil.RenderOptions{Surface: toolutil.SurfaceMeta}, "`container.get`"},
		{"individual with a namer", toolutil.RenderOptions{Surface: toolutil.SurfaceIndividual, IndividualToolName: func(string) string { return "t" }}, "`t`"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.opts.Ref("container.get"); got != tt.want {
				t.Errorf("Ref = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFinish_EmbeddedResourceWithoutContents_IsNotAddressedToTheUser(t *testing.T) {
	er := &mcp.EmbeddedResource{}
	res := toolutil.Finish(&toolutil.ActionSpec{ID: "x.get"}, &toolutil.Result{Data: map[string]any{"a": "b"}, Extra: []mcp.Content{er}}, toolutil.RenderOptions{})
	if len(res.Content) != 2 || res.Content[1] != er || er.Annotations != nil {
		t.Fatalf("content = %+v", res.Content)
	}
}

func TestNextSteps_MoreShapes(t *testing.T) {
	spec := &toolutil.ActionSpec{ID: "image.pull", Domain: "image", Action: "pull", RelatedActions: []string{"container.logs"}}
	tests := []struct {
		name string
		res  *toolutil.Result
		opts toolutil.RenderOptions
		want []string
	}{
		{"an executed safe-mode result gets steps", data(map[string]any{"safeMode": true, "executed": true}), toolutil.RenderOptions{}, []string{"`container.logs`"}},
		{"a related action without a title", data(map[string]any{"a": "b"}), surfaceOptions(toolutil.SurfaceDynamic), []string{"`container.logs`"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := toolutil.NextSteps(spec, tt.res, tt.opts); !slices.Equal(got, tt.want) {
				t.Fatalf("NextSteps = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestValidateRendering_RendererForADeclaredAction(t *testing.T) {
	const id = "zz_sweep.get"
	toolutil.RegisterRenderer(id, func(*toolutil.ActionSpec, *toolutil.Result) string { return "x" })
	t.Cleanup(func() { toolutil.UnregisterRenderer(id) })
	specs := []toolutil.ActionSpec{{ID: id}}
	for _, other := range toolutil.RegisteredRenderers() {
		specs = append(specs, toolutil.ActionSpec{ID: other})
	}
	if err := toolutil.ValidateRendering(specs); err != nil {
		t.Errorf("ValidateRendering = %v", err)
	}
}
