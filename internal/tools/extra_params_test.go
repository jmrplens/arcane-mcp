// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tools_test

import (
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Extra-route parameter parity (D59). The routes Arcane serves outside
// its OpenAPI document have hand-written actions, so no generated schema
// follows Arcane when it adds or drops a parameter. api/extra-routes.yaml
// declares, per route, every value Arcane reads (an input, a fixed value
// or an omission with its reason); the inventory checks the declaration's
// shape and path variables, and these rules hold it to the actions: every
// declared input is a property the action serves, every property the
// action serves is a declared input or one of its own inputs below, and
// the request the action builds sends only declared parameters, each fixed
// one with its value. An action of an OpenAPI operation whose input schema is
// written by hand is held to the operation the same way: a property the
// operation does not have is one of its own inputs, or a problem.

// ownInputs are the input properties that no declared Arcane parameter
// carries, by action: the bounds of a stream the action collects (how long,
// how much), what an action does with Arcane's answer, and what Go's pprof
// handlers read without Arcane's document saying so, each with its reason.
// An entry that excuses nothing fails.
var ownInputs = map[string]map[string]string{
	"container.get": {
		"includeSecretValues": "whether the values secretEnvKeys marks are shown, which is decided on Arcane's answer (D20)",
	},
	"container.logs":            logWindow,
	"project.logs":              logWindow,
	"swarm_service.logs":        logWindow,
	"diagnostics.server_logs":   logWindow,
	"container.stats":           sampleWindow,
	"container.stats_all":       sampleWindow,
	"system.stats":              sampleWindow,
	"diagnostics.snapshot":      sampleWindow,
	"diagnostics.actors_stream": sampleWindow,
	"container.exec": {
		"seconds": "how long the action waits for the command to finish before it returns the output so far and closes the terminal",
	},
	"container.attach": {
		"seconds": "how long the action watches the main process's output before it detaches",
	},
	"diagnostics.pprof_profile": {
		"gc": "a query parameter of net/http/pprof's heap profile, which Arcane's document does not list",
	},
	"diagnostics.pprof_symbol": {
		"addresses": "the body of net/http/pprof's symbol lookup, which Arcane's document does not list",
	},
	"stream.snapshot":         eventWindow,
	"system.upgrade_progress": eventWindow,
	"system.upgrade_job_start": {
		"environmentIds": "the environments of the job as a list, which the action joins into the operation's {id}",
	},
}

var eventWindow = map[string]string{
	"seconds":   "how long the action listens to the event stream before it closes it",
	"maxEvents": "how many events the action keeps before it closes the stream",
}

var logWindow = map[string]string{
	"seconds":  "how long the action listens to the log stream before it closes it",
	"maxLines": "how many log messages the action keeps before it closes the stream",
}

var sampleWindow = map[string]string{
	"samples": "how many messages of the stream the action collects before it closes it",
	"seconds": "how long the action waits for those messages",
}

// extraParamProblems holds the routes of one extra action to its served
// input schema: a declared input that is no property, and a property that
// is neither a declared input nor in own. usedOwn collects the own inputs
// that applied, as "id/property".
func extraParamProblems(id string, routes []inventory.ExtraRoute, served map[string]any, own map[string]string, usedOwn map[string]bool) []string {
	props := toolutil.SchemaProperties(served)
	declared := map[string]bool{}
	var out []string
	for _, r := range routes {
		if r.Params == nil {
			out = append(out, fmt.Sprintf("%s: route %s declares no params", id, r.ID))
			continue
		}
		for _, p := range *r.Params {
			if p.Input == "" {
				continue
			}
			declared[p.Input] = true
			if _, ok := props[p.Input]; !ok {
				out = append(out, fmt.Sprintf("%s: route %s declares %s %q as input %q, which the action's input schema does not have: "+
					"add it to the schema or declare the parameter fixed or omitted", id, r.ID, p.In, p.Name, p.Input))
			}
		}
	}
	return append(out, ownPropertyProblems(id, props, declared, own, usedOwn, "no parameter any route of the action declares: "+
		"declare the Arcane parameter it carries in api/extra-routes.yaml, or list it in ownInputs with its reason")...)
}

// operationParamProblems holds the served input schema of an action to its
// OpenAPI operation op: a property the operation's own schema lacks is in
// own. The other direction is inputParityProblems'.
func operationParamProblems(id string, op, served map[string]any, own map[string]string, usedOwn map[string]bool) []string {
	declared := map[string]bool{}
	for prop := range toolutil.SchemaProperties(op) {
		declared[prop] = true
	}
	return ownPropertyProblems(id, toolutil.SchemaProperties(served), declared, own, usedOwn, "no input of the action's operation: "+
		"list it in ownInputs with its reason")
}

// ownPropertyProblems reports each property that is neither declared nor in
// own, as undeclared says, and one that is both.
func ownPropertyProblems(id string, props map[string]any, declared map[string]bool, own map[string]string, usedOwn map[string]bool, undeclared string) []string {
	var out []string
	for _, prop := range slices.Sorted(maps.Keys(props)) {
		_, isOwn := own[prop]
		switch {
		case declared[prop] && isOwn:
			out = append(out, fmt.Sprintf("%s: %q is a declared input and in ownInputs: remove it from ownInputs", id, prop))
		case declared[prop]:
		case isOwn:
			usedOwn[id+"/"+prop] = true
		default:
			out = append(out, fmt.Sprintf("%s: input %q is %s", id, prop, undeclared))
		}
	}
	return out
}

// ownInputProblems reports an own input without a reason, and one that no
// property of a catalog run needed.
func ownInputProblems(own map[string]map[string]string, used map[string]bool) []string {
	var out []string
	for _, id := range slices.Sorted(maps.Keys(own)) {
		for _, prop := range slices.Sorted(maps.Keys(own[id])) {
			if strings.TrimSpace(own[id][prop]) == "" {
				out = append(out, fmt.Sprintf("ownInputs[%s][%s] has no reason", id, prop))
			}
			if !used[id+"/"+prop] {
				out = append(out, fmt.Sprintf("ownInputs[%s][%s] excuses nothing: remove it", id, prop))
			}
		}
	}
	return out
}

// sentRequest is what the fake Arcane saw of one request.
type sentRequest struct {
	method, path string
	query, form  url.Values
	body         string // a body that is not a form
}

// routePattern matches the request paths of an extra route's template,
// each path variable a group of its name.
func routePattern(path string) *regexp.Regexp {
	parts := strings.Split(path, "{")
	var b strings.Builder
	b.WriteString("^/api")
	b.WriteString(regexp.QuoteMeta(parts[0]))
	for _, p := range parts[1:] {
		name, rest, _ := strings.Cut(p, "}")
		b.WriteString("(?P<" + name + ">[^/]+)")
		b.WriteString(regexp.QuoteMeta(rest))
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String())
}

// wireProblems holds what an action sent to the routes it declares: the
// request is one of its routes, each path variable carries the value passed
// for its input; it sends no query or form parameter the route does not
// declare, or declares omitted; it sends every fixed one with its value
// (an angle-bracketed value is made per call, so only its presence
// counts), every input the call passed under its declared name and with
// the value passed, and a body param as the body.
func wireProblems(id string, routes []inventory.ExtraRoute, sent []sentRequest, passed map[string]any) []string {
	if len(sent) == 0 {
		return []string{id + ": sent no request"}
	}
	var out []string
	for _, req := range sent {
		route, segments := matchRoute(routes, req)
		if route == nil {
			out = append(out, fmt.Sprintf("%s: sent %s %s, which is none of its routes", id, req.method, req.path))
			continue
		}
		where := id + " on " + route.ID
		for _, p := range *route.Params {
			v, given := passed[p.Input]
			switch {
			case p.Input == "" || !given:
			case p.In == inventory.ParamPath && segments[p.Name] != url.PathEscape(fmt.Sprint(v)):
				out = append(out, fmt.Sprintf("%s: path variable {%s} = %q, but %s was %q", where, p.Name, segments[p.Name], p.Input, fmt.Sprint(v)))
			case p.In == inventory.ParamBody && req.body != fmt.Sprint(v):
				out = append(out, fmt.Sprintf("%s: the body is %q, but %s was %q", where, req.body, p.Input, fmt.Sprint(v)))
			}
		}
		out = append(out, sentParamProblems(where, inventory.ParamQuery, *route.Params, req.query, passed)...)
		out = append(out, sentParamProblems(where, inventory.ParamForm, *route.Params, req.form, passed)...)
	}
	return out
}

// matchRoute is the route of routes a request went to, with the values of
// its path variables, or nil.
func matchRoute(routes []inventory.ExtraRoute, req sentRequest) (route *inventory.ExtraRoute, segments map[string]string) {
	for i := range routes {
		re := routePattern(routes[i].Path)
		m := re.FindStringSubmatch(req.path)
		if routes[i].Method != req.method || m == nil {
			continue
		}
		segments = map[string]string{}
		for j, name := range re.SubexpNames() {
			if name != "" {
				segments[name] = m[j]
			}
		}
		return &routes[i], segments
	}
	return nil, nil
}

// wireValue reports whether a parameter sent as got carries the value
// passed: a string as it is, a number as its integer, true as "true" or
// "1" (pprof's gc).
func wireValue(passed any, got string) bool {
	switch v := passed.(type) {
	case bool:
		return v && (got == "true" || got == "1")
	case float64:
		return got == strconv.FormatInt(int64(v), 10)
	default:
		return got == fmt.Sprint(v)
	}
}

// sentParamProblems holds the values a request sent in one location to the
// route's params there.
func sentParamProblems(where, in string, params []inventory.RouteParam, values url.Values, passed map[string]any) []string {
	byName := map[string]inventory.RouteParam{}
	for _, p := range params {
		if p.In == in {
			byName[p.Name] = p
		}
	}
	var out []string
	for _, name := range slices.Sorted(maps.Keys(values)) {
		p, ok := byName[name]
		v, given := passed[p.Input]
		switch {
		case !ok:
			out = append(out, fmt.Sprintf("%s: sends %s parameter %q, which the route does not declare", where, in, name))
		case p.Omitted != "":
			out = append(out, fmt.Sprintf("%s: sends %s parameter %q, which the route declares omitted", where, in, name))
		case p.Fixed != "" && !strings.HasPrefix(p.Fixed, "<") && values.Get(name) != p.Fixed:
			out = append(out, fmt.Sprintf("%s: sends %s parameter %q = %q, declared fixed %q", where, in, name, values.Get(name), p.Fixed))
		case p.Input != "" && given && !wireValue(v, values.Get(name)):
			out = append(out, fmt.Sprintf("%s: sends %s parameter %q = %q, but %s was %v", where, in, name, values.Get(name), p.Input, v))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		p := byName[name]
		_, given := passed[p.Input]
		if (p.Fixed != "" || (p.Input != "" && given)) && !values.Has(name) {
			out = append(out, fmt.Sprintf("%s: does not send %s parameter %q", where, in, name))
		}
	}
	return out
}

// sampleArgs gives every property of a schema a value of its type that
// is not its zero value and differs from every other property's: a string
// or array names its property, numbers count up from 2. So an input sent
// under another parameter's name, or with another's value, shows.
func sampleArgs(schema map[string]any) map[string]any {
	props := toolutil.SchemaProperties(schema)
	args := map[string]any{}
	n := 2.0
	for _, name := range slices.Sorted(maps.Keys(props)) {
		p, _ := props[name].(map[string]any)
		v := sampleValue(p)
		switch v.(type) {
		case float64:
			v, n = n, n+1
		case string:
			if _, isEnum := p["enum"]; !isEnum {
				v = "v-" + name
			}
		case []any:
			v = []any{"v-" + name}
		}
		args[name] = v
	}
	return args
}

// sampleValue is a value of a property's type that is not its zero value,
// so an action sends what it carries.
func sampleValue(prop map[string]any) any {
	if enum, ok := prop["enum"].([]any); ok && len(enum) > 0 {
		return enum[0]
	}
	typ := prop["type"]
	if types, ok := typ.([]any); ok { // ["null", "array"]
		for _, x := range types {
			if x != "null" {
				typ = x
			}
		}
	}
	switch typ {
	case "integer", "number":
		return float64(1) // as a JSON number decodes
	case "boolean":
		return true
	case "array":
		return []any{"v"}
	default:
		return "v"
	}
}

// wireArgs replace a sample value an action refuses before it sends
// anything.
var wireArgs = map[string]map[string]any{
	"diagnostics.run_command": {"command": "leakScan"},
	// Without IDs it first lists the running containers (an OpenAPI route).
	"container.stats_all": {"containerIds": []any{"v-containerIds"}},
}

// firstRead is a read of another route that an action makes before the
// request of its own route: the path it goes to and the answer that lets
// the action go on.
type firstRead struct{ path, answer string }

var firstReads = map[string]firstRead{
	// With input it first asks whether the container's stdin is open (an
	// OpenAPI route).
	"container.attach": {"/api/agents/v-environmentId/containers/v-containerId", `{"success":true,"data":{"config":{"openStdin":true}}}`},
}

// recordingArcane is a fake Arcane that records every request and refuses
// it, so a handler stops at its first request. It answers first, the read
// an action makes before, without recording it.
func recordingArcane(t *testing.T, first firstRead) (deps *toolutil.Deps, sent func() []sentRequest) {
	t.Helper()
	var mu sync.Mutex
	var requests []sentRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if first.path != "" && r.Method == http.MethodGet && r.URL.EscapedPath() == first.path {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, first.answer)
			return
		}
		req := sentRequest{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.Query(), form: url.Values{}}
		body, _ := io.ReadAll(r.Body)
		if strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
			req.form, _ = url.ParseQuery(string(body))
		} else {
			req.body = string(body)
		}
		mu.Lock()
		requests = append(requests, req)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"title":"recorded"}`)
	}))
	t.Cleanup(srv.Close)
	c, err := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	return &toolutil.Deps{Client: c, EnvironmentID: "0"}, func() []sentRequest {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(requests)
	}
}

func TestExtraRouteParams(t *testing.T) {
	inv, err := inventory.Load()
	if err != nil {
		t.Fatal(err)
	}
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	extra := inv.ExtraActions()
	used := map[string]bool{}
	for _, id := range slices.Sorted(maps.Keys(extra)) {
		s, ok := cat.Lookup(id)
		if !ok {
			t.Errorf("%s: not in the catalog", id)
			continue
		}
		t.Run(id, func(t *testing.T) {
			for _, p := range extraParamProblems(id, extra[id], s.InputSchema, ownInputs[id], used) {
				t.Error(p)
			}
			// Every property given, then only the required ones: the
			// defaults are sent too (pprof_symbol takes its GET then).
			full := sampleArgs(s.InputSchema)
			minimal := map[string]any{}
			for _, name := range stringsOf(s.InputSchema["required"]) {
				minimal[name] = full[name]
			}
			for _, args := range []map[string]any{full, minimal} {
				maps.Copy(args, wireArgs[id])
				deps, sent := recordingArcane(t, firstReads[id])
				if _, runErr := s.Run(context.Background(), deps, args); len(sent()) == 0 {
					t.Logf("%s returned before any request: %v", id, runErr)
				}
				for _, p := range wireProblems(id, extra[id], sent(), args) {
					t.Errorf("%s (args %v)", p, args)
				}
			}
		})
	}
	checkOperationParams(t, cat, used)
	for _, p := range ownInputProblems(ownInputs, used) {
		t.Error(p)
	}
}

// checkOperationParams checks every action of an OpenAPI operation with
// operationParamProblems, and marks in used the own inputs it met.
func checkOperationParams(t *testing.T, cat *actioncatalog.Catalog, used map[string]bool) {
	t.Helper()
	operations := 0
	for _, s := range cat.Actions() {
		if s.Operation == nil {
			continue
		}
		operations++
		for _, p := range operationParamProblems(s.ID, s.Operation.InputSchema(), s.InputSchema, ownInputs[s.ID], used) {
			t.Error(p)
		}
	}
	if operations < 500 {
		t.Errorf("only %d actions of an OpenAPI operation were checked", operations)
	}
}

func TestOperationParamProblems_Rules_Fire(t *testing.T) {
	schema := func(props ...string) map[string]any {
		m := map[string]any{}
		for _, p := range props {
			m[p] = map[string]any{"type": "string"}
		}
		return map[string]any{"type": "object", "properties": m}
	}
	own := map[string]string{"show": "decided on the answer"}
	used := map[string]bool{}
	expectProblems(t, operationParamProblems("x.y", schema("id"), schema("id", "show"), own, used))
	if !used["x.y/show"] {
		t.Error("the own input is not marked as used")
	}
	expectProblems(t, operationParamProblems("x.y", schema("id"), schema("id", "show"), nil, used), `x.y: input "show" is no input of the action's operation`)
	expectProblems(t, operationParamProblems("x.y", schema("id", "show"), schema("id", "show"), own, used), `x.y: "show" is a declared input and in ownInputs`)
}

