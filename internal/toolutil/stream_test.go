// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// wsServer runs serve for each accepted WebSocket connection.
func wsDial(t *testing.T, serve func(ctx context.Context, c *websocket.Conn)) *websocket.Conn {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("Accept: %v", err)
			return
		}
		serve(r.Context(), c)
	}))
	t.Cleanup(srv.Close)
	conn, _, err := websocket.Dial(context.Background(), "ws"+strings.TrimPrefix(srv.URL, "http"), nil) //nolint:bodyclose // coder/websocket closes the handshake response body itself
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	return conn
}

func send(ctx context.Context, c *websocket.Conn, typ websocket.MessageType, msgs ...string) {
	for _, m := range msgs {
		if err := c.Write(ctx, typ, []byte(m)); err != nil {
			return
		}
	}
}

// waitClientClose blocks until the client closes the connection.
func waitClientClose(ctx context.Context, c *websocket.Conn) {
	for {
		if _, _, err := c.Read(ctx); err != nil {
			return
		}
	}
}

func TestCollectWS_StopReasons(t *testing.T) {
	tests := []struct {
		name      string
		serve     func(ctx context.Context, c *websocket.Conn)
		opts      toolutil.CollectOptions
		want      toolutil.StopReason
		wantCount int
		wantErr   bool
	}{
		{
			name: "window elapsed",
			serve: func(ctx context.Context, c *websocket.Conn) {
				send(ctx, c, websocket.MessageText, "one")
				waitClientClose(ctx, c)
			},
			opts: toolutil.CollectOptions{Window: 50 * time.Millisecond},
			want: toolutil.StopWindow, wantCount: 1,
		},
		{
			name: "max messages",
			serve: func(ctx context.Context, c *websocket.Conn) {
				send(ctx, c, websocket.MessageText, "1", "2", "3", "4", "5")
				waitClientClose(ctx, c)
			},
			opts: toolutil.CollectOptions{Window: time.Minute, MaxMessages: 3},
			want: toolutil.StopMaxMessages, wantCount: 3,
		},
		{
			name: "max bytes",
			serve: func(ctx context.Context, c *websocket.Conn) {
				send(ctx, c, websocket.MessageText, "0123456789", "0123456789", "0123456789")
				waitClientClose(ctx, c)
			},
			opts: toolutil.CollectOptions{Window: time.Minute, MaxBytes: 15},
			want: toolutil.StopMaxBytes, wantCount: 2,
		},
		{
			name: "server close with default window",
			serve: func(ctx context.Context, c *websocket.Conn) {
				send(ctx, c, websocket.MessageText, "a", "b")
				_ = c.Close(websocket.StatusNormalClosure, "bye")
			},
			opts: toolutil.CollectOptions{},
			want: toolutil.StopClosed, wantCount: 2,
		},
		{
			name: "bare EOF after messages ends a log stream",
			serve: func(ctx context.Context, c *websocket.Conn) {
				send(ctx, c, websocket.MessageText, "a")
				_ = c.CloseNow()
			},
			opts: toolutil.CollectOptions{Window: time.Minute, EOFEndsStream: true},
			want: toolutil.StopClosed, wantCount: 1,
		},
		{
			name:    "abrupt end before any message",
			serve:   func(_ context.Context, c *websocket.Conn) { _ = c.CloseNow() },
			opts:    toolutil.CollectOptions{Window: time.Minute},
			wantErr: true,
		},
		{
			name:  "bare EOF before any message ends a log stream",
			serve: func(_ context.Context, c *websocket.Conn) { _ = c.CloseNow() },
			opts:  toolutil.CollectOptions{Window: time.Minute, EOFEndsStream: true},
			want:  toolutil.StopEOF, wantCount: 0,
		},
		{
			name: "another read failure before any message is an error, even for a log stream",
			serve: func(ctx context.Context, c *websocket.Conn) {
				send(ctx, c, websocket.MessageText, strings.Repeat("x", 1<<20))
				waitClientClose(ctx, c)
			},
			opts:    toolutil.CollectOptions{Window: time.Minute, EOFEndsStream: true},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn := wsDial(t, tt.serve)
			msgs, reason, err := toolutil.CollectWS(context.Background(), conn, tt.opts)
			if tt.wantErr {
				if err == nil || msgs != nil {
					t.Fatalf("msgs=%v reason=%q err=%v, want error", msgs, reason, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("CollectWS: %v", err)
			}
			if reason != tt.want || len(msgs) != tt.wantCount {
				t.Fatalf("reason=%q count=%d, want %q/%d", reason, len(msgs), tt.want, tt.wantCount)
			}
		})
	}
}

// TestCollectWS_AbnormalEnd: only a normal close, or one without a status,
// ends a collection without an error, a log stream's (EOFEndsStream) too.
// What arrived comes back with the error. A bare end of the connection is
// an error but for a log stream.
func TestCollectWS_AbnormalEnd(t *testing.T) {
	closeWith := func(code websocket.StatusCode, reason string) func(context.Context, *websocket.Conn) {
		return func(ctx context.Context, c *websocket.Conn) {
			send(ctx, c, websocket.MessageText, "a")
			_ = c.Close(code, reason)
		}
	}
	tests := []struct {
		name  string
		serve func(ctx context.Context, c *websocket.Conn)
		want  string
		code  websocket.StatusCode
	}{
		{"normal close", closeWith(websocket.StatusNormalClosure, "done"), "", 0},
		{"no status", closeWith(websocket.StatusNoStatusRcvd, ""), "", 0},
		{"abnormal, with a reason", closeWith(websocket.StatusInternalError, "ping failed"), "stream closed with status 1011: ping failed", websocket.StatusInternalError},
		{"abnormal, no reason", closeWith(websocket.StatusBadGateway, ""), "stream closed with status 1014", websocket.StatusBadGateway},
		{"no close frame", func(ctx context.Context, c *websocket.Conn) {
			send(ctx, c, websocket.MessageText, "a")
			_ = c.CloseNow()
		}, "read stream: ", 0},
	}
	for _, tt := range tests {
		for _, eofEnds := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, EOFEndsStream %v", tt.name, eofEnds), func(t *testing.T) {
				msgs, reason, err := toolutil.CollectWS(context.Background(), wsDial(t, tt.serve), toolutil.CollectOptions{Window: time.Minute, EOFEndsStream: eofEnds})
				if len(msgs) != 1 {
					t.Errorf("messages = %v, want the one sent", msgs)
				}
				want := tt.want
				if eofEnds && tt.code == 0 {
					want = ""
				}
				checkStreamEnd(t, reason, err, want, tt.code)
			})
		}
	}
}

