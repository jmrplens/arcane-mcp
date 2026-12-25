// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tools_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/individual"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Catalog quality gate (D59). The help metadata and the field parity of
// every action are complete today. These checks keep them so: each rule is
// a function that returns one message per problem, run over the whole
// catalog by TestCatalogQuality and proven to fire by a negative test. No
// check counts the actions, so a new action is held to the same rules.

// minUsageLen is the shortest Usage note accepted. A note has to say when
// to use the action and name the neighbor to use otherwise, which takes
// two short sentences. The shortest note today (api_key.my_list, 108
// characters: scope, permission, neighbor) clears it with room, while a
// bare restatement of the title ("Lists the API keys.") does not.
const minUsageLen = 100

// usageProblems reports a missing or too short Usage note and an empty
// RelatedActions list.
func usageProblems(s *toolutil.ActionSpec) []string {
	var out []string
	if n := len(strings.TrimSpace(s.Usage)); n < minUsageLen {
		out = append(out, fmt.Sprintf("%s: Usage has %d characters, fewer than %d: say when to use it and which neighbor to use otherwise", s.ID, n, minUsageLen))
	}
	if len(s.RelatedActions) == 0 {
		out = append(out, s.ID+": RelatedActions is empty: name at least one action a model may want next or instead")
	}
	return out
}

// schemaShapeProblems reports a root input schema that is not a closed
// object.
func schemaShapeProblems(s *toolutil.ActionSpec) []string {
	var out []string
	if t, _ := s.InputSchema["type"].(string); t != "object" {
		out = append(out, fmt.Sprintf("%s: root input schema has type %v, want \"object\"", s.ID, s.InputSchema["type"]))
	}
	if ap, ok := s.InputSchema["additionalProperties"].(bool); !ok || ap {
		out = append(out, fmt.Sprintf("%s: root input schema has additionalProperties %v, want false", s.ID, s.InputSchema["additionalProperties"]))
	}
	return out
}

// readMethods are the HTTP methods of a read: an action on one of them
// is read-only, and an action on any other method is mutating, unless
// methodExceptions gives the reason it departs.
var readMethods = map[string]bool{http.MethodGet: true, http.MethodHead: true}

// methodExceptions are the actions whose read-only flag departs from
// their method (api/actions.yaml or api/extra-routes.yaml overrides it),
// each with the reason, read in Arcane's source: v2.17.3's unless the
// reason names a later release.
var methodExceptions = map[string]string{
	// GET that changes state.
	"upload.session_download": "streams a project-archive session's file and deletes the session once the whole file was sent " +
		"(UploadHandler.DownloadSession, Arcane v3.2.0), so a second call finds nothing",
	"container.exec": "a WebSocket upgrade (GET) that runs a command in the container, which can change anything inside it",
	"container.attach": "a WebSocket upgrade (GET) that can write to the standard input of the container's main process " +
		"(ContainerAttach, Arcane v3.4.0)",
	"image_update.check_by_id": "Arcane stores the check's result as the image's update record and logs an activity and an event " +
		"(ImageUpdateService.CheckImageUpdate: StartActivity, savePreparedUpdateResult)",
	"image_update.check_ref": "Arcane stores the check's result as the image's update record and logs an activity and an event " +
		"(ImageUpdateService.CheckImageUpdate: StartActivity, savePreparedUpdateResult)",
	// POST that only reads or computes.
	"backup.browse_files": "POST so that the recovery key travels in the body: it lists the files of a backup snapshot " +
		"(system backup BrowseBackupFiles) under the read permission system-backups:read and stores nothing",
	"backup.recovery_key_generate": "returns a freshly generated key (backup.GenerateRecoveryKey) without storing it, " +
		"backup.recovery_key_set is what saves one",
	"backup.recovery_key_verify": "POST so that the recovery key travels in the body: it opens each backup repository read-only " +
		"and lists its snapshots (system backup Service.VerifyRecoveryKey, Arcane v3.3.0), storing nothing",
	"container.generate_compose": "renders a compose file from existing containers (projects.ComposeGenerate) under " +
		"containers:read and stores nothing",
	"notification.email_template_preview": "renders the templates of the body with sample data and returns the result, " +
		"sending and storing nothing (NotificationService.PreviewEmailTemplate, Arcane v3.4.0)",
	"podman_quadlet.preview": "runs Podman's quadlet generator with -dryrun on a temporary copy of the draft and deletes it, " +
		"installing nothing (quadlets/tools.go Preview, Arcane v3.4.0)",
	"variable.provider_validate": "parses the definition of the body and returns it, storing nothing and contacting nothing " +
		"(provider Service.ValidateDefinition, Arcane v3.4.0)",
	"settings.search": "a search over the settings categories, the query in the body",
	"oidc.auth_url":   "builds the provider's authorization URL, the login state goes to the caller in a cookie, nothing is stored server-side",
	"podman.kube_generate": "renders Kubernetes YAML from existing pods, containers or volumes " +
		"(Podman's kube generate) and stores nothing",
	"swarm_stack.render_config": "renders and validates a stack's compose content (libswarm.RenderStackConfig) under swarm:read, deploying nothing",
	"system.convert_docker_run": "converts a docker run command to compose YAML in memory (convert.Convert), creating nothing",
	"vulnerability.image_summaries": "reads the stored scan summaries of a list of images (the IDs in the body) under " +
		"vulnerabilities:read",
	"container.swarm_task_hostnames": "the container IDs go in the body (1 to 100): it reads each Swarm task's hostname " +
		"(ContainerHandler.GetSwarmTaskHostnames, Arcane v3.2.0) under containers:read and stores nothing",
	"diagnostics.pprof_symbol": "Go's pprof symbol lookup: the program counters to resolve go in the POST body, nothing changes",
	"project.transfer_preflight": "reports what a project copy or move would do (transfer Service.Preflight: the permission checks " +
		"and plan) without changing either environment",
}

// readVerbs are first words of an action name that read: list, get and
// the like. A name that starts with one is read-only. (The first word is
// the verb of "list_runs", "get_by_name"; the last word is not: a read
// such as "update_all_status" or "join_tokens" names its subject first.)
var readVerbs = map[string]bool{
	"list": true, "get": true, "search": true, "browse": true, "inspect": true,
	"show": true, "counts": true, "stats": true, "status": true, "logs": true,
	"info": true, "history": true, "summary": true, "overview": true,
	"version": true, "top": true, "usage": true,
}

// mutatingVerbs are last words of an action name that change state. A
// name that ends with one is not read-only ("join_tokens_rotate",
// "check_by_id_refresh", "delete"). "check" and "test" are in neither
// set, since the name alone does not tell: the method rule and its table
// judge those actions (image_update.check_by_id is a GET that stores its
// result, and both s3_destination tests write a probe object).
var mutatingVerbs = map[string]bool{
	"create": true, "delete": true, "remove": true, "prune": true, "kill": true,
	"destroy": true, "restore": true, "purge": true, "reset": true, "wipe": true,
	"update": true, "start": true, "stop": true, "restart": true, "pause": true,
	"unpause": true, "deploy": true, "redeploy": true, "rename": true,
	"upload": true, "set": true, "import": true, "scale": true, "rollback": true,
	"promote": true, "demote": true, "leave": true, "archive": true,
	"unarchive": true, "ignore": true, "unignore": true, "mkdir": true,
	"cancel": true, "retry": true, "trigger": true, "rotate": true,
	"refresh": true, "pull": true, "sync": true, "login": true, "logout": true,
	"join": true, "connect": true, "disconnect": true, "save": true,
	"add": true, "revoke": true, "enable": true, "disable": true,
}

// idempotentByMethod lists mutating actions whose idempotentHint departs
// from their method (cmd/gen_actions: PUT and DELETE are idempotent, POST
// and PATCH are not), each with its reason. None does today.
var idempotentByMethod = map[string]string{}

// annotationExceptions are the reasoned tables annotationProblems reads.
type annotationExceptions struct {
	method     map[string]string // read-only flag against the method
	idempotent map[string]string // idempotentHint against the method
}

// annotationProblems reports annotations that contradict each other, the
// action's method or its name, except the departures ex lists; usedMethod
// collects the method exceptions that applied. The annotations are built
// as the surfaces build them (toolutil.Annotations).
func annotationProblems(s *toolutil.ActionSpec, ex annotationExceptions, usedMethod map[string]bool) []string {
	a := toolutil.Annotations(s.Title, !s.Mutating, s.Destructive, s.Idempotent)
	destructive := a.DestructiveHint != nil && *a.DestructiveHint
	var out []string
	if a.ReadOnlyHint && destructive {
		out = append(out, s.ID+": annotations are readOnly and destructive at once")
	}
	if wantRead := readMethods[s.Method]; a.ReadOnlyHint != wantRead {
		if _, excepted := ex.method[s.ID]; excepted {
			usedMethod[s.ID] = true
		} else {
			out = append(out, fmt.Sprintf("%s: %s with readOnlyHint %v, want %v (GET and HEAD read, other methods change state): "+
				"fix api/actions.yaml or api/extra-routes.yaml, or list it in methodExceptions with the reason", s.ID, s.Method, a.ReadOnlyHint, wantRead))
		}
	}
	words := strings.Split(s.Action, "_")
	if first := words[0]; readVerbs[first] && !a.ReadOnlyHint {
		out = append(out, fmt.Sprintf("%s: the name starts with the read verb %q but the action is not readOnly", s.ID, first))
	}
	if last := words[len(words)-1]; mutatingVerbs[last] && a.ReadOnlyHint {
		out = append(out, fmt.Sprintf("%s: the name ends with the mutating verb %q but the action is readOnly", s.ID, last))
	}
	if s.Mutating {
		_, excepted := ex.idempotent[s.ID]
		want := s.Method == http.MethodPut || s.Method == http.MethodDelete
		if a.IdempotentHint != want && !excepted {
			out = append(out, fmt.Sprintf("%s: mutating %s with idempotentHint %v, want %v (PUT and DELETE are idempotent, POST and PATCH are not): "+
				"fix the idempotent override, or list it in idempotentByMethod with the reason", s.ID, s.Method, a.IdempotentHint, want))
		}
	}
	return out
}

