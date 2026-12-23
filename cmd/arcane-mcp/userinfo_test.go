// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestRealMain_UserinfoInArcaneURL_NotShown: a token given as ARCANE_URL's
// user name (which net/http does not mask) is in no result an MCP client
// gets and in no log line, down to debug, when Arcane cannot be reached.
func TestRealMain_UserinfoInArcaneURL_NotShown(t *testing.T) {
	isolate(t, map[string]string{
		"ARCANE_URL": "http://s3cret@127.0.0.1:1", "ARCANE_API_KEY": "operator-key", "ARCANE_MCP_LOG_LEVEL": "debug",
	})
	st, ct := mcp.NewInMemoryTransports()
	errb := &syncBuffer{}
	setLogger(t, errb) // realMain replaces it, and the test puts it back
	done := make(chan int, 1)
	go func() { done <- realMain(context.Background(), nil, io.Discard, errb, st) }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "t"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	res := callList(t, cs)
	text, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(string(text), "127.0.0.1:1") || strings.Contains(string(text), "s3cret") {
		t.Errorf("result = %s, want an error with the address and no userinfo", text)
	}
	// The version is read in the background: wait for its line.
	const versionLine = "arcane version: Get"
	for deadline := time.Now().Add(startupWait); !strings.Contains(errb.String(), versionLine) && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	_ = cs.Close()
	if code := <-done; code != 0 {
		t.Errorf("code = %d", code)
	}
	if logs := errb.String(); !strings.Contains(logs, versionLine) || strings.Contains(logs, "s3cret") {
		t.Errorf("logs = %s\nwant the failed version read and no userinfo", logs)
	}
}

// TestReadiness_UserinfoInArcaneURL_NotLogged: the same for the health check,
// whose failure is logged with its URL.
func TestReadiness_UserinfoInArcaneURL_NotLogged(t *testing.T) {
	logs := &syncBuffer{}
	setLogger(t, logs)
	code, body := probe(t, newReadiness("http://s3cret@127.0.0.1:1", false, make(chan struct{})))
	if code != http.StatusServiceUnavailable || body != "not ready: arcane is unreachable\n" {
		t.Errorf("%d %q", code, body)
	}
	if got := logs.String(); !strings.Contains(got, "Arcane health check failed") || !strings.Contains(got, "127.0.0.1:1") || strings.Contains(got, "s3cret") {
		t.Errorf("logs = %s\nwant the address and no userinfo", got)
	}
}
