// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func TestBuildRequest_PathParams_EscapedAndEnvironmentDefaulted(t *testing.T) {
	tests := []struct {
		name     string
		envID    string
		args     map[string]any
		wantPath string
		wantErr  string
	}{
		{"default environment", "0", map[string]any{"imageId": "library/nginx:latest"}, "/agents/0/images/library%2Fnginx:latest", ""},
		{"explicit environment wins", "0", map[string]any{"environmentId": "7", "imageId": "sha256:abc"}, "/agents/7/images/sha256:abc", ""},
		{"spaces escaped", "0", map[string]any{"imageId": "a b"}, "/agents/0/images/a%20b", ""},
		{"no default configured", "", map[string]any{"imageId": "x"}, "", `missing required parameter "environmentId"`},
		{"missing required path param", "0", map[string]any{}, "", `missing required parameter "imageId"`},
		{"nil path param", "0", map[string]any{"imageId": nil}, "", `missing required parameter "imageId"`},
		{"empty path param", "0", map[string]any{"imageId": ""}, "", `parameter "imageId" must not be empty`},
	}
	spec := opSpec(t, "get-image")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := toolutil.BuildRequest(&toolutil.Deps{EnvironmentID: tt.envID}, spec, tt.args)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("BuildRequest: %v", err)
			}
			if req.Path != tt.wantPath || req.Method != http.MethodGet {
				t.Fatalf("got %s %s, want GET %s", req.Method, req.Path, tt.wantPath)
			}
			if req.Body != nil || req.ContentType != "" || req.Query != nil {
				t.Fatalf("unexpected body/query: %+v", req)
			}
		})
	}
}

// TestBuildRequest_EnvironmentList_Refused: an environment ID with a
// comma, passed or configured, is refused before the request is built
// (Arcane v3.2.0 reads it as a list of environments); only the path's
// environment is judged.
func TestBuildRequest_EnvironmentList_Refused(t *testing.T) {
	spec := opSpec(t, "get-image")
	for name, deps := range map[string]*toolutil.Deps{"passed": {}, "configured": {EnvironmentID: "0,3"}} {
		args := map[string]any{"imageId": "x"}
		if name == "passed" {
			args["environmentId"] = "0,3"
		}
		if _, err := toolutil.BuildRequest(deps, spec, args); !errors.Is(err, toolutil.ErrEnvironmentList) {
			t.Errorf("%s: err = %v, want ErrEnvironmentList", name, err)
		}
	}
	if req, err := toolutil.BuildRequest(&toolutil.Deps{EnvironmentID: "0"}, spec, map[string]any{"imageId": "a,b"}); err != nil || req.Path != "/agents/0/images/a%2Cb" {
		t.Errorf("a comma in another path argument is that argument's own: %+v, %v", req, err)
	}
	query := &toolutil.ActionSpec{ID: "x.list", Operation: &openapi.Operation{Method: http.MethodGet, Path: "/things", Bindings: []openapi.Binding{
		{Property: "environmentId", Wire: "environmentId", In: openapi.InQuery},
	}}}
	req, err := toolutil.BuildRequest(&toolutil.Deps{}, query, map[string]any{"environmentId": "0,3"})
	if err != nil || req.Query.Get("environmentId") != "0,3" {
		t.Fatalf("a query value named environmentId is no path environment: %+v, %v", req, err)
	}
}

func TestBuildRequest_EnvironmentDefault_OnlyOnMarkedBindings(t *testing.T) {
	// The environment's own CRUD route requires an explicit ID: the default
	// must never fill it.
	spec := opSpec(t, "deleteEnvironment")
	_, err := toolutil.BuildRequest(&toolutil.Deps{EnvironmentID: "0"}, spec, map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "environmentId") {
		t.Fatalf("err = %v, want missing environmentId", err)
	}
	req, err := toolutil.BuildRequest(&toolutil.Deps{EnvironmentID: "0"}, spec, map[string]any{"environmentId": "3"})
	if err != nil || req.Path != "/agents/3" {
		t.Fatalf("req = %+v, err = %v", req, err)
	}
}

