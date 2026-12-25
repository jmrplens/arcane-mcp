// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"slices"
	"strings"
)

// skipDeclaration excuses one skip a full live run may end with, as
// gitlab-mcp-server's skip_declarations.go does: -check-record
// fails a record with a skip no declaration excuses, and one whose
// declaration (unless intermittent) matched no skip.
type skipDeclaration struct {
	// Test is the skipped subtest's full name, or the name of a test every
	// subtest of which the declaration covers (a scenario that skips on each
	// surface for one reason).
	Test string
	// Because is a fragment of the reason the subtest gave (T.Skip), which
	// the recorded reason must contain: it keeps the declaration from
	// excusing the same test when it starts skipping for another reason.
	Because string
	// Category says what kind of skip this is (skipCategories).
	Category string
	// Intermittent says the skip happens in some runs only, so a run without
	// it does not make the declaration stale.
	Intermittent bool
	// Reason says why the skip may stand, in the words a reviewer needs to
	// judge whether it still does.
	Reason string
}

// Skip categories. The set is small on purpose: every category names what
// would have to change for its entries to go. There is none for a fixture
// the estate failed to set up or a guard that found the estate not as
// provisioned: a fresh estate (make e2e-up) sets every fixture up, so such a
// skip is a run to repeat, not one to excuse.
const (
	// skipCategoryExternalService is a third-party service on the internet
	// that a scenario needs and that did not answer. It goes when the
	// scenario no longer needs the service.
	skipCategoryExternalService = "external-service"
	// skipCategoryInProcess is a scenario that exercises the binary itself
	// (a second client session on it), skipping when the run builds the
	// server in the test process (E2E_TRANSPORT=inproc, a debugging switch
	// whose records the canonical checks refuse). It goes if the in-process
	// harness gains the same client.
	skipCategoryInProcess = "in-process"
	// skipCategoryV3Sync is a scenario a sync to a new Arcane release could
	// not port mechanically (it needs a rewrite for a changed route, say),
	// skipped through the suite's skipV3Sync. It goes when the scenario is
	// ported, and main may hold none (-forbid-v3-sync, v3sync.go).
	skipCategoryV3Sync = "v3-sync"
	// skipCategorySharedEngine is an action Arcane cannot scope to the
	// scenario's own resources (it acts on every resource of an engine
	// other scenarios share), skipped when another scenario's resources
	// would be hit. It goes when Arcane can filter the action.
	skipCategorySharedEngine = "shared-engine"
)

// skipCategories is the set a declaration's category must belong to.
var skipCategories = map[string]bool{
	skipCategoryExternalService: true, skipCategoryInProcess: true, skipCategoryV3Sync: true, skipCategorySharedEngine: true,
}

// skipDeclarations are the skips a full run may end with. Every other skip
// of the suite (mobile_push_v3_test.go's relay that is not the estate's, for
// one) is a guard against an estate that is not as provisioned, and fails
// the record. federated_credential.token_exchange no longer needs Duende's
// public demo: federated_credential_v3_test.go serves an issuer of its own
// inside the estate.
var skipDeclarations = []skipDeclaration{
	{
		Test: "TestCapabilities_Elicitation", Because: "not in process",
		Category: skipCategoryInProcess, Intermittent: true,
		Reason: "the scenario opens a second client session, with an elicitation handler, on the arcane-mcp binary under test " +
			"(harness.Launcher.ConnectWith); a run with E2E_TRANSPORT=inproc has no binary, so each subtest skips. Runs over stdio " +
			"and http, the canonical ones, never skip it.",
	},
	{
		Test: "TestPodmanPod_V3", Because: "podman_pod.prune not run",
		Category: skipCategorySharedEngine, Intermittent: true,
		Reason: "Arcane v3.2.1 sends Podman's pod prune no filter (backend/pkg/podman/pods.go PodPrune), so it removes every Exited or " +
			"Stopped pod of the engine. The Podman leg is shared with the podman and podman_quadlet scenarios: the subtest prunes only " +
			"when every stopped pod is its own, waits two minutes for the others to go, and else runs every other step and skips the prune.",
	},
	{
		Test: "TestS3DestinationV3_Sync", Because: "s3_destination.sync not run",
		Category: skipCategorySharedEngine, Intermittent: true,
		Reason: "s3_destination.sync replaces the whole set of S3 destinations of the instance (backend/internal/s3/service.go " +
			"SyncS3Destinations deletes every unlisted one not in use), and their secrets cannot be read back to resend them. Manager b " +
			"is shared with the backup and volume_backup scenarios, which keep destinations there while they run: the subtest waits two " +
			"minutes for b to hold only this domain's destinations and else skips.",
	},
}

// excuses reports whether d covers a skip of test with reason.
func (d skipDeclaration) excuses(s skippedTest) bool {
	if s.Test != d.Test && !strings.HasPrefix(s.Test, d.Test+"/") {
		return false
	}
	return strings.Contains(s.Reason, d.Because)
}

// checkSkips holds the record's skips to the declarations: an undeclared
// skip and a declaration (not intermittent) that matched no skip are
// findings, a skip an intermittent declaration excused is a note, and so is
// none of this for a local record's declarations of tests the static scan
// does not know (testFuncs nil: no scan).
func checkSkips(v *verdict, rec *record, decls []skipDeclaration, testFuncs []string) {
	used := make([]bool, len(decls))
	for _, s := range rec.Tests.Skips {
		i := slices.IndexFunc(decls, func(d skipDeclaration) bool { return d.excuses(s) })
		if i < 0 {
			v.failf("skip-undeclared: %s skipped (%q): make the scenario run, or declare the skip with a category and a reason in skipDeclarations (cmd/audit_e2e_coverage/skips.go)", s.Test, s.Reason)
			continue
		}
		used[i] = true
		if decls[i].Intermittent {
			v.notef("skip-intermittent: %s skipped in this record (%s), excused as intermittent (%s): if it keeps skipping, the service may be gone", s.Test, s.Reason, decls[i].Category)
		}
	}
	known := map[string]bool{}
	for _, t := range testFuncs {
		known[t] = true
	}
	for i, d := range decls {
		top, _, _ := strings.Cut(d.Test, "/")
		switch {
		case !skipCategories[d.Category] || d.Because == "" || d.Reason == "":
			v.failf("skip-declaration: the declaration of %s needs a known category (%q), the fragment of its reason it matches and why it may stand", d.Test, d.Category)
		case testFuncs != nil && !known[top]:
			v.failf("skip-declaration: skipDeclarations names %s, which the suite does not have", top)
		case !used[i] && !d.Intermittent:
			v.failf("skip-stale: skipDeclarations excuses %s skipping (%q), and the recorded run has no such skip: drop the declaration", d.Test, d.Because)
		}
	}
}
