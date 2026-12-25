// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcanescan

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// fakeAuthz is a pkg/authz with the functions the dumper calls and no
// dependency, so the dumper runs offline.
const fakeAuthz = `package authz

const (
	BuiltInRoleAdmin         = "role_admin"
	BuiltInRoleEditor        = "role_editor"
	BuiltInRoleNoShellEditor = "role_no_shell_editor"
	BuiltInRoleDeployer      = "role_deployer"
	BuiltInRoleMonitor       = "role_monitor"
	BuiltInRoleViewer        = "role_viewer"
	BuiltInRolePluginUser    = "role_plugin_user"

	PermPluginsList    = "containers:list"
	PermPluginsRead    = "containers:list"
	PermPluginsExecute = "containers:exec"
)

type PermissionCatalogAction struct{ Key, Permission, Label, Description string }

type PermissionCatalogResource struct {
	Key, Label, Scope string
	Actions           []PermissionCatalogAction
}

func PermissionCatalog() []PermissionCatalogResource {
	return []PermissionCatalogResource{
		{"users", "Users", "global", []PermissionCatalogAction{{Key: "list", Permission: "users:list"}}},
		{"containers", "Containers", "env", []PermissionCatalogAction{{Key: "list", Permission: "containers:list"}, {Key: "exec", Permission: "containers:exec"}}},
	}
}

func AllPermissions() []string                   { return []string{"users:list", "containers:list", "containers:exec"} }
func BuiltInEditorPermissions() []string         { return []string{"containers:list", "containers:exec"} }
func BuiltInNoShellEditorPermissions() []string  { return []string{"containers:list"} }
func BuiltInDeployerPermissions() []string       { return []string{"containers:list"} }
func BuiltInMonitorPermissions() []string        { return []string{"containers:list"} }
func BuiltInViewerPermissions() []string         { return []string{"users:list", "containers:list"} }

func ResourceTypesForPermission(perm string) []string {
	if perm == "containers:exec" {
		return []string{"container", "project"}
	}
	return nil
}
`

