// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/config"
)

// CallerHeader is the header in which each HTTP client may send its own Arcane
// API key, which decides whose user a call runs as.
const CallerHeader = "X-Arcane-API-Key"

// InstanceHeader picks the Arcane instance a request is for, when the server
// serves several (ARCANE_URL as a name=url list): a listed name, or exactly
// a listed URL.
const InstanceHeader = "X-Arcane-URL"

// Header names this package reads or writes in more than one place, besides
// the two above.
const (
	// sessionHeader names a session: the server's answer to initialize
	// gives it, every later request of the session repeats it.
	sessionHeader = "Mcp-Session-Id"
	// authenticateHeader says, with a 401, which credential is asked for.
	authenticateHeader = "WWW-Authenticate"
	// retryAfterHeader says when a refused request may be sent again.
	retryAfterHeader = "Retry-After"
)

// HTTPInstance is one Arcane instance the endpoint serves.
type HTTPInstance struct {
	// Name is the instance's name in ARCANE_URL ("" for a single bare URL).
	Name string
	// URL is its base URL, as configured.
	URL string
	// DefaultKey and HasLogin are the configured credentials of requests
	// to it that bring no key of their own (see HTTPOptions.DefaultKey).
	DefaultKey string
	HasLogin   bool
}

// retryAfterSeconds is the Retry-After of a refusal for lack of room.
const retryAfterSeconds = "5"

// HTTPOptions configures NewHTTPHandler.
type HTTPOptions struct {
	// DefaultKey is the Arcane API key of a request without X-Arcane-API-Key
	// (ARCANE_API_KEY, possibly empty).
	DefaultKey string
	// HasLogin reports that the server has an Arcane username and password,
	// used when neither the client nor the configuration gives a key.
	HasLogin bool
	// NewServer builds the MCP server of one Arcane key ("" for the login).
	NewServer func(key string) (*mcp.Server, error)
	// Instances are the Arcane instances served, picked per request with
	// X-Arcane-URL (see instance). Empty: one unnamed instance with
	// DefaultKey and HasLogin.
	Instances []HTTPInstance
	// NewInstanceServer, when set, builds the server of one key on one
	// instance (named as in Instances, or a client's canonical URL in
	// endpoint mode) instead of NewServer.
	NewInstanceServer func(instance, key string) (*mcp.Server, error)
	// Endpoint is HTTP endpoint mode (D56): there are no configured
	// instances, and every request names its own Arcane in X-Arcane-URL,
	// whose canonical form (arcane.CanonicalURL) is the instance's name
	// everywhere a configured name is used: pool key, sessions, rate
	// bucket, accepted keys, version watch. Instances is ignored.
	Endpoint bool
	// CheckURLHost, in endpoint mode, refuses an X-Arcane-URL whose host is
	// spelled as an address the destination policy refuses, before
	// anything is dialed (403, counted as a failed authentication by the
	// gate). Nil: no early check (the dialer still judges every address).
	CheckURLHost func(host string) error
	// MaxAPIKeysPerClient bounds, in endpoint mode, the servers one client
	// address (as the gate charges it: an IPv6 /64, behind the trusted
	// proxies) holds at once, so that one client's own fake Arcane cannot
	// fill MaxAPIKeys with invented keys. 0: no bound.
	MaxAPIKeysPerClient int

	// MaxAPIKeys bounds the servers kept at once (0: unbounded).
	MaxAPIKeys int
	// APIKeyIdleTimeout reclaims a key's server once it has had no session
	// and no request for this long (0: only when room is needed).
	APIKeyIdleTimeout time.Duration
	// MaxSessions bounds the live sessions over every key (0: unbounded).
	MaxSessions int
	// SessionIdleTimeout closes a session after this long without a request
	// (0: never).
	SessionIdleTimeout time.Duration
	// MaxConcurrentRequests bounds the POST and DELETE requests being served
	// at once (0: unbounded).
	MaxConcurrentRequests int
	// MaxBodyBytes bounds a request body (0: the SDK's 4 MiB default).
	MaxBodyBytes int64
	// Stateless serves Streamable HTTP without sessions (protocol
	// 2026-07-28's transport, SEP-2567): every POST stands alone and runs
	// as the key it carries, GET and DELETE are refused with 405, and
	// MaxSessions and SessionIdleTimeout do not apply. See serveStateless.
	Stateless bool
	// RateLimitRPS paces the requests of each Arcane key to this many per
	// second, with bursts of RateLimitBurst (0: no limit). See allowRate.
	RateLimitRPS   float64
	RateLimitBurst int
	// HostsChecked says that a ProtectHost in front of the handler checks
	// Host against an explicit list. The SDK's own check (a loopback
	// listener answers only a loopback Host) is then off, so that the list
	// decides: a reverse proxy on the same machine may forward a public
	// host name.
	HostsChecked bool
}

