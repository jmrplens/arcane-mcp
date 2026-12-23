// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package netfixture gives tests network endpoints that fail on purpose
// without giving their port back.
//
// A test that closes an httptest server to get an unreachable URL hands the
// port back to the kernel at once: a parallel test, or another package's
// test binary under `make cover`, can be given the same port and answer the
// request that was meant to fail. DeadEndpoint and Server.Stop keep the port
// bound for the whole test and close every connection before reading from
// it, so the request fails the same way every time. cmd/audit_closed_servers
// refuses the old pattern.
package netfixture

import (
	"crypto/sha1" //nolint:gosec // RFC 6455 fixes SHA-1 for the handshake
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// DeadEndpoint returns the base URL (http://127.0.0.1:port) of a loopback
// port that accepts connections and closes each one before reading it. The
// port stays bound until the test ends.
func DeadEndpoint(tb testing.TB) string {
	tb.Helper()
	l, err := (&net.ListenConfig{}).Listen(tb.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		tb.Fatalf("netfixture: listen: %v", err)
	}
	dl := &listener{Listener: l}
	dl.dead.Store(true)
	done := make(chan struct{})
	go func() {
		defer close(done)
		// Accept returns only an error: every connection is closed inside.
		_, _ = dl.Accept()
	}()
	tb.Cleanup(func() {
		_ = l.Close()
		<-done
	})
	return "http://" + l.Addr().String()
}

// Server is an httptest server that can be stopped without giving its port
// back: after Stop, every connection is closed before it is read, as on a
// DeadEndpoint, while URL stays valid.
type Server struct {
	*httptest.Server
	l *listener
}

// NewServer starts a Server for h; it is closed when the test ends.
func NewServer(tb testing.TB, h http.Handler) *Server {
	tb.Helper()
	srv := httptest.NewUnstartedServer(h)
	l := &listener{Listener: srv.Listener}
	srv.Listener = l
	srv.Start()
	tb.Cleanup(srv.Close)
	return &Server{Server: srv, l: l}
}

// Stop makes the server unreachable: its open connections are closed and
// every later one is closed before it is read. The port stays bound.
func (s *Server) Stop() {
	s.l.dead.Store(true)
	s.CloseClientConnections()
}

// ErrPlantedWrite is the error every write of a FailingWebSocket returns.
var ErrPlantedWrite = errors.New("netfixture: planted write failure")

// FailingWebSocket is an http.RoundTripper that accepts every WebSocket
// handshake (101 with the Sec-WebSocket-Accept RFC 6455 derives from the
// key) and hands the client a connection whose writes fail with
// ErrPlantedWrite and whose reads end at once: coder/websocket uses a 101
// answer's body as the connection, so the first frame a handler writes after
// dialing fails, every time and without a server. Each request is sent on
// Requests when it is not nil.
type FailingWebSocket struct {
	Requests chan<- *http.Request
}

// RoundTrip answers r with an accepted upgrade.
func (f FailingWebSocket) RoundTrip(r *http.Request) (*http.Response, error) {
	if f.Requests != nil {
		f.Requests <- r
	}
	sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")) //nolint:gosec // RFC 6455 fixes SHA-1 here
	h := http.Header{}
	h.Set("Connection", "Upgrade")
	h.Set("Upgrade", "websocket")
	h.Set("Sec-WebSocket-Accept", base64.StdEncoding.EncodeToString(sum[:]))
	return &http.Response{StatusCode: http.StatusSwitchingProtocols, Header: h, Body: failingConn{}, Request: r}, nil
}

// failingConn is the connection of a FailingWebSocket upgrade.
type failingConn struct{}

func (failingConn) Read([]byte) (int, error)  { return 0, io.EOF }
func (failingConn) Write([]byte) (int, error) { return 0, ErrPlantedWrite }
func (failingConn) Close() error              { return nil }

// listener closes each connection it accepts while dead, instead of
// returning it.
type listener struct {
	net.Listener
	dead atomic.Bool
}

// Accept returns the next connection, or closes it and waits for another
// while the listener is dead.
func (l *listener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil || !l.dead.Load() {
			return c, err //nolint:wrapcheck // http.Server inspects Accept errors by type (net.Error, net.ErrClosed)
		}
		if tc, ok := c.(*net.TCPConn); ok {
			// Reset rather than a clean close, so the client sees the
			// connection fail rather than an empty answer.
			_ = tc.SetLinger(0)
		}
		_ = c.Close()
	}
}
