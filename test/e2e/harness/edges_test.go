// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package harness

import (
	"context"
	"errors"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// unparsable is a loopback address no URL can name: its port is no number.
const unparsable = "127.0.0.1:x"

// testBinary is this test binary, which TestMain turns into the helper the
// environment names.
func testBinary(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

// waiting is the configuration of a helper that serves nothing and waits to
// be terminated.
func waiting(extra map[string]string) ServerConfig {
	cfg := ServerConfig{Extra: map[string]string{waitHelperEnv: "1"}}
	maps.Copy(cfg.Extra, extra)
	return cfg
}

// roundTrip is an http.RoundTripper of one function.
type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// guard bounds a test that waits for a process: a hang guard, not a measure.
func guard(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// TestStdioSession_EndOfTheProcess: both stdio entry points report a server
// that starts and leaves without speaking MCP as a failed connection, and one
// that leaves with an error once its client is gone as a failed close, with
// what it exited with.
func TestStdioSession_EndOfTheProcess(t *testing.T) {
	exe := testBinary(t)
	l := &Launcher{Transport: TransportStdio, bin: exe, dir: t.TempDir()}
	entries := map[string]func(context.Context, ServerConfig) (interface{ Close() error }, string, error){
		"ConnectStdio": func(ctx context.Context, cfg ServerConfig) (interface{ Close() error }, string, error) {
			rc, err := ConnectStdio(ctx, exe, l.dir, cfg)
			if err != nil {
				return nil, "", err
			}
			return rc, rc.Surface, nil
		},
		"ConnectWith": func(ctx context.Context, cfg ServerConfig) (interface{ Close() error }, string, error) {
			s, err := l.ConnectWith(ctx, cfg, nil, nil)
			if err != nil {
				return nil, "", err
			}
			return s, s.Caller.Surface, nil
		},
	}
	for name, connect := range entries {
		t.Run(name, func(t *testing.T) {
			ctx := guard(t)
			_, _, err := connect(ctx, ServerConfig{Extra: map[string]string{mcpHelperEnv: mcpHelperMute}})
			if err == nil || !strings.Contains(err.Error(), "connect over stdio") {
				t.Errorf("a server that leaves without speaking MCP: %v", err)
			}
			s, surface, err := connect(ctx, ServerConfig{Extra: map[string]string{mcpHelperEnv: mcpHelperFails}})
			if err != nil {
				t.Fatal(err)
			}
			if surface != "dynamic" {
				t.Errorf("surface with none configured = %q, want the server's default, dynamic", surface)
			}
			err = s.Close()
			if err == nil || !strings.Contains(err.Error(), "close stdio session") || !strings.Contains(err.Error(), "exit status 3") {
				t.Errorf("close of a server that exits 3 = %v", err)
			}
		})
	}
}

// TestHTTPSession_CloseFails: a session whose end the server never hears of
// (the DELETE fails) is an error of Close, through both HTTP entry points.
func TestHTTPSession_CloseFails(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "harness-edges", Version: "0"}, nil)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			panic(http.ErrAbortHandler) // drops the connection without an answer
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	p := &Process{URL: srv.URL, stderr: &SyncBuffer{}}
	for name, connect := range map[string]func(context.Context) (*RemoteCaller, error){
		"ConnectHTTP": func(ctx context.Context) (*RemoteCaller, error) { return ConnectHTTP(ctx, p, "meta", nil) },
		"ConnectHTTPSession": func(ctx context.Context) (*RemoteCaller, error) {
			return ConnectHTTPSession(ctx, p, "meta", HTTPSession{Base: srv.Client().Transport})
		},
	} {
		t.Run(name, func(t *testing.T) {
			rc, err := connect(guard(t))
			if err != nil {
				t.Fatal(err)
			}
			if err = rc.Close(); err == nil || !strings.Contains(err.Error(), "close HTTP session") {
				t.Errorf("close = %v", err)
			}
		})
	}
}

// TestLauncher_ConnectWith_CloseAfterTheProcessDied: a session on a pooled
// process that is gone cannot be ended, which its Close reports, and the
// launcher's Close reports how the process went.
func TestLauncher_ConnectWith_CloseAfterTheProcessDied(t *testing.T) {
	ctx := guard(t)
	l := &Launcher{Transport: TransportHTTP, bin: testBinary(t), dir: t.TempDir(), procs: map[string]*pooled{}, maxIdle: 1}
	cfg := httpHelper("dies")
	s, err := l.ConnectWith(ctx, cfg, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := l.procs[cfg.key()].p
	if err = p.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.Done():
	case <-ctx.Done():
		t.Fatal("the killed process has not exited")
	}
	if err = s.Close(); err == nil || !strings.Contains(err.Error(), "close HTTP session") {
		t.Errorf("close of a session whose process died = %v", err)
	}
	if err = l.Close(); err == nil || !strings.Contains(err.Error(), "arcane-mcp exited with") {
		t.Errorf("close of the launcher = %v", err)
	}
}

// TestLauncher_NoDirectoryOrProcess: a launcher with no place for its
// directory is refused, and one over HTTP whose binary does not start fails
// the connection.
func TestLauncher_NoDirectoryOrProcess(t *testing.T) {
	l := &Launcher{Transport: TransportHTTP, bin: filepath.Join(t.TempDir(), "none"), dir: t.TempDir(), procs: map[string]*pooled{}}
	if rc, err := l.Connect(guard(t), ServerConfig{}); err == nil || !strings.Contains(err.Error(), "start arcane-mcp") {
		t.Errorf("Connect to a binary that does not start = %v, %v", rc, err)
	}
	missing := filepath.Join(t.TempDir(), "none")
	for _, k := range []string{"TMPDIR", "TMP", "TEMP"} { // the last two on Windows
		t.Setenv(k, missing)
	}
	if got, err := NewLauncher(t.Context(), TransportStdio); err == nil || !strings.HasPrefix(err.Error(), "launcher: ") {
		t.Errorf("NewLauncher without a temporary directory = %v, %v", got, err)
	}
}

// TestStart_BinaryThatDoesNotStart: over HTTP and HTTPS, a binary that cannot
// be started is an error of the start.
func TestStart_BinaryThatDoesNotStart(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "none")
	if p, err := StartHTTP(guard(t), missing, t.TempDir(), ServerConfig{}); err == nil || !strings.Contains(err.Error(), "start arcane-mcp") {
		t.Errorf("StartHTTP = %v, %v", p, err)
	}
	if p, err := StartHTTPS(guard(t), missing, t.TempDir(), ServerConfig{}, "", "", http.DefaultClient); err == nil || !strings.Contains(err.Error(), "start arcane-mcp") {
		t.Errorf("StartHTTPS = %v, %v", p, err)
	}
}

