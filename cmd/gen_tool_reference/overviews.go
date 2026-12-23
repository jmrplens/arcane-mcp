// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/domaindocs"
)

// writeOverview writes a domain's overview paragraphs, or nothing for an
// open item.
func writeOverview(b *strings.Builder, loc locale, o domaindocs.Overview) {
	for _, p := range o.Overview[loc.lang] {
		b.WriteString(paragraph(p))
		b.WriteString("\n\n")
	}
}

// writeQuestions writes a domain's sample questions, or nothing for an
// open item.
func writeQuestions(b *strings.Builder, loc locale, o domaindocs.Overview) {
	questions := o.Questions[loc.lang]
	if len(questions) == 0 {
		return
	}
	fmt.Fprintf(b, "## %s\n\n", loc.labelSampleQuestions)
	for _, q := range questions {
		fmt.Fprintf(b, "- \"%s\"\n", inline(q))
	}
	b.WriteString("\n")
}
