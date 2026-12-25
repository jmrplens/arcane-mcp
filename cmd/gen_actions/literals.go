// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// minRepeats is how many declarations of a domain have to hold a path or a
// release before the generated file names it: the get, update and delete of
// one object share its path, and an area Arcane added in one release shares
// that release.
const minRepeats = 3

// sharedLiterals maps each path and each release that repeats in a domain's
// declarations to the constant the generated file declares for it.
type sharedLiterals map[string]string

// newSharedLiterals counts the paths and the releases of decls and names
// those that repeat. Two values with one name are an error: the generated
// file would not compile.
func newSharedLiterals(decls []decl) (sharedLiterals, error) {
	count := map[string]int{}
	shared, owner := sharedLiterals{}, map[string]string{}
	for _, d := range decls {
		for _, l := range []struct{ prefix, value string }{{"path", d.Path}, {"since", d.Since}} {
			// An action of the first release inventoried has no Since
			// (decl.Since), and its declaration leaves the field out.
			if l.value == "" {
				continue
			}
			count[l.value]++
			if count[l.value] != minRepeats {
				continue
			}
			name := literalName(l.prefix, l.value)
			if other, taken := owner[name]; taken {
				return nil, fmt.Errorf("%q and %q both make the constant %s", other, l.value, name)
			}
			owner[name], shared[l.value] = l.value, name
		}
	}
	return shared, nil
}

// literalName makes a constant's name out of the letters and digits of a
// value: path and /groups/{id} give pathGroupsId, since and v3.2.0 give
// sinceV320.
func literalName(prefix, value string) string {
	var b strings.Builder
	b.WriteString(prefix)
	for part := range strings.FieldsFuncSeq(value, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		b.WriteString(strings.ToUpper(part[:1]) + part[1:])
	}
	return b.String()
}

// expr is the Go expression of a path or a release: its constant, or the
// quoted value when it has none.
func (s sharedLiterals) expr(value string) string {
	if name, ok := s[value]; ok {
		return name
	}
	return strconv.Quote(value)
}

// write declares the constants, in the order of their values, and nothing
// for a domain where no value repeats.
func (s sharedLiterals) write(b *bytes.Buffer) {
	if len(s) == 0 {
		return
	}
	values := make([]string, 0, len(s))
	for v := range s {
		values = append(values, v)
	}
	slices.Sort(values)
	b.WriteString("// Values that several actions share.\nconst (\n")
	for _, v := range values {
		fmt.Fprintf(b, "\t%s = %q\n", s[v], v)
	}
	b.WriteString(")\n\n")
}
