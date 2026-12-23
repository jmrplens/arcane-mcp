// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// The safe-mode preview has its own rendering: a NOT EXECUTED line, the
// request line, the query, whether the call is destructive, then the
// parameters and the body; the structured content keeps its fields and
// gains destructive.
func TestDispatch_SafeMode_PreviewRendering(t *testing.T) {
	handlerSpec := func(method string) *toolutil.ActionSpec {
		return &toolutil.ActionSpec{
			ID: "h.run", Domain: "h", Action: "run", Title: "Run", Mutating: true, Method: method, Path: "/things/{id}",
			InputSchema: map[string]any{"type": "object"},
			Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
				t.Fatal("a handler ran in safe mode")
				return nil, nil
			},
		}
	}
	destructive := func(op string) *toolutil.ActionSpec {
		s := opSpec(t, op)
		s.Destructive = true
		return s
	}
	tests := []struct {
		name        string
		spec        *toolutil.ActionSpec
		args        map[string]any
		destructive bool
		want        []string
		notWant     []string
	}{
		{
			name: "JSON body", spec: opSpec(t, "create-volume"), args: map[string]any{"name": "v1", "labels": map[string]any{"a": "b"}},
			want: []string{
				"## Safe mode preview: ", "**NOT EXECUTED.** Safe mode is on (ARCANE_MCP_SAFE_MODE or --safe-mode)",
				"- **Request**: `POST /api/agents/0/volumes`\n", "- **Destructive**: no\n",
				"### Parameters\n\n```json\n{\n  \"labels\": {\n    \"a\": \"b\"\n  },\n  \"name\": \"v1\"\n}\n```",
				"### Body\n\n```json\n", "Tell the user that nothing ran.",
			},
			notWant: []string{"- **Query**", "### Next steps", "- **safeMode**"},
		},
		{
			name: "destructive with a query", spec: destructive("delete-container"), args: map[string]any{"containerId": "c1", "force": true},
			destructive: true,
			want:        []string{"- **Request**: `DELETE /api/agents/0/containers/c1`", "- **Query**: `force=true`", "- **Destructive**: yes (it would need confirmation outside safe mode)"},
			notWant:     []string{"### Body"},
		},
		{
			name: "confirmation note", spec: func() *toolutil.ActionSpec {
				s := destructive("delete-container")
				s.ConfirmNote = &toolutil.ConfirmNote{Text: "Its volumes go too."}
				return s
			}(), args: map[string]any{"containerId": "c1"}, destructive: true,
			want: []string{"- **Destructive**: yes", "- **Confirmation note**: Its volumes go too.\n"},
		},
		{
			name: "raw body described, not echoed", spec: opSpec(t, "upload-chunk"),
			args:    map[string]any{"kind": "image", "uploadId": "u", "index": 0, "content": "raw-bytes-here"},
			want:    []string{"- **Body**: application/octet-stream, 14 bytes (not shown)"},
			notWant: []string{"### Body", "raw-bytes-here\n```"},
		},
		{
			name: "handler with a route", spec: handlerSpec("POST"), args: map[string]any{},
			want:    []string{"- **Request**: `POST /api/things/{id}`"},
			notWant: []string{"### Parameters"},
		},
		{
			name: "handler without a route", spec: handlerSpec(""), args: map[string]any{"x": 1},
			want: []string{"- **Request**: built by the action's handler at run time, not previewed", "### Parameters"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, deps := newArcaneServer(t, jsonHandler(200, `{}`))
			res := toolutil.Dispatch(context.Background(), deps, toolutil.Policy{SafeMode: true}, toolutil.Call{Spec: tt.spec, Args: tt.args, Confirm: true})
			text := resultText(t, res)
			if srv.count() != 0 {
				t.Fatalf("hits=%d: %q", srv.count(), text)
			}
			for _, w := range tt.want {
				if !strings.Contains(text, w) {
					t.Errorf("text %q\nmissing %q", text, w)
				}
			}
			for _, w := range tt.notWant {
				if strings.Contains(text, w) {
					t.Errorf("text %q\ncontains %q", text, w)
				}
			}
			data := previewOf(t, res, deps, tt.spec, tt.args)
			if data["safeMode"] != true || data["executed"] != false || data["action"] != tt.spec.ID || data["destructive"] != tt.destructive {
				t.Errorf("structured = %v", data)
			}
		})
	}
}

