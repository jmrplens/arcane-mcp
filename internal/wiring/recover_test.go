// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// captureLog sends the default logger to a buffer for the test.
func captureLog(t *testing.T) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

func TestRecoverPanics_Middleware(t *testing.T) {
	ok := &mcp.ListToolsResult{}
	tests := []struct {
		name     string
		method   string
		next     mcp.MethodHandler
		wantRes  mcp.Result
		wantTool bool  // a tool error result
		wantErr  error // a JSON-RPC error
		wantLog  bool
	}{
		{
			name: "no panic passes through", method: "tools/list",
			next:    func(context.Context, string, mcp.Request) (mcp.Result, error) { return ok, nil },
			wantRes: ok,
		},
		{
			name: "error passes through", method: "tools/list",
			next:    func(context.Context, string, mcp.Request) (mcp.Result, error) { return nil, errors.New("boom") },
			wantErr: errors.New("boom"),
		},
		{
			name: "tool panic becomes a tool error", method: "tools/call",
			next:     func(context.Context, string, mcp.Request) (mcp.Result, error) { panic("secret path /x") },
			wantTool: true, wantLog: true,
		},
		{
			name: "other panic becomes an internal error", method: "resources/read",
			next: func(context.Context, string, mcp.Request) (mcp.Result, error) {
				panic(errors.New("resource handler bug"))
			},
			wantErr: &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: "internal error"}, wantLog: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := captureLog(t)
			res, err := recoverPanics(tt.next)(context.Background(), tt.method, nil)
			switch {
			case tt.wantTool:
				tr, isTool := res.(*mcp.CallToolResult)
				if err != nil || !isTool || !tr.IsError || resultTextOf(res) != panicText {
					t.Fatalf("got %+v, %v; want a tool error without the panic value", res, err)
				}
			case tt.wantErr != nil:
				if err == nil || err.Error() != tt.wantErr.Error() || res != nil {
					t.Fatalf("got %+v, %v; want %v", res, err, tt.wantErr)
				}
			default:
				if err != nil || res != tt.wantRes {
					t.Fatalf("got %+v, %v", res, err)
				}
			}
			checkPanicLog(t, log.String(), tt.method, tt.wantLog)
		})
	}
}

// checkPanicLog checks that a panic was logged once, at error level with
// its method and stack, or not at all.
func checkPanicLog(t *testing.T, logged, method string, want bool) {
	t.Helper()
	if got := strings.Count(logged, "recovered a panic"); (got == 1) != want || got > 1 {
		t.Fatalf("panic logged %d times:\n%s", got, logged)
	}
	if want && (!strings.Contains(logged, "level=ERROR") || !strings.Contains(logged, "recover_test.go") || !strings.Contains(logged, "method="+method)) {
		t.Fatalf("log lacks level, stack or method:\n%s", logged)
	}
}

func resultTextOf(r mcp.Result) string {
	tr, _ := r.(*mcp.CallToolResult)
	if tr == nil || len(tr.Content) == 0 {
		return ""
	}
	tc, _ := tr.Content[0].(*mcp.TextContent)
	return tc.Text
}

