// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package jsontree reads decoded JSON values (and other dynamically typed
// values) in tests: each helper walks a path of object keys and asserts the
// type of what it finds, failing the test with the path in the message
// instead of panicking on an unchecked type assertion.
package jsontree

import (
	"fmt"
	"strings"
	"testing"
)

// At walks keys through nested map[string]any values starting at v and
// returns the value found there as a T. It fails tb when an intermediate
// value is not an object or the final value is not a T.
func At[T any](tb testing.TB, v any, keys ...string) T {
	tb.Helper()
	cur := v
	for i, k := range keys {
		m, ok := cur.(map[string]any)
		if !ok {
			tb.Fatalf("jsontree: %s is %T, not an object", describe(keys[:i]), cur)
			var zero T
			return zero
		}
		cur = m[k]
	}
	out, ok := cur.(T)
	if !ok {
		tb.Fatalf("jsontree: %s is %T, not %T", describe(keys), cur, out)
	}
	return out
}

// Obj returns the object at keys below v.
func Obj(tb testing.TB, v any, keys ...string) map[string]any {
	tb.Helper()
	return At[map[string]any](tb, v, keys...)
}

// Arr returns the array at keys below v.
func Arr(tb testing.TB, v any, keys ...string) []any {
	tb.Helper()
	return At[[]any](tb, v, keys...)
}

// Str returns the string at keys below v.
func Str(tb testing.TB, v any, keys ...string) string {
	tb.Helper()
	return At[string](tb, v, keys...)
}

func describe(keys []string) string {
	if len(keys) == 0 {
		return "the value"
	}
	return fmt.Sprintf("%q", strings.Join(keys, "."))
}
