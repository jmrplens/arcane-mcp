// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package estate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client is a deliberately small Arcane API client covering only what the
// provisioner needs. It authenticates with an API key when APIKey is set,
// otherwise with a bearer token when Token is set.
type Client struct {
	// BaseURL is the manager's root URL, without the /api prefix.
	BaseURL string
	// HTTP is the client used for every request; nil means a client with a
	// 30-second timeout.
	HTTP *http.Client
	// Token is a JWT access token from Login, sent as a bearer token.
	Token string
	// APIKey is sent as X-API-Key and takes precedence over Token.
	APIKey string
}

// APIError is a non-2xx answer from Arcane. Arcane (huma) answers errors with
// an RFC 9457 problem document: {"title", "status", "detail"}.
type APIError struct {
	Method string
	Path   string
	Status int
	Title  string
	Detail string
	// Body is the raw response body, truncated, for answers that are not a
	// problem document.
	Body string
}

func (e *APIError) Error() string {
	msg := e.Detail
	if msg == "" {
		msg = e.Title
	}
	if msg == "" {
		msg = e.Body
	}
	return fmt.Sprintf("%s %s: http %d: %s", e.Method, e.Path, e.Status, msg)
}

// ParseAPIError builds an APIError from a failed response's status and body.
func ParseAPIError(method, path string, status int, body []byte) *APIError {
	apiErr := &APIError{Method: method, Path: path, Status: status}
	var problem struct {
		Title  string `json:"title"`
		Detail string `json:"detail"`
	}
	if json.Unmarshal(body, &problem) == nil && (problem.Title != "" || problem.Detail != "") {
		apiErr.Title, apiErr.Detail = problem.Title, problem.Detail
		return apiErr
	}
	const maxBody = 512
	trimmed := strings.TrimSpace(string(body))
	if len(trimmed) > maxBody {
		trimmed = trimmed[:maxBody] + "..."
	}
	apiErr.Body = trimmed
	return apiErr
}

// envelope is Arcane's success wrapper: {"success": true, "data": ...}.
type envelope[T any] struct {
	Success bool `json:"success"`
	Data    T    `json:"data"`
}

// DecodeEnvelope decodes an Arcane success envelope and returns its data. It
// fails when success is false, which Arcane uses for soft failures answered
// with HTTP 200 (for example a failed environment connection test).
func DecodeEnvelope[T any](body []byte) (T, error) {
	var env envelope[T]
	if err := json.Unmarshal(body, &env); err != nil {
		var zero T
		return zero, fmt.Errorf("decode response: %w", err)
	}
	if !env.Success {
		return env.Data, errors.New("response has success=false")
	}
	return env.Data, nil
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}

// do sends a request to /api+path and returns the raw body of a 2xx answer.
func (c *Client) do(ctx context.Context, method, path string, in any) ([]byte, error) {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return nil, fmt.Errorf("encode %s %s: %w", method, path, err)
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+"/api"+path, body)
	if err != nil {
		return nil, fmt.Errorf("build %s %s: %w", method, path, err)
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	switch {
	case c.APIKey != "":
		req.Header.Set("X-API-Key", c.APIKey)
	case c.Token != "":
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("read %s %s: %w", method, path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, ParseAPIError(method, path, resp.StatusCode, data)
	}
	return data, nil
}

// Health succeeds when the manager answers GET /api/health with 200. The
// endpoint is unauthenticated.
func (c *Client) Health(ctx context.Context) error {
	_, err := c.do(ctx, http.MethodGet, "/health", nil)
	return err
}

// Version returns the manager's version string (for example "v3.0.1") from
// the unauthenticated GET /api/app/version (/api/app-version before Arcane
// v3).
func (c *Client) Version(ctx context.Context) (string, error) {
	data, err := c.do(ctx, http.MethodGet, "/app/version", nil)
	if err != nil {
		return "", err
	}
	var v struct {
		CurrentVersion string `json:"currentVersion"`
	}
	if err = json.Unmarshal(data, &v); err != nil {
		return "", fmt.Errorf("decode app version: %w", err)
	}
	return v.CurrentVersion, nil
}

// LoginResult is the part of a successful login the harness uses.
type LoginResult struct {
	Token                  string
	RequiresPasswordChange bool
}

// Login authenticates with local credentials (POST /api/auth/login) and
// returns the access token. A login that asks for an MFA step is an error:
// the estate never enables MFA.
func (c *Client) Login(ctx context.Context, username, password string) (LoginResult, error) {
	data, err := c.do(ctx, http.MethodPost, "/auth/login", map[string]string{"username": username, "password": password})
	if err != nil {
		return LoginResult{}, err
	}
	auth, err := DecodeEnvelope[struct {
		Status string `json:"status"`
		Token  string `json:"token"`
		User   struct {
			RequiresPasswordChange bool `json:"requiresPasswordChange"`
		} `json:"user"`
	}](data)
	if err != nil {
		return LoginResult{}, fmt.Errorf("login: %w", err)
	}
	if auth.Token == "" {
		return LoginResult{}, fmt.Errorf("login: no token in answer (status %q)", auth.Status)
	}
	return LoginResult{Token: auth.Token, RequiresPasswordChange: auth.User.RequiresPasswordChange}, nil
}

// CreatedAPIKey is a freshly created API key; Key is only ever shown once.
type CreatedAPIKey struct {
	ID  string `json:"id"`
	Key string `json:"key"`
}

// CreateMyAPIKey creates a personal API key for the logged-in user
// (POST /api/auth/me/apikeys; /auth/me/api-keys before Arcane v3). Personal
// keys inherit the owner's role, so a key created by the administrator can do
// everything the administrator can.
func (c *Client) CreateMyAPIKey(ctx context.Context, name, description string) (CreatedAPIKey, error) {
	in := map[string]string{"name": name}
	if description != "" {
		in["description"] = description
	}
	data, err := c.do(ctx, http.MethodPost, "/auth/me/apikeys", in)
	if err != nil {
		return CreatedAPIKey{}, err
	}
	key, err := DecodeEnvelope[CreatedAPIKey](data)
	if err != nil {
		return CreatedAPIKey{}, fmt.Errorf("create api key: %w", err)
	}
	if key.Key == "" || key.ID == "" {
		return CreatedAPIKey{}, errors.New("create api key: answer has no id or key")
	}
	return key, nil
}

// Environment is the subset of an Arcane environment the harness reads.
type Environment struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	APIURL string `json:"apiUrl"`
	Status string `json:"status"`
	// Connected is reported for agent environments: whether the agent's
	// tunnel is currently attached.
	Connected *bool `json:"connected,omitempty"`
	// AgentTransport is the transport of the attached tunnel ("grpc" or
	// "websocket"), when one is attached.
	AgentTransport *string `json:"agentTransport,omitempty"`
}

