// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"
	"time"
)

// slowRate is a rate limit that refills nothing within a test.
const slowRate = 0.001

func TestHTTPHandler_RateLimit_PerKeyRequestsOnly(t *testing.T) {
	b := newTestBackend()
	_, url := newTestHandler(t, b, HTTPOptions{RateLimitRPS: slowRate, RateLimitBurst: 2})
	alice := keyHeader("alice")
	// initialize is the first request; notifications/initialized is not
	// counted.
	sid := open(t, url, alice)
	if text, a := whoami(t, url, sid, alice); text != "alice" {
		t.Fatalf("second request: %d %q", a.status, a.body)
	}
	_, a := whoami(t, url, sid, alice)
	if a.status != http.StatusTooManyRequests || a.errorCode(t) != -42900 || a.rpc(t)["id"] != float64(7) {
		t.Fatalf("third request: %d %q", a.status, a.body)
	}
	if ra := a.header.Get("Retry-After"); ra == "" || ra == "0" {
		t.Fatalf("Retry-After = %q", ra)
	}
	// A notification still goes through, so the session is not broken.
	if n := send(t, http.MethodPost, url, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":99}}`, on(alice, sid)); n.status != http.StatusAccepted {
		t.Fatalf("notification: %d %q", n.status, n.body)
	}
	// Other keys have their own bucket.
	bob := keyHeader("bob")
	bsid := open(t, url, bob)
	if text, ab := whoami(t, url, bsid, bob); text != "bob" {
		t.Fatalf("another key: %d %q", ab.status, ab.body)
	}
	// Refusals made before the key's server (no credential) spend nothing.
	if r := send(t, http.MethodPost, url, initBody(1), keyHeader("")); r.status != http.StatusBadRequest {
		t.Fatalf("no credential: %d", r.status)
	}
}

// TestHTTPHandler_RateLimit_OpeningASession: initialize spends the budget
// too, and one over it is refused without opening a session or keeping its
// place.
func TestHTTPHandler_RateLimit_OpeningASession(t *testing.T) {
	b := newTestBackend()
	_, url := newTestHandler(t, b, HTTPOptions{RateLimitRPS: slowRate, RateLimitBurst: 1, MaxSessions: 2})
	open(t, url, keyHeader("alice"))
	for range 2 {
		a := send(t, http.MethodPost, url, initBody(2), keyHeader("alice"))
		if a.status != http.StatusTooManyRequests || a.errorCode(t) != -42900 || a.header.Get("Mcp-Session-Id") != "" {
			t.Fatalf("an initialize over the rate: %d %q", a.status, a.body)
		}
	}
	// The second of the two sessions is still free.
	open(t, url, keyHeader("bob"))
}

func TestHTTPHandler_RateLimit_Stateless(t *testing.T) {
	b := newTestBackend()
	_, url := newTestHandler(t, b, HTTPOptions{Stateless: true, RateLimitRPS: slowRate, RateLimitBurst: 1})
	if text := resultText(t, statelessCall(t, url, 1, "whoami", keyHeader("alice"))); text != "alice" {
		t.Fatalf("first call: %q", text)
	}
	a := statelessCall(t, url, 2, "whoami", keyHeader("alice"))
	if a.status != http.StatusTooManyRequests || a.errorCode(t) != -42900 || a.rpc(t)["id"] != float64(2) {
		t.Fatalf("second call: %d %q", a.status, a.body)
	}
	if text := resultText(t, statelessCall(t, url, 3, "whoami", keyHeader("bob"))); text != "bob" {
		t.Fatalf("another key: %q", text)
	}
}

func TestHTTPHandler_RateLimit_RefillsAtTheRate(t *testing.T) {
	b := newTestBackend()
	_, url := newTestHandler(t, b, HTTPOptions{Stateless: true, RateLimitRPS: 20, RateLimitBurst: 1})
	statelessCall(t, url, 1, "whoami", keyHeader("alice"))
	time.Sleep(60 * time.Millisecond)
	if resultText(t, statelessCall(t, url, 2, "whoami", keyHeader("alice"))) != "alice" {
		t.Fatal("no token after the refill time")
	}
}

// TestHTTPHandler_RateLimit_LargeBody: a body past the probe counts as a
// request, is refused without reading the rest, and the connection closes.
func TestHTTPHandler_RateLimit_LargeBody(t *testing.T) {
	b := newTestBackend()
	h, url := newTestHandler(t, b, HTTPOptions{Stateless: true, RateLimitRPS: slowRate, RateLimitBurst: 1})
	statelessCall(t, url, 1, "whoami", keyHeader("alice"))
	big := `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"whoami","arguments":{"pad":"` + strings.Repeat("x", 2*maxIDProbeBytes) + `"}}}`
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader(big))
	r.Header.Set(CallerHeader, "alice")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Set("MCP-Protocol-Version", protocolVersion)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	a := answer{status: w.Code, header: w.Header(), body: w.Body.String()}
	if a.status != http.StatusTooManyRequests || a.errorCode(t) != -42900 || a.rpc(t)["id"] != nil {
		t.Fatalf("large body: %d %q", a.status, a.body)
	}
	if a.header.Get("Connection") != "close" {
		t.Fatal("the connection is kept with an unread body")
	}
}

