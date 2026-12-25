// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// HTTP authentication modes (ARCANE_MCP_HTTP_AUTH).
const (
	// AuthModeToken: the Bearer token is the shared ARCANE_MCP_HTTP_TOKEN
	// (none: the endpoint is open) and the Arcane key travels in
	// X-Arcane-API-Key or comes from the configuration.
	AuthModeToken = "token"
	// AuthModeAPIKey: the Bearer token is the caller's own Arcane API key,
	// checked against Arcane before anything is built for it.
	AuthModeAPIKey = "apikey"
)

// ErrKeyRejected is what AuthOptions.Verify returns when Arcane refuses a
// key (401). Any other error means Arcane could not say.
var ErrKeyRejected = errors.New("arcane refused the API key")

// Bounds of the apikey mode's checks against Arcane.
const (
	// maxCachedKeys bounds the keys remembered as accepted. Only a key Arcane
	// accepted gets in, so the cap is about the number of real keys; past it
	// one is forgotten and checked again on its next request.
	maxCachedKeys = 4096
	// maxConcurrentVerifications bounds the checks in flight at once over
	// every caller; one more is refused with 503 rather than queued, so a
	// burst of unknown keys cannot pile up requests to Arcane.
	maxConcurrentVerifications = 16
	// verifyTimeout bounds one check, unless AuthOptions.VerifyTimeout
	// says otherwise (endpoint mode: a few seconds).
	verifyTimeout = 10 * time.Second
	// maxChecksPerAddress bounds, in endpoint mode, the checks one client
	// address has in flight, so that a tarpit it runs cannot hold the
	// shared slots.
	maxChecksPerAddress = 2
	// maxBearerBytes is the longest key that is sent to Arcane at all; a
	// longer one is refused (and counted) here. Arcane's keys are far
	// shorter.
	maxBearerBytes = 512
)

// AuthOptions configures NewAuthGate.
type AuthOptions struct {
	// Mode is AuthModeToken (also when empty) or AuthModeAPIKey.
	Mode string
	// Token is the shared bearer token of token mode ("" for none).
	Token string
	// Verify asks Arcane whether key is valid (apikey mode): nil when it is,
	// ErrKeyRejected when Arcane refuses it, another error when Arcane
	// could not be asked.
	Verify func(ctx context.Context, instance, key string) error
	// Instance names the Arcane instance a request is for (see
	// HTTPHandler.ResolveInstance), or gives the refusal to answer it with
	// (status not 0). Nil: one unnamed instance. In apikey mode the key is
	// checked against that instance, and accepted for it alone.
	Instance func(r *http.Request) (name string, refuse func(http.ResponseWriter, *http.Request), unlisted bool)
	// CacheTTL is how long an accepted key is trusted without asking again.
	CacheTTL time.Duration
	// VerifyTimeout bounds one check of Verify (0: verifyTimeout).
	VerifyTimeout time.Duration
	// Pinned, in endpoint mode, reports whether a key accepted on an
	// instance still has the address its check reached pinned (D56): a key
	// the gate holds as accepted without one is checked again here, through
	// the slots, the per-address limit and the budget, rather than by the
	// server's build.
	Pinned func(instance, key string) bool
	// Endpoint is HTTP endpoint mode (D56), which runs as apikey mode with
	// the instance named by the client: the key may also travel in
	// X-Arcane-API-Key, and every check that does not accept it (a refused
	// destination, an Arcane that does not answer like Arcane, one that is
	// unreachable) counts against the client address's budget, so the gate
	// cannot be used to map which addresses answer.
	Endpoint bool
	// ConfiguredKey, in token mode without a token, is the configured key
	// of an instance: a client's X-Arcane-API-Key that differs from it is
	// checked with Verify before anything is built for it (D56: otherwise
	// any string fills the server pool). Nil (or no Verify): no check.
	ConfiguredKey func(instance string) string
	// MaxFailures failed authentications per client address and
	// FailureWindow are allowed (0: no budget).
	MaxFailures   int
	FailureWindow time.Duration
	// NetworkFactor sizes the IPv6 /48 aggregate of that budget: a /48 is
	// blocked after NetworkFactor × MaxFailures refused credentials in one
	// window (0: no aggregate; each /64 keeps its own budget).
	NetworkFactor int
	// TrustedProxies and TrustedProxyHeader decide the client address
	// behind a reverse proxy (see clientAddr).
	TrustedProxies     []string
	TrustedProxyHeader string
}

