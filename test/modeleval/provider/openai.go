// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package provider

import (
	"context"
	"encoding/json"
	"strings"
)

type openAIAdapter struct {
	http httpBase
	base string
}

func (a *openAIAdapter) Spec() Spec { return a.http.spec }

type openAIFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
	Arguments   string          `json:"arguments,omitempty"`
}

type openAITool struct {
	Type     string         `json:"type"`
	Function openAIFunction `json:"function"`
}

type openAIToolCall struct {
	ID       string         `json:"id"`
	Type     string         `json:"type"`
	Function openAIFunction `json:"function"`
}

type openAIMessage struct {
	Role       string           `json:"role"`
	Content    *string          `json:"content"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
}

type openAIResponse struct {
	Choices []struct {
		Message      json.RawMessage `json:"message"`
		FinishReason string          `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

// Call sends one chat completions request.
func (a *openAIAdapter) Call(ctx context.Context, req Request) (Response, error) {
	payload := map[string]any{"model": a.http.spec.Model}
	field := a.http.spec.MaxTokensField
	if field == "" {
		field = OptionMaxTokens
	}
	payload[field] = a.http.spec.MaxTokens
	if a.http.spec.Temperature != nil {
		payload["temperature"] = *a.http.spec.Temperature
	}
	if a.http.spec.ReasoningEffort != "" {
		payload["reasoning_effort"] = a.http.spec.ReasoningEffort
	}
	messages := []any{}
	if req.System != "" {
		messages = append(messages, openAIMessage{Role: "system", Content: new(req.System)})
	}
	for _, m := range req.Messages {
		messages = append(messages, openAIMessagesOf(m)...)
	}
	payload["messages"] = messages
	if len(req.Tools) > 0 {
		tools := make([]openAITool, 0, len(req.Tools))
		for _, t := range req.Tools {
			tools = append(tools, openAITool{Type: "function", Function: openAIFunction{Name: t.Name, Description: t.Description, Parameters: t.Schema}})
		}
		payload["tools"] = tools
	}
	headers := map[string]string{}
	if a.http.key != "" {
		headers["Authorization"] = "Bearer " + a.http.key
	}
	answer, raw, err := a.http.exchange(ctx, a.base+"/chat/completions", headers, payload)
	if err != nil {
		return answer, err
	}
	var decoded openAIResponse
	if err = json.Unmarshal(raw, &decoded); err != nil || len(decoded.Choices) == 0 {
		detail := "the answer has no choices"
		if err != nil {
			detail = "the answer is not a chat completions response: " + err.Error()
		}
		answer, err = a.http.fail(answer, StatusRequestError, detail)
		return answer, err
	}
	var message openAIMessage
	if err = json.Unmarshal(decoded.Choices[0].Message, &message); err != nil {
		answer, err = a.http.fail(answer, StatusRequestError, "the answer's message is malformed: "+err.Error())
		return answer, err
	}
	answer.Usage = Usage{InputTokens: decoded.Usage.PromptTokens, OutputTokens: decoded.Usage.CompletionTokens}
	// No echo: chat completions carries no signed content, and servers
	// differ on which extra message fields they accept back, so the
	// assistant turn is rebuilt from its text and calls.
	if message.Content != nil {
		answer.Text = *message.Content
	}
	for _, c := range message.ToolCalls {
		answer.Calls = append(answer.Calls, ToolCall{ID: c.ID, Name: c.Function.Name, Arguments: objectArguments([]byte(c.Function.Arguments))})
	}
	if decoded.Choices[0].FinishReason == "length" && len(answer.Calls) == 0 {
		answer.Detail = "the answer stopped at the token ceiling"
	}
	return answer, nil
}

// openAIMessagesOf translates one neutral message. Tool results travel as
// one message per result with the tool role.
func openAIMessagesOf(m Message) []any {
	switch m.Role {
	case RoleAssistant:
		out := openAIMessage{Role: "assistant"}
		if m.Text != "" || len(m.Calls) == 0 {
			out.Content = new(m.Text)
		}
		for _, c := range m.Calls {
			out.ToolCalls = append(out.ToolCalls, openAIToolCall{ID: c.ID, Type: "function", Function: openAIFunction{Name: c.Name, Arguments: string(c.Arguments)}})
		}
		return []any{out}
	case RoleTool:
		out := make([]any, 0, len(m.Results))
		for _, r := range m.Results {
			content := r.Content
			if r.IsError && !strings.HasPrefix(content, "Error") {
				content = "Error: " + content
			}
			out = append(out, openAIMessage{Role: "tool", ToolCallID: r.CallID, Content: new(content)})
		}
		return out
	default:
		return []any{openAIMessage{Role: "user", Content: new(m.Text)}}
	}
}
