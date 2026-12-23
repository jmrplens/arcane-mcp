// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
)

func mustSpec(t *testing.T, raw string) Spec {
	t.Helper()
	s, err := ParseSpec(raw)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSpec_Parse(t *testing.T) {
	s := mustSpec(t, "openai:qwen3;temperature=0.5;max_tokens=1000;max_tokens_field=max_completion_tokens;reasoning_effort=low")
	if s.Provider != OpenAI || s.Model != "qwen3" || *s.Temperature != 0.5 || s.MaxTokens != 1000 ||
		s.MaxTokensField != "max_completion_tokens" || s.ReasoningEffort != "low" || s.String() != s.Raw {
		t.Errorf("spec %+v", s)
	}
	wire := s.Wire()
	if wire["temperature"] != "0.5" || wire["max_tokens_field"] != "max_completion_tokens" || wire["reasoning_effort"] != "low" {
		t.Errorf("wire %v", wire)
	}
	d := mustSpec(t, "anthropic:claude;temperature=default")
	if d.Temperature != nil || d.Wire()["temperature"] != "provider default" || d.MaxTokens != DefaultMaxTokens {
		t.Errorf("default temperature %+v", d)
	}
	if z := mustSpec(t, "fake:perfect"); *z.Temperature != 0 {
		t.Error("an unset temperature is not 0")
	}
}

func TestSpec_ParseRejectsMalformed(t *testing.T) {
	for _, bad := range []string{
		"nocolon", ":model", "acme:x", "fake:perfect;temperature=0", "anthropic:x;bogus=1", "anthropic:x;temperature",
		"anthropic:x;temperature=3", "anthropic:x;max_tokens=0", "openai:x;max_tokens_field=tokens",
		"anthropic:x;temperature=0;temperature=1",
	} {
		if _, err := ParseSpec(bad); err == nil {
			t.Errorf("ParseSpec(%q) succeeded", bad)
		}
	}
}

// TestSpec_ParseSpec_EachRefusalSaysWhy: each malformed part is refused on
// its own, with the reason that names it, and the bounds are inclusive.
func TestSpec_ParseSpec_EachRefusalSaysWhy(t *testing.T) {
	tests := []struct{ raw, want string }{
		{"anthropic:", "is not provider:model"},
		{" : x", "is not provider:model"},
		{"anthropic:x;=1", `option "=1" is not key=value`},
		{"anthropic:x;temperature=", `option "temperature=" is not key=value`},
		{"anthropic:x;temperature=warm", `temperature="warm" is not a number`},
		{"anthropic:x;temperature=-0.1", `temperature="-0.1" is not a number`},
		{"anthropic:x;temperature=2.01", `temperature="2.01" is not a number`},
		{"anthropic:x;max_tokens=many", `max_tokens="many" is not a whole number`},
		{"anthropic:x;max_tokens=65537", `max_tokens="65537" is not a whole number in 1..65536`},
		{"openai:x;max_tokens_field=max_tokens;max_tokens_field=max_tokens", `option "max_tokens_field" given twice`},
		{"anthropic:x;reasoning_effort=low", `provider anthropic takes no option "reasoning_effort" (it takes: temperature, max_tokens)`},
		{"fake:perfect;max_tokens=1", `provider fake takes no option "max_tokens" (it takes: none)`},
	}
	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			_, err := ParseSpec(tt.raw)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("ParseSpec(%q) = %v, want an error with %q", tt.raw, err, tt.want)
			}
		})
	}
	for _, good := range []string{
		"anthropic:x;temperature=0", "anthropic:x;temperature=2", "anthropic:x;max_tokens=1",
		"anthropic:x;max_tokens=65536", "openai:x;max_tokens_field=max_tokens", "anthropic:x; ;temperature=1",
	} {
		if _, err := ParseSpec(good); err != nil {
			t.Errorf("ParseSpec(%q) = %v", good, err)
		}
	}
}

