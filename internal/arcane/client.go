// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package arcane is the HTTP client for the Arcane API.
//
// It knows how to authenticate (API key or a logged-in session that renews
// itself), how Arcane reports errors (Huma's application/problem+json), and
// how to open the WebSocket streams Arcane serves outside its REST API. It
// knows nothing about MCP: tools build requests, this package sends them.
package arcane

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// APIPrefix is where Arcane mounts its API under the server URL.
const APIPrefix = "/api"

// Options configures a Client.
type Options struct {
	// BaseURL is the Arcane server URL, such as https://arcane.example.com.
	// A trailing /api is accepted and ignored.
	BaseURL string
	// APIKey authenticates with the X-API-Key header.
	APIKey string
	// Username and Password authenticate with a session, renewed on expiry.
	// When both an API key and a session are configured, the API key is used
	// and the session only for operations that refuse API keys.
	Username string
	Password string
	// InsecureSkipVerify disables TLS certificate verification.
	InsecureSkipVerify bool
	// Timeout bounds one request without a streaming body. Zero means 60s.
	Timeout time.Duration
	// UserAgent is sent with every request.
	UserAgent string
	// HTTPClient replaces the default transport (tests).
	HTTPClient *http.Client
}

// Client talks to one Arcane server.
type Client struct {
	// base has no userinfo; basic is the Authorization it stood for, sent
	// with every request that has none of its own (parseBase).
	base      *url.URL
	basic     string
	http      *http.Client
	apiKey    string
	username  string
	password  string
	userAgent string
	timeout   time.Duration

	confirmKeyOnce sync.Once
	confirmKey     []byte

	mu           sync.Mutex
	accessToken  string
	refreshToken string
}

