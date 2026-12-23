// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package livestream_test

import (
	"context"
	"strings"
	"testing"

	"github.com/coder/websocket"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/livestream"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// endCase is a stream that ends as serve says, and what its error must and
// must not contain. No wants means the call succeeds.
type endCase struct {
	name  string
	serve func(ctx context.Context, c *websocket.Conn)
	wants []string
	not   string
}

// closing sends msgs, then closes with code and reason.
func closing(code websocket.StatusCode, reason string, msgs ...string) func(context.Context, *websocket.Conn) {
	return func(ctx context.Context, c *websocket.Conn) {
		send(ctx, c, msgs...)
		_ = c.Close(code, reason)
	}
}

func checkEnds(t *testing.T, h toolutil.Handler, args map[string]any, tests []endCase) {
	t.Helper()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps, _ := wsServer(t, tt.serve)
			res, err := h(context.Background(), deps, nil, args)
			if len(tt.wants) == 0 {
				if err != nil {
					t.Fatalf("err = %v, want none", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("res = %+v, want an error", res)
			}
			for _, want := range tt.wants {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("err = %v, want containing %q", err, want)
				}
			}
			if tt.not != "" && strings.Contains(err.Error(), tt.not) {
				t.Errorf("err = %v, want it without %q", err, tt.not)
			}
		})
	}
}

// TestLogsHandler_Ends: only a normal end and a bare EOF are the end of a
// log. Any other close, and the error Arcane sends as a line, is an error.
func TestLogsHandler_Ends(t *testing.T) {
	h := livestream.LogsHandler("containerId", "/x/{env}/{res}")
	checkEnds(t, h, map[string]any{"containerId": "c"}, []endCase{
		{name: "normal", serve: closing(websocket.StatusNormalClosure, "", `{"level":"stdout","message":"a"}`)},
		{name: "bare EOF after a line", serve: func(ctx context.Context, c *websocket.Conn) {
			send(ctx, c, `{"level":"stdout","message":"a"}`)
			_ = c.CloseNow()
		}},
		{
			name:  "refused by the agent",
			serve: closing(websocket.StatusBadGateway, ""),
			wants: []string{"could not open the stream on this environment", livestream.AgentRefused, "environment.test"},
		},
		{
			name:  "session ended",
			serve: closing(websocket.StatusPolicyViolation, "session ended", `{"level":"stdout","message":"a line"}`),
			wants: []string{"the stream did not end normally", "session ended", "Received before that:\na line"},
			not:   "agent",
		},
		{
			name:  "unknown container",
			serve: closing(websocket.StatusNormalClosure, "", `{"level":"error","service":"arcane","message":"Failed to stream container logs: no such container"}`),
			wants: []string{"arcane answered with an error: Failed to stream container logs: no such container"},
			not:   "Lines received",
		},
		{
			name: "error after lines",
			serve: closing(websocket.StatusNormalClosure, "", `{"level":"stdout","message":"first"}`,
				`{"level":"error","service":"arcane","message":"Failed to stream container logs: cut"}`),
			wants: []string{"Failed to stream container logs: cut", "Lines received before it:\nfirst"},
		},
		{
			name:  "a container's own line about an error",
			serve: closing(websocket.StatusNormalClosure, "", `{"level":"stderr","service":"arcane","message":"error"}`),
		},
		{
			name:  "an error line of a compose service",
			serve: closing(websocket.StatusNormalClosure, "", `{"level":"error","service":"web","message":"Failed to connect"}`),
		},
	})
}

// TestLogsHandler_WindowWithoutLines says that nothing had come yet, and
// not when the call follows the log, where silence is an answer.
func TestLogsHandler_WindowWithoutLines(t *testing.T) {
	deps, _ := wsServer(t, waitClose)
	h := livestream.LogsHandler("containerId", "/x/{env}/{res}")
	for _, follow := range []bool{false, true} {
		res, err := h(context.Background(), deps, nil, map[string]any{"containerId": "c", "seconds": 1, "follow": follow})
		if err != nil {
			t.Fatalf("follow %v: %v", follow, err)
		}
		if got := strings.Contains(res.Text, "call again with more seconds"); got == follow {
			t.Errorf("follow %v: text = %q", follow, res.Text)
		}
	}
}