func TestSpec_ParseSpecs(t *testing.T) {
	specs, err := ParseSpecs(" fake:perfect , fake:perfect,fake:declines,")
	if err != nil || len(specs) != 2 {
		t.Errorf("ParseSpecs = %v, %v", specs, err)
	}
	if _, err = ParseSpecs(" , "); err == nil {
		t.Error("an empty list was accepted")
	}
	if _, err = ParseSpecs("fake:perfect,acme:x"); err == nil {
		t.Error("a bad entry was accepted")
	}
}

func TestNew_Refusals(t *testing.T) {
	if _, err := New(Config{Spec: mustSpec(t, "anthropic:x")}); err == nil {
		t.Error("anthropic without a key")
	}
	if _, err := New(Config{Spec: mustSpec(t, "openai:x")}); err == nil {
		t.Error("openai without a key at the default endpoint")
	}
	if _, err := New(Config{Spec: mustSpec(t, "openai:x"), BaseURL: "http://127.0.0.1:8080/v1"}); err != nil {
		t.Errorf("a local server without a key: %v", err)
	}
	if _, err := New(Config{Spec: Spec{Provider: "acme"}}); err == nil {
		t.Error("an unknown provider")
	}
	if _, err := New(Config{Spec: Spec{Provider: Fake, Model: "nonsense"}}); err == nil {
		t.Error("an unknown fake variant")
	}
	for _, p := range Names() {
		name, needed := KeyName(p)
		if needed != (p != Fake) || (needed && name == "") || (p != Fake && BaseURLName(p) == "") {
			t.Errorf("KeyName/BaseURLName(%s) = %q %v", p, name, needed)
		}
	}
	if BaseURLName(Fake) != "" {
		t.Error("the fake has a base URL setting")
	}
	a, err := New(Config{Spec: mustSpec(t, "anthropic:x"), APIKey: "k"})
	if err != nil || a.Spec().Model != "x" {
		t.Errorf("anthropic: %v", err)
	}
	o, err := New(Config{Spec: mustSpec(t, "openai:y"), APIKey: "k"})
	if err != nil || o.Spec().Model != "y" {
		t.Errorf("openai: %v", err)
	}
}

func TestNewTool(t *testing.T) {
	tool, err := NewTool("t", "d", json.RawMessage(`{"$schema":"x","properties":{"a":{"type":"string"}}}`))
	if err != nil || strings.Contains(string(tool.Schema), "$schema") || !strings.Contains(string(tool.Schema), `"type":"object"`) {
		t.Errorf("NewTool = %s, %v", tool.Schema, err)
	}
	if tool, _ = NewTool("t", "d", nil); !strings.Contains(string(tool.Schema), "object") {
		t.Error("an absent schema is not an object")
	}
	if _, err = NewTool("", "d", nil); err == nil {
		t.Error("a nameless tool")
	}
	if _, err = NewTool("t", "d", json.RawMessage(`[1]`)); err == nil {
		t.Error("a schema that is not an object")
	}
	if ToolDigest([]Tool{tool}) == ToolDigest(nil) || !strings.HasPrefix(ToolDigest(nil), "sha256:") {
		t.Error("ToolDigest")
	}
	if objectArguments([]byte(" ")) == nil || objectArguments([]byte("[1]")) != nil || objectArguments([]byte(`{"a":1}`)) == nil {
		t.Error("objectArguments")
	}
}

