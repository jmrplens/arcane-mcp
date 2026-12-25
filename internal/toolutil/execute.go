// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
)

// BuildRequest turns validated arguments into the Arcane request for spec's
// operation.
func BuildRequest(deps *Deps, spec *ActionSpec, args map[string]any) (arcane.Request, error) {
	op := spec.Operation
	if op == nil {
		return arcane.Request{}, fmt.Errorf("%s has no OpenAPI operation", spec.ID)
	}
	p := &requestParts{
		req: arcane.Request{
			Method:  op.Method,
			Query:   url.Values{},
			Header:  http.Header{},
			Session: op.SessionOnly,
		},
		path:     op.Path,
		flatBody: map[string]any{},
	}
	for _, b := range op.Bindings {
		if err := p.bindArgument(deps, b, args); err != nil {
			return arcane.Request{}, err
		}
	}
	for name, v := range op.Constants {
		p.req.Query.Set(name, v)
	}
	req := p.req
	req.Path = p.path
	// Which credential travels is CredentialFor's rule: the operator's key
	// or session only where Arcane needs it.
	req.Anonymous = CredentialFor(op) != OperatorCredential
	// A 401 the action declares an argument refusal is final: renewing the
	// session and replaying would only spend another attempt.
	req.FinalUnauthorized = spec.finalUnauthorized()
	if len(req.Query) == 0 {
		req.Query = nil
	}
	body, contentType, err := p.body(op)
	if err != nil {
		return arcane.Request{}, err
	}
	req.Body, req.ContentType = body, contentType
	return req, nil
}

// bindingValue is the argument for binding b, or for the environment the
// server's default; present is false when there is none.
func bindingValue(deps *Deps, b openapi.Binding, args map[string]any) (v any, present bool) {
	v, present = args[b.Property]
	if !present && b.EnvironmentDefault {
		env := deps.EnvironmentID
		v, present = env, env != ""
	}
	return v, present
}

// requestParts collects a request's parts while the arguments are bound.
type requestParts struct {
	req               arcane.Request
	path              string
	flatBody          map[string]any
	wholeBody         any
	hasWhole, hasFlat bool
	form              []formField
	raw               []byte
	hasRaw            bool
}

// bindArgument finds the argument of binding b and places it. It refuses a
// list of environments, and a path parameter with no value; any other binding
// with none is left out, except that a body keeps an explicit null.
func (p *requestParts) bindArgument(deps *Deps, b openapi.Binding, args map[string]any) error {
	v, present := bindingValue(deps, b, args)
	if s, isString := v.(string); isString && b.Property == openapi.EnvironmentProperty && b.In == openapi.InPath {
		if err := EnvironmentIDError(s); err != nil {
			return err
		}
	}
	if !present || (v == nil && b.In != openapi.InBody && b.In != openapi.InBodyWhole) {
		if b.In == openapi.InPath {
			return fmt.Errorf("missing required parameter %q", b.Property)
		}
		return nil
	}
	return p.bind(b, v)
}

// bind places one argument where its binding says.
func (p *requestParts) bind(b openapi.Binding, v any) error {
	switch b.In {
	case openapi.InPath:
		s := scalarString(v)
		if s == "" {
			return fmt.Errorf("parameter %q must not be empty", b.Property)
		}
		if err := RejectDotSegmentArg(b.Property, s); err != nil {
			return err
		}
		p.path = strings.ReplaceAll(p.path, "{"+b.Wire+"}", url.PathEscape(s))
	case openapi.InQuery:
		p.req.Query.Del(b.Wire)
		for _, s := range queryValues(v, b.Explode) {
			p.req.Query.Add(b.Wire, s)
		}
	case openapi.InHeader:
		p.req.Header.Set(b.Wire, scalarString(v))
	case openapi.InCookie:
		// A request cookie: Secure/HttpOnly/SameSite only apply to Set-Cookie.
		p.req.Cookies = append(p.req.Cookies, &http.Cookie{Name: b.Wire, Value: scalarString(v)}) //nolint:gosec // G124 targets response cookies
	case openapi.InBody:
		p.flatBody[b.Wire] = v
		p.hasFlat = true
	case openapi.InBodyWhole:
		p.wholeBody, p.hasWhole = v, true
	case openapi.InForm:
		p.form = append(p.form, formField{binding: b, value: v})
	case openapi.InRaw:
		data, err := decodeContent(b.Property, v)
		if err != nil {
			return err
		}
		if p.hasRaw {
			return errors.New("pass only one of content or contentBase64")
		}
		p.raw, p.hasRaw = data, true
	}
	return nil
}

