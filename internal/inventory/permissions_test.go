// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package inventory_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
)

func embedded(t *testing.T) (*inventory.Inventory, *inventory.Permissions, *inventory.PermissionNotes) {
	t.Helper()
	inv, err := inventory.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	p, err := inventory.ParsePermissions(api.Permissions)
	if err != nil {
		t.Fatalf("ParsePermissions: %v", err)
	}
	n, err := inventory.ParsePermissionNotes(api.PermissionNotes)
	if err != nil {
		t.Fatalf("ParsePermissionNotes: %v", err)
	}
	return inv, p, n
}

func vendored() string { return strings.TrimSpace(api.ArcaneVersion) }

func TestPermissions_EmbeddedFiles_ConsistentAndCanonical(t *testing.T) {
	inv, p, n := embedded(t)
	if err := inv.CheckPermissions(p, n, vendored()); err != nil {
		t.Fatalf("CheckPermissions: %v", err)
	}
	if !bytes.Equal(p.Marshal(), api.Permissions) {
		t.Error("api/permissions.yaml is not as Marshal writes it")
	}
	again, err := inventory.ParsePermissions(p.Marshal())
	if err != nil || len(again.Actions) != len(p.Actions) || len(again.Vocabulary) != len(p.Vocabulary) {
		t.Fatalf("Marshal does not round-trip: %v", err)
	}
	if got := again.Actions["container.lifecycle"]; got.Argument != "action" || strings.Join(got.Values["unpause"], " ") != "containers:pause" {
		t.Errorf("permissions chosen by an argument read back as %+v", got)
	}
	if got := again.Actions["swarm_service.logs"].Permissions; len(got) != 1 || got[0] != "swarm-services:logs" {
		t.Errorf("a hyphenated permission read back as %v", got)
	}
	if len(p.Actions) != len(inv.ActionRoutes()) {
		t.Errorf("%d entries for %d actions", len(p.Actions), len(inv.ActionRoutes()))
	}
}

func TestMarshal_HeaderCounts(t *testing.T) {
	p := &inventory.Permissions{
		Arcane: "v9.9.9",
		Vocabulary: map[string]inventory.PermissionInfo{
			"a:read": {Scope: inventory.ScopeEnvironment, Roles: []string{"role_admin"}},
			"b:read": {Scope: inventory.ScopeGlobal, Roles: []string{"role_admin", "role_viewer"}},
		},
		Actions: map[string]inventory.ActionAccess{
			"x.list": {Access: inventory.AccessPermission, Permissions: []string{"a:read", "b:read"}, Argument: "action", Values: map[string][]string{"a": {"a:read"}, "b": {"b:read"}}, Global: []string{"a:read"}, Credentials: inventory.Credentials, Routes: []string{"r1"}, Sources: []string{"backend/x.go:1"}},
			"x.me":   {Access: inventory.AccessAuthenticated, Credentials: []string{"session"}, Routes: []string{"r2"}, Sources: []string{"backend/x.go:2"}},
			"x.boot": {Access: inventory.AccessAdmin, Credentials: inventory.Credentials, Routes: []string{"r3", "r4"}, Sources: []string{"backend/x.go:3", "backend/x.go:4"}},
			"x.ping": {Access: inventory.AccessPublic, Routes: []string{"r5"}, Sources: []string{"backend/x.go:5"}},
		},
	}
	out := string(p.Marshal())
	for _, want := range []string{
		"# 4 actions: 1 need a permission, 1 a global administrator, 1 a\n# signed-in caller, 1 no authentication. 2 permissions, 1 of them\n# environment-scoped.\n# Credentials: 2 api_key+environment_token+session, 1 session.\n# 1 with a permission only a global grant satisfies, 1 with permissions chosen\n# by an argument.\n",
		"arcane: v9.9.9\npermissions:\n  a:read: {scope: environment, roles: [role_admin]}\n  b:read: {scope: global, roles: [role_admin, role_viewer]}\nactions:\n",
		"  x.boot: {access: admin, credentials: [api_key, environment_token, session], routes: [r3, r4], sources: [backend/x.go:3, backend/x.go:4]}\n  x.list: {access: permission, permissions: [a:read, b:read], argument: action, values: {a: [a:read], b: [b:read]}, global: [a:read], credentials: [api_key, environment_token, session], routes: [r1], sources: [backend/x.go:1]}\n  x.me: {access: authenticated, credentials: [session], routes: [r2], sources: [backend/x.go:2]}\n  x.ping: {access: public, routes",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("Marshal lacks %q in\n%s", want, out)
		}
	}
}

