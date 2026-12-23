// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/cmd/internal/arcanescan"
	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
)

// Arcane's own permission export (`arcane permissions`, Arcane v3 and
// later, backend/cli/permissions.go): every endpoint its router documents
// with the access it declares. It is built from the same registrations the
// scan reads (each operation's Metadata, the Echo route table), so the two
// must agree route by route: the export is the scan's second reading, a
// check that the scan understood every shape Arcane uses.
type permissionExport struct {
	Endpoints []exportEndpoint `json:"endpoints"`
}

type exportEndpoint struct {
	Method            string                 `json:"method"`
	Path              string                 `json:"path"`
	OperationID       string                 `json:"operationId"`
	Access            string                 `json:"access"`
	Permission        string                 `json:"permission"`
	ActionParam       string                 `json:"actionParam"`
	ActionPermissions map[string]string      `json:"actionPermissions"`
	Conditions        []arcanescan.Condition `json:"conditionalPermissions"`
	GlobalAdmin       bool                   `json:"globalAdmin"`
}

// parseExport reads the export, refusing one without endpoints and two
// endpoints at one method and path.
func parseExport(data []byte) (map[string]exportEndpoint, error) {
	var e permissionExport
	if err := json.Unmarshal(data, &e); err != nil {
		return nil, fmt.Errorf("parse Arcane's permission export: %w", err)
	}
	if len(e.Endpoints) == 0 {
		return nil, errors.New("the permission export of Arcane lists no endpoint")
	}
	out := make(map[string]exportEndpoint, len(e.Endpoints))
	for _, ep := range e.Endpoints {
		key := ep.Method + " " + ep.Path
		if _, dup := out[key]; dup {
			return nil, fmt.Errorf("the permission export of Arcane lists %s twice", key)
		}
		out[key] = ep
	}
	return out, nil
}

// exportClass is the scan's class for an export's access: Arcane's
// agent, webhook and subject tokens, and the SCIM bearer token of Arcane
// main's SCIM protocol routes (backend/internal/scim, after v3.4.2), are
// no user credential, and their routes opt out of user authentication
// (Security: []), which the scan reads as public.
func exportClass(ep exportEndpoint) string {
	switch ep.Access {
	case "permission", "actionPermissions":
		if ep.GlobalAdmin {
			return arcanescan.ClassAdmin
		}
		return arcanescan.ClassPermission
	case "globalAdmin":
		return arcanescan.ClassAdmin
	case "sudo":
		return arcanescan.ClassAgent
	case "authenticated":
		return arcanescan.ClassAuthenticated
	case "public", "agentToken", "webhookToken", "subjectToken", "scimToken":
		return arcanescan.ClassPublic
	}
	return "unknown access " + ep.Access
}

// compareExport holds the scan of every catalog route to the export and
// returns their disagreements, sorted. A route Huma serves by itself
// (served_by: huma) is in neither.
func compareExport(inv *inventory.Inventory, scan *arcanescan.Result, export map[string]exportEndpoint) []string {
	humaByID, _ := humaOperations(scan)
	extraByID := map[string]inventory.ExtraRoute{}
	for _, er := range inv.Extra {
		extraByID[er.ID] = er
	}
	var out []string
	for _, routeIDs := range inv.ActionRoutes() {
		for _, id := range routeIDs {
			rt, err := findRoute(inv, id, humaByID, extraByID, scan.Routes)
			if err != nil {
				out = append(out, fmt.Sprintf("%s: %v", id, err))
				continue
			}
			ep, ok := export[rt.Method+" "+rt.Path]
			if !ok {
				out = append(out, fmt.Sprintf("%s (%s %s, %s): not in Arcane's permission export", id, rt.Method, rt.Path, rt.Source))
				continue
			}
			for _, d := range routeDisagreement(rt, ep) {
				out = append(out, fmt.Sprintf("%s (%s %s, %s): %s", id, rt.Method, rt.Path, rt.Source, d))
			}
		}
	}
	sort.Strings(out)
	return out
}

// routeDisagreement lists where one scanned route and its export endpoint
// differ: the class, the permissions, the parameter that chooses one and
// its values, the declared conditions.
func routeDisagreement(rt arcanescan.Route, ep exportEndpoint) []string {
	var out []string
	if c := exportClass(ep); c != rt.Auth.Class() {
		out = append(out, fmt.Sprintf("class %s in the scan, %s in the export (access %s)", rt.Auth.Class(), c, ep.Access))
	}
	var want []string
	if ep.Permission != "" {
		want = []string{ep.Permission}
	}
	if got := rt.Auth.Permissions; !slices.Equal(got, want) {
		out = append(out, fmt.Sprintf("permissions %v in the scan, %v in the export", got, want))
	}
	if rt.Auth.ActionParam != ep.ActionParam || !maps.Equal(rt.Auth.ActionPermissions, ep.ActionPermissions) {
		out = append(out, fmt.Sprintf("permission by %q %v in the scan, by %q %v in the export", rt.Auth.ActionParam, rt.Auth.ActionPermissions, ep.ActionParam, ep.ActionPermissions))
	}
	if a, b := conditionKeys(rt.Auth.Conditions), conditionKeys(ep.Conditions); !slices.Equal(a, b) {
		out = append(out, fmt.Sprintf("conditions %v in the scan, %v in the export", a, b))
	}
	return out
}

// conditionKeys spells conditions one per string, sorted.
func conditionKeys(cs []arcanescan.Condition) []string {
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, strings.Join([]string{c.In, c.Field, c.Value, c.Permission}, " "))
	}
	sort.Strings(out)
	return out
}

// exportFromSource is the -export value that builds the export from the
// checkout itself (arcanescan.LoadExport) rather than reading a file.
const exportFromSource = "source"

// holdToExport compares the scan with Arcane's permission export (the file
// at from, or with from "source" the export of the checkout's own CLI) and
// fails on any disagreement, each printed.
func holdToExport(ctx context.Context, o options, inv *inventory.Inventory, scan *arcanescan.Result, stdout io.Writer) error {
	var data []byte
	var err error
	if o.export == exportFromSource {
		data, err = loadExport(ctx, o.goCmd, o.arcane)
	} else {
		data, err = os.ReadFile(filepath.Clean(o.export))
	}
	if err != nil {
		return fmt.Errorf("read Arcane's permission export: %w", err)
	}
	export, err := parseExport(data)
	if err != nil {
		return err
	}
	ds := compareExport(inv, scan, export)
	for _, d := range ds {
		_, _ = fmt.Fprintln(stdout, d)
	}
	if len(ds) > 0 {
		return fmt.Errorf("the scan of Arcane's source and its permission export disagree on %d routes", len(ds))
	}
	_, _ = fmt.Fprintf(stdout, "Arcane's permission export agrees with the scan on every catalog route\n")
	return nil
}

// loadExport is arcanescan.LoadExport, a seam for tests.
var loadExport = arcanescan.LoadExport