// CreateEnvironment registers an agent environment (POST /api/agents with
// its name only: since Arcane v3 the name and enabled are the only writable
// fields, and every remote environment is an agent that dials the manager).
// The environment stays pending until an agent enrolls with a token from
// CreateEnrollmentToken.
func (c *Client) CreateEnvironment(ctx context.Context, name string) (Environment, error) {
	data, err := c.do(ctx, http.MethodPost, "/agents", map[string]string{"name": name})
	if err != nil {
		return Environment{}, err
	}
	env, err := DecodeEnvelope[Environment](data)
	if err != nil {
		return Environment{}, fmt.Errorf("create environment %q: %w", name, err)
	}
	if env.ID == "" {
		return Environment{}, fmt.Errorf("create environment %q: answer has no id", name)
	}
	return env, nil
}

// CreateEnrollmentToken mints a single-use enrollment token for an agent
// environment (POST /api/agents/{id}/deployment, what the UI's "deploy agent"
// sheet calls; it also answers docker run and compose snippets, which the
// estate does not use). The token is shown only once; the agent must be
// started with it as ARCANE_AGENT_TOKEN, and exchanges it on its first start
// for an agent credential it keeps in its data volume.
func (c *Client) CreateEnrollmentToken(ctx context.Context, id string) (string, error) {
	data, err := c.do(ctx, http.MethodPost, "/agents/"+url.PathEscape(id)+"/deployment", nil)
	if err != nil {
		return "", err
	}
	snippet, err := DecodeEnvelope[struct {
		EnrollmentToken string `json:"enrollmentToken"`
	}](data)
	if err != nil {
		return "", fmt.Errorf("deployment snippets of environment %s: %w", id, err)
	}
	if snippet.EnrollmentToken == "" {
		return "", fmt.Errorf("deployment snippets of environment %s: answer has no enrollment token", id)
	}
	return snippet.EnrollmentToken, nil
}

// ListEnvironments returns every environment visible to the caller
// (GET /api/agents).
func (c *Client) ListEnvironments(ctx context.Context) ([]Environment, error) {
	data, err := c.do(ctx, http.MethodGet, "/agents?limit=1000", nil)
	if err != nil {
		return nil, err
	}
	envs, err := DecodeEnvelope[[]Environment](data)
	if err != nil {
		return nil, fmt.Errorf("list environments: %w", err)
	}
	return envs, nil
}

// GetEnvironment returns one environment (GET /api/agents/{id}).
func (c *Client) GetEnvironment(ctx context.Context, id string) (Environment, error) {
	data, err := c.do(ctx, http.MethodGet, "/agents/"+url.PathEscape(id), nil)
	if err != nil {
		return Environment{}, err
	}
	env, err := DecodeEnvelope[Environment](data)
	if err != nil {
		return Environment{}, fmt.Errorf("get environment %s: %w", id, err)
	}
	return env, nil
}

// ContainersReachable lists the environment's containers
// (GET /api/agents/{id}/containers) and succeeds when the manager answers
// with a success envelope. An environment's status says the agent's tunnel
// is up; this proves the manager can reach the Docker daemon behind it.
func (c *Client) ContainersReachable(ctx context.Context, id string) error {
	data, err := c.do(ctx, http.MethodGet, "/agents/"+url.PathEscape(id)+"/containers?limit=1", nil)
	if err != nil {
		return err
	}
	if _, err = DecodeEnvelope[json.RawMessage](data); err != nil {
		return fmt.Errorf("list containers in environment %s: %w", id, err)
	}
	return nil
}

// UpdateSettings changes environment-scoped settings of one environment
// (PATCH /api/agents/{id}/settings; PUT /api/environments/{id}/settings
// before Arcane v3). Values are strings, as Arcane stores them. For an agent
// environment the manager forwards the change to the agent, which keeps its
// own settings. The answer is the settings snapshot itself, not an envelope.
func (c *Client) UpdateSettings(ctx context.Context, envID string, settings map[string]string) error {
	_, err := c.do(ctx, http.MethodPatch, "/agents/"+url.PathEscape(envID)+"/settings", settings)
	return err
}
