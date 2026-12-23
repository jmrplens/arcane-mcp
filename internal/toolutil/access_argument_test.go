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

// lifecycle is an action whose action argument chooses the permission, as
// Arcane v3's merged container lifecycle operation.
func lifecycle() toolutil.Access {
	return toolutil.Access{
		Class:       toolutil.AccessPermission,
		Credentials: allCredentials,
		Permissions: []toolutil.Permission{
			envPerm("containers:kill", "role_admin", "role_editor"),
			envPerm("containers:pause", "role_admin", "role_deployer", "role_editor"),
			envPerm("containers:start", "role_admin", "role_deployer"),
		},
		Argument: "action",
		ByValue: []toolutil.ValuePermissions{
			{Value: "kill", Permissions: []string{"containers:kill"}},
			{Value: "pause", Permissions: []string{"containers:pause"}},
			{Value: "start", Permissions: []string{"containers:start"}},
			{Value: "unpause", Permissions: []string{"containers:pause"}},
		},
	}
}

func TestAccess_Argument_SummaryAndTag(t *testing.T) {
	a := lifecycle()
	if got, want := a.Summary(), "Needs the Arcane permission its action argument chooses, in the environment it acts on: containers:kill for kill, containers:pause for pause or unpause, containers:start for start."; got != want {
		t.Errorf("summary\n%q\nwant\n%q", got, want)
	}
	if got, want := a.Tag(), "containers:kill or containers:pause or containers:start (by action)"; got != want {
		t.Errorf("tag %q, want %q", got, want)
	}
	a.Note = "More."
	if got := a.Tag(); !strings.HasSuffix(got, "(by action), see note") {
		t.Errorf("tag with a note %q", got)
	}
}

// Where the values' permissions are not granted alike, each says where,
// and a value that needs two permissions names both.
func TestAccess_Argument_MixedPlaces(t *testing.T) {
	a := toolutil.Access{
		Class:       toolutil.AccessPermission,
		Credentials: userKeyCreds,
		Permissions: []toolutil.Permission{envPerm("projects:list"), globalPerm("settings:read"), envOnlyGlobally("swarm:read")},
		Argument:    "view",
		ByValue: []toolutil.ValuePermissions{
			{Value: "projects", Permissions: []string{"projects:list"}},
			{Value: "settings", Permissions: []string{"settings:read", "swarm:read"}},
		},
	}
	want := "Needs the Arcane permission its view argument chooses: projects:list in the environment it acts on for projects, settings:read and swarm:read granted globally (its route names no environment, so a grant in one does not count) for settings."
	if got := a.Summary(); got != want {
		t.Errorf("summary\n%q\nwant\n%q", got, want)
	}
	mixed := toolutil.Access{
		Class: toolutil.AccessPermission, Credentials: allCredentials,
		Permissions: []toolutil.Permission{envPerm("a:x"), globalPerm("b:y")}, Argument: "action",
		ByValue: []toolutil.ValuePermissions{{Value: "one", Permissions: []string{"a:x", "b:y"}}, {Value: "two", Permissions: []string{"a:x"}}},
	}
	if got := mixed.Summary(); !strings.Contains(got, "a:x and b:y in the environment it acts on or granted globally for one, a:x in the environment it acts on for two") {
		t.Errorf("a value granted in both places: %q", got)
	}
}

func TestAccess_ForValue(t *testing.T) {
	a := lifecycle()
	kill := a.ForValue("kill")
	if kill.Argument != "" || kill.ByValue != nil || len(kill.Permissions) != 1 || kill.Permissions[0].Name != "containers:kill" {
		t.Errorf("kill: %+v", kill)
	}
	if got := kill.Summary(); got != "Needs the Arcane permission containers:kill in the environment it acts on." {
		t.Errorf("kill summary %q", got)
	}
	if !slices.Equal(kill.Roles(), []string{"role_admin", "role_editor"}) {
		t.Errorf("kill roles %v", kill.Roles())
	}
	if got := a.ForValue("explode"); got.Argument != "action" || len(got.Permissions) != 3 {
		t.Errorf("an unknown value keeps every permission: %+v", got)
	}
	plain := toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{envPerm("x:y")}}
	if got := plain.ForValue("kill"); len(got.Permissions) != 1 || got.Argument != "" {
		t.Errorf("an access without an argument: %+v", got)
	}
	if !slices.Equal(a.Roles(), []string{"role_admin"}) {
		t.Errorf("the roles of every value: %v", a.Roles())
	}
}

func TestAccess_Argument_ForbiddenHint(t *testing.T) {
	got := lifecycle().ForbiddenHint("container.lifecycle", func(id string) string { return id })
	for _, want := range []string{
		"container.lifecycle needs the Arcane permission its action argument chooses, in the environment it acts on: containers:kill for kill",
		"Built-in roles that hold them all: role_admin.",
		"An Arcane administrator grants them",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("hint lacks %q:\n%s", want, got)
		}
	}
}

// A 403 names the permission of the value the call passed, the argument
// read from the call's arguments; without one, or with an unknown value, it
// names every value's.
func TestDescribeErrorWith_Forbidden_ValuePassed(t *testing.T) {
	err := &arcane.APIError{Method: "POST", Path: "/agents/0/containers/c1", Status: http.StatusForbidden, Title: "Forbidden", Detail: "permission denied: containers:kill"}
	spec := &toolutil.ActionSpec{ID: "container.lifecycle", Domain: "container", Action: "lifecycle", Access: lifecycle()}
	cases := []struct {
		name    string
		args    map[string]any
		want    string
		notWant string
	}{
		{"kill", map[string]any{"action": "kill", "containerId": "c1"}, "container.lifecycle needs the Arcane permission containers:kill in the environment it acts on. Built-in roles that hold it: role_admin, role_editor.", "for pause"},
		{"no argument", nil, "its action argument chooses", ""},
		{"an unknown value", map[string]any{"action": "explode"}, "its action argument chooses", ""},
		{"a value that is no string", map[string]any{"action": 3}, "its action argument chooses", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := toolutil.DescribeErrorWith(spec, err, toolutil.ErrorHints{Args: c.args})
			if !strings.Contains(got, c.want) || (c.notWant != "" && strings.Contains(got, c.notWant)) {
				t.Errorf("text:\n%s\nwant %q", got, c.want)
			}
		})
	}
	plain := &toolutil.ActionSpec{ID: "container.delete", Access: toolutil.Access{Class: toolutil.AccessPermission, Credentials: allCredentials, Permissions: []toolutil.Permission{envPerm("containers:delete")}}}
	if got := toolutil.DescribeErrorWith(plain, err, toolutil.ErrorHints{Args: map[string]any{"": "x"}}); !strings.Contains(got, "needs the Arcane permission containers:delete") {
		t.Errorf("an action without an argument: %s", got)
	}
}
