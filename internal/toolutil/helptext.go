// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// The rules for hand-written help (D59): what ApplyParamHelp refuses in a
// parameter description, a NoNextSteps reason and an example value, so
// that help written in a hurry fails the catalog build instead of reaching
// a model. They apply to what this server writes (ParamNotes, NoNextSteps,
// Example, CommonParamDescriptions), never to Arcane's own descriptions.

// minHelpText is the shortest description or reason accepted, in
// characters. Twenty characters is three or four words: enough for "ID of
// the job, from `job.list`." (30) or "Sort direction: asc or desc." (28),
// too few for anything but a name or a type restated ("Container ID.",
// "The name.", "Search query").
const minHelpText = 20

// restatementWords are the words a description that only restates the
// parameter's name pads it with. A description whose other words are all
// words of the name ("The container ID.", "ID of the container.") tells
// nothing the name does not.
var restatementWords = []string{
	"a", "an", "and", "as", "be", "by", "field", "for", "given", "in", "is", "it", "its",
	"of", "on", "or", "parameter", "property", "provided", "specified", "that", "the",
	"this", "to", "value", "which", "with",
}

// Why an example string is refused, for the reasons more than one of
// placeholderValues has.
const (
	isTypeName         = "is a type's name, not a value"
	saysExample        = "says it is an example instead of being one"
	isMetasyntactic    = "is a metasyntactic word, not a value of this parameter"
	isTestingWord      = "is a word for testing, not a value of this parameter"
	namesSlot          = "names the slot instead of filling it"
	isStandIn          = "is a stand-in, not a value"
	isUnfinishedNote   = "is an unfinished note"
	isDefaultToReplace = "is a default to replace, not a value"
	meansNoValue       = "is a word for no value"
	isKeyboardFiller   = "is keyboard filler"
)

// placeholderValues are example strings that show no real value, compared
// trimmed and case-insensitively, with the reason each one is refused.
var placeholderValues = map[string]string{
	"":            "is empty: an example shows a value",
	"string":      isTypeName,
	"str":         isTypeName,
	"text":        isTypeName,
	"example":     saysExample,
	"sample":      saysExample,
	"foo":         isMetasyntactic,
	"bar":         isMetasyntactic,
	"baz":         isMetasyntactic,
	"qux":         isMetasyntactic,
	"test":        isTestingWord,
	"testing":     isTestingWord,
	"value":       namesSlot,
	"id":          namesSlot,
	"name":        namesSlot,
	"dummy":       isStandIn,
	"placeholder": isStandIn,
	"todo":        isUnfinishedNote,
	"tbd":         isUnfinishedNote,
	"fixme":       isUnfinishedNote,
	"changeme":    isDefaultToReplace,
	"change-me":   isDefaultToReplace,
	"null":        meansNoValue,
	"undefined":   meansNoValue,
	"n/a":         meansNoValue,
	"abc":         isKeyboardFiller,
	"asdf":        isKeyboardFiller,
	"123":         isKeyboardFiller,
}

// placeholderPatterns are example strings refused by shape, with why.
var placeholderPatterns = []struct {
	re     *regexp.Regexp
	reason string
}{
	{regexp.MustCompile(`^<.*>$|^\{\{.*\}\}$|^\$\{.*\}$`), "is a template slot to fill, not a value"},
	{regexp.MustCompile(`(?i)^your[ _-]`), "is a slot to fill, not a value"},
	{regexp.MustCompile(`(?i)x{3,}`), "masks the value instead of showing one"},
	{unfinishedNote, "holds an unfinished note or filler text"},
	{regexp.MustCompile(`^0{8}-0{4}-0{4}-0{4}-0{12}$`), "is the nil UUID, which no object has"},
	{regexp.MustCompile("`"), "holds a backtick, which the reference cannot quote (backticks are for action IDs in prose)"},
}

// unfinishedNote matches a marker people leave on unfinished text, or filler,
// as a word of its own: the same letters inside a hyphenated name, such as an
// app's, are part of that name.
var unfinishedNote = regexp.MustCompile(`(?i)(?:^|[^\w-])(todo|fixme|tbd|changeme|lorem ipsum)(?:[^\w-]|$)`)

// textPlaceholderPatterns (each with one group, the text an error quotes)
// are the placeholder shapes refused inside a
// description or a reason too: an unfinished note, filler or a mask
// anywhere in the text. (The single-word list is for values: "value" or
// "name" are ordinary words in prose. Template slots are refused only as a
// whole value: prose may quote real syntax, ${KEY} in Compose or
// {{.Name}} in a Docker format.)
var textPlaceholderPatterns = []*regexp.Regexp{
	unfinishedNote,
	regexp.MustCompile(`(?i)\b(x{3,})\b`),
	regexp.MustCompile(`(?i)\b(your[_-]\w+)`),
	regexp.MustCompile(`(?i)\b(n/a)\b`),
}

