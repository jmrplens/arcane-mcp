// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// TestDockerfile_HealthcheckProbesTheBinary pins the image's HEALTHCHECK:
// the binary's own --probe (distroless has no shell or curl), in exec form,
// with a timeout above the probe's own three-second bound.
func TestDockerfile_HealthcheckProbesTheBinary(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?m)^HEALTHCHECK .*$`)
	lines := re.FindAllString(string(raw), -1)
	want := `HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 CMD ["/usr/local/bin/arcane-mcp","--probe"]`
	if len(lines) != 1 || lines[0] != want {
		t.Fatalf("HEALTHCHECK lines %q, want exactly %q", lines, want)
	}
}
