// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command arcane-mcp is an MCP server for Arcane, the Docker management
// platform. It serves stdio by default and Streamable HTTP with --http.
package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/version"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := realMain(ctx, os.Args[1:], os.Stdout, os.Stderr, nil)
	stop()
	os.Exit(code)
}

// realMain is main without the process: it returns the exit code, so tests
// can drive it with their own arguments, output and stdio transport (nil:
// the process's stdin and stdout, see stdioTransport).
func realMain(ctx context.Context, args []string, stdout, stderr io.Writer, stdio mcp.Transport) int {
	if len(args) > 0 && (args[0] == "--probe" || args[0] == "-probe") {
		return runProbe(ctx, args[1:], stdout, stderr)
	}
	if len(args) > 0 && (args[0] == "--version" || args[0] == "version") {
		_, _ = fmt.Fprintf(stdout, "arcane-mcp %s (%s, %s)\n", version.Version, version.Commit, version.Date)
		return 0
	}
	cfg, envFiles, err := config.LoadReport(args)
	if errors.Is(err, config.ErrHelp) {
		config.Usage(stdout)
		return 0
	}
	// Where configuration came from besides the environment, before anything
	// else is said and whether or not it loaded: a start that fails because
	// the working directory's .env is no longer read must say so. The report
	// is the one load's (the files are read once per process). At info,
	// whatever ARCANE_MCP_LOG_LEVEL says (EnvFileReport.Announce).
	envFiles.Announce(newLogger(stderr, config.DefaultLogLevel))
	if wantsFirstRunHint(cfg, err, stdio) {
		_, _ = fmt.Fprintln(stderr, firstRunHint)
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 2
	}
	logger := newLogger(stderr, cfg.LogLevel)
	slog.SetDefault(logger)
	for _, w := range cfg.Warnings {
		logger.Warn(w) //nolint:gosec // G706: the server's own configuration warnings; the text handler quotes a message holding newlines
	}
	if err = run(ctx, cfg, stdio); err != nil && !errors.Is(err, context.Canceled) {
		logger.Error("arcane-mcp stopped", "error", err)
		return 1
	}
	return 0
}

// newLogger writes to w, stderr in production: stdout carries the stdio
// transport.
func newLogger(w io.Writer, level string) *slog.Logger {
	var l slog.Level
	if err := l.UnmarshalText([]byte(level)); err != nil {
		l = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: l}))
}

// policyOf is the execution policy every surface applies.
func policyOf(cfg *config.Config) toolutil.Policy {
	return toolutil.Policy{
		SafeMode:           cfg.SafeMode,
		DisableElicitation: !cfg.Elicitation,
		ElicitTimeout:      cfg.ElicitationTimeout,
		ActionTimeout:      cfg.ActionTimeout,
		Audit:              toolutil.AuditOptions{Disabled: !cfg.AuditLog, ArgNames: cfg.AuditLogArgNames},
		NoOutputSchemas:    cfg.DisableOutputSchemas,
	}
}

func run(ctx context.Context, cfg *config.Config, stdio mcp.Transport) error {
	opts := wiring.Options{
		Surface: cfg.Surface,
		Catalog: actioncatalog.Options{ReadOnly: cfg.ReadOnly, Exclude: cfg.Exclude},
		Policy:  policyOf(cfg),
		NoIcons: cfg.DisableIcons,
	}
	cat, err := wiring.BuildCatalog(opts)
	if err != nil {
		return err
	}
	slog.Info("catalog built", "actions", cat.Len(), "domains", len(cat.Domains()), "surface", cfg.Surface, "readOnly", cfg.ReadOnly, "safeMode", cfg.SafeMode, "elicitation", cfg.Elicitation, "actionTimeout", cfg.ActionTimeout, "auditLog", cfg.AuditLog)
	if cfg.HTTPAddr != "" {
		return serveHTTP(ctx, cfg, cat, opts)
	}
	served := stdioInstance(cfg)
	deps, err := newDeps(cfg, served, cfg.APIKey, false, nil)
	if err != nil {
		return err
	}
	watch := newVersionWatch(served.Name, served.URL, cfg.SkipTLSVerify)
	deps.Version = watch
	server, err := wiring.NewServer(cat, deps, withInstance(opts, served.Name))
	if err != nil {
		return err
	}
	if stdio == nil {
		stdio = stdioTransport(cfg)
	}
	// Arcane's version is read beside the session, never before it: the
	// handshake is not delayed, and a version that differs from the
	// catalog's is logged as soon as it is known.
	stopVersionRead := readVersionsInBackground(ctx, []*versionWatch{watch})
	defer stopVersionRead()
	if err = serveStdio(ctx, server, stdio, stdioStopGrace); err != nil {
		return fmt.Errorf("serve stdio: %w", err)
	}
	return nil
}

