// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package jsontree_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
)

// recorder is a testing.TB that records the first failure instead of
// stopping the goroutine, so the failing paths can be checked.
type recorder struct {
	testing.TB
	failed string
}

func (r *recorder) Helper() {}

func (r *recorder) Fatalf(format string, args ...any) {
	if r.failed == "" {
		r.failed = fmt.Sprintf(format, args...)
	}
}

func TestAt_ValidPaths_ReturnValue(t *testing.T) {
	t.Parallel()
	doc := map[string]any{
		"a": map[string]any{"b": []any{"x"}, "s": "text"},
	}
	if got := jsontree.Obj(t, doc, "a"); len(got) != 2 {
		t.Fatalf("Obj = %v", got)
	}
	if got := jsontree.Arr(t, doc, "a", "b"); len(got) != 1 || got[0] != "x" {
		t.Fatalf("Arr = %v", got)
	}
	if got := jsontree.Str(t, doc, "a", "s"); got != "text" {
		t.Fatalf("Str = %q", got)
	}
	if got := jsontree.At[[]string](t, []string{"y"}); got[0] != "y" {
		t.Fatalf("At = %v", got)
	}
}

func TestAt_InvalidPaths_FailWithPath(t *testing.T) {
	t.Parallel()
	doc := map[string]any{"a": map[string]any{"n": 1.0}, "s": "text"}
	tests := []struct {
		name string
		run  func(tb testing.TB)
		want string
	}{
		{"intermediate not an object", func(tb testing.TB) { tb.Helper(); jsontree.Str(tb, doc, "s", "x") }, `"s" is string, not an object`},
		{"root not an object", func(tb testing.TB) { tb.Helper(); jsontree.Obj(tb, 3, "a") }, "the value is int, not an object"},
		{"wrong final type", func(tb testing.TB) { tb.Helper(); jsontree.Arr(tb, doc, "a", "n") }, `"a.n" is float64, not []interface {}`},
		{"missing key", func(tb testing.TB) { tb.Helper(); jsontree.Obj(tb, doc, "a", "m") }, `"a.m" is <nil>, not map[string]interface {}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := &recorder{TB: t}
			tt.run(r)
			if !strings.Contains(r.failed, tt.want) {
				t.Fatalf("failure = %q, want it to contain %q", r.failed, tt.want)
			}
		})
	}
}
