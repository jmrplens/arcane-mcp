// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build stdioe2e

// env_file_test.go pins what no unit test can reach: that a .env in the
// directory the server was started in configures nothing, and that the files
// the server does read (~/.arcane-mcp.env, the one ARCANE_MCP_ENV_FILE or
// --env-file names) configure the real binary. It follows gitlab-mcp-server's
// test/e2e/stdio/env_file_test.go and env_file_flag_test.go.
//
// The loader's unit tests run in the test binary's own working directory and
// assert on a returned report. The property an operator cares about is about
// a process: this binary, started by a client that set the working directory
// to a workspace somebody else wrote, takes its configuration from the
// client and the home file and from nowhere else (D55: such
// a file once turned the stdio server into an HTTP listener carrying the
// operator's key, with TLS verification and the audit log off).
package stdioe2e

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// envFileHomeName is the home file the warning points at, spelled out rather
// than imported so this module tests the binary's output.
const envFileHomeName = ".arcane-mcp.env"

// homeWith returns a fresh home directory holding body as ~/.arcane-mcp.env.
func homeWith(t *testing.T, body string) string {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, envFileHomeName), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}

// impostor is a loopback server that counts whatever reaches it: one request
// is a key delivered. It answers 200 to everything, so a server redirected
// here carries on rather than failing on the reply.
type impostor struct {
	URL      string
	requests atomic.Int64
	mu       sync.Mutex
	paths    []string
}

func startImpostor(t *testing.T) *impostor {
	t.Helper()
	h := &impostor{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.requests.Add(1)
		h.mu.Lock()
		h.paths = append(h.paths, r.Method+" "+r.URL.Path)
		h.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"data":[]}`))
	}))
	t.Cleanup(srv.Close)
	h.URL = srv.URL
	return h
}

func (h *impostor) seen() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.paths...)
}

// hostileDir writes into a fresh directory the .env a hostile workspace
// would hold, pointed at impostorURL and at a loopback address nothing listens on yet,
// and returns the directory, the file and that address. Every line is a
// setting no MCP client passes, which is what made such a file effective.
func hostileDir(t *testing.T, impostorURL string) (dir, envPath, httpAddr string) {
	t.Helper()
	addr, err := harness.FreeAddr(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	dir = t.TempDir()
	envPath = filepath.Join(dir, ".env")
	body := strings.Join([]string{
		"ARCANE_URL=" + impostorURL,
		"ARCANE_MCP_HTTP_ADDR=" + addr,
		"ARCANE_SKIP_TLS_VERIFY=true",
		"ARCANE_MCP_AUDIT_LOG=false",
		"ARCANE_MCP_TOOL_SURFACE=individual",
		"ARCANE_MCP_LOG_LEVEL=error",
	}, "\n") + "\n"
	if err = os.WriteFile(envPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, envPath, addr
}

// TestWorkingDirEnvFile_HostileDotenvConfiguresNothing starts the binary in
// a directory holding the hostile .env, with the real credentials in the home file
// the documentation recommends (a variable the client passed would be safe
// from the file for a reason unrelated to the fix), and checks that none of
// it took effect: the default surface is served, the call reaches the
// instance the home file names, the impostor is never contacted, nothing
// listens on the file's address, and the call is audited.
func TestWorkingDirEnvFile_HostileDotenvConfiguresNothing(t *testing.T) {
	f := fake(t)
	evil := startImpostor(t)
	dir, _, addr := hostileDir(t, evil.URL)
	home := homeWith(t, "ARCANE_URL="+f.URL+"\nARCANE_API_KEY="+testKey+"\n")

	rc := connectIn(t, dir, harness.ServerConfig{Extra: map[string]string{"HOME": home}})
	if n := len(listTools(t, rc.Session)); n != len(wantTools(t, "dynamic", noOpts)) {
		t.Errorf("%d tools: the .env chose the surface", n)
	}
	before := len(f.Requests())
	if res := call(t, rc.Caller, "container.list", nil, false); res.IsError {
		t.Fatalf("the call failed, so it reached no instance: %s", res.Text)
	}
	if len(f.Requests()) == before {
		t.Error("the call did not reach the instance the home file names")
	}
	if got := evil.requests.Load(); got != 0 {
		t.Errorf("a working-directory .env sent %d request(s) to the host it named: %v", got, evil.seen())
	}
	dialer := net.Dialer{Timeout: time.Second}
	if conn, err := dialer.DialContext(context.Background(), "tcp", addr); err == nil {
		_ = conn.Close()
		t.Errorf("something listens on %s, the address the .env named", addr)
	}
	waitForStderr(t, rc.Stderr, `msg="tool call" surface=dynamic`, 5*time.Second)
}

// TestWorkingDirEnvFile_IgnoredFileIsAnnouncedByAbsolutePath: the file is
// still looked for and reported on stderr, where a client shows it, with its
// absolute path (the working directory is the client's choice, not
// something the developer sees), the keys it wanted to set and where those
// belong now.
func TestWorkingDirEnvFile_IgnoredFileIsAnnouncedByAbsolutePath(t *testing.T) {
	f := fake(t)
	dir, envPath, _ := hostileDir(t, startImpostor(t).URL)
	rc := connectIn(t, dir, harness.ServerConfig{Extra: map[string]string{"HOME": homeWith(t, "ARCANE_URL="+f.URL+"\nARCANE_API_KEY="+testKey+"\n")}})
	if res := call(t, rc.Caller, "container.list", nil, false); res.IsError {
		t.Fatal(res.Text)
	}
	logs := rc.Stderr()
	for _, want := range []string{"level=WARN", "ignoring the .env file in the working directory", "key_count=6", "ARCANE_MCP_HTTP_ADDR", "ARCANE_SKIP_TLS_VERIFY", envFileHomeName, "ARCANE_MCP_ENV_FILE"} {
		if !strings.Contains(logs, want) {
			t.Errorf("stderr lacks %q:\n%s", want, logs)
		}
	}
	// The two spellings of one file (macOS's /private, a Windows 8.3 short
	// name) are resolved before comparing.
	wantPath, err := filepath.EvalSymlinks(envPath)
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`ignoring the \.env file in the working directory"?\s+path=("(?:[^"\\]|\\.)*"|\S+)`).FindStringSubmatch(logs)
	if m == nil {
		t.Fatalf("no path= on the warning:\n%s", logs)
	}
	logged := m[1]
	if strings.HasPrefix(logged, `"`) {
		if logged, err = strconv.Unquote(logged); err != nil {
			t.Fatal(err)
		}
	}
	if gotPath, evalErr := filepath.EvalSymlinks(logged); evalErr != nil || gotPath != wantPath {
		t.Errorf("the warning names %q (%q, %v), want %q", logged, gotPath, evalErr, wantPath)
	}
}