func TestBuildRequest_QueryHeaderCookie_Bound(t *testing.T) {
	tests := []struct {
		name        string
		op          string
		args        map[string]any
		wantQuery   map[string]string
		wantHeader  map[string]string
		wantCookies map[string]string
	}{
		{
			name:      "query scalars",
			op:        "list-containers",
			args:      map[string]any{"search": "web", "limit": float64(20), "includeInternal": true, "start": 0},
			wantQuery: map[string]string{"search": "web", "limit": "20", "includeInternal": "true", "start": "0"},
		},
		{
			name:       "header",
			op:         "job-action",
			args:       map[string]any{"jobId": "j1", "action": "run", "idempotencyKey": "abc-123"},
			wantQuery:  map[string]string{"action": "run"},
			wantHeader: map[string]string{"Idempotency-Key": "abc-123"},
		},
		{
			name:        "cookie",
			op:          "handle-oidc-callback",
			args:        map[string]any{"code": "c", "state": "s", "oidcState": "cookie-state"},
			wantCookies: map[string]string{"oidc_state": "cookie-state"},
		},
		{
			name:       "explicit API key header",
			op:         "pairEnvironment",
			args:       map[string]any{"apiKey": "pairing"},
			wantHeader: map[string]string{"X-API-Key": "pairing"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := toolutil.BuildRequest(&toolutil.Deps{EnvironmentID: "0"}, opSpec(t, tt.op), tt.args)
			if err != nil {
				t.Fatalf("BuildRequest: %v", err)
			}
			if len(tt.wantQuery) == 0 && req.Query != nil {
				t.Errorf("query = %v, want nil", req.Query)
			}
			cookies := map[string]string{}
			for _, c := range req.Cookies {
				cookies[c.Name] = c.Value
			}
			checkValues(t, "query", tt.wantQuery, req.Query.Get)
			checkValues(t, "header", tt.wantHeader, req.Header.Get)
			checkValues(t, "cookie", tt.wantCookies, func(k string) string { return cookies[k] })
		})
	}
}

// checkValues checks that get returns each wanted value.
func checkValues(t *testing.T, what string, want map[string]string, get func(string) string) {
	t.Helper()
	for k, v := range want {
		if got := get(k); got != v {
			t.Errorf("%s %s = %q, want %q", what, k, got, v)
		}
	}
}

func TestBuildRequest_APIKeyHeaderParam_NeverOperatorKey(t *testing.T) {
	tests := []struct {
		name string
		op   string
		args map[string]any
	}{
		{"public pairing, key omitted", "pairEnvironment", map[string]any{}},
		{"public pairing, key given", "pairEnvironment", map[string]any{"apiKey": "pairing"}},
		{"secured dispatch, key omitted", "dispatch-notification", map[string]any{"kind": "image_update"}},
		{"secured dispatch, key given", "dispatch-notification", map[string]any{"apiKey": "env-token", "kind": "image_update"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := toolutil.BuildRequest(&toolutil.Deps{EnvironmentID: "0"}, opSpec(t, tt.op), tt.args)
			if err != nil {
				t.Fatalf("BuildRequest: %v", err)
			}
			if !req.Anonymous {
				t.Fatal("request would carry the operator's credential")
			}
			if want, _ := tt.args["apiKey"].(string); req.Header.Get("X-API-Key") != want {
				t.Fatalf("X-API-Key = %q, want %q", req.Header.Get("X-API-Key"), want)
			}
		})
	}
}

