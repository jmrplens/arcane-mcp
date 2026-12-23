// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package stdioe2e drives the real arcane-mcp binary over pipes the way an
// MCP client does: the handshake, the tool list each surface publishes, a
// call that reaches Arcane, the manifest resources, stdout carrying nothing
// but JSON-RPC while logs go to stderr, configuration from the environment,
// ~/.arcane-mcp.env, the file ARCANE_MCP_ENV_FILE or --env-file names and
// flags (and none from a .env in the working directory), refusal of a bad configuration and --help, read-only and
// safe mode, destructive calls confirmed through elicitation with their
// audit records, unreadable input lines answered with a JSON-RPC error while the
// session goes on, and the process's exit on stdin EOF and on SIGTERM. Calls that reach Arcane
// hit an in-process fake (harness.FakeArcane), so the module needs no estate
// and no credentials and can run on every push.
//
// The tests carry the stdioe2e build tag (make test-e2e-stdio); this file is
// what a plain build sees of the package.
package stdioe2e
