// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build httpe2e

package httpe2e

import (
	"net/http"
	"testing"
)

// TestHTTP_ElicitationMRTR_ClaimInMetaOnAnInitializedSession is the HTTP side
// of the gap go-sdk v1.9.0 (#1266) opened on stdio (D22): a client whose
// initialize asked for 2026-07-28 (and was answered 2025-11-25) and whose
// destructive call then claims 2026-07-28 in its _meta. On a stateful server
// the SDK refuses that call before any handler runs (-32022), so no
// input-required result can be fulfilled by the SDK with an unbounded
// elicitation/create; the session itself stays usable. A stateless server has
// no initialized session to make the claim on: every POST stands alone, and a
// 2026-07-28 one is served as 2026-07-28 (TestStateless_DestructiveConfirmation).
// This pins the SDK's refusal: were it lifted, the call would reach
// roundTrip, which follows the version initialize recorded and asks with
// elicitation/create within the elicitation timeout, as on stdio
// (test/e2e/stdio TestStdio_ElicitationMRTR_ClaimInMetaStaysBounded).
func TestHTTP_ElicitationMRTR_ClaimInMetaOnAnInitializedSession(t *testing.T) {
	f := fake(t)
	cfg := config(f)
	cfg.Extra = map[string]string{"ARCANE_MCP_ELICITATION_TIMEOUT": "1s"}
	p := start(t, cfg)
	init := do(t, http.MethodPost, p.URL,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2026-07-28","capabilities":{"elicitation":{"form":{}}},"clientInfo":{"name":"httpe2e","version":"1"}}}`, nil)
	id := init.Header.Get("Mcp-Session-Id")
	if init.Status != http.StatusOK || id == "" || init.result()["protocolVersion"] != protocolVersion {
		t.Fatalf("initialize asking for 2026-07-28: %d %q (session %q), want %s negotiated", init.Status, init.Body, id, protocolVersion)
	}
	h := withSession(nil, id)
	if ack := do(t, http.MethodPost, p.URL, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, h); ack.Status != http.StatusAccepted {
		t.Fatalf("notifications/initialized: %d %q", ack.Status, ack.Body)
	}
	const meta = `{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"httpe2e","version":"1"},"io.modelcontextprotocol/clientCapabilities":{"elicitation":{"form":{}}}}`
	call := request(2, "tools/call", `{"name":"arcane_execute_action","arguments":{"action":"container.delete","params":{"containerId":"c9"}},"_meta":`+meta+`}`)
	for _, header := range []string{"2026-07-28", protocolVersion} {
		t.Run("header "+header, func(t *testing.T) {
			hh := withSession(map[string]string{"MCP-Protocol-Version": header}, id)
			r := do(t, http.MethodPost, p.URL, call, hh)
			if r.Status != http.StatusBadRequest || r.errorCode() != -32022 {
				t.Fatalf("the call claiming 2026-07-28 answered %d %q, want the SDK's -32022 refusal", r.Status, r.Body)
			}
		})
	}
	if n := fakeDeletes(f); n != 0 {
		t.Fatalf("DELETE reached Arcane %d times: %+v", n, f.Requests())
	}
	if r := do(t, http.MethodPost, p.URL, listCall(3, ""), h); r.Status != http.StatusOK || r.result() == nil {
		t.Fatalf("the session after the refused claim: %d %q", r.Status, r.Body)
	}
}
