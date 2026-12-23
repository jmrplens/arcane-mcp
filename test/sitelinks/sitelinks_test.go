// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package sitelinks checks the documentation site's internal links: every
// Spanish page links to Spanish pages and every English page to English ones.
// It covers hand-written and generated pages alike, so a generator that
// writes an English link into a Spanish page fails here as well as in its
// own tests.
package sitelinks

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// docsDir is the site's content tree, relative to this package.
const docsDir = "../../site/src/content/docs"

// basePath is the site's base; internal links start with it.
const basePath = "/arcane-mcp/"

// internalLink matches the URL of an internal link in the forms the pages
// use: Markdown inline links and definitions, JSX href attributes and the
// frontmatter `link:` of the homepage hero.
var internalLink = regexp.MustCompile(`(?:\]\(|^\s*\[[^\]]+\]:\s*|href=["'{]+|^\s*link:\s*["']?)(` + regexp.QuoteMeta(basePath) + `[^)\s"'}]*)`)

// link is one internal link found in a page.
type link struct {
	page string // relative to docsDir
	line int
	url  string
}

// siteLinks returns every internal link of every page under docsDir.
func siteLinks(t *testing.T) []link {
	t.Helper()
	var links []link
	err := filepath.WalkDir(docsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if ext := filepath.Ext(path); ext != ".md" && ext != ".mdx" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(docsDir, path)
		if err != nil {
			return err
		}
		for i, text := range strings.Split(string(data), "\n") {
			for _, m := range internalLink.FindAllStringSubmatch(text, -1) {
				links = append(links, link{page: filepath.ToSlash(rel), line: i + 1, url: m[1]})
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return links
}

func TestSite_InternalLinksStayInTheirLocale(t *testing.T) {
	links := siteLinks(t)
	var spanish, english int
	for _, l := range links {
		toSpanish := strings.HasPrefix(l.url, basePath+"es/")
		switch {
		case strings.HasPrefix(l.page, "es/"):
			spanish++
			if !toSpanish {
				t.Errorf("%s:%d: Spanish page links to %s, want %ses/...", l.page, l.line, l.url, basePath)
			}
		default:
			english++
			if toSpanish {
				t.Errorf("%s:%d: English page links to the Spanish page %s", l.page, l.line, l.url)
			}
		}
	}
	// The scan must see links in both locales, or the pattern has stopped
	// matching what the pages write.
	if spanish < 50 || english < 50 {
		t.Errorf("found %d Spanish and %d English internal links; the scan no longer recognizes the pages' links", spanish, english)
	}
}

func TestSite_InternalLinkPattern(t *testing.T) {
	tests := []struct {
		text string
		want []string
	}{
		{"See [Safety](/arcane-mcp/safety/#exclusions).", []string{"/arcane-mcp/safety/#exclusions"}},
		{"| [`a`](/arcane-mcp/reference/tools/a/) | [b](/arcane-mcp/es/b/) |", []string{"/arcane-mcp/reference/tools/a/", "/arcane-mcp/es/b/"}},
		{`		href="/arcane-mcp/es/safety/"`, []string{"/arcane-mcp/es/safety/"}},
		{"      link: /arcane-mcp/getting-started/", []string{"/arcane-mcp/getting-started/"}},
		{"[ref]: /arcane-mcp/testing/", []string{"/arcane-mcp/testing/"}},
		{"[GitHub](https://github.com/jmrplens/arcane-mcp/blob/main/x.md) and `/arcane-mcp/` in code", nil},
	}
	for _, tt := range tests {
		var got []string
		for _, m := range internalLink.FindAllStringSubmatch(tt.text, -1) {
			got = append(got, m[1])
		}
		if strings.Join(got, " ") != strings.Join(tt.want, " ") {
			t.Errorf("%q: got %q, want %q", tt.text, got, tt.want)
		}
	}
}
