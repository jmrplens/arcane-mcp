// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package provider is the model side of the evaluation: one request in, one
// response out, in a neutral shape every adapter translates. Three adapters:
//
//   - anthropic: the Messages API (POST /v1/messages), ANTHROPIC_API_KEY.
//   - openai: the chat completions API (POST {base}/chat/completions),
//     OPENAI_API_KEY; OPENAI_BASE_URL points it at any OpenAI-compatible
//     server, which is how a local model (llama.cpp, vLLM, Ollama, LM
//     Studio) is evaluated. A custom base URL may need no key.
//   - fake: talks to nobody and replays the corpus key, in variants that
//     each make the scorer report one kind of mistake.
//
// The real adapters use net/http and encoding/json only: two small JSON
// APIs do not justify an SDK dependency in go.mod, and a hand-written
// adapter is one whose request bytes this repository fully controls and can
// digest.
//
// The package is untagged so its httptest-backed unit tests run in `make
// test`; nothing here is reached by a plain build of the server.
package provider

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

// The adapters, as a spec names them.
const (
	Anthropic = "anthropic"
	OpenAI    = "openai"
	Fake      = "fake"
)

// Names returns the adapters in the order a refusal lists them.
func Names() []string { return []string{Anthropic, OpenAI, Fake} }

// The roles of the neutral conversation.
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleTool      = "tool"
)

// Turn statuses, as the record writes them.
const (
	StatusOK             = "ok"
	StatusRateLimited    = "rate_limited"
	StatusServerError    = "server_error"
	StatusRequestError   = "request_error"
	StatusTransportError = "transport_error"
)

// maxResponseBytes bounds what is read back from a provider.
const maxResponseBytes = 8 << 20

// maxDetail bounds what a failure message keeps of a provider's answer.
const maxDetail = 2000

// Tool is one tool as every adapter sends it.
type Tool struct {
	Name        string
	Description string
	Schema      json.RawMessage
}

// ToolCall is one call a model emitted. Arguments is nil when what the model
// wrote is not a JSON object, which ends the attempt as malformed: nothing
// here repairs a call.
type ToolCall struct {
	ID        string
	Name      string
	Arguments json.RawMessage
}

// ToolResult is what one call answered, as the model reads it.
type ToolResult struct {
	CallID  string
	Name    string
	Content string
	IsError bool
}

// Message is one turn of the neutral conversation.
type Message struct {
	Role    string
	Text    string
	Calls   []ToolCall
	Results []ToolResult
	// Echo is the provider's own rendering of an assistant turn, handed
	// back verbatim: a provider that signs a thinking block or attaches
	// fields to an assistant message refuses the next turn without them.
	Echo json.RawMessage
}

// Replay is what the fake needs and no real adapter reads: the case, the
// surface, the facts the stimulus was rendered with, and the structured
// result of each call made so far. None of it is an answer; the fake looks
// the key up itself.
type Replay struct {
	Case     string
	Surface  string
	Facts    map[string]string
	Produced []json.RawMessage
}

// Request is one exchange with a model.
type Request struct {
	Tools    []Tool
	System   string
	Messages []Message
	Replay   Replay
}

// Usage is what a request was billed for.
type Usage struct {
	InputTokens  int `json:"inputTokens"`
	OutputTokens int `json:"outputTokens"`
}

// Response is what one request produced, success or not.
type Response struct {
	Text       string
	Calls      []ToolCall
	Echo       json.RawMessage
	Usage      Usage
	Status     string
	Detail     string
	HTTPStatus int
	LatencyMS  float64
	// RequestDigest fingerprints the request body as sent.
	RequestDigest string
}

// Malformed reports whether a call's arguments were not a JSON object.
func (r Response) Malformed() bool {
	return slices.ContainsFunc(r.Calls, func(c ToolCall) bool { return len(c.Arguments) == 0 })
}

// Retryable reports whether the runner may send the request again.
func (r Response) Retryable() bool {
	return r.Status == StatusRateLimited || r.Status == StatusServerError || r.Status == StatusTransportError
}

// Provider is one model, callable.
type Provider interface {
	// Call sends one request and returns what came back; the response is
	// filled in on failure too, so the record keeps every try.
	Call(ctx context.Context, req Request) (Response, error)
	// Spec is what the provider was configured from.
	Spec() Spec
}

// Config is what building an adapter needs.
type Config struct {
	Spec Spec
	// APIKey is the credential; may be empty only for the fake and for an
	// OpenAI-compatible server at a custom BaseURL.
	APIKey string
	// BaseURL overrides the provider's own endpoint root.
	BaseURL    string
	HTTPClient *http.Client
}

// Default endpoint roots.
const (
	AnthropicBaseURL = "https://api.anthropic.com"
	OpenAIBaseURL    = "https://api.openai.com/v1"
)

// KeyName returns the environment variable one provider's credential is
// read from, and whether the provider needs one at all.
func KeyName(provider string) (string, bool) {
	switch provider {
	case Anthropic:
		return "ANTHROPIC_API_KEY", true
	case OpenAI:
		return "OPENAI_API_KEY", true
	default:
		return "", false
	}
}

// BaseURLName returns the environment variable that overrides a provider's
// endpoint root.
func BaseURLName(provider string) string {
	switch provider {
	case Anthropic:
		return "ANTHROPIC_BASE_URL"
	case OpenAI:
		return "OPENAI_BASE_URL"
	default:
		return ""
	}
}

