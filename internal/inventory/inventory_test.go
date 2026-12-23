// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package inventory_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
)

const miniSpec = `{"paths":{
  "/containers": {"get": {"operationId": "list-containers"}},
  "/containers/{id}": {"delete": {"operationId": "delete-container"}},
  "/images": {"get": {"operationId": "list-images"}},
  "/health": {"head": {"operationId": "health-check-head"}}
}}`

const okActions = `
list-containers: {domain: container, action: list}
delete-container: {domain: container, action: delete, destructive: true, title: Delete}
list-images: {domain: image, action: list}
`

const okExtra = `
routes:
  - {id: ws-logs, method: GET, path: /ws/logs, kind: websocket, domain: container, action: logs, params: [{name: tail, in: query, input: tail}]}
  - {id: ws-logs-post, method: POST, path: /ws/logs, kind: http, domain: container, action: logs, params: []}
  - {id: tunnel, method: GET, path: /tunnel, kind: http}
  - {id: swarm-ws, method: GET, path: /ws/swarm, kind: websocket, domain: swarm_service, action: logs, params: []}
`

const okAllow = `
allow:
  - {id: tunnel, reason: Edge wire protocol.}
  - {id: health-check-head, reason: Allowed by operation ID.}
`

func miniSpecParsed(t *testing.T) *openapi.Spec {
	t.Helper()
	s, err := openapi.Parse([]byte(miniSpec))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return s
}

func TestLoadFrom_ValidInputs_Loaded(t *testing.T) {
	inv, err := inventory.LoadFrom(miniSpecParsed(t), []byte(okActions), []byte(okExtra), []byte(okAllow))
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	m := inv.Mappings["delete-container"]
	if m.ID() != "container.delete" || m.Destructive == nil || !*m.Destructive || m.Mutating != nil || m.Title != "Delete" {
		t.Fatalf("mapping = %+v", m)
	}
	if len(inv.Extra) != 4 || inv.Allow["tunnel"].Reason != "Edge wire protocol." {
		t.Fatalf("extra=%v allow=%v", inv.Extra, inv.Allow)
	}
	got := inv.ExtraActions()
	if len(got) != 2 || len(got["container.logs"]) != 2 || len(got["swarm_service.logs"]) != 1 {
		t.Fatalf("ExtraActions = %v", got)
	}
	if d := inv.Domains(); !reflect.DeepEqual(d, []string{"container", "image", "swarm_service"}) {
		t.Fatalf("Domains = %v", d)
	}
	var ops []string
	for _, op := range inv.Operations() {
		ops = append(ops, op.ID)
	}
	// The allowlisted HEAD maps to no action, so it is no operation of the
	// catalog's.
	if !reflect.DeepEqual(ops, []string{"list-containers", "delete-container", "list-images"}) {
		t.Fatalf("Operations = %v", ops)
	}
}

