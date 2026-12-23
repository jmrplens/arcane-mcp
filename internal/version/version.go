// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package version carries build metadata injected with -ldflags.
package version

import (
	"runtime/debug"
	"strings"
)

// Set at build time: -ldflags "-X github.com/jmrplens/arcane-mcp/v3/internal/version.Version=v1.2.3".
//
// When they are not stamped (a plain go build, or go install
// github.com/jmrplens/arcane-mcp/v3/cmd/arcane-mcp@vX.Y.Z), init fills in
// what the build info Go embeds in every binary records (resolve), so a
// source install does not call itself "dev".
var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
)

func init() {
	Version, Commit, Date = resolve(Version, Commit, Date, debug.ReadBuildInfo)
}

// resolve fills in an unstamped version, commit and date from the module
// build info: go install module@version records the module version, and a
// build from a git checkout records the revision and its commit time.
// Values passed with -ldflags always win: release binaries are stamped from
// the VERSION file, the source of truth. The version is reported without a
// leading "v", as the stamped one is. readBuildInfo is a parameter so tests
// can give build info that is missing or carries no usable values.
func resolve(version, commit, date string, readBuildInfo func() (*debug.BuildInfo, bool)) (resolvedVersion, resolvedCommit, resolvedDate string) {
	resolvedVersion, resolvedCommit, resolvedDate = version, commit, date
	info, ok := readBuildInfo()
	if !ok || info == nil {
		return resolvedVersion, resolvedCommit, resolvedDate
	}
	// "(devel)" is what the toolchain records for a build from a working
	// tree rather than a module version: no more informative than "dev".
	if resolvedVersion == "dev" && info.Main.Version != "" && info.Main.Version != "(devel)" {
		resolvedVersion = strings.TrimPrefix(info.Main.Version, "v")
	}
	for _, s := range info.Settings {
		switch {
		case s.Value == "":
		case s.Key == "vcs.revision" && resolvedCommit == "none":
			resolvedCommit = s.Value
		case s.Key == "vcs.time" && resolvedDate == "unknown":
			resolvedDate = s.Value
		}
	}
	return resolvedVersion, resolvedCommit, resolvedDate
}
