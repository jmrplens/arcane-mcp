// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package resources

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Data resources are redacted; tool calls are not (D20, D25), except the
// values of a container's config.env that Arcane marks in secretEnvKeys,
// which container.get hides unless its caller asks for them.
//
// A client may attach a resource to the model's context, show it, or cache
// it without anyone asking for a particular field, so a resource must not
// carry the secrets Docker and Compose keep next to the state it exists to
// show. The rules are positions in the vendored release's response shapes
// (v3.0.1, after toolutil.Unwrap), not fragments of key names: a key-name filter lets
// GH_PAT=ghp_xyz or "redis-server --requirepass hunter2" through and removes
// an environment's name because it sits under "environment". On top of the
// positions, every string that holds a URL with userinfo loses it, wherever
// it sits.
//
// A redacted value is replaced with Marker(action) and the value gains a
// top-level RedactedKey member listing where: the tool call on that action
// returns everything to whoever holds the key. An environment entry the action
// itself hid keeps the action's marker, which says how to ask for it.

// RedactedKey is the member a redacted resource value gains: an object with
// the action that returns the full value ("fullValue") and the sorted JSON
// Pointers of the redacted positions ("paths"). Array indexes, and the keys
// a rule matches with a wildcard (label and variable names), are written
// "*"; any other object key (a field name on the path to a stripped URL) is
// written as it is only when it matches [A-Za-z0-9_.-]{1,64} and as "*"
// otherwise, so no key Arcane wrote reaches it unless it is a plain name.
// When Arcane's own value has a top-level member of this name, the member is
// withheld (its full value comes from the action) and "/_redacted" is listed.
const RedactedKey = "_redacted"

// Marker is the string that replaces a redacted value of a resource backed
// by action.
func Marker(action string) string { return toolutil.RedactedMarker(action) }

// redactKind is what a rule does with the value at its position.
type redactKind uint8

const (
	kindNone redactKind = iota
	// kindWhole replaces the whole value (a command line, a credential, a
	// file's content): a command line cannot be partly redacted safely.
	kindWhole
	// kindEnv keeps variable names and replaces their values: an object of
	// name → value or a list of "NAME=value" strings.
	kindEnv
	// kindLabels keeps an object's keys and replaces its values, except
	// those of well-known labels (wellKnownLabel).
	kindLabels
	// kindValues keeps an object's keys and replaces every value.
	kindValues
	// kindLogOpts keeps a logging driver's option names and replaces their
	// values, except those of the options that only size or name the log.
	kindLogOpts
)

// rule is one redacted position: a JSON Pointer whose "*" segments match
// any key or index.
type rule struct {
	path string
	kind redactKind
}

// ruleNode is a trie of rule paths, walked alongside the value.
type ruleNode struct {
	kind redactKind
	path string
	next map[string]*ruleNode
}

func compileRules(rules []rule) *ruleNode {
	root := &ruleNode{next: map[string]*ruleNode{}}
	for _, r := range rules {
		n := root
		for seg := range strings.SplitSeq(strings.TrimPrefix(r.path, "/"), "/") {
			child, ok := n.next[seg]
			if !ok {
				child = &ruleNode{next: map[string]*ruleNode{}}
				n.next[seg] = child
			}
			n = child
		}
		n.kind, n.path = r.kind, r.path
	}
	return root
}

// Pieces of the rules' paths that several shapes share.
const (
	// listItems is every item of a list's answer (toolutil.Unwrap).
	listItems = "/items/*"
	// commandMember is the command line of a container, a Compose service or
	// a hook, a member of the object that runs it.
	commandMember = "/command"
	// labelsMember is the labels of the object it is a member of.
	labelsMember = "/labels"
)

// redactionRules are the redacted positions of each data resource's action,
// in the shape the action returns (toolutil.Unwrap: a list under "items",
// an object's fields at the top). Field names are those of the vendored
// v3.0.1 schemas (api/arcane.openapi.json); testdata/redaction.golden pins
// what happens to every string field those schemas declare. Every rule also
// holds under environments[].data (withEnvironmentData).
var redactionRules = map[string]*ruleNode{
	"environment.list":   compileRules(withEnvironmentData(environmentRules(listItems))),
	"environment.get":    compileRules(withEnvironmentData(environmentRules(""))),
	"server.app_version": compileRules(nil),
	"container.list":     compileRules(withEnvironmentData(slices.Concat(containerSummaryRules(listItems), containerSummaryRules("/groups/*"+listItems)))),
	"container.get":      compileRules(withEnvironmentData(containerDetailsRules())),
	"project.list":       compileRules(withEnvironmentData(projectRules(listItems))),
	"project.get":        compileRules(withEnvironmentData(projectRules(""))),
	"image.list":         compileRules(withEnvironmentData([]rule{{listItems + labelsMember, kindLabels}})),
}

