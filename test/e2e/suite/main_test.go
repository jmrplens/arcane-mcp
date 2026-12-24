// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// Package suite is the live end-to-end suite: every scenario calls arcane-mcp
// tools against the Docker-in-Docker Arcane estate (make e2e-up), and runs
// once per tool surface as the subtests /dynamic, /meta and /individual.
//
// Every action a scenario calls is recorded in a ledger
// (test/e2e/.ledger.json, format in cmd/audit_e2e_coverage/ledger): per
// action, surface and test, with what the scenario expected of the call,
// plus every scenario's final status and the run's provenance.
// cmd/audit_e2e_gaps compares it with the catalog, so an action no live test
// exercises is visible, and cmd/audit_e2e_coverage folds it into the
// committed coverage record (test/e2e/coverage-record.json).
//
// E2E_TRANSPORT chooses how scenarios reach the server: stdio (default)
// starts the real binary per scenario and surface over pipes; http starts it
// with --http, one process per configuration (at most harness.MaxIdleHTTP
// of them kept with no session), and opens a Streamable HTTP session per
// scenario and surface (harness.Launcher); inproc, a debugging
// switch, builds the server in the test process and skips the binary. The
// ledger records which one ran, and the host whose Docker ran the estate.
package suite

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	e2eledger "github.com/jmrplens/arcane-mcp/v3/cmd/audit_e2e_coverage/ledger"
	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

var (
	estate  *harness.Estate
	catalog *actioncatalog.Catalog
	runID   string
	ledger  = &actionLedger{l: e2eledger.New()}
	// hostPorts hands out every host port a scenario names itself on the
	// estate's Docker daemons (harness/hostports.go).
	hostPorts = harness.NewHostPorts()
	// launcher starts the real binary when E2E_TRANSPORT is stdio or http;
	// nil in process.
	launcher *harness.Launcher
	// outputs holds results to their output schemas
	// (harness/outputcheck.go): it validates them when E2E_VALIDATE_OUTPUT
	// is on, and watches for the server's conform note otherwise. A misfit
	// fails the run.
	outputs *harness.OutputRecorder
	// transport is E2E_TRANSPORT as the run uses it.
	transport string
	// host is the machine whose Docker runs the estate (docker info); nil
	// when the daemon did not answer.
	host *e2eledger.Host
)

func TestMain(m *testing.M) {
	// m.Run parses go test's flags only when it starts, and the run's
	// provenance (-run, -skip) and the ledger watchdog (-timeout) read them
	// before that: unparsed, every filtered run was recorded as a full one.
	if !flag.Parsed() {
		flag.Parse()
	}
	path := harness.DefaultEstatePath(filepath.Join("..", ""))
	e, err := harness.LoadEstate(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "e2e: no estate (%v); run `make e2e-up` first\n", err)
		os.Exit(1)
	}
	estate = e
	catalog, err = tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e: build catalog:", err)
		os.Exit(1)
	}
	transport, err = harness.TransportFromEnv()
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		os.Exit(1)
	}
	if transport != harness.TransportInProc {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		launcher, err = harness.NewLauncher(ctx, transport)
		cancel()
		if err != nil {
			fmt.Fprintln(os.Stderr, "e2e:", err)
			os.Exit(1)
		}
		fmt.Fprintf(os.Stderr, "e2e: scenarios run through the arcane-mcp binary over %s\n", transport)
	}
	hostCtx, hostCancel := context.WithTimeout(context.Background(), 30*time.Second)
	host, err = harness.DockerHost(hostCtx)
	hostCancel()
	if err != nil {
		// The record then says nothing about the host, and -check-record
		// flags it; host-dependent declarations do not apply.
		fmt.Fprintln(os.Stderr, "e2e: host unknown:", err)
	} else {
		fmt.Fprintf(os.Stderr, "e2e: estate host: %s, Docker %s, cgroup v%s\n", host.OS, host.Docker, host.CgroupVersion)
	}
	if outputs, err = harness.OutputRecorderFromEnv(); err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		os.Exit(1)
	}
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	runID = hex.EncodeToString(b)
	started := time.Now().UTC()
	// The revision is read before the run: what the scenarios ran is the
	// tree as it was when they started, whatever is committed meanwhile.
	prov := runProvenance(started)
	saver := &ledgerSaver{s: e2eledger.Saver{Path: ledgerPath()}}
	stopWatch := saver.watch(prov)
	code := m.Run()
	stopWatch()
	if outputs.Failed() {
		// A misfit fails the run: Arcane sent what an output schema
		// does not describe, which the server had to conform.
		outputs.Summary(os.Stderr)
		code = max(code, 1)
	}
	if missing := outputs.Unchecked(ledger.succeeded()); len(missing) > 0 {
		// The floor: every action the run saw succeed had a result held to
		// its output schema, or the check is weaker than it claims.
		fmt.Fprintf(os.Stderr, "e2e: output schemas: %d action(s) succeeded but no result of theirs was checked: %s\n", len(missing), strings.Join(missing, ", "))
		code = max(code, 1)
	}
	if launcher != nil {
		// Every pooled HTTP server must leave cleanly on SIGTERM.
		if stopErr := launcher.Close(); stopErr != nil {
			fmt.Fprintln(os.Stderr, "e2e: stop servers:", stopErr)
			code = max(code, 1)
		}
	}
	// After the servers: they may still be talking to Arcane through these.
	if proxyErr := closeXFFProxies(); proxyErr != nil {
		fmt.Fprintln(os.Stderr, "e2e: stop X-Forwarded-For proxies:", proxyErr)
	}
	prov.Finished, prov.ExitCode = time.Now().UTC().Format(time.RFC3339), code
	saver.final(prov)
	if err = outputs.Save(); err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
	} else {
		rep := outputs.Report()
		fmt.Fprintf(os.Stderr, "e2e: output schemas (%s mode): %d result(s) checked, %d misfit(s); report: %s\n", rep.Mode, rep.Checked, rep.Violating, outputs.Path())
	}
	os.Exit(code)
}

