// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package inventory_test

// Cases for conditions gobco reported as evaluated only one way
// (make coverage-conditions PKG=./internal/inventory).

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
)

func TestLoadFrom_MappingWithoutDomain_ReturnsError(t *testing.T) {
	actions := "list-containers: {domain: '', action: list}\ndelete-container: {domain: container, action: delete}\nlist-images: {domain: image, action: list}\n"
	_, err := inventory.LoadFrom(miniSpecParsed(t), []byte(actions), []byte(okExtra), []byte(okAllow))
	if err == nil || !strings.Contains(err.Error(), `actions.yaml: "list-containers" needs domain and action`) {
		t.Fatalf("err = %v", err)
	}
}
