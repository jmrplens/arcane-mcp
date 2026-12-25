// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package openapi reads the vendored Arcane OpenAPI document and derives,
// for one operation, the MCP input schema a model sees and the bindings the
// executor uses to turn validated arguments back into an HTTP request.
//
// Arcane declares its API with Huma, so every request schema here is the one
// Arcane itself validates against. Nothing is hand-copied: when Arcane changes
// a field, regenerating the vendored document changes the schema.
package openapi

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Parameter locations, as in OpenAPI, plus the two synthetic body locations
// the executor understands.
const (
	InPath   = "path"
	InQuery  = "query"
	InHeader = "header"
	InCookie = "cookie"
	// InBody marks a property that is one top-level field of a flattened
	// JSON object body.
	InBody = "body"
	// InBodyWhole marks the single "body" property that carries the whole
	// request body (non-object bodies, or bodies whose fields collide with a
	// parameter name).
	InBodyWhole = "body-whole"
	// InForm marks one field of a multipart/form-data body.
	InForm = "form"
	// InRaw marks the content of a body sent as it is (IsRawBody).
	InRaw = "raw"
)

// EnvironmentProperty is the input property that replaces the {id} path
// parameter of every /agents/{id}/... route (Arcane v3 serves each
// environment under /agents/{id}; v2 used /environments/{id}).
const EnvironmentProperty = "environmentId"

// EnvironmentPathPrefix is the path template of one environment: its own
// routes are EnvironmentPathPrefix, its sub-resources start with it and a
// slash.
const EnvironmentPathPrefix = "/agents/{id}"

// FileProperty values describe how a multipart file part or a raw body is
// passed: as UTF-8 text or as base64.
const (
	FileContent       = "content"
	FileContentBase64 = "contentBase64"
	FileName          = "filename"
)

// transportHeaders are request headers Huma captures for Arcane's own use
// (client IP and origin bookkeeping). They describe the HTTP client, not the
// request, so they are not offered to a model.
var transportHeaders = map[string]bool{
	"User-Agent":        true,
	"Origin":            true,
	"Host":              true,
	"X-Forwarded-Host":  true,
	"X-Forwarded-Proto": true,
	"X-Forwarded-For":   true,
	"X-Real-Ip":         true,
	"X-Real-IP":         true,
}

// conditionalHeaders are HTTP conditional request headers (RFC 9110
// section 13), which Huma documents on operations that answer with an ETag
// (get-permissions-manifest in Arcane v3). They serve a browser's cache: a
// call with one may be answered 304 with no body, which tells a model
// nothing, so they are not offered either.
var conditionalHeaders = map[string]bool{
	"If-Match":            true,
	"If-None-Match":       true,
	"If-Modified-Since":   true,
	"If-Unmodified-Since": true,
}

// Binding links one input property to where its value goes in the request.
type Binding struct {
	// Property is the input schema property name.
	Property string
	// In is one of the In* constants.
	In string
	// Wire is the name on the wire: the path template variable, the query or
	// header name, the cookie name or the form field.
	Wire string
	// EnvironmentDefault marks the environment path parameter, filled from
	// the server configuration when the caller omits it.
	EnvironmentDefault bool
	// File marks a multipart field carrying file content (a file object, or
	// an array of them when Array is set).
	File  bool
	Array bool
	// Explode marks a query parameter whose array value travels as one
	// name=value pair per element (?k=a&k=b) rather than as one pair with
	// the elements joined by commas (?k=a,b): OpenAPI's explode, which for
	// the form style of a query parameter defaults to true. Huma writes it
	// for every query parameter, from the field's explode tag (Arcane
	// v3.2.1's project.action services, query "services,explode").
	Explode bool
}