func TestBuildRequest_QueryArraysAndScalarKinds_Formatted(t *testing.T) {
	op := &openapi.Operation{
		ID: "synthetic", Method: http.MethodGet, Path: "/things",
		Bindings: []openapi.Binding{
			{Property: "ids", In: openapi.InQuery, Wire: "ids"},
			{Property: "n", In: openapi.InQuery, Wire: "n"},
			{Property: "big", In: openapi.InQuery, Wire: "big"},
			{Property: "num", In: openapi.InQuery, Wire: "num"},
			{Property: "obj", In: openapi.InQuery, Wire: "obj"},
			{Property: "frac", In: openapi.InQuery, Wire: "frac"},
			{Property: "bad", In: openapi.InQuery, Wire: "bad"},
		},
	}
	req, err := toolutil.BuildRequest(&toolutil.Deps{}, syntheticSpec(op), map[string]any{
		"ids":  []any{"a", float64(2), true},
		"n":    7,
		"big":  int64(1 << 40),
		"num":  json.Number("12.5"),
		"obj":  map[string]any{"k": "v"},
		"frac": 0.25,
		"bad":  math.Inf(1),
	})
	if err != nil {
		t.Fatalf("BuildRequest: %v", err)
	}
	want := map[string]string{"ids": "a,2,true", "n": "7", "big": "1099511627776", "num": "12.5", "obj": `{"k":"v"}`, "frac": "0.25", "bad": "+Inf"}
	for k, v := range want {
		if got := req.Query.Get(k); got != v {
			t.Errorf("query %s = %q, want %q", k, got, v)
		}
	}
}

// An exploded array query parameter travels as one name=value pair per
// element, in order and each escaped on its own (a comma inside an element
// stays in that element); one not exploded as a single pair of the elements
// joined with commas. An empty exploded array leaves the parameter out, an
// empty joined one sends it empty, and a scalar is one pair either way.
func TestBuildRequest_QueryArrays_ExplodedOrJoined(t *testing.T) {
	op := &openapi.Operation{
		ID: "synthetic", Method: http.MethodGet, Path: "/things",
		Bindings: []openapi.Binding{
			{Property: "each", In: openapi.InQuery, Wire: "each", Explode: true},
			{Property: "joined", In: openapi.InQuery, Wire: "joined"},
			{Property: "one", In: openapi.InQuery, Wire: "one", Explode: true},
		},
	}
	tests := []struct {
		name string
		args map[string]any
		want string
	}{
		{"both", map[string]any{"each": []any{"web", "db,cache", float64(3)}, "joined": []any{"a", "b c"}, "one": "x"}, "each=web&each=db%2Ccache&each=3&joined=a%2Cb+c&one=x"},
		{"one element", map[string]any{"each": []any{"web"}, "joined": []any{"a"}}, "each=web&joined=a"},
		{"empty arrays", map[string]any{"each": []any{}, "joined": []any{}}, "joined="},
		{"scalar to an exploded parameter", map[string]any{"each": "web,db"}, "each=web%2Cdb"},
		{"nothing", map[string]any{}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := toolutil.BuildRequest(&toolutil.Deps{}, syntheticSpec(op), tt.args)
			if err != nil {
				t.Fatalf("BuildRequest: %v", err)
			}
			if got := req.Query.Encode(); got != tt.want {
				t.Errorf("query = %q, want %q", got, tt.want)
			}
			if tt.want == "" && req.Query != nil {
				t.Errorf("query = %#v, want nil when nothing is bound", req.Query)
			}
		})
	}
}

// The array query parameters of the vendored document reach Arcane as
// Arcane v3.2.1 reads them (fields tagged explode repeat, the others join):
// the raw query string is checked on the wire.
func TestExecuteREST_VendoredArrayQueryParameters_OnTheWire(t *testing.T) {
	tests := []struct {
		op   string
		args map[string]any
		path string
		want string
	}{
		{"project-action", map[string]any{"projectId": "p1", "action": "restart", "services": []any{"web", "db"}}, "/api/agents/0/projects/p1", "action=restart&services=web&services=db"},
		{"project-action", map[string]any{"projectId": "p1", "action": "restart", "services": []any{}}, "/api/agents/0/projects/p1", "action=restart"},
		{"list-podman-quadlets", map[string]any{"name": []any{"web*", "db*"}, "status": []any{"active/running"}}, "/api/agents/0/podman/quadlets", "name=web%2A&name=db%2A&status=active%2Frunning"},
		{"listRecentEnvironmentEvents", map[string]any{"type": []any{"container", "image.pull,image.delete"}}, "/api/agents/0/events", "type=container&type=image.pull%2Cimage.delete"},
		{"get-podman-pod-stats", map[string]any{"names": []any{"a", "b"}}, "/api/agents/0/podman/pods/stats", "names=a%2Cb"},
	}
	for _, tt := range tests {
		t.Run(tt.op+" "+tt.want, func(t *testing.T) {
			srv, deps := newArcaneServer(t, jsonHandler(200, `{"success":true,"data":{}}`))
			if _, err := toolutil.ExecuteREST(context.Background(), deps, opSpec(t, tt.op), tt.args); err != nil {
				t.Fatalf("ExecuteREST: %v", err)
			}
			srv.mu.Lock()
			defer srv.mu.Unlock()
			if srv.last.URL.Path != tt.path || srv.last.URL.RawQuery != tt.want {
				t.Fatalf("request = %s?%s, want %s?%s", srv.last.URL.Path, srv.last.URL.RawQuery, tt.path, tt.want)
			}
		})
	}
}

