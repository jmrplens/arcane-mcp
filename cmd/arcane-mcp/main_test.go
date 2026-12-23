// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

var configKeys = []string{
	"ARCANE_URL", "ARCANE_API_KEY", "ARCANE_USERNAME", "ARCANE_PASSWORD", "ARCANE_SKIP_TLS_VERIFY",
	"ARCANE_ENVIRONMENT_ID", "ARCANE_MCP_TOOL_SURFACE", "ARCANE_MCP_READ_ONLY", "ARCANE_MCP_SAFE_MODE",
	"ARCANE_MCP_EXCLUDE_TOOLS", "ARCANE_MCP_MAX_DOWNLOAD_BYTES", "ARCANE_MCP_TIMEOUT",
	"ARCANE_MCP_HTTP_ADDR", "ARCANE_MCP_HTTP_TOKEN", "LOG_LEVEL",
	"ARCANE_MCP_HTTP_MAX_API_KEYS", "ARCANE_MCP_HTTP_API_KEY_IDLE_TIMEOUT", "ARCANE_MCP_HTTP_SESSION_IDLE_TIMEOUT",
	"ARCANE_MCP_HTTP_MAX_BODY_BYTES", "ARCANE_MCP_HTTP_TRUSTED_ORIGINS",
	"ARCANE_MCP_HTTP_MAX_SESSIONS", "ARCANE_MCP_HTTP_MAX_CONCURRENT_REQUESTS", "ARCANE_MCP_HTTP_ALLOWED_HOSTS",
	"ARCANE_MCP_ACTION_TIMEOUT", "ARCANE_MCP_ELICITATION", "ARCANE_MCP_ELICITATION_TIMEOUT",
	"ARCANE_MCP_AUDIT_LOG", "ARCANE_MCP_AUDIT_LOG_ARG_NAMES",
	"ARCANE_MCP_HTTP_STATELESS", "ARCANE_MCP_LOG_LEVEL", "ARCANE_MCP_ICONS", "ARCANE_MCP_OUTPUT_SCHEMAS", config.EnvFileVar,
}

// startupWait bounds the wait for realMain to start serving. It is a
// hang guard, not a measure: startup builds the catalog, which takes
// seconds under -race on a loaded runner (CI failed at 5 s, 2026-11-10).
const startupWait = 30 * time.Second

