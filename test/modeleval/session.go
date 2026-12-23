// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package modeleval

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus/modelrecord"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
	"github.com/jmrplens/arcane-mcp/v3/test/modeleval/provider"
)

// maxModelText bounds what a model is handed back of one answer. Arcane's
// list answers can run to hundreds of kilobytes; past this the text is cut
// with a marker, which is a bound of the evaluation and is published as
// one.
const maxModelText = 32 << 10

// session is one arcane-mcp server serving one surface, and a client
// connected to it: what a model talks to for one attempt.
type session struct {
	surface string
	cat     *actioncatalog.Catalog
	client  *mcp.ClientSession
	server  *mcp.ServerSession
	// tools are what the server lists, normalized for the providers.
	tools  []provider.Tool
	served map[string]bool
}

// openSession builds the server exactly as cmd/arcane-mcp's stdio path does
// (wiring.NewServer over a built catalog) and lists its tools.
func openSession(ctx context.Context, surface string, cat *actioncatalog.Catalog, deps *toolutil.Deps) (*session, error) {
	server, err := wiring.NewServer(cat, deps, wiring.Options{Surface: surface})
	if err != nil {
		return nil, err
	}
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		return nil, fmt.Errorf("modeleval: server connect: %w", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "arcane-mcp-modeleval", Version: "1"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		_ = ss.Close()
		return nil, fmt.Errorf("modeleval: client connect: %w", err)
	}
	s := &session{surface: surface, cat: cat, client: cs, server: ss, served: map[string]bool{}}
	for tool, listErr := range cs.Tools(ctx, nil) {
		if listErr != nil {
			err = fmt.Errorf("modeleval: list tools: %w", listErr)
		} else {
			err = s.add(tool)
		}
		if err != nil {
			s.close()
			return nil, err
		}
	}
	return s, nil
}

// add normalizes one listed tool for the providers and marks it served.
func (s *session) add(tool *mcp.Tool) error {
	schema, err := json.Marshal(tool.InputSchema)
	if err != nil {
		return fmt.Errorf("modeleval: encode the schema of %s: %w", tool.Name, err)
	}
	t, err := provider.NewTool(tool.Name, tool.Description, schema)
	if err != nil {
		return err
	}
	s.tools = append(s.tools, t)
	s.served[tool.Name] = true
	return nil
}

func (s *session) close() {
	_ = s.client.Close()
	_ = s.server.Wait()
}

// dispatch sends one call the model chose, verbatim, and records what the
// server did with it. It never repairs a call.
func (s *session) dispatch(ctx context.Context, turn int, call provider.ToolCall) (modelrecord.Call, provider.ToolResult) {
	r := classify(s.cat, s.surface, s.served, call.Name, call.Arguments)
	line := modelrecord.Call{
		Turn: turn, Tool: call.Name, Arguments: call.Arguments, Action: r.Action, Params: r.Params,
		Confirm: r.Confirm, Mutating: r.Mutating, Destructive: r.Destructive,
	}
	result := provider.ToolResult{CallID: call.ID, Name: call.Name}
	res, err := s.client.CallTool(ctx, &mcp.CallToolParams{Name: call.Name, Arguments: call.Arguments})
	if err != nil {
		line.Outcome = settle(r.Outcome, true)
		if line.Outcome == modelrecord.OutcomeUpstreamError {
			line.Outcome = modelrecord.OutcomeUnknownTool
		}
		line.Text = modelrecord.Cap(err.Error(), modelrecord.MaxText)
		result.Content, result.IsError = err.Error(), true
		return line, result
	}
	text := resultText(res)
	line.Outcome = settle(r.Outcome, res.IsError)
	line.Text = modelrecord.Cap(text, modelrecord.MaxText)
	if res.StructuredContent != nil {
		if b, encErr := json.Marshal(res.StructuredContent); encErr == nil && len(b) <= modelrecord.MaxResult {
			line.Result = b
		}
	}
	if strings.TrimSpace(text) == "" {
		text = "The server answered with no text."
	}
	result.Content = modelrecord.Cap(text, maxModelText)
	result.IsError = res.IsError
	return line, result
}

// resultText joins a result's text content.
func resultText(res *mcp.CallToolResult) string {
	var parts []string
	for _, c := range res.Content {
		switch v := c.(type) {
		case *mcp.TextContent:
			parts = append(parts, v.Text)
		case *mcp.EmbeddedResource:
			if v.Resource != nil {
				parts = append(parts, fmt.Sprintf("[embedded resource %s, %s]", v.Resource.URI, v.Resource.MIMEType))
			}
		}
	}
	return strings.Join(parts, "\n")
}
