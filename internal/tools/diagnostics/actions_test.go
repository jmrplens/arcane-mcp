// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package diagnostics_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/netfixture"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/outputfit"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/diagnostics"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range diagnostics.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

func depsFor(t *testing.T, h http.HandlerFunc) *toolutil.Deps {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	return &toolutil.Deps{Client: c}
}

func refused(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }

// commandServer answers a diagnostics command: noise first (a snapshot,
// a frame that is no JSON, another command's result, a message of another
// type with this command's id), then reply built from the command it
// received (nil reply closes the stream).
func commandServer(t *testing.T, reply func(cmd map[string]any) map[string]any) (deps *toolutil.Deps, received func() map[string]any) {
	t.Helper()
	var (
		mu  sync.Mutex
		got map[string]any
	)
	deps = depsFor(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/diagnostics/stream" {
			t.Errorf("path = %q", r.URL.Path)
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		ctx := r.Context()
		_, data, err := c.Read(ctx)
		if err != nil {
			return
		}
		var cmd map[string]any
		_ = json.Unmarshal(data, &cmd)
		mu.Lock()
		got = cmd
		mu.Unlock()
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"snapshot","goroutines":10}`))
		_ = c.Write(ctx, websocket.MessageText, []byte(`not json`))
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"result","id":"someone-else"}`))
		// A message of another type that carries this command's id is no
		// result either: only type result with the id ends the wait.
		// The handler cannot fail the test; a message it cannot encode is
		// never sent, and the call under test fails waiting for it.
		progress, err := json.Marshal(map[string]any{"type": "progress", "id": cmd["id"], "error": "not the answer"})
		if err != nil {
			return
		}
		_ = c.Write(ctx, websocket.MessageText, progress)
		out := reply(cmd)
		if out == nil {
			_ = c.Close(websocket.StatusNormalClosure, "")
			return
		}
		out["type"], out["id"] = "result", cmd["id"]
		raw, err := json.Marshal(out)
		if err != nil {
			return
		}
		_ = c.Write(ctx, websocket.MessageText, raw)
		for {
			if _, _, err = c.Read(ctx); err != nil {
				return
			}
		}
	})
	return deps, func() map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return got
	}
}

func TestRunCommand_ReturnsMatchingResult(t *testing.T) {
	tests := []struct {
		name     string
		args     map[string]any
		reply    map[string]any
		wantText string
	}{
		// Arcane's result message (types/system DiagnosticsMessage): the
		// report in leakReport (Arcane v3.2.0 runs leakScan only).
		{"leak scan", map[string]any{"command": "leakScan"}, map[string]any{"leakReport": map[string]any{"count": 0, "profile": "", "scannedAt": "2026-11-13T00:00:00Z"}}, ""},
		{"empty error is no error", map[string]any{"command": "leakScan"}, map[string]any{"error": "", "count": 0}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps, sent := commandServer(t, func(map[string]any) map[string]any { return tt.reply })
			res, err := spec(t, diagnostics.ActionRunCommand).Run(context.Background(), deps, tt.args)
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if _, ok := res.Data["type"]; ok {
				t.Errorf("type not stripped: %v", res.Data)
			}
			if _, robustness := tt.reply["error"]; robustness {
				// Arcane leaves an empty error out (omitempty); the fixture
				// sends one to check it is no error.
				outputfit.CheckTypes(t, diagnostics.ActionRunCommand, res.Data)
			} else {
				outputfit.Check(t, diagnostics.ActionRunCommand, res.Data)
			}
			if _, ok := res.Data["id"]; ok {
				t.Errorf("id not stripped: %v", res.Data)
			}
			if res.Text != tt.wantText {
				t.Errorf("text = %q, want %q", res.Text, tt.wantText)
			}
			checkReply(t, res.Data, tt.reply)
			cmd := sent()
			if cmd["type"] != tt.args["command"] || !strings.HasPrefix(jsontree.Str(t, cmd, "id"), "arcane-mcp-") {
				t.Errorf("command sent = %v", cmd)
			}
		})
	}
}

