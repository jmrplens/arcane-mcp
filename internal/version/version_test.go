// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package version

import (
	"runtime/debug"
	"testing"
)

// buildInfo is build info with a module version and, when not empty, a VCS
// revision and commit time.
func buildInfo(mainVersion, revision, time string) func() (*debug.BuildInfo, bool) {
	return func() (*debug.BuildInfo, bool) {
		info := &debug.BuildInfo{}
		info.Main.Version = mainVersion
		if revision != "" {
			info.Settings = append(info.Settings, debug.BuildSetting{Key: "vcs.revision", Value: revision})
		}
		if time != "" {
			info.Settings = append(info.Settings, debug.BuildSetting{Key: "vcs.time", Value: time})
		}
		return info, true
	}
}

// TestResolve ports gitlab-mcp-server's TestResolveBuildVersion
// (cmd/server/main_test.go), with the build date this server also reports.
func TestResolve(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                            string
		version, commit, date           string
		readInfo                        func() (*debug.BuildInfo, bool)
		wantVersion, wantCommit, wantAt string
	}{
		{
			name:    "go install module@version reports the module version",
			version: "dev", commit: "none", date: "unknown",
			readInfo:    buildInfo("v3.0.0", "", ""),
			wantVersion: "3.0.0", wantCommit: "none", wantAt: "unknown",
		},
		{
			name:    "a build from a checkout reports its revision and commit time",
			version: "dev", commit: "none", date: "unknown",
			readInfo:    buildInfo("(devel)", "beef5678", "2026-12-22T10:00:00Z"),
			wantVersion: "dev", wantCommit: "beef5678", wantAt: "2026-12-22T10:00:00Z",
		},
		{
			name:    "ldflags values are never overridden",
			version: "3.0.0", commit: "abc1234", date: "2026-12-01T00:00:00Z",
			readInfo:    buildInfo("v9.9.9", "deadbeef", "2030-01-01T00:00:00Z"),
			wantVersion: "3.0.0", wantCommit: "abc1234", wantAt: "2026-12-01T00:00:00Z",
		},
		{
			name:    "an empty module version is not a version",
			version: "dev", commit: "none", date: "unknown",
			readInfo:    buildInfo("", "", ""),
			wantVersion: "dev", wantCommit: "none", wantAt: "unknown",
		},
		{
			name:    "unavailable build info changes nothing",
			version: "dev", commit: "none", date: "unknown",
			readInfo:    func() (*debug.BuildInfo, bool) { return nil, false },
			wantVersion: "dev", wantCommit: "none", wantAt: "unknown",
		},
		{
			name:    "nil build info with ok=true changes nothing",
			version: "dev", commit: "none", date: "unknown",
			readInfo:    func() (*debug.BuildInfo, bool) { return nil, true },
			wantVersion: "dev", wantCommit: "none", wantAt: "unknown",
		},
		{
			// A VCS build records several settings, and the revision is
			// rarely the first: each value is its own key's.
			name:    "the revision and time are read from among the other VCS settings",
			version: "dev", commit: "none", date: "unknown",
			readInfo: func() (*debug.BuildInfo, bool) {
				info := &debug.BuildInfo{}
				info.Settings = []debug.BuildSetting{
					{Key: "vcs", Value: "git"},
					{Key: "vcs.time", Value: "2026-09-27T01:00:00Z"},
					{Key: "vcs.revision", Value: "c0ffee42"},
					{Key: "vcs.modified", Value: "true"},
				}
				return info, true
			},
			wantVersion: "dev", wantCommit: "c0ffee42", wantAt: "2026-09-27T01:00:00Z",
		},
		{
			name:    "empty values are not a commit or a date",
			version: "dev", commit: "none", date: "unknown",
			readInfo: func() (*debug.BuildInfo, bool) {
				info := &debug.BuildInfo{}
				info.Settings = []debug.BuildSetting{{Key: "vcs.revision", Value: ""}, {Key: "vcs.time", Value: ""}}
				return info, true
			},
			wantVersion: "dev", wantCommit: "none", wantAt: "unknown",
		},
		{
			name:    "a stamped commit keeps the build info's date apart",
			version: "dev", commit: "abc1234", date: "unknown",
			readInfo:    buildInfo("(devel)", "deadbeef", "2026-12-22T10:00:00Z"),
			wantVersion: "dev", wantCommit: "abc1234", wantAt: "2026-12-22T10:00:00Z",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			v, c, d := resolve(tt.version, tt.commit, tt.date, tt.readInfo)
			if v != tt.wantVersion || c != tt.wantCommit || d != tt.wantAt {
				t.Errorf("resolve = (%q, %q, %q), want (%q, %q, %q)", v, c, d, tt.wantVersion, tt.wantCommit, tt.wantAt)
			}
		})
	}
}
