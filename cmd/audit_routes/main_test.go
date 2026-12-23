// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/cmd/internal/arcanescan"
	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
)

const testSpec = `{"openapi":"3.1.0","paths":{
  "/things": {"get": {"operationId": "list-things"}},
  "/me": {"get": {"operationId": "me"}}
}}`

const testActions = `list-things: {domain: thing, action: list}
me: {domain: auth, action: me}
`

const testExtra = `routes:
  - {id: ws-logs, method: GET, path: "/environments/{id}/ws/logs", kind: websocket, domain: thing, action: logs, permission: things:read, source: backend/api/ws/handler.go, params: [{name: id, in: path, input: environmentId}]}
  - {id: health-ready, method: GET, path: /health/ready, kind: http, domain: server, action: ready, permission: public, source: backend/internal/health/module.go, params: []}
  - {id: agent-vars, method: GET, path: /agent/vars, kind: http, source: backend/internal/variable/module.go}
  - {id: helpers, method: POST, path: "/playwright/{helper}", kind: http, source: backend/internal/playwright/handler.go}
  - {id: openapi-json, method: GET, path: /openapi.json, kind: http, source: backend/api/api.go, served_by: huma}
`

const testAllow = `allow:
  - {id: agent-vars, reason: agent token only}
  - {id: helpers, reason: test build only}
  - {id: openapi-json, reason: the document}
`

func testInventory(t *testing.T) *inventory.Inventory {
	t.Helper()
	spec, err := openapi.Parse([]byte(testSpec))
	if err != nil {
		t.Fatal(err)
	}
	inv, err := inventory.LoadFrom(spec, []byte(testActions), []byte(testExtra), []byte(testAllow))
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

// huma is a GET operation (every one these tests scan is).
func huma(id, path, source string) arcanescan.Route {
	return arcanescan.Route{Kind: arcanescan.KindHuma, OperationID: id, Method: "GET", Path: path, Source: source}
}

func echo(method, path, source string) arcanescan.Route {
	return arcanescan.Route{Kind: arcanescan.KindEcho, Method: method, Path: path, Source: source}
}

func goodScan() *arcanescan.Result {
	hidden := huma("health-ready", "/health/ready", "backend/internal/health/module.go:43")
	hidden.Hidden = true
	return &arcanescan.Result{Routes: []arcanescan.Route{
		huma("list-things", "/things", "backend/internal/thing/module.go:1"),
		huma("me", "/me", "backend/internal/auth/module.go:2"),
		hidden,
		huma("agent-vars", "/agent/vars", "backend/internal/variable/module.go:116"),
		echo("GET", "/environments/{id}/ws/logs", "backend/api/ws/handler.go:20"),
		echo("POST", "/playwright/create-a", "backend/internal/playwright/handler.go:35"),
		echo("POST", "/playwright/create-b", "backend/internal/playwright/handler.go:36"),
	}}
}

func TestAudit_Clean(t *testing.T) {
	r := audit(testInventory(t), goodScan())
	if len(r.findings) != 0 {
		t.Fatalf("findings %v", r.findings)
	}
	if got := r.summary(); got != "Arcane's source registers 4 Huma operations and 3 Echo routes; the vendored spec has 2 operations, extra-routes.yaml 5 routes (1 served by Huma itself, not looked for): 0 findings" {
		t.Errorf("summary %q", got)
	}
}

func TestAudit_Findings(t *testing.T) {
	cases := map[string]struct {
		change func(r *arcanescan.Result)
		want   string
	}{
		"an operation in neither file": {func(r *arcanescan.Result) {
			r.Routes = append(r.Routes, huma("new-op", "/new", "backend/internal/x.go:9"))
		}, "operation new-op (GET /new, backend/internal/x.go:9) is in neither the vendored spec nor extra-routes.yaml"},
		"a hidden operation not declared": {func(r *arcanescan.Result) {
			h := huma("me", "/me", "backend/internal/auth/module.go:2")
			h.Hidden, h.OperationID, h.Path = true, "hidden-op", "/hidden"
			r.Routes = append(r.Routes, h)
		}, "operation hidden-op (GET /hidden, backend/internal/auth/module.go:2) is hidden from the OpenAPI document (Hidden: true) and not in extra-routes.yaml"},
		"a spec operation hidden in the source": {func(r *arcanescan.Result) {
			r.Routes[1].Hidden = true
		}, "operation me (GET /me, backend/internal/auth/module.go:2) is hidden from the OpenAPI document"},
		"another path":          {func(r *arcanescan.Result) { r.Routes[0].Path = "/things2" }, "operation list-things is GET /things in the vendored spec but GET /things2 in the source"},
		"another method":        {func(r *arcanescan.Result) { r.Routes[0].Method = "POST" }, "operation list-things is GET /things in the vendored spec but POST /things in the source"},
		"a spec operation gone": {func(r *arcanescan.Result) { r.Routes = r.Routes[1:] }, "operation list-things (GET /things) of the vendored spec is not registered in the source"},
		"registered twice":      {func(r *arcanescan.Result) { r.Routes = append(r.Routes, r.Routes[1]) }, "operation me is registered twice"},
		"an Echo route not declared": {func(r *arcanescan.Result) {
			r.Routes = append(r.Routes, echo("GET", "/new/socket", "backend/api/ws/handler.go:40"))
		}, "Echo route GET /new/socket (backend/api/ws/handler.go:40) is in no entry of extra-routes.yaml"},
		"an Echo route with another method": {func(r *arcanescan.Result) { r.Routes[5].Method = "GET" }, "Echo route GET /playwright/create-a"},
		"a pattern of another length":       {func(r *arcanescan.Result) { r.Routes[5].Path = "/playwright/a/b" }, "Echo route POST /playwright/a/b"},
		"an extra route gone":               {func(r *arcanescan.Result) { r.Routes = append(r.Routes[:4], r.Routes[5:]...) }, "extra route ws-logs (GET /environments/{id}/ws/logs) is not registered in the source"},
		"an extra route in another file":    {func(r *arcanescan.Result) { r.Routes[4].Source = "backend/api/ws/other.go:3" }, "extra route ws-logs names source backend/api/ws/handler.go, the source registers it in backend/api/ws/other.go"},
		"a covered route in another file": {func(r *arcanescan.Result) {
			r.Routes[5].Source = "backend/api/x.go:1"
			r.Routes[6].Source = "backend/api/y.go:2"
		}, "extra route helpers names source backend/internal/playwright/handler.go, the source registers it in backend/api/x.go, backend/api/y.go"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			scan := goodScan()
			c.change(scan)
			r := audit(testInventory(t), scan)
			if got := strings.Join(r.findings, "\n"); !strings.Contains(got, c.want) {
				t.Errorf("findings\n%s\nwant %q", got, c.want)
			}
		})
	}
}

