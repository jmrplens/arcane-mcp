// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build httpe2e

package httpe2e

import (
	"net/http"
	"strings"
	"testing"
)

// TestDepth_DeepBodyRefusedAfterAuthentication: the real binary refuses a
// POST nesting JSON past 100 levels with 400 and -40000, its id kept, once
// the caller is authenticated; without the token it is the 401, and the
// session goes on.
func TestDepth_DeepBodyRefusedAfterAuthentication(t *testing.T) {
	f := fake(t)
	cfg := config(f)
	cfg.HTTPToken = "depth-token"
	p := start(t, cfg)
	deep := request(7, "tools/call", `{"name":"arcane_find_action","arguments":{"x":`+strings.Repeat("[", 98)+strings.Repeat("]", 98)+`}}`)
	if r := do(t, http.MethodPost, p.URL, deep, nil); r.Status != http.StatusUnauthorized {
		t.Fatalf("without the token: %d %q", r.Status, r.Body)
	}
	auth := map[string]string{"Authorization": "Bearer depth-token"}
	h := withSession(auth, session(t, p, auth))
	r := do(t, http.MethodPost, p.URL, deep, h)
	if r.Status != http.StatusBadRequest || r.errorCode() != -40000 || r.Messages[0]["id"] != float64(7) {
		t.Fatalf("deep call: %d %q", r.Status, r.Body)
	}
	if ok := do(t, http.MethodPost, p.URL, request(8, "ping", ""), h); ok.Status != http.StatusOK || ok.result() == nil {
		t.Fatalf("ping after the refusal: %d %q", ok.Status, ok.Body)
	}
}
