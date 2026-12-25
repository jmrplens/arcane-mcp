// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package meta projects the catalog as one MCP tool per domain. Each tool
// takes {action, params, confirm} and dispatches to the domain's actions,
// so a client sees a few dozen tools instead of hundreds while keeping every
// action reachable.
package meta

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/brand"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Input is what every meta-tool accepts.
type Input struct {
	Action  string         `json:"action"`
	Params  map[string]any `json:"params,omitempty"`
	Confirm bool           `json:"confirm,omitempty"`
}

// Register adds one tool per catalog domain, each declaring the dispatch
// output schema unless output schemas are off.
func Register(server *mcp.Server, cat *actioncatalog.Catalog, deps *toolutil.Deps, policy toolutil.Policy) {
	listFor := toolutil.ListActionFinder(cat.Lookup)
	render := renderOptions(cat)
	for _, domain := range cat.Domains() {
		actions := cat.ByDomain(domain)
		tool := Tool(domain, actions)
		if !policy.NoOutputSchemas {
			// One schema for every action the tool runs: the dispatch
			// schema, whose documented members each action's own schema
			// agrees with (D59, as gitlab-mcp-server's meta tools).
			tool.OutputSchema = toolutil.DispatchOutputSchema()
		}
		server.AddTool(tool, handler(domain, actions, cat, deps, policy, listFor, render))
	}
}

// renderOptions is how this surface spells actions in result text: by
// domain tool and action, offering only the actions cat serves.
func renderOptions(cat *actioncatalog.Catalog) toolutil.RenderOptions {
	return toolutil.RenderOptions{
		Surface: toolutil.SurfaceMeta, Lookup: cat.Lookup,
		MetaToolName: actioncatalog.MetaToolName, IndividualToolName: actioncatalog.IndividualToolName,
	}
}

// Tool is the meta-tool of one domain.
func Tool(domain string, actions []*toolutil.ActionSpec) *mcp.Tool {
	names := make([]any, len(actions))
	readOnly, destructive, idempotent := true, false, true
	for i, a := range actions {
		names[i] = a.Action
		readOnly = readOnly && !a.Mutating
		destructive = destructive || a.Destructive
		idempotent = idempotent && a.Idempotent
	}
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action": map[string]any{
				"type":        "string",
				"enum":        names,
				"description": "The " + domain + " action to run.",
			},
			"params": map[string]any{
				"type":        "object",
				"description": "The action's parameters. The tool description lists each action's required ones. Read arcane://tools/" + domain + ".<action> for its full schema and access.",
			},
			"confirm": map[string]any{
				"type":        "boolean",
				"description": "Set to true to approve a destructive action (marked [destructive]). Top level, not inside params.",
			},
		},
		"required":             []any{"action"},
		"additionalProperties": false,
	}
	title := "Arcane " + strings.ReplaceAll(domain, "_", " ")
	return &mcp.Tool{
		Name:        actioncatalog.MetaToolName(domain),
		Title:       title,
		Description: Description(domain, actions),
		InputSchema: schema,
		Annotations: toolutil.Annotations(title, readOnly, destructive, idempotent),
		Icons:       brand.Icons(),
	}
}

