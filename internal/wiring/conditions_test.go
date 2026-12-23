// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

// Cases for the conditions gobco reported as evaluated only one way, and the
// mutants gremlins reported as surviving (D48; make
// coverage-conditions / coverage-mutants PKG=./internal/wiring).

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

// A /48 whose record has lapsed starts a new window with the next refused
// credential: the old count does not carry over.
func TestAuthBudget_NetworkAggregate_LapsedRecordRestarts(t *testing.T) {
	b, clock := newTestBudget(t, 1)
	limit := b.networkMax()
	for i := range limit - 1 {
		if b.failNetwork(sixtyFour(1, i)) {
			t.Fatalf("blocked after %d failures", i+1)
		}
	}
	clock.advance(time.Minute)
	for i := range limit - 1 {
		if b.failNetwork(sixtyFour(1, i)) {
			t.Fatalf("blocked after %d failures of a new window", i+1)
		}
	}
	if !b.failNetwork(sixtyFour(1, 0)) {
		t.Fatal("the limit of the new window did not block the /48")
	}
}

func TestAuthBudget_ChargeCountsToTheLimit(t *testing.T) {
	b, clock := newTestBudget(t, 3)
	rec := &failureRecord{}
	for i, want := range []bool{false, false, true} {
		if got := b.chargeLocked(rec, clock.now()); got != want {
			t.Fatalf("charge %d = %v, want %v", i+1, got, want)
		}
	}
}

// Accepting a key the full cache already holds refreshes it and drops no
// other key.
func TestAuthGate_AcceptingAKnownKeyAtTheCap_EvictsNothing(t *testing.T) {
	g, clock := newTestGate(t, AuthOptions{Mode: AuthModeAPIKey, Verify: newFakeVerifier().verify, CacheTTL: time.Minute})
	g.mu.Lock()
	defer g.mu.Unlock()
	for i := range maxCachedKeys {
		g.acceptLocked(keyID(strconv.Itoa(i)))
	}
	clock.advance(30 * time.Second)
	g.acceptLocked(keyID("0"))
	if len(g.accepted) != maxCachedKeys {
		t.Fatalf("%d keys, want %d", len(g.accepted), maxCachedKeys)
	}
	for i := range maxCachedKeys {
		if _, ok := g.accepted[keyID(strconv.Itoa(i))]; !ok {
			t.Fatalf("key %d was evicted", i)
		}
	}
	if got := g.accepted[keyID("0")]; !got.Equal(clock.now().Add(time.Minute)) {
		t.Errorf("the known key expires at %v, want it refreshed", got)
	}
}

func TestHTTPHandler_Instance_ByNameOrURL(t *testing.T) {
	unnamed := []HTTPInstance{{URL: "http://a"}}
	noURL := []HTTPInstance{{Name: "home"}, {Name: "lab", URL: "http://b"}}
	tests := []struct {
		name      string
		instances []HTTPInstance
		header    string
		want      int // index of the instance picked, -1 for unlisted
	}{
		{"an unnamed instance by its URL", unnamed, "http://a/", 0},
		{"an unnamed instance: a name is not listed", unnamed, "home", -1},
		{"an instance without a URL: a URL is not listed", noURL, "http://a", -1},
		{"an instance without a URL, by name", noURL, "home", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &HTTPHandler{opts: HTTPOptions{Instances: tt.instances}}
			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", http.NoBody)
			r.Header.Set(InstanceHeader, tt.header)
			in, why := h.instance(r)
			if tt.want < 0 {
				if in != nil || why != instanceUnlisted {
					t.Fatalf("instance = %+v, %v; want unlisted", in, why)
				}
				return
			}
			if in != &h.opts.Instances[tt.want] || why != instanceOK {
				t.Fatalf("instance = %+v, %v; want %+v", in, why, h.opts.Instances[tt.want])
			}
		})
	}
}

// What the rate limit does not count never spends a token: no pool entry,
// another method, a request without a body.
func TestHTTPHandler_AllowRate_PassesWhatItDoesNotCount(t *testing.T) {
	h := &HTTPHandler{rates: newKeyRates(1, 1)}
	entry := &poolEntry{}
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	post := func(body io.Reader) *http.Request {
		return httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", body)
	}
	noBody := post(nil)
	noBody.Body = nil
	for _, c := range []struct {
		name  string
		r     *http.Request
		entry *poolEntry
	}{
		{"no pool entry", post(strings.NewReader(ping)), nil},
		{"a GET", httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp", nil), entry},
		{"a POST without a body", noBody, entry},
	} {
		for range 3 {
			if !h.allowRate(httptest.NewRecorder(), c.r, c.entry, "k") {
				t.Fatalf("%s was refused", c.name)
			}
		}
	}
	if !h.allowRate(httptest.NewRecorder(), post(strings.NewReader(ping)), entry, "k") {
		t.Fatal("the first counted request was refused: a token was spent on what is not counted")
	}
	if h.allowRate(httptest.NewRecorder(), post(strings.NewReader(ping)), entry, "k") {
		t.Fatal("the second counted request passed a burst of 1")
	}
}

func TestRefuse_AnnouncedBodyWithoutAReader_KeepsTheConnection(t *testing.T) {
	tests := []struct {
		name      string
		body      io.ReadCloser
		length    int64
		wantClose bool
	}{
		{"a body", io.NopCloser(strings.NewReader("x")), 1, true},
		{"no body", nil, 5, false},
		{"NoBody", http.NoBody, 5, false},
		{"length zero", io.NopCloser(strings.NewReader("")), 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", nil)
			r.Body, r.ContentLength = tt.body, tt.length
			w := httptest.NewRecorder()
			Refuse(w, r, http.StatusUnauthorized, "no")
			if got := w.Header().Get("Connection") == "close"; got != tt.wantClose {
				t.Fatalf("Connection: close = %v, want %v", got, tt.wantClose)
			}
		})
	}
}

