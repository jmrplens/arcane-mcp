// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcane

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// The session's token calls build their URL through checkedURL too: their
// paths are constants today, and the check holds should one ever be built.
func TestTokenCall_DotSegmentPath_RefusedBeforeSending(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	t.Cleanup(srv.Close)
	c, err := New(Options{BaseURL: srv.URL, Username: "u", Password: "p"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err = c.tokenCall(context.Background(), "/auth/%2e%2e/login", []byte(`{}`)); !errors.Is(err, ErrDotSegment) {
		t.Fatalf("err = %v, want ErrDotSegment", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("%d requests reached the server", hits.Load())
	}
}
