// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/netfixture"
)

// fakeArcane serves /api/openapi.json and /api/version with the given
// bodies; an empty body answers 500.
func fakeArcane(t *testing.T, spec, version string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body string
		switch r.URL.Path {
		case "/api/openapi.json":
			body = spec
		case "/api/version":
			body = version
		}
		if body == "" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// truncatingArcane promises a longer spec than it sends, so reading the
// body fails after a 200.
func truncatingArcane(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "4096")
		_, _ = io.WriteString(w, `{"paths":`)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestRun_VendorsNormalisedSpecAndVersion(t *testing.T) {
	tests := []struct {
		name    string
		version string
		suffix  string
	}{
		{"enveloped version", `{"success":true,"data":{"currentVersion":"v2.16.1"}}`, "/api/"},
		{"bare version", `{"currentVersion":"v2.16.1"}`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := fakeArcane(t, `{"openapi":"3.1.0","servers":[{"url":"http://x/api"}],"paths":{}}`, tt.version)
			out := t.TempDir()
			var w bytes.Buffer
			if err := run(context.Background(), &w, srv.URL+tt.suffix, out); err != nil {
				t.Fatalf("run: %v", err)
			}
			raw, err := os.ReadFile(filepath.Join(out, "arcane.openapi.json"))
			if err != nil {
				t.Fatal(err)
			}
			var doc map[string]any
			if err = json.Unmarshal(raw, &doc); err != nil {
				t.Fatal(err)
			}
			servers, _ := doc["servers"].([]any)
			if len(servers) != 1 || jsontree.Obj(t, servers[0])["url"] != "/api" {
				t.Fatalf("servers = %v", doc["servers"])
			}
			v, _ := os.ReadFile(filepath.Join(out, "ARCANE_VERSION"))
			if string(v) != "v2.16.1\n" {
				t.Fatalf("ARCANE_VERSION = %q", v)
			}
			if !strings.Contains(w.String(), "vendored Arcane v2.16.1 spec") {
				t.Fatalf("output = %q", w.String())
			}
		})
	}
}

func TestRun_Failures(t *testing.T) {
	good := `{"paths":{}}`
	okVersion := `{"currentVersion":"v1"}`
	dead := netfixture.DeadEndpoint(t)
	tests := []struct {
		name string
		base func(t *testing.T) string
		out  func(t *testing.T) string
		want string
	}{
		{"no URL", func(*testing.T) string { return "" }, nil, "set ARCANE_URL or -url"},
		{"unreachable", func(*testing.T) string { return dead }, nil, "GET " + dead + "/api/openapi.json"},
		{"bad URL", func(*testing.T) string { return "http://bad host" }, nil, "build request"},
		{"spec error status", func(t *testing.T) string { t.Helper(); return fakeArcane(t, "", okVersion).URL }, nil, "500 Internal Server Error"},
		{"spec not JSON", func(t *testing.T) string { t.Helper(); return fakeArcane(t, "<html>", okVersion).URL }, nil, "decode spec"},
		{"version error status", func(t *testing.T) string { t.Helper(); return fakeArcane(t, good, "").URL }, nil, "/api/version: 500"},
		{"version not JSON", func(t *testing.T) string { t.Helper(); return fakeArcane(t, good, "nope").URL }, nil, "decode version"},
		{"version missing", func(t *testing.T) string { t.Helper(); return fakeArcane(t, good, `{"data":{}}`).URL }, nil, "version not found"},
		{"spec cut short", func(t *testing.T) string { t.Helper(); return truncatingArcane(t) }, nil, "read "},
		{
			"unwritable spec", func(t *testing.T) string { t.Helper(); return fakeArcane(t, good, okVersion).URL },
			func(t *testing.T) string { t.Helper(); return filepath.Join(t.TempDir(), "missing-dir") }, "write spec",
		},
		{
			"unwritable version", func(t *testing.T) string { t.Helper(); return fakeArcane(t, good, okVersion).URL },
			func(t *testing.T) string {
				t.Helper()
				dir := t.TempDir()
				if err := os.Mkdir(filepath.Join(dir, "ARCANE_VERSION"), 0o700); err != nil {
					t.Fatal(err)
				}
				return dir
			}, "write version",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := t.TempDir()
			if tt.out != nil {
				out = tt.out(t)
			}
			err := run(context.Background(), io.Discard, tt.base(t), out)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
}
