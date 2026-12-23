// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
)

// defaultProbeTimeout bounds `arcane-mcp --probe`: the image's HEALTHCHECK
// allows five seconds, and a local listener that has not answered in three
// will not.
const defaultProbeTimeout = 3 * time.Second

// Exit codes of --probe.
const (
	probeHealthy   = 0
	probeUnhealthy = 1
	probeUsage     = 2
)

// runProbe is `arcane-mcp --probe [--ready] [--timeout d] [--http addr]
// [--http-tls-cert file] [--env-file path]`: it asks the HTTP listener this
// configuration describes (ARCANE_MCP_HTTP_ADDR and ARCANE_MCP_HTTP_TLS_CERT
// from ~/.arcane-mcp.env, the file ARCANE_MCP_ENV_FILE or --env-file names,
// the environment or the flags, as the server reads them) for /healthz
// (/readyz with --ready) and exits 0 on a 200, 1 otherwise. It is the
// image's HEALTHCHECK, which has no shell or curl to run: it never starts a
// server, never needs an Arcane URL or credential, and never takes longer
// than the timeout.
//
// Without an HTTP address the configuration is a stdio server, which has no
// listener to ask: the probe says so and exits 0, because the image's
// HEALTHCHECK also runs in a stdio container (`docker run -i`), where a
// failing probe would mark a working server unhealthy (and get it restarted
// by an orchestrator that acts on health) for nothing; a stdio server is
// alive exactly while its process is, which Docker already knows.
func runProbe(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	target, opts, err := config.LoadProbeTarget(args)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return probeUsage
	}
	path, timeout := "/healthz", defaultProbeTimeout
	for _, o := range opts {
		switch {
		case o == "ready":
			path = "/readyz"
		case strings.HasPrefix(o, "timeout="):
			timeout, _ = time.ParseDuration(strings.TrimPrefix(o, "timeout="))
		}
	}
	if target.Addr == "" {
		_, _ = fmt.Fprintln(stdout, "arcane-mcp --probe: stdio mode (ARCANE_MCP_HTTP_ADDR is not set): no HTTP listener to probe. A stdio server is healthy while its process runs")
		return probeHealthy
	}
	client, url, err := probeClient(target, path, timeout)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "arcane-mcp --probe:", err)
		return probeUsage
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody) //nolint:gosec // G704: the probe asks the operator's own configured listener
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "arcane-mcp --probe:", err)
		return probeUsage
	}
	resp, err := client.Do(req) //nolint:gosec // G704: the probe asks the operator's own configured listener
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "arcane-mcp --probe: unhealthy:", err)
		return probeUnhealthy
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	line := strings.TrimSpace(strings.SplitN(string(body), "\n", 2)[0])
	if resp.StatusCode != http.StatusOK {
		_, _ = fmt.Fprintf(stderr, "arcane-mcp --probe: unhealthy: %s answered %d %s\n", path, resp.StatusCode, line)
		return probeUnhealthy
	}
	_, _ = fmt.Fprintf(stdout, "arcane-mcp --probe: %s %s\n", path, line)
	return probeHealthy
}

// probeClient returns the HTTP client and URL that reach path on target: a
// unix socket by its path; a TCP listener on a wildcard address (":8080",
// "0.0.0.0:8080", "[::]:8080") at loopback; any other at its address. With
// a certificate the probe speaks HTTPS: to loopback or a socket without
// verifying it (the probe asks its own server, which may well present a
// certificate for a public name or a self-signed one), elsewhere verified
// against the system roots plus that certificate.
func probeClient(target config.ProbeTarget, path string, timeout time.Duration) (*http.Client, string, error) {
	scheme := "http"
	if target.TLSCert != "" {
		scheme = "https"
	}
	tr := &http.Transport{Proxy: nil, DisableKeepAlives: true, ResponseHeaderTimeout: timeout}
	client := &http.Client{
		Transport: tr, Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	if sock, unix := config.IsUnixSocket(target.Addr); unix {
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		}
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12} //nolint:gosec // the probe asks its own server over a local socket
		return client, scheme + "://localhost" + path, nil
	}
	host, port, err := net.SplitHostPort(target.Addr)
	if err != nil {
		return nil, "", fmt.Errorf("ARCANE_MCP_HTTP_ADDR %q is not host:port or a socket path: %w", target.Addr, err)
	}
	if port == "0" {
		return nil, "", errors.New("the server listens on port 0, chosen by the kernel: give --probe the port it logged (--http 127.0.0.1:<port>)")
	}
	loopback := true
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	default:
		addr, perr := netip.ParseAddr(host)
		loopback = (perr == nil && addr.IsLoopback()) || host == "localhost"
	}
	if scheme == "https" {
		cfg := &tls.Config{MinVersion: tls.VersionTLS12}
		if loopback {
			cfg.InsecureSkipVerify = true //nolint:gosec // G402: the probe asks its own server on loopback
		} else {
			cfg.RootCAs = probeRoots(target.TLSCert)
		}
		tr.TLSClientConfig = cfg
	}
	return client, scheme + "://" + net.JoinHostPort(host, port) + path, nil
}

// probeRoots is the system roots plus the server's own certificate, for a
// listener on a non-loopback address.
func probeRoots(certFile string) *x509.CertPool {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if pem, rerr := os.ReadFile(certFile); rerr == nil { //nolint:gosec // the operator's own certificate path
		pool.AppendCertsFromPEM(pem)
	}
	return pool
}
