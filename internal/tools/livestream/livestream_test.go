// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package livestream_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/netfixture"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/livestream"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// seen is the last request a fake server received.
type seen struct {
	mu    sync.Mutex
	path  string
	query url.Values
}

func (s *seen) set(r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.path, s.query = r.URL.Path, r.URL.Query()
}

func (s *seen) get() (string, url.Values) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.path, s.query
}

// wsServer upgrades every request and runs serve; a 401 is returned when
// the API key is "bad".
func wsServer(t *testing.T, serve func(ctx context.Context, c *websocket.Conn)) (*toolutil.Deps, *seen) {
	t.Helper()
	s := &seen{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.set(r)
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("Accept: %v", err)
			return
		}
		defer func() { _ = c.CloseNow() }()
		serve(r.Context(), c)
	}))
	t.Cleanup(srv.Close)
	return depsFor(t, srv.URL), s
}

func depsFor(t *testing.T, base string) *toolutil.Deps {
	t.Helper()
	c, err := arcane.New(arcane.Options{BaseURL: base, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	return &toolutil.Deps{Client: c, EnvironmentID: "0"}
}

// unauthorized is an Arcane that rejects every request.
func unauthorized(t *testing.T) *toolutil.Deps {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)
	return depsFor(t, srv.URL)
}

func send(ctx context.Context, c *websocket.Conn, msgs ...string) {
	for _, m := range msgs {
		if c.Write(ctx, websocket.MessageText, []byte(m)) != nil {
			return
		}
	}
}

func waitClose(ctx context.Context, c *websocket.Conn) {
	for {
		if _, _, err := c.Read(ctx); err != nil {
			return
		}
	}
}

func TestLogsSchema_ResourceRequired(t *testing.T) {
	s := livestream.LogsSchema("projectId", "Project ID.")
	props := jsontree.Obj(t, s, "properties")
	if jsontree.Obj(t, props, "projectId")["description"] != "Project ID." || props["tail"] == nil {
		t.Fatalf("props = %v", props)
	}
	if req := jsontree.Arr(t, s, "required"); len(req) != 1 || req[0] != "projectId" || s["additionalProperties"] != false {
		t.Fatalf("schema = %v", s)
	}
}

func TestLogsHandler_CollectsAndRenders(t *testing.T) {
	deps, last := wsServer(t, func(ctx context.Context, c *websocket.Conn) {
		send(ctx, c,
			`{"message":"\u001b[31mhello\u001b[0m\r\n","service":"web","timestamp":"2024-01-01T00:00:00Z","seq":1}`,
			`plain text line`,
			`{"level":"info"}`,
		)
		_ = c.Close(websocket.StatusNormalClosure, "")
	})
	h := livestream.LogsHandler("containerId", "/agents/{env}/ws/containers/{res}/logs")
	res, err := h(context.Background(), deps, nil, map[string]any{"containerId": "web/1", "timestamps": true, "since": "10m", "tail": "all"})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	path, q := last.get()
	if path != "/api/agents/0/ws/containers/web/1/logs" {
		t.Errorf("path = %q", path)
	}
	if q.Get("follow") != "false" || q.Get("tail") != "all" || q.Get("since") != "10m" || q.Get("timestamps") != "true" || q.Get("format") != "json" {
		t.Errorf("query = %v", q)
	}
	lines := jsontree.Arr(t, res.Data, "lines")
	if res.Data["count"] != 3 || res.Data["stopped"] != string(toolutil.StopClosed) || len(lines) != 3 {
		t.Fatalf("data = %v", res.Data)
	}
	first := jsontree.Obj(t, lines[0])
	if first["message"] != "hello\r\n" || first["seq"] != nil {
		t.Errorf("first line = %v", first)
	}
	if jsontree.Obj(t, lines[2])["message"] != `{"level":"info"}` {
		t.Errorf("JSON without message kept raw: %v", lines[2])
	}
	fits(t, livestream.LogsOutputSchema(), res.Data)
	for _, want := range []string{"3 log line(s) (stream closed by Arcane).", "[web] 2024-01-01T00:00:00Z hello\n", "plain text line\n"} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("text lacks %q:\n%s", want, res.Text)
		}
	}
}

