// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package estate

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
)

// Credentials of the administrator Arcane seeds on first start.
//
// Arcane v3 seeds the administrator with ARCANE_DEFAULT_ADMIN_PASSWORD, which
// docker-compose.yml sets to DefaultAdminPassword, and then does not require
// a password change. Without that variable it generates a password, writes it
// to data/initial-admin-password and enforces the change on the server (every
// API call but a few answers 403 until it is changed). Up to v2.17 the seeded
// password was arcane-admin and only the web UI enforced its change. The
// password must pass Arcane's default password policy (12 characters with an
// upper and a lower case letter, a digit and a symbol), or the administrator
// is not created at all. Keep it in step with docker-compose.yml.
const (
	DefaultAdminUsername = "arcane"
	DefaultAdminPassword = "Arcane-e2e-admin1" // #nosec G101 -- the disposable estate's fixed, documented test password.
)

// AgentLeg describes one agent environment the provisioner registers on the
// primary manager.
type AgentLeg struct {
	// Role is the key in Manager.Environments (RoleAgent, RoleEdge, RoleSwarm,
	// RolePodman).
	Role string
	// Name is the environment's display name in Arcane.
	Name string
	// TokenVar is the variable in the agent env file that docker-compose.yml
	// passes to this agent's container as ARCANE_AGENT_TOKEN.
	TokenVar string
}

// DefaultAgentLegs are the agent environments docker-compose.yml defines.
// Every agent dials arcane-a itself (Arcane v3 has no direct agents); what
// sets the legs apart (tunnel transport, engine) is in docker-compose.yml.
//
// TokenVar holds a variable NAME, not a credential.
var DefaultAgentLegs = []AgentLeg{
	{Role: RoleAgent, Name: "e2e-agent", TokenVar: "AGENT_TOKEN_AGENT"},    // #nosec G101 -- env variable name, not a credential.
	{Role: RoleEdge, Name: "e2e-edge", TokenVar: "AGENT_TOKEN_EDGE"},       // #nosec G101 -- env variable name, not a credential.
	{Role: RoleSwarm, Name: "e2e-swarm", TokenVar: "AGENT_TOKEN_SWARM"},    // #nosec G101 -- env variable name, not a credential.
	{Role: RolePodman, Name: "e2e-podman", TokenVar: "AGENT_TOKEN_PODMAN"}, // #nosec G101 -- env variable name, not a credential.
}

// ManagerTarget is one manager the provisioner prepares.
type ManagerTarget struct {
	// Name is the key in Estate.Managers.
	Name string
	// BaseURL is how this process reaches the manager.
	BaseURL string
	// Legs are the agent environments to register on this manager.
	Legs []AgentLeg
}

// RegisterOptions configures Register.
type RegisterOptions struct {
	Managers []ManagerTarget
	Username string
	Password string
	// APIKeyName names the API key created on each manager.
	APIKeyName string
	// HTTP is used for every request; nil means the Client default.
	HTTP *http.Client
	// Backoff paces the readiness polling; zero means DefaultBackoff.
	Backoff Backoff
	// Logf receives progress lines; nil discards them.
	Logf func(format string, args ...any)
}

// AgentTokens maps an agent env-file variable (AgentLeg.TokenVar) to the
// single-use enrollment token Arcane minted for that agent's environment.
type AgentTokens map[string]string

// Register performs the first provisioning pass against freshly started
// managers: wait until each answers, log in as the administrator, create an
// API key, register the agent environments and mint an enrollment token for
// each. It returns the estate (with the environment IDs already known) and
// the enrollment tokens the agents must be started with. The agents are not
// expected to be running yet.
//
// Register refuses to run against a manager that already has an environment
// with one of the leg names: enrollment tokens are shown only once, so an
// estate provisioned earlier cannot be resumed and has to be torn down
// instead.
func Register(ctx context.Context, opts RegisterOptions) (*Estate, AgentTokens, error) {
	logf := opts.logf()
	estate := &Estate{Version: SchemaVersion, Managers: map[string]Manager{}}
	tokens := AgentTokens{}
	for _, target := range opts.Managers {
		m, version, err := registerManager(ctx, opts, target, tokens, logf)
		if err != nil {
			return nil, nil, err
		}
		if target.Name == ManagerA || estate.ArcaneVersion == "" {
			estate.ArcaneVersion = version
		}
		estate.Managers[target.Name] = m
	}
	if err := estate.Validate(); err != nil {
		return nil, nil, err
	}
	return estate, tokens, nil
}

