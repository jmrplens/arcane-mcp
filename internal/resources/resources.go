// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package resources publishes Arcane state and workflow guides as MCP
// resources, next to the catalog manifest of internal/tools/manifest.
//
// Data resources are read-only views of catalog actions: each one names the
// action that serves it (environment.list, container.get, ...) and a read
// runs that action's ActionSpec with the URI's variables as arguments, the
// same execution path (and the same Arcane client and credential) the tool
// surfaces use. A resource is registered only when every action it reads is
// served by the catalog, so ARCANE_MCP_EXCLUDE_TOOLS narrows resources the
// way it narrows tools; they are reads, so read-only and safe mode keep
// them. Guides are static Markdown documents (guides/*.md) that name
// catalog action IDs.
package resources

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/brand"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// JSONType is the MIME type of the data resources.
const JSONType = "application/json"

// CacheScopePrivate is the cache scope of a data resource's result.
const CacheScopePrivate = "private"

// AuditSurface is the surface name resource reads carry in the audit log.
const AuditSurface toolutil.Surface = "resource"

// auditTool is the "tool" field of a resource read's audit record: the MCP
// method, since no tool is involved.
const auditTool = "resources/read"

// Options configures Register.
type Options struct {
	// Surface is the active tool surface; guides end with how to call an
	// action on it.
	Surface string
	// Policy supplies the action deadline and the audit log options.
	Policy toolutil.Policy
}

// DataResource is one read-only view of Arcane state. URI is a fixed URI or
// a template whose variables are whole path segments named after the
// action's parameters ({environmentId}, {containerId}).
type DataResource struct {
	URI         string
	Name        string
	Title       string
	Description string
	// Action is the catalog action a read runs.
	Action string
	// Fixed are arguments every read passes, after the URI's variables.
	Fixed map[string]any
}

// IsTemplate reports whether r is a URI template.
func (r DataResource) IsTemplate() bool { return strings.Contains(r.URI, "{") }

// allPages asks Arcane for every item of a list: limit=-1 is "no
// pagination" in Arcane v2.16.1 (pagination.PaginateAndSortDB for
// environments, the in-memory paginators for containers, images and
// projects; checked live). A resource has no paging of its own, so a list
// resource is the whole list.
var allPages = map[string]any{"limit": -1}