// HTTPHandler serves the MCP endpoint over Streamable HTTP.
type HTTPHandler struct {
	opts HTTPOptions
	pool *serverPool
	sdk  *mcp.StreamableHTTPHandler
	// slots holds one token per POST or DELETE being served; nil when
	// unbounded.
	slots chan struct{}
	// rates paces each key's requests; nil without a rate limit.
	rates *keyRates
}

// serverKey carries the server resolved for a request to the SDK's getServer.
type serverKey struct{}

// NewHTTPHandler returns the MCP endpoint: each distinct Arcane API key gets
// its own server (bounded and reclaimed, see serverPool), a session only
// answers to the key that opened it, and the requests served at once are
// bounded. With opts.Stateless there are no sessions: each POST runs as the
// key it carries (see serveStateless). Cross-origin protection is a separate layer (ProtectOrigin),
// which goes in front of the bearer token check. Close releases the handler.
func NewHTTPHandler(opts HTTPOptions) *HTTPHandler {
	if opts.Endpoint {
		opts.Instances = nil
	} else if len(opts.Instances) == 0 {
		opts.Instances = []HTTPInstance{{DefaultKey: opts.DefaultKey, HasLogin: opts.HasLogin}}
	}
	h := &HTTPHandler{opts: opts}
	if opts.MaxConcurrentRequests > 0 {
		h.slots = make(chan struct{}, opts.MaxConcurrentRequests)
	}
	// The pool hands its build the pool key: the instance and the key (see
	// poolKey).
	build := func(pk string) (*mcp.Server, error) {
		instance, key := splitPoolKey(pk)
		if opts.NewInstanceServer != nil {
			return opts.NewInstanceServer(instance, key)
		}
		return opts.NewServer(key)
	}
	h.pool = newServerPool(opts.MaxAPIKeys, opts.MaxSessions, opts.APIKeyIdleTimeout, build)
	if opts.Endpoint {
		h.pool.maxPerOwner = opts.MaxAPIKeysPerClient
	}
	h.rates = newKeyRates(opts.RateLimitRPS, opts.RateLimitBurst)
	h.pool.start()
	h.sdk = mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		s, _ := r.Context().Value(serverKey{}).(*mcp.Server)
		return s
	}, &mcp.StreamableHTTPOptions{
		Stateless:                  opts.Stateless,
		SessionTimeout:             opts.SessionIdleTimeout,
		MaxRequestBodyBytes:        opts.MaxBodyBytes,
		DisableLocalhostProtection: opts.HostsChecked,
		// A stateless POST on 2026-07-28 is the whole life of its call: once
		// the client has gone its answer cannot be delivered, so the call
		// (and its request to Arcane) is cancelled. Older revisions and the
		// stateful transport are not affected.
		PropagateRequestCancellation: opts.Stateless,
	})
	return h
}

// Close stops reclaiming idle servers and closes every session.
func (h *HTTPHandler) Close() {
	h.pool.close()
}

// keyOf returns the pool key a request runs as on inst (its instance and its
// Arcane key, see poolKey) and its ID (a hash, so the key itself is not kept
// as a map key), and whether there is a credential at all. A request the
// apikey-mode gate authenticated runs as its Bearer key (see NewAuthGate),
// with no fallback to the configured credentials. The same key on two
// instances is two pool entries: two servers, two sessions' owners, two
// rate buckets.
func (h *HTTPHandler) keyOf(r *http.Request, inst *HTTPInstance) (pk, id string, ok bool) {
	key, bearer := callerKeyFrom(r.Context())
	if bearer {
		ok = key != ""
	} else {
		key = strings.TrimSpace(r.Header.Get(CallerHeader))
		if key == "" {
			key = inst.DefaultKey
		}
		// The instance's own login: HasLogin is false with several
		// instances (config refuses a login then, and cmd/arcane-mcp's
		// lendsLogin never lends it there, even to a Config built in code);
		// it is read per instance all the same.
		ok = key != "" || inst.HasLogin
	}
	pk = poolKey(inst.Name, key)
	return pk, keyID(pk), ok
}

