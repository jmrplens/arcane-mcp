// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package livestream_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/livestream"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// notes records the progress notifications of one call.
type notes struct {
	mu  sync.Mutex
	got []*mcp.ProgressNotificationParams
}

func (n *notes) NotifyProgress(_ context.Context, p *mcp.ProgressNotificationParams) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.got = append(n.got, p)
	return nil
}

func (n *notes) messages() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]string, 0, len(n.got))
	for _, p := range n.got {
		out = append(out, p.Message)
	}
	return out
}

// withNotes returns a context whose reporter sends every update.
func withNotes() (context.Context, *notes) {
	n := &notes{}
	return toolutil.WithProgress(context.Background(), toolutil.NewProgress(n, "tok", -1)), n
}

func TestHandlers_ReportProgress_WithAToken(t *testing.T) {
	logs, _ := wsServer(t, func(ctx context.Context, c *websocket.Conn) {
		send(ctx, c, `{"message":"one"}`, `{"message":"two"}`)
		_ = c.Close(websocket.StatusNormalClosure, "")
	})
	stats, _ := wsServer(t, func(ctx context.Context, c *websocket.Conn) {
		send(ctx, c, `{"cpu":1}`, `{"cpu":2}`)
		waitClose(ctx, c)
	})
	sse, _ := sseServer(t, sseBody, false)
	exec, _ := terminal(t, func(ctx context.Context, c *websocket.Conn, n string) {
		send(ctx, c, begin(n)+"\r\n")
		if _, _, err := c.Read(ctx); err != nil {
			return
		}
		send(ctx, c, "hi\r\n", "\r\n"+end(n)+":0\r\n")
		waitClose(ctx, c)
	})
	tests := []struct {
		name    string
		handler toolutil.Handler
		deps    *toolutil.Deps
		args    map[string]any
		want    []string
	}{
		{
			name:    "logs",
			handler: livestream.LogsHandler("containerId", "/agents/{env}/ws/containers/{res}/logs"),
			deps:    logs, args: map[string]any{"containerId": "c"},
			want: []string{"received 1 log line(s)", "received 2 log line(s)", "collected 2 log line(s): stream closed by Arcane"},
		},
		{
			name:    "stats",
			handler: livestream.SamplesSpec{PathTemplate: "/agents/{env}/ws/system/stats"}.Handler(),
			deps:    stats, args: map[string]any{"samples": 2},
			want: []string{"received 1 sample(s)", "received 2 sample(s)", "collected 2 sample(s): message limit reached"},
		},
		{
			name:    "event stream",
			handler: livestream.SSEHandler("/stream"),
			deps:    sse, args: map[string]any{},
			want: []string{"received 1 event(s)", "received 2 event(s)", "collected 2 event(s): stream closed by Arcane"},
		},
		{
			name:    "exec",
			handler: livestream.ExecHandler("/t/{env}/{res}"),
			deps:    exec, args: map[string]any{"containerId": "c", "command": "echo hi"},
			want: []string{"command running: ", "command running: ", "command finished ("},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, n := withNotes()
			withRes, err := tt.handler(ctx, tt.deps, nil, tt.args)
			if err != nil {
				t.Fatalf("handler: %v", err)
			}
			got := n.messages()
			if len(got) != len(tt.want) {
				t.Fatalf("messages = %q, want %q", got, tt.want)
			}
			for i, w := range tt.want {
				if !strings.HasPrefix(got[i], w) {
					t.Errorf("message %d = %q, want prefix %q", i, got[i], w)
				}
			}
			// Without a token: the same result, and nothing to report to.
			plainRes, err := tt.handler(context.Background(), tt.deps, nil, tt.args)
			if err != nil {
				t.Fatalf("handler without token: %v", err)
			}
			if withRes.Text != plainRes.Text || len(withRes.Data) != len(plainRes.Data) {
				t.Fatalf("results differ:\n%+v\n%+v", withRes, plainRes)
			}
		})
	}
}

func TestExecHandler_Timeout_FinalProgressSaysSo(t *testing.T) {
	deps, _ := terminal(t, func(ctx context.Context, c *websocket.Conn, n string) {
		send(ctx, c, begin(n)+"\n")
		if _, _, err := c.Read(ctx); err != nil {
			return
		}
		waitClose(ctx, c)
	})
	ctx, n := withNotes()
	if _, err := livestream.ExecHandler("/t/{env}/{res}")(ctx, deps, nil, map[string]any{"containerId": "c", "command": "sleep 9", "seconds": 1}); err != nil {
		t.Fatalf("handler: %v", err)
	}
	got := n.messages()
	if len(got) != 1 || !strings.HasPrefix(got[0], "command timed out") {
		t.Fatalf("messages = %q", got)
	}
}
