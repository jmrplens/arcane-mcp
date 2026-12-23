// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// A Huma validation error lists each rejected field on its own line, named
// as the caller passed it, with the rejected value unless it is a
// credential or a file's contents.
func TestDispatch_ValidationError_FieldLines(t *testing.T) {
	tests := []struct {
		name    string
		op      string
		args    map[string]any
		status  int
		body    string
		want    []string
		notWant []string
	}{
		{
			name: "body field mapped to its argument, value echoed", op: "create-volume",
			args: map[string]any{"name": "v1", "driver": "nfs"}, status: 422,
			body: `{"title":"Unprocessable Entity","status":422,"detail":"validation failed","errors":[{"message":"unknown driver","location":"body.driver","value":"nfs"}]}`,
			want: []string{"Fields Arcane rejected:\n- driver (body.driver): unknown driver (got \"nfs\")", "Accepted: "},
		},
		{
			name: "path parameter mapped through its wire name", op: "create-volume",
			args: map[string]any{"name": "v1", "environmentId": "nope"}, status: 422,
			body: `{"title":"Unprocessable Entity","errors":[{"message":"environment not found","location":"path.id","value":"nope"}]}`,
			want: []string{`- environmentId (path.id): environment not found (got "nope")`},
		},
		{
			name: "nested body path keeps the rest", op: "create-volume",
			args: map[string]any{"name": "v1"}, status: 400,
			body: `{"title":"Bad Request","errors":[{"message":"expected string","location":"body.labels.a","value":1}]}`,
			want: []string{"- labels.a (body.labels.a): expected string (got 1)"},
		},
		{
			name: "credential value never echoed", op: "change-password",
			args: map[string]any{"currentPassword": "x", "newPassword": "short-pw-9"}, status: 422,
			body:    `{"title":"Unprocessable Entity","errors":[{"message":"expected length >= 12","location":"body.newPassword","value":"short-pw-9"}]}`,
			want:    []string{"- newPassword (body.newPassword): expected length >= 12\n"},
			notWant: []string{"short-pw-9", "(got"},
		},
		{
			name: "variables, contents and URL logins never echoed", op: "create-volume",
			args: map[string]any{"name": "v1"}, status: 422,
			body: `{"title":"Unprocessable Entity","detail":"cannot reach https://bob:s3cr3t@h/d","errors":[` +
				`{"message":"unexpected property","location":"body","value":{"env":["A=s3cr3t"],"content":"s3cr3t","name":"v1"}},` +
				`{"message":"parse \"https://bob:s3cr3t@h/m\": bad","location":"body.driver","value":"https://bob:s3cr3t@h/v"}]}`,
			want: []string{
				"cannot reach https://h/d", `- body: unexpected property (got {"content":"(6 bytes)","env":["A=(hidden)"],"name":"v1"})`,
				`- driver (body.driver): parse "https://h/m": bad (got "https://h/v")`,
			},
			notWant: []string{"s3cr3t", "bob"},
		},
		{
			name: "unknown location and empty message", op: "create-volume",
			args: map[string]any{"name": "v1"}, status: 422,
			body: `{"title":"Unprocessable Entity","errors":[{"location":"header.X-Odd"},{"message":"bad body"}]}`,
			want: []string{"- header.X-Odd: rejected", "- bad body"},
		},
		{
			name: "long value cut", op: "create-volume",
			args: map[string]any{"name": "v1"}, status: 422,
			body:    `{"title":"Unprocessable Entity","errors":[{"message":"too long","location":"body.name","value":"` + strings.Repeat("n", 200) + `"}]}`,
			want:    []string{"- name (body.name): too long (got \"" + strings.Repeat("n", 76) + "...)"},
			notWant: []string{strings.Repeat("n", 100)},
		},
		{
			name: "no errors array, no field lines", op: "create-volume",
			args: map[string]any{"name": "v1"}, status: 400,
			body:    `{"title":"Bad Request","detail":"nope"}`,
			want:    []string{"Accepted: "},
			notWant: []string{"Fields Arcane rejected"},
		},
		{
			name: "404 never lists fields", op: "create-volume",
			args: map[string]any{"name": "v1"}, status: 404,
			body:    `{"title":"Not Found","errors":[{"message":"x","location":"body.name"}]}`,
			notWant: []string{"Fields Arcane rejected"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, deps := newArcaneServer(t, jsonHandler(tt.status, tt.body))
			res := toolutil.Dispatch(context.Background(), deps, toolutil.Policy{}, toolutil.Call{Spec: opSpec(t, tt.op), Args: tt.args, Confirm: true})
			text := resultText(t, res)
			if !res.IsError {
				t.Fatalf("not an error: %q", text)
			}
			for _, w := range tt.want {
				if !strings.Contains(text, w) {
					t.Errorf("text %q\nmissing %q", text, w)
				}
			}
			for _, w := range tt.notWant {
				if strings.Contains(text, w) {
					t.Errorf("text %q\ncontains %q", text, w)
				}
			}
		})
	}
}

