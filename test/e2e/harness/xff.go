// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package harness

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"time"
)

// RandomForwardedFor returns a random address in 10.0.0.0/8 for an
// X-Forwarded-For header. The estate's managers trust the header
// (TRUSTED_PROXIES), so a caller that sends a fresh one per request is not
// throttled by Arcane's per-IP rate limit on login, refresh, passkey and
// OIDC callback routes (5/min, shared by every client of the estate).
func RandomForwardedFor() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return fmt.Sprintf("10.%d.%d.%d", b[0], b[1], b[2])
}

// XFFProxy is a loopback reverse proxy to an Arcane manager that gives every
// request a RandomForwardedFor address (replacing any the client sent). A
// scenario that runs the real arcane-mcp binary cannot hand it an HTTP
// client, so it points the binary's ARCANE_URL at URL instead.
type XFFProxy struct {
	// URL is the proxy's base URL (http://127.0.0.1:<port>).
	URL  string
	srv  *http.Server
	tr   *http.Transport
	done chan struct{}
}

// StartXFFProxy starts an XFFProxy in front of target (an Arcane base URL).
// The outbound Host header is target's, so Arcane sees the requests as if
// they were sent to it directly.
func StartXFFProxy(target string) (*XFFProxy, error) {
	u, err := url.Parse(target)
	if err != nil {
		return nil, fmt.Errorf("xff proxy target: %w", err)
	}
	if u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("xff proxy target %q is not an absolute URL", target)
	}
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("xff proxy: %w", err)
	}
	// The proxy's own transport, which opens a connection to Arcane per
	// request: no upstream connection is shared with another client of the
	// test process (http.DefaultTransport) or kept idle between requests,
	// where Arcane or a closing peer could drop it under a request that
	// reuses it. A CI run lost a response that way ("read error
	// during body copy: use of closed network connection"), seen by the
	// binary as an unexpected EOF; the cause was not found.
	tr := &http.Transport{
		DialContext:       (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		DisableKeepAlives: true,
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(u)
			pr.Out.Header.Set("X-Forwarded-For", RandomForwardedFor())
		},
		Transport: tr,
		// Streamed responses (logs, events) reach the binary as they come.
		FlushInterval: -1,
		// A failure names the proxy and its target, so a run's log tells
		// it from the binary's own errors.
		ErrorLog: log.New(os.Stderr, "xff proxy to "+u.Host+": ", log.LstdFlags|log.Lmicroseconds),
	}
	p := &XFFProxy{
		URL:  "http://" + ln.Addr().String(),
		srv:  &http.Server{Handler: rp, ReadHeaderTimeout: 30 * time.Second},
		tr:   tr,
		done: make(chan struct{}),
	}
	go func() {
		defer close(p.done)
		_ = p.srv.Serve(ln)
	}()
	return p, nil
}

// Close stops the proxy and its open connections.
func (p *XFFProxy) Close() error {
	err := p.srv.Close()
	<-p.done
	p.tr.CloseIdleConnections()
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("xff proxy: %w", err)
	}
	return nil
}