// poolKey is the pool's key of an Arcane key on an instance: the key alone
// on an unnamed instance, else the name, a NUL (which no header or
// environment value holds) and the key.
func poolKey(instance, key string) string {
	if instance == "" {
		return key
	}
	return instance + "\x00" + key
}

// splitPoolKey undoes poolKey.
func splitPoolKey(pk string) (instance, key string) {
	instance, key, ok := strings.Cut(pk, "\x00")
	if !ok {
		return "", pk
	}
	return instance, key
}

// instanceRefusal is why a request's instance cannot be served.
type instanceRefusal int

const (
	instanceOK instanceRefusal = iota
	// instanceMissing: no X-Arcane-URL, and the server serves several.
	instanceMissing
	// instanceRepeated: more than one X-Arcane-URL.
	instanceRepeated
	// instanceUnlisted: an instance the server does not serve.
	instanceUnlisted
	// instanceNoURL: endpoint mode, and no X-Arcane-URL.
	instanceNoURL
	// instanceBadURL: endpoint mode, and an X-Arcane-URL that is no
	// usable Arcane base URL.
	instanceBadURL
	// instanceRefusedURL: endpoint mode, and an X-Arcane-URL spelled as an
	// address the destination policy refuses.
	instanceRefusedURL
)

// refuse answers r with the refusal, without reading the body.
func (k instanceRefusal) refuse(w http.ResponseWriter, r *http.Request) {
	switch k {
	case instanceMissing:
		Refuse(w, r, http.StatusBadRequest, "this server serves several Arcane instances: name one in the "+InstanceHeader+" header (its name, or its URL as configured)")
	case instanceRepeated:
		Refuse(w, r, http.StatusBadRequest, "send one "+InstanceHeader+" header")
	case instanceNoURL:
		Refuse(w, r, http.StatusBadRequest, "this server serves your own Arcane: send its base URL in the "+InstanceHeader+" header (such as https://arcane.example.com) and your Arcane API key in "+CallerHeader)
	case instanceBadURL:
		Refuse(w, r, http.StatusBadRequest, InstanceHeader+" must be the http or https base URL of your Arcane, such as https://arcane.example.com, without credentials, query or fragment")
	case instanceRefusedURL:
		Refuse(w, r, http.StatusForbidden, InstanceHeader+" names an address this server does not connect to")
	default:
		Refuse(w, r, http.StatusForbidden, InstanceHeader+" names an Arcane instance this server does not serve")
	}
}

// ResolveInstance is the name of the instance r is for, or, when it cannot
// be served, the function that refuses r (see instance); unlisted says that
// r named an instance the server does not serve (as opposed to naming
// none, or two).
func (h *HTTPHandler) ResolveInstance(r *http.Request) (name string, refuse func(http.ResponseWriter, *http.Request), unlisted bool) {
	inst, why := h.instance(r)
	if inst == nil {
		return "", why.refuse, why == instanceUnlisted || why == instanceRefusedURL
	}
	return inst.Name, nil, false
}

// instance picks the Arcane instance of r from X-Arcane-URL: a listed name,
// or a listed URL (compared without a trailing slash). The header is
// optional when there is one instance, and must then name it if sent;
// required when there are several. An unlisted value is refused with 403
// (the request is well formed; that destination is not served: the server
// never sends a request to a URL its configuration does not list), a
// missing or repeated header with 400. The value is never echoed.
func (h *HTTPHandler) instance(r *http.Request) (*HTTPInstance, instanceRefusal) {
	values := r.Header.Values(InstanceHeader)
	if len(values) > 1 {
		return nil, instanceRepeated
	}
	want := ""
	if len(values) == 1 {
		want = strings.TrimSpace(values[0])
	}
	if h.opts.Endpoint {
		return h.clientInstance(want)
	}
	if want == "" {
		if len(h.opts.Instances) == 1 {
			return &h.opts.Instances[0], instanceOK
		}
		return nil, instanceMissing
	}
	for i := range h.opts.Instances {
		in := &h.opts.Instances[i]
		if (in.Name != "" && want == in.Name) || (in.URL != "" && strings.TrimRight(want, "/") == strings.TrimRight(in.URL, "/")) {
			return in, instanceOK
		}
	}
	slog.Warn("HTTP request refused: an Arcane instance this server does not serve", "header", loggedInstance(want))
	return nil, instanceUnlisted
}

