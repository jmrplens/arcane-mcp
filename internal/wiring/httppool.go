// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Errors of serverPool.acquire and serverPool.reserveSession.
var (
	// errPoolFull: every server holds a live session or a call in flight,
	// and none can make room for a new key.
	errPoolFull = errors.New("too many Arcane API keys in use at once")
	// errSessionsFull: the live sessions are at the cap.
	errSessionsFull = errors.New("too many sessions at once")
	// errOwnerFull: the client address that asks for a new key's server
	// already holds maxPerOwner servers in use (endpoint mode).
	errOwnerFull = errors.New("too many Arcane API keys in use from this client address")
)

// serverPool keeps one MCP server per Arcane API key for the Streamable HTTP
// transport, bounded in number and reclaimed when unused.
//
// Without ARCANE_MCP_HTTP_TOKEN anyone who reaches the listener can present
// a new X-Arcane-API-Key, and each one used to build a server that was kept
// for the life of the process. The pool caps the number of servers
// (maxServers) and the live sessions over all of them (maxSessions).
//
// A server is only ever removed when nobody uses it: no live session and no
// call in flight. Such a server is reclaimed after idleTimeout, or at once
// when a new key needs its room (the least recently used first). When every
// server is in use a new key is refused (errPoolFull) rather than ending
// someone else's session: otherwise anyone could cut the sessions of others
// short by cycling through keys. Sessions end on their own when idle (the
// SDK's session timeout) or when their client deletes them, which is what
// eventually frees a server.
//
// The pool also records which key opened each session (owners), so that a
// request presenting a session can be refused when it carries another key.
//
// On the stateless transport the SDK gives each POST a session that ends with
// its answer, so a server is in use exactly while a request runs on it, and
// owners stays empty.
type serverPool struct {
	maxServers  int
	maxSessions int
	// maxPerOwner bounds the servers one client address holds (0: no
	// bound): the address a server was built for owns it until it is
	// removed.
	maxPerOwner int
	idleTimeout time.Duration
	build       func(key string) (*mcp.Server, error)
	now         func() time.Time

	mu      sync.Mutex
	entries map[string]*poolEntry
	// building holds the servers being built outside the lock, so that two
	// new keys arriving together cannot take the pool past maxServers and
	// two requests of one key share one build.
	building map[string]*pendingBuild
	// opening counts requests that may create a session and have not yet
	// been tracked, so that concurrent ones cannot take the sessions past
	// maxSessions.
	opening int
	// owners maps a live session ID to the ID of the key that opened it.
	owners map[string]string
	// uses counts every use of every server; it orders recency for
	// victimLocked, which the clock cannot do: a coarse clock (Windows)
	// gives consecutive uses the same instant.
	uses uint64

	stop     chan struct{}
	stopOnce sync.Once
	done     chan struct{}
}

// pendingBuild is a server being built; done is closed when it is in the pool or
// has failed with err.
type pendingBuild struct {
	done  chan struct{}
	err   error
	owner string
}

// poolEntry is the server of one key.
type poolEntry struct {
	id     string
	server *mcp.Server
	// owner is the client address the server was built for ("" when the
	// pool bounds no address).
	owner string
	// lastUsed is the wall time of the last use, for the idle sweep.
	lastUsed time.Time
	// lastUse is the pool's use counter at the last use, for the least
	// recently used order.
	lastUse uint64
	// calls counts the requests being served with this server: they hold it
	// even before their session exists or after it has ended.
	calls int
}

func newServerPool(maxServers, maxSessions int, idleTimeout time.Duration, build func(key string) (*mcp.Server, error)) *serverPool {
	return &serverPool{
		maxServers:  maxServers,
		maxSessions: maxSessions,
		idleTimeout: idleTimeout,
		build:       build,
		now:         time.Now,
		entries:     map[string]*poolEntry{},
		building:    map[string]*pendingBuild{},
		owners:      map[string]string{},
		stop:        make(chan struct{}),
		done:        make(chan struct{}),
	}
}

// start runs the idle sweep until close; it is a no-op without an idle
// timeout.
func (p *serverPool) start() {
	if p.idleTimeout <= 0 {
		close(p.done)
		return
	}
	interval := min(max(p.idleTimeout/4, 10*time.Millisecond), time.Minute)
	go func() {
		defer close(p.done)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-p.stop:
				return
			case <-t.C:
				p.evictIdle()
			}
		}
	}()
}

// close stops the idle sweep and closes every session of every server.
func (p *serverPool) close() {
	p.stopOnce.Do(func() { close(p.stop) })
	<-p.done
	p.mu.Lock()
	victims := make([]*poolEntry, 0, len(p.entries))
	for id, e := range p.entries {
		victims = append(victims, e)
		delete(p.entries, id)
	}
	p.mu.Unlock()
	for _, e := range victims {
		closeSessions(e.server)
	}
}

