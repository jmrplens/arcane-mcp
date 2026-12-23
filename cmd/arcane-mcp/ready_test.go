// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// fakeHealth is an Arcane that answers GET /api/health with status, counting
// the calls.
func fakeHealth(t *testing.T, status *atomic.Int32) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/health" || r.Header.Get("X-API-Key") != "" || r.Header.Get("Authorization") != "" {
			w.WriteHeader(http.StatusTeapot)
			return
		}
		calls.Add(1)
		w.WriteHeader(int(status.Load()))
		_, _ = io.WriteString(w, `{"status":"ok"}`)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func probe(t *testing.T, rd http.Handler) (code int, body string) {
	t.Helper()
	rec := httptest.NewRecorder()
	rd.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/readyz", http.NoBody))
	return rec.Code, rec.Body.String()
}

func TestReadiness_FollowsArcaneAndShutdown(t *testing.T) {
	var status atomic.Int32
	status.Store(http.StatusOK)
	arcane, calls := fakeHealth(t, &status)
	stopping := make(chan struct{})
	// The configured URL may carry the /api suffix and a slash.
	rd := newReadiness(arcane.URL+"/api/", false, stopping)
	now := time.Unix(1_700_000_000, 0)
	rd.now = func() time.Time { return now }

	if code, body := probe(t, rd); code != http.StatusOK || body != "ready\n" {
		t.Fatalf("ready: %d %q", code, body)
	}
	// Within the cache window Arcane is not asked again.
	status.Store(http.StatusInternalServerError)
	for range 5 {
		if code, _ := probe(t, rd); code != http.StatusOK {
			t.Fatalf("cached: %d", code)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("Arcane asked %d times", calls.Load())
	}
	now = now.Add(readinessCacheFor)
	if code, body := probe(t, rd); code != http.StatusServiceUnavailable || body != "not ready: arcane health check answered 500\n" {
		t.Fatalf("Arcane failing: %d %q", code, body)
	}
	close(stopping)
	status.Store(http.StatusOK)
	now = now.Add(readinessCacheFor)
	if code, body := probe(t, rd); code != http.StatusServiceUnavailable || body != "not ready: shutting down\n" {
		t.Fatalf("stopping: %d %q", code, body)
	}
}

func TestReadiness_ArcaneUnreachable_NoURLInTheAnswer(t *testing.T) {
	var logs bytes.Buffer
	setLogger(t, &logs)
	rd := newReadiness("http://user:secret@127.0.0.1:1", true, make(chan struct{}))
	code, body := probe(t, rd)
	if code != http.StatusServiceUnavailable || body != "not ready: arcane is unreachable\n" {
		t.Fatalf("%d %q", code, body)
	}
	if !strings.Contains(logs.String(), "readiness: Arcane health check failed") {
		t.Fatalf("not logged: %s", logs.String())
	}
	bad := newReadiness("http://bad host", false, make(chan struct{}))
	if code, _ = probe(t, bad); code != http.StatusServiceUnavailable {
		t.Fatalf("a URL that cannot be built: %d", code)
	}
}

func TestReadiness_ProbeGivingUp_DoesNotPoisonTheCache(t *testing.T) {
	var status atomic.Int32
	status.Store(http.StatusOK)
	arcane, _ := fakeHealth(t, &status)
	rd := newReadiness(arcane.URL, false, make(chan struct{}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := rd.check(ctx); err != nil {
		t.Fatalf("a cancelled probe's check = %v", err)
	}
}

// fakeVersioned is an Arcane that answers GET /api/health with 200 (or
// health, when set) and GET /api/version with version (a status code when
// version is a number), counting the version reads and refusing any
// request that carries a credential.
type fakeVersioned struct {
	srv          *httptest.Server
	health       atomic.Int32
	version      atomic.Value
	versionCalls atomic.Int32
	healthCalls  atomic.Int32
}

func newFakeVersioned(t *testing.T, version string) *fakeVersioned {
	t.Helper()
	f := &fakeVersioned{}
	f.health.Store(http.StatusOK)
	f.version.Store(version)
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Errorf("a credential was sent to %s", r.URL.Path)
		}
		switch r.URL.Path {
		case "/api/health":
			f.healthCalls.Add(1)
			w.WriteHeader(int(f.health.Load()))
		case "/api/version":
			f.versionCalls.Add(1)
			v, _ := f.version.Load().(string)
			if code, err := strconv.Atoi(v); err == nil {
				w.WriteHeader(code)
				return
			}
			_, _ = fmt.Fprintf(w, `{"currentVersion":%q,"updateAvailable":false}`, v)
		default:
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// otherMinor and sameMinor are versions whose major.minor differs from the
// catalog's, and one that shares it, whatever the catalog is.
func otherMinor() string {
	return fmt.Sprintf("v%d.%d.0", catalogVersion.Major, catalogVersion.Minor+1)
}

func sameMinor() string {
	return fmt.Sprintf("v%d.%d.%d", catalogVersion.Major, catalogVersion.Minor, catalogVersion.Patch+5)
}

func probeJSON(t *testing.T, h http.Handler, accept string) (code int, body map[string]any) {
	t.Helper()
	target := "/readyz"
	if accept == "" {
		target += "?format=json"
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, http.NoBody)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type %q, body %q", ct, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("%v: %q", err, rec.Body.String())
	}
	return rec.Code, body
}

func TestCatalogVersion_IsARelease(t *testing.T) {
	if !catalogVersion.Known() {
		t.Fatalf("api/ARCANE_VERSION %q is not a release version", catalogVersion.String())
	}
}

func TestReadiness_JSON_Versions(t *testing.T) {
	tests := []struct {
		name, version string
		wantMatch     any
	}{
		{name: "same minor", version: sameMinor(), wantMatch: true},
		{name: "other minor", version: otherMinor(), wantMatch: false},
		{name: "development build", version: "next", wantMatch: nil},
		{name: "version route fails", version: "500", wantMatch: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeVersioned(t, tt.version)
			rd := newReadiness(f.srv.URL, false, make(chan struct{}))
			// Whatever the version, the server is ready.
			code, body := probeJSON(t, rd, "application/json")
			if code != http.StatusOK || body["status"] != "ready" {
				t.Fatalf("%d %v", code, body)
			}
			if body["catalogVersion"] != catalogVersion.String() || body["versionMatch"] != tt.wantMatch {
				t.Fatalf("versions %v", body)
			}
			// The exact version is never shown to an unauthenticated probe.
			if _, ok := body["arcaneVersion"]; ok {
				t.Fatalf("the answer names Arcane's version: %v", body)
			}
			if _, ok := body["versionMatch"]; !ok {
				t.Fatal("versionMatch is missing, want it null when unknown")
			}
			if _, ok := body["reason"]; ok {
				t.Fatalf("a ready answer has a reason: %v", body)
			}
		})
	}
}

func TestReadiness_PlainForm_NeverReadsTheVersion(t *testing.T) {
	f := newFakeVersioned(t, otherMinor())
	rd := newReadiness(f.srv.URL, false, make(chan struct{}))
	// An Accept list (what MCP clients send) keeps the plain answer.
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/readyz", http.NoBody)
	req.Header.Set("Accept", "application/json, text/event-stream")
	rd.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "ready\n" {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
	if f.versionCalls.Load() != 0 {
		t.Fatalf("the plain form read the version %d times", f.versionCalls.Load())
	}
}

func TestReadiness_JSON_NotReady(t *testing.T) {
	f := newFakeVersioned(t, otherMinor())
	f.health.Store(http.StatusInternalServerError)
	stopping := make(chan struct{})
	rd := newReadiness(f.srv.URL, false, stopping)
	code, body := probeJSON(t, rd, "")
	if code != http.StatusServiceUnavailable || body["status"] != "not ready" || body["reason"] != "arcane health check answered 500" {
		t.Fatalf("%d %v", code, body)
	}
	if body["versionMatch"] != false {
		t.Fatalf("the version is not read while Arcane's health fails: %v", body)
	}
	// Shutting down: the cached version, no new read.
	close(stopping)
	calls := f.versionCalls.Load()
	code, body = probeJSON(t, rd, "")
	if code != http.StatusServiceUnavailable || body["reason"] != "shutting down" || body["versionMatch"] != false {
		t.Fatalf("%d %v", code, body)
	}
	if f.versionCalls.Load() != calls {
		t.Fatal("a probe while shutting down asked Arcane for its version")
	}
}

func TestVersionWatch_CachesAndLogsOncePerVersion(t *testing.T) {
	var logs syncBuffer
	setLogger(t, &logs)
	f := newFakeVersioned(t, otherMinor())
	vw := newVersionWatch("home", f.srv.URL+"/api", false)
	now := time.Unix(1_700_000_000, 0)
	vw.now = func() time.Time { return now }

	for range 3 {
		if st := vw.get(t.Context()); st.ArcaneVersion != otherMinor() || st.VersionMatch == nil || *st.VersionMatch {
			t.Fatalf("state %+v", st)
		}
	}
	if f.versionCalls.Load() != 1 {
		t.Fatalf("read %d times within the cache", f.versionCalls.Load())
	}
	// Read again once stale, the same version is not logged again.
	now = now.Add(versionCacheFor)
	vw.get(t.Context())
	if f.versionCalls.Load() != 2 {
		t.Fatalf("a stale version was not read again: %d", f.versionCalls.Load())
	}
	if n := strings.Count(logs.String(), "Arcane version differs"); n != 1 {
		t.Fatalf("warned %d times:\n%s", n, logs.String())
	}
	if !strings.Contains(logs.String(), "instance=home") || !strings.Contains(logs.String(), "catalogVersion="+catalogVersion.String()) {
		t.Fatalf("warning lacks the instance or the versions:\n%s", logs.String())
	}
	if strings.Contains(logs.String(), f.srv.URL) {
		t.Fatalf("the log names the URL:\n%s", logs.String())
	}
	// An upgrade to the catalog's minor is logged once, as a match.
	f.version.Store(sameMinor())
	now = now.Add(versionCacheFor)
	if st := vw.get(t.Context()); st.VersionMatch == nil || !*st.VersionMatch {
		t.Fatalf("state %+v", st)
	}
	if !strings.Contains(logs.String(), "Arcane version matches the catalog") {
		t.Fatalf("match not logged:\n%s", logs.String())
	}
	// A failed read forgets the version and is retried sooner.
	f.version.Store("503")
	now = now.Add(versionCacheFor)
	if st := vw.get(t.Context()); st.ArcaneVersion != "" || st.VersionMatch != nil {
		t.Fatalf("after a failed read %+v", st)
	}
	calls := f.versionCalls.Load()
	now = now.Add(versionRetryAfter - time.Second)
	vw.get(t.Context())
	if f.versionCalls.Load() != calls {
		t.Fatal("a failed read was retried before versionRetryAfter")
	}
	f.version.Store(sameMinor())
	now = now.Add(time.Second)
	if st := vw.get(t.Context()); st.ArcaneVersion != sameMinor() {
		t.Fatalf("not retried after versionRetryAfter: %+v", st)
	}
	// The same version after a failure is not logged again.
	if n := strings.Count(logs.String(), "Arcane version matches the catalog"); n != 1 {
		t.Fatalf("match logged %d times:\n%s", n, logs.String())
	}
}

func TestVersionWatch_DevelopmentBuildAndUnnamedInstance(t *testing.T) {
	var logs syncBuffer
	setLogger(t, &logs)
	f := newFakeVersioned(t, "next")
	vw := newVersionWatch("", f.srv.URL, false)
	if st := vw.get(t.Context()); st.ArcaneVersion != "next" || st.VersionMatch != nil {
		t.Fatalf("state %+v", st)
	}
	if !strings.Contains(logs.String(), "names no release") || strings.Contains(logs.String(), "instance=") {
		t.Fatalf("log:\n%s", logs.String())
	}
	// A catalog that is not a release compares with nothing.
	vw2 := newVersionWatch("", f.srv.URL, false)
	vw2.catalog = vw2.version // the zero Version: unknown
	f.version.Store(sameMinor())
	if st := vw2.get(t.Context()); st.VersionMatch != nil {
		t.Fatalf("state %+v", st)
	}
}

func TestReadVersionsInBackground(t *testing.T) {
	var logs syncBuffer
	setLogger(t, &logs)
	f := newFakeVersioned(t, otherMinor())
	vw := newVersionWatch("lab", f.srv.URL, false)
	stop := readVersionsInBackground(t.Context(), []*versionWatch{vw})
	deadline := time.Now().Add(5 * time.Second)
	for vw.cached().ArcaneVersion == "" {
		if time.Now().After(deadline) {
			t.Fatal("the background read never finished")
		}
		time.Sleep(5 * time.Millisecond)
	}
	stop()
	if !strings.Contains(logs.String(), "Arcane version differs") {
		t.Fatalf("no warning:\n%s", logs.String())
	}
	// A fresh version is not read again.
	readVersionsInBackground(t.Context(), []*versionWatch{vw})()
	if f.versionCalls.Load() != 1 {
		t.Fatalf("read %d times", f.versionCalls.Load())
	}
}

func TestReadVersionsInBackground_StopCancelsAHangingRead(t *testing.T) {
	var logs syncBuffer
	setLogger(t, &logs)
	entered := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	vw := newVersionWatch("", srv.URL, false)
	stop := readVersionsInBackground(t.Context(), []*versionWatch{vw})
	<-entered
	start := time.Now()
	stop()
	if time.Since(start) > time.Second {
		t.Fatalf("stop waited %v", time.Since(start))
	}
	vw.mu.Lock()
	recorded := !vw.readAt.IsZero()
	vw.mu.Unlock()
	if recorded || logs.String() != "" {
		t.Fatalf("a stopped read was recorded (%v) or logged: %q", recorded, logs.String())
	}
}

// setAnswer is readyzSetAnswer as a client decodes it.
type setAnswer struct {
	Status, Reason, CatalogVersion string
	Instances                      []struct {
		Name, Status  string
		ArcaneVersion *string
		VersionMatch  *bool
	}
}

// probeSet asks h for /readyz's JSON form, checking what every answer
// shares: the catalog's version and no URL.
func probeSet(t *testing.T, h http.Handler) (int, setAnswer) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/readyz?format=json", http.NoBody))
	var ans setAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &ans); err != nil {
		t.Fatalf("%v: %q", err, rec.Body.String())
	}
	if ans.CatalogVersion != catalogVersion.String() || strings.Contains(rec.Body.String(), "127.0.0.1") || len(ans.Instances) != 2 {
		t.Fatalf("body %q", rec.Body.String())
	}
	return rec.Code, ans
}

// forgetHealth empties the health checks' caches.
func forgetHealth(set *readinessSet) {
	for _, rd := range set.checks {
		rd.mu.Lock()
		rd.checked = time.Time{}
		rd.mu.Unlock()
	}
}

// newSet is a /readyz handler of home (a version of another minor) and lab
// (the catalog's minor).
func newSet(t *testing.T, stopping chan struct{}) (set *readinessSet, home, lab *fakeVersioned) {
	t.Helper()
	home, lab = newFakeVersioned(t, otherMinor()), newFakeVersioned(t, sameMinor())
	h := newReadinessSet([]config.Instance{{Name: "home", URL: home.srv.URL}, {Name: "lab", URL: lab.srv.URL}}, false, stopping)
	set, ok := h.(*readinessSet)
	if !ok || len(h.versionWatches()) != 2 {
		t.Fatalf("%T with %d watches", h, len(h.versionWatches()))
	}
	return set, home, lab
}

func TestReadinessSet_JSON_Versions(t *testing.T) {
	set, _, _ := newSet(t, make(chan struct{}))
	code, ans := probeSet(t, set)
	in0, in1 := ans.Instances[0], ans.Instances[1]
	if code != http.StatusOK || ans.Status != "ready" || in0.Name != "home" || in0.Status != "ok" || in1.Name != "lab" {
		t.Fatalf("%d %+v", code, ans)
	}
	if in0.ArcaneVersion != nil || in1.ArcaneVersion != nil {
		t.Fatalf("an instance names Arcane's version: %+v", ans.Instances)
	}
	if in0.VersionMatch == nil || *in0.VersionMatch {
		t.Fatalf("home %+v", in0)
	}
	if in1.VersionMatch == nil || !*in1.VersionMatch {
		t.Fatalf("lab %+v", in1)
	}
}

func TestReadinessSet_JSON_DegradedAndNotReady(t *testing.T) {
	stopping := make(chan struct{})
	set, home, lab := newSet(t, stopping)
	lab.health.Store(http.StatusServiceUnavailable)
	if code, ans := probeSet(t, set); code != http.StatusOK || ans.Status != "degraded" || ans.Instances[1].Status != "arcane health check answered 503" {
		t.Fatalf("%d %+v", code, ans)
	}

	home.health.Store(http.StatusServiceUnavailable)
	forgetHealth(set)
	if code, ans := probeSet(t, set); code != http.StatusServiceUnavailable || ans.Status != "not ready" || ans.Reason != "no Arcane instance answers" {
		t.Fatalf("%d %+v", code, ans)
	}

	// Shutting down: the versions already read, without asking again.
	close(stopping)
	calls := home.versionCalls.Load()
	code, ans := probeSet(t, set)
	if code != http.StatusServiceUnavailable || ans.Reason != "shutting down" || ans.Instances[0].Status != "shutting down" || ans.Instances[0].VersionMatch == nil || *ans.Instances[0].VersionMatch {
		t.Fatalf("%d %+v", code, ans)
	}
	if home.versionCalls.Load() != calls {
		t.Fatal("a probe while shutting down asked Arcane for its version")
	}
}

// answerVersion answers GET /api/version with the catalog's version (and
// fails t if the request carries a credential) and reports whether it did: the fakes whose tests compare every request they
// see leave out the version read the server makes in the background at
// startup (TestRealMain_Stdio_ReadsTheVersionBesideTheSession pins it).
func answerVersion(t *testing.T, w http.ResponseWriter, r *http.Request) bool {
	t.Helper()
	if r.Method != http.MethodGet || r.URL.Path != "/api/version" {
		return false
	}
	// D19: the public version route never gets a credential.
	if r.Header.Get("X-API-Key") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
		t.Errorf("a credential was sent to GET /api/version")
		w.WriteHeader(http.StatusBadRequest)
		return true
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"currentVersion":%q,"updateAvailable":false}`, catalogVersion.String())
	return true
}

func TestRealMain_Stdio_ReadsTheVersionBesideTheSession(t *testing.T) {
	release := make(chan struct{})
	var asked atomic.Int32
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/version" || r.Header.Get("X-API-Key") != "" {
			w.WriteHeader(http.StatusTeapot)
			return
		}
		asked.Add(1)
		// Held: the handshake must not wait for it.
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = fmt.Fprintf(w, `{"currentVersion":%q}`, otherMinor())
	}))
	t.Cleanup(fake.Close)
	isolate(t, map[string]string{"ARCANE_URL": fake.URL, "ARCANE_API_KEY": "operator-key"})
	st, ct := mcp.NewInMemoryTransports()
	var errb syncBuffer
	done := make(chan int, 1)
	go func() { done <- realMain(context.Background(), nil, io.Discard, &errb, st) }()

	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "t"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatalf("Connect while the version read is held: %v", err)
	}
	if _, err = cs.ListTools(t.Context(), nil); err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(errb.String(), "Arcane version differs") {
		if time.Now().After(deadline) {
			t.Fatalf("no warning (asked %d times):\n%s", asked.Load(), errb.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	_ = cs.Close()
	if code := <-done; code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errb.String())
	}
	if asked.Load() != 1 {
		t.Fatalf("version asked %d times", asked.Load())
	}
}

func TestHTTPHandler_ReadsEachInstancesVersionAtStartup(t *testing.T) {
	var logs syncBuffer
	setLogger(t, &logs)
	home := newFakeVersioned(t, otherMinor())
	lab := newFakeVersioned(t, sameMinor())
	cfg := &config.Config{Instances: []config.Instance{{Name: "home", URL: home.srv.URL}, {Name: "lab", URL: lab.srv.URL}}, HTTPToken: "t"}
	cat, err := wiring.BuildCatalog(wiring.Options{})
	if err != nil {
		t.Fatal(err)
	}
	_, release, err := httpHandler(cfg, cat, wiring.Options{}, make(chan struct{}))
	if err != nil {
		t.Fatal(err)
	}
	// Each read is logged once it is recorded: wait for both lines, then
	// release (a read release cancels is neither recorded nor logged).
	homeLine := "Arcane version differs"
	labLine := "Arcane version matches the catalog\" instance=lab"
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(logs.String(), homeLine) || !strings.Contains(logs.String(), labLine) {
		if time.Now().After(deadline) {
			t.Fatalf("the versions were not read and logged at startup (home %d, lab %d reads):\n%s",
				home.versionCalls.Load(), lab.versionCalls.Load(), logs.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	release()
	out := logs.String()
	if strings.Count(out, homeLine) != 1 || !strings.Contains(out, "instance=home arcaneVersion="+otherMinor()) {
		t.Fatalf("log:\n%s", out)
	}
	if home.versionCalls.Load() != 1 || lab.versionCalls.Load() != 1 {
		t.Fatalf("read home %d, lab %d times", home.versionCalls.Load(), lab.versionCalls.Load())
	}
}

// A read that its own deadline cut short is a failed read, retried after
// versionRetryAfter; one the server's stop cancelled is not recorded at all.
func TestVersionWatch_Read_DeadlineIsAFailureCancelIsNothing(t *testing.T) {
	tests := []struct {
		name         string
		ctx          func() (context.Context, context.CancelFunc)
		wantRecorded bool
	}{
		{name: "deadline passed", ctx: func() (context.Context, context.CancelFunc) {
			return context.WithDeadline(t.Context(), time.Unix(0, 0))
		}, wantRecorded: true},
		{name: "cancelled", ctx: func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			return ctx, cancel
		}, wantRecorded: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeVersioned(t, sameMinor())
			vw := newVersionWatch("", f.srv.URL, false)
			now := time.Unix(1000, 0)
			vw.now = func() time.Time { return now }
			ctx, cancel := tt.ctx()
			defer cancel()
			vw.mu.Lock()
			vw.read(ctx)
			recorded, failed := !vw.readAt.IsZero(), vw.failed
			vw.mu.Unlock()
			if recorded != tt.wantRecorded || failed != tt.wantRecorded {
				t.Fatalf("recorded %v, failed %v; want both %v", recorded, failed, tt.wantRecorded)
			}
			if st := vw.cached(); st.ArcaneVersion != "" {
				t.Fatalf("a cut-short read gave a version: %+v", st)
			}
		})
	}
}

// failingWriter is a ResponseWriter whose body writes fail, as on a client
// that went away.
type failingWriter struct{ *httptest.ResponseRecorder }

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestWriteJSON_LogsOnlyAFailedAnswer(t *testing.T) {
	tests := []struct {
		name    string
		failing bool
		wantLog bool
	}{
		{name: "written", failing: false, wantLog: false},
		{name: "client gone", failing: true, wantLog: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := debugLogger(t)
			rec := httptest.NewRecorder()
			var w http.ResponseWriter = rec
			if tt.failing {
				w = failingWriter{rec}
			}
			writeJSON(w, http.StatusTeapot, map[string]string{"status": "ready"})
			if rec.Code != http.StatusTeapot || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("code %d, headers %v", rec.Code, rec.Header())
			}
			logged := strings.Contains(logs.String(), `msg="readiness: answer not written"`)
			if logged != tt.wantLog {
				t.Fatalf("logged %v, want %v: %q", logged, tt.wantLog, logs.String())
			}
			if !tt.failing && strings.TrimSpace(rec.Body.String()) != `{"status":"ready"}` {
				t.Fatalf("body %q", rec.Body.String())
			}
		})
	}
}
