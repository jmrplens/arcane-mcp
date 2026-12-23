// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package completions

import (
	"slices"
	"strings"
)

// digestPrefix is the algorithm prefix of image IDs; a value carrying it is
// also matched without it, so "bdf5" finds "sha256:bdf5...".
const digestPrefix = "sha256:"

// Match ranks: lower comes first.
const (
	rankValuePrefix = iota
	rankOtherPrefix
	rankContains
	noMatch
)

// ranked is a value with its rank.
type ranked struct {
	value string
	rank  int
	last  bool
}

// match returns the values of items that match typed, case-insensitively:
// first those whose value starts with typed, then those whose ID or label
// starts with it, then those that contain it anywhere; within a rank, items
// marked last after the others, otherwise in the order Arcane listed them. Duplicates and values that are not shaped like
// identifiers are left out. An empty typed matches everything.
func match(items []item, typed string) []string {
	t := strings.ToLower(typed)
	var hits []ranked
	for _, it := range items {
		v, rank := it.match(t)
		if rank != noMatch {
			hits = append(hits, ranked{v, rank, it.last})
		}
	}
	slices.SortStableFunc(hits, func(a, b ranked) int {
		if a.rank != b.rank {
			return a.rank - b.rank
		}
		return boolOrder(a.last) - boolOrder(b.last)
	})
	seen := map[string]bool{}
	var out []string
	for _, h := range hits {
		if seen[h.value] || !validValue(h.value) {
			continue
		}
		seen[h.value] = true
		out = append(out, h.value)
	}
	return out
}

// boolOrder sorts false before true.
func boolOrder(b bool) int {
	if b {
		return 1
	}
	return 0
}

// match is the value it inserts for t (lower case) and its rank.
func (it item) match(t string) (value string, rank int) {
	v := strings.ToLower(it.value)
	if strings.HasPrefix(v, t) || strings.HasPrefix(strings.TrimPrefix(v, digestPrefix), t) {
		return it.value, rankValuePrefix
	}
	if it.id != "" && strings.HasPrefix(strings.ToLower(it.id), t) {
		return it.id, rankOtherPrefix
	}
	contains := strings.Contains(v, t)
	for _, l := range it.labels {
		l = strings.ToLower(l)
		if strings.HasPrefix(l, t) {
			return it.value, rankOtherPrefix
		}
		contains = contains || strings.Contains(l, t)
	}
	if contains {
		return it.value, rankContains
	}
	return "", noMatch
}
