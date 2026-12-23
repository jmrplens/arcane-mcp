// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package api embeds the Arcane API contract this server is built against.
//
// arcane.openapi.json is the document Arcane serves at /api/openapi.json,
// vendored and normalised (servers rewritten to "/api"). Arcane's REST
// surface is declared with Huma, so this document is generated from the same
// Go declarations that route requests: it is the authoritative list of
// operations and of the JSON Schemas Arcane validates against.
//
// The document is Arcane's work, under the BSD-3-Clause license in
// LICENSE.arcane (a copy of Arcane's LICENSE), and this repository's MIT
// license does not cover it. THIRD_PARTY_NOTICES carries that license with
// every binary that embeds the document.
//
// actions.yaml maps every operation to a canonical catalog ID, and
// extra-routes.yaml declares the routes Arcane registers outside Huma
// (WebSockets, pprof, the public webhook trigger, the federated token
// exchange), which the OpenAPI document cannot describe.
package api

import _ "embed"

// OpenAPI is the vendored Arcane OpenAPI document.
//
//go:embed arcane.openapi.json
var OpenAPI []byte

// Actions is the operation → catalog ID mapping.
//
//go:embed actions.yaml
var Actions []byte

// ExtraRoutes declares the non-Huma routes.
//
//go:embed extra-routes.yaml
var ExtraRoutes []byte

// CoverageAllowlist lists the routes deliberately not exposed, with reasons.
//
//go:embed coverage-allowlist.yaml
var CoverageAllowlist []byte

// Since records the first Arcane release of every route (D49).
//
//go:embed since.yaml
var Since []byte

// Permissions is the access every catalog action needs in Arcane and
// Arcane's permission vocabulary, generated from Arcane's source (D59).
//
//go:embed permissions.yaml
var Permissions []byte

// PermissionNotes holds the reviewed notes on what Arcane's handlers check
// beyond the access their routes declare.
//
//go:embed permission-notes.yaml
var PermissionNotes []byte

// ArcaneVersion is the Arcane release the vendored document was taken from.
//
//go:embed ARCANE_VERSION
var ArcaneVersion string
