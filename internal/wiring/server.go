// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package wiring builds the MCP server: it picks the configured surface,
// registers it over a built catalog, and adds the manifest, data and guide
// resources, the workflow prompts and the completions of their arguments.
package wiring

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/brand"
	"github.com/jmrplens/arcane-mcp/v3/internal/completions"
	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/prompts"
	"github.com/jmrplens/arcane-mcp/v3/internal/resources"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/dynamic"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/individual"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/manifest"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/meta"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/version"
)

// WebsiteURL is the documentation site the server advertises.
const WebsiteURL = "https://docs.jmrp.io/arcane-mcp/"

const instructionsIntro = "Arcane MCP server: manage Docker through Arcane (containers, images, Compose projects, volumes, networks, Swarm, environments, registries, GitOps, backups, users, settings)."

// instructionsSurface says how to find and call actions on each surface.
var instructionsSurface = map[string]string{
	config.SurfaceDynamic:    "Use arcane_find_action to discover an action and its parameters, then arcane_execute_action to run it with action=<id> and the action's parameters inside params. The catalog is also published at arcane://tools.",
	config.SurfaceMeta:       "Each domain is one tool named arcane_<domain> (arcane_container, arcane_image, arcane_project...): pick the operation with action and pass its parameters inside params. Full schemas for every action are published at arcane://tools/{id}, the whole catalog at arcane://tools.",
	config.SurfaceIndividual: "Each action is its own tool named arcane_<domain>_<action> (arcane_container_list, arcane_image_pull...) taking the action's parameters directly. Full schemas for every action are published at arcane://tools/{id}, the whole catalog at arcane://tools.",
}

// instructionsResources points at the data resources and guides.
const instructionsResources = "Resources (reads, available in every mode) give current state as JSON (arcane://environments, arcane://version, and per environment arcane://environment/{environmentId} with /containers, /container/{containerId}, /projects, /project/{projectId} and /images) and workflow guides as Markdown (arcane://guides/...), and resources/list and resources/templates/list name them all."

// instructionsPrompts points at the workflow prompts.
const instructionsPrompts = "Prompts (prompts/list) are step-by-step workflows a user can start, such as diagnose_container or update_project_images, naming the actions to call in order."

// Instructions returns what the server tells a client about itself at
// initialization: how to find actions on surface, the confirmation rule,
// the default environment, and the read-only and safe modes when on.
func Instructions(opts Options, defaultEnv string) string {
	surface := opts.Surface
	if surface == "" {
		surface = config.SurfaceDynamic
	}
	parts := []string{instructionsIntro, instructionsSurface[surface]}
	if opts.Catalog.ReadOnly {
		parts = append(parts, "Read-only mode is on: only actions that do not change state are offered.")
	} else {
		parts = append(parts, "Destructive actions need confirm=true after the user approves.")
	}
	if opts.Policy.SafeMode {
		parts = append(parts, "Safe mode is on: actions that would change state are not run. They answer with a preview of the request they would send.")
	}
	if defaultEnv != "" {
		parts = append(parts, fmt.Sprintf("Most actions accept environmentId. Where an action's description says it defaults, it defaults to the configured environment (%s). Elsewhere it is a filter sent only when given.", defaultEnv))
	} else {
		parts = append(parts, "Most actions accept environmentId. Where an action's description says it defaults, it defaults to the configured environment. Elsewhere it is a filter sent only when given.")
	}
	parts = append(parts, instructionsResources, instructionsPrompts,
		"Long operations (image pull and build, project up, logs and stats windows) report progress when the call carries a progress token.")
	return strings.Join(parts, " ")
}

// Options configures NewServer.
type Options struct {
	Surface string
	Catalog actioncatalog.Options
	Policy  toolutil.Policy
	// NoIcons sends no icon at all, for the server or anything it lists
	// (ARCANE_MCP_ICONS=off), for clients that refuse data: URI icons.
	NoIcons bool
}

// BuildCatalog builds the catalog for opts once; servers built for several
// HTTP sessions share it.
//
// Get actions gain the resource_link of their data resource
// (resources.LinkGetActions): the server registers those resources on
// every surface, for every action it serves.
func BuildCatalog(opts Options) (*actioncatalog.Catalog, error) {
	specs, err := tools.AllSpecs()
	if err != nil {
		return nil, err
	}
	resources.LinkGetActions(specs)
	return actioncatalog.Build(specs, opts.Catalog)
}