// The negative tests prove each rule fires on a synthetic action.

func params(ps ...inventory.RouteParam) *[]inventory.RouteParam { return &ps }

func TestExtraParamProblems_Rules_Fire(t *testing.T) {
	schema := map[string]any{"type": "object", "properties": map[string]any{
		"tail": map[string]any{"type": "string"}, "seconds": map[string]any{"type": "integer"},
	}}
	route := func(ps *[]inventory.RouteParam) []inventory.ExtraRoute {
		return []inventory.ExtraRoute{{ID: "ws-x", Params: ps}}
	}
	tail := inventory.RouteParam{Name: "tail", In: "query", Input: "tail"}
	own := map[string]string{"seconds": "window"}
	tests := []struct {
		name   string
		routes []inventory.ExtraRoute
		own    map[string]string
		want   []string
	}{
		{"all declared", route(params(tail)), own, nil},
		{"no params", route(nil), own, []string{`x.y: route ws-x declares no params`}},
		{
			"input the schema lacks", route(params(tail, inventory.RouteParam{Name: "since", In: "query", Input: "since"})), own,
			[]string{`x.y: route ws-x declares query "since" as input "since", which the action's input schema does not have`},
		},
		{"property nobody declares", route(params(tail)), nil, []string{`x.y: input "seconds" is no parameter any route of the action declares`}},
		{
			"declared and own", route(params(tail, inventory.RouteParam{Name: "s", In: "query", Input: "seconds"})), own,
			[]string{`x.y: "seconds" is a declared input and in ownInputs`},
		},
		{"fixed and omitted are no inputs", route(params(tail, inventory.RouteParam{Name: "f", In: "query", Fixed: "json"})), own, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expectProblems(t, extraParamProblems("x.y", tt.routes, schema, tt.own, map[string]bool{}), tt.want...)
		})
	}

	used := map[string]bool{}
	_ = extraParamProblems("x.y", route(params(tail)), schema, own, used)
	expectProblems(t, ownInputProblems(map[string]map[string]string{"x.y": own}, used))
	expectProblems(t, ownInputProblems(map[string]map[string]string{"x.y": {"seconds": " "}, "x.z": {"limit": "r"}}, used),
		"ownInputs[x.y][seconds] has no reason", "ownInputs[x.z][limit] excuses nothing")
}