func TestBuildRequest_UnmarshalableScalar_FallsBackToSprint(t *testing.T) {
	op := &openapi.Operation{
		ID: "s", Method: http.MethodGet, Path: "/x",
		Bindings: []openapi.Binding{{Property: "ch", In: openapi.InQuery, Wire: "ch"}},
	}
	req, err := toolutil.BuildRequest(&toolutil.Deps{}, syntheticSpec(op), map[string]any{"ch": make(chan int)})
	if err != nil {
		t.Fatalf("BuildRequest: %v", err)
	}
	if !strings.HasPrefix(req.Query.Get("ch"), "0x") {
		t.Fatalf("query ch = %q, want fmt.Sprint of the channel", req.Query.Get("ch"))
	}
}

func TestBuildRequest_JSONBody_FlattenedOrWhole(t *testing.T) {
	tests := []struct {
		name     string
		op       string
		args     map[string]any
		wantBody string
		wantErr  string
	}{
		{"flattened fields", "create-network", map[string]any{"name": "net1", "options": map[string]any{"driver": "bridge"}}, `{"name":"net1","options":{"driver":"bridge"}}`, ""},
		{"optional body omitted when empty", "job-action", map[string]any{"jobId": "j", "action": "run"}, ``, ""},
		{"flattened subset", "job-action", map[string]any{"jobId": "j", "action": "run", "runId": "r1"}, `{"runId":"r1"}`, ""},
		{"explicit null kept in the body", "createContainerRegistry", map[string]any{"url": "r.example", "repositoryNames": nil}, `{"repositoryNames":null,"url":"r.example"}`, ""},
		{"whole body on collision", "prune-images", map[string]any{"dangling": true, "body": map[string]any{"dangling": false, "mode": "all"}}, `{"dangling":false,"mode":"all"}`, ""},
		{"whole array body", "importGitOpsSyncs", map[string]any{"body": []any{map[string]any{"name": "a"}}}, `[{"name":"a"}]`, ""},
		{"unencodable body", "create-network", map[string]any{"name": "n", "options": map[string]any{"bad": make(chan int)}}, "", "encode body"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := toolutil.BuildRequest(&toolutil.Deps{EnvironmentID: "0"}, opSpec(t, tt.op), tt.args)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("BuildRequest: %v", err)
			}
			wantCT := "application/json"
			if tt.wantBody == "" {
				wantCT = ""
			}
			if req.ContentType != wantCT || string(req.Body) != tt.wantBody {
				t.Fatalf("body = %s (%s), want %s", req.Body, req.ContentType, tt.wantBody)
			}
		})
	}
	// The colliding query parameter stays a query parameter.
	req, _ := toolutil.BuildRequest(&toolutil.Deps{EnvironmentID: "0"}, opSpec(t, "prune-images"), map[string]any{"dangling": true, "body": map[string]any{}})
	if req.Query.Get("dangling") != "true" {
		t.Fatalf("query = %v", req.Query)
	}
}

// parts decodes a multipart body into name → list of (filename, content).
func parts(t *testing.T, contentType string, body []byte) map[string][][2]string {
	t.Helper()
	mt, params, err := mime.ParseMediaType(contentType)
	if err != nil || mt != "multipart/form-data" {
		t.Fatalf("content type %q: %v", contentType, err)
	}
	r := multipart.NewReader(strings.NewReader(string(body)), params["boundary"])
	out := map[string][][2]string{}
	for {
		p, partErr := r.NextPart()
		if partErr == io.EOF {
			return out
		}
		if partErr != nil {
			t.Fatalf("NextPart: %v", partErr)
		}
		data, _ := io.ReadAll(p)
		out[p.FormName()] = append(out[p.FormName()], [2]string{p.FileName(), string(data)})
	}
}

