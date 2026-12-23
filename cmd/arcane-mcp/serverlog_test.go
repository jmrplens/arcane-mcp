// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"crypto/tls"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// debugLogger sends the default logger, debug level included, to a buffer
// for the test.
func debugLogger(t *testing.T) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

func TestServerErrorLog_ThrottlesHandshakeFailuresOnly(t *testing.T) {
	logs := debugLogger(t)
	now := time.Unix(1000, 0)
	var pending []func()
	var delays []time.Duration
	l := &serverErrorLog{every: time.Minute, now: func() time.Time { return now }, after: func(d time.Duration, f func()) {
		delays = append(delays, d)
		pending = append(pending, f)
	}}
	const flush = "" // a step that runs the flushes due
	steps := []struct {
		advance time.Duration
		line    string
		want    string // "": no new line
	}{
		{0, "http: TLS handshake error from 10.0.0.1:4000: EOF", `level=WARN msg="TLS handshake failed" remote=10.0.0.1:4000 error=EOF suppressed=0 logEvery=1m0s`},
		{time.Second, "http: TLS handshake error from [2001:db8::1]:4001: client sent an HTTP request to an HTTPS server", `level=DEBUG msg="TLS handshake failed" remote=[2001:db8::1]:4001 error="client sent an HTTP request to an HTTPS server"`},
		{time.Second, "http: Accept error: too many open files; retrying in 5ms", `level=ERROR msg="HTTP server error" error="Accept error: too many open files; retrying in 5ms"`},
		{time.Second, "http: TLS handshake error from 10.0.0.2:4002: remote error: tls: bad certificate", `level=DEBUG msg="TLS handshake failed" remote=10.0.0.2:4002 error="remote error: tls: bad certificate"`},
		// A failure after the interval logs the count itself; the flush due
		// then has nothing left to say.
		{time.Minute, "http: TLS handshake error from 10.0.0.3:4003: EOF", `level=WARN msg="TLS handshake failed" remote=10.0.0.3:4003 error=EOF suppressed=2`},
		{0, flush, ""},
		{time.Second, "http: superfluous response.WriteHeader call", `level=ERROR msg="HTTP server error" error="superfluous response.WriteHeader call"`},
		// A burst that stops: its count is logged when the flush comes due.
		{time.Second, "http: TLS handshake error from 10.0.0.4:4004: EOF", `level=DEBUG msg="TLS handshake failed" remote=10.0.0.4:4004`},
		{time.Second, "http: TLS handshake error from 10.0.0.5:4005: EOF", `level=DEBUG msg="TLS handshake failed" remote=10.0.0.5:4005`},
		{time.Minute, flush, `level=WARN msg="TLS handshakes failed and were not logged" count=2 logEvery=1m0s`},
		// The count was that interval's warning.
		{time.Second, "http: TLS handshake error from 10.0.0.6:4006: EOF", `level=DEBUG msg="TLS handshake failed" remote=10.0.0.6:4006`},
	}
	logged := 0
	for _, s := range steps {
		now = now.Add(s.advance)
		if s.line == flush {
			due := pending
			pending = nil
			for _, f := range due {
				f()
			}
		} else if n, err := l.Write([]byte(s.line + "\n")); err != nil || n != len(s.line)+1 {
			t.Fatalf("Write = %d, %v", n, err)
		}
		if s.want != "" {
			logged++
		}
		lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
		if len(lines) != logged || (s.want != "" && !strings.Contains(lines[logged-1], s.want)) {
			t.Fatalf("after %q the log is:\n%s\nwant %d lines, the last containing %s", s.line, logs.String(), logged, s.want)
		}
	}
	// One flush per burst, each due one interval after the warning before it.
	if want := []time.Duration{59 * time.Second, 58 * time.Second, 59 * time.Second}; !slices.Equal(delays, want) {
		t.Fatalf("flushes scheduled after %v, want %v", delays, want)
	}
}

// TestNewHTTPServer_TLSHandshakeFailuresLoggedOncePerInterval drives real
// failed handshakes against a TLS listener (plain HTTP, a connection closed
// at once, a client refusing the self-signed certificate): one warning,
// the others at debug level, and nothing from net/http's own logger.
func TestNewHTTPServer_TLSHandshakeFailuresLoggedOncePerInterval(t *testing.T) {
	logs := debugLogger(t)
	certFile, keyFile := writeTestCert(t, t.TempDir(), "localhost")
	tlsCfg, err := tlsConfigFor(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	srv := newHTTPServer(http.NotFoundHandler())
	srv.TLSConfig = tlsCfg
	// The count of the ones left out is flushed here, not a minute later in
	// another test.
	el, ok := srv.ErrorLog.Writer().(*serverErrorLog)
	if !ok {
		t.Fatalf("ErrorLog writes to %T", srv.ErrorLog.Writer())
	}
	flushed := make(chan func(), 1)
	el.after = func(_ time.Duration, f func()) { flushed <- f }
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- srv.ServeTLS(ln, "", "") }()
	t.Cleanup(func() {
		_ = srv.Close()
		if serveErr := <-served; !errors.Is(serveErr, http.ErrServerClosed) {
			t.Errorf("ServeTLS = %v", serveErr)
		}
	})
	addr := ln.Addr().String()
	dial := func() net.Conn {
		t.Helper()
		c, dialErr := (&net.Dialer{}).DialContext(t.Context(), "tcp", addr)
		if dialErr != nil {
			t.Fatal(dialErr)
		}
		return c
	}

	plain := dial()
	_, _ = io.WriteString(plain, "GET / HTTP/1.0\r\n\r\n")
	body, _ := io.ReadAll(plain)
	_ = plain.Close()
	if !strings.Contains(string(body), "HTTPS server") {
		t.Fatalf("plain HTTP answered %q", body)
	}
	_ = dial().Close()
	tc := tls.Client(dial(), &tls.Config{ServerName: "localhost", MinVersion: tls.VersionTLS12})
	if err = tc.HandshakeContext(t.Context()); err == nil {
		t.Fatal("a client that does not trust the certificate completed the handshake")
	}
	_ = tc.Close()

	deadline := time.Now().Add(10 * time.Second)
	for strings.Count(logs.String(), `msg="TLS handshake failed"`) < 3 {
		if time.Now().After(deadline) {
			t.Fatalf("three failed handshakes were not all logged:\n%s", logs.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	out := logs.String()
	if n := strings.Count(out, `level=WARN msg="TLS handshake failed"`); n != 1 {
		t.Fatalf("%d warnings for three failed handshakes in one interval:\n%s", n, out)
	}
	if strings.Count(out, `level=DEBUG msg="TLS handshake failed"`) != 2 || strings.Contains(out, "level=ERROR") {
		t.Fatalf("log:\n%s", out)
	}
	(<-flushed)()
	if !strings.Contains(logs.String(), `msg="TLS handshakes failed and were not logged" count=2`) {
		t.Fatalf("the count of the failures left out was not logged:\n%s", logs.String())
	}
}

// TestNewServerErrorLog_FlushesOnATimer: the production log schedules its
// flush with a real timer.
func TestNewServerErrorLog_FlushesOnATimer(t *testing.T) {
	el, ok := newServerErrorLog().Writer().(*serverErrorLog)
	if !ok || el.every != handshakeLogEvery {
		t.Fatalf("newServerErrorLog writes to %#v", el)
	}
	fired := make(chan struct{})
	el.after(time.Millisecond, func() { close(fired) })
	<-fired
}