// TestLogsHandler_WindowAfterLines_NoWindowNote: a tail read whose window
// ends after some lines has its answer, so it gets no advice to call with
// more seconds either.
func TestLogsHandler_WindowAfterLines_NoWindowNote(t *testing.T) {
	deps, _ := wsServer(t, func(ctx context.Context, c *websocket.Conn) {
		send(ctx, c, `{"level":"stdout","message":"a"}`)
		waitClose(ctx, c)
	})
	h := livestream.LogsHandler("containerId", "/x/{env}/{res}")
	res, err := h(context.Background(), deps, nil, map[string]any{"containerId": "c", "seconds": 1})
	if err != nil {
		t.Fatal(err)
	}
	if res.Data["count"] != 1 || res.Data["stopped"] != string(toolutil.StopWindow) {
		t.Fatalf("data = %+v, want one line and stopped %q", res.Data, toolutil.StopWindow)
	}
	if strings.Contains(res.Text, "call again with more seconds") {
		t.Errorf("text = %q, want no note about the window", res.Text)
	}
}

// TestLogsHandler_EmptyLogClosed_NoWindowNote: a log Arcane closes normally
// before any line is a finished, empty log, not one the window cut short, so
// it gets no advice to call with more seconds.
func TestLogsHandler_EmptyLogClosed_NoWindowNote(t *testing.T) {
	deps, _ := wsServer(t, closing(websocket.StatusNormalClosure, ""))
	h := livestream.LogsHandler("containerId", "/x/{env}/{res}")
	res, err := h(context.Background(), deps, nil, map[string]any{"containerId": "c", "seconds": 5})
	if err != nil {
		t.Fatal(err)
	}
	if res.Data["count"] != 0 || res.Data["stopped"] != string(toolutil.StopClosed) {
		t.Fatalf("data = %+v, want no line and stopped %q", res.Data, toolutil.StopClosed)
	}
	if strings.Contains(res.Text, "call again with more seconds") {
		t.Errorf("text = %q, want no note about the window", res.Text)
	}
}

// TestLogsHandler_FollowCutShort: a follow that ends after some lines, but
// before its window, says that a dropped connection looks the same. A read
// of the tail does not, since every one ends that way, nor does a follow
// stopped by its own bound.
func TestLogsHandler_FollowCutShort(t *testing.T) {
	h := livestream.LogsHandler("containerId", "/x/{env}/{res}")
	for _, tt := range []struct {
		name string
		args map[string]any
		want bool
	}{
		{"follow", map[string]any{"follow": true}, true},
		{"tail", map[string]any{}, false},
		{"follow to maxLines", map[string]any{"follow": true, "maxLines": 1}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			deps, _ := wsServer(t, func(ctx context.Context, c *websocket.Conn) {
				send(ctx, c, `{"level":"stdout","message":"a"}`)
				_ = c.CloseNow()
			})
			tt.args["containerId"] = "c"
			res, err := h(context.Background(), deps, nil, tt.args)
			if err != nil || res.Data["count"] != 1 {
				t.Fatalf("res = %+v, err = %v", res, err)
			}
			if got := strings.Contains(res.Text, "while the call was still listening"); got != tt.want {
				t.Errorf("text = %q, want the warning: %v", res.Text, tt.want)
			}
		})
	}
}