// Data lists every data resource, in the order resources/list and
// resources/templates/list return them.
var Data = []DataResource{
	{
		URI: "arcane://environments", Name: "arcane-environments", Title: "Arcane environments",
		Description: "Every Docker host (environment) the caller can see, with id (the environmentId the other resources take, \"0\" is the local host), name, apiUrl, status and enabled. Backed by environment.list. Redacted: each agentSessionId (the live session of the environment's agent tunnel), and the user:password@ of any URL. Redacted values are replaced with \"[redacted: use environment.list]\" (a URL only loses its user:password@) and listed in _redacted. environment.list returns everything.",
		Action:      "environment.list", Fixed: allPages,
	},
	{
		URI: "arcane://version", Name: "arcane-version", Title: "Arcane version",
		Description: "Version and build of the Arcane manager (currentVersion, revision, enabledFeatures) and whether an update is available. Backed by server.app_version. Redacted: the user:password@ of any URL. Redacted values are replaced with \"[redacted: use server.app_version]\" (a URL only loses its user:password@) and listed in _redacted. server.app_version returns everything.",
		Action:      "server.app_version",
	},
	{
		URI: "arcane://environment/{environmentId}", Name: "arcane-environment", Title: "Arcane environment",
		Description: "Full record of one environment: status, enabled, apiUrl, connection and agent details. Backed by environment.get. Redacted: agentSessionId (the live session of the environment's agent tunnel) and the user:password@ of any URL. Redacted values are replaced with \"[redacted: use environment.get]\" (a URL only loses its user:password@) and listed in _redacted. environment.get returns everything.",
		Action:      "environment.get",
	},
	{
		URI: "arcane://environment/{environmentId}/containers", Name: "arcane-containers", Title: "Containers of an environment",
		Description: "Every container of the environment, stopped ones included (id, names, image, state, status, ports, labels, updateInfo), with running/stopped/total counts. Arcane's internal containers are left out. Backed by container.list. Redacted: command and label values (label names, and the values of the labels Compose writes and of org.opencontainers.image.* labels, are kept), and the user:password@ of any URL. Redacted values are replaced with \"[redacted: use container.list]\" (a URL only loses its user:password@) and listed in _redacted. container.list returns everything.",
		Action:      "container.list", Fixed: allPages,
	},
	{
		URI: "arcane://environment/{environmentId}/container/{containerId}", Name: "arcane-container", Title: "Container",
		Description: "Inspect details of one container (ID or name): state and health, config, mounts, networks, ports, labels, Compose project and service. Backed by container.get. Redacted: environment variable values (config.env keeps the names), config.cmd, config.entrypoint, config.healthcheck.test, health check output, label values (names, and the values of the labels Compose writes and of org.opencontainers.image.* labels, are kept) and the user:password@ of any URL. Redacted values are replaced with \"[redacted: use container.get]\" (a URL only loses its user:password@) and listed in _redacted. container.get returns everything (with includeSecretValues true for the values of the variables secretEnvKeys names, which read \"" + toolutil.HiddenSecretValue + "\" here).",
		Action:      "container.get",
	},
	{
		URI: "arcane://environment/{environmentId}/projects", Name: "arcane-projects", Title: "Compose projects of an environment",
		Description: "Every Compose project of the environment that is not archived (id, name, status, serviceCount, runningCount, update state). Backed by project.list. Redacted as in arcane://environment/{environmentId}/project/{projectId}. Redacted values are replaced with \"[redacted: use project.list]\" (a URL only loses its user:password@) and listed in _redacted. project.list returns everything.",
		Action:      "project.list", Fixed: allPages,
	},
	{
		URI: "arcane://environment/{environmentId}/project/{projectId}", Name: "arcane-project", Title: "Compose project",
		Description: "Summary of one Compose project: status, service counts, tags, path, GitOps origin and configuration errors (the compose files are in project.compose). Backed by project.get. Redacted: composeContent, envContent, overrideContent and include file contents. Also redacted, in the service configs (services, runtimeServices[].serviceConfig): environment and build.args values (names kept), command, entrypoint, healthcheck.test, hook commands, build.dockerfile_inline, label and annotation values, logging options other than size, rotation and tag settings, and provider options. Also redacted, in the compose file's top-level volumes and networks: driver option and label values. Also the user:password@ of any URL, gitRepositoryURL included. Redacted values are replaced with \"[redacted: use project.get]\" (a URL only loses its user:password@) and listed in _redacted. project.get or project.compose returns everything.",
		Action:      "project.get",
	},
	{
		URI: "arcane://environment/{environmentId}/images", Name: "arcane-images", Title: "Images of an environment",
		Description: "Every local image of the environment (id, repoTags, size, inUse, usedBy, and stored update and vulnerability results). Backed by image.list. Redacted: label values (names, and the values of the labels Compose writes and of org.opencontainers.image.* labels, are kept) and the user:password@ of any URL. Redacted values are replaced with \"[redacted: use image.list]\" (a URL only loses its user:password@) and listed in _redacted. image.list returns everything.",
		Action:      "image.list", Fixed: allPages,
	},
}

