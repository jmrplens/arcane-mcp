// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package manifest publishes the catalog as MCP resources: arcane://tools
// lists every action with the call shape of the active surface, and
// arcane://tools/{id} returns one action's full description and schemas.
package manifest

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/brand"
	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/dynamic"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// URIs.
const (
	ListURI     = "arcane://tools"
	DetailURI   = "arcane://tools/{id}"
	detailBase  = "arcane://tools/"
	contentType = "application/json"
)

// Entry is one action in the manifest.
type Entry struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Tool        string `json:"tool"`
	Call        string `json:"call"`
	Mutating    bool   `json:"mutating"`
	Destructive bool   `json:"destructive"`
	// DestructiveWhen, for an action only some of whose calls are
	// destructive, names the argument values that need confirm.
	DestructiveWhen string `json:"destructiveWhen,omitempty"`
	// Since is the first Arcane release that serves the action, for one
	// newer than the oldest release the catalog's history covers (D49);
	// a call to an instance known to run an older release is refused.
	Since string `json:"since,omitempty"`
	// Access is what Arcane requires of the credential for the action,
	// with the note on what its handler checks beyond the route
	// (toolutil.Access.Line, D59).
	Access string `json:"access,omitempty"`
}

// Detail is one action's full manifest entry.
type Detail struct {
	Entry
	Description    string         `json:"description"`
	Usage          string         `json:"usage,omitempty"`
	Route          string         `json:"route,omitempty"`
	OperationID    string         `json:"operationId"`
	RequiredParams []string       `json:"requiredParams,omitempty"`
	InputSchema    map[string]any `json:"inputSchema"`
	// OutputSchema is the action's own output schema
	// (ActionSpec.OutputSchema, relaxed): what the individual tool declares
	// and what a meta tool's or arcane_execute_action's dispatch schema
	// points here for (D59). Served whatever ARCANE_MCP_OUTPUT_SCHEMAS says,
	// as documentation of the action's value.
	OutputSchema   map[string]any `json:"outputSchema,omitempty"`
	RelatedActions []string       `json:"relatedActions,omitempty"`
	// Example is one call's params (ActionSpec.Example).
	Example map[string]any `json:"example,omitempty"`
	// NextSteps are the action's known follow-ups (ActionSpec.NextSteps)
	// as written: actions in canonical IDs, whatever the surface, and every
	// sentence, also one naming an action this server does not serve (a
	// successful call's result text spells them for the surface and drops
	// those sentences).
	NextSteps []string `json:"nextSteps,omitempty"`
	// Requires is the access of Access as data: its class, permissions,
	// credentials and note.
	Requires *Requires `json:"requires,omitempty"`
}

// Requires is what Arcane requires of the credential for one action
// (toolutil.Access, D59), read from where Arcane registers its route and
// what its handler checks beyond it.
type Requires struct {
	// Class is permission, admin (a global administrator), authenticated
	// (a signed-in caller, the route checks no permission) or public.
	Class string `json:"class"`
	// Permissions are needed together.
	Permissions []RequiredPermission `json:"permissions,omitempty"`
	// Roles are the built-in roles that hold every permission (for an
	// admin action, role_admin).
	Roles []string `json:"roles,omitempty"`
	// Credentials are the credentials that can succeed: api_key,
	// environment_token, session. None for a public action.
	Credentials []string `json:"credentials,omitempty"`
	// Note is what the handler checks beyond the route.
	Note string `json:"note,omitempty"`
	// ByArgument is set when the value of an argument chooses the
	// permissions Arcane checks (a merged ?action= operation): what each
	// value needs. Permissions are then all of them.
	ByArgument *ArgumentRequires `json:"byArgument,omitempty"`
}

// ArgumentRequires is what each value of one argument needs.
type ArgumentRequires struct {
	// Argument is the argument's name.
	Argument string `json:"argument"`
	// Values are its values, each with what it needs.
	Values []ValueRequires `json:"values"`
}

// ValueRequires is what a call passing one value of the argument needs.
type ValueRequires struct {
	Value string `json:"value"`
	// Permissions are needed together, by name.
	Permissions []string `json:"permissions"`
	// Roles are the built-in roles that hold them all.
	Roles []string `json:"roles,omitempty"`
}

// RequiredPermission is one permission an action needs.
type RequiredPermission struct {
	Name string `json:"name"`
	// Scope is how Arcane grants it: environment (per environment) or
	// global.
	Scope string `json:"scope"`
	// Grant is where a grant satisfies it for this action: environment
	// (in the environment the call acts on, or globally) or global (only
	// globally).
	Grant string `json:"grant"`
	// Roles are the built-in roles that hold it.
	Roles []string `json:"roles"`
}

