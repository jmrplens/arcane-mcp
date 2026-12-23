// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command audit_e2e_coverage says what the live end-to-end suite covers, and
// keeps the answer committed.
//
// # What it reads
//
// The suite (test/e2e/suite) writes test/e2e/.ledger.json while it runs, in
// the format of the ledger package beside this file: per action, surface and
// test, how many calls were made, how many succeeded, which of them had to
// succeed (Must, MustConfirm), which had to fail and did (MustFail), which
// were cleanups; the last error text; every scenario subtest's final status
// and skip reason; and each go test invocation's provenance (commit, Arcane
// version, start, end, -run filter).
//
// Since ledger version 3 it also holds what the server's own audit
// log (D22) said of each call: after every call the suite reads the "tool
// call" record the server wrote for it (the binary's stderr over stdio and
// http, the in-process server's audit logger otherwise;
// test/e2e/harness/audit.go) and counts it when it names the call's action
// on the call's surface and tool: an ok outcome confirms the call (asserted,
// for a Must), a previewed one counts as a safe-mode preview. The format of
// that record is a test contract, pinned where it is written
// (internal/toolutil TestDispatch_Audit_TextFormatContract, cmd/arcane-mcp
// TestNewLogger_TextRecords) and where it is read
// (test/e2e/harness TestContract_AuditRecordShape). A ledger of version 2 or
// 1 confirms nothing, and -record refuses to fold it.
//
// # The committed record
//
// -record folds the ledger of the last live run into
// test/e2e/coverage-record.json: the run's provenance and, per catalog action
// and surface, one state with the tests that produced it. The states, in the
// order a cell takes the first that applies:
//
//   - asserted: a call that had to succeed (Must, MustConfirm,
//     platformMust) did, in a test that passed, and the server's audit
//     record confirmed it ran that action (outcome ok);
//   - call_only: a call that was not a cleanup succeeded in a test that
//     passed, but none was asserted: a plain Call whose answer the scenario
//     read itself, or a Must no audit record confirmed (unconfirmed: true);
//   - test_failed: such a call succeeded, but only in tests that failed;
//   - preview_only: the audit record says safe mode previewed the action,
//     and no call ran it;
//   - cleanup_only: only end-of-scenario cleanups succeeded;
//   - error_only: calls were made and all failed (mustFail says whether a
//     MustFail asked for that; error keeps the last error text);
//   - not_called.
//
// Those are facts of the run and change only with another run. Each action
// also gets a status derived from its cells and two declarations, which can
// change offline: test/e2e/untested.yaml (actions the estate cannot run,
// with reasons) and environmentSkips (declarations.go: actions a particular
// host cannot reach, matched against the recorded error). The status is
// covered (asserted on all three surfaces), exercised (asserted or called on
// all three, not asserted on all three), untested, environment, partial,
// preview_only, cleanup_only, error_only or not_exercised; the last five are
// coverage gaps. The summary also counts levels as gitlab-mcp-server does:
// L1 asserted on any surface, L2 on the dynamic surface, L3 on all three
// (= covered).
//
// # The asserted floor
//
// test/e2e/coverage-floor.json holds the fewest covered (L3) actions the
// canonical record may show, as gitlab-mcp-server's assertedFloors:
// -check-record fails a canonical record below it (record-floor) and notes
// a local one; -adopt refuses a record below it and raises it to the
// adopted record's count, never lowers it. Only an edit by hand lowers it.
// The file is committed: a canonical check without it fails (record-floor),
// and only -adopt writes a first one. There is no allowance: a healthy run
// that lost an action to an outside outage (an intermittent declaration) is
// refused, and the adoption says to dispatch e2e.yml again.
//
// A record of schema 1, folded before the audit-confirmed credit, is read in
// schema 2's terms: its succeeded cells are call_only and its failure_only
// cells error_only, so it asserts nothing and its actions are exercised.
// While the floor is 0 it is only noted (record-legacy), so the tree can
// carry one until the first adoption; once the floor is above 0 it is a
// finding, so a revert to it cannot pass. -render redraws its pages without
// writing it back, and -adopt refuses one: the next CI record replaces it.
//
// -render reclassifies the record from the current declarations and
// redraws the bilingual docs page
// (site/src/content/docs/{,es/}testing/e2e-coverage.md) from it, so editing
// untested.yaml needs no estate. The record refuses a filtered run (-run,
// -skip) or one with failed tests unless -allow-partial / -allow-failures.
//
// # The canonical record
//
// The committed record is CI's (D59): the stdio leg of e2e.yml on a GitHub
// runner, a cgroup v2 host, where every action the estate can run succeeds.
// -adopt takes it: the e2e-coverage-stdio artifact of the newest completed
// e2e.yml run of a commit (-adopt-commit: a full SHA, or an abbreviated one
// resolved to the one commit it names in the local repository, or on GitHub
// when the local repository has none; a prefix of several commits, or of
// none, is refused), or of a named run (-adopt-run,
// such as a release run whose E2E gate called e2e.yml), through the GitHub
// API with GITHUB_TOKEN. Only a fully green run is adopted (conclusion
// success): a named run that did not succeed is refused, and so is a commit
// whose newest completed e2e.yml run did not, with that run's conclusion and
// URL, rather than falling back to an older green run. The record must name
// the run's commit; the run
// becomes its CI provenance, public when GitHub says its repository is not
// private, and only then do the pages link it; it is reclassified, judged as the committed
// record and written with both pages only when nothing is found. A run
// elsewhere is a local record: -record -local folds it to
// test/e2e/coverage-record.local.json without pages, and -check-record
// -local judges it without the canonical rules.
//
// # The offline gate
//
// -check runs three checks that need no estate:
//
//   - -static scans test/e2e/suite/*.go: every string literal that names a
//     catalog action is a reference, attributed to the Test functions that
//     reach it through the package's helpers. It fails on an action no
//     scenario references and untested.yaml does not list, on an action ID
//     passed to a call verb that the catalog does not have, on an
//     untested.yaml entry that names a missing action, has no reason, or is
//     passed to a verb that asserts success (Must, MustConfirm, MustResult, Attempt, platformMust
//     or a helper that forwards its id to one), and on an environmentSkips
//     entry that names a missing action. Call sites whose action ID is not a
//     literal (table-driven loops, helpers' id parameters) are listed as
//     notes; their IDs are literals elsewhere in the package, which the
//     reference scan counts. It also lists what the real server serves
//     beside tools (prompts, resources, resource templates, completion
//     targets as completions.Handler.Targets spells them) and fails on one
//     that no table of test/e2e/suite/capabilities_test.go names
//     (capabilities.go: capPrompts, capCompletions, capTemplates,
//     capResources, capGuides, capManifest). It also requires the live
//     scenario of each HTTP deployment mode (modes.go): a missing one is
//     mode-missing.
//   - -check-record judges the committed record against the tree: schema,
//     catalog drift either way, statuses against the current declarations,
//     untested.yaml entries the record shows covered, coverage gaps, a
//     filtered or failing run, and actions the record credits that no
//     scenario references any more; without -local also that it is
//     canonical (record-canonical): a GitHub Actions run, over stdio, on a
//     cgroup v2 host; and, once the record credits any HTTP mode scenario
//     or the floor file's modes count is above zero, that it credits all of
//     them (mode-unrecorded). It also applies the asserted floor (record-floor, a
//     note for a local record) and the skip gate
//     (skips.go, as gitlab-mcp-server's skip_declarations.go): a skipped
//     subtest no skipDeclarations entry excuses by test, reason fragment and
//     category (skip-undeclared), and an entry not marked intermittent that
//     matched no skip (skip-stale); a skipped top-level test counts too.
//     -static refuses a skip through a *testing.T (skip-raw: Skip, Skipf or
//     SkipNow on a test's t, a nested t.Run's, or a T's embedded t.T)
//     outside T's own Skip and Skipf, which record the reason, unless
//     rawSkipAllowed declares it. Tests the record names that no longer
//     exist, and a record older than 90 days, are notes.
//   - -check-page compares both pages with a fresh rendering of the record.
//
// Exit status: 0 clean, 1 findings, 2 usage or I/O errors.
package main
