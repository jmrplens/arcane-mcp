// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// Scenarios of the server domain on Arcane v3.2.1. The four actions are
// public GETs of the manager itself (/api/health, /api/health/ready,
// /api/version, /api/app/version): no credentials, no environmentId, no
// state change, so there is no fixture and nothing to clean up. They run on
// manager a, on manager b, and with an agent as the default environment, to
// show that the default environment does not move them (the routes are not
// under /api/agents/{id}: environment.version is the per-environment read).
//
// What the estate cannot show: health's 503 DOWN while the server shuts
// down and ready's 503 not_ready on a database or Docker outage (both would
// need a manager stopped or broken), and any update answer. The estate
// starts every Arcane with ARCANE_UPDATE_CHECK_ENABLED=false, a locked
// setting, so server.version and server.app_version never call
// api.github.com: updateAvailable is false, newestVersion, releaseNotes and
// releasedAt are absent and releaseUrl is the releases/latest page, whatever
// current says. Whether the manager containers could reach the internet is
// therefore not exercised, and no scenario turns update checks on. With
// them on, newestVersion and updateAvailable would follow GitHub's latest
// release, cached for 3 hours. Unit tests in
// internal/tools/server/actions_test.go hold the 503 paths.

// srvReleasesLatest is the releaseUrl Arcane answers when it knows no newer
// release (backend/internal/version/service.go ReleaseURL).
const srvReleasesLatest = "https://github.com/getarcaneapp/arcane/releases/latest"

// srvSHA matches a full git commit SHA.
var srvSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// TestServerV3_PublicReads covers every server action on manager a.
func TestServerV3_PublicReads(t *testing.T) {
	EachSurface(t, func(t *T) {
		srvHealth(t)
		srvReady(t)
		srvVersion(t)
		srvVersionCurrent(t)
		srvAppVersion(t)
	})
}

// TestServerV3_ManagerB covers every server action on manager b, which runs
// the same image and answers the same.
func TestServerV3_ManagerB(t *testing.T) {
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		srvHealth(t)
		srvReady(t)
		srvVersion(t)
		srvVersionCurrent(t)
		srvAppVersion(t)
	})
}

// TestServerV3_AgentDefault runs the server reads with manager a's agent
// environment as the default: it shows that the public reads still succeed
// then. An agent of the same release would answer the same bodies, so it
// does not tell which process answered.
func TestServerV3_AgentDefault(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Agent}, func(t *T) {
		srvHealth(t)
		srvReady(t)
		srvVersion(t)
		srvAppVersion(t)
	})
}

