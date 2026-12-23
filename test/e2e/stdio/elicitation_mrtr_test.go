// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build stdioe2e

// elicitation_mrtr_test.go pins how the binary asks for confirmation on stdio
// when the client's initialize asks for protocol 2026-07-28.
//
// The initialize handshake never negotiates 2026-07-28 (that protocol
// deprecates initialize), so such a client is answered 2025-11-25. Since
// go-sdk v1.9.0 (#1266) the SDK decides by that negotiated version whether an
// input-required result goes to the client or is fulfilled by the SDK itself
// with elicitation/create. go-sdk v1.8.0 decided by the version the client
// declared, and the binary answered input_required here; roundTrip in
// internal/toolutil/elicit.go now follows the negotiated version (D22), so
// the binary asks with elicitation/create itself, within its elicitation
// timeout, as for any 2025-11-25 client. It does so even when the client's
// calls then claim 2026-07-28 in their _meta: the version initialize
// settled on is recorded per session (toolutil.RecordInitialize), so such a
// claim cannot hand the question to the SDK, which would ask it outside the
// timeout.
package stdioe2e

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// mrtrInitialize is an initialize asking for 2026-07-28 from a client that
// declares form elicitation.
const mrtrInitialize = `{"protocolVersion":"2026-07-28","capabilities":{"elicitation":{"form":{}}},"clientInfo":{"name":"stdioe2e","version":"1"}}`

