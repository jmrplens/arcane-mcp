// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package dynamic projects the catalog as two tools, whatever its size:
// arcane_find_action searches the catalog and returns call-ready schemas,
// arcane_execute_action runs one action by canonical ID. It is the default
// surface because the model-facing tool list stays at two entries for the
// 400+ actions Arcane exposes.
package dynamic

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/brand"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Tool names.
const (
	FindToolName    = actioncatalog.ToolPrefix + "find_action"
	ExecuteToolName = actioncatalog.ToolPrefix + "execute_action"
)

const (
	defaultLimit = 10
	maxLimit     = 50
	// schemaDetail is how many top matches carry their full input schema;
	// the rest carry a parameter summary and a resource link.
	schemaDetail = 5
	maxQueryLen  = 256
	// maxInlineOutputSchema is the largest output schema, in bytes of
	// compact JSON (as served), that a match carries inline. Chosen at
	// 8 KiB on Arcane v2.17.3 (2026-11-13: 454 of 463 actions under it);
	// lowered to 6 KiB on v3.0.1, whose answers all carry the
	// environments and failedEnvironments envelope and whose median schema
	// grew: 425 of the 462 actions are at or under it, the largest 5,679
	// bytes, the next 6,317. The 37 above it (the six project actions at
	// about 30 KB each, swarm_service.get, the user and login answers at
	// 12 to 15 KB, gitops answers at about 7 KB) carry outputSchemaUri
	// instead, so the largest find result over the size queries stays
	// within 20% of its size without output schemas (11% at 6 KiB, 24% at
	// 8 KiB). Measured again on v3.3.1 (2026-12-14): 471 of the 509
	// actions at or under it, the largest 5,743 bytes, the next 6,403, and
	// the user answers grew to about 20 KB with the preferences v3.3.0
	// added. On v3.4.1 (2026-12-20): 491 of the 536, the variable provider
	// answers among the 45 above it.
	maxInlineOutputSchema = 6 << 10
)

const (
	findDescription    = `Search the Arcane action catalog (Docker containers, images, Compose projects, volumes, networks, Swarm, environments, registries, GitOps, backups, users and settings). Local and read-only: no Arcane call. Returns matching action IDs with descriptions, required params, destructive flags and full input schemas for the best matches. Use before arcane_execute_action when the action ID or its params are unclear. Example: {"query":"restart container"}`
	executeDescription = `Execute one Arcane catalog action by canonical ID (as returned by arcane_find_action). Pass the action's parameters inside params. Destructive actions require top-level confirm=true. environmentId defaults to the configured environment where the action's description says so, and is otherwise a filter sent only when given. Example: {"action":"container.list","params":{"limit":20}}`
)

// FindInput is the input of arcane_find_action.
type FindInput struct {
	Query string `json:"query" jsonschema:"What you want to do, in plain words: a resource and a verb such as 'list containers', 'pull image', 'project logs' or 'swarm service scale'. At most 256 characters."`
	Limit int    `json:"limit,omitempty" jsonschema:"Maximum matches to return. Defaults to 10, capped at 50."`
}

// ExecuteInput is the input of arcane_execute_action.
type ExecuteInput struct {
	Action  string         `json:"action" jsonschema:"Canonical action ID such as container.list or image.pull (any surface's tool name for the action is accepted too)."`
	Params  map[string]any `json:"params,omitempty" jsonschema:"The action's parameters, validated against its input schema. Omit or pass {} for actions without parameters."`
	Confirm bool           `json:"confirm,omitempty" jsonschema:"Set to true to approve a destructive action. Top level, not inside params."`
}

