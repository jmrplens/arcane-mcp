// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build httpe2e

package httpe2e

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// waitExit waits for p to exit within d and returns how long it took.
func waitExit(t *testing.T, done <-chan struct{}, d time.Duration, stderr func() string) time.Duration {
	t.Helper()
	start := time.Now()
	select {
	case <-done:
		return time.Since(start)
	case <-time.After(d):
		t.Fatalf("still running %s after %s; stderr:\n%s", d, harness.TerminationSignalName, stderr())
		return 0
	}
}

// dropSpareConnections closes the test client's connections that carry no
// request. Go's transport can dial a connection for a request and then hand
// the request a connection that came back to its pool first: the new one
// stays in the pool without ever sending a byte. net/http's Shutdown waits
// for such a connection (StateNew) until 5 seconds after it was accepted,
// in case its first request is on the way (golang/go#22682), so the exit
// times below would measure that wait rather than the server's own. That
// wait is pinned by TestShutdown_ASilentConnection_IsWaitedForAtMostNetHTTPsGrace.
// Every client in these tests goes through http.DefaultTransport.
func dropSpareConnections(t *testing.T) {
	t.Helper()
	tr, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		t.Fatalf("http.DefaultTransport is a %T", http.DefaultTransport)
	}
	tr.CloseIdleConnections()
}

// TestShutdown_Idle checks SIGTERM on a server no client is connected to:
// a prompt exit with status 0.
func TestShutdown_Idle(t *testing.T) {
	f := fake(t)
	p := start(t, config(f))
	if err := p.Terminate(); err != nil {
		t.Fatal(err)
	}
	waitExit(t, p.Done(), stopGrace, p.Stderr)
	if code := p.ExitCode(); code != 0 {
		t.Errorf("exit code %d; stderr:\n%s", code, p.Stderr())
	}
}

// TestShutdown_WithAConnectedClient checks SIGTERM while an SDK client holds
// a session. The SDK client keeps the session's GET event stream open, as
// any Streamable HTTP client may; shutdown must not wait for that idle
// stream to end on its own.
func TestShutdown_WithAConnectedClient(t *testing.T) {
	f := fake(t)
	p := start(t, config(f))
	rc := connect(t, p, "dynamic", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if res, err := rc.Call(ctx, "container.list", nil, false); err != nil || res.IsError {
		t.Fatalf("container.list: %v %+v", err, res)
	}
	dropSpareConnections(t)
	if err := p.Terminate(); err != nil {
		t.Fatal(err)
	}
	took := waitExit(t, p.Done(), 15*time.Second, p.Stderr)
	if code := p.ExitCode(); code != 0 || took > stopGrace {
		t.Errorf("exit code %d after %s with a client connected (want 0 within %s); stderr:\n%s", code, took.Round(time.Millisecond), stopGrace, p.Stderr())
	}
}

// TestShutdown_DrainsARequestInFlight checks graceful shutdown: SIGTERM
// while a tools/call waits on Arcane stops new connections at once, lets the
// call finish and deliver its answer, then exits with status 0.
func TestShutdown_DrainsARequestInFlight(t *testing.T) {
	f := fake(t)
	p := start(t, config(f))
	id := session(t, p, nil)

	type answer struct {
		r   reply
		err error
	}
	got := make(chan answer, 1)
	go func() {
		r, err := send(http.MethodPost, p.URL,
			request(2, "tools/call", `{"name":"arcane_execute_action","arguments":{"action":"container.get","params":{"containerId":"slow"}}}`),
			withSession(nil, id))
		got <- answer{r: r, err: err}
	}()
	select {
	case <-f.Entered:
	case <-time.After(10 * time.Second):
		t.Fatalf("the call never reached Arcane; stderr:\n%s", p.Stderr())
	}
	// The call holds its own connection, so this closes only the spare
	// ones (and any that comes back to the pool before the next request).
	dropSpareConnections(t)
	if err := p.Terminate(); err != nil {
		t.Fatal(err)
	}
	// New connections are refused while the call drains.
	deadline := time.Now().Add(3 * time.Second)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, p.Base+"/healthz", http.NoBody)
		resp, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(req)
		cancel()
		if err != nil {
			break
		}
		_ = resp.Body.Close()
		if time.Now().After(deadline) {
			t.Fatalf("the server still accepts connections 3s after %s", harness.TerminationSignalName)
		}
		time.Sleep(50 * time.Millisecond)
	}
	select {
	case <-p.Done():
		t.Fatalf("the server exited before the call in flight finished; stderr:\n%s", p.Stderr())
	default:
	}
	close(f.Release)
	a := <-got
	if a.err != nil {
		t.Fatalf("the call in flight: %v", a.err)
	}
	if res := a.r.result(); a.r.Status != http.StatusOK || res == nil || res["isError"] == true {
		t.Errorf("the call in flight answered %d %s", a.r.Status, a.r.Body)
	}
	waitExit(t, p.Done(), stopGrace, p.Stderr)
	if code := p.ExitCode(); code != 0 {
		t.Errorf("exit code %d; stderr:\n%s", code, p.Stderr())
	}
}

// TestShutdown_ASilentConnection_IsWaitedForAtMostNetHTTPsGrace checks
// SIGTERM while a client holds a connection on which it never sent a
// request (a spare connection of a client's pool, see
// dropSpareConnections): net/http's Shutdown waits for it until about 5
// seconds after it was accepted (to the second, plus its last poll), and the
// server's 10-second shutdown budget covers that, so the exit is still clean.
func TestShutdown_ASilentConnection_IsWaitedForAtMostNetHTTPsGrace(t *testing.T) {
	f := fake(t)
	p := start(t, config(f))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", strings.TrimPrefix(p.Base, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	// The server has accepted it once /healthz, on a later connection, answers.
	if r := do(t, http.MethodGet, p.Base+"/healthz", "", nil); r.Status != http.StatusOK {
		t.Fatalf("/healthz: %d", r.Status)
	}
	if err = p.Terminate(); err != nil {
		t.Fatal(err)
	}
	took := waitExit(t, p.Done(), 15*time.Second, p.Stderr)
	t.Logf("exited %s after %s", took.Round(time.Millisecond), harness.TerminationSignalName)
	if code := p.ExitCode(); code != 0 {
		t.Errorf("exit code %d with a silent connection open; stderr:\n%s", code, p.Stderr())
	}
}