// callerKey carries the Arcane key an apikey-mode request authenticated
// with to HTTPHandler.
type callerKey struct{}

// callerAddr carries the client address the gate charges to HTTPHandler.
type callerAddr struct{}

// callerAddrFrom returns the client address the gate saw for r.
func callerAddrFrom(ctx context.Context) (string, bool) {
	a, ok := ctx.Value(callerAddr{}).(string)
	return a, ok
}

// callerKeyFrom returns the Arcane key the gate authenticated r with.
func callerKeyFrom(ctx context.Context) (string, bool) {
	k, ok := ctx.Value(callerKey{}).(string)
	return k, ok
}

// keyID is the ID of an Arcane key: its SHA-256, so that the key itself is
// never a map key.
func keyID(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// AuthGate authenticates /mcp requests before the endpoint reads them (see
// NewAuthGate).
type AuthGate struct {
	// open: token mode without a token, nothing to check.
	open bool
	// probeOpen: open, but a client key other than the configured one is
	// checked with verify (ConfiguredKey).
	probeOpen bool
	// endpoint: AuthOptions.Endpoint.
	endpoint bool
	// pinned: AuthOptions.Pinned.
	pinned func(instance, key string) bool
	// configured: AuthOptions.ConfiguredKey.
	configured func(instance string) string
	// timeout bounds one check.
	timeout time.Duration
	// checking counts the checks each client address has in flight
	// (endpoint mode).
	checking map[string]int
	mode     string
	token    []byte
	verify   func(ctx context.Context, instance, key string) error
	instance func(r *http.Request) (name string, refuse func(http.ResponseWriter, *http.Request), unlisted bool)
	ttl      time.Duration
	budget   *authBudget
	addrs    clientAddr
	next     http.Handler
	now      func() time.Time

	slots chan struct{}

	mu       sync.Mutex
	accepted map[string]time.Time
	inflight map[string]*verification
}

// verification is a check of one key in flight, shared by the requests that
// present the key meanwhile.
type verification struct {
	done chan struct{}
	err  error
}

// NewAuthGate returns next behind the HTTP authentication of opts, which
// decides who may use the endpoint before any body is read.
//
// Token mode is the transport's original check: with a token every request
// needs "Authorization: Bearer <token>" (the token compared in constant
// time, the scheme in any case), without
// one the gate lets everything through. Apikey mode reads the Bearer token
// as the caller's Arcane API key: a key Arcane accepted within the last
// CacheTTL passes at once; any other is checked with opts.Verify first,
// concurrent checks of one key share one call, and an accepted key is
// handed to the endpoint, which runs the request as that key (its server,
// its session binding). An X-Arcane-API-Key that disagrees with the Bearer
// is refused (400): one request, one identity.
//
// Every refusal is a JSON-RPC error made without reading the body (Refuse):
// 401 with WWW-Authenticate for a missing or wrong credential, 429 with
// Retry-After for a client address that has spent its failure budget, 503
// with Retry-After when Arcane cannot be asked. A wrong token, and a key
// Arcane refused (or too long to be one), count against the budget of the
// client address; a missing credential and an Arcane that could not answer
// do not. A blocked address is refused before its credential is looked at,
// except, in apikey mode, a key already accepted: that answer comes from
// memory, so it costs Arcane nothing, and it keeps the clients behind one
// NAT or proxy working while one of them guesses. A blocked address can
// thus tell a cached key (served) from an unknown one (429), which is
// harmless: finding a cached key by guessing means guessing an Arcane key
// (256 bits).
func NewAuthGate(opts AuthOptions, next http.Handler) (*AuthGate, error) {
	addrs, err := newClientAddr(opts.TrustedProxies, opts.TrustedProxyHeader)
	if err != nil {
		return nil, err
	}
	g := &AuthGate{
		mode:       opts.Mode,
		timeout:    cmp.Or(opts.VerifyTimeout, verifyTimeout),
		checking:   map[string]int{},
		endpoint:   opts.Endpoint,
		pinned:     opts.Pinned,
		configured: opts.ConfiguredKey,
		verify:     opts.Verify,
		instance:   opts.Instance,
		ttl:        opts.CacheTTL,
		budget:     newAuthBudget(opts.MaxFailures, opts.FailureWindow, opts.NetworkFactor),
		addrs:      addrs,
		next:       next,
		now:        time.Now,
		slots:      make(chan struct{}, maxConcurrentVerifications),
		accepted:   map[string]time.Time{},
		inflight:   map[string]*verification{},
	}
	switch opts.Mode {
	case "", AuthModeToken:
		g.mode = AuthModeToken
		if opts.Endpoint {
			return nil, errors.New("endpoint mode checks every key against the client's Arcane: it runs as apikey mode")
		}
		if opts.Token == "" {
			// No token to check: only a client's own key, when one can be
			// checked.
			g.open = true
			g.probeOpen = opts.Verify != nil && opts.ConfiguredKey != nil && opts.CacheTTL > 0
			return g, nil
		}
		g.token = []byte(opts.Token)
	case AuthModeAPIKey:
		if opts.Token != "" {
			return nil, errors.New("a shared token cannot be used in apikey mode: the Bearer token is the caller's Arcane API key")
		}
		if opts.Verify == nil || opts.CacheTTL <= 0 {
			return nil, errors.New("apikey mode needs a key check and a positive cache TTL")
		}
	default:
		return nil, fmt.Errorf("unknown HTTP authentication mode %q", opts.Mode)
	}
	return g, nil
}

// Forget drops key from the keys Arcane accepted, so that its next request
// is checked again: the caller saw Arcane refuse it (revoked, expired).
func (g *AuthGate) Forget(instance, key string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.accepted, keyID(poolKey(instance, key)))
}

