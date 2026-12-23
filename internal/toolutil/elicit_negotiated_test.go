// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// hangGuard bounds each wait for a message from the server. It is a guard
// against a hang, never a timing assertion.
const hangGuard = 30 * time.Second

// rawPeer is a client that writes JSON-RPC lines to a server session over
// pipes, as a stdio client does, so it can send what the SDK's own client
// never sends: an initialize asking for 2026-07-28, followed by calls that
// claim 2026-07-28 in their _meta.
type rawPeer struct {
	t    *testing.T
	w    io.WriteCloser
	msgs chan map[string]any
}

// startRawPeer connects a raw peer to server.
func startRawPeer(t *testing.T, server *mcp.Server) *rawPeer {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	ss, err := server.Connect(t.Context(), &mcp.IOTransport{Reader: inR, Writer: outW}, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	p := &rawPeer{t: t, w: inW, msgs: make(chan map[string]any, 64)}
	go func() {
		defer close(p.msgs)
		sc := bufio.NewScanner(outR)
		for sc.Scan() {
			var m map[string]any
			if json.Unmarshal(sc.Bytes(), &m) == nil {
				p.msgs <- m
			}
		}
	}()
	t.Cleanup(func() {
		_ = inW.Close()
		_ = ss.Close()
		_ = outR.Close()
	})
	return p
}

func (p *rawPeer) send(msg string) {
	p.t.Helper()
	if _, err := fmt.Fprintln(p.w, msg); err != nil {
		p.t.Fatalf("send %s: %v", msg, err)
	}
}

// read returns the server's next message.
func (p *rawPeer) read() map[string]any {
	p.t.Helper()
	select {
	case m, ok := <-p.msgs:
		if !ok {
			p.t.Fatal("the server closed the connection")
		}
		return m
	case <-time.After(hangGuard):
		p.t.Fatalf("no message from the server within %s (hang guard)", hangGuard)
	}
	return nil
}

// reply sends a request and returns its response, recording the methods of
// the server's requests read meanwhile (not its notifications), which it
// leaves unanswered.
func (p *rawPeer) reply(id int, method, params string, asked *[]string) map[string]any {
	p.t.Helper()
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q,"params":%s}`, id, method, params))
	for {
		m := p.read()
		requestID, isRequest := m["id"]
		if got, ok := requestID.(float64); ok && int(got) == id && m["method"] == nil {
			return m
		}
		if serverMethod, ok := m["method"].(string); ok && isRequest && asked != nil {
			*asked = append(*asked, serverMethod)
		}
	}
}

// initialize runs the handshake asking for version and returns the version
// the server answered.
func (p *rawPeer) initialize(version string) string {
	p.t.Helper()
	resp := p.reply(1, "initialize", fmt.Sprintf(`{"protocolVersion":%q,"capabilities":{"elicitation":{"form":{}}},"clientInfo":{"name":"raw","version":"1"}}`, version), nil)
	result, _ := resp["result"].(map[string]any)
	negotiated, _ := result["protocolVersion"].(string)
	if negotiated == "" {
		p.t.Fatalf("initialize: %v", resp)
	}
	p.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	return negotiated
}

// newProtocolMeta is the _meta of a request on protocol 2026-07-28 from a
// client that declares form elicitation.
const newProtocolMeta = `{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"raw","version":"1"},"io.modelcontextprotocol/clientCapabilities":{"elicitation":{"form":{}}}}`

// confirmingServer is a server whose tool "act" dispatches a destructive
// action with a 50ms elicitation timeout, with RecordInitialize installed as
// wiring.NewServer installs it, and inner inside it (between it and the SDK's
// own handlers).
func confirmingServer(runs *atomic.Int32, inner ...mcp.Middleware) *mcp.Server {
	spec := destructiveSpec(runs)
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "v"}, nil)
	server.AddReceivingMiddleware(append([]mcp.Middleware{toolutil.RecordInitialize}, inner...)...)
	server.AddTool(&mcp.Tool{Name: "act", InputSchema: map[string]any{"type": "object"}},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return toolutil.Dispatch(ctx, &toolutil.Deps{}, toolutil.Policy{ElicitTimeout: 50 * time.Millisecond}, toolutil.Call{
				Spec: spec, Args: map[string]any{"volumeName": "v"}, Request: req,
			}), nil
		})
	return server
}

// TestDispatch_Elicitation_InitializeAsking20260728_ClaimInMetaStaysBounded
// is the stdio gap go-sdk v1.9.0 (#1266) opened: a client whose initialize
// asked for 2026-07-28 (and was answered 2025-11-25) and whose call then
// claims 2026-07-28 in its _meta. The SDK serves that session as 2025-11-25,
// so an input-required result would be fulfilled by the SDK itself with an
// elicitation/create bounded by nothing but the call; the server asks
// itself instead, and the elicitation timeout ends the unanswered question
// with the confirm: true refusal. Without RecordInitialize (or with roundTrip
// reading the version initialize asked for) the call hangs until the guard.
func TestDispatch_Elicitation_InitializeAsking20260728_ClaimInMetaStaysBounded(t *testing.T) {
	var runs atomic.Int32
	p := startRawPeer(t, confirmingServer(&runs))
	if got := p.initialize(protocolMRTR); got != protocolLegacy {
		t.Fatalf("initialize asking for %s negotiated %s, want %s: the SDK's negotiation changed, and with it the premise of this test; "+
			"reread D22 and negotiatedVersion before changing it", protocolMRTR, got, protocolLegacy)
	}
	var asked []string
	resp := p.reply(2, "tools/call", `{"name":"act","arguments":{},"_meta":`+newProtocolMeta+`}`, &asked)
	res, _ := resp["result"].(map[string]any)
	raw, err := json.Marshal(res["content"])
	if err != nil {
		t.Fatal(err)
	}
	if res["isError"] != true || !strings.Contains(string(raw), "Repeat the call with confirm: true") ||
		!strings.Contains(string(raw), "did not answer within 50ms") || res["resultType"] == "input_required" {
		t.Fatalf("the unanswered call returned %v", resp)
	}
	if len(asked) != 1 || asked[0] != "elicitation/create" || runs.Load() != 0 {
		t.Fatalf("server requests %v, runs %d; want one elicitation/create and no run", asked, runs.Load())
	}
}

// TestDispatch_Elicitation_DiscoverAfterInitialize_UsesTheResult pins the
// other way a session's version changes: a server/discover on 2026-07-28
// after initialize replaces what initialize left, and the SDK then serves
// the session as 2026-07-28 and refuses elicitation/create on it. A call
// claiming 2026-07-28 gets the question in an input-required result, which
// the SDK hands to the client; asked with elicitation/create, it would fail.
func TestDispatch_Elicitation_DiscoverAfterInitialize_UsesTheResult(t *testing.T) {
	for _, asked := range []string{protocolLegacy, protocolMRTR} {
		t.Run("initialize asking "+asked, func(t *testing.T) {
			var runs atomic.Int32
			p := startRawPeer(t, confirmingServer(&runs))
			p.initialize(asked)
			if d := p.reply(2, "server/discover", `{"_meta":`+newProtocolMeta+`}`, nil); d["error"] != nil {
				t.Fatalf("server/discover: %v", d)
			}
			var requests []string
			resp := p.reply(3, "tools/call", `{"name":"act","arguments":{},"_meta":`+newProtocolMeta+`}`, &requests)
			res, _ := resp["result"].(map[string]any)
			inputs, _ := res["inputRequests"].(map[string]any)
			if res["resultType"] != "input_required" || inputs["arcane_confirm"] == nil || res["requestState"] == "" {
				t.Fatalf("the call returned %v, want the question in an input-required result", resp)
			}
			if len(requests) != 0 || runs.Load() != 0 {
				t.Fatalf("server requests %v, runs %d; want none", requests, runs.Load())
			}
		})
	}
}

// TestDispatch_Elicitation_DiscoverDuringInitialize_UsesTheResult forces the
// interleaving calls served concurrently allow: a server/discover sent just
// before initialize replaces the session's parameters after initialize
// stored its own and before RecordInitialize records them. The SDK then
// serves the session as 2026-07-28 (discover's version), so a call claiming
// 2026-07-28 must get the question in an input-required result. Recording
// the session's InitializeParams instead of the initialize request's own
// would pair discover's parameters with initialize's 2025-11-25: the server
// would ask with elicitation/create, which the SDK refuses on that session,
// and the call would end in the confirm: true refusal.
func TestDispatch_Elicitation_DiscoverDuringInitialize_UsesTheResult(t *testing.T) {
	var runs atomic.Int32
	initialized, discovered := make(chan struct{}), make(chan struct{})
	interleave := func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			switch method {
			case "server/discover":
				select {
				case <-initialized:
				case <-time.After(hangGuard):
					t.Error("initialize never ran (hang guard)")
				}
				defer close(discovered)
				return next(ctx, method, req)
			case "initialize":
				res, err := next(ctx, method, req)
				close(initialized)
				select {
				case <-discovered:
				case <-time.After(hangGuard):
					t.Error("server/discover never ran (hang guard)")
				}
				return res, err
			}
			return next(ctx, method, req)
		}
	}
	p := startRawPeer(t, confirmingServer(&runs, interleave))
	p.send(`{"jsonrpc":"2.0","id":2,"method":"server/discover","params":{"_meta":` + newProtocolMeta + `}}`)
	p.send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{"elicitation":{"form":{}}},"clientInfo":{"name":"raw","version":"1"}}}`)
	for answered := map[float64]bool{}; len(answered) < 2; {
		m := p.read()
		if id, ok := m["id"].(float64); ok && m["method"] == nil {
			if m["error"] != nil {
				t.Fatalf("request %v failed: %v", id, m)
			}
			answered[id] = true
		}
	}
	p.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	var requests []string
	resp := p.reply(3, "tools/call", `{"name":"act","arguments":{},"_meta":`+newProtocolMeta+`}`, &requests)
	res, _ := resp["result"].(map[string]any)
	if res["resultType"] != "input_required" || len(requests) != 0 || runs.Load() != 0 {
		t.Fatalf("the call returned %v (server requests %v, runs %d), want the question in an input-required result", resp, requests, runs.Load())
	}
}