// actionNotes are the top-level members this server adds to an action's
// answer that are true of that answer only. A resource redacts more than the
// action, so such a note would mislead there: container.get's secretEnvNote
// says that nothing but the marked variables is hidden, while the resource
// has hidden the command, the healthcheck, the labels and every variable.
// They are left out, and not listed in RedactedKey, since they are no value
// of Arcane's (RedactedKey and the markers say what was hidden).
var actionNotes = map[string][]string{
	"container.get": {toolutil.SecretEnvNote},
}

// environmentData is where Arcane v3 puts each environment's own answer
// when one request covers several (types.ApiResponse's environments,
// []EnvironmentData{environment, data}, httpx.CollectEnvironmentData). Every
// response schema declares the member; v3.0.1 fills it only for counts,
// status and version routes, none behind a data resource, but a value there
// has the shape of data, so the rules hold there too.
const environmentData = "/environments/*/data"

// withEnvironmentData returns rules plus each rule moved under
// environments[].data: a list's "/items/*" becomes "/environments/*/data/*"
// (data is the list itself), a rule of a member beside the list
// ("/groups/...") has no twin there, and an object's rule is prefixed.
func withEnvironmentData(rules []rule) []rule {
	out := slices.Clone(rules)
	for _, r := range rules {
		switch {
		case strings.HasPrefix(r.path, listItems):
			out = append(out, rule{environmentData + "/*" + strings.TrimPrefix(r.path, listItems), r.kind})
		case strings.HasPrefix(r.path, "/groups/"):
		default:
			out = append(out, rule{environmentData + r.path, r.kind})
		}
	}
	return out
}

// environmentRules: Environment. agentSessionId names the live tunnel
// session of the environment's agent (the runtime state's SessionID,
// backend/internal/environment/lister.go), of no use to a reader and the
// kind of value that works as a bearer. v3 environments carry no API key.
func environmentRules(p string) []rule {
	return []rule{{p + "/agentSessionId", kindWhole}}
}

// containerSummaryRules: ContainerSummary (container.list).
func containerSummaryRules(p string) []rule {
	return []rule{{p + commandMember, kindWhole}, {p + labelsMember, kindLabels}}
}

// containerDetailsRules: ContainerDetails (container.get).
func containerDetailsRules() []rule {
	return []rule{
		{"/config/env", kindEnv},
		{"/config/cmd", kindWhole},
		{"/config/entrypoint", kindWhole},
		{"/config/healthcheck/test", kindWhole},
		{"/state/health/log/*/output", kindWhole},
		{labelsMember, kindLabels},
	}
}

// projectRules: ProjectDetails (project.list, project.get). The compose,
// .env, override and include file contents are whole files of the secrets
// the service configs would otherwise show one by one; services and
// runtimeServices[].serviceConfig are Compose service configs.
func projectRules(p string) []rule {
	rules := []rule{
		{p + "/composeContent", kindWhole},
		{p + "/envContent", kindWhole},
		{p + "/overrideContent", kindWhole},
		{p + "/includeFiles/*/content", kindWhole},
	}
	// The compose file's top-level volumes and networks (v3.1.1): a
	// volume's driver options carry a CIFS or NFS mount's credentials
	// (o: username=...,password=...), and labels may carry anything.
	rules = append(rules,
		rule{p + "/volumes/*/driver_opts", kindValues},
		rule{p + "/volumes/*" + labelsMember, kindLabels},
		rule{p + "/networks/*/driver_opts", kindValues},
		rule{p + "/networks/*" + labelsMember, kindLabels},
	)
	rules = append(rules, serviceRules(p+"/services/*", true)...)
	return append(rules, serviceRules(p+"/runtimeServices/*/serviceConfig", true)...)
}

