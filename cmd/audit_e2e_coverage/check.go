// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/cmd/audit_e2e_coverage/ledger"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
)

// The transports through the real binary (harness.TransportStdio and
// harness.TransportHTTP; the harness is not imported here).
const (
	transportStdio = "stdio"
	transportHTTP  = "http"
)

// recordNoteAge is the age past which the record is announced as old.
const recordNoteAge = 90 * 24 * time.Hour

// verdict is what a check found: findings fail, notes inform.
type verdict struct {
	Findings []string
	Notes    []string
}

func (v *verdict) failf(format string, args ...any) {
	v.Findings = append(v.Findings, fmt.Sprintf(format, args...))
}

func (v *verdict) notef(format string, args ...any) {
	v.Notes = append(v.Notes, fmt.Sprintf(format, args...))
}

// checkRecord judges the committed record against the tree. static may be
// nil when the scan did not run.
func checkRecord(rec *record, cat catalogInfo, decl declarations, static *staticResult, now time.Time) *verdict {
	v := &verdict{}
	checkCatalog(v, rec, cat)
	if len(v.Findings) > 0 {
		return v
	}
	checkStatuses(v, rec, decl)
	checkRun(v, rec, now)
	var testFuncs []string
	if static != nil {
		checkAgainstStatic(v, rec, static)
		testFuncs = static.TestFuncs
	}
	checkSkips(v, rec, decl.skips, testFuncs)
	return v
}

// checkCatalog holds the record to the catalog's actions: every one of them
// and no other, each under its domain, with a cell of a known state on every
// surface.
func checkCatalog(v *verdict, rec *record, cat catalogInfo) {
	for _, id := range cat.ids {
		ar, ok := rec.Actions[id]
		if !ok {
			v.failf("record-stale: %s is in the catalog but not in the record: run the suite and fold a new record (make test-e2e e2e-coverage-record)", id)
			continue
		}
		if ar.Domain != cat.domain[id] {
			v.failf("record-stale: the record files %s under domain %q, the catalog under %q", id, ar.Domain, cat.domain[id])
		}
		for _, surface := range surfacecall.Surfaces {
			if ar.Surfaces[surface] == nil {
				v.failf("record-shape: %s has no %s cell", id, surface)
			} else if !slices.Contains(cellStates, ar.Surfaces[surface].State) {
				v.failf("record-shape: %s on %s has unknown state %q", id, surface, ar.Surfaces[surface].State)
			}
		}
	}
	for _, id := range sortedKeys(rec.Actions) {
		if !cat.has(id) {
			v.failf("record-stale: the record holds %s, which the catalog no longer has: fold a new record (make test-e2e e2e-coverage-record)", id)
		}
	}
}

// checkStatuses compares the record's statuses with a fresh classification
// and reports what no declaration accounts for.
func checkStatuses(v *verdict, rec *record, decl declarations) {
	stale := false
	for _, id := range sortedKeys(rec.Actions) {
		ar := rec.Actions[id]
		status, reason := statusOf(id, ar, decl, rec.Run.Host)
		if status != ar.Status || reason != ar.Reason {
			stale = true
			v.failf("record-classification: %s is %s in the record but %s under the current declarations: make gen-e2e-coverage-page", id, ar.Status, status)
		}
		checkStatus(v, id, ar, status, decl)
	}
	if !stale && !summaryEqual(summarize(rec), rec.Summary) {
		v.failf("record-summary: the summary does not match the actions: make gen-e2e-coverage-page")
	}
	for _, n := range intermittentNotes(rec, decl) {
		v.notef("%s", n)
	}
	checkEnvironmentUnused(v, rec, decl)
}

// checkStatus reports an action whose current status is a gap, or does not
// fit its entry in untested.yaml.
func checkStatus(v *verdict, id string, ar *actionRecord, status string, decl declarations) {
	if _, listed := decl.untested[id]; listed && (status == statusCovered || status == statusExercised) {
		v.failf("untested-covered: untested.yaml lists %s, but the record shows it succeeded on every surface: drop the entry", id)
	}
	if status == statusUntested && hasSuccess(ar) {
		v.notef("untested-partial: untested.yaml lists %s, and the record shows it succeeded on some surfaces", id)
	}
	if gapStatuses[status] {
		v.failf("coverage-gap: %s is %s in the recorded run (%s)", id, status, describeCells(ar))
	}
}

// checkEnvironmentUnused notes each host-dependent declaration (not
// intermittent) of an action the record shows succeeding on every surface
// of a host the declaration applies to.
func checkEnvironmentUnused(v *verdict, rec *record, decl declarations) {
	for _, e := range decl.environment {
		ar := rec.Actions[e.Action]
		if ar == nil || (ar.Status != statusCovered && ar.Status != statusExercised) || e.Intermittent || !e.appliesTo(rec.Run.Host) {
			continue
		}
		if e.CgroupVersion != "" {
			v.notef("environment-unused: %s is declared unreachable on cgroup v%s hosts, and succeeded everywhere in the recorded run on one", e.Action, e.CgroupVersion)
		} else {
			v.notef("environment-unused: %s is declared unreachable on some hosts, and succeeded everywhere in the recorded run", e.Action)
		}
	}
}

