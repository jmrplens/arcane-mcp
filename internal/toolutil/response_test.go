// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func response(status int, contentType, body string, extra ...string) *http.Response {
	h := http.Header{}
	if contentType != "" {
		h.Set("Content-Type", contentType)
	}
	for i := 0; i+1 < len(extra); i += 2 {
		h.Set(extra[i], extra[i+1])
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

// readWith builds a response and reads it with ReadResponse.
func readWith(deps *toolutil.Deps, status int, contentType, body string, extra ...string) (*toolutil.Result, error) {
	resp := response(status, contentType, body, extra...)
	defer func() { _ = resp.Body.Close() }()
	return toolutil.ReadResponse(context.Background(), deps, resp)
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

func toJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b)
}

func TestReadResponse_JSONEnvelope_Unwrapped(t *testing.T) {
	tests := []struct {
		name    string
		ct      string
		body    string
		want    string
		wantErr string
	}{
		{"object data", "application/json", `{"success":true,"data":{"id":"c1","$schema":"x"}}`, `{"id":"c1"}`, ""},
		{"array data", "application/json", `{"success":true,"data":[1,2]}`, `{"items":[1,2]}`, ""},
		{"scalar data", "application/json", `{"success":true,"data":"pong"}`, `{"value":"pong"}`, ""},
		{"null data", "application/json", `{"success":true,"data":null}`, `{}`, ""},
		{"no data", "application/json", `{"success":true}`, `{"status":"ok"}`, ""},
		{"no data with message", "application/json", `{"success":true,"message":"deleted"}`, `{"message":"deleted"}`, ""},
		{"pagination kept", "application/json", `{"success":true,"data":[],"pagination":{"totalItems":0,"currentPage":1}}`, `{"items":[],"pagination":{"currentPage":1,"totalItems":0}}`, ""},
		{"extra keys kept, data wins", "application/json", `{"success":true,"data":{"id":1},"id":2,"warnings":["w"]}`, `{"id":1,"warnings":["w"]}`, ""},
		{"schema stripped from bare object", "application/json; charset=utf-8", `{"$schema":"x","name":"n"}`, `{"name":"n"}`, ""},
		{"problem json without envelope", "application/problem+json", `{"title":"t"}`, `{"title":"t"}`, ""},
		{"bare array", "application/json", `[{"a":1}]`, `{"items":[{"a":1}]}`, ""},
		{"bare scalar", "application/json", `42`, `{"value":42}`, ""},
		{"large integer preserved", "application/json", `{"success":true,"data":{"size":12345678901234567890}}`, `{"size":12345678901234567890}`, ""},
		{"empty body", "application/json", ``, `{"httpStatus":200,"status":"ok"}`, ""},
		{"whitespace body", "application/json", "  \n", `{"httpStatus":200,"status":"ok"}`, ""},
		{"failure message", "application/json", `{"success":false,"error":"name taken"}`, "", "arcane reported failure: name taken"},
		{"failure data message", "application/json", `{"success":false,"data":{"message":"nope"}}`, "", "arcane reported failure: nope"},
		{"failure data error", "application/json", `{"success":false,"data":{"error":"bad"}}`, "", "arcane reported failure: bad"},
		{"failure top message", "application/json", `{"success":false,"message":"msg"}`, "", "arcane reported failure: msg"},
		{"failure without message", "application/json", `{"success":false}`, "", `arcane reported failure: {"success":false}`},
		{"invalid json", "application/json", `{"success":`, "", "decode response"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := readWith(nil, http.StatusOK, tt.ct, tt.body)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ReadResponse: %v", err)
			}
			if got := toJSON(t, res.Data); got != tt.want {
				t.Fatalf("data = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestReadResponse_ReadErrors_Returned(t *testing.T) {
	for _, ct := range []string{"application/json", "text/plain"} {
		t.Run(ct, func(t *testing.T) {
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {ct}}, Body: io.NopCloser(failingReader{})}
			_, err := toolutil.ReadResponse(context.Background(), nil, resp)
			if err == nil || !strings.Contains(err.Error(), "connection reset") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestReadResponse_ProgressStream_Summarized(t *testing.T) {
	tests := []struct {
		name       string
		ct         string
		body       string
		wantStatus string
		wantErr    string
		check      func(t *testing.T, data map[string]any)
	}{
		{
			name: "pull completes", ct: "application/x-json-stream",
			body: `{"type":"activity","activityId":"act-1"}
{"id":"abc","status":"Downloading"}
{"id":"abc","status":"Downloading"}

{"status":"Pull complete"}
not json at all
{"done":true}
`,
			wantStatus: "completed",
			check: func(t *testing.T, d map[string]any) {
				t.Helper()
				if d["activityId"] != "act-1" || d["events"] != 6 {
					t.Errorf("activityId/events = %v/%v", d["activityId"], d["events"])
				}
				tail := jsontree.At[[]string](t, d, "tail")
				want := []string{"abc Downloading", "Pull complete", "not json at all", "done"}
				if strings.Join(tail, "|") != strings.Join(want, "|") {
					t.Errorf("tail = %q, want %q (consecutive duplicates folded)", tail, want)
				}
			},
		},
		{
			name: "build stream lines without done", ct: "application/x-ndjson",
			body:       `{"stream":"Step 1/2"}` + "\n" + `{"stream":"Step 2/2"}` + "\n",
			wantStatus: "ended",
		},
		{
			name: "empty stream", ct: "application/jsonl", body: "",
			wantStatus: "ok",
			check: func(t *testing.T, d map[string]any) {
				t.Helper()
				if _, ok := d["tail"]; ok {
					t.Errorf("tail present on empty stream: %v", d)
				}
			},
		},
		{
			name: "error string", ct: "application/x-json-stream",
			body:    `{"status":"Pulling"}` + "\n" + `{"error":"manifest unknown"}` + "\n",
			wantErr: "manifest unknown",
		},
		{
			name: "error object", ct: "application/x-json-stream",
			body:    `{"error":{"message":"compose up failed"}}`,
			wantErr: "compose up failed",
		},
		{
			name: "error detail", ct: "application/x-json-stream",
			body:    `{"errorDetail":{"message":"denied"}}`,
			wantErr: "denied",
		},
		{
			name: "oversized line", ct: "application/x-json-stream",
			body:    strings.Repeat("x", 5<<20),
			wantErr: "stream interrupted",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := readWith(nil, http.StatusOK, tt.ct, tt.body)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || !strings.Contains(err.Error(), `"status":"failed"`) {
					t.Fatalf("err = %v, want failed summary containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ReadResponse: %v", err)
			}
			if res.Data["status"] != tt.wantStatus {
				t.Fatalf("status = %v, want %s (data %v)", res.Data["status"], tt.wantStatus, res.Data)
			}
			if tt.check != nil {
				tt.check(t, res.Data)
			}
		})
	}
}

func TestReadResponse_ProgressTail_KeepsLast20(t *testing.T) {
	var b strings.Builder
	for i := range 30 {
		b.WriteString(`{"status":"line ` + string(rune('A'+i)) + `"}` + "\n")
	}
	res, err := readWith(nil, http.StatusOK, "application/x-json-stream", b.String())
	if err != nil {
		t.Fatalf("ReadResponse: %v", err)
	}
	tail := jsontree.At[[]string](t, res.Data, "tail")
	if len(tail) != 20 || tail[0] != "line K" || tail[19] != "line ^" {
		t.Fatalf("tail = %q", tail)
	}
}

func TestReadResponse_TextDownload_InlineWithTruncation(t *testing.T) {
	tests := []struct {
		name          string
		limit         int64
		ct            string
		body          string
		disposition   string
		wantContent   string
		wantTruncated bool
		wantType      string
		wantFilename  string
	}{
		{"plain text", 0, "text/plain; charset=utf-8", "hello logs\n", "", "hello logs\n", false, "text/plain", ""},
		{"yaml attachment", 0, "application/yaml", "services: {}\n", `attachment; filename="compose.yaml"`, "services: {}\n", false, "application/yaml", "compose.yaml"},
		{"json attachment stays a file", 0, "application/json", `{"a":1}`, `attachment; filename="export.json"`, `{"a":1}`, false, "application/json", "export.json"},
		{"pem", 0, "application/x-pem-file", "-----BEGIN CERTIFICATE-----", "", "-----BEGIN CERTIFICATE-----", false, "application/x-pem-file", ""},
		{"sniffed", 0, "", "just text", "", "just text", false, "text/plain", ""},
		{"at the cap", 5, "text/plain", "12345", "", "12345", false, "text/plain", ""},
		{"over the cap", 5, "text/plain", "1234567890", "", "12345", true, "text/plain", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := &toolutil.Deps{MaxDownloadBytes: tt.limit}
			res, err := readWith(deps, http.StatusOK, tt.ct, tt.body, "Content-Disposition", tt.disposition)
			if err != nil {
				t.Fatalf("ReadResponse: %v", err)
			}
			d := res.Data
			if d["content"] != tt.wantContent || d["truncated"] != tt.wantTruncated || d["contentType"] != tt.wantType {
				t.Fatalf("data = %v", d)
			}
			if fn, _ := d["filename"].(string); fn != tt.wantFilename {
				t.Fatalf("filename = %q, want %q", fn, tt.wantFilename)
			}
			note, hasNote := d["note"].(string)
			if hasNote != tt.wantTruncated || (hasNote && !strings.Contains(note, "truncated at 5 bytes")) {
				t.Fatalf("note = %q", note)
			}
			if len(res.Extra) != 0 {
				t.Fatalf("text download produced %d extra blocks", len(res.Extra))
			}
		})
	}
}

func TestReadResponse_BinaryDownload_EmbeddedBlob(t *testing.T) {
	blob := "\x1f\x8b\x08\x00binary\xff\xfe"
	res, err := readWith(&toolutil.Deps{MaxDownloadBytes: 1 << 10}, http.StatusOK, "application/gzip", blob, "Content-Disposition", `attachment; filename="backup.tar.gz"`)
	if err != nil {
		t.Fatalf("ReadResponse: %v", err)
	}
	if res.Data["encoding"] != "base64" || res.Data["bytes"] != len(blob) || res.Data["filename"] != "backup.tar.gz" {
		t.Fatalf("data = %v", res.Data)
	}
	if _, ok := res.Data["content"]; ok {
		t.Fatal("binary download inlined as content")
	}
	if len(res.Extra) != 1 {
		t.Fatalf("extra = %d blocks", len(res.Extra))
	}
	er, ok := res.Extra[0].(*mcp.EmbeddedResource)
	if !ok {
		t.Fatalf("extra[0] = %T", res.Extra[0])
	}
	if string(er.Resource.Blob) != blob || er.Resource.MIMEType != "application/gzip" || er.Resource.URI != "arcane://download/backup.tar.gz" {
		t.Fatalf("resource = %+v", er.Resource)
	}
}

func TestReadResponse_BinaryVariants(t *testing.T) {
	t.Run("invalid utf8 text is a blob", func(t *testing.T) {
		res, err := readWith(nil, http.StatusOK, "text/plain", "\xff\xfe\xfd")
		if err != nil || len(res.Extra) != 1 {
			t.Fatalf("res = %v, err = %v", res, err)
		}
		if er := jsontree.At[*mcp.EmbeddedResource](t, res.Extra[0]); er.Resource.URI != "arcane://download/download" {
			t.Fatalf("URI = %q, want the default name", er.Resource.URI)
		}
	})
	t.Run("over the cap gives a note and no blob", func(t *testing.T) {
		res, err := readWith(&toolutil.Deps{MaxDownloadBytes: 4}, http.StatusOK, "application/octet-stream", "\x00\x01\x02\x03\x04\x05")
		if err != nil {
			t.Fatalf("ReadResponse: %v", err)
		}
		if len(res.Extra) != 0 || res.Data["truncated"] != true || !strings.Contains(jsontree.Str(t, res.Data, "note"), "exceeds 4 bytes") {
			t.Fatalf("res = %+v", res)
		}
	})
	t.Run("empty download", func(t *testing.T) {
		res, err := readWith(nil, http.StatusNoContent, "application/octet-stream", "")
		if err != nil || res.Data["status"] != "ok" || res.Data["httpStatus"] != 204 {
			t.Fatalf("res = %v, err = %v", res, err)
		}
	})
}

func TestEncodeBase64(t *testing.T) {
	if got := toolutil.EncodeBase64([]byte{0, 0xff}); got != "AP8=" {
		t.Fatalf("EncodeBase64 = %q", got)
	}
}

func TestRequestHandler_BuildsSendsAndReads(t *testing.T) {
	srv, deps := newArcaneServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, "log line")
	})
	h := toolutil.RequestHandler(func(d *toolutil.Deps, args map[string]any) (arcane.Request, error) {
		if args["fail"] == true {
			return arcane.Request{}, errors.New("bad args")
		}
		return arcane.Request{Method: http.MethodGet, Path: "/agents/" + d.EnvironmentID + "/logs"}, nil
	})
	res, err := h(context.Background(), deps, nil, map[string]any{})
	if err != nil || res.Data["content"] != "log line" {
		t.Fatalf("res = %v, err = %v", res, err)
	}
	if _, err = h(context.Background(), deps, nil, map[string]any{"fail": true}); err == nil || err.Error() != "bad args" {
		t.Fatalf("build error = %v", err)
	}
	if srv.count() != 1 {
		t.Fatalf("hits = %d", srv.count())
	}
	_, deps404 := newArcaneServer(t, jsonHandler(404, `{"title":"Not Found"}`))
	if _, err = h(context.Background(), deps404, nil, map[string]any{}); arcane.StatusOf(err) != 404 {
		t.Fatalf("api error = %v", err)
	}
}

func TestReadResponse_SetCookie_SurfacedInData(t *testing.T) {
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": {"application/json"},
			"Set-Cookie":   {"oidc_state=abc123; Path=/; HttpOnly", "old=; Max-Age=0"},
		},
		Body: io.NopCloser(strings.NewReader(`{"success":true,"data":{"authUrl":"https://idp/auth"}}`)),
	}
	res, err := toolutil.ReadResponse(context.Background(), nil, resp)
	if err != nil {
		t.Fatal(err)
	}
	cookies, _ := res.Data["cookies"].(map[string]any)
	if cookies["oidc_state"] != "abc123" {
		t.Fatalf("cookies = %v", res.Data["cookies"])
	}
	if _, ok := cookies["old"]; ok {
		t.Fatal("a deleted cookie must not be surfaced")
	}
}
