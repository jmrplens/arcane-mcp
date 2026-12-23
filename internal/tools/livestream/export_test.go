// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package livestream

import (
	"context"
	"io"
	"net/http"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// ParseExec exposes parseExec for edge cases a fake terminal cannot produce
// reliably (a garbled exit status).
var ParseExec = parseExec

// AttachFailure exposes attachFailure for a write that fails, which a fake
// server cannot produce reliably: the first write after a close can succeed.
var AttachFailure = attachFailure

// AttachWindow exposes attachWindow: a test of the default window through
// the handler would have to wait for it.
var AttachWindow = attachWindow

// DecodeLogLine exposes decodeLogLine to the frame fuzzer, which feeds it
// frames far faster than a WebSocket fake could.
var DecodeLogLine = decodeLogLine

// ReadSSE runs readSSE over body without a progress reporter or a window,
// for the frame fuzzer (an HTTP fake per input would make it crawl).
func ReadSSE(body io.Reader, maxEvents int, maxBytes int64) ([]any, toolutil.StopReason) {
	return readSSE(context.Background(), nil, &http.Response{Body: io.NopCloser(body)}, maxEvents, maxBytes)
}
