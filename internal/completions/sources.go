// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package completions

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/prompts"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Context arguments a lookup takes from the request (the values the user
// already chose for the same prompt or template).
const (
	argEnvironmentID = "environmentId"
	argProjectID     = "projectId"
)

// item is one value a list offers.
type item struct {
	// value is what is inserted (a name, or an ID where the action needs
	// one).
	value string
	// id, when set, is matched by prefix and inserted instead of value when
	// only it matches (a container ID typed where its name is offered).
	id string
	// labels are matched too (an environment's or project's name, an
	// image's tags), but value is what is inserted.
	labels []string
	// last ranks the item after the others of its match rank (anonymous
	// volumes, whose names are 64 hex digits nobody types).
	last bool
}

// source is a catalog read action that lists the values of an argument.
type source struct {
	spec *toolutil.ActionSpec
	// fixed are arguments every call passes.
	fixed map[string]any
	// context lists the request's context arguments passed to the action
	// when given; requires those without which nothing is asked.
	context  []string
	requires []string
	items    func(data map[string]any) []item
}

// sourceDef declares a source by action ID.
type sourceDef struct {
	action   string
	fixed    map[string]any
	context  []string
	requires []string
	items    func(data map[string]any) []item
}

// allPages asks Arcane for every item of a list (limit=-1, as the list
// resources do): the matching is done here, on the whole list, so one
// cached call serves every keystroke.
var allPages = map[string]any{"limit": -1}

// inEnvironment is the context of a lookup scoped to an environment.
var inEnvironment = []string{argEnvironmentID}

// sources maps an argument name (a prompt argument or template variable,
// both named after the actions' parameters and pinned by
// TestUnit_Prompts_ArgumentNamesAreStable) to the action listing its values.
var sources = map[string]sourceDef{
	prompts.ArgEnvironmentID: {action: "environment.list", fixed: allPages, items: environments},
	prompts.ArgContainerID:   {action: "container.list", fixed: allPages, context: inEnvironment, items: containers},
	prompts.ArgProjectID:     {action: "project.list", fixed: allPages, context: inEnvironment, items: idAndName},
	prompts.ArgImageID:       {action: "image.list", fixed: allPages, context: inEnvironment, items: images},
	prompts.ArgVolumeName:    {action: "volume.list", fixed: allPages, context: inEnvironment, items: volumes},
	prompts.ArgServiceID:     {action: "swarm_service.list", fixed: allPages, context: inEnvironment, items: nameAndID},
	prompts.ArgServices: {
		action: "project.runtime", context: []string{argEnvironmentID, argProjectID}, requires: []string{argProjectID},
		items: runtimeServices,
	},
}

// completer completes one argument.
type completer struct {
	// fixed is a closed set of values; src is used when it is nil.
	fixed []item
	src   *source
	// list completes the last item of a comma-separated list.
	list bool
	// upper inserts values in upper case (severities).
	upper bool
}

// newSource resolves def against cat, or nil when cat does not serve its
// action.
func newSource(cat *actioncatalog.Catalog, def sourceDef) *source {
	spec, ok := cat.Lookup(def.action)
	if !ok {
		return nil
	}
	return &source{spec: spec, fixed: def.fixed, context: def.context, requires: def.requires, items: def.items}
}

// forPromptArg is the completer of a prompt argument, or nil.
func forPromptArg(cat *actioncatalog.Catalog, a prompts.Arg) *completer {
	switch a.Kind {
	case prompts.KindSeverity:
		var fixed []item
		for _, s := range prompts.Severities() {
			fixed = append(fixed, item{value: s})
		}
		return &completer{fixed: fixed, list: true, upper: true}
	case prompts.KindText:
		return nil
	}
	def, ok := sources[a.Name]
	if !ok {
		return nil
	}
	src := newSource(cat, def)
	if src == nil {
		return nil
	}
	return &completer{src: src, list: a.Kind == prompts.KindIDList}
}

// forTemplateVar is the completer of a resource-template variable, or nil.
func forTemplateVar(cat *actioncatalog.Catalog, name string) *completer {
	def, ok := sources[name]
	if !ok {
		return nil
	}
	src := newSource(cat, def)
	if src == nil {
		return nil
	}
	return &completer{src: src}
}