// serviceRules: a Compose service config (compose-go ServiceConfig, and
// with withHooks false the pre_start hook containers, DockerTypesPreStartHook,
// which share its fields).
func serviceRules(p string, withHooks bool) []rule {
	rules := []rule{
		{p + "/environment", kindEnv},
		{p + commandMember, kindWhole},
		{p + "/entrypoint", kindWhole},
		{p + "/healthcheck/test", kindWhole},
		{p + "/build/args", kindEnv},
		{p + "/build/dockerfile_inline", kindWhole},
		{p + "/build" + labelsMember, kindLabels},
		{p + labelsMember, kindLabels},
		{p + "/annotations", kindLabels},
		{p + "/deploy" + labelsMember, kindLabels},
		{p + "/volumes/*/volume" + labelsMember, kindLabels},
		{p + "/logging/options", kindLogOpts},
		{p + "/log_opt", kindLogOpts},
		// A provider service's options are whatever its plugin takes.
		{p + "/provider/options", kindValues},
	}
	if !withHooks {
		return rules
	}
	rules = append(rules, serviceRules(p+"/pre_start/*", false)...)
	for _, hook := range []string{"/post_start/*", "/pre_stop/*", "/develop/watch/*/exec"} {
		rules = append(rules, rule{p + hook + commandMember, kindWhole}, rule{p + hook + "/environment", kindEnv})
	}
	return rules
}

// composeLabels are the labels Docker Compose writes itself
// (docker/compose pkg/api/labels.go): project, service and resource names,
// indexes, paths, hashes, digests, versions and markers, derived from the
// project's structure. A com.docker.compose.* label set by hand in a compose
// file is not on the list, so its value is redacted.
var composeLabels = map[string]bool{
	"com.docker.compose.project": true, "com.docker.compose.service": true,
	"com.docker.compose.config-hash": true, "com.docker.compose.container-number": true,
	"com.docker.compose.volume": true, "com.docker.compose.network": true,
	"com.docker.compose.project.working_dir": true, "com.docker.compose.project.config_files": true,
	"com.docker.compose.project.environment_file": true, "com.docker.compose.oneoff": true,
	"com.docker.compose.relay": true, "com.docker.compose.relay-network": true,
	"com.docker.compose.slug": true, "com.docker.compose.image": true,
	"com.docker.compose.image-volume-digest": true, "com.docker.compose.depends_on": true,
	"com.docker.compose.version": true, "com.docker.compose.image.builder": true,
	"com.docker.compose.replace": true, "com.docker.compose.engine": true,
	"com.docker.compose.hook": true, "com.docker.compose.hook-index": true,
}

// wellKnownLabel reports whether a label's value is kept: the labels Compose
// writes (composeLabels), and org.opencontainers.image.*, the OCI image annotations,
// public descriptive metadata that travels with the image to anyone who can
// pull it. Every other label may carry anything (Traefik's basicauth users,
// a webhook token), so its value is redacted.
func wellKnownLabel(key string) bool {
	return composeLabels[key] || strings.HasPrefix(key, "org.opencontainers.image.")
}

// harmlessLogOpts are logging options that size, rotate or name the log;
// any other option (splunk-token, awslogs-credentials-endpoint, a syslog or
// Loki address) is redacted.
var harmlessLogOpts = map[string]bool{
	"max-size": true, "max-file": true, "compress": true, "mode": true, "max-buffer-size": true,
	"tag": true, "labels": true, "labels-regex": true, "env": true, "env-regex": true,
}

