// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import "testing"

// TestHideRefusedValue_UnknownWording: a message the validator does not write
// today, as another version of it could, is hidden whole and not cut where
// the known wording would be.
func TestHideRefusedValue_UnknownWording(t *testing.T) {
	const hidden = "/properties/token: the value does not fit the schema (not shown: it may be a credential)"
	schema := map[string]any{"properties": map[string]any{"token": map[string]any{"type": "string"}}}
	for _, msg := range []string{
		"validating root: validating /properties/token: type: leak is no string",
		"validating root: validating /properties/token: leak",
	} {
		if got := hideRefusedValue(msg, schema, map[string]any{"token": "leak"}); got != hidden {
			t.Errorf("hideRefusedValue(%q) = %q, want %q", msg, got, hidden)
		}
	}
	for _, msg := range []string{"odd", "validating /properties: odd"} {
		if got := hideRefusedValue(msg, schema, map[string]any{"token": "leak"}); got != "" {
			t.Errorf("hideRefusedValue(%q) = %q, about no argument: want it left as it is", msg, got)
		}
	}
}

// TestMayHoldSecret: a schema that says, at any depth, that its value holds
// a credential, or that does not say what it holds, is one to hide.
func TestMayHoldSecret(t *testing.T) {
	str := map[string]any{"type": "string"}
	object := func(props map[string]any) map[string]any {
		return map[string]any{"type": []any{"object", "null"}, "additionalProperties": false, "properties": props}
	}
	list := func(items any) map[string]any { return map[string]any{"type": "array", "items": items} }
	ref := func(name string) map[string]any { return map[string]any{"$ref": "#/$defs/" + name} }
	root := map[string]any{"$defs": map[string]any{
		"login": object(map[string]any{"username": str, "password": str}),
		"plain": object(map[string]any{"title": str, "parent": ref("plain")}),
	}}
	for _, tt := range []struct {
		name, argument string
		node           any
		want           bool
	}{
		{"a plain string", "title", str, false},
		{"a credential's name", "token", str, true},
		{"a file's contents", "envContent", str, true},
		{"a webhook's URL", "webhookUrl", str, true},
		{"marked writeOnly", "title", map[string]any{"type": "string", "writeOnly": true}, true},
		{"a reference to one", "auth", ref("login"), true},
		{"a list of references to one", "registries", list(ref("login")), true},
		{"one inside an object", "spec", object(map[string]any{"inner": object(map[string]any{"Data": str})}), true},
		{"a plain object that holds itself", "folder", ref("plain"), false},
		{"a list of plain objects", "folders", list(ref("plain")), false},
		{"an object open to any key", "labels", map[string]any{"type": "object", "additionalProperties": str}, true},
		{"an object that says nothing of its keys", "body", map[string]any{"type": "object"}, true},
		{"a list that says nothing of its items", "rows", map[string]any{"type": "array"}, true},
		{"no type", "spec", map[string]any{"description": "Docker's spec"}, true},
		{"a type that is no name", "spec", map[string]any{"type": []any{1}}, true},
		{"a reference to nothing", "spec", ref("gone"), true},
		{"no schema", "spec", nil, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := mayHoldSecret(root, tt.argument, tt.node, map[string]bool{}); got != tt.want {
				t.Errorf("mayHoldSecret = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestHoldsSecret_WebhookURL: a webhook's URL under its name is a credential
// wherever the caller put it, and another URL is one only with a login.
func TestHoldsSecret_WebhookURL(t *testing.T) {
	if !holdsSecret([]any{map[string]any{"webhookUrl": "https://chat.example.com/x"}}) {
		t.Error("a webhook's URL is not taken for a credential")
	}
	if holdsSecret(map[string]any{"url": "https://chat.example.com/x"}) {
		t.Error("a plain URL is taken for a credential")
	}
}

// TestSecretAndContentNames: the names judged by what they carry and not by
// how they read.
func TestSecretAndContentNames(t *testing.T) {
	for _, name := range []string{"data", "Data", "code", "deviceCode", "codeVerifier", "encodedRegistryAuth", "sshKey"} {
		if !secretName(name) {
			t.Errorf("secretName(%q) = false", name)
		}
	}
	for _, name := range []string{"sshHostKeyVerification", "secretId", "keyName", "keyPrefix", "exitCode", "codeFont", "registryAuthFrom", "dataset"} {
		if secretName(name) {
			t.Errorf("secretName(%q) = true", name)
		}
	}
	for _, name := range []string{"env", "Env", "environment", "preDeployEnv", "envContent", "yaml", "manifest", "definition", "changes"} {
		if !contentName(name) {
			t.Errorf("contentName(%q) = false", name)
		}
	}
	for _, name := range []string{"environmentId", "environments", "environmentColors", "name"} {
		if contentName(name) {
			t.Errorf("contentName(%q) = true", name)
		}
	}
}
