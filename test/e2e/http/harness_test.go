// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build httpe2e

// harness_test.go builds the binary once, starts it per test with --http on
// a free loopback port, and talks to it either through the SDK client
// (harness.ConnectHTTP) or with plain HTTP requests, when what is under test
// is the HTTP exchange itself.
package httpe2e

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// testKey is the API key the fake Arcane accepts from the server's own
// configuration; clientKeyA and clientKeyB are per-client keys.
const (
	testKey    = "arc_httpe2e_key"
	clientKeyA = "arc_httpe2e_alice"
	clientKeyB = "arc_httpe2e_bob"
)

// protocolVersion is the revision the raw requests speak.
const protocolVersion = "2025-11-25"

// stopGrace bounds how long the server may take to exit after SIGTERM.
const stopGrace = 5 * time.Second

var binary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "arcane-mcp-httpe2e-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "httpe2e:", err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	binary, err = harness.ServerBinary(ctx, dir)
	cancel()
	if err != nil {
		_ = os.RemoveAll(dir)
		fmt.Fprintln(os.Stderr, "httpe2e:", err)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// fake starts a fake Arcane that accepts testKey and both client keys.
func fake(t *testing.T) *harness.FakeArcane {
	t.Helper()
	f := harness.NewFakeArcane(testKey, clientKeyA, clientKeyB)
	t.Cleanup(func() {
		select {
		case <-f.Release:
		default:
			close(f.Release)
		}
		f.Close()
	})
	return f
}

// config is the server's configuration against f with its own API key.
func config(f *harness.FakeArcane) harness.ServerConfig {
	return harness.ServerConfig{ArcaneURL: f.URL, APIKey: testKey}
}

// start runs the binary with --http; the cleanup terminates it (SIGTERM, or
// CTRL_BREAK on Windows: harness.Process.Stop) and requires
// a clean exit, unless the test already stopped it.
func start(t *testing.T, cfg harness.ServerConfig, args ...string) *harness.Process {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	p, err := harness.StartHTTP(ctx, binary, t.TempDir(), cfg, args...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if stopErr := p.Stop(15 * time.Second); stopErr != nil {
			t.Errorf("stop: %v", stopErr)
		}
	})
	return p
}

// connect opens an SDK client session on p; the cleanup closes it.
func connect(t *testing.T, p *harness.Process, surface string, header http.Header) *harness.RemoteCaller {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rc, err := harness.ConnectHTTP(ctx, p, surface, header)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rc.Close() })
	return rc
}

// reply is one HTTP exchange with the MCP endpoint.
type reply struct {
	Status int
	Header http.Header
	Body   string
	// Messages are the JSON-RPC messages of the body, from a JSON body or
	// from the data lines of an event stream.
	Messages []map[string]any
}

// errorCode is the JSON-RPC error code of the first message, or 0.
func (r reply) errorCode() int {
	if len(r.Messages) == 0 {
		return 0
	}
	e, _ := r.Messages[0]["error"].(map[string]any)
	code, _ := e["code"].(float64)
	return int(code)
}

// result is the first message's result.
func (r reply) result() map[string]any {
	if len(r.Messages) == 0 {
		return nil
	}
	res, _ := r.Messages[0]["result"].(map[string]any)
	return res
}

// do sends one request to url with body and headers (Content-Type and
// Accept default to what a Streamable HTTP client sends; an empty value
// removes a header, "Host" sets the request's host) and reads the whole
// answer.
func do(t *testing.T, method, url, body string, header map[string]string) reply {
	t.Helper()
	r, err := send(method, url, body, header)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// send is do without a testing.T, for goroutines.
func send(method, url, body string, header map[string]string) (reply, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, rd)
	if err != nil {
		return reply{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range header {
		switch {
		case k == "Host":
			req.Host = v
		case v == "":
			req.Header.Del(k)
		default:
			req.Header.Set(k, v)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return reply{}, fmt.Errorf("%s %s: %w", method, url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return reply{}, fmt.Errorf("read %s %s: %w", method, url, err)
	}
	msgs, err := messages(resp.Header.Get("Content-Type"), raw)
	if err != nil {
		return reply{}, err
	}
	return reply{Status: resp.StatusCode, Header: resp.Header, Body: string(raw), Messages: msgs}, nil
}

// messages decodes the JSON-RPC messages of a body.
func messages(contentType string, raw []byte) ([]map[string]any, error) {
	var out []map[string]any
	switch {
	case strings.HasPrefix(contentType, "text/event-stream"):
		sc := bufio.NewScanner(bytes.NewReader(raw))
		sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
		for sc.Scan() {
			data, ok := strings.CutPrefix(sc.Text(), "data:")
			if !ok {
				continue
			}
			var m map[string]any
			if err := json.Unmarshal([]byte(strings.TrimSpace(data)), &m); err != nil {
				return nil, fmt.Errorf("event data is not JSON: %q", data)
			}
			out = append(out, m)
		}
	case strings.HasPrefix(contentType, "application/json"):
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, fmt.Errorf("a JSON answer that is not JSON: %q", raw)
		}
		out = append(out, m)
	}
	return out, nil
}

// initBody is an initialize request (id 1).
func initBody() string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":%q,"capabilities":{},"clientInfo":{"name":"httpe2e","version":"1"}}}`, protocolVersion)
}

func request(id int, method, params string) string {
	if params == "" {
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q}`, id, method)
	}
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q,"params":%s}`, id, method, params)
}

// session initializes a session with raw requests (extra headers on every
// one) and returns its ID.
func session(t *testing.T, p *harness.Process, header map[string]string) string {
	t.Helper()
	r := do(t, http.MethodPost, p.URL, initBody(), header)
	id := r.Header.Get("Mcp-Session-Id")
	if r.Status != http.StatusOK || id == "" || r.result() == nil {
		t.Fatalf("initialize: %d %q (session %q)", r.Status, r.Body, id)
	}
	h := withSession(header, id)
	if ack := do(t, http.MethodPost, p.URL, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, h); ack.Status != http.StatusAccepted {
		t.Fatalf("notifications/initialized: %d %q", ack.Status, ack.Body)
	}
	return id
}

// withSession returns header plus the session and protocol headers.
func withSession(header map[string]string, id string) map[string]string {
	out := map[string]string{"Mcp-Session-Id": id, "MCP-Protocol-Version": protocolVersion}
	maps.Copy(out, header)
	return out
}

// listCall is a tools/call of container.list on the dynamic surface.
func listCall(id int, env string) string {
	params := "{}"
	if env != "" {
		params = fmt.Sprintf(`{"environmentId":%q}`, env)
	}
	return request(id, "tools/call", `{"name":"arcane_execute_action","arguments":{"action":"container.list","params":`+params+`}}`)
}