func TestWireProblems_Rules_Fire(t *testing.T) {
	routes := []inventory.ExtraRoute{{
		ID: "ws-x", Method: http.MethodGet, Path: "/agents/{id}/x/{resId}",
		Params: params(
			inventory.RouteParam{Name: "id", In: "path", Input: "environmentId"},
			inventory.RouteParam{Name: "resId", In: "path", Input: "res"},
			inventory.RouteParam{Name: "addresses", In: "body", Input: "addresses"},
			inventory.RouteParam{Name: "tail", In: "query", Input: "tail"},
			inventory.RouteParam{Name: "gc", In: "query", Input: "gc"},
			inventory.RouteParam{Name: "n", In: "query", Input: "n"},
			inventory.RouteParam{Name: "format", In: "query", Fixed: "json"},
			inventory.RouteParam{Name: "nonce", In: "query", Fixed: "<per call>"},
			inventory.RouteParam{Name: "batched", In: "query", Omitted: "framing"},
			inventory.RouteParam{Name: "grant", In: "form", Input: "grant"},
		),
	}}
	good := func() sentRequest {
		return sentRequest{
			method: http.MethodGet, path: "/api/agents/0/x/r1",
			query: url.Values{"tail": {"5"}, "format": {"json"}, "nonce": {"a1"}, "gc": {"1"}, "n": {"7"}}, form: url.Values{"grant": {"g"}},
			body: "0x1+0x2",
		}
	}
	passed := map[string]any{"tail": "5", "grant": "g", "res": "r1", "gc": true, "n": float64(7), "addresses": "0x1+0x2"}
	tests := []struct {
		name   string
		mutate func(*sentRequest)
		passed map[string]any
		want   []string
	}{
		{"as declared", func(*sentRequest) {}, passed, nil},
		{"other route", func(r *sentRequest) { r.path = "/api/agents/0/y/r1" }, passed, []string{"x.y: sent GET /api/agents/0/y/r1, which is none of its routes"}},
		{"other method", func(r *sentRequest) { r.method = http.MethodPost }, passed, []string{"which is none of its routes"}},
		{"undeclared query", func(r *sentRequest) { r.query.Set("debug", "1") }, passed, []string{`x.y on ws-x: sends query parameter "debug", which the route does not declare`}},
		{"undeclared form", func(r *sentRequest) { r.form.Set("extra", "1") }, passed, []string{`sends form parameter "extra", which the route does not declare`}},
		{"omitted sent", func(r *sentRequest) { r.query.Set("batched", "true") }, passed, []string{`sends query parameter "batched", which the route declares omitted`}},
		{"fixed value differs", func(r *sentRequest) { r.query.Set("format", "text") }, passed, []string{`sends query parameter "format" = "text", declared fixed "json"`}},
		{"fixed missing", func(r *sentRequest) { r.query.Del("format") }, passed, []string{`does not send query parameter "format"`}},
		{"per-call fixed missing", func(r *sentRequest) { r.query.Del("nonce") }, passed, []string{`does not send query parameter "nonce"`}},
		{"given input not sent", func(r *sentRequest) { r.query.Del("tail") }, passed, []string{`does not send query parameter "tail"`}},
		{"input not given, not sent", func(r *sentRequest) { r.query.Del("tail") }, map[string]any{"grant": "g"}, nil},
		{"input under its value", func(r *sentRequest) { r.query.Set("tail", "6") }, passed, []string{`sends query parameter "tail" = "6", but tail was 5`}},
		{"number under its value", func(r *sentRequest) { r.query.Set("n", "8") }, passed, []string{`sends query parameter "n" = "8", but n was 7`}},
		{"true as true", func(r *sentRequest) { r.query.Set("gc", "true") }, passed, nil},
		{"true as something else", func(r *sentRequest) { r.query.Set("gc", "yes") }, passed, []string{`sends query parameter "gc" = "yes", but gc was true`}},
		{"form under its value", func(r *sentRequest) { r.form.Set("grant", "h") }, passed, []string{`sends form parameter "grant" = "h", but grant was g`}},
		{"path variable", func(r *sentRequest) { r.path = "/api/agents/0/x/r2" }, passed, []string{`x.y on ws-x: path variable {resId} = "r2", but res was "r1"`}},
		{"body", func(r *sentRequest) { r.body = "0x3" }, passed, []string{`x.y on ws-x: the body is "0x3", but addresses was "0x1+0x2"`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := good()
			tt.mutate(&req)
			expectProblems(t, wireProblems("x.y", routes, []sentRequest{req}, tt.passed), tt.want...)
		})
	}
	expectProblems(t, wireProblems("x.y", routes, nil, passed), "x.y: sent no request")
}

