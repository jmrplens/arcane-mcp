// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package sitelinks

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// codeBlock is one fenced block of a page.
type codeBlock struct {
	info string // what follows the opening fence: the language and a title
	body []string
}

var fenceLine = regexp.MustCompile("^\\s*(`{3,}|~{3,})(.*)$")

// codeBlocks returns the fenced blocks of a page's text. A fence is of
// backticks or of tildes, and only one of the same character, at least as
// long and with nothing after it, closes a block.
func codeBlocks(text string) []codeBlock {
	var blocks []codeBlock
	fence := ""
	for line := range strings.SplitSeq(text, "\n") {
		marks, info := "", ""
		if m := fenceLine.FindStringSubmatch(line); m != nil {
			marks, info = m[1], strings.TrimSpace(m[2])
		}
		switch {
		case fence == "" && marks != "":
			fence = marks
			blocks = append(blocks, codeBlock{info: info})
		case fence != "" && strings.HasPrefix(marks, fence) && info == "":
			fence = ""
		case fence != "":
			last := &blocks[len(blocks)-1]
			last.body = append(last.body, line)
		}
	}
	return blocks
}

var (
	// placeholder is a name between angle brackets with no space inside either
	// of them, and the letter or digit that follows, if any: with one, or with
	// a space inside, the brackets are a shell's redirections (cat <a >b), and
	// their files are content. "cat <a> b" cannot be told from a placeholder.
	placeholder = regexp.MustCompile(`<[^<>\s](?:[^<>]*[^<>\s])?>[A-Za-z0-9]?`)
	// inputLabel is the text VS Code shows when it asks for a value.
	inputLabel = regexp.MustCompile(`"description": "[^"]*"`)
)

// hashComments are the languages in which # opens a comment, each with the
// character that escapes the next one. In JSON, HTTP or Markdown a # is content.
var hashComments = map[string]byte{
	"bash": '\\', "sh": '\\', "powershell": '`',
	"ini": '\\', "nginx": '\\', "toml": '\\', "yaml": '\\',
}

// withoutComments removes the comments of a block: from a # that begins a line
// or follows a space, outside quotes, to the end of its line. A quoted value
// can go on in the next line. Where it cannot tell (a here-document with an
// apostrophe) it takes the # for content, so that a difference is reported.
func withoutComments(b codeBlock) []string {
	lang, _, _ := strings.Cut(b.info, " ")
	escape, ok := hashComments[lang]
	if !ok {
		return b.body
	}
	shell := lang == "bash" || lang == "sh" || lang == "powershell"
	var quote byte // the quote that is open, or 0
	out := make([]string, 0, len(b.body))
	for _, line := range b.body {
		before := byte(' ')
		for i := 0; i < len(line); i++ {
			c := line[i]
			switch {
			case c == escape && quote != '\'':
				i++ // the next character opens and closes nothing
			case quote != 0:
				if c == quote {
					quote = 0
				}
			// In a configuration file the apostrophe of "don't" is a letter.
			case (c == '"' || c == '\'') && (shell || !isWord(before)):
				quote = c
			case c == '#' && (before == ' ' || before == '\t'):
				line = line[:i]
			}
			before = c
		}
		out = append(out, line)
	}
	return out
}

func isWord(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80
}

