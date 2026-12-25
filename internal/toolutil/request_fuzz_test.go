// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// bindErrors are the refusals BuildRequest may answer arguments with, besides
// the dot segment and the environment list, which dotRefused and
// environmentListRefused hold to the arguments; any other error (an encoding
// failure, which JSON-decoded arguments cannot cause) is a bug.
var bindErrors = []string{
	"missing required parameter", "must not be empty", "must be an array of files", "must be a file object",
	"content or contentBase64 is required", "pass only one of content or contentBase64", "invalid base64", "must be a string",
}

// FuzzBuildRequest binds arbitrary JSON arguments (an object, or an array
// assigned to the operation's bindings in order) to a real operation of the
// vendored document and checks the request against the bindings: either one
// of the documented refusals, or a request whose path segments decode back
// to the arguments (and the default environment), whose query, headers,
// cookies and JSON, multipart or octet-stream body carry exactly the bound
// arguments, spelled as documented, and whose method and credential follow
// the operation.
func FuzzBuildRequest(f *testing.F) {
	specDoc, specErr := vendoredSpec()
	if specErr != nil {
		f.Fatal(specErr)
	}
	ops := specDoc.Operations()
	for _, op := range ops {
		if bodyChecks[op.BodyContentType] == nil {
			f.Fatalf("%s sends %q, a body no check here knows", op.ID, op.BodyContentType)
		}
	}
	for _, seed := range []struct{ op, args string }{
		{"get-image", `{"imageId":"library/nginx:latest"}`},
		{"get-image", `{"environmentId":"7","imageId":"a b/../?#{imageId}%2F"}`},
		{"get-image", `{"environmentId":"7","imageId":"a b/x/?#{imageId}%2F"}`},
		{"get-image", `{"imageId":"..a/a..b/v1.2"}`},
		{"get-image", `{"imageId":"%2E%2e%5Cx"}`},
		{"remove-volume", `{"environmentId":".","volumeName":"v"}`},
		{"get-image", `{"environmentId":"1,2","imageId":"x"}`},
		{"get-image", `{"environmentId":"./,","imageId":"x"}`},
		{"get-image", `{"environmentId":3,"imageId":"a,b"}`},
		{"get-image", `{"imageId":""}`},
		{"deleteEnvironment", `{"environmentId":3}`},
		{"list-containers", `{"search":"web","limit":20,"includeInternal":true,"start":0}`},
		{"list-containers", `["1",null,[1,"a,b",true],{"k":"v"},1e300]`},
		{"project-action", `{"projectId":"p","action":"restart","services":["web","db,cache",3]}`},
		{"project-action", `{"projectId":"p","action":"restart","services":[]}`},
		{"list-podman-quadlets", `{"name":["web*"],"status":["active/running","failed"]}`},
		{"get-podman-pod-stats", `{"names":["a","b"]}`},
		{"job-action", `{"jobId":"j1","action":"run","idempotencyKey":"abc-123","runId":"r1"}`},
		{"handle-oidc-callback", `{"code":"c","state":"s","oidcState":"cookie;state=\"x\""}`},
		{"pairEnvironment", `{"apiKey":"pairing\r\nX-Injected: 1"}`},
		{"dispatch-notification", `{"apiKey":"env-token","kind":"image_update"}`},
		{"create-network", `{"name":"net1","options":{"driver":"bridge"}}`},
		{"createContainerRegistry", `{"url":"r.example","repositoryNames":null}`},
		{"prune-images", `{"dangling":true,"body":{"dangling":false,"mode":"all"}}`},
		{"importGitOpsSyncs", `{"body":[{"name":"a"}]}`},
		{"create-project", `{"project":"{\"name\":\"web\"}","manifest":"{}","files":[{"filename":"compose.yaml","content":"services: {}\n"},{"filename":"logo \"1\".bin","contentBase64":"AAEC/w=="},{"content":"unnamed"}]}`},
		{"create-project", `{"files":{"content":"x"}}`},
		{"create-project", `{"files":[{"content":"a","contentBase64":"YQ=="},{"contentBase64":"%%%"}]}`},
		{"upload-chunk", `{"content":"raw bytes"}`},
		{"upload-chunk", `{"contentBase64":"AAEC/w=="}`},
		{"upload-chunk", `{"content":"a","contentBase64":"YQ=="}`},
		{"import-plugin", `{"content":""}`},
		{"import-plugin", `{"contentBase64":"UEsDBA=="}`},
		{"login", `{"username":"u","password":"p"}`},
		// Operations with a constant query parameter (action=...), alone,
		// beside query, path and header bindings, and with an argument of
		// the constant's name, which is no input and changes nothing.
		{"swarm-join-tokens-action", `{}`},
		{"swarm-join-tokens-action", `{"action":"leave"}`},
		{"activity-action", `{"activityId":"a1","requestedBy":"me"}`},
		{"gitRepositoryAction", `{"id":"r1","branch":["main","dev"]}`},
		{"regenerate-passkey-recovery-codes", `{"stepUpToken":"t"}`},
		{"generate-system-backup-recovery-key", `[]`},
	} {
		if _, ok := specDoc.Operation(seed.op); !ok {
			f.Fatalf("seed operation %q is not in the vendored document", seed.op)
		}
		f.Add(seed.op, "0", []byte(seed.args))
	}
	f.Add("x", "", []byte(`[]`))
	f.Fuzz(func(t *testing.T, opName, env string, raw []byte) {
		op, ok := specDoc.Operation(opName)
		if !ok {
			op = ops[len(opName)*31%len(ops)]
		}
		args, ok := fuzzArgs(op, raw)
		if !ok {
			return
		}
		spec := &toolutil.ActionSpec{ID: "fuzz." + op.ID, Operation: op}
		req, err := toolutil.BuildRequest(&toolutil.Deps{EnvironmentID: env}, spec, args)
		if dotRefused(t, op, env, args, err) || environmentListRefused(t, op, env, args, err) {
			return
		}
		if err != nil {
			for _, known := range bindErrors {
				if strings.Contains(err.Error(), known) {
					return
				}
			}
			t.Fatalf("%s: unexpected error %v for %s", op.ID, err, raw)
		}
		// What the executor accepts, the client's last check accepts too.
		if pathErr := arcane.CheckPath(req.Path); pathErr != nil {
			t.Fatalf("%s: built path refused by the client: %v", op.ID, pathErr)
		}
		checkRequest(t, op, env, args, req)
	})
}

