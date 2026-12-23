// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// floorRelPath is the asserted floor, relative to the repository root.
const floorRelPath = "test/e2e/coverage-floor.json"

// floorNote opens the floor file.
const floorNote = "The fewest actions the canonical e2e coverage record must assert on all three surfaces (status covered), " +
	"as gitlab-mcp-server's assertedFloors. make check fails on a committed record below it. It only rises: " +
	"make e2e-coverage-adopt raises it to the adopted record's count, and nothing lowers it but an edit by hand, " +
	"which a review refuses unless the commit says why the suite asserts less. See cmd/audit_e2e_coverage/doc.go."

// assertedFloor is the floor file.
type assertedFloor struct {
	Note string `json:"note"`
	// Covered is the floor: actions asserted on all three surfaces.
	Covered int `json:"covered"`
	// Modes is how many of the required HTTP mode scenarios (modes.go) the
	// adopted record credits: once above zero, a record that credits fewer
	// fails, so the mode cells cannot be lost by a record that predates them.
	Modes int `json:"modes,omitempty"`
	// missing says there was no file: a floor of zero to -adopt, which
	// writes it, and a finding to the canonical checks (checkFloor), since
	// deleting the committed file must not remove the floor.
	missing bool
}

// loadFloor reads the floor file; a missing one is a floor of zero, marked
// missing.
func loadFloor(path string) (assertedFloor, error) {
	raw, err := os.ReadFile(filepath.Clean(path))
	if errors.Is(err, os.ErrNotExist) {
		return assertedFloor{Note: floorNote, missing: true}, nil
	}
	if err != nil {
		return assertedFloor{}, fmt.Errorf("read floor: %w", err)
	}
	var f assertedFloor
	if err = json.Unmarshal(raw, &f); err != nil {
		return assertedFloor{}, fmt.Errorf("decode floor %s: %w", path, err)
	}
	if f.Covered < 0 {
		return assertedFloor{}, fmt.Errorf("floor %s: covered is %d, below zero", path, f.Covered)
	}
	if f.Modes < 0 {
		return assertedFloor{}, fmt.Errorf("floor %s: modes is %d, below zero", path, f.Modes)
	}
	return f, nil
}

// encodeFloor renders the floor file. A string and an int always encode,
// so there is no error to return (errchkjson knows the types are safe).
func encodeFloor(f assertedFloor) []byte {
	f.Note = floorNote
	raw, _ := json.MarshalIndent(f, "", "  ") //nolint:errchkjson // a string and an int always encode
	return append(raw, '\n')
}

// checkFloor holds the record to the floor: below it is a finding for the
// canonical record and a note for a local one (another host may assert
// less); above it, a note that the next adoption raises it. A missing floor
// file is a finding for the canonical record. A legacy record asserts
// nothing by construction: it is only noted while the floor is 0 (before the
// first adoption of a schema 2 record), and a finding once the floor is
// above it, so a revert to an old record cannot pass.
func checkFloor(v *verdict, rec *record, f assertedFloor, local bool) {
	covered := rec.Summary.Statuses[statusCovered]
	if f.missing && !local {
		v.failf("record-floor: %s is missing: the floor is committed and only make e2e-coverage-adopt writes it; restore it from git", floorRelPath)
	}
	switch {
	case rec.legacy && f.Covered > 0:
		v.failf("record-legacy: the record predates the audit-confirmed credit (schema %d) and asserts nothing, below the floor of %d (%s): adopt a schema %d record (make e2e-coverage-adopt)", legacySchemaVersion, f.Covered, floorRelPath, recordSchemaVersion)
	case rec.legacy:
		v.notef("record-legacy: the record predates the audit-confirmed credit (schema %d): it asserts nothing, so the floor of %d is not applied; adopt the next CI run of e2e.yml (make e2e-coverage-adopt)", legacySchemaVersion, f.Covered)
	case covered < f.Covered && local:
		v.notef("record-floor: the record asserts %d actions on all three surfaces, below the floor of %d the canonical record must reach", covered, f.Covered)
	case covered < f.Covered:
		v.failf("record-floor: the record asserts %d actions on all three surfaces, below the floor of %d (%s): a scenario lost its asserted calls, or the server's audit records were not read", covered, f.Covered, floorRelPath)
	case covered > f.Covered && !local:
		v.notef("record-floor-raise: the record asserts %d actions on all three surfaces, above the floor of %d: adopting it raises the floor", covered, f.Covered)
	}
}

// raiseFloor writes the floor up to the record's counts, never down: the
// actions it asserts and the required mode scenarios it credits. It reports
// the actions' floor and whether that moved.
func raiseFloor(path string, rec *record, modes []string) (floor int, raised bool, err error) {
	f, err := loadFloor(path)
	if err != nil {
		return 0, false, err
	}
	covered := rec.Summary.Statuses[statusCovered]
	raised = !rec.legacy && covered > f.Covered
	if raised {
		f.Covered = covered
	}
	credited := len(modes) - len(missingModes(rec, modes))
	modesRaised := !rec.legacy && credited > f.Modes
	if modesRaised {
		f.Modes = credited
	}
	if !raised && !modesRaised {
		return f.Covered, false, nil
	}
	if writeErr := writeFile(path, encodeFloor(f)); writeErr != nil {
		return 0, false, writeErr
	}
	return f.Covered, raised, nil
}

// outageHint says why a healthy run can fall below the floor: an action an
// intermittent declaration excuses (an outside service that did not answer)
// is not asserted in that run. There is no allowance for it: the floor is
// the adopted count, so such a run is dispatched again, not adopted.
func outageHint(decl declarations) string {
	var outside []string
	for _, e := range decl.environment {
		if e.Intermittent {
			outside = append(outside, e.Action)
		}
	}
	for _, s := range decl.skips {
		if s.Intermittent {
			outside = append(outside, s.Test)
		}
	}
	if len(outside) == 0 {
		return "below the floor: dispatch e2e.yml again on the commit once the cause is fixed"
	}
	return "below the floor: if an outside service was down in this run (" + strings.Join(outside, ", ") +
		" depend on one), the run lost that credit; dispatch e2e.yml again on the commit rather than lowering the floor"
}