// NewServer returns an MCP server exposing cat on opts.Surface.
func NewServer(cat *actioncatalog.Catalog, deps *toolutil.Deps, opts Options) (*mcp.Server, error) {
	defaultEnv := ""
	if deps != nil {
		defaultEnv = deps.EnvironmentID
	}
	impl := &mcp.Implementation{
		Name:        "arcane-mcp",
		Title:       "Arcane MCP Server",
		Description: "Manage Docker through Arcane: every Arcane capability as an MCP action.",
		Version:     version.Version,
		WebsiteURL:  WebsiteURL,
		Icons:       brand.Icons(),
	}
	if opts.NoIcons {
		impl.Icons = nil
	}
	server := mcp.NewServer(impl, serverOptions(cat, deps, opts, defaultEnv))
	server.AddReceivingMiddleware(receivingMiddleware(opts)...)
	switch opts.Surface {
	case config.SurfaceDynamic, "":
		dynamic.Register(server, cat, deps, opts.Policy)
	case config.SurfaceMeta:
		meta.Register(server, cat, deps, opts.Policy)
	case config.SurfaceIndividual:
		if err := individual.Register(server, cat, deps, opts.Policy); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unknown tool surface %q", opts.Surface)
	}
	surface := opts.Surface
	if surface == "" {
		surface = config.SurfaceDynamic
	}
	manifest.Register(server, cat, surface)
	resources.Register(server, cat, deps, resources.Options{Surface: surface, Policy: opts.Policy})
	prompts.Register(server, cat, prompts.Options{
		Surface: surface, ReadOnly: opts.Catalog.ReadOnly, SafeMode: opts.Policy.SafeMode, DefaultEnvironment: defaultEnv,
	})
	return server, nil
}

// serverOptions are the SDK options of a server: the instructions and, when
// some prompt argument or resource-template variable can be completed, the
// completion handler (whose presence advertises the completions
// capability; it has to be known before the server exists).
func serverOptions(cat *actioncatalog.Catalog, deps *toolutil.Deps, opts Options, defaultEnv string) *mcp.ServerOptions {
	so := &mcp.ServerOptions{Instructions: Instructions(opts, defaultEnv), PageSize: listPageSize(cat)}
	if h := completions.New(cat, deps, completions.Options{Policy: opts.Policy}); h != nil {
		so.CompletionHandler = h.Complete
	}
	return so
}

// listPageSize is the page size of every list the server answers (tools,
// resources, templates, prompts): never below the SDK's default, and never
// below the catalog, so the longest list (the individual surface's tools,
// one per action) fits on the first page. Some clients read only that page
// and ignore nextCursor; a catalog that outgrew the page would hide tools
// from them.
func listPageSize(cat *actioncatalog.Catalog) int {
	return max(mcp.DefaultPageSize, cat.Len())
}

// receivingMiddleware is the server's method middleware, outermost first,
// for one AddReceivingMiddleware call: each call wraps what is already
// there, so a second call would put its middleware outside recoverPanics.
// recoverPanics is outermost in every configuration, so a panic in any
// layer (withoutIcons on a malformed result, the progress layer) answers
// the call instead of ending the process. toolutil.RecordInitialize records
// the version each session's initialize settled on, which the confirmation
// of a destructive call follows (D22).
func receivingMiddleware(opts Options) []mcp.Middleware {
	mw := []mcp.Middleware{recoverPanics, toolutil.RecordInitialize}
	if opts.NoIcons {
		mw = append(mw, withoutIcons)
	}
	return append(mw, withProgress)
}

// withProgress gives a tools/call that carries a progress token a reporter
// in its context (toolutil.ProgressFrom), bound to the calling session.
// Other requests, and calls without a token, pass through untouched.
func withProgress(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		call, ok := req.(*mcp.CallToolRequest)
		if !ok || call.Params == nil || call.Session == nil {
			return next(ctx, method, req)
		}
		token := call.Params.GetProgressToken()
		if token == nil {
			return next(ctx, method, req)
		}
		return next(toolutil.WithProgress(ctx, toolutil.NewProgress(call.Session, token, 0)), method, req)
	}
}

// withoutIcons drops the icons from every list result: the tools, prompts,
// resources and resource templates register them, and ARCANE_MCP_ICONS=off
// takes them out in this one place rather than in every registration. The
// listed items are copied, never edited, because the server keeps them.
func withoutIcons(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		res, err := next(ctx, method, req)
		if err != nil {
			return res, err
		}
		switch r := res.(type) {
		case *mcp.ListToolsResult:
			r.Tools = stripIcons(r.Tools, func(t *mcp.Tool) *[]mcp.Icon { return &t.Icons })
		case *mcp.ListPromptsResult:
			r.Prompts = stripIcons(r.Prompts, func(p *mcp.Prompt) *[]mcp.Icon { return &p.Icons })
		case *mcp.ListResourcesResult:
			r.Resources = stripIcons(r.Resources, func(x *mcp.Resource) *[]mcp.Icon { return &x.Icons })
		case *mcp.ListResourceTemplatesResult:
			r.ResourceTemplates = stripIcons(r.ResourceTemplates, func(x *mcp.ResourceTemplate) *[]mcp.Icon { return &x.Icons })
		}
		return res, nil
	}
}

// stripIcons returns copies of items without icons.
func stripIcons[T any](items []*T, icons func(*T) *[]mcp.Icon) []*T {
	out := make([]*T, len(items))
	for i, it := range items {
		cp := *it
		*icons(&cp) = nil
		out[i] = &cp
	}
	return out
}