func TestLogsHandler_Defaults_AndLineLimit(t *testing.T) {
	deps, last := wsServer(t, func(ctx context.Context, c *websocket.Conn) {
		send(ctx, c, `{"message":"a"}`, `{"message":"b"}`)
		waitClose(ctx, c)
	})
	h := livestream.LogsHandler("containerId", "/x/{env}/{res}")
	res, err := h(context.Background(), deps, nil, map[string]any{"containerId": "c", "maxLines": 1, "follow": true})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	if res.Data["count"] != 1 || res.Data["stopped"] != string(toolutil.StopMaxMessages) {
		t.Fatalf("data = %v", res.Data)
	}
	if _, q := last.get(); q.Get("tail") != "100" || q.Get("follow") != "true" || q.Has("since") {
		t.Fatalf("query = %v", q)
	}
}

// Arcane ends a finished log stream without a close frame, so the logs of a
// container that printed nothing are a bare EOF: zero lines, not an error.
func TestLogsHandler_BareEOF_IsAnEmptyLog(t *testing.T) {
	abrupt, _ := wsServer(t, func(_ context.Context, c *websocket.Conn) { _ = c.CloseNow() })
	res, err := livestream.LogsHandler("containerId", "/x/{env}/{res}")(context.Background(), abrupt, nil, map[string]any{"containerId": "c"})
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	data := res.Data
	if data["count"] != 0 || data["stopped"] != string(toolutil.StopEOF) || !strings.Contains(res.Text, "dropped by a proxy") {
		t.Fatalf("data = %v, text = %q", data, res.Text)
	}
}

