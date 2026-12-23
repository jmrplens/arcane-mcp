// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build httpe2e

package httpe2e

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// TestHardening_SessionBoundToItsKey checks that a session answers only to
// the X-Arcane-API-Key it was opened with: another key (or none, which is the
// server's own) on its requests is refused with a JSON-RPC 403 and never
// reaches Arcane, and the session goes on for its owner.
func TestHardening_SessionBoundToItsKey(t *testing.T) {
	f := fake(t)
	p := start(t, config(f))
	alice := map[string]string{"X-Arcane-API-Key": clientKeyA}
	id := session(t, p, alice)
	// The key checks of token mode without a token (D56) are not calls:
	// count what reached Arcane outside /api/auth/.
	before := len(containerCalls(f))
	for _, tc := range []struct {
		name   string
		header map[string]string
	}{
		{"another client's key", map[string]string{"X-Arcane-API-Key": clientKeyB}},
		{"no key (the server's)", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := do(t, http.MethodPost, p.URL, listCall(5, ""), withSession(tc.header, id))
			if r.Status != http.StatusForbidden || r.errorCode() != -40300 || r.Messages[0]["id"] != float64(5) {
				t.Fatalf("a call with %s: %d %q", tc.name, r.Status, r.Body)
			}
			if strings.Contains(r.Body, clientKeyA) || strings.Contains(r.Body, clientKeyB) {
				t.Errorf("the refusal names a key: %q", r.Body)
			}
			if del := do(t, http.MethodDelete, p.URL, "", withSession(tc.header, id)); del.Status != http.StatusForbidden {
				t.Errorf("DELETE with %s: %d", tc.name, del.Status)
			}
		})
	}
	if n := len(containerCalls(f)); n != before {
		t.Errorf("refused calls reached Arcane (%d requests)", n-before)
	}
	if got := arcaneKeyOnSession(t, f, p, id, alice); got != clientKeyA {
		t.Errorf("alice's session ran as %q", got)
	}
}

// arcaneKeyOnSession calls container.list on session id and returns the key
// Arcane saw.
func arcaneKeyOnSession(t *testing.T, f *harness.FakeArcane, p *harness.Process, id string, header map[string]string) string {
	t.Helper()
	before := len(f.Requests())
	r := do(t, http.MethodPost, p.URL, listCall(9, ""), withSession(header, id))
	if res := r.result(); res == nil || res["isError"] == true {
		t.Fatalf("container.list: %d %s", r.Status, r.Body)
	}
	reqs := f.Requests()[before:]
	if len(reqs) != 1 {
		t.Fatalf("Arcane saw %+v", reqs)
	}
	return reqs[0].APIKey
}

// TestHardening_KeyCap checks ARCANE_MCP_HTTP_MAX_API_KEYS: with the cap
// reached by keys whose sessions are live, a new key is refused at once with
// a JSON-RPC 503 and Retry-After (never a hang, never another client's
// session ended), and gets in once a key's sessions are gone.
func TestHardening_KeyCap(t *testing.T) {
	f := fake(t)
	p := start(t, config(f), "--http-max-api-keys", "1")
	alice := map[string]string{"X-Arcane-API-Key": clientKeyA}
	bob := map[string]string{"X-Arcane-API-Key": clientKeyB}
	aliceID := session(t, p, alice)

	start := time.Now()
	r := do(t, http.MethodPost, p.URL, initBody(), bob)
	if r.Status != http.StatusServiceUnavailable || r.errorCode() != -50300 || r.Header.Get("Retry-After") == "" ||
		!strings.Contains(r.Body, "ARCANE_MCP_HTTP_MAX_API_KEYS") || r.Header.Get("Mcp-Session-Id") != "" {
		t.Fatalf("a second key at a cap of one: %d %v %q", r.Status, r.Header, r.Body)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("the refusal took %s", d)
	}
	// The SDK client sees the refusal as an error, not a hang.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if rc, err := harness.ConnectHTTP(ctx, p, "dynamic", http.Header{"X-Arcane-API-Key": {clientKeyB}}); err == nil {
		_ = rc.Close()
		t.Error("an SDK client got a session over the key cap")
	} else if !strings.Contains(err.Error(), "Service Unavailable") {
		t.Errorf("the SDK client's error does not say why: %v", err)
	}
	if got := arcaneKeyOnSession(t, f, p, aliceID, alice); got != clientKeyA {
		t.Fatalf("alice's session after the refusal ran as %q", got)
	}
	if del := do(t, http.MethodDelete, p.URL, "", withSession(alice, aliceID)); del.Status != http.StatusNoContent {
		t.Fatalf("DELETE: %d", del.Status)
	}
	bobID := session(t, p, bob)
	if got := arcaneKeyOnSession(t, f, p, bobID, bob); got != clientKeyB {
		t.Fatalf("bob ran as %q", got)
	}
}

