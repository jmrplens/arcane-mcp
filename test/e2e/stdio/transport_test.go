// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build stdioe2e

package stdioe2e

import (
	"encoding/json"
	"io"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestHandshake_ServerInfoAndCapabilities checks what a client learns from
// initialize: who the server is, what it offers and how to use it.
func TestHandshake_ServerInfoAndCapabilities(t *testing.T) {
	f := fake(t)
	for _, tc := range []struct {
		surface, instructions string
	}{
		{"dynamic", "arcane_find_action"},
		{"meta", "arcane://tools/{id}"},
		{"individual", "arcane://tools/{id}"},
	} {
		t.Run(tc.surface, func(t *testing.T) {
			cfg := config(f)
			cfg.Surface = tc.surface
			s := startRaw(t, t.TempDir(), cfg)
			resp := s.initialize(t, "2025-11-25")
			result, _ := resp["result"].(map[string]any)
			if result == nil {
				t.Fatalf("initialize failed: %v", resp)
			}
			if got := result["protocolVersion"]; got != "2025-11-25" {
				t.Errorf("protocolVersion = %v, want the client's 2025-11-25", got)
			}
			info, _ := result["serverInfo"].(map[string]any)
			if info["name"] != "arcane-mcp" || info["title"] != "Arcane MCP Server" || info["version"] == "" || info["version"] == nil {
				t.Errorf("serverInfo = %v", info)
			}
			caps, _ := result["capabilities"].(map[string]any)
			for _, c := range []string{"tools", "resources", "prompts", "completions"} {
				if _, ok := caps[c]; !ok {
					t.Errorf("capabilities lack %q: %v", c, caps)
				}
			}
			if instr, _ := result["instructions"].(string); !strings.Contains(instr, tc.instructions) {
				t.Errorf("instructions do not mention %q: %q", tc.instructions, instr)
			}
			s.closeStdin(t)
			if code := s.wait(t); code != 0 {
				t.Errorf("exit code %d after stdin EOF; stderr:\n%s", code, s.stderr.String())
			}
		})
	}
}

// TestHandshake_ProtocolVersions checks version negotiation: a supported
// older revision is echoed, an unknown one is answered with a revision the
// server speaks, and the SDK client (latest revision) gets a session.
func TestHandshake_ProtocolVersions(t *testing.T) {
	f := fake(t)
	for _, tc := range []struct{ ask, want string }{
		{"2025-06-18", "2025-06-18"},
		{"2025-03-26", "2025-03-26"},
		{"2024-11-05", "2024-11-05"},
		{"1999-01-01", "2025-11-25"},
	} {
		t.Run(tc.ask, func(t *testing.T) {
			s := startRaw(t, t.TempDir(), config(f))
			resp := s.initialize(t, tc.ask)
			result, _ := resp["result"].(map[string]any)
			if result["protocolVersion"] != tc.want {
				t.Errorf("asked %s, got %v, want %s", tc.ask, resp, tc.want)
			}
			if got := s.call(t, 2, "tools/list", ""); got["result"] == nil {
				t.Errorf("tools/list after negotiating %s: %v", tc.want, got)
			}
		})
	}
	t.Run("sdk-client", func(t *testing.T) {
		rc := connect(t, config(f))
		init := rc.Session.InitializeResult()
		if init == nil || init.ServerInfo.Name != "arcane-mcp" || init.ProtocolVersion == "" {
			t.Fatalf("SDK client initialize result = %+v", init)
		}
	})
}

// TestStdout_CarriesNothingButJSONRPC is the property every stdio client
// depends on: stdout is the protocol, so every line on it must be one
// JSON-RPC message answering what was asked, even at the noisiest log level
// and on a path that reaches Arcane; the logs go to stderr.
func TestStdout_CarriesNothingButJSONRPC(t *testing.T) {
	f := fake(t)
	cfg := config(f)
	cfg.LogLevel = "debug"
	s := startRaw(t, t.TempDir(), cfg)
	s.initialize(t, "2025-11-25")
	for i, tc := range []struct{ method, params string }{
		{"tools/list", ""},
		{"tools/call", `{"name":"arcane_execute_action","arguments":{"action":"container.list"}}`},
		{"tools/call", `{"name":"arcane_find_action","arguments":{"query":"restart a container"}}`},
		{"resources/list", ""},
		{"resources/read", `{"uri":"arcane://tools/container.list"}`},
		{"ping", ""},
	} {
		resp := s.call(t, 10+i, tc.method, tc.params)
		if resp["error"] != nil {
			t.Errorf("%s %s: %v", tc.method, tc.params, resp["error"])
		}
	}
	if len(arcaneCalls(f)) != 1 {
		t.Errorf("the container.list call did not reach Arcane exactly once: %+v", f.Requests())
	}
	logs := waitForStderr(t, s.stderr.String, `msg="catalog built"`, 5*time.Second)
	for _, want := range []string{"level=INFO", "surface=dynamic"} {
		if !strings.Contains(logs, want) {
			t.Errorf("stderr lacks %q:\n%s", want, logs)
		}
	}
	s.closeStdin(t)
	if code := s.wait(t); code != 0 {
		t.Errorf("exit code %d; stderr:\n%s", code, s.stderr.String())
	}
}

// TestStdio_ProtocolErrors checks that what is not a valid request is
// answered with a JSON-RPC error on stdout, and that the session survives it.
func TestStdio_ProtocolErrors(t *testing.T) {
	f := fake(t)
	s := startRaw(t, t.TempDir(), config(f))
	s.initialize(t, "2025-11-25")

	t.Run("unknown-method", func(t *testing.T) {
		resp := s.call(t, 2, "no/such/method", "")
		e, _ := resp["error"].(map[string]any)
		if e == nil || e["code"] != float64(-32601) {
			t.Errorf("unknown method answered %v, want error -32601", resp)
		}
	})
	t.Run("unknown-tool", func(t *testing.T) {
		resp := s.call(t, 3, "tools/call", `{"name":"arcane_nope","arguments":{}}`)
		if resp["error"] == nil {
			t.Errorf("unknown tool answered %v, want a JSON-RPC error", resp)
		}
	})
	t.Run("invalid-arguments", func(t *testing.T) {
		resp := s.call(t, 4, "tools/call", `{"name":"arcane_execute_action","arguments":{"action":42}}`)
		if resp["error"] == nil {
			if r, _ := resp["result"].(map[string]any); r["isError"] != true {
				t.Errorf("ill-typed arguments answered %v, want an error", resp)
			}
		}
	})
	t.Run("still-serving", func(t *testing.T) {
		if resp := s.call(t, 5, "ping", ""); resp["error"] != nil {
			t.Errorf("ping after the errors: %v", resp)
		}
	})
}

// TestStdio_MalformedInput checks what JSON-RPC asks for and the SDK's own
// stdio read loop does not do: a line that cannot be read is answered with a
// JSON-RPC error (-32700 for a line that is not JSON, -32600 for JSON that is
// not a message or a batch the negotiated revision does not allow, or a line
// over the 16 MiB frame limit) and the session goes on. stdout stays pure
// JSON-RPC throughout, and stdin's EOF still ends the process with status 0.
func TestStdio_MalformedInput(t *testing.T) {
	f := fake(t)
	s := startRaw(t, t.TempDir(), config(f))
	s.initialize(t, "2025-11-25")
	for i, tc := range []struct {
		name, line string
		code       float64
		id         any
	}{
		{"not JSON", `{this is not json`, -32700, nil},
		{"two values on a line", `{"a":1}{"b":2}`, -32700, nil},
		{"JSON that is not a message", `{"hello":"world"}`, -32600, nil},
		{"a request without jsonrpc", `{"id":41,"method":"ping"}`, -32600, float64(41)},
		{"a batch after 2025-06-18", `[{"jsonrpc":"2.0","id":42,"method":"ping"}]`, -32600, nil},
		{"a line over 16 MiB", `{"jsonrpc":"2.0","id":43,"method":"ping","params":{"pad":"` + strings.Repeat("x", 16<<20) + `"}}`, -32600, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s.send(t, tc.line)
			msg := s.read(t, 30*time.Second)
			e, _ := msg["error"].(map[string]any)
			if e["code"] != tc.code || msg["id"] != tc.id {
				t.Fatalf("answered %v, want error %v with id %v", msg, tc.code, tc.id)
			}
			if resp := s.call(t, 100+i, "ping", ""); resp["error"] != nil || resp["result"] == nil {
				t.Fatalf("ping after the error: %v", resp)
			}
		})
	}
	t.Run("a long valid line", func(t *testing.T) {
		// 8 MiB: far over any read buffer, under the frame limit.
		pad := strings.Repeat("y", 8<<20)
		resp := s.call(t, 200, "tools/call", `{"name":"arcane_find_action","arguments":{"query":"list containers `+pad[:16]+`"},"_meta":{"pad":"`+pad+`"}}`)
		if resp["error"] != nil {
			t.Fatalf("a long valid line: %v", resp["error"])
		}
	})
	t.Run("blank and CRLF lines", func(t *testing.T) {
		if _, err := io.WriteString(s.stdin, "\n   \r\n"+request(201, "ping", "")+"\r\n"); err != nil {
			t.Fatal(err)
		}
		if msg := s.read(t, 30*time.Second); msg["id"] != float64(201) || msg["result"] == nil {
			t.Fatalf("ping after blank lines: %v", msg)
		}
	})
	s.closeStdin(t)
	if code := s.wait(t); code != 0 {
		t.Errorf("exit code %d after stdin EOF; stderr:\n%s", code, s.stderr.String())
	}
}

