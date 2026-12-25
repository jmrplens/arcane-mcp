// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
)

// The ratchets' files, relative to the repository root.
const (
	floorPath     = "test/e2e/coverage-floor.json"
	overviewsPath = "internal/domaindocs/domains"
)

// result is one ratchet's verdict: a line to print, and whether it failed.
type result struct {
	name   string
	line   string
	failed bool
}

// reader reads one tree's files (tree, or a test's map).
type reader interface {
	file(ctx context.Context, path string) ([]byte, error)
	list(ctx context.Context, dir string) ([]string, error)
}

// floor is the part of the e2e floor the ratchet compares.
type floor struct {
	Covered int `json:"covered"`
	Modes   int `json:"modes"`
}

// readFloor reads the floor of a tree; found is false when it has none.
func readFloor(ctx context.Context, r reader) (f floor, found bool, err error) {
	raw, err := r.file(ctx, floorPath)
	if errors.Is(err, errNoPath) {
		return floor{}, false, nil
	}
	if err != nil {
		return floor{}, false, err
	}
	if err = json.Unmarshal(raw, &f); err != nil {
		return floor{}, false, fmt.Errorf("decode %s: %w", floorPath, err)
	}
	return f, true, nil
}

// checkFloor holds the head's floor to the base's: neither number falls.
func checkFloor(ctx context.Context, base, head reader) result {
	r := result{name: "e2e floor"}
	was, wasFound, err := readFloor(ctx, base)
	if err == nil && !wasFound {
		r.line = fmt.Sprintf("the base has no %s: nothing to compare", floorPath)
		return r
	}
	var now floor
	var nowFound bool
	if err == nil {
		now, nowFound, err = readFloor(ctx, head)
	}
	switch {
	case err != nil:
		r.line, r.failed = err.Error(), true
	case !nowFound:
		r.line, r.failed = fmt.Sprintf("%s is gone (the base has covered %d, modes %d): it is committed, and only make e2e-coverage-adopt writes it", floorPath, was.Covered, was.Modes), true
	default:
		var lowered []string
		if now.Covered < was.Covered {
			lowered = append(lowered, fmt.Sprintf("covered %d -> %d", was.Covered, now.Covered))
		}
		if now.Modes < was.Modes {
			lowered = append(lowered, fmt.Sprintf("modes %d -> %d", was.Modes, now.Modes))
		}
		if len(lowered) > 0 {
			r.line, r.failed = fmt.Sprintf("%s lowered (%s): it only rises, by make e2e-coverage-adopt; restore it", floorPath, strings.Join(lowered, ", ")), true
			return r
		}
		r.line = fmt.Sprintf("covered %d -> %d, modes %d -> %d", was.Covered, now.Covered, was.Modes, now.Modes)
	}
	return r
}

// openOverviews returns the domains of a tree whose overview is an open
// item, sorted, and all its domains; found is false when it has no
// overviews directory.
func openOverviews(ctx context.Context, r reader) (open, all []string, found bool, err error) {
	names, err := r.list(ctx, overviewsPath)
	if errors.Is(err, errNoPath) {
		return nil, nil, false, nil
	}
	if err != nil {
		return nil, nil, false, err
	}
	for _, name := range names {
		domain, ok := strings.CutSuffix(path.Base(name), ".json")
		if !ok {
			continue
		}
		raw, readErr := r.file(ctx, overviewsPath+"/"+domain+".json")
		if readErr != nil {
			return nil, nil, false, readErr
		}
		var o struct {
			Open bool `json:"open"`
		}
		if err = json.Unmarshal(raw, &o); err != nil {
			return nil, nil, false, fmt.Errorf("decode %s/%s.json: %w", overviewsPath, domain, err)
		}
		all = append(all, domain)
		if o.Open {
			open = append(open, domain)
		}
	}
	slices.Sort(open)
	return open, all, true, nil
}

// checkOverviews holds the head's open overviews to the base's: their
// number does not grow.
func checkOverviews(ctx context.Context, base, head reader) result {
	r := result{name: "open domain overviews"}
	was, wasAll, wasFound, err := openOverviews(ctx, base)
	if err == nil && !wasFound {
		r.line = fmt.Sprintf("the base has no %s: nothing to compare", overviewsPath)
		return r
	}
	var now []string
	var nowFound bool
	if err == nil {
		now, _, nowFound, err = openOverviews(ctx, head)
	}
	switch {
	case err != nil:
		r.line, r.failed = err.Error(), true
		return r
	case !nowFound:
		// Moved or deleted: whatever it now reads, the count cannot be
		// held where it was.
		r.line, r.failed = fmt.Sprintf("%s is gone (the base has %d of %d domains open): the overviews live there, one file per domain", overviewsPath, len(was), len(wasAll)), true
		return r
	}
	if len(now) <= len(was) {
		r.line = fmt.Sprintf("%d -> %d open", len(was), len(now))
		return r
	}
	var newly []string
	for _, d := range now {
		switch {
		case !slices.Contains(wasAll, d):
			newly = append(newly, d+" (a new domain)")
		case !slices.Contains(was, d):
			newly = append(newly, d)
		}
	}
	r.line = fmt.Sprintf("%d -> %d open (newly open: %s): write the overview rather than open one (docs/domain-overviews.md)", len(was), len(now), strings.Join(newly, ", "))
	r.failed = true
	return r
}