// loggedInstance is what a log says of an X-Arcane-URL this server does not
// serve: a plain URL's scheme and host (loggedOrigin). Anything else may be a
// URL with a password, or a key, a token or a password sent in the wrong
// header, which can look like an instance's name.
func loggedInstance(want string) string {
	canon, err := arcane.CanonicalURL(want)
	if err != nil {
		return "(not logged: neither a configured instance nor a plain URL)"
	}
	return loggedOrigin(canon)
}

// loggedOrigin is what a log says of the canonical URL a client sent: its
// scheme and host, cut to 128 bytes, unless an API key is in them.
func loggedOrigin(canon string) string {
	origin := arcane.URLOrigin(canon)
	if config.HasAPIKey(origin) {
		return "(not logged: the host may hold an API key)"
	}
	return truncate(origin, 128)
}

// clientInstance is the instance of endpoint mode for the X-Arcane-URL
// value want: its canonical URL as name and URL. The value is never echoed
// or logged whole: a refusal logs its scheme and host at most.
func (h *HTTPHandler) clientInstance(want string) (*HTTPInstance, instanceRefusal) {
	if want == "" {
		return nil, instanceNoURL
	}
	canon, err := arcane.CanonicalURL(want)
	if err != nil {
		slog.Info("HTTP request refused: an X-Arcane-URL that is no Arcane base URL", "reason", err.Error())
		return nil, instanceBadURL
	}
	if h.opts.CheckURLHost != nil {
		if err = h.opts.CheckURLHost(urlHost(canon)); err != nil {
			slog.Info("HTTP request refused: an X-Arcane-URL on an address this server does not connect to", "arcane", loggedOrigin(canon), "reason", err.Error())
			return nil, instanceRefusedURL
		}
	}
	return &HTTPInstance{Name: canon, URL: canon}, instanceOK
}