// checkReply fails unless data is the reply to the command, not the
// snapshot or the other client's result the stream sent before it.
func checkReply(t *testing.T, data, reply map[string]any) {
	t.Helper()
	for k, v := range reply {
		if k == "type" || k == "id" { // added by the fake, stripped by the action
			continue
		}
		if fmt.Sprint(data[k]) != fmt.Sprint(v) {
			t.Errorf("data[%s] = %v, want %v", k, data[k], v)
		}
	}
	if _, ok := data["goroutines"]; ok {
		t.Errorf("a snapshot was taken for the result: %v", data)
	}
}

func TestRunCommand_Failures(t *testing.T) {
	failing, _ := commandServer(t, func(map[string]any) map[string]any { return map[string]any{"error": "admin only"} })
	closing, _ := commandServer(t, func(map[string]any) map[string]any { return nil })
	tests := []struct {
		name string
		deps *toolutil.Deps
		args map[string]any
		want string
	}{
		{"bad args", failing, map[string]any{"command": 1}, "decode params"},
		{"unknown command", failing, map[string]any{"command": "reboot"}, `command must be leakScan, got "reboot"`},
		{"dump, gone in v3.2.0", failing, map[string]any{"command": "dump"}, "Arcane v3.2.0 dropped dump and profile"},
		{"refused", depsFor(t, refused), map[string]any{"command": "leakScan"}, "401"},
		{"error result", failing, map[string]any{"command": "leakScan"}, "admin only"},
		{"stream closed", closing, map[string]any{"command": "leakScan"}, "read result"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := spec(t, diagnostics.ActionRunCommand).Run(context.Background(), tt.deps, tt.args)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
}

// A WebSocket upgrade whose writes fail reaches run_command's send error on
// every run.
func TestRunCommand_SendFails_ReportsSendCommand(t *testing.T) {
	requests := make(chan *http.Request, 1)
	c, err := arcane.New(arcane.Options{BaseURL: "http://arcane.invalid", APIKey: "k", HTTPClient: &http.Client{Transport: netfixture.FailingWebSocket{Requests: requests}}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = spec(t, diagnostics.ActionRunCommand).Run(context.Background(), &toolutil.Deps{Client: c}, map[string]any{"command": "leakScan"})
	if err == nil || !strings.HasPrefix(err.Error(), "send command: ") || !strings.Contains(err.Error(), "planted write failure") {
		t.Fatalf("err = %v, want send command: ... planted write failure", err)
	}
	if r := <-requests; r.URL.Path != "/api/diagnostics/stream" {
		t.Errorf("dialed %q, want /api/diagnostics/stream", r.URL.Path)
	}
}

func logServer(t *testing.T, msgs []string, abrupt bool) *toolutil.Deps {
	t.Helper()
	return depsFor(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/diagnostics/logs/stream" {
			t.Errorf("path = %q", r.URL.Path)
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		for _, m := range msgs {
			_ = c.Write(r.Context(), websocket.MessageText, []byte(m))
		}
		if abrupt {
			// What Arcane v3.2.1 does at an entry it cannot encode:
			// ServerLogsStream returns and CloseNow sends no close frame.
			_ = c.CloseNow()
			return
		}
		_ = c.Close(websocket.StatusNormalClosure, "")
	})
}

func TestServerLogs(t *testing.T) {
	deps := logServer(t, []string{`{"level":"INFO","msg":"started"}`, `raw line`}, false)
	res, err := spec(t, diagnostics.ActionServerLogs).Run(context.Background(), deps, map[string]any{"maxLines": 10, "seconds": 3})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	entries := jsontree.Arr(t, res.Data, "entries")
	if res.Data["count"] != 2 || jsontree.Obj(t, entries[0])["msg"] != "started" || entries[1] != "raw line" || res.Data["stopped"] != string(toolutil.StopClosed) {
		t.Fatalf("data = %v", res.Data)
	}
	outputfit.Check(t, diagnostics.ActionServerLogs, res.Data)
	if _, err = spec(t, diagnostics.ActionServerLogs).Run(context.Background(), depsFor(t, refused), map[string]any{}); err == nil {
		t.Error("refused: no error")
	}
	if _, err = spec(t, diagnostics.ActionServerLogs).Run(context.Background(), deps, map[string]any{"seconds": "x"}); err == nil {
		t.Error("bad args accepted")
	}
}

// TestServerLogs_StreamDroppedByArcane: an Arcane older than v3.3.0
// (v3.2.1 checked) drops the log stream without a close frame at the first entry it cannot encode (a
// duration attribute, on every request line). With nothing sent before it
// the answer is an empty window, with entries before it those entries, and
// either way a note that says why and where else to read the log. A window
// or a limit that ends collection adds no note.
func TestServerLogs_StreamDroppedByArcane(t *testing.T) {
	for _, tt := range []struct {
		name    string
		msgs    []string
		stopped toolutil.StopReason
	}{
		{"before any entry", nil, toolutil.StopEOF},
		{"after two entries", []string{`{"level":"INFO","message":"Arcane is starting..."}`, `{"level":"INFO","message":"Database initialized successfully"}`}, toolutil.StopClosed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res, err := spec(t, diagnostics.ActionServerLogs).Run(context.Background(), logServer(t, tt.msgs, true), map[string]any{"seconds": 5})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if res.Data["count"] != len(tt.msgs) || len(jsontree.Arr(t, res.Data, "entries")) != len(tt.msgs) || res.Data["stopped"] != string(tt.stopped) {
				t.Fatalf("data = %v", res.Data)
			}
			note, _ := res.Data["note"].(string)
			for _, want := range []string{"Arcane closed the log stream before the window elapsed.", "one whose attributes hold a duration, as every request log line does", "container.logs on that container"} {
				if !strings.Contains(note, want) {
					t.Errorf("note = %q, want %q", note, want)
				}
			}
			outputfit.Check(t, diagnostics.ActionServerLogs, res.Data)
		})
	}
	res, err := spec(t, diagnostics.ActionServerLogs).Run(context.Background(), logServer(t, []string{"a", "b", "c"}, false), map[string]any{"maxLines": 2})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if _, has := res.Data["note"]; has || res.Data["stopped"] != string(toolutil.StopMaxMessages) {
		t.Errorf("a limit that ends collection: data = %v", res.Data)
	}
}

// TestServerLogs_AbnormalEnd: a close that says the stream broke is an
// error that repeats the entries received, and names no agent: the stream
// is the manager's own.
func TestServerLogs_AbnormalEnd(t *testing.T) {
	deps := depsFor(t, func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"msg":"last words"}`))
		_ = c.Close(websocket.StatusBadGateway, "")
	})
	res, err := spec(t, diagnostics.ActionServerLogs).Run(context.Background(), deps, map[string]any{"seconds": 5})
	if err == nil || !strings.Contains(err.Error(), "the stream did not end normally") ||
		!strings.Contains(err.Error(), `{"msg":"last words"}`) || strings.Contains(err.Error(), "agent") {
		t.Fatalf("res = %v, err = %v", res, err)
	}
}

// TestServerLogs_CallerCancels: a call whose own context ends while the
// stream is still open fails instead of passing for an empty window.
func TestServerLogs_CallerCancels(t *testing.T) {
	silent := depsFor(t, func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		for {
			if _, _, err = c.Read(r.Context()); err != nil {
				return
			}
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	res, err := spec(t, diagnostics.ActionServerLogs).Run(ctx, silent, map[string]any{"seconds": 5})
	if err == nil || !strings.Contains(err.Error(), "stream collection cancelled") {
		t.Fatalf("res = %v, err = %v", res, err)
	}
}

func TestSnapshotAndActors_SampleGlobalStreams(t *testing.T) {
	for id, path := range map[string]string{diagnostics.ActionSnapshot: "/api/diagnostics/stream", diagnostics.ActionActorsStream: "/api/diagnostics/actors/stream"} {
		t.Run(id, func(t *testing.T) {
			deps := depsFor(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != path {
					t.Errorf("path = %q", r.URL.Path)
				}
				c, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"goroutines":42}`))
				_ = c.Close(websocket.StatusNormalClosure, "")
			})
			res, err := spec(t, id).Run(context.Background(), deps, map[string]any{})
			if err != nil || jsontree.Obj(t, res.Data, "sample")["goroutines"] != float64(42) {
				t.Fatalf("res = %v, err = %v", res, err)
			}
		})
	}
}

