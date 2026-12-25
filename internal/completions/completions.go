// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package completions answers MCP completion/complete requests: while a user
// fills a prompt argument (internal/prompts) or a resource-template variable
// (internal/resources), the client asks for matching values and shows them.
//
// Values come from Arcane through the catalog's own read actions
// (environment.list, container.list, project.list, image.list, volume.list,
// swarm_service.list, project.runtime), run like a data resource runs them
// (ValidateArgs, then Run, D25): the server's Arcane client, so in HTTP mode
// the caller's key, and no second HTTP path. An argument whose action the
// catalog does not serve (ARCANE_MCP_EXCLUDE_TOOLS) is never completed.
// Severities complete from their fixed set without calling Arcane.
//
// Matching is case-insensitive: values that start with what the user typed
// come first, then values whose ID starts with it or whose name or tag starts
// with it, then values that merely contain it. At most 100 values are
// returned (MCP's cap), with total and hasMore when there are more. Each
// list is cached per server for a few seconds, so typing does not send a
// request per keystroke, and concurrent requests for the same list share one
// call to Arcane.
//
// Errors: a completion is a hint, so a failing Arcane (unreachable, 401,
// 404, timeout) gives an empty list, never a JSON-RPC error that would break
// the client's form; the failure leaves an audit record. The one error is a
// reference to a prompt this server does not serve, refused with -32602 as
// prompts/get refuses it, because that is something the caller sent wrong.
package completions

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/prompts"
	"github.com/jmrplens/arcane-mcp/v3/internal/resources"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// MaxValues is the most values one result carries (the MCP specification's
// cap).
const MaxValues = 100

// DefaultTTL is how long a list fetched from Arcane is reused.
const DefaultTTL = 5 * time.Second

// FetchTimeout bounds one call to Arcane for a completion (shortened to the
// action deadline when that is shorter): a suggestion that takes longer is
// of no use to someone typing.
const FetchTimeout = 10 * time.Second

// AuditSurface is the surface name completion fetches carry in the audit log.
const AuditSurface toolutil.Surface = "completion"

// AuditMessage is the message of a completion fetch's audit record.
const AuditMessage = "completion"

// auditTool is the "tool" field of a completion's audit record: the MCP
// method.
const auditTool = "completion/complete"

// Reference types of completion/complete.
const (
	RefPrompt   = "ref/prompt"
	RefResource = "ref/resource"
)

// Options configures New.
type Options struct {
	// Policy supplies the action deadline and the audit log options.
	Policy toolutil.Policy
	// TTL is how long a fetched list is reused; 0 means DefaultTTL.
	TTL time.Duration
}

// Handler answers completion/complete for one server.
type Handler struct {
	deps    *toolutil.Deps
	policy  toolutil.Policy
	cache   *cache
	prompts map[string]map[string]*completer
	// templates maps a served resource template URI to its variables.
	templates map[string]map[string]*completer
}

// New returns the completion handler for the prompts and resource templates
// cat serves, or nil when none of their arguments can be completed (then the
// server should not advertise the completions capability). deps is the
// server's Arcane client: in HTTP mode one server per key, so suggestions use
// the caller's key.
func New(cat *actioncatalog.Catalog, deps *toolutil.Deps, opts Options) *Handler {
	h := &Handler{
		deps: deps, policy: opts.Policy, cache: newCache(opts.TTL),
		prompts: promptCompleters(cat), templates: templateCompleters(cat),
	}
	if !completesAny(h.prompts) && !completesAny(h.templates) {
		return nil
	}
	return h
}

// promptCompleters are the completers of each served prompt's arguments. A
// served prompt is known even when nothing of it completes, so a reference
// to it is answered with an empty list, not refused.
func promptCompleters(cat *actioncatalog.Catalog) map[string]map[string]*completer {
	out := map[string]map[string]*completer{}
	for _, p := range prompts.Served(cat) {
		args := map[string]*completer{}
		for _, a := range p.Args {
			if c := forPromptArg(cat, a); c != nil {
				args[a.Name] = c
			}
		}
		out[p.Name] = args
	}
	return out
}

// templateCompleters are the completers of each served resource template's
// variables, by URI.
func templateCompleters(cat *actioncatalog.Catalog) map[string]map[string]*completer {
	out := map[string]map[string]*completer{}
	for _, r := range resources.Data {
		if !r.IsTemplate() {
			continue
		}
		if _, ok := cat.Lookup(r.Action); !ok {
			continue // resources.Register leaves it out too
		}
		vars := map[string]*completer{}
		for _, v := range templateVars(r.URI) {
			if c := forTemplateVar(cat, v); c != nil {
				vars[v] = c
			}
		}
		out[r.URI] = vars
	}
	return out
}

// completesAny reports whether any prompt or template of targets has an
// argument that completes.
func completesAny(targets map[string]map[string]*completer) bool {
	for _, args := range targets {
		if len(args) > 0 {
			return true
		}
	}
	return false
}

// templateVars lists the variables of a URI template, in order.
func templateVars(uri string) []string {
	var out []string
	for seg := range strings.SplitSeq(uri, "/") {
		if name, ok := strings.CutPrefix(seg, "{"); ok {
			out = append(out, strings.TrimSuffix(name, "}"))
		}
	}
	return out
}

// Targets lists what h completes, as "prompt <name>: <arg>" and
// "resource <template>: <variable>" lines, sorted; for tests and docs.
func (h *Handler) Targets() []string {
	var out []string
	for name, args := range h.prompts {
		for a := range args {
			out = append(out, fmt.Sprintf("prompt %s: %s", name, a))
		}
	}
	for uri, vars := range h.templates {
		for v := range vars {
			out = append(out, fmt.Sprintf("resource %s: %s", uri, v))
		}
	}
	sortStrings(out)
	return out
}

// Complete answers one completion/complete request.
func (h *Handler) Complete(ctx context.Context, req *mcp.CompleteRequest) (*mcp.CompleteResult, error) {
	if req == nil || req.Params == nil || req.Params.Ref == nil {
		return result(nil), nil
	}
	p := req.Params
	var c *completer
	switch p.Ref.Type {
	case RefPrompt:
		args, ok := h.prompts[p.Ref.Name]
		if !ok {
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: fmt.Sprintf("unknown prompt %q", p.Ref.Name)}
		}
		c = args[p.Argument.Name]
	case RefResource:
		// A URI that is not one of the served templates gets no
		// suggestions: the specification names no error for it, and a
		// client may send a concrete URI where only a template exists.
		c = h.templates[p.Ref.URI][p.Argument.Name]
	}
	if c == nil {
		return result(nil), nil
	}
	var given map[string]string
	if p.Context != nil {
		given = p.Context.Arguments
	}
	values := c.complete(ctx, h, p.Argument.Value, given)
	return result(values), nil
}

// result is a completion result for every matching value: at most MaxValues
// of them, with total and hasMore when some are left out. Values is never
// nil, because the schema types it as an array and null would be refused.
func result(values []string) *mcp.CompleteResult {
	res := &mcp.CompleteResult{Completion: mcp.CompletionResultDetails{Values: []string{}}}
	if len(values) > MaxValues {
		res.Completion.Values = values[:MaxValues]
		res.Completion.Total = len(values)
		res.Completion.HasMore = true
		return res
	}
	if len(values) > 0 {
		res.Completion.Values = values
		res.Completion.Total = len(values)
	}
	return res
}