// srvOnly fails unless data has exactly the fields want, besides the
// $schema link Arcane adds to every body.
func srvOnly(t *T, what string, data map[string]any, want ...string) {
	t.Helper()
	var got []string
	for k := range data {
		if k != "$schema" {
			got = append(got, k)
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("%s fields = %v, want %v: %v", what, got, want, data)
	}
}

// srvHealth checks the liveness probe: status UP and nothing else.
func srvHealth(t *T) {
	t.Helper()
	h := t.Must("server.health", nil)
	if Str(h, "status") != "UP" {
		t.Fatalf("server.health = %v, want status UP", h)
	}
	srvOnly(t, "server.health", h, "status")
}

// srvReady checks the readiness probe: the manager's database and local
// Docker daemon both answer (local Docker is enabled on both managers).
func srvReady(t *T) {
	t.Helper()
	r := t.Must("server.ready", nil)
	if Str(r, "status") != "ready" {
		t.Fatalf("server.ready = %v, want status ready", r)
	}
	checks, _ := r["checks"].(map[string]any)
	if len(checks) != 2 || checks["database"] != "ok" || checks["docker"] != "ok" {
		t.Fatalf("server.ready checks = %v, want database ok and docker ok", r["checks"])
	}
	srvOnly(t, "server.ready", r, "status", "checks")
}

// srvNoUpdate fails unless a version answer says no update is known, as it
// must with update checks off.
func srvNoUpdate(t *T, what string, v map[string]any) {
	t.Helper()
	if Str(v, "updateAvailable") != "false" {
		t.Fatalf("%s updateAvailable = %q, want false (update checks are off on the estate): %v", what, Str(v, "updateAvailable"), v)
	}
	for _, f := range []string{"newestVersion", "newestDigest", "releaseNotes", "releasedAt"} {
		if _, ok := v[f]; ok {
			t.Fatalf("%s has %s with update checks off: %v", what, f, v)
		}
	}
}

// srvVersion checks server.version without current: the running version,
// no update, the releases/latest page.
func srvVersion(t *T) {
	t.Helper()
	v := t.Must("server.version", nil)
	if Str(v, "currentVersion") != estate.ArcaneVersion {
		t.Fatalf("server.version currentVersion = %q, estate runs %s", Str(v, "currentVersion"), estate.ArcaneVersion)
	}
	srvNoUpdate(t, "server.version", v)
	if Str(v, "releaseUrl") != srvReleasesLatest {
		t.Fatalf("server.version releaseUrl = %q, want %s", Str(v, "releaseUrl"), srvReleasesLatest)
	}
	srvOnly(t, "server.version", v, "currentVersion", "updateAvailable", "releaseUrl")
}

// srvVersionCurrent checks how Arcane normalizes current
// (backend/internal/version/service.go normalizeVersion): the v added, a
// fourth number cut, a short semver kept, a word kept as given, a blank
// value read as the running version. No case reports an update: there is
// no lookup on the estate.
func srvVersionCurrent(t *T) {
	t.Helper()
	cases := []struct{ current, want string }{
		{exampleServerCurrent, "v3.0.0"},
		{"3.0.0", "v3.0.0"},
		{"v3.2.1-beta.1", "v3.2.1-beta.1"},
		{"3.0.0.1", "v3.0.0"},
		{"3.2", "v3.2"},
		{"latest", "latest"},
		{"   ", estate.ArcaneVersion},
		{"99.0.0", "v99.0.0"},
	}
	for _, c := range cases {
		v := t.Must("server.version", map[string]any{"current": c.current})
		if got := Str(v, "currentVersion"); got != c.want {
			t.Fatalf("server.version(current %q) currentVersion = %q, want %q", c.current, got, c.want)
		}
		srvNoUpdate(t, "server.version(current "+c.current+")", v)
		if Str(v, "releaseUrl") != srvReleasesLatest {
			t.Fatalf("server.version(current %q) releaseUrl = %q", c.current, Str(v, "releaseUrl"))
		}
	}
}

// exampleServerCurrent is the overlay's example of current.
const exampleServerCurrent = "v3.0.0"

// srvAppVersion checks the build details: the running release, a full and
// a short revision that agree, the Go version, an RFC 3339 build time, the
// mobile push feature, no update, and no image tag or digest (the managers
// talk to a DinD daemon over tcp, where Arcane cannot find its own
// container).
func srvAppVersion(t *T) {
	t.Helper()
	av := t.Must("server.app_version", nil)
	for _, f := range []string{"currentVersion", "displayVersion"} {
		if Str(av, f) != estate.ArcaneVersion {
			t.Fatalf("server.app_version %s = %q, estate runs %s", f, Str(av, f), estate.ArcaneVersion)
		}
	}
	if Str(av, "isSemverVersion") != "true" || Str(av, "isStableVersion") != "true" {
		t.Fatalf("server.app_version isSemverVersion %q isStableVersion %q, want both true for %s", Str(av, "isSemverVersion"), Str(av, "isStableVersion"), estate.ArcaneVersion)
	}
	rev := Str(av, "revision")
	if !srvSHA.MatchString(rev) || Str(av, "shortRevision") != rev[:min(8, len(rev))] {
		t.Fatalf("server.app_version revision %q shortRevision %q", rev, Str(av, "shortRevision"))
	}
	if !strings.HasPrefix(Str(av, "goVersion"), "go") {
		t.Fatalf("server.app_version goVersion = %q", Str(av, "goVersion"))
	}
	for _, f := range []string{"nodeVersion", "svelteKitVersion"} {
		if _, ok := av[f]; !ok {
			t.Fatalf("server.app_version has no %s: %v", f, av)
		}
	}
	if _, err := time.Parse(time.RFC3339, Str(av, "buildTime")); err != nil {
		t.Fatalf("server.app_version buildTime %q: %v", Str(av, "buildTime"), err)
	}
	feats, _ := av["enabledFeatures"].([]any)
	if !slices.Contains(feats, any("mobile-push-v1")) {
		t.Fatalf("server.app_version enabledFeatures = %v, want mobile-push-v1 among them", av["enabledFeatures"])
	}
	srvNoUpdate(t, "server.app_version", av)
	// The published image is built without optional features, and no plugin
	// signs visitors in on the estate.
	for _, f := range []string{"releaseUrl", "currentTag", "currentDigest", "buildables", "signInProvider"} {
		if _, ok := av[f]; ok {
			t.Fatalf("server.app_version has %s on the estate: %v", f, av)
		}
	}
}