func TestPprofActions_BuildRequests(t *testing.T) {
	tests := []struct {
		id         string
		args       map[string]any
		wantMethod string
		wantPath   string
		wantQuery  string
		wantBody   string
	}{
		// The index, cmdline, CPU profile and trace run on the generic
		// executor from their operations (Arcane v3.2.0), the named profile
		// (gc is not in Arcane's document) and the symbol lookup (its body
		// is not either) on their own handlers.
		{diagnostics.ActionPprofProfile, map[string]any{"name": "heap", "debug": 1, "seconds": 2}, http.MethodGet, "/api/agents/0/debug/pprof/heap", "debug=1&seconds=2", ""},
		{diagnostics.ActionPprofProfile, map[string]any{"environmentId": "3", "name": "goroutine"}, http.MethodGet, "/api/agents/3/debug/pprof/goroutine", "", ""},
		{diagnostics.ActionPprofProfile, map[string]any{"name": "heap", "gc": true}, http.MethodGet, "/api/agents/0/debug/pprof/heap", "gc=1", ""},
		{diagnostics.ActionPprofProfile, map[string]any{"name": "heap", "gc": false}, http.MethodGet, "/api/agents/0/debug/pprof/heap", "", ""},
		{diagnostics.ActionPprofSymbol, map[string]any{}, http.MethodPost, "/api/agents/0/debug/pprof/symbol", "", ""},
		{diagnostics.ActionPprofSymbol, map[string]any{"environmentId": "2", "addresses": "0x1+0x2"}, http.MethodPost, "/api/agents/2/debug/pprof/symbol", "", "0x1+0x2"},
	}
	for _, tt := range tests {
		t.Run(tt.id+"/"+tt.wantQuery+tt.wantBody, func(t *testing.T) {
			deps := depsFor(t, func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				if r.Method != tt.wantMethod || r.URL.Path != tt.wantPath || r.URL.RawQuery != tt.wantQuery || string(body) != tt.wantBody {
					t.Errorf("request = %s %s?%s %q", r.Method, r.URL.Path, r.URL.RawQuery, body)
				}
				w.Header().Set("Content-Type", "text/plain")
				_, _ = io.WriteString(w, "profile text")
			})
			deps.EnvironmentID = "0"
			res, err := spec(t, tt.id).Run(context.Background(), deps, tt.args)
			if err != nil || res.Data["content"] != "profile text" {
				t.Fatalf("res = %v, err = %v", res, err)
			}
		})
	}
	for _, id := range []string{diagnostics.ActionPprofProfile, diagnostics.ActionPprofSymbol} {
		if _, err := spec(t, id).Run(context.Background(), &toolutil.Deps{}, map[string]any{"name": 1, "addresses": 1}); err == nil {
			t.Errorf("%s accepted bad args", id)
		}
		if _, err := spec(t, id).Run(context.Background(), &toolutil.Deps{}, map[string]any{"name": "heap"}); err == nil || !strings.Contains(err.Error(), "environmentId is required") {
			t.Errorf("%s without an environment: %v", id, err)
		}
		if _, err := spec(t, id).Run(context.Background(), &toolutil.Deps{}, map[string]any{"environmentId": "0,2", "name": "heap"}); !errors.Is(err, toolutil.ErrEnvironmentList) {
			t.Errorf("%s with a list of environments: %v", id, err)
		}
	}
	if _, err := spec(t, diagnostics.ActionPprofProfile).Run(context.Background(), &toolutil.Deps{EnvironmentID: "0"}, map[string]any{"name": ".."}); !errors.Is(err, arcane.ErrDotSegment) {
		t.Errorf("a dot-segment profile name: %v", err)
	}
}

