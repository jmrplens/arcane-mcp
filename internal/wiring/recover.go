// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// panicText is what a caller learns of a recovered panic: the panic value
// and the stack go to the log only, since they can name paths, hosts or
// request fragments the caller is not owed.
const panicText = "internal error: the server hit a bug while handling this request and recovered. The request was not completed. Retry, or report it with the server log."

// recoverPanics turns a panic in a request handler into an error answer
// instead of letting it end the process. The SDK runs each request on its
// own goroutine without recovering, so one bug reached by one request would
// otherwise take down the stdio session or, over HTTP, every user of the
// process.
//
// A tools/call answers a tool error (IsError), which the model reads like
// any failed call; any other method answers JSON-RPC -32603. The panic is
// logged once at error level with its stack, as the defect it is.
//
// A panic in a goroutine the handler starts, and a runtime fatal error
// (concurrent map write, out of memory), cannot be recovered here.
func recoverPanics(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (result mcp.Result, err error) {
		defer func() {
			r := recover()
			if r == nil {
				return
			}
			slog.Error("recovered a panic while handling a request",
				"method", method,
				"panic", fmt.Sprint(r),
				"stack", string(debug.Stack()),
			)
			if method == "tools/call" {
				result = &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: panicText}}}
				err = nil
				return
			}
			result = nil
			err = &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: "internal error"}
		}()
		return next(ctx, method, req)
	}
}