// Register adds the data resources whose actions cat serves and every guide
// to server. deps is the server's Arcane client and default settings: in HTTP
// mode each Arcane key has its own server, so a read always acts with the
// caller's key.
func Register(server *mcp.Server, cat *actioncatalog.Catalog, deps *toolutil.Deps, opts Options) {
	render := toolutil.RenderOptions{
		Surface: toolutil.Surface(opts.Surface), Lookup: cat.Lookup,
		MetaToolName: actioncatalog.MetaToolName, IndividualToolName: actioncatalog.IndividualToolName,
	}
	for _, r := range Data {
		spec, ok := cat.Lookup(r.Action)
		if !ok {
			continue // excluded by the operator: no second path to it
		}
		h := (&reader{res: r, spec: spec, deps: deps, policy: opts.Policy, render: render}).read
		if r.IsTemplate() {
			server.AddResourceTemplate(&mcp.ResourceTemplate{
				URITemplate: r.URI, Name: r.Name, Title: r.Title, Description: r.Description, MIMEType: JSONType,
				Icons: brand.Icons(),
			}, h)
			continue
		}
		server.AddResource(&mcp.Resource{
			URI: r.URI, Name: r.Name, Title: r.Title, Description: r.Description, MIMEType: JSONType,
			Icons: brand.Icons(),
		}, h)
	}
	registerGuides(server, opts.Surface)
}

// reader answers reads of one data resource.
type reader struct {
	res    DataResource
	spec   *toolutil.ActionSpec
	deps   *toolutil.Deps
	policy toolutil.Policy
	// render spells the actions an error hint suggests as the active
	// surface's tools do, and never suggests one the server withholds.
	render toolutil.RenderOptions
}

func (r *reader) read(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	start := time.Now()
	uri := req.Params.URI
	data, err := r.run(ctx, uri)
	entry := toolutil.AuditEntry{Message: toolutil.AuditMessageResourceRead, Surface: AuditSurface, Tool: auditTool, Action: r.spec.ID, Outcome: toolutil.OutcomeOK, Start: start}
	if err != nil {
		entry.Outcome, entry.Reason = toolutil.OutcomeError, failureReason(err)
		r.policy.Audit.Log(ctx, entry)
		if _, isRPC := errors.AsType[*jsonrpc.Error](err); !isRPC {
			err = r.readError(uri, err)
		}
		return nil, err
	}
	r.policy.Audit.Log(ctx, entry)
	res := &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: uri, MIMEType: JSONType, Text: string(data)}}}
	// What a credential sees is its own (HTTP mode serves one key per
	// server), and Docker state changes at any moment: private, stale at
	// once (SEP-2549; the SDK's default would be public).
	res.TTLMs, res.CacheScope = 0, CacheScopePrivate
	return res, nil
}

// run executes the action for uri and returns its value as JSON. A failure
// of the action is returned as it is, for the audit reason; read turns it
// into a JSON-RPC error.
func (r *reader) run(ctx context.Context, uri string) ([]byte, error) {
	vars, ok := Match(r.res.URI, uri)
	if !ok {
		return nil, notFound(uri, "Resource not found", 0)
	}
	if r.deps == nil || r.deps.Client == nil {
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: "this server has no Arcane client"}
	}
	args := make(map[string]any, len(vars)+len(r.res.Fixed))
	for k, v := range vars {
		args[k] = v
	}
	maps.Copy(args, r.res.Fixed)
	if err := r.spec.ValidateArgs(args); err != nil {
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: fmt.Sprintf("%s: %v", uri, err)}
	}
	timeout := r.policy.ActionTimeout
	if timeout <= 0 {
		timeout = toolutil.DefaultActionTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := r.spec.Run(runCtx, r.deps, args)
	if err != nil {
		return nil, err
	}
	var value map[string]any
	if res != nil {
		value = res.Data
	}
	data, err := encodeRedacted(r.spec.ID, value)
	if err != nil {
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: fmt.Sprintf("encode %s: %v", uri, err)}
	}
	return data, nil
}

