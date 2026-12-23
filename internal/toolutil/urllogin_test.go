// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import "testing"

// StripURLLogins removes the login of every URL, up to the last "@" when it
// has a password; hideURLLogins hides the rest of the URL instead when that
// "@" may stand in the path, since what follows it would then be shown as a
// host the URL does not name.
func TestURLLogins(t *testing.T) {
	for _, tt := range []struct{ in, stripped, hidden string }{
		{"https://bob:pw@git.example.com/x.git", "https://git.example.com/x.git", "https://git.example.com/x.git"},
		{"https://tok@git.example.com/x.git", "https://git.example.com/x.git", "https://git.example.com/x.git"},
		{"https://u:p@ss@host/x", "https://host/x", "https://host/x"},
		{"see //u:p@host/x and (//t@h)", "see //host/x and (//h)", "see //host/x and (//h)"},
		{"postgres://app:s3cr/t@db:5432/app", "postgres://db:5432/app", "postgres://(hidden)"},
		{"https://evil.example:443/x@good.example/y", "https://good.example/y", "https://(hidden)"},
		{"https://u:p@evil.example/x@good.example", "https://good.example", "https://(hidden)"},
		{"https://u:p@evil.example?x@good.example", "https://good.example", "https://(hidden)"},
		{"https://u:p@evil.example#x@good.example and on", "https://good.example and on", "https://(hidden) and on"},
		{"https://tok@evil.example/x@good.example", "https://evil.example/x@good.example", "https://evil.example/x@good.example"},
		{"https://u:p@a/x https://v@b/y", "https://a/x https://b/y", "https://a/x https://b/y"},
		{"https://host:8080/x", "https://host:8080/x", "https://host:8080/x"},
		{"git@github.com:org/repo.git", "git@github.com:org/repo.git", "git@github.com:org/repo.git"},
		{"https://registry.npmjs.org/@scope/pkg", "https://registry.npmjs.org/@scope/pkg", "https://registry.npmjs.org/@scope/pkg"},
		{"nginx@sha256:abc", "nginx@sha256:abc", "nginx@sha256:abc"},
	} {
		if got := StripURLLogins(tt.in); got != tt.stripped {
			t.Errorf("StripURLLogins(%q) = %q, want %q", tt.in, got, tt.stripped)
		}
		if got := hideURLLogins(tt.in); got != tt.hidden {
			t.Errorf("hideURLLogins(%q) = %q, want %q", tt.in, got, tt.hidden)
		}
	}
}
