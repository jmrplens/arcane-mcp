// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// upgradedVersion reports before for a cached read (maxAge 0) and after
// for a fresh one, recording the maxAge of every call: an instance
// upgraded since the last read.
type upgradedVersion struct {
	before, after string
	maxAges       []time.Duration
}

func (u *upgradedVersion) ArcaneVersion(_ context.Context, maxAge time.Duration) arcane.Version {
	u.maxAges = append(u.maxAges, maxAge)
	if maxAge > 0 {
		return arcane.ParseVersion(u.after)
	}
	return arcane.ParseVersion(u.before)
}

// Before refusing, the version is read again if older than 30 s: an
// upgrade since the cached read lets the call through, a fresh read that
// is still older (or unknown) decides.
func TestDispatch_Since_RechecksBeforeRefusing(t *testing.T) {
	tests := []struct {
		name, before, after string
		wantRefused         bool
		wantAsks            []time.Duration
	}{
		{"upgraded since the cached read", "v2.16.1", "v2.17.0", false, []time.Duration{0, 30 * time.Second}},
		{"still older after the re-read", "v2.16.1", "v2.16.1", true, []time.Duration{0, 30 * time.Second}},
		{"the re-read fails: unknown passes", "v2.16.1", "", false, []time.Duration{0, 30 * time.Second}},
		{"a newer cached version is not re-read", "v2.17.1", "v2.16.1", false, []time.Duration{0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var runs atomic.Int32
			src := &upgradedVersion{before: tt.before, after: tt.after}
			res := toolutil.Dispatch(context.Background(), &toolutil.Deps{Version: src}, toolutil.Policy{},
				toolutil.Call{Spec: podmanStatusSpec(&runs, "v2.17.0", nil), Args: map[string]any{}, Confirm: true})
			if res.IsError != tt.wantRefused || (runs.Load() == 0) != tt.wantRefused {
				t.Fatalf("IsError=%v runs=%d %q", res.IsError, runs.Load(), resultText(t, res))
			}
			if tt.wantRefused && !strings.Contains(resultText(t, res), "runs "+tt.after+".") {
				t.Fatalf("the refusal does not name the fresh version: %q", resultText(t, res))
			}
			if len(src.maxAges) != len(tt.wantAsks) || src.maxAges[0] != tt.wantAsks[0] || src.maxAges[len(src.maxAges)-1] != tt.wantAsks[len(tt.wantAsks)-1] {
				t.Fatalf("asked with maxAge %v, want %v", src.maxAges, tt.wantAsks)
			}
		})
	}
}

// fixedVersion is an InstanceVersion that reports one version and counts
// how often it was asked.
type fixedVersion struct {
	v     string
	asked atomic.Int32
}

func (f *fixedVersion) ArcaneVersion(context.Context, time.Duration) arcane.Version {
	f.asked.Add(1)
	return arcane.ParseVersion(f.v)
}

// podmanStatusSpec is an action that exists since v2.17.0, destructive (so
// the order against confirmation shows), whose handler returns err.
func podmanStatusSpec(runs *atomic.Int32, since string, err error) *toolutil.ActionSpec {
	return &toolutil.ActionSpec{
		ID: "podman.status", Domain: "podman", Action: "status", Title: "Get Podman status", Description: "d",
		OperationID: "get-podman-status", Since: since, Mutating: true, Destructive: true,
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{"n": map[string]any{"type": "string"}}},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			runs.Add(1)
			if err != nil {
				return nil, err
			}
			return &toolutil.Result{Data: map[string]any{"detected": true}}, nil
		},
	}
}