// Operation is one Arcane API operation as the catalog needs it.
type Operation struct {
	ID          string
	Method      string
	Path        string
	Tag         string
	Summary     string
	Description string
	// BodyContentType is the request media type, empty when there is no body.
	BodyContentType string
	// BodyRequired reports that the request body must be sent. An optional
	// body is omitted when the caller passes none of its fields: Arcane
	// validates a body that is present, even an empty one, against its
	// required fields.
	BodyRequired bool
	// SessionOnly reports that the operation accepts only a Bearer session
	// token (no API key), so the client must use a logged-in session.
	SessionOnly bool
	// Public reports that Arcane authenticates nobody on this operation: its
	// security is declared empty ("security": []), or has an empty
	// alternative, or the operation declares none and neither does the
	// document. An operation that declares none inherits the document's
	// requirement (Arcane's {BearerAuth} or {ApiKeyAuth}), as OpenAPI and
	// Arcane's own middleware read it, so it is not public.
	Public bool
	// EventStream reports a text/event-stream success response.
	EventStream bool
	// JSONResponse reports that the success response is declared as JSON.
	// Operations that declare no success content stream progress or return
	// a download; the executor decides from the response's Content-Type.
	JSONResponse bool
	Bindings     []Binding
	// Constants are the query parameters sent with one fixed value, by wire
	// name: a required query parameter whose schema allows exactly one value
	// (Arcane v3's ?action=test on an operation that only tests) is no
	// choice, so it is no input either, and every request carries it.
	Constants map[string]string

	schema map[string]any
	// output is the output schema (response.go); responses feed it during
	// Parse only.
	output    map[string]any
	responses []responseMedia
}

// InputSchema returns a deep copy of the operation's input schema, a JSON
// Schema object with every referenced component under $defs.
func (o *Operation) InputSchema() map[string]any {
	return deepCopy(o.schema)
}

// Spec is a parsed OpenAPI document.
type Spec struct {
	ops        map[string]*Operation
	components map[string]any
	// security is the document-level requirement an operation without its
	// own inherits.
	security []map[string][]string
	// outComponents are the components output schemas use, with the
	// overrides of output_overrides.go applied to copies.
	outComponents    map[string]any
	copiedComponents map[string]bool
	// inComponents are the components input schemas use, with the
	// overrides of input_overrides.go applied to copies.
	inComponents map[string]any
}

// Parse reads an OpenAPI 3.1 document produced by Huma. It keeps the
// operations of every method Arcane serves: GET, HEAD, POST, PUT, PATCH and
// DELETE (a HEAD operation answers with a status and no body).
func Parse(doc []byte) (*Spec, error) {
	var raw struct {
		Paths      map[string]map[string]json.RawMessage `json:"paths"`
		Components struct {
			Schemas map[string]any `json:"schemas"`
		} `json:"components"`
		Security []map[string][]string `json:"security"`
	}
	if err := json.Unmarshal(doc, &raw); err != nil {
		return nil, fmt.Errorf("openapi: decode document: %w", err)
	}
	foldSchemaProse(raw.Components.Schemas)
	s := &Spec{ops: map[string]*Operation{}, components: raw.Components.Schemas, security: raw.Security}
	for path, item := range raw.Paths {
		for method, rawOp := range item {
			switch method {
			case "get", "head", "post", "put", "patch", "delete":
			default:
				continue
			}
			op, err := s.buildOperation(strings.ToUpper(method), path, rawOp)
			if err != nil {
				return nil, err
			}
			if _, dup := s.ops[op.ID]; dup {
				return nil, fmt.Errorf("openapi: duplicate operationId %q", op.ID)
			}
			s.ops[op.ID] = op
		}
	}
	return s, nil
}

// Operation returns the operation with the given operationId.
func (s *Spec) Operation(id string) (*Operation, bool) {
	op, ok := s.ops[id]
	return op, ok
}

// Operations returns every operation, sorted by path then method.
func (s *Spec) Operations() []*Operation {
	out := make([]*Operation, 0, len(s.ops))
	for _, op := range s.ops {
		out = append(out, op)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Method < out[j].Method
	})
	return out
}

// Component returns a deep copy of a named component schema.
func (s *Spec) Component(name string) (map[string]any, bool) {
	c, ok := s.components[name].(map[string]any)
	if !ok {
		return nil, false
	}
	return deepCopy(c), true
}

type rawParam struct {
	Name        string         `json:"name"`
	In          string         `json:"in"`
	Description string         `json:"description"`
	Required    bool           `json:"required"`
	Schema      map[string]any `json:"schema"`
	Style       string         `json:"style"`
	Explode     *bool          `json:"explode"`
}

type rawMedia struct {
	Schema map[string]any `json:"schema"`
}

// rawBody is an operation's request body, by media type.
type rawBody struct {
	Required bool                `json:"required"`
	Content  map[string]rawMedia `json:"content"`
}

type rawOperation struct {
	OperationID string     `json:"operationId"`
	Summary     string     `json:"summary"`
	Description string     `json:"description"`
	Tags        []string   `json:"tags"`
	Parameters  []rawParam `json:"parameters"`
	RequestBody *rawBody   `json:"requestBody"`
	Responses   map[string]struct {
		Content map[string]rawMedia `json:"content"`
	} `json:"responses"`
	// Security is nil when the operation declares none (it inherits the
	// document's) and empty when it declares "security": [] (public).
	Security *[]map[string][]string `json:"security"`
}