// urlHost is a canonical URL's host, without its port.
func urlHost(canon string) string {
	u, err := url.Parse(canon)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// multiInstance reports whether requests must pick their instance.
func (h *HTTPHandler) multiInstance() bool { return h.opts.Endpoint || len(h.opts.Instances) > 1 }

// ServeHTTP implements http.Handler.
//
// Every refusal made here is a JSON-RPC error with the request's id when it
// is in the first few KiB of the body, and the HTTP status (see
// RefuseWithID): 403 for a session presented with another key
// than the one that opened it, 400 for no Arcane credential at all, 503 with
// Retry-After when the requests in flight, the sessions or the keys are at
// their cap. A request with an unknown session is left to the SDK, which
// answers the 404 a client reads as "initialize again".
//
// The instance (X-Arcane-URL) is checked first, without reading the body:
// 400 when it is missing or repeated and the server serves several, 403
// when it is not one the server serves.
func (h *HTTPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	r = limitDepth(r)
	if h.opts.Stateless {
		h.serveStateless(w, r)
		return
	}
	inst, why := h.instance(r)
	if inst == nil {
		why.refuse(w, r)
		return
	}
	h.serveStateful(w, r, inst)
}

// serveStateful serves a request on the stateful transport for inst.
func (h *HTTPHandler) serveStateful(w http.ResponseWriter, r *http.Request, inst *HTTPInstance) {
	if r.Method == http.MethodPost || r.Method == http.MethodDelete {
		if !h.takeSlot() {
			slog.Warn("HTTP request refused: too many requests in flight", "method", r.Method, "maxConcurrentRequests", h.opts.MaxConcurrentRequests)
			refuseBusy(w, r, "too many requests in flight (ARCANE_MCP_HTTP_MAX_CONCURRENT_REQUESTS), retry later")
			return
		}
		defer h.giveSlot()
	}
	key, id, hasCredential := h.keyOf(r, inst)
	sid := r.Header.Get(sessionHeader)
	if sid != "" || r.Method != http.MethodPost {
		h.serveSession(w, r, sid, id)
		return
	}
	if !hasCredential {
		refuseNoCredential(w, r)
		return
	}
	h.openSession(w, r, id, key)
}

// serveSession serves a request of the session sid, on the server of its
// key (whose ID is id), and refuses it when the session belongs to another
// key. An unknown session, or none (a GET or a DELETE without the header),
// is left to the SDK, which answers it without a server.
func (h *HTTPHandler) serveSession(w http.ResponseWriter, r *http.Request, sid, id string) {
	owner, known := h.pool.owner(sid)
	if known && owner != id {
		slog.Warn("HTTP request refused: the session belongs to another Arcane API key", "method", r.Method)
		RefuseWithID(w, r, http.StatusForbidden, h.otherKeyMessage(r))
		return
	}
	var entry *poolEntry
	if known {
		entry = h.pool.lookup(id)
	}
	if entry != nil {
		defer h.pool.release(entry)
	}
	if !h.allowRate(w, r, entry, id) {
		return
	}
	h.serveSDK(w, r, entry, nil)
}

// openSession serves a POST that names no session, which may open one, on
// the server of key (whose ID is id), and binds the session it opens to that
// key. It refuses it when the sessions or the keys are at their cap.
func (h *HTTPHandler) openSession(w http.ResponseWriter, r *http.Request, id, key string) {
	if err := h.pool.reserveSession(); err != nil {
		slog.Warn("HTTP session refused: too many sessions", "maxSessions", h.opts.MaxSessions)
		refuseBusy(w, r, "too many sessions are open (ARCANE_MCP_HTTP_MAX_SESSIONS), retry later")
		return
	}
	defer h.pool.unreserveSession()
	entry, ok := h.acquire(w, r, id, key)
	if !ok {
		return
	}
	defer h.pool.release(entry)
	if !h.allowRate(w, r, entry, id) {
		return
	}
	var created string
	h.serveSDK(w, r, entry, func(_ int, header http.Header) {
		// The answer that creates a session names it; the session is bound
		// to this key before the client can learn its ID.
		if created = header.Get(sessionHeader); created != "" {
			h.pool.claim(created, id)
		}
	})
	if created != "" {
		h.pool.track(created, entry)
	}
}

// refuseNoCredential refuses a request that nothing gives an Arcane
// credential to: neither the client nor the server's configuration.
func refuseNoCredential(w http.ResponseWriter, r *http.Request) {
	RefuseWithID(w, r, http.StatusBadRequest,
		"no Arcane credential: send your Arcane API key in the "+CallerHeader+" header")
}

// serveStateless serves a request on the stateless transport. There is no
// session to bind a key to, so every POST resolves its credential afresh
// (X-Arcane-API-Key, else the configured key or login, as for a new
// session) and runs on that key's pooled server; the server counts as in use
// only while one of its POSTs is in flight. The refusals are the stateful
// ones without the session cases: 405 for anything but POST (there is no
// event stream to open and no session to delete), then 503 for the
// requests in flight, 400 for no credential, 503 for the key cap. They are
// JSON-RPC errors like every other refusal, and the 405 is made without
// reading the body.
func (h *HTTPHandler) serveStateless(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		Refuse(w, r, http.StatusMethodNotAllowed,
			"method not allowed: this server runs stateless Streamable HTTP (ARCANE_MCP_HTTP_STATELESS), which only serves POST, so there is no session stream to open or session to delete")
		return
	}
	if !h.takeSlot() {
		slog.Warn("HTTP request refused: too many requests in flight", "method", r.Method, "maxConcurrentRequests", h.opts.MaxConcurrentRequests)
		refuseBusy(w, r, "too many requests in flight (ARCANE_MCP_HTTP_MAX_CONCURRENT_REQUESTS), retry later")
		return
	}
	defer h.giveSlot()
	inst, why := h.instance(r)
	if inst == nil {
		why.refuse(w, r)
		return
	}
	key, id, hasCredential := h.keyOf(r, inst)
	if !hasCredential {
		refuseNoCredential(w, r)
		return
	}
	entry, ok := h.acquire(w, r, id, key)
	if !ok {
		return
	}
	defer h.pool.release(entry)
	if !h.allowRate(w, r, entry, id) {
		return
	}
	h.serveSDK(w, r, entry, nil)
}