func TestLogsHandler_Failures(t *testing.T) {
	abrupt, _ := wsServer(t, func(_ context.Context, c *websocket.Conn) { _ = c.CloseNow() })
	noEnv := depsFor(t, "http://127.0.0.1:1")
	noEnv.EnvironmentID = ""
	tests := []struct {
		name string
		deps *toolutil.Deps
		args map[string]any
		want string
	}{
		{"bad args", abrupt, map[string]any{"seconds": "five"}, "decode params"},
		{"no environment", noEnv, map[string]any{"containerId": "c"}, "environmentId is required"},
		{"unauthorized", unauthorized(t), map[string]any{"containerId": "c"}, "401"},
	}
	h := livestream.LogsHandler("containerId", "/x/{env}/{res}")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := h(context.Background(), tt.deps, nil, tt.args)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestSamplesSpec_Schema(t *testing.T) {
	s := livestream.SamplesSpec{IDProperty: "containerId", IDDescription: "C.", Extra: map[string]any{"intervalSeconds": map[string]any{"type": "integer"}}}.Schema()
	props := jsontree.Obj(t, s, "properties")
	if props["environmentId"] == nil || props["containerId"] == nil || props["intervalSeconds"] == nil || props["samples"] == nil {
		t.Fatalf("props = %v", props)
	}
	if req := jsontree.Arr(t, s, "required"); len(req) != 1 || req[0] != "containerId" {
		t.Fatalf("required = %v", s["required"])
	}
	g := livestream.SamplesSpec{Global: true}.Schema()
	if _, ok := jsontree.Obj(t, g, "properties")["environmentId"]; ok || g["required"] != nil {
		t.Fatalf("global schema = %v", g)
	}
}

func TestSamplesSpec_Handler(t *testing.T) {
	deps, last := wsServer(t, func(ctx context.Context, c *websocket.Conn) {
		send(ctx, c, `{"cpu":1.5}`, `not json`, `{"cpu":2}`)
		waitClose(ctx, c)
	})
	spec := livestream.SamplesSpec{
		PathTemplate: "/agents/{env}/ws/containers/{res}/stats",
		IDProperty:   "containerId",
		Query:        func(map[string]any) url.Values { return url.Values{"interval": {"2"}} },
	}
	res, err := spec.Handler()(context.Background(), deps, nil, map[string]any{"containerId": "c1", "samples": 2})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	samples := jsontree.Arr(t, res.Data, "samples")
	if res.Data["count"] != 2 || samples[1] != "not json" || res.Data["stopped"] != string(toolutil.StopMaxMessages) {
		t.Fatalf("data = %v", res.Data)
	}
	fits(t, livestream.SamplesOutputSchema(), res.Data)
	if path, q := last.get(); path != "/api/agents/0/ws/containers/c1/stats" || q.Get("interval") != "2" {
		t.Fatalf("request = %s %v", path, q)
	}

	// One sample by default, returned as "sample"; a global stream needs no
	// environment.
	deps.EnvironmentID = ""
	global := livestream.SamplesSpec{PathTemplate: "/diagnostics/stream", Global: true}
	res, err = global.Handler()(context.Background(), deps, nil, map[string]any{})
	if err != nil {
		t.Fatalf("global handler: %v", err)
	}
	if res.Data["count"] != 1 || jsontree.Obj(t, res.Data, "sample")["cpu"] != 1.5 {
		t.Fatalf("data = %v", res.Data)
	}
	fits(t, livestream.SamplesOutputSchema(), res.Data)
	// More samples than the cap: collect what arrives within the window.
	res, err = global.Handler()(context.Background(), deps, nil, map[string]any{"samples": 500, "seconds": 1})
	if err != nil {
		t.Fatalf("capped handler: %v", err)
	}
	if res.Data["count"] != 3 || res.Data["stopped"] != string(toolutil.StopWindow) {
		t.Fatalf("data = %v", res.Data)
	}
	if path, _ := last.get(); path != "/api/diagnostics/stream" {
		t.Fatalf("path = %q", path)
	}
}

func TestSamplesSpec_Handler_Failures(t *testing.T) {
	empty, _ := wsServer(t, func(_ context.Context, c *websocket.Conn) { _ = c.Close(websocket.StatusNormalClosure, "") })
	abrupt, _ := wsServer(t, func(_ context.Context, c *websocket.Conn) { _ = c.CloseNow() })
	noEnv := depsFor(t, "http://127.0.0.1:1")
	noEnv.EnvironmentID = ""
	spec := livestream.SamplesSpec{PathTemplate: "/agents/{env}/ws/system/stats"}
	tests := []struct {
		name string
		deps *toolutil.Deps
		args map[string]any
		want string
	}{
		{"bad args", empty, map[string]any{"samples": "x"}, "decode params"},
		{"no environment", noEnv, map[string]any{}, "environmentId is required"},
		{"unauthorized", unauthorized(t), map[string]any{}, "401"},
		{"dropped stream", abrupt, map[string]any{}, "no sample received within 10s (stream ended without a close frame before any message)"},
		{"no sample", empty, map[string]any{"seconds": 3}, "no sample received within 3s (stream closed by Arcane)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := spec.Handler()(context.Background(), tt.deps, nil, tt.args)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
}

// sseServer writes body as an event stream, then either closes or keeps
// the stream open until the client leaves.
func sseServer(t *testing.T, body string, keepOpen bool) (*toolutil.Deps, *seen) {
	t.Helper()
	s := &seen{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.set(r)
		if r.Header.Get("Accept") != "text/event-stream" {
			t.Errorf("Accept = %q", r.Header.Get("Accept"))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, body)
		_ = http.NewResponseController(w).Flush()
		if keepOpen {
			<-r.Context().Done()
		}
	}))
	t.Cleanup(srv.Close)
	return depsFor(t, srv.URL), s
}

const sseBody = ": heartbeat\n\nevent: dashboard\ndata: {\"containers\":3}\n\nevent: empty\n\ndata: line one\ndata: line two\n\n"

func TestSSEHandler_StopReasons(t *testing.T) {
	tests := []struct {
		name       string
		keepOpen   bool
		maxBytes   int64
		args       map[string]any
		wantCount  int
		wantReason toolutil.StopReason
	}{
		{"stream closed", false, 0, map[string]any{}, 2, toolutil.StopClosed},
		{"event limit", false, 0, map[string]any{"maxEvents": 1}, 1, toolutil.StopMaxMessages},
		{"byte limit", false, 5, map[string]any{}, 1, toolutil.StopMaxBytes},
		{"window", true, 0, map[string]any{"seconds": 1}, 2, toolutil.StopWindow},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps, last := sseServer(t, sseBody, tt.keepOpen)
			deps.MaxDownloadBytes = tt.maxBytes
			res, err := livestream.SSEHandler("/stream")(context.Background(), deps, nil, tt.args)
			if err != nil {
				t.Fatalf("handler: %v", err)
			}
			if res.Data["count"] != tt.wantCount || res.Data["stopped"] != string(tt.wantReason) {
				t.Fatalf("data = %v", res.Data)
			}
			fits(t, livestream.SSEOutputSchema(), res.Data)
			events := jsontree.Arr(t, res.Data, "events")
			first := jsontree.Obj(t, events[0])
			if first["event"] != "dashboard" || jsontree.Obj(t, first, "data")["containers"] != float64(3) {
				t.Fatalf("first event = %v", first)
			}
			if len(events) > 1 {
				if second := jsontree.Obj(t, events[1]); second["data"] != "line one\nline two" || second["event"] != nil {
					t.Fatalf("second event = %v", second)
				}
			}
			if _, q := last.get(); q.Get("channels") != livestream.DefaultSSEChannels || q.Get("channels") != "environments,activities,events,version,arcane-upgrade" || q.Has("limit") {
				t.Fatalf("query = %v", q)
			}
		})
	}
}