// Match is one search result.
type Match struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Usage       string `json:"usage,omitempty"`
	Mutating    bool   `json:"mutating"`
	Destructive bool   `json:"destructive"`
	// DestructiveWhen names the argument values that make a call
	// destructive, for an action that is destructive only for some.
	DestructiveWhen string `json:"destructiveWhen,omitempty"`
	// Since is the first Arcane release that serves the action, for one
	// newer than the oldest release the catalog's history covers (D49).
	Since string `json:"since,omitempty"`
	// Access is what Arcane requires of the credential for the action,
	// with the note on what its handler checks beyond the route
	// (toolutil.Access.Line, D59).
	Access         string         `json:"access,omitempty"`
	RequiredParams []string       `json:"requiredParams,omitempty"`
	Params         map[string]any `json:"params,omitempty"`
	InputSchema    map[string]any `json:"inputSchema,omitempty"`
	// OutputSchema is the action's output schema (ActionSpec.OutputSchema,
	// relaxed), carried, as Example is, only by the matches that carry
	// their input schema, only when it is at most maxInlineOutputSchema
	// bytes, and not when output schemas are off.
	OutputSchema map[string]any `json:"outputSchema,omitempty"`
	// OutputSchemaURI is where a match that carries its input schema finds
	// its output schema when that is too large to carry inline, and
	// OutputSchemaNote says so to the model.
	OutputSchemaURI  string   `json:"outputSchemaUri,omitempty"`
	OutputSchemaNote string   `json:"outputSchemaNote,omitempty"`
	SchemaURI        string   `json:"schemaUri"`
	RelatedActions   []string `json:"relatedActions,omitempty"`
	// Example is one call's params, valid against the action's input
	// schema, when the action has one (ActionSpec.Example). Only the
	// matches that carry their full input schema carry it: one example can
	// be a kilobyte.
	Example map[string]any `json:"example,omitempty"`
}

// FindOutput is the result of arcane_find_action.
type FindOutput struct {
	Query   string  `json:"query"`
	Matched int     `json:"matched"`
	Results []Match `json:"results"`
	Note    string  `json:"note,omitempty"`
}

// Registry holds the search index over one catalog.
type Registry struct {
	cat  *actioncatalog.Catalog
	docs []*docIndex
	// noOutputSchemas leaves outputSchema out of the matches
	// (ARCANE_MCP_OUTPUT_SCHEMAS=off).
	noOutputSchemas bool
}

// NewRegistry indexes cat.
func NewRegistry(cat *actioncatalog.Catalog) *Registry {
	r := &Registry{cat: cat}
	for _, s := range cat.Actions() {
		r.docs = append(r.docs, newDocIndex(s))
	}
	return r
}

// Register adds arcane_find_action and arcane_execute_action.
func Register(server *mcp.Server, cat *actioncatalog.Catalog, deps *toolutil.Deps, policy toolutil.Policy) *Registry {
	r := NewRegistry(cat)
	r.noOutputSchemas = policy.NoOutputSchemas
	findTool := &mcp.Tool{
		Name:        FindToolName,
		Title:       "Find an Arcane action",
		Description: findDescription,
		Annotations: &mcp.ToolAnnotations{Title: "Find an Arcane action", ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: new(false), DestructiveHint: new(false)},
		Icons:       brand.Icons(),
	}
	find := func(ctx context.Context, req *mcp.CallToolRequest, in FindInput) (*mcp.CallToolResult, FindOutput) {
		start := time.Now()
		out, err := r.Find(in)
		entry := toolutil.AuditEntry{Surface: toolutil.SurfaceDynamic, Tool: req.Params.Name, Outcome: toolutil.OutcomeOK, Start: start}
		if err != nil {
			entry.Outcome = toolutil.OutcomeError
		}
		policy.Audit.Log(ctx, entry)
		if err != nil {
			return toolutil.ErrorResult(err.Error()), FindOutput{Query: in.Query, Results: []Match{}, Note: err.Error()}
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: renderFind(out)}}}, out
	}
	if policy.NoOutputSchemas {
		// Off means no tool declares an output schema, find's own too: the
		// SDK derives none for an untyped result and validates nothing,
		// and structuredContent still carries the matches.
		mcp.AddTool(server, findTool, func(ctx context.Context, req *mcp.CallToolRequest, in FindInput) (*mcp.CallToolResult, any, error) {
			res, out := find(ctx, req, in)
			return res, out, nil
		})
	} else {
		// On, the SDK declares FindOutput's schema and validates each
		// result against it.
		mcp.AddTool(server, findTool, func(ctx context.Context, req *mcp.CallToolRequest, in FindInput) (*mcp.CallToolResult, FindOutput, error) {
			res, out := find(ctx, req, in)
			return res, out, nil
		})
	}

	readOnly, destructive := true, false
	for _, s := range cat.Actions() {
		readOnly = readOnly && !s.Mutating
		destructive = destructive || s.Destructive
	}
	listFor := toolutil.ListActionFinder(cat.Lookup)
	render := toolutil.RenderOptions{
		Surface: toolutil.SurfaceDynamic, Lookup: cat.Lookup,
		MetaToolName: actioncatalog.MetaToolName, IndividualToolName: actioncatalog.IndividualToolName,
	}
	execute := &mcp.Tool{
		Name:        ExecuteToolName,
		Title:       "Execute an Arcane action",
		Description: executeDescription,
		Annotations: &mcp.ToolAnnotations{Title: "Execute an Arcane action", ReadOnlyHint: readOnly, DestructiveHint: new(destructive), OpenWorldHint: new(true)},
		Icons:       brand.Icons(),
	}
	if !policy.NoOutputSchemas {
		// The dispatch schema (D59): the handler returns no typed value,
		// so the SDK checks nothing against it, and Dispatch conforms each
		// result to its action's own schema and to this one.
		execute.OutputSchema = toolutil.DispatchOutputSchema()
	}
	// A raw handler, which validates its own arguments: the SDK's typed one
	// quotes the value it refuses, so params sent as a JSON string would
	// come back in clear, credentials included.
	served, envelope := executeEnvelope()
	execute.InputSchema = served
	server.AddTool(execute, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		start := time.Now()
		in, err := decodeExecute(envelope, req.Params.Arguments)
		if err != nil {
			policy.Audit.Log(ctx, toolutil.AuditEntry{
				Surface: toolutil.SurfaceDynamic, Tool: req.Params.Name,
				Outcome: toolutil.OutcomeRefused, Reason: toolutil.ReasonBadArguments, Start: start,
			})
			return toolutil.ErrorResult(err.Error()), nil
		}
		spec, msg := r.Resolve(in.Action)
		if spec == nil {
			// A withheld action is recorded with its ID and why it is
			// withheld; anything else is unknown.
			reason, action := toolutil.ReasonUnknownAction, ""
			if id, why, withheld := r.cat.WithheldAction(in.Action); withheld {
				reason, action = actioncatalog.WithheldAuditReason(why), id
			}
			policy.Audit.Log(ctx, toolutil.AuditEntry{
				Surface: toolutil.SurfaceDynamic, Tool: req.Params.Name, Action: action,
				Outcome: toolutil.OutcomeRefused, Reason: reason, Start: start,
			})
			return toolutil.ErrorResult(msg), nil
		}
		return toolutil.Dispatch(ctx, deps, policy, toolutil.Call{
			Spec: spec, Args: in.Params, Confirm: in.Confirm, ListActionFor: listFor,
			Render: render, Request: req,
		}), nil
	})
	return r
}

