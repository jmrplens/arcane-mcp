// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

var (
	allCredentials = []string{toolutil.CredentialAPIKey, toolutil.CredentialEnvironmentToken, toolutil.CredentialSession}
	userKeyCreds   = []string{toolutil.CredentialAPIKey, toolutil.CredentialSession}
)

func envPerm(name string, roles ...string) toolutil.Permission {
	return toolutil.Permission{Name: name, Scope: "environment", Resolved: toolutil.ResolvedEnvironment, Roles: roles}
}

func globalPerm(name string, roles ...string) toolutil.Permission {
	return toolutil.Permission{Name: name, Scope: "global", Resolved: toolutil.ResolvedGlobal, Roles: roles}
}

// envOnlyGlobally is an environment-scoped permission on a route whose path
// names no environment, which only a global grant satisfies.
func envOnlyGlobally(name string) toolutil.Permission {
	return toolutil.Permission{Name: name, Scope: "environment", Resolved: toolutil.ResolvedGlobal}
}

func TestAccess_SummaryLineTag(t *testing.T) {
	tests := []struct {
		name               string
		access             toolutil.Access
		summary, line, tag string
	}{
		{
			name:    "one permission in the environment",
			access:  toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{envPerm("containers:delete")}, Credentials: allCredentials},
			summary: "Needs the Arcane permission containers:delete in the environment it acts on.",
			tag:     "containers:delete",
		},
		{
			name:    "a global permission, no environment token implied",
			access:  toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{globalPerm("environments:create")}, Credentials: userKeyCreds},
			summary: "Needs the Arcane permission environments:create granted globally.",
			tag:     "environments:create (global)",
		},
		{
			name:    "an environment-scoped permission only a global grant satisfies",
			access:  toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{envOnlyGlobally("swarm:read")}, Credentials: userKeyCreds},
			summary: "Needs the Arcane permission swarm:read granted globally (its route names no environment, so a grant in one does not count).",
			tag:     "swarm:read (global)",
		},
		{
			name:    "two environment-scoped permissions only a global grant satisfies",
			access:  toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{envOnlyGlobally("a:x"), envOnlyGlobally("b:y")}, Credentials: userKeyCreds},
			summary: "Needs the Arcane permissions a:x and b:y granted globally (its route names no environment, so a grant in one does not count).",
			tag:     "a:x (global) + b:y (global)",
		},
		{
			name: "several permissions, in the environment and global",
			access: toolutil.Access{Class: toolutil.AccessPermission, Credentials: userKeyCreds, Permissions: []toolutil.Permission{
				envPerm("a:x"), envPerm("b:y"), envPerm("c:z"), globalPerm("d:w"), globalPerm("e:v"),
			}},
			summary: "Needs the Arcane permissions a:x, b:y and c:z in the environment it acts on and d:w and e:v granted globally.",
			tag:     "a:x + b:y + c:z + d:w (global) + e:v (global)",
		},
		{
			name:    "an environment-scoped permission without the environment token says so",
			access:  toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{envPerm("a:x")}, Credentials: userKeyCreds},
			summary: "Needs the Arcane permission a:x in the environment it acts on. Only a user API key or a logged-in session (ARCANE_USERNAME and ARCANE_PASSWORD) can run it.",
			tag:     "a:x, api key or session only",
		},
		{
			name:    "admin",
			access:  toolutil.Access{Class: toolutil.AccessAdmin, Permissions: []toolutil.Permission{globalPerm("roles:create")}, Credentials: userKeyCreds},
			summary: "Needs an Arcane global administrator.",
			tag:     "global admin",
		},
		{
			name:    "admin that a session alone runs",
			access:  toolutil.Access{Class: toolutil.AccessAdmin, Credentials: []string{toolutil.CredentialSession}},
			summary: "Needs an Arcane global administrator. Only a logged-in session (ARCANE_USERNAME and ARCANE_PASSWORD) can run it.",
			tag:     "global admin, session only",
		},
		{
			name:    "authenticated, every credential",
			access:  toolutil.Access{Class: toolutil.AccessAuthenticated, Credentials: allCredentials},
			summary: "Needs a signed-in Arcane caller, the route checks no permission.",
			tag:     "sign-in",
		},
		{
			name:    "authenticated, a session only, with a note",
			access:  toolutil.Access{Class: toolutil.AccessAuthenticated, Credentials: []string{toolutil.CredentialSession}, Note: "The handler checks more."},
			summary: "Needs a signed-in Arcane caller, the route checks no permission. Only a logged-in session (ARCANE_USERNAME and ARCANE_PASSWORD) can run it.",
			line:    "Needs a signed-in Arcane caller, the route checks no permission. Only a logged-in session (ARCANE_USERNAME and ARCANE_PASSWORD) can run it. The handler checks more.",
			tag:     "sign-in, session only, see note",
		},
		{
			name:    "authenticated, an environment token only",
			access:  toolutil.Access{Class: toolutil.AccessAuthenticated, Credentials: []string{toolutil.CredentialEnvironmentToken}},
			summary: "Needs a signed-in Arcane caller, the route checks no permission. Only an environment access token can run it.",
			tag:     "sign-in, environment token only",
		},
		{
			name:    "public, its note served",
			access:  toolutil.Access{Class: toolutil.AccessPublic, Note: "Takes a token in its parameters."},
			summary: "Needs no Arcane authentication.",
			line:    "Needs no Arcane authentication. Takes a token in its parameters.",
			tag:     "no auth, see note",
		},
		{
			name:   "no class: nothing served, not even the note",
			access: toolutil.Access{Note: "ignored"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.access.Summary(); got != tt.summary {
				t.Errorf("Summary =\n%q\nwant\n%q", got, tt.summary)
			}
			line := tt.line
			if line == "" {
				line = tt.summary
			}
			if got := tt.access.Line(); got != line {
				t.Errorf("Line =\n%q\nwant\n%q", got, line)
			}
			if got := tt.access.Tag(); got != tt.tag {
				t.Errorf("Tag = %q, want %q", got, tt.tag)
			}
		})
	}
}

