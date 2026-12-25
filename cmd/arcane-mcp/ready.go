// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/version"
)

// Readiness probe timing: one check of Arcane takes at most
// readinessTimeout, and its result is reused for readinessCacheFor, so that
// probes (which carry no token) cannot be turned into a flood on Arcane.
const (
	readinessTimeout  = 3 * time.Second
	readinessCacheFor = 5 * time.Second
)

// What /readyz says, in both forms, of a server that cannot do useful work,
// and the reasons that are not a failed check: shutdown has begun, or none
// of several instances answers.
const (
	statusNotReady   = "not ready"
	reasonStopping   = "shutting down"
	reasonNoInstance = "no Arcane instance answers"
)

// readiness answers /readyz: 200 when the server can do useful work, that is
// it is not shutting down and Arcane answers its health check
// (GET /api/health, which needs no credential); 503 otherwise. /healthz is
// the liveness probe and depends on nothing.
//
// The answer is plain text by default ("ready", "not ready: ..."), as
// probes and scripts read it; ?format=json or an Accept of application/json
// alone (see wantsJSON) gets readyzAnswer, which adds Arcane's version and
// the catalog's. The version never changes the status: an Arcane whose
// major.minor differs from the catalog's still does useful work (most
// routes do not move between minor releases), and a 503 would take the
// server out of a load balancer for a version bump; the difference is
// logged once (see versionWatch) and shown in the JSON form.
type readiness struct {
	base     string
	client   *http.Client
	stopping <-chan struct{}
	now      func() time.Time
	// version reads Arcane's version for the JSON form; the plain form
	// never asks for it.
	version *versionWatch

	mu      sync.Mutex
	checked time.Time
	err     error
}

func newReadiness(arcaneURL string, skipTLSVerify bool, stopping <-chan struct{}) *readiness {
	client := publicArcaneClient(skipTLSVerify)
	return &readiness{
		base:     arcaneURL,
		client:   client,
		stopping: stopping,
		now:      time.Now,
		version:  newVersionWatchWith("", arcaneURL, client),
	}
}

// publicArcaneClient is the client of the checks that need no credential
// (Arcane's health and version routes): it adds none, gives up after
// readinessTimeout, and does not follow a redirect to another origin, as
// for every client that talks to Arcane.
func publicArcaneClient(skipTLSVerify bool) *http.Client {
	tr, ok := http.DefaultTransport.(*http.Transport)
	if ok {
		tr = tr.Clone()
	} else {
		tr = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}
	if skipTLSVerify {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // explicit operator opt-in for self-signed Arcane servers
	}
	return &http.Client{Transport: tr, Timeout: readinessTimeout, CheckRedirect: arcane.SameOriginRedirect}
}

// ServeHTTP implements http.Handler.
func (rd *readiness) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if wantsJSON(r) {
		rd.serveJSON(w, r)
		return
	}
	if isClosed(rd.stopping) {
		writePlain(w, http.StatusServiceUnavailable, plainNotReady(reasonStopping))
		return
	}
	if err := rd.check(r.Context()); err != nil {
		writePlain(w, http.StatusServiceUnavailable, plainNotReady(err.Error()))
		return
	}
	writePlain(w, http.StatusOK, "ready\n")
}

// serveJSON is ServeHTTP's JSON form: the same status code, with the
// versions.
func (rd *readiness) serveJSON(w http.ResponseWriter, r *http.Request) {
	ans := readyzAnswer{Status: "ready", CatalogVersion: catalogVersion.String()}
	code := http.StatusOK
	if isClosed(rd.stopping) {
		ans.Status, ans.Reason, code = statusNotReady, reasonStopping, http.StatusServiceUnavailable
		ans.versionState = rd.version.cached()
		writeJSON(w, code, ans)
		return
	}
	ctx := r.Context()
	var err error
	var wg sync.WaitGroup
	wg.Go(func() { err = rd.check(ctx) })
	wg.Go(func() { ans.versionState = rd.version.get(ctx) })
	wg.Wait()
	if err != nil {
		ans.Status, ans.Reason, code = statusNotReady, err.Error(), http.StatusServiceUnavailable
	}
	writeJSON(w, code, ans)
}

// check returns the result of Arcane's health check, from the cache when it
// is recent. Its error is meant for the probe's answer: it names what failed,
// not where (no URL).
func (rd *readiness) check(ctx context.Context) error {
	rd.mu.Lock()
	defer rd.mu.Unlock()
	if !rd.checked.IsZero() && rd.now().Sub(rd.checked) < readinessCacheFor {
		return rd.err
	}
	// Detached from the probe's own request: a probe that gives up must not
	// leave the cached result an error.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), readinessTimeout)
	defer cancel()
	rd.err = rd.probe(ctx)
	rd.checked = rd.now()
	return rd.err
}

