// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package harness

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The real arcane-mcp binary, driven the way an MCP client drives it. The
// transport modules (test/e2e/stdio, test/e2e/http) and the live suite's
// E2E_TRANSPORT switch share these helpers: build the binary once, start it
// with an environment of its own, stop it with a signal and read its exit.

// ServerBinaryEnv names a prebuilt arcane-mcp binary to drive instead of
// building one (the Makefile targets build once and pass it on).
const ServerBinaryEnv = "E2E_SERVER_BINARY"

// ModuleRoot walks up from the working directory to the directory holding
// go.mod.
func ModuleRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("working directory: %w", err)
	}
	for {
		if _, statErr := os.Stat(filepath.Join(dir, "go.mod")); statErr == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("no go.mod above the working directory")
		}
		dir = parent
	}
}

// ServerBinary returns the binary E2E_SERVER_BINARY names (absolute, regular,
// executable) or builds ./cmd/arcane-mcp into dir and returns that.
func ServerBinary(ctx context.Context, dir string) (string, error) {
	if prebuilt := os.Getenv(ServerBinaryEnv); prebuilt != "" {
		abs, err := filepath.Abs(prebuilt)
		if err != nil {
			return "", fmt.Errorf("%s: %w", ServerBinaryEnv, err)
		}
		info, err := os.Stat(abs) //nolint:gosec // G703: the operator names the binary to run
		if err != nil {
			return "", fmt.Errorf("%s: %w", ServerBinaryEnv, err)
		}
		if !info.Mode().IsRegular() || !executable(abs, info) {
			return "", fmt.Errorf("%s names %s, which is not an executable file (mode %s)", ServerBinaryEnv, abs, info.Mode())
		}
		return abs, nil
	}
	root, err := ModuleRoot()
	if err != nil {
		return "", err
	}
	return BuildServer(ctx, root, dir)
}

// executable reports whether the file at path may be run: an execute bit
// on Unix; on Windows, which keeps no execute bits, an .exe name.
func executable(path string, info os.FileInfo) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Ext(path), ".exe")
	}
	return info.Mode().Perm()&0o111 != 0
}

// BuildServer builds ./cmd/arcane-mcp of the module at root into dir.
func BuildServer(ctx context.Context, root, dir string) (string, error) {
	out := filepath.Join(dir, "arcane-mcp")
	if runtime.GOOS == "windows" {
		out += ".exe"
	}
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-o", out, "./cmd/arcane-mcp") //nolint:gosec // G204: out is a path this harness chose
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if output, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("go build ./cmd/arcane-mcp: %w\n%s", err, output)
	}
	return out, nil
}

// ServerConfig is the configuration of one arcane-mcp process, passed as the
// environment variables internal/config reads. Zero fields are not set.
type ServerConfig struct {
	ArcaneURL        string
	APIKey           string
	Username         string
	Password         string
	EnvironmentID    string
	Surface          string
	ReadOnly         bool
	SafeMode         bool
	Exclude          []string
	MaxDownloadBytes int64
	Timeout          time.Duration
	HTTPToken        string
	LogLevel         string
	// Extra holds further variables (or overrides), verbatim.
	Extra map[string]string
}

// Environ returns the process environment for c: only what a child needs
// from the parent (PATH, TMPDIR, proxy and CA settings) plus c, so no
// ARCANE_* variable of the test process leaks into the server. HOME is not
// passed either: the server reads ~/.arcane-mcp.env, and the developer's own
// would configure every test. A test of that file sets HOME in Extra.
func (c ServerConfig) Environ() []string {
	vars := map[string]string{}
	for _, k := range []string{"PATH", "TMPDIR", "SSL_CERT_FILE", "SSL_CERT_DIR", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy", "GOCOVERDIR", "SYSTEMROOT"} {
		if v, ok := os.LookupEnv(k); ok {
			vars[k] = v
		}
	}
	set := func(k, v string) {
		if v != "" {
			vars[k] = v
		}
	}
	set("ARCANE_URL", c.ArcaneURL)
	set("ARCANE_API_KEY", c.APIKey)
	set("ARCANE_USERNAME", c.Username)
	set("ARCANE_PASSWORD", c.Password)
	set("ARCANE_ENVIRONMENT_ID", c.EnvironmentID)
	set("ARCANE_MCP_TOOL_SURFACE", c.Surface)
	if c.ReadOnly {
		vars["ARCANE_MCP_READ_ONLY"] = "true"
	}
	if c.SafeMode {
		vars["ARCANE_MCP_SAFE_MODE"] = "true"
	}
	set("ARCANE_MCP_EXCLUDE_TOOLS", strings.Join(c.Exclude, ","))
	if c.MaxDownloadBytes > 0 {
		vars["ARCANE_MCP_MAX_DOWNLOAD_BYTES"] = strconv.FormatInt(c.MaxDownloadBytes, 10)
	}
	if c.Timeout > 0 {
		vars["ARCANE_MCP_TIMEOUT"] = c.Timeout.String()
	}
	set("ARCANE_MCP_HTTP_TOKEN", c.HTTPToken)
	set("ARCANE_MCP_LOG_LEVEL", c.LogLevel)
	maps.Copy(vars, c.Extra)
	// A test's HOME names the home directory on every platform: on Windows
	// os.UserHomeDir reads USERPROFILE, so the server's ~/.arcane-mcp.env
	// would otherwise not be the test's file.
	if home, ok := c.Extra["HOME"]; ok {
		if _, set := c.Extra["USERPROFILE"]; !set {
			vars["USERPROFILE"] = home
		}
	}
	out := make([]string, 0, len(vars))
	for k, v := range vars {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

// key identifies c, for pooling processes with the same configuration.
func (c ServerConfig) key() string { return strings.Join(c.Environ(), "\x00") }

// SyncBuffer is a bytes.Buffer safe for a process writing while a test reads.
type SyncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write implements io.Writer.
func (b *SyncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p) //nolint:wrapcheck // bytes.Buffer.Write never fails
}

// String returns everything written so far.
func (b *SyncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// Len is how many bytes were written so far.
func (b *SyncBuffer) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Len()
}

// From returns what was written from offset off on ("" past the end).
func (b *SyncBuffer) From(off int) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if off >= b.buf.Len() {
		return ""
	}
	return string(b.buf.Bytes()[off:])
}

