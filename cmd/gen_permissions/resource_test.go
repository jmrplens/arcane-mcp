// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/cmd/internal/arcanescan"
	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
)

// The resource types a resource-scoped grant can carry a permission on
// (Arcane v3.2.0, the dumper's ResourceTypesForPermission) reach
// permissions.yaml's vocabulary and the Go table, and only where Arcane
// gives some.
func TestResourceTypes_VocabularyAndTable(t *testing.T) {
	v := vocabulary(&arcanescan.Vocabulary{
		Permissions: []arcanescan.VocabPermission{
			{Name: "containers:read", Scope: "env", ResourceTypes: []string{"container", "project"}},
			{Name: "users:list", Scope: "global"},
		},
		Roles: map[string][]string{"role_admin": {"containers:read", "users:list"}},
	})
	if got := v["containers:read"].ResourceTypes; !slices.Equal(got, []string{"container", "project"}) {
		t.Errorf("containers:read resource types %v", got)
	}
	if got := v["users:list"].ResourceTypes; got != nil {
		t.Errorf("users:list resource types %v", got)
	}
	src, err := renderTable(&inventory.Permissions{Arcane: "v3.2.0", Vocabulary: v, Actions: map[string]inventory.ActionAccess{}}, &inventory.PermissionNotes{})
	if err != nil {
		t.Fatalf("renderTable: %v", err)
	}
	table := string(src)
	if !strings.Contains(table, `{Name: permContainersRead, Scope: "environment", Roles: []string{"role_admin"}, ResourceTypes: []string{"container", "project"}}`) {
		t.Errorf("the table entry of containers:read:\n%s", table)
	}
	if !strings.Contains(table, `{Name: permUsersList, Scope: "global", Roles: []string{"role_admin"}}`) {
		t.Errorf("a permission without resource types lists none:\n%s", table)
	}
}