// panickyServer is a NewServer whose Arcane client panics on every
// request: a stand-in for any handler bug.
//
// The panic is a software panic (panickyTransport), not a nil dereference.
// On windows/amd64, recovering a hardware fault lets Windows write its
// exception record below the goroutine stack, which on Intel AMX hosts is
// larger than the stack reserve the runtime keeps and overwrites the heap
// span beneath it (golang/go#81238, open; proposed fix CL 828724). A test
// that recovers a fault there corrupts whatever the rest of the test binary
// still holds: on 2026-11-02 the Windows CI leg failed
// TestNewServer_ServedTextIsGatewaySafe with garbage in shared schema
// strings after the earlier version of this helper, whose missing client
// was dereferenced. Tests here never recover a hardware fault; revisit once
// a Go release carries the fix (golang/go#81238, D35).
func panickyServer(t *testing.T, surface string) *mcp.Server {
	t.Helper()
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	client, err := arcane.New(arcane.Options{
		BaseURL: "http://arcane.invalid", APIKey: "k",
		HTTPClient: &http.Client{Transport: panickyTransport{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(cat, &toolutil.Deps{Client: client, EnvironmentID: "0"}, Options{Surface: surface})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// panickyTransport panics in RoundTrip, on the goroutine that sends the
// request, so the panic reaches recoverPanics as a handler bug would.
type panickyTransport struct{}

func (panickyTransport) RoundTrip(*http.Request) (*http.Response, error) {
	panic("panickyTransport: a handler bug")
}

func TestNewServer_PanickingHandler_InMemorySessionSurvives(t *testing.T) {
	log := captureLog(t)
	// A hang guard: the server builds a catalog, slow under -race on a
	// loaded runner.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := panickyServer(t, config.SurfaceDynamic).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ss.Close() }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "c"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()
	for range 2 {
		res, callErr := cs.CallTool(ctx, &mcp.CallToolParams{Name: "arcane_execute_action", Arguments: map[string]any{"action": "container.list"}})
		if callErr != nil || !res.IsError || resultTextOf(res) != panicText {
			t.Fatalf("call: %v %+v", callErr, res)
		}
	}
	// The session still answers.
	if _, err = cs.ListTools(ctx, nil); err != nil {
		t.Fatalf("list after panics: %v", err)
	}
	if got := strings.Count(log.String(), "recovered a panic"); got != 2 {
		t.Fatalf("logged %d panics, want one per call", got)
	}
}

func TestHTTPHandler_PanickingHandler_OtherSessionsKeepWorking(t *testing.T) {
	_ = captureLog(t)
	b := newTestBackend()
	_, url := newTestHandler(t, b, HTTPOptions{
		DefaultKey: "k",
		NewServer:  func(string) (*mcp.Server, error) { return panickyServer(t, config.SurfaceIndividual), nil },
	})
	first, second := open(t, url, nil), open(t, url, nil)
	call := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"arcane_container_list","arguments":{}}}`
	a := send(t, "POST", url, call, on(nil, first))
	res, _ := a.rpc(t)["result"].(map[string]any)
	if a.status != 200 || res["isError"] != true || !strings.Contains(a.body, "recovered") {
		t.Fatalf("panicking call: %d %s", a.status, a.body)
	}
	// Both sessions, the one that hit the panic included, keep working.
	for _, sid := range []string{first, second} {
		a = send(t, "POST", url, `{"jsonrpc":"2.0","id":4,"method":"tools/list"}`, on(nil, sid))
		if a.status != 200 || !strings.Contains(a.body, "arcane_container_list") {
			t.Fatalf("tools/list after the panic: %d %.200s", a.status, a.body)
		}
	}
}

func TestWithProgress_InstallsAReporterOnlyForTokenedCalls(t *testing.T) {
	tokened := &mcp.CallToolParamsRaw{}
	tokened.SetProgressToken("t")
	tests := []struct {
		name   string
		method string
		req    mcp.Request
	}{
		{"other method", "tools/list", &mcp.ListToolsRequest{Params: &mcp.ListToolsParams{}}},
		{"call without token", "tools/call", &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{}}},
		{"call without session", "tools/call", &mcp.CallToolRequest{Params: tokened}},
		{"call without params", "tools/call", &mcp.CallToolRequest{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			next := func(ctx context.Context, _ string, _ mcp.Request) (mcp.Result, error) {
				called = true
				if toolutil.ProgressFrom(ctx) != nil {
					t.Error("a reporter was installed")
				}
				return &mcp.ListToolsResult{}, nil
			}
			if _, err := withProgress(next)(context.Background(), tt.method, tt.req); err != nil || !called {
				t.Fatalf("next called %v, err %v", called, err)
			}
		})
	}
}

// TestReceivingMiddleware_RecoverPanicsOutermost: with or without icons,
// recoverPanics is the first middleware, so it wraps every other layer, and
// a panic below it, past withoutIcons when icons are off, answers the call.
// The chain is composed the way the SDK's AddReceivingMiddleware composes
// one call's middleware: the first is the outermost. The panic is a software
// one: an earlier version made withoutIcons dereference a nil result, a
// hardware fault whose recovery corrupts the heap on some Windows hosts
// (golang/go#81238, see panickyServer).
func TestReceivingMiddleware_RecoverPanicsOutermost(t *testing.T) {
	panicking := func(context.Context, string, mcp.Request) (mcp.Result, error) {
		panic("a list handler bug")
	}
	for _, noIcons := range []bool{false, true} {
		mw := receivingMiddleware(Options{NoIcons: noIcons})
		if got, want := reflect.ValueOf(mw[0]).Pointer(), reflect.ValueOf(mcp.Middleware(recoverPanics)).Pointer(); got != want {
			t.Fatalf("NoIcons=%v: the outermost middleware is not recoverPanics", noIcons)
		}
		if wantLen := 3 + map[bool]int{false: 0, true: 1}[noIcons]; len(mw) != wantLen {
			t.Fatalf("NoIcons=%v: %d middleware, want %d", noIcons, len(mw), wantLen)
		}
		if !slices.ContainsFunc(mw, func(m mcp.Middleware) bool {
			return reflect.ValueOf(m).Pointer() == reflect.ValueOf(mcp.Middleware(toolutil.RecordInitialize)).Pointer()
		}) {
			t.Fatalf("NoIcons=%v: toolutil.RecordInitialize is not in the chain", noIcons)
		}
		h := mcp.MethodHandler(panicking)
		for _, m := range slices.Backward(mw) {
			h = m(h)
		}
		captureLog(t)
		res, err := h(context.Background(), "tools/list", nil)
		var rpcErr *jsonrpc.Error
		if !errors.As(err, &rpcErr) || rpcErr.Code != jsonrpc.CodeInternalError || res != nil {
			t.Fatalf("NoIcons=%v: a panic below the chain: %+v, %v; want the recovered internal error", noIcons, res, err)
		}
	}
}