// bearerToken returns the token of an "Authorization: Bearer <token>"
// header; the scheme is matched without regard to case (RFC 9110 section
// 11.1).
func bearerToken(r *http.Request) (string, bool) {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token = strings.TrimSpace(token)
	return token, token != ""
}

// ServeHTTP implements http.Handler.
func (g *AuthGate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if g.open && !g.probeOpen {
		g.next.ServeHTTP(w, r)
		return
	}
	addr := g.addrs.of(r)
	if g.open {
		g.serveOpenToken(w, r, addr)
		return
	}
	if g.mode == AuthModeAPIKey {
		g.serveAPIKey(w, r, addr)
		return
	}
	if g.refuseBlocked(w, r, addr) {
		return
	}
	token, ok := bearerToken(r)
	if ok && subtle.ConstantTimeCompare([]byte(token), g.token) == 1 {
		g.next.ServeHTTP(w, r)
		return
	}
	if r.Header.Get("Authorization") != "" {
		g.fail(addr, "wrong token")
	}
	w.Header().Set(authenticateHeader, "Bearer")
	Refuse(w, r, http.StatusUnauthorized, "unauthorized: send the server's token as Authorization: Bearer <ARCANE_MCP_HTTP_TOKEN>")
}

// serveOpenToken is ServeHTTP in token mode without a token, when client
// keys are checked: a request without X-Arcane-API-Key, with the
// instance's configured key, or for an instance the endpoint refuses
// anyway, passes as before; another key is checked against its instance
// before anything is built for it, as apikey mode checks a Bearer.
func (g *AuthGate) serveOpenToken(w http.ResponseWriter, r *http.Request, addr string) {
	key := strings.TrimSpace(r.Header.Get(CallerHeader))
	if key == "" {
		g.next.ServeHTTP(w, r)
		return
	}
	instance := ""
	if g.instance != nil {
		var refuse func(http.ResponseWriter, *http.Request)
		if instance, refuse, _ = g.instance(r); refuse != nil {
			g.next.ServeHTTP(w, r)
			return
		}
	}
	if subtle.ConstantTimeCompare([]byte(key), []byte(g.configured(instance))) == 1 {
		g.next.ServeHTTP(w, r)
		return
	}
	if !g.isAccepted(keyID(poolKey(instance, key))) {
		if g.refuseBlocked(w, r, addr) {
			return
		}
		if !g.check(w, r, addr, instance, key) {
			return
		}
	}
	g.next.ServeHTTP(w, r)
}