// dotRefused checks BuildRequest's dot-segment refusal against the
// arguments and reports whether err is that refusal. Another refusal may come
// first (a missing earlier path argument), so a dot segment only rules out
// success.
func dotRefused(t *testing.T, op *openapi.Operation, env string, args map[string]any, err error) bool {
	t.Helper()
	dotArg := hasDotPathArg(op, env, args)
	refused := errors.Is(err, arcane.ErrDotSegment)
	if (refused && !dotArg) || (dotArg && err == nil) {
		t.Fatalf("%s: a path argument with a dot segment: %v, the refusal: %v, for %v", op.ID, dotArg, err, args)
	}
	return refused
}

// environmentListRefused checks BuildRequest's refusal of an environment ID
// with a comma (a list of environments, refused so that one confirmation
// never acts on several: D59) against the arguments and
// reports whether err is that refusal. As with dotRefused, another refusal
// may come first, so a list only rules out success.
func environmentListRefused(t *testing.T, op *openapi.Operation, env string, args map[string]any, err error) bool {
	t.Helper()
	list := hasEnvironmentList(op, env, args)
	refused := errors.Is(err, toolutil.ErrEnvironmentList)
	if (refused && !list) || (list && err == nil) {
		t.Fatalf("%s: an environment ID with a comma: %v, the refusal: %v, for %v (default %q)", op.ID, list, err, args, env)
	}
	return refused
}

