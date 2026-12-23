// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Surface names the tool surface a call arrived through, which decides how
// the server-written parts of the result text spell an action.
type Surface string

// The three tool surfaces.
const (
	// SurfaceDynamic (arcane_find_action / arcane_execute_action) takes
	// canonical IDs: `container.get`.
	SurfaceDynamic Surface = "dynamic"
	// SurfaceMeta (one tool per domain) takes the domain tool and the
	// action: `arcane_container` (action `get`).
	SurfaceMeta Surface = "meta"
	// SurfaceIndividual (one tool per action) takes the action's tool:
	// `arcane_container_get`.
	SurfaceIndividual Surface = "individual"
)

// RenderOptions tell Finish who is calling. The zero value spells actions by
// their canonical IDs and treats every action as served.
type RenderOptions struct {
	// Surface is the calling surface; empty is SurfaceDynamic.
	Surface Surface
	// Lookup resolves an action in the catalog the server serves
	// (actioncatalog.Catalog.Lookup). An action it does not find (withheld
	// by read-only mode or an exclusion) is never offered as a next step.
	// Nil serves everything.
	Lookup func(name string) (*ActionSpec, bool)
	// MetaToolName and IndividualToolName name the tools of the meta and
	// individual surfaces (actioncatalog.MetaToolName,
	// actioncatalog.IndividualToolName). Nil leaves canonical IDs.
	MetaToolName       func(domain string) string
	IndividualToolName func(id string) string
	// SafeMode is the server's safe mode (Policy.SafeMode): a next step that
	// would change state is still offered, marked "(safe mode: preview
	// only)", since calling it returns the preview of the request rather
	// than running it. Needs Lookup to know which actions change state.
	SafeMode bool
}

// Ref spells an action for the calling surface, in backticks, or returns ""
// when the action is not served: `container.get` on dynamic,
// `arcane_container` (action `get`) on meta, `arcane_container_get` on
// individual. Result text (next steps, hidden-column notes) and the MCP
// prompts use it; only server-written text, never a value from Arcane.
func (o RenderOptions) Ref(id string) string {
	if o.Lookup != nil {
		if _, ok := o.Lookup(id); !ok {
			return ""
		}
	}
	domain, action, _ := strings.Cut(id, ".")
	switch {
	case o.Surface == SurfaceMeta && o.MetaToolName != nil:
		return "`" + o.MetaToolName(domain) + "` (action `" + action + "`)"
	case o.Surface == SurfaceIndividual && o.IndividualToolName != nil:
		return "`" + o.IndividualToolName(id) + "`"
	}
	return canonicalRef(id)
}

// Audiences of the content blocks (MCP content annotations): the Markdown
// text is written for the model; a downloaded file is for the user.
var (
	assistantAudience = []mcp.Role{"assistant"}
	userAudience      = []mcp.Role{"user"}
)

// Finish turns a successful Result into the MCP tool result every surface
// returns. In order:
//
//  1. render: the handler's Result.Text, else a registered renderer, else
//     the generic Markdown rendering (Render), with action references
//     spelled for opts.Surface;
//  2. next steps: a short "Next steps" section (NextSteps), where it helps;
//  3. normalize: NormalizeText over the whole text, so no control byte or
//     ANSI sequence reaches the client whatever wrote it;
//  4. annotate: the text block is for the assistant, a binary download
//     (an embedded blob) for the user.
//
// The structured content is res.Data untouched: the next steps and every
// other server-written line live only in the text. A nil res is {"status":
// "ok"}; nil Data is an empty object.
func Finish(spec *ActionSpec, res *Result, opts RenderOptions) *mcp.CallToolResult {
	if res == nil {
		res = &Result{Data: map[string]any{"status": "ok"}}
	}
	if res.Data == nil {
		res.Data = map[string]any{}
	}
	text := render(spec, res, opts.Ref)
	text = writeNextSteps(text, NextSteps(spec, res, opts))
	text = NormalizeText(text)
	content := make([]mcp.Content, 0, 1+len(res.Extra))
	content = append(content, &mcp.TextContent{Text: text, Annotations: &mcp.Annotations{Audience: assistantAudience}})
	for _, c := range res.Extra {
		content = append(content, annotateExtra(c))
	}
	return &mcp.CallToolResult{Content: content, StructuredContent: res.Data}
}

// annotateExtra returns c, or for an embedded blob without annotations of its
// own a copy addressed to the user. The caller's block is never modified.
func annotateExtra(c mcp.Content) mcp.Content {
	er, ok := c.(*mcp.EmbeddedResource)
	if !ok || !isBlob(er) || er.Annotations != nil {
		return c
	}
	cp := *er
	cp.Annotations = &mcp.Annotations{Audience: userAudience}
	return &cp
}

// isBlob reports an embedded resource carrying binary content.
func isBlob(er *mcp.EmbeddedResource) bool {
	return er.Resource != nil && len(er.Resource.Blob) > 0
}

// hasBlob reports a result that carries a binary download.
func hasBlob(res *Result) bool {
	for _, c := range res.Extra {
		if er, ok := c.(*mcp.EmbeddedResource); ok && isBlob(er) {
			return true
		}
	}
	return false
}