// A body past 2000 bytes is cut, and shown as text since it is no longer
// JSON.
func TestDispatch_SafeMode_PreviewLongBody(t *testing.T) {
	_, deps := newArcaneServer(t, jsonHandler(200, `{}`))
	args := map[string]any{"name": "v1", "labels": map[string]any{"big": strings.Repeat("x", 3000)}}
	spec := opSpec(t, "create-volume")
	res := toolutil.Dispatch(context.Background(), deps, toolutil.Policy{SafeMode: true}, toolutil.Call{Spec: spec, Args: args})
	text := resultText(t, res)
	if !strings.Contains(text, "### Body\n\n```text\n") || !strings.Contains(text, "...\n```") {
		t.Fatalf("text = %q", text)
	}
	body, _ := previewOf(t, res, deps, spec, args)["body"].(string)
	if len(body) != 2000+len("...") {
		t.Fatalf("previewed body is %d bytes", len(body))
	}
}

// The dedicated rendering keeps credentials hidden, in the parameters and
// the body, at any depth, and the preview carries no structured content.
func TestDispatch_SafeMode_PreviewRenderingHidesCredentials(t *testing.T) {
	_, deps := newArcaneServer(t, jsonHandler(200, `{}`))
	for _, tc := range []struct {
		op   string
		args map[string]any
		leak string
	}{
		{"change-password", map[string]any{"currentPassword": "old-pw-123", "newPassword": "new-pw-456"}, "-pw-"},
		{"update-podman-secret", map[string]any{"secretId": "s", "data": "hunter2-podman"}, "hunter2"},
		{"create-volume", map[string]any{"name": "v1", "options": map[string]any{"password": "nfs-pw-789"}}, "nfs-pw"},
	} {
		t.Run(tc.op, func(t *testing.T) {
			res := toolutil.Dispatch(context.Background(), deps, toolutil.Policy{SafeMode: true}, toolutil.Call{Spec: opSpec(t, tc.op), Args: tc.args, Confirm: true})
			text := resultText(t, res)
			raw, err := json.Marshal(res.StructuredContent)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(text, tc.leak) || strings.Contains(string(raw), tc.leak) {
				t.Fatalf("preview leaks %q:\n%s\n%s", tc.leak, text, raw)
			}
			if !strings.Contains(text, `"(hidden)"`) || !strings.Contains(text, "**NOT EXECUTED.**") {
				t.Fatalf("text = %q", text)
			}
		})
	}
}

// The preview no longer passes through Finish, which normalizes every
// successful result's text: its blocks normalize their own content
// (writeFenced), so a parameter carrying a bidirectional override or a
// zero-width character still reaches the text without them, although the
// JSON encoder leaves both as they are.
func TestDispatch_SafeMode_PreviewTextIsNormalized(t *testing.T) {
	_, deps := newArcaneServer(t, jsonHandler(200, `{}`))
	args := map[string]any{"name": "v1", "labels": map[string]any{"note": "ab\u202ecd\u200bef"}}
	res := toolutil.Dispatch(context.Background(), deps, toolutil.Policy{SafeMode: true}, toolutil.Call{Spec: opSpec(t, "create-volume"), Args: args})
	text := resultText(t, res)
	if strings.ContainsAny(text, "\u202e\u200b") || !strings.Contains(text, `"note": "abcdef"`) {
		t.Fatalf("text = %q", text)
	}
}