// New validates opts and returns a Client.
func New(opts Options) (*Client, error) {
	if strings.TrimSpace(opts.BaseURL) == "" {
		return nil, errors.New("arcane: base URL is required")
	}
	base, basic, err := parseBase(opts.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("arcane: %w", err)
	}
	if opts.APIKey == "" && (opts.Username == "" || opts.Password == "") {
		return nil, errors.New("arcane: an API key or a username and password are required")
	}
	hc := opts.HTTPClient
	if hc == nil {
		tr := defaultTransport()
		if opts.InsecureSkipVerify {
			tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // explicit operator opt-in for self-signed Arcane servers
		}
		hc = &http.Client{Transport: tr}
	}
	if hc.CheckRedirect == nil {
		// A copy, so a client the caller shares is not changed.
		guarded := *hc
		guarded.CheckRedirect = SameOriginRedirect
		hc = &guarded
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	ua := opts.UserAgent
	if ua == "" {
		ua = "arcane-mcp"
	}
	return &Client{
		base:      base,
		basic:     basic,
		http:      hc,
		apiKey:    opts.APIKey,
		username:  opts.Username,
		password:  opts.Password,
		userAgent: ua,
		timeout:   timeout,
	}, nil
}

// defaultTransport returns a copy of http.DefaultTransport's settings (proxy
// from the environment, dial and idle timeouts, HTTP/2), or a transport with
// the environment's proxy when another package has replaced
// http.DefaultTransport with a RoundTripper that is not an *http.Transport.
func defaultTransport() *http.Transport {
	if dt, ok := http.DefaultTransport.(*http.Transport); ok {
		return dt.Clone()
	}
	return &http.Transport{Proxy: http.ProxyFromEnvironment}
}

// BaseURL returns the server URL without its userinfo and the /api prefix.
func (c *Client) BaseURL() string { return c.base.String() }

// HasSession reports whether session credentials are configured.
func (c *Client) HasSession() bool { return c.username != "" && c.password != "" }

// confirmKeyIterations is OWASP's count for PBKDF2 with HMAC-SHA-512, a
// fraction of a second.
const confirmKeyIterations = 210_000

// ConfirmKey is a key that binds a confirmation to the call it was asked for,
// derived from the API key and the server's URL, so every replica with the
// same ones has the same key. It is nil unless Arcane generated the API key
// (generatedKey). Clients see what this key signs and know what was signed,
// so they could test guesses of the credential offline: hopeless for a random
// key, but not for a password or a static API key a person chose. The login
// is left out for that reason also when there is an API key, which a client
// may know. It is derived once, when a question first needs it.
func (c *Client) ConfirmKey() []byte {
	c.confirmKeyOnce.Do(func() {
		if !generatedKey(c.apiKey) {
			return
		}
		// Key fails only in FIPS-only mode, for a salt, a key length or a
		// hash that these are not.
		c.confirmKey, _ = pbkdf2.Key(sha512.New, c.apiKey, []byte("arcane-mcp confirm key\x00"+c.BaseURL()), confirmKeyIterations, 32)
	})
	return c.confirmKey
}

// ProcessConfirmKey is the key ConfirmKey's callers use when that is nil: an
// HMAC, under the process's random key, of the server's URL and the
// credential. Without the random key nobody can test guesses of the
// credential, and another credential or another instance has another key.
func (c *Client) ProcessConfirmKey(process []byte) []byte {
	// Strings always marshal; as JSON, no two sets of them read the same.
	data, _ := json.Marshal([]string{c.BaseURL(), c.apiKey, c.username, c.password}) //nolint:errchkjson // see above
	mac := hmac.New(sha256.New, process)
	_, _ = mac.Write(append([]byte("arcane-mcp confirm key\x00"), data...))
	return mac.Sum(nil)
}

// generatedKey reports whether key has the form of the API keys Arcane
// generates: arc_ and 32 random bytes in hexadecimal. The static key of
// ADMIN_STATIC_API_KEY is whatever its administrator typed. The form is no
// proof: a typed key can have it, and then PBKDF2 is what slows guessing.
func generatedKey(key string) bool {
	digits, ok := strings.CutPrefix(key, "arc_")
	random, err := hex.DecodeString(digits)
	return ok && err == nil && len(random) == 32
}

// Request is one call to the Arcane API.
type Request struct {
	Method string
	// Path is relative to /api, such as /agents/0/containers.
	Path    string
	Query   url.Values
	Header  http.Header
	Cookies []*http.Cookie
	// Body is replayed verbatim if the request has to be retried after a
	// session renewal.
	Body        []byte
	ContentType string
	// Session forces session (Bearer) authentication, for operations that
	// refuse API keys.
	Session bool
	// Anonymous sends no credentials (public routes such as the webhook
	// trigger, which authenticate with a token in the URL).
	Anonymous bool
	// Stream disables the per-request timeout; the caller's context bounds
	// the call and the caller must close the response body.
	Stream bool
	// FinalUnauthorized lists 401 answers that are final: Arcane's wording
	// of a refusal it gives after accepting the request's credentials (a
	// wrong currentPassword), compared exactly after trimming spaces with
	// the answer's problem detail or envelope message. A session request
	// answered with one of them is not renewed and replayed: the replay
	// would be refused the same way and would spend another of the route's
	// rate-limited attempts.
	FinalUnauthorized []string

	// staleToken is the access token a request was refused with, set on the
	// replay after a 401.
	staleToken string
}

// Do sends req and returns the response for status < 400. For status >= 400
// the body is consumed and returned as an *APIError. The caller closes the
// body of a successful response.
func (c *Client) Do(ctx context.Context, req Request) (*http.Response, error) {
	if req.Method == "" {
		req.Method = http.MethodGet
	}
	resp, err := c.send(ctx, req, false)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized && c.usesSession(req) {
		if len(req.FinalUnauthorized) > 0 {
			// A refusal the request declares final is answered as it is.
			if ae := newAPIError(req.Method, req.Path, resp); ae.saysOneOf(req.FinalUnauthorized) {
				_ = drainClose(resp.Body)
				return nil, ae
			}
		}
		// The access token expired or was revoked: renew once and replay.
		_ = drainClose(resp.Body)
		req.staleToken = sentToken(resp)
		resp, err = c.send(ctx, req, true)
		if err != nil {
			return nil, err
		}
	}
	if resp.StatusCode >= 400 {
		defer func() { _ = drainClose(resp.Body) }()
		return nil, newAPIError(req.Method, req.Path, resp)
	}
	return resp, nil
}

// JSON sends req and decodes a JSON response into out (which may be nil).
func (c *Client) JSON(ctx context.Context, req Request, out any) error {
	if req.Method == "" {
		req.Method = http.MethodGet
	}
	resp, err := c.Do(ctx, req)
	if err != nil {
		return err
	}
	defer func() { _ = drainClose(resp.Body) }()
	if out == nil {
		return nil
	}
	if err = json.NewDecoder(resp.Body).Decode(out); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("arcane: decode %s %s: %w", req.Method, req.Path, err)
	}
	return nil
}