// TestStdio_BatchesOnOlderRevisions checks that the filter passes a batch
// through untouched where the negotiated revision still has batches, and the
// server answers it with a batch.
func TestStdio_BatchesOnOlderRevisions(t *testing.T) {
	f := fake(t)
	s := startRaw(t, t.TempDir(), config(f))
	s.initialize(t, "2025-03-26")
	s.send(t, "["+request(2, "ping", "")+","+request(3, "tools/list", "")+"]")
	select {
	case line := <-s.lines:
		var batch []map[string]any
		if err := json.Unmarshal([]byte(line), &batch); err != nil || len(batch) != 2 {
			t.Fatalf("a batch answered %.300q", line)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("no answer to the batch")
	}
	if resp := s.call(t, 4, "ping", ""); resp["error"] != nil {
		t.Fatalf("ping after the batch: %v", resp)
	}
	s.closeStdin(t)
	if code := s.wait(t); code != 0 {
		t.Errorf("exit code %d", code)
	}
}

// TestStdio_LastLineWithoutNewline checks a client that closes stdin right
// after a last message with no line break: the message still reaches the
// server, its answer is written, and the process leaves with status 0.
func TestStdio_LastLineWithoutNewline(t *testing.T) {
	f := fake(t)
	s := startRaw(t, t.TempDir(), config(f))
	s.initialize(t, "2025-11-25")
	if _, err := io.WriteString(s.stdin, request(2, "tools/call", `{"name":"arcane_execute_action","arguments":{"action":"container.list"}}`)); err != nil {
		t.Fatal(err)
	}
	s.closeStdin(t)
	if resp := s.read(t, waitExit); resp["id"] != float64(2) || resp["result"] == nil {
		t.Fatalf("the last message's answer: %v", resp)
	}
	if code := s.wait(t); code != 0 {
		t.Errorf("exit code %d; stderr:\n%s", code, s.stderr.String())
	}
}

// TestStdio_EOFWithACallInFlight checks the piped client (echo '...' |
// arcane-mcp): stdin closes while a call is still on Arcane, and the
// process writes its answer before leaving with status 0.
func TestStdio_EOFWithACallInFlight(t *testing.T) {
	f := fake(t)
	s := startRaw(t, t.TempDir(), config(f))
	s.initialize(t, "2025-11-25")
	s.send(t, request(2, "tools/call", `{"name":"arcane_execute_action","arguments":{"action":"container.get","params":{"containerId":"slow"}}}`))
	select {
	case <-f.Entered:
	case <-time.After(10 * time.Second):
		t.Fatalf("the call never reached Arcane; stderr:\n%s", s.stderr.String())
	}
	s.closeStdin(t)
	select {
	case <-s.done:
		t.Fatalf("the process left with the call in flight; stderr:\n%s", s.stderr.String())
	case <-time.After(200 * time.Millisecond):
	}
	close(f.Release)
	resp := s.read(t, waitExit)
	if resp["id"] != float64(2) || resp["result"] == nil {
		t.Fatalf("the call's answer: %v", resp)
	}
	if code := s.wait(t); code != 0 {
		t.Errorf("exit code %d; stderr:\n%s", code, s.stderr.String())
	}
}

// TestExit_OnStdinEOF checks the end every stdio client relies on: closing
// stdin ends the process with status 0, before and after a handshake.
func TestExit_OnStdinEOF(t *testing.T) {
	f := fake(t)
	t.Run("before-initialize", func(t *testing.T) {
		s := startRaw(t, t.TempDir(), config(f))
		s.closeStdin(t)
		if code := s.wait(t); code != 0 {
			t.Errorf("exit code %d; stderr:\n%s", code, s.stderr.String())
		}
	})
	t.Run("after-calls", func(t *testing.T) {
		s := startRaw(t, t.TempDir(), config(f))
		s.initialize(t, "2025-11-25")
		s.call(t, 2, "tools/call", `{"name":"arcane_execute_action","arguments":{"action":"container.list"}}`)
		start := time.Now()
		s.closeStdin(t)
		if code := s.wait(t); code != 0 {
			t.Errorf("exit code %d; stderr:\n%s", code, s.stderr.String())
		}
		if d := time.Since(start); d > 3*time.Second {
			t.Errorf("took %s to leave after stdin EOF", d)
		}
		if strings.Contains(s.stderr.String(), "level=ERROR") {
			t.Errorf("a clean EOF logged an error:\n%s", s.stderr.String())
		}
	})
}

// TestExit_OnSignal checks SIGTERM and SIGINT: the process leaves promptly
// with status 0, idle or with a call to Arcane in flight.
func TestExit_OnSignal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no POSIX signals: os.Process.Signal can only kill a process there; a client stops the server by closing stdin, which TestExit_OnStdinEOF covers")
	}
	f := fake(t)
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} {
		t.Run(sig.String()+"/idle", func(t *testing.T) {
			s := startRaw(t, t.TempDir(), config(f))
			s.initialize(t, "2025-11-25")
			if err := s.cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			if code := s.wait(t); code != 0 {
				t.Errorf("exit code %d after %s; stderr:\n%s", code, sig, s.stderr.String())
			}
		})
	}
	t.Run("SIGTERM/in-flight", func(t *testing.T) {
		s := startRaw(t, t.TempDir(), config(f))
		s.initialize(t, "2025-11-25")
		s.send(t, request(2, "tools/call", `{"name":"arcane_execute_action","arguments":{"action":"container.get","params":{"containerId":"slow"}}}`))
		select {
		case <-f.Entered:
		case <-time.After(10 * time.Second):
			t.Fatalf("the call never reached Arcane; stderr:\n%s", s.stderr.String())
		}
		start := time.Now()
		if err := s.cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		if code := s.wait(t); code != 0 {
			t.Errorf("exit code %d after SIGTERM with a call in flight; stderr:\n%s", code, s.stderr.String())
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("took %s to leave with a call in flight (the fake holds it for %s)", d, f.SlowDelay)
		}
	})
}
