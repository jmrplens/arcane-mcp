// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"slices"
)

// The HTTP deployment modes: one live scenario per mode
// (test/e2e/suite/http_modes_test.go) starts the binary over Streamable
// HTTP in that mode and calls actions through it. Each mode is a cell the
// coverage must show:
//
//   - -static fails when the suite has no Test function of a required
//     mode (mode-missing);
//   - -check-record fails when the record credits asserted calls of some of
//     the modes but not of all (mode-unrecorded), or of none once the floor
//     file (coverage-floor.json, "modes", raised by -adopt) says an adopted
//     record credited them. Before that, a record that credits none of them
//     predates the scenarios and gets a note.

// httpModeTests are the scenarios of the required modes, one per mode:
// apikey (D24), several instances (D28), endpoint mode (D56), stateless
// (D23) and TLS (D32).
var httpModeTests = []string{
	"TestHTTPMode_APIKey",
	"TestHTTPMode_Instances",
	"TestHTTPMode_Endpoint",
	"TestHTTPMode_Stateless",
	"TestHTTPMode_TLS",
}

// requiredModes is the list of required mode scenarios: httpModeTests, or
// o.modeTests in tests (none with a test catalog unless it is set).
func (o options) requiredModes() []string {
	switch {
	case o.modeTests != nil:
		return o.modeTests
	case o.catalog != nil:
		return nil
	}
	return httpModeTests
}

// judgeModesStatic adds a finding to r for every required mode scenario the
// suite does not declare.
func judgeModesStatic(r *staticResult, required []string) {
	for _, name := range required {
		if !slices.Contains(r.TestFuncs, name) {
			r.Findings = append(r.Findings, fmt.Sprintf("mode-missing: the suite has no %s, the live scenario of a required HTTP mode: see cmd/audit_e2e_coverage/modes.go", name))
		}
	}
}

// missingModes are the required mode scenarios the record credits no
// asserted call of. Only an asserted cell credits its tests: a call that had
// to succeed did, and the server's audit record confirmed it.
func missingModes(rec *record, required []string) []string {
	credited := map[string]bool{}
	for _, ar := range rec.Actions {
		for _, c := range ar.Surfaces {
			if c == nil || c.State != stateAsserted {
				continue
			}
			for _, test := range c.Tests {
				credited[test] = true
			}
		}
	}
	var missing []string
	for _, name := range required {
		if !credited[name] {
			missing = append(missing, name)
		}
	}
	return missing
}

// judgeModesRecord adds to v a finding for every required mode scenario
// the record credits no asserted call of, once the record credits one of
// them or the floor says an adopted record credited floorModes of them, and
// one when the record credits fewer than floorModes (mode-floor). A
// record that credits none while the floor is zero predates the scenarios
// and gets a note; so does a local record (another run may have filtered
// them out) that credits none.
func judgeModesRecord(v *verdict, rec *record, required []string, floorModes int, local bool) {
	if len(required) == 0 {
		return
	}
	missing := missingModes(rec, required)
	switch {
	case len(missing) == 0 && len(required) < floorModes && local:
		v.notef("modes: the record credits %d HTTP mode scenarios, below the %d the adopted record credits", len(required), floorModes)
	case len(missing) == 0 && len(required) < floorModes:
		// Every required scenario is credited, yet fewer than an adopted
		// record credited: one was removed from httpModeTests, which the
		// per-name check cannot see (a swapped one is missing by name).
		v.failf("mode-floor: the record credits %d HTTP mode scenarios, below the floor of %d (%s): a mode scenario was removed", len(required), floorModes, floorRelPath)
	case len(missing) == 0:
	case len(missing) == len(required) && floorModes == 0:
		v.notef("modes: the record credits no call of the HTTP mode scenarios (%d), so it predates them: adopt a record from a run that includes them", len(required))
	case len(missing) == len(required) && local:
		v.notef("modes: the record credits no call of the HTTP mode scenarios, which the adopted record credits %d of", floorModes)
	default:
		for _, name := range missing {
			v.failf("mode-unrecorded: the record credits no asserted call of %s, the live scenario of a required HTTP mode (the floor counts %d of %d credited): run it and fold a new record", name, floorModes, len(required))
		}
	}
}
