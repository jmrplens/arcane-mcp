// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build stdioe2e

package stdioe2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// elicitWait bounds each message of the elicitation exchange.
const elicitWait = 20 * time.Second

// TestStdio_ElicitationConfirmsDestructiveActions drives the binary as a
// client that declared form elicitation (protocol 2025-11-25): a destructive
// call without confirm makes the server ask the user through
// elicitation/create; decline leaves Arcane untouched with a non-error
// result, accept runs the action, and each call leaves an audit record on
// stderr.
func TestStdio_ElicitationConfirmsDestructiveActions(t *testing.T) {
	f := fake(t)
	s := startRaw(t, t.TempDir(), config(f))
	resp := s.call(t, 1, "initialize", `{"protocolVersion":"2025-11-25","capabilities":{"elicitation":{"form":{}}},"clientInfo":{"name":"stdioe2e","version":"1"}}`)
	if resp["error"] != nil {
		t.Fatalf("initialize: %v", resp)
	}
	s.send(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)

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
		t.Run(tt.answer, func(t *testing.T) {
			res := s.deleteAnswering(t, 10+i, tt.answer)
			raw, err := json.Marshal(res["content"])
			if err != nil {
				t.Fatal(err)
			}
			if res["isError"] == true || !strings.Contains(string(raw), tt.wantText) {
				t.Fatalf("result = %v", res)
			}
			if n := deletes(f); n != tt.wantCalls {
				t.Fatalf("DELETE reached Arcane %d times, want %d: %+v", n, tt.wantCalls, f.Requests())
			}
			waitForStderr(t, s.stderr.String, tt.wantAudit, 5*time.Second)
		})
	}
	logs := s.stderr.String()
	if !strings.Contains(logs, `msg="tool call" surface=dynamic tool=arcane_execute_action action=container.delete`) || strings.Contains(logs, testKey) {
		t.Errorf("audit records missing or carrying the key:\n%s", logs)
	}
	s.closeStdin(t)
	if code := s.wait(t); code != 0 {
		t.Errorf("exit code %d; stderr:\n%s", code, logs)
	}
}

// deleteAnswering calls container.delete without confirm as request id,
// answers the elicitation the server sends with answer, and returns the
// call's result.
func (s *rawSession) deleteAnswering(t *testing.T, id int, answer string) map[string]any {
	t.Helper()
	s.send(t, request(id, "tools/call", `{"name":"arcane_execute_action","arguments":{"action":"container.delete","params":{"containerId":"c9"}}}`))
	ask := s.read(t, elicitWait)
	params, _ := ask["params"].(map[string]any)
	msg, _ := params["message"].(string)
	if ask["method"] != "elicitation/create" || !strings.Contains(msg, "container.delete") || !strings.Contains(msg, `containerId="c9"`) {
		t.Fatalf("expected an elicitation naming the action and its target, got %v", ask)
	}
	askID, err := json.Marshal(ask["id"])
	if err != nil {
		t.Fatal(err)
	}
	s.send(t, fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"action":%q}}`, askID, answer))
	for {
		reply := s.read(t, elicitWait)
		if got, ok := reply["id"].(float64); !ok || int(got) != id {
			continue
		}
		res, _ := reply["result"].(map[string]any)
		if res == nil {
			t.Fatalf("call answered %v", reply)
		}
		return res
	}
}

// deletes counts the DELETE requests the fake received.
func deletes(f *harness.FakeArcane) int {
	n := 0
	for _, r := range arcaneCalls(f) {
		if r.Method == http.MethodDelete {
			n++
		}
	}
	return n
}
