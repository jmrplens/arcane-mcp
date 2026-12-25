// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// logsOf runs f and returns what it logged.
func logsOf(f func()) string {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(prev)
	f()
	return logs.String()
}

// TestHTTPHandler_UnlistedInstance_LogsNoSecret: the log of an X-Arcane-URL
// this server does not serve says a plain URL's scheme and host, and nothing
// of any other value: a token or a password in the wrong header can look like
// an instance's name.
func TestHTTPHandler_UnlistedInstance_LogsNoSecret(t *testing.T) {
	h := &HTTPHandler{opts: HTTPOptions{Instances: []HTTPInstance{{Name: "home", URL: "http://a"}}}}
	for header, want := range map[string]string{
		"s3cret":                                "not logged",
		"s3cret0123456789abcdef0123456789":      "not logged",
		"HTTPS://B.example.com/s3cret":          "header=https://b.example.com",
		"http://u:s3cret@b":                     "not logged",
		"arc_s3cret_0123456789abcdef0123456789": "not logged",
		"arc_s3cret":                            "not logged",
		"http://arc_s3cret/":                    "not logged",
		// A header is limited in size only by the HTTP server.
		"http://" + strings.Repeat("b", 2000) + "s3cret": "header=http://" + strings.Repeat("b", 121) + "…\n",
	} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", http.NoBody)
		r.Header.Set(InstanceHeader, header)
		var why instanceRefusal
		logs := logsOf(func() { _, why = h.instance(r) })
		if why != instanceUnlisted || !strings.Contains(logs, want) || strings.Contains(logs, "s3cret") {
			t.Errorf("%s: %v, logs = %s, want %q", header, why, logs, want)
		}
	}
}

// TestEndpointMode_RefusedURL_LogsNoSecret: each of endpoint mode's three
// refusals of a client's Arcane URL logs its scheme and host, unless an API
// key is in them.
func TestEndpointMode_RefusedURL_LogsNoSecret(t *testing.T) {
	refuse := func(string) error { return arcane.ErrDestinationRefused }
	check := func(err error) func(string) {
		g := newEndpointGate(t, func(context.Context, string, string) error { return err })
		return func(url string) {
			call(t, g, gateAddr, map[string]string{InstanceHeader: url, CallerHeader: "arc_x"})
		}
	}
	for name, send := range map[string]func(url string){
		"refused before the check": func(url string) {
			h := &HTTPHandler{opts: HTTPOptions{Endpoint: true, CheckURLHost: refuse}}
			if _, why := h.clientInstance(url); why != instanceRefusedURL {
				t.Errorf("clientInstance(%q) = %v", url, why)
			}
		},
		"refused by the check": check(fmt.Errorf("dial: %w", arcane.ErrDestinationRefused)),
		"no answer":            check(errors.New("dial")),
	} {
		for url, want := range map[string]string{
			"https://b.example.com/s3cret": "arcane=https://b.example.com",
			"https://arc_s3cret/":          "not logged",
		} {
			if logs := logsOf(func() { send(url) }); !strings.Contains(logs, want) || strings.Contains(logs, "s3cret") {
				t.Errorf("%s, %s: logs = %s, want %q", name, url, logs, want)
			}
		}
	}
}
