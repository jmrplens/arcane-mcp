// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
)

// runProbeArgs runs --probe with args in an isolated environment.
func runProbeArgs(t *testing.T, env map[string]string, args ...string) (code int, out, errOut string) {
	t.Helper()
	isolate(t, env)
	var o, e bytes.Buffer
	code = realMain(context.Background(), append([]string{"--probe"}, args...), &o, &e, nil)
	return code, o.String(), e.String()
}

// healthServer answers /healthz 200 and /readyz with readyStatus.
func healthServer(readyStatus int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			_, _ = w.Write([]byte("ok\n"))
		case "/readyz":
			w.WriteHeader(readyStatus)
			_, _ = w.Write([]byte("not ready: test\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func TestProbe_StdioModeIsHealthy(t *testing.T) {
	code, out, _ := runProbeArgs(t, nil)
	if code != probeHealthy || !strings.Contains(out, "stdio mode") {
		t.Fatalf("%d %q", code, out)
	}
}

func TestProbe_TCP(t *testing.T) {
	srv := httptest.NewServer(healthServer(http.StatusServiceUnavailable))
	t.Cleanup(srv.Close)
	addr := strings.TrimPrefix(srv.URL, "http://")
	_, port, _ := net.SplitHostPort(addr)
	if code, out, errOut := runProbeArgs(t, map[string]string{"ARCANE_MCP_HTTP_ADDR": addr}); code != probeHealthy || out != "arcane-mcp --probe: /healthz ok\n" {
		t.Fatalf("healthz: %d %q %q", code, out, errOut)
	}
	// A wildcard address is asked at loopback; the flag wins over the
	// environment.
	if code, _, errOut := runProbeArgs(t, map[string]string{"ARCANE_MCP_HTTP_ADDR": ":1"}, "--http", ":"+port); code != probeHealthy {
		t.Fatalf("wildcard: %d %q", code, errOut)
	}
	if code, _, errOut := runProbeArgs(t, nil, "--http", "0.0.0.0:"+port, "--ready"); code != probeUnhealthy || !strings.Contains(errOut, "/readyz answered 503 not ready: test") {
		t.Fatalf("readyz: %d %q", code, errOut)
	}
	if code, _, errOut := runProbeArgs(t, nil, "--http", "127.0.0.1:1", "--timeout", "1s"); code != probeUnhealthy || !strings.Contains(errOut, "unhealthy") {
		t.Fatalf("refused: %d %q", code, errOut)
	}
}

func TestProbe_UsageErrors(t *testing.T) {
	for _, args := range [][]string{{"--http", ":0"}, {"--http", "nonsense"}, {"--bogus"}} {
		if code, _, errOut := runProbeArgs(t, nil, args...); code != probeUsage || errOut == "" {
			t.Errorf("%q: %d %q", args, code, errOut)
		}
	}
}

func TestProbe_UnixSocketAndTLS(t *testing.T) {
	dir := shortDir(t)
	certFile, keyFile := writeTestCert(t, dir, "mcp.example.com")
	tlsCfg, err := tlsConfigFor(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	// HTTPS on loopback with a certificate for another name: asked without
	// verifying it.
	srv := httptest.NewUnstartedServer(healthServer(http.StatusOK))
	srv.TLS = tlsCfg
	srv.StartTLS()
	t.Cleanup(srv.Close)
	addr := strings.TrimPrefix(srv.URL, "https://")
	if code, _, errOut := runProbeArgs(t, map[string]string{"ARCANE_MCP_HTTP_ADDR": addr, "ARCANE_MCP_HTTP_TLS_CERT": certFile}, "--ready"); code != probeHealthy {
		t.Fatalf("https on loopback: %d %q", code, errOut)
	}
	// Plain HTTP to a TLS listener fails.
	if code, _, _ := runProbeArgs(t, map[string]string{"ARCANE_MCP_HTTP_ADDR": addr}); code != probeUnhealthy {
		t.Fatalf("http to an https listener: %d", code)
	}
	// A unix socket.
	path := filepath.Join(dir, "p.sock")
	cfg := &config.Config{HTTPAddr: path}
	cfg.HTTPSocketMode = 0o600
	ln, cleanup, err := listenHTTP(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	hs := &http.Server{Handler: healthServer(http.StatusOK), ReadHeaderTimeout: time.Second}
	go func() { _ = hs.Serve(ln) }()
	t.Cleanup(func() { _ = hs.Close() })
	if code, out, errOut := runProbeArgs(t, map[string]string{"ARCANE_MCP_HTTP_ADDR": "unix:" + path}); code != probeHealthy || !strings.Contains(out, "ok") {
		t.Fatalf("unix socket: %d %q %q", code, out, errOut)
	}
}

func TestProbeClient_NonLoopbackVerifiesAgainstTheCertificate(t *testing.T) {
	dir := shortDir(t)
	certFile, _ := writeTestCert(t, dir, "mcp.example.com")
	client, url, err := probeClient(config.ProbeTarget{Addr: "10.1.2.3:8443", TLSCert: certFile}, "/healthz", time.Second)
	if err != nil || url != "https://10.1.2.3:8443/healthz" {
		t.Fatalf("%q %v", url, err)
	}
	tr, _ := client.Transport.(*http.Transport)
	if tr.TLSClientConfig.InsecureSkipVerify || tr.TLSClientConfig.RootCAs == nil {
		t.Fatal("a non-loopback listener is not verified")
	}
	if _, url, _ = probeClient(config.ProbeTarget{Addr: "[::]:8080"}, "/readyz", time.Second); url != "http://[::1]:8080/readyz" {
		t.Fatalf("[::]: %q", url)
	}
	if _, url, _ = probeClient(config.ProbeTarget{Addr: "localhost:8080", TLSCert: certFile}, "/healthz", time.Second); url != "https://localhost:8080/healthz" {
		t.Fatalf("localhost: %q", url)
	}
}

// TestProbeRoots_SystemRootsPlusTheServersCertificate: the pool a probe of a
// non-loopback listener verifies against is the system's roots with the
// configured certificate added, and the system's alone when that file cannot
// be read (D48: mutants of probeRoots survived without it).
func TestProbeRoots_SystemRootsPlusTheServersCertificate(t *testing.T) {
	system, err := x509.SystemCertPool()
	if err != nil {
		t.Skipf("no system roots here: %v", err)
	}
	if got := probeRoots(filepath.Join(t.TempDir(), "absent.pem")); !got.Equal(system) {
		t.Error("an unreadable certificate did not leave the system roots as they are")
	}
	certFile, _ := writeTestCert(t, shortDir(t), "mcp.example.com")
	raw, err := os.ReadFile(certFile)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(raw)
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = cert.Verify(x509.VerifyOptions{Roots: probeRoots(certFile), DNSName: "mcp.example.com"}); err != nil {
		t.Errorf("the configured certificate is not trusted: %v", err)
	}
}

// TestProbe_ReadsTheListenerFromTheNamedEnvFile: --env-file after --probe
// names the file the server was given, and the probe finds the listener in
// it, as the server would.
func TestProbe_ReadsTheListenerFromTheNamedEnvFile(t *testing.T) {
	srv := httptest.NewServer(healthServer(http.StatusOK))
	t.Cleanup(srv.Close)
	named := filepath.Join(t.TempDir(), "listener.env")
	if err := os.WriteFile(named, []byte("ARCANE_MCP_HTTP_ADDR="+strings.TrimPrefix(srv.URL, "http://")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := runProbeArgs(t, nil, "--env-file", named); code != probeHealthy || !strings.Contains(out, "ok") || errOut != "" {
		t.Fatalf("probe with --env-file: %d %q %q", code, out, errOut)
	}
}
