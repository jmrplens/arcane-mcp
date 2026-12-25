// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"testing"
)

// mapTree is a tree held in memory: path to content. readErr makes every
// read of that path fail.
type mapTree struct {
	files   map[string]string
	readErr map[string]bool
}

func (m mapTree) file(_ context.Context, p string) ([]byte, error) {
	if m.readErr[p] {
		return nil, errors.New("git broke reading " + p)
	}
	s, ok := m.files[p]
	if !ok {
		return nil, fmt.Errorf("%s: %w", p, errNoPath)
	}
	return []byte(s), nil
}

func (m mapTree) list(_ context.Context, dir string) ([]string, error) {
	if m.readErr[dir] {
		return nil, errors.New("git broke listing " + dir)
	}
	var names []string
	for p := range m.files {
		if rest, ok := strings.CutPrefix(p, dir+"/"); ok && !strings.Contains(rest, "/") {
			names = append(names, p)
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("%s: %w", dir, errNoPath)
	}
	return names, nil
}

func floorTree(covered, modes int) mapTree {
	return mapTree{files: map[string]string{floorPath: fmt.Sprintf(`{"note": "n", "covered": %d, "modes": %d}`, covered, modes)}}
}

func TestCheckFloor(t *testing.T) {
	tests := []struct {
		name       string
		base, head mapTree
		failed     bool
		want       string
	}{
		{"equal", floorTree(462, 5), floorTree(462, 5), false, "covered 462 -> 462, modes 5 -> 5"},
		{"raised", floorTree(462, 5), floorTree(463, 6), false, "covered 462 -> 463, modes 5 -> 6"},
		{"covered lowered", floorTree(462, 5), floorTree(461, 5), true, "test/e2e/coverage-floor.json lowered (covered 462 -> 461): it only rises, by make e2e-coverage-adopt; restore it"},
		{"modes lowered", floorTree(462, 5), floorTree(462, 4), true, "lowered (modes 5 -> 4)"},
		{"both lowered, one raised", floorTree(462, 5), floorTree(400, 6), true, "lowered (covered 462 -> 400)"},
		{"both lowered", floorTree(462, 5), floorTree(0, 0), true, "lowered (covered 462 -> 0, modes 5 -> 0)"},
		{"a field dropped", floorTree(462, 5), mapTree{files: map[string]string{floorPath: `{"covered": 462}`}}, true, "lowered (modes 5 -> 0)"},
		{"gone", floorTree(462, 5), mapTree{}, true, "test/e2e/coverage-floor.json is gone (the base has covered 462, modes 5)"},
		{"no floor at the base", mapTree{}, mapTree{}, false, "the base has no test/e2e/coverage-floor.json: nothing to compare"},
		{"no floor at the base, one at the head", mapTree{}, floorTree(1, 1), false, "nothing to compare"},
		{"base unreadable", mapTree{readErr: map[string]bool{floorPath: true}}, floorTree(1, 1), true, "git broke reading"},
		{"head unreadable", floorTree(1, 1), mapTree{readErr: map[string]bool{floorPath: true}}, true, "git broke reading"},
		{"base undecodable", mapTree{files: map[string]string{floorPath: "{"}}, floorTree(1, 1), true, "decode test/e2e/coverage-floor.json"},
		{"head undecodable", floorTree(1, 1), mapTree{files: map[string]string{floorPath: `{"covered": "many"}`}}, true, "decode test/e2e/coverage-floor.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := checkFloor(context.Background(), tt.base, tt.head)
			if r.failed != tt.failed || !strings.Contains(r.line, tt.want) || r.name != "e2e floor" {
				t.Fatalf("checkFloor = %+v, want failed %v and %q", r, tt.failed, tt.want)
			}
		})
	}
}

// overviews is a tree with the given domains' overview files: open ones
// {"open": true}, the others written.
func overviews(open []string, written ...string) mapTree {
	m := mapTree{files: map[string]string{}}
	for _, d := range open {
		m.files[overviewsPath+"/"+d+".json"] = `{"open": true}`
	}
	for _, d := range written {
		m.files[overviewsPath+"/"+d+".json"] = `{"overview": {"en": ["x"], "es": ["x"]}}`
	}
	return m
}

