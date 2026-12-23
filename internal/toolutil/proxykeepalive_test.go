// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Arcane v2.17.2 fixed its environment proxy (getarcaneapp/arcane#4592), so
// requests with a body to a remote environment keep their connection like
// every other request: the Connection: close workaround of D43 is gone and
// must not come back by accident.
func TestRequests_BodyToRemoteEnvironment_KeepTheConnection(t *testing.T) {
	stream := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/x-json-stream")
		_, _ = io.WriteString(w, "{\"type\":\"activity\",\"activityId\":\"a1\"}\n{\"done\":true}\n")
	}
	tests := []struct {
		name string
		run  func(t *testing.T, deps *toolutil.Deps) error
	}{
		{"ExecuteREST with a JSON answer", func(t *testing.T, deps *toolutil.Deps) error {
			t.Helper()
			_, err := toolutil.ExecuteREST(context.Background(), deps, opSpec(t, "create-volume"), map[string]any{"environmentId": "e7", "name": "v"})
			return err
		}},
		{"ExecuteREST on a streamed pull", func(t *testing.T, deps *toolutil.Deps) error {
			t.Helper()
			_, err := toolutil.ExecuteREST(context.Background(), deps, opSpec(t, "pull-image"), map[string]any{"environmentId": "e7", "imageName": "busybox", "tag": "1.37"})
			return err
		}},
		{"RequestHandler", func(_ *testing.T, deps *toolutil.Deps) error {
			h := toolutil.RequestHandler(func(*toolutil.Deps, map[string]any) (arcane.Request, error) {
				return arcane.Request{Method: http.MethodPost, Path: "/agents/e7/images/pull", Body: []byte(`{"imageName":"busybox"}`), ContentType: "application/json"}, nil
			})
			_, err := h(context.Background(), deps, nil, nil)
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, deps := newArcaneServer(t, stream)
			if err := tt.run(t, deps); err != nil {
				t.Fatalf("call: %v", err)
			}
			srv.mu.Lock()
			defer srv.mu.Unlock()
			if srv.last.Close {
				t.Fatal("Connection: close sent on a request with a body to a remote environment")
			}
		})
	}
}