func TestAccess_Roles(t *testing.T) {
	tests := []struct {
		name   string
		access toolutil.Access
		want   []string
	}{
		{"admin", toolutil.Access{Class: toolutil.AccessAdmin, Permissions: []toolutil.Permission{globalPerm("x:y", "role_admin", "role_editor")}}, []string{"role_admin"}},
		{"one permission", toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{envPerm("a:x", "role_admin", "role_viewer")}}, []string{"role_admin", "role_viewer"}},
		{"the roles that hold all", toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{
			envPerm("a:x", "role_admin", "role_editor", "role_viewer"), envPerm("b:y", "role_admin", "role_viewer"), envPerm("c:z", "role_admin", "role_deployer", "role_viewer"),
		}}, []string{"role_admin", "role_viewer"}},
		{"permission class without permissions", toolutil.Access{Class: toolutil.AccessPermission}, nil},
		{"authenticated", toolutil.Access{Class: toolutil.AccessAuthenticated, Permissions: []toolutil.Permission{envPerm("a:x", "role_admin")}}, nil},
		{"public", toolutil.Access{Class: toolutil.AccessPublic}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.access.Roles(); !slices.Equal(got, tt.want) {
				t.Errorf("Roles = %v, want %v", got, tt.want)
			}
		})
	}
}

// Roles is a copy: changing it changes nothing of the access.
func TestAccess_Roles_Copy(t *testing.T) {
	a := toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{envPerm("a:x", "role_admin", "role_viewer")}}
	a.Roles()[0] = "changed"
	if a.Permissions[0].Roles[0] != "role_admin" {
		t.Fatalf("Roles wrote through: %v", a.Permissions[0].Roles)
	}
}

// spell is how the dynamic surface spells an action it serves.
func spell(id string) string { return "`" + id + "`" }

