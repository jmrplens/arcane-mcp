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

var oneCall = []ToolCall{{ID: "c1", Name: "arcane_find_action", Arguments: json.RawMessage(`{"query":"x"}`)}}

// TestAnthropic_AssistantTurnsAndStopDetail: an assistant turn without an
// echo is rebuilt from its text (only when it has one) and its calls, and
// only an answer cut at max_tokens with no call says so.
func TestAnthropic_AssistantTurnsAndStopDetail(t *testing.T) {
	got := map[string]any{}
	url := server(t, 200, `{"content":[{"type":"text","text":"done"}],"stop_reason":"end_turn","usage":{}}`, got, nil)
	p, _ := New(Config{Spec: mustSpec(t, "anthropic:claude-x"), APIKey: "k", BaseURL: url})
	resp, err := p.Call(context.Background(), Request{Messages: []Message{
		{Role: RoleUser, Text: "hi"},
		{Role: RoleAssistant, Text: "looking", Calls: oneCall},
		{Role: RoleAssistant, Calls: oneCall},
	}})
	if err != nil || resp.Detail != "" {
		t.Fatalf("an answer that ended on its own: %+v, %v", resp, err)
	}
	messages := jsontree.Arr(t, got, "messages")
	withText := jsontree.Arr(t, messages[1], "content")
	if len(withText) != 2 || jsontree.Obj(t, withText[0])["text"] != "looking" || jsontree.Obj(t, withText[1])["type"] != "tool_use" {
		t.Errorf("assistant turn with text %v", withText)
	}
	if callsOnly := jsontree.Arr(t, messages[2], "content"); len(callsOnly) != 1 || jsontree.Obj(t, callsOnly[0])["type"] != "tool_use" {
		t.Errorf("assistant turn of calls only %v", callsOnly)
	}
	cut := server(t, 200, `{"content":[{"type":"text","text":"cu"}],"stop_reason":"max_tokens","usage":{}}`, nil, nil)
	p, _ = New(Config{Spec: mustSpec(t, "anthropic:claude-x"), APIKey: "k", BaseURL: cut})
	if resp, err = p.Call(context.Background(), Request{Messages: []Message{{Role: RoleUser, Text: "hi"}}}); err != nil || resp.Detail != "the answer stopped at max_tokens" {
		t.Errorf("an answer cut at max_tokens: %+v, %v", resp, err)
	}
}

// TestOpenAI_TurnsToolsAndFinishDetail: tools are sent only when there are
// some, an assistant turn carries content unless it is calls only, a tool
// result that is no error is sent as it is, and only an answer cut at the
// ceiling with no call says so.
func TestOpenAI_TurnsToolsAndFinishDetail(t *testing.T) {
	got := map[string]any{}
	url := server(t, 200, `{"choices":[{"message":{"content":"done"},"finish_reason":"stop"}],"usage":{}}`, got, nil)
	p, _ := New(Config{Spec: mustSpec(t, "openai:m"), APIKey: "k", BaseURL: url})
	resp, err := p.Call(context.Background(), Request{Messages: []Message{
		{Role: RoleUser, Text: "hi"},
		{Role: RoleAssistant, Calls: oneCall},
		{Role: RoleTool, Results: []ToolResult{{CallID: "c1", Name: "arcane_find_action", Content: "fine"}}},
		{Role: RoleAssistant, Text: "said"},
		{Role: RoleAssistant},
	}})
	if err != nil || resp.Detail != "" {
		t.Fatalf("an answer that ended on its own: %+v, %v", resp, err)
	}
	if _, sent := got["tools"]; sent {
		t.Errorf("tools sent without any: %v", got["tools"])
	}
	messages := jsontree.Arr(t, got, "messages")
	if len(messages) != 5 {
		t.Fatalf("messages %v", messages)
	}
	if c := jsontree.Obj(t, messages[1])["content"]; c != nil {
		t.Errorf("a turn of calls only has content %v", c)
	}
	if c := jsontree.Obj(t, messages[2])["content"]; c != "fine" {
		t.Errorf("a tool result that is no error became %v", c)
	}
	if c := jsontree.Obj(t, messages[3])["content"]; c != "said" {
		t.Errorf("a turn of text has content %v", c)
	}
	if c := jsontree.Obj(t, messages[4])["content"]; c != "" {
		t.Errorf("an empty turn has content %v", c)
	}
	cut := server(t, 200, `{"choices":[{"message":{"content":"cu"},"finish_reason":"length"}],"usage":{}}`, nil, nil)
	p, _ = New(Config{Spec: mustSpec(t, "openai:m"), APIKey: "k", BaseURL: cut})
	if resp, err = p.Call(context.Background(), Request{Messages: []Message{{Role: RoleUser, Text: "hi"}}}); err != nil || resp.Detail != "the answer stopped at the token ceiling" {
		t.Errorf("an answer cut at the ceiling: %+v, %v", resp, err)
	}
}