// sentToken is the session token the request behind resp carried. A request
// refused with it renews only if no concurrent request has replaced it yet;
// reading the client's current token after the refusal instead would see a
// replacement made meanwhile as the stale token and renew a second time.
func sentToken(resp *http.Response) string {
	if resp.Request == nil {
		return ""
	}
	return strings.TrimPrefix(resp.Request.Header.Get("Authorization"), "Bearer ")
}

func (c *Client) usesSession(req Request) bool {
	if req.Anonymous || !c.HasSession() {
		return false
	}
	return req.Session || c.apiKey == ""
}

func (c *Client) send(ctx context.Context, req Request, renew bool) (*http.Response, error) {
	if !req.Stream {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		// The body must outlive this function; cancel when it is closed.
		hr, err := c.build(ctx, req, renew)
		if err != nil {
			cancel()
			return nil, err
		}
		resp, err := c.http.Do(hr)
		if err != nil {
			cancel()
			return nil, fmt.Errorf("arcane: %s %s: %w", req.Method, req.Path, err)
		}
		resp.Body = &cancelOnClose{ReadCloser: resp.Body, cancel: cancel}
		return resp, nil
	}
	hr, err := c.build(ctx, req, renew)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(hr)
	if err != nil {
		return nil, fmt.Errorf("arcane: %s %s: %w", req.Method, req.Path, err)
	}
	return resp, nil
}

func (c *Client) build(ctx context.Context, req Request, renew bool) (*http.Request, error) {
	u, err := c.checkedURL(req.Path, req.Query)
	if err != nil {
		return nil, err
	}
	var body io.Reader
	if req.Body != nil {
		body = bytes.NewReader(req.Body)
	}
	method := req.Method
	hr, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, fmt.Errorf("arcane: build %s %s: %w", method, req.Path, err)
	}
	for k, vs := range req.Header {
		for _, v := range vs {
			hr.Header.Add(k, v)
		}
	}
	for _, ck := range req.Cookies {
		hr.AddCookie(ck)
	}
	if req.ContentType != "" {
		hr.Header.Set("Content-Type", req.ContentType)
	}
	if hr.Header.Get("Accept") == "" {
		hr.Header.Set("Accept", "application/json, application/problem+json;q=0.9, */*;q=0.8")
	}
	hr.Header.Set("User-Agent", c.userAgent)
	err = c.authorize(ctx, hr, req, renew)
	if err != nil {
		return nil, err
	}
	setBasic(hr.Header, c.basic)
	return hr, nil
}

// URL returns the absolute URL of an API path, without the base URL's
// userinfo.
func (c *Client) URL(path string, query url.Values) string {
	u := *c.base
	u.Path = strings.TrimRight(u.Path, "/") + APIPrefix + path
	u.RawPath = ""
	if strings.Contains(path, "%") {
		// Escaped path segments (image names with slashes) must survive.
		u.RawPath = strings.TrimRight(c.base.EscapedPath(), "/") + APIPrefix + path
		if p, err := url.PathUnescape(u.RawPath); err == nil {
			u.Path = p
		}
	}
	if len(query) > 0 {
		u.RawQuery = query.Encode()
	}
	return u.String()
}

func (c *Client) authorize(ctx context.Context, hr *http.Request, req Request, renew bool) error {
	if req.Anonymous {
		return nil
	}
	// An explicit X-API-Key parameter (agent pairing, notification dispatch)
	// is the request's own credential and wins over the configured one.
	if hr.Header.Get("X-API-Key") != "" {
		return nil
	}
	if !c.usesSession(req) {
		if c.apiKey == "" || req.Session {
			return errors.New("arcane: this operation accepts only a logged-in session: configure ARCANE_USERNAME and ARCANE_PASSWORD")
		}
		hr.Header.Set("X-API-Key", c.apiKey)
		return nil
	}
	token, err := c.sessionToken(ctx, renew, req.staleToken)
	if err != nil {
		return err
	}
	hr.Header.Set("Authorization", "Bearer "+token)
	return nil
}