// apiKeyOf is the key of an apikey-mode request, and a refusal when there
// is none or two that differ. In endpoint mode the key may come from
// X-Arcane-API-Key as well as from the Bearer.
func (g *AuthGate) apiKeyOf(r *http.Request) (key string, refuse func(w http.ResponseWriter, r *http.Request)) {
	key, ok := bearerToken(r)
	other := strings.TrimSpace(r.Header.Get(CallerHeader))
	if g.endpoint && !ok && other != "" {
		key, ok, other = other, true, ""
	}
	switch {
	case !ok && g.endpoint:
		return "", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set(authenticateHeader, "Bearer")
			Refuse(w, r, http.StatusUnauthorized, "unauthorized: send your Arcane API key in the "+CallerHeader+" header (or as Authorization: Bearer <key>), and your Arcane's base URL in "+InstanceHeader)
		}
	case !ok:
		return "", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set(authenticateHeader, "Bearer")
			Refuse(w, r, http.StatusUnauthorized, "unauthorized: send your Arcane API key as Authorization: Bearer <key> (this server runs ARCANE_MCP_HTTP_AUTH=apikey)")
		}
	case other != "" && subtle.ConstantTimeCompare([]byte(other), []byte(key)) != 1:
		msg := "two different credentials: this server (ARCANE_MCP_HTTP_AUTH=apikey) takes the Arcane API key from Authorization: Bearer, so drop " + CallerHeader
		if g.endpoint {
			msg = "two different credentials: " + CallerHeader + " and Authorization: Bearer carry different keys, so send one of them"
		}
		return "", func(w http.ResponseWriter, r *http.Request) { Refuse(w, r, http.StatusBadRequest, msg) }
	}
	return key, nil
}

// serveAPIKey is ServeHTTP in apikey mode.
func (g *AuthGate) serveAPIKey(w http.ResponseWriter, r *http.Request, addr string) {
	key, refuse := g.apiKeyOf(r)
	if refuse != nil {
		refuse(w, r)
		return
	}
	instance, ok := g.resolveInstance(w, r, addr)
	if !ok {
		return
	}
	id := keyID(poolKey(instance, key))
	if !g.isAccepted(id) || (g.pinned != nil && !g.pinned(instance, key)) {
		if g.refuseBlocked(w, r, addr) {
			return
		}
		if !g.check(w, r, addr, instance, key) {
			return
		}
	}
	ctx := context.WithValue(r.Context(), callerKey{}, key)
	g.next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, callerAddr{}, addr)))
}

// resolveInstance returns the instance r is for, or refuses r and returns
// false. An unlisted instance answered before the key is looked at would
// let anyone list the configured names without limit (403 here, 401 for a
// listed one): it counts as a failed authentication, and a blocked address
// gets the 429 every other attempt gets, listed name or not. A missing or
// repeated header is not counted.
func (g *AuthGate) resolveInstance(w http.ResponseWriter, r *http.Request, addr string) (string, bool) {
	if g.instance == nil {
		return "", true
	}
	instance, refuse, unlisted := g.instance(r)
	if refuse == nil {
		return instance, true
	}
	if unlisted {
		if g.refuseBlocked(w, r, addr) {
			return "", false
		}
		g.fail(addr, "an Arcane instance this server does not serve")
	}
	refuse(w, r)
	return "", false
}

