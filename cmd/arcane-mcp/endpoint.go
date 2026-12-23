// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

// endpoint.go is what HTTP endpoint mode (D56) needs of its own in this
// command: the per-client-instance version watches, the readiness of a
// server with no configured instance, and the startup line.

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/config"
)

// clientWatches are the version watches (D42, and D49's call-time check) of
// the Arcane instances clients named, one per canonical URL, shared by every
// server of that URL. At most max are kept: past that the least recently
// used is dropped, which costs only a later re-read. A watch carries no
// credential (GET /api/version is public) and dials through the
// destination guard.
type clientWatches struct {
	max    int
	policy *arcane.DestinationPolicy
	now    func() time.Time

	mu      sync.Mutex
	watches map[string]*clientWatch
}

// clientWatch is one watch and when it was last handed out.
type clientWatch struct {
	watch    *versionWatch
	lastUsed time.Time
}

// newClientWatches returns the watches of client-named instances, each
// reading through policy's transport pinned to the address its client's key
// check reached.
func newClientWatches(maxWatches int, policy *arcane.DestinationPolicy) *clientWatches {
	return &clientWatches{
		max:     max(1, maxWatches),
		policy:  policy,
		now:     time.Now,
		watches: map[string]*clientWatch{},
	}
}

// get returns the watch of the canonical URL canon at the pinned address
// addr (one watch per URL and address: a name that moves gets a new watch
// once a new key check pins the new address), created if needed.
func (cw *clientWatches) get(canon string, addr netip.Addr) *versionWatch {
	cw.mu.Lock()
	defer cw.mu.Unlock()
	now := cw.now()
	id := canon + " " + addr.String()
	if w, ok := cw.watches[id]; ok {
		w.lastUsed = now
		return w.watch
	}
	if len(cw.watches) >= cw.max {
		oldest := ""
		var at time.Time
		for k, w := range cw.watches {
			if oldest == "" || w.lastUsed.Before(at) {
				oldest, at = k, w.lastUsed
			}
		}
		delete(cw.watches, oldest)
	}
	client := &http.Client{Transport: cw.policy.PinnedTransport([]netip.Addr{addr}), Timeout: readinessTimeout, CheckRedirect: arcane.SameOriginRedirect}
	vw := newVersionWatchWith(arcane.URLOrigin(canon), canon, client)
	// A client's Arcane, possibly a fake run by whoever reaches the
	// endpoint: its version is the client's business, logged at debug.
	vw.quiet = true
	cw.watches[id] = &clientWatch{watch: vw, lastUsed: now}
	return vw
}

// endpointCheckTimeout bounds a key check of endpoint mode, connection and
// answer: the client's Arcane is anyone's, and a check that hangs holds one
// of the gate's few check slots.
const endpointCheckTimeout = 3 * time.Second

// maxPins bounds the pinned addresses kept, as the gate bounds its accepted
// keys.
const maxPins = 4096

// pinStore keeps, per client URL and key, the address its last successful
// key check reached and until when it counts (the accepted-key TTL): the
// server built for that key dials that address alone (D56).
type pinStore struct {
	ttl time.Duration
	now func() time.Time

	mu   sync.Mutex
	pins map[string]pin
}

// pin is one pinned address and its expiry.
type pin struct {
	addr  netip.Addr
	until time.Time
}

func newPinStore(ttl time.Duration) *pinStore {
	return &pinStore{ttl: ttl, now: time.Now, pins: map[string]pin{}}
}

// pinID is the store's key of key on canon: a hash, so no key is a map key.
func pinID(canon, key string) string {
	sum := sha256.Sum256([]byte(canon + "\x00" + key))
	return hex.EncodeToString(sum[:])
}

// put pins addr for key on canon.
func (ps *pinStore) put(canon, key string, addr netip.Addr) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	now := ps.now()
	if len(ps.pins) >= maxPins {
		for id, p := range ps.pins {
			if !now.Before(p.until) {
				delete(ps.pins, id)
			}
		}
		for id := range ps.pins {
			if len(ps.pins) < maxPins {
				break
			}
			delete(ps.pins, id)
		}
	}
	ps.pins[pinID(canon, key)] = pin{addr: addr, until: now.Add(ps.ttl)}
}

