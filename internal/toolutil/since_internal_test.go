// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// Without dependencies (no version source at all) a 404 gets no major
// hint; the guard keeps it from a nil dereference. Dispatch with nil deps
// reaches it too (TestDispatch_Since_NoVersionSource).
func TestMajorHint_NoDeps(t *testing.T) {
	if h := majorHint(context.Background(), nil, &arcane.APIError{Status: 404}); h != "" {
		t.Fatalf("hint = %q", h)
	}
}
