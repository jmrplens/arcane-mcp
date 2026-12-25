// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package sitelinks

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// landingLink matches a link to a page of the site in the landing pages'
// text (site/src/data/home/*.ts), an href field or attribute alike.
var landingLink = regexp.MustCompile(`"` + regexp.QuoteMeta(basePath) + `([^"#]*)(?:#([^"]+))?"`)

// TestLanding_RestartExample: container.lifecycle asks before it restarts a
// container that a Podman unit plays from a manifest (safety.md), so the
// example that says a restart does not ask names that exception.
func TestLanding_RestartExample(t *testing.T) {
	for _, tt := range []struct{ file, rule, exception string }{
		{"en.ts", "it does not ask", "asks first"},
		{"es.ts", "no pregunta", "pregunta antes"},
	} {
		data, err := os.ReadFile(filepath.Join("..", "..", "site", "src", "data", "home", tt.file))
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for line := range strings.SplitSeq(string(data), "\n") {
			if !strings.Contains(line, "<code>container.lifecycle</code>") || !strings.Contains(line, tt.rule) {
				continue
			}
			found = true
			if !strings.Contains(line, "Podman") || !strings.Contains(line, tt.exception) {
				t.Errorf("%s: the restart example does not name the containers it asks about: %s", tt.file, strings.TrimSpace(line))
			}
		}
		if !found {
			t.Errorf("%s: no restart example found; the test no longer recognizes it", tt.file)
		}
	}
}

// TestLanding_Links: every link of a landing page stays in its locale, names
// a page that exists and, with a #fragment, a heading on it. The site's own
// link checker reads the Markdown pages only, and this text is not in them.
func TestLanding_Links(t *testing.T) {
	for _, tt := range []struct{ file, prefix string }{{"en.ts", ""}, {"es.ts", "es/"}} {
		data, err := os.ReadFile(filepath.Join("..", "..", "site", "src", "data", "home", tt.file))
		if err != nil {
			t.Fatal(err)
		}
		links := landingLink.FindAllStringSubmatch(string(data), -1)
		if len(links) < 20 {
			t.Errorf("%s: found %d links; the scan no longer recognizes them", tt.file, len(links))
		}
		for _, m := range links {
			page, fragment := m[1], m[2]
			if strings.HasPrefix(page, "es/") != (tt.prefix == "es/") {
				t.Errorf("%s links to %s, a page of the other language", tt.file, m[0])
				continue
			}
			file := pageFile(page)
			if file == "" || !strings.HasSuffix(page, "/") {
				t.Errorf("%s links to %s, which is no page of the site", tt.file, m[0])
				continue
			}
			if fragment != "" && !pageAnchors(t, file)[fragment] {
				t.Errorf("%s links to %s, but %s has no heading with that anchor", tt.file, m[0], file)
			}
		}
	}
}