// withoutProse is what a reader copies from a block: no comment, no name
// inside a placeholder, no label, all of which a Spanish page translates.
func withoutProse(b codeBlock) []string {
	var out []string
	for _, line := range withoutComments(b) {
		line = placeholder.ReplaceAllStringFunc(line, func(match string) string {
			if strings.HasSuffix(match, ">") {
				return "<>"
			}
			return match
		})
		line = inputLabel.ReplaceAllString(line, `"description": ""`)
		line = strings.NewReplacer("/ruta/a/", "/path/to/", "/home/tu-usuario/", "/home/you/").Replace(line)
		if line = strings.TrimRight(line, " \t"); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// codeProblem says how the blocks of a page and of its twin differ, or "".
// A text block is a diagram or a message to a model: its words are
// translated, so only its number of lines is held.
func codeProblem(english, spanish []codeBlock) string {
	if len(english) != len(spanish) {
		return "a different number of code blocks"
	}
	for i, en := range english {
		es := spanish[i]
		if en.info != es.info {
			return "code block opened by ```" + en.info + " in English and ```" + es.info + " in Spanish"
		}
		if en.info == "text" {
			if len(en.body) != len(es.body) {
				return "a text block with a different number of lines: " + en.body[0]
			}
			continue
		}
		a, b := withoutProse(en), withoutProse(es)
		if slices.Equal(a, b) {
			continue
		}
		for j := range min(len(a), len(b)) {
			if a[j] != b[j] {
				return "code that differs: " + a[j] + " | " + b[j]
			}
		}
		return "code with a different number of lines, in a block of " + en.info
	}
	return ""
}

// TestSite_CodeIsTheSameInBothLanguages: a command or a configuration that is
// corrected in one language and not in the other fails here. The generated
// tool reference is left out: its generator writes both.
func TestSite_CodeIsTheSameInBothLanguages(t *testing.T) {
	var blocks int
	err := filepath.WalkDir(docsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(docsDir, path)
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
		english, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		spanish, err := os.ReadFile(filepath.Join(docsDir, "es", rel))
		if err != nil {
			return err
		}
		en := codeBlocks(string(english))
		blocks += len(en)
		if problem := codeProblem(en, codeBlocks(string(spanish))); problem != "" {
			t.Errorf("%s and its Spanish twin have %s", page, problem)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if blocks < 100 {
		t.Errorf("found %d code blocks; the scan no longer recognizes them", blocks)
	}
}

func TestCodeProblem(t *testing.T) {
	tests := []struct{ name, en, es, want string }{
		{"translated prose", "```bash\nrun <key> /path/to/x # start\n# all\n```", "```bash\nrun <clave> /ruta/a/x   # arranca\n```", ""},
		{"translated label", "```json\n\"description\": \"Key\", \"a\": 1\n```", "```json\n\"description\": \"Clave\", \"a\": 1\n```", ""},
		{"translated diagram", "```text\na\n```", "```text\nb\n```", ""},
		{"a longer diagram", "```text\na\n```", "```text\nb\nc\n```", "a text block with a different number of lines: a"},
		{"a missing block", "```sh\na\n```", "a", "a different number of code blocks"},
		{"another language", "```sh\na\n```", "```bash\na\n```", "code block opened by ```sh in English and ```bash in Spanish"},
		{"another title", "```json title=\"a\"\n```", "```json title=\"b\"\n```", "code block opened by ```json title=\"a\" in English and ```json title=\"b\" in Spanish"},
		{"another value", "```sh\nx\na --port 1\n```", "```sh\nx\na --port 2\n```", "code that differs: a --port 1 | a --port 2"},
		{"a missing line", "```sh\na\nb\n```", "```sh\na\n```", "code with a different number of lines, in a block of sh"},
		{"a # that is no comment", "```sh\ncurl x/#a\n```", "```sh\ncurl x/#b\n```", "code that differs: curl x/#a | curl x/#b"},
		{"a # in single quotes", "```bash\necho 'value #1'\n```", "```bash\necho 'value #2'\n```", "code that differs: echo 'value #1' | echo 'value #2'"},
		{"a # in double quotes", "```bash\necho \"a \\\" #1\" # one\n```", "```bash\necho \"a \\\" #2\" # uno\n```", "code that differs: echo \"a \\\" #1\" | echo \"a \\\" #2\""},
		{"a # in a value of two lines", "```sh\necho 'a\n #1'\n```", "```sh\necho 'a\n #2'\n```", "code that differs:  #1' |  #2'"},
		{"a # in YAML quotes", "```yaml\na: \"x #1\"\n```", "```yaml\na: \"x #2\"\n```", "code that differs: a: \"x #1\" | a: \"x #2\""},
		{"a # in JSON", "```json\n{\"a\": 1} #1\n```", "```json\n{\"a\": 1} #2\n```", "code that differs: {\"a\": 1} #1 | {\"a\": 1} #2"},
		{"a comment after quotes", "```bash title=\"x\"\na '#1' \"it's\" \\' `b`\t# it's one\nc # d\n```", "```bash title=\"x\"\na '#1' \"it's\" \\' `b` # uno\nc\n```", ""},
		{"an apostrophe in YAML", "```yaml\na: don't # one\nb: 'c' # two\n```", "```yaml\na: don't # uno\nb: 'c' # dos\n```", ""},
		{"a PowerShell path", "```powershell\na \"C:\\b\\\" # one\n```", "```powershell\na \"C:\\b\\\" # uno\n```", ""},
		{"a fence inside a longer one", "````md\n```\na\n```\n````", "````md\n```\nb\n```\n````", "code that differs: a | b"},
		{"a tilde fence", "~~~sh\nrun --port 1\n~~~", "~~~sh\nrun --port 2\n~~~", "code that differs: run --port 1 | run --port 2"},
		{"a fence of the other character inside", "~~~md\n```\na\n~~~", "~~~md\n```\nb\n~~~", "code that differs: a | b"},
		{"tildes inside backticks", "```md\n~~~\na\n```", "```md\n~~~\nb\n```", "code that differs: a | b"},
		{"a shorter tilde fence inside", "~~~~md\n~~~\na\n~~~~", "~~~~md\n~~~\nb\n~~~~", "code that differs: a | b"},
		{"text after a longer closing fence", "~~~md\na\n~~~~\nx", "~~~md\na\n~~~~\ny", ""},
		{"redirections with spaces", "```sh\ncat < a > o\n```", "```sh\ncat < b > o\n```", "code that differs: cat < a > o | cat < b > o"},
		{"a space after < only", "```sh\ncat < a> o\n```", "```sh\ncat < b> o\n```", "code that differs: cat < a> o | cat < b> o"},
		{"a space before > only", "```sh\ncat <a > o\n```", "```sh\ncat <b > o\n```", "code that differs: cat <a > o | cat <b > o"},
		{"redirections without spaces", "```sh\ncat <a>o\n```", "```sh\ncat <b>o\n```", "code that differs: cat <a>o | cat <b>o"},
		{"placeholders of one letter and of two words, joined", "```sh\nx <n>/<your key>_<os>.gz\n```", "```sh\nx <m>/<tu clave>_<so>.gz\n```", ""},
	}
	for _, tt := range tests {
		if got := codeProblem(codeBlocks(tt.en), codeBlocks(tt.es)); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}