func TestCheckOverviews(t *testing.T) {
	withExtra := overviews([]string{"b"}, "a")
	withExtra.files[overviewsPath+"/README.md"] = "not a domain"
	withExtra.files[overviewsPath+"/sub/c.json"] = `{"open": true}`
	tests := []struct {
		name       string
		base, head mapTree
		failed     bool
		want       string
	}{
		{"same", overviews([]string{"a", "b"}, "c"), overviews([]string{"a", "b"}, "c"), false, "2 -> 2 open"},
		{"one written", overviews([]string{"a", "b"}, "c"), overviews([]string{"b"}, "a", "c"), false, "2 -> 1 open"},
		{"one swapped", overviews([]string{"a"}, "b"), overviews([]string{"b"}, "a"), false, "1 -> 1 open"},
		{"one reopened", overviews([]string{"a"}, "b", "c"), overviews([]string{"a", "c"}, "b"), true, "1 -> 2 open (newly open: c): write the overview rather than open one (docs/domain-overviews.md)"},
		{"a new open domain", overviews([]string{"a"}, "b"), overviews([]string{"a", "z"}, "b"), true, "1 -> 2 open (newly open: z (a new domain))"},
		{"a new written domain", overviews([]string{"a"}, "b"), overviews([]string{"a"}, "b", "z"), false, "1 -> 1 open"},
		{"other files are not domains", overviews([]string{"b"}, "a"), withExtra, false, "1 -> 1 open"},
		{"no overviews at the base", mapTree{}, overviews([]string{"a"}), false, "the base has no internal/domaindocs/domains: nothing to compare"},
		{"none at the head", overviews([]string{"a"}), mapTree{}, true, "internal/domaindocs/domains is gone (the base has 1 of 1 domains open)"},
		{"all written at the head", overviews([]string{"a"}, "b"), overviews(nil, "a", "b"), false, "1 -> 0 open"},
		{"base unlistable", mapTree{readErr: map[string]bool{overviewsPath: true}}, overviews(nil, "a"), true, "git broke listing"},
		{"head file unreadable", overviews([]string{"a"}), mapTree{files: overviews([]string{"a"}).files, readErr: map[string]bool{overviewsPath + "/a.json": true}}, true, "git broke reading"},
		{"head file undecodable", overviews([]string{"a"}), mapTree{files: map[string]string{overviewsPath + "/a.json": "{"}}, true, "decode internal/domaindocs/domains/a.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := checkOverviews(context.Background(), tt.base, tt.head)
			if r.failed != tt.failed || !strings.Contains(r.line, tt.want) || r.name != "open domain overviews" {
				t.Fatalf("checkOverviews = %+v, want failed %v and %q", r, tt.failed, tt.want)
			}
		})
	}
}

func TestJudge(t *testing.T) {
	base := floorTree(10, 2)
	maps.Copy(base.files, overviews([]string{"a"}, "b").files)
	head := floorTree(9, 2)
	maps.Copy(head.files, overviews([]string{"a", "b"}).files)
	var out bytes.Buffer
	if !judge(context.Background(), base, head, true, &out) {
		t.Fatal("a lowered floor and a grown count passed")
	}
	for _, want := range []string{
		"::error title=e2e floor::test/e2e/coverage-floor.json lowered (covered 10 -> 9)",
		"FAIL e2e floor: test/e2e/coverage-floor.json lowered",
		"::error title=open domain overviews::1 -> 2 open (newly open: b)",
		"FAIL open domain overviews: 1 -> 2 open",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in\n%s", want, out.String())
		}
	}
	out.Reset()
	if judge(context.Background(), base, base, true, &out) || strings.Contains(out.String(), "::error") || strings.Count(out.String(), "ok ") != 2 {
		t.Fatalf("the base against itself:\n%s", out.String())
	}
	out.Reset()
	if !judge(context.Background(), base, head, false, &out) || strings.Contains(out.String(), "::error") {
		t.Fatalf("without -annotate:\n%s", out.String())
	}
}