func TestDispatch_Since_RefusesOnlyAKnownOlderRelease(t *testing.T) {
	tests := []struct {
		name, since, version, instance string
		wantRefused                    bool
		wantText                       string
	}{
		{
			"older release, named instance", "v2.17.0", "v2.16.1", "prod", true,
			`action "podman.status" is not available: podman.status exists since Arcane v2.17.0, and instance "prod" runs v2.16.1. Nothing was sent to Arcane. Upgrade Arcane to use it.`,
		},
		{"older release, unnamed instance", "v2.17.0", "v2.16.1", "", true, ", and this Arcane runs v2.16.1."},
		{"older patch", "v2.15.1", "v2.15.0", "", true, "exists since Arcane v2.15.1, and this Arcane runs v2.15.0."},
		{"the same release", "v2.17.0", "v2.17.0", "", false, ""},
		{"a newer release", "v2.17.0", "v2.18.2", "", false, ""},
		{"unknown version", "v2.17.0", "", "", false, ""},
		{"development build", "v2.17.0", "next", "", false, ""},
		{"prerelease of an older minor", "v2.17.0", "v2.16.0-next.1", "", false, ""},
		{"no Since (at the floor)", "", "v2.10.0", "", false, ""},
		{"unparsable Since", "soon", "v2.10.0", "", false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var runs atomic.Int32
			var logs bytes.Buffer
			src := &fixedVersion{v: tt.version}
			deps := &toolutil.Deps{Version: src, Instance: tt.instance}
			policy := toolutil.Policy{Audit: toolutil.AuditOptions{Logger: slog.New(slog.NewTextHandler(&logs, nil))}}
			res := toolutil.Dispatch(context.Background(), deps, policy, toolutil.Call{
				Spec: podmanStatusSpec(&runs, tt.since, nil), Args: map[string]any{}, Confirm: true,
			})
			text := resultText(t, res)
			if tt.wantRefused {
				if !res.IsError || !strings.Contains(text, tt.wantText) || runs.Load() != 0 {
					t.Fatalf("IsError=%v runs=%d text=%q, want a refusal containing %q", res.IsError, runs.Load(), text, tt.wantText)
				}
				if !strings.Contains(logs.String(), "outcome=refused reason=older_arcane") {
					t.Fatalf("audit: %s", logs.String())
				}
				return
			}
			if res.IsError || runs.Load() != 1 {
				t.Fatalf("IsError=%v runs=%d text=%q, want the call to run", res.IsError, runs.Load(), text)
			}
			if tt.since == "" && src.asked.Load() != 0 {
				t.Fatal("the version was read for an action at the floor")
			}
		})
	}
}

// A call to an action the instance does not have is refused before the
// user is asked to confirm it, and before its arguments are judged.
func TestDispatch_Since_RefusesBeforeConfirmationAndValidation(t *testing.T) {
	var runs, asked atomic.Int32
	var message atomic.Value
	spec := podmanStatusSpec(&runs, "v2.17.0", nil)
	client := elicitClient{protocol: protocolLegacy, handler: answering("accept", &asked, &message)}
	server := callThroughSessionWith(t, spec, &toolutil.Deps{Version: &fixedVersion{v: "v2.16.1"}}, toolutil.Policy{}, client, map[string]any{"n": 3.0}, false)
	if !server.IsError || asked.Load() != 0 || runs.Load() != 0 || !strings.Contains(resultText(t, server), "exists since Arcane v2.17.0") {
		t.Fatalf("asked=%d runs=%d %q", asked.Load(), runs.Load(), resultText(t, server))
	}
}

func TestDispatch_Since_HintOnNotFound(t *testing.T) {
	notFound := &arcane.APIError{Method: "GET", Path: "/agents/0/podman/status", Status: 404, Title: "Not Found"}
	tests := []struct {
		name, since, version string
		err                  error
		wantHint             string // "" means no hint
	}{
		{
			"unknown version, 404", "v2.17.0", "", notFound,
			"\nHint: podman.status exists since Arcane v2.17.0, and this Arcane runs an unknown version. If it is older, the route does not exist there.",
		},
		{
			"development build, 405", "v2.17.0", "next", &arcane.APIError{Status: 405},
			"this Arcane runs next, which names no release.",
		},
		{"prerelease, 404", "v2.17.0", "v2.17.0-rc.1", notFound, "this Arcane runs v2.17.0-rc.1, a prerelease."},
		{"known newer release, 404", "v2.17.0", "v2.17.1", notFound, ""},
		{"unknown version, 500", "v2.17.0", "", &arcane.APIError{Status: 500}, ""},
		{"no Since, 404", "", "", notFound, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var runs atomic.Int32
			res := toolutil.Dispatch(context.Background(), &toolutil.Deps{Version: &fixedVersion{v: tt.version}}, toolutil.Policy{},
				toolutil.Call{Spec: podmanStatusSpec(&runs, tt.since, tt.err), Args: map[string]any{}, Confirm: true})
			text := resultText(t, res)
			if !res.IsError || runs.Load() != 1 {
				t.Fatalf("IsError=%v runs=%d %q", res.IsError, runs.Load(), text)
			}
			has := strings.Contains(text, "exists since Arcane")
			if tt.wantHint == "" {
				if has {
					t.Fatalf("unexpected hint: %q", text)
				}
				return
			}
			if !strings.Contains(text, tt.wantHint) {
				t.Fatalf("text %q lacks %q", text, tt.wantHint)
			}
		})
	}
}