// markResponse records the kinds of a success response's content.
func (o *Operation) markResponse(content map[string]rawMedia) {
	for ct := range content {
		switch {
		case ct == "text/event-stream":
			o.EventStream = true
		case strings.Contains(ct, "json"):
			o.JSONResponse = true
		}
	}
}

// addParameter adds a path, query, header or cookie parameter to the input
// schema and binds it.
func (o *Operation) addParameter(b *schemaBuilder, p rawParam) error {
	if v, ok := constantValue(p); ok {
		if o.Constants == nil {
			o.Constants = map[string]string{}
		}
		o.Constants[p.Name] = v
		return nil
	}
	prop := propertyName(p)
	required := p.Required
	envDefault := false
	if p.In == InPath && p.Name == "id" && (o.Path == EnvironmentPathPrefix || strings.HasPrefix(o.Path, EnvironmentPathPrefix+"/")) {
		prop = EnvironmentProperty
		if strings.HasPrefix(o.Path, EnvironmentPathPrefix+"/") {
			// Sub-resources of an environment default to the configured
			// environment; the environment's own CRUD routes still
			// require an explicit ID, so a delete never lands on a
			// default by accident.
			required = false
			envDefault = true
		}
	}
	// A parameter's schema root names no property: a readOnly there, on its
	// own keys, through its $ref or in its allOf, would mark the
	// parameter's input property as one never to send.
	ps := b.rootCopy(p.Schema)
	if ps == nil {
		ps = map[string]any{"type": "string"}
	}
	desc := p.Description
	if envDefault {
		desc = "Environment ID. Optional: defaults to the server's configured environment (ARCANE_ENVIRONMENT_ID, \"0\" is Arcane's local Docker environment)."
	}
	if desc != "" {
		ps["description"] = desc
	}
	if err := b.addProperty(prop, ps, required); err != nil {
		return err
	}
	explode, err := queryExplode(p)
	if err != nil {
		return err
	}
	o.Bindings = append(o.Bindings, Binding{Property: prop, In: p.In, Wire: p.Name, EnvironmentDefault: envDefault, Explode: explode})
	return nil
}

// queryExplode reports whether a query parameter is exploded: its explode
// when the document says, else true, OpenAPI's default for the form style.
// A query parameter of any other style (spaceDelimited, pipeDelimited,
// deepObject) is refused, since the executor spells only form; Huma writes
// none, so a document that does is one the executor would misspell. A
// parameter outside the query is never exploded.
func queryExplode(p rawParam) (bool, error) {
	if p.In != InQuery {
		return false, nil
	}
	if p.Style != "" && p.Style != "form" {
		return false, fmt.Errorf("query parameter %q has style %q, only form is supported", p.Name, p.Style)
	}
	if p.Explode == nil {
		return true, nil
	}
	return *p.Explode, nil
}

// constantValue reports a parameter that takes exactly one value: a
// required query parameter whose schema enumerates one string. Its value is
// sent on every request instead of being asked for.
func constantValue(p rawParam) (string, bool) {
	if p.In != InQuery || !p.Required {
		return "", false
	}
	enum, _ := p.Schema["enum"].([]any)
	if len(enum) != 1 {
		return "", false
	}
	v, ok := enum[0].(string)
	return v, ok && v != ""
}

func (s *Spec) buildOperation(method, path string, data json.RawMessage) (*Operation, error) {
	var ro rawOperation
	if err := json.Unmarshal(data, &ro); err != nil {
		return nil, fmt.Errorf("openapi: decode %s %s: %w", method, path, err)
	}
	if ro.OperationID == "" {
		return nil, fmt.Errorf("openapi: %s %s has no operationId", method, path)
	}
	foldOperationProse(&ro)
	op := &Operation{
		ID:          ro.OperationID,
		Method:      method,
		Path:        path,
		Summary:     strings.TrimSpace(ro.Summary),
		Description: strings.TrimSpace(ro.Description),
	}
	if len(ro.Tags) > 0 {
		op.Tag = ro.Tags[0]
	}
	security := s.security
	if ro.Security != nil {
		security = *ro.Security
	}
	op.Public = public(security)
	op.SessionOnly = !op.Public && sessionOnly(security)
	for code, resp := range ro.Responses {
		if strings.HasPrefix(code, "2") {
			op.markResponse(resp.Content)
			op.addResponse(code, resp.Content)
		}
	}

	b := newSchemaBuilder(s.inputComponents())
	if _, full := fullRecordBodies[op.ID]; full {
		b.keepReadOnly = true
	}
	for _, p := range ro.Parameters {
		if p.In == InHeader && (transportHeaders[p.Name] || conditionalHeaders[p.Name]) {
			continue
		}
		if err := op.addParameter(b, p); err != nil {
			return nil, fmt.Errorf("openapi: %s: %w", op.ID, err)
		}
	}

	if ro.RequestBody != nil {
		if err := op.addRequestBody(b, ro.RequestBody); err != nil {
			return nil, fmt.Errorf("openapi: %s: %w", op.ID, err)
		}
	}
	op.schema = b.build()
	op.output, op.responses = s.buildOutput(op), nil
	return op, nil
}