// initializeAsking20260728 runs the handshake with mrtrInitialize and checks
// the premise of these tests: the session is negotiated down to 2025-11-25.
func (s *rawSession) initializeAsking20260728(t *testing.T) {
	t.Helper()
	resp := s.call(t, 1, "initialize", mrtrInitialize)
	if resp["error"] != nil {
		t.Fatalf("initialize: %v", resp)
	}
	result, _ := resp["result"].(map[string]any)
	if negotiated := result["protocolVersion"]; negotiated != "2025-11-25" {
		t.Fatalf("initialize asking for 2026-07-28 negotiated %v, want 2025-11-25: the SDK's version negotiation changed, and with it "+
			"the premise of this test (a client negotiated down by initialize). Reread D22 in docs/decisions.md and roundTrip in "+
			"internal/toolutil/elicit.go against the new negotiation before changing this test.", negotiated)
	}
	s.send(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
}

// TestStdio_ElicitationMRTR_InitializeAsking20260728_AsksWithElicitationCreate
// drives the binary as a client whose initialize asks for 2026-07-28 and
// declares form elicitation: a destructive call without confirm is asked
// through elicitation/create, decline leaves Arcane untouched, accept runs
// the action, and no input-required result is ever produced (no audit record
// with outcome=pending: the SDK did not fulfill one in the binary's place).
func TestStdio_ElicitationMRTR_InitializeAsking20260728_AsksWithElicitationCreate(t *testing.T) {
	f := fake(t)
	s := startRaw(t, t.TempDir(), config(f))
	s.initializeAsking20260728(t)

	tests := []struct {
		answer    string
		wantText  string
		wantCalls int
		wantAudit string
	}{
		{"decline", "The user declined to run container.delete", 0, "outcome=declined reason=decline"},
		{"accept", "c9", 1, "outcome=ok confirmed=user"},
	}
	for i, tt := range tests {
		ok := t.Run(tt.answer, func(t *testing.T) {
			res := s.deleteAnswering(t, 10+i, tt.answer)
			raw, err := json.Marshal(res["content"])
			if err != nil {
				t.Fatal(err)
			}
			if res["resultType"] == "input_required" || res["isError"] == true || !strings.Contains(string(raw), tt.wantText) {
				t.Fatalf("the call answered by %q returned %v", tt.answer, res)
			}
			if n := deletes(f); n != tt.wantCalls {
				t.Fatalf("DELETE reached Arcane %d times, want %d: %+v", n, tt.wantCalls, f.Requests())
			}
			waitForStderr(t, s.stderr.String, tt.wantAudit, elicitWait)
		})
		if !ok {
			t.FailNow()
		}
	}
	if logs := s.stderr.String(); strings.Contains(logs, "outcome=pending") {
		t.Errorf("an input-required result was produced on a session negotiated at 2025-11-25 (roundTrip reads the declared version "+
			"again?), so the SDK asked in the binary's place, outside its elicitation timeout:\n%s", logs)
	}
	s.closeStdin(t)
	if code := s.wait(t); code != 0 {
		t.Errorf("exit code %d; stderr:\n%s", code, s.stderr.String())
	}
}

// TestStdio_ElicitationMRTR_InitializeAsking20260728_TimeoutBoundsTheQuestion
// leaves the question unanswered: the binary's elicitation timeout ends the
// wait and the call is refused without reaching Arcane. Were the question
// asked by the SDK on the binary's behalf, nothing but the call itself would
// bound it.
func TestStdio_ElicitationMRTR_InitializeAsking20260728_TimeoutBoundsTheQuestion(t *testing.T) {
	f := fake(t)
	cfg := config(f)
	cfg.Extra = map[string]string{"ARCANE_MCP_ELICITATION_TIMEOUT": "1s"}
	s := startRaw(t, t.TempDir(), cfg)
	s.initializeAsking20260728(t)

	s.send(t, request(10, "tools/call", `{"name":"arcane_execute_action","arguments":{"action":"container.delete","params":{"containerId":"c9"}}}`))
	if ask := s.read(t, elicitWait); ask["method"] != "elicitation/create" {
		t.Fatalf("expected an elicitation/create, got %v", ask)
	}
	start := time.Now()
	for {
		reply := s.read(t, elicitWait)
		if got, ok := reply["id"].(float64); !ok || int(got) != 10 {
			continue
		}
		res, _ := reply["result"].(map[string]any)
		raw, err := json.Marshal(res["content"])
		if err != nil {
			t.Fatal(err)
		}
		if res["isError"] != true || !strings.Contains(string(raw), "did not answer within 1s") {
			t.Fatalf("the unanswered call returned %v", reply)
		}
		break
	}
	if waited := time.Since(start); waited > 15*time.Second {
		t.Errorf("the refusal took %s, far past the 1s elicitation timeout", waited)
	}
	if n := deletes(f); n != 0 {
		t.Fatalf("DELETE reached Arcane %d times: %+v", n, f.Requests())
	}
	s.closeStdin(t)
	if code := s.wait(t); code != 0 {
		t.Errorf("exit code %d; stderr:\n%s", code, s.stderr.String())
	}
}

// TestStdio_ElicitationMRTR_ClaimInMetaStaysBounded is the gap go-sdk v1.9.0
// (#1266) opened on stdio: after an initialize asking for 2026-07-28 (and
// answered 2025-11-25), a destructive call claiming 2026-07-28 in its _meta.
// The binary asks with elicitation/create itself and its elicitation timeout
// ends the unanswered question with the confirm: true refusal. Had it
// answered input_required (audit outcome=pending), the SDK would have asked
// in its place with nothing but the call to bound the wait, and the call
// would hang until the client answered or cancelled.
func TestStdio_ElicitationMRTR_ClaimInMetaStaysBounded(t *testing.T) {
	f := fake(t)
	cfg := config(f)
	cfg.Extra = map[string]string{"ARCANE_MCP_ELICITATION_TIMEOUT": "1s"}
	s := startRaw(t, t.TempDir(), cfg)
	s.initializeAsking20260728(t)

	const meta = `{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"stdioe2e","version":"1"},"io.modelcontextprotocol/clientCapabilities":{"elicitation":{"form":{}}}}`
	s.send(t, request(10, "tools/call", `{"name":"arcane_execute_action","arguments":{"action":"container.delete","params":{"containerId":"c9"}},"_meta":`+meta+`}`))
	asked := 0
	for {
		msg := s.read(t, elicitWait)
		if msg["method"] == "elicitation/create" && msg["id"] != nil {
			asked++
			continue
		}
		if got, ok := msg["id"].(float64); !ok || int(got) != 10 {
			continue
		}
		res, _ := msg["result"].(map[string]any)
		raw, err := json.Marshal(res["content"])
		if err != nil {
			t.Fatal(err)
		}
		if res["isError"] != true || res["resultType"] == "input_required" || !strings.Contains(string(raw), "did not answer within 1s") {
			t.Fatalf("the unanswered call returned %v", msg)
		}
		break
	}
	if asked != 1 {
		t.Errorf("the binary sent %d elicitation/create requests, want 1", asked)
	}
	if n := deletes(f); n != 0 {
		t.Fatalf("DELETE reached Arcane %d times: %+v", n, f.Requests())
	}
	waitForStderr(t, s.stderr.String, "outcome=refused reason=elicitation_failed", elicitWait)
	if logs := s.stderr.String(); strings.Contains(logs, "outcome=pending") {
		t.Errorf("an input-required result was produced on a session initialize negotiated at 2025-11-25, so the SDK asked "+
			"in the binary's place, outside its elicitation timeout:\n%s", logs)
	}
	s.closeStdin(t)
	if code := s.wait(t); code != 0 {
		t.Errorf("exit code %d; stderr:\n%s", code, s.stderr.String())
	}
}