// TestExchange_StatusClasses: each status lands in its class, at the
// boundaries.
func TestExchange_StatusClasses(t *testing.T) {
	for _, tt := range []struct {
		status int
		want   string
	}{
		{200, StatusOK},
		{299, StatusOK},
		{300, StatusRequestError},
		{404, StatusRequestError},
		{429, StatusRateLimited},
		{499, StatusRequestError},
		{500, StatusServerError},
		{503, StatusServerError},
	} {
		url := server(t, tt.status, `{"content":[],"stop_reason":"end_turn","usage":{}}`, nil, nil)
		p, _ := New(Config{Spec: mustSpec(t, "anthropic:claude-x"), APIKey: "k", BaseURL: url})
		resp, _ := p.Call(context.Background(), Request{Messages: []Message{{Role: RoleUser, Text: "hi"}}})
		if resp.Status != tt.want || resp.HTTPStatus != tt.status {
			t.Errorf("HTTP %d: status %q, want %q", tt.status, resp.Status, tt.want)
		}
	}
}

// TestExchange_LatencyInMilliseconds: an answer's latency is in
// milliseconds. The server waits 50 ms before it answers, so the latency
// reads above zero even where the monotonic clock ticks coarsely (Windows
// reads a fast loopback answer as 0 ms), and microseconds read as
// milliseconds (50 000 and more) pass the 30 s hang guard's bound.
func TestExchange_LatencyInMilliseconds(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(50 * time.Millisecond)
		_, _ = io.WriteString(w, `{"content":[],"stop_reason":"end_turn","usage":{}}`)
	}))
	t.Cleanup(srv.Close)
	p, _ := New(Config{Spec: mustSpec(t, "anthropic:claude-x"), APIKey: "k", BaseURL: srv.URL})
	resp, err := p.Call(context.Background(), Request{Messages: []Message{{Role: RoleUser, Text: "hi"}}})
	if err != nil || resp.Status != StatusOK {
		t.Fatalf("a slow answer: %+v, %v", resp, err)
	}
	if resp.LatencyMS <= 0 || resp.LatencyMS >= 30_000 {
		t.Errorf("latency %v ms for an answer that took about 50 ms", resp.LatencyMS)
	}
}

// TestExchange_DetailBound: a failure's detail is kept whole up to the
// bound and cut past it.
func TestExchange_DetailBound(t *testing.T) {
	for _, tt := range []struct {
		size int
		cut  bool
	}{{maxDetail, false}, {maxDetail + 1, true}} {
		body := strings.Repeat("x", tt.size)
		p, _ := New(Config{Spec: mustSpec(t, "anthropic:claude-x"), APIKey: "k", BaseURL: server(t, 400, body, nil, nil)})
		resp, _ := p.Call(context.Background(), Request{Messages: []Message{{Role: RoleUser, Text: "hi"}}})
		if want := map[bool]string{false: body, true: body[:maxDetail] + "…(truncated)"}[tt.cut]; resp.Detail != want {
			t.Errorf("a detail of %d bytes became %d bytes", tt.size, len(resp.Detail))
		}
	}
}

// TestNew_DefaultClientBoundsACall: without a client of the caller's, a
// call is bounded at five minutes.
func TestNew_DefaultClientBoundsACall(t *testing.T) {
	p, err := New(Config{Spec: mustSpec(t, "anthropic:claude-x"), APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	a, ok := p.(*anthropicAdapter)
	if !ok {
		t.Fatalf("adapter %T", p)
	}
	if a.http.client.Timeout != 5*time.Minute {
		t.Errorf("timeout %v", a.http.client.Timeout)
	}
	mine := &http.Client{}
	p, _ = New(Config{Spec: mustSpec(t, "openai:m"), APIKey: "k", HTTPClient: mine})
	if o, isOpenAI := p.(*openAIAdapter); !isOpenAI || o.http.client != mine {
		t.Errorf("adapter %T: the caller's client was not used", p)
	}
}

// TestSpec_WireSpellsTemperatureExactly: a temperature is written with
// every digit it has.
func TestSpec_WireSpellsTemperatureExactly(t *testing.T) {
	if got := mustSpec(t, "openai:m;temperature=0.25").Wire()["temperature"]; got != "0.25" {
		t.Errorf("temperature 0.25 written %q", got)
	}
}

// TestFake_WrongArgsPlantsOnlyInAFact: the wrong-args fake plants its value
// in an argument whose truth is a fact; a step with only a literal keeps it.
func TestFake_WrongArgsPlantsOnlyInAFact(t *testing.T) {
	calls, _ := play(t, FakeWrongArgs, "R-22", "dynamic")
	if len(calls) == 0 {
		t.Fatal("no call")
	}
	p := jsontree.Obj(t, args(t, calls[len(calls)-1]), "params")
	if p["seconds"] == PlantedValue {
		t.Errorf("a literal argument was planted: %v", p)
	}
}

// TestFake_CallIDsCountFromOne:the fake numbers its calls from 1.
func TestFake_CallIDsCountFromOne(t *testing.T) {
	calls, _ := play(t, FakePerfect, "D-03", "dynamic")
	for i, c := range calls {
		if want := "fake-call-" + string(rune('1'+i)); c.ID != want {
			t.Errorf("call %d has ID %q, want %q", i, c.ID, want)
		}
	}
}
