// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcanescan

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// scanExtra scans the v3 fixture with one more file, package extra.
func scanExtra(t *testing.T, source string) (*Result, error) {
	t.Helper()
	files := maps.Clone(v3Fixture)
	files["backend/internal/extra/extra.go"] = source
	return Scan(writeTree(t, files))
}

// lowerSource is a file of package extra that registers body's operations.
// imports are its import lines beside Huma's.
func lowerSource(imports, body string) string {
	return `package extra

import (
	"github.com/danielgtaylor/huma/v2"
` + imports + `
)

type folder struct{}

func (folder) ToLower(s string) string { return s + "-own" }

func ToLower(s string) string { return s + "-own" }

func Register(api huma.API, param folder, unknown string) {
` + body + `
}
`
}

// The plugin-http operations of Arcane v3.5.0 (internal/plugin/proxy.go):
// one per method, the id holding the method in lower case.
func TestScan_LowerCasedOperationIDs(t *testing.T) {
	res, err := scanExtra(t, lowerSource("\t\"net/http\"\n\ttext \"strings\"", `
	for _, method := range []string{http.MethodGet, http.MethodPatch} {
		huma.Register(api, huma.Operation{OperationID: "plugin-http-" + text.ToLower(method), Method: method, Path: "/plugins/{pluginId}/*", Hidden: true}, nil)
	}
	const mixed = "In-A-Const"
	id := text.ToLower((mixed + text.ToLower("-TWICE")))
	huma.Register(api, huma.Operation{OperationID: id, Method: "GET", Path: "/lower"}, nil)`))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	ops := byOperation(res)
	for id, method := range map[string]string{"plugin-http-get": "GET", "plugin-http-patch": "PATCH", "in-a-const-twice": "GET"} {
		if r, ok := ops[id]; !ok || r.Method != method {
			t.Errorf("%s: found %v %s, want %s", id, ok, r.Method, method)
		}
	}
}

// Only the standard library's ToLower of a string the scan resolves is
// evaluated: any other call keeps being refused.
func TestScan_LowerCase_Refusals(t *testing.T) {
	std := "\t\"strings\""
	for name, c := range map[string]struct{ imports, body string }{
		"an unresolved argument":         {std, `id := strings.ToLower(unknown)`},
		"a part that is not resolved":    {std, `id := strings.ToLower("X" + unknown)`},
		"another function of the module": {std, `id := strings.ToUpper("x")`},
		"another package's":              {"\tstrings \"example.com/strings\"", `id := strings.ToLower("X")`},
		"a function of the package":      {std, "_ = strings.ToLower\n\tid := ToLower(\"X\")"},
		"a parameter's method":           {std, `id := param.ToLower("X")`},
		"a local that hides the import":  {std, "strings := folder{}\n\tid := strings.ToLower(\"X\")"},
		"a literal's result":             {std, "_ = strings.ToLower\n\tid := folder{}.ToLower(\"X\")"},
		"a range variable that hides it": {std, "id := \"\"\n\tfor _, strings := range []folder{{}} {\n\t\tid = strings.ToLower(\"X\")\n\t}"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := scanExtra(t, lowerSource(c.imports, "\t"+c.body+`
	huma.Register(api, huma.Operation{OperationID: id, Method: "GET", Path: "/x"}, nil)`))
			if err == nil || !strings.Contains(err.Error(), "cannot resolve the operation's id") {
				t.Fatalf("err = %v, want the id refused", err)
			}
		})
	}
}

// A role's list written in place is read by the role's id, and a role whose
// permissions a function returns has none. An element the scan cannot
// resolve is refused.
func TestScan_RoleLists(t *testing.T) {
	source := func(list string) string {
		return `package extra

import "getarcane.dev/arcane/v3/pkg/authz"

type seed struct {
	name  string
	perms []string
	tags  []int
}

func seeds() map[string]seed {
	other := map[string][]string{"BuiltInRoleAdmin": []string{"no"}, unknownRole.BuiltInRoleGone: []string{"no"}}
	_ = other
	return map[string]seed{
		authz.BuiltInRoleAdmin: {name: "Admin", tags: []int{1}, perms: ` + list + `},
	}
}
`
	}
	underUnresolved := `nil},
		"y": {perms: flatten(map[string]map[string][]string{seedNames.BuiltInRoleGone: {authz.BuiltInRoleAdmin: []string{"things:x"}}})`
	for name, c := range map[string]struct {
		list string
		want map[string][]string
	}{
		"in place":                {`[]string{authz.PermThingsRead, "things:x"}`, map[string][]string{"role_admin": {"things:read", "things:x"}}},
		"empty":                   {`[]string{}`, map[string][]string{"role_admin": {}}},
		"an array":                {`[1]string{"things:x"}[:]`, map[string][]string{}},
		"under an unresolved key": {underUnresolved, map[string][]string{"role_admin": {"things:x"}}},
		"part of a list":          {`append([]string{"things:x"}, more()...)`, map[string][]string{}},
		"from a function":         {`authz.AllPermissions()`, map[string][]string{}},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := scanExtra(t, source(c.list))
			if err != nil {
				t.Fatalf("Scan: %v", err)
			}
			if !reflect.DeepEqual(res.RoleLists, c.want) {
				t.Errorf("RoleLists = %v, want %v", res.RoleLists, c.want)
			}
		})
	}
	_, err := scanExtra(t, source(`[]string{authz.PermThingsRead, more()}`))
	if err == nil || !strings.Contains(err.Error(), "backend/internal/extra/extra.go:15: cannot resolve a permission of the built-in role role_admin (more())") {
		t.Errorf("an unresolved permission: %v", err)
	}
	if !slices.Contains(HandListedRoles, "role_plugin_user") {
		t.Error("the plugin user's list is written by hand in the dumper")
	}
}