// runProvenance describes this go test invocation for the ledger, as it
// starts: when, against what, from which revision (E2E_COMMIT, else git) and
// whether the tree had uncommitted changes, over which transport, on which
// host, and whether -run or -skip narrowed it. The caller sets Finished and
// ExitCode at the end.
func runProvenance(started time.Time) e2eledger.Run {
	r := e2eledger.Run{
		ID: runID, Started: started.Format(time.RFC3339),
		ArcaneVersion: estate.ArcaneVersion, GoVersion: runtime.Version(),
		Commit: os.Getenv("E2E_COMMIT"), Transport: transport, Host: host, CI: e2eledger.CIFromEnv(os.Getenv),
	}
	if f := flag.Lookup("test.run"); f != nil {
		r.Filter = f.Value.String()
	}
	if f := flag.Lookup("test.skip"); f != nil {
		r.SkipFilter = f.Value.String()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if r.Commit == "" {
		if out, err := exec.CommandContext(ctx, "git", "rev-parse", "HEAD").Output(); err == nil {
			r.Commit = strings.TrimSpace(string(out))
		}
	}
	if out, err := exec.CommandContext(ctx, "git", "status", "--porcelain", "--untracked-files=no").Output(); err == nil {
		r.Dirty = strings.TrimSpace(string(out)) != ""
	}
	return r
}

// callTimeout bounds one action call; long builds and scans finish well
// within it.
const callTimeout = 5 * time.Minute

// Env names an environment of the estate by manager and role.
type Env struct {
	Manager string
	Role    string
}

// Common environments.
var (
	Local  = Env{harness.ManagerA, harness.RoleLocal}
	Agent  = Env{harness.ManagerA, harness.RoleAgent}
	Edge   = Env{harness.ManagerA, harness.RoleEdge}
	Swarm  = Env{harness.ManagerA, harness.RoleSwarm}
	Podman = Env{harness.ManagerA, harness.RolePodman}
	BLocal = Env{harness.ManagerB, harness.RoleLocal}
)

// T is one scenario run on one surface.
type T struct {
	*testing.T
	Surface string
	caller  *surfacecall.Caller
	// audit reads the server's audit records (D22), which confirm that a
	// call ran the action it named: the binary's stderr, or the
	// in-process server's audit logger.
	audit *harness.AuditLog
	env   Env
	envID string
	ctx   context.Context
}

// Options adjusts a scenario's server.
type Options struct {
	// Env is the default environment (environmentId when omitted). Defaults
	// to Local.
	Env Env
	// Policy is the execution policy (safe mode).
	Policy toolutil.Policy
	// Catalog filters the catalog (read-only, exclusions).
	Catalog *actioncatalog.Options
}

// EachSurface runs fn once per surface as a subtest.
func EachSurface(t *testing.T, fn func(t *T)) {
	t.Helper()
	EachSurfaceWith(t, Options{}, fn)
}

// EachSurfaceWith is EachSurface with options.
func EachSurfaceWith(t *testing.T, opts Options, fn func(t *T)) {
	t.Helper()
	if opts.Env.Manager == "" {
		opts.Env = Local
	}
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(tt *testing.T) {
			st := newT(tt, surface, opts)
			fn(st)
		})
	}
}