func TestLoadFrom_InconsistentInputs_ReturnEveryError(t *testing.T) {
	tests := []struct {
		name    string
		actions string
		extra   string
		allow   string
		want    []string
	}{
		{"bad actions yaml", "list-containers: [", okExtra, okAllow, []string{"inventory: actions.yaml"}},
		{"bad extra yaml", okActions, "routes: {", okAllow, []string{"inventory: extra-routes.yaml"}},
		{"bad allowlist yaml", okActions, okExtra, "allow: [", []string{"inventory: coverage-allowlist.yaml"}},
		{
			"operation without mapping",
			"list-containers: {domain: container, action: list}\ndelete-container: {domain: container, action: delete}\n",
			okExtra, okAllow,
			[]string{`operation "list-images" (GET /images) has no entry in api/actions.yaml`},
		},
		{
			"mapping without action",
			"list-containers: {domain: container, action: ''}\ndelete-container: {domain: container, action: delete}\nlist-images: {domain: image, action: list}\n",
			okExtra, okAllow,
			[]string{`actions.yaml: "list-containers" needs domain and action`},
		},
		{
			"two operations on one ID",
			"list-containers: {domain: container, action: list}\ndelete-container: {domain: container, action: list}\nlist-images: {domain: image, action: list}\n",
			okExtra, okAllow,
			[]string{"both map to container.list"},
		},
		{
			"mapping for unknown operation",
			okActions + "ghost-op: {domain: ghost, action: get}\n",
			okExtra, okAllow,
			[]string{`actions.yaml maps "ghost-op", which the vendored spec does not declare`},
		},
		{
			"duplicate extra route",
			okActions,
			okExtra + "  - {id: tunnel, method: GET, path: /tunnel2}\n",
			okAllow,
			[]string{`extra-routes.yaml: duplicate id "tunnel"`},
		},
		{
			"extra route neither implemented nor allowed",
			okActions,
			okExtra + "  - {id: orphan, method: GET, path: /orphan}\n",
			okAllow,
			[]string{`extra route "orphan" is neither implemented (domain/action) nor allowlisted`},
		},
		{
			"extra route implemented and allowed",
			okActions, okExtra,
			okAllow + "  - {id: ws-logs, reason: also here}\n",
			[]string{`extra route "ws-logs" is both implemented and allowlisted`},
		},
		{
			"extra route clashes with an operation",
			okActions,
			okExtra + "  - {id: ws-list, method: GET, path: /ws/list, domain: image, action: list}\n",
			okAllow,
			[]string{`extra route "ws-list" maps to image.list, already used by operation "list-images"`},
		},
		{
			"allowlist names unknown route",
			okActions, okExtra,
			okAllow + "  - {id: nowhere, reason: r}\n",
			[]string{`coverage-allowlist.yaml names "nowhere", which is neither an extra route nor an operation of the vendored spec: a stale entry, remove it`},
		},
		{
			"operation both mapped and allowlisted",
			okActions + "health-check-head: {domain: server, action: health_head}\n",
			okExtra, okAllow,
			[]string{`operation "health-check-head" (HEAD /health) is both mapped in api/actions.yaml and allowlisted`},
		},
		{
			"allowlisted operation gone from the spec",
			okActions, okExtra,
			okAllow + "  - {id: removed-op, reason: was a twin}\n",
			[]string{`coverage-allowlist.yaml names "removed-op", which is neither an extra route nor an operation of the vendored spec: a stale entry, remove it`},
		},
		{
			"implemented route with no params",
			okActions,
			okExtra + "  - {id: ws-x, method: GET, path: /ws/x, domain: x, action: logs}\n",
			okAllow,
			[]string{`extra route "ws-x" declares no params: list every parameter Arcane reads on it`},
		},
		{
			"allowlisted route with params",
			okActions,
			strings.Replace(okExtra, "kind: http}", "kind: http, params: []}", 1),
			okAllow,
			[]string{`extra route "tunnel" is not implemented, so it declares no params`},
		},
		{
			"param shapes",
			okActions,
			okExtra + `  - id: ws-p
    method: GET
    path: /ws/{id}/p
    domain: x
    action: p
    params:
      - {name: id, in: path, input: environmentId}
      - {in: query, input: a}
      - {name: b, in: header, input: b}
      - {name: c, in: query, input: c}
      - {name: c, in: query, input: c}
      - {name: d, in: query}
      - {name: e, in: query, input: e, fixed: "1"}
      - {name: f, in: query, omitted: "   "}
      - {name: g, in: path, input: g}
`,
			okAllow,
			[]string{
				`extra route "ws-p": a param has no name`,
				`param "b" is in "header", not path, query, form, body or message`,
				`param "c" in query is declared twice`,
				`param "d" in query needs exactly one of input, fixed and omitted (a reason), has 0`,
				`param "e" in query needs exactly one of input, fixed and omitted (a reason), has 2`,
				`param "f" in query needs exactly one of input, fixed and omitted (a reason), has 0`,
				`path param "g" is no variable of /ws/{id}/p`,
			},
		},
		{
			"path variable not declared",
			okActions,
			okExtra + "  - {id: ws-v, method: GET, path: \"/ws/{id}/v/{vid}\", domain: x, action: v, params: [{name: id, in: path, input: environmentId}]}\n",
			okAllow,
			[]string{`extra route "ws-v": path variable {vid} is not declared as a path param`},
		},
		{
			"allowlist without reason",
			okActions, okExtra,
			"allow:\n  - {id: tunnel, reason: '   '}\n",
			[]string{`coverage-allowlist.yaml: "tunnel" has no reason`},
		},
		{
			"several problems at once",
			"list-containers: {domain: container}\n",
			"routes:\n  - {id: orphan}\n",
			"allow:\n  - {id: nowhere}\n",
			[]string{
				`"list-containers" needs domain and action`,
				`operation "delete-container"`,
				`extra route "orphan"`,
				`names "nowhere"`,
				`"nowhere" has no reason`,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := inventory.LoadFrom(miniSpecParsed(t), []byte(tt.actions), []byte(tt.extra), []byte(tt.allow))
			if err == nil {
				t.Fatal("LoadFrom succeeded")
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("err = %v\nwant containing %q", err, w)
				}
			}
		})
	}
}

func TestLoad_EmbeddedFiles_Consistent(t *testing.T) {
	inv, err := inventory.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(inv.Mappings) < 400 || len(inv.Extra) == 0 || len(inv.Allow) == 0 {
		t.Fatalf("mappings=%d extra=%d allow=%d", len(inv.Mappings), len(inv.Extra), len(inv.Allow))
	}
}

func TestExtraRoute_ActionID(t *testing.T) {
	tests := []struct {
		r    inventory.ExtraRoute
		want string
	}{
		{inventory.ExtraRoute{Domain: "container", Action: "exec"}, "container.exec"},
		{inventory.ExtraRoute{Domain: "container"}, ""},
		{inventory.ExtraRoute{Action: "exec"}, ""},
	}
	for _, tt := range tests {
		if got := tt.r.ActionID(); got != tt.want {
			t.Errorf("ActionID(%+v) = %q, want %q", tt.r, got, tt.want)
		}
	}
}

func TestPackageName(t *testing.T) {
	for in, want := range map[string]string{"swarm_service": "swarmservice", "container": "container", "s3_destination": "s3destination"} {
		if got := inventory.PackageName(in); got != want {
			t.Errorf("PackageName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLoadFrom_ServedBy(t *testing.T) {
	extra := okExtra + "  - {id: doc, method: GET, path: /openapi.json, kind: http, served_by: nginx}\n"
	allow := okAllow + "  - {id: doc, reason: The document.}\n"
	_, err := inventory.LoadFrom(miniSpecParsed(t), []byte(okActions), []byte(extra), []byte(allow))
	if err == nil || !strings.Contains(err.Error(), `extra route "doc": served_by is "nginx", the only value is "huma"`) {
		t.Errorf("err = %v", err)
	}
	extra = okExtra + "  - {id: doc, method: GET, path: /openapi.json, kind: http, served_by: huma}\n"
	if _, err = inventory.LoadFrom(miniSpecParsed(t), []byte(okActions), []byte(extra), []byte(allow)); err != nil {
		t.Errorf("served_by huma: %v", err)
	}
}
