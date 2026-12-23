// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring_test

import (
	"context"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// leakRefused is the secret the refused calls below carry.
const leakRefused = "leak-refused-91b7"

// leakName matches the argument and field names whose value is a credential,
// a file's contents or environment variables. It is written apart from
// toolutil's own rule on purpose, so that a name that rule forgets fails
// here.
var leakName = regexp.MustCompile(`(?i)(password|passphrase|secret|token|apikey|sshkey|signingkey|accesskey|unlockkey|recoverykey|joinkey|credentials?|registryauth|content(base64)?)$|^(key|data|code|deviceCode|codeVerifier|refresh|secureRefresh|oidcState|dockerfileInline|yaml|manifest|definition|env|environment|preDeployEnv)$`)

// leakyValue builds a value for a schema that holds leakRefused in every
// string under a leakName or marked writeOnly, and a password in every
// object open to any key. holds says whether it put one anywhere.
func leakyValue(root, node map[string]any, name string, refs []string) (value any, holds bool) {
	if ref, ok := node["$ref"].(string); ok {
		if slices.Contains(refs, ref) {
			return nil, false
		}
		defs, _ := root["$defs"].(map[string]any)
		def, _ := defs[strings.TrimPrefix(ref, "#/$defs/")].(map[string]any)
		return leakyValue(root, def, name, append(slices.Clone(refs), ref))
	}
	switch schemaType(node) {
	case "object":
		if node["additionalProperties"] != false {
			return map[string]any{"password": leakRefused}, true
		}
		out := map[string]any{}
		props, _ := node["properties"].(map[string]any)
		for k, p := range props {
			sub, _ := p.(map[string]any)
			v, has := leakyValue(root, sub, k, refs)
			out[k], holds = v, holds || has
		}
		return out, holds
	case "array":
		items, _ := node["items"].(map[string]any)
		v, has := leakyValue(root, items, name, refs)
		return []any{v}, has
	case "string":
		if leakName.MatchString(name) || node["writeOnly"] == true {
			return leakRefused, true
		}
		if enum, _ := node["enum"].([]any); len(enum) > 0 {
			return enum[0], false
		}
		return "x", false
	case "boolean":
		return true, false
	case "integer", "number":
		return 1, false
	}
	return map[string]any{"password": leakRefused}, true // it does not say what it holds
}

// schemaType is the type a schema asks for, null aside, or "" for any.
func schemaType(node map[string]any) string {
	switch t := node["type"].(type) {
	case string:
		return t
	case []any:
		for _, v := range t {
			if s, ok := v.(string); ok && s != "null" {
				return s
			}
		}
	}
	return ""
}

// misshapen are the ways a client gets v's JSON type wrong, v whole first
// and then each value inside it: as JSON text, as a list of JSON texts,
// inside an object and inside a list. v as it is comes first, for a value
// a bound or an enum refuses.
func misshapen(t *testing.T, v any) []any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	out := []any{v, string(raw), []any{string(raw)}, map[string]any{"value": v}, []any{v}}
	switch x := v.(type) {
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(x)) {
			for _, bad := range misshapen(t, x[k]) {
				c := maps.Clone(x)
				c[k] = bad
				out = append(out, c)
			}
		}
	case []any:
		for _, bad := range misshapen(t, x[0]) {
			out = append(out, []any{bad})
		}
	}
	return out
}

// TestSecrets_RefusalsOverTheCatalog: no action's schema refusal repeats a
// secret, whatever the JSON type an argument that can hold one arrives with.
// Every argument of every action is sent in each wrong shape.
func TestSecrets_RefusalsOverTheCatalog(t *testing.T) {
	checked := map[string]int{} // refusals judged, by action and argument
	for _, spec := range catalog(t).Actions() {
		props, _ := spec.InputSchema["properties"].(map[string]any)
		for name, p := range props {
			node, _ := p.(map[string]any)
			value, holds := leakyValue(spec.InputSchema, node, name, nil)
			if !holds {
				continue
			}
			id := spec.ID + " " + name
			for _, bad := range misshapen(t, value) {
				err := spec.ValidateArgs(map[string]any{name: bad})
				if err == nil {
					continue // it fits
				}
				checked[id]++
				if strings.Contains(err.Error(), leakRefused) {
					t.Errorf("%s: the refusal repeats the secret: %v", id, err)
					break
				}
			}
		}
	}
	for _, id := range []string{
		"git_repository.sync repositories", "image.pull auth", "image.pull credentials", "registry.sync registries",
		"s3_destination.sync destinations", "swarm_secret.create spec", "swarm_service.create options", "project.create files",
		"container.create env", "passkey.recovery_code_use code", "settings.update body", "variable.provider_create credentials",
	} {
		if checked[id] < 3 {
			t.Errorf("%s: %d refusals judged, want its wrong shapes (is the action or the argument gone?)", id, checked[id])
		}
	}
	if len(checked) < 100 {
		t.Errorf("only %d arguments that can hold a secret were judged", len(checked))
	}
}

