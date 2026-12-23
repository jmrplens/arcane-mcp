// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command audit_ratchets fails a branch that loosens one of the repository's
// ratchets, numbers that may only move one way:
//
//	audit_ratchets [-base <rev>] [-head <rev>] [-dir <repository>] [-annotate]
//
// # What it compares
//
// The tree at -head (HEAD by default) with the tree at the merge base of
// -base (origin/main by default) and -head, which is where the branch grew
// from: so a branch cut before main raised a number is judged by what it
// changed, not by what main did since. In CI, the pull request's base and
// head commits as the event names them. Both trees are read through git
// (files, never a build of either tree), so what is not committed does not
// count.
//
// # What it guards against
//
// In CI the tool that runs is the head's own: the pull request's
// cmd/audit_ratchets, mk/ratchets.mk and ci.yml job. So the job catches a
// number lowered or grown without anyone noticing, not a pull request that
// sets out to loosen one, which can change the tool or the job in the same
// diff. Against that, the guard is review of every diff touching those three
// places. No tool built from the base runs: a pull request can edit ci.yml
// too, so that would not close the gap.
//
//   - The e2e floor, test/e2e/coverage-floor.json: neither "covered" (the
//     actions the canonical record asserts on all three surfaces) nor
//     "modes" (the HTTP deployment modes it credits) may fall. Only make
//     e2e-coverage-adopt raises them; a lower number, or the file removed,
//     fails. A base without the file has nothing to compare.
//   - The open domain overviews, internal/domaindocs/domains/*.json written
//     {"open": true}: their number may not grow. It is the count go run
//     ./cmd/gen_tool_reference -open prints on any tree make check passes
//     (domaindocs.Load requires one file per catalog domain and no other),
//     read here from the files rather than by running that command on each
//     tree. The domains newly open are named, a new domain marked as such.
//     A base without the directory has nothing to compare; a head without
//     it (moved or deleted) fails.
//
// It prints one line per ratchet and exits 0 when none is loosened, 1 when
// one is or git or a file could not be read, and 2 on a usage error.
// -annotate adds a GitHub Actions error command for each failure. CI's
// ratchets job runs it on every pull request (make check-ratchets); it is
// not part of make check, since its answer depends on the branch.
package main
