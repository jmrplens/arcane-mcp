// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package estate provisions the disposable Arcane estate described by
// test/e2e/docker-compose.yml and records what the end-to-end suite needs to
// reach it in an estate file (test/e2e/.estate.json by default). The suite
// reads the file through test/e2e/harness, which re-exports what it needs.
//
// Everything here talks to Arcane over plain net/http rather than through
// internal/arcane, and imports nothing of arcane-mcp: this package sets up
// the test of that client, so a defect in the client must not be able to
// hide inside its own fixture, and the provisioner must build whatever state
// the catalog is in.
package estate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// EnvVar names the environment variable that overrides the estate file
// location for both the provisioner and the suite.
const EnvVar = "ARCANE_E2E_ESTATE"

// SchemaVersion is the layout version written into every estate file.
// Load rejects files written with a different version so a stale file
// from an older harness fails loudly instead of being half-read.
const SchemaVersion = 1

// Manager keys used in Estate.Managers.
const (
	// ManagerA is the primary manager; it owns every agent environment.
	ManagerA = "a"
	// ManagerB is the second, independent manager (local environment only).
	ManagerB = "b"
)

// Environment roles used as keys in Manager.Environments.
//
// Since Arcane v3 every remote environment is an agent that dials the
// manager and keeps a tunnel open (direct agents, which the manager dialed,
// were removed). The role names are those of the v2 estate, so the suite's
// scenarios keep their keys; what tells the roles apart is now the agent's
// tunnel transport and the engine behind it.
const (
	// RoleLocal is the manager's built-in environment (always ID "0"),
	// backed by the estate's primary dind daemon.
	RoleLocal = "local"
	// RoleAgent is an agent on the primary daemon whose tunnel is forced to
	// WebSocket (ARCANE_AGENT_TRANSPORT=websocket). It was a direct agent
	// up to Arcane v2.17.
	RoleAgent = "agent"
	// RoleEdge is an agent on the primary daemon with the default transport
	// (auto, which connects over gRPC on the manager's HTTP port).
	RoleEdge = "edge"
	// RoleSwarm is an agent on a single-node Swarm manager daemon.
	RoleSwarm = "swarm"
	// RolePodman is an agent on a Podman engine (Arcane serves the Podman
	// routes only where the engine is Podman).
	RolePodman = "podman"
)

// LocalEnvironmentID is the fixed ID Arcane gives every manager's own
// environment.
const LocalEnvironmentID = "0"

// Estate is the content of the estate file: everything the suite needs to
// reach the provisioned managers.
type Estate struct {
	// Version is SchemaVersion at the time the file was written.
	Version int `json:"version"`
	// ArcaneVersion is the version the primary manager reported.
	ArcaneVersion string `json:"arcaneVersion,omitempty"`
	// Managers is keyed by ManagerA / ManagerB.
	Managers map[string]Manager `json:"managers"`
}

// Manager describes one provisioned Arcane manager.
type Manager struct {
	// BaseURL is how the host reaches the manager, without a trailing slash
	// and without the /api prefix (for example http://127.0.0.1:13552).
	BaseURL string `json:"baseUrl"`
	// Username and Password are the administrator's local credentials.
	Username string `json:"username"`
	Password string `json:"password"`
	// APIKey is a personal API key of the administrator, sent as X-API-Key.
	APIKey string `json:"apiKey"`
	// APIKeyID is the API key's ID, should a test need to inspect or revoke it.
	APIKeyID string `json:"apiKeyId"`
	// Environments maps a role (RoleLocal, RoleAgent, ...) to an environment ID.
	Environments map[string]string `json:"environments"`
}

// DefaultPath returns the estate file location: $ARCANE_E2E_ESTATE when
// set, otherwise .estate.json inside dir (normally test/e2e).
func DefaultPath(dir string) string {
	if p := strings.TrimSpace(os.Getenv(EnvVar)); p != "" {
		return p
	}
	return filepath.Join(dir, ".estate.json")
}

// Parse decodes and validates an estate file's content.
func Parse(data []byte) (*Estate, error) {
	var e Estate
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&e); err != nil {
		return nil, fmt.Errorf("decode estate: %w", err)
	}
	if err := e.Validate(); err != nil {
		return nil, err
	}
	return &e, nil
}

// Load reads and validates the estate file at path.
func Load(path string) (*Estate, error) {
	data, err := os.ReadFile(path) // #nosec G304 -- path is chosen by the test operator.
	if err != nil {
		return nil, fmt.Errorf("read estate: %w", err)
	}
	e, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return e, nil
}

// Validate reports the first structural problem in e: wrong schema version,
// a manager without URL or API key, or an empty environment ID.
func (e *Estate) Validate() error {
	if e.Version != SchemaVersion {
		return fmt.Errorf("estate schema version %d, want %d (re-run test/e2e/scripts/up.sh)", e.Version, SchemaVersion)
	}
	if len(e.Managers) == 0 {
		return errors.New("estate has no managers")
	}
	for _, name := range slices.Sorted(maps.Keys(e.Managers)) {
		m := e.Managers[name]
		switch {
		case m.BaseURL == "":
			return fmt.Errorf("manager %q: empty baseUrl", name)
		case m.APIKey == "":
			return fmt.Errorf("manager %q: empty apiKey", name)
		case m.Environments[RoleLocal] == "":
			return fmt.Errorf("manager %q: no %q environment", name, RoleLocal)
		}
		for role, id := range m.Environments {
			if id == "" {
				return fmt.Errorf("manager %q: empty ID for environment role %q", name, role)
			}
		}
	}
	return nil
}

// Manager returns the named manager or an error naming what the estate has.
func (e *Estate) Manager(name string) (Manager, error) {
	m, ok := e.Managers[name]
	if !ok {
		return Manager{}, fmt.Errorf("estate has no manager %q (have %v)", name, slices.Sorted(maps.Keys(e.Managers)))
	}
	return m, nil
}

// EnvironmentID returns the environment ID registered for role, or an error
// when the leg was not provisioned.
func (m Manager) EnvironmentID(role string) (string, error) {
	id, ok := m.Environments[role]
	if !ok || id == "" {
		return "", fmt.Errorf("no %q environment in estate (have %v)", role, slices.Sorted(maps.Keys(m.Environments)))
	}
	return id, nil
}

// Save writes e to path atomically with owner-only permissions: the file
// carries live credentials.
func (e *Estate) Save(path string) error {
	data, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return fmt.Errorf("encode estate: %w", err)
	}
	return writeSecretFile(path, append(data, '\n'))
}

// writeSecretFile writes data to path via a temporary file and a rename, so
// a reader never sees a half-written file, with mode 0600.
func writeSecretFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err = tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err = tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("rename temp file: %w", err)
	}
	return nil
}