// isolate clears every config variable, sets env, and runs in an empty
// directory with an empty home directory of its own, so no dotenv file is
// read.
func isolate(t *testing.T, env map[string]string) {
	t.Helper()
	for _, k := range configKeys {
		t.Setenv(k, "")
		_ = os.Unsetenv(k)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for k, v := range env {
		t.Setenv(k, v)
	}
	t.Chdir(t.TempDir())
}

// fakeArcane records the API key of every request and answers the container
// list.
type fakeArcane struct {
	srv  *httptest.Server
	mu   sync.Mutex
	keys []string
}

func newFakeArcane(t *testing.T) *fakeArcane {
	t.Helper()
	f := &fakeArcane{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if answerVersion(t, w, r) {
			return
		}
		f.mu.Lock()
		f.keys = append(f.keys, r.Header.Get("X-API-Key"))
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"success":true,"data":[{"id":"c1"}]}`)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeArcane) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.keys...)
}

func callList(t *testing.T, cs *mcp.ClientSession) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "arcane_execute_action",
		Arguments: map[string]any{"action": "container.list"},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	return res
}

func TestRealMain_Version_PrintsAndExitsZero(t *testing.T) {
	for _, arg := range []string{"--version", "version"} {
		var out, errb bytes.Buffer
		if code := realMain(context.Background(), []string{arg}, &out, &errb, nil); code != 0 {
			t.Fatalf("%s: code = %d", arg, code)
		}
		if !strings.HasPrefix(out.String(), "arcane-mcp ") {
			t.Fatalf("%s: output = %q", arg, out.String())
		}
	}
}

func TestRealMain_InvalidConfig_ExitsTwo(t *testing.T) {
	isolate(t, nil)
	var out, errb bytes.Buffer
	if code := realMain(context.Background(), nil, &out, &errb, nil); code != 2 {
		t.Fatalf("code = %d", code)
	}
	if !strings.Contains(errb.String(), "ARCANE_URL is required") {
		t.Fatalf("stderr = %q", errb.String())
	}
}

// TestRealMain_WorkingDirEnvFile_AnnouncedEvenWhenTheStartFails: a start
// that fails because the working directory's .env is no longer read says so
// before the error, at WARN whatever ARCANE_MCP_LOG_LEVEL says, naming the
// keys it would have set and where they belong now.
func TestRealMain_WorkingDirEnvFile_AnnouncedEvenWhenTheStartFails(t *testing.T) {
	isolate(t, map[string]string{"ARCANE_MCP_LOG_LEVEL": "error"})
	if err := os.WriteFile(".env", []byte("ARCANE_URL=http://arcane\nARCANE_API_KEY=k\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := realMain(context.Background(), nil, &out, &errb, nil); code != 2 {
		t.Fatalf("code = %d, stderr = %s", code, errb.String())
	}
	logs := errb.String()
	warned := strings.Index(logs, "level=WARN msg=\"ignoring the .env file in the working directory\"")
	for _, want := range []string{"key_count=2", "ARCANE_API_KEY", "ARCANE_URL", "~/.arcane-mcp.env", config.EnvFileVar} {
		if !strings.Contains(logs, want) {
			t.Errorf("stderr lacks %q:\n%s", want, logs)
		}
	}
	if failed := strings.Index(logs, "ARCANE_URL is required"); warned < 0 || failed < warned {
		t.Errorf("want the warning before the refusal:\n%s", logs)
	}
}

// TestRealMain_Help_AnnouncesNothing: help is printed before any file is
// looked at, as gitlab-mcp-server prints it.
func TestRealMain_Help_AnnouncesNothing(t *testing.T) {
	isolate(t, nil)
	if err := os.WriteFile(".env", []byte("ARCANE_URL=http://arcane\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := realMain(context.Background(), []string{"--help"}, &out, &errb, nil); code != 0 || errb.Len() != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errb.String())
	}
	if !strings.Contains(out.String(), "-env-file") || !strings.Contains(out.String(), config.EnvFileVar) {
		t.Errorf("--help lacks the env-file flag or variable:\n%s", out.String())
	}
}

func TestRealMain_ClientError_ExitsOne(t *testing.T) {
	// A bare URL's query is the Arcane client's to refuse, after the
	// configuration loaded.
	isolate(t, map[string]string{"ARCANE_URL": "http://arcane/?k=v", "ARCANE_API_KEY": "k"})
	var out, errb bytes.Buffer
	if code := realMain(context.Background(), nil, &out, &errb, nil); code != 1 {
		t.Fatalf("code = %d, stderr = %s", code, errb.String())
	}
	if !strings.Contains(errb.String(), "a base URL has no query or fragment") {
		t.Fatalf("stderr = %q", errb.String())
	}
}

// TestRealMain_URLWithoutScheme_RefusedBeforeTheCatalog: an ARCANE_URL
// without a scheme, or with another one, is a configuration error (status
// 2) found before the catalog is built, with the scheme to add.
func TestRealMain_URLWithoutScheme_RefusedBeforeTheCatalog(t *testing.T) {
	for url, want := range map[string]string{
		"arcane.example.com:3552": `ARCANE_URL: "arcane.example.com:3552" has no scheme: write it as http://arcane.example.com:3552 or https://arcane.example.com:3552`,
		"ftp://arcane":            `ARCANE_URL: "ftp://arcane" is not an http or https URL`,
	} {
		t.Run(url, func(t *testing.T) {
			isolate(t, map[string]string{"ARCANE_URL": url, "ARCANE_API_KEY": "k"})
			var out, errb bytes.Buffer
			if code := realMain(context.Background(), nil, &out, &errb, nil); code != 2 {
				t.Fatalf("code = %d, stderr = %s", code, errb.String())
			}
			if !strings.Contains(errb.String(), want) || strings.Contains(errb.String(), "catalog built") {
				t.Fatalf("stderr = %q", errb.String())
			}
		})
	}
}