// Without a version source (a server built in code, the tests' fakes)
// nothing is refused and no hint is added. Nil dependencies, which
// Dispatch accepts (TestDispatch_NilDeps_OperatorCredential), are no
// version source either: the call goes on to its handler, and its 404
// gets neither the Since hint nor the major hint.
func TestDispatch_Since_NoVersionSource(t *testing.T) {
	tests := []struct {
		name string
		deps *toolutil.Deps
	}{
		{"deps without a version", &toolutil.Deps{}},
		{"nil deps", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var runs atomic.Int32
			res := toolutil.Dispatch(context.Background(), tt.deps, toolutil.Policy{},
				toolutil.Call{Spec: podmanStatusSpec(&runs, "v2.17.0", &arcane.APIError{Status: 404}), Args: map[string]any{}, Confirm: true})
			text := resultText(t, res)
			if runs.Load() != 1 || !res.IsError {
				t.Fatalf("runs=%d IsError=%v %q", runs.Load(), res.IsError, text)
			}
			for _, unwanted := range []string{"exists since", "not available", "drives Arcane"} {
				if strings.Contains(text, unwanted) {
					t.Fatalf("text %q contains %q", text, unwanted)
				}
			}
		})
	}
}

// checkMajorHint checks the hint for an instance of an older major (told to
// upgrade Arcane, in the words of want) or of a newer one (pointed at an
// arcane-mcp release for its major).
func checkMajorHint(t *testing.T, text string, older bool, want, version string) {
	t.Helper()
	wantText := want
	if !older {
		// A newer major: upgrading Arcane is no way out.
		wantText = fmt.Sprintf("runs %s. Most routes moved between the two major releases, so the route itself is likely missing there, not the resource. Use an arcane-mcp release built for Arcane %d.x.", version, toolutil.CatalogVersion.Major+1)
	}
	if !strings.Contains(text, wantText) {
		t.Fatalf("text %q lacks %q", text, wantText)
	}
	if !older && strings.Contains(text, "Upgrade that Arcane") {
		t.Fatalf("a newer major is told to upgrade Arcane: %q", text)
	}
	if older && strings.Contains(text, "release built for") {
		t.Fatalf("an older major is pointed at an arcane-mcp release for it: %q", text)
	}
}

// An instance of another major release than the catalog's answers a moved
// route with 404 or 405: the error says so (D42), whatever the action's
// Since. The hint needs a known release of another major.
func TestDispatch_MajorHint_OnAnotherMajor(t *testing.T) {
	notFound := &arcane.APIError{Method: "GET", Path: "/agents/0/podman/status", Status: 404, Title: "Not Found"}
	catalog := toolutil.CatalogVersion
	other := fmt.Sprintf("v%d.17.3", catalog.Major-1)
	want := fmt.Sprintf("\nHint: this arcane-mcp drives Arcane %d.x (its catalog is %s), and instance \"old\" runs %s. Most routes moved between the two major releases, so the route itself is likely missing there, not the resource. Upgrade that Arcane to %d.x to use this server.",
		catalog.Major, catalog.String(), other, catalog.Major)
	tests := []struct {
		name, version string
		err           error
		hint          bool
	}{
		{"older major, 404", other, notFound, true},
		{"older major, 405", other, &arcane.APIError{Status: 405}, true},
		{"newer major, 404", fmt.Sprintf("v%d.0.0", catalog.Major+1), notFound, true},
		{"older major, 500", other, &arcane.APIError{Status: 500}, false},
		{"older major, not an API error", other, errors.New("boom"), false},
		{"the catalog's major", fmt.Sprintf("v%d.9.0", catalog.Major), notFound, false},
		{"development build", "next", notFound, false},
		{"unknown version", "", notFound, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var runs atomic.Int32
			res := toolutil.Dispatch(context.Background(), &toolutil.Deps{Version: &fixedVersion{v: tt.version}, Instance: "old"}, toolutil.Policy{},
				toolutil.Call{Spec: podmanStatusSpec(&runs, "", tt.err), Args: map[string]any{}, Confirm: true})
			text := resultText(t, res)
			if !res.IsError || runs.Load() != 1 {
				t.Fatalf("IsError=%v runs=%d %q", res.IsError, runs.Load(), text)
			}
			if tt.hint {
				checkMajorHint(t, text, tt.version == other, want, tt.version)
				return
			}
			if strings.Contains(text, "drives Arcane") {
				t.Fatalf("unexpected hint: %q", text)
			}
		})
	}
	// Without a version source, nothing is added.
	var runs atomic.Int32
	res := toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{},
		toolutil.Call{Spec: podmanStatusSpec(&runs, "", notFound), Args: map[string]any{}, Confirm: true})
	if text := resultText(t, res); strings.Contains(text, "drives Arcane") {
		t.Fatalf("hint without a version source: %q", text)
	}
}

// The catalog's version is the vendored release.
func TestCatalogVersion_IsTheVendoredRelease(t *testing.T) {
	if !toolutil.CatalogVersion.Known() || toolutil.CatalogVersion.Major < 3 {
		t.Fatalf("CatalogVersion = %q", toolutil.CatalogVersion.String())
	}
}
