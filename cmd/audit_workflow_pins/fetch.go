// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// fetchKind is what a curl or wget command does with what it fetches. A
// request to the job's own services, or a response read by a text filter or
// captured for later (an API call), is no download and has no fetchUse.
type fetchKind int

const (
	// fetchFile saves the bytes to a file, which can be checked before use.
	fetchFile fetchKind = iota
	// fetchPipe hands the bytes straight to a command that uses them (tar,
	// tee, an interpreter), so nothing can check them first.
	fetchPipe
)

// fetchUse is one curl or wget of a command line.
type fetchUse struct {
	kind fetchKind
	file string // fetchFile: the file written, as written in the script
	into string // fetchPipe: the command the bytes are piped into
}

// readers are the commands a response may be piped into without being a
// download: they read text and run nothing.
var readers = map[string]bool{
	"jq": true, "yq": true, "grep": true, "egrep": true, "fgrep": true, "rg": true,
	"head": true, "tail": true, "cut": true, "wc": true, "sort": true, "uniq": true,
	"tr": true, "awk": true, "sed": true,
}

// commandSegments splits a command line at its shell separators, keeping
// for each segment whether a single pipe (not ||) feeds the next one.
func commandSegments(line string) (segs []string, piped []bool) {
	start := 0
	for i := 0; i < len(line); i++ {
		switch {
		case line[i] == ';':
			segs, piped = append(segs, line[start:i]), append(piped, false)
			start = i + 1
		case strings.HasPrefix(line[i:], "&&") || strings.HasPrefix(line[i:], "||"):
			segs, piped = append(segs, line[start:i]), append(piped, false)
			start = i + 2
			i++
		case line[i] == '|':
			segs, piped = append(segs, line[start:i]), append(piped, true)
			start = i + 1
		}
	}
	return append(segs, line[start:]), append(piped, false)
}

// fetchTool matches curl or wget in command position of a segment.
var fetchTool = regexp.MustCompile(`(?:^|[\s(])(?:sudo\s+(?:-\S+\s+)*)?(curl|wget)\s(.*)$`)

// fetches returns every curl or wget of a command line and what it does.
func fetches(line string) []fetchUse {
	segs, piped := commandSegments(line)
	var out []fetchUse
	for i, seg := range segs {
		m := fetchTool.FindStringSubmatch(seg)
		if m == nil || localURL.MatchString(seg) {
			continue
		}
		file, toStdout := fetchOutput(m[1], words(m[2]), seg)
		switch {
		case !toStdout:
			out = append(out, fetchUse{kind: fetchFile, file: file})
		case piped[i] && i+1 < len(segs):
			if into := commandName(segs[i+1]); !readers[into] {
				out = append(out, fetchUse{kind: fetchPipe, into: into})
			}
		}
	}
	return out
}

// fetchOutput reads where a curl or wget command writes: the file, or
// standard output.
func fetchOutput(tool string, ws []string, seg string) (file string, toStdout bool) {
	if f, ok := redirectTarget(seg); ok {
		return f, false
	}
	remote := false
	for i, w := range ws {
		next := ""
		if i+1 < len(ws) {
			next = ws[i+1]
		}
		if v, ok := outputOption(tool, w, next); ok {
			return stdoutOrFile(v)
		}
		remote = remote || remoteName(tool, w)
	}
	if tool == "wget" || remote {
		return urlBase(ws), false
	}
	return "", true
}

// redirectTarget is the file a `> file` (or `>> file`) redirect names, past
// the redirects of another stream (2>/dev/null, 2>&1) that come before it.
func redirectTarget(seg string) (string, bool) {
	for i := range len(seg) {
		if seg[i] != '>' || (i > 0 && seg[i-1] != ' ') {
			continue
		}
		if rest := words(strings.TrimLeft(seg[i:], "> ")); len(rest) > 0 {
			return rest[0], true
		}
	}
	return "", false
}

// outputOption reads an option that names where the tool writes: curl's
// -o/--output, wget's -O/--output-document.
func outputOption(tool, w, next string) (string, bool) {
	long, short := "--output", byte('o')
	if tool == "wget" {
		long, short = "--output-document", 'O'
	}
	switch {
	case strings.HasPrefix(w, long+"="):
		return strings.TrimPrefix(w, long+"="), true
	case w == long:
		return next, true
	}
	return clusterValue(w, short, next)
}

// remoteName reports curl's -O/--remote-name, which saves under the URL's
// last path element.
func remoteName(tool, w string) bool {
	if tool != "curl" {
		return false
	}
	_, cluster := clusterValue(w, 'O', "")
	return cluster || w == "--remote-name" || w == "--remote-name-all"
}

// clusterValue reads a short option opt in a cluster (-o, -fsSLo, -qO-,
// -ofile): its value is what follows it in the word, or else the next word.
func clusterValue(w string, opt byte, next string) (string, bool) {
	if len(w) < 2 || w[0] != '-' || w[1] == '-' {
		return "", false
	}
	i := strings.IndexByte(w[1:], opt)
	if i < 0 {
		return "", false
	}
	if rest := w[i+2:]; rest != "" {
		return rest, true
	}
	return next, true
}

// stdoutOrFile reads an output option's value.
func stdoutOrFile(v string) (file string, toStdout bool) {
	if v == "-" || v == "/dev/stdout" || v == "" {
		return "", true
	}
	return v, false
}

// urlBase is the file name curl -O or a plain wget saves to: the last path
// element of the command's URL.
func urlBase(ws []string) string {
	for _, w := range slices.Backward(ws) {
		if strings.Contains(w, "://") || strings.Contains(w, "/") {
			u, _, _ := strings.Cut(w, "?")
			return path.Base(u)
		}
	}
	return ""
}

// commandName is the command a segment runs: its first word, past sudo,
// env and their options, without a directory.
func commandName(seg string) string {
	ws := strings.Fields(seg)
	for len(ws) > 0 {
		w := ws[0]
		switch {
		case w == "sudo" || w == "env" || w == "command" || w == "exec" || path.Base(w) == "env":
			ws = ws[1:]
		case strings.HasPrefix(w, "-") || strings.Contains(w, "="):
			ws = ws[1:]
		default:
			return path.Base(strings.Trim(w, `"'`))
		}
	}
	return ""
}

// shellVar is ${NAME}, which names the same file as $NAME.
var shellVar = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// normalize strips quotes and writes ${NAME} as $NAME.
func normalize(s string) string {
	return shellVar.ReplaceAllString(strings.NewReplacer(`"`, "", `'`, "").Replace(s), "$$$1")
}

// names reports whether one of lines names file (or its last path element)
// as a whole word.
func names(lines []string, file string) bool {
	file = normalize(file)
	for _, f := range []string{file, path.Base(file)} {
		if f == "" || f == "." || f == "/" {
			continue
		}
		word := regexp.MustCompile(`(?:^|[^A-Za-z0-9_.-])` + regexp.QuoteMeta(f) + `(?:$|[^A-Za-z0-9_.-])`)
		for _, l := range lines {
			if word.MatchString(normalize(l)) {
				return true
			}
		}
	}
	return false
}
