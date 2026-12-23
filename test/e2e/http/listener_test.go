// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build httpe2e

package httpe2e

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"maps"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// listenerProcess is the binary started with its own listener settings
// (TLS, a unix socket), which the harness, built for plain TCP, does not
// know how to wait for: --probe does.
type listenerProcess struct {
	cmd    *exec.Cmd
	env    []string
	stderr *harness.SyncBuffer
	done   chan error
}

// startListener runs the binary with cfg plus extra variables and waits
// until `arcane-mcp --probe` (with the same environment) answers healthy.
func startListener(t *testing.T, cfg harness.ServerConfig, extra map[string]string) *listenerProcess {
	t.Helper()
	if cfg.Extra == nil {
		cfg.Extra = map[string]string{}
	}
	maps.Copy(cfg.Extra, extra)
	p := &listenerProcess{env: cfg.Environ(), stderr: &harness.SyncBuffer{}, done: make(chan error, 1)}
	p.cmd = exec.Command(binary) //nolint:noctx // the binary under test, stopped below
	p.cmd.Dir = t.TempDir()
	p.cmd.Env = p.env
	p.cmd.Stderr = p.stderr
	harness.PrepareForTermination(p.cmd)
	harness.DieWithParent(p.cmd)
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { p.done <- p.cmd.Wait() }()
	t.Cleanup(func() {
		select {
		case werr := <-p.done:
			// Already gone: no signal, since on Windows a CTRL_BREAK names
			// a process group, and one that no longer exists must not be
			// sent one (as Process.Stop checks first).
			_ = werr
			return
		default:
		}
		_ = harness.SignalTermination(p.cmd.Process)
		select {
		case werr := <-p.done:
			_ = werr // how it ended is the test's business, not the cleanup's
		case <-time.After(15 * time.Second):
			_ = p.cmd.Process.Kill()
		}
	})
	deadline := time.Now().Add(20 * time.Second)
	for {
		if code, out := p.probe(t); code == 0 {
			return p
		} else if time.Now().After(deadline) {
			t.Fatalf("never healthy (probe %d %q); stderr:\n%s", code, out, p.stderr.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// probe runs `arcane-mcp --probe args` with the server's environment.
func (p *listenerProcess) probe(t *testing.T, args ...string) (code int, out string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, append([]string{"--probe"}, args...)...)
	cmd.Env = p.env
	harness.DieWithParent(cmd)
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		code = ee.ExitCode()
	case err != nil:
		t.Fatal(err)
	}
	return code, buf.String()
}

// selfSigned writes a certificate for mcp.example.com and its key to dir.
func selfSigned(t *testing.T, dir string) (certFile, keyFile string, pool *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "mcp.example.com"},
		DNSNames: []string{"mcp.example.com"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kder, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certFile, keyFile = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	_ = os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	_ = os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder}), 0o600)
	leaf, _ := x509.ParseCertificate(der)
	pool = x509.NewCertPool()
	pool.AddCert(leaf)
	return certFile, keyFile, pool
}

// initialize POSTs an initialize with client to url and returns the result's
// serverInfo name.
func initialize(t *testing.T, client *http.Client, url string) string {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, url, strings.NewReader(initBody()))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	msgs, err := messages(resp.Header.Get("Content-Type"), raw)
	if err != nil || len(msgs) == 0 {
		t.Fatalf("initialize: %d %q %v", resp.StatusCode, raw, err)
	}
	res, _ := msgs[0]["result"].(map[string]any)
	info, _ := res["serverInfo"].(map[string]any)
	name, _ := info["name"].(string)
	return name
}

// TestListener_TLS serves HTTPS (TLS 1.2 at least) with
// ARCANE_MCP_HTTP_TLS_CERT/_KEY: an MCP client that trusts the certificate
// initializes, plain HTTP and TLS 1.1 are refused, and --probe (which asks
// its own loopback listener without verifying the name) is healthy.
func TestListener_TLS(t *testing.T) {
	f := fake(t)
	addr, err := harness.FreeAddr(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	certFile, keyFile, pool := selfSigned(t, t.TempDir())
	p := startListener(t, config(f), map[string]string{
		"ARCANE_MCP_HTTP_ADDR": addr, "ARCANE_MCP_HTTP_TLS_CERT": certFile, "ARCANE_MCP_HTTP_TLS_KEY": keyFile,
	})
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}
	if name := initialize(t, client, "https://"+addr+"/mcp"); name != "arcane-mcp" {
		t.Fatalf("serverInfo %q", name)
	}
	if resp, herr := http.Get("http://" + addr + "/healthz"); herr == nil { //nolint:noctx // a local test server
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Error("plain HTTP answered on the TLS listener")
		}
	}
	old := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS11, MaxVersion: tls.VersionTLS11}}} // the point is that TLS 1.1 is refused
	if resp, oerr := old.Get("https://" + addr + "/healthz"); oerr == nil {                                                                                  //nolint:noctx // a local test server
		_ = resp.Body.Close()
		t.Error("TLS 1.1 was accepted")
	}
	if code, out := p.probe(t); code != 0 || !strings.Contains(out, "/healthz ok") {
		t.Fatalf("probe: %d %q", code, out)
	}
	resp, err := client.Get("https://" + addr + "/healthz?format=json") //nolint:noctx // a local test server
	if err != nil {
		t.Fatal(err)
	}
	var health map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&health)
	_ = resp.Body.Close()
	if health["status"] != "ok" || health["configDigest"] == "" || strings.Contains(p.stderr.String(), testKey) {
		t.Fatalf("health %v", health)
	}
}

// TestListener_UnixSocket serves on a unix socket with
// ARCANE_MCP_HTTP_SOCKET_MODE, answers MCP through it, is probed by --probe,
// drains (/readyz 503) for ARCANE_MCP_HTTP_DRAIN_DELAY after SIGTERM and
// removes the socket when it stops.
func TestListener_UnixSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a unix socket's file mode (ARCANE_MCP_HTTP_SOCKET_MODE) is POSIX; the deployment it serves is a Unix one")
	}
	f := fake(t)
	path := filepath.Join(t.TempDir(), "mcp.sock")
	p := startListener(t, config(f), map[string]string{
		"ARCANE_MCP_HTTP_ADDR": path, "ARCANE_MCP_HTTP_SOCKET_MODE": "0600", "ARCANE_MCP_HTTP_DRAIN_DELAY": "1s",
	})
	info, err := os.Lstat(path)
	if err != nil || info.Mode().Perm() != 0o600 || info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("socket %v %v", info, err)
	}
	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}}
	if name := initialize(t, client, "http://localhost/mcp"); name != "arcane-mcp" {
		t.Fatalf("serverInfo %q", name)
	}
	if strings.Contains(p.stderr.String(), "trusted network") {
		t.Error("a unix socket was warned about as a network listener")
	}
	_ = harness.SignalTermination(p.cmd.Process)
	time.Sleep(200 * time.Millisecond)
	if code, out := p.probe(t, "--ready"); code != 1 || !strings.Contains(out, "503") {
		t.Fatalf("draining probe: %d %q", code, out)
	}
	if code, _ := p.probe(t); code != 0 {
		t.Fatal("liveness failed while draining")
	}
	select {
	case err = <-p.done:
		p.done <- err
	case <-time.After(15 * time.Second):
		t.Fatal("did not stop after the drain delay")
	}
	if _, err = os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("the socket is left: %v", err)
	}
}