// TestSamplesSpec_Ends: a refusal names the stream's own reason for one, a
// global stream no agent, and Arcane's error sent as a sample is an error
// unless a real sample came too.
func TestSamplesSpec_Ends(t *testing.T) {
	env := livestream.SamplesSpec{PathTemplate: "/agents/{env}/ws/system/stats", Refusal: "is busy"}
	checkEnds(t, env.Handler(), map[string]any{"samples": 3}, []endCase{
		{name: "bare EOF after a sample", serve: func(ctx context.Context, c *websocket.Conn) {
			send(ctx, c, `{"cpu":1}`)
			_ = c.CloseNow()
		}},
		{
			name:  "refused by the agent",
			serve: closing(websocket.StatusBadGateway, ""),
			wants: []string{"could not be reached (environment.test checks it) or is busy"},
		},
		{
			name:  "shutdown after a sample",
			serve: closing(websocket.StatusGoingAway, "server shutting down", `{"cpu":1}`),
			wants: []string{"the stream did not end normally", "server shutting down"},
		},
		{
			name:  "error as a sample",
			serve: closing(websocket.StatusNormalClosure, "", `{"error":"Failed to stream container stats: no such container"}`),
			wants: []string{"arcane sent an error instead of a sample: Failed to stream container stats: no such container"},
		},
		{name: "error after a sample", serve: closing(websocket.StatusNormalClosure, "", `{"cpu":1}`, `{"error":"gone"}`)},
	})
	plain := livestream.SamplesSpec{PathTemplate: "/agents/{env}/ws/containers/{res}/stats", IDProperty: "containerId"}
	checkEnds(t, plain.Handler(), map[string]any{"containerId": "c"}, []endCase{{
		name:  "refusal without a reason of its own",
		serve: closing(websocket.StatusBadGateway, ""),
		wants: []string{"or " + livestream.AgentRefused + " ("},
	}})
	global := livestream.SamplesSpec{PathTemplate: "/diagnostics/stream", Global: true}
	checkEnds(t, global.Handler(), map[string]any{}, []endCase{{
		name:  "global stream",
		serve: closing(websocket.StatusBadGateway, ""),
		wants: []string{"the stream did not end normally"},
		not:   "agent",
	}})
}

// TestExecHandler_AbnormalEnd: the error says whether the command can have
// run, and repeats what the terminal printed, once.
func TestExecHandler_AbnormalEnd(t *testing.T) {
	const cause = "container must be running"
	h := livestream.ExecHandler("/t/{env}/{res}")
	args := map[string]any{"containerId": "c", "command": "ls"}
	checkEnds(t, h, args, []endCase{
		{
			name:  "refused by the agent",
			serve: closing(websocket.StatusBadGateway, ""),
			wants: []string{"could not open a terminal on this environment, so the command did not run", "environment.test"},
		},
		{
			name:  "never opened",
			serve: closing(websocket.StatusInternalError, cause, cause+"\r\n"),
			wants: []string{"before the command was sent, so it did not run", "Printed before that:\n" + cause},
			not:   cause + "\n" + cause,
		},
		{
			name:  "closed before the command with a reason of its own",
			serve: closing(websocket.StatusInternalError, "shell exited"),
			wants: []string{"before the command was sent, so it did not run", "status 1011: shell exited"},
			not:   "Printed before that",
		},
		{
			name:  "dropped before the command",
			serve: func(_ context.Context, c *websocket.Conn) { _ = c.CloseNow() },
			wants: []string{"before the command was sent, so it did not run", "read stream"},
		},
	})
	deps, _ := terminal(t, func(ctx context.Context, c *websocket.Conn, n string) {
		send(ctx, c, begin(n)+"\n")
		_, _, _ = c.Read(ctx)
		send(ctx, c, "half done\n")
		_ = c.Close(websocket.StatusInternalError, "connection lost")
	})
	_, err := h(context.Background(), deps, nil, args)
	if err == nil {
		t.Fatal("a terminal that broke while the command ran: no error")
	}
	for _, want := range []string{"connection lost", "The command may have run", "Printed before that:\nhalf done"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want containing %q", err, want)
		}
	}
}