// stdioTransport is the transport over the process's stdin and stdout. At
// stdin's end it waits for the answers still owed, for up to
// ARCANE_MCP_ACTION_TIMEOUT: a tool call's deadline is that long from when it
// starts running (after its confirmation, for a destructive call confirmed
// by elicitation), which came before the end of stdin, and every other
// request ends within ARCANE_MCP_TIMEOUT, which is no longer; so the wait
// only cuts short a call that outlives its own deadline. A shorter fixed cap
// would drop the answer of a long call (an image pull) that a script piped in
// and is waiting for. An elicitation still pending at stdin's end can no
// longer be answered: its call waits for ARCANE_MCP_ELICITATION_TIMEOUT, then
// answers that it needs confirmation.
func stdioTransport(cfg *config.Config) mcp.Transport {
	return wiring.NewStdioTransportWith(os.Stdin, os.Stdout, wiring.StdioOptions{
		EOFDrain: cfg.ActionTimeout, MaxLineBytes: cfg.StdioMaxLineBytes,
	})
}

// stdioStopGrace is how long a signaled stdio server waits for its session
// to wind down before leaving.
const stdioStopGrace = 2 * time.Second

// serveStdio runs server on t until the client leaves or ctx ends. On ctx's
// end (SIGTERM, SIGINT) the SDK closes the session but then waits for every
// handler in flight, and it does not cancel their Arcane requests, so a call
// stuck on Arcane held the process for up to ARCANE_MCP_TIMEOUT (a stream for
// longer). Its answer could no longer be delivered on the closed session, so
// the process leaves after grace instead.
func serveStdio(ctx context.Context, server *mcp.Server, t mcp.Transport, grace time.Duration) error {
	errc := make(chan error, 1)
	go func() { errc <- server.Run(ctx, t) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	select {
	case err := <-errc:
		return err
	case <-time.After(grace):
		slog.Warn("left with a call to Arcane still in flight", "grace", grace)
		return fmt.Errorf("stopped with a call in flight: %w", ctx.Err())
	}
}

// instancesOf is the Arcane instances cfg serves: the ones Load resolved,
// or one unnamed instance from ArcaneURL (a configuration built in code).
func instancesOf(cfg *config.Config) []config.Instance {
	if len(cfg.Instances) > 0 {
		return cfg.Instances
	}
	return []config.Instance{{URL: cfg.ArcaneURL, APIKey: cfg.APIKey, EnvironmentID: cfg.EnvironmentID}}
}

// stdioInstance is the instance a stdio server serves: the only one, or
// ARCANE_MCP_INSTANCE's (Load put its URL, key and environment in cfg).
func stdioInstance(cfg *config.Config) config.Instance {
	name := cfg.InstanceChoice
	if in := instancesOf(cfg); len(in) == 1 {
		name = in[0].Name
	}
	return config.Instance{Name: name, URL: cfg.ArcaneURL, APIKey: cfg.APIKey, EnvironmentID: cfg.EnvironmentID}
}

// withInstance returns opts whose audit records name the instance (none for
// an unnamed one).
func withInstance(opts wiring.Options, name string) wiring.Options {
	if name != "" {
		opts.Policy.Audit.Logger = slog.Default().With("instance", name)
	}
	return opts
}

// newDeps returns the dependencies of a server that runs as apiKey on inst:
// a pooled server of the HTTP endpoint when overHTTP, else the stdio one;
// hc, when set, carries its requests to Arcane (nil: a transport of its
// own). The operator's login is never lent to a key that came from a client
// (see lendsLogin).
func newDeps(cfg *config.Config, inst config.Instance, apiKey string, overHTTP bool, hc *http.Client) (*toolutil.Deps, error) {
	username, password := cfg.Username, cfg.Password
	if !lendsLogin(cfg, inst, apiKey, overHTTP) {
		username, password = "", ""
	}
	client, err := arcane.New(arcane.Options{
		BaseURL:            inst.URL,
		APIKey:             apiKey,
		Username:           username,
		Password:           password,
		InsecureSkipVerify: cfg.SkipTLSVerify,
		HTTPClient:         hc,
		Timeout:            cfg.Timeout,
		UserAgent:          "arcane-mcp/" + version.Version,
	})
	if err != nil {
		return nil, err
	}
	return &toolutil.Deps{
		Client: client, EnvironmentID: inst.EnvironmentID, MaxDownloadBytes: cfg.MaxDownloadBytes,
		Credential: credentialSource(cfg, inst, apiKey, overHTTP), Instance: inst.Name,
	}, nil
}

// credentialSource says whose Arcane credential a server that runs as
// apiKey on inst sends, so a 401 hint names it (D19): over HTTP in apikey
// mode the client's Bearer; over HTTP in token mode a key other than the
// instance's configured one, which came in the client's X-Arcane-API-Key;
// otherwise the operator's (stdio always, and token mode with the
// configured key or none, which keyOf cannot tell apart).
func credentialSource(cfg *config.Config, inst config.Instance, apiKey string, overHTTP bool) toolutil.CredentialSource {
	switch {
	case !overHTTP:
		return toolutil.CredentialOperator
	case cfg.HTTPEndpoint:
		return toolutil.CredentialClientEndpoint
	case authMode(cfg) == config.HTTPAuthAPIKey:
		return toolutil.CredentialClientBearer
	case apiKey != inst.APIKey:
		return toolutil.CredentialClientHeader
	}
	return toolutil.CredentialOperator
}

// lendsLogin reports whether a server that runs as apiKey on inst gets the
// operator's login (ARCANE_USERNAME, ARCANE_PASSWORD) as well. Config refuses
// a login in apikey mode and with several instances over HTTP, but a
// Config built in code is not validated (see instancesOf), so this decides
// on its own:
//   - a key other than the instance's configured one is a client's identity
//     (inst.APIKey, not cfg.APIKey: with several instances Load clears
//     cfg.APIKey, each has its own; with one they are equal);
//   - in apikey mode every key over HTTP is a client's Bearer, even one
//     equal to the configured key;
//   - one login is never sent to several instances over HTTP.
//
// In token mode a client that sends the operator's key in X-Arcane-API-Key
// gets what a client that sends none gets: the key and the login. A stdio
// server has no clients' keys: ARCANE_MCP_HTTP_AUTH does not apply to it.
func lendsLogin(cfg *config.Config, inst config.Instance, apiKey string, overHTTP bool) bool {
	if apiKey != inst.APIKey {
		return false
	}
	if overHTTP && (authMode(cfg) == config.HTTPAuthAPIKey || len(instancesOf(cfg)) > 1) {
		return false
	}
	return true
}

func serveHTTP(ctx context.Context, cfg *config.Config, cat *actioncatalog.Catalog, opts wiring.Options) error {
	// notReady turns /readyz to 503: at the start of the drain delay, or at
	// shutdown without one. stopping ends the event streams, at shutdown.
	notReady := make(chan struct{})
	var notReadyOnce sync.Once
	markNotReady := func() { notReadyOnce.Do(func() { close(notReady) }) }
	stopping := make(chan struct{})
	tlsCfg, err := tlsConfigFor(cfg.HTTPTLSCert, cfg.HTTPTLSKey)
	if err != nil {
		return fmt.Errorf("serve HTTP: %w", err)
	}
	// Before anything is built or bound: the hardened mode refuses here.
	if perr := checkPlaintextListener(cfg); perr != nil {
		return perr
	}
	// The handler's background work (each instance's version read) ends
	// with release, not with ctx.
	handler, release, err := httpHandler(cfg, cat, opts, notReady) //nolint:contextcheck // see above
	if err != nil {
		return fmt.Errorf("serve HTTP: %w", err)
	}
	defer release()
	srv := newHTTPServer(endStreamsOn(stopping, handler))
	srv.TLSConfig = tlsCfg
	srv.RegisterOnShutdown(func() {
		markNotReady()
		close(stopping)
	})
	ln, removeSocket, err := listenHTTP(ctx, cfg)
	if err != nil {
		return err
	}
	defer removeSocket()
	slog.Info("serving Streamable HTTP", "addr", ln.Addr().String(), "network", ln.Addr().Network(), "tls", tlsCfg != nil, "path", "/mcp", "auth", authMode(cfg), "token", cfg.HTTPToken != "", "stateless", cfg.HTTPStateless,
		"authMaxFailures", cfg.HTTPAuthMaxFailures, "rateLimitRps", cfg.HTTPRateLimitRPS, "drainDelay", cfg.HTTPDrainDelay)
	warnExposure(cfg, ln.Addr())
	logEndpointMode(cfg)
	warnSharedClientAddress(cfg, ln.Addr())
	errc := make(chan error, 1)
	go func() {
		if tlsCfg != nil {
			errc <- srv.ServeTLS(ln, "", "")
			return
		}
		errc <- srv.Serve(ln)
	}()
	select {
	case <-ctx.Done():
		if derr := drain(cfg.HTTPDrainDelay, markNotReady, errc); derr != nil {
			return derr
		}
		// ctx is cancelled already: the grace period keeps its values alone.
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err = srv.Shutdown(shutdown); err != nil {
			return fmt.Errorf("shut down HTTP server: %w", err)
		}
		return nil
	case err = <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serve HTTP: %w", err)
	}
}

// drain turns /readyz to 503 and keeps serving for delay, so that a load
// balancer stops sending new requests before the server stops accepting
// them (ARCANE_MCP_HTTP_DRAIN_DELAY); it returns at once without a delay, or
// with the server's error if it stops meanwhile.
func drain(delay time.Duration, markNotReady func(), errc <-chan error) error {
	if delay <= 0 {
		return nil
	}
	markNotReady()
	slog.Info("draining: /readyz answers 503 before the server stops accepting", "delay", delay)
	select {
	case <-time.After(delay):
		return nil
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serve HTTP: %w", err)
	}
}

// httpReadTimeout is the http.Server's ReadTimeout; a variable so that a
// test can shorten it.
var httpReadTimeout = 2 * time.Minute

// newHTTPServer returns the server of the Streamable HTTP transport, with
// timeouts that bound what a client may hold without bounding a session's
// event stream or a long call.
func newHTTPServer(handler http.Handler) *http.Server {
	return &http.Server{
		Handler: handler,
		// The headers of a request must arrive within this.
		ReadHeaderTimeout: 10 * time.Second,
		// The whole request, headers and body, must arrive within this: a
		// client that stalls its body is cut off rather than holding the
		// connection. It does not bound the answer: once the body is read the
		// deadline passing does not end the request, so a long call or a
		// session's event stream (a GET has no body) outlives it (pinned by
		// TestServeHTTP_ReadTimeoutSparesLongAnswers). Two minutes leave room
		// for a 16 MiB upload chunk on a slow link.
		ReadTimeout: httpReadTimeout,
		// A keep-alive connection with no request in flight is closed after
		// this long. There is no WriteTimeout: it would end a session's
		// event stream, which is one long response.
		IdleTimeout: 2 * time.Minute,
		// net/http's default is 1 MiB; a client sends a few short headers.
		MaxHeaderBytes: 64 << 10,
		// Through slog, with failed TLS handshakes throttled.
		ErrorLog: newServerErrorLog(),
	}
}

// warnExposure logs, once the listener is bound, who can use an HTTP server
// without a token: anyone who reaches it, and, on a listener other than
// loopback (where the SDK refuses a foreign Host itself) without
// ARCANE_MCP_HTTP_ALLOWED_HOSTS, a web page through DNS rebinding as well.
// That is one line, about access. Whether credentials and answers cross the
// network in the clear is checkPlaintextListener's line, written before the
// bind in every authentication mode (D52), so neither repeats the other.
func warnExposure(cfg *config.Config, addr net.Addr) {
	if cfg.HTTPToken != "" || authMode(cfg) == config.HTTPAuthAPIKey {
		return
	}
	if _, unix := addr.(*net.UnixAddr); unix {
		// A unix socket is reached only by processes the file's mode
		// (ARCANE_MCP_HTTP_SOCKET_MODE) lets in, and never by a browser.
		return
	}
	msg := "HTTP without ARCANE_MCP_HTTP_TOKEN: anyone who reaches the address can use the server, so keep it on a trusted network"
	if tcp, ok := addr.(*net.TCPAddr); (!ok || !tcp.IP.IsLoopback()) && len(cfg.HTTPAllowedHosts) == 0 {
		msg += ". Off loopback and without ARCANE_MCP_HTTP_ALLOWED_HOSTS, a web page a user opens can reach it through DNS rebinding too: set ARCANE_MCP_HTTP_ALLOWED_HOSTS to the host names clients use"
	}
	slog.Warn(msg, "addr", addr.String())
}

// httpHandler serves /healthz (liveness), /readyz (readiness, see
// readiness) and the MCP endpoint at /mcp, and returns the function that
// releases the endpoint (its servers and sessions). Each distinct Arcane API
// key (the client's own X-Arcane-API-Key or, in apikey mode, its Bearer
// token, or the configured one) gets its own MCP server and Arcane client;
// see wiring.NewHTTPHandler for how they are bounded and guarded, and
// wiring.NewAuthGate for who gets in. /readyz answers 503 once stopping is
// closed.
func httpHandler(cfg *config.Config, cat *actioncatalog.Catalog, opts wiring.Options, stopping <-chan struct{}) (handler http.Handler, release func(), err error) {
	// The gate is built after the endpoint it guards, and before any request
	// can reach either.
	var gate *wiring.AuthGate
	instances := instancesOf(cfg)
	if cfg.HTTPEndpoint {
		// No configured instance: each request names its own.
		instances = nil
	}
	byName := make(map[string]config.Instance, len(instances))
	served := make([]wiring.HTTPInstance, 0, len(instances))
	for _, in := range instances {
		byName[in.Name] = in
		served = append(served, wiring.HTTPInstance{
			Name: in.Name, URL: in.URL, DefaultKey: in.APIKey,
			// The login counts only where newDeps lends it.
			HasLogin: cfg.Username != "" && cfg.Password != "" && lendsLogin(cfg, in, in.APIKey, true),
		})
	}
	// Each instance's version watch serves /readyz and, through the deps of
	// every server of that instance, the call-time check of D49.
	ep, err := newEndpointParts(cfg, stopping)
	if err != nil {
		return nil, nil, err
	}
	ready := ep.ready
	if !cfg.HTTPEndpoint {
		ready = newReadinessSet(instances, cfg.SkipTLSVerify, stopping)
	}
	watches := make(map[string]*versionWatch, len(instances))
	for i, vw := range ready.versionWatches() {
		watches[instances[i].Name] = vw
	}
	verify := keyVerifier(cfg, ep.transport, ep.pins)
	mcpHandler := wiring.NewHTTPHandler(wiring.HTTPOptions{
		Instances:           served,
		Endpoint:            cfg.HTTPEndpoint,
		CheckURLHost:        ep.checkHost,
		MaxAPIKeysPerClient: cfg.HTTPMaxAPIKeysPerClient,
		NewInstanceServer: (&keyServers{
			cfg: cfg, cat: cat, opts: opts, byName: byName, watches: watches, ep: ep,
			forget: func(name, key string) { gate.Forget(name, key) },
		}).build,
		MaxAPIKeys:            cfg.HTTPMaxAPIKeys,
		APIKeyIdleTimeout:     cfg.HTTPAPIKeyIdleTimeout,
		MaxSessions:           cfg.HTTPMaxSessions,
		SessionIdleTimeout:    cfg.HTTPSessionIdleTimeout,
		MaxConcurrentRequests: cfg.HTTPMaxConcurrentRequests,
		MaxBodyBytes:          cfg.HTTPMaxBodyBytes,
		HostsChecked:          len(cfg.HTTPAllowedHosts) > 0,
		Stateless:             cfg.HTTPStateless,
		RateLimitRPS:          cfg.HTTPRateLimitRPS,
		RateLimitBurst:        cfg.HTTPRateLimitBurst,
	})
	gate, err = wiring.NewAuthGate(wiring.AuthOptions{
		Mode:               authMode(cfg),
		Token:              cfg.HTTPToken,
		Verify:             verify,
		VerifyTimeout:      ep.checkTimeout(),
		Pinned:             ep.hasPin(),
		Endpoint:           cfg.HTTPEndpoint,
		ConfiguredKey:      func(name string) string { return byName[name].APIKey },
		Instance:           mcpHandler.ResolveInstance,
		CacheTTL:           cfg.HTTPAuthCacheTTL,
		MaxFailures:        cfg.HTTPAuthMaxFailures,
		FailureWindow:      cfg.HTTPAuthFailureWindow,
		NetworkFactor:      cfg.HTTPAuthNetworkFactor,
		TrustedProxies:     cfg.HTTPTrustedProxies,
		TrustedProxyHeader: cfg.HTTPTrustedProxyHeader,
	}, mcpHandler)
	if err != nil {
		mcpHandler.Close()
		return nil, nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", healthHandler(cfg, stopping))
	mux.Handle("/readyz", ready)
	// Outermost first: the Host, the origin and the credential are checked
	// without reading the body; only then does the endpoint read it.
	mux.Handle("/mcp", wiring.ProtectHost(cfg.HTTPAllowedHosts,
		wiring.ProtectOrigin(cfg.HTTPTrustedOrigins, gate)))
	if !cfg.DisableServerCard {
		card, cardErr := serverCardHandler(cfg, served)
		if cardErr != nil {
			mcpHandler.Close()
			return nil, nil, cardErr
		}
		mux.Handle(wiring.ServerCardPath, card)
		mux.Handle(wiring.MCPServerCardPath, card)
	}
	// Each instance's version is read in the background, so that a
	// difference from the catalog's is logged at startup.
	stopVersionReads := readVersionsInBackground(context.Background(), ready.versionWatches())
	return mux, func() { stopVersionReads(); mcpHandler.Close() }, nil
}

// keyServers builds the MCP servers of httpHandler's endpoint: one for each
// Arcane key on each instance.
type keyServers struct {
	cfg  *config.Config
	cat  *actioncatalog.Catalog
	opts wiring.Options
	// byName and watches are the configured instances and their version
	// watches, by instance name; both are empty in endpoint mode.
	byName  map[string]config.Instance
	watches map[string]*versionWatch
	ep      endpointParts
	// forget drops a key from the gate's accepted ones.
	forget func(name, key string)
}

// instance is the one called name: a configured instance, or in endpoint
// mode the client's own, whose name is its canonical URL (logs and messages
// say its scheme and host only).
func (k *keyServers) instance(name string) (config.Instance, bool) {
	if k.cfg.HTTPEndpoint {
		return config.Instance{Name: arcane.URLOrigin(name), URL: name, EnvironmentID: k.cfg.EnvironmentID}, true
	}
	inst, ok := k.byName[name]
	return inst, ok
}

// build returns the server of key on the instance called name.
func (k *keyServers) build(name, key string) (*mcp.Server, error) {
	inst, ok := k.instance(name)
	if !ok {
		return nil, fmt.Errorf("no Arcane instance %q", name)
	}
	base, pinned, err := k.ep.baseTransport(k.cfg, name, key)
	if err != nil {
		return nil, err
	}
	var hc *http.Client
	if checksKeys(k.cfg, inst, key) {
		// A key Arcane stops accepting (revoked, expired) is forgotten by
		// the gate at once, not at the end of its TTL.
		hc = &http.Client{Transport: &forgetOnUnauthorized{base: base, key: key, forget: func() { k.forget(name, key) }}}
	}
	deps, err := newDeps(k.cfg, inst, key, true, hc)
	if err != nil {
		return nil, err
	}
	// Assigned only when found: a nil *versionWatch in the interface would
	// not compare equal to nil.
	if vw := k.watches[name]; vw != nil {
		deps.Version = vw
	}
	if k.ep.watches != nil {
		deps.Version = k.ep.watches.get(name, pinned)
	}
	// Each key has its own server: its audit records name the key by
	// fingerprint, never the key, and the instance by name.
	keyed := withInstance(k.opts, inst.Name)
	keyed.Policy.Audit.KeyFingerprint = toolutil.KeyFingerprint(key)
	return wiring.NewServer(k.cat, deps, keyed)
}

// endpointParts are what endpoint mode adds to the handler: the guarded
// transport, the gate's early check of a URL spelled as an address, the
// client instances' version watches and the readiness without instances.
// All nil outside endpoint mode but ready.
type endpointParts struct {
	policy    *arcane.DestinationPolicy
	transport *http.Transport
	checkHost func(host string) error
	pins      *pinStore
	watches   *clientWatches
	ready     readyzHandler
}

// baseTransport carries the requests of the server of key on the instance
// name to Arcane: in endpoint mode through the destination guard, pinned to
// the address that answered the key check (D56, returned for the version
// watch); otherwise the configured transport.
func (ep endpointParts) baseTransport(cfg *config.Config, name, key string) (http.RoundTripper, netip.Addr, error) {
	if !cfg.HTTPEndpoint {
		return arcaneTransport(cfg), netip.Addr{}, nil
	}
	pinned, err := ep.pinned(name, key)
	if err != nil {
		return nil, netip.Addr{}, err
	}
	return ep.policy.PinnedTransport([]netip.Addr{pinned}), pinned, nil
}

// hasPin is the gate's AuthOptions.Pinned in endpoint mode, nil otherwise.
func (ep endpointParts) hasPin() func(instance, key string) bool {
	if ep.pins == nil {
		return nil
	}
	return func(instance, key string) bool {
		_, ok := ep.pins.get(instance, key)
		return ok
	}
}

// checkTimeout bounds a key check: a few seconds in endpoint mode, the
// gate's default otherwise (0).
func (ep endpointParts) checkTimeout() time.Duration {
	if ep.policy == nil {
		return 0
	}
	return endpointCheckTimeout
}

// endpointResolver, when set, resolves the names of client-named Arcane
// instances instead of the system resolver: a test's way to rebind a name.
var endpointResolver func(ctx context.Context, host string) ([]netip.Addr, error)

// pinned is the address the key check of key on the client URL name
// reached. The gate checks a key again before passing it when its pin is
// gone (AuthOptions.Pinned), through its slots, per-address limit and
// budget, so a server is only ever built against an address that answered
// as Arcane for that key; a pin that expired between the gate and the
// build refuses the build (the client's retry is checked again).
func (ep endpointParts) pinned(name, key string) (netip.Addr, error) {
	if addr, ok := ep.pins.get(name, key); ok {
		return addr, nil
	}
	return netip.Addr{}, errors.New("no recent key check pinned an address for this key: retry, and it is checked again")
}

// newEndpointParts builds endpointParts for cfg.
func newEndpointParts(cfg *config.Config, stopping <-chan struct{}) (endpointParts, error) {
	if !cfg.HTTPEndpoint {
		return endpointParts{}, nil
	}
	policy, err := cfg.NetworkPolicy()
	if err != nil {
		return endpointParts{}, fmt.Errorf("endpoint mode: %w", err)
	}
	if endpointResolver != nil {
		policy = policy.WithLookup(endpointResolver)
	}
	return endpointParts{
		policy:    policy,
		transport: policy.Transport(),
		checkHost: policy.CheckHost,
		// A pin outlives the accepted key it was earned with by a check's
		// length, so the gate rarely sees an accepted key without one.
		pins:    newPinStore(cfg.HTTPAuthCacheTTL + endpointCheckTimeout),
		watches: newClientWatches(cfg.HTTPMaxAPIKeys, policy),
		ready:   endpointReadiness{stopping: stopping},
	}, nil
}

// checksKeys reports whether the gate checks the key a server of inst runs
// as, so that a 401 from Arcane should make it forget the key: every key in
// apikey and endpoint mode, and in token mode without a token a client's
// key other than the instance's configured one (D56).
func checksKeys(cfg *config.Config, inst config.Instance, key string) bool {
	if authMode(cfg) == config.HTTPAuthAPIKey {
		return true
	}
	return cfg.HTTPToken == "" && key != inst.APIKey
}

// authMode is the configured HTTP authentication mode, token when unset.
func authMode(cfg *config.Config) string {
	if cfg.HTTPAuth == "" {
		return config.HTTPAuthToken
	}
	return cfg.HTTPAuth
}

// arcaneTransport is a transport to Arcane with the configured TLS
// verification.
func arcaneTransport(cfg *config.Config) *http.Transport {
	tr, ok := http.DefaultTransport.(*http.Transport)
	if ok {
		tr = tr.Clone()
	} else {
		tr = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}
	if cfg.SkipTLSVerify {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // explicit operator opt-in for self-signed Arcane servers
	}
	return tr
}

// forgetOnUnauthorized calls forget when Arcane answers 401 to a request
// made with key (not to one with another key of its own, such as
// environment.pair's).
type forgetOnUnauthorized struct {
	base   http.RoundTripper
	key    string
	forget func()
}

// RoundTrip implements http.RoundTripper.
func (t *forgetOnUnauthorized) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(r)
	if err == nil && resp.StatusCode == http.StatusUnauthorized && r.Header.Get("X-API-Key") == t.key {
		t.forget()
	}
	return resp, err //nolint:wrapcheck // a RoundTripper returns its transport's errors as they are
}

// maxMeBytes bounds the /api/auth/me answer the key check reads.
const maxMeBytes = 64 << 10

// keyVerifier returns the apikey mode's check of a caller's key on an
// instance, or nil in token mode: GET /api/auth/me with the key on that
// instance, a read every user may make of
// itself (it needs no permission, so a valid user key passes whatever its
// role or grants; Arcane only records the key's last use). A key is
// accepted only by a 200 whose body is Arcane's envelope around a user
// with an ID: a 200 from anything else at that URL (a login page, a SPA
// fallback) proves nothing. Rejected: a 401, and the 500 "Failed to get
// user information" that Arcane v2.16.1 answers for an environment access
// token (its middleware accepts those in X-API-Key as a synthetic user that
// /auth/me cannot load; checked live). Anything else, a 403 or a redirect
// included (Arcane answers neither there for an API key, so they come from
// something in front of it), means Arcane could not say. Redirects are not
// followed. One HTTP client serves every check.
//
// In endpoint mode (guarded and pins set) the check goes through the
// destination guard, and the address that answered is pinned for the key on
// that URL: its server dials that address alone (D56).
func keyVerifier(cfg *config.Config, guarded *http.Transport, pins *pinStore) func(ctx context.Context, instance, key string) error {
	if authMode(cfg) != config.HTTPAuthAPIKey && cfg.HTTPToken != "" {
		// Token mode with a token: a client that holds it is trusted.
		return nil
	}
	urls := map[string]string{}
	for _, in := range instancesOf(cfg) {
		urls[in.Name] = in.URL
	}
	tr := arcaneTransport(cfg)
	if guarded != nil {
		tr = guarded
	}
	check := &keyCheck{cfg: cfg, urls: urls, pins: pins, client: &http.Client{
		Transport:     tr,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	return check.verify
}

// keyCheck asks an instance's /api/auth/me about a key (see keyVerifier).
type keyCheck struct {
	cfg *config.Config
	// urls are the configured instances' base URLs, by name.
	urls map[string]string
	// client serves every check, and follows no redirect.
	client *http.Client
	// pins keeps the address that answered, in endpoint mode; nil otherwise.
	pins *pinStore
}

// verify returns nil when instance accepts key, and pins the address that
// answered in endpoint mode.
func (k *keyCheck) verify(ctx context.Context, instance, key string) error {
	base, ok := k.baseURL(instance)
	if !ok {
		return fmt.Errorf("no Arcane instance %q", instance)
	}
	client, err := arcane.New(arcane.Options{
		BaseURL: base, APIKey: key, HTTPClient: k.client, Timeout: k.cfg.Timeout,
		UserAgent: "arcane-mcp/" + version.Version,
	})
	if err != nil {
		return err
	}
	var answered netip.Addr
	trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) { answered, _ = arcane.ConnectedAddr(info.Conn) }}
	resp, err := client.Do(httptrace.WithClientTrace(ctx, trace), arcane.Request{Method: http.MethodGet, Path: "/auth/me"})
	if err != nil {
		err = meRefusal(err)
		if errors.Is(err, errNoUserBehindTheKey) && authMode(k.cfg) == config.HTTPAuthToken {
			return nil
		}
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if userErr := meUser(resp.StatusCode, resp.Body); userErr != nil {
		return userErr
	}
	return k.pin(instance, key, answered)
}

// baseURL is where key is sent: the instance the request picked, and only
// there. The gate resolved it from the configured list, or in endpoint mode
// it is the client's own canonical URL, reached through the destination
// guard.
func (k *keyCheck) baseURL(instance string) (string, bool) {
	if k.cfg.HTTPEndpoint {
		return instance, true
	}
	base, ok := k.urls[instance]
	return base, ok
}

// pin keeps the address that answered for key on instance, in endpoint
// mode; an answer from no address refuses the key.
func (k *keyCheck) pin(instance, key string, answered netip.Addr) error {
	if k.pins == nil {
		return nil
	}
	if !answered.IsValid() {
		return errors.New("GET /api/auth/me answered from no address that can be pinned")
	}
	k.pins.put(instance, key, answered)
	return nil
}

// meUser accepts an answer of /api/auth/me (its status and body) that is
// Arcane's envelope around a user with an ID.
func meUser(status int, body io.Reader) error {
	if status != http.StatusOK {
		return fmt.Errorf("GET /api/auth/me answered %d", status)
	}
	var me struct {
		Success bool `json:"success"`
		Data    struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(body, maxMeBytes)).Decode(&me); err != nil || !me.Success || me.Data.ID == "" {
		return errors.New("GET /api/auth/me answered 200 without an Arcane user: is ARCANE_URL Arcane?")
	}
	return nil
}

// meRefusal maps an error answer of /api/auth/me: ErrKeyRejected for a key
// Arcane refuses, errNoUserBehindTheKey (an ErrKeyRejected) for one it
// accepts with no user behind it, the error itself when Arcane could not
// say.
//
// Arcane v2.16.1 answers that same 500 detail when loading a real user
// fails for a transient database error, after the key itself was
// validated; such a key is then answered 401 and counted, which fails
// closed: the client retries and its key passes once the database does.
func meRefusal(err error) error {
	ae, ok := errors.AsType[*arcane.APIError](err)
	switch {
	case !ok:
		return err
	case ae.Status == http.StatusUnauthorized:
		return wiring.ErrKeyRejected
	case ae.Status == http.StatusInternalServerError && ae.Detail == "Failed to get user information":
		return errNoUserBehindTheKey
	}
	return err
}

// errNoUserBehindTheKey is /api/auth/me's 500 "Failed to get user
// information": Arcane's middleware accepted the credential, and there is
// no user to load behind it, which is what an environment access token is
// (checked live on v2.16.1 and v2.17.3: such a token lists environments and
// is refused containers:list). It is a refused key where the Bearer is a
// user's identity (apikey and endpoint mode), and an accepted one in token
// mode without a token, where those tokens built a server before client
// keys were checked (D56) and a refusal would break them.
var errNoUserBehindTheKey = fmt.Errorf("%w: Arcane accepted it but found no user behind it (an environment access token)", wiring.ErrKeyRejected)

// endStreamsOn ends every GET request (a session's standalone event stream,
// which a client holds open for as long as the session lives) once stopping
// is closed. http.Server.Shutdown waits for active requests and never cancels
// them, so a single connected client used to hold shutdown for its full
// timeout and turn a SIGTERM into exit status 1. POSTs (calls in flight) are
// left to finish.
func endStreamsOn(stopping <-chan struct{}, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			ctx, cancel := context.WithCancel(r.Context())
			defer cancel()
			go func() {
				select {
				case <-stopping:
					cancel()
				case <-ctx.Done():
				}
			}()
			r = r.WithContext(ctx)
		}
		next.ServeHTTP(w, r)
	})
}
