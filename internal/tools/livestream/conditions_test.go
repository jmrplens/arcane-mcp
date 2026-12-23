// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package livestream_test

// Cases for conditions gobco reported as evaluated only one way, and for
// mutants gremlins reported as surviving (make coverage-conditions /
// coverage-mutants PKG=./internal/tools/livestream).

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/livestream"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func TestExecHandler_MarkersBeforeTheirNewline_WaitForIt(t *testing.T) {
	deps, _ := terminal(t, func(ctx context.Context, c *websocket.Conn, n string) {
		// Each marker arrives whole, its line end in a later frame.
		send(ctx, c, begin(n), "\r\n")
		if _, _, err := c.Read(ctx); err != nil {
			return
		}
		send(ctx, c, "out\r\n", end(n)+":0", "\r\n")
		waitClose(ctx, c)
	})
	res, err := livestream.ExecHandler("/t/{env}/{res}")(context.Background(), deps, nil, map[string]any{"containerId": "c", "command": "echo out"})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	if res.Data["output"] != "out" || res.Data["exitCode"] != 0 || res.Data["completed"] != true {
		t.Fatalf("data = %v", res.Data)
	}
}

func TestExecHandler_CallerDeadlineBeforeTimeout_ReturnsContextError(t *testing.T) {
	deps, _ := terminal(t, func(ctx context.Context, c *websocket.Conn, n string) {
		send(ctx, c, begin(n)+"\n")
		waitClose(ctx, c)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := livestream.ExecHandler("/t/{env}/{res}")(ctx, deps, nil, map[string]any{"containerId": "c", "command": "sleep 100", "seconds": 60})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the caller's deadline", err)
	}
}

func TestExecHandler_OutputExactlyAtCap_Continues(t *testing.T) {
	deps, _ := terminal(t, func(ctx context.Context, c *websocket.Conn, n string) {
		send(ctx, c, begin(n)+"\n")
		if _, _, err := c.Read(ctx); err != nil {
			return
		}
		send(ctx, c, end(n)+":0\n")
		waitClose(ctx, c)
	})
	// The begin line fills the cap exactly: that is not over it, so the
	// command is still sent; the end line then goes over and stops reading
	// with everything needed already received.
	deps.MaxDownloadBytes = int64(len(begin("000000000000") + "\n"))
	res, err := livestream.ExecHandler("/t/{env}/{res}")(context.Background(), deps, nil, map[string]any{"containerId": "c", "command": "true"})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	if res.Data["completed"] != true {
		t.Fatalf("data = %v", res.Data)
	}
}

func TestLogsHandler_ServiceAndTimestampPrefixes(t *testing.T) {
	lines := []string{
		`{"message":"a","service":"","timestamp":"T1"}`,
		`{"message":"b","service":"web","timestamp":"T2"}`,
		`{"message":"c","service":5}`,
	}
	tests := []struct {
		name       string
		timestamps bool
		want       string
	}{
		{"without timestamps", false, "a\n[web] b\nc\n"},
		{"with timestamps", true, "T1 a\n[web] T2 b\nc\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps, _ := wsServer(t, func(ctx context.Context, c *websocket.Conn) {
				send(ctx, c, lines...)
				_ = c.Close(websocket.StatusNormalClosure, "")
			})
			res, err := livestream.LogsHandler("containerId", "/l/{env}/{res}")(context.Background(), deps, nil, map[string]any{"containerId": "c", "timestamps": tt.timestamps})
			if err != nil {
				t.Fatalf("handler: %v", err)
			}
			if _, body, _ := strings.Cut(res.Text, "```\n"); body != tt.want+"```\n" {
				t.Fatalf("text = %q, want body %q", res.Text, tt.want)
			}
		})
	}
}

func TestSSEHandler_UnknownFieldsIgnored(t *testing.T) {
	deps, _ := sseServer(t, "id: 7\nretry: 1000\nevent: version\ndata: \"v2\"\n\n", false)
	res, err := livestream.SSEHandler("/stream")(context.Background(), deps, nil, map[string]any{})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	events := jsontree.Arr(t, res.Data, "events")
	if len(events) != 1 {
		t.Fatalf("events = %v", events)
	}
	if ev := jsontree.Obj(t, events[0]); ev["event"] != "version" || ev["data"] != "v2" || len(ev) != 2 {
		t.Fatalf("event = %v", ev)
	}
}

func TestSSEHandler_CallerDeadlineBeforeWindow_ReturnsContextError(t *testing.T) {
	deps, _ := sseServer(t, sseBody, true)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := livestream.SSEHandler("/stream")(ctx, deps, nil, map[string]any{"seconds": 60})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the caller's deadline", err)
	}
}

func TestSSEHandler_Limits_Boundary(t *testing.T) {
	body := "data: 12\n\ndata: 34\n\ndata: 56\n\n"
	tests := []struct {
		name      string
		maxBytes  int64
		args      map[string]any
		wantCount int
		wantStop  toolutil.StopReason
	}{
		{"events exactly at the limit", 0, map[string]any{"maxEvents": 2}, 2, toolutil.StopMaxMessages},
		{"bytes exactly at the limit", 4, map[string]any{}, 2, toolutil.StopMaxBytes},
		{"under both limits", 0, map[string]any{}, 3, toolutil.StopClosed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps, _ := sseServer(t, body, false)
			deps.MaxDownloadBytes = tt.maxBytes
			res, err := livestream.SSEHandler("/stream")(context.Background(), deps, nil, tt.args)
			if err != nil {
				t.Fatalf("handler: %v", err)
			}
			if res.Data["count"] != tt.wantCount || res.Data["stopped"] != string(tt.wantStop) {
				t.Fatalf("data = %v", res.Data)
			}
		})
	}
}

func TestParseExec_StatusOnTheNextLine_Incomplete(t *testing.T) {
	b, e := begin("n"), end("n")
	out, code, complete := livestream.ParseExec(b+"\nout\n"+e+":\n7\n", b, e)
	if out != "out" || code != 0 || complete {
		t.Fatalf("ParseExec = %q, %d, %v; want an incomplete run (no status after the marker)", out, code, complete)
	}
}

func TestLogsHandler_DefaultLineLimit_1000(t *testing.T) {
	deps, _ := wsServer(t, func(ctx context.Context, c *websocket.Conn) {
		for range 1001 {
			if c.Write(ctx, websocket.MessageText, []byte("l")) != nil {
				return
			}
		}
		waitClose(ctx, c)
	})
	res, err := livestream.LogsHandler("containerId", "/l/{env}/{res}")(context.Background(), deps, nil, map[string]any{"containerId": "c", "seconds": 60})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	if res.Data["count"] != 1000 || res.Data["stopped"] != string(toolutil.StopMaxMessages) {
		t.Fatalf("count=%v stopped=%v, want the default 1000-line limit", res.Data["count"], res.Data["stopped"])
	}
}

func TestSamplesSpec_NoSample_NamesDefaultWindow(t *testing.T) {
	deps, _ := wsServer(t, func(_ context.Context, c *websocket.Conn) {
		_ = c.Close(websocket.StatusNormalClosure, "")
	})
	spec := livestream.SamplesSpec{PathTemplate: "/diagnostics/stream", Global: true}
	_, err := spec.Handler()(context.Background(), deps, nil, map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "no sample received within 10s (stream closed by Arcane)") {
		t.Fatalf("err = %v", err)
	}
}
