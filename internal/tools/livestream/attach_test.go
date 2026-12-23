// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package livestream_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/livestream"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// attached is what a fake Arcane saw of one container.attach call.
type attached struct {
	mu       sync.Mutex
	paths    []string
	received []websocket.MessageType
	input    string
}

func (a *attached) request(r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.paths = append(a.paths, r.Method+" "+r.URL.Path)
}

// readInput reads one message of the session and records it.
func (a *attached) readInput(ctx context.Context, c *websocket.Conn) bool {
	typ, data, err := c.Read(ctx)
	if err != nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.received = append(a.received, typ)
	a.input += string(data)
	return true
}

func (a *attached) get() (paths []string, received []websocket.MessageType, input string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.paths, a.received, a.input
}

// attachServer fakes Arcane's container read, answered with inspect (status
// and body), and its attach WebSocket, run by serve.
func attachServer(t *testing.T, status int, inspect string, serve func(ctx context.Context, c *websocket.Conn, a *attached)) (*toolutil.Deps, *attached) {
	t.Helper()
	a := &attached{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.request(r)
		if !strings.HasSuffix(r.URL.Path, "/attach") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(inspect))
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("Accept: %v", err)
			return
		}
		defer func() { _ = c.CloseNow() }()
		serve(r.Context(), c, a)
	}))
	t.Cleanup(srv.Close)
	return depsFor(t, srv.URL), a
}

// output sends container output as Arcane does, in binary messages.
func output(ctx context.Context, c *websocket.Conn, chunks ...string) {
	for _, m := range chunks {
		if c.Write(ctx, websocket.MessageBinary, []byte(m)) != nil {
			return
		}
	}
}

const (
	openStdin   = `{"success":true,"data":{"config":{"openStdin":true}}}`
	closedStdin = `{"success":true,"data":{"config":{"openStdin":false}}}`
)

func attachHandler() toolutil.Handler {
	return livestream.AttachHandler("/agents/{env}/ws/containers/{res}/attach", "/agents/{env}/containers/{res}")
}

func TestAttachHandler_SendsInputOnce(t *testing.T) {
	deps, a := attachServer(t, http.StatusOK, openStdin, func(ctx context.Context, c *websocket.Conn, a *attached) {
		if !a.readInput(ctx, c) {
			return
		}
		// A multi-byte character split between two messages, colors and CRLF.
		output(ctx, c, "\x1b[32m> list\x1b[0m\r\n", "jugadores: Jos\xc3", "\xa9\r\n")
		_ = c.Close(websocket.StatusNormalClosure, "detached")
	})
	// A line that reads as a resize message must reach the process.
	const line = `{"type":"resize","cols":1,"rows":1}` + "\n"
	res, err := attachHandler()(context.Background(), deps, nil, map[string]any{"environmentId": "e1", "containerId": "mc", "input": line})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	if res.Data["output"] != "> list\njugadores: José\n" || res.Data["inputSent"] != true || res.Data["stopped"] != string(toolutil.StopClosed) {
		t.Fatalf("data = %v", res.Data)
	}
	fits(t, livestream.AttachOutputSchema(), res.Data)
	if want := "Sent the input and watched the container (stream closed by Arcane).\n\n```\n> list\njugadores: José\n```\n"; res.Text != want {
		t.Fatalf("text = %q, want %q", res.Text, want)
	}
	paths, received, input := a.get()
	if len(paths) != 2 || paths[0] != "GET /api/agents/e1/containers/mc" || paths[1] != "GET /api/agents/e1/ws/containers/mc/attach" {
		t.Fatalf("requests = %v", paths)
	}
	if input != line || len(received) != 1 || received[0] != websocket.MessageBinary {
		t.Fatalf("input = %q as %v, want it once as a binary message", input, received)
	}
}

func TestAttachHandler_NoInput_OnlyWatches(t *testing.T) {
	deps, a := attachServer(t, http.StatusOK, closedStdin, func(ctx context.Context, c *websocket.Conn, a *attached) {
		a.readInput(ctx, c) // the handler's close, no message
	})
	res, err := attachHandler()(context.Background(), deps, nil, map[string]any{"containerId": "web", "seconds": 1})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	if res.Data["output"] != "" || res.Data["inputSent"] != false || res.Data["stopped"] != string(toolutil.StopWindow) {
		t.Fatalf("data = %v", res.Data)
	}
	fits(t, livestream.AttachOutputSchema(), res.Data)
	if want := "Watched the container: it printed nothing meanwhile (collection window elapsed).\n"; res.Text != want {
		t.Fatalf("text = %q, want %q", res.Text, want)
	}
	paths, received, _ := a.get()
	if len(paths) != 1 || !strings.HasSuffix(paths[0], "/agents/0/ws/containers/web/attach") || len(received) != 0 {
		t.Fatalf("requests = %v, messages = %v, want the session alone with nothing sent", paths, received)
	}
}

