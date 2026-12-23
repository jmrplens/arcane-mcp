// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build httpe2e

package httpe2e

import (
	"context"
	"maps"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// slowCall is a tools/call of container.get on the "slow" container, which
// the fake holds until Release.
func slowCall(id int) string {
	return request(id, "tools/call", `{"name":"arcane_execute_action","arguments":{"action":"container.get","params":{"containerId":"slow"}}}`)
}

// startStateless runs the binary with --http-stateless and args.
func startStateless(t *testing.T, cfg harness.ServerConfig, args ...string) *harness.Process {
	t.Helper()
	return start(t, cfg, append([]string{"--http-stateless"}, args...)...)
}

// stateless is the protocol header of a raw request on 2025-11-25 without a
// session, plus header.
func stateless(header map[string]string) map[string]string {
	out := map[string]string{"MCP-Protocol-Version": protocolVersion}
	maps.Copy(out, header)
	return out
}

// TestStateless_Handshake_CallsAndKeysPerRequest walks the stateless
// transport with plain requests on 2025-11-25: initialize answers without
// naming a session, calls need none and reach Arcane, every POST runs as
// the X-Arcane-API-Key it carries (or the server's key), a session ID from
// an earlier server is ignored rather than refused, and GET and DELETE are
// 405s with a JSON-RPC body and Allow: POST.
func TestStateless_Handshake_CallsAndKeysPerRequest(t *testing.T) {
	f := fake(t)
	p := startStateless(t, config(f))
	if !strings.Contains(p.Stderr(), "stateless=true") {
		t.Errorf("the start-up log does not say stateless:\n%s", p.Stderr())
	}

	r := do(t, http.MethodPost, p.URL, initBody(), nil)
	if r.Status != http.StatusOK || r.Header.Get("Mcp-Session-Id") != "" || r.result()["protocolVersion"] != protocolVersion {
		t.Fatalf("initialize: %d session %q: %s", r.Status, r.Header.Get("Mcp-Session-Id"), r.Body)
	}
	expectStatus(t, do(t, http.MethodPost, p.URL, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, stateless(nil)), http.StatusAccepted, "notifications/initialized")

	for i, tc := range []struct {
		name   string
		header map[string]string
		key    string
	}{
		{"the server's key", nil, testKey},
		{"alice", map[string]string{"X-Arcane-API-Key": clientKeyA}, clientKeyA},
		{"bob on the next POST", map[string]string{"X-Arcane-API-Key": clientKeyB}, clientKeyB},
		{"a stale session ID", map[string]string{"X-Arcane-API-Key": clientKeyA, "Mcp-Session-Id": "from-a-stateful-server"}, clientKeyA},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A client key is checked with /api/auth/me first (D56): only
			// the calls are compared.
			before := len(containerCalls(f))
			call := do(t, http.MethodPost, p.URL, listCall(10+i, ""), stateless(tc.header))
			if call.result() == nil || call.result()["isError"] == true || call.Header.Get("Mcp-Session-Id") != "" {
				t.Fatalf("tools/call: %d %s", call.Status, call.Body)
			}
			reqs := containerCalls(f)
			if len(reqs) != before+1 || reqs[len(reqs)-1].APIKey != tc.key {
				t.Fatalf("Arcane saw %+v, want one request with %s", reqs[before:], tc.key)
			}
		})
	}

	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		refused := do(t, method, p.URL, "", stateless(map[string]string{"Accept": "text/event-stream", "Mcp-Session-Id": "any"}))
		if refused.Status != http.StatusMethodNotAllowed || refused.errorCode() != -40500 || refused.Header.Get("Allow") != http.MethodPost ||
			!strings.Contains(refused.Body, "ARCANE_MCP_HTTP_STATELESS") {
			t.Errorf("%s: %d %v %s", method, refused.Status, refused.Header, refused.Body)
		}
	}
}

// TestStateless_SDKClient_CurrentRevision connects the SDK client, which
// speaks 2026-07-28 (no initialize, no session) to a stateless server, and
// runs a call on every surface.
func TestStateless_SDKClient_CurrentRevision(t *testing.T) {
	f := fake(t)
	for _, surface := range []string{"dynamic", "meta", "individual"} {
		t.Run(surface, func(t *testing.T) {
			cfg := config(f)
			cfg.Surface = surface
			p := startStateless(t, cfg)
			rc := connect(t, p, surface, http.Header{"X-Arcane-API-Key": {clientKeyB}})
			if id := rc.Session.ID(); id != "" {
				t.Errorf("session ID %q", id)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			res, err := rc.Call(ctx, "container.list", nil, false)
			if err != nil || res.IsError {
				t.Fatalf("container.list: %v %+v", err, res)
			}
			if reqs := f.Requests(); reqs[len(reqs)-1].APIKey != clientKeyB {
				t.Errorf("Arcane saw %+v", reqs[len(reqs)-1])
			}
		})
	}
}

// TestStateless_DestructiveConfirmation runs container.delete without
// confirm through a client that answers elicitation: on 2026-07-28 the
// question travels in an input-required result and the retried POST
// carries the answer, so the user's accept runs it; on 2025-11-25 asking
// would need a server-to-client request, which a stateless POST cannot
// carry, so the call is refused for confirm without asking.
func TestStateless_DestructiveConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version string
		asked   bool
		deleted bool
	}{
		{"2026-07-28 asks", "", true, true},
		{"2025-11-25 falls back to confirm", protocolVersion, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := fake(t)
			p := startStateless(t, config(f))
			var asked atomic.Int32
			client := mcp.NewClient(&mcp.Implementation{Name: "httpe2e", Version: "1"}, &mcp.ClientOptions{
				ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
					asked.Add(1)
					return &mcp.ElicitResult{Action: "accept"}, nil
				},
			})
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: p.URL, MaxRetries: -1}, &mcp.ClientSessionOptions{ProtocolVersion: tc.version})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cs.Close() }()
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "arcane_execute_action", Arguments: map[string]any{
				"action": "container.delete", "params": map[string]any{"containerId": "c1"},
			}})
			if err != nil {
				t.Fatal(err)
			}
			if res.IsError == tc.deleted {
				t.Errorf("isError = %v: %+v", res.IsError, res.Content)
			}
			if got := asked.Load() > 0; got != tc.asked {
				t.Errorf("asked = %v, want %v", got, tc.asked)
			}
			deleted := false
			for _, r := range f.Requests() {
				deleted = deleted || r.Method == http.MethodDelete
			}
			if deleted != tc.deleted {
				t.Errorf("deleted = %v, want %v", deleted, tc.deleted)
			}
		})
	}
}