// sharedAlias is a search alias more than one action carries on purpose.
type sharedAlias struct {
	ids    []string // sorted
	reason string
}

// sharedAliases are the aliases two actions share on purpose: find returns
// both, and their Usage notes tell them apart.
var sharedAliases = map[string]sharedAlias{
	"outdated images": {
		ids: []string{"image_update.check_images", "project.updates"},
		reason: "the same question at two scopes: image_update.check_images (action all) scans every image of an environment against its registries, " +
			"project.updates reads the stored records of one project's images without contacting a registry",
	},
	"background tasks": {
		ids: []string{"activity.list", "job.list"},
		reason: "Arcane has two kinds: activity.list shows the tasks queued, running or finished in an environment (pulls, deploys, scans), " +
			"job.list the scheduled jobs that start some of them",
	},
}

// normalizeAlias is how find compares words: case and surrounding space
// do not count.
func normalizeAlias(a string) string { return strings.ToLower(strings.TrimSpace(a)) }

// aliasProblems reports an alias that is another action's ID, or that
// more than one action carries without an entry in shared, and an entry of
// shared that no longer matches the catalog.
func aliasProblems(specs []toolutil.ActionSpec, shared map[string]sharedAlias) []string {
	ids := map[string]bool{}
	owners := map[string][]string{}
	var out []string
	for i := range specs {
		ids[specs[i].ID] = true
	}
	for i := range specs {
		s := &specs[i]
		seen := map[string]bool{}
		for _, raw := range s.Aliases {
			a := normalizeAlias(raw)
			if seen[a] {
				out = append(out, fmt.Sprintf("%s: alias %q is listed twice", s.ID, raw))
				continue
			}
			seen[a] = true
			if ids[a] {
				out = append(out, fmt.Sprintf("%s: alias %q is an action ID", s.ID, raw))
			}
			owners[a] = append(owners[a], s.ID)
		}
	}
	for _, a := range slices.Sorted(maps.Keys(owners)) {
		got := owners[a]
		sort.Strings(got)
		entry, declared := shared[a]
		switch {
		case len(got) > 1 && !declared:
			out = append(out, fmt.Sprintf("alias %q is shared by %s: give each action its own words, or list it in sharedAliases with a reason", a, strings.Join(got, ", ")))
		case declared && !slices.Equal(got, entry.ids):
			out = append(out, fmt.Sprintf("alias %q is carried by %s, but sharedAliases lists %s", a, strings.Join(got, ", "), strings.Join(entry.ids, ", ")))
		}
	}
	for _, a := range slices.Sorted(maps.Keys(shared)) {
		if _, ok := owners[a]; !ok {
			out = append(out, fmt.Sprintf("sharedAliases lists %q, which no action carries", a))
		}
	}
	return out
}

// The field parity checks read the vendored document on their own, rather
// than through openapi.Parse, so that a field Parse loses is caught. What
// they compare:
//
//   - input: every parameter and body field of the operation, at every
//     depth (schemaProblems), and every served $defs entry against the
//     component of its name, so a field lost inside a referenced object
//     fails too;
//   - output: the top-level fields only (as Unwrap shapes them). The output
//     schema is relaxed on purpose (D33: no required, no constraints), so
//     its facets are not compared.
//
// The by-design transformations (D5 body nesting, D7 environmentId, the
// transport headers, multipart files and octet-stream bodies) are
// re-derived here from the decisions, not taken from the parser. A parser
// that applies one of them wrongly in the same way as this file would not
// be caught: the two follow the same reading of the decision.

// rawSpec is the part of the vendored OpenAPI document the parity checks
// read.
type rawSpec struct {
	ops        map[string]*rawOp
	components map[string]any
	// writeViews are the components as a request may send them (writeView),
	// built once: [false] for every operation, [true] for a full-record
	// body (fullRecordOps).
	writeViews map[bool]map[string]any
	// base is the document's own components, under a write view.
	base map[string]any
}

// Arcane v3's input rules, re-derived here from the document and Arcane's
// source rather than taken from internal/openapi (D5, D7):
//
//   - Huma marks the fields the server owns readOnly and never requires them
//     of a request: an input leaves them out (and out of required), except
//     the body of fullRecordOps, whose handler reads them;
//   - types.EnvironmentTag decorates every listed entity with
//     environmentId and environmentName, readOnly since v3.2.1 (#5170), so
//     the readOnly rule above covers them;
//   - v3.1.1's multi-environment members of an entity answered whole
//     (types/jobschedule.go: environments, "Per-environment ... behind a
//     multi-environment response", and failedEnvironments) are results:
//     no input either;
//   - a required query parameter that allows one string is sent, not asked
//     for (Arcane v3's ?action=test);
//   - HTTP conditional request headers serve a browser's cache: no input.
var (
	// fullRecordOps: S3DestinationService.SyncS3Destinations
	// (backend/internal/s3/service.go:283-330 at v3.0.1) reads id, createdAt
	// and updatedAt.
	fullRecordOps     = map[string]bool{"sync-s3-destinations": true}
	conditionalHeader = map[string]bool{"If-Match": true, "If-None-Match": true, "If-Modified-Since": true, "If-Unmodified-Since": true}
)

// envelopeDecoration reports environments and failedEnvironments of an
// entity answered whole, by their texts (types/base.go:63-64 and the
// entities' own).
func envelopeDecoration(name string, m map[string]any) bool {
	desc, _ := m["description"].(string)
	switch name {
	case "environments":
		return strings.HasPrefix(desc, "Per-environment ") && strings.HasSuffix(desc, " behind a multi-environment response")
	case "failedEnvironments":
		return desc == "Environments whose results are missing from a multi-environment response"
	}
	return false
}

// writeView returns a copy of v as a request may send it: in every object
// schema, Huma's "$schema" link and the row decoration gone, readOnly
// properties gone (kept when keepReadOnly) and never required.
func writeView(v any, keepReadOnly bool) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, vv := range t {
			out[k] = writeView(vv, keepReadOnly)
		}
		props, ok := out["properties"].(map[string]any)
		if !ok {
			return out
		}
		notRequired := map[string]bool{"$schema": true}
		delete(props, "$schema")
		for name, ps := range props {
			m := mapOf(ps)
			switch {
			case envelopeDecoration(name, m):
				delete(props, name)
				notRequired[name] = true
			case m["readOnly"] == true:
				if !keepReadOnly {
					delete(props, name)
				}
				notRequired[name] = true
			}
		}
		if req, has := out["required"].([]any); has {
			kept := slices.DeleteFunc(slices.Clone(req), func(r any) bool { n, _ := r.(string); return notRequired[n] })
			if len(kept) == 0 {
				delete(out, "required")
			} else {
				out["required"] = kept
			}
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, vv := range t {
			out[i] = writeView(vv, keepReadOnly)
		}
		return out
	}
	return v
}

// forWrite is rs with its components as op's request may send them.
func (rs *rawSpec) forWrite(op *rawOp) *rawSpec {
	if rs.base != nil {
		return rs // already a write view
	}
	keep := fullRecordOps[op.OperationID]
	if rs.writeViews == nil {
		rs.writeViews = map[bool]map[string]any{}
	}
	if rs.writeViews[keep] == nil {
		rs.writeViews[keep] = mapOf(writeView(rs.components, keep))
	}
	return &rawSpec{ops: rs.ops, components: rs.writeViews[keep], base: rs.components}
}

// hasFields reports a body schema with properties in the document itself,
// before any write view drops them.
func (rs *rawSpec) hasFields(schema map[string]any) bool {
	comps := rs.base
	if comps == nil {
		comps = rs.components
	}
	return len(mapOf(resolveRef(comps, "#/components/schemas/", schema)["properties"])) > 0
}

// constantParam reports a required query parameter that allows exactly one
// string: it is sent, never asked for.
func constantParam(p rawParam) bool {
	enum, _ := p.Schema["enum"].([]any)
	_, isString := func() (string, bool) {
		if len(enum) != 1 {
			return "", false
		}
		s, ok := enum[0].(string)
		return s, ok
	}()
	return p.In == openapi.InQuery && p.Required && isString
}

type rawParam struct {
	Name     string         `json:"name"`
	In       string         `json:"in"`
	Required bool           `json:"required"`
	Schema   map[string]any `json:"schema"`
}

type rawMedia struct {
	Schema map[string]any `json:"schema"`
}

type rawOp struct {
	OperationID string     `json:"operationId"`
	Parameters  []rawParam `json:"parameters"`
	RequestBody *struct {
		Required bool                `json:"required"`
		Content  map[string]rawMedia `json:"content"`
	} `json:"requestBody"`
	Responses map[string]struct {
		Content map[string]rawMedia `json:"content"`
	} `json:"responses"`
	path string
}

