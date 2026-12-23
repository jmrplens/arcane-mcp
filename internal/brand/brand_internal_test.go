// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package brand

import (
	"strings"
	"testing"
)

// TestDataIcon_MissingFilePanics: a file the generator did not write is a
// build mistake, reported at startup rather than as a broken icon.
func TestDataIcon_MissingFilePanics(t *testing.T) {
	defer func() {
		r := recover()
		if s, ok := r.(string); !ok || !strings.HasPrefix(s, "brand: ") {
			t.Fatalf("recovered %v, want a brand: panic", r)
		}
	}()
	dataIcon("icons/missing.png", "image/png", "32x32")
}