// registerManager is Register's work on one manager: it returns the
// manager's estate entry and its Arcane version, and adds its legs'
// enrollment tokens to tokens.
func registerManager(ctx context.Context, opts RegisterOptions, target ManagerTarget, tokens AgentTokens, logf func(string, ...any)) (Manager, string, error) {
	c := &Client{BaseURL: target.BaseURL, HTTP: opts.HTTP}
	if err := Until(ctx, opts.backoff(), "wait for "+target.BaseURL, func(ctx context.Context) (bool, error) {
		return true, c.Health(ctx)
	}); err != nil {
		return Manager{}, "", err
	}
	version, err := c.Version(ctx)
	if err != nil {
		return Manager{}, "", fmt.Errorf("manager %s: %w", target.Name, err)
	}
	logf("manager %s at %s: Arcane %s", target.Name, target.BaseURL, version)

	login, err := c.Login(ctx, opts.Username, opts.Password)
	if err != nil {
		return Manager{}, "", fmt.Errorf("manager %s: %w", target.Name, err)
	}
	if login.RequiresPasswordChange {
		return Manager{}, "", fmt.Errorf("manager %s: the administrator must change its password first; set ARCANE_DEFAULT_ADMIN_PASSWORD on the manager (docker-compose.yml)", target.Name)
	}
	c.Token = login.Token
	key, err := c.CreateMyAPIKey(ctx, opts.APIKeyName, "arcane-mcp e2e suite")
	if err != nil {
		return Manager{}, "", fmt.Errorf("manager %s: %w", target.Name, err)
	}
	c.Token, c.APIKey = "", key.Key

	m := Manager{
		BaseURL:      strings.TrimRight(target.BaseURL, "/"),
		Username:     opts.Username,
		Password:     opts.Password,
		APIKey:       key.Key,
		APIKeyID:     key.ID,
		Environments: map[string]string{RoleLocal: LocalEnvironmentID},
	}

	existing, err := c.ListEnvironments(ctx)
	if err != nil {
		return Manager{}, "", fmt.Errorf("manager %s: %w", target.Name, err)
	}
	for _, leg := range target.Legs {
		if slices.ContainsFunc(existing, func(e Environment) bool { return e.Name == leg.Name }) {
			return Manager{}, "", fmt.Errorf("manager %s already has an environment named %q: the estate was provisioned before; run scripts/down.sh first", target.Name, leg.Name)
		}
		if _, dup := tokens[leg.TokenVar]; dup {
			return Manager{}, "", fmt.Errorf("agent token variable %s used by two legs", leg.TokenVar)
		}
		env, createErr := c.CreateEnvironment(ctx, leg.Name)
		if createErr != nil {
			return Manager{}, "", fmt.Errorf("manager %s: %w", target.Name, createErr)
		}
		token, tokenErr := c.CreateEnrollmentToken(ctx, env.ID)
		if tokenErr != nil {
			return Manager{}, "", fmt.Errorf("manager %s: %w", target.Name, tokenErr)
		}
		m.Environments[leg.Role] = env.ID
		tokens[leg.TokenVar] = token
		logf("manager %s: registered %s environment %q as %s (status %s)", target.Name, leg.Role, leg.Name, env.ID, env.Status)
	}
	return m, version, nil
}

// AwaitOptions configures Await.
type AwaitOptions struct {
	HTTP    *http.Client
	Backoff Backoff
	Logf    func(format string, args ...any)
	// Settings are applied to every environment once it is online (see
	// Settings).
	Settings map[string]string
}

// Settings returns the environment settings the estate needs.
//
// trivyNetwork=host: the daemons are reached over tcp://<service>:2375, and
// Arcane hands that DOCKER_HOST to the Trivy scanner container it starts on
// the daemon. Only a container sharing the dind container's network namespace
// can resolve the compose service name, so the scanner must use host
// networking or every vulnerability scan fails to reach the daemon.
//
// trivyInsecure adds a Trivy config with "insecure: true", for networks that
// intercept TLS with a CA the scanner container does not trust (it cannot
// download its vulnerability database otherwise). Leave it off elsewhere.
func Settings(trivyInsecure bool) map[string]string {
	s := map[string]string{"trivyNetwork": "host"}
	if trivyInsecure {
		s["trivyConfig"] = "insecure: true\n"
	}
	return s
}