// check asks Arcane about key (whose ID is id) and refuses r unless Arcane
// accepted it.
func (g *AuthGate) check(w http.ResponseWriter, r *http.Request, addr, instance, key string) bool {
	if g.endpoint {
		// The client's Arcane is anyone's: a check costs the address's
		// budget when it starts, so a tarpit's checks are paid for before
		// they hold anything, and each address has at most two in flight.
		if !g.takeCheck(addr) {
			slog.Info("HTTP request refused: too many key checks in flight from one address", "addr", addr, "max", maxChecksPerAddress)
			w.Header().Set(retryAfterHeader, retryAfterSeconds)
			Refuse(w, r, http.StatusTooManyRequests, "too many API key checks from this address at once, retry later")
			return false
		}
		defer g.giveCheck(addr)
		g.charge(addr, "a key check (endpoint mode)")
	}
	var err error
	if len(key) > maxBearerBytes {
		err = ErrKeyRejected
	} else {
		err = g.verifyShared(r.Context(), instance, key)
	}
	switch {
	case err == nil:
		return true
	case errors.Is(err, ErrKeyRejected):
		if !g.endpoint {
			// Endpoint mode charged the check when it started.
			g.fail(addr, "Arcane refused the API key")
		}
		w.Header().Set(authenticateHeader, `Bearer error="invalid_token"`)
		Refuse(w, r, http.StatusUnauthorized, "unauthorized: Arcane does not accept this API key")
	case errors.Is(err, errVerifyBusy):
		slog.Warn("HTTP request refused: too many API key checks in flight", "max", maxConcurrentVerifications)
		w.Header().Set(retryAfterHeader, retryAfterSeconds)
		Refuse(w, r, http.StatusServiceUnavailable, "too many API keys are being checked at once, retry later")
	case g.endpoint:
		g.refuseEndpointCheck(w, r, addr, instance, err)
	default:
		slog.Warn("HTTP request refused: could not check the API key with Arcane", "error", err)
		w.Header().Set(retryAfterHeader, retryAfterSeconds)
		Refuse(w, r, http.StatusServiceUnavailable, "could not check the API key with Arcane, retry later")
	}
	return false
}

// refuseEndpointCheck answers a key check of endpoint mode that neither
// accepted nor refused the key: the client's Arcane URL resolved to an
// address the server does not connect to (403), or did not answer as Arcane
// does (503). Both count against the client address's budget: an answer
// per address would otherwise map the networks the server reaches. Neither
// says more than that: nothing upstream reaches the client.
func (g *AuthGate) refuseEndpointCheck(w http.ResponseWriter, r *http.Request, addr, instance string, err error) {
	// The check was charged when it started.
	if errors.Is(err, arcane.ErrDestinationRefused) {
		slog.Info("HTTP request refused: an Arcane URL on an address this server does not connect to", "addr", addr, "arcane", loggedOrigin(instance))
		Refuse(w, r, http.StatusForbidden, InstanceHeader+" names an address this server does not connect to")
		return
	}
	// The error names the URL with its path: the log gets the scheme and
	// host only (D56).
	slog.Info("HTTP request refused: could not check the API key with the client's Arcane", "arcane", loggedOrigin(instance))
	w.Header().Set(retryAfterHeader, retryAfterSeconds)
	Refuse(w, r, http.StatusServiceUnavailable, "could not check the API key with the Arcane at "+InstanceHeader+", retry later")
}

// errVerifyBusy: maxConcurrentVerifications checks are in flight.
var errVerifyBusy = errors.New("too many API key checks in flight")

// verifyShared checks key, sharing a check of the same key already in
// flight, and remembers an accepted key for the TTL. The check outlives a
// client that leaves, so the others waiting on it get its answer.
func (g *AuthGate) verifyShared(ctx context.Context, instance, key string) error {
	id := keyID(poolKey(instance, key))
	g.mu.Lock()
	if v, ok := g.inflight[id]; ok {
		g.mu.Unlock()
		select {
		case <-v.done:
			return v.err
		case <-ctx.Done():
			return fmt.Errorf("waiting for the key check: %w", ctx.Err())
		}
	}
	select {
	case g.slots <- struct{}{}:
	default:
		g.mu.Unlock()
		return errVerifyBusy
	}
	v := &verification{done: make(chan struct{})}
	g.inflight[id] = v
	g.mu.Unlock()

	vctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), g.timeout)
	v.err = g.verify(vctx, instance, key)
	cancel()
	<-g.slots

	g.mu.Lock()
	delete(g.inflight, id)
	if v.err == nil {
		g.acceptLocked(id)
	}
	g.mu.Unlock()
	close(v.done)
	return v.err
}

