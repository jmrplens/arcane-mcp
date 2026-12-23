// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package upload_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/upload"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// downloadSpec is upload.session_download from the built catalog, with
// its operation attached (the size check runs the generic executor after).
func downloadSpec(t *testing.T) *toolutil.ActionSpec {
	t.Helper()
	cat, err := wiring.BuildCatalog(wiring.Options{})
	if err != nil {
		t.Fatalf("BuildCatalog: %v", err)
	}
	s, ok := cat.Lookup(upload.ActionSessionDownload)
	if !ok {
		t.Fatal("upload.session_download missing")
	}
	return s
}

// archiveFake is a manager holding one project-archive session of size
// bytes that, as Arcane v3.2.0 does, deletes it once a download has sent
// the whole file. getStatus, when not 200, is the answer to reading the
// session (403 for a caller without projects:create).
func archiveFake(t *testing.T, size, getStatus int, downloads *atomic.Int32) *httptest.Server {
	t.Helper()
	var gone atomic.Bool
	const base = "/api/agents/0/uploads/project-archive/3f9a1c7e5b2d8046"
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case gone.Load():
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"success":false,"error":"upload session not found"}`)
		case r.URL.Path == base && getStatus != http.StatusOK:
			w.WriteHeader(getStatus)
			_, _ = io.WriteString(w, `{"success":false,"error":"permission denied"}`)
		case r.URL.Path == base:
			_, _ = fmt.Fprintf(w, `{"success":true,"data":{"id":"3f9a1c7e5b2d8046","kind":"project-archive","size":%d,"complete":true}}`, size)
		case r.URL.Path == base+"/download":
			downloads.Add(1)
			w.Header().Set("Content-Type", "application/gzip")
			w.Header().Set("Content-Disposition", `attachment; filename="web.tar.gz"`)
			_, _ = w.Write([]byte(strings.Repeat("\x1f", size)))
			gone.Store(true)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusTeapot)
		}
	}))
}

func runDownload(t *testing.T, srv *httptest.Server, limit int64) (*toolutil.Result, error) {
	t.Helper()
	c, _ := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
	deps := &toolutil.Deps{Client: c, EnvironmentID: "0", MaxDownloadBytes: limit}
	return downloadSpec(t).Run(context.Background(), deps, map[string]any{"kind": "project-archive", "uploadId": "3f9a1c7e5b2d8046"})
}

// A file over the cap is refused before the download, so the session stays
// (the reviewer's 257-byte archive under a 100-byte cap).
func TestSessionDownload_OverTheCapKeepsTheSession(t *testing.T) {
	var downloads atomic.Int32
	srv := archiveFake(t, 257, http.StatusOK, &downloads)
	defer srv.Close()
	_, err := runDownload(t, srv, 100)
	if err == nil || !strings.Contains(err.Error(), "257 bytes, over ARCANE_MCP_MAX_DOWNLOAD_BYTES (100)") || !strings.Contains(err.Error(), "the session stays") {
		t.Fatalf("err = %v", err)
	}
	if downloads.Load() != 0 {
		t.Fatal("the download was asked for, which consumes the session")
	}
	// The session is still there for a larger cap.
	res, err := runDownload(t, srv, 1000)
	if err != nil || res.Data["bytes"] != 257 || res.Data["truncated"] != false {
		t.Fatalf("second call = %+v, %v", res, err)
	}
}

// A file within the cap (the default one too) is downloaded whole.
func TestSessionDownload_WithinTheCap(t *testing.T) {
	for _, limit := range []int64{257, 0} {
		var downloads atomic.Int32
		srv := archiveFake(t, 257, http.StatusOK, &downloads)
		res, err := runDownload(t, srv, limit)
		srv.Close()
		if err != nil || res.Data["bytes"] != 257 || downloads.Load() != 1 {
			t.Fatalf("limit %d: %+v, %v", limit, res, err)
		}
	}
}

// A caller that may not read the session (projects:export without
// projects:create) still downloads, unchecked, and any other failure to
// read the session is the call's error.
func TestSessionDownload_SessionUnreadable(t *testing.T) {
	var downloads atomic.Int32
	srv := archiveFake(t, 10, http.StatusForbidden, &downloads)
	res, err := runDownload(t, srv, 100)
	srv.Close()
	if err != nil || res.Data["bytes"] != 10 || downloads.Load() != 1 {
		t.Fatalf("403 on the session: %+v, %v", res, err)
	}
	downloads.Store(0)
	srv = archiveFake(t, 10, http.StatusInternalServerError, &downloads)
	defer srv.Close()
	if _, failErr := runDownload(t, srv, 100); failErr == nil || !strings.Contains(failErr.Error(), "500") || downloads.Load() != 0 {
		t.Fatalf("500 on the session: %v, %d downloads", failErr, downloads.Load())
	}
}

// Another kind goes straight to the download, which Arcane refuses with
// 403 before it reads the session (upload/handler.go:171-173 at v3.2.1):
// no size check runs, so a session over the cap cannot hide that 403.
func TestSessionDownload_OtherKindSkipsTheSizeCheck(t *testing.T) {
	var reads, downloads atomic.Int32
	const base = "/api/agents/0/uploads/image/3f9a1c7e5b2d8046"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case base:
			reads.Add(1)
			_, _ = io.WriteString(w, `{"success":true,"data":{"id":"3f9a1c7e5b2d8046","kind":"image","size":999999999,"complete":true}}`)
		case base + "/download":
			downloads.Add(1)
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"title":"Forbidden","status":403,"detail":"permission denied: image uploads cannot be downloaded"}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()
	c, _ := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
	deps := &toolutil.Deps{Client: c, EnvironmentID: "0", MaxDownloadBytes: 100}
	_, err := downloadSpec(t).Run(context.Background(), deps, map[string]any{"kind": "image", "uploadId": "3f9a1c7e5b2d8046"})
	if err == nil || !strings.Contains(err.Error(), "cannot be downloaded") || strings.Contains(err.Error(), "ARCANE_MCP_MAX_DOWNLOAD_BYTES") {
		t.Fatalf("err = %v", err)
	}
	if reads.Load() != 0 || downloads.Load() != 1 {
		t.Fatalf("%d session reads, %d downloads", reads.Load(), downloads.Load())
	}
}

// Arguments that cannot build the request never reach Arcane.
func TestSessionDownload_BadArguments(t *testing.T) {
	_, err := downloadSpec(t).Run(context.Background(), &toolutil.Deps{EnvironmentID: "0"}, map[string]any{"kind": "project-archive", "uploadId": ".."})
	if err == nil {
		t.Fatal("a dot segment was accepted")
	}
}
