// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package actioncatalog holds the validated, filtered set of actions one
// server serves. Filtering happens once, here, so no surface has to remember
// read-only mode or exclusions: a surface projects whatever the catalog
// contains.
package actioncatalog

import (
	"fmt"
	"log/slog"
	"sort"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// ToolPrefix prefixes every MCP tool name this server registers.
const ToolPrefix = "arcane_"

// Options filters the catalog.
type Options struct {
	// ReadOnly removes every mutating action.
	ReadOnly bool
	// Exclude removes actions by canonical ID, by domain, or by the tool name
	// of any surface (arcane_container, arcane_container_delete).
	Exclude []string
}

// Catalog is an ordered, validated set of actions.
type Catalog struct {
	ordered  []*toolutil.ActionSpec
	byID     map[string]*toolutil.ActionSpec
	byDomain map[string][]*toolutil.ActionSpec
	domains  []string
	aliases  map[string]string
	// withheld maps IDs removed by a filter to the reason, so execute can
	// answer "not available because ..." rather than "unknown action".
	withheld      map[string]string
	withheldAlias map[string]string
	// unmatched are the exclusion entries that named nothing.
	unmatched []string
}

// Build validates every spec and keeps those opts allow. An exclusion entry
// that names no action, domain or tool is logged as a warning (it hides
// nothing, which is likely a typo) and reported by UnmatchedExclusions.
func Build(specs []toolutil.ActionSpec, opts Options) (*Catalog, error) {
	c := &Catalog{
		byID:          map[string]*toolutil.ActionSpec{},
		byDomain:      map[string][]*toolutil.ActionSpec{},
		aliases:       map[string]string{},
		withheld:      map[string]string{},
		withheldAlias: map[string]string{},
	}
	exclude := newExclusions(opts.Exclude)
	names := declaredNames{ids: map[string]bool{}, tools: map[string]string{}}
	for i := range specs {
		s := specs[i]
		if err := s.Validate(); err != nil {
			return nil, fmt.Errorf("actioncatalog: %w", err)
		}
		if err := names.claim(s.ID); err != nil {
			return nil, err
		}
		c.place(&s, exclude, opts.ReadOnly)
	}
	c.unmatched = exclude.unmatched()
	for _, e := range c.unmatched {
		slog.Warn("ARCANE_MCP_EXCLUDE_TOOLS entry matches no action, domain or tool, so it hides nothing. Use an action ID (container.delete), a domain (container) or a tool name (arcane_container, arcane_container_delete)", "entry", e)
	}
	c.index()
	return c, nil
}

// exclusions are the entries of Options.Exclude, each with whether it has
// named an action so far.
type exclusions map[string]bool

// newExclusions reads the entries, trimmed, and drops the empty ones.
func newExclusions(entries []string) exclusions {
	x := exclusions{}
	for _, e := range entries {
		if e = strings.TrimSpace(e); e != "" {
			x[e] = false
		}
	}
	return x
}

// match reports whether an entry is one of names, and marks every entry
// that is as having named an action.
func (x exclusions) match(names ...string) bool {
	excluded := false
	for _, n := range names {
		if _, listed := x[n]; listed {
			excluded = true
			x[n] = true
		}
	}
	return excluded
}

// unmatched are the entries that named no action, sorted.
func (x exclusions) unmatched() []string {
	var out []string
	for e, matched := range x {
		if !matched {
			out = append(out, e)
		}
	}
	sort.Strings(out)
	return out
}

// declaredNames are the names the actions seen so far have taken: their
// IDs, and their individual tool names with the ID that has each.
type declaredNames struct {
	ids   map[string]bool
	tools map[string]string
}

// claim takes the names of the action id, or fails when an earlier action
// has one of them.
func (n declaredNames) claim(id string) error {
	if n.ids[id] {
		return fmt.Errorf("actioncatalog: duplicate action %q", id)
	}
	n.ids[id] = true
	// "a_b.c" and "a.b_c" render to the same individual tool name.
	name := IndividualToolName(id)
	if other, dup := n.tools[name]; dup {
		return fmt.Errorf("actioncatalog: %s and %s both render as tool %q", other, id, name)
	}
	n.tools[name] = id
	return nil
}

// place puts s among the actions served or, when an exclusion names it or
// read-only mode removes it, among those withheld.
func (c *Catalog) place(s *toolutil.ActionSpec, exclude exclusions, readOnly bool) {
	name, metaTool := IndividualToolName(s.ID), MetaToolName(s.Domain)
	withheldAliases := []string{name, metaTool + "." + s.Action, s.OperationID}
	switch {
	case exclude.match(s.ID, s.Domain, metaTool, name):
		c.withhold(s.ID, WithheldExcluded, withheldAliases)
	case readOnly && s.Mutating:
		c.withhold(s.ID, WithheldReadOnly, withheldAliases)
	default:
		c.ordered = append(c.ordered, s)
		c.byID[s.ID] = s
		c.byDomain[s.Domain] = append(c.byDomain[s.Domain], s)
	}
}

// index orders the actions placed, lists their domains and records every
// surface's name for each action.
func (c *Catalog) index() {
	sort.Slice(c.ordered, func(i, j int) bool { return c.ordered[i].ID < c.ordered[j].ID })
	for d, list := range c.byDomain {
		sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
		c.domains = append(c.domains, d)
	}
	sort.Strings(c.domains)
	for _, s := range c.ordered {
		// Every surface's name for an action resolves on execute, so a model
		// that learnt a tool name on one surface can still call it here.
		c.aliases[IndividualToolName(s.ID)] = s.ID
		c.aliases[MetaToolName(s.Domain)+"."+s.Action] = s.ID
		c.aliases[s.OperationID] = s.ID
	}
}

// UnmatchedExclusions returns the exclusion entries that matched no action,
// domain or tool name, sorted.
func (c *Catalog) UnmatchedExclusions() []string { return c.unmatched }

// Actions returns every action in ID order.
func (c *Catalog) Actions() []*toolutil.ActionSpec { return c.ordered }

// Domains returns the domains with at least one action.
func (c *Catalog) Domains() []string { return c.domains }

// ByDomain returns one domain's actions.
func (c *Catalog) ByDomain(domain string) []*toolutil.ActionSpec { return c.byDomain[domain] }

// Len is the number of actions.
func (c *Catalog) Len() int { return len(c.ordered) }

// Lookup resolves a canonical ID or any surface's name for an action.
func (c *Catalog) Lookup(name string) (*toolutil.ActionSpec, bool) {
	name = strings.TrimSpace(name)
	if s, ok := c.byID[name]; ok {
		return s, true
	}
	if id, ok := c.aliases[name]; ok {
		return c.byID[id], true
	}
	return nil, false
}

func (c *Catalog) withhold(id, reason string, aliases []string) {
	c.withheld[id] = reason
	for _, a := range aliases {
		c.withheldAlias[a] = id
	}
}

// Withheld reports why a known action, named by its ID or by any surface's
// name for it, is not in this catalog.
func (c *Catalog) Withheld(name string) (string, bool) {
	_, r, ok := c.WithheldAction(name)
	return r, ok
}

// WithheldAction is Withheld with the canonical ID of the withheld action.
func (c *Catalog) WithheldAction(name string) (id, reason string, ok bool) {
	id = strings.TrimSpace(name)
	if canonical, found := c.withheldAlias[id]; found {
		id = canonical
	}
	reason, ok = c.withheld[id]
	if !ok {
		return "", "", false
	}
	return id, reason, true
}

// Why an action is withheld: the reasons Withheld returns.
const (
	WithheldExcluded = "excluded by the server configuration (ARCANE_MCP_EXCLUDE_TOOLS)"
	WithheldReadOnly = "the server runs in read-only mode (ARCANE_MCP_READ_ONLY)"
)

// WithheldMessage is how a surface refuses a call that names a withheld
// action: its canonical ID (whatever name the caller used) and the reason,
// the same on the dynamic and meta surfaces.
func WithheldMessage(name, reason string) string {
	return fmt.Sprintf("action %q is not available: %s", name, reason)
}

// WithheldAuditReason is the audit log's reason for refusing a call to an
// action withheld for reason: read_only or excluded, never unknown_action.
func WithheldAuditReason(reason string) string {
	if reason == WithheldReadOnly {
		return toolutil.ReasonReadOnly
	}
	return toolutil.ReasonExcluded
}

// MetaToolName is the meta-surface tool of a domain.
func MetaToolName(domain string) string { return ToolPrefix + domain }

// IndividualToolName is the individual-surface tool of an action.
func IndividualToolName(id string) string {
	return ToolPrefix + strings.ReplaceAll(id, ".", "_")
}