func TestAccess_ForbiddenHint(t *testing.T) {
	tests := []struct {
		name    string
		access  toolutil.Access
		ref     func(string) string
		want    string
		notWant []string
	}{
		{
			name:   "permission, every credential",
			access: toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{envPerm("containers:delete", "role_admin", "role_editor")}, Credentials: allCredentials},
			ref:    spell,
			want: "x.y needs the Arcane permission containers:delete in the environment it acts on. Built-in roles that hold it: role_admin, role_editor." +
				" An Arcane administrator grants it to the user with a role assignment (`role.user_assignments_set`) or to a group of the user (`group.role_assignments_set`), and a scoped API key holds only its own list of permissions (`api_key.update`), within its user's." +
				" An environment access token holds the permissions of its own environment only.",
		},
		{
			name:   "permission, granting actions not served, no environment token, a note",
			access: toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{globalPerm("users:delete")}, Credentials: userKeyCreds, Note: "Deleting an administrator needs one."},
			ref:    func(string) string { return "" },
			want: "x.y needs the Arcane permission users:delete granted globally. Deleting an administrator needs one." +
				" An Arcane administrator grants it to the user with a role assignment or to a group of the user, and a scoped API key holds only its own list of permissions, within its user's.",
		},
		{
			name:   "two permissions",
			access: toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{envPerm("a:x", "role_admin", "role_editor"), envPerm("b:y", "role_admin")}, Credentials: allCredentials},
			ref:    func(string) string { return "" },
			want: "x.y needs the Arcane permissions a:x and b:y in the environment it acts on. Built-in roles that hold them all: role_admin." +
				" An Arcane administrator grants them to the user with a role assignment or to a group of the user, and a scoped API key holds only its own list of permissions, within its user's." +
				" An environment access token holds the permissions of its own environment only.",
		},
		{
			name:   "permission, a credential restriction",
			access: toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{envPerm("a:x")}, Credentials: []string{toolutil.CredentialEnvironmentToken}},
			ref:    spell,
			want: "x.y needs the Arcane permission a:x in the environment it acts on. Only an environment access token can run it." +
				" An Arcane administrator grants it to the user with a role assignment (`role.user_assignments_set`) or to a group of the user (`group.role_assignments_set`), and a scoped API key holds only its own list of permissions (`api_key.update`), within its user's." +
				" An environment access token holds the permissions of its own environment only.",
		},
		{
			name: "resource-scoped grants, on the environment's permissions only",
			access: toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{
				{Name: "containers:read", Scope: "environment", Resolved: toolutil.ResolvedEnvironment, ResourceTypes: []string{"container", "project"}},
				{Name: "images:commit", Scope: "environment", Resolved: toolutil.ResolvedEnvironment, ResourceTypes: []string{"image"}},
				{Name: "projects:list", Scope: "environment", Resolved: toolutil.ResolvedGlobal, ResourceTypes: []string{"project"}},
			}, Credentials: userKeyCreds},
			ref: func(string) string { return "" },
			want: "x.y needs the Arcane permissions containers:read and images:commit in the environment it acts on and projects:list granted globally (its route names no environment, so a grant in one does not count)." +
				" A role assignment scoped to one resource also counts, for that resource only: containers:read on a container or a project and images:commit on an image." +
				" An Arcane administrator grants them to the user with a role assignment or to a group of the user, and a scoped API key holds only its own list of permissions, within its user's.",
		},
		{
			name: "resource-scoped grants left out when the note needs the whole environment",
			access: toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{
				{Name: "containers:list", Scope: "environment", Resolved: toolutil.ResolvedEnvironment, ResourceTypes: []string{"container", "project"}},
			}, Credentials: userKeyCreds, Note: "Needs containers:list granted in the whole environment.", WholeEnvironment: true},
			ref: func(string) string { return "" },
			want: "x.y needs the Arcane permission containers:list in the environment it acts on. Only a user API key or a logged-in session (ARCANE_USERNAME and ARCANE_PASSWORD) can run it. Needs containers:list granted in the whole environment." +
				" An Arcane administrator grants it to the user with a role assignment or to a group of the user, and a scoped API key holds only its own list of permissions, within its user's.",
			notWant: []string{"scoped to one resource"},
		},
		{
			name:   "admin",
			access: toolutil.Access{Class: toolutil.AccessAdmin, Credentials: userKeyCreds},
			ref:    spell,
			want: "x.y needs an Arcane global administrator: a user holding every permission globally, as role_admin granted globally does." +
				" An Arcane administrator makes a user one by assigning role_admin globally, to the user (`role.user_assignments_set`) or to a group of the user (`group.role_assignments_set`), and a scoped API key passes only when its own list of permissions holds every permission globally too.",
		},
		{
			name:    "authenticated, a session only, a note",
			access:  toolutil.Access{Class: toolutil.AccessAuthenticated, Credentials: []string{toolutil.CredentialSession}, Note: "Only for the caller's own keys."},
			ref:     spell,
			want:    "x.y checks no permission on its route, so the refusal is its handler's. Only a logged-in session (ARCANE_USERNAME and ARCANE_PASSWORD) can run it. Only for the caller's own keys.",
			notWant: []string{"role_admin", "grants"},
		},
		{
			name:   "public",
			access: toolutil.Access{Class: toolutil.AccessPublic},
			ref:    spell,
			want:   "x.y needs no authentication, so the refusal is about what the call passed.",
		},
		{
			name:   "no class",
			access: toolutil.Access{Note: "ignored"},
			ref:    spell,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.access.ForbiddenHint("x.y", tt.ref)
			if got != tt.want {
				t.Errorf("ForbiddenHint =\n%q\nwant\n%q", got, tt.want)
			}
			for _, n := range tt.notWant {
				if strings.Contains(got, n) {
					t.Errorf("ForbiddenHint holds %q: %q", n, got)
				}
			}
		})
	}
}

