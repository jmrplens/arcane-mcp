// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
)

// stubLookup answers listenerIsHostLocal's lookups for the test's names.
func stubLookup(t *testing.T) {
	t.Helper()
	prev := lookupHost
	lookupHost = func(host string) ([]net.IP, error) {
		switch host {
		case "", "local.test":
			// "" too: a wildcard bind must be judged before any lookup.
			return []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}, nil
		case "mixed.test":
			return []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("192.0.2.7")}, nil
		case "lan.test":
			return []net.IP{net.ParseIP("192.0.2.7")}, nil
		case "empty.test":
			return nil, nil
		}
		return nil, errors.New("no such host")
	}
	t.Cleanup(func() { lookupHost = prev })
}

// TestCheckPlaintextListener covers listeners x authentication modes x the
// three values of ARCANE_MCP_HTTP_ALLOW_PLAINTEXT (D52). The authentication
// mode never changes the outcome, as in gitlab-mcp-server; with no token,
// warnExposure's access line is the only addition, and neither line repeats
// the other.
func TestCheckPlaintextListener(t *testing.T) {
	stubLookup(t)
	listeners := []struct {
		name, addr string
		tls        bool
		reachable  bool
	}{
		{"loopback v4", "127.0.0.1:8080", false, false},
		{"loopback v4, other", "127.0.0.9:8080", false, false},
		{"loopback v6", "[::1]:8080", false, false},
		{"a name for loopback", "local.test:8080", false, false},
		{"wildcard, port only", ":8080", false, true},
		{"wildcard v4", "0.0.0.0:8080", false, true},
		{"wildcard v6", "[::]:8080", false, true},
		{"routable", "192.0.2.10:8080", false, true},
		{"a name for the network", "lan.test:8080", false, true},
		{"a name for loopback and the network", "mixed.test:8080", false, true},
		{"a name that does not resolve", "nowhere.test:8080", false, true},
		{"a name that resolves to nothing", "empty.test:8080", false, true},
		{"no port", "0.0.0.0", false, true},
		{"unix socket path", "/run/arcane-mcp/mcp.sock", false, false},
		{"unix: socket", "unix:mcp.sock", false, false},
		{"TLS on a wildcard", ":8443", true, false},
		{"TLS on a routable address", "192.0.2.10:8443", true, false},
	}
	auths := map[string]*config.Config{
		"token":  {HTTPToken: "t"},
		"apikey": {HTTPAuthConfig: config.HTTPAuthConfig{HTTPAuth: config.HTTPAuthAPIKey}},
		"none":   {},
	}
	for _, l := range listeners {
		for authName, base := range auths {
			for _, setting := range []config.PlaintextHTTP{config.PlaintextUnset, config.PlaintextAllowed, config.PlaintextRefused} {
				cfg := *base
				cfg.HTTPAddr, cfg.HTTPAllowPlaintext = l.addr, setting
				if l.tls {
					cfg.HTTPTLSCert, cfg.HTTPTLSKey = "cert.pem", "key.pem"
				}
				checkPlaintextCase(t, l.name+" / "+authName, &cfg, l.reachable)
			}
		}
	}
}

// checkPlaintextCase runs checkPlaintextListener on cfg and checks its
// outcome: nothing for a listener not reachable from other machines, else
// the warning, the INFO line or the refusal by the setting.
func checkPlaintextCase(t *testing.T, name string, cfg *config.Config, reachable bool) {
	t.Helper()
	var logs bytes.Buffer
	setLogger(t, &logs)
	err := checkPlaintextListener(cfg)
	out := logs.String()
	warned := strings.Contains(out, "level=WARN") && strings.Contains(out, plaintextListenerWarning)
	informed := strings.Contains(out, "level=INFO") && strings.Contains(out, plaintextListenerAllowed)
	setting := cfg.HTTPAllowPlaintext
	wantWarn := reachable && setting == config.PlaintextUnset
	wantInfo := reachable && setting == config.PlaintextAllowed
	wantRefuse := reachable && setting == config.PlaintextRefused
	if warned != wantWarn || informed != wantInfo || (err != nil) != wantRefuse || (!wantWarn && !wantInfo && out != "") {
		t.Errorf("%s / %d: warn %v info %v err %v\n%s", name, setting, warned, informed, err, out)
	}
	if err != nil && !refusalNamesTheWayOut(cfg.HTTPAddr, err) {
		t.Errorf("%s: the refusal does not name the address and the ways out: %v", name, err)
	}
}

// refusalNamesTheWayOut reports whether err, a hardened-mode refusal of addr,
// names what to fix: for a name that does not resolve, that it did not
// resolve; otherwise the address and the ways to serve it.
func refusalNamesTheWayOut(addr string, err error) bool {
	if strings.HasPrefix(addr, "nowhere.test:") || strings.HasPrefix(addr, "empty.test:") {
		host := strings.TrimSuffix(addr, ":8080")
		return strings.Contains(err.Error(), `ARCANE_MCP_HTTP_ADDR "`+addr+`": the name "`+host+`" did not resolve (`)
	}
	msg := err.Error()
	return strings.Contains(msg, `ARCANE_MCP_HTTP_ADDR "`+addr+`" is one`) && strings.Contains(msg, "ARCANE_MCP_HTTP_TLS_CERT") &&
		strings.Contains(msg, "unix socket") && strings.Contains(msg, "ARCANE_MCP_HTTP_ALLOW_PLAINTEXT=true")
}