// acquire returns the pooled server of key (whose ID is id), counting a
// call on it, or refuses r and returns false: 503 when every key's server
// is in use, 500 when the server cannot be built.
func (h *HTTPHandler) acquire(w http.ResponseWriter, r *http.Request, id, key string) (*poolEntry, bool) {
	owner, _ := callerAddrFrom(r.Context())
	entry, err := h.pool.acquire(id, key, owner)
	switch {
	case errors.Is(err, errOwnerFull):
		slog.Warn("HTTP request refused: a client address holds as many Arcane keys' servers as it may", "maxApiKeysPerClient", h.opts.MaxAPIKeysPerClient)
		w.Header().Set(retryAfterHeader, retryAfterSeconds)
		RefuseWithID(w, r, http.StatusTooManyRequests, "this address already uses as many Arcane API keys at once as this server allows (ARCANE_MCP_HTTP_MAX_API_KEYS_PER_CLIENT), end a session or retry later")
		return nil, false
	case errors.Is(err, errPoolFull):
		slog.Warn("HTTP request refused: every Arcane key's server is in use", "maxApiKeys", h.opts.MaxAPIKeys)
		refuseBusy(w, r, "too many Arcane API keys are in use at once (ARCANE_MCP_HTTP_MAX_API_KEYS), retry later")
		return nil, false
	case err != nil:
		slog.Error("build server", "error", err)
		RefuseWithID(w, r, http.StatusInternalServerError, "could not build a server for this Arcane API key")
		return nil, false
	}
	return entry, true
}

// serveSDK hands r to the SDK's handler with entry's server (nil: the SDK
// finds none and answers itself), turning its plain-text refusals into
// JSON-RPC errors; onHeader, when set, sees the status line of an answer
// that is not converted before it is sent.
func (h *HTTPHandler) serveSDK(w http.ResponseWriter, r *http.Request, entry *poolEntry, onHeader func(int, http.Header)) {
	if entry != nil {
		r = r.WithContext(context.WithValue(r.Context(), serverKey{}, entry.server))
	}
	rw := &rpcErrorWriter{ResponseWriter: w, onHeader: onHeader}
	if r.Method == http.MethodPost && r.Body != nil {
		rw.body = &bodyCapture{ReadCloser: r.Body}
		r.Body = rw.body
	}
	h.sdk.ServeHTTP(rw, r)
	if b, deep := tooDeep(r); deep && rw.intercepted {
		refuseTooDeep(rw.ResponseWriter, b)
		return
	}
	rw.finish()
}

// takeSlot takes a slot for a request, without waiting: a client is better
// served by a prompt 503 it can retry than by a request that hangs.
func (h *HTTPHandler) takeSlot() bool {
	if h.slots == nil {
		return true
	}
	select {
	case h.slots <- struct{}{}:
		return true
	default:
		return false
	}
}

func (h *HTTPHandler) giveSlot() {
	if h.slots != nil {
		<-h.slots
	}
}

// refuseBusy answers 503 with Retry-After: the request was fine, the server
// has no room for it now.
func refuseBusy(w http.ResponseWriter, r *http.Request, message string) {
	w.Header().Set(retryAfterHeader, retryAfterSeconds)
	RefuseWithID(w, r, http.StatusServiceUnavailable, message)
}

// Refusals of a session presented with another key than the one that
// opened it, naming where that key travels.
const (
	sessionOtherKey       = "this session was opened with another Arcane API key: send the " + CallerHeader + " it was opened with, or initialize a new session"
	sessionOtherBearerKey = "this session was opened with another Arcane API key: send the Authorization: Bearer key it was opened with, or initialize a new session"
	// sessionOtherEndpoint is the refusal of endpoint mode, where the key
	// may travel in either header and the session is bound to the Arcane
	// URL as well.
	sessionOtherEndpoint = "this session was opened with another Arcane API key or Arcane URL: send the " + CallerHeader + " (or Bearer key) and the " + InstanceHeader + " it was opened with, or initialize a new session"
	// sessionOtherInstance is added when the server serves several
	// instances: a session is bound to its instance as well.
	sessionOtherInstance = " (a session is also bound to the " + InstanceHeader + " it was opened with)"
)

// otherKeyMessage is the refusal of a session r presented with another
// key (or, in endpoint mode, another Arcane URL) than its own.
func (h *HTTPHandler) otherKeyMessage(r *http.Request) string {
	if h.opts.Endpoint {
		return sessionOtherEndpoint
	}
	_, bearer := callerKeyFrom(r.Context())
	return sessionOtherKeyMessage(bearer, h.multiInstance())
}

// sessionOtherKeyMessage is the refusal of a session presented with another
// key; bearer says the key travels as the Bearer token (apikey mode), multi
// that the server serves several instances.
func sessionOtherKeyMessage(bearer, multi bool) string {
	m := sessionOtherKey
	if bearer {
		m = sessionOtherBearerKey
	}
	if multi {
		m += sessionOtherInstance
	}
	return m
}
