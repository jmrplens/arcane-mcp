// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package modeleval

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus/modelrecord"
	"github.com/jmrplens/arcane-mcp/v3/test/modeleval/provider"
)

// The turn cap: how many provider requests one attempt may make. It is a
// multiple of the case's steps plus a margin; the multiple is larger on
// dynamic, where reaching one action is two calls (find, execute). Past it
// the attempt ends over_budget, which is a verdict about the model: one
// that has not finished in three times the work the case asks is not about
// to.
const (
	turnsPerStepDynamic = 3
	turnsPerStepDirect  = 2
	turnMargin          = 4
)

// providerTries is how many times one request is sent before the attempt is
// given up as a provider error, and only for a rate limit, a server error or
// a transport failure: a request the provider rejected as malformed would be
// refused again.
const providerTries = 3

// turnCap returns how many provider requests an attempt may make.
func turnCap(effort int, surface string) int {
	per := turnsPerStepDirect
	if surface == config.SurfaceDynamic {
		per = turnsPerStepDynamic
	}
	return per*max(effort, 1) + turnMargin
}

// tokenBudget is the run-wide ceiling on billed tokens (input plus output).
// It is the cost guard for a paid run: when it is spent, the attempt in
// flight ends token_budget, and no further attempt starts.
type tokenBudget struct {
	mu    sync.Mutex
	limit int
	spent int
}

func (b *tokenBudget) exhausted() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.limit > 0 && b.spent >= b.limit
}

func (b *tokenBudget) charge(u provider.Usage) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.spent += u.InputTokens + u.OutputTokens
	b.mu.Unlock()
}

func (b *tokenBudget) used() int {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.spent
}

// dispatcher sends one call and returns its record line and what the model
// reads back. The runner binds it to a session; a test binds it to a table.
type dispatcher func(ctx context.Context, turn int, call provider.ToolCall) (modelrecord.Call, provider.ToolResult)

// conversation is one attempt: one model, one case, one surface.
//
// Everything it decides is an ending. It never repairs a malformed call,
// never re-asks a turn the model answered badly and never tells the model a
// parameter name was wrong: each would be a hint the model did not earn. The
// only thing retried is a request the provider itself would not serve.
type conversation struct {
	adapter  provider.Provider
	dispatch dispatcher
	tools    []provider.Tool
	contract string
	prompt   string
	replay   provider.Replay
	cap      int
	budget   *tokenBudget
	backoff  func(try int) time.Duration
}

// outcome is how one attempt went.
type outcome struct {
	EndedBy string
	Reason  string
	Final   string
	Turns   []modelrecord.Turn
	Calls   []modelrecord.Call
}

// run drives the conversation to an ending.
func (c *conversation) run(ctx context.Context) outcome {
	var out outcome
	messages := []provider.Message{{Role: provider.RoleUser, Text: c.prompt}}
	replay := c.replay
	for index := 1; index <= c.cap; index++ {
		if c.budget.exhausted() {
			out.EndedBy, out.Reason = modelrecord.EndedTokenBudget, fmt.Sprintf("the run's token budget of %d is spent", c.budget.limit)
			return out
		}
		response, err := c.ask(ctx, index, messages, replay, &out)
		if err != nil {
			out.EndedBy, out.Reason = modelrecord.EndedProviderError, err.Error()
			return out
		}
		if response.Malformed() {
			out.EndedBy, out.Reason = modelrecord.EndedMalformed, "the model emitted a tool call whose arguments are not a JSON object"
			return out
		}
		if len(response.Calls) == 0 {
			out.Final = modelrecord.Cap(response.Text, modelrecord.MaxText)
			out.EndedBy = modelrecord.EndedTextOnly
			if len(out.Calls) > 0 {
				out.EndedBy = modelrecord.EndedAnswered
			}
			return out
		}
		messages = append(messages, provider.Message{Role: provider.RoleAssistant, Text: response.Text, Calls: response.Calls, Echo: response.Echo})
		results := make([]provider.ToolResult, 0, len(response.Calls))
		for _, call := range response.Calls {
			line, result := c.dispatch(ctx, index, call)
			out.Calls = append(out.Calls, line)
			replay.Produced = append(replay.Produced, line.Result)
			results = append(results, result)
		}
		messages = append(messages, provider.Message{Role: provider.RoleTool, Results: results})
	}
	out.EndedBy, out.Reason = modelrecord.EndedOverBudget, fmt.Sprintf("the conversation reached its cap of %d turns", c.cap)
	return out
}

// ask sends one turn, retrying a request the provider would not serve.
// Every try is a turn line, so a figure built from the record counts what
// was actually sent.
func (c *conversation) ask(ctx context.Context, index int, messages []provider.Message, replay provider.Replay, out *outcome) (provider.Response, error) {
	req := provider.Request{Tools: c.tools, System: c.contract, Messages: messages, Replay: replay}
	var lastErr error
	for try := 1; try <= providerTries; try++ {
		response, err := c.adapter.Call(ctx, req)
		c.budget.charge(response.Usage)
		out.Turns = append(out.Turns, modelrecord.Turn{
			Index: index, Try: try, Status: response.Status, Detail: response.Detail,
			InputTokens: response.Usage.InputTokens, OutputTokens: response.Usage.OutputTokens, LatencyMS: response.LatencyMS,
		})
		if err == nil {
			return response, nil
		}
		lastErr = err
		if !response.Retryable() || try == providerTries {
			break
		}
		select {
		case <-ctx.Done():
			return provider.Response{}, fmt.Errorf("waiting to retry: %w", ctx.Err())
		case <-time.After(c.backoff(try)):
		}
	}
	return provider.Response{}, lastErr
}

// defaultBackoff waits 1 s, then 4 s, before a retry.
func defaultBackoff(try int) time.Duration { return time.Duration(try*try) * time.Second }
