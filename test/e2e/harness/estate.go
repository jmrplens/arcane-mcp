// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package harness drives the arcane-mcp binary and the server built in
// process for the end-to-end suite, and re-exports what the suite reads of
// the estate file (test/e2e/.estate.json by default).
//
// The estate itself (its file format, the provisioner and its small Arcane
// client) lives in test/e2e/estate, a package that imports nothing of
// arcane-mcp: the provisioner up.sh builds must compile and run whatever
// state the catalog is in, and a defect in internal/arcane must not be able
// to hide inside the fixture that sets up its test.
package harness

import "github.com/jmrplens/arcane-mcp/v3/test/e2e/estate"

// EstateEnvVar names the environment variable that overrides the estate file
// location for both the provisioner and the suite.
const EstateEnvVar = estate.EnvVar

// EstateSchemaVersion is the layout version written into every estate file.
const EstateSchemaVersion = estate.SchemaVersion

// Manager keys used in Estate.Managers.
const (
	// ManagerA is the primary manager; it owns every agent environment.
	ManagerA = estate.ManagerA
	// ManagerB is the second, independent manager (local environment only).
	ManagerB = estate.ManagerB
)

// Environment roles used as keys in Manager.Environments; see
// test/e2e/estate for what each one is.
const (
	RoleLocal  = estate.RoleLocal
	RoleAgent  = estate.RoleAgent
	RoleEdge   = estate.RoleEdge
	RoleSwarm  = estate.RoleSwarm
	RolePodman = estate.RolePodman
)

// LocalEnvironmentID is the fixed ID Arcane gives every manager's own
// environment.
const LocalEnvironmentID = estate.LocalEnvironmentID

// Estate is the content of the estate file.
type Estate = estate.Estate

// Manager describes one provisioned Arcane manager.
type Manager = estate.Manager

// DefaultEstatePath returns the estate file location: $ARCANE_E2E_ESTATE when
// set, otherwise .estate.json inside dir (normally test/e2e).
func DefaultEstatePath(dir string) string { return estate.DefaultPath(dir) }

// ParseEstate decodes and validates an estate file's content.
func ParseEstate(data []byte) (*Estate, error) { return estate.Parse(data) }

// LoadEstate reads and validates the estate file at path.
func LoadEstate(path string) (*Estate, error) { return estate.Load(path) }