// helpTextProblem says why text cannot be served as hand-written help, or
// "": it breaks D47, is shorter than minHelpText, holds placeholder text
// (textPlaceholderPatterns), or names an action (in backticks) that known
// does not know.
func helpTextProblem(text string, known HelpCatalog) string {
	if p := servedTextProblem(text); p != "" {
		return p
	}
	if n := len(strings.TrimSpace(text)); n < minHelpText {
		return fmt.Sprintf("is %d characters: write at least %d, what the value is and where it comes from", n, minHelpText)
	}
	for _, p := range textPlaceholderPatterns {
		if p.MatchString(text) {
			return fmt.Sprintf("holds placeholder text (%s): write the real help", p.FindStringSubmatch(text)[1])
		}
	}
	for _, m := range actionRef.FindAllStringSubmatch(text, -1) {
		if known.Action != nil && !known.Action(m[1]) {
			return fmt.Sprintf("names %q, which is not an action", m[1])
		}
	}
	return ""
}

// servedTextProblem says why s cannot be served (D47: printable ASCII, no
// ';'), or that it is empty, or "".
func servedTextProblem(s string) string {
	if strings.TrimSpace(s) == "" {
		return "is empty"
	}
	for _, r := range s {
		if r < 0x20 || r >= 0x7f {
			return fmt.Sprintf("holds %q: served text is printable ASCII (D47)", r)
		}
	}
	if strings.ContainsRune(s, ';') {
		return "holds ';', which some MCP gateways refuse (D47)"
	}
	return ""
}

// descriptionProblem holds a parameter description to the help-text rules,
// and to two of its own: it is not the parameter's name restated, and the
// description of an ID names, in backticks, an action that produces it
// (unless the note marks the ID external).
func descriptionProblem(name string, note ParamNote, known HelpCatalog) string {
	if p := helpTextProblem(note.Description, known); p != "" {
		return p
	}
	if restatesName(name, note.Description) {
		return fmt.Sprintf("only restates the name %s: say what the value is, where it comes from, its units or default", name)
	}
	if isIDName(name) && note.ExternalID == "" && !actionRef.MatchString(note.Description) {
		return fmt.Sprintf("does not name the action that produces the ID %s: write it in backticks, as `domain.action` (or mark the note ExternalID when no action does)", name)
	}
	return ""
}

// externalIDProblem says why a note may not mark its ID external, or "".
func externalIDProblem(name, source string, known HelpCatalog) string {
	switch {
	case source == "":
		return ""
	case !isIDName(name):
		return fmt.Sprintf("is set, but %s is not an ID", name)
	case name == "id" || name == "ids":
		return "is set on " + name + ", the ID of the domain's own objects, which an action of it produces"
	}
	if d := domainIn(idStem(name), known); d != "" {
		return fmt.Sprintf("is set, but %s is named after the domain %s, whose actions produce it: name the one in backticks", name, d)
	}
	if p := helpTextProblem(source, known); p != "" {
		return p
	}
	return ""
}

// domainIn is the catalog domain a stem is or ends with, at a word
// boundary (container, target_container, source_s3_destination), or "".
func domainIn(stem string, known HelpCatalog) string {
	if known.Domain == nil {
		return ""
	}
	for rest := stem; ; {
		if known.Domain(rest) {
			return rest
		}
		_, after, found := strings.Cut(rest, "_")
		if !found {
			return ""
		}
		rest = after
	}
}

// idStem is an ID name without its ID suffix, in the catalog's domain
// spelling: containerId gives container, s3DestinationId s3_destination.
func idStem(name string) string {
	for _, suffix := range []string{"Ids", "IDs", "Id", "ID"} {
		if stem, ok := strings.CutSuffix(name, suffix); ok {
			name = stem
			break
		}
	}
	return strings.ToLower(strings.ReplaceAll(splitCamel(name), " ", "_"))
}

// FillerProblem judges a description this server did not write (Arcane's,
// or a hand-written schema's tag) by the rules of a hand-written one that
// concern its content, and says why it is filler, or "": shorter than
// minHelpText, the parameter's name restated, or an ID that does not name
// the action that produces it (D59). D47
// and the placeholder rules are left out: they judge what this server
// writes, and a note that replaces the text is held to them.
func FillerProblem(name, description string, known HelpCatalog) string {
	if n := len(strings.TrimSpace(description)); n < minHelpText {
		return fmt.Sprintf("is %d characters", n)
	}
	if restatesName(name, description) {
		return "only restates the name"
	}
	if !isIDName(name) {
		return ""
	}
	for _, m := range actionRef.FindAllStringSubmatch(description, -1) {
		if known.Action == nil || known.Action(m[1]) {
			return ""
		}
	}
	return "does not name the action that produces the ID"
}

