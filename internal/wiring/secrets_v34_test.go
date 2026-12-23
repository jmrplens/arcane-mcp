// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring_test

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// The secrets the actions of Arcane v3.4.0 take: the saved Git credentials
// (#5389) and the variable providers (#4861). Each value below
// must never be shown.
const (
	leakToken      = "leak-token-91b7"
	leakKey        = "leak-sshkey-91b7"
	leakPassphrase = "leak-passphrase-91b7"
	leakProvider   = "leak-provider-91b7"
)

var leaks = []string{leakToken, leakKey, leakPassphrase, leakProvider}

var v34SecretCalls = []struct {
	id   string
	args map[string]any
	asks bool // the call needs confirmation
	show string
}{
	{"git_repository.credential_create", map[string]any{
		"name": "shared", "host": "git.example.com", "authType": "ssh", "token": leakToken, "sshKey": leakKey, "sshKeyPassphrase": leakPassphrase,
	}, false, "git.example.com"},
	{"git_repository.credential_update", map[string]any{
		"id": "c1", "token": leakToken, "sshKey": leakKey, "sshKeyPassphrase": leakPassphrase,
	}, true, "c1"},
	{"git_repository.update", map[string]any{
		"id": "r1", "credentialId": "c1", "token": leakToken, "sshKey": leakKey, "signingKey": leakKey, "signingKeyPassphrase": leakPassphrase,
	}, true, "c1"},
	{"git_repository.sync", map[string]any{
		"repositories": []any{map[string]any{"id": "r1", "name": "n", "url": "https://git.example.com/a.git", "authType": "http", "credentialId": "c1", "enabled": true, "createdAt": "2026-12-19T10:00:00Z", "updatedAt": "2026-12-19T10:00:00Z"}},
		"credentials":  map[string]any{"c1": map[string]any{"name": "shared", "token": leakToken, "sshKey": leakKey, "sshKeyPassphrase": leakPassphrase}},
	}, true, "repositories"},
	{"variable.provider_create", map[string]any{
		"name": "team-vault", "presetId": "vault-kv2", "credentials": map[string]any{"roleId": leakProvider}, "allEnvironments": true,
	}, false, "team-vault"},
	{"variable.provider_update", map[string]any{
		"id": "p1", "credentials": map[string]any{"roleId": leakProvider},
	}, true, "p1"},
	{"variable.provider_test", map[string]any{
		"presetId": "vault-kv2", "credentials": map[string]any{"roleId": leakProvider},
	}, false, "vault-kv2"},
}

// TestSecrets_V34Inputs: the safe-mode preview and the confirmation question
// hide the secrets these calls carry, whatever key a provider's definition
// gives its credentials, and still show what the call acts on.
func TestSecrets_V34Inputs(t *testing.T) {
	cat := catalog(t)
	srv, calls := fakeArcane(t)
	for _, tc := range v34SecretCalls {
		t.Run(tc.id, func(t *testing.T) {
			spec, ok := cat.Lookup(tc.id)
			if !ok {
				t.Fatalf("%s is not in the catalog", tc.id)
			}
			if got := spec.DestructiveFor(tc.args); got != tc.asks {
				t.Fatalf("destructive = %v, want %v", got, tc.asks)
			}
			before := len(*calls)
			res := toolutil.Dispatch(context.Background(), deps(t, srv.URL), toolutil.Policy{SafeMode: true}, toolutil.Call{Spec: spec, Args: maps.Clone(tc.args), Confirm: true})
			raw, err := json.Marshal(res)
			if err != nil {
				t.Fatal(err)
			}
			hidesSecrets(t, "preview", string(raw))
			if !strings.Contains(string(raw), tc.show) {
				t.Errorf("the preview lacks %q: %s", tc.show, raw)
			}
			if tc.asks {
				hidesSecrets(t, "question", declinedQuestion(t, cat, deps(t, srv.URL), config.SurfaceDynamic, tc.id, tc.args))
			}
			if after := len(*calls); after != before {
				t.Errorf("a preview or a declined call reached Arcane: %v", (*calls)[before:])
			}
		})
	}
}