// Neither the parameters, the query, the body nor the request path of a
// preview repeat what environment variables, file contents and the login of
// a URL can hold: a variable keeps its name, contents are shown as their
// size and a URL loses its login. Every other value stays as it was sent.
func TestDispatch_SafeMode_PreviewHidesEnvContentsAndURLLogins(t *testing.T) {
	const leak = "s3cr3t-7f"
	for _, tc := range []struct {
		name string
		op   string
		args map[string]any
		want []string // in the parameters, and in the body when both is true
		both bool
	}{
		{
			"variables of a container", "create-container",
			map[string]any{"image": "nginx", "name": "web", "env": []any{
				"DB_PASSWORD=" + leak, "FROM_HOST", "EMPTY=", "not a name=" + leak, "URL=https://u:" + leak + "@db/x",
			}},
			[]string{`"image": "nginx"`, `"DB_PASSWORD=(hidden)"`, `"FROM_HOST"`, `"EMPTY="`, `"(hidden)"`, `"URL=(hidden)"`},
			true,
		},
		{
			"a quadlet's contents", "install-podman-quadlet",
			map[string]any{"name": "web.container", "content": "Environment=PASS=" + leak},
			[]string{`"name": "web.container"`, `"content": "(26 bytes)"`},
			true,
		},
		{
			"a manifest", "play-podman-kube",
			map[string]any{"yaml": "stringData: {p: " + leak + "}"},
			[]string{`"yaml": "(26 bytes)"`},
			true,
		},
		{
			"a repository URL with a login", "createGitRepository",
			map[string]any{"name": "r", "url": "https://bob:" + leak + "@git.example.com/x.git", "token": leak, "authType": "http"},
			[]string{`"url": "https://git.example.com/x.git"`, `"token": "(hidden)"`},
			true,
		},
		{
			"a global variable", "createVariable",
			map[string]any{"key": "GREETING", "value": leak, "isSecret": true},
			[]string{`"value": "(9 bytes)"`, `"isSecret": true`},
			true,
		},
		{
			"a URL in a query", "fetchTemplateRegistry",
			map[string]any{"url": "https://bob:" + leak + "@reg.example.com/t.json"},
			[]string{`"url": "https://reg.example.com/t.json"`, "**Query**: `url=https%3A%2F%2Freg.example.com%2Ft.json`"},
			false,
		},
		{
			"a URL in the path", "remove-image",
			map[string]any{"imageId": "https://bob:" + leak + "@reg.example.com/app"},
			[]string{`"imageId": "https://reg.example.com/app"`, "**Request**: `DELETE /api/agents/0/images/https://reg.example.com/app`"},
			false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, deps := newArcaneServer(t, jsonHandler(200, `{}`))
			spec := opSpec(t, tc.op)
			spec.Mutating = true // fetchTemplateRegistry reads
			res := toolutil.Dispatch(t.Context(), deps, toolutil.Policy{SafeMode: true}, toolutil.Call{Spec: spec, Args: tc.args, Confirm: true})
			text := resultText(t, res)
			if !strings.Contains(text, "**NOT EXECUTED.**") || strings.Contains(text, leak) {
				t.Fatalf("not a preview, or it leaks %q:\n%s", leak, text)
			}
			params, body, found := strings.Cut(text, "### Body")
			if found != tc.both {
				t.Fatalf("body shown = %v, want %v:\n%s", found, tc.both, text)
			}
			for _, w := range tc.want {
				if !strings.Contains(params, w) || tc.both && !strings.Contains(body, w) {
					t.Errorf("text lacks %q:\n%s", w, text)
				}
			}
		})
	}
}

// A query argument named as a credential or as contents is hidden as one in
// the parameters is, every value of a repeated one included.
func TestPreviewData_QueryHidesByName(t *testing.T) {
	op := &openapi.Operation{ID: "q", Method: "POST", Path: "/q", Bindings: []openapi.Binding{
		{Property: "token", Wire: "token", In: openapi.InQuery},
		{Property: "env", Wire: "env", In: openapi.InQuery},
		{Property: "content", Wire: "content", In: openapi.InQuery},
		{Property: "tag", Wire: "tag", In: openapi.InQuery},
	}}
	_, deps := newArcaneServer(t, jsonHandler(200, `{}`))
	data := toolutil.PreviewData(deps, syntheticSpec(op), map[string]any{"token": "t0k", "env": "A=1", "content": "abc", "tag": "v1"})
	if got, want := data["query"], "content=(3 bytes)&env=(3 bytes)&tag=v1&token=(hidden)"; got != want {
		t.Errorf("query = %q, want %q", got, want)
	}
}

// The login goes before the body is cut, so a cut in the middle of a URL
// cannot leave a login without its "@".
func TestPreviewData_LoginGoesBeforeTheBodyIsCut(t *testing.T) {
	_, deps := newArcaneServer(t, jsonHandler(200, `{}`))
	args := map[string]any{"name": "v", "labels": map[string]any{"a": strings.Repeat("x", 1950), "b": "https://bob:" + strings.Repeat("p", 100) + "@h/x"}}
	body, _ := toolutil.PreviewData(deps, opSpec(t, "create-volume"), args)["body"].(string)
	if body == "" || strings.Contains(body, "bob:") {
		t.Errorf("body = %q", body)
	}
}