// mutate parses the embedded file, changes it and checks it.
func mutate(t *testing.T, change func(p *inventory.Permissions, n *inventory.PermissionNotes)) error {
	t.Helper()
	inv, p, n := embedded(t)
	change(p, n)
	return inv.CheckPermissions(p, n, vendored())
}

func TestCheckPermissions_Refusals(t *testing.T) {
	cases := map[string]struct {
		change func(p *inventory.Permissions, n *inventory.PermissionNotes)
		want   string
	}{
		"another release":         {func(p *inventory.Permissions, _ *inventory.PermissionNotes) { p.Arcane = "v0.0.1" }, `generated from Arcane "v0.0.1"`},
		"an action without entry": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) { delete(p.Actions, "container.list") }, "has no entry for container.list"},
		"a stale entry": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			p.Actions["ghost.get"] = p.Actions["container.list"]
		}, "entry for ghost.get, which is no catalog action"},
		"other routes": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["container.list"]
			a.Routes = []string{"list-images"}
			p.Actions["container.list"] = a
		}, "container.list names routes [list-images], the catalog's are [list-containers]"},
		"sources and routes apart": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["container.list"]
			a.Sources = nil
			p.Actions["container.list"] = a
		}, "container.list has 0 sources for 1 routes"},
		"a source that is no file:line": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["container.list"]
			a.Sources = []string{"module.go"}
			p.Actions["container.list"] = a
		}, `has source "module.go"`},
		"values without an argument": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["container.lifecycle"]
			a.Argument = ""
			p.Actions["container.lifecycle"] = a
		}, "container.lifecycle has values but no argument"},
		"an argument on a public action": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["auth.login"]
			a.Argument, a.Values = "action", map[string][]string{"x": {"a"}, "y": {"b"}}
			p.Actions["auth.login"] = a
		}, "auth.login has access public and an argument that chooses its permission"},
		"a value without permissions": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			p.Actions["container.lifecycle"].Values["kill"] = nil
		}, "the permissions of container.lifecycle for action=kill are empty or not sorted"},
		"a value's permissions out of order": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			p.Actions["container.lifecycle"].Values["kill"] = []string{"containers:stop", "containers:kill"}
		}, "the permissions of container.lifecycle for action=kill are empty or not sorted"},
		"every value needing the same": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["container.lifecycle"]
			a.Permissions = []string{"containers:kill"}
			for v := range a.Values {
				a.Values[v] = []string{"containers:kill"}
			}
			p.Actions["container.lifecycle"] = a
		}, "container.lifecycle chooses its permission by action, but every value needs the same"},
		"permissions that are not the values' union": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["container.lifecycle"]
			a.Permissions = []string{"containers:kill", "containers:pause"}
			p.Actions["container.lifecycle"] = a
		}, "container.lifecycle lists permissions [containers:kill containers:pause], its values need"},
		"values the operation does not allow": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			p.Actions["container.lifecycle"].Values["explode"] = []string{"containers:kill"}
		}, "operation container-action allows [kill pause restart start stop unpause]"},
		"an argument the operation does not take": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["container.lifecycle"]
			a.Argument = "mode"
			p.Actions["container.lifecycle"] = a
		}, "chooses its permission by mode, which operation container-action takes as no argument with listed values"},
		"permission class without permissions": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["container.list"]
			a.Permissions = nil
			p.Actions["container.list"] = a
		}, "container.list has access permission and names none"},
		"public with permissions": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["auth.login"]
			a.Permissions = []string{"users:list"}
			p.Actions["auth.login"] = a
		}, "auth.login has access public and names permissions [users:list]"},
		"an unknown access": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["container.list"]
			a.Access = "everyone"
			p.Actions["container.list"] = a
		}, `has access "everyone"`},
		"unsorted permissions": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["container.list"]
			a.Permissions = []string{"containers:read", "containers:list"}
			p.Actions["container.list"] = a
		}, "the permissions of container.list are not sorted"},
		"an unknown permission": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["container.list"]
			a.Permissions = []string{"containers:fly"}
			p.Actions["container.list"] = a
		}, `container.list needs "containers:fly"`},
		"public against the document": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["auth.login"]
			a.Access = inventory.AccessAuthenticated
			p.Actions["auth.login"] = a
		}, "declares operation login public=true"},
		"not public against the document": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["auth.me"]
			a.Access = inventory.AccessPublic
			p.Actions["auth.me"] = a
		}, "declares operation get-current-user public=false"},
		"an extra route's access": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["container.logs"]
			a.Access = inventory.AccessAdmin
			p.Actions["container.logs"] = a
		}, `extra-routes.yaml declares "containers:logs" for ws-container-logs`},
		"an extra route's permission": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["container.logs"]
			a.Permissions = []string{"containers:read"}
			p.Actions["container.logs"] = a
		}, `extra-routes.yaml declares "containers:logs" for ws-container-logs`},
		"a scope that is neither": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			p.Vocabulary["users:list"] = inventory.PermissionInfo{Scope: "env", Roles: []string{"role_admin"}}
		}, `"users:list" has scope "env"`},
		"unsorted roles": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			p.Vocabulary["users:list"] = inventory.PermissionInfo{Scope: "global", Roles: []string{"role_viewer", "role_admin"}}
		}, `the roles of "users:list" are not sorted`},
		"admin without a permission": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			p.Vocabulary["users:list"] = inventory.PermissionInfo{Scope: "global", Roles: []string{"role_viewer"}}
		}, `role_admin, which holds every permission, does not hold "users:list"`},
		"a global permission with resource types": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			p.Vocabulary["users:list"] = inventory.PermissionInfo{Scope: "global", Roles: []string{"role_admin"}, ResourceTypes: []string{"project"}}
		}, `"users:list" is global, yet lists resource types [project]`},
		"an unknown resource type": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			info := p.Vocabulary["containers:list"]
			info.ResourceTypes = []string{"container", "pod"}
			p.Vocabulary["containers:list"] = info
		}, `"containers:list" lists resource type "pod"`},
		"no vocabulary": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			p.Vocabulary = nil
		}, "no permission vocabulary"},
		"a global that is not the routes'": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["container.list"]
			a.Global = []string{"containers:list"}
			p.Actions["container.list"] = a
		}, "container.list has global [containers:list], its routes make [] global-only"},
		"a global left out": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["swarm.node_identity"]
			a.Global = nil
			p.Actions["swarm.node_identity"] = a
		}, "swarm.node_identity has global [], its routes make [swarm:read] global-only"},
		"an unknown credential": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["container.list"]
			a.Credentials = []string{"api_key", "cookie", "environment_token", "session"}
			p.Actions["container.list"] = a
		}, `container.list has credential "cookie"`},
		"unsorted credentials": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["container.list"]
			a.Credentials = []string{"session", "api_key", "environment_token"}
			p.Actions["container.list"] = a
		}, "the credentials of container.list are not sorted and unique"},
		"credentials twice": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["container.list"]
			a.Credentials = []string{"api_key", "api_key", "session"}
			p.Actions["container.list"] = a
		}, "the credentials of container.list are not sorted and unique"},
		"public with credentials": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["auth.login"]
			a.Credentials = []string{"session"}
			p.Actions["auth.login"] = a
		}, "auth.login has access public and credentials [session]"},
		"no credentials": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["container.list"]
			a.Credentials = nil
			p.Actions["container.list"] = a
		}, "container.list has access permission and credentials []"},
		"an API key on a session-only operation": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["passkey.list"]
			a.Credentials = []string{"api_key", "session"}
			p.Actions["passkey.list"] = a
		}, "the OpenAPI document gives operation list-my-passkeys BearerAuth only (a session)"},
		"no API key where the document takes one": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["container.list"]
			a.Credentials = []string{"session"}
			p.Actions["container.list"] = a
		}, "the OpenAPI document lets operation list-containers take an API key"},
		"less than Echo's AuthMiddleware takes": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["container.logs"]
			a.Credentials = []string{"api_key"}
			p.Actions["container.logs"] = a
		}, "Arcane's Echo AuthMiddleware takes [api_key environment_token session] on extra route ws-container-logs"},
		"an environment token on an admin action": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["role.create"]
			a.Credentials = inventory.Credentials
			p.Actions["role.create"] = a
		}, "role.create has credentials [api_key environment_token session]: an environment token is listed exactly when it can succeed"},
		"no environment token where it can succeed": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["container.list"]
			a.Credentials = []string{"api_key", "session"}
			p.Actions["container.list"] = a
		}, "container.list has credentials [api_key session]: an environment token is listed exactly when it can succeed"},
		"an environment token on an extra admin route": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["diagnostics.server_logs"]
			a.Credentials = inventory.Credentials
			p.Actions["diagnostics.server_logs"] = a
		}, "of which [api_key session] can succeed"},
		"credentials a note does not narrow to": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["notification.dispatch"]
			a.Credentials = []string{"api_key", "environment_token"}
			p.Actions["notification.dispatch"] = a
		}, "notification.dispatch has credentials [api_key environment_token], its note narrows them to [environment_token]"},
		"a note for no action": {func(_ *inventory.Permissions, n *inventory.PermissionNotes) {
			n.Notes = append(n.Notes, inventory.PermissionNote{Action: "ghost.get", Note: "x", Sources: []string{"backend/a.go:1"}})
		}, `a note for "ghost.get"`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			err := mutate(t, c.change)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v\nwant %q", err, c.want)
			}
		})
	}
}

