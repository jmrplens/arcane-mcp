// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/cmd/internal/arcanescan"
	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
)

// argSpec has an operation whose action argument chooses the permission
// (Arcane v3's merged lifecycle operations), one whose values all need the
// same permission, and one with a declared conditional permission.
const argSpec = `{"openapi":"3.1.0","security":[{"BearerAuth":[]},{"ApiKeyAuth":[]}],"paths":{
  "/agents/{id}/things/{thingId}": {"post": {"operationId": "thing-action", "parameters": [
    {"name": "id", "in": "path", "required": true, "schema": {"type": "string"}},
    {"name": "thingId", "in": "path", "required": true, "schema": {"type": "string"}},
    {"name": "action", "in": "query", "required": true, "schema": {"type": "string", "enum": ["start", "stop", "unpause"]}}]}},
  "/agents/{id}/things/{thingId}/deploy": {"post": {"operationId": "thing-deploy", "parameters": [
    {"name": "id", "in": "path", "required": true, "schema": {"type": "string"}},
    {"name": "thingId", "in": "path", "required": true, "schema": {"type": "string"}},
    {"name": "action", "in": "query", "required": true, "schema": {"type": "string", "enum": ["up", "pull"]}}]}},
  "/agents/{id}/things": {"post": {"operationId": "create-thing", "parameters": [
    {"name": "id", "in": "path", "required": true, "schema": {"type": "string"}}]}}
}}`

const argActions = `thing-action: {domain: thing, action: lifecycle}
thing-deploy: {domain: thing, action: deploy}
create-thing: {domain: thing, action: create}
`

const (
	emptyExtra = "routes: []\n"
	emptyAllow = "allow: []\n"
)