// sessionToken returns a valid access token, logging in or refreshing when
// needed.
func (c *Client) sessionToken(ctx context.Context, renew bool, stale string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.accessToken != "" && !renew {
		return c.accessToken, nil
	}
	// Concurrent requests that all hit the same expiry renew once: whoever
	// failed with a token another request has already replaced reuses the
	// new one rather than spending a (possibly rotating) refresh token again.
	if renew && stale != "" && c.accessToken != "" && c.accessToken != stale {
		return c.accessToken, nil
	}
	if renew && c.refreshToken != "" {
		if err := c.refreshLocked(ctx); err == nil {
			return c.accessToken, nil
		}
	}
	if err := c.loginLocked(ctx); err != nil {
		return "", err
	}
	return c.accessToken, nil
}

type authEnvelope struct {
	Success bool `json:"success"`
	Data    struct {
		Status       string `json:"status"`
		Token        string `json:"token"`
		RefreshToken string `json:"refreshToken"`
	} `json:"data"`
}

func (c *Client) loginLocked(ctx context.Context) error {
	payload, err := json.Marshal(map[string]string{"username": c.username, "password": c.password})
	if err != nil {
		return fmt.Errorf("arcane: encode login: %w", err)
	}
	return c.tokenCall(ctx, "/auth/login", payload)
}

func (c *Client) refreshLocked(ctx context.Context) error {
	payload, err := json.Marshal(map[string]string{"refreshToken": c.refreshToken})
	if err != nil {
		return fmt.Errorf("arcane: encode refresh: %w", err)
	}
	return c.tokenCall(ctx, "/auth/refresh", payload)
}

func (c *Client) tokenCall(ctx context.Context, path string, payload []byte) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	u, err := c.checkedURL(path, nil)
	if err != nil {
		return err
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("arcane: build %s: %w", path, err)
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", "application/json")
	hr.Header.Set("User-Agent", c.userAgent)
	setBasic(hr.Header, c.basic)
	resp, err := c.http.Do(hr)
	if err != nil {
		return fmt.Errorf("arcane: POST %s: %w", path, err)
	}
	defer func() { _ = drainClose(resp.Body) }()
	if resp.StatusCode >= 400 {
		return newAPIError(http.MethodPost, path, resp)
	}
	var env authEnvelope
	if err = json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return fmt.Errorf("arcane: decode %s: %w", path, err)
	}
	if env.Data.Token == "" {
		status := env.Data.Status
		if status == "" {
			status = "no token returned"
		}
		return fmt.Errorf("arcane: session login did not complete (%s). An account that requires a second factor cannot be used by this server, so use an API key", status)
	}
	c.accessToken = env.Data.Token
	if env.Data.RefreshToken != "" {
		c.refreshToken = env.Data.RefreshToken
	}
	return nil
}

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err //nolint:wrapcheck // a ReadCloser wrapper reports the wrapped Close error as is
}

func drainClose(rc io.ReadCloser) error {
	_, _ = io.Copy(io.Discard, io.LimitReader(rc, 1<<20))
	return rc.Close() //nolint:wrapcheck // callers discard it; it only releases the connection
}

// maxRedirects is how many same-origin redirects a request may follow.
const maxRedirects = 10

// ErrRedirectRefused is the error of a request that Arcane (or something in
// front of it) redirected to another origin.
var ErrRedirectRefused = errors.New("arcane: refused a redirect to another host: the server at ARCANE_URL sent the request elsewhere, and credentials are only sent to ARCANE_URL")

// SameOriginRedirect is the CheckRedirect of every client that talks to
// Arcane. A redirect to another scheme, host or port than the first
// request's is refused (ErrRedirectRefused): Go strips Authorization and
// cookies across hosts but not X-API-Key, so following it would hand the
// key to whatever the redirect names, a destination the configuration does
// not list. A redirect within the origin (a trailing-slash redirect by
// Arcane or a proxy on the same host) is followed with its credentials, as
// net/http does, up to maxRedirects: dropping them would turn it into a 401,
// and in apikey mode make the gate forget a valid key.
func SameOriginRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return fmt.Errorf("arcane: stopped after %d redirects", maxRedirects)
	}
	if len(via) > 0 && origin(req.URL) != origin(via[0].URL) {
		return ErrRedirectRefused
	}
	return nil
}

// origin is u's scheme (ws as http, wss as https), host and port (the
// scheme's default when absent).
func origin(u *url.URL) string {
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "ws":
		scheme = "http"
	case "wss":
		scheme = "https"
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[scheme]
	}
	return scheme + "://" + strings.ToLower(u.Hostname()) + ":" + port
}
