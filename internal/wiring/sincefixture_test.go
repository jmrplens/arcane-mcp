// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring_test

import (
	"os"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/sincefixture"
)

// TestMain gives the version-check tests an action newer than the floor
// (podman.status and podman.info appear in sincefixture.Newer).
func TestMain(m *testing.M) {
	sincefixture.Apply()
	os.Exit(m.Run())
}