// whole_environment is refused on a note whose action no resource-scoped
// grant can reach: a global permission, an environment permission without
// resource types, or one the action resolves globally.
func TestCheckPermissions_WholeEnvironment(t *testing.T) {
	cases := map[string]struct {
		change func(p *inventory.Permissions, n *inventory.PermissionNotes)
		want   string
	}{
		"whole_environment where no resource grant reaches": {func(_ *inventory.Permissions, n *inventory.PermissionNotes) {
			n.Notes = append(n.Notes, inventory.PermissionNote{Action: "user.list", Note: "x", Sources: []string{"backend/a.go:1"}, WholeEnvironment: true})
		}, `the note of "user.list" sets whole_environment, but no permission of the action can be granted on one resource`},
		"whole_environment on an environment permission without resource types": {func(_ *inventory.Permissions, n *inventory.PermissionNotes) {
			n.Notes = append(n.Notes, inventory.PermissionNote{Action: "system.prune_all", Note: "x", Sources: []string{"backend/a.go:1"}, WholeEnvironment: true})
		}, `the note of "system.prune_all" sets whole_environment`},
		"whole_environment on a permission resolved globally": {func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
			a := p.Actions["container.counts"]
			a.Global = slices.Clone(a.Permissions)
			p.Actions["container.counts"] = a
		}, `the note of "container.counts" sets whole_environment`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			err := mutate(t, c.change)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v\nwant %q", err, c.want)
			}
		})
	}
}