func TestLoadVocabulary_RunsTheDumperWithoutWritingTheCheckout(t *testing.T) {
	root := writeTree(t, map[string]string{
		"backend/go.mod":                   backendMod,
		"backend/pkg/authz/permissions.go": fakeAuthz,
	})
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")
	v, err := LoadVocabulary(context.Background(), "", root)
	if err != nil {
		t.Fatalf("LoadVocabulary: %v", err)
	}
	want := []VocabPermission{{"users:list", "global", nil}, {"containers:list", "env", nil}, {"containers:exec", "env", []string{"container", "project"}}}
	if !reflect.DeepEqual(v.Permissions, want) {
		t.Errorf("permissions %v, want %v", v.Permissions, want)
	}
	if len(v.Roles) != DumpedRoles || !slices.Equal(v.Roles["role_no_shell_editor"], []string{"containers:list"}) || len(v.Roles["role_admin"]) != 3 ||
		!slices.Equal(v.Roles["role_plugin_user"], []string{"containers:list", "containers:list", "containers:exec"}) {
		t.Errorf("roles %v", v.Roles)
	}
	entries, err := os.ReadDir(filepath.Join(root, "backend"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() == dumpPackage {
			t.Errorf("the dumper was written into the checkout")
		}
	}
}

// Arcane's main declares its backend as getarcane.dev/arcane/v3: the
// dumper imports pkg/authz under whatever path backend/go.mod declares.
func TestLoadVocabulary_TheModulePathOfTheCheckout(t *testing.T) {
	root := writeTree(t, map[string]string{
		"backend/go.mod":                   "module getarcane.dev/arcane/v3\n\ngo 1.21\n",
		"backend/pkg/authz/permissions.go": fakeAuthz,
	})
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")
	v, err := LoadVocabulary(context.Background(), "", root)
	if err != nil || len(v.Permissions) != 3 {
		t.Fatalf("LoadVocabulary: %v %v", v, err)
	}
}

func TestLoadVocabulary_Failures(t *testing.T) {
	if _, err := LoadVocabulary(context.Background(), "go", t.TempDir()); err == nil || !strings.Contains(err.Error(), "go.mod") {
		t.Errorf("without backend/go.mod: %v", err)
	}
	root := writeTree(t, map[string]string{"backend/go.mod": backendMod})
	t.Setenv("GOWORK", "off")
	_, err := LoadVocabulary(context.Background(), "go", root)
	if err == nil || !strings.Contains(err.Error(), "running the permission dumper") {
		t.Errorf("without pkg/authz: %v", err)
	}
	_, err = LoadVocabulary(context.Background(), filepath.Join(t.TempDir(), "no-go"), root)
	if err == nil {
		t.Error("a missing go command ran")
	}
}

func TestParseVocabulary(t *testing.T) {
	good := `{"permissions":[{"name":"a:b","scope":"env"},{"name":"c:d","scope":"global"}],"roles":{"role_admin":["a:b","c:d"]}}`
	v, err := ParseVocabulary([]byte(good))
	if err != nil || len(v.Permissions) != 2 {
		t.Fatalf("good: %v %v", v, err)
	}
	cases := map[string]string{
		"not json":         `{`,
		"no permission":    `{"permissions":[]}`,
		"listed twice":     `{"permissions":[{"name":"a","scope":"env"},{"name":"a","scope":"env"}]}`,
		"odd scope":        `{"permissions":[{"name":"a","scope":"org"}]}`,
		"global resource":  `{"permissions":[{"name":"a","scope":"global","resourceTypes":["project"]}]}`,
		"role holds other": `{"permissions":[{"name":"a","scope":"env"}],"roles":{"r":["a"],"s":["b"]}}`,
	}
	wants := map[string]string{
		"not json":         "output",
		"no permission":    "reported no permission",
		"listed twice":     "listed twice",
		"odd scope":        `has scope "org"`,
		"role holds other": `role s holds "b"`,
	}
	for name, in := range cases {
		if _, parseErr := ParseVocabulary([]byte(in)); parseErr == nil || !strings.Contains(parseErr.Error(), wants[name]) {
			t.Errorf("%s: %v", name, parseErr)
		}
	}
}

// exportMain stands in Arcane's CLI: `permissions -o <file>` writes the
// export, built only with the exclude_frontend tag as LoadExport asks.
const exportMain = `//go:build exclude_frontend

package main

import "os"

func main() {
	if len(os.Args) != 4 || os.Args[1] != "permissions" || os.Args[2] != "-o" {
		os.Exit(3)
	}
	if err := os.WriteFile(os.Args[3], []byte("{\"endpoints\":[]}\n"), 0o600); err != nil {
		os.Exit(4)
	}
}
`

func TestLoadExport_RunsArcanesCLI(t *testing.T) {
	root := writeTree(t, map[string]string{
		"backend/go.mod":             backendMod,
		"backend/cli/permissions.go": "package cli\n",
		"backend/cmd/main.go":        exportMain,
	})
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")
	data, err := LoadExport(context.Background(), "", root)
	if err != nil || string(data) != "{\"endpoints\":[]}\n" {
		t.Fatalf("LoadExport: %q, %v", data, err)
	}
	entries, err := os.ReadDir(filepath.Join(root, "backend"))
	if err != nil || len(entries) != 3 {
		t.Errorf("the checkout was written: %v %v", entries, err)
	}
}

func TestLoadExport_Failures(t *testing.T) {
	if _, err := LoadExport(context.Background(), "go", t.TempDir()); err == nil || !strings.Contains(err.Error(), "has no permission export") {
		t.Errorf("before Arcane v3: %v", err)
	}
	root := writeTree(t, map[string]string{
		"backend/go.mod":             backendMod,
		"backend/cli/permissions.go": "package cli\n",
		"backend/cmd/main.go":        "//go:build exclude_frontend\n\npackage main\n\nimport \"os\"\n\nfunc main() { os.Exit(2) }\n",
	})
	t.Setenv("GOWORK", "off")
	if _, err := LoadExport(context.Background(), "go", root); err == nil || !strings.Contains(err.Error(), "running Arcane's permission export") {
		t.Errorf("a CLI that fails: %v", err)
	}
	quiet := writeTree(t, map[string]string{
		"backend/go.mod":             backendMod,
		"backend/cli/permissions.go": "package cli\n",
		"backend/cmd/main.go":        "//go:build exclude_frontend\n\npackage main\n\nfunc main() {}\n",
	})
	if _, err := LoadExport(context.Background(), "go", quiet); err == nil || !strings.Contains(err.Error(), "Arcane's permission export") {
		t.Errorf("a CLI that writes nothing: %v", err)
	}
}