// TestServerLogs_LineLimits stops at maxLines, and at 500 lines when none is
// given.
func TestServerLogs_LineLimits(t *testing.T) {
	many := make([]string, 501)
	for i := range many {
		many[i] = fmt.Sprintf("line %d", i)
	}
	tests := []struct {
		name string
		args map[string]any
		want int
	}{
		{"given", map[string]any{"maxLines": 2}, 2},
		{"default", map[string]any{}, 500},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := spec(t, diagnostics.ActionServerLogs).Run(context.Background(), logServer(t, many, false), tt.args)
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if res.Data["count"] != tt.want || res.Data["stopped"] != string(toolutil.StopMaxMessages) {
				t.Fatalf("count = %v, stopped = %v", res.Data["count"], res.Data["stopped"])
			}
		})
	}
}

// TestServerLogs_Window listens 2 seconds by default and as long as seconds
// says otherwise: a line sent after 2.5 seconds is missed by the first and
// kept by a 4-second window.
func TestServerLogs_Window(t *testing.T) {
	t.Parallel()
	late := func(t *testing.T) *toolutil.Deps {
		t.Helper()
		return depsFor(t, func(w http.ResponseWriter, r *http.Request) {
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer func() { _ = c.CloseNow() }()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(2500 * time.Millisecond):
			}
			_ = c.Write(r.Context(), websocket.MessageText, []byte("late"))
			for {
				if _, _, err = c.Read(r.Context()); err != nil {
					return
				}
			}
		})
	}
	for _, tt := range []struct {
		name string
		args map[string]any
		want int
	}{
		{"default 2 seconds", map[string]any{}, 0},
		{"4 seconds", map[string]any{"seconds": 4}, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res, err := spec(t, diagnostics.ActionServerLogs).Run(context.Background(), late(t), tt.args)
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if res.Data["count"] != tt.want {
				t.Fatalf("count = %v, want %d", res.Data["count"], tt.want)
			}
		})
	}
}

