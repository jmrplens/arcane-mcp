// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
)

// asTerminal makes stdinIsTerminal answer term for the test.
func asTerminal(t *testing.T, term bool) {
	t.Helper()
	prev := stdinIsTerminal
	stdinIsTerminal = func() bool { return term }
	t.Cleanup(func() { stdinIsTerminal = prev })
}

func TestWantsFirstRunHint(t *testing.T) {
	stdio, _ := mcp.NewInMemoryTransports()
	tests := []struct {
		name  string
		cfg   *config.Config
		err   error
		stdio mcp.Transport
		term  bool
		want  bool
	}{
		{"stdio on a terminal", &config.Config{}, nil, nil, true, true},
		{"stdio on a pipe", &config.Config{}, nil, nil, false, false},
		{"HTTP on a terminal", &config.Config{HTTPAddr: ":8080"}, nil, nil, true, false},
		{"a configuration error on a terminal", nil, errors.New("config: ARCANE_URL is required"), nil, true, true},
		{"a transport of its own", &config.Config{}, nil, stdio, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			asTerminal(t, tt.term)
			if got := wantsFirstRunHint(tt.cfg, tt.err, tt.stdio); got != tt.want {
				t.Fatalf("wantsFirstRunHint = %v, want %v", got, tt.want)
			}
		})
	}
}

// Started by hand with nothing configured, the server says what it is and
// where its setup is explained, on one stderr line before the
// configuration error; stdout stays empty.
func TestRealMain_Terminal_PrintsFirstRunHint(t *testing.T) {
	isolate(t, nil)
	asTerminal(t, true)
	var out, errb bytes.Buffer
	if code := realMain(context.Background(), nil, &out, &errb, nil); code != 2 {
		t.Fatalf("code = %d", code)
	}
	lines := strings.Split(strings.TrimSpace(errb.String()), "\n")
	if out.Len() != 0 || len(lines) < 2 || lines[0] != firstRunHint || !strings.Contains(lines[1], "ARCANE_URL is required") {
		t.Fatalf("stdout %q, stderr %q", out.String(), errb.String())
	}
	for _, want := range []string{"is an MCP server", "ARCANE_URL and ARCANE_API_KEY", "https://docs.jmrp.io/arcane-mcp/getting-started/", "--help"} {
		if !strings.Contains(firstRunHint, want) {
			t.Errorf("hint lacks %q", want)
		}
	}
	// --help and --version print no hint.
	for _, args := range [][]string{{"--help"}, {"--version"}} {
		errb.Reset()
		realMain(context.Background(), args, &out, &errb, nil)
		if strings.Contains(errb.String(), firstRunHint) {
			t.Errorf("%v printed the hint", args)
		}
	}
}

// Whatever go test connects as stdin, the probe answers without failing.
func TestStdinIsTerminal_Answers(t *testing.T) {
	t.Logf("stdin is a terminal: %v", stdinIsTerminal())
}