func (rd *readiness) probe(ctx context.Context) error {
	req, err := arcane.PublicRequest(ctx, rd.base, "/health", "arcane-mcp/"+version.Version)
	if err != nil {
		return fmt.Errorf("arcane health check: %w", err)
	}
	resp, err := rd.client.Do(req)
	if err != nil {
		// The client's error names the URL (without its userinfo): the
		// operator's log gets it, an unauthenticated probe does not.
		slog.Warn("readiness: Arcane health check failed", "error", err)
		if errors.Is(err, arcane.ErrRedirectRefused) {
			return errors.New("arcane health check redirected to another host")
		}
		return errors.New("arcane is unreachable")
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		slog.Warn("readiness: Arcane health check failed", "status", resp.StatusCode)
		return fmt.Errorf("arcane health check answered %d", resp.StatusCode)
	}
	return nil
}

// readinessSet answers /readyz for several instances: every instance's
// health check (each cached as readiness caches one) is run at once.
//
//   - Every instance up: 200 "ready", then one "name: ok" line each.
//   - Some down: 200 "degraded", then each instance's line ("name: arcane
//     is unreachable"...). The server still does useful work for the
//     clients of the instances that answer, and a 503 would take it out of
//     a load balancer for all of them because of one; the partial outage is
//     in the body and in the log (each failed check is logged).
//   - None up, or shutting down: 503 "not ready: ...".
//
// The lines name instances, never their URLs, as the single check names
// what failed and not where.
type readinessSet struct {
	names    []string
	checks   []*readiness
	stopping <-chan struct{}
}

// newReadinessSet returns the /readyz handler of instances: the single
// check, unchanged, for one; a readinessSet for several.
func newReadinessSet(instances []config.Instance, skipTLSVerify bool, stopping <-chan struct{}) readyzHandler {
	if len(instances) == 1 {
		rd := newReadiness(instances[0].URL, skipTLSVerify, stopping)
		rd.version.name = instances[0].Name
		return rd
	}
	set := &readinessSet{stopping: stopping}
	for _, in := range instances {
		rd := newReadiness(in.URL, skipTLSVerify, stopping)
		rd.version.name = in.Name
		set.names = append(set.names, in.Name)
		set.checks = append(set.checks, rd)
	}
	return set
}

// readyzHandler is /readyz's handler, with the version watches of the
// instances it checks (see readVersionsInBackground).
type readyzHandler interface {
	http.Handler
	versionWatches() []*versionWatch
}

func (rd *readiness) versionWatches() []*versionWatch { return []*versionWatch{rd.version} }

func (rs *readinessSet) versionWatches() []*versionWatch {
	out := make([]*versionWatch, 0, len(rs.checks))
	for _, rd := range rs.checks {
		out = append(out, rd.version)
	}
	return out
}

// ServeHTTP implements http.Handler.
func (rs *readinessSet) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if wantsJSON(r) {
		rs.serveJSON(w, r)
		return
	}
	if isClosed(rs.stopping) {
		writePlain(w, http.StatusServiceUnavailable, plainNotReady(reasonStopping))
		return
	}
	ctx := r.Context()
	errs := make([]error, len(rs.checks))
	var wg sync.WaitGroup
	for i, rd := range rs.checks {
		wg.Go(func() { errs[i] = rd.check(ctx) })
	}
	wg.Wait()
	var lines strings.Builder
	up := 0
	for i, err := range errs {
		state := "ok"
		if err != nil {
			state = err.Error()
		} else {
			up++
		}
		fmt.Fprintf(&lines, "%s: %s\n", rs.names[i], state)
	}
	switch {
	case up == len(errs):
		writePlain(w, http.StatusOK, "ready\n"+lines.String())
	case up > 0:
		writePlain(w, http.StatusOK, "degraded\n"+lines.String())
	default:
		writePlain(w, http.StatusServiceUnavailable, plainNotReady(reasonNoInstance)+lines.String())
	}
}

// serveJSON is ServeHTTP's JSON form: the same status code, with one entry
// per instance (named, never by URL) that carries its version.
func (rs *readinessSet) serveJSON(w http.ResponseWriter, r *http.Request) {
	ans := readyzSetAnswer{CatalogVersion: catalogVersion.String(), Instances: make([]readyzInstance, len(rs.checks))}
	if isClosed(rs.stopping) {
		for i, rd := range rs.checks {
			ans.Instances[i] = readyzInstance{Name: rs.names[i], Status: reasonStopping, versionState: rd.version.cached()}
		}
		ans.Status, ans.Reason = statusNotReady, reasonStopping
		writeJSON(w, http.StatusServiceUnavailable, ans)
		return
	}
	ctx := r.Context()
	var wg sync.WaitGroup
	up := 0
	var mu sync.Mutex
	for i, rd := range rs.checks {
		ans.Instances[i].Name = rs.names[i]
		wg.Go(func() {
			state := "ok"
			if err := rd.check(ctx); err != nil {
				state = err.Error()
			} else {
				mu.Lock()
				up++
				mu.Unlock()
			}
			ans.Instances[i].Status = state
		})
		wg.Go(func() { ans.Instances[i].versionState = rd.version.get(ctx) })
	}
	wg.Wait()
	code := http.StatusOK
	switch {
	case up == len(rs.checks):
		ans.Status = "ready"
	case up > 0:
		ans.Status = "degraded"
	default:
		ans.Status, ans.Reason, code = statusNotReady, reasonNoInstance, http.StatusServiceUnavailable
	}
	writeJSON(w, code, ans)
}

