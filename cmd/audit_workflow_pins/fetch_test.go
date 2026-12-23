// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"slices"
	"testing"
)

// TestCommandSegments: a line is cut at each separator, without it, and only
// a single pipe feeds the next segment.
func TestCommandSegments(t *testing.T) {
	segs, piped := commandSegments("a; b && c || d | e")
	if want := []string{"a", " b ", " c ", " d ", " e"}; !slices.Equal(segs, want) {
		t.Errorf("segments %q, want %q", segs, want)
	}
	if want := []bool{false, false, false, true, false}; !slices.Equal(piped, want) {
		t.Errorf("piped %v, want %v", piped, want)
	}
}

// TestFetches: what each curl and wget of a line does with the bytes, by
// where it writes and what it is piped into.
func TestFetches(t *testing.T) {
	const url = "https://example.com/dl/tool"
	file := func(name string) []fetchUse { return []fetchUse{{kind: fetchFile, file: name}} }
	pipe := func(into string) []fetchUse { return []fetchUse{{kind: fetchPipe, into: into}} }
	for _, c := range []struct {
		name, line string
		want       []fetchUse
	}{
		{"printed", "curl -fsSL " + url, nil},
		{"printed, then another command", "curl -fsSL " + url + "; tar xz", nil},
		{"printed, or else another command", "curl -fsSL " + url + " || exit 1", nil},
		{"piped into a reader", "curl -fsSL " + url + " | jq .", nil},
		{"piped into tar", "curl -fsSL " + url + " | tar xz", pipe("tar")},
		{"piped by a path", "curl -fsSL " + url + " | /usr/bin/tar xz", pipe("tar")},
		{"piped behind sudo and its option", "curl -fsSL " + url + " | sudo -E tar xz", pipe("tar")},
		{"piped behind env and a variable", "curl -fsSL " + url + " | env A=1 tar xz", pipe("tar")},
		{"piped behind env by its path", "curl -fsSL " + url + " | /usr/bin/env bash", pipe("bash")},
		{"piped behind command", "curl -fsSL " + url + " | command tar xz", pipe("tar")},
		{"piped behind exec", "curl -fsSL " + url + " | exec tar xz", pipe("tar")},
		{"piped into the next line", "curl -fsSL " + url + " |", pipe("")},
		{"redirected", "curl -fsSL " + url + " > tool", file("tool")},
		{"appended", "curl -fsSL " + url + " >> tool", file("tool")},
		{"redirected before the command", "> tool curl -fsSL " + url, file("tool")},
		{"only its errors redirected", "curl -fsSL " + url + " 2> err.log", nil},
		{"its errors redirected, then the bytes", "curl -fsSL " + url + " 2>/dev/null > tool", file("tool")},
		{"its errors printed, then the bytes redirected", "curl -fsSL " + url + " 2>&1 > tool", file("tool")},
		{"its errors appended", "curl -fsSL " + url + " 2>>err.log", nil},
		{"errors after a tab", "curl -fsSL " + url + "\t2>tool", nil},
		{"printed as an error", "curl -fsSL " + url + " >&2", nil},
		{"closed", "curl -fsSL " + url + " >&-", nil},
		{"another descriptor before the command", "2>err.log curl -fsSL " + url, nil},
		{"another descriptor in a subshell", "(2>err.log curl -fsSL " + url, nil},
		{"input opened for writing too", "curl -fsSL " + url + " <>state", nil},
		{"a redirect between two quoted texts", "curl -fsSL -H 'X-A: 1' " + url + " > tool -H 'X-B: 2'", file("tool")},
		{"an escaped >", `curl -fsSL -H X:\>b ` + url, nil},
		{"a > in a comment", "curl -fsSL " + url + " # prints -> nothing", nil},
		{"a # inside a word", "curl -fsSL " + url + "#top > tool", file("tool")},
		{"redirected inside a quoted substitution", `x="$(sudo curl -fsSL ` + url + ` > tool)"`, file("tool")},
		{"wget redirected inside quotes", `bash -c 'sudo wget -qO- ` + url + ` > tool'`, file("tool")},
		{"a quote cut by a separator", `bash -c "cd /tmp && curl -fsSL ` + url + `" > tool`, file("tool")},
		{"under the remote name, its log thrown away", "curl -fsSLO " + url + " &>/dev/null", file("tool")},
		// The floor for any other way of reading these commands: a rewrite
		// that knew quotes and /dev/null lost every one of them.
		{"curl in the quoted URL", `curl -fsSL "https://curl.se/ca/cacert.pem" > "$RUNNER_TEMP/cacert.pem"`, file("$RUNNER_TEMP/cacert.pem")},
		{"a quoted substitution redirected", `echo "$(curl -fsSL https://e.com/x)" > "$DIR/tool.sh"`, file("$DIR/tool.sh")},
		{"curl in a quoted header", `curl -H "User-Agent: curl/8" https://e.com/x > "$f"`, file("$f")},
		{"escaped quotes", `curl -d "{\"tag\":\"v1\"}" https://e.com/x > "$f"`, file("$f")},
		{"single quotes cut by a separator", `bash -c 'cd /tmp && curl -fsSL https://e.com/x' > '/opt/tool'`, file("/opt/tool")},
		{"a quoted #", `curl -A "my curl #1" https://e.com/x > tool`, file("tool")},
		{"thrown away, then named by an option", "curl -o /dev/null https://e.com/a -o tool https://e.com/b", file("/dev/null")},
		{"thrown away, then under the remote name", "curl -o /dev/null https://e.com/a -O https://e.com/b", file("/dev/null")},
		{"thrown away, then redirected", "curl https://e.com/a > /dev/null > tool", file("/dev/null")},
		{"one named by an option, one redirected", "curl -o a https://e.com/a https://e.com/b > b", file("b")},
		{"one in the background, one redirected", "curl -o a https://e.com/a & curl https://e.com/b > b", file("b")},
		{"wget printed, then redirected", "wget -qO- https://example.com/dl/x > tool", file("tool")},
		{"wget under the URL's name", "wget " + url, file("tool")},
		{"curl under the remote name", "curl -fsSL --remote-name " + url, file("tool")},
		{"curl under every remote name", "curl -fsSL --remote-name-all " + url, file("tool")},
		{"curl under no name a URL gives", "curl -fsSLO tool", file("")},
		{"written to standard output by its path", "curl -fsSL -o /dev/stdout " + url + " | tar xz", pipe("tar")},
		{"redirected to nothing", "curl -fsSL " + url + " >", nil},
		{"a URL without a scheme", "curl -fsSLO example.com/dl/tool", file("tool")},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := fetches(c.line); !slices.Equal(got, c.want) {
				t.Errorf("fetches(%q) = %+v, want %+v", c.line, got, c.want)
			}
		})
	}
}

// TestNames: a check names a file by its path or its last element, as a whole
// word; a file with no name of its own is named by no check.
func TestNames(t *testing.T) {
	checks := []string{`echo "$SHA  ${DIR}/tool.tgz" | sha256sum -c -`, "cd . && sha256sum -c sums.txt"}
	for file, want := range map[string]bool{
		"$DIR/tool.tgz": true, "/tmp/tool.tgz": true, "sums.txt": true,
		"tool": false, `""`: false, ".": false, "/": false,
	} {
		if got := names(checks, file); got != want {
			t.Errorf("names(%q) = %v, want %v", file, got, want)
		}
	}
}