func TestBuildRequest_Multipart_EncodesParts(t *testing.T) {
	spec := opSpec(t, "create-project")
	req, err := toolutil.BuildRequest(&toolutil.Deps{EnvironmentID: "0"}, spec, map[string]any{
		"project":  `{"name":"web"}`,
		"manifest": `{}`,
		"files": []any{
			map[string]any{"filename": "compose.yaml", "content": "services: {}\n"},
			map[string]any{"filename": "logo.bin", "contentBase64": "AAEC/w=="},
			map[string]any{"content": "unnamed"},
		},
	})
	if err != nil {
		t.Fatalf("BuildRequest: %v", err)
	}
	if req.Path != "/agents/0/projects" || req.Method != http.MethodPost {
		t.Fatalf("got %s %s", req.Method, req.Path)
	}
	got := parts(t, req.ContentType, req.Body)
	if v := got["project"]; len(v) != 1 || v[0] != [2]string{"", `{"name":"web"}`} {
		t.Errorf("project part = %v", v)
	}
	if v := got["manifest"]; len(v) != 1 || v[0][1] != "{}" {
		t.Errorf("manifest part = %v", v)
	}
	want := [][2]string{{"compose.yaml", "services: {}\n"}, {"logo.bin", "\x00\x01\x02\xff"}, {"files", "unnamed"}}
	if v := got["files"]; len(v) != 3 || v[0] != want[0] || v[1] != want[1] || v[2] != want[2] {
		t.Errorf("files parts = %q, want %q", v, want)
	}
}

func TestBuildRequest_MultipartSingleFile_Encoded(t *testing.T) {
	op := &openapi.Operation{
		ID: "s", Method: http.MethodPost, Path: "/upload", BodyContentType: "multipart/form-data",
		Bindings: []openapi.Binding{{Property: "file", In: openapi.InForm, Wire: "file", File: true}},
	}
	req, err := toolutil.BuildRequest(&toolutil.Deps{}, syntheticSpec(op), map[string]any{"file": map[string]any{"filename": "a.txt", "content": "hi"}})
	if err != nil {
		t.Fatalf("BuildRequest: %v", err)
	}
	if v := parts(t, req.ContentType, req.Body)["file"]; len(v) != 1 || v[0] != [2]string{"a.txt", "hi"} {
		t.Fatalf("file part = %v", v)
	}
}

func TestBuildRequest_MultipartFileName_SentAsGiven(t *testing.T) {
	op := &openapi.Operation{
		ID: "s", Method: http.MethodPost, Path: "/upload", BodyContentType: "multipart/form-data",
		Bindings: []openapi.Binding{{Property: "file", In: openapi.InForm, Wire: "file", File: true}},
	}
	tests := []struct{ name, filename, want string }{
		{"tab and invisible characters", "a\tb\u200b.txt", "a\tb\u200b.txt"},
		{"quotes and backslashes", `C:\dir\"x".txt`, `C:\dir\"x".txt`},
		{"line breaks percent-encoded", "a\r\nb", "a%0D%0Ab"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := toolutil.BuildRequest(&toolutil.Deps{}, syntheticSpec(op), map[string]any{"file": map[string]any{"filename": tt.filename, "content": "hi"}})
			if err != nil {
				t.Fatalf("BuildRequest: %v", err)
			}
			got := multipartParts(t, req)
			if len(got) != 1 || got[0].filename != tt.want {
				t.Fatalf("parts %+v, want file name %q", got, tt.want)
			}
		})
	}
}