func TestSSEHandler_QueryAndFailures(t *testing.T) {
	deps, last := sseServer(t, sseBody, false)
	if _, err := livestream.SSEHandler("/stream")(context.Background(), deps, nil, map[string]any{"channels": "events", "limit": 5}); err != nil {
		t.Fatal(err)
	}
	if path, q := last.get(); path != "/api/stream" || q.Get("channels") != "events" || q.Get("limit") != "5" {
		t.Fatalf("request = %s %v", path, q)
	}
	if _, err := livestream.SSEHandler("/stream")(context.Background(), deps, nil, map[string]any{"limit": "x"}); err == nil {
		t.Fatal("bad args accepted")
	}
	if _, err := livestream.SSEHandler("/stream")(context.Background(), unauthorized(t), nil, nil); arcane.StatusOf(err) != http.StatusUnauthorized {
		t.Fatalf("err = %v", err)
	}
	open, _ := sseServer(t, sseBody, true)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := livestream.SSEHandler("/stream")(ctx, open, nil, nil); err == nil {
		t.Fatal("canceled call succeeded")
	}
}

func TestEnvironmentSSEHandler_PathAndWindow(t *testing.T) {
	tests := []struct {
		name       string
		args       map[string]any
		wantPath   string
		wantCount  int
		wantReason toolutil.StopReason
	}{
		{"configured environment", map[string]any{}, "/api/agents/0/system/upgrade/progress", 2, toolutil.StopClosed},
		{"named environment and event limit", map[string]any{"environmentId": "e2", "maxEvents": 1}, "/api/agents/e2/system/upgrade/progress", 1, toolutil.StopMaxMessages},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps, last := sseServer(t, sseBody, false)
			res, err := livestream.EnvironmentSSEHandler("/agents/{env}/system/upgrade/progress")(context.Background(), deps, nil, tt.args)
			if err != nil {
				t.Fatalf("handler: %v", err)
			}
			if res.Data["count"] != tt.wantCount || res.Data["stopped"] != string(tt.wantReason) {
				t.Fatalf("data = %v", res.Data)
			}
			fits(t, livestream.SSEOutputSchema(), res.Data)
			if path, q := last.get(); path != tt.wantPath || len(q) != 0 {
				t.Fatalf("request = %s %v", path, q)
			}
		})
	}
}