// encodeRedacted returns value, redacted for action (redact.go), as
// indented JSON. The value goes through JSON first so the redaction sees
// what a client would (handlers may return Go types).
func encodeRedacted(action string, value map[string]any) ([]byte, error) {
	if value == nil {
		value = map[string]any{}
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("encode: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var tree map[string]any
	// What json.Marshal wrote from a map decodes into a map, and a decoded
	// JSON tree always encodes.
	_ = dec.Decode(&tree)
	out, _ := json.MarshalIndent(redact(action, tree), "", "  ") //nolint:errchkjson // see above
	return out, nil
}

// readError turns a failed read into a JSON-RPC error: Arcane's 404 is the
// MCP resource-not-found error; another Arcane status is code status × -100
// (the convention of D21's HTTP refusals), so a client tells a 401 or 403
// from a failure of the server; anything else (Arcane unreachable, a
// timeout) is an internal error. The message is the one a tool call would
// get, hints included.
func (r *reader) readError(uri string, err error) error {
	hints := toolutil.ErrorHints{Render: r.render}
	if r.deps != nil {
		hints.Credential = r.deps.Credential
	}
	msg := toolutil.DescribeErrorWith(r.spec, err, hints)
	ae, ok := errors.AsType[*arcane.APIError](err)
	if !ok {
		return &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: msg, Data: errorData(uri, 0)}
	}
	if ae.Status == http.StatusNotFound {
		return notFound(uri, "Resource not found: "+msg, ae.Status)
	}
	return &jsonrpc.Error{Code: int64(-100 * ae.Status), Message: msg, Data: errorData(uri, ae.Status)}
}

// notFound is the MCP resource-not-found error: code -32602 (invalid
// params) since SEP-2164, as mcp.ResourceNotFoundError, with msg and
// Arcane's status in data.
func notFound(uri, msg string, status int) error {
	return &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: msg, Data: errorData(uri, status)}
}

// errorData is the error's data member: the URI and Arcane's status, when
// there is one.
func errorData(uri string, status int) json.RawMessage {
	v := map[string]any{"uri": uri}
	if status != 0 {
		v["status"] = status
	}
	data, _ := json.Marshal(v) //nolint:errchkjson // a string and an int always encode
	return data
}

// failureReason is the audit reason of a failed read, from the closed set
// toolutil uses.
func failureReason(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return toolutil.ReasonRequestTimeout
	case errors.Is(err, context.Canceled):
		return toolutil.ReasonCancelled
	}
	return ""
}

// Match reports whether uri matches template and returns the template's
// variables. Variables are whole path segments ("{environmentId}"), matched
// against one non-empty, percent-decoded segment of uri.
func Match(template, uri string) (map[string]string, bool) {
	ts := strings.Split(template, "/")
	us := strings.Split(uri, "/")
	if len(ts) != len(us) {
		return nil, false
	}
	vars := map[string]string{}
	for i, t := range ts {
		name, isVar := strings.CutPrefix(t, "{")
		if !isVar {
			if t != us[i] {
				return nil, false
			}
			continue
		}
		v, err := url.PathUnescape(us[i])
		if err != nil || v == "" {
			return nil, false
		}
		vars[strings.TrimSuffix(name, "}")] = v
	}
	return vars, true
}

// LinkGetActions gives each get action the data resource template that
// serves the same object (environment.get, container.get, project.get), so
// its results end with a resource_link to it (toolutil.ResourceLinkTemplate).
// Only a template the action serves with no fixed arguments qualifies: its
// variables are exactly the arguments that name the object. specs are
// changed in place, before the catalog is built from them.
func LinkGetActions(specs []toolutil.ActionSpec) {
	byID := make(map[string]*toolutil.ActionSpec, len(specs))
	for i := range specs {
		byID[specs[i].ID] = &specs[i]
	}
	for _, r := range Data {
		s, ok := byID[r.Action]
		if !ok || s.Action != "get" || !r.IsTemplate() || len(r.Fixed) > 0 {
			continue
		}
		s.ResourceLink = &toolutil.ResourceLinkTemplate{URI: r.URI, Name: r.Name, Title: r.Title, MIMEType: JSONType}
	}
}