func TestRealMain_Stdio_ServesUntilClientCloses(t *testing.T) {
	arcane := newFakeArcane(t)
	isolate(t, map[string]string{"ARCANE_URL": arcane.srv.URL, "ARCANE_API_KEY": "operator-key", "LOG_LEVEL": "nonsense"})
	st, ct := mcp.NewInMemoryTransports()
	var errb bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- realMain(context.Background(), nil, io.Discard, &errb, st) }()

	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "t"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if res := callList(t, cs); res.IsError {
		t.Fatalf("call failed: %+v", res.Content)
	}
	_ = cs.Close()
	if code := <-done; code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errb.String())
	}
	if got := arcane.seen(); len(got) != 1 || got[0] != "operator-key" {
		t.Fatalf("Arcane saw keys %v", got)
	}
}

func TestRun_UnknownSurface_ReturnsError(t *testing.T) {
	cfg := &config.Config{ArcaneURL: "http://arcane", APIKey: "k", Surface: "bogus"}
	st, _ := mcp.NewInMemoryTransports()
	if err := run(context.Background(), cfg, st); err == nil || !strings.Contains(err.Error(), "unknown tool surface") {
		t.Fatalf("err = %v", err)
	}
}

func TestRealMain_HTTP_StopsOnCancel(t *testing.T) {
	isolate(t, map[string]string{"ARCANE_URL": "http://arcane"})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- realMain(ctx, []string{"--http", "127.0.0.1:0"}, io.Discard, io.Discard, nil) }()
	cancel()
	if code := <-done; code != 0 {
		t.Fatalf("code = %d", code)
	}
}

func TestServeHTTP_BadAddress_ReturnsError(t *testing.T) {
	cfg := &config.Config{ArcaneURL: "http://arcane", HTTPAddr: "127.0.0.1:-1"}
	err := serveHTTP(context.Background(), cfg, nil, wiring.Options{})
	if err == nil || !strings.Contains(err.Error(), "serve HTTP") {
		t.Fatalf("err = %v", err)
	}
}

// headerTransport adds fixed headers to every request.
type headerTransport struct{ h http.Header }

func (t headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	maps.Copy(r.Header, t.h)
	return http.DefaultTransport.RoundTrip(r)
}

func connectHTTP(t *testing.T, url string, h http.Header) (*mcp.ClientSession, error) {
	t.Helper()
	tr := &mcp.StreamableClientTransport{Endpoint: url + "/mcp", HTTPClient: &http.Client{Transport: headerTransport{h}}, MaxRetries: -1}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "t"}, nil).Connect(context.Background(), tr, nil)
	if err == nil {
		t.Cleanup(func() { _ = cs.Close() })
	}
	return cs, err
}

func httpServer(t *testing.T, cfg *config.Config, opts wiring.Options) *httptest.Server {
	t.Helper()
	cat, err := wiring.BuildCatalog(wiring.Options{Catalog: actioncatalog.Options{ReadOnly: true}})
	if err != nil {
		t.Fatal(err)
	}
	handler, release, err := httpHandler(cfg, cat, opts, make(chan struct{}))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(func() {
		release()
		srv.Close()
	})
	return srv
}

func TestHTTPHandler_Healthz(t *testing.T) {
	srv := httpServer(t, &config.Config{HTTPToken: "secret"}, wiring.Options{})
	resp, err := http.Get(srv.URL + "/healthz") //nolint:noctx // test against a local httptest server
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(body) != "ok\n" {
		t.Fatalf("healthz = %d %q", resp.StatusCode, body)
	}
}

