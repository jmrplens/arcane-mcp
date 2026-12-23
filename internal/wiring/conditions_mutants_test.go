// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

// Cases for the mutants gremlins reported as surviving (D48;
// make coverage-mutants PKG=./internal/wiring), checked by hand.

import (
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

func TestAuthBudget_NetworkMax_ExactProductIsNotSaturated(t *testing.T) {
	if got, want := newAuthBudget(2, time.Minute, math.MaxInt/2).networkMax(), (math.MaxInt/2)*2; got != want {
		t.Fatalf("networkMax = %d, want %d", got, want)
	}
}

// A full table is swept again once an eighth of the window has passed since
// the last sweep, and not before.
func TestAuthBudget_SweepEveryEighthOfTheWindow(t *testing.T) {
	for _, tt := range []struct {
		name  string
		since time.Duration
		room  bool
	}{
		{"exactly an eighth", time.Minute / 8, true},
		{"just under an eighth", time.Minute/8 - time.Nanosecond, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b, clock := newTestBudget(t, 5)
			now := clock.now()
			lapsed := now.Add(-time.Minute)
			for i := range maxTrackedAuthSources {
				b.failures[sixtyFour(1, i)] = &failureRecord{count: 1, firstAt: lapsed}
				b.networks[sixtyFour(2, i)] = &networkRecord{count: 1, firstAt: lapsed}
			}
			b.lastSweep, b.lastNetworkSweep = now.Add(-tt.since), now.Add(-tt.since)
			b.warnedCap, b.warnedNetworkCap = true, true
			if got := b.roomLocked(now); got != tt.room {
				t.Errorf("roomLocked = %v, want %v", got, tt.room)
			}
			if got := b.networkRoomLocked(now); got != tt.room {
				t.Errorf("networkRoomLocked = %v, want %v", got, tt.room)
			}
		})
	}
}

// A key of exactly maxBearerBytes is asked about; one byte more is refused
// without asking Arcane.
func TestAuthGate_APIKeyMode_BearerLengthBound(t *testing.T) {
	for _, tt := range []struct {
		n     int
		asked int
	}{{maxBearerBytes, 1}, {maxBearerBytes + 1, 0}} {
		v := newFakeVerifier()
		g, _ := newTestGate(t, AuthOptions{Mode: AuthModeAPIKey, Verify: v.verify, CacheTTL: time.Minute})
		key := strings.Repeat("k", tt.n)
		call(t, g, "192.0.2.1:1", bearer(key))
		if got := v.callsOf(key); got != tt.asked {
			t.Errorf("a %d-byte key: Arcane asked %d times, want %d", tt.n, got, tt.asked)
		}
	}
}

func TestNewClientAddr_MappedRangeOfExactly96Bits(t *testing.T) {
	if _, err := newClientAddr([]string{"::ffff:0:0/96"}, "X-Real-IP"); err != nil {
		t.Fatalf("newClientAddr = %v", err)
	}
}

func TestHTTPHandler_MultiInstance(t *testing.T) {
	for n, want := range map[int]bool{0: false, 1: false, 2: true} {
		h := &HTTPHandler{opts: HTTPOptions{Instances: make([]HTTPInstance, n)}}
		if got := h.multiInstance(); got != want {
			t.Errorf("%d instances: multiInstance = %v, want %v", n, got, want)
		}
	}
}

func TestServerPool_NoIdleTimeout_NoSweep(t *testing.T) {
	p := newServerPool(1, 1, 0, nil)
	p.start()
	select {
	case <-p.done:
	default:
		t.Fatal("a pool without an idle timeout runs a sweep")
	}
}

func TestPeekRequests_ProbeAndCapBounds(t *testing.T) {
	note := `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	batch := `[` + ping + `,` + ping + `]`
	tests := []struct {
		name     string
		limit    int64
		body     string
		requests int
	}{
		{"a notification of exactly the probe", 64 << 10, note + strings.Repeat(" ", maxIDProbeBytes-len(note)), 0},
		{"a notification with data past the probe", 64 << 10, note + strings.Repeat(" ", maxIDProbeBytes) + "x", 1},
		{"a batch of exactly the body cap", int64(len(batch)), batch, 2},
		{"a batch one byte past the body cap", int64(len(batch)) - 1, batch, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &HTTPHandler{opts: HTTPOptions{MaxBodyBytes: tt.limit}}
			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader(tt.body))
			if n, parsed := h.peekRequests(r); n != tt.requests || !parsed {
				t.Fatalf("requests = %d (parsed %v), want %d", n, parsed, tt.requests)
			}
		})
	}
}

// A body of exactly maxIDProbeBytes is whole, read by the SDK or by the
// capture itself.
func TestBodyCapture_ExactlyTheProbe_IsWhole(t *testing.T) {
	body := `{"jsonrpc":"2.0","id":4,"method":"ping"}`
	body += strings.Repeat(" ", maxIDProbeBytes-len(body))
	for _, readFirst := range []bool{false, true} {
		c := &bodyCapture{ReadCloser: io.NopCloser(strings.NewReader(body))}
		if readFirst {
			_, _ = io.ReadAll(c)
		}
		got, ok := c.complete(httptest.NewRecorder())
		if !ok || len(got) != maxIDProbeBytes || requestID(got) == nil {
			t.Fatalf("read first %v: complete = %d bytes, %v", readFirst, len(got), ok)
		}
	}
}

// A converted error keeps the connection when the body was read whole.
func TestRPCErrorWriter_WholeBody_KeepsTheConnection(t *testing.T) {
	for _, tt := range []struct {
		name      string
		body      *bodyCapture
		wantClose bool
	}{
		{"a whole body", &bodyCapture{ReadCloser: io.NopCloser(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"x"}`))}, false},
		{"a body past the probe", &bodyCapture{ReadCloser: io.NopCloser(strings.NewReader(strings.Repeat(" ", maxIDProbeBytes+1)))}, true},
		{"no body", nil, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			w := &rpcErrorWriter{ResponseWriter: rec, body: tt.body}
			http.Error(w, "bad", http.StatusBadRequest)
			w.finish()
			if got := rec.Header().Get("Connection") == "close"; got != tt.wantClose {
				t.Fatalf("Connection: close = %v, want %v", got, tt.wantClose)
			}
		})
	}
}

func TestOwedAnswers_ABatchOfAnswers_ForgetsEach(t *testing.T) {
	mustID := func(n float64) jsonrpc.ID { id, _ := jsonrpc.MakeID(n); return id }
	o := newOwedAnswers()
	o.add(mustID(1), mustID(2))
	o.answered([]byte(`[{"jsonrpc":"2.0","id":1,"result":{}},{"jsonrpc":"2.0","id":2,"result":{}}]`))
	select {
	case <-o.idleCh():
	default:
		t.Fatal("still owed after a batch answered both requests")
	}
}