func TestEnvironmentSSEHandler_Failures(t *testing.T) {
	h := livestream.EnvironmentSSEHandler("/agents/{env}/system/upgrade/progress")
	noEnv := depsFor(t, "http://127.0.0.1:1")
	noEnv.EnvironmentID = ""
	open, _ := sseServer(t, sseBody, true)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	tests := []struct {
		name    string
		ctx     context.Context
		deps    *toolutil.Deps
		args    map[string]any
		wantErr string
	}{
		{"bad arguments", context.Background(), open, map[string]any{"seconds": "x"}, "seconds"},
		{"no environment", context.Background(), noEnv, map[string]any{}, "environment"},
		{"refused", context.Background(), unauthorized(t), map[string]any{}, "401"},
		{"caller cancelled", cancelled, open, map[string]any{}, "canceled"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := h(tt.ctx, tt.deps, nil, tt.args)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("res = %v, err = %v, want an error naming %q", res, err, tt.wantErr)
			}
		})
	}
}

var nonceRe = regexp.MustCompile(`BEGIN_([0-9a-f]+)__`)

// terminal fakes Arcane's container terminal: it reads the setup line,
// extracts the nonce and hands over to behave.
func terminal(t *testing.T, behave func(ctx context.Context, c *websocket.Conn, nonce string)) (*toolutil.Deps, *seen) {
	t.Helper()
	return wsServer(t, func(ctx context.Context, c *websocket.Conn) {
		_, setup, err := c.Read(ctx)
		if err != nil {
			return
		}
		m := nonceRe.FindSubmatch(setup)
		if m == nil {
			t.Errorf("setup line without nonce: %q", setup)
			return
		}
		behave(ctx, c, string(m[1]))
	})
}

func begin(n string) string { return "__ARCANE_MCP_BEGIN_" + n + "__" }
func end(n string) string   { return "__ARCANE_MCP_END_" + n + "__" }