// checkStreamEnd fails t unless err starts with want and carries the close
// status code (0 for none), or the stream closed without an error when want
// is empty.
func checkStreamEnd(t *testing.T, reason toolutil.StopReason, err error, want string, code websocket.StatusCode) {
	t.Helper()
	if want == "" {
		if err != nil || reason != toolutil.StopClosed {
			t.Fatalf("reason = %q, err = %v", reason, err)
		}
		return
	}
	if err == nil || !strings.HasPrefix(err.Error(), want) || strings.HasSuffix(err.Error(), ": ") {
		t.Fatalf("err = %v, want %q", err, want)
	}
	closed, ok := errors.AsType[*toolutil.StreamCloseError](err)
	if ok != (code != 0) || ok && closed.Code != code {
		t.Fatalf("close error = %+v, want status %d", closed, code)
	}
}

func TestCollectWS_BinaryFlagAndData(t *testing.T) {
	conn := wsDial(t, func(ctx context.Context, c *websocket.Conn) {
		send(ctx, c, websocket.MessageBinary, "\x00\x01")
		send(ctx, c, websocket.MessageText, "txt")
		_ = c.Close(websocket.StatusNormalClosure, "")
	})
	msgs, _, err := toolutil.CollectWS(context.Background(), conn, toolutil.CollectOptions{Window: time.Minute})
	if err != nil || len(msgs) != 2 {
		t.Fatalf("msgs=%v err=%v", msgs, err)
	}
	if !msgs[0].Binary || string(msgs[0].Data) != "\x00\x01" || msgs[1].Binary || string(msgs[1].Data) != "txt" {
		t.Fatalf("msgs = %+v", msgs)
	}
}

func TestCollectWS_CallerCancelled_ReturnsContextError(t *testing.T) {
	conn := wsDial(t, waitClientClose)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, reason, err := toolutil.CollectWS(ctx, conn, toolutil.CollectOptions{Window: time.Minute})
	if !errors.Is(err, context.Canceled) || reason != "" {
		t.Fatalf("reason=%q err=%v, want context.Canceled", reason, err)
	}
}

func TestStreamWindow_DefaultsAndCap(t *testing.T) {
	tests := []struct {
		in   int
		want time.Duration
	}{
		{-1, 5 * time.Second},
		{0, 5 * time.Second},
		{30, 30 * time.Second},
		{120, 120 * time.Second},
		{121, 120 * time.Second},
	}
	for _, tt := range tests {
		if got := toolutil.StreamWindow(tt.in); got != tt.want {
			t.Errorf("StreamWindow(%d) = %v, want %v", tt.in, got, tt.want)
		}
	}
}
