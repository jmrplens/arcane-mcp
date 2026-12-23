// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeVerifier is an Arcane key check: keys in valid are accepted, keys in
// down fail as an unreachable Arcane, the rest are refused.
type fakeVerifier struct {
	mu    sync.Mutex
	valid map[string]bool
	down  map[string]bool
	calls map[string]int
	// gate, when set, holds every check until it is closed.
	gate chan struct{}
	// entered receives one value per check that starts.
	entered chan struct{}
}

func newFakeVerifier(valid ...string) *fakeVerifier {
	v := &fakeVerifier{valid: map[string]bool{}, down: map[string]bool{}, calls: map[string]int{}, entered: make(chan struct{}, 64)}
	for _, k := range valid {
		v.valid[k] = true
	}
	return v
}

// verify checks key, recorded as "instance/key" on a named instance.
func (v *fakeVerifier) verify(ctx context.Context, instance, key string) error {
	if instance != "" {
		key = instance + "/" + key
	}
	v.mu.Lock()
	v.calls[key]++
	gate := v.gate
	v.mu.Unlock()
	v.entered <- struct{}{}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	switch {
	case v.down[key]:
		return errors.New("connection refused")
	case v.valid[key]:
		return nil
	}
	return ErrKeyRejected
}

func (v *fakeVerifier) callsOf(key string) int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.calls[key]
}

// echoKey is the endpoint behind the gate in these tests: it answers 200
// with the key the gate authenticated the request with ("-" for none).
var echoKey = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	key, ok := callerKeyFrom(r.Context())
	if !ok {
		key = "-"
	}
	_, _ = io.WriteString(w, key)
})

// unreadBody fails the test when the gate reads it.
type unreadBody struct {
	t *testing.T
}

func (b unreadBody) Read([]byte) (int, error) {
	b.t.Error("the body was read before authentication")
	return 0, io.EOF
}

func (unreadBody) Close() error { return nil }

func newTestGate(t *testing.T, opts AuthOptions) (*AuthGate, *fakeClock) {
	t.Helper()
	g, err := NewAuthGate(opts, echoKey)
	if err != nil {
		t.Fatal(err)
	}
	clock := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	g.now = clock.now
	if g.budget != nil {
		g.budget.now = clock.now
	}
	return g, clock
}

