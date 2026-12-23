// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package harness

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// mcpHelperEnv makes the test binary, started with it set, an MCP server on
// its stdin and stdout with no tools: what Launcher.Connect starts as "the
// binary" in TestLauncher_Stdio. Two values change how it ends: with
// mcpHelperMute it exits 3 at once, speaking no MCP, and with mcpHelperFails
// it exits 3 once its client has gone.
const (
	mcpHelperEnv   = "ARCANE_E2E_TEST_MCP_HELPER"
	mcpHelperMute  = "mute"
	mcpHelperFails = "fails"
)

// waitHelperEnv makes the test binary, started with it set, wait to be
// terminated: what TestSignalTermination terminates.
const waitHelperEnv = "ARCANE_E2E_TEST_WAIT_HELPER"

// TestMain lets the test binary stand in for arcane-mcp (runAsHelper) before
// any test can write to stdout.
func TestMain(m *testing.M) {
	runAsHelper()
	os.Exit(m.Run())
}

// runAsHelper serves as the helper the environment names and exits, or returns
// when it names none: started with mcpHelperEnv set (and no arguments, as the
// launcher starts the binary), it serves MCP over stdio.
//
// Its exits stay out of TestMain on purpose. gobco (make coverage-conditions)
// makes every os.Exit written in TestMain save the run's counts to the file
// GOBCO_STATS names, and a helper has no such variable (ServerConfig.Environ
// passes none on), so it would panic there and fail the tests that started
// it; with the variable it would overwrite the counts of the tests.
func runAsHelper() {
	if os.Getenv(waitHelperEnv) != "" {
		// Waits to be terminated (TestSignalTermination), without a
		// handler: the runtime's default for the signal ends it.
		time.Sleep(time.Hour)
		os.Exit(3)
	}
	if mode := os.Getenv(mcpHelperEnv); mode != "" {
		if mode == mcpHelperMute {
			os.Exit(3)
		}
		srv := mcp.NewServer(&mcp.Implementation{Name: "harness-helper", Version: "0"}, nil)
		if err := srv.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
			os.Exit(1)
		}
		if mode == mcpHelperFails {
			os.Exit(3)
		}
		os.Exit(0)
	}
	if os.Getenv(httpHelperEnv) != "" {
		os.Exit(serveHTTPHelper())
	}
}

// httpHelperEnv makes the test binary, started with it set and --http ADDR
// (as StartHTTP starts the binary), an MCP server with no tools on ADDR/mcp
// that answers ADDR/healthz, until it is terminated. Its value tells
// configurations apart. With httpNoMCPEnv set, /mcp answers 404; the exit
// code after the termination is httpExitEnv's value, 0 when unset.
const (
	httpHelperEnv = "ARCANE_E2E_TEST_HTTP_HELPER"
	httpNoMCPEnv  = "ARCANE_E2E_TEST_HTTP_HELPER_NO_MCP"
	httpExitEnv   = "ARCANE_E2E_TEST_HTTP_HELPER_EXIT"
)

// serveHTTPHelper is the httpHelperEnv helper; it returns the exit code.
func serveHTTPHelper() int {
	addr := ""
	for i, a := range os.Args {
		if a == "--http" && i+1 < len(os.Args) {
			addr = os.Args[i+1]
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv := mcp.NewServer(&mcp.Implementation{Name: "harness-http-helper", Version: "0"}, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(http.ResponseWriter, *http.Request) {})
	if os.Getenv(httpNoMCPEnv) == "" {
		mux.Handle("/mcp", mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil))
	}
	hs := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = hs.Shutdown(shutdown)
	}()
	if err := hs.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return 1
	}
	code, err := strconv.Atoi(os.Getenv(httpExitEnv))
	if err != nil {
		return 0
	}
	return code
}

// httpHelper is the configuration of an httpHelperEnv helper named id, with
// extra variables.
func httpHelper(id string, extra ...string) ServerConfig {
	cfg := ServerConfig{Surface: "meta", Extra: map[string]string{httpHelperEnv: id}}
	for i := 0; i+1 < len(extra); i += 2 {
		cfg.Extra[extra[i]] = extra[i+1]
	}
	return cfg
}