func TestCheckPermissions_ExtraRouteWithoutPermission(t *testing.T) {
	inv, p, n := embedded(t)
	for i := range inv.Extra {
		if inv.Extra[i].ID == "ws-container-logs" {
			inv.Extra[i].Permission = " "
		}
	}
	err := inv.CheckPermissions(p, n, vendored())
	if err == nil || !strings.Contains(err.Error(), "extra-routes.yaml: ws-container-logs declares no permission") {
		t.Errorf("err = %v", err)
	}
}

func TestCheckPermissions_NilNotes(t *testing.T) {
	inv, p, _ := embedded(t)
	// Without the notes, only the entries a note narrows are refused.
	err := inv.CheckPermissions(p, nil, vendored())
	if err == nil || err.Error() != "permissions.yaml: notification.dispatch has credentials [environment_token], the OpenAPI document lets operation dispatch-notification take an API key\n"+
		"permissions.yaml: swarm_node.agent_deployment_create has credentials [api_key session]: an environment token is listed exactly when it can succeed (on operation get-swarm-node-agent-deployment: not with admin, a global permission or a global-only grant)" {
		t.Errorf("without notes: %v", err)
	}
}

func TestPermissionNotes_Check_Refusals(t *testing.T) {
	actions := map[string]bool{"a.get": true, "b.get": true}
	src := []string{"backend/a.go:1"}
	cases := map[string]struct {
		notes inventory.PermissionNotes
		want  string
	}{
		"an unknown action":              {inventory.PermissionNotes{Notes: []inventory.PermissionNote{{Action: "c.get", Note: "x", Sources: src}}}, `a note for "c.get", which is no catalog action`},
		"two notes":                      {inventory.PermissionNotes{Notes: []inventory.PermissionNote{{Action: "a.get", Note: "x", Sources: src}, {Action: "a.get", Note: "y", Sources: src}}}, `two notes for "a.get"`},
		"a semicolon":                    {inventory.PermissionNotes{Notes: []inventory.PermissionNote{{Action: "a.get", Note: "x; y", Sources: src}}}, `the note of "a.get" has a semicolon (D47)`},
		"not ASCII":                      {inventory.PermissionNotes{Notes: []inventory.PermissionNote{{Action: "a.get", Note: "caf\u00e9", Sources: src}}}, "is not printable ASCII"},
		"a control":                      {inventory.PermissionNotes{Notes: []inventory.PermissionNote{{Action: "a.get", Note: "a\nb", Sources: src}}}, "is not printable ASCII"},
		"a tilde is fine but DEL is not": {inventory.PermissionNotes{Notes: []inventory.PermissionNote{{Action: "a.get", Note: "~\x7f", Sources: src}}}, "is not printable ASCII"},
		"empty":                          {inventory.PermissionNotes{Notes: []inventory.PermissionNote{{Action: "a.get", Note: " ", Sources: src}}}, "is empty"},
		"no source":                      {inventory.PermissionNotes{Notes: []inventory.PermissionNote{{Action: "a.get", Note: "x"}}}, `the note of "a.get" cites no source`},
		"a bad source":                   {inventory.PermissionNotes{Notes: []inventory.PermissionNote{{Action: "a.get", Note: "x", Sources: []string{"backend/a.go"}}}}, `cites "backend/a.go"`},
		"a line zero":                    {inventory.PermissionNotes{Notes: []inventory.PermissionNote{{Action: "a.get", Note: "x", Sources: []string{"backend/a.go:0"}}}}, `cites "backend/a.go:0"`},
		"outside Arcane":                 {inventory.PermissionNotes{Notes: []inventory.PermissionNote{{Action: "a.get", Note: "x", Sources: []string{"frontend/a.go:3"}}}}, `cites "frontend/a.go:3"`},
		"a source twice":                 {inventory.PermissionNotes{Notes: []inventory.PermissionNote{{Action: "a.get", Note: "x", Sources: []string{"backend/a.go:1", "backend/a.go:1"}}}}, "cites backend/a.go:1 twice"},
		"review no reason":               {inventory.PermissionNotes{Reviewed: []inventory.ReviewedSites{{Sources: src}}}, "reviewed entry 1 has no reason"},
		"review no source":               {inventory.PermissionNotes{Reviewed: []inventory.ReviewedSites{{Reason: "r"}}}, "reviewed entry 1 cites no source"},
		"reviewed twice":                 {inventory.PermissionNotes{Reviewed: []inventory.ReviewedSites{{Sources: src, Reason: "r"}, {Sources: src, Reason: "s"}}}, "backend/a.go:1 is reviewed twice"},
		"a middleware twice":             {inventory.PermissionNotes{Middlewares: []inventory.ReviewedMiddleware{{Name: "m", Reason: "r"}, {Name: "m", Reason: "r"}}}, `middleware "m" is reviewed twice`},
		"a middleware without a reason":  {inventory.PermissionNotes{Middlewares: []inventory.ReviewedMiddleware{{Name: "m"}}}, `middleware "m" needs a name and a reason`},
		"a middleware without a name":    {inventory.PermissionNotes{Middlewares: []inventory.ReviewedMiddleware{{Name: " ", Reason: "r"}}}, `needs a name and a reason`},
		"an unknown narrowed credential": {inventory.PermissionNotes{Notes: []inventory.PermissionNote{{Action: "a.get", Note: "x", Sources: src, Credentials: []string{"cookie"}}}}, `narrows to credential "cookie"`},
		"unsorted narrowed credentials":  {inventory.PermissionNotes{Notes: []inventory.PermissionNote{{Action: "a.get", Note: "x", Sources: src, Credentials: []string{"session", "api_key"}}}}, `the credentials of the note of "a.get" are not sorted`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			err := c.notes.Check(actions)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v\nwant %q", err, c.want)
			}
		})
	}
	ok := inventory.PermissionNotes{
		Notes:       []inventory.PermissionNote{{Action: "a.get", Note: "Printable ~ text, with (parentheses) and: colons.", Sources: []string{"backend/a.go:1", "types/b/c.go:22"}}, {Action: "b.get", Note: "x", Sources: src}},
		Reviewed:    []inventory.ReviewedSites{{Sources: []string{"backend/c.go:9"}, Reason: "r"}},
		Middlewares: []inventory.ReviewedMiddleware{{Name: "m", Reason: "r"}},
	}
	if err := ok.Check(actions); err != nil {
		t.Errorf("a good file: %v", err)
	}
}