// TestStateless_RefusalsBeforeTheEndpoint checks that the guards in front
// of the endpoint hold without sessions: the token is asked for before
// anything else (a GET without it is a 401, not a 405), a cross-site
// request is refused, and the body limit answers a JSON-RPC 413.
func TestStateless_RefusalsBeforeTheEndpoint(t *testing.T) {
	const token = "httpe2e-token"
	f := fake(t)
	cfg := config(f)
	cfg.HTTPToken = token
	p := startStateless(t, cfg, "--http-max-body-bytes", "4096")
	auth := map[string]string{"Authorization": "Bearer " + token}
	big := request(3, "tools/call", `{"name":"arcane_find_action","arguments":{"query":"`+strings.Repeat("x", 8192)+`"}}`)
	for _, tc := range []struct {
		name, method, body string
		header             map[string]string
		status, code       int
	}{
		{"GET without the token", http.MethodGet, "", map[string]string{"Accept": "text/event-stream"}, http.StatusUnauthorized, -40100},
		{"POST without the token", http.MethodPost, listCall(1, ""), stateless(nil), http.StatusUnauthorized, -40100},
		{"a cross-site POST", http.MethodPost, listCall(2, ""), stateless(map[string]string{"Authorization": "Bearer " + token, "Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}), http.StatusForbidden, -40300},
		{"an 8 KiB body over a 4 KiB limit", http.MethodPost, big, stateless(auth), http.StatusRequestEntityTooLarge, -41300},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if r := do(t, tc.method, p.URL, tc.body, tc.header); r.Status != tc.status || r.errorCode() != tc.code {
				t.Errorf("%d %s", r.Status, r.Body)
			}
		})
	}
	if n := len(f.Requests()); n != 0 {
		t.Errorf("refused requests reached Arcane (%d)", n)
	}
	if r := do(t, http.MethodPost, p.URL, listCall(4, ""), stateless(auth)); r.result() == nil || r.result()["isError"] == true {
		t.Fatalf("a call with the token: %d %s", r.Status, r.Body)
	}
}

// TestStateless_KeyCapAndConcurrency checks the limits that count requests:
// the key cap counts only requests in flight (a new key is refused while the
// only server runs a call and served once it has ended), and the
// concurrency limit refuses at once with a JSON-RPC 503.
func TestStateless_KeyCapAndConcurrency(t *testing.T) {
	f := fake(t)
	p := startStateless(t, config(f), "--http-max-api-keys", "1", "--http-max-concurrent-requests", "2")
	alice := stateless(map[string]string{"X-Arcane-API-Key": clientKeyA})
	bob := stateless(map[string]string{"X-Arcane-API-Key": clientKeyB})
	hold := func(id int) chan reply {
		got := make(chan reply, 1)
		go func() {
			r, err := send(http.MethodPost, p.URL, slowCall(id), alice)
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
		return got
	}
	first := hold(4)
	r := do(t, http.MethodPost, p.URL, listCall(5, ""), bob)
	if r.Status != http.StatusServiceUnavailable || r.errorCode() != -50300 || r.Messages[0]["id"] != float64(5) || r.Header.Get("Retry-After") == "" {
		t.Errorf("a new key while the only server runs a call: %d %s", r.Status, r.Body)
	}
	// Alice's server takes a second call (two slots); a third request finds
	// none free.
	second := hold(6)
	if r = do(t, http.MethodPost, p.URL, listCall(7, ""), alice); r.Status != http.StatusServiceUnavailable || r.errorCode() != -50300 || r.Messages[0]["id"] != float64(7) {
		t.Errorf("a call over the concurrency limit: %d %s", r.Status, r.Body)
	}
	close(f.Release)
	for _, c := range []chan reply{first, second} {
		if slow := <-c; slow.result() == nil {
			t.Fatalf("a slow call: %d %s", slow.Status, slow.Body)
		}
	}
	if r = do(t, http.MethodPost, p.URL, listCall(8, ""), bob); r.result() == nil || r.result()["isError"] == true {
		t.Fatalf("bob once alice's calls ended: %d %s", r.Status, r.Body)
	}
}
