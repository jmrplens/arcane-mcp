// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tools

import (
	"errors"
	"fmt"
	"slices"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// accessData is api/permissions.yaml and api/permission-notes.yaml as Go
// data, written by cmd/gen_permissions into zz_generated_access.go, so the
// server reads no YAML to know what Arcane requires for an action (D59).
// Every value in it is a constant, sorted, and nothing writes through it.
type accessData struct {
	// Arcane is the release the access was read from.
	Arcane string
	// Permissions is Arcane's vocabulary, by name.
	Permissions []toolutil.Permission
	// Actions holds one entry per catalog action, by ID.
	Actions []accessEntry
	// Notes holds the reviewed note of the actions that have one, by
	// action.
	Notes []accessNote
}

// accessEntry is the access one action needs where Arcane registers its
// route.
type accessEntry struct {
	ID          string
	Class       string
	Permissions []string
	// Global are the environment-scoped permissions of Permissions that
	// only a global grant satisfies for this action.
	Global []string
	// Credentials are the credentials Arcane takes for the action.
	Credentials []string
	// Argument is the argument whose value chooses the permissions Arcane
	// checks, "" for none; Values the permissions of each value, by value.
	// Permissions are then all of them.
	Argument string
	Values   []accessValue
}

// accessValue is the permissions one value of an entry's argument needs.
type accessValue struct {
	Value       string
	Permissions []string
}

// accessNote is what an action's handler checks beyond its route.
type accessNote struct {
	Action string
	Note   string
	// WholeEnvironment: the note needs the permission in the whole
	// environment, so the hint says nothing of resource-scoped grants.
	WholeEnvironment bool
}

// checkCredentials refuses an entry whose credentials are not known, or
// that takes some while public or none while not.
func checkCredentials(e accessEntry) error {
	for _, c := range e.Credentials {
		switch c {
		case toolutil.CredentialAPIKey, toolutil.CredentialEnvironmentToken, toolutil.CredentialSession:
		default:
			return fmt.Errorf("%s takes credential %q, which is no credential", e.ID, c)
		}
	}
	if (e.Class == toolutil.AccessPublic) != (len(e.Credentials) == 0) {
		return fmt.Errorf("%s has access %s and credentials %v (a public action takes none, any other some)", e.ID, e.Class, e.Credentials)
	}
	return nil
}

// attachAccess sets every spec's Access from the generated table and
// refuses a spec without an entry, an entry or a note for no spec, two
// entries or notes for one action, a class it does not know and a
// permission outside the vocabulary, so no action is served without the
// access Arcane requires for it (D59).
func attachAccess(specs []toolutil.ActionSpec, table *accessData) error {
	vocab, entries, notes, errs := indexTable(table)
	served := make(map[string]bool, len(specs))
	for i := range specs {
		s := &specs[i]
		served[s.ID] = true
		entry, ok := entries[s.ID]
		if !ok {
			errs = append(errs, fmt.Errorf("%s has no entry in api/permissions.yaml (run make gen-permissions)", s.ID))
			continue
		}
		access, err := accessOf(entry, vocab, notes[s.ID].Note)
		access.WholeEnvironment = notes[s.ID].WholeEnvironment
		if err != nil {
			errs = append(errs, err)
			continue
		}
		s.Access = access
	}
	for _, e := range table.Actions {
		if !served[e.ID] {
			errs = append(errs, fmt.Errorf("api/permissions.yaml has an entry for %s, which no domain declares", e.ID))
		}
	}
	for _, n := range table.Notes {
		if !served[n.Action] {
			errs = append(errs, fmt.Errorf("api/permission-notes.yaml has a note for %s, which no domain declares", n.Action))
		}
	}
	return errors.Join(errs...)
}

// indexTable indexes the table by permission name, by action and by the
// action a note is for, refusing two entries or two notes for one action.
func indexTable(table *accessData) (vocab map[string]toolutil.Permission, entries map[string]accessEntry, notes map[string]accessNote, errs []error) {
	vocab = make(map[string]toolutil.Permission, len(table.Permissions))
	for _, p := range table.Permissions {
		vocab[p.Name] = p
	}
	entries = make(map[string]accessEntry, len(table.Actions))
	for _, e := range table.Actions {
		if _, dup := entries[e.ID]; dup {
			errs = append(errs, fmt.Errorf("the access table has two entries for %s (run make gen-access-table)", e.ID))
		}
		entries[e.ID] = e
	}
	notes = make(map[string]accessNote, len(table.Notes))
	for _, n := range table.Notes {
		if _, dup := notes[n.Action]; dup {
			errs = append(errs, fmt.Errorf("the access table has two notes for %s (run make gen-access-table)", n.Action))
		}
		notes[n.Action] = n
	}
	return vocab, entries, notes, errs
}

// accessOf is the Access of one entry: its class, credentials, note and
// permissions, each a copy of the vocabulary's with where this action
// resolves its grant. An unknown class, credential or permission, and a
// global permission that is none of its environment-scoped ones, are
// refused.
func accessOf(entry accessEntry, vocab map[string]toolutil.Permission, note string) (toolutil.Access, error) {
	switch entry.Class {
	case toolutil.AccessAdmin, toolutil.AccessPermission, toolutil.AccessAuthenticated, toolutil.AccessPublic:
	default:
		return toolutil.Access{}, fmt.Errorf("%s has access %q, which is no access class", entry.ID, entry.Class)
	}
	if err := checkCredentials(entry); err != nil {
		return toolutil.Access{}, err
	}
	var errs []error
	access := toolutil.Access{Class: entry.Class, Credentials: slices.Clone(entry.Credentials), Note: note}
	for _, name := range entry.Permissions {
		p, known := vocab[name]
		if !known {
			errs = append(errs, fmt.Errorf("%s needs %q, which api/permissions.yaml does not define", entry.ID, name))
			continue
		}
		p.Roles = slices.Clone(p.Roles)
		p.ResourceTypes = slices.Clone(p.ResourceTypes)
		p.Resolved = toolutil.ResolvedEnvironment
		if p.Scope != "environment" || slices.Contains(entry.Global, name) {
			p.Resolved = toolutil.ResolvedGlobal
		}
		access.Permissions = append(access.Permissions, p)
	}
	for _, name := range entry.Global {
		if p, known := vocab[name]; !slices.Contains(entry.Permissions, name) || !known || p.Scope != "environment" {
			errs = append(errs, fmt.Errorf("%s resolves %q globally, which is none of its environment-scoped permissions", entry.ID, name))
		}
	}
	errs = append(errs, argumentOf(entry, &access)...)
	return access, errors.Join(errs...)
}

// argumentOf gives access the entry's argument and the permissions of each
// value, refusing values without an argument, an argument without two
// values, a value twice or with a permission the entry does not list, and
// a permission of the entry no value needs.
func argumentOf(entry accessEntry, access *toolutil.Access) []error {
	if entry.Argument == "" {
		if len(entry.Values) > 0 {
			return []error{fmt.Errorf("%s has values but no argument", entry.ID)}
		}
		return nil
	}
	var errs []error
	if len(entry.Values) < 2 {
		errs = append(errs, fmt.Errorf("%s chooses its permissions by %s with %d values", entry.ID, entry.Argument, len(entry.Values)))
	}
	needed := map[string]bool{}
	seen := map[string]bool{}
	access.Argument = entry.Argument
	for _, v := range entry.Values {
		if seen[v.Value] {
			errs = append(errs, fmt.Errorf("%s lists %s=%s twice", entry.ID, entry.Argument, v.Value))
		}
		seen[v.Value] = true
		for _, name := range v.Permissions {
			needed[name] = true
			if !slices.Contains(entry.Permissions, name) {
				errs = append(errs, fmt.Errorf("%s needs %q for %s=%s, which is none of its permissions", entry.ID, name, entry.Argument, v.Value))
			}
		}
		access.ByValue = append(access.ByValue, toolutil.ValuePermissions{Value: v.Value, Permissions: slices.Clone(v.Permissions)})
	}
	for _, name := range entry.Permissions {
		if !needed[name] {
			errs = append(errs, fmt.Errorf("%s lists %q, which no value of %s needs", entry.ID, name, entry.Argument))
		}
	}
	return errs
}