// call sends a POST with header from remote through h, with a body that
// must not be read.
func call(t *testing.T, h http.Handler, remote string, header map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", unreadBody{t})
	r.ContentLength = 10
	r.RemoteAddr = remote
	for k, v := range header {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func bearer(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

// checkRefusal checks a refusal's status, JSON-RPC code (status x -100),
// null id and header.
func checkRefusal(t *testing.T, w *httptest.ResponseRecorder, status int, header, value string) {
	t.Helper()
	body := w.Body.String()
	want := `"code":` + strconv.Itoa(-100*status)
	if w.Code != status || !strings.Contains(body, want) || !strings.Contains(body, `"id":null`) {
		t.Fatalf("answer %d %q, want %d with %s", w.Code, body, status, want)
	}
	if header != "" && w.Header().Get(header) != value {
		t.Fatalf("%s = %q, want %q", header, w.Header().Get(header), value)
	}
	if w.Header().Get("Connection") != "close" {
		t.Fatal("a refusal with an unread body keeps the connection")
	}
}

func TestNewAuthGate_TokenModeWithoutToken_IsTheEndpoint(t *testing.T) {
	h, err := NewAuthGate(AuthOptions{}, echoKey)
	if err != nil {
		t.Fatal(err)
	}
	if w := call(t, h, "192.0.2.1:1", bearer("anything")); w.Code != http.StatusOK || w.Body.String() != "-" {
		t.Fatalf("open endpoint: %d %q", w.Code, w.Body.String())
	}
}

func TestNewAuthGate_Errors(t *testing.T) {
	verify := newFakeVerifier().verify
	for _, tt := range []struct {
		name string
		opts AuthOptions
	}{
		{"unknown mode", AuthOptions{Mode: "oauth"}},
		{"apikey with a token", AuthOptions{Mode: AuthModeAPIKey, Token: "t", Verify: verify, CacheTTL: time.Minute}},
		{"apikey without a check", AuthOptions{Mode: AuthModeAPIKey, CacheTTL: time.Minute}},
		{"apikey without a TTL", AuthOptions{Mode: AuthModeAPIKey, Verify: verify}},
		{"bad proxies", AuthOptions{TrustedProxies: []string{"nope"}, TrustedProxyHeader: "X-Real-IP"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := NewAuthGate(tt.opts, echoKey); err == nil {
				t.Fatal("no error")
			}
		})
	}
}

func TestAuthGate_TokenMode_BudgetCountsWrongTokens(t *testing.T) {
	g, clock := newTestGate(t, AuthOptions{Mode: AuthModeToken, Token: "secret", MaxFailures: 2, FailureWindow: time.Minute})
	const addr = "192.0.2.1:5000"

	// A missing token is refused but not counted.
	for range 3 {
		checkRefusal(t, call(t, g, addr, nil), http.StatusUnauthorized, "WWW-Authenticate", "Bearer")
	}
	if w := call(t, g, addr, bearer("secret")); w.Code != http.StatusOK {
		t.Fatalf("right token: %d", w.Code)
	}
	for _, auth := range []string{"Bearer nope", "secret"} {
		checkRefusal(t, call(t, g, addr, map[string]string{"Authorization": auth}), http.StatusUnauthorized, "WWW-Authenticate", "Bearer")
	}
	// Spent: everything from the address is refused, the right token too,
	// for the rest of the window; other addresses are not affected.
	clock.advance(15 * time.Second)
	checkRefusal(t, call(t, g, addr, bearer("secret")), http.StatusTooManyRequests, "Retry-After", "45")
	checkRefusal(t, call(t, g, "192.0.2.1:6000", nil), http.StatusTooManyRequests, "Retry-After", "45")
	if w := call(t, g, "192.0.2.2:5000", bearer("secret")); w.Code != http.StatusOK {
		t.Fatalf("another address: %d", w.Code)
	}
	clock.advance(45 * time.Second)
	if w := call(t, g, addr, bearer("secret")); w.Code != http.StatusOK {
		t.Fatalf("after the window: %d", w.Code)
	}
}

func TestAuthGate_TokenMode_TrustedProxyHeaderNamesTheClient(t *testing.T) {
	g, _ := newTestGate(t, AuthOptions{
		Token: "secret", MaxFailures: 1, FailureWindow: time.Minute,
		TrustedProxies: []string{"10.0.0.1"}, TrustedProxyHeader: "X-Forwarded-For",
	})
	call(t, g, "10.0.0.1:1", map[string]string{"Authorization": "Bearer x", "X-Forwarded-For": "198.51.100.1"})
	if w := call(t, g, "10.0.0.1:1", map[string]string{"Authorization": "Bearer secret", "X-Forwarded-For": "198.51.100.2"}); w.Code != http.StatusOK {
		t.Fatalf("another client behind the proxy: %d", w.Code)
	}
	checkRefusal(t, call(t, g, "10.0.0.1:1", map[string]string{"Authorization": "Bearer secret", "X-Forwarded-For": "198.51.100.1"}), http.StatusTooManyRequests, "", "")
}

const gateAddr = "192.0.2.1:5000"

// newAPIKeyGate is an apikey-mode gate over v with a budget of 2 failures a
// minute and a one-minute cache.
func newAPIKeyGate(t *testing.T, v *fakeVerifier) (*AuthGate, *fakeClock) {
	t.Helper()
	return newTestGate(t, AuthOptions{Mode: AuthModeAPIKey, Verify: v.verify, CacheTTL: time.Minute, MaxFailures: 2, FailureWindow: time.Minute})
}

// TestAuthGate_APIKeyMode_ValidKeyCheckedOncePerTTL: a valid key runs as itself, checked once per TTL.
func TestAuthGate_APIKeyMode_ValidKeyCheckedOncePerTTL(t *testing.T) {
	v := newFakeVerifier("arc_good")
	g, clock := newAPIKeyGate(t, v)
	for range 3 {
		if w := call(t, g, gateAddr, bearer("arc_good")); w.Code != http.StatusOK || w.Body.String() != "arc_good" {
			t.Fatalf("valid key: %d %q", w.Code, w.Body.String())
		}
	}
	if n := v.callsOf("arc_good"); n != 1 {
		t.Fatalf("checked %d times", n)
	}
	clock.advance(time.Minute)
	call(t, g, gateAddr, bearer("arc_good"))
	if n := v.callsOf("arc_good"); n != 2 {
		t.Fatalf("checked %d times after the TTL, want again", n)
	}
}

// TestAuthGate_APIKeyMode_MissingCredentialNotCounted: missing credentials are refused, not counted.
func TestAuthGate_APIKeyMode_MissingCredentialNotCounted(t *testing.T) {
	v := newFakeVerifier("arc_good")
	g, _ := newAPIKeyGate(t, v)
	for _, h := range []map[string]string{nil, {"Authorization": "Bearer "}, {"Authorization": "Basic x"}, {APIKeyHeader: "arc_good"}} {
		checkRefusal(t, call(t, g, gateAddr, h), http.StatusUnauthorized, "WWW-Authenticate", "Bearer")
	}
	if g.budget.size() != 0 {
		t.Fatal("a missing credential was counted")
	}
}

// TestAuthGate_APIKeyMode_RefusedKeysCountedThenBlocked: refused keys are counted, then the address is blocked.
func TestAuthGate_APIKeyMode_RefusedKeysCountedThenBlocked(t *testing.T) {
	v := newFakeVerifier("arc_good")
	g, clock := newAPIKeyGate(t, v)
	// Accepted before the guessing starts: it keeps working.
	call(t, g, gateAddr, bearer("arc_good"))
	checkRefusal(t, call(t, g, gateAddr, bearer("arc_bad1")), http.StatusUnauthorized, "WWW-Authenticate", `Bearer error="invalid_token"`)
	checkRefusal(t, call(t, g, gateAddr, bearer(strings.Repeat("k", maxBearerBytes+1))), http.StatusUnauthorized, "", "")
	if n := v.callsOf(strings.Repeat("k", maxBearerBytes+1)); n != 0 {
		t.Fatal("an over-long key was sent to Arcane")
	}
	clock.advance(time.Second)
	checkRefusal(t, call(t, g, gateAddr, bearer("arc_bad2")), http.StatusTooManyRequests, "Retry-After", "59")
	if n := v.callsOf("arc_bad2"); n != 0 {
		t.Fatal("a blocked address reached Arcane")
	}
	if w := call(t, g, gateAddr, bearer("arc_good")); w.Code != http.StatusOK {
		t.Fatalf("an accepted key from a blocked address: %d", w.Code)
	}
	// A valid key that was not accepted yet waits like any other.
	v.valid["arc_new"] = true
	checkRefusal(t, call(t, g, gateAddr, bearer("arc_new")), http.StatusTooManyRequests, "", "")
	if w := call(t, g, "192.0.2.9:1", bearer("arc_new")); w.Code != http.StatusOK {
		t.Fatalf("another address: %d", w.Code)
	}
}

// TestAuthGate_APIKeyMode_ArcaneUnreachable: Arcane unreachable: 503, neither counted nor remembered.
func TestAuthGate_APIKeyMode_ArcaneUnreachable(t *testing.T) {
	v := newFakeVerifier("arc_good")
	v.down["arc_good"] = true
	g, _ := newAPIKeyGate(t, v)
	for range 3 {
		checkRefusal(t, call(t, g, gateAddr, bearer("arc_good")), http.StatusServiceUnavailable, "Retry-After", retryAfterSeconds)
	}
	v.down["arc_good"] = false
	if w := call(t, g, gateAddr, bearer("arc_good")); w.Code != http.StatusOK {
		t.Fatalf("after Arcane is back: %d", w.Code)
	}
}

// TestAuthGate_APIKeyMode_HeaderMustAgreeWithBearer: X-Arcane-API-Key must agree with the Bearer.
func TestAuthGate_APIKeyMode_HeaderMustAgreeWithBearer(t *testing.T) {
	v := newFakeVerifier("arc_good")
	g, _ := newAPIKeyGate(t, v)
	checkRefusal(t, call(t, g, gateAddr, map[string]string{"Authorization": "Bearer arc_good", APIKeyHeader: "arc_other"}), http.StatusBadRequest, "", "")
	if v.callsOf("arc_good") != 0 {
		t.Fatal("checked a request with two identities")
	}
	if w := call(t, g, gateAddr, map[string]string{"Authorization": "Bearer arc_good", APIKeyHeader: " arc_good "}); w.Code != http.StatusOK || w.Body.String() != "arc_good" {
		t.Fatalf("the same key twice: %d %q", w.Code, w.Body.String())
	}
}

func TestAuthGate_APIKeyMode_ConcurrentChecksOfOneKeyShareOneCall(t *testing.T) {
	v := newFakeVerifier("arc_good")
	v.gate = make(chan struct{})
	g, _ := newTestGate(t, AuthOptions{Mode: AuthModeAPIKey, Verify: v.verify, CacheTTL: time.Minute})
	var wg sync.WaitGroup
	var ok atomic.Int32
	for range 5 {
		wg.Go(func() {
			if w := call(t, g, "192.0.2.1:1", bearer("arc_good")); w.Code == http.StatusOK {
				ok.Add(1)
			}
		})
	}
	<-v.entered
	// The others join the check in flight (or, arriving after it, find the
	// key accepted): one call either way.
	time.Sleep(20 * time.Millisecond)
	close(v.gate)
	wg.Wait()
	if ok.Load() != 5 || v.callsOf("arc_good") != 1 {
		t.Fatalf("%d accepted, %d checks", ok.Load(), v.callsOf("arc_good"))
	}
}

func TestAuthGate_APIKeyMode_ChecksInFlightAreBounded(t *testing.T) {
	v := newFakeVerifier()
	v.gate = make(chan struct{})
	g, _ := newTestGate(t, AuthOptions{Mode: AuthModeAPIKey, Verify: v.verify, CacheTTL: time.Minute})
	var wg sync.WaitGroup
	for i := range maxConcurrentVerifications {
		wg.Go(func() { call(t, g, "192.0.2.1:1", bearer("arc_"+strconv.Itoa(i))) })
	}
	for range maxConcurrentVerifications {
		<-v.entered
	}
	checkRefusal(t, call(t, g, "192.0.2.2:1", bearer("arc_one_more")), http.StatusServiceUnavailable, "Retry-After", retryAfterSeconds)
	close(v.gate)
	wg.Wait()
}

func TestAuthGate_APIKeyMode_AWaiterThatLeavesGetsNoAnswer(t *testing.T) {
	v := newFakeVerifier("arc_good")
	v.gate = make(chan struct{})
	g, _ := newTestGate(t, AuthOptions{Mode: AuthModeAPIKey, Verify: v.verify, CacheTTL: time.Minute})
	go call(t, g, "192.0.2.1:1", bearer("arc_good"))
	<-v.entered
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := g.verifyShared(ctx, "", "arc_good"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	close(v.gate)
	waitFor(t, "the key to be accepted", func() bool { return g.isAccepted(keyID("arc_good")) })
}

func TestAuthGate_AcceptedKeysAreBounded(t *testing.T) {
	g, clock := newTestGate(t, AuthOptions{Mode: AuthModeAPIKey, Verify: newFakeVerifier().verify, CacheTTL: time.Minute})
	g.mu.Lock()
	for i := range maxCachedKeys {
		g.acceptLocked(keyID(strconv.Itoa(i)))
	}
	clock.advance(30 * time.Second)
	g.acceptLocked("fresh")
	n := len(g.accepted)
	g.mu.Unlock()
	if n != maxCachedKeys {
		t.Fatalf("%d keys remembered, cap %d", n, maxCachedKeys)
	}
	clock.advance(45 * time.Second)
	g.mu.Lock()
	g.acceptLocked("fresher")
	n = len(g.accepted)
	g.mu.Unlock()
	if n != 2 || !g.isAccepted("fresh") {
		t.Fatalf("%d keys remembered, want the expired ones dropped", n)
	}
}

func TestRetryAfter_RoundsUpToWholeSeconds(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "1", time.Millisecond: "1", time.Second: "1", 1500 * time.Millisecond: "2", time.Minute: "60"} {
		if got := retryAfter(d); got != want {
			t.Errorf("retryAfter(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestAuthGate_BearerSchemeIsCaseInsensitive(t *testing.T) {
	g, _ := newTestGate(t, AuthOptions{Token: "secret", MaxFailures: 5, FailureWindow: time.Minute})
	for _, auth := range []string{"Bearer secret", "bearer secret", "BEARER  secret "} {
		if w := call(t, g, gateAddr, map[string]string{"Authorization": auth}); w.Code != http.StatusOK {
			t.Errorf("%q: %d", auth, w.Code)
		}
	}
	for _, auth := range []string{"Bearersecret", "Basic secret", "Bearer secretx", "Bearer"} {
		checkRefusal(t, call(t, g, gateAddr, map[string]string{"Authorization": auth}), http.StatusUnauthorized, "", "")
	}
	v := newFakeVerifier("arc_good")
	a, _ := newAPIKeyGate(t, v)
	if w := call(t, a, gateAddr, map[string]string{"Authorization": "bEaReR arc_good"}); w.Code != http.StatusOK || w.Body.String() != "arc_good" {
		t.Fatalf("apikey mode, mixed-case scheme: %d %q", w.Code, w.Body.String())
	}
}

// TestAuthGate_Forget: a key forgotten (Arcane refused it on a call) is
// checked again on its next request, and refused then.
func TestAuthGate_Forget(t *testing.T) {
	v := newFakeVerifier("arc_good")
	g, _ := newAPIKeyGate(t, v)
	call(t, g, gateAddr, bearer("arc_good"))
	call(t, g, gateAddr, bearer("arc_good"))
	if n := v.callsOf("arc_good"); n != 1 {
		t.Fatalf("%d checks before Forget", n)
	}
	v.mu.Lock()
	v.valid["arc_good"] = false
	v.mu.Unlock()
	g.Forget("", "arc_good")
	g.Forget("", "never-seen")
	checkRefusal(t, call(t, g, gateAddr, bearer("arc_good")), http.StatusUnauthorized, "", "")
	if n := v.callsOf("arc_good"); n != 2 {
		t.Fatalf("%d checks after Forget", n)
	}
}

// TestAuthGate_CheckOutlivesTheClientThatStartedIt: the client whose
// request started a check leaves; the check goes on (its context is not
// the client's) and the client that waits on it gets the answer.
func TestAuthGate_CheckOutlivesTheClientThatStartedIt(t *testing.T) {
	v := newFakeVerifier("arc_good")
	v.gate = make(chan struct{})
	g, _ := newAPIKeyGate(t, v)
	ctx, cancel := context.WithCancel(t.Context())
	leader := make(chan int, 1)
	go func() {
		r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/mcp", http.NoBody)
		r.RemoteAddr = gateAddr
		r.Header.Set("Authorization", "Bearer arc_good")
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		leader <- w.Code
	}()
	<-v.entered
	waiter := make(chan int, 1)
	go func() { waiter <- call(t, g, "192.0.2.7:1", bearer("arc_good")).Code }()
	waitFor(t, "the waiter to join the check", func() bool {
		g.mu.Lock()
		defer g.mu.Unlock()
		return g.inflight[keyID("arc_good")] != nil
	})
	time.Sleep(10 * time.Millisecond)
	cancel()
	time.Sleep(10 * time.Millisecond)
	close(v.gate)
	if code := <-waiter; code != http.StatusOK {
		t.Fatalf("the waiter got %d: the check was cancelled with the client that started it", code)
	}
	<-leader
	if n := v.callsOf("arc_good"); n != 1 {
		t.Fatalf("%d checks", n)
	}
}

func TestSessionOtherKeyMessage_NamesWhereTheKeyTravels(t *testing.T) {
	if m := sessionOtherKeyMessage(false, false); !strings.Contains(m, "send the "+APIKeyHeader+" it was opened with") {
		t.Errorf("token mode: %q", m)
	}
	if m := sessionOtherKeyMessage(true, false); !strings.Contains(m, "send the Authorization: Bearer key it was opened with") {
		t.Errorf("apikey mode: %q", m)
	}
}