// hasSuccess reports whether any surface succeeded (asserted or called).
func hasSuccess(ar *actionRecord) bool {
	for _, c := range ar.Surfaces {
		if c != nil && exercisedStates[c.State] {
			return true
		}
	}
	return false
}

// describeCells spells an action's cells for a finding.
func describeCells(ar *actionRecord) string {
	cells := make([]string, 0, len(surfacecall.Surfaces))
	for _, surface := range surfacecall.Surfaces {
		state := "missing"
		if c := ar.Surfaces[surface]; c != nil {
			state = c.State
		}
		cells = append(cells, surface+" "+state)
	}
	return strings.Join(cells, ", ")
}

// summaryEqual compares two summaries.
func summaryEqual(a, b summary) bool {
	if a.Actions != b.Actions || a.Domains != b.Domains || a.Levels != b.Levels || len(a.Statuses) != len(b.Statuses) || len(a.Surfaces) != len(b.Surfaces) {
		return false
	}
	for k, n := range a.Statuses {
		if b.Statuses[k] != n {
			return false
		}
	}
	for surface, states := range a.Surfaces {
		if len(states) != len(b.Surfaces[surface]) {
			return false
		}
		for k, n := range states {
			if b.Surfaces[surface][k] != n {
				return false
			}
		}
	}
	return true
}

// checkRun judges the run's provenance.
func checkRun(v *verdict, rec *record, now time.Time) {
	if len(rec.Run.Filters) > 0 {
		v.failf("record-partial: the record comes from a filtered run (%v): fold one from a full make test-e2e", rec.Run.Filters)
	}
	if rec.Run.TimedOut {
		v.failf("record-timeout: go test's -timeout cut the recorded run, so the actions it never reached are gaps of the limit, not of the suite: fold one from a run that finishes")
	}
	if len(rec.Tests.Failures) > 0 {
		v.failf("record-failures: tests failed in the recorded run: %v", rec.Tests.Failures)
	}
	date, err := time.Parse(time.DateOnly, rec.Run.Date)
	switch {
	case err != nil:
		v.failf("record-date: the run date %q does not parse: %v", rec.Run.Date, err)
	case now.Sub(date) > recordNoteAge:
		v.notef("record-age: the record was measured on %s, more than %d days ago: refresh it with a live run", rec.Run.Date, int(recordNoteAge.Hours()/24))
	}
	if rec.Run.Commit == "" {
		v.failf("record-provenance: the record names no commit")
	}
	switch rec.Run.Transport {
	case transportStdio, transportHTTP:
	case "":
		v.failf("record-transport: the record does not say how the scenarios reached arcane-mcp: fold one from a run through the binary (make test-e2e)")
	default:
		v.failf("record-transport: the recorded run went over %s, not through the arcane-mcp binary (stdio or http): run make test-e2e without E2E_TRANSPORT=%s and fold a new record",
			rec.Run.Transport, rec.Run.Transport)
	}
	if rec.Run.Host == nil || rec.Run.Host.CgroupVersion == "" {
		v.failf("record-host: the record does not describe the host whose Docker ran the estate (docker info): fold one from a current suite")
	}
}

// checkCanonical holds the committed record to D59: the CI record is
// canonical, so it comes from a GitHub Actions run, over stdio, on a cgroup
// v2 host (GitHub's runners), where every action the estate can run is
// covered. A run on a cgroup v1 host is a local record:
// make e2e-coverage-record folds it beside the committed one, and -local
// judges it without these rules.
func checkCanonical(v *verdict, rec *record) {
	const adopt = "take CI's record with make e2e-coverage-adopt (E2E_ADOPT_COMMIT or E2E_ADOPT_RUN)"
	if rec.Run.CI == nil || rec.Run.CI.Repository == "" || rec.Run.CI.RunID == "" {
		v.failf("record-canonical: the committed record names no GitHub Actions run, and the canonical record is CI's (D59): %s", adopt)
	}
	if rec.Run.Transport != transportStdio {
		v.failf("record-canonical: the committed record comes from a run over %s, and the canonical record is the stdio leg's: %s", transportName(rec.Run.Transport), adopt)
	}
	if rec.Run.Host == nil || rec.Run.Host.CgroupVersion != "2" {
		cg := "an undescribed"
		if rec.Run.Host != nil && rec.Run.Host.CgroupVersion != "" {
			cg = "a cgroup v" + rec.Run.Host.CgroupVersion
		}
		v.failf("record-canonical: the committed record was measured on %s host, and the canonical record comes from a cgroup v2 host (GitHub's runners): %s", cg, adopt)
	}
}

// checkAgainstStatic cross-checks the record with the suite as it is now.
func checkAgainstStatic(v *verdict, rec *record, static *staticResult) {
	tests := map[string]bool{}
	for _, t := range static.TestFuncs {
		tests[t] = true
	}
	gone := map[string]bool{}
	for _, id := range sortedKeys(rec.Actions) {
		ar := rec.Actions[id]
		if hasSuccess(ar) && len(static.References[id]) == 0 {
			v.failf("record-unreferenced: the record credits %s, but no scenario names it any more: run the suite and fold a new record", id)
		}
		for _, c := range ar.Surfaces {
			for _, t := range c.Tests {
				if !tests[t] && !gone[t] && t != ledger.Unattributed {
					gone[t] = true
					v.notef("record-test-gone: the record names %s, which the suite no longer has", t)
				}
			}
		}
	}
}