// queryValues spells a query argument as the values of its name, as
// OpenAPI's form style does: a scalar as one value, an array exploded as one
// value per element (none for an empty array, so the parameter is left
// out), and an array not exploded as one value of its elements joined with
// commas.
func queryValues(v any, explode bool) []string {
	arr, ok := v.([]any)
	if !ok {
		return []string{scalarString(v)}
	}
	parts := make([]string, 0, len(arr))
	for _, x := range arr {
		parts = append(parts, scalarString(x))
	}
	if explode {
		return parts
	}
	return []string{strings.Join(parts, ",")}
}

// body encodes the request body the operation takes, if any. A raw body is
// sent under the media type the operation declares.
func (p *requestParts) body(op *openapi.Operation) (data []byte, contentType string, err error) {
	switch {
	case op.BodyContentType == "application/json":
		payload, send := p.jsonPayload(op.BodyRequired)
		if !send {
			return nil, "", nil
		}
		if data, err = json.Marshal(payload); err != nil {
			return nil, "", fmt.Errorf("encode body: %w", err)
		}
		return data, "application/json", nil
	case op.BodyContentType == "multipart/form-data":
		return encodeMultipart(p.form)
	case openapi.IsRawBody(op.BodyContentType):
		if !p.hasRaw {
			return nil, "", errors.New("one of content or contentBase64 is required")
		}
		return p.raw, op.BodyContentType, nil
	}
	return nil, "", nil
}

// jsonPayload is the JSON body: the whole body when given, else the
// flattened properties, else an empty object when the body is required.
// send is false for an optional body the caller left empty, which is not
// sent at all.
func (p *requestParts) jsonPayload(required bool) (payload any, send bool) {
	switch {
	case p.hasWhole:
		return p.wholeBody, true
	case p.hasFlat:
		return p.flatBody, true
	case !required:
		return nil, false
	default:
		return map[string]any{}, true
	}
}

// ExecuteREST is the generic executor for actions backed by an OpenAPI
// operation.
func ExecuteREST(ctx context.Context, deps *Deps, spec *ActionSpec, args map[string]any) (*Result, error) {
	req, err := BuildRequest(deps, spec, args)
	if err != nil {
		return nil, err
	}
	if spec.Operation.EventStream {
		return nil, fmt.Errorf("%s streams events, so it needs a dedicated handler", spec.ID)
	}
	if req.Method == http.MethodHead {
		// A HEAD answers with a status and no body (system.health): the
		// result is that status, and a status of 400 or more is an error
		// as for every other method.
		resp, headErr := deps.Client.Do(ctx, req)
		if headErr != nil {
			return nil, headErr
		}
		_ = resp.Body.Close()
		return &Result{Data: map[string]any{"status": "ok", "httpStatus": resp.StatusCode}}, nil
	}
	req.Stream = !spec.Operation.JSONResponse
	resp, err := deps.Client.Do(ctx, req) //nolint:bodyclose // ReadResponse closes the body
	if err != nil {
		return nil, err
	}
	return ReadResponse(ctx, deps, resp)
}

func scalarString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case json.Number:
		return t.String()
	default:
		data, err := json.Marshal(t)
		if err != nil {
			return fmt.Sprint(t)
		}
		return string(data)
	}
}

type formField struct {
	binding openapi.Binding
	value   any
}

func encodeMultipart(fields []formField) (body []byte, contentType string, err error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, f := range fields {
		if !f.binding.File {
			if err = w.WriteField(f.binding.Wire, scalarString(f.value)); err != nil {
				return nil, "", fmt.Errorf("encode form field %q: %w", f.binding.Wire, err)
			}
			continue
		}
		err = writeFiles(w, f)
		if err != nil {
			return nil, "", err
		}
	}
	if err = w.Close(); err != nil {
		return nil, "", fmt.Errorf("encode multipart body: %w", err)
	}
	return buf.Bytes(), w.FormDataContentType(), nil
}

