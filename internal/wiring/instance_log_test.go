// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestHTTPHandler_UnlistedInstance_LogsNoSecret: the log of an X-Arcane-URL
// this server does not serve says the name or the URL's scheme and host, and
// nothing of a value that may hold a password or a key.
func TestHTTPHandler_UnlistedInstance_LogsNoSecret(t *testing.T) {
	h := &HTTPHandler{opts: HTTPOptions{Instances: []HTTPInstance{{Name: "home", URL: "http://a"}}}}
	for header, want := range map[string]string{
		"lab":                                   "header=lab",
		"HTTPS://B.example.com/s3cret":          "header=https://b.example.com",
		"http://u:s3cret@b":                     "not logged",
		"arc_s3cret_0123456789abcdef0123456789": "not logged",
		"arc_s3cret":                            "not logged",
		"http://arc_s3cret/":                    "not logged",
		// A header is limited in size only by the HTTP server.
		"http://" + strings.Repeat("b", 2000) + "s3cret": "header=http://" + strings.Repeat("b", 121) + "…\n",
	} {
		var logs bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", http.NoBody)
		r.Header.Set(InstanceHeader, header)
		_, why := h.instance(r)
		slog.SetDefault(prev)
		if why != instanceUnlisted || !strings.Contains(logs.String(), want) || strings.Contains(logs.String(), "s3cret") {
			t.Errorf("%s: %v, logs = %s, want %q", header, why, logs.String(), want)
		}
	}
}