// TestSecrets_RefusalsOnEverySurface: a secret in params sent as JSON text,
// or in an argument sent so, does not come back on any surface, the tools'
// own envelopes included.
func TestSecrets_RefusalsOnEverySurface(t *testing.T) {
	cat := catalog(t)
	srv, calls := fakeArcane(t)
	repositories := `[{"name":"n","token":"` + leakRefused + `"}]`
	params := `{"repositories":` + repositories + `}`
	for _, tc := range []struct {
		name, surface, tool string
		args                map[string]any
		want                string
	}{
		{"dynamic, params as text", config.SurfaceDynamic, "arcane_execute_action", map[string]any{"action": "git_repository.sync", "params": params, "confirm": true}, `/properties/params: type: the value has type "string", want "object"`},
		{"dynamic, an argument as text", config.SurfaceDynamic, "arcane_execute_action", map[string]any{"action": "git_repository.sync", "params": map[string]any{"repositories": repositories}, "confirm": true}, "/properties/repositories"},
		{"dynamic, the action as an object", config.SurfaceDynamic, "arcane_execute_action", map[string]any{"action": map[string]any{"token": leakRefused}}, "/properties/action"},
		{"dynamic, params beside the envelope", config.SurfaceDynamic, "arcane_execute_action", map[string]any{"action": "git_repository.sync", "repositories": repositories}, `unexpected additional properties ["repositories"]`},
		{"meta, params as text", config.SurfaceMeta, "arcane_git_repository", map[string]any{"action": "sync", "params": params, "confirm": true}, "arguments must be {action, params, confirm}"},
		{"meta, an argument as text", config.SurfaceMeta, "arcane_git_repository", map[string]any{"action": "sync", "params": map[string]any{"repositories": repositories}, "confirm": true}, "/properties/repositories"},
		{"individual, an argument as text", config.SurfaceIndividual, "arcane_git_repository_sync", map[string]any{"repositories": repositories, "confirm": true}, "/properties/repositories"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, err := wiring.NewServer(cat, deps(t, srv.URL), wiring.Options{Surface: tc.surface})
			if err != nil {
				t.Fatal(err)
			}
			before := len(*calls)
			res, err := connectServer(t, server).CallTool(context.Background(), &mcp.CallToolParams{Name: tc.tool, Arguments: tc.args})
			if err != nil {
				t.Fatalf("a protocol error, want a tool error: %v", err)
			}
			raw, err := json.Marshal(res)
			if err != nil {
				t.Fatal(err)
			}
			text := strings.ReplaceAll(string(raw), `\"`, `"`)
			if !res.IsError || !strings.Contains(text, tc.want) {
				t.Errorf("answer = %s, want an error with %q", text, tc.want)
			}
			if strings.Contains(text, leakRefused) {
				t.Errorf("the refusal repeats the secret: %s", text)
			}
			if after := len(*calls); after != before {
				t.Errorf("the refused call reached Arcane: %v", (*calls)[before:])
			}
		})
	}
}

// TestSecrets_RefusalsKeepTheSchemasHelp: a refusal that hides the value
// still says what the schema accepts, and a mode whose name only sounds
// like a key is shown.
func TestSecrets_RefusalsKeepTheSchemasHelp(t *testing.T) {
	cat := catalog(t)
	for _, tc := range []struct {
		name, id string
		args     map[string]any
		want     []string
		without  string
	}{
		{
			"accepted values", "git_repository.sync",
			map[string]any{"repositories": []any{}, "credentials": map[string]any{"c1": map[string]any{"authType": "basic-91b7"}}},
			[]string{`/properties/authType: enum: the value is none of ["http","ssh"] (not shown`},
			"basic-91b7",
		},
		{
			"accepted names", "git_repository.sync",
			map[string]any{"repositories": []any{}, "credentials": map[string]any{"c1": map[string]any{"tokn-91b7": "x"}}},
			[]string{"unexpected additional properties (not shown", "it accepts ", "sshKeyPassphrase, token"},
			"tokn-91b7",
		},
		{
			"a mode", "git_repository.update",
			map[string]any{"id": "r1", "sshHostKeyVerification": "never"},
			[]string{"enum: never does not equal any of: [ strict accept_new skip]"},
			"not shown",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec, ok := cat.Lookup(tc.id)
			if !ok {
				t.Fatalf("%s is not in the catalog", tc.id)
			}
			err := spec.ValidateArgs(tc.args)
			if err == nil {
				t.Fatal("the call was not refused")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the refusal lacks %q: %v", want, err)
				}
			}
			if strings.Contains(err.Error(), tc.without) {
				t.Errorf("the refusal has %q: %v", tc.without, err)
			}
		})
	}
}