// Process is an arcane-mcp started with StartHTTP.
type Process struct {
	// URL is the MCP endpoint (http://127.0.0.1:<port>/mcp).
	URL string
	// Base is the server root (http://127.0.0.1:<port>).
	Base   string
	cmd    *exec.Cmd
	stderr *SyncBuffer
	done   chan struct{}
	err    error
}

// Stderr is what the process has logged so far.
func (p *Process) Stderr() string { return p.stderr.String() }

// Done is closed when the process has exited.
func (p *Process) Done() <-chan struct{} { return p.done }

// ExitCode is the process's exit code once Done is closed (-1 if killed by a
// signal).
func (p *Process) ExitCode() int { return p.cmd.ProcessState.ExitCode() }

// Terminate asks the process to shut down as a supervisor does: SIGTERM, or
// CTRL_BREAK to its process group on Windows (SignalTermination).
func (p *Process) Terminate() error {
	if err := SignalTermination(p.cmd.Process); err != nil {
		return fmt.Errorf("terminate arcane-mcp with %s: %w", TerminationSignalName, err)
	}
	return nil
}

// Stop asks the process to shut down (Terminate) and waits up to grace for
// it to exit, then kills it. It returns an error unless the process exited
// with status 0 within grace.
func (p *Process) Stop(grace time.Duration) error {
	select {
	case <-p.done:
	default:
		_ = p.Terminate()
		select {
		case <-p.done:
		case <-time.After(grace):
			_ = p.cmd.Process.Kill()
			<-p.done
			return fmt.Errorf("arcane-mcp did not exit within %s of %s; stderr:\n%s", grace, TerminationSignalName, p.Stderr())
		}
	}
	if p.err != nil {
		return fmt.Errorf("arcane-mcp exited with %w; stderr:\n%s", p.err, p.Stderr())
	}
	return nil
}

// FreeAddr returns a loopback address with a port that was free a moment
// ago.
func FreeAddr(ctx context.Context) (string, error) {
	var lc net.ListenConfig
	l, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("find a free port: %w", err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return addr, nil
}

// StartHTTP starts bin with --http on a free loopback port, in workdir (a
// .env there is never read, only reported), plus any extra args, and waits until
// /healthz answers. A port taken between FreeAddr and the server's own
// listen is retried. When cfg.Extra sets ARCANE_MCP_HTTP_ADDR, that address
// is used and --http is not passed, so the variable alone selects HTTP.
func StartHTTP(ctx context.Context, bin, workdir string, cfg ServerConfig, args ...string) (*Process, error) {
	if addr := cfg.Extra["ARCANE_MCP_HTTP_ADDR"]; addr != "" {
		return startHTTPOn(ctx, bin, workdir, cfg, addr, args)
	}
	var lastErr error
	for range 3 {
		addr, err := FreeAddr(ctx)
		if err != nil {
			return nil, err
		}
		p, err := startHTTPOn(ctx, bin, workdir, cfg, addr, append([]string{"--http", addr}, args...))
		if err == nil {
			return p, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

func startHTTPOn(ctx context.Context, bin, workdir string, cfg ServerConfig, addr string, args []string) (*Process, error) {
	// The process outlives ctx (which bounds only the start); Stop ends it.
	cmd := exec.Command(bin, args...) //nolint:gosec,noctx // the binary under test, stopped by Process.Stop
	cmd.Dir = workdir
	cmd.Env = cfg.Environ()
	PrepareForTermination(cmd)
	p := &Process{URL: "http://" + addr + "/mcp", Base: "http://" + addr, cmd: cmd, stderr: &SyncBuffer{}, done: make(chan struct{})}
	cmd.Stderr = p.stderr
	cmd.Stdout = p.stderr
	DieWithParent(cmd)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start arcane-mcp: %w", err)
	}
	go func() {
		p.err = cmd.Wait()
		close(p.done)
	}()
	hc := &http.Client{Timeout: time.Second}
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.Base+"/healthz", http.NoBody)
		if err != nil {
			_ = p.Stop(time.Second)
			return nil, fmt.Errorf("healthz request: %w", err)
		}
		resp, err := hc.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return p, nil
			}
		}
		select {
		case <-p.done:
			return nil, fmt.Errorf("arcane-mcp exited before serving (%w); stderr:\n%s", p.err, p.Stderr())
		case <-ctx.Done():
			_ = p.Stop(time.Second)
			return nil, fmt.Errorf("arcane-mcp not healthy on %s: %w; stderr:\n%s", addr, ctx.Err(), p.Stderr())
		case <-time.After(50 * time.Millisecond):
		}
	}
}