func TestExecHandler_RunsCommand(t *testing.T) {
	var gotCommand string
	var mu sync.Mutex
	deps, last := terminal(t, func(ctx context.Context, c *websocket.Conn, n string) {
		// Prompt noise and the begin marker split across frames.
		send(ctx, c, "\x1b[?2004h/ # ", begin(n)[:10], begin(n)[10:]+"\r\n")
		_, cmd, err := c.Read(ctx)
		if err != nil {
			return
		}
		mu.Lock()
		gotCommand = string(cmd)
		mu.Unlock()
		send(ctx, c, "total 0\r\n\x1b[1;34mdata\x1b[0m\r\n", "\r\n"+end(n)+":3\r\n")
		waitClose(ctx, c)
	})
	h := livestream.ExecHandler("/agents/{env}/ws/containers/{res}/terminal")
	res, err := h(context.Background(), deps, nil, map[string]any{"containerId": "web", "command": "ls /data", "shell": "/bin/bash", "user": "1000:1000", "cols": 200, "rows": 50})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	if res.Data["output"] != "total 0\ndata" || res.Data["exitCode"] != 3 || res.Data["completed"] != true {
		t.Fatalf("data = %v", res.Data)
	}
	fits(t, livestream.ExecOutputSchema(), res.Data)
	if !strings.HasPrefix(res.Text, "Command finished with exit code 3.") {
		t.Fatalf("text = %q", res.Text)
	}
	path, q := last.get()
	if path != "/api/agents/0/ws/containers/web/terminal" || q.Get("shell") != "/bin/bash" || q.Get("user") != "1000:1000" || q.Get("cols") != "200" || q.Get("rows") != "50" {
		t.Fatalf("request = %s %v", path, q)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(gotCommand, "(\nls /data\n)") || strings.Contains(gotCommand, end(nonceRe.FindStringSubmatch(begin("0"))[1])) {
		t.Fatalf("command = %q", gotCommand)
	}
}

func TestExecHandler_Timeout_PartialOutput(t *testing.T) {
	deps, last := terminal(t, func(ctx context.Context, c *websocket.Conn, n string) {
		send(ctx, c, begin(n)+"\n")
		if _, _, err := c.Read(ctx); err != nil {
			return
		}
		send(ctx, c, "still running\n")
		waitClose(ctx, c)
	})
	res, err := livestream.ExecHandler("/t/{env}/{res}")(context.Background(), deps, nil, map[string]any{"containerId": "c", "command": "sleep 100", "seconds": 1})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	if res.Data["completed"] != false || res.Data["output"] != "still running" || !strings.Contains(jsontree.Str(t, res.Data, "note"), "Timed out after 1s") {
		t.Fatalf("data = %v", res.Data)
	}
	fits(t, livestream.ExecOutputSchema(), res.Data)
	if _, has := res.Data["exitCode"]; has || !strings.HasPrefix(res.Text, "Command did not finish.") {
		t.Fatalf("res = %+v", res)
	}
	if _, q := last.get(); q.Get("shell") != "/bin/sh" || q.Has("user") || q.Has("cols") || q.Has("rows") {
		t.Fatalf("default shell and size = %v", q)
	}
}

func TestExecHandler_Failures(t *testing.T) {
	endedEarly, _ := terminal(t, func(ctx context.Context, c *websocket.Conn, n string) {
		send(ctx, c, begin(n)+"\n")
		_, _, _ = c.Read(ctx)
		send(ctx, c, "sh: oops\n")
		_ = c.Close(websocket.StatusNormalClosure, "")
	})
	flood, _ := terminal(t, func(ctx context.Context, c *websocket.Conn, _ string) {
		send(ctx, c, strings.Repeat("x", 64))
		waitClose(ctx, c)
	})
	flood.MaxDownloadBytes = 16
	noEnv := depsFor(t, "http://127.0.0.1:1")
	noEnv.EnvironmentID = ""
	// A terminal that accepts the upgrade but takes no frame: the shell's
	// setup is never sent.
	deaf, newErr := arcane.New(arcane.Options{BaseURL: "http://arcane.invalid", APIKey: "k", HTTPClient: &http.Client{Transport: netfixture.FailingWebSocket{}}})
	if newErr != nil {
		t.Fatal(newErr)
	}
	tests := []struct {
		name string
		deps *toolutil.Deps
		args map[string]any
		want string
	}{
		{"bad args", endedEarly, map[string]any{"command": 5}, "decode params"},
		{"shell not started", &toolutil.Deps{Client: deaf, EnvironmentID: "0"}, map[string]any{"containerId": "c", "command": "ls"}, "start shell: "},
		{"empty command", endedEarly, map[string]any{"containerId": "c", "command": "  "}, "command must not be empty"},
		{"no environment", noEnv, map[string]any{"containerId": "c", "command": "ls"}, "environmentId is required"},
		{"unauthorized", unauthorized(t), map[string]any{"containerId": "c", "command": "ls"}, "401"},
		{"shell ended", endedEarly, map[string]any{"containerId": "c", "command": "ls"}, "the shell ended before the command completed: sh: oops"},
		{"output over the cap", flood, map[string]any{"containerId": "c", "command": "yes"}, "the shell ended before the command completed"},
	}
	h := livestream.ExecHandler("/t/{env}/{res}")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := h(context.Background(), tt.deps, nil, tt.args)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestExecHandler_CallerCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	deps, _ := terminal(t, func(sctx context.Context, c *websocket.Conn, n string) {
		send(sctx, c, begin(n)+"\n")
		_, _, _ = c.Read(sctx)
		cancel() // the MCP client gave up while the command runs
		waitClose(sctx, c)
	})
	_, err := livestream.ExecHandler("/t/{env}/{res}")(ctx, deps, nil, map[string]any{"containerId": "c", "command": "sleep 5"})
	if err == nil || !strings.Contains(err.Error(), "context canceled") {
		t.Fatalf("err = %v", err)
	}
}

func TestParseExec(t *testing.T) {
	b, e := begin("n1"), end("n1")
	tests := []struct {
		name     string
		raw      string
		output   string
		code     int
		complete bool
	}{
		{"complete", "noise" + b + "\r\nout\r\n\n" + e + ":0\r\nexit\r\n", "out", 0, true},
		{"exit status without newline", b + "\nx\n" + e + ":127", "x", 127, true},
		{"no begin marker", "  sh: not found \n", "sh: not found", 0, false},
		{"no end marker", b + "\npartial\n\n", "partial", 0, false},
		{"garbled status", b + "\nx\n" + e + ":abc\n", "x", 0, false},
		{"ansi in markers' surroundings", "\x1b[0m" + b + "\n\x1b[32mok\x1b[0m\n" + e + ":1\n", "ok", 1, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, code, complete := livestream.ParseExec(tt.raw, b, e)
			if out != tt.output || code != tt.code || complete != tt.complete {
				t.Fatalf("ParseExec = %q, %d, %v; want %q, %d, %v", out, code, complete, tt.output, tt.code, tt.complete)
			}
		})
	}
}