// loadRawSpec indexes every operation of doc, of any method, by
// operationId.
func loadRawSpec(t *testing.T, doc []byte) *rawSpec {
	t.Helper()
	var d struct {
		Paths      map[string]map[string]json.RawMessage `json:"paths"`
		Components struct {
			Schemas map[string]any `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(doc, &d); err != nil {
		t.Fatalf("decode the OpenAPI document: %v", err)
	}
	rs := &rawSpec{ops: map[string]*rawOp{}, components: d.Components.Schemas}
	for path, item := range d.Paths {
		for _, data := range item {
			var op rawOp
			if err := json.Unmarshal(data, &op); err != nil || op.OperationID == "" {
				continue // "parameters" or another non-operation member
			}
			op.path = path
			rs.ops[op.OperationID] = &op
		}
	}
	return rs
}

// resolveRef follows a chain of top-level $refs with prefix through defs.
func resolveRef(defs map[string]any, prefix string, schema map[string]any) map[string]any {
	for range 8 {
		ref, ok := schema["$ref"].(string)
		if !ok || !strings.HasPrefix(ref, prefix) {
			return schema
		}
		next, ok := defs[strings.TrimPrefix(ref, prefix)].(map[string]any)
		if !ok {
			return schema
		}
		schema = next
	}
	return schema
}

func (rs *rawSpec) resolve(schema map[string]any) map[string]any {
	return resolveRef(rs.components, "#/components/schemas/", schema)
}

// hasType reports a JSON Schema type keyword (a string or a list) that
// names want.
func hasType(schema map[string]any, want string) bool {
	switch t := schema["type"].(type) {
	case string:
		return t == want
	case []any:
		return slices.Contains(t, any(want))
	}
	return false
}

func mapOf(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// stringsOf returns the strings of a decoded JSON list, or nil.
func stringsOf(v any) []string {
	arr, _ := v.([]any)
	var out []string
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// requiredOf returns a schema's required list, or nil.
func requiredOf(schema map[string]any) []string { return stringsOf(schema["required"]) }

// facets are the schema keywords that change what a call may send.
var facets = []string{
	"type", "enum", "const", "default", "format", "pattern",
	"minLength", "maxLength", "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum", "multipleOf",
	"minItems", "maxItems", "uniqueItems", "nullable", "readOnly",
}

// refName is the component a $ref names, whatever its prefix.
func refName(schema map[string]any) string {
	ref, _ := schema["$ref"].(string)
	return ref[strings.LastIndex(ref, "/")+1:]
}

// combinators are the keywords whose subschemas are compared by position.
var combinators = []string{"anyOf", "oneOf", "allOf", "prefixItems"}

// schemaProblems compares want (Arcane's schema) with got (served) at
// every depth: the facets (but those in skip, at this level only), the
// component a $ref names (each $defs entry is compared on its own, see
// defsProblems), the properties (each present, compared in turn) and the
// required list of an object, items, additionalProperties and the
// subschemas of the combinators. Huma's "$schema" link property is left
// out, as the parser drops it.
func schemaProblems(where string, want, got map[string]any, skip []string) []string {
	var out []string
	for _, f := range facets {
		if !slices.Contains(skip, f) && !reflect.DeepEqual(want[f], got[f]) {
			out = append(out, fmt.Sprintf("%s: %s is %v in Arcane's operation but %v in the served schema", where, f, want[f], got[f]))
		}
	}
	// "$ref" in skip excuses a component the served schema names on
	// purpose (openapi's inputOverrides), at this level only.
	if w, g := refName(want), refName(got); w != g && !slices.Contains(skip, "$ref") {
		out = append(out, fmt.Sprintf("%s: refers to %q in Arcane's operation but %q in the served schema", where, w, g))
	}
	out = append(out, propertyProblems(where, want, got)...)
	if items := mapOf(want["items"]); items != nil {
		out = append(out, schemaProblems(where+".items", items, mapOf(got["items"]), nil)...)
	}
	switch ap := want["additionalProperties"].(type) {
	case map[string]any:
		out = append(out, schemaProblems(where+".additionalProperties", ap, mapOf(got["additionalProperties"]), nil)...)
	case bool:
		if got["additionalProperties"] != ap {
			out = append(out, fmt.Sprintf("%s: additionalProperties is %v in Arcane's operation but %v in the served schema", where, ap, got["additionalProperties"]))
		}
	}
	for _, k := range combinators {
		w, _ := want[k].([]any)
		g, _ := got[k].([]any)
		if len(w) != len(g) {
			out = append(out, fmt.Sprintf("%s: %s has %d subschemas in Arcane's operation but %d in the served schema", where, k, len(w), len(g)))
			continue
		}
		for i := range w {
			out = append(out, schemaProblems(fmt.Sprintf("%s.%s[%d]", where, k, i), mapOf(w[i]), mapOf(g[i]), nil)...)
		}
	}
	return out
}

// propertyProblems compares the properties and required list of want with
// those of got.
func propertyProblems(where string, want, got map[string]any) []string {
	var out []string
	wp, gp := mapOf(want["properties"]), mapOf(got["properties"])
	for _, name := range slices.Sorted(maps.Keys(wp)) {
		if name == "$schema" {
			continue
		}
		g, ok := gp[name].(map[string]any)
		if !ok {
			out = append(out, fmt.Sprintf("%s.%s: in Arcane's operation but not in the served schema", where, name))
			continue
		}
		out = append(out, schemaProblems(where+"."+name, mapOf(wp[name]), g, nil)...)
	}
	wr := slices.DeleteFunc(requiredOf(want), func(r string) bool { return r == "$schema" })
	gr := requiredOf(got)
	slices.Sort(wr)
	slices.Sort(gr)
	if !slices.Equal(wr, gr) {
		out = append(out, fmt.Sprintf("%s: required is %v in Arcane's operation but %v in the served schema", where, wr, gr))
	}
	return out
}

// defsProblems compares every $defs entry of served with the component of
// the same name, and reports a $ref to a $defs entry that is missing.
func (rs *rawSpec) defsProblems(id string, served map[string]any) []string {
	var out []string
	defs := mapOf(served["$defs"])
	for _, name := range slices.Sorted(maps.Keys(defs)) {
		comp, ok := rs.components[name].(map[string]any)
		if !ok {
			out = append(out, fmt.Sprintf("%s: $defs.%s is served but Arcane's document has no such component", id, name))
			continue
		}
		out = append(out, schemaProblems(id+": $defs."+name, comp, mapOf(defs[name]), nil)...)
	}
	for _, ref := range localRefs(served, nil) {
		if _, ok := defs[ref]; !ok {
			out = append(out, fmt.Sprintf("%s: the served schema refers to $defs.%s, which it does not carry", id, ref))
		}
	}
	return out
}

// localRefs appends to acc the $defs names v refers to, sorted and once.
func localRefs(v any, acc []string) []string {
	switch t := v.(type) {
	case map[string]any:
		if ref, ok := t["$ref"].(string); ok && strings.HasPrefix(ref, "#/$defs/") {
			if name := strings.TrimPrefix(ref, "#/$defs/"); !slices.Contains(acc, name) {
				acc = append(acc, name)
			}
		}
		for _, k := range slices.Sorted(maps.Keys(t)) {
			acc = localRefs(t[k], acc)
		}
	case []any:
		for _, x := range t {
			acc = localRefs(x, acc)
		}
	}
	slices.Sort(acc)
	return acc
}

// inputException excuses one property of one action from input parity.
type inputException struct {
	dropped bool     // the property is not served at all
	facets  []string // facets the served property may differ in
	reason  string
}

// inputExceptions are the properties a hand-written input schema departs
// from its Arcane operation on purpose, by action ID then property name.
var inputExceptions = map[string]map[string]inputException{
	"api_key.update": {
		"description": {
			facets: []string{"type"},
			reason: "null clears the description: UpdateApiKey keeps a field only when the body leaves it out (types.SubmittedBody, " +
				"backend/internal/apikey/service.go UpdateApiKey at Arcane v3.2.1) and the web UI sends null, but Arcane's schema types it as a plain string",
		},
		"expiresAt": {
			facets: []string{"type"},
			reason: "null removes the expiry (UpdateApiKey keeps it only when the body leaves it out, seen live on v3.2.1, " +
				"and api-key-form-sheet.svelte sends null for no expiry): with Arcane's plain string type no call could make a key stop expiring",
		},
	},
	"federated_credential.update": {
		"description": {
			facets: []string{"type"},
			reason: "null clears the description: Update keeps a field only when the body leaves it out (types.SubmittedBody, " +
				"backend/internal/federated/service.go:229-242 at Arcane v3.2.1, seen live) and the web UI sends null, but Arcane's schema types it as a plain string",
		},
		"environmentId": {
			facets: []string{"type"},
			reason: "null removes the environment scope (Update keeps the field only when the body leaves it out, seen live on v3.2.1) " +
				"and federated-credential-form-sheet.svelte sends null for every environment, but Arcane's schema types it as a plain string",
		},
		"expiresAt": {
			facets: []string{"type"},
			reason: "null removes the expiry (Update keeps it only when the body leaves it out, seen live on v3.2.1, " +
				"and federated-credential-form-sheet.svelte sends null for no expiry): with Arcane's plain string type no call could make a rule stop expiring",
		},
	},
	"swarm_service.update": {
		"spec": {
			facets: []string{"$ref"},
			reason: "Arcane v3.3.0 types the body's spec as any (types.SwarmServiceUpdateRequest, #5228, so that durations decode " +
				"from Docker's nanoseconds) and decodes it as Docker's ServiceSpec in decodeServiceSpec (swarm/children/services/service.go:583 at Arcane v3.3.1): " +
				"the input override in internal/openapi/input_overrides.go serves the ServiceSpec component so a model sees the fields it may send",
		},
	},
	"backup.project_run": {
		"policy": {
			dropped: true,
			reason: "the policy snapshot a manager forwards to its agents: only an agent reads it (StartGlobal reads request.Policy only when " +
				"AgentEnabled, project/children/backup/children/policies/service.go:738 at Arcane v3.2.1), and arcane-mcp talks to a manager, " +
				"which runs the stored policy policyId names",
		},
	},
	"system.upgrade_job_start": {
		"environmentId": {
			dropped: true,
			reason: "Arcane v3.2.0 reads the job's environments from the path's {id}, comma-separated (upgrade Handler.StartUpgradeJob): " +
				"the hand schema takes them as the list environmentIds and joins it into the path, so one confirmation names every " +
				"environment it upgrades, and no environmentId can carry a list unseen (D59)",
		},
	},
	"stream.snapshot": {
		"limit": {
			facets: []string{"default", "format"},
			reason: "the hand schema (livestream.SSEInput, with its own window inputs seconds and maxEvents) declares a plain integer " +
				"and the handler sends limit only above 0. Arcane's documented default 0 would mislead: the activity stream producers " +
				"(backend/internal/activity/handler.go:250 at Arcane v3.0.1) turn 0 or less into 50 and cap any value at 100, so an omitted limit means 50",
		},
	},
	"oidc.role_mapping_update": {
		"environmentId": {
			facets: []string{"type"},
			reason: "null makes the mapping global: UpdateOidcRoleMapping keeps a field only when the body leaves it out (types.SubmittedBody, " +
				"backend/internal/oidc/handler.go:387-414 at Arcane v3.2.1) and the web UI sends null when its form clears the environment, " +
				"but Arcane's schema types it as a plain string, so no call could make a scoped mapping global",
		},
	},
	"user.create": userIgnoredFields,
	"user.update": userIgnoredFields,
}

// userIgnoredFields are the types.User fields Arcane v3.2.1's CreateUser and
// UpdateUser accept and drop: CreateUser builds the user from username,
// password, displayName, email, locale and timeFormat only
// (user/handler.go:101-108), UpdateUser keeps the stored FontSize and
// Preferences (:190-191). auth.profile_update sets them.
var userIgnoredFields = map[string]inputException{
	"preferences": {dropped: true, reason: "ignored by the user create and update handlers, which keep the stored preferences: each user sets them with auth.profile_update"},
	"fontSize":    {dropped: true, reason: "ignored by the user create and update handlers, which keep the stored font size: each user sets it with auth.profile_update"},
}

// transportHeaders are the Huma request headers openapi.Parse drops on
// purpose: they describe the HTTP client, not the call.
var transportHeaders = map[string]bool{
	"User-Agent": true, "Origin": true, "Host": true, "X-Forwarded-Host": true,
	"X-Forwarded-Proto": true, "X-Forwarded-For": true, "X-Real-Ip": true, "X-Real-IP": true,
}

// paramProperty is the input property a parameter becomes: query and path
// parameters keep their names, the environment {id} becomes environmentId
// (D7), headers and cookies are spelled in camelCase, headers without
// their "X-".
func paramProperty(p rawParam, path string) string {
	if p.In == openapi.InPath && p.Name == "id" && (path == "/agents/{id}" || strings.HasPrefix(path, "/agents/{id}/")) {
		return openapi.EnvironmentProperty
	}
	name := p.Name
	switch p.In {
	case openapi.InHeader:
		name = strings.TrimPrefix(name, "X-")
	case openapi.InCookie:
	default:
		return name
	}
	parts := strings.FieldsFunc(name, func(r rune) bool { return r == '-' || r == '_' })
	for i, part := range parts {
		lower := strings.ToLower(part)
		switch {
		case i == 0:
			parts[i] = lower
		case lower == "api":
			parts[i] = "Api"
		default:
			parts[i] = strings.ToUpper(lower[:1]) + lower[1:]
		}
	}
	return strings.Join(parts, "")
}

// expectedInput is one property an operation must put in the served
// input schema.
type expectedInput struct {
	name     string
	schema   map[string]any // Arcane's schema of the property
	required bool
	// file marks a multipart file part (an object of content and
	// contentBase64, or an array of them); raw the content of an
	// octet-stream or ZIP body. Neither is compared facet by facet.
	file, raw bool
	// nested lists the fields of a JSON body served whole under "body"
	// (D5), each compared inside it.
	nested map[string]any
}

// expectedInputs lists what op must put in the served input schema, with
// the by-design transformations applied: transport headers dropped, the
// environment {id} optional as environmentId on sub-resources (D7), a body
// whose fields collide with a parameter (or that is not an object of
// fields) served whole under "body" (D5), multipart files and octet-stream
// or ZIP bodies as content/contentBase64.
func (rs *rawSpec) expectedInputs(op *rawOp) []expectedInput {
	rs = rs.forWrite(op)
	var out []expectedInput
	params := map[string]bool{}
	for _, p := range op.Parameters {
		if p.In == openapi.InHeader && (transportHeaders[p.Name] || conditionalHeader[p.Name]) {
			continue
		}
		if constantParam(p) {
			continue
		}
		name := paramProperty(p, op.path)
		required := p.Required
		if name == openapi.EnvironmentProperty && strings.HasPrefix(op.path, "/agents/{id}/") {
			required = false
		}
		params[name] = true
		out = append(out, expectedInput{name: name, schema: p.Schema, required: required})
	}
	if op.RequestBody == nil {
		return out
	}
	content := op.RequestBody.Content
	keep := fullRecordOps[op.OperationID]
	switch {
	case hasKey(content, "application/json"):
		schema := content["application/json"].Schema
		return append(out, rs.jsonBodyInputs(mapOf(writeView(schema, keep)), rs.hasFields(schema), op.RequestBody.Required, params)...)
	case hasKey(content, "multipart/form-data"):
		form := rs.resolve(mapOf(writeView(content["multipart/form-data"].Schema, keep)))
		req := requiredOf(form)
		for name, ps := range mapOf(form["properties"]) {
			s := rs.resolve(mapOf(ps))
			file := isBinarySchema(s) || (hasType(s, "array") && isBinarySchema(rs.resolve(mapOf(s["items"]))))
			out = append(out, expectedInput{name: name, schema: s, required: slices.Contains(req, name), file: file})
		}
	case hasKey(content, "application/octet-stream"), hasKey(content, "application/zip"):
		out = append(out,
			expectedInput{name: openapi.FileContent, raw: true},
			expectedInput{name: openapi.FileContentBase64, raw: true})
	default:
		// No served property has this name, so a body type these checks do
		// not know fails them instead of going unchecked.
		types := slices.Sorted(maps.Keys(content))
		out = append(out, expectedInput{name: fmt.Sprintf("(request body of type %v, unknown to this test)", types)})
	}
	return out
}

func hasKey[V any](m map[string]V, k string) bool {
	_, ok := m[k]
	return ok
}

func isBinarySchema(s map[string]any) bool {
	return hasType(s, "string") && (s["format"] == "binary" || s["contentMediaType"] == "application/octet-stream")
}

// jsonBodyInputs lists the inputs of a JSON body: one per field, or the
// single "body" property when a field collides with a parameter or the
// body is not an object of fields.
func (rs *rawSpec) jsonBodyInputs(schema map[string]any, hasFields, required bool, params map[string]bool) []expectedInput {
	resolved := rs.resolve(schema)
	// Huma's "$schema" link is output decoration, never an input. A body
	// of that link alone (swarm_node.agents_reconcile) takes no input:
	// hasFields says whether the document's body has properties at all.
	props := maps.Clone(mapOf(resolved["properties"]))
	flatten := hasType(resolved, "object") && hasFields
	delete(props, "$schema")
	for name := range props {
		flatten = flatten && !params[name]
	}
	if !flatten {
		return []expectedInput{{name: "body", schema: schema, required: required, nested: props}}
	}
	req := requiredOf(resolved)
	out := make([]expectedInput, 0, len(props))
	for name, ps := range props {
		out = append(out, expectedInput{name: name, schema: mapOf(ps), required: required && slices.Contains(req, name)})
	}
	return out
}

// inputParityProblems reports what of op does not reach served, the
// action's served input schema, except what exceptions excuse; used
// collects the exceptions that applied.
func (rs *rawSpec) inputParityProblems(id string, op *rawOp, served map[string]any, exceptions map[string]inputException, used map[string]bool) []string {
	rs = rs.forWrite(op)
	props := mapOf(served["properties"])
	required := stringsOf(served["required"])
	var out []string
	for _, e := range rs.expectedInputs(op) {
		where := id + ": input " + e.name
		exc, excused := exceptions[e.name]
		if excused {
			used[id+"/"+e.name] = true
		}
		got, ok := props[e.name].(map[string]any)
		switch {
		case !ok && excused && exc.dropped:
			continue
		case !ok:
			out = append(out, where+": in Arcane's operation but not in the served schema")
			continue
		}
		if req := slices.Contains(required, e.name); req != e.required {
			out = append(out, fmt.Sprintf("%s: required is %v in Arcane's operation (as served by design) but %v in the served schema", where, e.required, req))
		}
		out = append(out, inputProblems(where, e, got, exc.facets)...)
		out = append(out, nestedProblems(where, e.nested, resolveRef(mapOf(served["$defs"]), "#/$defs/", got))...)
	}
	out = append(out, rs.defsProblems(id, served)...)
	sort.Strings(out)
	return out
}

// inputProblems compares one expected input with the served property got.
func inputProblems(where string, e expectedInput, got map[string]any, skip []string) []string {
	switch {
	case e.raw:
		if !hasType(got, "string") {
			return []string{where + ": the raw body is not served as a string"}
		}
	case e.file:
		obj := got
		if hasType(got, "array") {
			obj = mapOf(got["items"])
		}
		if fp := mapOf(obj["properties"]); fp[openapi.FileContent] == nil || fp[openapi.FileContentBase64] == nil {
			return []string{where + ": the file part is not served as content/contentBase64"}
		}
	default:
		return schemaProblems(where, e.schema, got, skip)
	}
	return nil
}

// nestedProblems compares the fields of a body served whole with body,
// the served "body" property resolved.
func nestedProblems(where string, nested, body map[string]any) []string {
	var out []string
	inner := mapOf(body["properties"])
	for _, name := range slices.Sorted(maps.Keys(nested)) {
		g, ok := inner[name].(map[string]any)
		if !ok {
			out = append(out, fmt.Sprintf("%s.%s: in Arcane's body but not in the served body", where, name))
			continue
		}
		out = append(out, schemaProblems(where+"."+name, mapOf(nested[name]), g, nil)...)
	}
	return out
}

// expectedOutputFields lists the top-level fields of op's 2xx JSON
// responses as toolutil.Unwrap shapes them: an envelope's data fields (an
// array under items, a scalar under value) plus its other members but
// success, which Unwrap drops, and any other body as it is.
func (rs *rawSpec) expectedOutputFields(op *rawOp) []string {
	set := map[string]bool{}
	for code, resp := range op.Responses {
		if !strings.HasPrefix(code, "2") {
			continue
		}
		for ct, media := range resp.Content {
			if strings.Contains(ct, "json") {
				rs.responseFields(media.Schema, set)
			}
		}
	}
	delete(set, "$schema")
	return slices.Sorted(maps.Keys(set))
}

// responseFields adds to set the fields Unwrap makes of a body of schema.
func (rs *rawSpec) responseFields(schema map[string]any, set map[string]bool) {
	props := mapOf(rs.resolve(schema)["properties"])
	if _, envelope := props["success"]; !envelope {
		rs.valueFields(schema, set)
		return
	}
	if data, ok := props["data"].(map[string]any); ok {
		rs.valueFields(data, set)
	}
	for name := range props {
		if name != "success" && name != "data" {
			set[name] = true
		}
	}
}

// valueFields adds to set the fields Unwrap makes of a value of schema:
// an object's own, items for an array, value for a scalar.
func (rs *rawSpec) valueFields(schema map[string]any, set map[string]bool) {
	s := rs.resolve(schema)
	switch {
	case hasType(s, "object") || s["properties"] != nil:
		for name, ps := range mapOf(s["properties"]) {
			// A writeOnly field (a secret the client sends) is never
			// returned, so the output schema leaves it out.
			if mapOf(ps)["writeOnly"] != true {
				set[name] = true
			}
		}
	case hasType(s, "array"):
		set["items"] = true
	case hasType(s, "string"), hasType(s, "integer"), hasType(s, "number"), hasType(s, "boolean"):
		set["value"] = true
	}
}

// outputParityProblems reports a top-level response field of op that the
// served output schema lacks (in its properties or in those of any of its
// anyOf branches).
func (rs *rawSpec) outputParityProblems(id string, op *rawOp, served map[string]any) []string {
	want := rs.expectedOutputFields(op)
	if len(want) == 0 {
		return nil
	}
	if served == nil {
		return []string{fmt.Sprintf("%s: Arcane's response has the fields %s but the action serves no output schema", id, strings.Join(want, ", "))}
	}
	have := map[string]any{}
	maps.Copy(have, mapOf(served["properties"]))
	if branches, ok := served["anyOf"].([]any); ok {
		for _, b := range branches {
			maps.Copy(have, mapOf(mapOf(b)["properties"]))
		}
	}
	var out []string
	for _, f := range want {
		if _, ok := have[f]; !ok {
			out = append(out, fmt.Sprintf("%s: output field %s is in Arcane's response but not in the output schema", id, f))
		}
	}
	return out
}

// outputExceptions are the actions whose served output schema does not
// follow the JSON response Arcane's document declares, on purpose, with the
// reason.
var outputExceptions = map[string]string{
	"upload.chunk_get": "Arcane's document declares the chunk as a base64 JSON string, but the handler answers the raw bytes as " +
		"application/octet-stream (upload/handler.go ReadChunk, ReadChunkOutput), which the server serves as a download (DownloadOutputSchema)",
}

// catalogFixture is the catalog and the raw document every check reads.
type catalogFixture struct {
	specs []toolutil.ActionSpec
	raw   *rawSpec
}

func loadCatalogFixture(t *testing.T) catalogFixture {
	t.Helper()
	specs, err := tools.AllSpecs()
	if err != nil {
		t.Fatalf("AllSpecs: %v", err)
	}
	return catalogFixture{specs: specs, raw: loadRawSpec(t, api.OpenAPI)}
}

// specByOperation returns a copy of the catalog action of an Arcane
// operationId, with a deep copy of its input schema, so a test may mutate
// it.
func (f catalogFixture) specByOperation(t *testing.T, opID string) toolutil.ActionSpec {
	t.Helper()
	for _, s := range f.specs {
		if s.OperationID == opID {
			s.InputSchema = deepCopyJSON(t, s.InputSchema)
			return s
		}
	}
	t.Fatalf("no action of operation %s in the catalog", opID)
	return toolutil.ActionSpec{}
}

// deepCopyJSON copies a decoded JSON object.
func deepCopyJSON(t *testing.T, m map[string]any) map[string]any {
	t.Helper()
	if m == nil {
		return nil
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	var out map[string]any
	if err = json.Unmarshal(data, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return out
}

// servedOutput is the output schema the individual surface declares for s
// when output schemas are on.
func servedOutput(s *toolutil.ActionSpec) map[string]any {
	schema, err := individual.OutputSchema(s, toolutil.Policy{})
	if err != nil {
		return nil
	}
	return schema
}

// catalogTables are the reasoned exception tables of the rules.
type catalogTables struct {
	input      map[string]map[string]inputException
	output     map[string]string
	shared     map[string]sharedAlias
	method     map[string]string
	idempotent map[string]string
}

// usedExceptions collects the exceptions a catalog run applied: input by
// "id/property", output and method by action ID.
type usedExceptions struct {
	input, output, method map[string]bool
}

func newUsedExceptions() usedExceptions {
	return usedExceptions{input: map[string]bool{}, output: map[string]bool{}, method: map[string]bool{}}
}

// theTables are the tables the catalog is held to.
var theTables = catalogTables{
	input: inputExceptions, output: outputExceptions, shared: sharedAliases,
	method: methodExceptions, idempotent: idempotentByMethod,
}

func TestCatalogQuality(t *testing.T) {
	f := loadCatalogFixture(t)
	used := newUsedExceptions()
	ann := annotationExceptions{method: theTables.method, idempotent: theTables.idempotent}
	perAction := []struct {
		name  string
		check func(*toolutil.ActionSpec) []string
	}{
		{"UsageAndRelated", usageProblems},
		{"InputSchemaShape", schemaShapeProblems},
		{"Annotations", func(s *toolutil.ActionSpec) []string { return annotationProblems(s, ann, used.method) }},
		{"InputParity", func(s *toolutil.ActionSpec) []string {
			op, ok := f.raw.ops[s.OperationID]
			if s.Operation == nil || !ok {
				return nil
			}
			return f.raw.inputParityProblems(s.ID, op, s.InputSchema, theTables.input[s.ID], used.input)
		}},
		{"OutputParity", func(s *toolutil.ActionSpec) []string {
			op, ok := f.raw.ops[s.OperationID]
			if s.Operation == nil || !ok {
				return nil
			}
			if _, excused := theTables.output[s.ID]; excused {
				used.output[s.ID] = true
				return nil
			}
			return f.raw.outputParityProblems(s.ID, op, servedOutput(s))
		}},
	}
	for _, rule := range perAction {
		t.Run(rule.name, func(t *testing.T) {
			for i := range f.specs {
				for _, p := range rule.check(&f.specs[i]) {
					t.Error(p)
				}
			}
		})
	}
	t.Run("Aliases", func(t *testing.T) {
		for _, p := range aliasProblems(f.specs, theTables.shared) {
			t.Error(p)
		}
	})
	t.Run("ExceptionsStillNeeded", func(t *testing.T) {
		for _, p := range exceptionProblems(theTables, used) {
			t.Error(p)
		}
	})
}

// exceptionProblems reports an exception without a reason, and an input,
// output or method exception the catalog run did not use, which would
// hide a future regression.
func exceptionProblems(tb catalogTables, used usedExceptions) []string {
	var out []string
	for _, id := range slices.Sorted(maps.Keys(tb.input)) {
		for _, prop := range slices.Sorted(maps.Keys(tb.input[id])) {
			if tb.input[id][prop].reason == "" {
				out = append(out, fmt.Sprintf("inputExceptions[%s][%s] has no reason", id, prop))
			}
			if !used.input[id+"/"+prop] {
				out = append(out, fmt.Sprintf("inputExceptions[%s][%s] excuses nothing: remove it", id, prop))
			}
		}
	}
	out = append(out, reasonedTableProblems("outputExceptions", tb.output, used.output, true)...)
	out = append(out, reasonedTableProblems("methodExceptions", tb.method, used.method, true)...)
	out = append(out, reasonedTableProblems("idempotentByMethod", tb.idempotent, nil, false)...)
	for _, a := range slices.Sorted(maps.Keys(tb.shared)) {
		if tb.shared[a].reason == "" {
			out = append(out, fmt.Sprintf("sharedAliases[%q] has no reason", a))
		}
	}
	return out
}

// reasonedTableProblems reports an entry of the table name without a
// reason and, with checkUse, one the run did not use.
func reasonedTableProblems(name string, table map[string]string, used map[string]bool, checkUse bool) []string {
	var out []string
	for _, id := range slices.Sorted(maps.Keys(table)) {
		if table[id] == "" {
			out = append(out, fmt.Sprintf("%s[%s] has no reason", name, id))
		}
		if checkUse && !used[id] {
			out = append(out, fmt.Sprintf("%s[%s] excuses nothing: remove it", name, id))
		}
	}
	return out
}

// The negative tests below prove each rule fires: a mutated copy of a real
// action, or a synthetic one, must produce the message that names the
// problem, and the unmutated action none.

// expectProblems fails unless problems holds one message containing each
// of want, and nothing when want is empty.
func expectProblems(t *testing.T, problems []string, want ...string) {
	t.Helper()
	if len(want) == 0 && len(problems) > 0 {
		t.Fatalf("unexpected problems: %q", problems)
	}
	for _, w := range want {
		if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, w) }) {
			t.Errorf("no problem mentions %q, got %q", w, problems)
		}
	}
}

func TestUsageProblems_MissingHelp_Fires(t *testing.T) {
	f := loadCatalogFixture(t)
	tests := []struct {
		name   string
		mutate func(*toolutil.ActionSpec)
		want   []string
	}{
		{"unchanged", func(*toolutil.ActionSpec) {}, nil},
		{"empty usage", func(s *toolutil.ActionSpec) { s.Usage = "" }, []string{"api_key.list: Usage has 0 characters"}},
		{"blank usage", func(s *toolutil.ActionSpec) { s.Usage = strings.Repeat(" ", minUsageLen) }, []string{"Usage has 0 characters"}},
		{"short usage", func(s *toolutil.ActionSpec) { s.Usage = "Lists the API keys." }, []string{"Usage has 19 characters, fewer than 100"}},
		{"usage at the floor", func(s *toolutil.ActionSpec) { s.Usage = strings.Repeat("x", minUsageLen) }, nil},
		{"no related actions", func(s *toolutil.ActionSpec) { s.RelatedActions = nil }, []string{"api_key.list: RelatedActions is empty"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := f.specByOperation(t, "list-api-keys")
			tt.mutate(&s)
			expectProblems(t, usageProblems(&s), tt.want...)
		})
	}
}

func TestSchemaShapeProblems_OpenOrNonObjectRoot_Fires(t *testing.T) {
	f := loadCatalogFixture(t)
	tests := []struct {
		name   string
		mutate func(map[string]any)
		want   []string
	}{
		{"unchanged", func(map[string]any) {}, nil},
		{"array root", func(m map[string]any) { m["type"] = "array" }, []string{`root input schema has type array, want "object"`}},
		{"no type", func(m map[string]any) { delete(m, "type") }, []string{"root input schema has type <nil>"}},
		{"additionalProperties absent", func(m map[string]any) { delete(m, "additionalProperties") }, []string{"additionalProperties <nil>, want false"}},
		{"additionalProperties true", func(m map[string]any) { m["additionalProperties"] = true }, []string{"additionalProperties true, want false"}},
		{"additionalProperties a schema", func(m map[string]any) { m["additionalProperties"] = map[string]any{} }, []string{"additionalProperties map[], want false"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := f.specByOperation(t, "list-api-keys")
			tt.mutate(s.InputSchema)
			expectProblems(t, schemaShapeProblems(&s), tt.want...)
		})
	}
}

func TestAnnotationProblems_Inconsistent_Fires(t *testing.T) {
	f := loadCatalogFixture(t)
	idem := func(id string) annotationExceptions {
		return annotationExceptions{idempotent: map[string]string{id: "test"}}
	}
	method := func(id string) annotationExceptions {
		return annotationExceptions{method: map[string]string{id: "test"}}
	}
	tests := []struct {
		name     string
		opID     string
		mutate   func(*toolutil.ActionSpec)
		ex       annotationExceptions
		want     []string
		wantUsed bool
	}{
		{"read unchanged", "list-api-keys", func(*toolutil.ActionSpec) {}, annotationExceptions{}, nil, false},
		{"delete unchanged", "delete-api-key", func(*toolutil.ActionSpec) {}, annotationExceptions{}, nil, false},
		{"create unchanged", "create-api-key", func(*toolutil.ActionSpec) {}, annotationExceptions{}, nil, false},
		{
			"readOnly and destructive", "list-api-keys",
			func(s *toolutil.ActionSpec) { s.Destructive = true },
			annotationExceptions{},
			[]string{"api_key.list: annotations are readOnly and destructive at once"},
			false,
		},
		{
			"GET that changes state", "get-api-key",
			func(s *toolutil.ActionSpec) { s.Mutating = true },
			annotationExceptions{},
			[]string{"api_key.get: GET with readOnlyHint false, want true"},
			false,
		},
		{
			"HEAD that changes state", "get-api-key",
			func(s *toolutil.ActionSpec) { s.Method, s.Mutating = http.MethodHead, true },
			annotationExceptions{},
			[]string{"api_key.get: HEAD with readOnlyHint false, want true"},
			false,
		},
		{
			"POST that reads", "create-api-key",
			func(s *toolutil.ActionSpec) { s.Mutating = false },
			annotationExceptions{},
			[]string{"api_key.create: POST with readOnlyHint true, want false", `the name ends with the mutating verb "create"`},
			false,
		},
		{
			"POST that reads, listed", "generate-compose",
			func(*toolutil.ActionSpec) {}, method("container.generate_compose"), nil, true,
		},
		{
			"POST that reads, not listed", "generate-compose",
			func(*toolutil.ActionSpec) {},
			annotationExceptions{},
			[]string{"container.generate_compose: POST with readOnlyHint true, want false", "methodExceptions"},
			false,
		},
		{
			"read verb not readOnly, listed by method", "list-api-keys",
			func(s *toolutil.ActionSpec) { s.Mutating = true }, method("api_key.list"),
			[]string{`api_key.list: the name starts with the read verb "list" but the action is not readOnly`},
			true,
		},
		{
			"mutating verb readOnly, listed by method", "delete-api-key",
			func(s *toolutil.ActionSpec) { s.Mutating, s.Destructive = false, false }, method("api_key.delete"),
			[]string{`api_key.delete: the name ends with the mutating verb "delete" but the action is readOnly`},
			true,
		},
		{
			"mutating verb at the end of a longer name", "swarm-join-tokens-action",
			func(s *toolutil.ActionSpec) { s.Mutating, s.Destructive = false, false }, method("swarm.join_tokens_rotate"),
			[]string{`the name ends with the mutating verb "rotate"`},
			true,
		},
		{
			"POST marked idempotent", "create-api-key",
			func(s *toolutil.ActionSpec) { s.Idempotent = true },
			annotationExceptions{},
			[]string{"api_key.create: mutating POST with idempotentHint true, want false", "idempotentByMethod"},
			false,
		},
		{
			"DELETE not idempotent", "delete-api-key",
			func(s *toolutil.ActionSpec) { s.Idempotent = false },
			annotationExceptions{},
			[]string{"api_key.delete: mutating DELETE with idempotentHint false, want true"},
			false,
		},
		{
			"idempotency departure listed", "create-api-key",
			func(s *toolutil.ActionSpec) { s.Idempotent = true }, idem("api_key.create"), nil, false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := f.specByOperation(t, tt.opID)
			tt.mutate(&s)
			used := map[string]bool{}
			expectProblems(t, annotationProblems(&s, tt.ex, used), tt.want...)
			if used[s.ID] != tt.wantUsed {
				t.Errorf("method exception used = %v, want %v", used[s.ID], tt.wantUsed)
			}
		})
	}
}

func TestAliasProblems_Collisions_Fire(t *testing.T) {
	spec := func(id string, aliases ...string) toolutil.ActionSpec {
		return toolutil.ActionSpec{ID: id, Aliases: aliases}
	}
	pair := map[string]sharedAlias{"twin": {ids: []string{"a.x", "b.y"}, reason: "test"}}
	tests := []struct {
		name   string
		specs  []toolutil.ActionSpec
		shared map[string]sharedAlias
		want   []string
	}{
		{"distinct", []toolutil.ActionSpec{spec("a.x", "one"), spec("b.y", "two")}, nil, nil},
		{"alias is another ID", []toolutil.ActionSpec{spec("a.x", "B.Y "), spec("b.y")}, nil, []string{`a.x: alias "B.Y " is an action ID`}},
		{"alias is its own ID", []toolutil.ActionSpec{spec("a.x", "a.x")}, nil, []string{`a.x: alias "a.x" is an action ID`}},
		{"alias twice in one action", []toolutil.ActionSpec{spec("a.x", "one", "One")}, nil, []string{`a.x: alias "One" is listed twice`}},
		{"shared, not declared", []toolutil.ActionSpec{spec("a.x", "twin"), spec("b.y", " Twin")}, nil, []string{`alias "twin" is shared by a.x, b.y`}},
		{"shared and declared", []toolutil.ActionSpec{spec("b.y", "twin"), spec("a.x", "twin")}, pair, nil},
		{
			"declared, a third carrier",
			[]toolutil.ActionSpec{spec("a.x", "twin"), spec("b.y", "twin"), spec("c.z", "twin")},
			pair,
			[]string{`alias "twin" is carried by a.x, b.y, c.z, but sharedAliases lists a.x, b.y`},
		},
		{
			"declared, one carrier left",
			[]toolutil.ActionSpec{spec("a.x", "twin"), spec("b.y")},
			pair,
			[]string{`alias "twin" is carried by a.x, but sharedAliases lists a.x, b.y`},
		},
		{"declared, no carrier", []toolutil.ActionSpec{spec("a.x"), spec("b.y")}, pair, []string{`sharedAliases lists "twin", which no action carries`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expectProblems(t, aliasProblems(tt.specs, tt.shared), tt.want...)
		})
	}
}

// inputParity runs the input parity check on s with exceptions.
func (f catalogFixture) inputParity(t *testing.T, s *toolutil.ActionSpec, exceptions map[string]inputException) []string {
	t.Helper()
	op, ok := f.raw.ops[s.OperationID]
	if !ok {
		t.Fatalf("no raw operation %s", s.OperationID)
	}
	return f.raw.inputParityProblems(s.ID, op, s.InputSchema, exceptions, map[string]bool{})
}

func prop(m map[string]any, name string) map[string]any {
	return mapOf(mapOf(m["properties"])[name])
}

func TestInputParityProblems_FieldLost_Fires(t *testing.T) {
	f := loadCatalogFixture(t)
	setRequired := func(names ...string) func(map[string]any) {
		return func(m map[string]any) {
			req := make([]any, 0, len(names))
			for _, n := range names {
				req = append(req, n)
			}
			m["required"] = req
		}
	}
	tests := []struct {
		name   string
		opID   string
		mutate func(map[string]any)
		want   []string
	}{
		{"query unchanged", "list-api-keys", func(map[string]any) {}, nil},
		{"query dropped", "list-api-keys", func(m map[string]any) { delete(mapOf(m["properties"]), "order") }, []string{"api_key.list: input order: in Arcane's operation but not in the served schema"}},
		{"default changed", "list-api-keys", func(m map[string]any) { prop(m, "order")["default"] = "desc" }, []string{"input order: default is asc in Arcane's operation but desc in the served schema"}},
		{"format dropped", "list-api-keys", func(m map[string]any) { delete(prop(m, "start"), "format") }, []string{"input start: format is int64 in Arcane's operation but <nil>"}},
		{"type changed", "list-api-keys", func(m map[string]any) { prop(m, "start")["type"] = "string" }, []string{"input start: type is integer in Arcane's operation but string"}},
		{"reference added", "list-api-keys", func(m map[string]any) { prop(m, "start")["$ref"] = "#/$defs/Other" }, []string{`input start: refers to "" in Arcane's operation but "Other"`}},
		{"path unchanged", "podman-pod-action", func(map[string]any) {}, nil},
		{"enum narrowed", "podman-pod-action", func(m map[string]any) { prop(m, "action")["enum"] = []any{"start"} }, []string{"input action: enum is [start stop restart pause unpause kill] in Arcane's operation but [start]"}},
		{"required path made optional", "podman-pod-action", setRequired("action"), []string{"input podId: required is true in Arcane's operation (as served by design) but false"}},
		{"environment made required", "podman-pod-action", setRequired("action", "podId", "environmentId"), []string{"input environmentId: required is false"}},
		{"array items unchanged", "get-podman-pod-stats", func(map[string]any) {}, nil},
		{"array items changed", "get-podman-pod-stats", func(m map[string]any) { prop(m, "names")["items"] = map[string]any{"type": "integer"} }, []string{"input names.items: type is string in Arcane's operation but integer"}},
		{"header unchanged", "job-action", func(map[string]any) {}, nil},
		{"header dropped", "job-action", func(m map[string]any) { delete(mapOf(m["properties"]), "idempotencyKey") }, []string{"job.run: input idempotencyKey: in Arcane's operation but not"}},
		{"nested body unchanged", "prune-images", func(map[string]any) {}, nil},
		{"nested body field dropped", "prune-images", func(m map[string]any) {
			body := resolveRef(mapOf(m["$defs"]), "#/$defs/", prop(m, "body"))
			for name := range mapOf(body["properties"]) {
				delete(mapOf(body["properties"]), name)
				return
			}
		}, []string{"image.prune: input body.", "in Arcane's body but not in the served body"}},
		{"nested body dropped", "prune-images", func(m map[string]any) { delete(mapOf(m["properties"]), "body") }, []string{"image.prune: input body: in Arcane's operation but not"}},
		{"multipart unchanged", "upload-my-avatar", func(map[string]any) {}, nil},
		{"multipart file as plain string", "upload-my-avatar", func(m map[string]any) {
			for name, p := range mapOf(m["properties"]) {
				if mapOf(p)["type"] == "object" {
					mapOf(m["properties"])[name] = map[string]any{"type": "string"}
				}
			}
		}, []string{"the file part is not served as content/contentBase64"}},
		{"octet-stream unchanged", "upload-chunk", func(map[string]any) {}, nil},
		{"octet-stream content not a string", "upload-chunk", func(m map[string]any) { prop(m, openapi.FileContent)["type"] = "object" }, []string{"input content: the raw body is not served as a string"}},
		{"octet-stream base64 dropped", "upload-chunk", func(m map[string]any) { delete(mapOf(m["properties"]), openapi.FileContentBase64) }, []string{"input contentBase64: in Arcane's operation but not"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := f.specByOperation(t, tt.opID)
			tt.mutate(s.InputSchema)
			expectProblems(t, f.inputParity(t, &s, nil), tt.want...)
		})
	}
}

// def returns the served $defs entry name of m.
func def(m map[string]any, name string) map[string]any {
	return mapOf(mapOf(m["$defs"])[name])
}

func TestInputParityProblems_DeepLoss_Fires(t *testing.T) {
	f := loadCatalogFixture(t)
	const grant = "ApiKeyPermissionGrant"
	tests := []struct {
		name   string
		opID   string
		mutate func(map[string]any)
		want   []string
	}{
		{"maxLength dropped", "create-api-key", func(m map[string]any) { delete(prop(m, "name"), "maxLength") }, []string{"api_key.create: input name: maxLength is 255 in Arcane's operation but <nil>"}},
		{"minItems changed", "create-api-key", func(m map[string]any) { prop(m, "permissions")["minItems"] = 2 }, []string{"input permissions: minItems is <nil> in Arcane's operation but 2"}},
		{"minimum dropped", "list-job-runs", func(m map[string]any) { delete(prop(m, "page"), "minimum") }, []string{"job.list_runs: input page: minimum is 1"}},
		{"maximum raised", "list-job-runs", func(m map[string]any) { prop(m, "limit")["maximum"] = 1000 }, []string{"input limit: maximum is 100 in Arcane's operation but 1000"}},
		{"pattern added", "list-job-runs", func(m map[string]any) { prop(m, "limit")["pattern"] = "x" }, []string{"input limit: pattern is <nil> in Arcane's operation but x"}},
		{"defs unchanged", "create-api-key", func(map[string]any) {}, nil},
		{
			"field inside a def dropped", "create-api-key", func(m map[string]any) { delete(mapOf(def(m, grant)["properties"]), "environmentId") },
			[]string{"api_key.create: $defs.ApiKeyPermissionGrant.environmentId: in Arcane's operation but not in the served schema"},
		},
		{
			"required inside a def dropped", "create-api-key", func(m map[string]any) { def(m, grant)["required"] = []any{} },
			[]string{"$defs.ApiKeyPermissionGrant: required is [permission] in Arcane's operation but []"},
		},
		{
			"facet inside a def dropped", "create-api-key", func(m map[string]any) { delete(prop(def(m, grant), "permission"), "minLength") },
			[]string{"$defs.ApiKeyPermissionGrant.permission: minLength is 1 in Arcane's operation but <nil>"},
		},
		{
			"def missing", "create-api-key", func(m map[string]any) { delete(mapOf(m["$defs"]), grant) },
			[]string{"api_key.create: the served schema refers to $defs.ApiKeyPermissionGrant, which it does not carry"},
		},
		{
			"def without a component", "create-api-key", func(m map[string]any) { mapOf(m["$defs"])["Bogus"] = map[string]any{} },
			[]string{"api_key.create: $defs.Bogus is served but Arcane's document has no such component"},
		},
		{"def unchanged at depth", "prune-images", func(map[string]any) {}, nil},
		{"items of additionalProperties inside a def changed", "prune-images", func(m map[string]any) {
			mapOf(mapOf(prop(def(m, "PruneImagesInputBody"), "filters")["additionalProperties"])["items"])["type"] = "integer"
		}, []string{"image.prune: $defs.PruneImagesInputBody.filters.additionalProperties.items: type is string in Arcane's operation but integer"}},
		{
			"closed def opened", "prune-images", func(m map[string]any) { def(m, "PruneImagesInputBody")["additionalProperties"] = true },
			[]string{"$defs.PruneImagesInputBody: additionalProperties is false in Arcane's operation but true"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := f.specByOperation(t, tt.opID)
			tt.mutate(s.InputSchema)
			expectProblems(t, f.inputParity(t, &s, nil), tt.want...)
		})
	}
}

func TestSchemaProblems_EveryKeywordAndDepth(t *testing.T) {
	obj := func(kv ...any) map[string]any {
		m := map[string]any{}
		for i := 0; i < len(kv); i += 2 {
			m[fmt.Sprint(kv[i])] = kv[i+1]
		}
		return m
	}
	want := obj(
		"type", "object", "readOnly", true, "nullable", true, "required", []any{"a", "$schema"},
		"properties", obj("$schema", obj("type", "string"), "a", obj("type", "string", "pattern", "^x")),
		"anyOf", []any{obj("type", "string", "uniqueItems", true)},
	)
	tests := []struct {
		name   string
		mutate func(map[string]any)
		skip   []string
		want   []string
	}{
		{"same, $schema left out", func(m map[string]any) {
			delete(mapOf(m["properties"]), "$schema")
			m["required"] = []any{"a"}
		}, nil, nil},
		{"readOnly dropped", func(m map[string]any) { delete(m, "readOnly") }, nil, []string{"w: readOnly is true in Arcane's operation but <nil>"}},
		{"readOnly dropped, skipped", func(m map[string]any) { delete(m, "readOnly") }, []string{"readOnly"}, nil},
		{"nullable dropped", func(m map[string]any) { delete(m, "nullable") }, nil, []string{"w: nullable is true"}},
		{"nested pattern changed", func(m map[string]any) { mapOf(mapOf(m["properties"])["a"])["pattern"] = "^y" }, nil, []string{"w.a: pattern is ^x in Arcane's operation but ^y"}},
		{"required differs", func(m map[string]any) { m["required"] = []any{} }, nil, []string{"w: required is [a] in Arcane's operation but []"}},
		{"combinator branch changed", func(m map[string]any) { branches, _ := m["anyOf"].([]any); mapOf(branches[0])["uniqueItems"] = false }, nil, []string{"w.anyOf[0]: uniqueItems is true"}},
		{"combinator branch dropped", func(m map[string]any) { m["anyOf"] = []any{} }, nil, []string{"w: anyOf has 1 subschemas in Arcane's operation but 0"}},
		{"combinator added", func(m map[string]any) { m["oneOf"] = []any{obj()} }, nil, []string{"w: oneOf has 0 subschemas in Arcane's operation but 1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := deepCopyJSON(t, want)
			delete(mapOf(got["properties"]), "$schema")
			got["required"] = []any{"a"}
			tt.mutate(got)
			expectProblems(t, schemaProblems("w", want, got, tt.skip), tt.want...)
		})
	}
}

func TestInputParityProblems_StreamSnapshotNeedsItsExceptions(t *testing.T) {
	f := loadCatalogFixture(t)
	s := f.specByOperation(t, "streamClient")
	expectProblems(t, f.inputParity(t, &s, nil),
		"stream.snapshot: input limit: default is 0",
		"stream.snapshot: input limit: format is int64")
	used := map[string]bool{}
	op := f.raw.ops[s.OperationID]
	expectProblems(t, f.raw.inputParityProblems(s.ID, op, s.InputSchema, inputExceptions[s.ID], used))
	if !used["stream.snapshot/limit"] {
		t.Errorf("exceptions used = %v, want limit", used)
	}
	// An exception excuses only what it names: a limit of another type
	// still fails.
	prop(s.InputSchema, "limit")["type"] = "string"
	expectProblems(t, f.raw.inputParityProblems(s.ID, op, s.InputSchema, inputExceptions[s.ID], used), "input limit: type is integer")
}

// syntheticDoc is a small OpenAPI document of one path for the
// derivation of expected inputs and outputs.
const syntheticDoc = `{
 "components": {"schemas": {
  "Thing": {"type": "object", "properties": {"$schema": {"type": "string"}, "name": {"type": "string"}, "size": {"type": "integer"},
   "id": {"type": "string", "readOnly": true}, "environmentName": {"type": "string", "readOnly": true, "description": "Display name of the environment the row came from"}}, "required": ["name", "id"]},
  "Env": {"type": "object", "properties": {"success": {"type": "boolean"}, "data": {"$ref": "#/components/schemas/Thing"}, "pagination": {"type": "object"}}},
  "EnvList": {"type": "object", "properties": {"success": {"type": "boolean"}, "data": {"type": "array", "items": {"type": "string"}}}},
  "EnvCount": {"type": "object", "properties": {"success": {"type": "boolean"}, "data": {"type": "integer"}, "message": {"type": "string"}}},
  "EnvOpen": {"type": "object", "properties": {"success": {"type": "boolean"}, "data": {}}}
 }},
 "paths": {
  "/agents/{id}/things/{name}": {
   "parameters": [],
   "post": {
    "operationId": "post-thing",
    "parameters": [
     {"name": "id", "in": "path", "required": true, "schema": {"type": "string"}},
     {"name": "name", "in": "path", "required": true, "schema": {"type": "string"}},
     {"name": "X-Step-Up-Token", "in": "header", "schema": {"type": "string"}},
     {"name": "X-Forwarded-Host", "in": "header", "schema": {"type": "string"}},
     {"name": "x_session_api_key", "in": "cookie", "schema": {"type": "string"}},
     {"name": "action", "in": "query", "required": true, "schema": {"type": "string", "enum": ["test"]}},
     {"name": "mode", "in": "query", "required": true, "schema": {"type": "string", "enum": ["a", "b"]}},
     {"name": "If-None-Match", "in": "header", "schema": {"type": "string"}}
    ],
    "requestBody": {"required": true, "content": {"application/json": {"schema": {"$ref": "#/components/schemas/Thing"}}}},
    "responses": {
     "200": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/Env"}}}},
     "202": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/EnvCount"}}}},
     "404": {"content": {"application/json": {"schema": {"type": "object", "properties": {"detail": {"type": "string"}}}}}}
    }
   },
   "put": {
    "operationId": "put-things",
    "requestBody": {"content": {"application/json": {"schema": {"type": "array", "items": {"type": "string"}}}}},
    "responses": {
     "200": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/EnvList"}}, "text/plain": {"schema": {"type": "object", "properties": {"ignored": {}}}}}},
     "204": {}
    }
   }
  },
  "/agents/{id}": {
   "delete": {
    "operationId": "delete-env",
    "parameters": [{"name": "id", "in": "path", "required": true, "schema": {"type": "string"}}],
    "requestBody": {"content": {"application/json": {"schema": {"type": "object", "properties": {"force": {"type": "boolean"}}, "required": ["force"]}}}},
    "responses": {"200": {"content": {"application/json": {"schema": {"type": "boolean"}}}}}
   },
   "patch": {
    "operationId": "patch-env",
    "requestBody": {"content": {"multipart/form-data": {"schema": {"type": "object", "required": ["files"], "properties": {
     "files": {"type": "array", "items": {"type": "string", "format": "binary"}},
     "note": {"type": "string"}
    }}}}},
    "responses": {"200": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/EnvOpen"}}}}}
   }
  },
  "/bytes": {
   "put": {"operationId": "put-bytes", "requestBody": {"required": true, "content": {"application/octet-stream": {}}}},
   "post": {"operationId": "post-zip", "requestBody": {"required": true, "content": {"application/zip": {}}}},
   "patch": {"operationId": "patch-text", "requestBody": {"content": {"text/plain": {}, "application/xml": {}}}}
  }
 }
}`

func TestExpectedInputs_ByDesignTransformations(t *testing.T) {
	rs := loadRawSpec(t, []byte(syntheticDoc))
	type in struct {
		required, file, raw bool
		nested              int
	}
	tests := []struct {
		opID string
		want map[string]in
	}{
		{"post-thing", map[string]in{
			// The environment {id} of a sub-resource is an optional
			// environmentId (D7), X-Forwarded-Host and If-None-Match are
			// dropped, the one-value action is a constant and the
			// two-value mode an input, the header and the cookie are in
			// camelCase. The body's "name" collides with the path
			// parameter, so the body is served whole under "body" (D5),
			// with its two writable fields inside (id is readOnly,
			// environmentName row decoration).
			"environmentId": {}, "name": {required: true}, "stepUpToken": {}, "xSessionApiKey": {}, "mode": {required: true},
			"body": {required: true, nested: 2},
		}},
		{"put-things", map[string]in{"body": {}}},
		// The environment's own route keeps {id} required; an optional
		// body is flattened and none of its fields is required.
		{"delete-env", map[string]in{"environmentId": {required: true}, "force": {}}},
		{"patch-env", map[string]in{"files": {required: true, file: true}, "note": {}}},
		// Raw bytes as either of two strings, whatever their type.
		{"put-bytes", map[string]in{"content": {raw: true}, "contentBase64": {raw: true}}},
		{"post-zip", map[string]in{"content": {raw: true}, "contentBase64": {raw: true}}},
		// An unknown type is an input no schema has, so it fails.
		{"patch-text", map[string]in{"(request body of type [application/xml text/plain], unknown to this test)": {}}},
	}
	for _, tt := range tests {
		t.Run(tt.opID, func(t *testing.T) {
			got := map[string]in{}
			for _, e := range rs.expectedInputs(rs.ops[tt.opID]) {
				got[e.name] = in{required: e.required, file: e.file, raw: e.raw, nested: len(e.nested)}
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("expected inputs = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestExpectedOutputFields_AsUnwrapShapesThem(t *testing.T) {
	rs := loadRawSpec(t, []byte(syntheticDoc))
	tests := []struct {
		opID string
		want []string
	}{
		// Envelope: data's fields beside pagination and the other members,
		// success dropped, the scalar of the 202 under value, and the 404
		// ignored. readOnly fields and the row decoration are output
		// fields even though no request takes them.
		{"post-thing", []string{"environmentName", "id", "message", "name", "pagination", "size", "value"}},
		// An array under items, the non-JSON media ignored.
		{"put-things", []string{"items"}},
		// A bare scalar under value.
		{"delete-env", []string{"value"}},
		// Data of unknown shape: nothing to require.
		{"patch-env", nil},
	}
	for _, tt := range tests {
		t.Run(tt.opID, func(t *testing.T) {
			if got := rs.expectedOutputFields(rs.ops[tt.opID]); !slices.Equal(got, tt.want) {
				t.Errorf("fields = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestOutputParityProblems_FieldLost_Fires(t *testing.T) {
	f := loadCatalogFixture(t)
	tests := []struct {
		name   string
		opID   string
		mutate func(map[string]any) map[string]any
		want   []string
	}{
		{"unchanged", "list-api-keys", func(m map[string]any) map[string]any { return m }, nil},
		{"pagination dropped", "list-api-keys", func(m map[string]any) map[string]any {
			delete(mapOf(m["properties"]), "pagination")
			return m
		}, []string{"api_key.list: output field pagination is in Arcane's response but not in the output schema"}},
		{"no output schema", "list-api-keys", func(map[string]any) map[string]any { return nil }, []string{"api_key.list: Arcane's response has the fields ", "items, pagination but the action serves no output schema"}},
		{"two responses unchanged", "update-container", func(m map[string]any) map[string]any { return m }, nil},
		{"one response's fields dropped", "update-container", func(m map[string]any) map[string]any {
			branches, _ := m["anyOf"].([]any)
			for _, b := range branches {
				delete(mapOf(b), "properties")
			}
			return m
		}, []string{"updater.container_update: output field batchId is in Arcane's response but not"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := f.specByOperation(t, tt.opID)
			served := tt.mutate(servedOutput(&s))
			expectProblems(t, f.raw.outputParityProblems(s.ID, f.raw.ops[s.OperationID], served), tt.want...)
		})
	}
}

func TestExceptionProblems_StaleOrUnreasoned_Fires(t *testing.T) {
	full := func() catalogTables {
		return catalogTables{
			input:      map[string]map[string]inputException{"a.x": {"p": {reason: "r"}}},
			output:     map[string]string{"b.y": "r"},
			shared:     map[string]sharedAlias{"w": {reason: "r"}},
			method:     map[string]string{"c.z": "r"},
			idempotent: map[string]string{"d.w": "r"},
		}
	}
	allUsed := func() usedExceptions {
		return usedExceptions{
			input: map[string]bool{"a.x/p": true}, output: map[string]bool{"b.y": true}, method: map[string]bool{"c.z": true},
		}
	}
	tests := []struct {
		name   string
		mutate func(*catalogTables, *usedExceptions)
		want   []string
	}{
		{"all used and reasoned", func(*catalogTables, *usedExceptions) {}, nil},
		{"input unreasoned", func(tb *catalogTables, _ *usedExceptions) { tb.input["a.x"]["p"] = inputException{} }, []string{"inputExceptions[a.x][p] has no reason"}},
		{"input unused", func(_ *catalogTables, u *usedExceptions) { u.input = nil }, []string{"inputExceptions[a.x][p] excuses nothing"}},
		{"output unused", func(_ *catalogTables, u *usedExceptions) { u.output = nil }, []string{"outputExceptions[b.y] excuses nothing"}},
		{"output unreasoned", func(tb *catalogTables, _ *usedExceptions) { tb.output["b.y"] = "" }, []string{"outputExceptions[b.y] has no reason"}},
		{"method unused", func(_ *catalogTables, u *usedExceptions) { u.method = map[string]bool{} }, []string{"methodExceptions[c.z] excuses nothing"}},
		{"method unreasoned", func(tb *catalogTables, _ *usedExceptions) { tb.method["c.z"] = "" }, []string{"methodExceptions[c.z] has no reason"}},
		{"alias unreasoned", func(tb *catalogTables, _ *usedExceptions) { tb.shared["w"] = sharedAlias{} }, []string{`sharedAliases["w"] has no reason`}},
		{"idempotency unreasoned", func(tb *catalogTables, _ *usedExceptions) { tb.idempotent["d.w"] = "" }, []string{"idempotentByMethod[d.w] has no reason"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tb, used := full(), allUsed()
			tt.mutate(&tb, &used)
			got := exceptionProblems(tb, used)
			expectProblems(t, got, tt.want...)
			if len(got) != len(tt.want) {
				t.Errorf("problems = %q, want %d", got, len(tt.want))
			}
		})
	}
}
