// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package surfacecall_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// fakeArcane answers a container list and a container delete, and records
// every request it sees.
func fakeArcane(t *testing.T) (srv *httptest.Server, requests func() []string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/agents/0/containers":
			_, _ = w.Write([]byte(`{"success":true,"data":[{"id":"c1","names":["web"]}],"pagination":{"totalItems":1,"currentPage":1,"totalPages":1}}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/agents/0/containers/c1":
			_, _ = w.Write([]byte(`{"success":true,"data":{"message":"deleted"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"success":false,"error":"no such route"}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), seen...)
	}
}

func setup(t *testing.T, url string) (cat *actioncatalog.Catalog, deps *toolutil.Deps) {
	t.Helper()
	cat, err := wiring.BuildCatalog(wiring.Options{})
	if err != nil {
		t.Fatalf("BuildCatalog: %v", err)
	}
	c, err := arcane.New(arcane.Options{BaseURL: url, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	return cat, &toolutil.Deps{Client: c, EnvironmentID: "0", MaxDownloadBytes: 1 << 20}
}

func TestCall_EverySurface_RunsTheActionAndForwardsConfirm(t *testing.T) {
	srv, seen := fakeArcane(t)
	cat, deps := setup(t, srv.URL)
	if got := strings.Join(surfacecall.Surfaces, ","); got != "dynamic,meta,individual" {
		t.Fatalf("Surfaces = %s", got)
	}
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(t *testing.T) {
			c, err := surfacecall.Connect(t.Context(), surface, cat, deps, toolutil.Policy{})
			if err != nil {
				t.Fatal(err)
			}
			if c.Surface != surface || c.Session == nil {
				t.Fatalf("Caller = %+v", c)
			}
			defer func() {
				if closeErr := c.Close(); closeErr != nil {
					t.Errorf("Close: %v", closeErr)
				}
			}()
			listsContainers(t, c)
			deletesOnlyWithConfirm(t, c, seen)
		})
	}
}

// listsContainers runs a read: nil params are sent as an empty object, and
// the structured content is decoded.
func listsContainers(t *testing.T, c *surfacecall.Caller) {
	t.Helper()
	res, err := c.Call(t.Context(), "container.list", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError || res.Raw == nil || !strings.Contains(res.Text, "web") {
		t.Fatalf("list: error %v, text %q", res.IsError, res.Text)
	}
	if res.Data == nil {
		t.Errorf("list: no structured content decoded: %+v", res.Raw.StructuredContent)
	}
}

// deletesOnlyWithConfirm: without confirm the destructive action is refused
// before anything is sent; with it, the delete reaches Arcane.
func deletesOnlyWithConfirm(t *testing.T, c *surfacecall.Caller, seen func() []string) {
	t.Helper()
	before := len(seen())
	res, err := c.Call(t.Context(), "container.delete", map[string]any{"containerId": "c1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(res.Text, "confirm") {
		t.Fatalf("delete without confirm: error %v, text %q", res.IsError, res.Text)
	}
	if got := seen()[before:]; len(got) != 0 {
		t.Fatalf("delete without confirm sent %v", got)
	}
	res, err = c.Call(t.Context(), "container.delete", map[string]any{"containerId": "c1"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("delete with confirm: %s", res.Text)
	}
	if got := seen()[before:]; len(got) != 1 || got[0] != "DELETE /api/agents/0/containers/c1" {
		t.Fatalf("delete with confirm sent %v", got)
	}
}

func TestCall_Refusals_ReturnErrors(t *testing.T) {
	srv, seen := fakeArcane(t)
	cat, deps := setup(t, srv.URL)
	c, err := surfacecall.Connect(t.Context(), "meta", cat, deps, toolutil.Policy{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.Call(t.Context(), "containerlist", nil, false); err == nil || !strings.Contains(err.Error(), `"containerlist" is not domain.action`) {
		t.Errorf("id without a dot: %v", err)
	}
	c.Surface = "carrier-pigeon"
	if _, err = c.Call(t.Context(), "container.list", nil, false); err == nil || !strings.Contains(err.Error(), `unknown surface "carrier-pigeon"`) {
		t.Errorf("unknown surface: %v", err)
	}
	c.Surface = "meta"
	if err = c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err = c.Call(t.Context(), "container.list", nil, false); err == nil || !strings.Contains(err.Error(), "call arcane_container") {
		t.Errorf("call on a closed session: %v", err)
	}
	if got := seen(); len(got) != 0 {
		t.Errorf("refused calls sent %v", got)
	}
}

func TestConnect_UnknownSurface_ReturnsTheServerError(t *testing.T) {
	cat, deps := setup(t, "http://127.0.0.1:9")
	c, err := surfacecall.Connect(context.Background(), "carrier-pigeon", cat, deps, toolutil.Policy{})
	if err == nil || c != nil || !strings.Contains(err.Error(), `unknown tool surface "carrier-pigeon"`) {
		t.Fatalf("Connect = %v, %v", c, err)
	}
}

func TestConnect_CancelledContext_ReportsTheFailedConnect(t *testing.T) {
	cat, deps := setup(t, "http://127.0.0.1:9")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c, err := surfacecall.Connect(ctx, "dynamic", cat, deps, toolutil.Policy{})
	if err == nil || c != nil || !strings.Contains(err.Error(), "connect") {
		t.Fatalf("Connect on a cancelled context = %v, %v", c, err)
	}
}