// readyzAnswer is the JSON form of /readyz for one instance.
type readyzAnswer struct {
	// Status is "ready" or "not ready", as the plain form's first word(s).
	Status string `json:"status"`
	// Reason is what the plain form says after "not ready: ".
	Reason string `json:"reason,omitempty"`
	versionState
	// CatalogVersion is the Arcane release the catalog was generated from
	// (api/ARCANE_VERSION).
	CatalogVersion string `json:"catalogVersion"`
}

// readyzSetAnswer is the JSON form of /readyz for several instances.
type readyzSetAnswer struct {
	// Status is "ready", "degraded" or "not ready".
	Status         string           `json:"status"`
	Reason         string           `json:"reason,omitempty"`
	CatalogVersion string           `json:"catalogVersion"`
	Instances      []readyzInstance `json:"instances"`
}

// readyzInstance is one instance of readyzSetAnswer.
type readyzInstance struct {
	Name string `json:"name"`
	// Status is "ok", or what failed (as in the plain form's line).
	Status string `json:"status"`
	versionState
}

// plainNotReady is the plain form's first line when the answer is 503.
func plainNotReady(reason string) string { return statusNotReady + ": " + reason + "\n" }

// writePlain answers text as plain text with code, never cached.
func writePlain(w http.ResponseWriter, code int, text string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, text)
}

// writeJSON answers v as JSON with code, never cached.
func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Debug("readiness: answer not written", "error", err)
	}
}

// isClosed reports whether ch is closed.
func isClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// Version watch timing: a version that was read is kept for
// versionCacheFor (an Arcane upgrade is noticed within that long), a read
// that failed is retried after versionRetryAfter at the earliest.
const (
	versionCacheFor   = 10 * time.Minute
	versionRetryAfter = 30 * time.Second
)

// catalogVersion is the Arcane release the catalog was generated from.
var catalogVersion = toolutil.CatalogVersion

// versionWatch reads one Arcane instance's version (GET /api/version, the
// public route of server.version, sent without a credential as D19 wants)
// and compares its major.minor with the catalog's. It is read in the
// background at startup (readVersionsInBackground) and again, when its
// cache is stale, by /readyz's JSON form. A failure to read it leaves the
// version unknown: it never stops the server, a tool call or a probe.
//
// Each version is logged once per instance: a warning when its major.minor
// differs from the catalog's (a route that moved between the two answers
// 404 or 422, which would otherwise look like a bug of this server), an
// info line when it matches or names no release (a development build).
type versionWatch struct {
	name string
	base string
	// quiet logs what the watch learns at debug level: a client-named
	// Arcane of endpoint mode, whose version is not the operator's concern.
	quiet   bool
	client  *http.Client
	catalog arcane.Version
	now     func() time.Time

	mu      sync.Mutex
	readAt  time.Time
	failed  bool
	version arcane.Version
	logged  string
	hasLog  bool
}

// versionState is the version part of /readyz's JSON form.
type versionState struct {
	// ArcaneVersion is the version the instance reported, "" while it is
	// unknown (not read yet, or the read failed). It is never in the JSON:
	// /readyz asks for no credential, and the exact version would let
	// anyone who reaches the server fingerprint the Arcane behind it. The
	// log lines carry it.
	ArcaneVersion string `json:"-"`
	// VersionMatch is whether its major.minor is the catalog's; null when
	// either is not a release (unknown, or a development build).
	VersionMatch *bool `json:"versionMatch"`
}

// newVersionWatch is the watch of the instance name at arcaneURL.
func newVersionWatch(name, arcaneURL string, skipTLSVerify bool) *versionWatch {
	return newVersionWatchWith(name, arcaneURL, publicArcaneClient(skipTLSVerify))
}

func newVersionWatchWith(name, base string, client *http.Client) *versionWatch {
	return &versionWatch{name: name, base: base, client: client, catalog: catalogVersion, now: time.Now}
}

