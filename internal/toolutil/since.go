// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// CatalogVersion is the Arcane release the catalog was generated from
// (api/ARCANE_VERSION).
var CatalogVersion = arcane.ParseVersion(api.ArcaneVersion)

// InstanceVersion gives dispatch the version of the Arcane instance a
// server acts on (D42's version read; D49).
type InstanceVersion interface {
	// ArcaneVersion returns the version the instance reported; the zero
	// Version while it is unknown (not read, the read failed). It is read
	// again first when the one held is older than maxAge, or, with maxAge
	// 0, than the source's own cache time (10 minutes for D42's watch; a
	// failed read is retried after 30 s). The re-read takes a few seconds
	// at most.
	ArcaneVersion(ctx context.Context, maxAge time.Duration) arcane.Version
}

// sinceRecheckAfter bounds how old a version may be when it refuses a
// call: an older one is read again first, and the call is refused only if
// the fresh read still names an older release. So an Arcane upgraded while
// the server runs is refused for at most this long (plus the read), not
// for the watch's whole cache time; a restart clears it at once.
const sinceRecheckAfter = 30 * time.Second

// sinceRefusal is the refusal of a call to an action newer than the
// instance (ActionSpec.Since), or "" when the call may go to Arcane: the
// action has no Since, the server has no version source, or the version is
// unknown, a development build or a prerelease (which may already serve
// the route). An unknown version is never a refusal.
func sinceRefusal(ctx context.Context, deps *Deps, spec *ActionSpec) string {
	since, have, ok := sinceVersions(ctx, deps, spec, 0)
	older := func(v arcane.Version) bool {
		return v.Known() && v.Pre == "" && !v.AtLeast(since.Major, since.Minor, since.Patch)
	}
	if !ok || !older(have) {
		return ""
	}
	// About to refuse: make sure the version is recent (an upgrade since
	// the last read must not be refused for the cache's whole lifetime).
	if have = deps.Version.ArcaneVersion(ctx, sinceRecheckAfter); !older(have) {
		return ""
	}
	return fmt.Sprintf("action %q is not available: %s Nothing was sent to Arcane. Upgrade Arcane to use it.",
		spec.ID, sinceSentence(deps, spec, have.String()))
}

// sinceHint is the line added to the error of a call that Arcane answered
// 404 or 405 when the action is newer than the floor and the instance's
// version is not a known release: the route may be missing because the
// instance is older. "" otherwise (a known release at least Since answers
// 404 for a missing resource, and an older one was refused before).
func sinceHint(ctx context.Context, deps *Deps, spec *ActionSpec, err error) string {
	var ae *arcane.APIError
	if !errors.As(err, &ae) || (ae.Status != http.StatusNotFound && ae.Status != http.StatusMethodNotAllowed) {
		return ""
	}
	_, have, ok := sinceVersions(ctx, deps, spec, 0)
	if !ok || (have.Known() && have.Pre == "") {
		return ""
	}
	runs := "an unknown version"
	if have.String() != "" {
		runs = have.String() + ", which names no release"
		if have.Known() {
			runs = have.String() + ", a prerelease"
		}
	}
	return "\nHint: " + sinceSentence(deps, spec, runs) + " If it is older, the route does not exist there."
}

// sinceVersions returns the action's Since and the instance's version (no
// older than maxAge, see InstanceVersion); ok
// is false when there is nothing to compare (no Since, no version source).
func sinceVersions(ctx context.Context, deps *Deps, spec *ActionSpec, maxAge time.Duration) (since, have arcane.Version, ok bool) {
	if spec.Since == "" || deps == nil || deps.Version == nil {
		return arcane.Version{}, arcane.Version{}, false
	}
	since = arcane.ParseVersion(spec.Since)
	if !since.Known() {
		return arcane.Version{}, arcane.Version{}, false
	}
	return since, deps.Version.ArcaneVersion(ctx, maxAge), true
}

// sinceSentence says when the action appeared and what the instance runs:
// "podman.status exists since Arcane v2.17.0, and instance "prod" runs v2.16.1."
func sinceSentence(deps *Deps, spec *ActionSpec, runs string) string {
	who := "this Arcane"
	if deps.Instance != "" {
		who = fmt.Sprintf("instance %q", deps.Instance)
	}
	return fmt.Sprintf("%s exists since Arcane %s, and %s runs %s.", spec.ID, spec.Since, who, runs)
}

// majorHint is the line added to the error of a call that Arcane answered
// 404 or 405 when the instance is known to run another major release than
// the catalog's (D42): most routes moved between Arcane 2 and 3 (every
// environment route went from /environments/{id} to /agents/{id}), so the
// route is likely missing there rather than the resource. "" otherwise:
// another status, no version source, or a version that names no release.
func majorHint(ctx context.Context, deps *Deps, err error) string {
	var ae *arcane.APIError
	if !errors.As(err, &ae) || (ae.Status != http.StatusNotFound && ae.Status != http.StatusMethodNotAllowed) {
		return ""
	}
	// CatalogVersion is always a release (api/ARCANE_VERSION, which a test
	// holds), so only the instance's version is checked.
	if deps == nil || deps.Version == nil {
		return ""
	}
	have := deps.Version.ArcaneVersion(ctx, 0)
	if !have.Known() || have.Major == CatalogVersion.Major {
		return ""
	}
	who := "this Arcane"
	if deps.Instance != "" {
		who = fmt.Sprintf("instance %q", deps.Instance)
	}
	// arcane-mcp follows Arcane's major: no release drives an older major
	// (none was or will be published for Arcane 2), so an older instance
	// must be upgraded, while a newer one needs a later arcane-mcp.
	next := fmt.Sprintf("Use an arcane-mcp release built for Arcane %d.x.", have.Major)
	if have.Major < CatalogVersion.Major {
		next = fmt.Sprintf("Upgrade that Arcane to %d.x to use this server.", CatalogVersion.Major)
	}
	return fmt.Sprintf("\nHint: this arcane-mcp drives Arcane %d.x (its catalog is %s), and %s runs %s. Most routes moved between the two major releases, so the route itself is likely missing there, not the resource. %s",
		CatalogVersion.Major, CatalogVersion.String(), who, have.String(), next)
}