func TestRoutePattern_Templates(t *testing.T) {
	for path, cases := range map[string]map[string]bool{
		"/agents/{id}/ws/containers/{containerId}/logs": {
			"/api/agents/0/ws/containers/c1/logs": true, "/api/agents/0/ws/containers/logs": false,
			"/api/agents/0/ws/containers/c1/logs/x": false, "/agents/0/ws/containers/c1/logs": false,
		},
		"/debug/pprof/": {"/api/debug/pprof/": true, "/api/debug/pprof": false},
		"/debug/pprof":  {"/api/debug/pprof": true, "/api/debug/pprof/": false},
	} {
		re := routePattern(path)
		for req, want := range cases {
			if got := re.MatchString(req); got != want {
				t.Errorf("%s matches %s = %v, want %v", path, req, got, want)
			}
		}
	}
}

func TestSampleValue_Types(t *testing.T) {
	for _, c := range []struct {
		prop map[string]any
		want any
	}{
		{map[string]any{"type": "string", "enum": []any{"a", "b"}}, "a"},
		{map[string]any{"type": "integer"}, 1},
		{map[string]any{"type": "number"}, 1},
		{map[string]any{"type": "boolean"}, true},
		{map[string]any{"type": "array"}, []any{"v"}},
		{map[string]any{"type": []any{"null", "array"}}, []any{"v"}},
		{map[string]any{"type": "string"}, "v"},
	} {
		if got := sampleValue(c.prop); fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("sampleValue(%v) = %v, want %v", c.prop, got, c.want)
		}
	}
}

func TestSampleArgs_DistinctValues(t *testing.T) {
	got := sampleArgs(map[string]any{"type": "object", "properties": map[string]any{
		"a": map[string]any{"type": "integer"}, "b": map[string]any{"type": "integer"},
		"c": map[string]any{"type": "string"}, "d": map[string]any{"type": "string", "enum": []any{"x"}},
		"e": map[string]any{"type": "array"}, "f": map[string]any{"type": "boolean"},
	}})
	want := map[string]any{"a": 2.0, "b": 3.0, "c": "v-c", "d": "x", "e": []any{"v-e"}, "f": true}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("sampleArgs = %v, want %v", got, want)
	}
}

func TestWireValue_Forms(t *testing.T) {
	for _, c := range []struct {
		passed any
		got    string
		want   bool
	}{
		{"a", "a", true},
		{"a", "b", false},
		{float64(3), "3", true},
		{float64(3), "3.0", false},
		{true, "true", true},
		{true, "1", true},
		{true, "false", false},
		{false, "false", false},
	} {
		if got := wireValue(c.passed, c.got); got != c.want {
			t.Errorf("wireValue(%v, %q) = %v, want %v", c.passed, c.got, got, c.want)
		}
	}
}