// hasEnvironmentList reports whether the environment path argument of op in
// args, or the default environment when it is left out, is a string with a
// comma, which BuildRequest refuses.
func hasEnvironmentList(op *openapi.Operation, env string, args map[string]any) bool {
	for _, b := range op.Bindings {
		if b.In != openapi.InPath || b.Property != openapi.EnvironmentProperty {
			continue
		}
		if s, isString := pathArg(b, env, args).(string); isString && strings.Contains(s, ",") {
			return true
		}
	}
	return false
}

// hasDotPathArg reports whether a path argument of op in args (or the
// default environment) has a dot segment, which BuildRequest refuses.
func hasDotPathArg(op *openapi.Operation, env string, args map[string]any) bool {
	for _, b := range op.Bindings {
		if b.In != openapi.InPath {
			continue
		}
		v := pathArg(b, env, args)
		if v == nil {
			continue
		}
		if _, dot := arcane.HasDotSegment(spelled(v)); dot {
			return true
		}
	}
	return false
}

// pathArg is the argument of path binding b in args, or the default
// environment when b takes it and the argument is left out; nil when there
// is none.
func pathArg(b openapi.Binding, env string, args map[string]any) any {
	if v, present := args[b.Property]; present {
		return v
	}
	if b.EnvironmentDefault {
		return env
	}
	return nil
}

// fuzzArgs decodes raw as the MCP SDK hands arguments over (numbers as
// float64): an object as it is, an array as the values of the operation's
// bindings in order.
func fuzzArgs(op *openapi.Operation, raw []byte) (map[string]any, bool) {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return nil, false
	}
	switch t := v.(type) {
	case map[string]any:
		return t, true
	case []any:
		args := map[string]any{}
		for i, b := range op.Bindings {
			if i < len(t) {
				args[b.Property] = t[i]
			}
		}
		return args, true
	}
	return nil, false
}

// spelled is how an argument is written in a path segment, a query value, a
// header, a cookie or a form field.
func spelled(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	}
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(data)
}

// checkRequest checks a built request against the operation's bindings.
func checkRequest(t *testing.T, op *openapi.Operation, env string, args map[string]any, req arcane.Request) {
	t.Helper()
	if req.Method != op.Method || req.Session != op.SessionOnly || req.Anonymous != (toolutil.CredentialFor(op) != toolutil.OperatorCredential) {
		t.Fatalf("%s: method %s session %v anonymous %v", op.ID, req.Method, req.Session, req.Anonymous)
	}
	checkParameters(t, op, env, args, req)
	bodyChecks[op.BodyContentType](t, op, args, req)
}

// bodyChecks is how each kind of body is checked, by the media type the
// document gives it. FuzzBuildRequest refuses to start when the document has
// one that is not here, so a new kind is noticed before any input is tried.
var bodyChecks = map[string]func(*testing.T, *openapi.Operation, map[string]any, arcane.Request){
	"":                         checkNoBody,
	"application/json":         checkJSONBody,
	"multipart/form-data":      checkMultipartBody,
	"application/octet-stream": checkRawBody,
	"application/zip":          checkRawBody,
}

func checkNoBody(t *testing.T, op *openapi.Operation, _ map[string]any, req arcane.Request) {
	t.Helper()
	if req.Body != nil || req.ContentType != "" {
		t.Fatalf("%s takes no body, got %q (%s)", op.ID, req.Body, req.ContentType)
	}
}

