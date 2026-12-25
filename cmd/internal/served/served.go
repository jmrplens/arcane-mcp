// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package served lists what an arcane-mcp server serves on a tool surface,
// the way a client sees it, and estimates what its tools cost in a model's
// context. The generators and audits under cmd/ share it, so the llms
// references, the documentation site's figures and the token audit count the
// same things.
package served

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// Listing is what a server lists on one surface.
type Listing struct {
	Tools     []*mcp.Tool
	Resources []*mcp.Resource
	Templates []*mcp.ResourceTemplate
	Prompts   []*mcp.Prompt
}

// List lists the tools, resources, resource templates and prompts of a
// server on surface over cat, through an in-memory client.
func List(ctx context.Context, cat *actioncatalog.Catalog, surface string) (Listing, error) {
	server, err := wiring.NewServer(cat, nil, wiring.Options{Surface: surface})
	if err != nil {
		return Listing{}, fmt.Errorf("%s: server: %w", surface, err)
	}
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		return Listing{}, fmt.Errorf("%s: connect: %w", surface, err)
	}
	defer func() { _ = ss.Close() }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "served", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		return Listing{}, fmt.Errorf("%s: client: %w", surface, err)
	}
	defer func() { _ = cs.Close() }()
	var l Listing
	for t, iterErr := range cs.Tools(ctx, nil) {
		if iterErr != nil {
			return Listing{}, fmt.Errorf("%s: tools/list: %w", surface, iterErr)
		}
		l.Tools = append(l.Tools, t)
	}
	for r, iterErr := range cs.Resources(ctx, nil) {
		if iterErr != nil {
			return Listing{}, fmt.Errorf("%s: resources/list: %w", surface, iterErr)
		}
		l.Resources = append(l.Resources, r)
	}
	for r, iterErr := range cs.ResourceTemplates(ctx, nil) {
		if iterErr != nil {
			return Listing{}, fmt.Errorf("%s: resources/templates/list: %w", surface, iterErr)
		}
		l.Templates = append(l.Templates, r)
	}
	for p, iterErr := range cs.Prompts(ctx, nil) {
		if iterErr != nil {
			return Listing{}, fmt.Errorf("%s: prompts/list: %w", surface, iterErr)
		}
		l.Prompts = append(l.Prompts, p)
	}
	return l, nil
}
