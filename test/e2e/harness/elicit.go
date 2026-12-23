// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package harness

import (
	"context"
	"fmt"
	"os/exec"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
)

// Protocol versions a client can ask for: from 2026-07-28 a destructive
// call's confirmation question travels in an input-required result that the
// client answers by retrying the call (SEP-2322); before it, the server asks
// with an elicitation/create request while the call waits (D22).
const (
	ProtocolInputRequired = "2026-07-28"
	ProtocolServerRequest = "2025-11-25"
)

// ClientSession is a session of a client configured by the test (an
// elicitation handler, a protocol version) on the binary under test. Close
// it with its own Close; Caller calls actions on its surface.
type ClientSession struct {
	// Caller calls catalog actions through the session's surface. Its
	// Close is not to be used: it knows only in-process servers.
	Caller *surfacecall.Caller
	stderr *SyncBuffer
	close  func() error
}

// Stderr is what the server process has logged so far (its audit log
// included). Over HTTP the process is shared by every session on it.
func (s *ClientSession) Stderr() string { return s.stderr.String() }

// Audit reads the server's audit records from its stderr (over HTTP the
// process's, shared with its other sessions: read after a Mark).
func (s *ClientSession) Audit() *AuditLog { return NewAuditLog(s.stderr) }

// Close ends the session (and, on stdio, the process).
func (s *ClientSession) Close() error { return s.close() }

// ConnectWith is Connect for a client the test configures: opts (an
// elicitation handler) and session options (a protocol version). Over
// stdio it starts a process of its own; over HTTP it opens a session on the
// pooled process of cfg.
func (l *Launcher) ConnectWith(ctx context.Context, cfg ServerConfig, opts *mcp.ClientOptions, sopts *mcp.ClientSessionOptions) (*ClientSession, error) {
	surface := cfg.Surface
	if surface == "" {
		surface = "dynamic"
	}
	if l.Transport == TransportStdio {
		cmd := exec.Command(l.bin) //nolint:gosec,noctx // the binary under test; the session's Close ends it
		cmd.Dir = l.dir
		cmd.Env = cfg.Environ()
		stderr := &SyncBuffer{}
		cmd.Stderr = stderr
		DieWithParent(cmd)
		transport := &mcp.CommandTransport{Command: cmd, TerminateDuration: stopGrace}
		cs, err := mcp.NewClient(clientImpl(), opts).Connect(ctx, transport, sopts)
		if err != nil {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
			return nil, fmt.Errorf("connect over stdio: %w; stderr:\n%s", err, stderr.String())
		}
		return &ClientSession{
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
	p, release, err := l.process(ctx, cfg)
	if err != nil {
		return nil, err
	}
	transport := &mcp.StreamableClientTransport{Endpoint: p.URL, HTTPClient: HTTPClientWith(nil)}
	cs, err := mcp.NewClient(clientImpl(), opts).Connect(ctx, transport, sopts)
	if err != nil {
		release()
		return nil, fmt.Errorf("connect over HTTP: %w; stderr:\n%s", err, p.Stderr())
	}
	return &ClientSession{
		Caller: &surfacecall.Caller{Surface: surface, Session: cs},
		stderr: p.stderr,
		close: func() error {
			defer release()
			if closeErr := cs.Close(); closeErr != nil {
				return fmt.Errorf("close HTTP session: %w", closeErr)
			}
			return nil
		},
	}, nil
}
