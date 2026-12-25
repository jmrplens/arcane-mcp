// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

const (
	oneChannel     = "one channel of the Install section, which names every one with its command"
	forContributor = "for the people who work on arcane-mcp"
)

// notIndexed are the site's pages llms.txt leaves out, with the reason: the
// index is what an assistant is sent to, so it is short on purpose.
var notIndexed = map[string]string{
	"":                          "the home page, the address of the site itself",
	"changelog/":                "what a release changed, not how the server works",
	"install/overview/":         "the Install section is its content",
	"install/binary/":           oneChannel,
	"install/homebrew/":         oneChannel,
	"install/winget/":           oneChannel,
	"install/docker/":           oneChannel,
	"install/npm/":              oneChannel,
	"install/pypi/":             oneChannel,
	"install/nuget/":            oneChannel,
	"install/mcpb/":             oneChannel,
	"install/agent-plugin/":     oneChannel,
	"install/go-install/":       oneChannel,
	"reference/completions/":    "suggestions a client shows a person who types",
	"reference/icons/":          "what a client draws",
	"testing/":                  forContributor,
	"testing/e2e-coverage/":     forContributor,
	"testing/model-evaluation/": forContributor,
	"development/directories/":  forContributor,
}

// Every English page of the site is in llms.txt or is left out with a reason,
// so a new page is not forgotten; the tool reference has its own section.
func TestDocPages_EveryPageIndexedOrExcused(t *testing.T) {
	indexed := map[string]bool{}
	for _, p := range docPages {
		indexed[p.path] = true
	}
	docs := filepath.Join(root, "site", "src", "content", "docs")
	seen := map[string]bool{}
	err := filepath.WalkDir(docs, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(docs, path)
		if err != nil {
			return err
		}
		page := filepath.ToSlash(rel)
		if d.IsDir() {
			if page == "es" || page == "reference/tools" {
				return filepath.SkipDir
			}
			return nil
		}
		page = strings.TrimSuffix(strings.TrimSuffix(page, ".mdx"), ".md") + "/"
		if page == "index/" {
			page = ""
		}
		seen[page] = true
		if _, excused := notIndexed[page]; indexed[page] == excused {
			t.Errorf("page %q: in llms.txt %v, left out with a reason %v; want one of the two", page, indexed[page], excused)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for page := range notIndexed {
		if !seen[page] {
			t.Errorf("notIndexed names %q, which is no page of the site", page)
		}
	}
}