// TestStartHTTP_ConfiguredAddress: ARCANE_MCP_HTTP_ADDR is the address asked,
// so one no URL can name fails the start, and an endpoint that answers
// /healthz with an error is asked until the context ends. Neither leaves the
// process it started.
func TestStartHTTP_ConfiguredAddress(t *testing.T) {
	exe := testBinary(t)
	if p, err := StartHTTP(guard(t), exe, t.TempDir(), waiting(map[string]string{"ARCANE_MCP_HTTP_ADDR": unparsable})); err == nil || !strings.Contains(err.Error(), "healthz request") {
		t.Errorf("an address that is none = %v, %v", p, err)
	}

	ctx, cancel := context.WithCancel(guard(t))
	defer cancel()
	asked := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case asked <- r.URL.Path:
		default: // the second request shows the first answer was not taken
			cancel()
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	p, err := StartHTTP(ctx, exe, t.TempDir(), waiting(map[string]string{"ARCANE_MCP_HTTP_ADDR": srv.Listener.Addr().String()}))
	if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "not healthy") {
		t.Fatalf("an endpoint that is not healthy = %v, %v", p, err)
	}
	if path := <-asked; path != "/healthz" {
		t.Errorf("asked %q, want /healthz", path)
	}
}

// TestStartHTTPS_Healthy: the process is returned once /healthz answers 200
// through the client given, still running; an address no URL can name is an
// error of the health check, which stops the process.
func TestStartHTTPS_Healthy(t *testing.T) {
	var asked []string
	client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		asked = append(asked, r.URL.String())
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Request: r}, nil
	})}
	p, err := StartHTTPS(guard(t), testBinary(t), t.TempDir(), waiting(nil), "cert.pem", "key.pem", client)
	if err != nil {
		t.Fatal(err)
	}
	if exited(p) {
		t.Error("the process returned as healthy has exited")
	}
	if !slices.Equal(asked, []string{p.Base + "/healthz"}) || p.URL != p.Base+"/mcp" || !strings.HasPrefix(p.Base, "https://127.0.0.1:") {
		t.Errorf("asked %v of %s (%s)", asked, p.Base, p.URL)
	}
	p.Base = "https://" + unparsable
	if err = awaitHealthy(guard(t), p, client); err == nil || !strings.Contains(err.Error(), "healthz request") {
		t.Errorf("an address that is none = %v", err)
	}
	if !exited(p) {
		t.Error("the process outlived the failed health check")
	}
}