// isAccepted reports whether the key whose ID is id was accepted by Arcane
// within the TTL.
func (g *AuthGate) isAccepted(id string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	until, ok := g.accepted[id]
	if !ok {
		return false
	}
	if !g.now().Before(until) {
		delete(g.accepted, id)
		return false
	}
	return true
}

// acceptLocked remembers id until the TTL ends, forgetting expired keys
// (and, past the cap, one other) to make room.
func (g *AuthGate) acceptLocked(id string) {
	now := g.now()
	if _, ok := g.accepted[id]; !ok && len(g.accepted) >= maxCachedKeys {
		for k, until := range g.accepted {
			if !now.Before(until) {
				delete(g.accepted, k)
			}
		}
		for k := range g.accepted {
			if len(g.accepted) < maxCachedKeys {
				break
			}
			delete(g.accepted, k)
		}
	}
	g.accepted[id] = now.Add(g.ttl)
}

// takeCheck counts a check from addr, unless it has maxChecksPerAddress
// in flight.
func (g *AuthGate) takeCheck(addr string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.checking[addr] >= maxChecksPerAddress {
		return false
	}
	g.checking[addr]++
	return true
}

// giveCheck ends a check counted by takeCheck.
func (g *AuthGate) giveCheck(addr string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.checking[addr]--
	if g.checking[addr] <= 0 {
		delete(g.checking, addr)
	}
}

// charge counts a key check against addr's budget, as fail does, without
// calling it a refusal.
func (g *AuthGate) charge(addr, reason string) {
	if g.budget.failNetwork(addr) {
		slog.Warn("HTTP: an IPv6 /48 made too many key checks across its /64s and is refused until the window ends",
			"network", networkOf(addr), "maxFailures", g.budget.networkMax(), "window", g.budget.window, "last", reason)
	}
	if g.budget.fail(addr) {
		slog.Warn("HTTP: a client address spent its auth-failure budget (endpoint mode counts every key check) and is refused until the window ends",
			"addr", addr, "maxFailures", g.budget.max, "window", g.budget.window, "last", reason)
	}
}

// fail charges a failed authentication to addr.
func (g *AuthGate) fail(addr, reason string) {
	// Every caller of fail refuses a credential the request carried (or, in
	// apikey mode, a key presented for an unlisted instance, never checked), which
	// is what the /48 aggregate counts.
	if g.budget.failNetwork(addr) {
		slog.Warn("HTTP: an IPv6 /48 had too many credentials refused across its /64s and is refused until the window ends",
			"network", networkOf(addr), "maxFailures", g.budget.networkMax(), "window", g.budget.window, "last", reason)
	}
	if g.budget.fail(addr) {
		slog.Warn("HTTP: a client address spent its auth-failure budget and is refused until the window ends",
			"addr", addr, "maxFailures", g.budget.max, "window", g.budget.window, "last", reason)
		return
	}
	slog.Info("HTTP request refused: failed authentication", "addr", addr, "reason", reason)
}

// refuseBlocked answers 429 when addr, or the IPv6 /48 it lies in, has
// spent its budget.
func (g *AuthGate) refuseBlocked(w http.ResponseWriter, r *http.Request, addr string) bool {
	blocked, left := g.budget.blocked(addr)
	if !blocked {
		return false
	}
	slog.Debug("HTTP request refused: auth-failure budget spent", "addr", addr, "retryAfter", left)
	w.Header().Set(retryAfterHeader, retryAfter(left))
	Refuse(w, r, http.StatusTooManyRequests,
		"too many failed authentications from this address or its IPv6 /48 (ARCANE_MCP_HTTP_AUTH_MAX_FAILURES), retry after the time in Retry-After")
	return true
}

// retryAfter is d in whole seconds, rounded up, at least 1.
func retryAfter(d time.Duration) string {
	return strconv.FormatInt(max(1, int64(math.Ceil(d.Seconds()))), 10)
}
