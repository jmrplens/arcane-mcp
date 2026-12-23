// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The release notes' footer links the site's changelog, at the address the
// site serves it from (astro.config.mjs's site and base, and the changelog
// page under the docs collection), so each GitHub release points at the
// summary written for the people who run the server. The compare link to
// the previous tag stays, and is only written when there is one.
func TestGoreleaser_Footer_LinksTheChangelog(t *testing.T) {
	var cfg struct {
		Release struct {
			Footer string `yaml:"footer"`
		} `yaml:"release"`
	}
	load(t, ".goreleaser.yml", &cfg)
	astro, err := os.ReadFile(filepath.Join(root, "site", "astro.config.mjs"))
	if err != nil {
		t.Fatal(err)
	}
	constant := func(name string) string {
		m := regexp.MustCompile(`const ` + name + ` = "([^"]+)";`).FindSubmatch(astro)
		if m == nil {
			t.Fatalf("astro.config.mjs declares no %s", name)
		}
		return string(m[1])
	}
	changelog := constant("siteUrl") + constant("basePath") + "/changelog/"
	for _, page := range []string{"changelog.md", filepath.Join("es", "changelog.md")} {
		if _, statErr := os.Stat(filepath.Join(root, "site", "src", "content", "docs", page)); statErr != nil {
			t.Fatalf("the site has no %s: %v", page, statErr)
		}
	}
	footer := cfg.Release.Footer
	tests := []struct {
		name, want string
	}{
		{"the changelog page", changelog},
		{"the compare view, only with a previous tag", "{{ if .PreviousTag }}"},
		{"the compare link", "/compare/{{ .PreviousTag }}...{{ .Tag }}"},
	}
	for _, tt := range tests {
		if !strings.Contains(footer, tt.want) {
			t.Errorf("footer lacks %s (%q):\n%s", tt.name, tt.want, footer)
		}
	}
	if i, j := strings.Index(footer, changelog), strings.Index(footer, "{{ end }}"); i < j {
		t.Errorf("the changelog link is inside the PreviousTag condition, so the first release would not have it")
	}
}