func TestCovers(t *testing.T) {
	cases := []struct {
		pattern, path string
		want          bool
	}{
		{"/a/{x}", "/a/b", true},
		{"/a/{x}", "/a/{y}", true},
		{"/a/{x}", "/b/c", false},
		{"/a/{x}", "/a/b/c", false},
		{"/a/b", "/a/b", true},
		{"/a/{x", "/a/b", false},
		{"/a/x}", "/a/b", false},
	}
	for _, c := range cases {
		if got := covers(c.pattern, c.path); got != c.want {
			t.Errorf("covers(%q, %q) = %v", c.pattern, c.path, got)
		}
	}
}

func TestRegistrations_ExactBeforeCovered(t *testing.T) {
	routes := []arcanescan.Route{echo("GET", "/debug/pprof/cmdline", "a.go:1"), echo("GET", "/debug/pprof/{name}", "a.go:2"), echo("POST", "/debug/pprof/{name}", "a.go:3")}
	got := registrations(routes, inventory.ExtraRoute{Method: "GET", Path: "/debug/pprof/{name}"})
	if len(got) != 1 || got[0].Source != "a.go:2" {
		t.Errorf("exact: %v", got)
	}
	got = registrations(routes, inventory.ExtraRoute{Method: "GET", Path: "/debug/{x}/cmdline"})
	if len(got) != 1 || got[0].Source != "a.go:1" {
		t.Errorf("covered: %v", got)
	}
}

// --- the command ---

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"api/arcane.openapi.json": testSpec, "api/actions.yaml": testActions,
		"api/extra-routes.yaml": testExtra, "api/coverage-allowlist.yaml": testAllow,
	})
	return root
}