func TestAttachHandler_ByteLimit_Stops(t *testing.T) {
	deps, _ := attachServer(t, http.StatusOK, openStdin, func(ctx context.Context, c *websocket.Conn, _ *attached) {
		output(ctx, c, strings.Repeat("x", 16), strings.Repeat("y", 16))
		waitClose(ctx, c)
	})
	deps.MaxDownloadBytes = 16
	res, err := attachHandler()(context.Background(), deps, nil, map[string]any{"containerId": "c"})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	if res.Data["output"] != strings.Repeat("x", 16) || res.Data["stopped"] != string(toolutil.StopMaxBytes) {
		t.Fatalf("data = %v", res.Data)
	}
}

func TestAttachHandler_Refusals(t *testing.T) {
	// Arcane's own answer to a container that is not running: a text
	// message with the reason, then an internal error close.
	stopped := func(ctx context.Context, c *websocket.Conn, _ *attached) {
		send(ctx, c, "container must be running to attach\r\n")
		_ = c.Close(websocket.StatusInternalError, "container must be running to attach")
	}
	noSession := func(_ context.Context, _ *websocket.Conn, _ *attached) {
		t.Error("the session was opened")
	}
	notRunning, _ := attachServer(t, http.StatusOK, openStdin, stopped)
	closed, _ := attachServer(t, http.StatusOK, closedStdin, noSession)
	// An agent older than v3.4.0 does not report the field.
	silent, _ := attachServer(t, http.StatusOK, `{"success":true,"data":{"config":{"image":"mc"}}}`, noSession)
	unreadable, _ := attachServer(t, http.StatusForbidden, `{"title":"Forbidden","status":403,"detail":"insufficient permissions"}`, noSession)
	dropped, _ := attachServer(t, http.StatusOK, openStdin, func(_ context.Context, c *websocket.Conn, _ *attached) {
		_ = c.CloseNow()
	})
	noEnv := depsFor(t, "http://127.0.0.1:1")
	noEnv.EnvironmentID = ""
	tests := []struct {
		name string
		deps *toolutil.Deps
		args map[string]any
		want string
	}{
		{"bad args", closed, map[string]any{"input": 5}, "decode params"},
		{"input over the cap", closed, map[string]any{"containerId": "c", "input": strings.Repeat("a", 64<<10+1)}, "input is 65537 bytes, more than the 65536 one call sends"},
		{"input at the cap, refused only for the stdin", closed, map[string]any{"containerId": "c", "input": strings.Repeat("a", 64<<10)}, "no open stdin"},
		{"no environment", noEnv, map[string]any{"containerId": "c"}, "environmentId is required"},
		{"no open stdin", closed, map[string]any{"containerId": "c", "input": "list\n"}, "no open stdin, so its main process cannot receive input and nothing was sent"},
		{"open stdin not reported", silent, map[string]any{"containerId": "c", "input": "list\n"}, "does not say whether the container has an open stdin, so nothing was sent: container.attach needs Arcane v3.4.0 or later on that environment"},
		{"container not readable", unreadable, map[string]any{"containerId": "c", "input": "list\n"}, "needs containers:read"},
		{"unauthorized", unauthorized(t), map[string]any{"containerId": "c"}, "401"},
		{"not running", notRunning, map[string]any{"containerId": "c"}, "could not attach to the container: container must be running to attach"},
		{"not running, with input", notRunning, map[string]any{"containerId": "c", "input": "list\n"}, "container must be running to attach"},
		{"connection dropped", dropped, map[string]any{"containerId": "c"}, "read stream"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := attachHandler()(context.Background(), tt.deps, nil, tt.args)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("res = %v, err = %v, want an error containing %q", res, err, tt.want)
			}
		})
	}
}