// executeEnvelope is arcane_execute_action's own input, ExecuteInput's
// schema: as it is served, and as the spec toolutil validates arguments
// against. One per process: the HTTP server registers the tools once per
// session.
var executeEnvelope = sync.OnceValues(func() (*jsonschema.Schema, *toolutil.ActionSpec) {
	var schema map[string]any
	served, err := jsonschema.For[ExecuteInput](nil)
	if err == nil {
		err = json.Unmarshal([]byte(toolutil.JSONText(served, "")), &schema)
	}
	if err != nil {
		panic(fmt.Sprintf("the input schema of %s: %v", ExecuteToolName, err)) // a Go type of this package
	}
	return served, &toolutil.ActionSpec{ID: ExecuteToolName, InputSchema: schema}
})

// decodeExecute reads a call's arguments, refused when they do not fit the
// tool's schema. No error repeats a value that may be a credential.
func decodeExecute(envelope *toolutil.ActionSpec, raw json.RawMessage) (ExecuteInput, error) {
	var in ExecuteInput
	var args map[string]any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return in, fmt.Errorf("arguments must be {action, params, confirm}: %w", err)
		}
	}
	if err := envelope.ValidateArgs(args); err != nil {
		return in, err
	}
	in.Action, _ = args["action"].(string)
	in.Params, _ = args["params"].(map[string]any)
	in.Confirm, _ = args["confirm"].(bool)
	return in, nil
}