// Field lines map locations through every kind of binding, and cap their
// number.
func TestDescribeError_FieldLines_Bindings(t *testing.T) {
	whole := syntheticSpec(&openapi.Operation{ID: "w", Bindings: []openapi.Binding{
		{Property: "body", In: openapi.InBodyWhole},
		{Property: "limit", In: openapi.InQuery, Wire: "limit"},
	}})
	many := make([]arcane.ProblemDetail, 12)
	for i := range many {
		many[i] = arcane.ProblemDetail{Message: "bad", Location: "query.limit"}
	}
	handler := &toolutil.ActionSpec{ID: "h.x", Domain: "h", Action: "x", InputSchema: map[string]any{"type": "object"}}
	tests := []struct {
		name    string
		spec    *toolutil.ActionSpec
		details []arcane.ProblemDetail
		want    []string
		notWant []string
	}{
		{"whole body root", whole, []arcane.ProblemDetail{{Message: "required", Location: "body"}}, []string{"- body: required"}, []string{"(body)"}},
		{"whole body nested", whole, []arcane.ProblemDetail{{Message: "bad", Location: "body.items[3].tags", Value: []any{"a"}}}, []string{`- body.items[3].tags: bad (got ["a"])`}, nil},
		{"whole body secret value hidden", whole, []arcane.ProblemDetail{{Message: "bad", Location: "body.auth.password", Value: "pw-xyz"}}, []string{"- body.auth.password: bad"}, []string{"pw-xyz"}},
		{"nested credential hidden in an object value", whole, []arcane.ProblemDetail{{Message: "bad", Location: "body.auth", Value: map[string]any{"token": "tok-xyz", "user": "u"}}}, []string{`"user":"u"`}, []string{"tok-xyz"}},
		{"content value hidden", whole, []arcane.ProblemDetail{{Message: "bad", Location: "body.composeContent", Value: "services: {}"}}, []string{"- body.composeContent: bad"}, []string{"services"}},
		{"one variable of an env list hidden", whole, []arcane.ProblemDetail{{Message: "bad", Location: "body.services[0].env[2]", Value: "DB=hunter2"}}, []string{"- body.services[0].env[2]: bad"}, []string{"hunter2"}},
		{"webhook URL hidden", whole, []arcane.ProblemDetail{{Message: "bad", Location: "body.config.webhookUrl", Value: "https://chat.example.com/hunter2"}}, []string{"- body.config.webhookUrl: bad"}, []string{"hunter2"}},
		{"query", whole, []arcane.ProblemDetail{{Message: "must be >= 1", Location: "query.limit", Value: 0}}, []string{"- limit (query.limit): must be >= 1 (got 0)"}, nil},
		{"capped", whole, many, []string{"- (2 more)"}, nil},
		{"handler action keeps the location", handler, []arcane.ProblemDetail{{Message: "bad", Location: "body.name", Value: "x"}}, []string{`- body.name: bad (got "x")`}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := toolutil.DescribeError(tt.spec, &arcane.APIError{Method: "POST", Path: "/x", Status: 422, Errors: tt.details}, nil)
			for _, w := range tt.want {
				if !strings.Contains(got, w) {
					t.Errorf("text %q\nmissing %q", got, w)
				}
			}
			for _, w := range tt.notWant {
				if strings.Contains(got, w) {
					t.Errorf("text %q\ncontains %q", got, w)
				}
			}
		})
	}
}
