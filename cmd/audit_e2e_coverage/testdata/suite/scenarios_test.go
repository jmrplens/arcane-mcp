// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import "testing"

func TestAlpha(t *testing.T) {
	EachSurface(t, func(t *T) {
		listAlpha(t)
		t.MustConfirm("alpha.delete", nil)
		t.Cleanup("alpha.delete", nil)
		t.MustFail("alpha.get", nil, false)
		helperMust(t, "beta.broken")
		waitFor(t, "container-1")
		t.Must("alpha.nope", nil)
		for _, c := range []struct{ id string }{{"beta.get"}} {
			t.Must(c.id, nil)
		}
	})
}

func TestBeta(t *testing.T) {
	EachSurface(t, func(t *T) {
		helperRaw(t, "beta.list")
		t.MustFail(pick(), nil, false)
		_ = shared
	})
}

func pick() string { return "beta.get" }
