// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Annotations builds MCP behavior hints. Every Arcane action reaches a
// server outside this process, so OpenWorldHint is always true.
func Annotations(title string, readOnly, destructive, idempotent bool) *mcp.ToolAnnotations {
	openWorld := true
	d := destructive
	return &mcp.ToolAnnotations{
		Title:           title,
		ReadOnlyHint:    readOnly,
		DestructiveHint: &d,
		IdempotentHint:  idempotent,
		OpenWorldHint:   &openWorld,
	}
}

// ActionDescription is the model-facing description of one action:
// Arcane's own description, the usage note, required parameters, for
// destructive actions how to confirm, what Arcane requires of the
// credential (Access.Line, D59) and the related actions. confirmWhere names where the
// confirmation flag goes on the calling surface.
func ActionDescription(spec *ActionSpec, confirmWhere string) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(spec.Description))
	if !strings.HasSuffix(b.String(), ".") {
		b.WriteString(".")
	}
	if spec.Usage != "" {
		b.WriteString(" ")
		b.WriteString(spec.Usage)
	}
	if req := RequiredParams(spec.InputSchema); len(req) > 0 {
		fmt.Fprintf(&b, " Required: %s.", strings.Join(req, ", "))
	}
	// Only an environmentId the server fills in when it is left out (an
	// /agents/{id}/... path, a hand-written action's) defaults: a filter or
	// body field of the same name is sent only when given.
	if spec.ServerDescribesEnvironment() {
		b.WriteString(" environmentId defaults to the configured environment.")
	}
	switch {
	case spec.ConditionallyDestructive():
		fmt.Fprintf(&b, " Destructive when %s: such calls require %s=true, and the others run without it.", spec.DestructiveWhenText(), confirmWhere)
	case spec.Destructive:
		fmt.Fprintf(&b, " Destructive: requires %s=true.", confirmWhere)
	case !spec.Mutating:
		b.WriteString(" Read-only.")
	}
	if line := spec.Access.Line(); line != "" {
		b.WriteString(" ")
		b.WriteString(line)
	}
	if len(spec.RelatedActions) > 0 {
		fmt.Fprintf(&b, " Related: %s.", strings.Join(spec.RelatedActions, ", "))
	}
	return b.String()
}

func propertyOf(schema map[string]any, name string) (any, bool) {
	props, _ := schema["properties"].(map[string]any)
	v, ok := props[name]
	return v, ok
}

// ListActionFinder returns a function naming the list action of a domain,
// for not-found hints.
func ListActionFinder(lookup func(string) (*ActionSpec, bool)) func(string) string {
	return func(domain string) string {
		for _, a := range []string{"list", "list_all"} {
			if s, ok := lookup(domain + "." + a); ok {
				return s.ID
			}
		}
		return ""
	}
}