// get returns the address pinned for key on canon, unless it has expired.
func (ps *pinStore) get(canon, key string) (netip.Addr, bool) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	id := pinID(canon, key)
	p, ok := ps.pins[id]
	if !ok {
		return netip.Addr{}, false
	}
	if !ps.now().Before(p.until) {
		delete(ps.pins, id)
		return netip.Addr{}, false
	}
	return p.addr, true
}

// len is the number of watches kept.
func (cw *clientWatches) len() int {
	cw.mu.Lock()
	defer cw.mu.Unlock()
	return len(cw.watches)
}

// endpointReadiness answers /readyz in endpoint mode: there is no
// configured instance to check, and an unauthenticated probe must never
// make the server reach an Arcane a client named, so it is ready while it
// serves and 503 while it drains. The JSON form has the catalog's version
// and no instances.
type endpointReadiness struct {
	stopping <-chan struct{}
}

// ServeHTTP implements http.Handler.
func (er endpointReadiness) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	stopping := isClosed(er.stopping)
	if wantsJSON(r) {
		ans := readyzSetAnswer{Status: "ready", CatalogVersion: catalogVersion.String(), Instances: []readyzInstance{}}
		code := http.StatusOK
		if stopping {
			ans.Status, ans.Reason, code = "not ready", "shutting down", http.StatusServiceUnavailable
		}
		writeJSON(w, code, ans)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if stopping {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, "not ready: shutting down\n")
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, "ready\n")
}

// versionWatches implements readyzHandler: none is read at startup.
func (endpointReadiness) versionWatches() []*versionWatch { return nil }

// logEndpointMode writes the startup line of endpoint mode, at WARN: a
// missing ARCANE_URL (a typo, a dotenv file no longer read, a secret that
// failed to arrive) starts an open endpoint, and that must not pass
// unnoticed. It says who can use it, which networks it reaches and how to
// serve one Arcane instead.
func logEndpointMode(cfg *config.Config) {
	if !cfg.HTTPEndpoint {
		return
	}
	networks := config.DefaultHTTPArcaneNetworks
	if p, err := cfg.NetworkPolicy(); err == nil {
		networks = p.String()
	}
	slog.Warn("endpoint mode: there is no ARCANE_URL, so this server is an open endpoint. Anyone who reaches it can use it with any Arcane they name in X-Arcane-URL and a key that Arcane accepts, and it connects to the networks in arcaneNetworks for them. To serve one Arcane instead, set ARCANE_URL",
		"clientsSend", "X-Arcane-URL and X-Arcane-API-Key (or Authorization: Bearer)",
		"arcaneNetworks", networks,
		"neverReached", "cloud metadata and link-local addresses")
}

// warnSharedClientAddress warns, in endpoint mode, when the listener is
// loopback or a unix socket and no trusted proxy is configured: that is the
// shape of a reverse proxy on the same machine, which every client then
// reaches the server through, so they all share one client address and its
// per-address limits (the auth-failure budget, which endpoint mode charges
// for every key check, the checks in flight and the servers per client).
// One client could then hold them for everyone.
func warnSharedClientAddress(cfg *config.Config, addr net.Addr) {
	if !cfg.HTTPEndpoint || len(cfg.HTTPTrustedProxies) > 0 {
		return
	}
	switch a := addr.(type) {
	case *net.UnixAddr:
	case *net.TCPAddr:
		if !a.IP.IsLoopback() {
			return
		}
	default:
		return
	}
	slog.Warn("endpoint mode on a loopback address or a unix socket without ARCANE_MCP_HTTP_TRUSTED_PROXIES: behind a reverse proxy every client arrives from the proxy's address and shares one budget, two key checks in flight and ARCANE_MCP_HTTP_MAX_API_KEYS_PER_CLIENT servers, so one client can block new keys for everyone. Set ARCANE_MCP_HTTP_TRUSTED_PROXIES and ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER to the proxy",
		"addr", addr.String())
}
