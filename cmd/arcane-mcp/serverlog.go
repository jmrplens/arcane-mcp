// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"log"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// handshakeLogEvery bounds the failed TLS handshakes logged at warn level:
// one per interval, carrying how many were left out since the previous one;
// the ones left out at the end of a burst are counted in a warning of their
// own one interval after the last one logged. Every one is still logged at
// debug level.
const handshakeLogEvery = time.Minute

// handshakeErrorPrefix starts net/http's line for a failed TLS handshake
// (port scanners, plain HTTP sent to the TLS port, clients that refuse the
// certificate), followed by "<address>: <reason>".
const handshakeErrorPrefix = "http: TLS handshake error from "

// serverErrorLog is the http.Server's ErrorLog, sent to slog. net/http logs
// every failed TLS handshake, one line per connection, so anything that
// probes a public port floods the log; those are throttled to one warning
// per interval. Every other line (accept errors, a panic net/http caught, a
// handler misusing the ResponseWriter) is logged as an error, each one.
type serverErrorLog struct {
	every time.Duration
	now   func() time.Time
	// after runs f once d has passed (time.AfterFunc).
	after func(d time.Duration, f func())

	mu sync.Mutex
	// last is when a failed handshake was last logged at warn level (zero:
	// never); suppressed counts the ones left out since; flushPending is set
	// while a count of them is due.
	last         time.Time
	suppressed   int
	flushPending bool
}

// newServerErrorLog returns the ErrorLog of the HTTP server.
func newServerErrorLog() *log.Logger {
	after := func(d time.Duration, f func()) { time.AfterFunc(d, f) }
	return log.New(&serverErrorLog{every: handshakeLogEvery, now: time.Now, after: after}, "", 0)
}

// Write implements io.Writer; log.Logger calls it once per line.
func (l *serverErrorLog) Write(p []byte) (int, error) {
	line := strings.TrimSpace(string(p))
	rest, handshake := strings.CutPrefix(line, handshakeErrorPrefix)
	if !handshake {
		slog.Error("HTTP server error", "error", strings.TrimPrefix(line, "http: "))
		return len(p), nil
	}
	remote, reason, _ := strings.Cut(rest, ": ")
	l.mu.Lock()
	now := l.now()
	if !l.last.IsZero() && now.Sub(l.last) < l.every {
		l.suppressed++
		if !l.flushPending {
			l.flushPending = true
			l.after(l.every-now.Sub(l.last), l.flush)
		}
		l.mu.Unlock()
		slog.Debug("TLS handshake failed", "remote", remote, "error", reason)
		return len(p), nil
	}
	suppressed := l.suppressed
	l.last, l.suppressed = now, 0
	l.mu.Unlock()
	slog.Warn("TLS handshake failed", "remote", remote, "error", reason,
		"suppressed", suppressed, "logEvery", l.every)
	return len(p), nil
}

// flush logs how many failed handshakes were left out since the last warning,
// if any still are: the end of a burst, or one interval of a long one.
func (l *serverErrorLog) flush() {
	l.mu.Lock()
	n := l.suppressed
	l.flushPending, l.suppressed = false, 0
	if n > 0 {
		// The count is this interval's warning.
		l.last = l.now()
	}
	l.mu.Unlock()
	if n > 0 {
		slog.Warn("TLS handshakes failed and were not logged", "count", n, "logEvery", l.every)
	}
}