// DescribeErrorWith answers a 403 with what the action needs, the granting
// actions spelled for the surface and dropped when not served, and a spec
// built outside the catalog with the generic hint.
func TestDescribeErrorWith_Forbidden(t *testing.T) {
	err := &arcane.APIError{Method: "DELETE", Path: "/agents/0/containers/c1", Status: http.StatusForbidden, Title: "Forbidden", Detail: "permission denied: containers:delete"}
	spec := &toolutil.ActionSpec{ID: "container.delete", Domain: "container", Action: "delete", Access: toolutil.Access{
		Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{envPerm("containers:delete", "role_admin")}, Credentials: allCredentials,
	}}
	served := func(id string) (*toolutil.ActionSpec, bool) { return nil, id == toolutil.GrantAction }
	tests := []struct {
		name    string
		spec    *toolutil.ActionSpec
		render  toolutil.RenderOptions
		want    []string
		notWant []string
	}{
		{"catalog action", spec, toolutil.RenderOptions{}, []string{
			"container.delete failed: arcane: DELETE /agents/0/containers/c1: 403 Forbidden: permission denied: containers:delete",
			"\nHint: Arcane refused this credential's access: container.delete needs the Arcane permission containers:delete in the environment it acts on. Built-in roles that hold it: role_admin.",
			"(`role.user_assignments_set`)", "(`api_key.update`)",
		}, nil},
		{"catalog action, the key action not served", spec, toolutil.RenderOptions{Lookup: served}, []string{"(`role.user_assignments_set`)"}, []string{"api_key.update"}},
		{"spec outside the catalog", &toolutil.ActionSpec{ID: "a.b"}, toolutil.RenderOptions{}, []string{
			"\nHint: Arcane refused this credential's access: the credential lacks the permission this action needs. An Arcane administrator can grant it through role assignments (`role.user_assignments_set`).",
		}, []string{"needs the Arcane"}},
		{"spec outside the catalog, nothing served", &toolutil.ActionSpec{ID: "a.b"}, toolutil.RenderOptions{Lookup: func(string) (*toolutil.ActionSpec, bool) { return nil, false }}, []string{
			"An Arcane administrator can grant it through role assignments.",
		}, []string{"user_assignments_set"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := toolutil.DescribeErrorWith(tt.spec, err, toolutil.ErrorHints{Render: tt.render})
			for _, w := range tt.want {
				if !strings.Contains(got, w) {
					t.Errorf("text lacks %q:\n%s", w, got)
				}
			}
			for _, n := range tt.notWant {
				if strings.Contains(got, n) {
					t.Errorf("text holds %q:\n%s", n, got)
				}
			}
		})
	}
}

// The individual description carries the access line, after the kind and
// before the related actions, and nothing for a spec without a class.
func TestActionDescription_Access(t *testing.T) {
	spec := &toolutil.ActionSpec{
		ID: "x.get", Domain: "x", Action: "get", Description: "Get x", RelatedActions: []string{"x.list"},
		Access: toolutil.Access{Class: toolutil.AccessPublic, Note: "Mind the note."},
	}
	want := "Get x. Read-only. Needs no Arcane authentication. Mind the note. Related: x.list."
	if got := toolutil.ActionDescription(spec, "confirm"); got != want {
		t.Errorf("ActionDescription =\n%q\nwant\n%q", got, want)
	}
	spec.Access = toolutil.Access{}
	if got := toolutil.ActionDescription(spec, "confirm"); got != "Get x. Read-only. Related: x.list." {
		t.Errorf("ActionDescription without access = %q", got)
	}
}