func newT(t *testing.T, surface string, opts Options) *T {
	t.Helper()
	mgr, err := estate.Manager(opts.Env.Manager)
	if err != nil {
		t.Fatal(err)
	}
	envID, err := mgr.EnvironmentID(opts.Env.Role)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	t.Cleanup(cancel)
	if outputs.Validating() {
		// The validator reads Arcane's values as they came: with output
		// schemas on, the server would already have conformed them.
		opts.Policy.NoOutputSchemas = true
	}
	if launcher != nil {
		rc := remoteCaller(ctx, t, serverConfig(mgr, envID, surface, opts))
		t.Cleanup(func() { ledger.testDone(t) })
		return &T{T: t, Surface: surface, caller: rc.Caller, audit: rc.Audit(), env: opts.Env, envID: envID, ctx: ctx}
	}
	client, err := arcane.New(arcane.Options{
		BaseURL: mgr.BaseURL, APIKey: mgr.APIKey, Username: mgr.Username, Password: mgr.Password,
		Timeout: 120 * time.Second, UserAgent: "arcane-mcp-e2e",
	})
	if err != nil {
		t.Fatal(err)
	}
	cat := catalog
	if opts.Catalog != nil {
		specs, specsErr := tools.AllSpecs()
		if specsErr != nil {
			t.Fatal(specsErr)
		}
		if cat, err = actioncatalog.Build(specs, *opts.Catalog); err != nil {
			t.Fatal(err)
		}
	}
	deps := &toolutil.Deps{Client: client, EnvironmentID: envID, MaxDownloadBytes: 8 << 20}
	audit := inProcAudit(&opts.Policy)
	c, err := surfacecall.Connect(ctx, surface, cat, deps, opts.Policy)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	// Registered first, so it runs last: the status after every cleanup.
	t.Cleanup(func() { ledger.testDone(t) })
	return &T{T: t, Surface: surface, caller: c, audit: audit, env: opts.Env, envID: envID, ctx: ctx}
}

// inProcAudit sends an in-process server's audit records to a log the suite
// reads, in the binary's format (a TextHandler at info, as on its stderr).
func inProcAudit(policy *toolutil.Policy) *harness.AuditLog {
	buf := &harness.SyncBuffer{}
	policy.Audit.Logger = slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	return harness.NewAuditLog(buf)
}

// serverConfig is the arcane-mcp configuration of a scenario on mgr's
// environment envID, as the in-process server gets it in newT.
func serverConfig(mgr harness.Manager, envID, surface string, opts Options) harness.ServerConfig {
	cfg := harness.ServerConfig{
		ArcaneURL: mgr.BaseURL, APIKey: mgr.APIKey, Username: mgr.Username, Password: mgr.Password,
		EnvironmentID: envID, Surface: surface, SafeMode: opts.Policy.SafeMode,
		MaxDownloadBytes: 8 << 20, Timeout: 120 * time.Second,
	}
	if opts.Policy.NoOutputSchemas {
		cfg.Extra = map[string]string{"ARCANE_MCP_OUTPUT_SCHEMAS": "off"}
	}
	if opts.Catalog != nil {
		cfg.ReadOnly, cfg.Exclude = opts.Catalog.ReadOnly, opts.Catalog.Exclude
	}
	return cfg
}

// remoteCaller starts (or, on HTTP, reuses) the arcane-mcp binary for one
// scenario and surface through the launcher and returns a caller on it. The
// cleanup closes the session and logs the server's stderr if t failed.
func remoteCaller(ctx context.Context, t *testing.T, cfg harness.ServerConfig) *harness.RemoteCaller {
	t.Helper()
	rc, err := launcher.Connect(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := rc.Close(); closeErr != nil {
			t.Errorf("arcane-mcp over %s: %v", launcher.Transport, closeErr)
		}
		if t.Failed() {
			logs := rc.Stderr()
			if len(logs) > 8000 {
				logs = "..." + logs[len(logs)-8000:]
			}
			t.Logf("arcane-mcp stderr:\n%s", logs)
		}
	})
	return rc
}

// Ctx is the scenario's context.
func (t *T) Ctx() context.Context { return t.ctx }

