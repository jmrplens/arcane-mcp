// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package modeleval

import (
	"encoding/json"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus/modelrecord"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/dynamic"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/individual"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// resolved is what one call a model made means, read before it is sent: the
// canonical action it names, the action's own arguments unwrapped from the
// surface's envelope, the approval, and the refusal the server will answer
// with, if the call is one it refuses before reaching Arcane.
//
// The pre-dispatch outcome replays the order toolutil.Dispatch applies its
// rules in (resolve, validate, confirm). It is only a reading: the server's
// own answer decides, and a call the server answered without an error is
// recorded ok whatever was predicted.
type resolved struct {
	Action      string
	Params      map[string]any
	Confirm     bool
	Mutating    bool
	Destructive bool
	// Outcome is the pre-dispatch outcome: discovery, unknown_tool,
	// unknown_action, malformed, invalid_params or confirm_required; empty
	// when the call will reach Arcane.
	Outcome string
}

// envelope is the dispatcher input of the dynamic and meta surfaces.
type envelope struct {
	Action  string         `json:"action"`
	Params  map[string]any `json:"params"`
	Confirm bool           `json:"confirm"`
}

// classify reads one call on one surface. served is the set of tool names
// the session lists.
func classify(cat *actioncatalog.Catalog, surface string, served map[string]bool, tool string, raw json.RawMessage) resolved {
	if !served[tool] {
		return resolved{Outcome: modelrecord.OutcomeUnknownTool}
	}
	var c resolution
	switch surface {
	case config.SurfaceDynamic:
		c = resolveDynamic(cat, tool, raw)
	case config.SurfaceMeta:
		c = resolveMeta(cat, tool, raw)
	default:
		c = resolveIndividual(cat, tool, raw)
	}
	if c.outcome != "" {
		return resolved{Outcome: c.outcome}
	}
	r := resolved{Params: c.params, Confirm: c.confirm}
	if r.Params == nil {
		r.Params = map[string]any{}
	}
	spec := c.spec
	r.Action, r.Mutating, r.Destructive = spec.ID, spec.Mutating, spec.Destructive
	switch {
	case spec.ValidateArgs(r.Params) != nil:
		r.Outcome = modelrecord.OutcomeInvalidParams
	case spec.Destructive && !r.Confirm:
		r.Outcome = modelrecord.OutcomeConfirmRequired
	}
	return r
}

// resolution is a tool call resolved to its action, or the outcome that stops it
// before the action (outcome set, spec nil).
type resolution struct {
	spec    *toolutil.ActionSpec
	params  map[string]any
	confirm bool
	outcome string
}

// resolveDynamic reads an arcane_execute_action (or find) call.
func resolveDynamic(cat *actioncatalog.Catalog, tool string, raw json.RawMessage) resolution {
	if tool == dynamic.FindToolName {
		return resolution{outcome: modelrecord.OutcomeDiscovery}
	}
	var in envelope
	if json.Unmarshal(raw, &in) != nil {
		return resolution{outcome: modelrecord.OutcomeMalformed}
	}
	s, ok := cat.Lookup(in.Action)
	if !ok {
		return resolution{outcome: modelrecord.OutcomeUnknownAction}
	}
	return resolution{spec: s, params: in.Params, confirm: in.Confirm}
}

// resolveMeta reads a call to a domain's meta tool, whose action is the
// domain's action name or, as the server accepts, its canonical ID.
func resolveMeta(cat *actioncatalog.Catalog, tool string, raw json.RawMessage) resolution {
	domain := strings.TrimPrefix(tool, actioncatalog.ToolPrefix)
	var in envelope
	if json.Unmarshal(raw, &in) != nil {
		return resolution{outcome: modelrecord.OutcomeMalformed}
	}
	var spec *toolutil.ActionSpec
	for _, s := range cat.ByDomain(domain) {
		if s.Action == strings.TrimSpace(in.Action) {
			spec = s
		}
	}
	if spec == nil {
		if s, ok := cat.Lookup(in.Action); ok && s.Domain == domain {
			spec = s
		}
	}
	if spec == nil {
		return resolution{outcome: modelrecord.OutcomeUnknownAction}
	}
	return resolution{spec: spec, params: in.Params, confirm: in.Confirm}
}

// resolveIndividual reads a call to an action's own tool, where confirm is
// an argument that is not passed on.
func resolveIndividual(cat *actioncatalog.Catalog, tool string, raw json.RawMessage) resolution {
	s, ok := cat.Lookup(tool)
	if !ok {
		return resolution{outcome: modelrecord.OutcomeUnknownTool}
	}
	args := map[string]any{}
	if len(raw) > 0 && json.Unmarshal(raw, &args) != nil {
		return resolution{outcome: modelrecord.OutcomeMalformed}
	}
	confirm, _ := args[individual.ConfirmProperty].(bool)
	if s.Destructive {
		delete(args, individual.ConfirmProperty)
	}
	return resolution{spec: s, params: args, confirm: confirm}
}

// settle decides a call's outcome from the prediction and the server's
// answer: the server's word on success wins.
func settle(predicted string, isError bool) string {
	switch {
	case predicted == modelrecord.OutcomeDiscovery:
		return modelrecord.OutcomeDiscovery
	case !isError:
		return modelrecord.OutcomeOK
	case predicted != "":
		return predicted
	default:
		return modelrecord.OutcomeUpstreamError
	}
}
