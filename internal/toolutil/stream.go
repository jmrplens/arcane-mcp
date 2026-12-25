// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/coder/websocket"
)

// Bounds for collecting from live streams: a stream becomes one
// request/response action that listens for a bounded window.
const (
	DefaultStreamSeconds = 5
	MaxStreamSeconds     = 120
)

// StreamWindow returns the collection window for a requested number of
// seconds, applying the default and the cap.
func StreamWindow(seconds int) time.Duration {
	switch {
	case seconds <= 0:
		seconds = DefaultStreamSeconds
	case seconds > MaxStreamSeconds:
		seconds = MaxStreamSeconds
	}
	return time.Duration(seconds) * time.Second
}

// WSMessage is one received WebSocket message.
type WSMessage struct {
	Binary bool
	Data   []byte
}

// CollectOptions bounds a collection.
type CollectOptions struct {
	// Window is the longest time to listen.
	Window time.Duration
	// MaxMessages stops after this many messages (0: unbounded).
	MaxMessages int
	// MaxBytes stops once this much payload was received (0: unbounded).
	MaxBytes int64
	// Unit names one message in progress notifications ("log line",
	// "sample"); empty sends none.
	Unit string
	// ExpectedMessages is the total progress notifications report (0:
	// unknown).
	ExpectedMessages int
	// EOFEndsStream accepts a connection that ends at a frame boundary
	// without a close frame as the end of the stream, whether or not
	// anything was received. Arcane v3.4.1 ends its log and stats streams
	// that way: the hub that serves them drops every client without a
	// handshake once the source is done (backend/pkg/ws/hub.go closeAll),
	// so the logs of a container that printed nothing are a bare EOF. Left
	// off for a session whose close says how it went (attach).
	EOFEndsStream bool
}

// StreamCloseError is a stream the server ended with a close status other
// than a normal one.
type StreamCloseError struct {
	Code   websocket.StatusCode
	Reason string
}

// Error implements error.
func (e *StreamCloseError) Error() string {
	if e.Reason == "" {
		return fmt.Sprintf("stream closed with status %d", e.Code)
	}
	return fmt.Sprintf("stream closed with status %d: %s", e.Code, e.Reason)
}

// StopReason says why a collection ended.
type StopReason string

// Stop reasons.
const (
	StopClosed      StopReason = "stream closed by Arcane"
	StopWindow      StopReason = "collection window elapsed"
	StopMaxMessages StopReason = "message limit reached"
	StopMaxBytes    StopReason = "byte limit reached"
	// StopEOF is a stream that ended at a frame boundary without a close
	// frame before anything arrived (EOFEndsStream): how Arcane ends a
	// finished, empty log, but a connection dropped cleanly by a proxy or a
	// restart looks the same.
	StopEOF StopReason = "stream ended without a close frame before any message"
)

// CollectWS reads messages from conn until a bound is hit or the server
// closes the stream, then closes conn. When the call carries a progress
// token and opts.Unit is set, each message is a (rate-limited) progress
// notification and the end of the collection a final one. A stream that did
// not end normally (StreamEnd) is an error, and what had arrived comes back
// with it.
func CollectWS(ctx context.Context, conn *websocket.Conn, opts CollectOptions) ([]WSMessage, StopReason, error) {
	var rep *Progress
	if opts.Unit != "" {
		rep = ProgressFrom(ctx)
	}
	out, reason, err := collectWS(ctx, conn, opts, rep)
	if err == nil && rep.Active() {
		rep.Done(ctx, float64(len(out)), float64(opts.ExpectedMessages),
			fmt.Sprintf("collected %d %s(s): %s", len(out), opts.Unit, reason))
	}
	return out, reason, err
}

// StreamEnd reads err, what a read of a WebSocket returned when the stream
// was over: nil for a normal close, a *StreamCloseError for any other close
// status and a read error for a connection that ended without a close
// frame. A close frame without a status is a normal end, as Arcane's own
// proxy reads it (backend/pkg/ws/proxy.go).
func StreamEnd(err error) error {
	ce, ok := errors.AsType[websocket.CloseError](err)
	if !ok {
		return fmt.Errorf("read stream: %w", err)
	}
	if ce.Code != websocket.StatusNormalClosure && ce.Code != websocket.StatusNoStatusRcvd {
		return &StreamCloseError{Code: ce.Code, Reason: ce.Reason}
	}
	return nil
}

// endedStream reads err, what ended a stream after got messages and before
// its window did: the reason when it is the end of the output, an error when
// it is not or the caller's ctx is done.
func endedStream(ctx context.Context, opts CollectOptions, got int, err error) (StopReason, error) {
	if ctx.Err() != nil {
		return "", fmt.Errorf("stream collection cancelled: %w", ctx.Err())
	}
	if opts.EOFEndsStream && errors.Is(err, io.EOF) {
		if got > 0 {
			return StopClosed, nil
		}
		return StopEOF, nil
	}
	if end := StreamEnd(err); end != nil {
		return "", end
	}
	return StopClosed, nil
}

func collectWS(ctx context.Context, conn *websocket.Conn, opts CollectOptions, rep *Progress) ([]WSMessage, StopReason, error) {
	defer func() { _ = conn.CloseNow() }()
	window := opts.Window
	if window <= 0 {
		window = StreamWindow(0)
	}
	rctx, cancel := context.WithTimeout(ctx, window)
	defer cancel()
	var (
		out   []WSMessage
		bytes int64
	)
	for {
		typ, data, err := conn.Read(rctx)
		if err != nil {
			if errors.Is(rctx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
				_ = conn.Close(websocket.StatusNormalClosure, "")
				return out, StopWindow, nil
			}
			reason, endErr := endedStream(ctx, opts, len(out), err)
			return out, reason, endErr
		}
		out = append(out, WSMessage{Binary: typ == websocket.MessageBinary, Data: data})
		bytes += int64(len(data))
		if rep.Active() {
			rep.Update(ctx, float64(len(out)), float64(opts.ExpectedMessages), fmt.Sprintf("received %d %s(s)", len(out), opts.Unit))
		}
		if bound := opts.reached(len(out), bytes); bound != "" {
			_ = conn.Close(websocket.StatusNormalClosure, "")
			return out, bound, nil
		}
	}
}

// reached is the bound that a collection of messages with size bytes has
// hit, or "" while it may go on.
func (o CollectOptions) reached(messages int, size int64) StopReason {
	switch {
	case o.MaxMessages > 0 && messages >= o.MaxMessages:
		return StopMaxMessages
	case o.MaxBytes > 0 && size >= o.MaxBytes:
		return StopMaxBytes
	}
	return ""
}
