// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// vendoredSpec parses the vendored OpenAPI document once per test binary.
var vendoredSpec = sync.OnceValues(func() (*openapi.Spec, error) { return openapi.Parse(api.OpenAPI) })

// opSpec returns an ActionSpec backed by a real Arcane operation.
func opSpec(t *testing.T, operationID string) *toolutil.ActionSpec {
	t.Helper()
	specDoc, err := vendoredSpec()
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	op, ok := specDoc.Operation(operationID)
	if !ok {
		t.Fatalf("operation %q not in the vendored spec", operationID)
	}
	return &toolutil.ActionSpec{
		ID: "test." + strings.ReplaceAll(operationID, "-", "_"), Domain: "test", Action: strings.ReplaceAll(operationID, "-", "_"),
		OperationID: operationID, Method: op.Method, Path: op.Path,
		Title: op.Summary, Description: op.Summary,
		Mutating:  op.Method != http.MethodGet && op.Method != http.MethodHead,
		Operation: op, InputSchema: op.InputSchema(),
	}
}

// syntheticSpec wraps a hand-built operation, for binding shapes the vendored
// spec does not contain.
func syntheticSpec(op *openapi.Operation) *toolutil.ActionSpec {
	return &toolutil.ActionSpec{
		ID: "test.synthetic", Domain: "test", Action: "synthetic", OperationID: op.ID,
		Title: "Synthetic", Description: "Synthetic operation.", Operation: op,
		InputSchema: map[string]any{"type": "object"},
	}
}

// arcaneServer is an httptest Arcane whose handler is h; it records the last
// request.
type arcaneServer struct {
	srv  *httptest.Server
	mu   sync.Mutex
	hits int
	last *http.Request
	body string
}

func newArcaneServer(t *testing.T, h http.HandlerFunc) (*arcaneServer, *toolutil.Deps) {
	t.Helper()
	s := &arcaneServer{}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.hits++
		s.last = r.Clone(r.Context())
		s.body = string(b)
		s.mu.Unlock()
		h(w, r)
	}))
	t.Cleanup(s.srv.Close)
	c, err := arcane.New(arcane.Options{BaseURL: s.srv.URL, APIKey: "k"})
	if err != nil {
		t.Fatalf("arcane.New: %v", err)
	}
	return s, &toolutil.Deps{Client: c, EnvironmentID: "0"}
}

func (s *arcaneServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits
}

func jsonHandler(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}