func TestHTTPHandler_RateLimit_OffByDefault(t *testing.T) {
	b := newTestBackend()
	h, url := newTestHandler(t, b, HTTPOptions{Stateless: true})
	for i := range 50 {
		if resultText(t, statelessCall(t, url, i, "whoami", keyHeader("alice"))) != "alice" {
			t.Fatalf("call %d refused", i)
		}
	}
	if h.rates != nil {
		t.Fatal("a limiter without a rate")
	}
}

func TestPeekRequests_KeepsTheBodyAndCountsRequests(t *testing.T) {
	h := &HTTPHandler{opts: HTTPOptions{MaxBodyBytes: 64 << 10}}
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	big := `[` + strings.Repeat(ping+`,`, 200) + `{"jsonrpc":"2.0","method":"notifications/initialized"}]`
	disguised := `[` + strings.Repeat(`{"jsonrpc":"2.0","id":1,"method":"ping","Method":""},{"jsonrpc":"2.0","id":2,"method":"ping","ID":null},`, 2) + ping + `]`
	for _, tt := range []struct {
		name, body string
		requests   int
		unparsed   bool
	}{
		{"a request", ping, 1, false},
		{"a notification", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, 0, false},
		{"a response", `{"jsonrpc":"2.0","id":1,"result":{}}`, 0, false},
		{"not JSON-RPC", `hello`, 1, false},
		{"empty", ``, 1, false},
		{"too large to tell", `{"jsonrpc":"2.0","method":"x","params":"` + strings.Repeat("y", maxIDProbeBytes) + `"}`, 1, false},
		{"a request with trailing data", ping + ` {"jsonrpc":"2.0","method":"x"}`, 1, false},
		{"a notification with trailing data", `{"jsonrpc":"2.0","method":"notifications/initialized"} x`, 0, false},
		{"a batch", ` [{"jsonrpc":"2.0","id":1,"method":"ping"},{"jsonrpc":"2.0","id":"b","method":"tools/list"},{"jsonrpc":"2.0","method":"notifications/initialized"},{"jsonrpc":"2.0","id":3,"result":{}},5]`, 3, false},
		{"a batch past the probe", big, 200, false},
		{"a batch with keys spelled in another case", disguised, 5, false},
		{"a batch with trailing data", `[` + ping + `,` + ping + `] x`, 2, false},
		{"a batch after a probe's worth of blanks", strings.Repeat(" ", 5000) + `[` + ping + `,` + ping + `,` + ping + `]`, 3, false},
		{"a request after a probe's worth of blanks", strings.Repeat("\n", 5000) + ping, 1, false},
		{"only blanks", strings.Repeat(" ", 9000), 1, false},
		{"a batch past the body cap", `[` + strings.Repeat(" ", 64<<10) + `]`, 1, false},
		{"blanks past the body cap", strings.Repeat(" ", 64<<10+100) + ping, 1, false},
		{"a message the SDK cannot decode", `{"jsonrpc":"2.0","id":1,"method":5}`, 1, false},
		{"a broken batch", `[{"jsonrpc":`, 0, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader(tt.body))
			n, parsed := h.peekRequests(r)
			if n != tt.requests || parsed == tt.unparsed {
				t.Fatalf("requests = %d (parsed %v), want %d (parsed %v)", n, parsed, tt.requests, !tt.unparsed)
			}
			got, err := io.ReadAll(r.Body)
			if err != nil || !bytes.Equal(got, []byte(tt.body)) {
				t.Fatalf("body after the peek: %d bytes, %v", len(got), err)
			}
			if err = r.Body.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestHTTPHandler_RateLimit_BatchesCannotHideRequests replays the bypasses
// of a count that read batches unlike the SDK: field names in another case,
// data after the batch, blanks before it. Each batch of 20 calls must be
// refused with a burst of 1, and a broken batch refused as a parse error.
func TestHTTPHandler_RateLimit_BatchesCannotHideRequests(t *testing.T) {
	b := newTestBackend()
	_, url := newTestHandler(t, b, HTTPOptions{Stateless: true, RateLimitRPS: slowRate, RateLimitBurst: 1})
	alice := map[string]string{CallerHeader: "alice", "MCP-Protocol-Version": "2025-03-26"}
	disguise := func(extra string) string {
		calls := make([]string, 20)
		for i := range calls {
			calls[i] = strings.TrimSuffix(toolCall(i+1, "whoami"), "}") + extra + "}"
		}
		return "[" + strings.Join(calls, ",") + "]"
	}
	for name, body := range map[string]string{
		"Method":   disguise(`,"Method":""`),
		"ID":       disguise(`,"ID":null`),
		"trailing": batchOf(20) + ` x`,
		"blanks":   strings.Repeat(" ", 5000) + batchOf(20),
	} {
		if a := send(t, http.MethodPost, url, body, alice); a.status != http.StatusTooManyRequests || a.errorCode(t) != -42900 {
			t.Errorf("%s: %d %.200q", name, a.status, a.body)
		}
	}
	if a := send(t, http.MethodPost, url, `[{"jsonrpc":`, alice); a.status != http.StatusBadRequest || a.errorCode(t) != codeParseError {
		t.Errorf("a broken batch: %d %q", a.status, a.body)
	}
}

// batchOf is a batch of n tools/call of whoami.
func batchOf(n int) string {
	calls := make([]string, n)
	for i := range calls {
		calls[i] = toolCall(i+1, "whoami")
	}
	return "[" + strings.Join(calls, ",") + "]"
}

// TestHTTPHandler_RateLimit_BatchSpendsOnePerRequest: on a revision that
// allows batches (2025-03-26), a batch spends one token per request and is
// refused whole when they are not there.
func TestHTTPHandler_RateLimit_BatchSpendsOnePerRequest(t *testing.T) {
	b := newTestBackend()
	_, url := newTestHandler(t, b, HTTPOptions{Stateless: true, RateLimitRPS: slowRate, RateLimitBurst: 3})
	alice := map[string]string{CallerHeader: "alice", "MCP-Protocol-Version": "2025-03-26"}
	a := send(t, http.MethodPost, url, batchOf(20), alice)
	if a.status != http.StatusTooManyRequests || !strings.Contains(a.body, "-42900") || !strings.Contains(a.body, "batch holds more requests") {
		t.Fatalf("a batch past the burst: %d %q", a.status, a.body)
	}
	if a = send(t, http.MethodPost, url, batchOf(2), alice); a.status != http.StatusOK {
		t.Fatalf("a batch within the burst: %d %q", a.status, a.body)
	}
	a = send(t, http.MethodPost, url, batchOf(2), alice)
	if a.status != http.StatusTooManyRequests || a.header.Get("Retry-After") == "" {
		t.Fatalf("two more with one token left: %d %q", a.status, a.body)
	}
	if text := resultText(t, send(t, http.MethodPost, url, toolCall(9, "whoami"), alice)); text != "alice" {
		t.Fatalf("the last token: %q", text)
	}
}

// TestHTTPHandler_RateLimit_SurvivesTheKeysServer: reclaiming a key's server
// to make room for others does not give it a new bucket.
func TestHTTPHandler_RateLimit_SurvivesTheKeysServer(t *testing.T) {
	b := newTestBackend()
	h, url := newTestHandler(t, b, HTTPOptions{Stateless: true, MaxAPIKeys: 2, RateLimitRPS: slowRate, RateLimitBurst: 1})
	statelessCall(t, url, 1, "whoami", keyHeader("alice"))
	if a := statelessCall(t, url, 2, "whoami", keyHeader("alice")); a.status != http.StatusTooManyRequests {
		t.Fatalf("alice past her burst: %d", a.status)
	}
	for _, junk := range []string{"junk1", "junk2"} {
		if text := resultText(t, statelessCall(t, url, 3, "whoami", keyHeader(junk))); text != junk {
			t.Fatalf("%s: %q", junk, text)
		}
	}
	if h.pool.holds(keyID("alice")) {
		t.Fatal("alice's server was not reclaimed: the test proves nothing")
	}
	if a := statelessCall(t, url, 4, "whoami", keyHeader("alice")); a.status != http.StatusTooManyRequests {
		t.Fatalf("alice after her server was reclaimed: %d %q", a.status, a.body)
	}
}

func TestKeyRates_Bounded(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	k := newKeyRates(1, 2)
	k.now = clock.now
	for i := range maxRateBuckets {
		k.reserve(strconv.Itoa(i), 1)
	}
	// "0" is spent further: it must not be the one dropped.
	k.reserve("0", 1)
	k.reserve("new", 1)
	if k.size() != maxRateBuckets {
		t.Fatalf("size = %d", k.size())
	}
	if _, ok := k.reserve("0", 1); ok {
		t.Fatal("the emptiest bucket was dropped to make room")
	}
	clock.advance(2 * time.Second)
	k.reserve("newer", 1)
	if k.size() != 1 {
		t.Fatalf("size = %d, want every refilled bucket dropped", k.size())
	}
	if newKeyRates(0, 5) != nil {
		t.Fatal("a limiter without a rate")
	}
}

// gatedHandler serves an apikey-mode gate (accepting alice and bob) in front
// of an HTTPHandler that has a configured key and login of its own.
func gatedHandler(t *testing.T, stateless bool) (b *testBackend, url string) {
	t.Helper()
	b = newTestBackend()
	h := NewHTTPHandler(HTTPOptions{NewServer: b.build, DefaultKey: "operator", HasLogin: true, Stateless: stateless})
	v := newFakeVerifier("alice", "bob")
	gate, err := NewAuthGate(AuthOptions{Mode: AuthModeAPIKey, Verify: v.verify, CacheTTL: time.Minute}, h)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(gate)
	t.Cleanup(func() {
		close(b.release)
		h.Close()
		srv.Close()
	})
	return b, srv.URL
}

// checkNoConfiguredCredential fails when b built a server for the
// configured key or login.
func checkNoConfiguredCredential(t *testing.T, b *testBackend) {
	t.Helper()
	for _, k := range b.built() {
		if k == "operator" || k == "" {
			t.Fatalf("built a server for the configured credential: %q", b.built())
		}
	}
}

// TestAuthGate_APIKeyMode_WithTheEndpoint: behind the gate a request runs
// as its Bearer key, never as the configured one, and a session stays bound
// to the key that opened it.
func TestAuthGate_APIKeyMode_WithTheEndpoint(t *testing.T) {
	b, url := gatedHandler(t, false)
	alice := bearer("alice")
	sid := open(t, url, alice)
	if text, a := whoami(t, url, sid, alice); text != "alice" {
		t.Fatalf("whoami: %d %q", a.status, a.body)
	}
	if _, a := whoami(t, url, sid, bearer("bob")); a.status != http.StatusForbidden || !strings.Contains(a.body, "send the Authorization: Bearer key it was opened with") {
		t.Fatalf("another key on the session: %d %q", a.status, a.body)
	}
	checkNoConfiguredCredential(t, b)
}

// TestAuthGate_APIKeyMode_WithTheStatelessEndpoint: each POST runs as its
// Bearer key.
func TestAuthGate_APIKeyMode_WithTheStatelessEndpoint(t *testing.T) {
	b, url := gatedHandler(t, true)
	for i, key := range []string{"alice", "bob"} {
		if text := resultText(t, statelessCall(t, url, i, "whoami", bearer(key))); text != key {
			t.Fatalf("whoami as %s = %q", key, text)
		}
	}
	checkNoConfiguredCredential(t, b)
}

// TestPeekRequests_CapSizedBlanksInLinearTime: a body of blanks up to the
// SDK's default cap is scanned once, not once per chunk read (which took
// seconds: about a thousand chunks, each rescanning everything before it).
// It compares a cap-sized body with one an eighth of the size rather than
// holding a wall-clock bound, which a loaded runner under -race broke
// (2.13 s against 2 s): a linear scan costs about 8 times as much, a rescan
// per chunk about 64 times. The collector is off while it measures and runs
// before each timed peek: the full-size peek allocates about eight times as
// much, so collections landed in its runs and took a linear scan to 29 times
// under load without -race.
func TestPeekRequests_CapSizedBlanksInLinearTime(t *testing.T) {
	h := &HTTPHandler{}
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	fastest := func(size int) time.Duration {
		body := bytes.Repeat([]byte(" "), size)
		best := time.Duration(1<<63 - 1)
		for range 5 {
			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", bytes.NewReader(body))
			runtime.GC()
			start := time.Now()
			if n, parsed := h.peekRequests(r); n != 1 || !parsed {
				t.Fatalf("requests = %d (parsed %v)", n, parsed)
			}
			best = min(best, time.Since(start))
		}
		return best
	}
	// The eighth-sized peek can read as 0 where the clock is coarse
	// (Windows, 0s on a Cross-platform run): the floor is the classic
	// 15.6 ms Windows timer tick, rounded up. The per-chunk rescan takes
	// the full-size peek past a second, far above 24 times it.
	small, full := fastest(sdkDefaultMaxBody/8), fastest(sdkDefaultMaxBody)
	base := max(small, 16*time.Millisecond)
	if full > 24*base {
		t.Fatalf("a cap-sized blank body took %s, %.0f times an eighth-sized one (%s, counted as at least %s): the scan is not linear", full, float64(full)/float64(base), small, base)
	}
}

func BenchmarkPeekRequests_CapSizedBlanks(b *testing.B) {
	h := &HTTPHandler{}
	body := bytes.Repeat([]byte(" "), sdkDefaultMaxBody)
	b.SetBytes(int64(len(body)))
	for b.Loop() {
		r := httptest.NewRequestWithContext(b.Context(), http.MethodPost, "/mcp", bytes.NewReader(body))
		h.peekRequests(r)
	}
}
