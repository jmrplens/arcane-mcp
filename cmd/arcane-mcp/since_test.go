// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// versionedArcane answers GET /api/version (public) with version and every
// other route with 404, counting those.
type versionedArcane struct {
	srv   *httptest.Server
	other atomic.Int32
}

func newVersionedArcane(t *testing.T, version string) *versionedArcane {
	t.Helper()
	a := &versionedArcane{}
	a.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/version" {
			_, _ = fmt.Fprintf(w, `{"currentVersion":%q}`, version)
			return
		}
		a.other.Add(1)
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"title":"Not Found","status":404,"detail":"Not Found"}`)
	}))
	t.Cleanup(a.srv.Close)
	return a
}

func callAction(t *testing.T, cs *mcp.ClientSession, action string) string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "arcane_execute_action", Arguments: map[string]any{"action": action},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if !res.IsError {
		t.Fatalf("%s succeeded against a fake that answers 404", action)
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content[0] = %T", res.Content[0])
	}
	return tc.Text
}

// Over HTTP each instance's own version decides (D49): podman.status
// (since v3.0.1) is refused on the instance that runs v3.0.0 without a
// request to it, and sent to the one that runs v3.0.1, whose 404 gets no
// hint (a known release that has the route).
func TestHTTPHandler_Since_PerInstanceVersion(t *testing.T) {
	old, cur := newVersionedArcane(t, "v3.0.0"), newVersionedArcane(t, "v3.0.1")
	cfg := &config.Config{Timeout: 5 * time.Second, Instances: []config.Instance{
		{Name: "old", URL: old.srv.URL, APIKey: "k1", EnvironmentID: "0"},
		{Name: "cur", URL: cur.srv.URL, APIKey: "k2", EnvironmentID: "0"},
	}}
	srv := httpServer(t, cfg, wiring.Options{})
	cs, err := connectHTTP(t, srv.URL, http.Header{wiring.InstanceHeader: {"old"}})
	if err != nil {
		t.Fatal(err)
	}
	want := `action "podman.status" is not available: podman.status exists since Arcane v3.0.1, and instance "old" runs v3.0.0.`
	if text := callAction(t, cs, "podman.status"); !strings.Contains(text, want) || old.other.Load() != 0 {
		t.Fatalf("old: %q (requests %d)", text, old.other.Load())
	}
	callAction(t, cs, "container.list")
	if old.other.Load() != 1 {
		t.Fatalf("an action at the floor did not reach the old instance (%d)", old.other.Load())
	}
	cs, err = connectHTTP(t, srv.URL, http.Header{wiring.InstanceHeader: {"cur"}})
	if err != nil {
		t.Fatal(err)
	}
	if text := callAction(t, cs, "podman.status"); strings.Contains(text, "exists since") || cur.other.Load() != 1 {
		t.Fatalf("cur: %q (requests %d)", text, cur.other.Load())
	}
}

// On stdio, an Arcane that reports a development build gets the call, and
// its 404 carries the hint.
func TestRealMain_Stdio_Since_HintForADevelopmentBuild(t *testing.T) {
	fake := newVersionedArcane(t, "next")
	isolate(t, map[string]string{"ARCANE_URL": fake.srv.URL, "ARCANE_API_KEY": "operator-key"})
	st, ct := mcp.NewInMemoryTransports()
	done := make(chan int, 1)
	go func() { done <- realMain(context.Background(), nil, io.Discard, io.Discard, st) }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "t"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	text := callAction(t, cs, "podman.status")
	if !strings.Contains(text, "Hint: podman.status exists since Arcane v3.0.1, and this Arcane runs next, which names no release.") || fake.other.Load() != 1 {
		t.Fatalf("%q (requests %d)", text, fake.other.Load())
	}
	_ = cs.Close()
	if code := <-done; code != 0 {
		t.Fatalf("code = %d", code)
	}
}

// ArcaneVersion reads a stale version again and reports a failed read as
// unknown.
func TestVersionWatch_ArcaneVersion(t *testing.T) {
	f := newFakeVersioned(t, "v3.0.0")
	vw := newVersionWatchWith("", f.srv.URL, f.srv.Client())
	now := time.Now()
	vw.now = func() time.Time { return now }
	if v := vw.ArcaneVersion(context.Background(), 0); v.String() != "v3.0.0" || f.versionCalls.Load() != 1 {
		t.Fatalf("first read: %q (%d reads)", v, f.versionCalls.Load())
	}
	vw.ArcaneVersion(context.Background(), 0)
	if f.versionCalls.Load() != 1 {
		t.Fatal("a fresh version was read again")
	}
	f.version.Store("v3.0.1")
	now = now.Add(versionCacheFor)
	if v := vw.ArcaneVersion(context.Background(), 0); v.String() != "v3.0.1" || f.versionCalls.Load() != 2 {
		t.Fatalf("stale read: %q (%d reads)", v, f.versionCalls.Load())
	}
	f.version.Store("500")
	now = now.Add(versionCacheFor)
	if v := vw.ArcaneVersion(context.Background(), 0); v.Known() || v.String() != "" {
		t.Fatalf("failed read = %q, want unknown", v)
	}
}

// With a fake clock: an instance upgraded from v3.0.0 to v3.0.1 while the
// server runs is refused only until the cached version is 30 s old, not for
// the watch's 10-minute cache time; a call after that re-reads the version
// and goes to Arcane.
func TestVersionWatch_UpgradeWhileRunning_RefusedForSecondsOnly(t *testing.T) {
	f := newFakeVersioned(t, "v3.0.0")
	vw := newVersionWatchWith("", f.srv.URL, f.srv.Client())
	now := time.Now()
	vw.now = func() time.Time { return now }
	cat, err := wiring.BuildCatalog(wiring.Options{})
	if err != nil {
		t.Fatal(err)
	}
	spec, _ := cat.Lookup("podman.status")
	var ran atomic.Int32
	call := *spec
	call.Handler = func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
		ran.Add(1)
		return &toolutil.Result{Data: map[string]any{"detected": true}}, nil
	}
	dispatch := func() *mcp.CallToolResult {
		return toolutil.Dispatch(context.Background(), &toolutil.Deps{Version: vw}, toolutil.Policy{}, toolutil.Call{Spec: &call, Args: map[string]any{}})
	}
	if res := dispatch(); !res.IsError || ran.Load() != 0 || f.versionCalls.Load() != 1 {
		t.Fatalf("on v3.0.0: IsError=%v ran=%d reads=%d", res.IsError, ran.Load(), f.versionCalls.Load())
	}
	f.version.Store("v3.0.1")
	now = now.Add(10 * time.Second)
	if res := dispatch(); !res.IsError || f.versionCalls.Load() != 1 {
		t.Fatalf("10 s later the version was read again or the call ran: IsError=%v reads=%d", res.IsError, f.versionCalls.Load())
	}
	now = now.Add(25 * time.Second)
	if res := dispatch(); res.IsError || ran.Load() != 1 || f.versionCalls.Load() != 2 {
		t.Fatalf("35 s after the read: IsError=%v ran=%d reads=%d", res.IsError, ran.Load(), f.versionCalls.Load())
	}
}