func TestStripANSI(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"CSI, OSC with BEL, charset", "\x1b[1;31mred\x1b[0m \x1b]0;title\x07plain \x1b(Bdone", "red plain done"},
		{"OSC ended by ST", "\x1b]0;user@host\x1b\\$ ls", "$ ls"},
		{"an unterminated OSC stops at its line", "\x1b]0;title\nout\x07put", "]0;title\nout\x07put"},
		{"a lone ESC cannot join the next sequence", "\x1b\x1b[31m[0m", "[0m"},
		{"a trailing ESC", "done\x1b", "done"},
		{"NUL between ESC and CSI leaves no leftover", "a\x1b\x00[31mb", "ab"},
		{"NUL inside CSI leaves no leftover", "a\x1b[3\x001mb", "ab"},
		{"controls before OSC and charset", "\x1b\x00]0;t\x07a\x1b\x7f(\x00Bb", "ab"},
		{"a line feed ends the escape", "a\x1b\n[31m", "a\n[31m"},
		{"no ESC: literal text stays", "00000000[31\x00m", "00000000[31\x00m"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := livestream.StripANSI(tt.in); got != tt.want {
				t.Fatalf("StripANSI(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestExecSchema_TerminalSizeBounds(t *testing.T) {
	props := toolutil.SchemaProperties(livestream.ExecSchema())
	for _, name := range []string{"cols", "rows"} {
		p, _ := props[name].(map[string]any)
		if p["type"] != "integer" || p["minimum"] != 1 || p["maximum"] != 65535 {
			t.Errorf("%s = %v", name, p)
		}
	}
}

// TestExecHandler_DefaultTimeout_IsThirtySeconds runs a command that takes
// longer than a stream's default window (toolutil.DefaultStreamSeconds) with
// no seconds given: the exec timeout defaults to 30 seconds, so it completes.
func TestExecHandler_DefaultTimeout_IsThirtySeconds(t *testing.T) {
	t.Parallel()
	deps, _ := terminal(t, func(ctx context.Context, c *websocket.Conn, n string) {
		send(ctx, c, begin(n)+"\n")
		if _, _, err := c.Read(ctx); err != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Duration(toolutil.DefaultStreamSeconds)*time.Second + 500*time.Millisecond):
		}
		send(ctx, c, "slow\n", end(n)+":0\n")
		waitClose(ctx, c)
	})
	res, err := livestream.ExecHandler("/t/{env}/{res}")(context.Background(), deps, nil, map[string]any{"containerId": "c", "command": "sleep 6"})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	if res.Data["completed"] != true || res.Data["output"] != "slow" {
		t.Fatalf("data = %v", res.Data)
	}
}

// fits fails t when value does not fit schema, the output schema the
// catalog attaches to the handler's actions, nor the meta and execute
// tools' dispatch schema, or has a member schema does not declare.
func fits(t *testing.T, schema, value map[string]any) {
	t.Helper()
	if schema["type"] != "object" {
		t.Fatalf("root %v", schema["type"])
	}
	if v := openapi.Check(schema, value); len(v) > 0 {
		t.Errorf("%v does not fit its schema: %v", value, v)
	}
	props, _ := schema["properties"].(map[string]any)
	for k := range value {
		if _, declared := props[k]; !declared {
			t.Errorf("member %s of %v is not in its schema", k, value)
		}
	}
	if v := openapi.Check(toolutil.DispatchOutputSchema(), value); len(v) > 0 {
		t.Errorf("%v does not fit the dispatch schema: %v", value, v)
	}
}
