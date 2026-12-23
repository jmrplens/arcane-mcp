// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build httpe2e

package httpe2e

import (
	"net/http"
	"strings"
	"testing"
)

// TestServerCard_ServedRevalidatedAndRateLimited: the real binary serves the
// SEP-2127 card at /mcp/server-card without a credential, answers a
// revalidation with 304, and refuses an address past its bucket with 429.
func TestServerCard_ServedRevalidatedAndRateLimited(t *testing.T) {
	f := fake(t)
	cfg := config(f)
	cfg.HTTPToken = "card-token"
	p := start(t, cfg, "--http-discovery-rate-limit-rps", "0.01", "--http-discovery-rate-limit-burst", "2")
	url := p.Base + "/mcp/server-card"
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "application/mcp-server-card+json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	etag := resp.Header.Get("ETag")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/mcp-server-card+json" || etag == "" {
		t.Fatalf("card: %d %v", resp.StatusCode, resp.Header)
	}
	req.Header.Set("If-None-Match", etag)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotModified {
		t.Fatalf("revalidation: %d", resp.StatusCode)
	}
	r := do(t, http.MethodGet, url, "", nil)
	if r.Status != http.StatusTooManyRequests || r.errorCode() != -42900 || !strings.Contains(r.Body, "DISCOVERY_RATE_LIMIT") {
		t.Fatalf("third request: %d %q", r.Status, r.Body)
	}
	if len(f.Requests()) != 0 {
		t.Errorf("the card reached Arcane (%d requests)", len(f.Requests()))
	}
}