// New builds the adapter a spec names. A real adapter without a credential
// is refused here, before any fixture is built, except an OpenAI-compatible
// server at a custom base URL, which commonly needs none.
func New(cfg Config) (Provider, error) {
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}
	key := strings.TrimSpace(cfg.APIKey)
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	switch cfg.Spec.Provider {
	case Anthropic:
		if key == "" {
			return nil, errors.New("provider anthropic has no credential: set ANTHROPIC_API_KEY")
		}
		if base == "" {
			base = AnthropicBaseURL
		}
		return &anthropicAdapter{http: httpBase{spec: cfg.Spec, key: key, client: client}, base: base}, nil
	case OpenAI:
		if base == "" {
			base = OpenAIBaseURL
		}
		if key == "" && base == OpenAIBaseURL {
			return nil, errors.New("provider openai has no credential: set OPENAI_API_KEY, or OPENAI_BASE_URL for a server that needs none")
		}
		return &openAIAdapter{http: httpBase{spec: cfg.Spec, key: key, client: client}, base: base}, nil
	case Fake:
		return newFake(cfg.Spec)
	default:
		return nil, fmt.Errorf("unsupported provider %q, want one of %s", cfg.Spec.Provider, strings.Join(Names(), ", "))
	}
}

// httpBase is what both HTTP adapters share.
type httpBase struct {
	spec   Spec
	key    string
	client *http.Client
}

// exchange sends one JSON payload and reads the answer. It classifies the
// status and decides nothing else: retrying is the loop's decision.
func (b httpBase) exchange(ctx context.Context, url string, headers map[string]string, payload any) (Response, []byte, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return Response{Status: StatusRequestError, Detail: err.Error()}, nil, fmt.Errorf("%s: encode the request: %w", b.spec.Provider, err)
	}
	sum := sha256.Sum256(body)
	answer := Response{Status: StatusOK, RequestDigest: "sha256:" + hex.EncodeToString(sum[:])[:16]}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		answer, err = b.fail(answer, StatusRequestError, err.Error())
		return answer, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	started := time.Now()
	// The URL is a provider constant or the operator's own setting, never model output.
	resp, err := b.client.Do(req)
	answer.LatencyMS = float64(time.Since(started).Microseconds()) / 1000
	if err != nil {
		answer, err = b.fail(answer, StatusTransportError, err.Error())
		return answer, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	answer.HTTPStatus = resp.StatusCode
	if err != nil {
		answer, err = b.fail(answer, StatusTransportError, err.Error())
		return answer, nil, err
	}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		answer, err = b.fail(answer, StatusRateLimited, string(raw))
		return answer, raw, err
	case resp.StatusCode >= http.StatusInternalServerError:
		answer, err = b.fail(answer, StatusServerError, string(raw))
		return answer, raw, err
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		answer, err = b.fail(answer, StatusRequestError, string(raw))
		return answer, raw, err
	}
	return answer, raw, nil
}

// fail records a failure on the response, with the credential taken out of
// the message and the message bounded: a provider that quotes the key it
// rejected, or answers a 500 with a page of HTML, must not reach a record.
func (b httpBase) fail(answer Response, status, detail string) (Response, error) {
	answer.Status = status
	answer.Detail = b.redact(detail)
	return answer, fmt.Errorf("%s: %s: %s", b.spec.Provider, status, answer.Detail)
}

func (b httpBase) redact(detail string) string {
	if b.key != "" {
		detail = strings.ReplaceAll(detail, b.key, "REDACTED")
	}
	detail = strings.TrimSpace(detail)
	if len(detail) > maxDetail {
		return detail[:maxDetail] + "…(truncated)"
	}
	return detail
}

// NewTool normalizes one tool's schema into the form every adapter sends:
// the "$schema" dialect marker is dropped and an absent schema becomes an
// empty object schema. Everything else goes out as the server published it,
// so the tool digest is the server's schema, not an adapter's rewrite.
func NewTool(name, description string, schema json.RawMessage) (Tool, error) {
	if strings.TrimSpace(name) == "" {
		return Tool{}, errors.New("a tool with no name")
	}
	if len(schema) == 0 || string(schema) == "null" {
		return Tool{Name: name, Description: description, Schema: json.RawMessage(`{"type":"object","properties":{}}`)}, nil
	}
	var decoded map[string]any
	if err := json.Unmarshal(schema, &decoded); err != nil {
		return Tool{}, fmt.Errorf("the schema of %s is not a JSON object: %w", name, err)
	}
	delete(decoded, "$schema")
	if _, ok := decoded["type"]; !ok {
		decoded["type"] = "object"
	}
	normalized, err := json.Marshal(decoded)
	if err != nil {
		return Tool{}, fmt.Errorf("re-encode the schema of %s: %w", name, err)
	}
	return Tool{Name: name, Description: description, Schema: normalized}, nil
}

// ToolDigest fingerprints a tool list as it is sent.
func ToolDigest(tools []Tool) string {
	h := sha256.New()
	for _, t := range tools {
		_, _ = fmt.Fprintf(h, "%s\x00%s\x00%s\x00", t.Name, t.Description, t.Schema)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))[:16]
}

// objectArguments returns raw when it is a JSON object, nil otherwise.
func objectArguments(raw []byte) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return json.RawMessage(`{}`)
	}
	var probe map[string]json.RawMessage
	if json.Unmarshal(trimmed, &probe) != nil {
		return nil
	}
	return json.RawMessage(trimmed)
}
