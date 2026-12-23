// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package modelcorpus is the model evaluation corpus: for each case, the
// natural-language stimulus a model is given, the fixtures the case needs,
// and the key the attempt is scored against, held apart so that the code
// that builds a stimulus cannot read a key.
//
// It is modeled on jmrplens/gitlab-mcp-server's corpus of the same name,
// scaled to arcane-mcp: about ninety cases over most Arcane domains
// instead of hundreds, with the same rules.
//
// # The boundary
//
// A [Case] carries both halves. [Stimuli] returns what a run may see: the
// identifier, the prompt template, the fixtures and the surfaces. [Keys]
// returns what only a scorer may see: the ordered steps, the canonical
// action of each, and where each compared argument's right value comes
// from. The key is an unexported field, and boundary_test.go fails when any
// package other than the scorer (internal/testutil/modelcorpus/modelscore), the two
// generators (cmd/gen_model_corpus, cmd/gen_model_results) and the fake
// provider (test/modeleval/provider) names [Keys].
//
// That closes the machine half of the leak. The authorial half, a person
// writing an answer into the sentence, is held by the prompt audit in
// contract_test.go, which renders every stimulus on every surface and fails
// on one that names its own action, tool or arguments, and by review.
//
// # What is data here and what comes from the catalog
//
// A step names a canonical catalog action (container.restart), never a
// per-surface tool name. How the action is spelled on each surface, which
// arguments its schema admits and whether it is destructive are read from
// the catalog by the harness, the fake provider and the tests; this package
// imports nothing but the standard library so that both the e2e-tagged
// harness and the ordinary cmd/ binaries can share it.
//
// # Where it lives
//
// internal/testutil/modelcorpus rather than test/modeleval/corpus because
// two kinds of program import it: the harness (test/modeleval, which runs
// live behind the e2e tag) and the publishing commands under cmd/. A package
// under internal/ is importable by both, and its tests (catalog check,
// prompt audit, boundary) run in `make check` and count towards `make
// cover`, so the corpus is gated on every push without a target running.
//
// # Identifiers
//
// A case identifier is a kind letter and a number (R-01, W-02, S-01, D-03,
// X-01). It is allocated once and never reused: a retired case's number
// stays spent, so a published row can always be read against the case it
// measured.
package modelcorpus
