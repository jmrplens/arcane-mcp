// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build stdioe2e

// harness_test.go builds the binary once, starts it per test with an
// environment of its own, and speaks to it either through the SDK client
// (harness.ConnectStdio) or line by line (rawSession), when what is under
// test is the byte stream itself.
package stdioe2e

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// testKey is the API key the fake Arcane accepts.
const testKey = "arc_stdioe2e_key"

// waitExit bounds how long the server may take to leave after stdin closes
// or a signal arrives.
const waitExit = 10 * time.Second

var binary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "arcane-mcp-stdioe2e-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "stdioe2e:", err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	binary, err = harness.ServerBinary(ctx, dir)
	cancel()
	if err != nil {
		_ = os.RemoveAll(dir)
		fmt.Fprintln(os.Stderr, "stdioe2e:", err)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// fake starts a fake Arcane for the test.
func fake(t *testing.T) *harness.FakeArcane {
	t.Helper()
	f := harness.NewFakeArcane(testKey)
	t.Cleanup(func() {
		select {
		case <-f.Release:
		default:
			close(f.Release)
		}
		f.Close()
	})
	return f
}

// config is the minimal valid stdio configuration against f.
func config(f *harness.FakeArcane) harness.ServerConfig {
	return harness.ServerConfig{ArcaneURL: f.URL, APIKey: testKey}
}

// connect starts the binary in a fresh directory and returns an SDK client
// session on it; the test's cleanup closes stdin and requires a clean exit.
func connect(t *testing.T, cfg harness.ServerConfig, args ...string) *harness.RemoteCaller {
	t.Helper()
	return connectIn(t, t.TempDir(), cfg, args...)
}

func connectIn(t *testing.T, dir string, cfg harness.ServerConfig, args ...string) *harness.RemoteCaller {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rc, err := harness.ConnectStdio(ctx, binary, dir, cfg, args...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := rc.Close(); closeErr != nil {
			t.Errorf("server did not leave cleanly on stdin EOF: %v", closeErr)
		}
	})
	return rc
}

// call runs id through c and fails on a protocol error.
func call(t *testing.T, c *surfacecall.Caller, id string, params map[string]any, confirm bool) *surfacecall.Result {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := c.Call(ctx, id, params, confirm)
	if err != nil {
		t.Fatalf("%s: protocol error: %v", id, err)
	}
	return res
}

// rawSession is the binary with its pipes in the test's hands.
type rawSession struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	lines  chan string
	stderr *harness.SyncBuffer
	done   chan struct{}
	err    error
}

// startRaw starts the binary in dir with cfg and reads its stdout line by
// line. The cleanup kills it if a test left it running.
func startRaw(t *testing.T, dir string, cfg harness.ServerConfig) *rawSession {
	t.Helper()
	cmd := exec.Command(binary) //nolint:noctx // the binary under test; the cleanup kills it
	cmd.Dir = dir
	cmd.Env = cfg.Environ()
	harness.DieWithParent(cmd)
	s := &rawSession{cmd: cmd, lines: make(chan string, 64), stderr: &harness.SyncBuffer{}, done: make(chan struct{})}
	cmd.Stderr = s.stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	s.stdin = stdin
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
		for sc.Scan() {
			s.lines <- sc.Text()
		}
		close(s.lines)
		s.err = cmd.Wait()
		close(s.done)
	}()
	t.Cleanup(func() {
		select {
		case <-s.done:
		default:
			_ = cmd.Process.Kill()
			<-s.done
		}
	})
	return s
}

// send writes one JSON-RPC message (a line).
func (s *rawSession) send(t *testing.T, msg string) {
	t.Helper()
	if _, err := io.WriteString(s.stdin, msg+"\n"); err != nil {
		t.Fatalf("write to stdin: %v; stderr:\n%s", err, s.stderr.String())
	}
}