// httpLauncher is an HTTP launcher of the test binary keeping at most
// maxIdle idle processes, closed at the end of the test with no error.
func httpLauncher(t *testing.T, maxIdle int) *Launcher {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(ServerBinaryEnv, exe)
	l, err := NewLauncher(context.Background(), TransportHTTP)
	if err != nil {
		t.Fatal(err)
	}
	if l.maxIdle != MaxIdleHTTP {
		t.Fatalf("a new launcher keeps %d idle processes, want MaxIdleHTTP (%d)", l.maxIdle, MaxIdleHTTP)
	}
	l.maxIdle = maxIdle
	t.Cleanup(func() {
		if closeErr := l.Close(); closeErr != nil {
			t.Errorf("close: %v", closeErr)
		}
	})
	return l
}

// exited reports whether p has exited.
func exited(p *Process) bool {
	select {
	case <-p.Done():
		return true
	default:
		return false
	}
}

// helperSession connects to the helper id through l, checks the session
// answers, and returns it with the process it is on.
func helperSession(ctx context.Context, t *testing.T, l *Launcher, id string) (*RemoteCaller, *Process) {
	t.Helper()
	rc, err := l.Connect(ctx, httpHelper(id))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = rc.Session.ListTools(ctx, nil); err != nil {
		t.Fatalf("list tools over HTTP (%s): %v", id, err)
	}
	return rc, l.procs[httpHelper(id).key()].p
}

// closeAll closes rcs in order.
func closeAll(t *testing.T, rcs ...*RemoteCaller) {
	t.Helper()
	for _, rc := range rcs {
		if err := rc.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}
	}
}

// TestLauncher_HTTPPool: over HTTP, the sessions of one configuration share
// its process, no process with an open session is stopped, and once more
// than maxIdle processes have no session the ones idle longest are stopped,
// so the next session of their configuration starts a new process.
func TestLauncher_HTTPPool(t *testing.T) {
	const maxIdle = 2
	l := httpLauncher(t, maxIdle)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	connect := func(id string) (*RemoteCaller, *Process) { t.Helper(); return helperSession(ctx, t, l, id) }
	var rcs []*RemoteCaller
	var procs []*Process
	for _, id := range []string{"0", "1", "2", "3"} {
		rc, p := connect(id)
		rcs, procs = append(rcs, rc), append(procs, p)
	}
	second, p0 := connect("0")
	if p0 != procs[0] || l.procs[httpHelper("0").key()].sessions != 2 {
		t.Fatalf("a second session of configuration 0 got process %p (want %p) and %d sessions on it", p0, procs[0], l.procs[httpHelper("0").key()].sessions)
	}
	if len(l.procs) != 4 {
		t.Fatalf("%d processes in the pool, want 4 (one per configuration)", len(l.procs))
	}
	// 1, 2 and 3 become idle in that order, 0 keeps its second session:
	// three idle, one too many, and 1 has been idle longest.
	closeAll(t, rcs...)
	if !exited(procs[1]) {
		t.Fatal("the process idle longest still runs with more than maxIdle idle")
	}
	for _, i := range []int{0, 2, 3} {
		if exited(procs[i]) {
			t.Fatalf("process %d was stopped: %s", i, procs[i].Stderr())
		}
	}
	// 0 becomes idle last, so 2 goes.
	closeAll(t, second)
	if !exited(procs[2]) || exited(procs[0]) || exited(procs[3]) || len(l.procs) != maxIdle {
		t.Fatalf("after the last session: 0 %v, 2 %v, 3 %v exited, %d in the pool", exited(procs[0]), exited(procs[2]), exited(procs[3]), len(l.procs))
	}
	// A configuration whose process was stopped gets a new one.
	again, p1 := connect("1")
	if p1 == procs[1] || exited(p1) {
		t.Fatal("configuration 1 did not get a new process")
	}
	closeAll(t, again)
	if !exited(procs[3]) || exited(procs[0]) || exited(p1) {
		t.Fatalf("after configuration 1 again: 3 %v, 0 %v, the new 1 %v exited", exited(procs[3]), exited(procs[0]), exited(p1))
	}
}