func TestHTTPHandler_Token_Required(t *testing.T) {
	arcane := newFakeArcane(t)
	srv := httpServer(t, &config.Config{ArcaneURL: arcane.srv.URL, APIKey: "operator", HTTPToken: "secret"}, wiring.Options{})
	tests := []struct {
		name   string
		header http.Header
		ok     bool
	}{
		{"no token", http.Header{}, false},
		{"wrong token", http.Header{"Authorization": {"Bearer nope"}}, false},
		{"right token", http.Header{"Authorization": {"Bearer secret"}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := connectHTTP(t, srv.URL, tt.header)
			if (err == nil) != tt.ok {
				t.Fatalf("connect err = %v, want ok=%v", err, tt.ok)
			}
		})
	}
}

func TestHTTPHandler_PerClientAPIKey_UsedForArcane(t *testing.T) {
	arcane := newFakeArcane(t)
	cfg := &config.Config{ArcaneURL: arcane.srv.URL, APIKey: "operator", Username: "admin", Password: "pw", EnvironmentID: "0"}
	srv := httpServer(t, cfg, wiring.Options{})
	for _, h := range []http.Header{
		{wiring.APIKeyHeader: {"client-a"}},
		// A second session reuses the client-a server.
		{wiring.APIKeyHeader: {"client-a"}},
		// No key falls back to the operator's.
		{},
	} {
		cs, err := connectHTTP(t, srv.URL, h)
		if err != nil {
			t.Fatalf("connect: %v", err)
		}
		if res := callList(t, cs); res.IsError {
			t.Fatalf("call failed: %+v", res.Content)
		}
	}
	got := arcane.seen()
	if strings.Join(got, ",") != "client-a,client-a,operator" {
		t.Fatalf("Arcane saw keys %v", got)
	}
}

