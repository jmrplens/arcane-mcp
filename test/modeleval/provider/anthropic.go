// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package provider

import (
	"context"
	"encoding/json"
)

// anthropicVersion is the Messages API version header this adapter speaks.
const anthropicVersion = "2023-06-01"

type anthropicAdapter struct {
	http httpBase
	base string
}

func (a *anthropicAdapter) Spec() Spec { return a.http.spec }

type anthropicTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type anthropicBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   string          `json:"content,omitempty"`
	IsError   bool            `json:"is_error,omitempty"`
}

type anthropicMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type anthropicRequest struct {
	Model       string             `json:"model"`
	MaxTokens   int                `json:"max_tokens"`
	System      string             `json:"system,omitempty"`
	Messages    []anthropicMessage `json:"messages"`
	Tools       []anthropicTool    `json:"tools,omitempty"`
	Temperature *float64           `json:"temperature,omitempty"`
}

type anthropicResponse struct {
	Content    json.RawMessage `json:"content"`
	StopReason string          `json:"stop_reason"`
	Usage      struct {
		InputTokens              int `json:"input_tokens"`
		OutputTokens             int `json:"output_tokens"`
		CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
		CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	} `json:"usage"`
}

// Call sends one Messages API request.
func (a *anthropicAdapter) Call(ctx context.Context, req Request) (Response, error) {
	payload := anthropicRequest{
		Model:       a.http.spec.Model,
		MaxTokens:   a.http.spec.MaxTokens,
		System:      req.System,
		Temperature: a.http.spec.Temperature,
	}
	for _, t := range req.Tools {
		payload.Tools = append(payload.Tools, anthropicTool{Name: t.Name, Description: t.Description, InputSchema: t.Schema})
	}
	for _, m := range req.Messages {
		payload.Messages = append(payload.Messages, anthropicMessageOf(m))
	}
	answer, raw, err := a.http.exchange(ctx, a.base+"/v1/messages", map[string]string{
		"x-api-key":         a.http.key,
		"anthropic-version": anthropicVersion,
	}, payload)
	if err != nil {
		return answer, err
	}
	var decoded anthropicResponse
	if err = json.Unmarshal(raw, &decoded); err != nil {
		answer, err = a.http.fail(answer, StatusRequestError, "the answer is not a Messages API response: "+err.Error())
		return answer, err
	}
	var blocks []anthropicBlock
	if err = json.Unmarshal(decoded.Content, &blocks); err != nil {
		answer, err = a.http.fail(answer, StatusRequestError, "the answer's content is not a block list: "+err.Error())
		return answer, err
	}
	// Cache reads and writes are input the request was billed for; both are
	// added so the record's input figure is what was actually processed.
	answer.Usage = Usage{
		InputTokens:  decoded.Usage.InputTokens + decoded.Usage.CacheCreationInputTokens + decoded.Usage.CacheReadInputTokens,
		OutputTokens: decoded.Usage.OutputTokens,
	}
	answer.Echo = decoded.Content
	for _, b := range blocks {
		switch b.Type {
		case "text":
			answer.Text += b.Text
		case "tool_use":
			answer.Calls = append(answer.Calls, ToolCall{ID: b.ID, Name: b.Name, Arguments: objectArguments(b.Input)})
		}
	}
	if decoded.StopReason == "max_tokens" && len(answer.Calls) == 0 {
		answer.Detail = "the answer stopped at max_tokens"
	}
	return answer, nil
}

// anthropicMessageOf translates one neutral message. Tool results travel as
// a user message of tool_result blocks.
func anthropicMessageOf(m Message) anthropicMessage {
	switch m.Role {
	case RoleAssistant:
		if len(m.Echo) > 0 {
			return anthropicMessage{Role: "assistant", Content: m.Echo}
		}
		var blocks []anthropicBlock
		if m.Text != "" {
			blocks = append(blocks, anthropicBlock{Type: "text", Text: m.Text})
		}
		for _, c := range m.Calls {
			blocks = append(blocks, anthropicBlock{Type: "tool_use", ID: c.ID, Name: c.Name, Input: c.Arguments})
		}
		return anthropicMessage{Role: "assistant", Content: blocks}
	case RoleTool:
		blocks := make([]anthropicBlock, 0, len(m.Results))
		for _, r := range m.Results {
			blocks = append(blocks, anthropicBlock{Type: "tool_result", ToolUseID: r.CallID, Content: r.Content, IsError: r.IsError})
		}
		return anthropicMessage{Role: "user", Content: blocks}
	default:
		return anthropicMessage{Role: "user", Content: m.Text}
	}
}