// TestLauncher_HTTPPoolStopErrors: a process stopped for being idle that
// does not exit cleanly is reported by Close, and a session that could not
// connect leaves no session counted on its process.
func TestLauncher_HTTPPoolStopErrors(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(ServerBinaryEnv, exe)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	l, err := NewLauncher(ctx, TransportHTTP)
	if err != nil {
		t.Fatal(err)
	}
	l.maxIdle = 0
	// A failure before the Close below must not leave helpers running: on
	// macOS and Windows they do not die with the test binary. A second
	// Close finds nothing to stop.
	t.Cleanup(func() { _ = l.Close() })
	rc, err := l.Connect(ctx, httpHelper("bad", httpExitEnv, "3"))
	if err != nil {
		t.Fatal(err)
	}
	p := l.procs[httpHelper("bad", httpExitEnv, "3").key()].p
	if err = rc.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if !exited(p) || len(l.procs) != 0 {
		t.Fatalf("an idle process beyond maxIdle 0 was not stopped: exited %v, %d in the pool", exited(p), len(l.procs))
	}
	if p.ExitCode() != 3 {
		t.Fatalf("exit code %d, want 3", p.ExitCode())
	}
	if _, err = l.Connect(ctx, httpHelper("nomcp", httpNoMCPEnv, "1")); err == nil {
		t.Fatal("a session on a process with no /mcp connected")
	}
	if _, err = l.ConnectWith(ctx, httpHelper("nomcp", httpNoMCPEnv, "1"), nil, nil); err == nil {
		t.Fatal("ConnectWith on a process with no /mcp connected")
	}
	if len(l.procs) != 0 {
		t.Fatalf("a failed session left %d processes in the pool, its session still counted", len(l.procs))
	}
	// One idle process kept to the end, which Close stops, exits 3 too.
	l.maxIdle = 1
	rc, err = l.Connect(ctx, httpHelper("kept", httpExitEnv, "3"))
	if err != nil {
		t.Fatal(err)
	}
	if err = rc.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if len(l.procs) != 1 {
		t.Fatalf("%d processes in the pool, want the one idle process maxIdle 1 keeps", len(l.procs))
	}
	err = l.Close()
	if err == nil || strings.Count(err.Error(), "exited with exit status 3") != 2 {
		t.Fatalf("close = %v, want exit status 3 of the process stopped for being idle and of the one Close stopped", err)
	}
}