// TestRunCommand_Deadline_InTheError names the deadline the command waited
// for: 30 seconds, or a profile's capture (30 seconds by default, at most
// 120) plus 30. A silent stream and a short parent context reach the
// timeout branch at once.
func TestRunCommand_Deadline_InTheError(t *testing.T) {
	silent := depsFor(t, func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		for {
			if _, _, err = c.Read(r.Context()); err != nil {
				return
			}
		}
	})
	tests := []struct {
		name string
		args map[string]any
		want string
	}{
		{"leak scan", map[string]any{"command": "leakScan"}, "no result for leakScan within 30s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			_, err := spec(t, diagnostics.ActionRunCommand).Run(ctx, silent, tt.args)
			if err == nil || err.Error() != tt.want {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

// catalog builds the catalog once for the tests that read the served
// schemas and the classification the catalog attaches.
var catalog = sync.OnceValues(func() (*actioncatalog.Catalog, error) {
	return tools.BuildCatalog(actioncatalog.Options{})
})

func lookup(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	cat, err := catalog()
	if err != nil {
		t.Fatal(err)
	}
	s, ok := cat.Lookup(id)
	if !ok {
		t.Fatalf("%s missing", id)
	}
	return s
}

// TestDestructiveClassification: every diagnostics action reads the
// process it names and changes no state Arcane keeps (a leak scan or a gc
// profile runs a garbage collection, a CPU profile holds the profiler for
// its capture), so none mutates, asks for confirmation or carries a note.
func TestDestructiveClassification(t *testing.T) {
	specs := diagnostics.Specs()
	if len(specs) != 12 {
		t.Fatalf("diagnostics has %d actions, want 12", len(specs))
	}
	for _, s := range specs {
		full := lookup(t, s.ID)
		if full.Destructive || full.Mutating || len(full.DestructiveWhen) > 0 || full.ConfirmNote != nil {
			t.Errorf("%s: destructive %v, mutating %v, DestructiveWhen %v, ConfirmNote %v", s.ID, full.Destructive, full.Mutating, full.DestructiveWhen, full.ConfirmNote)
		}
		if full.DestructiveFor(map[string]any{"command": "leakScan", "name": "heap", "gc": true, "seconds": 1}) {
			t.Errorf("%s asks for confirmation", s.ID)
		}
	}
}

// TestUsage_V321Facts pins the sentences checked against Arcane v3.2.1's
// backend/api/handlers/diagnostics.go, backend/api/ws/diagnostics.go and
// backend/internal/diagnostics, each a fact the earlier notes got wrong or
// left out.
func TestUsage_V321Facts(t *testing.T) {
	for _, c := range []struct {
		id, want string
	}{
		// CollectActors sets EnvironmentID to LocalEnvironmentID and never
		// a name, also on an agent. Only CollectAllActors names them.
		{diagnostics.ActionActors, "the answer's environmentId is always 0 and its environmentName empty, for the manager and for an agent alike"},
		{diagnostics.ActionActors, "up to 10 dead jobs with lastError"},
		{diagnostics.ActionActors, "A failing actor store answers 500 Failed to collect actor diagnostics."},
		// Goroutines merges records that differ only by labels.
		{diagnostics.ActionGoroutines, "Stacks that differ only in pprof labels count as one group."},
		{diagnostics.ActionGoroutines, "which needs diagnostics:profile"},
		// Collect reads the last leak count without a leak GC, and the
		// connection list carries IP, user and agent.
		{diagnostics.ActionSnapshot, "leakedGoroutines as found by the last leak-detecting collection"},
		{diagnostics.ActionSnapshot, "client IP, user ID and user agent"},
		{diagnostics.ActionSnapshot, "never an agent"},
		{diagnostics.ActionRunCommand, "never an agent"},
		{diagnostics.ActionRunCommand, "Arcane v3.2.0 removed the dump and profile commands"},
		// ListRemoteEnvironments: enabled, not hidden, sorted by ID.
		{diagnostics.ActionActorsStream, "every enabled remote environment that is not hidden, by ID"},
		// The logs stream: level-filtered by the base handler, durations as
		// nanoseconds since Arcane v3.3.0 (#5251), broken before by a
		// duration attribute json/v2 cannot encode.
		{diagnostics.ActionServerLogs, "only entries at or above Arcane's configured log level"},
		{diagnostics.ActionServerLogs, "Since Arcane v3.3.0 a duration in attrs (every request log line has one) is a number of nanoseconds"},
		{diagnostics.ActionServerLogs, "An older Arcane cannot encode an entry whose attributes hold a duration"},
		{diagnostics.ActionPprofIndex, "which among the built-in roles only role_admin holds"},
		{diagnostics.ActionPprofProfile, "goroutineleak"},
	} {
		s := lookup(t, c.id)
		if got := s.Usage + " " + s.Description; !strings.Contains(got, c.want) {
			t.Errorf("%s usage lacks %q:\n%s", c.id, c.want, got)
		}
	}
	for _, id := range []string{diagnostics.ActionActors, diagnostics.ActionGoroutines, diagnostics.ActionSnapshot, diagnostics.ActionActorsStream, diagnostics.ActionServerLogs} {
		if u := lookup(t, id).Usage; !strings.Contains(u, "Needs diagnostics:read granted globally") {
			t.Errorf("%s usage does not name diagnostics:read:\n%s", id, u)
		}
	}
	prop, _ := toolutil.SchemaProperties(lookup(t, diagnostics.ActionRunCommand).InputSchema)["command"].(map[string]any)
	if d, _ := prop["description"].(string); !strings.Contains(d, "dump and profile included, is refused before it reaches Arcane") {
		t.Errorf("run_command command note = %q", d)
	}
	if enum, _ := prop["enum"].([]any); !slices.Equal(enum, []any{"leakScan"}) {
		t.Errorf("run_command enum = %v", prop["enum"])
	}
}