// The hint says Arcane refused the credential's access only when Arcane's
// words say so, wherever they are (problem detail, errors, the envelope's
// message, a raw body); a 403 for another reason gets what the action
// needs should the reason be access.
func TestDescribeErrorWith_Forbidden_AccessOrOtherReason(t *testing.T) {
	spec := &toolutil.ActionSpec{ID: "build.file_get", Domain: "build", Action: "file_get", Access: toolutil.Access{
		Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{envPerm("build-workspaces:manage")}, Credentials: allCredentials,
	}}
	const access = "\nHint: Arcane refused this credential's access: build.file_get needs"
	const other = "\nHint: Arcane gives its reason above. If the reason is access, build.file_get needs"
	tests := []struct {
		name string
		err  *arcane.APIError
		want string
	}{
		{"route permission", &arcane.APIError{Status: 403, Title: "Forbidden", Detail: "permission denied: build-workspaces:manage"}, access},
		{"global admin", &arcane.APIError{Status: 403, Title: "Forbidden", Detail: "permission denied: global admin required"}, access},
		{"remote environment proxy", &arcane.APIError{Status: 403, Message: "You don't have permission to perform this action on this environment"}, access},
		{"handler, in errors", &arcane.APIError{Status: 403, Title: "Forbidden", Errors: []arcane.ProblemDetail{{Message: "insufficient PRIVILEGE to modify this user"}}}, access},
		{"raw body", &arcane.APIError{Status: 403, Body: "permission denied"}, access},
		{"raw body ignored once parsed", &arcane.APIError{Status: 403, Title: "Forbidden", Body: "permission denied"}, other},
		{"gitops lifecycle", &arcane.APIError{Status: 403, Title: "Forbidden", Detail: "configuring a pre-deploy lifecycle hook requires the gitops:lifecycle permission"}, access},
		{"swarm join", &arcane.APIError{Status: 403, Title: "Forbidden", Detail: "swarm:join permission is required for every target environment"}, access},
		{"webhook", &arcane.APIError{Status: 403, Title: "Forbidden", Detail: "you do not have permission to run this webhook action"}, access},
		{"insufficient permissions", &arcane.APIError{Status: 403, Title: "Forbidden", Detail: "insufficient permissions"}, access},
		{"bare permission denied, in errors", &arcane.APIError{Status: 403, Title: "Forbidden", Errors: []arcane.ProblemDetail{{Message: "Permission denied"}}}, access},
		{"an OS refusal, then Arcane's", &arcane.APIError{Status: 403, Title: "Forbidden", Detail: "open x: permission denied (y), permission denied: projects:create"}, access},
		{"host directory not writable", &arcane.APIError{Status: 403, Title: "Forbidden", Detail: "Failed to create project: /app/data/projects/web: mkdir /app/data/projects/web: permission denied (projects directory /app/data/projects must be writable by uid 1000)"}, other},
		{"an OS refusal twice", &arcane.APIError{Status: 403, Title: "Forbidden", Detail: "open a: permission denied (x), open b: permission denied (y)"}, other},
		{"unknown upload kind", &arcane.APIError{Status: 403, Title: "Forbidden", Detail: "permission denied: unknown upload kind zip"}, other},
		{"upload kind not downloadable", &arcane.APIError{Status: 403, Title: "Forbidden", Detail: "permission denied: build-workspace uploads cannot be downloaded"}, other},
		{"path outside the workspace", &arcane.APIError{Status: 403, Title: "Forbidden", Detail: "path escapes the workspace"}, other},
		{"static key", &arcane.APIError{Status: 403, Title: "Forbidden", Detail: "static API keys cannot be updated"}, other},
		{"no words", &arcane.APIError{Status: 403}, other},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := toolutil.DescribeErrorWith(spec, tt.err, toolutil.ErrorHints{})
			if !strings.Contains(got, tt.want) {
				t.Errorf("text lacks %q:\n%s", tt.want, got)
			}
		})
	}
}
