// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// methodInitialize is the MCP handshake method whose answer RecordInitialize
// reads.
const methodInitialize = "initialize"

// initialized holds, for each server session that ran initialize and has not
// ended, what the handshake left: *mcp.ServerSession to initialization.
var initialized sync.Map

// initialization is what initialize left in a session.
type initialization struct {
	// params is the initialize request's own parameters, the pointer the
	// SDK stores as the session's InitializeParams. A later server/discover
	// replaces it with parameters of its own, and with them the session's
	// version.
	params *mcp.InitializeParams
	// version is the protocol version the handshake settled on (the
	// InitializeResult's), not the one the client asked for.
	version string
}

// RecordInitialize is a receiving middleware that records, for each session,
// the protocol version its initialize settled on, so the confirmation of a
// destructive call can follow the version the SDK follows (roundTrip). The
// record is removed when the session ends. Every server that dispatches
// actions installs it (wiring.NewServer).
//
// The parameters recorded are the request's own, the pointer the SDK stored:
// reading the session's InitializeParams after the handler returned could
// pick up those of a server/discover that ran meanwhile (calls are served
// concurrently) and pair them with initialize's version.
func RecordInitialize(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		res, err := next(ctx, method, req)
		if method != methodInitialize || err != nil {
			return res, err
		}
		// A server receives initialize as a ServerRequest; mcp.InitializeRequest
		// is the client's side of it.
		ir, isServer := req.(*mcp.ServerRequest[*mcp.InitializeParams])
		init, answered := res.(*mcp.InitializeResult)
		if isServer && answered && init != nil {
			recordInitialize(ir.Session, ir.Params, init.ProtocolVersion)
		}
		return res, err
	}
}

// recordInitialize records, for ss, the parameters of its initialize and the
// version that initialize settled on, and forgets them when ss ends. The SDK
// refuses a second initialize, so a session is recorded at most once; the
// first record stands.
func recordInitialize(ss *mcp.ServerSession, params *mcp.InitializeParams, version string) {
	if _, loaded := initialized.LoadOrStore(ss, initialization{params: params, version: version}); loaded {
		return
	}
	go func() {
		_ = ss.Wait()
		initialized.Delete(ss)
	}()
}

// negotiatedVersion is the protocol version ss speaks, as go-sdk v1.9 reckons
// it when it decides whether an input-required result goes to the client or
// is fulfilled by the SDK itself with elicitation/create. The SDK keeps that
// version unexported; it is rebuilt from what sets it:
//
//   - initialize: the version the handshake settled on, which may be older
//     than the one the client asked for (RecordInitialize);
//   - the first call of a session on protocol 2026-07-28 or later, or a
//     server/discover: the version that request declared, which is also
//     what the session's InitializeParams then hold (a server/discover
//     replaces the parameters initialize left, and with them the version);
//   - a stateless HTTP request on an older protocol: the version of its
//     header, which the SDK puts in the InitializeParams it makes up.
//
// A session with no InitializeParams has no version ("", older than any).
func negotiatedVersion(ss *mcp.ServerSession) string {
	ip := ss.InitializeParams()
	if ip == nil {
		return ""
	}
	if v, ok := initialized.Load(ss); ok {
		if rec, _ := v.(initialization); rec.params == ip {
			return rec.version
		}
	}
	return ip.ProtocolVersion
}