// acquire returns the entry of key (whose ID is id), building its server if
// the pool does not hold one, and counts a call on it; the caller must
// release it. Concurrent first requests of one key share one build. A new
// key at a full pool reclaims an unused server first, and is refused with
// errPoolFull when there is none.
func (p *serverPool) acquire(id, key, owner string) (*poolEntry, error) {
	p.mu.Lock()
	for {
		if e, ok := p.entries[id]; ok {
			p.useLocked(e)
			p.mu.Unlock()
			return e, nil
		}
		b, ok := p.building[id]
		if !ok {
			break
		}
		p.mu.Unlock()
		<-b.done
		if b.err != nil {
			return nil, b.err
		}
		p.mu.Lock()
	}
	if p.maxPerOwner > 0 && owner != "" && p.ownedLocked(owner) >= p.maxPerOwner {
		// The address's own unused servers make room first; its servers in
		// use, and everyone else's, are never touched.
		victim := p.victimOfLocked(owner)
		if victim == nil {
			p.mu.Unlock()
			return nil, errOwnerFull
		}
		delete(p.entries, victim.id)
	}
	if p.maxServers > 0 && len(p.entries)+len(p.building) >= p.maxServers {
		victim := p.victimLocked()
		if victim == nil {
			p.mu.Unlock()
			return nil, errPoolFull
		}
		// An unused server has no session to close.
		delete(p.entries, victim.id)
		slog.Debug("HTTP: reclaimed the least recently used unused Arcane key's server to make room", "maxApiKeys", p.maxServers)
	}
	b := &pendingBuild{done: make(chan struct{}), owner: owner}
	p.building[id] = b
	p.mu.Unlock()

	// Built outside the lock: registering a surface is not free, and other
	// keys must not wait for it.
	server, err := p.build(key)

	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.building, id)
	b.err = err
	close(b.done)
	if err != nil {
		return nil, err
	}
	e := &poolEntry{id: id, server: server, owner: owner}
	p.entries[id] = e
	p.useLocked(e)
	return e, nil
}

// lookup returns the entry of id if the pool holds one, counting a call on it
// (released with release); it never builds a server.
func (p *serverPool) lookup(id string) *poolEntry {
	p.mu.Lock()
	defer p.mu.Unlock()
	e, ok := p.entries[id]
	if !ok {
		return nil
	}
	p.useLocked(e)
	return e
}

func (p *serverPool) useLocked(e *poolEntry) {
	p.touchLocked(e)
	e.calls++
}

// touchLocked records a use of e now.
func (p *serverPool) touchLocked(e *poolEntry) {
	p.uses++
	e.lastUse = p.uses
	e.lastUsed = p.now()
}

// release ends a call counted by acquire or lookup on e.
func (p *serverPool) release(e *poolEntry) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if e.calls > 0 {
		e.calls--
	}
	p.touchLocked(e)
}

// reserveSession makes room for a session a request may open; the caller
// gives it back with unreserveSession once the session is tracked (or was
// never opened).
func (p *serverPool) reserveSession() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.maxSessions > 0 && len(p.owners)+p.opening >= p.maxSessions {
		return errSessionsFull
	}
	p.opening++
	return nil
}

func (p *serverPool) unreserveSession() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.opening--
}

// owner returns the ID of the key that opened session sid, if the session is
// live.
func (p *serverPool) owner(sid string) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	id, ok := p.owners[sid]
	return id, ok
}

// claim records that session sid belongs to the key whose ID is id. The
// handler calls it when the answer that creates the session is about to be
// sent, before the client can learn the session ID.
func (p *serverPool) claim(sid, id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.owners[sid] = id
}

// track follows a session claimed by the request that has just created it on
// e's server: its owner is forgotten when it ends, or at once if it has
// already ended (an initialize that failed, a client gone).
func (p *serverPool) track(sid string, e *poolEntry) {
	var session *mcp.ServerSession
	for ss := range e.server.Sessions() {
		if ss.ID() == sid {
			session = ss
			break
		}
	}
	if session == nil {
		p.forget(sid)
		return
	}
	go func() {
		_ = session.Wait()
		p.forget(sid)
	}()
}

func (p *serverPool) forget(sid string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.owners, sid)
}

// unusedLocked reports whether e can be removed: no call in flight and no
// live session.
func unusedLocked(e *poolEntry) bool {
	return e.calls == 0 && !hasSessions(e.server)
}

// victimLocked picks the server a new key replaces: the least recently used
// unused one, or nil.
func (p *serverPool) victimLocked() *poolEntry {
	return p.victimOfLocked("")
}

// victimOfLocked is victimLocked among the servers owner holds ("" for
// every server).
func (p *serverPool) victimOfLocked(owner string) *poolEntry {
	var victim *poolEntry
	for _, e := range p.entries {
		if (owner == "" || e.owner == owner) && unusedLocked(e) && (victim == nil || e.lastUse < victim.lastUse) {
			victim = e
		}
	}
	return victim
}

// ownedLocked counts the servers owner holds or is having built.
func (p *serverPool) ownedLocked(owner string) int {
	n := 0
	for _, e := range p.entries {
		if e.owner == owner {
			n++
		}
	}
	for _, b := range p.building {
		if b.owner == owner {
			n++
		}
	}
	return n
}

// evictIdle drops every unused server that has not been used for
// idleTimeout.
func (p *serverPool) evictIdle() {
	cutoff := p.now().Add(-p.idleTimeout)
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, e := range p.entries {
		if !e.lastUsed.After(cutoff) && unusedLocked(e) {
			delete(p.entries, id)
			slog.Debug("HTTP: reclaimed an unused Arcane key's server", "idleTimeout", p.idleTimeout)
		}
	}
}

// size is the number of servers the pool holds.
func (p *serverPool) size() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.entries)
}

// sessions is the number of live sessions the pool knows the owner of.
func (p *serverPool) sessions() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.owners)
}

func hasSessions(s *mcp.Server) bool {
	for range s.Sessions() {
		return true
	}
	return false
}

func closeSessions(s *mcp.Server) {
	for ss := range s.Sessions() {
		_ = ss.Close()
	}
}