// EnvID is the default environment's ID.
func (t *T) EnvID() string { return t.envID }

// Name returns a resource name unique to this run, surface and label, so
// scenarios on a shared daemon never collide: mcpe2e-<run>-<surface>-<label>.
func (t *T) Name(label string) string {
	return fmt.Sprintf("mcpe2e-%s-%s-%s", runID, t.Surface[:3], label)
}

// Call runs an action and returns the raw result, recording it.
func (t *T) Call(id string, params map[string]any, confirm bool) *surfacecall.Result {
	t.Helper()
	return t.call(id, params, confirm, e2eledger.KindCall)
}

// call is Call with what the scenario expects of the result, for the ledger.
func (t *T) call(id string, params map[string]any, confirm bool, kind e2eledger.Kind) *surfacecall.Result {
	t.Helper()
	// No single call may hang a run: a stuck call fails its scenario.
	ctx, cancel := context.WithTimeout(t.ctx, callTimeout)
	defer cancel()
	mark := t.audit.Mark()
	res, err := t.caller.Call(ctx, id, params, confirm)
	if err != nil {
		t.Fatalf("%s: protocol error: %v", id, err)
	}
	ledger.call(t, id, t.Surface, kind, res)
	t.confirm(id, t.Surface, kind, mark, !res.IsError)
	return res
}

// auditWait bounds the wait for a call's audit record. The server writes it
// before it answers, so it is there at once but for the copy from the
// process's stderr pipe: the bound is a hang guard, not a timing claim.
const auditWait = 30 * time.Second

// confirm looks up the audit record of the call made after mark, which
// names id on the caller's surface and the tool the call went through, and
// tells the ledger (filed under ledgerSurface, as the call was) what the
// server said of it. No record (a server that logs nothing, a call the
// server never dispatched) leaves the call unconfirmed: it is credited as
// a call, never as asserted. succeeded is whether the call's own result
// succeeded: an ok record matched to a failed call is not its own.
func (t *T) confirm(id, ledgerSurface string, kind e2eledger.Kind, mark int, succeeded bool) {
	if kind == e2eledger.KindCleanup {
		return
	}
	surface := t.caller.Surface
	r, ok := t.audit.Await(t.ctx, mark, surface, harness.ToolName(surface, id), id, auditWait)
	if !ok {
		t.Logf("e2e: no audit record of %s on %s: the call is not credited as asserted", id, surface)
		return
	}
	ledger.l.Dispatched(t.T.Name(), id, ledgerSurface, kind, r.Outcome, succeeded)
}

// Skip is testing.T's Skip, with the reason kept in the ledger.
func (t *T) Skip(args ...any) {
	t.Helper()
	ledger.l.SkipReason(t.T.Name(), fmt.Sprint(args...))
	t.T.Skip(args...)
}

// Skipf is testing.T's Skipf, with the reason kept in the ledger.
func (t *T) Skipf(format string, args ...any) {
	t.Helper()
	ledger.l.SkipReason(t.T.Name(), fmt.Sprintf(format, args...))
	t.T.Skipf(format, args...)
}

// Must runs an action that must succeed and returns its structured data.
func (t *T) Must(id string, params map[string]any) map[string]any {
	t.Helper()
	res := t.call(id, params, false, e2eledger.KindMust)
	if res.IsError {
		t.Fatalf("%s(%v) failed: %s", id, params, res.Text)
	}
	return res.Data
}

// MustConfirm runs a destructive action with confirm=true.
func (t *T) MustConfirm(id string, params map[string]any) map[string]any {
	t.Helper()
	res := t.call(id, params, true, e2eledger.KindMust)
	if res.IsError {
		t.Fatalf("%s(%v) failed: %s", id, params, res.Text)
	}
	return res.Data
}

// MustResult is Must returning the whole result, for a scenario that reads
// more than the structured data (an embedded download, the text). Credited
// as asserted, like Must.
func (t *T) MustResult(id string, params map[string]any, confirm bool) *surfacecall.Result {
	t.Helper()
	res := t.call(id, params, confirm, e2eledger.KindMust)
	if res.IsError {
		t.Fatalf("%s(%v) failed: %s", id, params, res.Text)
	}
	return res
}

// Attempt runs an action the scenario expects to succeed but whose failure
// it handles itself: a retry until a resource is released, a race it tries
// again, a third-party service that may not answer. A success is credited
// as asserted, like Must's; a failure fails nothing here, and the scenario
// must judge it (fail, retry or say why it is excused).
func (t *T) Attempt(id string, params map[string]any, confirm bool) *surfacecall.Result {
	t.Helper()
	return t.call(id, params, confirm, e2eledger.KindMust)
}