// pointerKey is an object key written as it is in a RedactedKey pointer.
var pointerKey = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,64}$`)

// redactor redacts one resource value.
type redactor struct {
	mark string
	hits map[string]bool
}

// redact returns value with the positions of action's rules and every URL
// userinfo redacted, plus the RedactedKey member when anything was. value
// is a decoded JSON object (json.Number numbers); it is not modified.
func redact(action string, value map[string]any) map[string]any {
	r := &redactor{mark: Marker(action), hits: map[string]bool{}}
	root := redactionRules[action]
	if root == nil {
		root = &ruleNode{}
	}
	// The top level is copied, so that leaving members out does not modify
	// value.
	value = maps.Clone(value)
	for _, n := range actionNotes[action] {
		delete(value, n)
	}
	if _, taken := value[RedactedKey]; taken {
		// Arcane's own member of that name: withheld, and listed, rather
		// than silently replaced by the note.
		delete(value, RedactedKey)
		r.hits["/"+RedactedKey] = true
	}
	out, _ := r.walk(value, []*ruleNode{root}, "").(map[string]any)
	if len(r.hits) == 0 {
		return out
	}
	paths := make([]string, 0, len(r.hits))
	for p := range r.hits {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	out[RedactedKey] = map[string]any{"fullValue": action, "paths": paths}
	return out
}

// walk copies v, applying the rules of the trie nodes active at v's
// position; pointer is v's position for RedactedKey.
func (r *redactor) walk(v any, nodes []*ruleNode, pointer string) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = r.child(val, nodes, k, pointer+"/"+pointerSegment(k))
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = r.child(val, nodes, strconv.Itoa(i), pointer+"/*")
		}
		return out
	case string:
		return r.stripUserinfo(t, pointer)
	default:
		return v
	}
}

// child walks the member key of a value whose active nodes are nodes.
func (r *redactor) child(v any, nodes []*ruleNode, key, pointer string) any {
	var next []*ruleNode
	for _, n := range nodes {
		for _, seg := range []string{key, "*"} {
			c, ok := n.next[seg]
			if !ok {
				continue
			}
			if c.kind != kindNone {
				return r.apply(c, v)
			}
			next = append(next, c)
		}
	}
	return r.walk(v, next, pointer)
}

// apply redacts v as rule n says.
func (r *redactor) apply(n *ruleNode, v any) any {
	switch n.kind {
	case kindEnv:
		return r.env(n.path, v)
	case kindLabels:
		return r.keyed(n.path, v, wellKnownLabel)
	case kindLogOpts:
		return r.keyed(n.path, v, func(k string) bool { return harmlessLogOpts[k] })
	case kindValues:
		return r.keyed(n.path, v, func(string) bool { return false })
	default:
		return r.whole(n.path, v)
	}
}

// whole replaces a non-empty value with the marker.
func (r *redactor) whole(path string, v any) any {
	if empty(v) {
		return v
	}
	r.hits[path] = true
	return r.mark
}

// env keeps the variable names of an environment object or "NAME=value"
// list and replaces the values; anything else is replaced whole.
func (r *redactor) env(path string, v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = r.whole(path+"/*", val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = r.envEntry(path+"/*", item)
		}
		return out
	default:
		return r.whole(path, v)
	}
}

// envEntry redacts one "NAME=value" entry: the name stays, the value goes;
// a bare "NAME" (no value) stays, and anything else is replaced whole. A
// value the action already hid keeps that marker: this one would send the
// reader to the action, which hides it by default.
func (r *redactor) envEntry(path string, item any) any {
	s, ok := item.(string)
	if !ok {
		return r.whole(path, item)
	}
	name := toolutil.EnvEntryName(s)
	_, value, hasValue := strings.Cut(s, "=")
	switch {
	case name == "":
		return r.whole(path, s)
	case !hasValue || value == "":
		return s
	}
	r.hits[path] = true
	if value == toolutil.HiddenSecretValue {
		return s
	}
	return name + "=" + r.mark
}

// keyed keeps an object's keys and replaces its values, except those of
// keys keep accepts, which are walked for URL userinfo; a value that is not
// an object is replaced whole.
func (r *redactor) keyed(path string, v any, keep func(string) bool) any {
	t, ok := v.(map[string]any)
	if !ok {
		return r.whole(path, v)
	}
	out := make(map[string]any, len(t))
	for k, val := range t {
		if keep(k) {
			out[k] = r.walk(val, nil, path+"/"+pointerSegment(k))
			continue
		}
		out[k] = r.whole(path+"/*", val)
	}
	return out
}

// stripUserinfo removes the userinfo of every URL in s.
func (r *redactor) stripUserinfo(s, pointer string) string {
	stripped := toolutil.StripURLLogins(s)
	if stripped != s {
		r.hits[pointer] = true
	}
	return stripped
}

// pointerSegment is key as a RedactedKey pointer segment: as it is when it
// is a plain name, "*" otherwise.
func pointerSegment(key string) string {
	if pointerKey.MatchString(key) {
		return key
	}
	return "*"
}

// empty reports whether v holds nothing to hide.
func empty(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case string:
		return t == ""
	case []any:
		return len(t) == 0
	case map[string]any:
		return len(t) == 0
	}
	return false
}
