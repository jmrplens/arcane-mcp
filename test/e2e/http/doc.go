// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package httpe2e drives the real arcane-mcp binary over Streamable HTTP
// (--http) the way a client does: the session lifecycle (initialize,
// Mcp-Session-Id, calls on the session, DELETE), the optional bearer token
// (ARCANE_MCP_HTTP_TOKEN) and per-client Arcane keys (X-Arcane-API-Key), the
// SDK's localhost Host check and the cross-origin protection
// (ARCANE_MCP_HTTP_TRUSTED_ORIGINS), the JSON-RPC answers to malformed
// requests and wrong methods, a session's binding to its Arcane key, the caps
// on keys, sessions, requests in flight and body size and the idle timeouts,
// isolation of concurrent sessions, endpoint mode (no ARCANE_URL: each
// client names its own Arcane, D56), /healthz and /readyz, and shutdown on
// SIGTERM (CTRL_BREAK to the server's process group on Windows,
// harness.SignalTermination) idle and with a request in flight. It runs on
// Linux in ci.yml and on Linux, macOS and Windows in cross-platform.yml. Calls that reach
// Arcane hit an in-process fake (harness.FakeArcane), so the module needs no
// estate and no credentials and can run on every push.
//
// The tests carry the httpe2e build tag (make test-e2e-http); this file is
// what a plain build sees of the package.
package httpe2e