func checkout(t *testing.T, extraRoute string) string {
	t.Helper()
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"backend/go.mod":     "module github.com/getarcaneapp/arcane/backend/v2\n\ngo 1.21\n",
		"backend/api/api.go": "package api\n\nimport \"github.com/danielgtaylor/huma/v2\"\n\nfunc Config() {\n\tc := huma.DefaultConfig(\"Arcane\", \"1\")\n\tc.Security = []map[string][]string{{\"BearerAuth\": {}}, {\"ApiKeyAuth\": {}}}\n}\n",
		"backend/internal/thing/module.go": `package thing

import "github.com/danielgtaylor/huma/v2"

func Register(api huma.API) {
	huma.Register(api, huma.Operation{OperationID: "list-things", Method: "GET", Path: "/things"}, nil)
	huma.Register(api, huma.Operation{OperationID: "me", Method: "GET", Path: "/me"}, nil)
}
`,
		"backend/internal/health/module.go": `package health

import "github.com/danielgtaylor/huma/v2"

func Register(api huma.API) {
	huma.Register(api, huma.Operation{OperationID: "health-ready", Method: "GET", Path: "/health/ready", Hidden: true}, nil)
}
`,
		"backend/internal/variable/module.go": `package variable

import "github.com/danielgtaylor/huma/v2"

func Register(api huma.API) {
	huma.Register(api, huma.Operation{OperationID: "agent-vars", Method: "GET", Path: "/agent/vars"}, nil)
}
`,
		"backend/api/ws/handler.go": `package ws

func Setup(group *echo.Group) {
	group.GET("/environments/:id/ws/logs", nil)
	` + extraRoute + `
}
`,
		"backend/internal/playwright/handler.go": `package playwright

func Setup(api *echo.Group) {
	group := api.Group("/playwright")
	group.POST("/create-a", nil)
}
`,
	})
	return root
}

func runMain(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = realMain(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestRealMain(t *testing.T) {
	root := repoRoot(t)
	code, stdout, stderr := runMain(t, "-root", root, "-arcane", checkout(t, ""))
	if code != 0 || !strings.HasSuffix(strings.TrimSpace(stdout), ": 0 findings") {
		t.Errorf("clean: exit %d\n%s%s", code, stdout, stderr)
	}
	code, stdout, _ = runMain(t, "-root", root, "-arcane", checkout(t, `group.GET("/new", nil)`))
	if code != 1 || !strings.Contains(stdout, "FAIL Echo route GET /new (backend/api/ws/handler.go:5) is in no entry of extra-routes.yaml") || !strings.Contains(stdout, ": 1 findings") {
		t.Errorf("a new route: exit %d\n%s", code, stdout)
	}
	// A shape the scan cannot read is a finding, and the audit goes on with
	// the rest: the summary still counts what was read.
	code, stdout, _ = runMain(t, "-root", root, "-arcane", checkout(t, `group.GET(r.path, nil)`))
	if code != 1 || !strings.Contains(stdout, "FAIL the scan cannot read ") || !strings.Contains(stdout, "cannot resolve the path of an Echo route") || !strings.Contains(stdout, ": 1 findings") {
		t.Errorf("a source the scan cannot read: exit %d\n%s", code, stdout)
	}
	code, _, stderr = runMain(t, "-root", root, "-arcane", filepath.Join(t.TempDir(), "missing"))
	if code != 1 || !strings.Contains(stderr, "audit_routes: ") {
		t.Errorf("no checkout at all: exit %d: %s", code, stderr)
	}
	code, _, stderr = runMain(t, "-root", t.TempDir(), "-arcane", checkout(t, ""))
	if code != 1 || !strings.Contains(stderr, "read arcane.openapi.json") {
		t.Errorf("no repository: exit %d: %s", code, stderr)
	}
	if code, _, stderr = runMain(t, "-root", root); code != 2 || !strings.Contains(stderr, "-arcane <checkout of getarcaneapp/arcane> is required") {
		t.Errorf("no checkout: exit %d: %s", code, stderr)
	}
	if code, _, _ = runMain(t, "-nope"); code != 2 {
		t.Errorf("a bad flag: exit %d", code)
	}
}

func TestLoadInventory_Refusals(t *testing.T) {
	root := repoRoot(t)
	writeFiles(t, root, map[string]string{"api/arcane.openapi.json": "{"})
	if _, err := loadInventory(root); err == nil {
		t.Error("a spec that does not parse loaded")
	}
}

func TestReport_AddUnread(t *testing.T) {
	r := report{findings: []string{"operation x is gone"}}
	r.addUnread(nil)
	if len(r.findings) != 1 {
		t.Errorf("no error: %v", r.findings)
	}
	r.addUnread(errors.New("arcanescan: a.go:1: one shape"))
	r.addUnread(errors.Join(errors.New("arcanescan: b.go:2: another"), errors.New("c.go:3: a third")))
	want := []string{"operation x is gone", "the scan cannot read a.go:1: one shape", "the scan cannot read b.go:2: another", "the scan cannot read c.go:3: a third"}
	if strings.Join(r.findings, "|") != strings.Join(want, "|") {
		t.Errorf("findings %q", r.findings)
	}
}
