// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package sincefixture gives tests of the call-time version check (D49) an
// action newer than the history's floor. Since the history was reset for
// Arcane v3, every route of api/since.yaml sits at the floor (v3.0.0), so no
// real action would ever be refused; Apply gives podman.status and
// podman.info a later release in every catalog built afterwards, as a release
// that adds routes would. Call it from TestMain, before anything builds the
// catalog.
package sincefixture

import "github.com/jmrplens/arcane-mcp/v3/internal/tools"

// Floor is the floor of the vendored since.yaml, Newer the release Apply
// gives the fixture's actions, and Older a release before Newer.
const (
	Floor = "v3.0.0"
	Newer = "v3.0.1"
	Older = Floor
)

// Actions are the actions Apply moves to Newer.
var Actions = []string{"podman.status", "podman.info"}

// Apply makes every catalog built afterwards give Actions the release
// Newer.
func Apply() {
	releases := make(map[string]string, len(Actions))
	for _, id := range Actions {
		releases[id] = Newer
	}
	tools.SetSinceForTests(releases)
}