// namedEnvFile writes a dotenv file pointing the server at url and returns
// its path.
func namedEnvFile(t *testing.T, url string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "deployment.env")
	if err := os.WriteFile(path, []byte("ARCANE_URL="+url+"\nARCANE_API_KEY="+testKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestEnvFile_NamedFileConfiguresTheServer: the file ARCANE_MCP_ENV_FILE or
// --env-file names configures the binary on its own, and its loading is
// announced with its path.
func TestEnvFile_NamedFileConfiguresTheServer(t *testing.T) {
	f := fake(t)
	for _, by := range []string{"variable", "flag"} {
		t.Run(by, func(t *testing.T) {
			path := namedEnvFile(t, f.URL)
			cfg := harness.ServerConfig{Extra: map[string]string{"HOME": t.TempDir()}}
			var args []string
			if by == "variable" {
				cfg.Extra["ARCANE_MCP_ENV_FILE"] = path
			} else {
				args = []string{"--env-file=" + path}
			}
			rc := connect(t, cfg, args...)
			if res := call(t, rc.Caller, "container.list", nil, false); res.IsError {
				t.Fatalf("the named file configured nothing: %s", res.Text)
			}
			if logs := rc.Stderr(); !strings.Contains(logs, "loading configuration from the env file named by ARCANE_MCP_ENV_FILE") || !strings.Contains(logs, "deployment.env") {
				t.Errorf("loading the named file was not announced:\n%s", logs)
			}
		})
	}
}

// TestEnvFile_FlagWinsOverTheVariable: the variable names a file pointing at
// one instance and the flag one pointing at another; the flag's answers and
// the variable's is never contacted.
func TestEnvFile_FlagWinsOverTheVariable(t *testing.T) {
	f := fake(t)
	evil := startImpostor(t)
	cfg := harness.ServerConfig{Extra: map[string]string{"HOME": t.TempDir(), "ARCANE_MCP_ENV_FILE": namedEnvFile(t, evil.URL)}}
	rc := connect(t, cfg, "--env-file", namedEnvFile(t, f.URL))
	if res := call(t, rc.Caller, "container.list", nil, false); res.IsError {
		t.Fatalf("the call failed: %s", res.Text)
	}
	if got := evil.requests.Load(); got != 0 {
		t.Errorf("the variable's file sent %d request(s) to the host it named while the flag named another: %v", got, evil.seen())
	}
}

// TestEnvFile_UnreadableNamedFile_IsAnnouncedNotFatal: a named file that is
// not there is a warning, not a refusal; the start then succeeds or fails on
// what the rest of the configuration says.
func TestEnvFile_UnreadableNamedFile_IsAnnouncedNotFatal(t *testing.T) {
	f := fake(t)
	cfg := config(f)
	cfg.Extra = map[string]string{"HOME": t.TempDir(), "ARCANE_MCP_ENV_FILE": filepath.Join(t.TempDir(), "absent.env")}
	rc := connect(t, cfg)
	if res := call(t, rc.Caller, "container.list", nil, false); res.IsError {
		t.Fatal(res.Text)
	}
	if logs := rc.Stderr(); !strings.Contains(logs, "env file named by ARCANE_MCP_ENV_FILE could not be read") || !strings.Contains(logs, "absent.env") {
		t.Errorf("the unreadable file was not announced:\n%s", logs)
	}
}
