// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package prompts

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/resources"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

// The tests in this file close the conditions gobco showed evaluated one way
// only and the mutants gremlins showed living (make coverage-conditions /
// coverage-mutants PKG=./internal/prompts).

func TestHandler_RequestWithoutParams_BuildsWithNoArguments(t *testing.T) {
	cat := buildCatalog(t, actioncatalog.Options{})
	res, err := cleanupDisk.handler(cat, Options{})(context.Background(), &mcp.GetPromptRequest{})
	if err != nil || len(res.Messages) != 1 {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	want, err := cleanupDisk.Build(cat, Options{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if text(t, res) != text(t, want) {
		t.Errorf("a request without params built\n%s\nwant the prompt with no arguments\n%s", text(t, res), text(t, want))
	}
}

func TestGuide_FindsEachGuideBySlug(t *testing.T) {
	for _, g := range resources.Guides {
		t.Run(g.Slug, func(t *testing.T) {
			got, ok := guide(g.Slug)
			if !ok || got.Slug != g.Slug {
				t.Errorf("guide(%q) = %q, %v", g.Slug, got.Slug, ok)
			}
		})
	}
	for _, slug := range []string{"", "no-such-guide"} {
		if got, ok := guide(slug); ok {
			t.Errorf("guide(%q) = %q, want none", slug, got.Slug)
		}
	}
}

// stepLine matches a numbered step of a prompt message.
var stepLine = regexp.MustCompile(`(?m)^(\d+)\. `)

func TestBuild_ConditionalSteps_FollowTheArguments_NumberedFromOne(t *testing.T) {
	cat := buildCatalog(t, actioncatalog.Options{})
	tests := []struct {
		name    string
		args    map[string]string
		want    []string
		notWant []string
	}{
		{"without imageId: the estate-wide steps", nil, []string{"`vulnerability.summary`", "`vulnerability.overview`"}, []string{"`vulnerability.image_summary`", "`vulnerability.image_scan`"}},
		{"with imageId: the image's steps", map[string]string{ArgImageID: "nginx"}, []string{"`vulnerability.image_summary`", "`vulnerability.image_list`"}, []string{"`vulnerability.summary`", "`vulnerability.overview`"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg := build(t, securityReport, cat, Options{}, tt.args)
			for _, w := range tt.want {
				if !strings.Contains(msg, w) {
					t.Errorf("message lacks %s:\n%s", w, msg)
				}
			}
			for _, w := range tt.notWant {
				if strings.Contains(msg, w) {
					t.Errorf("message has %s:\n%s", w, msg)
				}
			}
			nums := stepLine.FindAllStringSubmatch(msg, -1)
			if len(nums) < 2 {
				t.Fatalf("steps = %v", nums)
			}
			for i, m := range nums {
				if m[1] != strconv.Itoa(i+1) {
					t.Errorf("step %d is numbered %s:\n%s", i+1, m[1], msg)
				}
			}
		})
	}
}

func TestBuild_SafeMode_MarksAMutatingActionThatIsNotDestructive(t *testing.T) {
	cat := buildCatalog(t, actioncatalog.Options{})
	spec, ok := cat.Lookup("vulnerability.image_scan")
	if !ok || !spec.Mutating || spec.Destructive {
		t.Fatalf("vulnerability.image_scan: ok %v mutating %v destructive %v; pick another mutating, non-destructive action", ok, spec != nil && spec.Mutating, spec != nil && spec.Destructive)
	}
	msg := build(t, securityReport, cat, Options{SafeMode: true}, map[string]string{ArgImageID: "nginx"})
	if !strings.Contains(msg, "`vulnerability.image_scan` (safe mode: preview only)") {
		t.Errorf("message does not mark the scan for safe mode:\n%s", msg)
	}
}

func TestQuote_CutsOnlyBeyondTheLimit(t *testing.T) {
	tests := []struct {
		runes int
		cut   bool
	}{
		{maxValueRunes - 1, false},
		{maxValueRunes, false},
		{maxValueRunes + 1, true},
	}
	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.runes), func(t *testing.T) {
			got := quote(strings.Repeat("é", tt.runes))
			if cut := strings.HasSuffix(got, `..."`); cut != tt.cut {
				t.Errorf("quote of %d runes = %s, cut %v, want %v", tt.runes, got, cut, tt.cut)
			}
		})
	}
}

// A step that changes state is left out in read-only mode only; the other
// steps stay in both modes.
func TestBuild_ChangingSteps_DroppedOnlyInReadOnlyMode(t *testing.T) {
	cat := buildCatalog(t, actioncatalog.Options{})
	const changing = "wait for the user's decision before changing anything"
	tests := []struct {
		name     string
		opts     Options
		changing bool
	}{
		{"default", Options{}, true},
		{"read-only", Options{ReadOnly: true}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg := build(t, diagnoseContainer, cat, tt.opts, map[string]string{ArgContainerID: "web"})
			if strings.Contains(msg, changing) != tt.changing {
				t.Errorf("changing step present = %v, want %v:\n%s", !tt.changing, tt.changing, msg)
			}
			if len(stepLine.FindAllString(msg, -1)) < 2 {
				t.Errorf("the other steps are missing:\n%s", msg)
			}
		})
	}
}