// MustFail runs an action that must fail and returns the error text.
func (t *T) MustFail(id string, params map[string]any, confirm bool) string {
	t.Helper()
	res := t.call(id, params, confirm, e2eledger.KindMustFail)
	if !res.IsError {
		t.Fatalf("%s(%v) succeeded, expected an error: %s", id, params, res.Text)
	}
	return res.Text
}

// Cleanup registers a best-effort action call at the end of the scenario.
// It confirms only destructive actions (the individual surface refuses a
// confirm argument on any other tool) and logs a cleanup that failed.
func (t *T) Cleanup(id string, params map[string]any) {
	confirm := false
	if s, ok := catalog.Lookup(id); ok {
		confirm = s.Destructive
	}
	t.T.Cleanup(func() {
		res, err := t.caller.Call(context.Background(), id, params, confirm)
		switch {
		case err != nil:
			t.Logf("cleanup %s(%v): %v", id, params, err)
		case res.IsError:
			t.Logf("cleanup %s(%v) failed: %s", id, params, res.Text)
		default:
			ledger.cleanup(t, id, t.Surface)
		}
	})
}

// Eventually retries fn until it returns true or the timeout passes.
func (t *T) Eventually(timeout time.Duration, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if fn() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s", timeout, what)
		}
		time.Sleep(time.Second)
	}
}

// Items returns data["items"] as a slice of objects.
func Items(data map[string]any) []map[string]any {
	raw, _ := data["items"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		if m, ok := r.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// Str reads a string field by dotted path ("a.b.c").
func Str(data map[string]any, path string) string {
	var cur any = data
	for p := range strings.SplitSeq(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = m[p]
	}
	switch v := cur.(type) {
	case string:
		return v
	case nil:
		return ""
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return fmt.Sprintf("%v", v)
		}
		return string(b)
	}
}

// FindItem returns the first item whose field equals value (or whose
// string slice field contains it).
func FindItem(items []map[string]any, field, value string) map[string]any {
	for _, it := range items {
		switch v := it[field].(type) {
		case string:
			if v == value || strings.TrimPrefix(v, "/") == value {
				return it
			}
		case []any:
			for _, x := range v {
				if s, ok := x.(string); ok && strings.TrimPrefix(s, "/") == value {
					return it
				}
			}
		}
	}
	return nil
}

// actionLedger is the suite's handle on the ledger document.
type actionLedger struct {
	l *e2eledger.Ledger
}

// call records one call a scenario made through t.
func (a *actionLedger) call(t *T, id, surface string, kind e2eledger.Kind, res *surfacecall.Result) {
	errText := ""
	if res.IsError {
		errText = res.Text
	}
	a.l.Call(t.T.Name(), id, surface, kind, !res.IsError, errText)
	outputs.Check(id, surface, res.IsError, res.Data, res.Text)
}

// must records a call made through t that had to succeed.
func (a *actionLedger) must(t *T, id, surface string, res *surfacecall.Result) {
	a.call(t, id, surface, e2eledger.KindMust, res)
}

// cleanup records a successful cleanup call made for t.
func (a *actionLedger) cleanup(t *T, id, surface string) {
	a.l.Call(t.T.Name(), id, surface, e2eledger.KindCleanup, true, "")
}

// record records a successful call (ok) or a failed one without knowing
// which test made it; it is counted as a cleanup of an unattributed test.
// Prefer call or cleanup, which keep the test name.
func (a *actionLedger) record(id, surface string, ok bool) {
	a.l.Call("", id, surface, e2eledger.KindCleanup, ok, "")
}

// succeeded lists the actions with a successful call outside a cleanup in
// this run, on any surface.
func (a *actionLedger) succeeded() []string {
	var out []string
	for id, surfaces := range a.l.Actions {
		for _, e := range surfaces {
			if e.Successes > e.Cleanups {
				out = append(out, id)
				break
			}
		}
	}
	return out
}

// testDone records t's final status.
func (a *actionLedger) testDone(t *testing.T) {
	t.Helper()
	status := e2eledger.StatusPass
	switch {
	case t.Failed():
		status = e2eledger.StatusFail
	case t.Skipped():
		status = e2eledger.StatusSkip
	}
	a.l.TestDone(t.Name(), status, "")
}
