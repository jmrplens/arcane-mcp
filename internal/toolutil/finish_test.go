// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// finishCatalog is a small served catalog: container.delete is destructive,
// container.hidden is withheld (not found by Lookup).
func finishCatalog() map[string]*toolutil.ActionSpec {
	return map[string]*toolutil.ActionSpec{
		"container.get":    {ID: "container.get", Title: "Get container"},
		"container.list":   {ID: "container.list", Title: "List containers"},
		"container.logs":   {ID: "container.logs"},
		"container.delete": {ID: "container.delete", Title: "Delete container", Mutating: true, Destructive: true},
		"project.redeploy": {ID: "project.redeploy", Title: "Redeploy project", Mutating: true},
		"image.pull":       {ID: "image.pull", Title: "Pull image"},
	}
}

func lookupIn(cat map[string]*toolutil.ActionSpec) func(string) (*toolutil.ActionSpec, bool) {
	return func(name string) (*toolutil.ActionSpec, bool) {
		s, ok := cat[name]
		return s, ok
	}
}

func surfaceOptions(surface toolutil.Surface) toolutil.RenderOptions {
	return toolutil.RenderOptions{
		Surface:            surface,
		Lookup:             lookupIn(finishCatalog()),
		MetaToolName:       func(d string) string { return "arcane_" + d },
		IndividualToolName: func(id string) string { return "arcane_" + strings.ReplaceAll(id, ".", "_") },
	}
}

func TestFinish_NextStepsBySurface(t *testing.T) {
	spec := &toolutil.ActionSpec{
		ID: "container.list", Domain: "container", Action: "list", Title: "List containers",
		RelatedActions: []string{"container.get", "container.hidden", "container.delete"},
	}
	res := func() *toolutil.Result {
		return data(map[string]any{"items": []any{map[string]any{"id": "c1", "name": "web", "labels": map[string]any{"a": "b"}}}})
	}
	tests := []struct {
		name string
		opts toolutil.RenderOptions
		want []string
	}{
		{"zero options: canonical, every action served", toolutil.RenderOptions{}, []string{
			"returns one item in full", ". `container.get` returns one item in full.\n",
			"\n### Next steps\n\n- `container.get`\n- `container.hidden`\n- `container.delete`\n",
		}},
		{"dynamic", surfaceOptions(toolutil.SurfaceDynamic), []string{
			". `container.get` returns one item in full.\n",
			"\n### Next steps\n\n- `container.get`: Get container\n- `container.delete`: Delete container (destructive: needs confirm)\n",
		}},
		{"empty surface is dynamic", toolutil.RenderOptions{Lookup: lookupIn(finishCatalog())}, []string{"- `container.get`: Get container\n"}},
		{"meta", surfaceOptions(toolutil.SurfaceMeta), []string{
			". `arcane_container` (action `get`) returns one item in full.\n",
			"- `arcane_container` (action `get`): Get container\n- `arcane_container` (action `delete`): Delete container (destructive: needs confirm)\n",
		}},
		{"individual", surfaceOptions(toolutil.SurfaceIndividual), []string{
			". `arcane_container_get` returns one item in full.\n",
			"- `arcane_container_get`: Get container\n- `arcane_container_delete`: Delete container (destructive: needs confirm)\n",
		}},
		{"meta without tool names stays canonical", toolutil.RenderOptions{Surface: toolutil.SurfaceMeta}, []string{"- `container.get`\n"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := res()
			before := toolutil.JSONText(r.Data, "")
			out := toolutil.Finish(spec, r, tt.opts)
			text := resultText(t, out)
			for _, w := range tt.want {
				if !strings.Contains(text, w) {
					t.Errorf("missing %q:\n%s", w, text)
				}
			}
			if strings.Contains(text, "hidden") && tt.opts.Lookup != nil {
				t.Errorf("withheld action offered:\n%s", text)
			}
			if got := toolutil.JSONText(out.StructuredContent, ""); got != before || strings.Contains(got, "Next steps") {
				t.Fatalf("structured content changed: %s", got)
			}
		})
	}
}