func TestRefuseWithID_PostWithoutBody_NullID(t *testing.T) {
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", nil)
	r.Body = nil
	w := httptest.NewRecorder()
	RefuseWithID(w, r, http.StatusTooManyRequests, "slow down")
	var got struct {
		ID json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || string(got.ID) != "null" {
		t.Fatalf("body = %s (%v)", w.Body.String(), err)
	}
}

// dataThenError returns its data together with an error, as a reader may.
type dataThenError struct{ done bool }

func (d *dataThenError) Read(p []byte) (int, error) {
	if d.done {
		return 0, io.EOF
	}
	d.done = true
	return copy(p, `{"jsonrpc":"2.0","id":4,"method":"ping"}`), errors.New("connection reset")
}

func TestBodyCapture_DataWithAnError_IsNotWhole(t *testing.T) {
	c := &bodyCapture{ReadCloser: io.NopCloser(&dataThenError{})}
	if body, ok := c.complete(httptest.NewRecorder()); ok || body != nil {
		t.Fatalf("complete = %q %v, want a truncated body", body, ok)
	}
}

func TestLineRequestID_Shapes(t *testing.T) {
	tests := []struct{ frame, want string }{
		{`{"jsonrpc":"2.0","id":7,"method":"x"}`, "7"},
		{`{"jsonrpc":"2.0","id":"a","method":"x"}`, `"a"`},
		{`{"jsonrpc":"2.0","method":"x"}`, ""},
		{`{"jsonrpc":"2.0","id":null,"method":"x"}`, ""},
		{`{"jsonrpc":"2.0","id":{},"method":"x"}`, ""},
		{`{"jsonrpc":"2.0","id":7}`, ""},
		{`[1]`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.frame, func(t *testing.T) {
			if got := string(lineRequestID([]byte(tt.frame))); got != tt.want {
				t.Fatalf("lineRequestID = %q, want %q", got, tt.want)
			}
		})
	}
}

// With icons off, the server info and every list result carry none.
func TestNewServer_NoIcons_NoneAnywhere(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	server, err := NewServer(cat, nil, Options{NoIcons: true})
	if err != nil {
		t.Fatal(err)
	}
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "v"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	if icons := cs.InitializeResult().ServerInfo.Icons; len(icons) != 0 {
		t.Errorf("server info icons = %d", len(icons))
	}
	ctx := t.Context()
	for tool, err := range cs.Tools(ctx, nil) {
		if err != nil || len(tool.Icons) != 0 {
			t.Fatalf("tool %v: %d icons, %v", tool, len(tool.Icons), err)
		}
	}
	for p, err := range cs.Prompts(ctx, nil) {
		if err != nil || len(p.Icons) != 0 {
			t.Fatalf("prompt %v: %d icons, %v", p, len(p.Icons), err)
		}
	}
	for r, err := range cs.Resources(ctx, nil) {
		if err != nil || len(r.Icons) != 0 {
			t.Fatalf("resource %v: %d icons, %v", r, len(r.Icons), err)
		}
	}
	for r, err := range cs.ResourceTemplates(ctx, nil) {
		if err != nil || len(r.Icons) != 0 {
			t.Fatalf("template %v: %d icons, %v", r, len(r.Icons), err)
		}
	}
}

// withoutIcons passes an error and a result that is not a list untouched.
func TestWithoutIcons_ErrorsAndOtherResults(t *testing.T) {
	boom := errors.New("boom")
	other := &mcp.CallToolResult{}
	for _, c := range []struct {
		res mcp.Result
		err error
	}{{nil, boom}, {other, nil}} {
		next := func(context.Context, string, mcp.Request) (mcp.Result, error) { return c.res, c.err }
		res, err := withoutIcons(next)(context.Background(), "x", nil)
		if res != c.res || !errors.Is(err, c.err) && c.err != nil {
			t.Fatalf("withoutIcons = %v, %v", res, err)
		}
	}
}