// checkParameters checks the path, query, header and cookie parameters: a
// path segment per path binding that decodes to its argument (or the
// default environment), and exactly the query, headers and cookies given,
// plus the operation's constant query parameters.
func checkParameters(t *testing.T, op *openapi.Operation, env string, args map[string]any, req arcane.Request) {
	t.Helper()
	segments := pathSegments(t, op.Path, req.Path)
	query := url.Values{}
	cookies := map[string]string{}
	for _, c := range req.Cookies {
		cookies[c.Name] = c.Value
	}
	for _, b := range op.Bindings {
		v, present := args[b.Property]
		if !present && b.EnvironmentDefault {
			v, present = env, true
		}
		if b.In != openapi.InPath && (!present || v == nil) {
			continue
		}
		var got string
		switch b.In {
		case openapi.InPath:
			got = segments[b.Wire]
		case openapi.InQuery:
			if arr, isArr := v.([]any); isArr && b.Explode {
				for _, x := range arr {
					query.Add(b.Wire, spelled(x))
				}
				continue
			}
			query.Set(b.Wire, queryValue(v))
			continue
		case openapi.InHeader:
			got = req.Header.Get(b.Wire)
		case openapi.InCookie:
			got = cookies[b.Wire]
		default:
			continue
		}
		if want := spelled(v); got != want {
			t.Fatalf("%s: %s %s carries %q, want %q (path %s)", op.ID, b.In, b.Wire, got, want, req.Path)
		}
	}
	// A required query parameter with one allowed value (swarm-join-tokens-
	// action's action=rotate) is no binding but a constant every request
	// carries, whatever the arguments; FuzzParse holds that no binding shares
	// its wire name.
	for name, v := range op.Constants {
		query.Set(name, v)
	}
	if len(query) == 0 {
		query = nil
	}
	if !reflect.DeepEqual(req.Query, query) {
		t.Fatalf("%s: query %v, want %v", op.ID, req.Query, query)
	}
}

// queryValue is how a query argument is spelled when it is one value: a
// scalar, or an array not exploded, as its values joined with commas (an
// exploded array is one value per element, none when it is empty).
func queryValue(v any) string {
	arr, ok := v.([]any)
	if !ok {
		return spelled(v)
	}
	parts := make([]string, len(arr))
	for i, x := range arr {
		parts[i] = spelled(x)
	}
	return strings.Join(parts, ",")
}

var templateVar = regexp.MustCompile(`\{([^}]+)\}`)

// pathSegments matches path against the template and returns the decoded
// value of each template variable; each must be one escaped segment.
func pathSegments(t *testing.T, template, path string) map[string]string {
	t.Helper()
	var names []string
	var pattern strings.Builder
	pattern.WriteString("^")
	last := 0
	for _, m := range templateVar.FindAllStringSubmatchIndex(template, -1) {
		pattern.WriteString(regexp.QuoteMeta(template[last:m[0]]) + `([^/?#{}]+)`)
		names = append(names, template[m[2]:m[3]])
		last = m[1]
	}
	pattern.WriteString(regexp.QuoteMeta(template[last:]) + "$")
	match := regexp.MustCompile(pattern.String()).FindStringSubmatch(path)
	if match == nil {
		t.Fatalf("path %q does not follow the template %q", path, template)
	}
	out := map[string]string{}
	for i, name := range names {
		v, err := url.PathUnescape(match[i+1])
		if err != nil {
			t.Fatalf("path segment %q: %v", match[i+1], err)
		}
		out[name] = v
	}
	return out
}

// checkJSONBody checks a JSON body: the whole body when given, else the
// flattened properties given, else {} when the body is required, else none.
func checkJSONBody(t *testing.T, op *openapi.Operation, args map[string]any, req arcane.Request) {
	t.Helper()
	var want any
	flat := map[string]any{}
	whole := false
	for _, b := range op.Bindings {
		v, present := args[b.Property]
		switch {
		case !present:
		case b.In == openapi.InBodyWhole:
			want, whole = v, true
		case b.In == openapi.InBody:
			flat[b.Wire] = v
		}
	}
	switch {
	case whole:
	case len(flat) > 0:
		want = flat
	case op.BodyRequired:
		want = map[string]any{}
	default:
		if req.Body != nil || req.ContentType != "" {
			t.Fatalf("%s: an optional body nobody filled was sent: %s", op.ID, req.Body)
		}
		return
	}
	var got any
	if req.ContentType != "application/json" || json.Unmarshal(req.Body, &got) != nil {
		t.Fatalf("%s: body %q (%s) is not JSON", op.ID, req.Body, req.ContentType)
	}
	if !reflect.DeepEqual(got, roundTrip(t, want)) {
		t.Fatalf("%s: body %s, want %s", op.ID, req.Body, toolutil.JSONText(want, ""))
	}
}