// isIDName reports whether a parameter name is an ID or a list of IDs:
// id, ids, or a name ending in Id, ID, Ids or IDs.
func isIDName(name string) bool {
	if name == "id" || name == "ids" {
		return true
	}
	for _, suffix := range []string{"Id", "ID", "Ids", "IDs"} {
		if strings.HasSuffix(name, suffix) && len(name) > len(suffix) {
			return true
		}
	}
	return false
}

// restatesName reports whether every word of description, but the
// padding in restatementWords, is a word of the parameter's name.
func restatesName(name, description string) bool {
	nameWords := words(splitCamel(name))
	for _, w := range words(description) {
		if !slices.Contains(nameWords, w) && !slices.Contains(restatementWords, w) {
			return false
		}
	}
	return true
}

// splitCamel puts a space at each lower-to-upper case change of a name,
// so containerId reads "container Id" and containerIDs "container IDs".
func splitCamel(name string) string {
	var b strings.Builder
	prev := ' '
	for _, r := range name {
		if unicode.IsUpper(r) && (unicode.IsLower(prev) || unicode.IsDigit(prev)) {
			b.WriteRune(' ')
		}
		b.WriteRune(r)
		prev = r
	}
	return b.String()
}

// words are the lower-case words of s, single letters dropped (the "s"
// of "container's"), "ids" read as "id" so "IDs" and "ID" compare equal.
func words(s string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if w == "ids" {
			w = "id"
		}
		if len(w) > 1 {
			out = append(out, w)
		}
	}
	return out
}

// emptyStrings are the paths where an action's example call may hold ""
// (ParamNote.EmptyInExample), and the ones placeholderIn found it at.
type emptyStrings struct {
	allowed, seen map[string]bool
}

// allow reports whether the example may hold "" at path, and records that
// it does. A nil e allows it nowhere.
func (e *emptyStrings) allow(path string) bool {
	if e == nil || !e.allowed[path] {
		return false
	}
	e.seen[path] = true
	return true
}

// placeholderIn says why an example value, or a value inside it, is a
// placeholder, or "". node is the value's schema inside root, key the
// name of the parameter that holds it and path its parameter path (see
// SchemaParams, "" for the whole call): a value of node's enum is never a
// placeholder, 0 or less is no ID, and "" is allowed only at a path empty
// allows (nil for none), which records it.
func placeholderIn(root, node map[string]any, key, path string, v any, empty *emptyStrings) string {
	node, _ = followRef(root, node)
	if enum, ok := node["enum"].([]any); ok && slices.ContainsFunc(enum, func(e any) bool { return reflect.DeepEqual(e, v) }) {
		return ""
	}
	switch t := v.(type) {
	case string:
		if t == "" && empty.allow(path) {
			return ""
		}
		return stringPlaceholder(key, t)
	case float64:
		if isIDName(key) && t <= 0 {
			return fmt.Sprintf("%v (%s) is no ID: show one the producing action returns", t, key)
		}
	case []any:
		items, _ := node["items"].(map[string]any)
		for _, x := range t {
			if p := placeholderIn(root, items, key, path+"[]", x, empty); p != "" {
				return p
			}
		}
	case map[string]any:
		return placeholderInObject(root, node, path, t, empty)
	}
	return ""
}

// placeholderInObject is placeholderIn for the values of an object, in the
// order of their names: node is the object's schema and path its path. A
// name node does not declare is judged by its additionalProperties.
func placeholderInObject(root, node map[string]any, path string, obj map[string]any, empty *emptyStrings) string {
	props, _ := node["properties"].(map[string]any)
	extra, _ := node["additionalProperties"].(map[string]any)
	for _, k := range SortedKeys(obj) {
		child, ok := props[k].(map[string]any)
		childPath := path + "{}"
		if ok {
			childPath = joinPath(path, k)
		} else {
			child = extra
		}
		if p := placeholderIn(root, child, k, childPath, obj[k], empty); p != "" {
			return p
		}
	}
	return ""
}

// joinPath is the path of the property name of the object at path.
func joinPath(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

// stringPlaceholder says why a string held by the parameter key is a
// placeholder, or "". A scalar is always held by a named parameter: a
// note's example by its property, a call's values by their keys.
func stringPlaceholder(key, s string) string {
	if reason := placeholderString(s); reason != "" {
		return fmt.Sprintf("%q (%s) %s", s, key, reason)
	}
	if isIDName(key) && strings.HasPrefix(strings.TrimSpace(s), "-") {
		return fmt.Sprintf("%q (%s) is no ID: show one the producing action returns", s, key)
	}
	return ""
}

// placeholderString says why an example string is a placeholder, or "".
func placeholderString(s string) string {
	if reason, ok := placeholderValues[strings.ToLower(strings.TrimSpace(s))]; ok {
		return reason
	}
	for _, p := range placeholderPatterns {
		if p.re.MatchString(s) {
			return p.reason
		}
	}
	return ""
}