func TestNextSteps_SafeMode(t *testing.T) {
	spec := &toolutil.ActionSpec{
		ID: "container.get", Domain: "container", Action: "get",
		NextSteps:      []string{"Redeploy with `project.redeploy`.", "Read `container.logs`."},
		RelatedActions: []string{"container.list", "container.delete"},
	}
	ok := data(map[string]any{"id": "c1"})
	tests := []struct {
		name string
		opts toolutil.RenderOptions
		want []string
	}{
		{"safe mode marks what changes state", func() toolutil.RenderOptions {
			o := surfaceOptions(toolutil.SurfaceDynamic)
			o.SafeMode = true
			return o
		}(), []string{
			"Redeploy with `project.redeploy`. (safe mode: preview only)",
			"Read `container.logs`.",
			"`container.list`: List containers",
			"`container.delete`: Delete container (destructive: needs confirm, safe mode: preview only)",
		}},
		{"safe mode without Lookup cannot tell", toolutil.RenderOptions{SafeMode: true}, []string{
			"Redeploy with `project.redeploy`.", "Read `container.logs`.", "`container.list`", "`container.delete`",
		}},
		{"off", surfaceOptions(toolutil.SurfaceDynamic), []string{
			"Redeploy with `project.redeploy`.", "Read `container.logs`.", "`container.list`: List containers", "`container.delete`: Delete container (destructive: needs confirm)",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := toolutil.NextSteps(spec, ok, tt.opts); !slices.Equal(got, tt.want) {
				t.Fatalf("NextSteps = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFinish_HiddenNoteDropsAWithheldGet(t *testing.T) {
	spec := &toolutil.ActionSpec{ID: "container.list", Domain: "container", Action: "list", RelatedActions: []string{"container.get"}}
	opts := toolutil.RenderOptions{Lookup: lookupIn(map[string]*toolutil.ActionSpec{})}
	text := resultText(t, toolutil.Finish(spec, data(map[string]any{"items": []any{map[string]any{"id": "1", "name": "n", "x": map[string]any{"a": "b"}}}}), opts))
	if !strings.Contains(text, "every field of every item.\n") || strings.Contains(text, "container.get") || strings.Contains(text, "Next steps") {
		t.Fatalf("text:\n%s", text)
	}
}

func TestNextSteps(t *testing.T) {
	base := func() *toolutil.ActionSpec {
		return &toolutil.ActionSpec{ID: "image.pull", Domain: "image", Action: "pull", RelatedActions: []string{"container.get", "project.redeploy", "container.list", "container.logs", "container.delete"}}
	}
	ok := data(map[string]any{"status": "ok"})
	tests := []struct {
		name string
		spec func() *toolutil.ActionSpec
		res  *toolutil.Result
		opts toolutil.RenderOptions
		want []string
	}{
		{"nil spec", func() *toolutil.ActionSpec { return nil }, ok, toolutil.RenderOptions{}, nil},
		{"nil result still gets steps", func() *toolutil.ActionSpec { s := base(); s.RelatedActions = s.RelatedActions[:1]; return s }, nil, toolutil.RenderOptions{}, []string{"`container.get`"}},
		{"capped at four", base, ok, toolutil.RenderOptions{}, []string{"`container.get`", "`project.redeploy`", "`container.list`", "`container.logs`"}},
		{"sentences first, their actions not repeated", func() *toolutil.ActionSpec {
			s := base()
			s.NextSteps = []string{"Restart the project on the new image with `project.redeploy`.", "  ", "Check `image.pull` again later."}
			return s
		}, ok, surfaceOptions(toolutil.SurfaceIndividual), []string{
			"Restart the project on the new image with `arcane_project_redeploy`.",
			"Check `arcane_image_pull` again later.",
			"`arcane_container_get`: Get container",
			"`arcane_container_list`: List containers",
		}},
		{"sentence naming a withheld action dropped", func() *toolutil.ActionSpec {
			s := base()
			s.RelatedActions = nil
			s.NextSteps = []string{"Use `volume.backup`.", "Then\nlook at `container.logs`."}
			return s
		}, ok, surfaceOptions(toolutil.SurfaceMeta), []string{"Then look at `arcane_container` (action `logs`)."}},
		{"sentences alone can fill the cap", func() *toolutil.ActionSpec {
			s := base()
			s.NextSteps = []string{"a", "b", "c", "d", "e"}
			return s
		}, ok, toolutil.RenderOptions{}, []string{"a", "b", "c", "d"}},
		{"self skipped", func() *toolutil.ActionSpec {
			s := base()
			s.RelatedActions = []string{"image.pull", "container.get", "container.get"}
			return s
		}, ok, toolutil.RenderOptions{}, []string{"`container.get`"}},
		{"handler text", base, &toolutil.Result{Text: "logs"}, toolutil.RenderOptions{}, nil},
		{"text download", base, data(map[string]any{"content": "x", "contentType": "text/plain", "bytes": float64(1)}), toolutil.RenderOptions{}, nil},
		{"binary download", base, &toolutil.Result{Data: map[string]any{"bytes": float64(1)}, Extra: []mcp.Content{&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{URI: "arcane://download/x", Blob: []byte{1}}}}}, toolutil.RenderOptions{}, nil},
		// A safe-mode preview is an error result that never reaches Finish,
		// so a value of that shape is Arcane's own and gets its steps.
		{"a value shaped like the old preview", func() *toolutil.ActionSpec { s := base(); s.RelatedActions = s.RelatedActions[:1]; return s }, data(map[string]any{"safeMode": true, "executed": false, "action": "image.pull"}), toolutil.RenderOptions{}, []string{"`container.get`"}},
		{"text resource is not a blob", func() *toolutil.ActionSpec { s := base(); s.RelatedActions = s.RelatedActions[:1]; return s }, &toolutil.Result{Data: map[string]any{"a": "b"}, Extra: []mcp.Content{&mcp.TextContent{Text: "t"}, &mcp.EmbeddedResource{Resource: &mcp.ResourceContents{URI: "u", Text: "t"}}}}, toolutil.RenderOptions{}, []string{"`container.get`"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := toolutil.NextSteps(tt.spec(), tt.res, tt.opts)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("NextSteps = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestFinish_DropInForToolResult checks that ToolResult is Finish with zero
// options: the same text (render, then next steps) and structured content,
// with the audience annotations on the text and on blob downloads.
func TestFinish_DropInForToolResult(t *testing.T) {
	blob := &mcp.EmbeddedResource{Resource: &mcp.ResourceContents{URI: "arcane://download/x", MIMEType: "application/gzip", Blob: []byte{1, 2}}}
	annotated := &mcp.EmbeddedResource{Resource: &mcp.ResourceContents{URI: "u", Blob: []byte{3}}, Annotations: &mcp.Annotations{Priority: 1}}
	textRes := &mcp.EmbeddedResource{Resource: &mcp.ResourceContents{URI: "t", Text: "x"}}
	tests := []struct {
		name string
		spec *toolutil.ActionSpec
		res  func() *toolutil.Result
	}{
		{"nil result", listSpec(), func() *toolutil.Result { return nil }},
		{"nil data", listSpec(), func() *toolutil.Result { return &toolutil.Result{} }},
		{"list", listSpec(), func() *toolutil.Result {
			return data(map[string]any{"items": []any{map[string]any{"id": "c1", "name": "web"}}})
		}},
		{"blob download", listSpec(), func() *toolutil.Result {
			return &toolutil.Result{Data: map[string]any{"bytes": float64(2)}, Extra: []mcp.Content{blob, annotated, textRes}}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			old := toolutil.ToolResult(tt.spec, tt.res())
			got := toolutil.Finish(tt.spec, tt.res(), toolutil.RenderOptions{})
			if toolutil.JSONText(got.StructuredContent, "") != toolutil.JSONText(old.StructuredContent, "") || got.IsError {
				t.Fatalf("structured content %s, want %s", toolutil.JSONText(got.StructuredContent, ""), toolutil.JSONText(old.StructuredContent, ""))
			}
			if len(got.Content) != len(old.Content) {
				t.Fatalf("%d content blocks, want %d", len(got.Content), len(old.Content))
			}
			text, _ := got.Content[0].(*mcp.TextContent)
			oldText := resultText(t, old)
			if !strings.HasPrefix(text.Text, oldText) {
				t.Fatalf("text does not start with ToolResult's:\n%s\n---\n%s", text.Text, oldText)
			}
			if rest := strings.TrimPrefix(text.Text, oldText); rest != "" && !strings.HasPrefix(rest, "\n### Next steps\n\n") {
				t.Fatalf("unexpected addition %q", rest)
			}
			if text.Annotations == nil || !slices.Equal(text.Annotations.Audience, []mcp.Role{"assistant"}) {
				t.Fatalf("text annotations = %+v", text.Annotations)
			}
			checkExtras(t, tt.res(), got, old)
		})
	}
	if blob.Annotations != nil {
		t.Fatal("Finish modified the caller's content block")
	}
}

// checkExtras checks the extra blocks of got and old against the ones res
// carried.
func checkExtras(t *testing.T, res *toolutil.Result, got, old *mcp.CallToolResult) {
	t.Helper()
	if res == nil {
		return
	}
	for i := 1; i < len(got.Content); i++ {
		checkExtra(t, got.Content[i], res.Extra[i-1])
		checkExtra(t, old.Content[i], res.Extra[i-1])
	}
}

// checkExtra checks one extra block: a blob without annotations becomes a
// copy for the user, anything else is passed through as it is.
func checkExtra(t *testing.T, got, old mcp.Content) {
	t.Helper()
	er, isRes := old.(*mcp.EmbeddedResource)
	if !isRes || len(er.Resource.Blob) == 0 || er.Annotations != nil {
		if got != old {
			t.Fatalf("block %T replaced", old)
		}
		return
	}
	g, _ := got.(*mcp.EmbeddedResource)
	if g == er || g.Resource != er.Resource || g.Annotations == nil || !slices.Equal(g.Annotations.Audience, []mcp.Role{"user"}) {
		t.Fatalf("blob block = %+v", g)
	}
}

func TestFinish_NormalizesEveryWriter(t *testing.T) {
	own := &toolutil.ActionSpec{ID: "a.d", Domain: "a", Action: "d", RelatedActions: []string{"a.c"}}
	toolutil.RegisterRenderer("a.d", func(*toolutil.ActionSpec, *toolutil.Result) string { return "## no newline" })
	t.Cleanup(func() { toolutil.UnregisterRenderer("a.d") })
	if text := resultText(t, toolutil.Finish(own, data(map[string]any{}), toolutil.RenderOptions{})); text != "## no newline\n\n### Next steps\n\n- `a.c`\n" {
		t.Fatalf("text:\n%q", text)
	}

	spec := &toolutil.ActionSpec{ID: "a.b", Domain: "a", Action: "b", NextSteps: []string{"Next\x1b[31m `a.c`\x00"}}
	text := resultText(t, toolutil.Finish(spec, data(map[string]any{"k": "v"}), toolutil.RenderOptions{}))
	if !strings.HasSuffix(text, "### Next steps\n\n- Next `a.c`\n") {
		t.Fatalf("text:\n%q", text)
	}
}

func TestRegisterRenderer(t *testing.T) {
	const id = "test.bespoke"
	toolutil.RegisterRenderer(id, func(_ *toolutil.ActionSpec, res *toolutil.Result) string {
		if res.Data["skip"] != nil {
			return ""
		}
		return "## Bespoke\x1b[0m\n\n" + toolutil.EscapeInline("<v>") + "\n"
	})
	t.Cleanup(func() { toolutil.UnregisterRenderer(id) })
	spec := &toolutil.ActionSpec{ID: id, Domain: "test", Action: "bespoke", RelatedActions: []string{"test.other"}}

	if got := toolutil.Render(spec, data(map[string]any{"a": "b"})); got != "## Bespoke\n\n`<v>`\n" {
		t.Fatalf("registered renderer not used: %q", got)
	}
	if got := toolutil.Render(spec, data(map[string]any{"skip": true})); !strings.Contains(got, "## test.bespoke\n\n- **skip**: true") {
		t.Fatalf("empty answer did not fall back to the generic renderer: %q", got)
	}
	if got := toolutil.Render(spec, &toolutil.Result{Text: "own"}); got != "own" {
		t.Fatalf("handler text should win: %q", got)
	}
	if got := resultText(t, toolutil.Finish(spec, data(map[string]any{"a": "b"}), toolutil.RenderOptions{})); !strings.HasSuffix(got, "`<v>`\n\n### Next steps\n\n- `test.other`\n") {
		t.Fatalf("next steps not added after a registered renderer: %q", got)
	}
	if !slices.Contains(toolutil.RegisteredRenderers(), id) {
		t.Fatal("RegisteredRenderers misses the registration")
	}

	panics := []struct {
		name string
		id   string
		fn   toolutil.RendererFunc
	}{
		{"duplicate", id, func(*toolutil.ActionSpec, *toolutil.Result) string { return "" }},
		{"empty ID", "", func(*toolutil.ActionSpec, *toolutil.Result) string { return "" }},
		{"nil function", "test.nil", nil},
	}
	for _, p := range panics {
		t.Run(p.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("no panic")
				}
			}()
			toolutil.RegisterRenderer(p.id, p.fn)
		})
	}
}

func TestValidateRendering(t *testing.T) {
	const id = "test.unknown_renderer"
	specs := []toolutil.ActionSpec{
		{ID: "a.b", NextSteps: []string{"Then `a.c`.", "Not an ID: `v1.2` or `A.B`."}},
		{ID: "a.c", NextSteps: []string{"Use `gone.action` and `a.b`."}},
	}
	err := toolutil.ValidateRendering(specs)
	if err == nil || !strings.Contains(err.Error(), `a.c: next step names "gone.action"`) || strings.Contains(err.Error(), "v1.2") {
		t.Fatalf("err = %v", err)
	}
	toolutil.RegisterRenderer(id, func(*toolutil.ActionSpec, *toolutil.Result) string { return "" })
	t.Cleanup(func() { toolutil.UnregisterRenderer(id) })
	err = toolutil.ValidateRendering(specs[:1])
	if err == nil || !strings.Contains(err.Error(), `a renderer is registered for "test.unknown_renderer", which is not a declared action`) {
		t.Fatalf("err = %v", err)
	}
}