// complete returns the values matching typed, given the arguments already
// chosen.
func (c *completer) complete(ctx context.Context, h *Handler, typed string, given map[string]string) []string {
	head, chosen, typed, ok := c.splitList(strings.TrimSpace(typed))
	if !ok {
		return nil
	}
	items := c.fixed
	if items == nil {
		if items, ok = h.lookup(ctx, c.src, given); !ok {
			return nil
		}
	}
	var out []string
	for _, v := range match(items, typed) {
		if c.upper {
			v = strings.ToUpper(v)
		}
		if !chosen[v] {
			out = append(out, head+v)
		}
	}
	return out
}

// splitList splits the value of a list argument into the items already
// written (head, normalized and ending in a comma, and chosen, as a set) and
// the last one, being typed. A plain argument is all last item. ok is false
// when an earlier item is not shaped like an identifier: prompts/get would
// refuse the list whatever is suggested.
func (c *completer) splitList(typed string) (head string, chosen map[string]bool, last string, ok bool) {
	chosen = map[string]bool{}
	i := strings.LastIndex(typed, ",")
	if !c.list || i < 0 {
		return "", chosen, typed, true
	}
	var kept []string
	for part := range strings.SplitSeq(typed[:i], ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if c.upper {
			part = strings.ToUpper(part)
		}
		if !validValue(part) {
			return "", nil, "", false
		}
		kept = append(kept, part)
		chosen[part] = true
	}
	if len(kept) > 0 {
		head = strings.Join(kept, ",") + ","
	}
	return head, chosen, strings.TrimSpace(typed[i+1:]), true
}

// lookup returns the items of src for the given context arguments, from the
// cache or from Arcane; false when nothing can be listed (a required or
// malformed context argument, a failure of Arcane).
func (h *Handler) lookup(ctx context.Context, src *source, given map[string]string) ([]item, bool) {
	args := maps.Clone(src.fixed)
	if args == nil {
		args = map[string]any{}
	}
	key := []string{src.spec.ID}
	for _, name := range src.context {
		v := strings.TrimSpace(given[name])
		if v == "" {
			if slices.Contains(src.requires, name) {
				return nil, false
			}
			// Left out, the environment is the server's default: the same
			// list as when it is named, so the same cache entry.
			if name == argEnvironmentID && h.deps != nil {
				v = h.deps.EnvironmentID
			}
			key = append(key, v)
			continue
		}
		if !prompts.ValidIdentifier(v) {
			return nil, false // prompts/get would refuse it anyway
		}
		args[name] = v
		key = append(key, v)
	}
	items, err := h.cache.get(ctx, strings.Join(key, "\x00"), func(fctx context.Context) ([]item, error) {
		return h.fetch(fctx, src, args)
	}, h.fetchTimeout())
	return items, err == nil
}

// fetchTimeout is FetchTimeout, or the action deadline when shorter.
func (h *Handler) fetchTimeout() time.Duration {
	if t := h.policy.ActionTimeout; t > 0 && t < FetchTimeout {
		return t
	}
	return FetchTimeout
}

// fetch runs src's action with args and extracts its items, leaving one
// audit record.
func (h *Handler) fetch(ctx context.Context, src *source, args map[string]any) ([]item, error) {
	entry := toolutil.AuditEntry{
		Message: AuditMessage, Surface: AuditSurface, Tool: auditTool,
		Action: src.spec.ID, Outcome: toolutil.OutcomeOK, Start: time.Now(),
	}
	items, err := h.run(ctx, src, args)
	if err != nil {
		entry.Outcome, entry.Reason = toolutil.OutcomeError, failureReason(err)
		slog.DebugContext(ctx, "completion lookup failed", "action", src.spec.ID, "error", err)
	}
	h.policy.Audit.Log(ctx, entry)
	return items, err
}

// errNoClient is a server built without an Arcane client.
var errNoClient = errors.New("this server has no Arcane client")