// Find searches the catalog.
func (r *Registry) Find(in FindInput) (FindOutput, error) {
	q := strings.TrimSpace(in.Query)
	if q == "" {
		return FindOutput{}, fmt.Errorf("query is required. Domains: %s", strings.Join(r.cat.Domains(), ", "))
	}
	if len(q) > maxQueryLen {
		return FindOutput{}, fmt.Errorf("query is %d characters, but the limit is %d", len(q), maxQueryLen)
	}
	limit := in.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	hits := search(r.docs, q)
	out := FindOutput{Query: q, Matched: len(hits), Results: []Match{}}
	if len(hits) == 0 {
		out.Note = "No action matched. Try a resource name (container, image, project, volume, network, swarm service, environment, registry, user...) plus a verb. Domains: " + strings.Join(r.cat.Domains(), ", ")
		return out, nil
	}
	if len(hits) > limit {
		out.Note = fmt.Sprintf("Showing the best %d of %d matches. Refine the query or raise limit to see more.", limit, len(hits))
		hits = hits[:limit]
	}
	for i, h := range hits {
		m := match(h.spec, i < schemaDetail)
		if m.InputSchema != nil && !r.noOutputSchemas {
			attachOutputSchema(&m, h.spec.OutputSchema)
		}
		out.Results = append(out.Results, m)
	}
	return out, nil
}

// attachOutputSchema gives a match its output schema when it is at most
// maxInlineOutputSchema bytes, or else the resource that serves it and a
// note that says why it is not inline.
func attachOutputSchema(m *Match, schema map[string]any) {
	if schema == nil {
		return
	}
	data, _ := json.Marshal(schema) //nolint:errchkjson // a schema holds JSON values only (the server marshals the same value to serve the match)
	if len(data) <= maxInlineOutputSchema {
		m.OutputSchema = schema
		return
	}
	m.OutputSchemaURI = m.SchemaURI
	m.OutputSchemaNote = fmt.Sprintf("The output schema is %d bytes, more than the %d a match carries inline: read outputSchemaUri for the shape of the result, which the call returns either way.", len(data), maxInlineOutputSchema)
}

func match(s *toolutil.ActionSpec, withSchema bool) Match {
	m := Match{
		ID:              s.ID,
		Title:           s.Title,
		Description:     s.Description,
		Usage:           s.Usage,
		Mutating:        s.Mutating,
		Destructive:     s.Destructive,
		DestructiveWhen: s.DestructiveWhenText(),
		Since:           s.Since,
		Access:          s.Access.Line(),
		RequiredParams:  toolutil.RequiredParams(s.InputSchema),
		SchemaURI:       "arcane://tools/" + s.ID,
		RelatedActions:  s.RelatedActions,
	}
	if withSchema {
		m.InputSchema = s.InputSchema
		m.Example = s.Example
	} else {
		m.Params = paramSummary(s.InputSchema)
	}
	return m
}

// paramSummary maps each parameter to a short "type: description".
func paramSummary(schema map[string]any) map[string]any {
	props, _ := schema["properties"].(map[string]any)
	if len(props) == 0 {
		return nil
	}
	out := make(map[string]any, len(props))
	for name, p := range props {
		pm, _ := p.(map[string]any)
		typ := fmt.Sprint(pm["type"])
		if typ == "<nil>" {
			typ = "object"
		}
		desc, _ := pm["description"].(string)
		if len(desc) > 80 {
			desc = desc[:77] + "..."
		}
		out[name] = strings.TrimSpace(typ + ": " + desc)
	}
	return out
}

// Resolve finds the action a model named, or explains why it cannot run.
func (r *Registry) Resolve(name string) (spec *toolutil.ActionSpec, problem string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, "action is required: use arcane_find_action to discover action IDs"
	}
	if s, ok := r.cat.Lookup(name); ok {
		return s, ""
	}
	if id, reason, ok := r.cat.WithheldAction(name); ok {
		return nil, actioncatalog.WithheldMessage(id, reason)
	}
	hits := search(r.docs, name)
	var sugg []string
	for i := 0; i < len(hits) && i < 5; i++ {
		sugg = append(sugg, hits[i].spec.ID)
	}
	msg := fmt.Sprintf("unknown action %q.", name)
	if len(sugg) > 0 {
		msg += " Did you mean: " + strings.Join(sugg, ", ") + "?"
	}
	return nil, msg + " Use arcane_find_action to search."
}

// renderFind is find's text block: a sentence, then the results as
// compact JSON (the MCP spec asks a tool that returns structuredContent to
// return its serialized JSON as text too). Compact, not indented: the
// schemas a match carries are deep, and indenting them doubled the text
// ("list containers": 67 KB indented, 36 KB compact).
func renderFind(out FindOutput) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Found %d action(s) for %q.", out.Matched, out.Query)
	if out.Note != "" {
		b.WriteString(" ")
		b.WriteString(out.Note)
	}
	b.WriteString("\n\n```json\n")
	b.WriteString(toolutil.JSONText(out.Results, ""))
	b.WriteString("\n```\n")
	return b.String()
}
