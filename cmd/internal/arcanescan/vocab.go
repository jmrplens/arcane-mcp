// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcanescan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Vocabulary is Arcane's permission vocabulary, as its own pkg/authz
// reports it.
type Vocabulary struct {
	// Permissions in Arcane's catalog order.
	Permissions []VocabPermission `json:"permissions"`
	// Roles are the built-in roles by ID, with the permissions each holds.
	Roles map[string][]string `json:"roles"`
}

// VocabPermission is one permission: its name, its scope as Arcane writes
// it (global or env) and, for an environment permission a resource-scoped
// grant can satisfy (Arcane v3.2.0, authz.ResourceTypesForPermission), the
// types of resource such a grant names (project, container, volume,
// network, image, gitops).
type VocabPermission struct {
	Name          string   `json:"name"`
	Scope         string   `json:"scope"`
	ResourceTypes []string `json:"resourceTypes,omitempty"`
}

// dumpPackage is the directory, inside Arcane's backend module, that the
// dumper is overlaid at: nothing is written there.
const dumpPackage = "zz_arcane_mcp_permdump"

// dumpSource is the program run inside Arcane's module. It imports only
// pkg/authz (under the module path backend/go.mod declares, which
// LoadVocabulary writes for authzImport: Arcane's main moved it from
// github.com/getarcaneapp/arcane/backend/v2 to getarcane.dev/arcane/v3) and
// maps each BuiltInRole* constant to the function that returns its
// permissions; Scan reports the constants, so a role added upstream fails
// the generator until it is mapped here. The plugin user (Arcane v3.5.0) has
// no such function: its list is repeated here (HandListedRoles) and held to
// the source by cmd/gen_permissions. Each permission carries the
// resource types ResourceTypesForPermission gives it. A checkout older than
// Arcane v3.5.0 fails to build the dumper.
const dumpSource = `package main

import (
	"encoding/json"
	"os"

	"ARCANE_BACKEND_MODULE/pkg/authz"
)

type permission struct {
	Name          string   ` + "`json:\"name\"`" + `
	Scope         string   ` + "`json:\"scope\"`" + `
	ResourceTypes []string ` + "`json:\"resourceTypes,omitempty\"`" + `
}

func main() {
	var out struct {
		Permissions []permission        ` + "`json:\"permissions\"`" + `
		Roles       map[string][]string ` + "`json:\"roles\"`" + `
	}
	for _, r := range authz.PermissionCatalog() {
		for _, a := range r.Actions {
			out.Permissions = append(out.Permissions, permission{Name: a.Permission, Scope: r.Scope, ResourceTypes: authz.ResourceTypesForPermission(a.Permission)})
		}
	}
	out.Roles = map[string][]string{
		authz.BuiltInRoleAdmin:         authz.AllPermissions(),
		authz.BuiltInRoleEditor:        authz.BuiltInEditorPermissions(),
		authz.BuiltInRoleNoShellEditor: authz.BuiltInNoShellEditorPermissions(),
		authz.BuiltInRoleDeployer:      authz.BuiltInDeployerPermissions(),
		authz.BuiltInRoleMonitor:       authz.BuiltInMonitorPermissions(),
		authz.BuiltInRoleViewer:        authz.BuiltInViewerPermissions(),
		authz.BuiltInRolePluginUser:    {authz.PermPluginsList, authz.PermPluginsRead, authz.PermPluginsExecute},
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		os.Exit(1)
	}
}
`

// authzImport stands in dumpSource for the import path of pkg/authz.
const authzImport = "ARCANE_BACKEND_MODULE/pkg/authz"

// DumpedRoles is the number of BuiltInRole* constants dumpSource maps.
const DumpedRoles = 7

// HandListedRoles are the ids of the roles whose permissions dumpSource
// lists itself, because pkg/authz has no function for them: each must equal
// the list Arcane's source writes (Result.RoleLists).
var HandListedRoles = []string{"role_plugin_user"}