// Register adds the manifest resources for cat on surface.
func Register(server *mcp.Server, cat *actioncatalog.Catalog, surface string) {
	server.AddResource(&mcp.Resource{
		URI:         ListURI,
		Name:        "arcane-tools",
		Title:       "Arcane action catalog",
		Description: "Every Arcane action this server exposes, with the tool and call shape of the active surface.",
		MIMEType:    contentType,
		Icons:       brand.Icons(),
	}, func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		entries := make([]Entry, 0, cat.Len())
		for _, s := range cat.Actions() {
			entries = append(entries, entry(s, surface))
		}
		return jsonResult(req.Params.URI, map[string]any{"surface": surface, "count": len(entries), "actions": entries})
	})
	server.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: DetailURI,
		Name:        "arcane-tool",
		Title:       "Arcane action",
		Description: "One Arcane action: description, route, required parameters, full input schema, output schema, an example call, its next steps and what Arcane requires of the credential.",
		MIMEType:    contentType,
		Icons:       brand.Icons(),
	}, func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		id := strings.TrimPrefix(req.Params.URI, detailBase)
		s, ok := cat.Lookup(id)
		if !ok {
			if reason, withheld := cat.Withheld(id); withheld {
				return jsonResult(req.Params.URI, map[string]any{"id": id, "withheld": reason})
			}
			return nil, mcp.ResourceNotFoundError(req.Params.URI)
		}
		return jsonResult(req.Params.URI, detail(s, surface))
	})
}

func entry(s *toolutil.ActionSpec, surface string) Entry {
	e := Entry{ID: s.ID, Title: s.Title, Mutating: s.Mutating, Destructive: s.Destructive, DestructiveWhen: s.DestructiveWhenText(), Since: s.Since, Access: s.Access.Line()}
	confirm := ""
	switch surface {
	case config.SurfaceMeta:
		e.Tool = actioncatalog.MetaToolName(s.Domain)
		if s.Destructive {
			confirm = `,"confirm":true`
		}
		e.Call = fmt.Sprintf(`%s {"action":%q,"params":{...}%s}`, e.Tool, s.Action, confirm)
	case config.SurfaceIndividual:
		e.Tool = actioncatalog.IndividualToolName(s.ID)
		if s.Destructive {
			confirm = `,"confirm":true`
		}
		e.Call = fmt.Sprintf(`%s {...params%s}`, e.Tool, confirm)
	default:
		e.Tool = dynamic.ExecuteToolName
		if s.Destructive {
			confirm = `,"confirm":true`
		}
		e.Call = fmt.Sprintf(`%s {"action":%q,"params":{...}%s}`, e.Tool, s.ID, confirm)
	}
	return e
}

func detail(s *toolutil.ActionSpec, surface string) Detail {
	d := Detail{
		Entry:          entry(s, surface),
		Description:    s.Description,
		Usage:          s.Usage,
		OperationID:    s.OperationID,
		RequiredParams: toolutil.RequiredParams(s.InputSchema),
		InputSchema:    s.InputSchema,
		OutputSchema:   s.OutputSchema,
		RelatedActions: s.RelatedActions,
		Example:        s.Example,
		NextSteps:      s.NextSteps,
		Requires:       requires(s.Access),
	}
	if s.Method != "" {
		d.Route = s.Method + " /api" + s.Path
	}
	return d
}

// requires is an Access as the detail serves it, nil for a spec built
// outside the catalog (no class).
func requires(a toolutil.Access) *Requires {
	if a.Class == "" {
		return nil
	}
	r := &Requires{Class: a.Class, Roles: a.Roles(), Credentials: a.Credentials, Note: a.Note}
	for _, p := range a.Permissions {
		r.Permissions = append(r.Permissions, RequiredPermission{Name: p.Name, Scope: p.Scope, Grant: p.Resolved, Roles: p.Roles})
	}
	if a.Argument != "" {
		r.ByArgument = &ArgumentRequires{Argument: a.Argument}
		for _, v := range a.ByValue {
			r.ByArgument.Values = append(r.ByArgument.Values, ValueRequires{Value: v.Value, Permissions: v.Permissions, Roles: a.ForValue(v.Value).Roles()})
		}
	}
	return r
}

func jsonResult(uri string, v any) (*mcp.ReadResourceResult, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode manifest: %w", err)
	}
	return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: uri, MIMEType: contentType, Text: string(data)}}}, nil
}
