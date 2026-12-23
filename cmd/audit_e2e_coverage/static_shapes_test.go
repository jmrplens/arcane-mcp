// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"strings"
	"testing"
)

// shapesSuite holds declarations and calls the scan must read without
// taking them for action calls or ID-forwarding helpers: parameters
// without names, an id that is not a string or not an identifier type, a
// second id parameter, a receiver of another package's type, a helper that
// forwards a parameter other than id, and an action call whose ID is not a
// string. A dotted string of no catalog domain in an action call is a
// finding: an action of a domain the catalog lost (dashboard.get after
// Arcane v3) is dead too.
const shapesSuite = `
type T struct{}

func (t *T) Must(id string, params map[string]any) map[string]any { return nil }

func unnamed(string, int) {}

func intID(id int) {}

func pointerID(id *string) {}

func twoIDs(id string, id string) {}

func (x other.T) selectorReceiver() {}

func forwardsOther(t *T, id string, other string) { t.Must(other, nil) }

func TestShapes(t0 *testing.T) {
	var t *T
	t.Must(42, nil)
	t.Must("nodomain.x", nil)
	t.Must("alpha.get", nil)
	forwardsOther(t, "x", "y")
}
`

// TestScanSuite_Shapes: of shapesSuite, only the literal alpha.get is an
// action reference; no helper becomes a verb; the call with a parameter
// other than id is a dynamic call site; the one finding is nodomain.x, an
// action ID of a domain the catalog does not have.
func TestScanSuite_Shapes(t *testing.T) {
	res, err := scanSuite(capSuite(t, shapesSuite, ""), *fakeCatalog("alpha.get"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.References) != 1 || len(res.References["alpha.get"]) != 1 {
		t.Errorf("references = %v", res.References)
	}
	if len(res.Dynamic) != 1 || !strings.Contains(res.Dynamic[0], "Must(other, ...) in forwardsOther") {
		t.Errorf("dynamic = %v", res.Dynamic)
	}
	want := `capabilities_test.go:23: unknown-action: Must("nodomain.x"): the catalog has no domain nodomain`
	if len(res.Findings) != 1 || res.Findings[0] != want {
		t.Errorf("findings = %v, want [%s]", res.Findings, want)
	}
}