// TestSelfSigned_NowhereToWrite: a certificate or a key that cannot be
// written is an error that says which.
func TestSelfSigned_NowhereToWrite(t *testing.T) {
	if _, _, _, err := SelfSigned(filepath.Join(t.TempDir(), "none")); err == nil || !strings.HasPrefix(err.Error(), "write certificate: ") {
		t.Errorf("no directory: %v", err)
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "key.pem"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := SelfSigned(dir); err == nil || !strings.HasPrefix(err.Error(), "write certificate key: ") {
		t.Errorf("a directory in the key's place: %v", err)
	}
}

// A file without an execute bit (and, on Windows, without an .exe name) is
// refused as the binary.
func TestServerBinary_RefusesAPlainFile(t *testing.T) {
	plain := filepath.Join(t.TempDir(), "arcane-mcp.txt")
	if err := os.WriteFile(plain, []byte("text"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(ServerBinaryEnv, plain)
	if bin, err := ServerBinary(t.Context(), t.TempDir()); err == nil || !strings.Contains(err.Error(), "which is not an executable file") {
		t.Fatalf("a plain file = %q, %v", bin, err)
	}
}

// With no binary named, the server is built from the module around the working
// directory, so outside of one it is an error.
func TestServerBinary_OutsideTheModule(t *testing.T) {
	t.Setenv(ServerBinaryEnv, "")
	t.Chdir(t.TempDir())
	if bin, err := ServerBinary(t.Context(), t.TempDir()); err == nil || !strings.Contains(err.Error(), "no go.mod above") {
		t.Fatalf("outside the module = %q, %v", bin, err)
	}
}

// A working directory that is gone is an error of whatever is found from it:
// the module's root and a binary named by a relative path.
func TestServerBinary_WorkingDirectoryGone(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux only: macOS still names a working directory that was removed, and Windows does not remove one in use")
	}
	dir := filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if root, err := ModuleRoot(); err == nil || !strings.HasPrefix(err.Error(), "working directory: ") {
		t.Errorf("ModuleRoot = %q, %v", root, err)
	}
	t.Setenv(ServerBinaryEnv, "arcane-mcp")
	if bin, err := ServerBinary(t.Context(), dir); err == nil || !strings.HasPrefix(err.Error(), ServerBinaryEnv+": ") {
		t.Errorf("ServerBinary of a relative path = %q, %v", bin, err)
	}
}

// A directory the launcher cannot remove is an error of its Close. os.RemoveAll
// refuses a path that ends in "." on every platform.
func TestLauncher_Close_DirectoryThatStays(t *testing.T) {
	l := &Launcher{dir: t.TempDir() + string(filepath.Separator) + "."}
	if err := l.Close(); err == nil || !strings.HasPrefix(err.Error(), "launcher: ") {
		t.Errorf("Close = %v", err)
	}
}

// A value that does not encode has no sample, and the report goes on.
func TestSampleOf_ValueThatDoesNotEncode(t *testing.T) {
	if got := sampleOf(make(chan int)); got != "" {
		t.Errorf("sampleOf = %q, want none", got)
	}
}

// closeFails is a listener that accepts nothing and whose Close gives err.
type closeFails struct {
	net.Listener
	accepting chan struct{}
	err       error
}

func (l *closeFails) Accept() (net.Conn, error) {
	close(l.accepting)
	return l.Listener.Accept()
}

func (l *closeFails) Close() error {
	_ = l.Listener.Close()
	return l.err
}

// TestXFFProxy_CloseError: a listener that does not close is an error of the
// proxy's Close, and one that says the server is already closed is not.
func TestXFFProxy_CloseError(t *testing.T) {
	stuck := errors.New("listener stuck")
	for _, tt := range []struct {
		name     string
		err      error
		wantFail bool
	}{
		{"the listener fails", stuck, true},
		{"already closed", http.ErrServerClosed, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := guard(t)
			ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			l := &closeFails{Listener: ln, accepting: make(chan struct{}), err: tt.err}
			p := &XFFProxy{srv: &http.Server{ReadHeaderTimeout: 30 * time.Second}, tr: &http.Transport{}, done: make(chan struct{})}
			go func() {
				defer close(p.done)
				_ = p.srv.Serve(l)
			}()
			select {
			case <-l.accepting: // the server knows its listener from here on
			case <-ctx.Done():
				t.Fatal("the server does not accept")
			}
			err = p.Close()
			if tt.wantFail && (!errors.Is(err, stuck) || !strings.HasPrefix(err.Error(), "xff proxy: ")) {
				t.Errorf("Close = %v, want the listener's error", err)
			}
			if !tt.wantFail && err != nil {
				t.Errorf("Close = %v, want none", err)
			}
		})
	}
}

// Every spelling of on and off that ValidateOutputEnv takes chooses its mode,
// in any case and with spaces around it.
func TestValidateFromEnv_Spellings(t *testing.T) {
	for value, want := range map[string]bool{
		"0": false, "false": false, " Off ": false, "NO": false,
		"true": true, " On ": true, "YES": true,
	} {
		t.Setenv(ValidateOutputEnv, value)
		if got, err := validateFromEnv(); err != nil || got != want {
			t.Errorf("%q: validating %v, %v; want %v", value, got, err, want)
		}
	}
}

// TestOutputRecorder_WhatCounts: a confirmation that let the call run, or one
// that does not say whether it ran, is the action's output; a misfit met
// again on the same surface names it once; an action without an output schema
// is checked against nothing, and stays unchecked.
func TestOutputRecorder_WhatCounts(t *testing.T) {
	r := recorder(t)
	misfit := func(extra map[string]any) map[string]any {
		data := map[string]any{"items": []any{map[string]any{"id": 5}}}
		maps.Copy(data, extra)
		return data
	}
	r.Check("container.list", "individual", false, misfit(map[string]any{"confirmation": "accept", "executed": true}), "")
	r.Check("container.list", "individual", false, misfit(map[string]any{"confirmation": "accept"}), "")
	list := r.Report().Actions["container.list"]
	if list == nil || list.Checked != 2 || len(list.Violations) != 1 {
		t.Fatalf("container.list: %+v", list)
	}
	if v := list.Violations[0]; v.Count != 2 || !slices.Equal(v.Surfaces, []string{"individual"}) {
		t.Errorf("a misfit met twice on one surface: %+v", v)
	}

	bare := *r.schemas["image.list"]
	bare.OutputSchema = nil
	r.schemas["image.list"] = &bare
	r.Check("image.list", "individual", false, misfit(nil), "")
	rep := r.Report()
	if img := rep.Actions["image.list"]; img == nil || img.Schema || img.Checked != 0 || len(img.Violations) != 0 || rep.Checked != 2 {
		t.Errorf("an action without a schema: %+v of %d checked", img, rep.Checked)
	}
	if got := r.Unchecked([]string{"container.list", "image.list"}); !slices.Equal(got, []string{"image.list"}) {
		t.Errorf("Unchecked = %v, want image.list", got)
	}
}

// The fake answers a value that does not encode with 500, not with an empty
// 200.
func TestFakeWrite_ValueThatDoesNotEncode(t *testing.T) {
	rec := httptest.NewRecorder()
	if status := fakeWrite(rec, http.StatusOK, "application/json", make(chan int)); status != http.StatusInternalServerError || rec.Code != status {
		t.Errorf("status %d, answered %d; want 500", status, rec.Code)
	}
}
