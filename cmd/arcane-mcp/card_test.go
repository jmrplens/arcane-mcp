// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// getPath fetches path from srv and returns the status and body.
func getPath(t *testing.T, url, host string) (status int, body string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	if host != "" {
		req.Host = host
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

// The card is served at both paths unless ARCANE_MCP_HTTP_SERVER_CARD=off,
// behind the Host list, with the headers the configuration needs and
// nothing about the Arcane instances.
func TestHTTPHandler_ServerCard(t *testing.T) {
	tests := []struct {
		name    string
		cfg     *config.Config
		host    string
		status  int
		want    []string
		notWant []string
	}{
		{
			"token, server key", &config.Config{ArcaneURL: "http://arcane.internal:3552", APIKey: "k", HTTPToken: "secret"}, "", http.StatusOK,
			[]string{`"name": "Authorization"`, `"name": "X-Arcane-API-Key"`, `"isRequired": false`},
			[]string{"arcane.internal", "secret", `"k"`, `"isRequired": true,
          "name": "X-Arcane-URL"`},
		},
		{
			"token, no server credential", &config.Config{ArcaneURL: "http://arcane.internal:3552", HTTPToken: "secret"}, "", http.StatusOK,
			[]string{`"name": "X-Arcane-API-Key"`, "Needed unless the operator"},
			[]string{`"isRequired": true,
          "isSecret": true,
          "name": "X-Arcane-API-Key"`, "no Arcane credential of its own", "secret"},
		},
		{
			"open, no server credential", &config.Config{ArcaneURL: "http://arcane.internal:3552"}, "", http.StatusOK,
			[]string{`"isRequired": true,
          "isSecret": true,
          "name": "X-Arcane-API-Key"`, "it is required"},
			[]string{`"name": "Authorization"`},
		},
		{
			"several instances", &config.Config{HTTPAuth: config.HTTPAuthAPIKey, HTTPAuthCacheTTL: time.Minute, Instances: []config.Instance{{Name: "home", URL: "http://a.internal"}, {Name: "lab", URL: "http://b.internal"}}}, "", http.StatusOK,
			[]string{`"name": "X-Arcane-URL"`, "your own Arcane API key"},
			[]string{"a.internal", "home", "lab"},
		},
		{
			"stateless", &config.Config{ArcaneURL: "http://a", APIKey: "k", HTTPStateless: true}, "", http.StatusOK,
			[]string{`"2026-07-28"`},
			nil,
		},
		{"off", &config.Config{ArcaneURL: "http://a", APIKey: "k", DisableServerCard: true}, "", http.StatusNotFound, nil, nil},
		{"host not allowed", &config.Config{ArcaneURL: "http://a", APIKey: "k", HTTPAllowedHosts: []string{"mcp.example.com"}}, "evil.example", http.StatusForbidden, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httpServer(t, tt.cfg, wiring.Options{})
			for _, path := range []string{wiring.ServerCardPath, wiring.MCPServerCardPath} {
				checkCardAnswer(t, srv.URL+path, tt.host, tt.status, tt.want, tt.notWant)
			}
		})
	}
}

// checkCardAnswer fetches url and checks its status and, for a 200, that
// the JSON body carries every want and no notWant.
func checkCardAnswer(t *testing.T, url, host string, status int, want, notWant []string) {
	t.Helper()
	code, body := getPath(t, url, host)
	if code != status {
		t.Fatalf("%s: %d %s", url, code, body)
	}
	if code != http.StatusOK {
		return
	}
	if !json.Valid([]byte(body)) {
		t.Fatalf("%s: not JSON: %s", url, body)
	}
	for _, w := range want {
		if !strings.Contains(body, w) {
			t.Errorf("%s lacks %s:\n%s", url, w, body)
		}
	}
	for _, w := range notWant {
		if strings.Contains(body, w) {
			t.Errorf("%s carries %s:\n%s", url, w, body)
		}
	}
}