func TestPermissionNotes_CredentialsOf(t *testing.T) {
	n := &inventory.PermissionNotes{Notes: []inventory.PermissionNote{
		{Action: "a.get", Note: "A"},
		{Action: "b.get", Note: "B", Credentials: []string{"session"}},
		// credentials: [] in the YAML: an empty list, not a narrowing to
		// no credential at all (callers narrow on any non-nil list).
		{Action: "d.get", Note: "D", Credentials: []string{}},
	}}
	if got := n.CredentialsOf("b.get"); strings.Join(got, " ") != "session" {
		t.Errorf("b.get: %v", got)
	}
	if got := n.CredentialsOf("a.get"); got != nil {
		t.Errorf("a.get (a note that narrows nothing): %v", got)
	}
	if got := n.CredentialsOf("d.get"); got != nil {
		t.Errorf("d.get (an empty credentials list narrows nothing): %#v", got)
	}
	if got := n.CredentialsOf("c.get"); got != nil {
		t.Errorf("c.get (no note): %v", got)
	}
	var none *inventory.PermissionNotes
	if got := none.CredentialsOf("a.get"); got != nil {
		t.Errorf("no notes: %v", got)
	}
}

func TestEnvironmentTokenFails(t *testing.T) {
	vocab := map[string]inventory.PermissionInfo{"a:read": {Scope: inventory.ScopeEnvironment}, "b:read": {Scope: inventory.ScopeGlobal}}
	cases := map[string]struct {
		a    inventory.ActionAccess
		want bool
	}{
		"an environment permission":       {inventory.ActionAccess{Access: inventory.AccessPermission, Permissions: []string{"a:read"}}, false},
		"authenticated":                   {inventory.ActionAccess{Access: inventory.AccessAuthenticated}, false},
		"admin":                           {inventory.ActionAccess{Access: inventory.AccessAdmin}, true},
		"a global permission":             {inventory.ActionAccess{Access: inventory.AccessPermission, Permissions: []string{"a:read", "b:read"}}, true},
		"a global-only grant":             {inventory.ActionAccess{Access: inventory.AccessPermission, Permissions: []string{"a:read"}, Global: []string{"a:read"}}, true},
		"a permission without vocabulary": {inventory.ActionAccess{Access: inventory.AccessPermission, Permissions: []string{"c:read"}}, true},
	}
	for name, c := range cases {
		if got := inventory.EnvironmentTokenFails(c.a, vocab); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	all := inventory.Credentials
	if got := inventory.UsableCredentials(all, cases["admin"].a, vocab); strings.Join(got, " ") != "api_key session" || len(all) != 3 {
		t.Errorf("admin: %v (all %v)", got, all)
	}
	if got := inventory.UsableCredentials(all, cases["authenticated"].a, vocab); strings.Join(got, " ") != "api_key environment_token session" {
		t.Errorf("authenticated: %v", got)
	}
}

func TestGlobalOnly(t *testing.T) {
	inv, p, _ := embedded(t)
	if got := inv.GlobalOnly([]string{"swarm:read"}, []string{"get-swarm-node-identity"}, p.Vocabulary); strings.Join(got, " ") != "swarm:read" {
		t.Errorf("an environment permission on a path without an environment: %v", got)
	}
	if got := inv.GlobalOnly([]string{"containers:list"}, []string{"list-containers"}, p.Vocabulary); got != nil {
		t.Errorf("on /agents/{id}/containers: %v", got)
	}
	if got := inv.GlobalOnly([]string{"users:list"}, []string{"get-swarm-node-identity"}, p.Vocabulary); got != nil {
		t.Errorf("a global permission: %v", got)
	}
	if got := inv.GlobalOnly([]string{"containers:logs"}, []string{"ws-container-logs"}, p.Vocabulary); got != nil {
		t.Errorf("an extra route under an environment: %v", got)
	}
	// authz.EnvIDFromPath: /agents/{id} itself names no environment.
	if got := inv.GlobalOnly([]string{"containers:list"}, []string{"getEnvironment"}, p.Vocabulary); strings.Join(got, " ") != "containers:list" {
		t.Errorf("on /agents/{id}: %v", got)
	}
	if got := inv.GlobalOnly([]string{"containers:list"}, []string{"no-such-route"}, p.Vocabulary); strings.Join(got, " ") != "containers:list" {
		t.Errorf("an unknown route (no path): %v", got)
	}
}

func TestPermissionNotes_Lookups(t *testing.T) {
	n := inventory.PermissionNotes{
		Notes:       []inventory.PermissionNote{{Action: "a.get", Note: "A", Sources: []string{"backend/a.go:1", "backend/s.go:2"}}, {Action: "b.get", Note: "B", Sources: []string{"backend/s.go:2"}}},
		Reviewed:    []inventory.ReviewedSites{{Sources: []string{"backend/r.go:3"}, Reason: "r"}, {Sources: []string{"backend/s.go:2"}, Reason: "s"}},
		Middlewares: []inventory.ReviewedMiddleware{{Name: "m", Reason: "r"}},
	}
	if n.NoteOf("b.get") != "B" || n.NoteOf("c.get") != "" {
		t.Error("NoteOf")
	}
	if !n.Middleware("m") || n.Middleware("x") {
		t.Error("Middleware")
	}
	cited := n.Cited()
	if got := strings.Join(cited["backend/s.go:2"], ", "); got != "the note of a.get, the note of b.get, reviewed entry 2" {
		t.Errorf("cited s.go:2 by %q", got)
	}
	if got := strings.Join(cited["backend/r.go:3"], ", "); got != "reviewed entry 1" {
		t.Errorf("cited r.go:3 by %q", got)
	}
	if len(cited) != 3 {
		t.Errorf("cited %v", cited)
	}
}

func TestParsePermissionFiles_Refusals(t *testing.T) {
	if _, err := inventory.ParsePermissions([]byte("actions: [")); err == nil || !strings.Contains(err.Error(), "permissions.yaml") {
		t.Errorf("bad YAML: %v", err)
	}
	dup := "arcane: v1\nactions:\n  a.get: {access: public}\n  a.get: {access: admin}\n"
	if _, err := inventory.ParsePermissions([]byte(dup)); err == nil || !strings.Contains(err.Error(), "already defined") {
		t.Errorf("an action given twice: %v", err)
	}
	if _, err := inventory.ParsePermissionNotes([]byte("notes: []\nextra: 1\n")); err == nil || !strings.Contains(err.Error(), "permission-notes.yaml") {
		t.Errorf("an unknown field: %v", err)
	}
}

func TestExtraAccess(t *testing.T) {
	cases := map[string][2]string{
		"admin":           {inventory.AccessAdmin, ""},
		"authenticated":   {inventory.AccessAuthenticated, ""},
		"public":          {inventory.AccessPublic, ""},
		"containers:logs": {inventory.AccessPermission, "containers:logs"},
	}
	for in, want := range cases {
		if a, p := inventory.ExtraAccess(in); a != want[0] || p != want[1] {
			t.Errorf("ExtraAccess(%q) = %q %q", in, a, p)
		}
	}
}

func TestActionRoutes_SortedPerAction(t *testing.T) {
	inv, _, _ := embedded(t)
	routes := inv.ActionRoutes()
	if got := strings.Join(routes["diagnostics.server_logs"], " "); got != "ws-diagnostics-logs-stream" {
		t.Errorf("an extra route's action: server_logs routes %q", got)
	}
	if got := strings.Join(routes["container.list"], " "); got != "list-containers" {
		t.Errorf("container.list routes %q", got)
	}
	if _, ok := routes["agent-event-ingest"]; ok {
		t.Error("an allowlisted route is an action")
	}
}

// An operation without a mapping (LoadFrom refuses one, so only a hand-made
// inventory has it) is no action's route.
func TestActionRoutes_SkipsAnUnmappedOperation(t *testing.T) {
	inv, _, _ := embedded(t)
	delete(inv.Mappings, "list-containers")
	routes := inv.ActionRoutes()
	if _, ok := routes["container.list"]; ok {
		t.Error("an unmapped operation gave an action")
	}
	if got := strings.Join(routes["container.get"], " "); got != "get-container" {
		t.Errorf("container.get routes %q", got)
	}
}

// An argument may choose the permissions of an admin action as of one that
// needs a permission; an extra route has no operation whose enum the values
// are held to.
func TestCheckPermissions_ArgumentOnAdminAndExtraRoute(t *testing.T) {
	inv, p, n := embedded(t)
	for _, id := range []string{"backup.discover", "container.logs"} {
		a := p.Actions[id]
		a.Argument, a.Values = "mode", map[string][]string{"a": a.Permissions, "b": {"zz:other"}}
		p.Actions[id] = a
	}
	err := inv.CheckPermissions(p, n, vendored())
	if err == nil {
		t.Fatal("no error")
	}
	got := err.Error()
	for _, want := range []string{
		"backup.discover lists permissions [system-backups:update], its values need [system-backups:update zz:other]",
		"backup.discover chooses its permission by mode, which operation discover-system-backups takes as no argument",
		"container.logs lists permissions [containers:logs], its values need [containers:logs zz:other]",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"backup.discover has access admin and an argument", "container.logs chooses its permission by mode"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("%q in\n%s", unwanted, got)
		}
	}
}