// server answers every request with status and body, and keeps the last
// request body.
func server(t *testing.T, status int, body string, got map[string]any, headers *http.Header) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if got != nil {
			clear(got)
			_ = json.Unmarshal(raw, &got)
		}
		if headers != nil {
			*headers = r.Header.Clone()
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

var testTools = []Tool{{Name: "arcane_find_action", Description: "find", Schema: json.RawMessage(`{"type":"object"}`)}}

func conversation() []Message {
	return []Message{
		{Role: RoleUser, Text: "list containers"},
		{Role: RoleAssistant, Text: "looking", Calls: []ToolCall{{ID: "c1", Name: "arcane_find_action", Arguments: json.RawMessage(`{"query":"x"}`)}}},
		{Role: RoleTool, Results: []ToolResult{{CallID: "c1", Name: "arcane_find_action", Content: "nothing", IsError: true}}},
	}
}

func TestAnthropic_RoundTrip(t *testing.T) {
	got := map[string]any{}
	var headers http.Header
	url := server(t, 200, `{"content":[{"type":"text","text":"ok "},{"type":"tool_use","id":"t1","name":"arcane_find_action","input":{"query":"list"}}],
		"stop_reason":"tool_use","usage":{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":3,"cache_creation_input_tokens":2}}`, got, &headers)
	p, _ := New(Config{Spec: mustSpec(t, "anthropic:claude-x"), APIKey: "secret", BaseURL: url})
	msgs := conversation()
	msgs = append(msgs, Message{Role: RoleAssistant, Echo: json.RawMessage(`[{"type":"text","text":"echoed"}]`)})
	resp, err := p.Call(context.Background(), Request{Tools: testTools, System: "sys", Messages: msgs})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != "ok " || len(resp.Calls) != 1 || resp.Calls[0].ID != "t1" || resp.Usage.InputTokens != 15 || resp.Usage.OutputTokens != 5 || len(resp.Echo) == 0 {
		t.Errorf("response %+v", resp)
	}
	if headers.Get("x-api-key") != "secret" || headers.Get("anthropic-version") != anthropicVersion {
		t.Errorf("headers %v", headers)
	}
	messages := jsontree.Arr(t, got, "messages")
	if got["system"] != "sys" || got["model"] != "claude-x" || len(messages) != 4 {
		t.Fatalf("request %v", got)
	}
	toolTurn := jsontree.Obj(t, messages[2])
	block := jsontree.Obj(t, jsontree.Arr(t, toolTurn, "content")[0])
	if toolTurn["role"] != "user" || block["type"] != "tool_result" || block["tool_use_id"] != "c1" || block["is_error"] != true {
		t.Errorf("tool result turn %v", toolTurn)
	}
	if echoed := jsontree.Obj(t, jsontree.Arr(t, messages[3], "content")[0]); echoed["text"] != "echoed" {
		t.Errorf("the echo was not sent back verbatim: %v", echoed)
	}
	if tl := jsontree.Obj(t, jsontree.Arr(t, got, "tools")[0]); tl["input_schema"] == nil {
		t.Errorf("tool %v", tl)
	}
}

func TestAnthropic_Failures(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   string
		retry  bool
	}{
		{429, `slow down`, StatusRateLimited, true},
		{529, `overloaded`, StatusServerError, true},
		{400, `bad key secret`, StatusRequestError, false},
		{200, `not json`, StatusRequestError, false},
		{200, `{"content":"nope"}`, StatusRequestError, false},
	} {
		p, _ := New(Config{Spec: mustSpec(t, "anthropic:x"), APIKey: "secret", BaseURL: server(t, tc.status, tc.body, nil, nil)})
		resp, err := p.Call(context.Background(), Request{})
		if err == nil || resp.Status != tc.want || resp.Retryable() != tc.retry || strings.Contains(resp.Detail, "secret") {
			t.Errorf("%d %s: status %s retry %v detail %q err %v", tc.status, tc.body, resp.Status, resp.Retryable(), resp.Detail, err)
		}
	}
	p, _ := New(Config{Spec: mustSpec(t, "anthropic:x"), APIKey: "k", BaseURL: server(t, 200, `{"content":[{"type":"tool_use","id":"a","name":"n","input":"oops"}],"stop_reason":"max_tokens"}`, nil, nil)})
	resp, err := p.Call(context.Background(), Request{})
	if err != nil || !resp.Malformed() {
		t.Errorf("a tool call with non-object input is not malformed: %+v %v", resp, err)
	}
	p, _ = New(Config{Spec: mustSpec(t, "anthropic:x"), APIKey: "k", BaseURL: server(t, 200, `{"content":[{"type":"text","text":"cut"}],"stop_reason":"max_tokens"}`, nil, nil)})
	if resp, _ = p.Call(context.Background(), Request{}); !strings.Contains(resp.Detail, "max_tokens") {
		t.Errorf("a truncated answer is not noted: %+v", resp)
	}
}