// addRequestBody adds the request body to the input schema b builds, in the
// media type the executor sends, and notes how each property is sent.
func (o *Operation) addRequestBody(b *schemaBuilder, body *rawBody) error {
	ct, media, ok := pickContent(body.Content)
	if !ok {
		return fmt.Errorf("unsupported request body types %v", keys(body.Content))
	}
	o.BodyContentType = ct
	o.BodyRequired = body.Required
	bindings, err := b.addBody(ct, media.Schema, body.Required)
	if err != nil {
		return err
	}
	o.Bindings = append(o.Bindings, bindings...)
	return nil
}

// public reports whether a security requirement lets anyone in: it has no
// alternative, or one alternative that asks for nothing.
func public(reqs []map[string][]string) bool {
	if len(reqs) == 0 {
		return true
	}
	for _, r := range reqs {
		if len(r) == 0 {
			return true
		}
	}
	return false
}

// sessionOnly reports whether every alternative security requirement is
// BearerAuth, which means an API key will be refused.
func sessionOnly(reqs []map[string][]string) bool {
	for _, r := range reqs {
		if _, ok := r["BearerAuth"]; !ok {
			return false
		}
	}
	return true
}

// IsRawBody reports whether a request body of this media type is the
// caller's bytes sent as they are, passed as content or contentBase64: a
// stream of bytes, or a ZIP archive (import-plugin since Arcane v3.5.0).
func IsRawBody(contentType string) bool {
	return contentType == "application/octet-stream" || contentType == "application/zip"
}

func pickContent(content map[string]rawMedia) (string, rawMedia, bool) {
	for _, ct := range []string{"application/json", "multipart/form-data", "application/octet-stream", "application/zip"} {
		if m, ok := content[ct]; ok {
			return ct, m, true
		}
	}
	return "", rawMedia{}, false
}

// propertyName maps a parameter to its input property name. Query and path
// parameters keep Arcane's own (camelCase) names so a model sees the same
// vocabulary as Arcane's documentation; headers and cookies are turned into
// camelCase without the X- prefix.
func propertyName(p rawParam) string {
	switch p.In {
	case InHeader:
		return camel(strings.TrimPrefix(p.Name, "X-"))
	case InCookie:
		return camel(p.Name)
	default:
		return p.Name
	}
}

func camel(s string) string {
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == '-' || r == '_' })
	for i, part := range parts {
		lower := strings.ToLower(part)
		if i == 0 {
			parts[i] = lower
			continue
		}
		if lower == "api" {
			parts[i] = "Api"
			continue
		}
		parts[i] = strings.ToUpper(lower[:1]) + lower[1:]
	}
	return strings.Join(parts, "")
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// deepCopy copies a decoded JSON value.
func deepCopy[T any](v T) T {
	// copyValue returns a value of its argument's dynamic type, so the
	// assertion holds for every T this package passes.
	out, _ := copyValue(v).(T)
	return out
}

func copyValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		if t == nil {
			return v // keep a nil object nil (it encodes as null, not {})
		}
		out := make(map[string]any, len(t))
		for k, vv := range t {
			out[k] = copyValue(vv)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, vv := range t {
			out[i] = copyValue(vv)
		}
		return out
	default:
		return v
	}
}

// defaultSpec holds the one parse Default makes.
var defaultSpec struct {
	once sync.Once
	spec *Spec
	err  error
}

// Default parses doc once per process and returns the shared result.
// Callers must not mutate what the returned Spec hands out; every accessor
// already returns copies.
func Default(doc []byte) (*Spec, error) {
	defaultSpec.once.Do(func() { defaultSpec.spec, defaultSpec.err = Parse(doc) })
	return defaultSpec.spec, defaultSpec.err
}
