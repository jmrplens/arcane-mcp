// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package outputfit_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/outputfit"
)

// recorder is a testing.TB that keeps what Check reports instead of
// failing the test that runs it.
type recorder struct {
	testing.TB
	errors []string
	fatal  string
}

func (r *recorder) Helper() {}

func (r *recorder) Errorf(format string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}

func (r *recorder) Fatalf(format string, args ...any) {
	r.fatal = fmt.Sprintf(format, args...)
}

// Check takes a value of the action's own members and types, and reports
// a misfit type, a member its schema does not declare (CheckTypes lets
// that one pass), a value the dispatch schema refuses, and an unknown
// action.
func TestCheck(t *testing.T) {
	cases := []struct {
		name  string
		check func(*recorder)
		want  []string
	}{
		{"fits", func(r *recorder) {
			outputfit.Check(r, "webhook.trigger", map[string]any{"status": "accepted"})
		}, nil},
		{"misfit type", func(r *recorder) {
			outputfit.Check(r, "webhook.trigger", map[string]any{"status": 1})
		}, []string{"does not fit its output schema", "does not fit the dispatch schema"}},
		{"undeclared member", func(r *recorder) {
			outputfit.Check(r, "webhook.trigger", map[string]any{"status": "accepted", "message": "x"})
		}, []string{"member message of"}},
		{"undeclared member, types only", func(r *recorder) {
			outputfit.CheckTypes(r, "webhook.trigger", map[string]any{"status": "accepted", "message": "x"})
		}, nil},
		{"dispatch misfit", func(r *recorder) {
			outputfit.CheckTypes(r, "webhook.trigger", map[string]any{"items": "x"})
		}, []string{"does not fit the dispatch schema"}},
	}
	for _, tc := range cases {
		r := &recorder{TB: t}
		tc.check(r)
		got := strings.Join(r.errors, "\n")
		if len(r.errors) != len(tc.want) {
			t.Errorf("%s: errors %q, want %d", tc.name, got, len(tc.want))
		}
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: errors %q lack %q", tc.name, got, w)
			}
		}
	}
	r := &recorder{TB: t}
	outputfit.CheckTypes(r, "no.such_action", map[string]any{})
	if !strings.Contains(r.fatal, "no.such_action declares no output schema") {
		t.Errorf("unknown action: %q", r.fatal)
	}
}
