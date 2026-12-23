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
	exclude := map[string]bool{}
	for _, e := range opts.Exclude {
		if e = strings.TrimSpace(e); e != "" {
			exclude[e] = true
		}
	}
	seen := map[string]bool{}
	matched := map[string]bool{}
	rendered := map[string]string{}
	for i := range specs {
		s := specs[i]
		if err := s.Validate(); err != nil {
			return nil, fmt.Errorf("actioncatalog: %w", err)
		}
		if seen[s.ID] {
			return nil, fmt.Errorf("actioncatalog: duplicate action %q", s.ID)
		}
		seen[s.ID] = true
		// "a_b.c" and "a.b_c" render to the same individual tool name.
		name := IndividualToolName(s.ID)
		if other, dup := rendered[name]; dup {
			return nil, fmt.Errorf("actioncatalog: %s and %s both render as tool %q", other, s.ID, name)
		}
		rendered[name] = s.ID

		withheldAliases := []string{name, MetaToolName(s.Domain) + "." + s.Action, s.OperationID}
		excluded := false
		for _, n := range []string{s.ID, s.Domain, MetaToolName(s.Domain), name} {
			if exclude[n] {
				excluded = true
				matched[n] = true
			}
		}
		switch {
		case excluded:
			c.withhold(s.ID, WithheldExcluded, withheldAliases)
			continue
		case opts.ReadOnly && s.Mutating:
			c.withhold(s.ID, WithheldReadOnly, withheldAliases)
			continue
		}
		sp := &s
		c.ordered = append(c.ordered, sp)
		c.byID[s.ID] = sp
		c.byDomain[s.Domain] = append(c.byDomain[s.Domain], sp)
	}
	for e := range exclude {
		if !matched[e] {
			c.unmatched = append(c.unmatched, e)
		}
	}
	sort.Strings(c.unmatched)
	for _, e := range c.unmatched {
		slog.Warn("ARCANE_MCP_EXCLUDE_TOOLS entry matches no action, domain or tool, so it hides nothing. Use an action ID (container.delete), a domain (container) or a tool name (arcane_container, arcane_container_delete)", "entry", e)
	}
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
	return c, nil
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
