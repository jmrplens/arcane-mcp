// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// renderCase is one Render call and what its text must and must not contain.
type renderCase struct {
	name    string
	spec    *toolutil.ActionSpec
	res     *toolutil.Result
	want    []string
	notWant []string
}

func runRenderCases(t *testing.T, tests []renderCase) {
	t.Helper()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := tt.spec
			if spec == nil {
				spec = &toolutil.ActionSpec{ID: "a.b", Domain: "a", Action: "b"}
			}
			got := toolutil.Render(spec, tt.res)
			for _, w := range tt.want {
				if !strings.Contains(got, w) {
					t.Errorf("Render missing %q:\n%s", w, got)
				}
			}
			for _, w := range tt.notWant {
				if strings.Contains(got, w) {
					t.Errorf("Render contains %q:\n%s", w, got)
				}
			}
		})
	}
}

func data(m map[string]any) *toolutil.Result { return &toolutil.Result{Data: m} }

// listSpec is a list action with a get sibling and paging parameters.
func listSpec() *toolutil.ActionSpec {
	return &toolutil.ActionSpec{
		ID: "container.list", Domain: "container", Action: "list", Title: "List containers",
		RelatedActions: []string{"container.get", "container.counts"},
		InputSchema:    map[string]any{"type": "object", "properties": map[string]any{"start": map[string]any{}, "limit": map[string]any{}}},
	}
}

func TestRender_SummaryAndPagination(t *testing.T) {
	spec := listSpec()
	runRenderCases(t, []renderCase{
		{"nil result", spec, nil, nil, []string{"#"}},
		{"text override wins", spec, &toolutil.Result{Text: "custom text", Data: map[string]any{"a": 1}}, []string{"custom text"}, []string{"##", "**a**"}},
		{"untitled heading is the ID", nil, data(map[string]any{"x": "y"}), []string{"## a.b\n\n- **x**: y\n"}, nil},
		{"titled heading", spec, data(map[string]any{"items": []any{}}), []string{"## List containers (container.list)\n\n"}, nil},
		{"more pages", spec, data(map[string]any{
			"items":      []any{map[string]any{"id": "c1", "name": "a"}, map[string]any{"id": "c2", "name": "b"}},
			"pagination": map[string]any{"totalItems": json.Number("12"), "currentPage": json.Number("1"), "totalPages": json.Number("6")},
		}), []string{"2 item(s) - 12 total, page 1 of 6 (use start/limit to page)\n\n| id | name |\n| --- | --- |\n| c1 | a |\n| c2 | b |\n"}, []string{"pagination", "Fields not shown"}},
		{"last page", spec, data(map[string]any{
			"items":      []any{},
			"pagination": map[string]any{"totalItems": float64(3), "currentPage": float64(2), "totalPages": float64(2)},
		}), []string{"0 item(s) - 3 total, page 2 of 2\n\nNo items.\n"}, []string{"use start/limit"}},
		{"an empty list counted", spec, data(map[string]any{
			"items":      []any{},
			"pagination": map[string]any{"totalItems": float64(0), "currentPage": float64(1), "totalPages": float64(0)},
		}), []string{"0 item(s) - 0 total, page 1 of 0\n"}, []string{"not counted"}},
		{"uncounted total, last page", spec, data(map[string]any{
			"items":      []any{},
			"pagination": map[string]any{"totalItems": float64(-1), "currentPage": float64(1), "totalPages": float64(-1), "hasNextPage": false},
		}), []string{"0 item(s) - total not counted, page 1\n\nNo items.\n"}, []string{"-1", "use start/limit"}},
		{"uncounted total, more pages", spec, data(map[string]any{
			"items":      []any{map[string]any{"id": "c1", "name": "a"}},
			"pagination": map[string]any{"totalItems": json.Number("-1"), "currentPage": json.Number("2"), "totalPages": json.Number("-1"), "hasNextPage": true},
		}), []string{"1 item(s) - total not counted, page 2 (more pages, use start/limit to page)\n"}, []string{"-1"}},
		{"uncounted total with a page count", spec, data(map[string]any{
			"items":      []any{},
			"pagination": map[string]any{"totalItems": float64(-1), "currentPage": float64(1), "totalPages": float64(3)},
		}), []string{"0 item(s) - total not counted, page 1 of 3 (use start/limit to page)\n"}, []string{"-1"}},
		{"page without total pages", spec, data(map[string]any{"items": []any{}, "pagination": map[string]any{"totalItems": float64(4), "currentPage": float64(1)}}), []string{"0 item(s) - 4 total\n"}, []string{"page 1"}},
		{"total pages without page", spec, data(map[string]any{"items": []any{}, "pagination": map[string]any{"totalItems": float64(4), "totalPages": float64(2)}}), []string{"0 item(s) - 4 total\n"}, []string{"page"}},
		{"total only, no items", spec, data(map[string]any{"pagination": map[string]any{"totalItems": float64(3)}}), []string{"3 total\n\nNo data.\n"}, nil},
		{"pagination without total is a field", spec, data(map[string]any{"pagination": map[string]any{"currentPage": float64(1)}}), []string{"- **pagination**:\n  - **currentPage**: 1\n"}, []string{"total"}},
		{"bad number", spec, data(map[string]any{"pagination": map[string]any{"totalItems": json.Number("x")}}), []string{"- **totalItems**: x"}, []string{" total"}},
		{"string numbers ignored", spec, data(map[string]any{"items": []any{}, "pagination": map[string]any{"totalItems": "4"}}), []string{"0 item(s)\n"}, []string{"4 total"}},
		{"null items is an empty list", spec, data(map[string]any{"items": nil}), []string{"0 item(s)\n\nNo items.\n"}, nil},
		{"empty object", spec, data(map[string]any{}), []string{"No data.\n"}, nil},
		{"nil data", spec, &toolutil.Result{}, []string{"No data.\n"}, nil},
		{"list with counts alongside", spec, data(map[string]any{
			"items":  []any{map[string]any{"id": "c1", "name": "web"}},
			"counts": map[string]any{"running": float64(1), "stopped": float64(0)},
		}), []string{"| c1 | web |\n\n- **counts**:\n  - **running**: 1\n  - **stopped**: 0\n"}, nil},
	})
}

