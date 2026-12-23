// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"reflect"
	"testing"
)

// hideCredentials keeps what says nothing secret (names, numbers, booleans,
// null and an entry without a value) and hides the rest by where it stands.
func TestHideCredentials(t *testing.T) {
	type obj = map[string]any
	for name, tt := range map[string]struct{ in, want any }{
		"variables as an object": {
			obj{"environment": obj{"PORT": "80", "DEBUG": true, "UNSET": nil}},
			obj{"environment": obj{"PORT": "(hidden)", "DEBUG": "(hidden)", "UNSET": nil}},
		},
		"variables as a list": {
			obj{"Env": []any{"A=x=y", "A", "A=", "1A=x", "=x", "", 5.0, obj{"k": "x"}}},
			obj{"Env": []any{"A=(hidden)", "A", "A=", "(hidden)", "(hidden)", "(hidden)", "(hidden)", "(hidden)"}},
		},
		"contents": {
			obj{"envContent": "abc", "content": "", "contentSize": 12.0, "contentless": true, "definition": nil},
			obj{"envContent": "(3 bytes)", "content": "(0 bytes)", "contentSize": 12.0, "contentless": true, "definition": nil},
		},
		"a global variable": {
			obj{"variables": []any{obj{"key": "DB", "value": "x", "isSecret": false}}},
			obj{"variables": []any{obj{"key": "(hidden)", "value": "(1 bytes)", "isSecret": false}}},
		},
		"credentials": {
			obj{"token": obj{"a": "x"}, "rotateToken": true, "secret": nil},
			obj{"token": "(hidden)", "rotateToken": true, "secret": nil},
		},
		"URLs": {
			obj{"a": []any{"https://u:p@h/x"}, "b": obj{"c": "//t@h"}},
			obj{"a": []any{"https://h/x"}, "b": obj{"c": "//h"}},
		},
		"URLs as names": {
			obj{"https://u:p@h/y": 1.0, "https://u:token@h": "x", "https://u:content@h/c": "x", "https://u:p@h/n": nil},
			obj{"https://h/y": 1.0, "https://h": "(hidden)", "https://h/c": "(1 bytes)", "https://h/n": nil},
		},
		"sign-in cookies": {
			obj{"refresh": "x", "secureRefresh": "x", "oidcState": "x", "state": "x", "refreshInterval": "5m"},
			obj{"refresh": "(hidden)", "secureRefresh": "(hidden)", "oidcState": "(hidden)", "state": "(hidden)", "refreshInterval": "5m"},
		},
		"webhook URLs": {
			obj{"a": obj{"webhookUrl": "https://u:p@h:8443/x?key=k&token=t"}, "webhookURL": " HTTPS://h ", "slackWebhookUrl": "https://h/#t"},
			obj{"a": obj{"webhookUrl": "https://h:8443/(hidden)"}, "webhookURL": "https://h/(hidden)", "slackWebhookUrl": "https://h/(hidden)"},
		},
		"webhook URLs that name no host for certain": {
			[]any{
				obj{"webhookUrl": "h/x?t=1"},
				obj{"webhookUrl": "https://u:1/2@h/x"},
				obj{"webhookUrl": "https://h:bad/x"},
				obj{"webhookUrl": "//h/x"},
				obj{"webhookUrl": "https:///h/x"},
				obj{"webhookUrl": ""},
				obj{"webhookUrl": 5.0},
				obj{"webhookUrl": nil},
				obj{"webhookUrl": true},
			},
			[]any{
				obj{"webhookUrl": "(hidden)"},
				obj{"webhookUrl": "(hidden)"},
				obj{"webhookUrl": "(hidden)"},
				obj{"webhookUrl": "(hidden)"},
				obj{"webhookUrl": "(hidden)"},
				obj{"webhookUrl": ""},
				obj{"webhookUrl": "(hidden)"},
				obj{"webhookUrl": nil},
				obj{"webhookUrl": true},
			},
		},
		"request headers": {
			obj{"customHeaders": obj{"Authorization": "Bearer x"}, "headers": []any{"X-Key: x"}},
			obj{"customHeaders": obj{"Authorization": "(hidden)"}, "headers": []any{"(hidden)"}},
		},
		"a build": {
			obj{"dockerfile": "Dockerfile", "dockerfileInline": "ENV PW=x", "buildArgs": obj{"GH_PAT": "x"}},
			obj{"dockerfile": "Dockerfile", "dockerfileInline": "(8 bytes)", "buildArgs": obj{"GH_PAT": "(hidden)"}},
		},
		"JSON sent as text": {
			obj{"spec": "\n{\"Name\": \"web\", \"Env\": [\"A=x\"]}", "rows": `[{"token":"x"}]`, "nested": `{"spec":"{\"token\":\"x\"}"}`, "quoted": `"{\"token\":\"x\"}"`},
			obj{"spec": `{"Env":["A=(hidden)"],"Name":"web"}`, "rows": `[{"token":"(hidden)"}]`, "nested": `{"spec":"{\"token\":\"(hidden)\"}"}`, "quoted": `"{\"token\":\"(hidden)\"}"`},
		},
		"JSON that repeats a name": {
			obj{"spec": `{"token":"x","token":null}`},
			obj{"spec": `{"token":null}`},
		},
		"text that is no JSON object": {
			obj{"a": "{x}", "b": "007", "c": "7", "d": "true", "e": " x "},
			obj{"a": "{x}", "b": "007", "c": "7", "d": "true", "e": " x "},
		},
		"a scalar": {3.0, 3.0},
	} {
		if got := hideCredentials(tt.in); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: hideCredentials(%v) = %v, want %v", name, tt.in, got, tt.want)
		}
	}
}