// LoadVocabulary runs the dumper inside the backend module of the checkout
// at root, with go (the go command to use, "go" when empty). The program is
// given to go through -overlay, so the checkout is only read. It needs the
// module's dependencies, which go downloads as for any build.
func LoadVocabulary(ctx context.Context, goCmd, root string) (*Vocabulary, error) {
	if goCmd == "" {
		goCmd = "go"
	}
	backend, err := filepath.Abs(filepath.Join(root, "backend"))
	if err != nil {
		return nil, fmt.Errorf("arcanescan: %w", err)
	}
	module, err := modulePath(filepath.Join(backend, "go.mod"))
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "arcane-mcp-permdump-")
	if err != nil {
		return nil, fmt.Errorf("arcanescan: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	src := filepath.Join(tmp, "main.go")
	if err = os.WriteFile(src, []byte(strings.Replace(dumpSource, authzImport, module+"/pkg/authz", 1)), 0o600); err != nil {
		return nil, fmt.Errorf("arcanescan: %w", err)
	}
	overlay, err := json.Marshal(map[string]map[string]string{
		"Replace": {filepath.Join(backend, dumpPackage, "main.go"): src},
	})
	if err != nil {
		return nil, fmt.Errorf("arcanescan: %w", err)
	}
	overlayFile := filepath.Join(tmp, "overlay.json")
	if err = os.WriteFile(overlayFile, overlay, 0o600); err != nil {
		return nil, fmt.Errorf("arcanescan: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, goCmd, "run", "-overlay="+overlayFile, "./"+dumpPackage) //nolint:gosec // the go command and a fixed package of the checkout being read
	cmd.Dir = backend
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err = cmd.Run(); err != nil {
		return nil, fmt.Errorf("arcanescan: running the permission dumper in %s: %w\n%s", backend, err, strings.TrimSpace(stderr.String()))
	}
	return ParseVocabulary(stdout.Bytes())
}

// ParseVocabulary reads the dumper's output and checks it: every
// permission once, with scope global or env, and every role holding only
// permissions of the list.
func ParseVocabulary(data []byte) (*Vocabulary, error) {
	v := &Vocabulary{}
	if err := json.Unmarshal(data, v); err != nil {
		return nil, fmt.Errorf("arcanescan: the permission dumper's output: %w", err)
	}
	if len(v.Permissions) == 0 {
		return nil, errors.New("arcanescan: the permission dumper reported no permission")
	}
	known := map[string]bool{}
	for _, p := range v.Permissions {
		if known[p.Name] {
			return nil, fmt.Errorf("arcanescan: permission %q is listed twice", p.Name)
		}
		known[p.Name] = true
		if p.Scope != "global" && p.Scope != "env" {
			return nil, fmt.Errorf("arcanescan: permission %q has scope %q", p.Name, p.Scope)
		}
		if len(p.ResourceTypes) > 0 && p.Scope != "env" {
			return nil, fmt.Errorf("arcanescan: permission %q is global, yet a grant on a resource can satisfy it (%v)", p.Name, p.ResourceTypes)
		}
	}
	if err := checkRoles(v.Roles, known); err != nil {
		return nil, err
	}
	return v, nil
}

// checkRoles refuses a role that holds a permission not among known, the
// first by the role's name.
func checkRoles(roles map[string][]string, known map[string]bool) error {
	for _, r := range slices.Sorted(maps.Keys(roles)) {
		for _, p := range roles[r] {
			if !known[p] {
				return fmt.Errorf("arcanescan: role %s holds %q, which is no permission", r, p)
			}
		}
	}
	return nil
}

// LoadExport builds Arcane's own CLI from the checkout at root and runs its
// permission export (`arcane permissions`, Arcane v3 and later): every
// endpoint with the access its registration declares, as JSON. It builds
// the whole backend (without its web frontend, as Arcane's own builds do
// with -tags exclude_frontend), so it needs the module's dependencies and a
// few minutes. The output goes to a temporary file; the checkout is only
// read.
func LoadExport(ctx context.Context, goCmd, root string) ([]byte, error) {
	if goCmd == "" {
		goCmd = "go"
	}
	backend, err := filepath.Abs(filepath.Join(root, "backend"))
	if err != nil {
		return nil, fmt.Errorf("arcanescan: %w", err)
	}
	if _, statErr := os.Stat(filepath.Join(backend, "cli", "permissions.go")); statErr != nil {
		return nil, fmt.Errorf("arcanescan: %s has no permission export (backend/cli/permissions.go, Arcane v3 and later): %w", root, statErr)
	}
	tmp, err := os.MkdirTemp("", "arcane-mcp-permexport-")
	if err != nil {
		return nil, fmt.Errorf("arcanescan: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	out := filepath.Join(tmp, "permissions.json")
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, goCmd, "run", "-tags", "exclude_frontend", "./cmd", "permissions", "-o", out) //nolint:gosec // the go command and Arcane's own main package of the checkout being read
	cmd.Dir = backend
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err = cmd.Run(); err != nil {
		return nil, fmt.Errorf("arcanescan: running Arcane's permission export in %s: %w\n%s", backend, err, strings.TrimSpace(stderr.String()))
	}
	data, err := os.ReadFile(filepath.Clean(out))
	if err != nil {
		return nil, fmt.Errorf("arcanescan: Arcane's permission export: %w", err)
	}
	return data, nil
}