func TestBuildRequest_MultipartInvalidFiles_ReturnError(t *testing.T) {
	tests := []struct {
		name  string
		files any
		want  string
	}{
		{"not an array", map[string]any{"content": "x"}, `"files" must be an array of files`},
		{"item not an object", []any{"plain"}, `"files"[0] must be a file object`},
		{"no content", []any{map[string]any{"filename": "a"}}, "files: content or contentBase64 is required"},
		{"both contents", []any{map[string]any{"content": "a", "contentBase64": "YQ=="}}, "files: pass only one of content or contentBase64"},
		{"bad base64", []any{map[string]any{"contentBase64": "%%%"}}, "files: invalid base64"},
	}
	spec := opSpec(t, "create-project")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := toolutil.BuildRequest(&toolutil.Deps{EnvironmentID: "0"}, spec, map[string]any{"project": "{}", "manifest": "{}", "files": tt.files})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestBuildRequest_OctetStream_ContentExclusive(t *testing.T) {
	base := func(extra map[string]any) map[string]any {
		m := map[string]any{"kind": "image", "uploadId": "u1", "index": float64(3)}
		maps.Copy(m, extra)
		return m
	}
	tests := []struct {
		name     string
		args     map[string]any
		wantBody string
		wantErr  string
	}{
		{"text content", base(map[string]any{"content": "chunk-data"}), "chunk-data", ""},
		{"base64 content", base(map[string]any{"contentBase64": "AP8="}), "\x00\xff", ""},
		{"both", base(map[string]any{"content": "a", "contentBase64": "YQ=="}), "", "pass only one of content or contentBase64"},
		{"neither", base(nil), "", "one of content or contentBase64 is required"},
		{"invalid base64", base(map[string]any{"contentBase64": "not base64!"}), "", "contentBase64: invalid base64"},
		{"non-string content", base(map[string]any{"content": float64(1)}), "", "content must be a string"},
	}
	spec := opSpec(t, "upload-chunk")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := toolutil.BuildRequest(&toolutil.Deps{EnvironmentID: "0"}, spec, tt.args)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("BuildRequest: %v", err)
			}
			if req.Path != "/agents/0/uploads/image/u1/chunks/3" {
				t.Errorf("path = %q", req.Path)
			}
			if req.ContentType != "application/octet-stream" || string(req.Body) != tt.wantBody {
				t.Fatalf("body = %q (%s), want %q", req.Body, req.ContentType, tt.wantBody)
			}
		})
	}
}

// A ZIP body goes out as the same bytes, under the type its operation
// declares.
func TestBuildRequest_ZipBody_SentAsZip(t *testing.T) {
	spec := opSpec(t, "import-plugin")
	req, err := toolutil.BuildRequest(&toolutil.Deps{}, spec, map[string]any{"contentBase64": "UEsDBA=="})
	if err != nil {
		t.Fatalf("BuildRequest: %v", err)
	}
	if req.Method != http.MethodPost || req.Path != "/plugins/store" {
		t.Errorf("request = %s %s", req.Method, req.Path)
	}
	if req.ContentType != "application/zip" || string(req.Body) != "PK\x03\x04" {
		t.Errorf("body = %q (%s), want the archive as application/zip", req.Body, req.ContentType)
	}
	if _, err = toolutil.BuildRequest(&toolutil.Deps{}, spec, nil); err == nil || !strings.Contains(err.Error(), "one of content or contentBase64 is required") {
		t.Errorf("without content: err = %v", err)
	}
}

func TestBuildRequest_SessionOnlyOperation_FlagsSession(t *testing.T) {
	req, err := toolutil.BuildRequest(&toolutil.Deps{}, opSpec(t, "disable-passkey-mfa"), map[string]any{"stepUpToken": "st"})
	if err != nil {
		t.Fatalf("BuildRequest: %v", err)
	}
	if !req.Session || req.Header.Get("X-Step-Up-Token") != "st" {
		t.Fatalf("req = %+v", req)
	}
}

func TestBuildRequest_NoOperation_ReturnsError(t *testing.T) {
	_, err := toolutil.BuildRequest(&toolutil.Deps{}, &toolutil.ActionSpec{ID: "x.y"}, nil)
	if err == nil || !strings.Contains(err.Error(), "x.y has no OpenAPI operation") {
		t.Fatalf("err = %v", err)
	}
}

