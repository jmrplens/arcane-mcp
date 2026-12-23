// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package sitelinks

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode"
)

// siteURL is the documentation site's address, as the server's texts write it.
const siteURL = "https://docs.jmrp.io/arcane-mcp/"

// servedDocLink matches a link to a site page in Go source: a path that ends
// in "/" (or none, the home page), and an optional #fragment. Links to
// files the site serves beside its pages (llms.txt, images) do not end in
// "/" and are not matched.
var servedDocLink = regexp.MustCompile(regexp.QuoteMeta(siteURL) + `((?:[a-z0-9_-]+/)*)(?:#([^"\s` + "`" + `)]+))?(?:["\s` + "`" + `)]|$)`)

// docLink is one link to a site page found in the server's source.
type docLink struct {
	file     string // relative to the repository root, with forward slashes
	page     string // the path under the site's base, "" for the home page
	fragment string
}

// servedDocLinks returns the links to site pages written in the non-test Go
// source of the server (internal/ and cmd/).
func servedDocLinks(t *testing.T) []docLink {
	t.Helper()
	var links []docLink
	for _, dir := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel("../..", path)
			if err != nil {
				return err
			}
			for _, m := range servedDocLink.FindAllStringSubmatch(string(data), -1) {
				links = append(links, docLink{file: filepath.ToSlash(rel), page: m[1], fragment: m[2]})
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return links
}

// pageFile returns the content file of the page at path ("" for the home
// page), or "" when there is none.
func pageFile(path string) string {
	base := strings.TrimSuffix(path, "/")
	candidates := []string{base + ".md", base + ".mdx", base + "/index.md", base + "/index.mdx"}
	if base == "" {
		candidates = []string{"index.md", "index.mdx"}
	}
	for _, c := range candidates {
		if _, err := os.Stat(filepath.Join(docsDir, filepath.FromSlash(c))); err == nil {
			return c
		}
	}
	return ""
}

// headingAnchor is the anchor the site gives a heading (github-slugger, as
// Starlight uses it): lower case, every space a hyphen, and every character
// that is not a letter, a mark, a digit, a connector, a hyphen or a space
// left out.
func headingAnchor(heading string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(heading) {
		switch {
		case r == ' ':
			b.WriteRune('-')
		case r == '-' || unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r) || unicode.Is(unicode.Pc, r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// atxHeading matches a Markdown heading line and captures its text.
var atxHeading = regexp.MustCompile(`(?m)^#{1,6}\s+(.+?)\s*#*\s*$`)

// pageAnchors returns the anchors of the headings of a content file.
func pageAnchors(t *testing.T, file string) map[string]bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(docsDir, filepath.FromSlash(file)))
	if err != nil {
		t.Fatal(err)
	}
	anchors := map[string]bool{}
	inFence := false
	for line := range strings.SplitSeq(string(data), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inFence = !inFence
			continue
		}
		if m := atxHeading.FindStringSubmatch(line); m != nil && !inFence {
			anchors[headingAnchor(m[1])] = true
		}
	}
	return anchors
}

// TestServedDocLinks_Exist: every link to a site page that the server writes
// into its texts (hints, errors, the first-run message) names a page that
// exists, and its #fragment, if any, a heading on that page.
func TestServedDocLinks_Exist(t *testing.T) {
	links := servedDocLinks(t)
	var withFragment int
	for _, l := range links {
		file := pageFile(l.page)
		if file == "" {
			t.Errorf("%s links to %s%s, which is no page of the site", l.file, siteURL, l.page)
			continue
		}
		if l.fragment == "" {
			continue
		}
		withFragment++
		if !pageAnchors(t, file)[l.fragment] {
			t.Errorf("%s links to %s%s#%s, but %s has no heading with that anchor", l.file, siteURL, l.page, l.fragment, file)
		}
	}
	// The hints of internal/toolutil/notreached.go link to two sections: the
	// scan must find them, or the pattern has stopped matching the source.
	if withFragment < 2 {
		t.Errorf("found %d links with a section among %d links to the site; the scan no longer recognizes the source's links", withFragment, len(links))
	}
}

func TestServedDocLink_Pattern(t *testing.T) {
	tests := []struct {
		text string
		want []string // page and fragment of each match
	}{
		{`const x = "https://docs.jmrp.io/arcane-mcp/operations/troubleshooting/#certificate-errors"`, []string{"operations/troubleshooting/", "certificate-errors"}},
		{`"See https://docs.jmrp.io/arcane-mcp/getting-started/ first"`, []string{"getting-started/", ""}},
		{`WebsiteURL = "https://docs.jmrp.io/arcane-mcp/"`, []string{"", ""}},
		{"`https://docs.jmrp.io/arcane-mcp/reference/tools/project/`", []string{"reference/tools/project/", ""}},
		{`"https://docs.jmrp.io/arcane-mcp/llms-full.txt" and "https://docs.jmrp.io/arcane-mcp/logo-512.png"`, nil},
	}
	for _, tt := range tests {
		var got []string
		for _, m := range servedDocLink.FindAllStringSubmatch(tt.text, -1) {
			got = append(got, m[1], m[2])
		}
		if strings.Join(got, "|") != strings.Join(tt.want, "|") {
			t.Errorf("%q: got %q, want %q", tt.text, got, tt.want)
		}
	}
}

func TestHeadingAnchor(t *testing.T) {
	tests := map[string]string{
		"Arcane cannot be reached":                         "arcane-cannot-be-reached",
		"Certificate errors":                               "certificate-errors",
		"A field is `null`, with an Output schema note":    "a-field-is-null-with-an-output-schema-note",
		"¿Por qué hay acciones sin probar?":                "por-qué-hay-acciones-sin-probar",
		"Credentials and Arcane's own permissions":         "credentials-and-arcanes-own-permissions",
		"ARCANE_MCP_MAX_DOWNLOAD_BYTES and read-only mode": "arcane_mcp_max_download_bytes-and-read-only-mode",
	}
	for heading, want := range tests {
		if got := headingAnchor(heading); got != want {
			t.Errorf("headingAnchor(%q) = %q, want %q", heading, got, want)
		}
	}
}
