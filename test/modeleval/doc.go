// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package modeleval runs language models against arcane-mcp and writes down
// what they did, modeled on jmrplens/gitlab-mcp-server's test/e2e/modeleval
// and scaled to this repository.
//
// A run puts each case of internal/testutil/modelcorpus to each configured
// model on each configured surface: it builds the case's fixtures on the
// evaluation's own disposable Arcane (scripts/target.sh, containers me-*),
// starts an arcane-mcp server for the surface, shows the model the tools
// that server lists, and runs the conversation: tool calls go to the server,
// its answers go back, until the model answers in text or a bound is hit.
// Every attempt is written to a shard (internal/testutil/modelcorpus/modelrecord); the
// verdicts are computed from the shards by internal/testutil/modelcorpus/modelscore,
// which the run prints and cmd/gen_model_results publishes.
//
// The live run and the provider probe are tests behind the e2e build tag
// (run_test.go, probe_test.go). Everything else here is ordinary code with
// unit tests that need no Arcane and no provider. Nothing runs a paid
// provider unless MODELEVAL_SPEND=yes, and nothing in CI runs it at all.
//
// # The server is in-process, not the binary
//
// gitlab-mcp-server starts its released binary as a child, because its
// binary assembles more than its wiring package does (middleware, a
// post-registration visibility pass). arcane-mcp's stdio path is exactly
// config → wiring.BuildCatalog → wiring.NewServer → Run (cmd/arcane-mcp
// run()), so the harness builds the server through the same two wiring
// calls with the same options and connects over in-memory transports, as
// the e2e suite does. What a model is shown is still what that server lists
// (tools/list), never a copy assembled here.
package modeleval
