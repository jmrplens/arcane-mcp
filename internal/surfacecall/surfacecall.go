// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package surfacecall drives an in-process arcane-mcp server through any of
// its three tool surfaces with one call shape, so a scenario is written once
// and run on dynamic, meta and individual alike. Tests use it; it carries no
// test-only build tag so the unit suite can check it compiles and works.
package surfacecall

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/dynamic"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// Surfaces lists every surface, in the order scenarios run them.
var Surfaces = []string{config.SurfaceDynamic, config.SurfaceMeta, config.SurfaceIndividual}

// Caller calls catalog actions through one surface.
type Caller struct {
	Surface string
	Session *mcp.ClientSession
	server  *mcp.ServerSession
}

// Result is a decoded tool result.
type Result struct {
	IsError bool
	Text    string
	Data    map[string]any
	Raw     *mcp.CallToolResult
}

// Connect starts an in-memory server for surface over cat and connects a
// client to it.
func Connect(ctx context.Context, surface string, cat *actioncatalog.Catalog, deps *toolutil.Deps, policy toolutil.Policy) (*Caller, error) {
	server, err := wiring.NewServer(cat, deps, wiring.Options{Surface: surface, Policy: policy})
	if err != nil {
		return nil, err
	}
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		return nil, fmt.Errorf("server connect: %w", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "surfacecall", Version: "test"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		_ = ss.Close()
		return nil, fmt.Errorf("client connect: %w", err)
	}
	return &Caller{Surface: surface, Session: cs, server: ss}, nil
}

// Close ends the session.
func (c *Caller) Close() error {
	err := c.Session.Close()
	_ = c.server.Wait()
	if err != nil {
		return fmt.Errorf("close client session: %w", err)
	}
	return nil
}

// Call runs the action id with params through the caller's surface.
func (c *Caller) Call(ctx context.Context, id string, params map[string]any, confirm bool) (*Result, error) {
	domain, action, ok := strings.Cut(id, ".")
	if !ok {
		return nil, fmt.Errorf("action id %q is not domain.action", id)
	}
	if params == nil {
		params = map[string]any{}
	}
	var name string
	var args map[string]any
	switch c.Surface {
	case config.SurfaceDynamic:
		name = dynamic.ExecuteToolName
		args = map[string]any{"action": id, "params": params}
		if confirm {
			args["confirm"] = true
		}
	case config.SurfaceMeta:
		name = actioncatalog.MetaToolName(domain)
		args = map[string]any{"action": action, "params": params}
		if confirm {
			args["confirm"] = true
		}
	case config.SurfaceIndividual:
		name = actioncatalog.IndividualToolName(id)
		args = make(map[string]any, len(params)+1)
		maps.Copy(args, params)
		if confirm {
			args["confirm"] = true
		}
	default:
		return nil, fmt.Errorf("unknown surface %q", c.Surface)
	}
	res, err := c.Session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return nil, fmt.Errorf("call %s: %w", name, err)
	}
	return decode(res)
}

func decode(res *mcp.CallToolResult) (*Result, error) {
	out := &Result{IsError: res.IsError, Raw: res}
	var texts []string
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			texts = append(texts, t.Text)
		}
	}
	out.Text = strings.Join(texts, "\n")
	if res.StructuredContent != nil {
		raw, err := json.Marshal(res.StructuredContent)
		if err != nil {
			return nil, fmt.Errorf("encode structured content: %w", err)
		}
		if err = json.Unmarshal(raw, &out.Data); err != nil {
			return nil, fmt.Errorf("decode structured content: %w", err)
		}
	}
	return out, nil
}
