// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// A miniature e2e suite for the static scan's unit tests: the verbs, two
// helpers and the package-level declarations the real suite has.
package suite

import "testing"

type Result struct{ IsError bool }

type caller struct{}

func (c *caller) Call(ctx any, id string, params map[string]any, confirm bool) (*Result, error) {
	return &Result{}, nil
}

type T struct {
	*testing.T
	caller *caller
}

type ledgerT struct{}

// call shares its name with T.call but not its shape.
func (l *ledgerT) call(t *T, id, surface string, kind string, res *Result) {}

func (t *T) Call(id string, params map[string]any, confirm bool) *Result {
	return t.call(id, params, confirm, "call")
}

func (t *T) call(id string, params map[string]any, confirm bool, kind string) *Result {
	res, _ := t.caller.Call(nil, id, params, confirm)
	return res
}

func (t *T) Must(id string, params map[string]any) map[string]any {
	t.call(id, params, false, "must")
	return nil
}

func (t *T) MustConfirm(id string, params map[string]any) map[string]any {
	t.call(id, params, true, "must")
	return nil
}

func (t *T) MustFail(id string, params map[string]any, confirm bool) string {
	t.call(id, params, confirm, "must_fail")
	return ""
}

func (t *T) Cleanup(id string, params map[string]any) {
	t.T.Cleanup(func() { _, _ = t.caller.Call(nil, id, params, false) })
}

// helperMust asserts success through Must: a success verb.
func helperMust(t *T, id string) { t.Must(id, nil) }

// helperRaw only inspects the result.
func helperRaw(t *T, id string) { t.Call(id, nil, false) }

// waitFor takes a container id, not an action.
func waitFor(t *T, id string) { _ = id }

func listAlpha(t *T) { t.Must("alpha.list", nil) }

func EachSurface(t *testing.T, fn func(*T)) {}

var shared = "gamma.get"