// roundTrip is v as it reads back from JSON.
func roundTrip(t *testing.T, v any) any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err = json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// sentFileName is how a file name travels in a part's Content-Disposition:
// line breaks percent-encoded, as browsers send them, and so is every other
// byte a header line cannot carry or a reader cannot see (C0 controls but
// tab, DEL, C1 controls, bytes that are not UTF-8).
func sentFileName(name string) string {
	var b strings.Builder
	for name != "" {
		r, size := utf8.DecodeRuneInString(name)
		switch {
		case r == '\t', r >= 0x20 && r < 0x7f, r > 0x9f && (r != utf8.RuneError || size != 1):
			b.WriteString(name[:size])
		default:
			for i := range size {
				b.WriteString("%" + strings.ToUpper(hex.EncodeToString([]byte{name[i]})))
			}
		}
		name = name[size:]
	}
	return b.String()
}

// part is one decoded multipart part.
type part struct {
	name, filename string
	file           bool
	content        string
}

// checkMultipartBody checks that the form carries one part per form
// argument, in binding order: the value spelled for a field, one file part
// per file object with its name (the field's when it has none) and content.
func checkMultipartBody(t *testing.T, op *openapi.Operation, args map[string]any, req arcane.Request) {
	t.Helper()
	var want []part
	for _, b := range op.Bindings {
		v, present := args[b.Property]
		if !present || v == nil || b.In != openapi.InForm {
			continue
		}
		if !b.File {
			want = append(want, part{name: b.Wire, content: spelled(v)})
			continue
		}
		files := []any{v}
		if b.Array {
			files, _ = v.([]any)
		}
		for _, item := range files {
			obj, _ := item.(map[string]any)
			name, _ := obj[openapi.FileName].(string)
			if name == "" {
				name = b.Wire
			}
			content, isText := obj[openapi.FileContent].(string)
			if !isText {
				b64, _ := obj[openapi.FileContentBase64].(string)
				data, _ := base64.StdEncoding.DecodeString(b64)
				content = string(data)
			}
			want = append(want, part{name: b.Wire, filename: sentFileName(name), file: true, content: content})
		}
	}
	got := multipartParts(t, req)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: parts %+v, want %+v", op.ID, got, want)
	}
}

// multipartParts decodes a multipart body, reading each part's file name
// from its Content-Disposition as sent (Part.FileName would strip a path).
func multipartParts(t *testing.T, req arcane.Request) []part {
	t.Helper()
	mt, params, err := mime.ParseMediaType(req.ContentType)
	if err != nil || mt != "multipart/form-data" {
		t.Fatalf("content type %q: %v", req.ContentType, err)
	}
	r := multipart.NewReader(bytes.NewReader(req.Body), params["boundary"])
	var out []part
	for {
		p, partErr := r.NextPart()
		if errors.Is(partErr, io.EOF) {
			return out
		}
		if partErr != nil {
			t.Fatalf("NextPart: %v", partErr)
		}
		data, readErr := io.ReadAll(p)
		if readErr != nil {
			t.Fatalf("read part: %v", readErr)
		}
		_, disp, dispErr := mime.ParseMediaType(p.Header.Get("Content-Disposition"))
		if dispErr != nil {
			t.Fatalf("Content-Disposition %q: %v", p.Header.Get("Content-Disposition"), dispErr)
		}
		filename, file := disp["filename"]
		out = append(out, part{name: disp["name"], filename: filename, file: file, content: string(data)})
	}
}

// checkRawBody checks an octet-stream body: the text of content, or the
// bytes contentBase64 decodes to.
func checkRawBody(t *testing.T, op *openapi.Operation, args map[string]any, req arcane.Request) {
	t.Helper()
	want, isText := args[openapi.FileContent].(string)
	if !isText {
		b64, _ := args[openapi.FileContentBase64].(string)
		data, _ := base64.StdEncoding.DecodeString(b64)
		want = string(data)
	}
	if req.ContentType != op.BodyContentType || string(req.Body) != want {
		t.Fatalf("%s: body %q (%s), want %q", op.ID, req.Body, req.ContentType, want)
	}
}
