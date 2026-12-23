// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build httpe2e

package httpe2e

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// TestSession_Lifecycle walks one session through the Streamable HTTP
// exchange with plain requests: initialize opens it and names it in
// Mcp-Session-Id, calls on it reach Arcane, GET opens its event stream,
// DELETE ends it, and the ended session is then unknown (404).
func TestSession_Lifecycle(t *testing.T) {
	f := fake(t)
	p := start(t, config(f))

	r := do(t, http.MethodPost, p.URL, initBody(), nil)
	id := r.Header.Get("Mcp-Session-Id")
	if r.Status != http.StatusOK || id == "" {
		t.Fatalf("initialize: %d, session %q, %s", r.Status, id, r.Body)
	}
	res := r.result()
	info, _ := res["serverInfo"].(map[string]any)
	if res["protocolVersion"] != protocolVersion || info["name"] != "arcane-mcp" {
		t.Errorf("initialize result = %v", res)
	}
	h := withSession(nil, id)
	expectStatus(t, do(t, http.MethodPost, p.URL, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, h), http.StatusAccepted, "notifications/initialized")

	r = do(t, http.MethodPost, p.URL, listCall(2, "env-1"), h)
	if r.Status != http.StatusOK || len(r.Messages) != 1 || r.Messages[0]["id"] != float64(2) {
		t.Fatalf("tools/call: %d %s", r.Status, r.Body)
	}
	if call := r.result(); call == nil || call["isError"] == true {
		t.Fatalf("container.list over HTTP: %s", r.Body)
	}
	reqs := f.Requests()
	if len(reqs) != 1 || reqs[0].Path != "/api/agents/env-1/containers" || reqs[0].APIKey != testKey {
		t.Errorf("Arcane saw %+v", reqs)
	}

	t.Run("event-stream", func(t *testing.T) { checkEventStream(t, p.URL, id) })

	expectStatus(t, do(t, http.MethodDelete, p.URL, "", h), http.StatusNoContent, "DELETE")
	expectStatus(t, do(t, http.MethodPost, p.URL, listCall(3, ""), h), http.StatusNotFound, "a call on a deleted session")
	expectStatus(t, do(t, http.MethodDelete, p.URL, "", h), http.StatusNotFound, "a second DELETE")
	if n := len(f.Requests()); n != 1 {
		t.Errorf("Arcane saw %d requests, want 1", n)
	}
}

// expectStatus fails unless r has status want.
func expectStatus(t *testing.T, r reply, want int, what string) {
	t.Helper()
	if r.Status != want {
		t.Errorf("%s: %d %q, want %d", what, r.Status, r.Body, want)
	}
}

// checkEventStream opens the session's GET event stream.
func checkEventStream(t *testing.T, url, id string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Mcp-Session-Id", id)
	req.Header.Set("MCP-Protocol-Version", protocolVersion)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Errorf("GET on the session: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
}

// TestSession_SDKClientOnEverySurface connects the SDK's own Streamable
// HTTP client to each surface: the tool list matches the catalog, a call
// round-trips, and the manifest resource answers.
func TestSession_SDKClientOnEverySurface(t *testing.T) {
	f := fake(t)
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"dynamic": 2, "meta": len(cat.Domains()), "individual": cat.Len()}
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(t *testing.T) {
			cfg := config(f)
			cfg.Surface = surface
			p := start(t, cfg)
			rc := connect(t, p, surface, nil)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			n := 0
			for _, listErr := range rc.Session.Tools(ctx, nil) {
				if listErr != nil {
					t.Fatal(listErr)
				}
				n++
			}
			if n != want[surface] {
				t.Errorf("%d tools, the catalog predicts %d", n, want[surface])
			}
			res, callErr := rc.Call(ctx, "container.list", nil, false)
			if callErr != nil || res.IsError {
				t.Fatalf("container.list: %v %+v", callErr, res)
			}
			if items, _ := res.Data["items"].([]any); len(items) != 2 {
				t.Errorf("container.list: %s", res.Text)
			}
			rr, readErr := rc.Session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "arcane://tools/container.list"})
			if readErr != nil || len(rr.Contents) != 1 || !strings.Contains(rr.Contents[0].Text, `"container.list"`) {
				t.Errorf("arcane://tools/container.list: %v %+v", readErr, rr)
			}
		})
	}
}

// TestSession_DestructiveAndSafeModeOverHTTP checks the confirm envelope and
// safe mode through the HTTP transport.
func TestSession_DestructiveAndSafeModeOverHTTP(t *testing.T) {
	f := fake(t)
	t.Run("confirm", func(t *testing.T) {
		p := start(t, config(f))
		rc := connect(t, p, "dynamic", nil)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		before := len(f.Requests())
		res, err := rc.Call(ctx, "container.delete", map[string]any{"containerId": "c1"}, false)
		if err != nil || !res.IsError || len(f.Requests()) != before {
			t.Errorf("unconfirmed delete: %v %+v (Arcane requests %d → %d)", err, res, before, len(f.Requests()))
		}
		res, err = rc.Call(ctx, "container.delete", map[string]any{"containerId": "c1"}, true)
		if err != nil || res.IsError {
			t.Fatalf("confirmed delete: %v %+v", err, res)
		}
		if last := f.Requests()[len(f.Requests())-1]; last.Method != http.MethodDelete {
			t.Errorf("Arcane saw %+v, want the DELETE", last)
		}
	})
	t.Run("safe-mode", func(t *testing.T) {
		p := start(t, config(f), "--safe-mode")
		rc := connect(t, p, "dynamic", nil)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		before := len(f.Requests())
		res, err := rc.Call(ctx, "container.delete", map[string]any{"containerId": "c1"}, true)
		if err != nil || !res.IsError || res.Data != nil || !strings.Contains(res.Text, "**NOT EXECUTED.**") || len(f.Requests()) != before {
			t.Errorf("safe-mode delete: %v %+v", err, res)
		}
	})
}

// TestHTTP_StartsFromEnvironmentWithoutCredentials checks that
// ARCANE_MCP_HTTP_ADDR selects HTTP like --http does, and that HTTP mode
// starts without any Arcane credential: each client may bring its own key.
func TestHTTP_StartsFromEnvironmentWithoutCredentials(t *testing.T) {
	f := fake(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	addr, err := harness.FreeAddr(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// With ARCANE_MCP_HTTP_ADDR set StartHTTP passes no --http, and no
	// ARCANE_API_KEY nor username is configured.
	cfg := harness.ServerConfig{ArcaneURL: f.URL, Extra: map[string]string{"ARCANE_MCP_HTTP_ADDR": addr}}
	p, err := harness.StartHTTP(ctx, binary, t.TempDir(), cfg)
	if err != nil {
		t.Fatalf("HTTP mode without credentials did not start: %v", err)
	}
	t.Cleanup(func() {
		if stopErr := p.Stop(15 * time.Second); stopErr != nil {
			t.Error(stopErr)
		}
	})
	if !strings.Contains(p.Stderr(), `msg="serving Streamable HTTP"`) {
		t.Errorf("no serving line on stderr:\n%s", p.Stderr())
	}
	// No token: the trusted-network warning, but not the DNS-rebinding one,
	// which the SDK's own Host check makes moot on a loopback listener.
	if logs := p.Stderr(); !strings.Contains(logs, "trusted network") || strings.Contains(logs, "DNS rebinding") {
		t.Errorf("startup warnings on a loopback listener without a token:\n%s", logs)
	}
}
