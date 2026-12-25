// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"regexp"
	"strings"
)

// RenderHint tunes the Markdown text of one action's results. It never
// changes the structured content, which carries the whole value (but for
// the secret variables container.get hides unless asked, and a part that
// does not fit the tool's output schema, see conformResult).
// Any field may be empty, and the generic heuristics then decide.
type RenderHint struct {
	// Columns are the item fields a list table shows, in order. A dotted
	// path ("state.health") reads inside an object. Columns no item has are
	// dropped; when fewer than two are left the items are not the shape the
	// hint was written for, and the heuristics choose.
	Columns []string
	// KeyFields are the fields the rendering of one object lists first, in
	// order, before the rest. Dotted paths read inside objects.
	KeyFields []string
	// Empty replaces "No items." when a list result has no items: one or
	// two sentences on what can leave the list empty and how to widen it
	// ("No containers match. ..."). An action named in backticks
	// (`environment.list`) is spelled for the calling surface; when one is
	// not served the generic line is written instead.
	Empty string
}

// maxNextSteps caps the lines of the "Next steps" section.
const maxNextSteps = 4

// nextStepsHeading opens the section; NextSteps lines follow it as bullets.
const nextStepsHeading = "### Next steps"

// actionRef matches an action ID written in backticks in a server-written
// sentence (ActionSpec.NextSteps): `project.redeploy`.
var actionRef = regexp.MustCompile("`([a-z][a-z0-9_]*\\.[a-z][a-z0-9_]*)`")

// canonicalRef spells an action by its canonical ID, in backticks.
func canonicalRef(id string) string { return "`" + id + "`" }

// NextSteps returns the lines (without the bullet) of the "Next steps"
// section of a successful call's text: the action's own NextSteps sentences,
// then its related actions with their titles, at most four, skipping the
// action itself, repeats and actions opts says are not served (read-only
// mode, exclusions). Actions are spelled for opts.Surface; under safe mode
// one that changes state is marked "(safe mode: preview only)". It returns nothing
// where next steps add nothing: a result whose text a handler wrote (logs,
// exec, streams), a download (text or binary), and a safe-mode preview, which
// did not run.
func NextSteps(spec *ActionSpec, res *Result, opts RenderOptions) []string {
	if spec == nil || !wantsNextSteps(res) {
		return nil
	}
	named := map[string]bool{spec.ID: true}
	lines := opts.sentenceLines(spec.NextSteps, named)
	for _, id := range spec.RelatedActions {
		if len(lines) == maxNextSteps {
			break
		}
		if named[id] {
			continue
		}
		named[id] = true
		if line := opts.relatedLine(id); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// sentenceLines are an action's own NextSteps sentences as lines, at most
// maxNextSteps, without those that name an action not served. It adds the
// actions the lines name to named.
func (o RenderOptions) sentenceLines(sentences []string, named map[string]bool) []string {
	var lines []string
	for _, sentence := range sentences {
		if len(lines) == maxNextSteps {
			break
		}
		line, ok := o.rewriteRefs(sentence)
		if !ok || strings.TrimSpace(line) == "" {
			continue
		}
		for _, m := range actionRef.FindAllStringSubmatch(sentence, -1) {
			named[m[1]] = true
		}
		lines = append(lines, oneLine(line)+o.sentenceNote(sentence))
	}
	return lines
}

// wantsNextSteps reports a result next steps help with: not a handler's own
// text, not a download. A safe-mode preview never reaches Finish: it is an
// error result of its own (previewResult).
func wantsNextSteps(res *Result) bool {
	if res == nil {
		return true
	}
	if res.Text != "" || hasBlob(res) {
		return false
	}
	_, download := textDownload(res.Data)
	return !download
}

// writeNextSteps appends the section to text, after a blank line.
func writeNextSteps(text string, lines []string) string {
	if len(lines) == 0 {
		return text
	}
	var b strings.Builder
	b.WriteString(text)
	if !strings.HasSuffix(text, "\n") {
		b.WriteString("\n")
	}
	b.WriteString("\n")
	b.WriteString(nextStepsHeading + "\n\n")
	for _, l := range lines {
		b.WriteString("- " + l + "\n")
	}
	return b.String()
}

// relatedLine is one related action as a next step: its name on the calling
// surface, its title, and a reminder when it needs confirm; "" when it is
// not served.
func (o RenderOptions) relatedLine(id string) string {
	ref := o.Ref(id)
	if ref == "" {
		return ""
	}
	if o.Lookup == nil {
		return ref
	}
	target, _ := o.Lookup(id) // ref returned "" when Lookup fails
	line := ref
	if target.Title != "" {
		line += ": " + EscapeInline(target.Title)
	}
	var notes []string
	switch {
	case target.ConditionallyDestructive():
		notes = append(notes, "destructive when "+target.DestructiveWhenText()+": needs confirm then")
	case target.Destructive:
		notes = append(notes, "destructive: needs confirm")
	}
	if o.previewOnly(target) {
		notes = append(notes, safeModeNote)
	}
	if len(notes) > 0 {
		line += " (" + strings.Join(notes, ", ") + ")"
	}
	return line
}

// safeModeNote marks a next step that safe mode would only preview.
const safeModeNote = "safe mode: preview only"

// previewOnly reports an action safe mode answers with a preview.
func (o RenderOptions) previewOnly(target *ActionSpec) bool {
	return o.SafeMode && target != nil && (target.Mutating || target.Destructive)
}

// sentenceNote is the safe-mode mark of a NextSteps sentence that names an
// action safe mode would only preview, or "".
func (o RenderOptions) sentenceNote(sentence string) string {
	if !o.SafeMode || o.Lookup == nil {
		return ""
	}
	for _, m := range actionRef.FindAllStringSubmatch(sentence, -1) {
		if target, ok := o.Lookup(m[1]); ok && o.previewOnly(target) {
			return " (" + safeModeNote + ")"
		}
	}
	return ""
}

// rewriteRefs spells every backticked action ID of a server-written sentence
// for the calling surface; false when one of them is not served.
func (o RenderOptions) rewriteRefs(sentence string) (string, bool) {
	ok := true
	out := actionRef.ReplaceAllStringFunc(sentence, func(m string) string {
		r := o.Ref(strings.Trim(m, "`"))
		if r == "" {
			ok = false
		}
		return r
	})
	return out, ok
}
