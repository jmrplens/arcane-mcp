// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// RequestHandler builds a handler for a hand-written HTTP action: build
// turns arguments into the request, and the response is read like any
// other (JSON unwrapped, downloads returned as text or blobs).
func RequestHandler(build func(deps *Deps, args map[string]any) (arcane.Request, error)) Handler {
	return func(ctx context.Context, deps *Deps, _ *ActionSpec, args map[string]any) (*Result, error) {
		req, err := build(deps, args)
		if err != nil {
			return nil, err
		}
		req.Stream = true
		resp, err := deps.Client.Do(ctx, req) //nolint:bodyclose // ReadResponse closes the body
		if err != nil {
			return nil, err
		}
		return ReadResponse(ctx, deps, resp)
	}
}