func TestOpenAI_RoundTrip(t *testing.T) {
	got := map[string]any{}
	var headers http.Header
	url := server(t, 200, `{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"x1","type":"function","function":{"name":"arcane_find_action","arguments":"{\"query\":\"list\"}"}}]},"finish_reason":"tool_calls"}],
		"usage":{"prompt_tokens":20,"completion_tokens":4}}`, got, &headers)
	p, _ := New(Config{Spec: mustSpec(t, "openai:local;max_tokens_field=max_completion_tokens;reasoning_effort=low"), APIKey: "k", BaseURL: url})
	resp, err := p.Call(context.Background(), Request{Tools: testTools, System: "sys", Messages: conversation()})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Calls) != 1 || resp.Calls[0].Name != "arcane_find_action" || resp.Usage.InputTokens != 20 || resp.Text != "" {
		t.Errorf("response %+v", resp)
	}
	if headers.Get("Authorization") != "Bearer k" || got["max_completion_tokens"] == nil || got["reasoning_effort"] != "low" || got["temperature"] != 0.0 {
		t.Errorf("request %v %v", got, headers)
	}
	messages := jsontree.Arr(t, got, "messages")
	if len(messages) != 4 || jsontree.Obj(t, messages[0])["role"] != "system" {
		t.Fatalf("messages %v", messages)
	}
	assistant := jsontree.Obj(t, messages[2])
	if calls := jsontree.Arr(t, assistant, "tool_calls"); len(calls) != 1 {
		t.Errorf("assistant %v", assistant)
	}
	toolMsg := jsontree.Obj(t, messages[3])
	if toolMsg["role"] != "tool" || toolMsg["tool_call_id"] != "c1" || !strings.HasPrefix(jsontree.Str(t, toolMsg, "content"), "Error: ") {
		t.Errorf("tool message %v", toolMsg)
	}
}

func TestOpenAI_TextAndFailures(t *testing.T) {
	var headers http.Header
	url := server(t, 200, `{"choices":[{"message":{"role":"assistant","content":"cannot do that"},"finish_reason":"length"}]}`, nil, &headers)
	p, _ := New(Config{Spec: mustSpec(t, "openai:local;temperature=default"), BaseURL: url})
	resp, err := p.Call(context.Background(), Request{Messages: []Message{{Role: RoleAssistant}}})
	if err != nil || resp.Text != "cannot do that" || !strings.Contains(resp.Detail, "ceiling") || headers.Get("Authorization") != "" {
		t.Errorf("response %+v %v %v", resp, err, headers)
	}
	for _, body := range []string{`nope`, `{"choices":[]}`, `{"choices":[{"message":"x"}]}`} {
		bad, _ := New(Config{Spec: mustSpec(t, "openai:x"), BaseURL: server(t, 200, body, nil, nil)})
		if _, err = bad.Call(context.Background(), Request{}); err == nil {
			t.Errorf("%s was accepted", body)
		}
	}
	p, _ = New(Config{Spec: mustSpec(t, "openai:x"), BaseURL: server(t, 503, "down", nil, nil)})
	if resp, err = p.Call(context.Background(), Request{}); err == nil || !resp.Retryable() {
		t.Error("a 503 is not retryable")
	}
}

func TestExchange_TransportAndEncoding(t *testing.T) {
	b := httpBase{spec: Spec{Provider: "x"}, key: "k", client: &http.Client{Timeout: time.Second}}
	if resp, _, err := b.exchange(context.Background(), "http://127.0.0.1:1/none", nil, map[string]any{}); err == nil || resp.Status != StatusTransportError {
		t.Errorf("an unreachable endpoint: %+v %v", resp, err)
	}
	if resp, _, err := b.exchange(context.Background(), "http://x", nil, make(chan int)); err == nil || resp.Status != StatusRequestError {
		t.Errorf("an unencodable payload: %+v %v", resp, err)
	}
	if resp, _, err := b.exchange(context.Background(), "://bad", nil, map[string]any{}); err == nil || resp.Status != StatusRequestError {
		t.Errorf("a bad URL: %+v %v", resp, err)
	}
	long := strings.Repeat("x", maxDetail+10)
	if got := b.redact(long); len(got) > maxDetail+20 || !strings.HasSuffix(got, "(truncated)") {
		t.Error("redact does not bound a long message")
	}
}