// writeFiles writes the file part, or for an array binding the file parts,
// of one form field.
func writeFiles(w *multipart.Writer, f formField) error {
	files := []any{f.value}
	if f.binding.Array {
		arr, ok := f.value.([]any)
		if !ok {
			return fmt.Errorf("%q must be an array of files", f.binding.Property)
		}
		files = arr
	}
	for i, item := range files {
		obj, ok := item.(map[string]any)
		if !ok {
			return fmt.Errorf("%q[%d] must be a file object", f.binding.Property, i)
		}
		data, err := decodeFileObject(f.binding.Property, obj)
		if err != nil {
			return err
		}
		name, _ := obj[openapi.FileName].(string)
		if name == "" {
			name = f.binding.Wire
		}
		h := make(textproto.MIMEHeader)
		// The standard library's quoting, as browsers do: Go's %q would
		// send a tab or an invisible character as a backslash escape the
		// receiving form parser keeps as it is. Control bytes go
		// percent-encoded first (headerFileName).
		h.Set("Content-Disposition", multipart.FileContentDisposition(f.binding.Wire, headerFileName(name)))
		h.Set("Content-Type", "application/octet-stream")
		part, err := w.CreatePart(h)
		if err != nil {
			return fmt.Errorf("encode file %q: %w", name, err)
		}
		if _, err = part.Write(data); err != nil {
			return fmt.Errorf("encode file %q: %w", name, err)
		}
	}
	return nil
}

// headerFileName is a file name as a multipart part's Content-Disposition
// can carry it. A header line may not hold C0 control bytes other than tab,
// nor DEL (RFC 9110 §5.5; Go's textproto reader, which Arcane's form parser
// uses, refuses the whole request), so those go percent-encoded (%08), the
// way FileContentDisposition already sends CR and LF (%0D, %0A) and
// browsers send them (WHATWG HTML, multipart/form-data encoding). C1
// controls (U+0080-U+009F) and bytes that are not UTF-8 are encoded too:
// legal in a header, but invisible or unreadable to whoever reads the name.
// Every other character, "café.tar" included, travels as it is. Arcane
// v2.16.1 does not use the name of these parts (workspace uploads are
// named by their manifest, the avatar by its content), but its form parser
// must accept the part. The encoding is lossy: "%" itself is not escaped,
// so a literal "%08" and an encoded backspace look alike; a consumer that
// does read these names must not assume it can be reversed.
func headerFileName(name string) string {
	var b strings.Builder
	for i := 0; i < len(name); {
		r, size := utf8.DecodeRuneInString(name[i:])
		encode := (r == utf8.RuneError && size == 1) ||
			(r < 0x20 && r != '\t' && r != '\r' && r != '\n') ||
			(r >= 0x7f && r <= 0x9f)
		if !encode {
			b.WriteString(name[i : i+size])
			i += size
			continue
		}
		for _, c := range []byte(name[i : i+size]) {
			fmt.Fprintf(&b, "%%%02X", c)
		}
		i += size
	}
	return b.String()
}

func decodeFileObject(prop string, obj map[string]any) ([]byte, error) {
	text, hasText := obj[openapi.FileContent].(string)
	b64, hasB64 := obj[openapi.FileContentBase64].(string)
	switch {
	case hasText && hasB64:
		return nil, fmt.Errorf("%s: pass only one of content or contentBase64", prop)
	case hasB64:
		return decodeContent(prop, b64Marker(b64))
	case hasText:
		return []byte(text), nil
	}
	return nil, fmt.Errorf("%s: content or contentBase64 is required", prop)
}

type b64Marker string

func decodeContent(prop string, v any) ([]byte, error) {
	switch t := v.(type) {
	case b64Marker:
		data, err := base64.StdEncoding.DecodeString(string(t))
		if err != nil {
			return nil, fmt.Errorf("%s: invalid base64: %w", prop, err)
		}
		return data, nil
	case string:
		if prop == openapi.FileContentBase64 {
			return decodeContent(prop, b64Marker(t))
		}
		return []byte(t), nil
	}
	return nil, fmt.Errorf("%s must be a string", prop)
}