// read returns the next stdout line, which must be one JSON-RPC 2.0 message.
func (s *rawSession) read(t *testing.T, timeout time.Duration) map[string]any {
	t.Helper()
	select {
	case line, ok := <-s.lines:
		if !ok {
			t.Fatalf("stdout closed; the process exited (%v); stderr:\n%s", s.err, s.stderr.String())
		}
		var msg map[string]any
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			t.Fatalf("stdout carried a line that is not JSON: %q (%v)", line, err)
		}
		if msg["jsonrpc"] != "2.0" {
			t.Fatalf("stdout carried a message that is not JSON-RPC 2.0: %q", line)
		}
		return msg
	case <-time.After(timeout):
		t.Fatalf("no message on stdout within %s; stderr:\n%s", timeout, s.stderr.String())
		return nil
	}
}

// call sends a request and returns the response with its id, skipping (and
// checking) whatever notifications come first.
func (s *rawSession) call(t *testing.T, id int, method, params string) map[string]any {
	t.Helper()
	s.send(t, request(id, method, params))
	for {
		msg := s.read(t, 30*time.Second)
		if got, ok := msg["id"].(float64); ok && int(got) == id {
			return msg
		}
	}
}

// initialize performs the handshake at version.
func (s *rawSession) initialize(t *testing.T, version string) map[string]any {
	t.Helper()
	resp := s.call(t, 1, "initialize", fmt.Sprintf(`{"protocolVersion":%q,"capabilities":{},"clientInfo":{"name":"stdioe2e","version":"1"}}`, version))
	s.send(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	return resp
}

// closeStdin ends the client's side of the stream.
func (s *rawSession) closeStdin(t *testing.T) {
	t.Helper()
	if err := s.stdin.Close(); err != nil {
		t.Fatalf("close stdin: %v", err)
	}
}

// wait returns the exit code once the process leaves, failing after waitExit.
// Everything left on stdout must still be JSON-RPC.
func (s *rawSession) wait(t *testing.T) int {
	t.Helper()
	timeout := waitExit
	deadline := time.After(timeout)
	for {
		select {
		case line, ok := <-s.lines:
			if !ok {
				select {
				case <-s.done:
				case <-deadline:
					t.Fatalf("stdout closed but the process did not exit within %s", timeout)
				}
				return exitCode(s.err)
			}
			var msg map[string]any
			if err := json.Unmarshal([]byte(line), &msg); err != nil {
				t.Errorf("stdout carried a line that is not JSON: %q", line)
			}
		case <-deadline:
			t.Fatalf("process still running %s later; stderr:\n%s", timeout, s.stderr.String())
		}
	}
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	if ee, ok := errors.AsType[*exec.ExitError](err); ok {
		return ee.ExitCode()
	}
	return -1
}

func request(id int, method, params string) string {
	if params == "" {
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q}`, id, method)
	}
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q,"params":%s}`, id, method, params)
}

// runOnce runs the binary to completion in dir with env and args and
// returns stdout, stderr and the exit code. stdin is empty.
func runOnce(t *testing.T, dir string, cfg harness.ServerConfig, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = dir
	cmd.Env = cfg.Environ()
	harness.DieWithParent(cmd)
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("%v did not finish within 30s; stderr:\n%s", args, errb.String())
	}
	return out.String(), errb.String(), exitCode(err)
}

// waitForStderr polls until stderr contains substr.
func waitForStderr(t *testing.T, stderr func() string, substr string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		s := stderr()
		if strings.Contains(s, substr) {
			return s
		}
		if time.Now().After(deadline) {
			t.Fatalf("stderr never contained %q within %s:\n%s", substr, timeout, s)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// arcaneCalls returns the fake's requests other than login and refresh.
func arcaneCalls(f *harness.FakeArcane) []harness.FakeRequest {
	var out []harness.FakeRequest
	for _, r := range f.Requests() {
		if !strings.HasPrefix(r.Path, "/api/auth/") {
			out = append(out, r)
		}
	}
	return out
}