func TestPolicyOf_MapsTheConfiguration(t *testing.T) {
	tests := []struct {
		name string
		cfg  config.Config
		want toolutil.Policy
	}{
		{
			"defaults",
			config.Config{Elicitation: true, AuditLog: true, ElicitationTimeout: 5 * time.Minute, ActionTimeout: 30 * time.Minute},
			toolutil.Policy{ElicitTimeout: 5 * time.Minute, ActionTimeout: 30 * time.Minute},
		},
		{
			"everything switched",
			config.Config{SafeMode: true, AuditLogArgNames: true, ElicitationTimeout: time.Minute, ActionTimeout: time.Hour, DisableOutputSchemas: true},
			toolutil.Policy{SafeMode: true, DisableElicitation: true, ElicitTimeout: time.Minute, ActionTimeout: time.Hour, Audit: toolutil.AuditOptions{Disabled: true, ArgNames: true}, NoOutputSchemas: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := policyOf(&tt.cfg); got != tt.want {
				t.Fatalf("policyOf = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestHTTPHandler_AuditNamesTheKeyByFingerprint(t *testing.T) {
	arcane := newFakeArcane(t)
	var log bytes.Buffer
	var mu sync.Mutex
	logger := slog.New(slog.NewTextHandler(&lockedWriter{w: &log, mu: &mu}, nil))
	cfg := &config.Config{ArcaneURL: arcane.srv.URL, APIKey: "operator", EnvironmentID: "0"}
	srv := httpServer(t, cfg, wiring.Options{Policy: toolutil.Policy{Audit: toolutil.AuditOptions{Logger: logger}}})
	for _, key := range []string{"client-a", ""} {
		cs, err := connectHTTP(t, srv.URL, http.Header{wiring.APIKeyHeader: {key}})
		if err != nil {
			t.Fatalf("connect: %v", err)
		}
		callList(t, cs)
	}
	mu.Lock()
	out := log.String()
	mu.Unlock()
	for _, want := range []string{"key=" + toolutil.KeyFingerprint("client-a"), "key=" + toolutil.KeyFingerprint("operator")} {
		if !strings.Contains(out, want) {
			t.Errorf("audit lacks %s:\n%s", want, out)
		}
	}
	if strings.Contains(out, "client-a") || strings.Contains(out, "operator") {
		t.Errorf("audit carries a key:\n%s", out)
	}
}

// lockedWriter serializes writes from concurrent handlers.
type lockedWriter struct {
	w  io.Writer
	mu *sync.Mutex
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func TestHTTPHandler_NoUsableCredentials_Refused(t *testing.T) {
	tests := []struct {
		name string
		cfg  *config.Config
		opts wiring.Options
	}{
		{"no key and no session", &config.Config{ArcaneURL: "http://arcane"}, wiring.Options{}},
		{"client cannot be built", &config.Config{ArcaneURL: "ftp://arcane", APIKey: "k"}, wiring.Options{}},
		{"server cannot be built", &config.Config{ArcaneURL: "http://arcane", APIKey: "k"}, wiring.Options{Surface: "bogus"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httpServer(t, tt.cfg, tt.opts)
			if _, err := connectHTTP(t, srv.URL, http.Header{}); err == nil {
				t.Fatal("connect succeeded")
			}
		})
	}
}

func TestServeStdio_LeavesAfterGraceWithACallInFlight(t *testing.T) {
	entered, release := make(chan struct{}, 1), make(chan struct{})
	arcane := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		entered <- struct{}{}
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"success":true,"data":[]}`)
	}))
	defer arcane.Close()
	releaseHeld := sync.OnceFunc(func() { close(release) })
	defer releaseHeld()
	cfg := &config.Config{ArcaneURL: arcane.URL, APIKey: "k", EnvironmentID: "0", Timeout: time.Minute, MaxDownloadBytes: 1 << 20}
	cat, err := wiring.BuildCatalog(wiring.Options{})
	if err != nil {
		t.Fatal(err)
	}
	deps, err := newDeps(cfg, stdioInstance(cfg), cfg.APIKey, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	server, err := wiring.NewServer(cat, deps, wiring.Options{})
	if err != nil {
		t.Fatal(err)
	}
	st, ct := mcp.NewInMemoryTransports()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- serveStdio(ctx, server, st, 100*time.Millisecond) }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "t"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()
	go func() {
		_, _ = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "arcane_execute_action", Arguments: map[string]any{"action": "container.list"}})
	}()
	<-entered
	cancel()
	select {
	case got := <-done:
		if !errors.Is(got, context.Canceled) {
			t.Fatalf("serveStdio = %v, want context.Canceled", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serveStdio waited for the call in flight")
	}
	releaseHeld() // let the abandoned handler finish before the deferred closes wait on it
}

func TestEndStreamsOn_EndsGETsOnly(t *testing.T) {
	stopping := make(chan struct{})
	h := endStreamsOn(stopping, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			<-r.Context().Done()
		}
		if r.Context().Err() != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	post := httptest.NewRecorder()
	h.ServeHTTP(post, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", http.NoBody))
	if post.Code != http.StatusOK {
		t.Fatalf("POST = %d", post.Code)
	}
	done := make(chan int, 1)
	go func() {
		get := httptest.NewRecorder()
		h.ServeHTTP(get, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp", http.NoBody))
		done <- get.Code
	}()
	close(stopping)
	select {
	case code := <-done:
		if code != http.StatusServiceUnavailable {
			t.Fatalf("GET = %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the GET outlived stopping")
	}
}

// setLogger sends the default logger to w for the test.
func setLogger(t *testing.T, w io.Writer) {
	t.Helper()
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(w, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
}

func TestRealMain_Help_PrintsUsageAndExitsZero(t *testing.T) {
	isolate(t, nil)
	var out, errb bytes.Buffer
	if code := realMain(context.Background(), []string{"--help"}, &out, &errb, nil); code != 0 {
		t.Fatalf("code = %d, stderr %q", code, errb.String())
	}
	for _, want := range []string{"Usage: arcane-mcp", "-http-max-api-keys", "ARCANE_MCP_HTTP_TRUSTED_ORIGINS", "ARCANE_MCP_HTTP_TOKEN"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("--help lacks %q", want)
		}
	}
	if errb.Len() != 0 {
		t.Errorf("--help wrote to stderr: %q", errb.String())
	}
}

func TestRealMain_UnreadableLimit_ExitsTwo(t *testing.T) {
	isolate(t, map[string]string{"ARCANE_URL": "http://arcane", "ARCANE_MCP_HTTP_MAX_SESSIONS": "many"})
	var errb bytes.Buffer
	if code := realMain(context.Background(), []string{"--http", "127.0.0.1:0"}, io.Discard, &errb, nil); code != 2 {
		t.Fatalf("code = %d", code)
	}
	if !strings.Contains(errb.String(), `ARCANE_MCP_HTTP_MAX_SESSIONS="many" is not a whole number`) {
		t.Fatalf("stderr = %q", errb.String())
	}
}

func TestRealMain_HTTPWithoutToken_WarnsTrustedNetworkOnly(t *testing.T) {
	for _, tc := range []struct {
		token string
		warns bool
	}{{"", true}, {"secret", false}} {
		isolate(t, map[string]string{"ARCANE_URL": "http://arcane", "ARCANE_MCP_HTTP_TOKEN": tc.token})
		var errb syncBuffer
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan int, 1)
		go func() { done <- realMain(ctx, []string{"--http", "127.0.0.1:0"}, io.Discard, &errb, nil) }()
		deadline := time.Now().Add(startupWait)
		for !strings.Contains(errb.String(), "serving Streamable HTTP") && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		time.Sleep(20 * time.Millisecond)
		cancel()
		if code := <-done; code != 0 {
			t.Fatalf("code = %d", code)
		}
		if got := strings.Contains(errb.String(), "trusted network"); got != tc.warns {
			t.Errorf("token %q: warned %v:\n%s", tc.token, got, errb.String())
		}
		if tc.token != "" && strings.Contains(errb.String(), tc.token) {
			t.Errorf("the token was logged")
		}
	}
}

// syncBuffer is a bytes.Buffer the server's logger and the test may use at
// once.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestHTTPHandler_TokenRefusal_IsAJSONRPCError(t *testing.T) {
	srv := httpServer(t, &config.Config{ArcaneURL: "http://arcane", APIKey: "k", HTTPToken: "secret"}, wiring.Options{})
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/mcp",
		strings.NewReader(`{"jsonrpc":"2.0","id":4,"method":"initialize","params":{}}`))
	req.Header.Set("Authorization", "Bearer wrong")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") != "Bearer" ||
		!strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("%d %v", resp.StatusCode, resp.Header)
	}
	// The id stays null: the body of an unauthenticated request is not read.
	want := `{"jsonrpc":"2.0","id":null,"error":{"code":-40100,"message":"unauthorized: send the server's token as Authorization: Bearer \u003cARCANE_MCP_HTTP_TOKEN\u003e"}}` + "\n"
	if string(body) != want || strings.Contains(string(body), "secret") {
		t.Fatalf("body %q", body)
	}
}

func TestHTTPHandler_ProbesAndOrigin(t *testing.T) {
	var status atomic.Int32
	status.Store(http.StatusOK)
	arcane, _ := fakeHealth(t, &status)
	cfg := &config.Config{ArcaneURL: arcane.URL, APIKey: "k", HTTPToken: "secret", HTTPTrustedOrigins: []string{"https://app.example"}}
	srv := httpServer(t, cfg, wiring.Options{})
	get := func(path string, header map[string]string) (int, http.Header) {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodOptions, srv.URL+path, http.NoBody)
		if header == nil {
			req.Method = http.MethodGet
		}
		for k, v := range header {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode, resp.Header
	}
	if code, _ := get("/readyz", nil); code != http.StatusOK {
		t.Fatalf("/readyz without a token: %d", code)
	}
	// A trusted origin's preflight is answered before the token is asked.
	code, h := get("/mcp", map[string]string{"Origin": "https://app.example", "Access-Control-Request-Method": "POST"})
	if code != http.StatusNoContent || h.Get("Access-Control-Allow-Origin") != "https://app.example" {
		t.Fatalf("preflight: %d %v", code, h)
	}
}
