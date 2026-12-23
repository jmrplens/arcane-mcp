// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package resources

import (
	"context"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

// codeSpan is one inline code span of a guide.
var codeSpan = regexp.MustCompile("`([^`]+)`")

// actionLike is a code span shaped like a catalog action ID.
var actionLike = regexp.MustCompile(`^[a-z][a-z0-9_]*\.[a-zA-Z][a-zA-Z0-9_]*$`)

// fieldPaths are the dotted result fields guides may name in code spans;
// every other span shaped like domain.action must be a catalog action, so a
// mistyped action ID cannot pass as a field.
var fieldPaths = map[string]bool{
	"state.status": true, "state.exitCode": true, "state.startedAt": true, "state.finishedAt": true,
	"state.health": true, "config.healthcheck": true, "config.env": true,
}

// arcaneURI is an arcane:// URI or template written in a guide.
var arcaneURI = regexp.MustCompile(`arcane://[A-Za-z0-9_{}/.-]+[A-Za-z0-9_}]`)

func TestUnit_Guides_EveryActionIDExistsInTheCatalog(t *testing.T) {
	specs, err := tools.AllSpecs()
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, s := range specs {
		ids[s.ID] = true
	}
	for _, g := range Guides {
		t.Run(g.Slug, func(t *testing.T) {
			named := 0
			for _, m := range codeSpan.FindAllStringSubmatch(g.Body(), -1) {
				span := m[1]
				if !actionLike.MatchString(span) || fieldPaths[span] {
					continue
				}
				named++
				if !ids[span] {
					t.Errorf("%s names %q, which is not a catalog action", g.Slug, span)
				}
			}
			if named < 8 {
				t.Errorf("%s names %d actions; a guide should lead through real actions", g.Slug, named)
			}
		})
	}
}

func TestUnit_Guides_EveryResourceURIIsServed(t *testing.T) {
	served := map[string]bool{"arcane://tools": true, "arcane://tools/{id}": true}
	for _, r := range Data {
		served[r.URI] = true
	}
	for _, g := range Guides {
		served[g.URI()] = true
	}
	for _, g := range Guides {
		for _, surface := range []string{config.SurfaceDynamic, config.SurfaceMeta, config.SurfaceIndividual} {
			for _, uri := range arcaneURI.FindAllString(GuideText(g, surface), -1) {
				if !served[uri] {
					t.Errorf("%s (%s) mentions %s, which is not served", g.Slug, surface, uri)
				}
			}
		}
	}
}

func TestUnit_Guides_TableAndFilesAgree(t *testing.T) {
	files, err := fs.Glob(guideFiles, "guides/*.md")
	if err != nil {
		t.Fatal(err)
	}
	var slugs []string
	for _, g := range Guides {
		slugs = append(slugs, g.Slug)
		body := g.Body()
		if !strings.HasPrefix(body, "# ") || g.Title == "" || g.Description == "" {
			t.Errorf("%s: a guide needs a title, a description and a level-1 heading", g.Slug)
		}
		if strings.Count(body, "```")%2 != 0 {
			t.Errorf("%s: unclosed fence", g.Slug)
		}
	}
	for _, f := range files {
		slug := strings.TrimSuffix(strings.TrimPrefix(f, "guides/"), ".md")
		if !slices.Contains(slugs, slug) {
			t.Errorf("%s is embedded but not in Guides", f)
		}
	}
	if len(files) != len(Guides) {
		t.Errorf("%d files, %d guides", len(files), len(Guides))
	}
}

func TestUnit_Guide_MissingFile_Panics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("a guide without a file did not panic")
		}
	}()
	_ = Guide{Slug: "nope"}.Body()
}

func TestUnit_GuideText_SurfaceNote(t *testing.T) {
	g := Guides[0]
	tests := []struct {
		surface string
		want    string
	}{
		{config.SurfaceDynamic, "arcane_execute_action"},
		{config.SurfaceMeta, "arcane_project `{\"action\": \"deploy\""},
		{config.SurfaceIndividual, "arcane_project_deploy"},
		{"", "arcane_execute_action"},
	}
	for _, tt := range tests {
		t.Run(tt.surface, func(t *testing.T) {
			text := GuideText(g, tt.surface)
			if !strings.HasPrefix(text, g.Body()) || !strings.Contains(text, tt.want) || !strings.Contains(text, "confirm: true") {
				t.Errorf("text tail = %q", text[len(g.Body()):])
			}
		})
	}
}

func TestUnit_Guides_ReadAsMarkdown(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, cat, nil, Options{Surface: config.SurfaceIndividual})
	sizes := map[string]int64{}
	for r, listErr := range cs.Resources(context.Background(), nil) {
		if listErr != nil {
			t.Fatal(listErr)
		}
		sizes[r.URI] = r.Size
		if strings.HasPrefix(r.URI, "arcane://guides/") && r.MIMEType != MarkdownType {
			t.Errorf("%s: MIME type %s", r.URI, r.MIMEType)
		}
	}
	for _, g := range Guides {
		res, readErr := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: g.URI()})
		if readErr != nil {
			t.Fatal(readErr)
		}
		c := res.Contents[0]
		if c.MIMEType != MarkdownType || c.Text != GuideText(g, config.SurfaceIndividual) || sizes[g.URI()] != int64(len(c.Text)) {
			t.Errorf("%s: %s, %d bytes, listed size %d", g.URI(), c.MIMEType, len(c.Text), sizes[g.URI()])
		}
	}
}
