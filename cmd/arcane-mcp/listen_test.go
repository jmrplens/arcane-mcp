// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
)

// shortDir is a temporary directory for a unix socket, whose path must fit
// in sun_path: 104 bytes on macOS, 108 on Linux and Windows. t.TempDir()
// does not (macOS's $TMPDIR is /var/folders/<..>/T/, and the directory
// carries the test's name), so the directory is made directly in /tmp, or in
// the system temporary directory on Windows (C:\Users\<user>\AppData\Local\Temp).
func shortDir(t *testing.T) string {
	t.Helper()
	parent := "/tmp"
	if runtime.GOOS == "windows" {
		parent = os.TempDir() //nolint:usetesting // t.TempDir() is too long for a socket path (see above)
	}
	dir, err := os.MkdirTemp(parent, "amcp") //nolint:usetesting // t.TempDir() is too long for a socket path (see above)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestListenHTTP_UnixSocket(t *testing.T) {
	path := filepath.Join(shortDir(t), "mcp.sock")
	cfg := &config.Config{HTTPAddr: path}
	cfg.HTTPSocketMode = 0o640
	ln, cleanup, err := listenHTTP(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("%v %v", info, err)
	}
	// Windows has no permission bits (the socket takes the directory's ACL).
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o640 {
		t.Fatalf("mode %v", info.Mode())
	}
	// A second server on the same path is refused: the first answers.
	hs := &http.Server{Handler: http.NotFoundHandler(), ReadHeaderTimeout: time.Second}
	go func() { _ = hs.Serve(ln) }()
	if _, _, err = listenHTTP(t.Context(), &config.Config{HTTPAddr: "unix:" + path}); err == nil || !strings.Contains(err.Error(), "already served") {
		t.Fatalf("a live socket: %v", err)
	}
	_ = ln.Close()
	cleanup()
	if _, err = os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("the socket is left: %v", err)
	}
	cleanup()
}

func TestListenHTTP_StaleSocketReplacedOtherFilesKept(t *testing.T) {
	dir := shortDir(t)
	stale := filepath.Join(dir, "stale.sock")
	// A socket file nobody answers on: listen, then close without unlinking.
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", stale)
	if err != nil {
		t.Fatal(err)
	}
	if ul, ok := l.(*net.UnixListener); ok {
		ul.SetUnlinkOnClose(false)
	}
	_ = l.Close()
	cfg := &config.Config{HTTPAddr: stale}
	cfg.HTTPSocketMode = 0o660
	ln, cleanup, err := listenHTTP(t.Context(), cfg)
	if err != nil {
		t.Fatalf("a stale socket: %v", err)
	}
	_ = ln.Close()
	cleanup()

	regular := filepath.Join(dir, "file")
	if err = os.WriteFile(regular, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = listenHTTP(t.Context(), &config.Config{HTTPAddr: regular}); err == nil || !strings.Contains(err.Error(), "is not a socket") {
		t.Fatalf("a regular file: %v", err)
	}
	if b, _ := os.ReadFile(regular); string(b) != "keep me" {
		t.Fatal("the regular file was touched")
	}
	if _, _, err = listenHTTP(t.Context(), &config.Config{HTTPAddr: filepath.Join(dir, "missing", "x.sock")}); err == nil {
		t.Fatal("a socket in a directory that does not exist")
	}
	if _, _, err = listenHTTP(t.Context(), &config.Config{HTTPAddr: "127.0.0.1:-1"}); err == nil {
		t.Fatal("a bad TCP address")
	}
}

func TestHealthHandler_PlainAndJSON(t *testing.T) {
	draining := make(chan struct{})
	cfg := &config.Config{
		Surface: "dynamic", APIKey: "arc_secret", HTTPToken: "tok_secret", Password: "pw_secret",
		Instances: []config.Instance{{Name: "home", URL: "https://nas.internal", APIKey: "arc_secret"}},
	}
	h := healthHandler(cfg, draining)
	get := func(url string, header map[string]string) (int, string, string) {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, url, http.NoBody)
		for k, v := range header {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h(rec, req)
		return rec.Code, rec.Header().Get("Content-Type"), rec.Body.String()
	}
	for _, accept := range []string{"", "application/json, text/event-stream", "text/plain", "application/json;;"} {
		if code, _, body := get("/healthz", map[string]string{"Accept": accept}); code != http.StatusOK || body != "ok\n" {
			t.Fatalf("plain with Accept %q: %d %q", accept, code, body)
		}
	}
	digest := configDigest(cfg)
	for _, tc := range []struct {
		url    string
		header map[string]string
	}{{"/healthz?format=json", nil}, {"/healthz", map[string]string{"Accept": "application/json; charset=utf-8"}}} {
		code, ct, body := get(tc.url, tc.header)
		if code != http.StatusOK || ct != "application/json" || !strings.Contains(body, `"configDigest":"`+digest+`"`) || !strings.Contains(body, `"draining":false`) {
			t.Fatalf("json: %d %q %q", code, ct, body)
		}
		for _, secret := range []string{"secret", "nas.internal"} {
			if strings.Contains(body, secret) {
				t.Fatalf("the answer names %q: %s", secret, body)
			}
		}
	}
	close(draining)
	if _, _, body := get("/healthz?format=json", nil); !strings.Contains(body, `"draining":true`) {
		t.Fatalf("draining: %q", body)
	}
	if len(digest) != 12 {
		t.Fatalf("digest %q", digest)
	}
	// The digest follows the settings, not the secrets.
	other := *cfg
	other.APIKey, other.HTTPToken, other.Password = "arc_other", "tok_other", "pw_other"
	if configDigest(&other) != digest {
		t.Fatal("the digest depends on a secret's value")
	}
	other.ReadOnly = true
	if configDigest(&other) == digest {
		t.Fatal("the digest ignores read-only")
	}
}

// TestServeHTTP_DrainDelay: on cancel (SIGTERM) /readyz answers 503 for the
// delay while the server still serves, then the server stops.
func TestServeHTTP_DrainDelay(t *testing.T) {
	var status atomic.Int32
	status.Store(http.StatusOK)
	arcane, _ := fakeHealth(t, &status)
	path := filepath.Join(shortDir(t), "drain.sock")
	isolate(t, map[string]string{"ARCANE_URL": arcane.URL, "ARCANE_MCP_HTTP_DRAIN_DELAY": "600ms"})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- realMain(ctx, []string{"--http", path}, io.Discard, io.Discard, nil) }()
	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}}
	readyz := func() int {
		resp, err := client.Get("http://x/readyz") //nolint:noctx // a test against a local socket
		if err != nil {
			return 0
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	deadline := time.Now().Add(startupWait)
	for readyz() != http.StatusOK {
		if time.Now().After(deadline) {
			t.Fatal("never ready")
		}
		time.Sleep(20 * time.Millisecond)
	}
	start := time.Now()
	cancel()
	time.Sleep(100 * time.Millisecond)
	if code := readyz(); code != http.StatusServiceUnavailable {
		t.Fatalf("draining /readyz: %d", code)
	}
	if code := <-done; code != 0 {
		t.Fatalf("exit %d", code)
	}
	if took := time.Since(start); took < 500*time.Millisecond {
		t.Fatalf("stopped after %s, before the drain delay", took)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("the socket is left: %v", err)
	}
}