// Description lists a domain's actions with their required parameters,
// their kind and what Arcane requires of the credential (Access.Tag, D59).
func Description(domain string, actions []*toolutil.ActionSpec) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Arcane %s actions. Call with {\"action\": ..., \"params\": {...}}. Destructive actions also need top-level \"confirm\": true. environmentId defaults to the configured environment where an action's description says so, and is otherwise a filter sent only when given. The last bracket is the Arcane access it needs.\n", strings.ReplaceAll(domain, "_", " "))
	for _, a := range actions {
		fmt.Fprintf(&b, "- %s: %s", a.Action, strings.TrimSuffix(a.Title, "."))
		req := toolutil.RequiredParams(a.InputSchema)
		if len(req) > 0 {
			fmt.Fprintf(&b, " (%s)", strings.Join(req, ", "))
		}
		switch {
		case a.ConditionallyDestructive():
			fmt.Fprintf(&b, " [destructive when %s]", a.DestructiveWhenText())
		case a.Destructive:
			b.WriteString(" [destructive]")
		case !a.Mutating:
			b.WriteString(" [read-only]")
		}
		if tag := a.Access.Tag(); tag != "" {
			fmt.Fprintf(&b, " [%s]", tag)
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func handler(domain string, actions []*toolutil.ActionSpec, cat *actioncatalog.Catalog, deps *toolutil.Deps, policy toolutil.Policy, listFor func(string) string, render toolutil.RenderOptions) mcp.ToolHandler {
	byAction := make(map[string]*toolutil.ActionSpec, len(actions))
	for _, a := range actions {
		byAction[a.Action] = a
	}
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		start := time.Now()
		// refuse answers a call that names no action to dispatch, action the
		// withheld one it named if any, and leaves its audit record.
		refuse := func(action, reason, msg string) *mcp.CallToolResult {
			policy.Audit.Log(ctx, toolutil.AuditEntry{
				Surface: toolutil.SurfaceMeta, Tool: req.Params.Name, Action: action,
				Outcome: toolutil.OutcomeRefused, Reason: reason, Start: start,
			})
			return toolutil.ErrorResult(msg)
		}
		in, problem := decodeInput(req.Params.Arguments)
		if problem != "" {
			return refuse("", toolutil.ReasonBadArguments, problem), nil
		}
		spec, ok := byAction[strings.TrimSpace(in.Action)]
		if !ok {
			// Accept the canonical ID or another surface's name too.
			spec, ok = cat.Lookup(in.Action)
			ok = ok && spec.Domain == domain
		}
		if !ok {
			if id, why, withheld := withheldIn(cat, domain, in.Action); withheld {
				return refuse(id, actioncatalog.WithheldAuditReason(why), actioncatalog.WithheldMessage(id, why)), nil
			}
			return refuse("", toolutil.ReasonUnknownAction, unknownActionMessage(domain, in.Action, actions)), nil
		}
		return toolutil.Dispatch(ctx, deps, policy, toolutil.Call{
			Spec: spec, Args: in.Params, Confirm: in.Confirm, ListActionFor: listFor,
			Render: render, Request: req,
		}), nil
	}
}

// decodeInput reads the arguments of a meta call, none being a call without
// an action. problem says why they are refused, or is "".
func decodeInput(raw json.RawMessage) (in Input, problem string) {
	if len(raw) == 0 {
		return in, ""
	}
	var top map[string]json.RawMessage
	err := json.Unmarshal(raw, &top)
	if err == nil {
		err = json.Unmarshal(raw, &in)
	}
	if err != nil {
		return in, fmt.Sprintf("arguments must be {action, params, confirm}: %v", err)
	}
	if extra := unknownKeys(top); len(extra) > 0 {
		return in, unknownKeysMessage(extra, in.Action)
	}
	return in, ""
}

// unknownActionMessage refuses an action the domain does not have, and
// lists those it has.
func unknownActionMessage(domain, action string, actions []*toolutil.ActionSpec) string {
	names := make([]string, 0, len(actions))
	for _, a := range actions {
		names = append(names, a.Action)
	}
	return fmt.Sprintf("unknown %s action %q. Valid actions: %s.", domain, action, strings.Join(names, ", "))
}

// unknownKeys are the top-level keys of a meta call's arguments other than
// action, params and confirm, sorted. The tool's schema refuses them
// (additionalProperties false), but its raw handler is not validated, and
// decoding into Input alone would drop them: an environmentId beside params
// would then run on the default environment.
func unknownKeys(top map[string]json.RawMessage) []string {
	var extra []string
	for k := range top {
		switch k {
		case "action", "params", "confirm":
		default:
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	return extra
}

// metaKeys are the top-level keys a meta call takes.
var metaKeys = []string{"action", "params", "confirm"}

// unknownKeysMessage refuses top-level keys a meta call does not take, and
// says where the action's parameters go. The example names a stray key as
// a parameter only when it can be one: a key that spells action, params or
// confirm in another case is the misspelled key, and gets a sentence of its
// own instead.
func unknownKeysMessage(extra []string, action string) string {
	quoted := make([]string, len(extra))
	example := "..."
	var misspelled []string
	for i, k := range extra {
		quoted[i] = strconv.QuoteToASCII(k)
		if j := slices.IndexFunc(metaKeys, func(m string) bool { return strings.EqualFold(m, k) }); j >= 0 {
			misspelled = append(misspelled, fmt.Sprintf("%s, not %s", metaKeys[j], quoted[i]))
		} else if example == "..." {
			example = quoted[i] + ": ..."
		}
	}
	keys := ""
	if len(misspelled) > 0 {
		keys = " Keys are case-sensitive: write " + strings.Join(misspelled, ", and ") + "."
	}
	if strings.TrimSpace(action) == "" || len(action) > 64 {
		action = "..."
	}
	verb := "is not one of them"
	if len(extra) > 1 {
		verb = "are not among them"
	}
	return fmt.Sprintf("arguments must be {action, params, confirm}, and %s %s: nothing was done.%s "+
		"The action's parameters go inside params, as {\"action\": %s, \"params\": {%s}}, with confirm beside params.",
		strings.Join(quoted, ", "), verb, keys, strconv.QuoteToASCII(action), example)
}

// withheldIn reports whether action, as a meta call on domain names it (its
// action name, its canonical ID or another surface's name for it), is an
// action of domain the server withholds (read-only mode, exclusions), with
// the canonical ID and the reason, so the call is refused for that reason
// rather than as unknown. An action of another domain is not this tool's.
func withheldIn(cat *actioncatalog.Catalog, domain, action string) (id, reason string, ok bool) {
	action = strings.TrimSpace(action)
	for _, name := range []string{action, domain + "." + action} {
		if id, reason, ok = cat.WithheldAction(name); ok {
			if d, _, _ := strings.Cut(id, "."); d == domain {
				return id, reason, true
			}
		}
	}
	return "", "", false
}
