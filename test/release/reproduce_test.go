// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"slices"
	"strings"
	"testing"
)

// TestReleaseWorkflow_Reproduce_GatesPublish holds the reproduce job to what
// makes its comparison mean something: it runs after build in a rehearsal
// and at a tag (no if:), read-only, from a full-history checkout, with no
// Actions cache, the release's assets downloaded outside the checkout (an
// untracked file would stamp vcs.modified=true), and publish waits for it.
func TestReleaseWorkflow_Reproduce_GatesPublish(t *testing.T) {
	var wf workflow
	load(t, ".github/workflows/release.yml", &wf)
	job, ok := wf.Jobs["reproduce"]
	if !ok {
		t.Fatal("release.yml has no reproduce job")
	}
	if !slices.Contains(job.Needs, "build") || job.If != "" || len(job.Permissions) != 1 || job.Permissions["contents"] != "read" {
		t.Errorf("reproduce needs %v if %q permissions %v: after build, always, contents: read only", job.Needs, job.If, job.Permissions)
	}
	if !slices.Contains(wf.Jobs["publish"].Needs, "reproduce") {
		t.Error("publish does not wait for reproduce")
	}
	checkout, toolchain, download, run := reproduceSteps(job.Steps)
	if !checkout || !toolchain || !download || !run {
		t.Errorf("reproduce: full-history checkout %v, go.mod toolchain without cache %v, release-dist outside the checkout %v, the comparison after the signature check at a tag %v", checkout, toolchain, download, run)
	}
}

// reproduceSteps reports which of the reproduce job's steps are there as
// they must be.
func reproduceSteps(steps []step) (checkout, toolchain, download, run bool) {
	verified := false
	for _, s := range steps {
		switch {
		case strings.HasPrefix(s.Uses, "actions/checkout@"):
			checkout = s.With["fetch-depth"] == "0" && s.With["persist-credentials"] == "false" && s.With["path"] == ""
		case strings.HasPrefix(s.Uses, "actions/setup-go@"):
			toolchain = s.With["go-version-file"] == "go.mod" && s.With["cache"] == "false"
		case strings.HasPrefix(s.Uses, "actions/download-artifact@"):
			download = s.With["name"] == "release-dist" && s.With["path"] == "${{ runner.temp }}/published"
		case strings.Contains(s.Run, "cosign verify-blob"):
			verified = download && s.If == "github.event_name == 'push'" && s.WorkingDirectory == "${{ runner.temp }}/published" &&
				strings.Contains(s.Run, "release.yml@refs/tags/${RELEASE_TAG}")
		case strings.Contains(s.Run, "cmd/reproduce_release"):
			run = verified && download && s.Run == `go run ./cmd/reproduce_release -src . -published "$RUNNER_TEMP/published" -tag "$RELEASE_TAG"`
		}
	}
	return checkout, toolchain, download, run
}