// TestHardening_IdleKeyTimeoutKeepsLiveSessions checks that the idle sweep
// of ARCANE_MCP_HTTP_API_KEY_IDLE_TIMEOUT never reclaims the server of a key
// with a live session, however long the session has been idle, and does
// reclaim it once the session is gone. The SDK would go on serving the
// session either way, so what is observed is the pool's own debug log.
func TestHardening_IdleKeyTimeoutKeepsLiveSessions(t *testing.T) {
	const reclaimed = "reclaimed an unused Arcane key's server"
	f := fake(t)
	cfg := config(f)
	cfg.LogLevel = "debug"
	p := start(t, cfg, "--http-api-key-idle-timeout", "100ms")
	alice := map[string]string{"X-Arcane-API-Key": clientKeyA}
	id := session(t, p, alice)
	time.Sleep(800 * time.Millisecond) // several sweeps
	if strings.Contains(p.Stderr(), reclaimed) {
		t.Fatalf("the sweep reclaimed a server with a live session:\n%s", p.Stderr())
	}
	if got := arcaneKeyOnSession(t, f, p, id, alice); got != clientKeyA {
		t.Fatalf("after the sweeps: %q", got)
	}
	if del := do(t, http.MethodDelete, p.URL, "", withSession(alice, id)); del.Status != http.StatusNoContent {
		t.Fatalf("DELETE: %d", del.Status)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(p.Stderr(), reclaimed) {
		if time.Now().After(deadline) {
			t.Fatalf("the server of a key without sessions was never reclaimed:\n%s", p.Stderr())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestHardening_UnauthenticatedBodyNotRead checks the refusals made before
// authentication: with a token configured, a client without it that stalls
// its body, or announces a huge one, gets its 401 at once; the server never
// waits for, or buffers, the body.
func TestHardening_UnauthenticatedBodyNotRead(t *testing.T) {
	f := fake(t)
	cfg := config(f)
	cfg.HTTPToken = "hardening-token"
	p := start(t, cfg)
	addr := strings.TrimPrefix(p.Base, "http://")
	for _, length := range []int{1000, 1 << 30} {
		conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		begin := time.Now()
		_, _ = fmt.Fprintf(conn, "POST /mcp HTTP/1.1\r\nHost: %s\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n{\"jsonrpc\":", addr, length)
		line, err := bufio.NewReader(conn).ReadString('\n')
		took := time.Since(begin)
		_ = conn.Close()
		if err != nil || !strings.Contains(line, " 401 ") || took > time.Second {
			t.Errorf("Content-Length %d, body stalled: %q %v after %s", length, line, err, took)
		}
	}
}

// TestHardening_AllowedHosts checks ARCANE_MCP_HTTP_ALLOWED_HOSTS: /mcp
// answers only the listed Host (any port), refuses another with a JSON-RPC
// 403, and the probes stay open.
func TestHardening_AllowedHosts(t *testing.T) {
	f := fake(t)
	p := start(t, config(f), "--http-allowed-hosts", "mcp.internal")
	if r := do(t, http.MethodPost, p.URL, initBody(), map[string]string{"Host": "mcp.internal:8080"}); r.Status != http.StatusOK {
		t.Errorf("an allowed host: %d %q", r.Status, r.Body)
	}
	for _, host := range []string{strings.TrimPrefix(p.Base, "http://"), "localhost", "evil.example"} {
		r := do(t, http.MethodPost, p.URL, initBody(), map[string]string{"Host": host})
		if r.Status != http.StatusForbidden || r.errorCode() != -40300 || !strings.Contains(r.Body, "ARCANE_MCP_HTTP_ALLOWED_HOSTS") {
			t.Errorf("Host %s: %d %q", host, r.Status, r.Body)
		}
	}
	if r := do(t, http.MethodGet, p.Base+"/healthz", "", nil); r.Status != http.StatusOK {
		t.Errorf("/healthz: %d", r.Status)
	}
}

// TestHardening_SessionIdleTimeout checks ARCANE_MCP_HTTP_SESSION_IDLE_TIMEOUT:
// a session without requests is closed, and a client then gets the 404 that
// tells it to initialize again.
func TestHardening_SessionIdleTimeout(t *testing.T) {
	f := fake(t)
	p := start(t, config(f), "--http-session-idle-timeout", "300ms")
	id := session(t, p, nil)
	time.Sleep(time.Second)
	if r := do(t, http.MethodPost, p.URL, listCall(2, ""), withSession(nil, id)); r.Status != http.StatusNotFound {
		t.Fatalf("a call on an idle-closed session: %d %q", r.Status, r.Body)
	}
	session(t, p, nil)
}

// TestHardening_SessionCap checks ARCANE_MCP_HTTP_MAX_SESSIONS.
func TestHardening_SessionCap(t *testing.T) {
	f := fake(t)
	p := start(t, config(f), "--http-max-sessions", "2")
	first := session(t, p, nil)
	session(t, p, map[string]string{"X-Arcane-API-Key": clientKeyA})
	r := do(t, http.MethodPost, p.URL, initBody(), nil)
	if r.Status != http.StatusServiceUnavailable || r.errorCode() != -50300 || !strings.Contains(r.Body, "ARCANE_MCP_HTTP_MAX_SESSIONS") {
		t.Fatalf("a third session: %d %q", r.Status, r.Body)
	}
	if del := do(t, http.MethodDelete, p.URL, "", withSession(nil, first)); del.Status != http.StatusNoContent {
		t.Fatalf("DELETE: %d", del.Status)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		r = do(t, http.MethodPost, p.URL, initBody(), nil)
		if r.Status == http.StatusOK {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no room after a DELETE: %d %q", r.Status, r.Body)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestHardening_ConcurrencyLimit checks ARCANE_MCP_HTTP_MAX_CONCURRENT_REQUESTS:
// with the only slot held by a call waiting on Arcane, another call is
// refused at once with a JSON-RPC 503, and served once the slot is free.
func TestHardening_ConcurrencyLimit(t *testing.T) {
	f := fake(t)
	p := start(t, config(f), "--http-max-concurrent-requests", "1")
	id := session(t, p, nil)
	got := make(chan reply, 1)
	go func() {
		r, err := send(http.MethodPost, p.URL,
			request(2, "tools/call", `{"name":"arcane_execute_action","arguments":{"action":"container.get","params":{"containerId":"slow"}}}`),
			withSession(nil, id))
		if err != nil {
			t.Error(err)
		}
		got <- r
	}()
	select {
	case <-f.Entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the slow call never reached Arcane")
	}
	r := do(t, http.MethodPost, p.URL, listCall(3, ""), withSession(nil, id))
	if r.Status != http.StatusServiceUnavailable || r.errorCode() != -50300 || r.Messages[0]["id"] != float64(3) {
		t.Fatalf("a call over the limit: %d %q", r.Status, r.Body)
	}
	close(f.Release)
	if slow := <-got; slow.result() == nil {
		t.Fatalf("the slow call: %d %q", slow.Status, slow.Body)
	}
	if r = do(t, http.MethodPost, p.URL, listCall(4, ""), withSession(nil, id)); r.result() == nil {
		t.Fatalf("a call after the slot freed: %d %q", r.Status, r.Body)
	}
}

// TestHardening_BodyLimit checks ARCANE_MCP_HTTP_MAX_BODY_BYTES: a larger
// body is refused with a JSON-RPC 413, and the session goes on.
func TestHardening_BodyLimit(t *testing.T) {
	f := fake(t)
	p := start(t, config(f), "--http-max-body-bytes", "4096")
	id := session(t, p, nil)
	big := request(2, "tools/call", `{"name":"arcane_find_action","arguments":{"query":"`+strings.Repeat("x", 8192)+`"}}`)
	r := do(t, http.MethodPost, p.URL, big, withSession(nil, id))
	if r.Status != http.StatusRequestEntityTooLarge || r.errorCode() != -41300 {
		t.Fatalf("an 8 KiB body over a 4 KiB limit: %d %q", r.Status, r.Body)
	}
	if r = do(t, http.MethodPost, p.URL, listCall(3, ""), withSession(nil, id)); r.result() == nil {
		t.Fatalf("the session after the refusal: %d %q", r.Status, r.Body)
	}
}