// TestStartupLines_NotDuplicated: across modes, each concern is said once.
// The plaintext line (every mode, before the bind) speaks of the clear text,
// warnExposure's line (no token only, after it) of who can use the server.
func TestStartupLines_NotDuplicated(t *testing.T) {
	all := &net.TCPAddr{IP: net.IPv6unspecified, Port: 8080}
	for name, cfg := range map[string]*config.Config{
		"token":  {HTTPToken: "t", HTTPAddr: ":8080"},
		"apikey": {HTTPAuthConfig: config.HTTPAuthConfig{HTTPAuth: config.HTTPAuthAPIKey}, HTTPAddr: ":8080"},
		"none":   {HTTPAddr: ":8080"},
	} {
		var logs bytes.Buffer
		setLogger(t, &logs)
		if err := checkPlaintextListener(cfg); err != nil {
			t.Fatal(err)
		}
		warnExposure(cfg, all)
		out := logs.String()
		lines := strings.Count(out, "level=WARN")
		want := 1
		if name == "none" {
			want = 2
		}
		if lines != want || strings.Count(out, "in the clear") != 1 || strings.Count(out, "DNS rebinding") != want-1 {
			t.Errorf("%s: %d warnings, want %d:\n%s", name, lines, want, out)
		}
	}
}

// TestRealMain_PlaintextListener: the binary's own path. The hardened mode
// refuses a wildcard bind before it binds, by the variable or the flag, and
// the flag wins over the variable; loopback and the opt-in start.
func TestRealMain_PlaintextListener(t *testing.T) {
	refused := []struct {
		env  map[string]string
		args []string
	}{
		{map[string]string{"ARCANE_MCP_HTTP_ALLOW_PLAINTEXT": "false"}, []string{"--http", "0.0.0.0:0"}},
		{nil, []string{"--http", "0.0.0.0:0", "--http-allow-plaintext=false"}},
		{map[string]string{"ARCANE_MCP_HTTP_ALLOW_PLAINTEXT": "true"}, []string{"--http", ":0", "--http-allow-plaintext=false"}},
	}
	for _, tc := range refused {
		env := map[string]string{"ARCANE_URL": "http://arcane", "ARCANE_MCP_HTTP_TOKEN": "t"}
		maps.Copy(env, tc.env)
		isolate(t, env)
		var errb bytes.Buffer
		if code := realMain(context.Background(), tc.args, io.Discard, &errb, nil); code != 1 ||
			!strings.Contains(errb.String(), "refuses a listener that serves plain HTTP") || strings.Contains(errb.String(), "serving Streamable HTTP") {
			t.Errorf("%v %v: exit %d\n%s", tc.env, tc.args, code, errb.String())
		}
	}
	started := []struct {
		env  map[string]string
		args []string
		line string // "" for neither line
	}{
		{map[string]string{"ARCANE_MCP_HTTP_ALLOW_PLAINTEXT": "false"}, []string{"--http", "127.0.0.1:0"}, ""},
		{map[string]string{"ARCANE_MCP_HTTP_ALLOW_PLAINTEXT": "false"}, []string{"--http", "0.0.0.0:0", "--http-allow-plaintext"}, plaintextListenerAllowed},
		{map[string]string{"ARCANE_MCP_HTTP_ALLOW_PLAINTEXT": "yes"}, []string{"--http", "0.0.0.0:0"}, plaintextListenerAllowed},
		{nil, []string{"--http", "0.0.0.0:0"}, plaintextListenerWarning},
	}
	for _, tc := range started {
		env := map[string]string{"ARCANE_URL": "http://arcane", "ARCANE_MCP_HTTP_TOKEN": "t"}
		maps.Copy(env, tc.env)
		isolate(t, env)
		var errb syncBuffer
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan int, 1)
		go func() { done <- realMain(ctx, tc.args, io.Discard, &errb, nil) }()
		deadline := time.Now().Add(startupWait)
		for !strings.Contains(errb.String(), "serving Streamable HTTP") && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
		code := <-done
		out := errb.String()
		hasWarn, hasInfo := strings.Contains(out, plaintextListenerWarning), strings.Contains(out, plaintextListenerAllowed)
		// The startup line says what is served, and without a drain delay
		// shutdown does not announce one.
		if !strings.Contains(out, "tls=false") || !strings.Contains(out, "token=true") || strings.Contains(out, "draining") {
			t.Errorf("%v %v: the startup and shutdown lines:\n%s", tc.env, tc.args, out)
		}
		if code != 0 || !strings.Contains(out, "serving Streamable HTTP") ||
			hasWarn != (tc.line == plaintextListenerWarning) || hasInfo != (tc.line == plaintextListenerAllowed) {
			t.Errorf("%v %v: exit %d\n%s", tc.env, tc.args, code, out)
		}
	}
}