// TestAttachHandler_AbnormalEnd: only a session that ended normally, or ran
// to a bound of the call, is a success. The others say what Arcane's close
// status means, whether the input may have arrived and what was printed.
func TestAttachHandler_AbnormalEnd(t *testing.T) {
	const (
		mayHave = "The input may have reached the process: check container.logs before repeating the call"
		line    = "stop\n"
	)
	long := strings.Repeat("x", 100) + strings.Repeat("y", 2000)
	closeWith := func(code websocket.StatusCode, reason string, chunks ...string) func(context.Context, *websocket.Conn, *attached) {
		return func(ctx context.Context, c *websocket.Conn, _ *attached) {
			output(ctx, c, chunks...)
			_ = c.Close(code, reason)
		}
	}
	afterInput := func(end func(c *websocket.Conn)) func(context.Context, *websocket.Conn, *attached) {
		return func(ctx context.Context, c *websocket.Conn, a *attached) {
			if a.readInput(ctx, c) {
				output(ctx, c, "\x1b[31mbye\x1b[0m\r\n")
				end(c)
			}
		}
	}
	tests := []struct {
		name  string
		serve func(context.Context, *websocket.Conn, *attached)
		input string
		want  []string
		not   []string
	}{
		{
			"agent not reached", closeWith(websocket.StatusBadGateway, ""), "",
			[]string{"nothing was sent to the container", "could not be reached, refused the session, or runs an Arcane older than v3.4.0", "status 1014"},
			[]string{"may have reached", "did not end normally"},
		},
		{
			"agent not reached, with input", closeWith(websocket.StatusBadGateway, ""), line,
			[]string{"nothing was sent to the container", "older than v3.4.0"},
			[]string{"may have reached"},
		},
		{
			"broken after output", closeWith(websocket.StatusInternalError, "websocket ping failed", "one\r\n", "two"), "",
			[]string{"did not end normally", "status 1011: websocket ping failed", ". Printed before that:\none\ntwo"},
			[]string{"may have reached"},
		},
		{
			"broken after long output", closeWith(websocket.StatusInternalError, "e", long), "",
			[]string{"Printed before that:\n..." + strings.Repeat("y", 2000)},
			[]string{"xy"},
		},
		{
			"output at the bound is whole", closeWith(websocket.StatusInternalError, "e", strings.Repeat("z", 2000)), "",
			[]string{"Printed before that:\nz"},
			[]string{"..."},
		},
		{
			"broken after input",
			afterInput(func(c *websocket.Conn) {
				_ = c.Close(websocket.StatusInternalError, "terminal input write: broken pipe")
			}),
			line,
			[]string{"status 1011: terminal input write: broken pipe", mayHave, "Printed before that:\nbye"},
			[]string{"\x1b", "Sending the input failed"},
		},
		{
			"server shutting down", closeWith(websocket.StatusGoingAway, "server shutting down"), "",
			[]string{"status 1001: server shutting down"},
			[]string{"Printed before that"},
		},
		{
			"dropped after input", afterInput(func(c *websocket.Conn) { _ = c.CloseNow() }), line,
			[]string{"did not end normally: read stream", mayHave, "Printed before that:\nbye"},
			[]string{"status"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps, _ := attachServer(t, http.StatusOK, openStdin, tt.serve)
			args := map[string]any{"containerId": "c"}
			if tt.input != "" {
				args["input"] = tt.input
			}
			res, err := attachHandler()(context.Background(), deps, nil, args)
			if err == nil {
				t.Fatalf("res = %v, want an error", res)
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error lacks %q: %v", w, err)
				}
			}
			for _, n := range tt.not {
				if strings.Contains(err.Error(), n) {
					t.Errorf("error says %q: %v", n, err)
				}
			}
		})
	}
}

func TestAttachWindow_DefaultAndCap(t *testing.T) {
	for seconds, want := range map[int]time.Duration{
		-1: 10 * time.Second, 0: 10 * time.Second, 1: time.Second, 120: 2 * time.Minute, 121: 2 * time.Minute,
	} {
		if got := livestream.AttachWindow(seconds); got != want {
			t.Errorf("AttachWindow(%d) = %v, want %v", seconds, got, want)
		}
	}
}

// TestAttachFailure_InputNotSent: when the input could not be written either,
// the error says so and does not claim that it may have arrived.
func TestAttachFailure_InputNotSent(t *testing.T) {
	ended := errors.New("read stream: EOF")
	got := livestream.AttachFailure(ended, errors.New("broken pipe"), true, "one\r\n")
	want := "the session with the container did not end normally: read stream: EOF. Sending the input failed too: broken pipe. Printed before that:\none"
	if got.Error() != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if !errors.Is(got, ended) {
		t.Errorf("%v does not wrap the cause", got)
	}
}

// TestAttachHandler_CloseWithoutStatus: a close frame with no status is a
// normal end.
func TestAttachHandler_CloseWithoutStatus(t *testing.T) {
	deps, _ := attachServer(t, http.StatusOK, openStdin, func(ctx context.Context, c *websocket.Conn, _ *attached) {
		output(ctx, c, "ok")
		_ = c.Close(websocket.StatusNoStatusRcvd, "")
	})
	res, err := attachHandler()(context.Background(), deps, nil, map[string]any{"containerId": "c"})
	if err != nil || res.Data["output"] != "ok" || res.Data["stopped"] != string(toolutil.StopClosed) {
		t.Fatalf("res = %v, err = %v", res, err)
	}
}

func TestAttachHandler_CallerCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	deps, _ := attachServer(t, http.StatusOK, openStdin, func(sctx context.Context, c *websocket.Conn, _ *attached) {
		cancel() // the MCP client gave up while the call watches
		waitClose(sctx, c)
	})
	_, err := attachHandler()(ctx, deps, nil, map[string]any{"containerId": "c"})
	if err == nil || !strings.Contains(err.Error(), "context canceled") {
		t.Fatalf("err = %v", err)
	}
}

func TestAttachSchema_BoundsInput(t *testing.T) {
	s := livestream.AttachSchema()
	if got := jsontree.Obj(t, s, "properties", "input")["maxLength"]; got != 64<<10 {
		t.Errorf("input maxLength = %v", got)
	}
	if req := toolutil.RequiredParams(s); len(req) != 1 || req[0] != "containerId" {
		t.Errorf("required = %v, want containerId alone", req)
	}
}