// get returns the instance's version, read again first when the cached one
// is stale. The read is detached from ctx's cancellation (a probe that
// gives up must not leave the cache empty) but bounded by readinessTimeout.
func (vw *versionWatch) get(ctx context.Context) versionState {
	vw.mu.Lock()
	defer vw.mu.Unlock()
	if vw.stale() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), readinessTimeout)
		defer cancel()
		vw.read(rctx)
	}
	return vw.state()
}

// ArcaneVersion implements toolutil.InstanceVersion for the call-time check
// of D49: the version as last read, read again first when stale or older
// than maxAge (0: the cache time alone), for at most readinessTimeout and
// detached from ctx's cancellation as get is; the zero Version while it is
// unknown. The lock is held across the read, as get holds it: while a
// stale version is read, the instance's other since-calls and its JSON
// /readyz wait for that one read (a few seconds at most) instead of each
// sending its own.
func (vw *versionWatch) ArcaneVersion(ctx context.Context, maxAge time.Duration) arcane.Version {
	vw.mu.Lock()
	defer vw.mu.Unlock()
	if vw.stale() || (maxAge > 0 && vw.now().Sub(vw.readAt) >= maxAge) {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), readinessTimeout)
		defer cancel()
		vw.read(rctx)
	}
	if vw.failed || vw.readAt.IsZero() {
		return arcane.Version{}
	}
	return vw.version
}

// cached returns the version as last read, without asking Arcane.
func (vw *versionWatch) cached() versionState {
	vw.mu.Lock()
	defer vw.mu.Unlock()
	return vw.state()
}

// stale reports whether the version must be read again. Called with mu
// held.
func (vw *versionWatch) stale() bool {
	if vw.readAt.IsZero() {
		return true
	}
	ttl := versionCacheFor
	if vw.failed {
		ttl = versionRetryAfter
	}
	return vw.now().Sub(vw.readAt) >= ttl
}

// read asks Arcane for its version and logs what it learns. A read that ctx
// cut short (the server stopping) is not recorded and not logged. Called
// with mu held.
func (vw *versionWatch) read(ctx context.Context) {
	v, err := arcane.ReadVersion(ctx, vw.client, vw.base, "arcane-mcp/"+version.Version)
	if ctx.Err() != nil && !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return
	}
	vw.readAt = vw.now()
	if err != nil {
		// The client's error may name the URL: debug level only, since an
		// unknown version is a normal state, not a fault.
		vw.failed = true
		slog.Debug("could not read Arcane's version, so it stays unknown", vw.attrs("error", err)...)
		return
	}
	vw.failed = false
	vw.version = v
	vw.logOnce()
}

// logOnce logs the version just read, unless this one was already logged.
// Called with mu held.
func (vw *versionWatch) logOnce() {
	got := vw.version.String()
	if vw.hasLog && vw.logged == got {
		return
	}
	vw.logged, vw.hasLog = got, true
	attrs := vw.attrs("arcaneVersion", got, "catalogVersion", vw.catalog.String())
	if vw.quiet {
		slog.Debug("a client's Arcane reports its version", attrs...)
		return
	}
	switch {
	case !vw.version.Known() || !vw.catalog.Known():
		slog.Info("Arcane reports a version that names no release (a development build?): it cannot be compared with the catalog's", attrs...)
	case vw.version.SameMinor(vw.catalog):
		slog.Info("Arcane version matches the catalog", attrs...)
	default:
		slog.Warn("Arcane version differs from the catalog's major.minor: actions whose routes changed between the two may fail with 404 or 422. Use an arcane-mcp release built for this Arcane version", attrs...)
	}
}

// attrs is kv, preceded by the instance's name when it has one.
func (vw *versionWatch) attrs(kv ...any) []any {
	if vw.name == "" {
		return kv
	}
	return append([]any{"instance", vw.name}, kv...)
}

// state is the version as last read. Called with mu held.
func (vw *versionWatch) state() versionState {
	if vw.failed {
		return versionState{}
	}
	st := versionState{ArcaneVersion: vw.version.String()}
	if vw.version.Known() && vw.catalog.Known() {
		match := vw.version.SameMinor(vw.catalog)
		st.VersionMatch = &match
	}
	return st
}

// readVersionsInBackground reads each watch's version once, at once and
// without waiting for it, so that a version that differs from the catalog's
// is logged at startup without delaying it (the MCP handshake on stdio, the
// listener over HTTP). The returned function stops the reads still running
// and waits for them; a read it stops (or that ctx's end stops) is not
// logged.
func readVersionsInBackground(ctx context.Context, watches []*versionWatch) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	for _, vw := range watches {
		wg.Go(func() {
			vw.mu.Lock()
			defer vw.mu.Unlock()
			if !vw.stale() {
				return
			}
			rctx, rcancel := context.WithTimeout(ctx, readinessTimeout)
			defer rcancel()
			vw.read(rctx)
		})
	}
	return func() {
		cancel()
		wg.Wait()
	}
}
