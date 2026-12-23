// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// plainServer builds a bare MCP server, as the pool's build function.
func plainServer(string) (*mcp.Server, error) {
	return mcp.NewServer(&mcp.Implementation{Name: "t", Version: "t"}, nil), nil
}

// fakeClock is a settable pool clock.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newTestPool(t *testing.T, maxServers int, idle time.Duration) (*serverPool, *fakeClock) {
	t.Helper()
	clock := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	p := newServerPool(maxServers, 0, idle, plainServer)
	p.now = clock.now
	p.start()
	t.Cleanup(p.close)
	return p, clock
}

// connectSession opens a session on s over in-memory transports and returns
// the server side of it; the client side is closed at cleanup.
func connectSession(t *testing.T, s *mcp.Server) *mcp.ServerSession {
	t.Helper()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := s.Connect(context.Background(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "c"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return ss
}

// ended reports whether ss ends within d.
func ended(ss *mcp.ServerSession, d time.Duration) bool {
	done := make(chan struct{})
	go func() {
		_ = ss.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

// mustAcquire acquires id and releases it at once, leaving it unused.
func mustAcquire(t *testing.T, p *serverPool, id string) *poolEntry {
	t.Helper()
	e := mustHold(t, p, id)
	p.release(e)
	return e
}

// mustHold acquires id and keeps the call counted.
func mustHold(t *testing.T, p *serverPool, id string) *poolEntry {
	t.Helper()
	e, err := p.acquire(id, "key-"+id, "")
	if err != nil {
		t.Fatalf("acquire %s: %v", id, err)
	}
	return e
}

func (p *serverPool) holds(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, ok := p.entries[id]
	return ok
}

func TestServerPool_SameKey_ReusesItsServer(t *testing.T) {
	p, _ := newTestPool(t, 2, 0)
	a := mustAcquire(t, p, "a")
	if again := mustAcquire(t, p, "a"); again != a {
		t.Fatal("a second acquire of the same key built another server")
	}
	got := p.lookup("a")
	if got != a {
		t.Fatal("lookup did not return the key's server")
	}
	p.release(got)
	if p.lookup("nope") != nil {
		t.Fatal("lookup of an unknown key returned a server")
	}
	if p.size() != 1 || a.calls != 0 {
		t.Fatalf("size = %d, calls = %d", p.size(), a.calls)
	}
}

func TestServerPool_FullPool_ReclaimsTheLeastRecentlyUsedUnusedServer(t *testing.T) {
	p, clock := newTestPool(t, 2, 0)
	mustAcquire(t, p, "a")
	clock.advance(time.Second)
	mustAcquire(t, p, "b")
	clock.advance(time.Second)
	mustAcquire(t, p, "c") // reclaims a, the least recently used
	if p.size() != 2 || p.holds("a") || !p.holds("b") || !p.holds("c") {
		t.Fatalf("size = %d, a %v b %v c %v", p.size(), p.holds("a"), p.holds("b"), p.holds("c"))
	}
}

// TestServerPool_FullPool_FrozenClock_ReclaimsTheLeastRecentlyUsed: the
// least recently used order does not come from the clock. A coarse clock
// (Windows) gives consecutive uses the same instant, and the victim then
// fell to map order; here the clock never moves at all.
func TestServerPool_FullPool_FrozenClock_ReclaimsTheLeastRecentlyUsed(t *testing.T) {
	tests := []struct {
		name string
		max  int
		// uses runs on the pool before the new key "new" arrives.
		uses   func(t *testing.T, p *serverPool)
		victim string
	}{
		{
			name: "first acquired goes first",
			max:  3,
			uses: func(t *testing.T, p *serverPool) {
				t.Helper()
				acquireAll(t, p, "a", "b", "c")
			},
			victim: "a",
		},
		{
			name: "an acquire again makes a key recent",
			max:  3,
			uses: func(t *testing.T, p *serverPool) {
				t.Helper()
				acquireAll(t, p, "a", "b", "c", "a")
			},
			victim: "b",
		},
		{
			name: "a lookup makes a key recent",
			max:  3,
			uses: func(t *testing.T, p *serverPool) {
				t.Helper()
				acquireAll(t, p, "a", "b", "c")
				p.release(p.lookup("a"))
				p.release(p.lookup("b"))
			},
			victim: "c",
		},
		{
			name: "the release of a long call makes a key recent",
			max:  3,
			uses: func(t *testing.T, p *serverPool) {
				t.Helper()
				held := mustHold(t, p, "a")
				acquireAll(t, p, "b", "c")
				p.release(held)
			},
			victim: "b",
		},
		{
			name: "a key in use is skipped",
			max:  3,
			uses: func(t *testing.T, p *serverPool) {
				t.Helper()
				mustHold(t, p, "a")
				acquireAll(t, p, "b", "c")
			},
			victim: "b",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newServerPool(tt.max, 0, 0, plainServer)
			frozen := time.Unix(1_700_000_000, 0)
			p.now = func() time.Time { return frozen }
			p.start()
			t.Cleanup(p.close)
			tt.uses(t, p)
			kept := map[string]bool{}
			p.mu.Lock()
			for id := range p.entries {
				kept[id] = true
			}
			p.mu.Unlock()
			mustAcquire(t, p, "new")
			if p.holds(tt.victim) || !p.holds("new") || p.size() != tt.max {
				t.Fatalf("victim %s kept %v, size %d", tt.victim, p.holds(tt.victim), p.size())
			}
			for id := range kept {
				if id != tt.victim && !p.holds(id) {
					t.Errorf("%s was reclaimed instead of %s", id, tt.victim)
				}
			}
		})
	}
}

// acquireAll acquires and releases each id in turn.
func acquireAll(t *testing.T, p *serverPool, ids ...string) {
	t.Helper()
	for _, id := range ids {
		mustAcquire(t, p, id)
	}
}

func TestServerPool_FullPool_NeverEndsALiveSession(t *testing.T) {
	p, clock := newTestPool(t, 2, 0)
	a := mustAcquire(t, p, "a")
	sessA := connectSession(t, a.server)
	clock.advance(time.Second)
	b := mustAcquire(t, p, "b")
	sessB := connectSession(t, b.server)
	clock.advance(time.Second)
	if _, err := p.acquire("c", "key-c", ""); !errors.Is(err, errPoolFull) {
		t.Fatalf("acquire with every server in session = %v, want errPoolFull", err)
	}
	if ended(sessA, 100*time.Millisecond) || ended(sessB, 100*time.Millisecond) {
		t.Fatal("a new key ended someone else's session")
	}
	if p.size() != 2 || len(p.building) != 0 {
		t.Fatalf("size %d, building %d", p.size(), len(p.building))
	}
	// Once b's session ends, its server makes room.
	_ = sessB.Close()
	if !ended(sessB, time.Second) {
		t.Fatal("b's session did not end")
	}
	mustAcquire(t, p, "c")
	if p.holds("b") || !p.holds("a") {
		t.Fatalf("a %v b %v", p.holds("a"), p.holds("b"))
	}
}

func TestServerPool_CallInFlight_NeverReclaimed(t *testing.T) {
	p, clock := newTestPool(t, 1, time.Minute)
	a := mustHold(t, p, "a")
	if _, err := p.acquire("b", "key-b", ""); !errors.Is(err, errPoolFull) {
		t.Fatalf("acquire with every server busy = %v, want errPoolFull", err)
	}
	clock.advance(time.Hour)
	p.evictIdle()
	if !p.holds("a") {
		t.Fatal("the idle sweep reclaimed a server with a call in flight")
	}
	p.release(a)
	mustAcquire(t, p, "b")
	if p.holds("a") {
		t.Fatal("a was kept after its call ended")
	}
	// A release after the server is gone is harmless.
	p.release(a)
	p.release(a)
	if a.calls != 0 {
		t.Fatalf("calls = %d", a.calls)
	}
}

func TestServerPool_IdleSweep_ReclaimsOnlyUnusedServers(t *testing.T) {
	p, clock := newTestPool(t, 10, time.Minute)
	withSession := mustAcquire(t, p, "session")
	sess := connectSession(t, withSession.server)
	mustAcquire(t, p, "stale")
	clock.advance(30 * time.Second)
	mustAcquire(t, p, "recent")
	clock.advance(31 * time.Second)
	p.evictIdle()
	if p.holds("stale") {
		t.Fatal("an unused server idle past the timeout was kept")
	}
	if !p.holds("recent") {
		t.Fatal("a server used within the timeout was reclaimed")
	}
	if !p.holds("session") || ended(sess, 100*time.Millisecond) {
		t.Fatal("the idle sweep reclaimed a server with a live session")
	}
}

func TestServerPool_IdleSweep_RunsOnItsOwn(t *testing.T) {
	p := newServerPool(10, 0, 20*time.Millisecond, plainServer)
	p.start()
	defer p.close()
	mustAcquire(t, p, "a")
	deadline := time.Now().Add(5 * time.Second)
	for p.size() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("the idle sweep never reclaimed the server")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestServerPool_Close_EndsEverySession(t *testing.T) {
	p := newServerPool(0, 0, 0, plainServer)
	p.start()
	a := mustAcquire(t, p, "a")
	ss := connectSession(t, a.server)
	p.close()
	p.close() // idempotent
	if p.size() != 0 || !ended(ss, time.Second) {
		t.Fatalf("after close: size %d", p.size())
	}
}

func TestServerPool_BuildError_Returned(t *testing.T) {
	fail := errors.New("no client")
	p := newServerPool(1, 0, 0, func(string) (*mcp.Server, error) { return nil, fail })
	p.start()
	defer p.close()
	for range 2 { // the failed build gives its slot back
		if _, err := p.acquire("a", "k", ""); !errors.Is(err, fail) {
			t.Fatalf("acquire = %v", err)
		}
	}
	if p.size() != 0 || len(p.building) != 0 {
		t.Fatalf("size %d, building %d", p.size(), len(p.building))
	}
}

func TestServerPool_ConcurrentAcquires_StayWithinTheCap(t *testing.T) {
	const maxServers = 4
	p, _ := newTestPool(t, maxServers, 0)
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Go(func() {
			e, err := p.acquire(strconv.Itoa(i%8), "k", "")
			if err == nil {
				p.release(e)
			} else if !errors.Is(err, errPoolFull) {
				t.Errorf("acquire: %v", err)
			}
		})
	}
	wg.Wait()
	if n := p.size(); n > maxServers {
		t.Fatalf("size = %d, over the cap %d", n, maxServers)
	}
}

// TestServerPool_FullPool_CountsABuildInProgress: a server being built
// holds its room, so a new key reclaims an unused one rather than taking the
// pool past its cap.
func TestServerPool_FullPool_CountsABuildInProgress(t *testing.T) {
	started := make(chan struct{})
	gate := make(chan struct{})
	p := newServerPool(2, 0, 0, func(key string) (*mcp.Server, error) {
		if key == "key-b" {
			close(started)
			<-gate
		}
		return plainServer(key)
	})
	t.Cleanup(p.close)
	p.start()
	mustAcquire(t, p, "a")
	built := make(chan error, 1)
	go func() {
		e, err := p.acquire("b", "key-b", "")
		if err == nil {
			p.release(e)
		}
		built <- err
	}()
	<-started
	mustAcquire(t, p, "c") // a and b's build fill the pool: a goes
	if p.holds("a") || !p.holds("c") {
		t.Fatalf("a kept %v, c held %v", p.holds("a"), p.holds("c"))
	}
	close(gate)
	if err := <-built; err != nil {
		t.Fatalf("acquire b: %v", err)
	}
	if n := p.size(); n != 2 {
		t.Fatalf("size = %d, want 2", n)
	}
}

func TestServerPool_ConcurrentAcquiresOfOneKey_ShareAServer(t *testing.T) {
	gate := make(chan struct{})
	p := newServerPool(1, 0, 0, func(string) (*mcp.Server, error) {
		<-gate
		return plainServer("")
	})
	p.start()
	defer p.close()
	results := make(chan *poolEntry, 2)
	for range 2 {
		go func() {
			e, err := p.acquire("a", "k", "")
			if err != nil {
				t.Error(err)
			}
			results <- e
		}()
	}
	// Both builds are under way: the cap of one counts the one building.
	deadline := time.Now().Add(5 * time.Second)
	for {
		p.mu.Lock()
		building := len(p.building)
		p.mu.Unlock()
		if building >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no build started")
		}
		time.Sleep(time.Millisecond)
	}
	close(gate)
	first, second := <-results, <-results
	if first == nil || second == nil {
		t.Fatal("an acquire failed")
	}
	if first != second || p.size() != 1 || first.calls != 2 {
		t.Fatalf("two entries for one key (same %v, size %d, calls %d)", first == second, p.size(), first.calls)
	}
}

func TestServerPool_Track(t *testing.T) {
	p, _ := newTestPool(t, 10, 0)
	a := mustAcquire(t, p, "a")
	tests := []struct {
		name string
		sid  string
	}{
		{"a session that never opened is forgotten at once", "gone"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p.claim(tt.sid, "a")
			if owner, ok := p.owner(tt.sid); !ok || owner != "a" {
				t.Fatalf("owner = %q %v", owner, ok)
			}
			p.track(tt.sid, a)
			if _, ok := p.owner(tt.sid); ok {
				t.Fatal("the owner of a session that does not exist was kept")
			}
		})
	}
	if _, ok := p.owner("unknown"); ok {
		t.Fatal("an unknown session has an owner")
	}
}

func TestServerPool_ReserveSession_BoundsOpenings(t *testing.T) {
	p := newServerPool(0, 2, 0, plainServer)
	p.start()
	defer p.close()
	if err := p.reserveSession(); err != nil {
		t.Fatal(err)
	}
	p.claim("s1", "a")
	if err := p.reserveSession(); !errors.Is(err, errSessionsFull) {
		t.Fatalf("a reservation over one live session and one opening = %v, want errSessionsFull", err)
	}
	p.unreserveSession()
	if err := p.reserveSession(); err != nil {
		t.Fatalf("after the opening ended: %v", err)
	}
	p.unreserveSession()
	p.forget("s1")
	if p.sessions() != 0 || p.opening != 0 {
		t.Fatalf("sessions %d, opening %d", p.sessions(), p.opening)
	}
	unbounded := newServerPool(0, 0, 0, plainServer)
	for range 10 {
		if err := unbounded.reserveSession(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestServerPool_ConcurrentAcquiresOfOneKey_ShareABuildError(t *testing.T) {
	gate := make(chan struct{})
	fail := errors.New("no client")
	var mu sync.Mutex
	builds := 0
	p := newServerPool(0, 0, 0, func(string) (*mcp.Server, error) {
		mu.Lock()
		builds++
		mu.Unlock()
		<-gate
		return nil, fail
	})
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := p.acquire("a", "k", "")
			errs <- err
		}()
	}
	waitFor(t, "both acquires to wait on one build", func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return len(p.building) == 1
	})
	time.Sleep(20 * time.Millisecond) // let the second one reach the wait
	close(gate)
	for range 2 {
		if err := <-errs; !errors.Is(err, fail) {
			t.Fatalf("acquire = %v", err)
		}
	}
	if builds > 2 || p.size() != 0 {
		t.Fatalf("builds %d, size %d", builds, p.size())
	}
}