// Await performs the second provisioning pass, once the agents are running:
// for every environment of every manager it waits until Arcane reports it
// online (an agent environment: with its tunnel attached) and until listing
// its containers succeeds through the manager. Agents enroll, pair and
// connect by themselves; Await only watches.
func Await(ctx context.Context, estate *Estate, opts AwaitOptions) error {
	logf := (&RegisterOptions{Logf: opts.Logf}).logf()
	b := opts.Backoff
	if b == (Backoff{}) {
		b = DefaultBackoff
	}
	for _, name := range slices.Sorted(maps.Keys(estate.Managers)) {
		m := estate.Managers[name]
		c := &Client{BaseURL: m.BaseURL, APIKey: m.APIKey, HTTP: opts.HTTP}
		for _, role := range slices.Sorted(maps.Keys(m.Environments)) {
			id := m.Environments[role]
			what := fmt.Sprintf("manager %s: %s environment %s online", name, role, id)
			var transport string
			err := Until(ctx, b, what, func(ctx context.Context) (bool, error) {
				ready, tr, probeErr := environmentReady(ctx, c, id)
				transport = tr
				return ready, probeErr
			})
			if err != nil {
				return err
			}
			if len(opts.Settings) > 0 {
				if err = c.UpdateSettings(ctx, id, opts.Settings); err != nil {
					return fmt.Errorf("manager %s: %s environment: %w", name, role, err)
				}
			}
			logf("manager %s: %s environment %s is online%s and answers container listings", name, role, id, transport)
		}
	}
	return nil
}

// environmentReady is one Await probe for a single environment. It also
// returns, for the log, the tunnel transport an agent environment reports
// (" over grpc"), or "".
func environmentReady(ctx context.Context, c *Client, id string) (ready bool, transport string, err error) {
	env, err := c.GetEnvironment(ctx, id)
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && (apiErr.Status == http.StatusUnauthorized || apiErr.Status == http.StatusForbidden) {
			return false, "", Permanent(err)
		}
		return false, "", err
	}
	err = EnvironmentOnline(env)
	if err != nil {
		return false, "", err
	}
	err = c.ContainersReachable(ctx, id)
	if err != nil {
		return false, "", err
	}
	if env.AgentTransport != nil && *env.AgentTransport != "" {
		transport = " over " + *env.AgentTransport
	}
	return true, transport, nil
}

// EnvironmentOnline reports why env is not usable yet, or nil when it is:
// status "online" and, for an agent environment (any but the local "0"), an
// attached tunnel.
func EnvironmentOnline(env Environment) error {
	if env.Status != "online" {
		return fmt.Errorf("environment %s status %q", env.ID, env.Status)
	}
	if env.ID != LocalEnvironmentID && (env.Connected == nil || !*env.Connected) {
		return fmt.Errorf("agent environment %s has no tunnel attached", env.ID)
	}
	return nil
}

// FormatAgentEnv renders tokens as a docker compose --env-file: one
// KEY=VALUE line per variable, sorted, so the file is stable across runs.
func FormatAgentEnv(tokens AgentTokens) (string, error) {
	var b strings.Builder
	b.WriteString("# Written by test/e2e/harness/cmd/provision. Live agent enrollment tokens; do not commit.\n")
	for _, k := range slices.Sorted(maps.Keys(tokens)) {
		v := tokens[k]
		if k == "" || strings.ContainsAny(k, "= \t\n") {
			return "", fmt.Errorf("invalid env variable name %q", k)
		}
		if v == "" || strings.ContainsAny(v, " \t\n\"'$#") {
			return "", fmt.Errorf("env variable %s: value empty or not safe to write unquoted", k)
		}
		fmt.Fprintf(&b, "%s=%s\n", k, v)
	}
	return b.String(), nil
}

// WriteAgentEnv writes tokens to path with owner-only permissions.
func WriteAgentEnv(path string, tokens AgentTokens) error {
	content, err := FormatAgentEnv(tokens)
	if err != nil {
		return err
	}
	return writeSecretFile(path, []byte(content))
}

func (o *RegisterOptions) logf() func(string, ...any) {
	if o.Logf != nil {
		return o.Logf
	}
	return func(string, ...any) {}
}

func (o *RegisterOptions) backoff() Backoff {
	if o.Backoff == (Backoff{}) {
		return DefaultBackoff
	}
	return o.Backoff
}
