// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
)

// tableNames are the constants of the Go table, which its entries name
// instead of repeating a text: one for every permission of the vocabulary,
// and one for each argument value and each note that several actions share.
type tableNames struct {
	perms, values, notes constGroup
	// taken are the names given in any block, each with the text it holds.
	taken map[string]string
}

// constGroup is one const block: the constant of each key, and the text
// each constant holds.
type constGroup struct {
	byKey map[string]string
	texts map[string]string
}

func newConstGroup() constGroup {
	return constGroup{byKey: map[string]string{}, texts: map[string]string{}}
}

// argumentValue is one value of an argument: the same word under another
// argument means something else.
func argumentValue(argument, value string) string {
	return argument + " " + value
}

// nameTable names the constants of the table of p and its notes by action.
// It refuses two texts that would get one name.
func nameTable(p *inventory.Permissions, notes map[string]inventory.PermissionNote) (*tableNames, error) {
	t := &tableNames{perms: newConstGroup(), values: newConstGroup(), notes: newConstGroup(), taken: map[string]string{}}
	for _, name := range sortedNames(p.Vocabulary) {
		if err := t.add(&t.perms, name, "perm"+camel(name), name); err != nil {
			return nil, err
		}
	}
	if err := t.nameValues(p.Actions); err != nil {
		return nil, err
	}
	if err := t.nameNotes(notes); err != nil {
		return nil, err
	}
	return t, nil
}

// nameValues names the argument values that several actions take, each
// after its argument and itself.
func (t *tableNames) nameValues(actions map[string]inventory.ActionAccess) error {
	seen := map[string]bool{}
	for _, id := range sortedNames(actions) {
		a := actions[id]
		for _, v := range sortedNames(a.Values) {
			key := argumentValue(a.Argument, v)
			if !seen[key] {
				seen[key] = true
				continue
			}
			if err := t.add(&t.values, key, "arg"+camel(a.Argument)+camel(v), v); err != nil {
				return err
			}
		}
	}
	return nil
}

// nameNotes names the notes that several actions carry word for word, each
// after the first of those actions.
func (t *tableNames) nameNotes(notes map[string]inventory.PermissionNote) error {
	first := map[string]string{}
	for _, action := range sortedNames(notes) {
		note := notes[action].Note
		if _, seen := first[note]; !seen {
			first[note] = action
			continue
		}
		if err := t.add(&t.notes, note, "note"+camel(first[note]), note); err != nil {
			return err
		}
	}
	return nil
}

// add gives key the constant name, which holds text, once.
func (t *tableNames) add(g *constGroup, key, name, text string) error {
	if _, named := g.byKey[key]; named {
		return nil
	}
	if other, dup := t.taken[name]; dup {
		return fmt.Errorf("%s: %q and %q would both be the constant %s", tablePath, other, text, name)
	}
	t.taken[name] = text
	g.byKey[key], g.texts[name] = name, text
	return nil
}

// write writes the const blocks, but for an empty one.
func (t *tableNames) write(b *bytes.Buffer) {
	t.perms.write(b, "// Arcane's permissions.\n")
	t.values.write(b, "// The values of an argument that chooses an action's permissions, where\n// several actions take them.\n")
	t.notes.write(b, "// The notes that several actions share, each named after the first of them.\n")
}

func (g *constGroup) write(b *bytes.Buffer, doc string) {
	if len(g.texts) == 0 {
		return
	}
	b.WriteString(doc + "const (\n")
	for _, name := range sortedNames(g.texts) {
		fmt.Fprintf(b, "%s = %s\n", name, strconv.Quote(g.texts[name]))
	}
	b.WriteString(")\n\n")
}

// expr is the Go expression of key, which holds text: its constant, or the
// text itself when it has none.
func (g *constGroup) expr(key, text string) string {
	if name, named := g.byKey[key]; named {
		return name
	}
	return strconv.Quote(text)
}

func (t *tableNames) permission(name string) string { return t.perms.expr(name, name) }

func (t *tableNames) permissions(list []string) string { return sliceOf(list, t.permission) }

func (t *tableNames) value(argument, v string) string {
	return t.values.expr(argumentValue(argument, v), v)
}

func (t *tableNames) note(text string) string { return t.notes.expr(text, text) }

// camel joins the words of s, runs of ASCII letters and digits, each with
// its first letter in upper case.
func camel(s string) string {
	words := strings.FieldsFunc(s, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9')
	})
	for i, w := range words {
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, "")
}