// TestSecrets_V34WrongType: a secret sent with the wrong JSON type is
// refused before Arcane is asked, and the refusal names the argument and not
// its value, which the JSON schema validator quotes.
func TestSecrets_V34WrongType(t *testing.T) {
	cat := catalog(t)
	srv, calls := fakeArcane(t)
	for _, tc := range []struct {
		name, id string
		args     map[string]any
		names    string
	}{
		{"credentials as a string", "variable.provider_update", map[string]any{"id": "p1", "credentials": leakProvider}, "credentials"},
		{"a credential as a list", "variable.provider_create", map[string]any{
			"name": "team-vault", "presetId": "vault-kv2", "credentials": map[string]any{"roleId": []any{leakProvider}}, "allEnvironments": true,
		}, "credentials"},
		{"token as a list", "git_repository.credential_update", map[string]any{"id": "c1", "token": []any{leakToken}}, "token"},
		{"sshKey as an object", "git_repository.credential_update", map[string]any{"id": "c1", "sshKey": map[string]any{"pem": leakKey}}, "sshKey"},
		{"a repository's signing key as a list", "git_repository.update", map[string]any{"id": "r1", "signingKey": []any{leakKey}}, "signingKey"},
		{"a synced credential as a string", "git_repository.sync", map[string]any{
			"repositories": []any{}, "credentials": map[string]any{"c1": leakToken},
		}, "credentials"},
		{"a synced token as a list", "git_repository.sync", map[string]any{
			"repositories": []any{}, "credentials": map[string]any{"c1": map[string]any{"name": "shared", "token": []any{leakToken}}},
		}, "credentials"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec, ok := cat.Lookup(tc.id)
			if !ok {
				t.Fatalf("%s is not in the catalog", tc.id)
			}
			before := len(*calls)
			res := toolutil.Dispatch(context.Background(), deps(t, srv.URL), toolutil.Policy{}, toolutil.Call{Spec: spec, Args: maps.Clone(tc.args), Confirm: true})
			raw, err := json.Marshal(res)
			if err != nil {
				t.Fatal(err)
			}
			if !res.IsError {
				t.Fatalf("the call was not refused: %s", raw)
			}
			if leak, has := containsAny(string(raw), leaks); has {
				t.Errorf("the refusal shows %q: %s", leak, raw)
			}
			if !strings.Contains(string(raw), tc.names) {
				t.Errorf("the refusal does not name %s: %s", tc.names, raw)
			}
			if after := len(*calls); after != before {
				t.Errorf("the refused call reached Arcane: %v", (*calls)[before:])
			}
		})
	}
}

// hidesSecrets: text, a preview or a question, marks a hidden value and
// shows none of the leaks.
func hidesSecrets(t *testing.T, what, text string) {
	t.Helper()
	if leak, has := containsAny(text, leaks); has {
		t.Errorf("the %s shows %q: %s", what, leak, text)
	}
	if !strings.Contains(text, "(hidden)") {
		t.Errorf("the %s hides nothing: %s", what, text)
	}
}

// TestSecrets_V34Outputs: no output schema of these domains offers a field
// that holds a stored secret. A provider's answer names its credentials
// (credentialKeys) and a credential's says that it exists, never a value.
func TestSecrets_V34Outputs(t *testing.T) {
	cat := catalog(t)
	for _, id := range []string{
		"git_repository.credential_list", "git_repository.credential_create", "git_repository.credential_update",
		"variable.provider_list", "variable.provider_get", "variable.provider_create", "variable.provider_update",
		"variable.provider_refresh", "variable.provider_test",
	} {
		spec, ok := cat.Lookup(id)
		if !ok {
			t.Fatalf("%s is not in the catalog", id)
		}
		names := map[string]bool{}
		propertyNames(spec.OutputSchema, names)
		if len(names) == 0 {
			t.Errorf("%s has no output schema to check", id)
		}
		for _, secret := range []string{"token", "sshKey", "sshKeyPassphrase", "username", "password", "values"} {
			if names[secret] {
				t.Errorf("%s answers with a field %q (fields %v)", id, secret, slices.Sorted(maps.Keys(names)))
			}
		}
	}
}

// propertyNames collects the property names of a JSON schema at every depth.
func propertyNames(v any, names map[string]bool) {
	switch x := v.(type) {
	case map[string]any:
		if props, ok := x["properties"].(map[string]any); ok {
			for name := range props {
				names[name] = true
			}
		}
		for _, sub := range x {
			propertyNames(sub, names)
		}
	case []any:
		for _, sub := range x {
			propertyNames(sub, names)
		}
	}
}
