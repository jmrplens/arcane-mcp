// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package openapi

import (
	"strings"
	"testing"
)

// The parser picks only the body types addBody knows (pickContent), so a
// type one of the two lacks is refused rather than dropped.
func TestAddBody_UnknownType(t *testing.T) {
	bindings, err := (&schemaBuilder{}).addBody("text/plain", nil, true)
	if len(bindings) != 0 || err == nil || !strings.Contains(err.Error(), `unsupported request body type "text/plain"`) {
		t.Errorf("addBody = %v, %v, want the type refused", bindings, err)
	}
}