func (h *Handler) run(ctx context.Context, src *source, args map[string]any) ([]item, error) {
	if h.deps == nil || h.deps.Client == nil {
		return nil, errNoClient
	}
	if err := src.spec.ValidateArgs(args); err != nil {
		return nil, err
	}
	res, err := src.spec.Run(ctx, h.deps, args)
	if err != nil {
		return nil, err
	}
	if res == nil || res.Data == nil {
		return nil, nil
	}
	var out []item
	for _, it := range src.items(res.Data) {
		if it.value != "" {
			out = append(out, it)
		}
	}
	return out, nil
}

// failureReason is the audit reason of a failed lookup.
func failureReason(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return toolutil.ReasonRequestTimeout
	case errors.Is(err, context.Canceled):
		return toolutil.ReasonCancelled
	}
	return ""
}

// objects returns the objects of the list data[key].
func objects(data map[string]any, key string) []map[string]any {
	list, _ := data[key].([]any)
	out := make([]map[string]any, 0, len(list))
	for _, v := range list {
		if m, ok := v.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// str is m[key] as a string ("" when absent; numbers in decimal).
func str(m map[string]any, key string) string {
	switch v := m[key].(type) {
	case nil:
		return ""
	case string:
		return v
	default:
		return fmt.Sprint(v)
	}
}

// strs is the string elements of the list m[key].
func strs(m map[string]any, key string) []string {
	list, _ := m[key].([]any)
	var out []string
	for _, v := range list {
		if s, ok := v.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// environments: environmentId takes the ID ("0" is the local host); the
// name is matched.
func environments(data map[string]any) []item {
	var out []item
	for _, m := range objects(data, "items") {
		out = append(out, item{value: str(m, "id"), labels: []string{str(m, "name")}})
	}
	return out
}

// containers: containerId takes an ID or a name; the name is offered (the
// first one, without Docker's leading slash), the ID when it is typed.
func containers(data map[string]any) []item {
	var out []item
	for _, m := range objects(data, "items") {
		id, names := str(m, "id"), strs(m, "names")
		if len(names) == 0 {
			out = append(out, item{value: id})
			continue
		}
		for i := range names {
			names[i] = strings.TrimPrefix(names[i], "/")
		}
		out = append(out, item{value: names[0], id: id, labels: names[1:]})
	}
	return out
}

// idAndName: the ID is inserted, the name matched (projectId: Arcane v2.16.1
// finds a project by its ID only; checked live).
func idAndName(data map[string]any) []item {
	var out []item
	for _, m := range objects(data, "items") {
		out = append(out, item{value: str(m, "id"), labels: []string{str(m, "name")}})
	}
	return out
}

// nameAndID: the name is inserted, the ID when it is typed (volumes, Swarm
// services: Docker finds both by either).
func nameAndID(data map[string]any) []item {
	var out []item
	for _, m := range objects(data, "items") {
		name, id := str(m, "name"), str(m, "id")
		if name == "" {
			out = append(out, item{value: id})
			continue
		}
		if id == name {
			id = ""
		}
		out = append(out, item{value: name, id: id})
	}
	return out
}

// anonymousVolume is the label Docker puts on a volume created without a
// name.
const anonymousVolume = "com.docker.volume.anonymous"

// volumes: the volume name (Docker's volume ID is its name); anonymous
// volumes are offered after the named ones.
func volumes(data map[string]any) []item {
	var out []item
	for _, m := range objects(data, "items") {
		labels, _ := m["labels"].(map[string]any)
		_, anonymous := labels[anonymousVolume]
		name := str(m, "name")
		if name == "" {
			name = str(m, "id")
		}
		out = append(out, item{value: name, last: anonymous})
	}
	return out
}

// images: imageId takes the image ID (sha256:..., matched also without the
// prefix); repository tags are matched.
func images(data map[string]any) []item {
	var out []item
	for _, m := range objects(data, "items") {
		out = append(out, item{value: str(m, "id"), labels: strs(m, "repoTags")})
	}
	return out
}

// runtimeServices: the service names of a Compose project (project.runtime).
func runtimeServices(data map[string]any) []item {
	var out []item
	for _, m := range objects(data, "runtimeServices") {
		out = append(out, item{value: str(m, "name")})
	}
	return out
}
