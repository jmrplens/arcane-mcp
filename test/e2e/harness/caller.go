// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package harness

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
)

// TransportEnv selects how the live suite reaches arcane-mcp.
const TransportEnv = "E2E_TRANSPORT"

// Transports E2E_TRANSPORT accepts.
const (
	// TransportInProc builds the server in the test process and talks to it
	// over in-memory transports: a debugging switch, which skips the
	// binary's startup, configuration loading and transport.
	TransportInProc = "inproc"
	// TransportStdio starts the real binary per scenario and surface and
	// talks to it over its stdin and stdout (the default).
	TransportStdio = "stdio"
	// TransportHTTP starts the real binary with --http, one process per
	// configuration, and opens a Streamable HTTP session per scenario and
	// surface.
	TransportHTTP = "http"
)

// TransportFromEnv returns E2E_TRANSPORT, stdio when unset: the live suite
// drives the real binary unless asked otherwise.
func TransportFromEnv() (string, error) {
	switch v := os.Getenv(TransportEnv); v {
	case "":
		return TransportStdio, nil
	case TransportInProc, TransportStdio, TransportHTTP:
		return v, nil
	default:
		return "", fmt.Errorf("%s=%q: want inproc, stdio or http", TransportEnv, v)
	}
}

// stopGrace bounds how long a server may take to leave after its client
// closes stdin or it receives SIGTERM.
const stopGrace = 15 * time.Second

// RemoteCaller is a surfacecall.Caller whose session talks to a real
// arcane-mcp process. Close it with its own Close, not the embedded
// Caller's, which only knows in-process servers.
type RemoteCaller struct {
	*surfacecall.Caller
	stderr *SyncBuffer
	close  func() error
}

// Close ends the session (and, on stdio, the process: it closes stdin and
// waits for a clean exit).
func (r *RemoteCaller) Close() error { return r.close() }

// Stderr is what the server process has logged so far.
func (r *RemoteCaller) Stderr() string { return r.stderr.String() }

// Audit reads the server's audit records from its stderr. Over HTTP the
// process, and so the log, is shared by every session on it.
func (r *RemoteCaller) Audit() *AuditLog { return NewAuditLog(r.stderr) }

func clientImpl() *mcp.Implementation {
	return &mcp.Implementation{Name: "arcane-mcp-e2e", Version: "test"}
}

// ConnectStdio starts bin in workdir with cfg's environment and connects an
// MCP client over its stdin and stdout. stderr collects the server's logs.
func ConnectStdio(ctx context.Context, bin, workdir string, cfg ServerConfig, args ...string) (*RemoteCaller, error) {
	cmd := exec.Command(bin, args...) //nolint:gosec,noctx // the binary under test; the session's Close ends it
	cmd.Dir = workdir
	cmd.Env = cfg.Environ()
	stderr := &SyncBuffer{}
	cmd.Stderr = stderr
	DieWithParent(cmd)
	transport := &mcp.CommandTransport{Command: cmd, TerminateDuration: stopGrace}
	cs, err := mcp.NewClient(clientImpl(), nil).Connect(ctx, transport, nil)
	if err != nil {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
		return nil, fmt.Errorf("connect over stdio: %w; stderr:\n%s", err, stderr.String())
	}
	surface := cfg.Surface
	if surface == "" {
		surface = "dynamic"
	}
	return &RemoteCaller{
		Caller: &surfacecall.Caller{Surface: surface, Session: cs},
		stderr: stderr,
		close: func() error {
			if closeErr := cs.Close(); closeErr != nil {
				return fmt.Errorf("close stdio session: %w; stderr:\n%s", closeErr, stderr.String())
			}
			return nil
		},
	}, nil
}

// headerTransport adds fixed headers to every request.
type headerTransport struct {
	header http.Header
	next   http.RoundTripper
}

func (h headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for k, vs := range h.header {
		for _, v := range vs {
			r.Header.Add(k, v)
		}
	}
	return h.next.RoundTrip(r) //nolint:wrapcheck // a transparent RoundTripper
}

// HTTPClientWith returns an HTTP client that sends header on every request.
func HTTPClientWith(header http.Header) *http.Client {
	return &http.Client{Transport: headerTransport{header: header, next: http.DefaultTransport}}
}

// ConnectHTTP opens a Streamable HTTP session on p for surface, sending
// header (a bearer token, an X-Arcane-API-Key) on every request.
func ConnectHTTP(ctx context.Context, p *Process, surface string, header http.Header) (*RemoteCaller, error) {
	transport := &mcp.StreamableClientTransport{Endpoint: p.URL, HTTPClient: HTTPClientWith(header)}
	cs, err := mcp.NewClient(clientImpl(), nil).Connect(ctx, transport, nil)
	if err != nil {
		return nil, fmt.Errorf("connect over HTTP: %w; stderr:\n%s", err, p.Stderr())
	}
	return &RemoteCaller{
		Caller: &surfacecall.Caller{Surface: surface, Session: cs},
		stderr: p.stderr,
		close: func() error {
			if closeErr := cs.Close(); closeErr != nil {
				return fmt.Errorf("close HTTP session: %w", closeErr)
			}
			return nil
		},
	}, nil
}

