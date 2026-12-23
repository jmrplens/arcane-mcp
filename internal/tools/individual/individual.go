// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package individual projects the catalog as one MCP tool per action: the
// most granular surface, with each tool carrying its action's full input
// schema and behavior annotations.
package individual

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/brand"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// ConfirmProperty is the extra boolean destructive tools accept.
const ConfirmProperty = "confirm"

// Register adds one tool per catalog action, each with its output schema
// (OutputSchema); it refuses a catalog with an action that has none, and
// adds no tool then.
func Register(server *mcp.Server, cat *actioncatalog.Catalog, deps *toolutil.Deps, policy toolutil.Policy) error {
	listFor := toolutil.ListActionFinder(cat.Lookup)
	render := renderOptions(cat)
	actions := cat.Actions()
	tools := make([]*mcp.Tool, 0, len(actions))
	for _, spec := range actions {
		tool := Tool(spec)
		schema, err := OutputSchema(spec, policy)
		if err != nil {
			return err
		}
		if schema != nil {
			tool.OutputSchema = schema
		}
		tools = append(tools, tool)
	}
	for i, spec := range actions {
		server.AddTool(tools[i], handler(spec, deps, policy, listFor, render))
	}
	return nil
}

// actionToolName is the individual tool name of spec.
func actionToolName(spec *toolutil.ActionSpec) string {
	return actioncatalog.IndividualToolName(spec.ID)
}

// renderOptions is how this surface spells actions in result text: by
// their individual tool names, offering only the actions cat serves.
func renderOptions(cat *actioncatalog.Catalog) toolutil.RenderOptions {
	return toolutil.RenderOptions{
		Surface: toolutil.SurfaceIndividual, Lookup: cat.Lookup,
		MetaToolName: actioncatalog.MetaToolName, IndividualToolName: actioncatalog.IndividualToolName,
	}
}

// Tool is the MCP tool of one action.
func Tool(spec *toolutil.ActionSpec) *mcp.Tool {
	schema := spec.InputSchema
	if spec.Destructive {
		schema = withConfirm(schema, spec.DestructiveWhenText())
	}
	return &mcp.Tool{
		Name:        actioncatalog.IndividualToolName(spec.ID),
		Title:       spec.Title,
		Description: toolutil.ActionDescription(spec, "confirm"),
		InputSchema: schema,
		Annotations: toolutil.Annotations(spec.Title, !spec.Mutating, spec.Destructive, spec.Idempotent),
		Icons:       brand.Icons(),
	}
}

func withConfirm(schema map[string]any, when string) map[string]any {
	out := make(map[string]any, len(schema))
	maps.Copy(out, schema)
	props := map[string]any{}
	if p, ok := schema["properties"].(map[string]any); ok {
		maps.Copy(props, p)
	}
	desc := "Set to true to approve this destructive action. Without it nothing is done."
	if when != "" {
		desc = "Set to true to approve a destructive call (when " + when + "). Without it such a call does nothing. The other calls do not need it."
	}
	props[ConfirmProperty] = map[string]any{
		"type":        "boolean",
		"description": desc,
	}
	out["properties"] = props
	return out
}

func handler(spec *toolutil.ActionSpec, deps *toolutil.Deps, policy toolutil.Policy, listFor func(string) string, render toolutil.RenderOptions) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		start := time.Now()
		args := map[string]any{}
		if raw := req.Params.Arguments; len(raw) > 0 {
			if err := json.Unmarshal(raw, &args); err != nil {
				policy.Audit.Log(ctx, toolutil.AuditEntry{
					Surface: toolutil.SurfaceIndividual, Tool: req.Params.Name, Action: spec.ID,
					Outcome: toolutil.OutcomeRefused, Reason: toolutil.ReasonBadArguments, Start: start,
				})
				return toolutil.ErrorResult(fmt.Sprintf("arguments must be a JSON object: %v", err)), nil
			}
		}
		confirm, _ := args[ConfirmProperty].(bool)
		if spec.Destructive {
			delete(args, ConfirmProperty)
		}
		return toolutil.Dispatch(ctx, deps, policy, toolutil.Call{
			Spec: spec, Args: args, Confirm: confirm, ListActionFor: listFor,
			Render: render, Request: req,
		}), nil
	}
}