// TestLauncher_HTTPConnectWith: a ConnectWith session counts on its
// configuration's process like a Connect one, until it is closed.
func TestLauncher_HTTPConnectWith(t *testing.T) {
	l := httpLauncher(t, 0)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	s, err := l.ConnectWith(ctx, httpHelper("w"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	e := l.procs[httpHelper("w").key()]
	if e == nil || e.sessions != 1 {
		t.Fatalf("pool entry after ConnectWith = %+v", e)
	}
	rc, err := l.Connect(ctx, httpHelper("w"))
	if err != nil {
		t.Fatal(err)
	}
	if err = rc.Close(); err != nil {
		t.Fatal(err)
	}
	if exited(e.p) {
		t.Fatal("the process was stopped while a ConnectWith session was open")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if !exited(e.p) {
		t.Fatal("the process outlived its last session with maxIdle 0")
	}
	if len(l.procs) != 0 {
		t.Fatalf("%d processes in the pool", len(l.procs))
	}
}

// TestLauncher_HTTPPoolCloseTwice: a Connect and a ConnectWith session,
// each closed twice, are each counted off once: the next session of the
// configuration starts a new process and is the only one counted on it.
func TestLauncher_HTTPPoolCloseTwice(t *testing.T) {
	l := httpLauncher(t, 0)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	first, p := helperSession(ctx, t, l, "twice")
	s, err := l.ConnectWith(ctx, httpHelper("twice"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	closeAll(t, first)
	_ = first.Close()
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	rc, again := helperSession(ctx, t, l, "twice")
	if again == p || exited(again) {
		t.Fatal("the configuration did not get a new process after its last session")
	}
	e := l.procs[httpHelper("twice").key()]
	if e.sessions != 1 {
		t.Fatalf("%d sessions counted on the new process, want 1", e.sessions)
	}
	closeAll(t, rc)
	if !exited(again) {
		t.Fatal("the new process outlived its only session with maxIdle 0")
	}
}

// TestLauncher_HTTPPoolDoubleCloseHeld: closing a session twice while
// another session holds its process leaves that session counted.
func TestLauncher_HTTPPoolDoubleCloseHeld(t *testing.T) {
	l := httpLauncher(t, 0)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	first, p := helperSession(ctx, t, l, "held")
	second, _ := helperSession(ctx, t, l, "held")
	closeAll(t, first)
	_ = first.Close()
	if e := l.procs[httpHelper("held").key()]; e == nil || e.sessions != 1 || exited(p) {
		t.Fatalf("after closing one of two sessions twice: entry %+v, exited %v", e, exited(p))
	}
	closeAll(t, second)
	if !exited(p) {
		t.Fatal("the process outlived its last session with maxIdle 0")
	}
}

// TestLauncher_HTTPPoolIdleLongest: the process stopped first is the one
// whose last session ended first, not the one opened first.
func TestLauncher_HTTPPoolIdleLongest(t *testing.T) {
	l := httpLauncher(t, 1)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	a, pa := helperSession(ctx, t, l, "a")
	b, pb := helperSession(ctx, t, l, "b")
	closeAll(t, b, a)
	if !exited(pb) || exited(pa) {
		t.Fatalf("a opened first and closed last: a exited %v, b exited %v, want only b", exited(pa), exited(pb))
	}
}

// TestLauncher_RefusesInProc: the launcher starts a binary, which inproc
// has none of.
func TestLauncher_RefusesInProc(t *testing.T) {
	t.Setenv(ServerBinaryEnv, filepath.Join(t.TempDir(), "none"))
	for _, tr := range []string{TransportInProc, ""} {
		if l, err := NewLauncher(context.Background(), tr); err == nil || !strings.Contains(err.Error(), "is not stdio or http") {
			t.Fatalf("NewLauncher(%q) = %v, %v", tr, l, err)
		}
	}
	if _, err := NewLauncher(context.Background(), TransportStdio); err == nil || !strings.Contains(err.Error(), ServerBinaryEnv) {
		t.Fatalf("NewLauncher with a missing binary: %v", err)
	}
}

// TestLauncher_Stdio: over stdio, Connect starts the binary with the
// scenario's configuration and talks MCP to it; Close removes the launcher's
// directory.
func TestLauncher_Stdio(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(ServerBinaryEnv, exe)
	l, err := NewLauncher(context.Background(), TransportStdio)
	if err != nil {
		t.Fatal(err)
	}
	if l.Transport != TransportStdio || l.bin != exe {
		t.Fatalf("launcher = %+v", l)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rc, err := l.Connect(ctx, ServerConfig{Surface: "meta", Extra: map[string]string{mcpHelperEnv: "1"}})
	if err != nil {
		t.Fatal(err)
	}
	if rc.Surface != "meta" {
		t.Errorf("surface = %q", rc.Surface)
	}
	if _, err = rc.Session.ListTools(ctx, nil); err != nil {
		t.Errorf("list tools over stdio: %v", err)
	}
	if err = rc.Close(); err != nil {
		t.Errorf("close: %v", err)
	}
	if err = l.Close(); err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(l.dir); !os.IsNotExist(statErr) {
		t.Fatalf("launcher directory %s left behind: %v", l.dir, statErr)
	}
}

// TestSignalTermination: what Process.Stop sends (SIGTERM, or CTRL_BREAK to
// the process group PrepareForTermination made on Windows) reaches the
// process and ends it, on every platform cross-platform.yml runs.
func TestSignalTermination(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe) //nolint:noctx // the test binary as a helper, terminated below
	cmd.Env = append(os.Environ(), waitHelperEnv+"=1")
	PrepareForTermination(cmd)
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	// The helper has to be running its own code before a CTRL_BREAK means
	// anything to it; a moment is plenty, and an early signal only kills it
	// sooner.
	time.Sleep(200 * time.Millisecond)
	if err = SignalTermination(cmd.Process); err != nil {
		_ = cmd.Process.Kill()
		t.Fatalf("%s: %v", TerminationSignalName, err)
	}
	select {
	case err = <-done:
		if cmd.ProcessState.Success() {
			t.Fatalf("the helper exited cleanly (%v): it was not terminated", err)
		}
	case <-time.After(30 * time.Second): // a hang guard
		_ = cmd.Process.Kill()
		t.Fatalf("the helper still runs 30 s after %s", TerminationSignalName)
	}
}

// Terminating a process that already exited is an error that names the
// signal.
func TestProcess_TerminateExited(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a CTRL_BREAK names a process group, and what Windows answers for one that is gone is not this test's to pin")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe) //nolint:noctx // the test binary as a helper, killed at once
	cmd.Env = append(os.Environ(), waitHelperEnv+"=1")
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	p := &Process{cmd: cmd}
	if err = p.Terminate(); err == nil || !strings.Contains(err.Error(), "terminate arcane-mcp with "+TerminationSignalName) {
		t.Fatalf("Terminate after exit = %v", err)
	}
}

// ModuleRoot finds the module's go.mod from a directory below it, and says
// so when there is none above.
func TestModuleRoot(t *testing.T) {
	root, err := ModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("root %s: %v", root, err)
	}
	if wd, _ := os.Getwd(); wd == root {
		t.Fatalf("the test runs in the module root %s, not below it", wd)
	}
	t.Chdir(t.TempDir())
	if r, rootErr := ModuleRoot(); rootErr == nil || !strings.Contains(rootErr.Error(), "no go.mod above the working directory") {
		t.Fatalf("outside a module = %q, %v", r, rootErr)
	}
}

// TestServerBinary_BuildsTheModuleItRunsIn: without a prebuilt binary,
// ./cmd/arcane-mcp of the module the test runs in is built into dir, under
// the platform's name for an executable; a module that cannot build is an
// error that names the build. The module here is a stand-in of one empty
// main package, so the build takes a moment.
func TestServerBinary_BuildsTheModuleItRunsIn(t *testing.T) {
	root := t.TempDir()
	for name, body := range map[string]string{
		"go.mod":                  "module example.invalid/standin\n\ngo 1.22\n",
		"cmd/arcane-mcp/main.go":  "package main\n\nfunc main() {}\n",
		"sub/placeholder.txt":     "",
		"broken/go.mod":           "module example.invalid/broken\n\ngo 1.22\n",
		"broken/cmd/arcane-mcp/x": "",
	} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv(ServerBinaryEnv, "")
	t.Chdir(filepath.Join(root, "sub"))
	dir := t.TempDir()
	bin, err := ServerBinary(t.Context(), dir)
	if err != nil {
		t.Fatalf("ServerBinary: %v", err)
	}
	want := "arcane-mcp"
	if runtime.GOOS == "windows" {
		want += ".exe"
	}
	if bin != filepath.Join(dir, want) {
		t.Errorf("built %s, want %s in %s", bin, want, dir)
	}
	if info, statErr := os.Stat(bin); statErr != nil || !info.Mode().IsRegular() {
		t.Errorf("the binary is not there: %v", statErr)
	}
	if bin, err = BuildServer(t.Context(), filepath.Join(root, "broken"), t.TempDir()); err == nil || !strings.Contains(err.Error(), "go build ./cmd/arcane-mcp") {
		t.Errorf("a module that cannot build = %q, %v", bin, err)
	}
}

// TestConnectStdio_BinaryThatDoesNotStart: a binary that cannot be started
// is an error of the connection, with no process to stop, through both
// stdio entry points.
func TestConnectStdio_BinaryThatDoesNotStart(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "none")
	if c, err := ConnectStdio(t.Context(), missing, t.TempDir(), ServerConfig{}); err == nil || !strings.Contains(err.Error(), "connect over stdio") {
		t.Errorf("ConnectStdio = %v, %v", c, err)
	}
	l := &Launcher{Transport: TransportStdio, bin: missing, dir: t.TempDir()}
	if s, err := l.ConnectWith(t.Context(), ServerConfig{}, nil, nil); err == nil || !strings.Contains(err.Error(), "connect over stdio") {
		t.Errorf("ConnectWith = %v, %v", s, err)
	}
}

// A directory named as the binary is refused, executable bits or not.
func TestServerBinary_RefusesADirectory(t *testing.T) {
	t.Setenv(ServerBinaryEnv, t.TempDir())
	if bin, err := ServerBinary(context.Background(), t.TempDir()); err == nil || !strings.Contains(err.Error(), "which is not an executable file") {
		t.Fatalf("a directory = %q, %v", bin, err)
	}
}