func TestRender_Object(t *testing.T) {
	deep := map[string]any{"a": map[string]any{"b": map[string]any{"c": map[string]any{"d": "e"}}}}
	runRenderCases(t, []renderCase{
		{"key fields first, dotted paths, then the rest sorted", &toolutil.ActionSpec{
			ID: "container.get", Domain: "container", Action: "get",
			Rendering: toolutil.RenderHint{KeyFields: []string{"state.status", "image"}},
		}, data(map[string]any{
			"zeta": "z", "image": "busybox", "id": "c1", "alpha": true,
			"state": map[string]any{"status": "running", "running": true},
		}), []string{"- **state.status**: running\n- **image**: busybox\n- **id**: c1\n- **alpha**: true\n- **state**:\n  - **running**: true\n  - **status**: running\n- **zeta**: z\n"}, nil},
		{"html escaped inline, verbatim in JSON", nil, data(map[string]any{"cmd": "a && b <c>", "list": []any{map[string]any{"h": "<b>"}}}), []string{`- **cmd**: a && b \<c>`, `"h": "<b>"`}, []string{`\u003c`}},
		{"unencodable value falls back to %v", nil, data(map[string]any{"ch": make(chan int)}), []string{"```json\nmap[ch:"}, nil},
		{"null fields left out", nil, data(map[string]any{"a": nil, "b": "x", "m": map[string]any{"n": nil, "o": float64(1)}}), []string{"- **b**: x\n- **m**:\n  - **o**: 1\n"}, []string{"**a**", "**n**"}},
		{"nested sub-lists", nil, data(map[string]any{"m": map[string]any{"inner": map[string]any{"x": "y"}, "z": nil, "a": float64(1)}}), []string{"- **m**:\n  - **a**: 1\n  - **inner**:\n    - **x**: y\n"}, []string{"**z**"}},
		{"empty object and array", nil, data(map[string]any{"labels": map[string]any{}, "ports": []any{}}), []string{"- **labels**: {}\n", "- **ports**: []\n"}, nil},
		{"short scalar array inline", nil, data(map[string]any{"tags": []any{"a", "b", float64(3), true}}), []string{"- **tags**: a, b, 3, true\n"}, nil},
		{"array with a comma goes to JSON", nil, data(map[string]any{"cmd": []any{"sh", "-c", "a, b"}}), []string{"```json\n{\n  \"cmd\": [\n    \"sh\",\n    \"-c\",\n    \"a, b\"\n  ]\n}\n```\n"}, []string{"- **cmd**"}},
		{"long array goes to JSON", nil, data(map[string]any{"n": []any{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11"}}), []string{"```json", `"11"`}, []string{"- **n**"}},
		{"array with a multi-line string goes to JSON", nil, data(map[string]any{"n": []any{"a\nb"}}), []string{"```json"}, nil},
		{"array of objects goes to JSON", nil, data(map[string]any{"id": "x", "mounts": []any{map[string]any{"src": "/a"}}}), []string{"- **id**: x\n\n```json\n{\n  \"mounts\": ["}, nil},
		{"object nested too deep goes to JSON", nil, data(deep), []string{"```json\n{\n  \"a\": {\n    \"b\": {\n      \"c\": {\n        \"d\": \"e\""}, []string{"- **a**"}},
		{"object with too many keys goes to JSON", nil, data(map[string]any{"env": manyKeys(13)}), []string{"```json"}, []string{"- **env**"}},
		{"object with twelve keys is a sub-list", nil, data(map[string]any{"env": manyKeys(12)}), []string{"- **env**:\n  - **k00**: v"}, []string{"```json"}},
		{"multi-line text in its own section", nil, data(map[string]any{"name": "n", "compose": "services:\n  web: {}\n"}), []string{"- **name**: n\n\n### compose\n\n```\nservices:\n  web: {}\n```\n"}, nil},
		{"multi-line text holding a fence", nil, data(map[string]any{"readme": "a\n```\nb"}), []string{"````\na\n```\nb\n````\n"}, nil},
		{"line breaks in a key and a value fold", nil, data(map[string]any{"we\nird": "a\r\nb"}), []string{"### we ird\n"}, nil},
		{"non-ASCII kept", nil, data(map[string]any{"name": "café ☕ 日本"}), []string{"- **name**: café ☕ 日本\n"}, nil},
		{"identity and state fields before the rest", nil, data(map[string]any{"aaa": "1", "status": "up", "name": "n"}), []string{"- **name**: n\n- **status**: up\n- **aaa**: 1\n"}, nil},
	})
}

func manyKeys(n int) map[string]any {
	m := make(map[string]any, n)
	for i := range n {
		m[fmt.Sprintf("k%02d", i)] = "v"
	}
	return m
}

func TestRender_TextDownload(t *testing.T) {
	runRenderCases(t, []renderCase{
		{"text with its metadata and note", nil, data(map[string]any{
			"content": "line1", "filename": "app.log", "contentType": "text/plain", "bytes": float64(5), "truncated": true, "note": "Output truncated.",
		}), []string{"## a.b\n\nFile: app.log\n\n- **bytes**: 5\n- **contentType**: text/plain\n- **truncated**: true\n\n```\nline1\n```\nOutput truncated.\n"}, []string{"```json"}},
		{"trailing newline kept once, no name", nil, data(map[string]any{"content": "l\n", "contentType": "text/plain", "bytes": float64(2)}), []string{"## a.b\n\n- **bytes**: 2\n- **contentType**: text/plain\n\n```\nl\n```\n"}, []string{"File:", "l\n\n```"}},
		{"backticks in the text lengthen the fence", nil, data(map[string]any{"content": "a ``` b ````", "contentType": "text/plain", "bytes": float64(12)}), []string{"`````\na ``` b ````\n`````\n"}, nil},
		{"other fields of a download are kept", nil, data(map[string]any{
			"content": "c", "contentType": "text/plain", "bytes": float64(1), "meta": map[string]any{"a": "b"}, "list": []any{map[string]any{"k": "v"}}, "x": nil, "note": float64(3),
		}), []string{"- **bytes**: 1\n- **contentType**: text/plain\n- **meta**:\n  - **a**: b\n- **note**: 3\n\n```json\n{\n  \"list\": [", "```\nc\n```\n"}, []string{"**x**"}},
		{"content without the download shape is an object", nil, data(map[string]any{"content": "c", "mimeType": "text/plain"}), []string{"## a.b\n\n- **content**: c\n- **mimeType**: text/plain\n"}, []string{"```"}},
		{"multi-line content alone is a section", nil, data(map[string]any{"content": "a\nb"}), []string{"## a.b\n\n### content\n\n```\na\nb\n```\n"}, []string{"\n\n\n"}},
		{"two multi-line sections", nil, data(map[string]any{"content": "a\nb", "envContent": "X=1\nY=2"}), []string{"## a.b\n\n### content\n\n```\na\nb\n```\n\n### envContent\n\n```\nX=1\nY=2\n```\n"}, nil},
		{"non-string content is a field", nil, data(map[string]any{"content": float64(3), "contentType": "x", "bytes": float64(1)}), []string{"- **content**: 3\n"}, []string{"```"}},
	})
}

// TestRender_ContentResults renders the shapes of every action whose result
// has a content field (from Arcane's v2.16.1 schemas and the download code),
// and checks that no field but a null one is missing from the text.
func TestRender_ContentResults(t *testing.T) {
	compose := "services:\n  web:\n    image: nginx\n"
	tests := []struct {
		name string
		data map[string]any
		want []string
	}{
		{"template.content", map[string]any{
			"content": compose, "envContent": "PORT=80\n",
			"envVariables": []any{map[string]any{"key": "PORT", "value": "80"}},
			"services":     []any{"web"},
			"template":     map[string]any{"id": "t1", "name": "nginx", "isCustom": false},
		}, []string{"- **services**: web\n", "- **template**:\n  - **id**: t1\n  - **isCustom**: false\n  - **name**: nginx\n", "### content\n\n```\n" + compose + "```\n", "### envContent\n\n```\nPORT=80\n```\n", `"envVariables": [`, `"key": "PORT"`}},
		{"template.get", map[string]any{
			"id": "t1", "name": "nginx", "description": "web server", "content": compose, "envContent": "", "isCustom": true, "isRemote": false,
			"metadata": map[string]any{"tags": []any{"web"}}, "registry": nil, "registryId": nil,
		}, []string{"- **id**: t1\n- **name**: nginx\n- **description**: web server\n", "- **envContent**: \n", "- **isCustom**: true\n", "- **metadata**:\n  - **tags**: web\n", "### content\n"}},
		{"project.workspace_file_get", map[string]any{
			"content": "A=1\n", "editable": true, "mimeType": "text/plain", "name": ".env", "path": "/p/.env", "readOnlyReason": "", "relativePath": ".env", "size": float64(4),
		}, []string{"- **name**: .env\n", "- **size**: 4\n", "- **editable**: true\n", "- **mimeType**: text/plain\n", "- **path**: /p/.env\n", "- **relativePath**: .env\n", "### content\n\n```\nA=1\n```\n"}},
		{"build.file_get", map[string]any{"content": "FROM busybox\n", "mimeType": "text/plain", "contentEncoding": "utf-8"}, []string{"- **contentEncoding**: utf-8\n- **mimeType**: text/plain\n\n### content\n\n```\nFROM busybox\n```\n"}},
		{"build.file_get, base64", map[string]any{"content": "AAEC", "mimeType": "application/octet-stream", "contentEncoding": "base64"}, []string{"- **content**: AAEC\n- **contentEncoding**: base64\n"}},
		{"text download (logs_download, compose download)", map[string]any{"content": "a\nb\n", "contentType": "text/plain", "bytes": float64(4), "truncated": false, "filename": "web.log"}, []string{"File: web.log\n\n- **bytes**: 4\n- **contentType**: text/plain\n- **truncated**: false\n\n```\na\nb\n```\n"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := toolutil.Render(&toolutil.ActionSpec{ID: "a.b"}, &toolutil.Result{Data: tt.data})
			for _, w := range tt.want {
				if !strings.Contains(got, w) {
					t.Errorf("Render missing %q:\n%s", w, got)
				}
			}
			assertEveryField(t, tt.data, got)
		})
	}
}

func TestRender_List(t *testing.T) {
	spec := listSpec()
	spec.Rendering = toolutil.RenderHint{Columns: []string{"id", "names", "state.status", "missing"}}
	row := func(i int) any {
		return map[string]any{"id": fmt.Sprintf("c%d", i), "names": []any{"web"}, "state": map[string]any{"status": "running"}, "labels": map[string]any{"a": "b"}}
	}
	many := func(n int) []any {
		out := make([]any, n)
		for i := range out {
			out[i] = row(i)
		}
		return out
	}
	buildList := &toolutil.ActionSpec{ID: "image.build_list", Domain: "image", Action: "build_list", RelatedActions: []string{"image.build_get", "image.get"}, Rendering: toolutil.RenderHint{Columns: []string{"id", "status"}}}
	noGet := &toolutil.ActionSpec{ID: "x.list", Domain: "x", Action: "list", RelatedActions: []string{"x.counts"}}
	runRenderCases(t, []renderCase{
		{
			"hint columns with a dotted path, hidden fields named", spec, data(map[string]any{"items": []any{row(1)}}),
			[]string{"| id | names | state.status |\n| --- | --- | --- |\n| c1 | web | running |\n", "\nFields not shown in the table: labels, state. The structured content has every field of every item. `container.get` returns one item in full.\n"},
			[]string{"missing"},
		},
		{"nothing hidden, no note", spec, data(map[string]any{"items": []any{map[string]any{"id": "c1", "names": []any{"a"}, "empty": "", "none": nil, "list": []any{}, "obj": map[string]any{}}}}), []string{"| c1 | a |\n"}, []string{"Fields not shown"}},
		{"get sibling of a prefixed list", buildList, data(map[string]any{"items": []any{map[string]any{"id": "b1", "status": "ok", "output": "x", "durationMs": float64(5)}}}), []string{"Fields not shown in the table: durationMs, output. The structured content has every field of every item. `image.build_get` returns one item in full.\n"}, nil},
		{"no get action named when none is related", noGet, data(map[string]any{"items": []any{map[string]any{"id": "1", "name": "n", "extra": "e", "status": "s", "kind": "k", "type": "t", "mode": "m", "scope": "x"}}}), []string{"Fields not shown in the table: extra, status. The structured content has every field of every item.\n"}, []string{"returns one item"}},
		{"many hidden fields are capped", noGet, data(map[string]any{"items": []any{manyHidden()}}), []string{"Fields not shown in the table: h00, h01, h02, h03, h04, h05, h06, h07, h08, h09, h10, h11 (+3 more)."}, []string{"h12"}},
		{
			"hint that does not fit falls back to heuristics", &toolutil.ActionSpec{ID: "a.list", Domain: "a", Action: "list", Rendering: toolutil.RenderHint{Columns: []string{"nope", "id"}}},
			data(map[string]any{"items": []any{map[string]any{"id": "1", "name": "n", "status": "up"}}}),
			[]string{"| id | name | status |\n"},
			nil,
		},
		{"heuristics fill up with other fields", nil, data(map[string]any{"items": []any{map[string]any{"id": "1", "zeta": "z", "beta": "b", "obj": map[string]any{"a": "b"}}}}), []string{"| id | beta | zeta |\n| --- | --- | --- |\n| 1 | b | z |\n", "Fields not shown in the table: obj."}, nil},
		{"identity column repeating another is dropped", nil, data(map[string]any{"items": []any{map[string]any{"id": "v1", "name": "v1", "driver": "local"}}}), []string{"| id | driver |\n| --- | --- |\n| v1 | local |\n"}, []string{"| name", "Fields not shown"}},
		{
			"repeat found past a non-identity column", &toolutil.ActionSpec{ID: "a.list", Domain: "a", Action: "list", Rendering: toolutil.RenderHint{Columns: []string{"status", "id", "name"}}},
			data(map[string]any{"items": []any{map[string]any{"status": "up", "id": "v1", "name": "v1"}}}),
			[]string{"| status | id |\n"},
			[]string{"| name", "Fields not shown"},
		},
		{
			"hinted columns no cell can show are skipped", &toolutil.ActionSpec{ID: "a.list", Domain: "a", Action: "list", Rendering: toolutil.RenderHint{Columns: []string{"id", "ports", "cfg", "name"}}},
			data(map[string]any{"items": []any{map[string]any{"id": "1", "name": "n", "ports": []any{map[string]any{"p": float64(80)}}, "cfg": map[string]any{"a": "b"}}}}),
			[]string{"| id | name |\n", "Fields not shown in the table: cfg, ports."},
			nil,
		},
		{"flags that agree are both kept", nil, data(map[string]any{"items": []any{map[string]any{"id": "n1", "inUse": true, "enabled": true}}}), []string{"| id | enabled | inUse |\n| --- | --- | --- |\n| n1 | true | true |\n"}, nil},
		{"column empty in every row is dropped", nil, data(map[string]any{"items": []any{map[string]any{"id": "1", "name": "a", "status": ""}, map[string]any{"id": "2", "name": "b"}}}), []string{"| id | name |\n"}, []string{"status"}},
		{"objects with nothing a cell shows are JSON", nil, data(map[string]any{"items": []any{map[string]any{"a": map[string]any{"b": "c"}}}}), []string{"1 item(s)\n\n```json\n[\n  {\n    \"a\": {"}, []string{"| "}},
		{"scalar items are a bullet list", nil, data(map[string]any{"items": []any{"a", "b|c", float64(3), nil, "x\ny"}}), []string{"- a\n- b|c\n- 3\n- \n- x y\n"}, nil},
		{"mixed items are JSON", nil, data(map[string]any{"items": []any{map[string]any{"a": "b"}, "c"}}), []string{"```json\n[\n  {\n    \"a\": \"b\"\n  },\n  \"c\"\n]\n```\n"}, nil},
		{
			"rows capped, paging named", spec, data(map[string]any{"items": many(toolutil.MaxListRows + 1)}),
			[]string{"51 item(s)", "| c49 |", "\nOnly the first 50 of the 51 items of this page are shown. The structured content has them all. To read the rest as text, page with start and limit (limit 50 or less).\n"},
			[]string{"| c50 |"},
		},
		{
			"rows capped without paging", noGet, data(map[string]any{"items": manyScalars(toolutil.MaxListRows + 2)}),
			[]string{"- s49\n", "Only the first 50 of the 52 items of this page are shown. The structured content has them all. To read the rest as text, narrow the list with its filters.\n"},
			[]string{"- s50"},
		},
		{"exactly the cap is not cut", spec, data(map[string]any{"items": many(toolutil.MaxListRows)}), []string{"| c49 |"}, []string{"Only the first"}},
	})
}

func manyHidden() map[string]any {
	m := map[string]any{"id": "1", "name": "n", "status": "s", "kind": "k", "type": "t", "mode": "m"}
	for i := range 15 {
		m[fmt.Sprintf("h%02d", i)] = "x"
	}
	return m
}

func manyScalars(n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = fmt.Sprintf("s%d", i)
	}
	return out
}

func TestRender_Cells(t *testing.T) {
	long := strings.Repeat("x", 100)
	longID := strings.Repeat("a", 100)
	accents := strings.Repeat("é", 100)
	one := func(item map[string]any) *toolutil.Result { return data(map[string]any{"items": []any{item}}) }
	runRenderCases(t, []renderCase{
		{"pipe escaped", nil, one(map[string]any{"id": "1", "name": "a|b"}), []string{`| 1 | a\|b |`}, nil},
		{"backslash before a pipe doubled", nil, one(map[string]any{"id": "1", "name": `a\|b`}), []string{`| 1 | a\\\|b |`}, nil},
		{"backslashes without a pipe kept", nil, one(map[string]any{"id": "1", "name": `C:\x\`, "type": `p|q\`}), []string{`| 1 | C:\x\ | p\|q\ |`}, nil},
		{"newline folded", nil, one(map[string]any{"id": "1", "name": "a\nb\r\nc"}), []string{"| 1 | a b c |"}, nil},
		{
			"pipe in a column name escaped", &toolutil.ActionSpec{ID: "a.list", Domain: "a", Action: "list", Rendering: toolutil.RenderHint{Columns: []string{"id", "a|b"}}},
			one(map[string]any{"id": "1", "a|b": "v"}),
			[]string{`| id | a\|b |`},
			nil,
		},
		{"long text cut", nil, one(map[string]any{"id": "1", "description": long}), []string{"| " + strings.Repeat("x", 77) + "... |"}, []string{long}},
		{"long identifier never cut", nil, one(map[string]any{"id": longID}), []string{"| " + longID + " |"}, nil},
		{"identifier suffixes never cut", nil, one(map[string]any{"containerId": longID, "imageID": longID, "x.name": "n"}), []string{longID + " | " + longID}, []string{"..."}},
		{"non-ASCII cut by characters", nil, one(map[string]any{"id": "1", "description": accents}), []string{"| " + strings.Repeat("é", 77) + "... |"}, nil},
		{"array cell cut after three", nil, one(map[string]any{"id": "1", "names": []any{"a", "b", "c", "d", "e"}}), []string{"| 1 | a, b, c, +2 more |"}, nil},
		{
			"object in a hinted column is JSON", &toolutil.ActionSpec{ID: "a.list", Domain: "a", Action: "list", Rendering: toolutil.RenderHint{Columns: []string{"id", "v"}}},
			data(map[string]any{"items": []any{map[string]any{"id": "0", "v": nil}, map[string]any{"id": "1", "v": "s"}, map[string]any{"id": "2", "v": map[string]any{"k": "x"}}}}),
			[]string{"| 0 |  |", `| 2 | {"k":"x"} |`},
			nil,
		},
		{"missing value is an empty cell", nil, data(map[string]any{"items": []any{map[string]any{"id": "1", "name": "a"}, map[string]any{"id": "2"}}}), []string{"| 2 |  |"}, nil},
	})
}

func TestRender_ByteSizes(t *testing.T) {
	one := func(key string, v any) *toolutil.Result {
		return data(map[string]any{"items": []any{map[string]any{"id": "1", key: v}}, "total": map[string]any{key: v}})
	}
	tests := []struct {
		key      string
		v        any
		cell     string
		field    string
		notHuman bool
	}{
		{"size", float64(999), "999", "999", true},
		{"size", float64(1000), "1.0 kB", "1000 (1.0 kB)", false},
		{"size", float64(1_500_000_000), "1.5 GB", "1500000000 (1.5 GB)", false},
		{"size", float64(1e20), "100000.0 PB", "100000000000000000000 (100000.0 PB)", false},
		{"size", json.Number("2500"), "2.5 kB", "2500 (2.5 kB)", false},
		{"size", json.Number("1e400"), "1e400", "1e400", true},
		{"size", 3000, "3.0 kB", "3000 (3.0 kB)", false},
		{"size", int64(4_000_000), "4.0 MB", "4000000 (4.0 MB)", false},
		{"size", "5000", "5000", "5000", true},
		{"size", float64(-5000), "-5000", "-5000", true},
		{"virtualSize", float64(2e6), "2.0 MB", "2000000 (2.0 MB)", false},
		{"SizeBytes", float64(2e6), "2.0 MB", "2000000 (2.0 MB)", false},
		{"memoryUsageBytes", float64(2e6), "2.0 MB", "2000000 (2.0 MB)", false},
		{"imageSpaceReclaimed", float64(2e6), "2.0 MB", "2000000 (2.0 MB)", false},
		{"shm_size", float64(2e6), "2.0 MB", "2000000 (2.0 MB)", false},
		{"subnetSize", float64(5000), "5000", "5000", true},
		{"fontSize", float64(5000), "5000", "5000", true},
		{"pageSize", float64(5000), "5000", "5000", true},
		{"maxImageUploadSize", float64(5000), "5000", "5000", true},
		{"count", float64(5000), "5000", "5000", true},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s=%v", tt.key, tt.v), func(t *testing.T) {
			got := toolutil.Render(&toolutil.ActionSpec{ID: "a.b"}, one(tt.key, tt.v))
			if !strings.Contains(got, "| 1 | "+tt.cell+" |") {
				t.Errorf("cell: want %q in\n%s", tt.cell, got)
			}
			if !strings.Contains(got, "  - **"+tt.key+"**: "+tt.field+"\n") {
				t.Errorf("field: want %q in\n%s", tt.field, got)
			}
			if tt.notHuman && strings.Contains(got, "B)") {
				t.Errorf("humanized a value that is not a byte count:\n%s", got)
			}
		})
	}
}

func TestOverlayApply_Rendering(t *testing.T) {
	base := []toolutil.ActionSpec{{ID: "a.list", Rendering: toolutil.RenderHint{Columns: []string{"x"}, KeyFields: []string{"k"}}}}
	tests := []struct {
		name string
		r    toolutil.Refinement
		want toolutil.RenderHint
	}{
		{"empty keeps the generated hint", toolutil.Refinement{}, toolutil.RenderHint{Columns: []string{"x"}, KeyFields: []string{"k"}}},
		{"columns replace", toolutil.Refinement{Rendering: toolutil.RenderHint{Columns: []string{"id", "name"}}}, toolutil.RenderHint{Columns: []string{"id", "name"}, KeyFields: []string{"k"}}},
		{"key fields replace", toolutil.Refinement{Rendering: toolutil.RenderHint{KeyFields: []string{"id"}}}, toolutil.RenderHint{Columns: []string{"x"}, KeyFields: []string{"id"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := toolutil.Overlay{"a.list": tt.r}.Apply(base)
			if err != nil {
				t.Fatal(err)
			}
			if got := out[0].Rendering; !slices.Equal(got.Columns, tt.want.Columns) || !slices.Equal(got.KeyFields, tt.want.KeyFields) {
				t.Fatalf("Rendering = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestOverlayApply_NextSteps(t *testing.T) {
	base := []toolutil.ActionSpec{{ID: "image.pull", NextSteps: []string{"generated"}}}
	tests := []struct {
		name string
		r    toolutil.Refinement
		want []string
	}{
		{"empty keeps", toolutil.Refinement{}, []string{"generated"}},
		{"appended", toolutil.Refinement{NextSteps: []string{"Redeploy with `project.redeploy`."}}, []string{"generated", "Redeploy with `project.redeploy`."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := toolutil.Overlay{"image.pull": tt.r}.MustApply(base)
			if !slices.Equal(out[0].NextSteps, tt.want) {
				t.Fatalf("NextSteps = %q, want %q", out[0].NextSteps, tt.want)
			}
		})
	}
}

// TestToolResult_StructuredContentIsTheWholeValue checks that the text may
// leave rows and fields out but the structured content never does, and that
// rendering does not touch the value.
func TestToolResult_StructuredContentIsTheWholeValue(t *testing.T) {
	items := make([]any, toolutil.MaxListRows+5)
	for i := range items {
		items[i] = map[string]any{"id": strconv.Itoa(i), "name": "n", "labels": map[string]any{"a": "b"}, "nil": nil}
	}
	value := map[string]any{"items": items, "pagination": map[string]any{"totalItems": float64(len(items))}}
	want := toolutil.JSONText(value, "")
	res := toolutil.ToolResult(listSpec(), &toolutil.Result{Data: value})
	if got := toolutil.JSONText(res.StructuredContent, ""); got != want {
		t.Fatalf("structured content changed:\n got %s\nwant %s", got, want)
	}
	if res.IsError || len(res.Content) != 1 {
		t.Fatalf("result = %+v", res)
	}
}

// assertEveryField fails when a non-null field of data is missing from the
// text: as a field line, a section, a JSON key, or (content and filename of
// a download) by its value.
func assertEveryField(t *testing.T, data map[string]any, got string) {
	t.Helper()
	for k, v := range data {
		if str, isString := v.(string); isString && (k == "content" || k == "filename") {
			if !strings.Contains(got, str) {
				t.Errorf("%s value missing from the text:\n%s", k, got)
			}
			continue
		}
		if v != nil && !strings.Contains(got, "**"+k+"**") && !strings.Contains(got, "### "+k+"\n") && !strings.Contains(got, `"`+k+`"`) {
			t.Errorf("field %s missing from the text:\n%s", k, got)
		}
	}
}