// MaxIdleHTTP bounds the pooled HTTP processes that no session uses. A
// configuration that no session uses any more is kept for reuse until more
// than MaxIdleHTTP of them are idle, and then the one idle longest is
// stopped. Without the bound every configuration of the run, each scenario's
// own users and keys included, kept a process of about 75 MB to the end:
// the http leg of a CI run reached the swap of its 7.7 GB runner
// in the user scenarios, both managers' SQLite queries stalled for up to a
// minute, and Arcane stopped itself when its actor host's health check
// timed out ("francis host failed").
const MaxIdleHTTP = 8

// pooled is an HTTP process of the pool, with the sessions open on it and
// the launcher's clock when one was last opened or closed.
type pooled struct {
	p        *Process
	sessions int
	used     uint64
}

// Launcher starts arcane-mcp for the live suite over one transport: a
// process per caller on stdio, a process per configuration on HTTP (each
// caller is then a session of its own on it), of which at most MaxIdleHTTP
// stay running with no session.
type Launcher struct {
	Transport string
	bin       string
	dir       string
	mu        sync.Mutex
	procs     map[string]*pooled
	// maxIdle is MaxIdleHTTP, smaller in the harness's own tests.
	maxIdle int
	// clock orders the uses of the pool: a counter, so that two uses never
	// tie as two clock readings can.
	clock uint64
	// stopErrs are the errors of idle processes stopped before Close, which
	// reports them with its own.
	stopErrs []error
}

// NewLauncher builds (or takes from E2E_SERVER_BINARY) the binary into a
// temporary directory that Close removes.
func NewLauncher(ctx context.Context, transport string) (*Launcher, error) {
	if transport != TransportStdio && transport != TransportHTTP {
		return nil, fmt.Errorf("launcher: transport %q is not stdio or http", transport)
	}
	dir, err := os.MkdirTemp("", "arcane-mcp-e2e-transport-")
	if err != nil {
		return nil, fmt.Errorf("launcher: %w", err)
	}
	bin, err := ServerBinary(ctx, dir)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	return &Launcher{Transport: transport, bin: bin, dir: dir, procs: map[string]*pooled{}, maxIdle: MaxIdleHTTP}, nil
}

// Connect returns a caller on cfg.Surface backed by the binary.
func (l *Launcher) Connect(ctx context.Context, cfg ServerConfig) (*RemoteCaller, error) {
	if l.Transport == TransportStdio {
		return ConnectStdio(ctx, l.bin, l.dir, cfg)
	}
	p, release, err := l.process(ctx, cfg)
	if err != nil {
		return nil, err
	}
	rc, err := ConnectHTTP(ctx, p, cfg.Surface, nil)
	if err != nil {
		release()
		return nil, err
	}
	closeSession := rc.close
	rc.close = func() error {
		defer release()
		return closeSession()
	}
	return rc, nil
}

// process is the pooled HTTP process of cfg, started when there is none (or
// the last one died), with one more session counted on it. release, called
// once when that session has ended, counts it off and stops the processes
// idle longest beyond MaxIdleHTTP.
func (l *Launcher) process(ctx context.Context, cfg ServerConfig) (p *Process, release func(), err error) {
	if l.Transport != TransportHTTP {
		return nil, nil, errors.New("launcher: a pooled process exists only over http")
	}
	key := cfg.key()
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.procs[key]
	if ok {
		select {
		case <-e.p.Done():
			ok = false // it died: start another (the sessions on it saw it fail)
		default:
		}
	}
	if !ok {
		started, startErr := StartHTTP(ctx, l.bin, l.dir, cfg)
		if startErr != nil {
			return nil, nil, startErr
		}
		e = &pooled{p: started}
		l.procs[key] = e
	}
	e.sessions++
	l.clock++
	e.used = l.clock
	var once sync.Once
	return e.p, func() { once.Do(func() { l.release(e) }) }, nil
}

// release counts a session of e off and stops, with SIGTERM, the idle
// processes beyond MaxIdleHTTP, the one idle longest first. Their errors
// wait for Close.
func (l *Launcher) release(e *pooled) {
	l.mu.Lock()
	e.sessions--
	l.clock++
	e.used = l.clock
	var idle []string
	for k, c := range l.procs {
		if c.sessions == 0 {
			idle = append(idle, k)
		}
	}
	var stop []*Process
	if len(idle) > l.maxIdle {
		sort.Slice(idle, func(i, j int) bool { return l.procs[idle[i]].used < l.procs[idle[j]].used })
		for _, k := range idle[:len(idle)-l.maxIdle] {
			stop = append(stop, l.procs[k].p)
			delete(l.procs, k)
		}
	}
	l.mu.Unlock()
	for _, p := range stop {
		if err := p.Stop(stopGrace); err != nil {
			l.mu.Lock()
			l.stopErrs = append(l.stopErrs, err)
			l.mu.Unlock()
		}
	}
}

// Close stops every pooled HTTP process with SIGTERM, reports any that did
// not exit cleanly, those stopped earlier for being idle included, and
// removes the temporary directory. It is called once every session has
// ended (the suite calls it after m.Run): a release still stopping an idle
// process at the same time could add its error after Close read them.
func (l *Launcher) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	errs := l.stopErrs
	l.stopErrs = nil
	for _, e := range l.procs {
		if err := e.p.Stop(stopGrace); err != nil {
			errs = append(errs, err)
		}
	}
	l.procs = map[string]*pooled{}
	if err := os.RemoveAll(l.dir); err != nil {
		errs = append(errs, fmt.Errorf("launcher: %w", err))
	}
	return errors.Join(errs...)
}
