// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/jmrplens/arcane-mcp/v3/cmd/audit_e2e_coverage/ledger"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
)

// untestedEntry is one action test/e2e/untested.yaml declares the estate
// cannot exercise.
type untestedEntry struct {
	ID     string `yaml:"id"`
	Reason string `yaml:"reason"`
}

// loadUntested reads untested.yaml; a missing file is an empty list.
func loadUntested(path string) ([]untestedEntry, error) {
	raw, err := os.ReadFile(filepath.Clean(path))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var doc struct {
		Untested []untestedEntry `yaml:"untested"`
	}
	if err = yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	for i := range doc.Untested {
		doc.Untested[i].Reason = strings.TrimSpace(doc.Untested[i].Reason)
	}
	return doc.Untested, nil
}

// environmentSkip declares an action that a particular host cannot reach,
// recognized by the error the recorded calls returned. It excuses that
// failure and no other: a different error stays error_only.
type environmentSkip struct {
	// Action is the catalog action.
	Action string
	// ErrorContains must be part of the cell's recorded error.
	ErrorContains string
	// ErrorMatches, when set, must match the recorded error as well: it
	// narrows a declaration to the failures it is about (a service's 5xx,
	// not its 404). An error cut short in the ledger before the part it
	// reads does not match, and stays a failure.
	ErrorMatches *regexp.Regexp
	// CgroupVersion, when set ("1" or "2"), limits the declaration to runs
	// whose host reports that cgroup version: on any other host, or one the
	// record does not describe, the same error is a failure.
	CgroupVersion string
	// Intermittent marks a declaration about a third-party service that
	// fails now and then rather than on a kind of host: a run where the
	// action succeeded says nothing against it, so no environment-unused
	// note is raised; a run where it excused a failure gets an
	// environment-intermittent note instead, since a service that stopped
	// serving for good would look the same.
	Intermittent bool
	// Reason says why, in English; both pages quote it.
	Reason string
}

// appliesTo reports whether the declaration holds for a run on host.
func (e environmentSkip) appliesTo(host *ledger.Host) bool {
	if e.CgroupVersion == "" {
		return true
	}
	return host != nil && host.CgroupVersion == e.CgroupVersion
}

// environmentSkips are the declarations the classification applies.
var environmentSkips = []environmentSkip{
	{
		Action:        "backup.restore",
		ErrorContains: "inspect Arcane container: Error response from daemon: No such container",
		CgroupVersion: "1",
		Reason: "On a cgroup v1 host the restore fails inside the estate's Docker-in-Docker " +
			"('inspect Arcane container: No such container'); on cgroup v2 hosts, such as GitHub's runners, it " +
			"succeeds and TestPlatform_PrivateManager checks that it took effect.",
	},
	{
		Action:        "template.download",
		ErrorContains: "failed to fetch compose content from",
		// What TestProjects_Templates accepts (templateHostDown): a 5xx, a
		// failed request or a failed name lookup; a 404 is a failure.
		ErrorMatches: regexp.MustCompile(`failed to fetch compose content from \S+: (HTTP status 5\d\d for URL|failed to fetch |Remote URL is not allowed: lookup )`),
		Intermittent: true,
		Reason: "Fetches the template's compose file from registry.getarcane.app, which now and then fails to answer (GitHub's runners " +
			"got 502 on 2026-10-24; the runs of 2026-10-26, 2026-11-02 and 2026-11-06 downloaded it). TestProjects_Templates accepts " +
			"only a 5xx, a failed request or a failed name lookup for that file, and checks the downloaded template whenever the host answers.",
	},
}

// declarations are the inputs of the classification besides the record.
type declarations struct {
	untested    map[string]string
	environment []environmentSkip
	// skips are the skips a run may end with (skips.go); empty but for the
	// command's own run, which takes skipDeclarations.
	skips []skipDeclaration
}

// newDeclarations indexes untested.yaml.
func newDeclarations(untested []untestedEntry, env []environmentSkip) declarations {
	d := declarations{untested: map[string]string{}, environment: env}
	for _, u := range untested {
		d.untested[u.ID] = u.Reason
	}
	return d
}

// intermittentNotes names every action an Intermittent declaration excused
// in the record: such a failure looks the same as a service gone for good,
// so each record and each check says so rather than counting it silently.
func intermittentNotes(rec *record, decl declarations) []string {
	var notes []string
	for _, id := range sortedKeys(rec.Actions) {
		ar := rec.Actions[id]
		if ar.Status != statusEnvironment {
			continue
		}
		for _, surface := range surfacecall.Surfaces {
			if e, ok := decl.environmentFor(id, ar.Surfaces[surface], rec.Run.Host); ok && e.Intermittent {
				notes = append(notes, fmt.Sprintf("environment-intermittent: %s excused as intermittent in this record (%s): if it keeps failing, the service may be gone rather than down", id, describeCells(ar)))
				break
			}
		}
	}
	return notes
}

// environmentFor returns the declaration that excuses a cell of a run on
// host, if any.
func (d declarations) environmentFor(id string, c *cell, host *ledger.Host) (environmentSkip, bool) {
	if c == nil || c.State != stateErrorOnly {
		return environmentSkip{}, false
	}
	for _, e := range d.environment {
		if e.Action == id && e.ErrorContains != "" && strings.Contains(c.Error, e.ErrorContains) && e.appliesTo(host) &&
			(e.ErrorMatches == nil || e.ErrorMatches.MatchString(c.Error)) {
			return e, true
		}
	}
	return environmentSkip{}, false
}
