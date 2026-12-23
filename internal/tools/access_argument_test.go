// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tools

import (
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// argumentTable gives thing.list a permission its action argument chooses.
func argumentTable() *accessData {
	t := accessTable()
	t.Actions[2] = accessEntry{
		ID: "thing.list", Class: toolutil.AccessPermission, Permissions: []string{"things:read", "things:write"}, Credentials: allCredentials(),
		Argument: "action", Values: []accessValue{{Value: "look", Permissions: []string{"things:read"}}, {Value: "poke", Permissions: []string{"things:write"}}},
	}
	return t
}

func TestAttachAccess_Argument(t *testing.T) {
	specs := accessSpecs()
	if err := attachAccess(specs, argumentTable()); err != nil {
		t.Fatalf("attachAccess: %v", err)
	}
	a := specs[2].Access
	if a.Argument != "action" || len(a.ByValue) != 2 || a.ByValue[1].Value != "poke" || !slices.Equal(a.ByValue[1].Permissions, []string{"things:write"}) {
		t.Errorf("thing.list: %+v", a)
	}
}

func TestAttachAccess_ArgumentRefusals(t *testing.T) {
	cases := map[string]struct {
		edit func(*accessEntry)
		want string
	}{
		"values without an argument": {func(e *accessEntry) { e.Argument = "" }, "thing.list has values but no argument"},
		"one value":                  {func(e *accessEntry) { e.Values = e.Values[:1]; e.Permissions = []string{"things:read"} }, "thing.list chooses its permissions by action with 1 values"},
		"a value twice": {func(e *accessEntry) {
			e.Values = append(e.Values, accessValue{Value: "look", Permissions: []string{"things:read"}})
		}, "thing.list lists action=look twice"},
		"a value's permission the entry lacks": {func(e *accessEntry) { e.Values[1].Permissions = []string{"users:list"} }, `thing.list needs "users:list" for action=poke, which is none of its permissions`},
		"a permission no value needs":          {func(e *accessEntry) { e.Values[1].Permissions = []string{"things:read"} }, `thing.list lists "things:write", which no value of action needs`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			table := argumentTable()
			c.edit(&table.Actions[2])
			err := attachAccess(accessSpecs(), table)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v\nwant %q", err, c.want)
			}
		})
	}
}

// The catalog serves the merged lifecycle operations by argument value.
func TestAllSpecs_ArgumentAccess(t *testing.T) {
	specs, err := AllSpecs()
	if err != nil {
		t.Fatalf("AllSpecs: %v", err)
	}
	for _, s := range specs {
		if s.ID != "container.lifecycle" {
			continue
		}
		want := "Needs the Arcane permission its action argument chooses, in the environment it acts on: containers:kill for kill, containers:pause for pause or unpause, containers:restart for restart, containers:start for start, containers:stop for stop."
		if got := s.Access.Summary(); got != want {
			t.Errorf("container.lifecycle\n%q\nwant\n%q", got, want)
		}
		return
	}
	t.Fatal("container.lifecycle is not in the catalog")
}