func argInventory(t *testing.T) *inventory.Inventory {
	t.Helper()
	spec, err := openapi.Parse([]byte(argSpec))
	if err != nil {
		t.Fatal(err)
	}
	inv, err := inventory.LoadFrom(spec, []byte(argActions), []byte(emptyExtra), []byte(emptyAllow))
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

func argScan() *arcanescan.Result {
	all := arcanescan.AllCredentials
	return &arcanescan.Result{
		Routes: []arcanescan.Route{
			{
				Kind: arcanescan.KindHuma, OperationID: "thing-action", Method: "POST", Path: "/agents/{id}/things/{thingId}", Source: "backend/internal/thing/module.go:20",
				Auth: arcanescan.Auth{Credentials: all, ActionParam: "action", ActionPermissions: map[string]string{"start": "things:start", "stop": "things:stop", "unpause": "things:start"}},
			},
			{
				Kind: arcanescan.KindHuma, OperationID: "thing-deploy", Method: "POST", Path: "/agents/{id}/things/{thingId}/deploy", Source: "backend/internal/thing/module.go:30",
				Auth: arcanescan.Auth{Credentials: all, ActionParam: "action", ActionPermissions: map[string]string{"up": "things:deploy", "pull": "things:deploy"}},
			},
			{
				Kind: arcanescan.KindHuma, OperationID: "create-thing", Method: "POST", Path: "/agents/{id}/things", Source: "backend/internal/thing/module.go:40",
				Auth: arcanescan.Auth{Credentials: all, Permissions: []string{"things:create"}, Conditions: []arcanescan.Condition{{In: "body", Field: "push", Value: "true", Permission: "things:push"}}},
			},
		},
		RoleConstants: map[string]string{"BuiltInRoleAdmin": "role_admin"},
	}
}

func argVocab() *arcanescan.Vocabulary {
	perms := []string{"things:start", "things:stop", "things:deploy", "things:create", "things:push"}
	v := &arcanescan.Vocabulary{Roles: map[string][]string{"role_admin": perms}}
	for _, p := range perms {
		v.Permissions = append(v.Permissions, arcanescan.VocabPermission{Name: p, Scope: "env"})
	}
	return v
}

func argNotes(t *testing.T, note string) *inventory.PermissionNotes {
	t.Helper()
	n, err := inventory.ParsePermissionNotes([]byte("notes:\n  - action: thing.create\n    note: " + note + "\n    sources: [backend/internal/thing/handler.go:9]\nreviewed: []\nmiddlewares: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func argSites() []arcanescan.Site {
	return []arcanescan.Site{{Source: "backend/internal/thing/handler.go:9", Func: "push", Expr: "ps.Allows(p, env)"}}
}

func TestGenerate_AnArgumentChoosesThePermission(t *testing.T) {
	scan := argScan()
	scan.Sites = argSites()
	p, err := generate(argInventory(t), scan, argVocab(), argNotes(t, "Pushing also needs things:push."), "v3.0.1")
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	out := string(p.Marshal())
	for _, want := range []string{
		"  thing.lifecycle: {access: permission, permissions: [things:start, things:stop], argument: action, values: {start: [things:start], stop: [things:stop], unpause: [things:start]}, credentials: [api_key, environment_token, session], routes: [thing-action], sources: [backend/internal/thing/module.go:20]}\n",
		// every value needs the same permission: written as permissions
		"  thing.deploy: {access: permission, permissions: [things:deploy], credentials: [api_key, environment_token, session], routes: [thing-deploy], sources: [backend/internal/thing/module.go:30]}\n",
		"# 0 with a permission only a global grant satisfies, 1 with permissions chosen\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	table, err := renderTable(p, argNotes(t, "Pushing also needs things:push."))
	if err != nil {
		t.Fatal(err)
	}
	if want := `Argument: "action", Values: []accessValue{{Value: "start", Permissions: []string{permThingsStart}}, {Value: "stop", Permissions: []string{permThingsStop}}, {Value: "unpause", Permissions: []string{permThingsStart}}}`; !strings.Contains(string(table), want) {
		t.Errorf("table without %q:\n%s", want, table)
	}
}

func TestGenerate_ArgumentAndConditionRefusals(t *testing.T) {
	cases := map[string]struct {
		scan func(*arcanescan.Result)
		note string
		want string
	}{
		"a condition no note names":               {note: "Something else.", want: "route POST /agents/{id}/things (backend/internal/thing/module.go:40) declares things:push when body push is true, which the note of none of [thing.create] names"},
		"a condition named only as a prefix":      {note: "Needs things:pushy.", want: "declares things:push when body push is true"},
		"a condition outside the vocabulary":      {scan: func(r *arcanescan.Result) { r.Routes[2].Auth.Conditions[0].Permission = "things:fly" }, note: "x things:fly.", want: "declares things:fly for body push=true, which Arcane's vocabulary does not define"},
		"values the operation does not allow":     {scan: func(r *arcanescan.Result) { r.Routes[0].Auth.ActionPermissions["kill"] = "things:stop" }, note: "things:push", want: "thing.lifecycle has values [kill start stop unpause] for action, operation thing-action allows [start stop unpause]"},
		"an argument the operation does not take": {scan: func(r *arcanescan.Result) { r.Routes[0].Auth.ActionParam = "mode" }, note: "things:push", want: "thing.lifecycle chooses its permission by mode, which operation thing-action takes as no argument with listed values"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			scan := argScan()
			scan.Sites = argSites()
			if c.scan != nil {
				c.scan(scan)
			}
			_, err := generate(argInventory(t), scan, argVocab(), argNotes(t, c.note), "v3.0.1")
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v\nwant %q", err, c.want)
			}
		})
	}
}

func TestNamesPermission(t *testing.T) {
	for text, want := range map[string]bool{
		"needs gitops:backup.":         true,
		"gitops:backup":                true,
		"gitops:backups":               false,
		"x-gitops:backup":              false,
		"gitops:backupx gitops:backup": true,
		"":                             false,
		"needs gitops:back":            false,
		"X:gitops:backup":              false,
		"_gitops:backup":               false,
		"Zgitops:backup":               false,
		"9gitops:backup":               false,
		"gitops:backup:":               false,
		"gitops:backupQ":               false,
		"gitops:backup~":               true,
		"gitops:backup[":               true,
		"gitops:backup@":               true,
		"gitops:backupa":               false,
		"gitops:backupz":               false,
		"Agitops:backup":               false,
		"gitops:backup0":               false,
		// a second occurrence as far into the text as the first ended
		"gitops:backupxxxxxxxxxxxxxgitops:backup": false,
	} {
		if got := namesPermission(text, "gitops:backup"); got != want {
			t.Errorf("namesPermission(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestPermissionsOf(t *testing.T) {
	perms, arg, values := permissionsOf(arcanescan.Auth{Permissions: []string{"base:read"}, ActionParam: "action", ActionPermissions: map[string]string{"a": "x:a", "b": "base:read"}})
	if strings.Join(perms, " ") != "base:read x:a" || arg != "action" || strings.Join(values["a"], " ") != "base:read x:a" || strings.Join(values["b"], " ") != "base:read" {
		t.Errorf("with a route permission: %v %q %v", perms, arg, values)
	}
	if perms, arg, values = permissionsOf(arcanescan.Auth{Permissions: []string{"p"}}); strings.Join(perms, " ") != "p" || arg != "" || values != nil {
		t.Errorf("without an argument: %v %q %v", perms, arg, values)
	}
}

func TestDiff_Argument(t *testing.T) {
	old := &inventory.Permissions{Actions: map[string]inventory.ActionAccess{"t.l": {Access: "permission", Permissions: []string{"a", "b"}}}}
	gen := &inventory.Permissions{Actions: map[string]inventory.ActionAccess{"t.l": {Access: "permission", Permissions: []string{"a", "b"}, Argument: "action", Values: map[string][]string{"x": {"a"}, "y": {"b"}}}}}
	got := strings.Join(diff(old, gen), "\n")
	if !strings.Contains(got, "action t.l: permission a+b -> permission a+b by action (x=a y=b)") {
		t.Errorf("diff: %s", got)
	}
	if d := describe(arcanescan.Auth{ActionParam: "action", ActionPermissions: map[string]string{"x": "a", "y": "b"}}); d != "permission a+b by action (x=a y=b)" {
		t.Errorf("describe: %s", d)
	}
}

// exportOf is an export that agrees with argScan.
func exportOf() map[string]exportEndpoint {
	return map[string]exportEndpoint{
		"POST /agents/{id}/things/{thingId}":        {Method: "POST", Access: "actionPermissions", ActionParam: "action", ActionPermissions: map[string]string{"start": "things:start", "stop": "things:stop", "unpause": "things:start"}},
		"POST /agents/{id}/things/{thingId}/deploy": {Method: "POST", Access: "actionPermissions", ActionParam: "action", ActionPermissions: map[string]string{"up": "things:deploy", "pull": "things:deploy"}},
		"POST /agents/{id}/things":                  {Method: "POST", Access: "permission", Permission: "things:create", Conditions: []arcanescan.Condition{{In: "body", Field: "push", Value: "true", Permission: "things:push"}}},
	}
}

func TestCompareExport(t *testing.T) {
	if d := compareExport(argInventory(t), argScan(), exportOf()); len(d) != 0 {
		t.Fatalf("an export that agrees: %v", d)
	}
	cases := map[string]struct {
		export func(map[string]exportEndpoint)
		scan   func(*arcanescan.Result)
		want   string
	}{
		"another class": {export: func(e map[string]exportEndpoint) {
			ep := e["POST /agents/{id}/things"]
			ep.Access = "globalAdmin"
			e["POST /agents/{id}/things"] = ep
		}, want: "create-thing (POST /agents/{id}/things, backend/internal/thing/module.go:40): class permission in the scan, admin in the export (access globalAdmin)"},
		"another permission": {export: func(e map[string]exportEndpoint) {
			ep := e["POST /agents/{id}/things"]
			ep.Permission = "things:push"
			e["POST /agents/{id}/things"] = ep
		}, want: "permissions [things:create] in the scan, [things:push] in the export"},
		"another argument": {export: func(e map[string]exportEndpoint) {
			ep := e["POST /agents/{id}/things/{thingId}"]
			ep.ActionParam = "mode"
			e["POST /agents/{id}/things/{thingId}"] = ep
		}, want: "permission by \"action\" map[start:things:start stop:things:stop unpause:things:start] in the scan, by \"mode\""},
		"other values": {export: func(e map[string]exportEndpoint) {
			e["POST /agents/{id}/things/{thingId}"].ActionPermissions["kill"] = "x"
		}, want: "permission by \"action\""},
		"other conditions": {export: func(e map[string]exportEndpoint) {
			ep := e["POST /agents/{id}/things"]
			ep.Conditions = nil
			e["POST /agents/{id}/things"] = ep
		}, want: "conditions [body push true things:push] in the scan, [] in the export"},
		"missing from export": {export: func(e map[string]exportEndpoint) { delete(e, "POST /agents/{id}/things") }, want: "create-thing (POST /agents/{id}/things, backend/internal/thing/module.go:40): not in Arcane's permission export"},
		"missing from scan":   {scan: func(r *arcanescan.Result) { r.Routes = r.Routes[1:] }, want: "thing-action: operation thing-action is not registered in Arcane's source"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e, s := exportOf(), argScan()
			if c.export != nil {
				c.export(e)
			}
			if c.scan != nil {
				c.scan(s)
			}
			got := strings.Join(compareExport(argInventory(t), s, e), "\n")
			if !strings.Contains(got, c.want) {
				t.Errorf("got\n%s\nwant %q", got, c.want)
			}
		})
	}
}

func TestExportClass(t *testing.T) {
	for access, want := range map[string]string{
		"permission": arcanescan.ClassPermission, "actionPermissions": arcanescan.ClassPermission, "globalAdmin": arcanescan.ClassAdmin,
		"sudo": arcanescan.ClassAgent, "authenticated": arcanescan.ClassAuthenticated, "public": arcanescan.ClassPublic,
		"agentToken": arcanescan.ClassPublic, "webhookToken": arcanescan.ClassPublic, "subjectToken": arcanescan.ClassPublic, "scimToken": arcanescan.ClassPublic, "other": "unknown access other",
	} {
		if got := exportClass(exportEndpoint{Access: access}); got != want {
			t.Errorf("%s: %s, want %s", access, got, want)
		}
	}
	if got := exportClass(exportEndpoint{Access: "permission", GlobalAdmin: true}); got != arcanescan.ClassAdmin {
		t.Errorf("a permission and a global administrator: %s", got)
	}
}

func TestParseExport(t *testing.T) {
	if _, err := parseExport([]byte("{")); err == nil {
		t.Error("broken JSON parsed")
	}
	if _, err := parseExport([]byte(`{"endpoints":[]}`)); err == nil || !strings.Contains(err.Error(), "lists no endpoint") {
		t.Errorf("no endpoints: %v", err)
	}
	if _, err := parseExport([]byte(`{"endpoints":[{"method":"GET","path":"/a"},{"method":"GET","path":"/a"}]}`)); err == nil || !strings.Contains(err.Error(), "lists GET /a twice") {
		t.Errorf("twice: %v", err)
	}
	e, err := parseExport([]byte(`{"endpoints":[{"method":"GET","path":"/a","access":"public"}]}`))
	if err != nil || e["GET /a"].Access != "public" {
		t.Errorf("one: %v %v", e, err)
	}
}

func TestHoldToExport(t *testing.T) {
	inv, scan := argInventory(t), argScan()
	good := `{"endpoints":[
	{"method":"POST","path":"/agents/{id}/things/{thingId}","access":"actionPermissions","actionParam":"action","actionPermissions":{"start":"things:start","stop":"things:stop","unpause":"things:start"}},
	{"method":"POST","path":"/agents/{id}/things/{thingId}/deploy","access":"actionPermissions","actionParam":"action","actionPermissions":{"up":"things:deploy","pull":"things:deploy"}},
	{"method":"POST","path":"/agents/{id}/things","access":"permission","permission":"things:create","conditionalPermissions":[{"in":"body","field":"push","value":"true","permission":"things:push"}]}]}`
	file := filepath.Join(t.TempDir(), "export.json")
	if err := os.WriteFile(file, []byte(good), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := holdToExport(context.Background(), options{export: file}, inv, scan, &out); err != nil || !strings.Contains(out.String(), "agrees with the scan on every catalog route") {
		t.Fatalf("a file that agrees: %v\n%s", err, out.String())
	}
	if err := holdToExport(context.Background(), options{export: filepath.Join(t.TempDir(), "none")}, inv, scan, &out); err == nil || !strings.Contains(err.Error(), "read Arcane's permission export") {
		t.Errorf("a missing file: %v", err)
	}
	saved := loadExport
	t.Cleanup(func() { loadExport = saved })
	var asked []string
	loadExport = func(_ context.Context, goCmd, root string) ([]byte, error) {
		asked = append(asked, goCmd+" "+root)
		return []byte(strings.Replace(good, `"permission":"things:create"`, `"permission":"things:push"`, 1)), nil
	}
	out.Reset()
	err := holdToExport(context.Background(), options{export: exportFromSource, goCmd: "go1", arcane: "/src"}, inv, scan, &out)
	if err == nil || !strings.Contains(err.Error(), "disagree on 1 routes") || !strings.Contains(out.String(), "[things:push] in the export") || len(asked) != 1 || asked[0] != "go1 /src" {
		t.Errorf("from the source, disagreeing: %v\n%s %v", err, out.String(), asked)
	}
	loadExport = func(context.Context, string, string) ([]byte, error) { return nil, errors.New("no go") }
	if err = holdToExport(context.Background(), options{export: exportFromSource}, inv, scan, &out); err == nil || !strings.Contains(err.Error(), "no go") {
		t.Errorf("a build that fails: %v", err)
	}
	loadExport = func(context.Context, string, string) ([]byte, error) { return []byte("{"), nil }
	if err = holdToExport(context.Background(), options{export: exportFromSource}, inv, scan, &out); err == nil {
		t.Error("a broken export passed")
	}
}

// -export holds the scan to an export before anything is generated: one
// that disagrees stops the run.
func TestRealMain_ExportDisagrees(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")
	root := repoRoot(t, "")
	writeFiles(t, root, map[string]string{"api/permission-notes.yaml": checkoutNotes})
	export := filepath.Join(t.TempDir(), "export.json")
	if err := os.WriteFile(export, []byte(`{"endpoints":[{"method":"GET","path":"/login","access":"public"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runMain(t, "-root", root, "-arcane", arcaneCheckout(t), "-export", export, "-check")
	if code != 1 || !strings.Contains(stderr, "the scan of Arcane's source and its permission export disagree") || !strings.Contains(stdout, "not in Arcane's permission export") {
		t.Errorf("exit %d\n%s\n%s", code, stdout, stderr)
	}
}

// A conditional permission on a route several actions call is answered by
// the note of any of them, and a refusal names them all, sorted.
func TestCheckConditions_SeveralActions(t *testing.T) {
	routes := map[string]conditionalRoute{"POST /agents/{id}/things": {route: argScan().Routes[2], actions: []string{"thing.zz", "thing.create"}}}
	vocab := vocabulary(argVocab())
	if errs := checkConditions(routes, argNotes(t, "Needs things:push."), vocab); len(errs) != 0 {
		t.Errorf("named by one of them: %v", errs)
	}
	errs := checkConditions(routes, argNotes(t, "Something else."), vocab)
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "which the note of none of [thing.create thing.zz] names") {
		t.Errorf("named by none: %v", errs)
	}
}

// exportFromScan is the export Arcane would write for the scan's routes
// (each with one permission at most), so the two agree by construction.
func exportFromScan(t *testing.T, scan *arcanescan.Result) []byte {
	t.Helper()
	access := map[string]string{
		arcanescan.ClassAdmin: "globalAdmin", arcanescan.ClassPermission: "permission", arcanescan.ClassAgent: "sudo",
		arcanescan.ClassAuthenticated: "authenticated", arcanescan.ClassPublic: "public",
	}
	var e permissionExport
	for _, rt := range scan.Routes {
		ep := exportEndpoint{Method: rt.Method, Path: rt.Path, Access: access[rt.Auth.Class()], ActionParam: rt.Auth.ActionParam, ActionPermissions: rt.Auth.ActionPermissions, Conditions: rt.Auth.Conditions}
		switch len(rt.Auth.Permissions) {
		case 0:
		case 1:
			ep.Permission = rt.Auth.Permissions[0]
		default:
			t.Fatalf("%s %s has %d permissions", rt.Method, rt.Path, len(rt.Auth.Permissions))
		}
		e.Endpoints = append(e.Endpoints, ep)
	}
	data, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// An export that agrees lets the run go on to the check of the files.
func TestRealMain_ExportAgrees(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")
	root := repoRoot(t, "")
	writeFiles(t, root, map[string]string{"api/permission-notes.yaml": checkoutNotes})
	arcane := arcaneCheckout(t)
	if code, _, stderr := runMain(t, "-root", root, "-arcane", arcane); code != 0 {
		t.Fatalf("write: exit %d: %s", code, stderr)
	}
	scan, err := arcanescan.Scan(arcane)
	if err != nil {
		t.Fatal(err)
	}
	saved := loadExport
	t.Cleanup(func() { loadExport = saved })
	loadExport = func(context.Context, string, string) ([]byte, error) { return exportFromScan(t, scan), nil }
	code, stdout, stderr := runMain(t, "-root", root, "-arcane", arcane, "-export", exportFromSource, "-check")
	if code != 0 || !strings.Contains(stdout, "agrees with the scan on every catalog route") {
		t.Errorf("exit %d\n%s\n%s", code, stdout, stderr)
	}
}

// A handler that picks the permission by a path argument (the upload
// routes' kind) is served per argument, the route's own permissions in
// each value; body or query conditions, two arguments, an action argument
// already, no condition, or values that all need the same do not qualify.
func TestConditionArgument(t *testing.T) {
	kind := []arcanescan.Condition{
		{In: "path", Field: "kind", Value: "image", Permission: "images:upload"},
		{In: "path", Field: "kind", Value: "project-archive", Permission: "projects:create"},
	}
	perms, arg, values, ok := conditionArgument(arcanescan.Auth{Permissions: []string{"base:read"}, Conditions: kind})
	if !ok || arg != "kind" || strings.Join(perms, " ") != "base:read images:upload projects:create" ||
		strings.Join(values["image"], " ") != "base:read images:upload" || strings.Join(values["project-archive"], " ") != "base:read projects:create" {
		t.Fatalf("kind: %v %q %v %v", perms, arg, values, ok)
	}
	if _, _, values, ok = conditionArgument(arcanescan.Auth{Conditions: kind}); !ok || strings.Join(values["image"], " ") != "images:upload" {
		t.Fatalf("no route permission: %v %v", values, ok)
	}
	for name, a := range map[string]arcanescan.Auth{
		"no condition":     {Permissions: []string{"p"}},
		"body condition":   {Conditions: []arcanescan.Condition{{In: "body", Field: "composeVolume", Value: "true", Permission: "volumes:create"}, {In: "body", Field: "composeVolume", Value: "false", Permission: "volumes:upload"}}},
		"query condition":  {Conditions: []arcanescan.Condition{{In: "query", Field: "channels", Value: "a", Permission: "x"}, {In: "query", Field: "channels", Value: "b", Permission: "y"}}},
		"two arguments":    {Conditions: []arcanescan.Condition{{In: "path", Field: "kind", Value: "a", Permission: "x"}, {In: "path", Field: "other", Value: "b", Permission: "y"}}},
		"action argument":  {ActionParam: "action", ActionPermissions: map[string]string{"a": "x"}, Conditions: kind},
		"same permissions": {Conditions: []arcanescan.Condition{{In: "path", Field: "kind", Value: "a", Permission: "x"}, {In: "path", Field: "kind", Value: "b", Permission: "x"}}},
		"value already in": {Permissions: []string{"x"}, Conditions: []arcanescan.Condition{{In: "path", Field: "kind", Value: "a", Permission: "x"}, {In: "path", Field: "kind", Value: "b", Permission: "x"}}},
	} {
		if _, _, _, served := conditionArgument(a); served {
			t.Errorf("%s: served per argument", name)
		}
	}
}

// Two conditions on one value add both permissions to that value.
func TestConditionArgument_TwoConditionsOnOneValue(t *testing.T) {
	_, arg, values, ok := conditionArgument(arcanescan.Auth{Conditions: []arcanescan.Condition{
		{In: "path", Field: "kind", Value: "image", Permission: "images:upload"},
		{In: "path", Field: "kind", Value: "image", Permission: "images:create"},
		{In: "path", Field: "kind", Value: "volume", Permission: "volumes:upload"},
	}})
	if !ok || arg != "kind" || strings.Join(values["image"], " ") != "images:create images:upload" || strings.Join(values["volume"], " ") != "volumes:upload" {
		t.Fatalf("%q %v %v", arg, values, ok)
	}
}

// An action whose route chooses its permission by a path argument is
// written as a permission per value of that argument, whatever class the
// route's own access has.
func TestEntryOf_ConditionArgument(t *testing.T) {
	rt := arcanescan.Route{
		Kind: arcanescan.KindHuma, OperationID: "upload", Method: "POST", Path: "/agents/{id}/uploads/{kind}", Source: "backend/internal/upload/module.go:9",
		Auth: arcanescan.Auth{Credentials: arcanescan.AllCredentials, Conditions: []arcanescan.Condition{
			{In: "path", Field: "kind", Value: "image", Permission: "images:upload"},
			{In: "path", Field: "kind", Value: "project-archive", Permission: "projects:create"},
		}},
	}
	entry, err := entryOf([]arcanescan.Route{rt}, []string{"upload"})
	if err != nil {
		t.Fatal(err)
	}
	if entry.Access != arcanescan.ClassPermission || entry.Argument != "kind" || strings.Join(entry.Permissions, " ") != "images:upload projects:create" ||
		strings.Join(entry.Values["project-archive"], " ") != "projects:create" {
		t.Errorf("entry = %+v", entry)
	}
}