func TestExecuteREST_RoundTrip_UnwrapsEnvelope(t *testing.T) {
	srv, deps := newArcaneServer(t, jsonHandler(200, `{"success":true,"data":[{"id":"c1"}],"pagination":{"totalItems":1}}`))
	res, err := toolutil.ExecuteREST(context.Background(), deps, opSpec(t, "list-containers"), map[string]any{"limit": float64(5)})
	if err != nil {
		t.Fatalf("ExecuteREST: %v", err)
	}
	items, _ := res.Data["items"].([]any)
	if len(items) != 1 || res.Data["pagination"] == nil {
		t.Fatalf("data = %v", res.Data)
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if srv.last.URL.Path != "/api/agents/0/containers" || srv.last.URL.Query().Get("limit") != "5" {
		t.Fatalf("request = %s", srv.last.URL)
	}
}

func TestExecuteREST_Failures_ReturnError(t *testing.T) {
	srv, deps := newArcaneServer(t, jsonHandler(404, `{"title":"Not Found"}`))
	tests := []struct {
		name string
		op   string
		args map[string]any
		want string
	}{
		{"build error", "get-image", map[string]any{}, "missing required parameter"},
		{"event stream", "streamClient", map[string]any{}, "streams events, so it needs a dedicated handler"},
		{"api error", "get-image", map[string]any{"imageId": "x"}, "404 Not Found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := toolutil.ExecuteREST(context.Background(), deps, opSpec(t, tt.op), tt.args)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
	if n := srv.count(); n != 1 {
		t.Fatalf("server hits = %d, want 1 (only the API error case)", n)
	}
}

func TestRun_HandlerOrGenericExecutor(t *testing.T) {
	_, deps := newArcaneServer(t, jsonHandler(200, `{"success":true,"data":{"id":"img"}}`))
	generic := opSpec(t, "get-image")
	res, err := generic.Run(context.Background(), deps, map[string]any{"imageId": "img"})
	if err != nil || res.Data["id"] != "img" {
		t.Fatalf("generic Run = %v, %v", res, err)
	}
	called := false
	custom := &toolutil.ActionSpec{ID: "x.y", Handler: func(_ context.Context, _ *toolutil.Deps, s *toolutil.ActionSpec, args map[string]any) (*toolutil.Result, error) {
		called = s.ID == "x.y" && args["a"] == 1
		return &toolutil.Result{Text: "done"}, nil
	}}
	res, err = custom.Run(context.Background(), deps, map[string]any{"a": 1})
	if err != nil || !called || res.Text != "done" {
		t.Fatalf("handler Run = %v, %v (called=%v)", res, err, called)
	}
}

// TestExecuteREST_Head_StatusIsTheResult runs system.health's HEAD: a 200
// is the result, with no body read, and a 503 (Docker not responding) is an
// error as for every other method.
func TestExecuteREST_Head_StatusIsTheResult(t *testing.T) {
	var status atomic.Int32
	status.Store(http.StatusOK)
	srv, deps := newArcaneServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(int(status.Load()))
		if r.Method != http.MethodHead {
			_, _ = io.WriteString(w, `{"unexpected":true}`)
		}
	})
	spec := opSpec(t, "system-health")
	if spec.Mutating {
		t.Fatal("a HEAD action is read-only")
	}
	res, err := toolutil.ExecuteREST(context.Background(), deps, spec, map[string]any{"environmentId": "2"})
	if err != nil {
		t.Fatalf("ExecuteREST: %v", err)
	}
	if res.Data["status"] != "ok" || res.Data["httpStatus"] != http.StatusOK || len(res.Data) != 2 {
		t.Fatalf("data = %v", res.Data)
	}
	srv.mu.Lock()
	method, path := srv.last.Method, srv.last.URL.Path
	srv.mu.Unlock()
	if method != http.MethodHead || path != "/api/agents/2/system/health" {
		t.Fatalf("request = %s %s", method, path)
	}

	status.Store(http.StatusServiceUnavailable)
	_, err = toolutil.ExecuteREST(context.Background(), deps, spec, map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "HEAD /agents/0/system/health: 503 Service Unavailable") {
		t.Fatalf("err = %v, want the 503", err)
	}
}
