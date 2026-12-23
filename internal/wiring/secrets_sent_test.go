// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// previewText is the safe-mode preview of a call, as the client reads it.
func previewText(t *testing.T, d *toolutil.Deps, spec *toolutil.ActionSpec, args map[string]any) string {
	t.Helper()
	res := toolutil.Dispatch(t.Context(), d, toolutil.Policy{SafeMode: true}, toolutil.Call{Spec: spec, Args: args, Confirm: true})
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// TestSecrets_NamesThatDoNotSayIt: the arguments that carry a secret under a
// name that does not say so are hidden in the preview and in the question,
// which still show what the call acts on.
func TestSecrets_NamesThatDoNotSayIt(t *testing.T) {
	cat := catalog(t)
	srv, calls := fakeArcane(t)
	upsert := func(cfg map[string]any) map[string]any {
		return map[string]any{"provider": "generic", "enabled": true, "config": cfg}
	}
	for _, tc := range []struct {
		name, id string
		args     map[string]any
		show     string // in the preview
		asks     string // in the question, "" for a call that asks none
	}{
		{"a refresh token as a cookie", "auth.logout", map[string]any{"refresh": leakToken}, "auth.logout", "refresh=(hidden)"},
		{"a refresh token as a secure cookie", "auth.logout", map[string]any{"secureRefresh": leakToken}, "auth.logout", "secureRefresh=(hidden)"},
		{"a refresh token to exchange", "auth.refresh", map[string]any{"refresh": leakToken, "secureRefresh": leakToken}, "auth.refresh", ""},
		{"a sign-in cookie", "oidc.callback", map[string]any{"code": leakToken, "state": leakToken, "oidcState": leakToken}, "oidc.callback", ""},
		{
			"a webhook URL", "notification.settings_upsert",
			upsert(map[string]any{"webhookUrl": "https://chat.example.com/v1/messages?key=" + leakKey + "&token=" + leakToken}),
			"https://chat.example.com/(hidden)", `webhookUrl="https://chat.example.com/(hidden)"`,
		},
		{
			"request headers", "notification.settings_upsert",
			upsert(map[string]any{"customHeaders": map[string]any{"Authorization": "Bearer " + leakToken}}),
			"Authorization", "customHeaders=",
		},
		{
			"a Dockerfile and its build arguments", "image.build",
			map[string]any{"contextDir": "/srv/app", "dockerfileInline": "ENV PW=" + leakKey, "buildArgs": map[string]any{"GH_PAT": leakToken}},
			"GH_PAT", "",
		},
		{
			"Dockerfile instructions for a committed image", "container.commit",
			map[string]any{"containerId": "web-1", "repository": "team/web", "changes": []any{"ENV PW=" + leakKey, "LABEL a=b token=" + leakToken}},
			"team/web", "",
		},
		{
			"a spec sent as JSON text", "swarm_service.create",
			map[string]any{"spec": `{"Name":"web","TaskTemplate":{"ContainerSpec":{"Env":["A=` + leakToken + `"]}}}`},
			"A=(hidden)", "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec, ok := cat.Lookup(tc.id)
			if !ok {
				t.Fatalf("%s is not in the catalog", tc.id)
			}
			before := len(*calls)
			text := previewText(t, deps(t, srv.URL), spec, tc.args)
			hidesSecrets(t, "preview", text)
			if !strings.Contains(text, "NOT EXECUTED") || !strings.Contains(text, tc.show) {
				t.Errorf("not a preview, or it lacks %q: %s", tc.show, text)
			}
			if got := spec.DestructiveFor(tc.args); got != (tc.asks != "") {
				t.Fatalf("destructive = %v, question wanted %q", got, tc.asks)
			}
			if tc.asks != "" {
				question := declinedQuestion(t, cat, deps(t, srv.URL), config.SurfaceDynamic, tc.id, tc.args)
				if leak, has := containsAny(question, leaks); has || !strings.Contains(question, tc.asks) {
					t.Errorf("the question shows %q or lacks %q: %s", leak, tc.asks, question)
				}
			}
			if after := len(*calls); after != before {
				t.Errorf("a preview or a declined call reached Arcane: %v", (*calls)[before:])
			}
		})
	}
}

// asSent drops from v what a preview is meant to show: every "username"
// (Arcane marks a Git credential's as never returned, but it is an account's
// name), and an environment entry without "=", which is a variable's name:
// the entries get one.
func asSent(v any) {
	switch t := v.(type) {
	case map[string]any:
		delete(t, "username")
		for k, sub := range t {
			if entries, ok := sub.([]any); ok && strings.EqualFold(k, "env") {
				t[k] = []any{fmt.Sprintf("A=%v", entries[0])}
				continue
			}
			asSent(sub)
		}
	case []any:
		for _, sub := range t {
			asSent(sub)
		}
	}
}

// TestSecrets_PreviewsOverTheCatalog: no mutating action's preview repeats a
// secret in an argument its name or its schema marks as one, with every
// argument that can hold one sent, its objects as they are and as JSON text.
// A call the schema refuses is judged by its refusal.
func TestSecrets_PreviewsOverTheCatalog(t *testing.T) {
	srv, _ := fakeArcane(t)
	d := deps(t, srv.URL)
	previews := 0
	for _, spec := range catalog(t).Actions() {
		if !spec.Mutating {
			continue
		}
		args, asText := map[string]any{}, map[string]any{}
		props, _ := spec.InputSchema["properties"].(map[string]any)
		for name, p := range props {
			node, _ := p.(map[string]any)
			value, _ := leakyValue(spec.InputSchema, node, name, nil)
			args[name] = value
		}
		asSent(args)
		for name, value := range args {
			asText[name] = value
			switch value.(type) {
			case map[string]any, []any:
				raw, err := json.Marshal(value)
				if err != nil {
					t.Fatal(err)
				}
				asText[name] = string(raw)
			}
		}
		for _, sent := range []map[string]any{args, asText} {
			text := previewText(t, d, spec, sent)
			if strings.Contains(text, "NOT EXECUTED") {
				previews++
			}
			if strings.Contains(text, leakRefused) {
				t.Errorf("%s: the answer repeats the secret: %s", spec.ID, text)
			}
		}
	}
	t.Logf("%d previews", previews)
	if previews < 200 {
		t.Errorf("only %d previews were judged", previews)
	}
}
