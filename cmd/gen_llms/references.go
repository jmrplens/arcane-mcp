// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/domaindocs"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// The two references a model or a retriever reads beside llms.txt, as
// gitlab-mcp-server publishes them:
//
//   - llms-medium.txt: every action in one line (ID, kind, title,
//     description, parameter names), the domain overviews, the two dynamic
//     tools, resources and prompts. No schemas: the one to load whole.
//   - llms-full.txt: every action with its usage note, access, example,
//     next steps, each parameter described, and its input and output
//     schemas. For search and retrieval, not for one context window.
//
// gitlab-mcp-server also splits its full file by surface (meta tools,
// individual tools, resources and prompts), because its surfaces carry
// different tools. Here every surface serves the same actions under other
// tool names, which each action's entry names, so a split would repeat the
// same content.
const (
	mediumFile = "llms-medium.txt"
	fullFile   = "llms-full.txt"
)

// listing is what the server lists on the default (dynamic) surface.
type listing struct {
	tools     []*mcp.Tool
	resources []*mcp.Resource
	templates []*mcp.ResourceTemplate
	prompts   []*mcp.Prompt
}

// listServer lists the tools, resources, resource templates and prompts of
// a server on the dynamic surface over cat, in memory.
func listServer(cat *actioncatalog.Catalog) (listing, error) {
	ctx := context.Background()
	server, err := wiring.NewServer(cat, nil, wiring.Options{Surface: "dynamic"})
	if err != nil {
		return listing{}, fmt.Errorf("server: %w", err)
	}
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		return listing{}, fmt.Errorf("connect: %w", err)
	}
	defer func() { _ = ss.Close() }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "gen_llms", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		return listing{}, fmt.Errorf("client: %w", err)
	}
	defer func() { _ = cs.Close() }()
	var l listing
	for t, iterErr := range cs.Tools(ctx, nil) {
		if iterErr != nil {
			return listing{}, fmt.Errorf("tools/list: %w", iterErr)
		}
		l.tools = append(l.tools, t)
	}
	for r, iterErr := range cs.Resources(ctx, nil) {
		if iterErr != nil {
			return listing{}, fmt.Errorf("resources/list: %w", iterErr)
		}
		l.resources = append(l.resources, r)
	}
	for r, iterErr := range cs.ResourceTemplates(ctx, nil) {
		if iterErr != nil {
			return listing{}, fmt.Errorf("resources/templates/list: %w", iterErr)
		}
		l.templates = append(l.templates, r)
	}
	for p, iterErr := range cs.Prompts(ctx, nil) {
		if iterErr != nil {
			return listing{}, fmt.Errorf("prompts/list: %w", iterErr)
		}
		l.prompts = append(l.prompts, p)
	}
	return l, nil
}

// referenceHeader opens both references.
func referenceHeader(b *strings.Builder, title, version, arcane string, cat *actioncatalog.Catalog, l listing) {
	fmt.Fprintf(b, "# arcane-mcp: %s\n\n", title)
	fmt.Fprintf(b, "> Version %s for Arcane %s | %d actions in %d domains | 2 dynamic tools, %d meta tools, %d individual tools | %d resources, %d resource templates | %d prompts\n\n",
		version, arcane, cat.Len(), len(cat.Domains()), len(cat.Domains()), cat.Len(), len(l.resources), len(l.templates), len(l.prompts))
}

// renderMedium is llms-medium.txt.
func renderMedium(version, arcane string, cat *actioncatalog.Catalog, overviews map[string]domaindocs.Overview, l listing) string {
	var b strings.Builder
	referenceHeader(&b, "medium reference", version, arcane, cat, l)
	b.WriteString("Every action with its title, description and parameter names (required ones marked *), without schemas. The schemas of one action: the resource `arcane://tools/{id}`, or " + fullFile + ".\n\n")
	writeSurfaces(&b, l, false)
	b.WriteString("## Actions by domain\n\n")
	b.WriteString("Each line: the action ID, what a call does (read-only or writes, idempotent, destructive), the title, the description and the parameters.\n\n")
	for _, domain := range cat.Domains() {
		writeDomainHeading(&b, domain, cat, overviews[domain], "###")
		for _, s := range cat.ByDomain(domain) {
			fmt.Fprintf(&b, "- `%s` (%s): %s", s.ID, behavior(s), sentence(s.Title))
			if d := oneLine(s.Description); d != "" && !strings.EqualFold(strings.TrimSuffix(d, "."), strings.TrimSuffix(oneLine(s.Title), ".")) {
				b.WriteString(" " + sentence(d))
			}
			if names := paramNames(s); names != "" {
				b.WriteString(" Params: " + names + ".")
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	writeResourcesAndPrompts(&b, l)
	return b.String()
}

// renderFull is llms-full.txt.
func renderFull(version, arcane string, cat *actioncatalog.Catalog, overviews map[string]domaindocs.Overview, l listing) string {
	var b strings.Builder
	referenceHeader(&b, "full reference", version, arcane, cat, l)
	b.WriteString("Every action with its usage note, access, example, next steps, parameters and its input and output schemas (compact JSON). Larger than a context window: search it, or read " + mediumFile + " instead.\n\n")
	writeSurfaces(&b, l, true)
	b.WriteString("## Actions by domain\n\n")
	for _, domain := range cat.Domains() {
		writeDomainHeading(&b, domain, cat, overviews[domain], "###")
		for _, s := range cat.ByDomain(domain) {
			writeFullAction(&b, s)
		}
	}
	writeResourcesAndPrompts(&b, l)
	return b.String()
}

// writeSurfaces describes the three tool surfaces and the two dynamic
// tools, with their input schemas when full.
func writeSurfaces(b *strings.Builder, l listing, full bool) {
	b.WriteString("## Tool surfaces\n\n")
	b.WriteString("- dynamic (the default, `ARCANE_MCP_TOOL_SURFACE` unset or `dynamic`): two tools, `arcane_find_action` to search the catalog and `arcane_execute_action` to run one action by its ID with its parameters in `params`.\n")
	b.WriteString("- meta (`ARCANE_MCP_TOOL_SURFACE=meta`): one tool per domain, `arcane_<domain>`, with the action's name in `action` and its parameters in `params`.\n")
	b.WriteString("- individual (`ARCANE_MCP_TOOL_SURFACE=individual`): one tool per action, `arcane_<domain>_<action>`, its parameters as the arguments.\n\n")
	b.WriteString("A destructive action runs only once confirmed: `confirm: true` at the top level of `arcane_execute_action` (and of a meta tool, a parameter of an individual tool), or, on a call without it, the user's answer when the client supports MCP elicitation, ARCANE_MCP_ELICITATION is not off and safe mode is off.\n\n")
	for _, t := range l.tools {
		fmt.Fprintf(b, "### %s\n\n%s\n\n", t.Name, oneLine(t.Description))
		if full {
			fmt.Fprintf(b, "Input schema: `%s`\n\n", toolutil.JSONText(t.InputSchema, ""))
		}
	}
}

// writeDomainHeading opens a domain: its heading, its size and meta tool,
// and its English overview when it is written.
func writeDomainHeading(b *strings.Builder, domain string, cat *actioncatalog.Catalog, o domaindocs.Overview, level string) {
	n := len(cat.ByDomain(domain))
	fmt.Fprintf(b, "%s %s\n\n%s, meta tool `%s`.\n\n", level, domain, plural(n, "action"), actioncatalog.MetaToolName(domain))
	for _, p := range o.Overview["en"] {
		// A fetched file has no base: its links into the site are absolute.
		b.WriteString(strings.ReplaceAll(oneLine(p), "]("+domaindocs.BasePath+"/", "]("+docs))
		b.WriteString("\n\n")
	}
}

// writeFullAction is one action's entry in llms-full.txt.
func writeFullAction(b *strings.Builder, s *toolutil.ActionSpec) {
	fmt.Fprintf(b, "#### %s\n\n%s", s.ID, sentence(s.Title))
	if d := oneLine(s.Description); d != "" {
		b.WriteString(" " + sentence(d))
	}
	b.WriteString("\n\n")
	fmt.Fprintf(b, "- Behavior: %s\n", behavior(s))
	fmt.Fprintf(b, "- Tools: `arcane_execute_action` with `\"action\": %q`, `%s` with `\"action\": %q`, `%s`\n", s.ID, actioncatalog.MetaToolName(s.Domain), s.Action, actioncatalog.IndividualToolName(s.ID))
	if s.Since != "" {
		fmt.Fprintf(b, "- Since: Arcane %s\n", s.Since)
	}
	if a := s.Access.Line(); a != "" {
		fmt.Fprintf(b, "- Access: %s\n", a)
	}
	if u := oneLine(s.Usage); u != "" {
		fmt.Fprintf(b, "- Usage: %s\n", u)
	}
	if len(s.RelatedActions) > 0 {
		fmt.Fprintf(b, "- Related: %s\n", strings.Join(s.RelatedActions, ", "))
	}
	if s.Example != nil {
		fmt.Fprintf(b, "- Example params: `%s`\n", toolutil.JSONText(s.Example, ""))
	}
	for _, step := range s.NextSteps {
		fmt.Fprintf(b, "- Next step: %s\n", oneLine(step))
	}
	if params := toolutil.SchemaParams(s.InputSchema); len(params) > 0 {
		b.WriteString("\nParameters:\n\n")
		for _, p := range params {
			if p.Nested() && !p.Described() {
				continue
			}
			fmt.Fprintf(b, "- `%s` (%s)", p.Path, paramFacts(p))
			if d := oneLine(p.Description()); d != "" {
				b.WriteString(": " + d)
			}
			b.WriteString("\n")
		}
	}
	if s.InputSchema != nil {
		fmt.Fprintf(b, "\nInput schema: `%s`\n", toolutil.JSONText(s.InputSchema, ""))
	}
	if s.OutputSchema != nil {
		fmt.Fprintf(b, "\nOutput schema: `%s`\n", toolutil.JSONText(s.OutputSchema, ""))
	}
	b.WriteString("\n")
}

// writeResourcesAndPrompts lists the resources, resource templates and
// prompts with their descriptions.
func writeResourcesAndPrompts(b *strings.Builder, l listing) {
	b.WriteString("## Resources\n\n")
	for _, r := range l.resources {
		fmt.Fprintf(b, "- `%s`: %s\n", r.URI, oneLine(r.Description))
	}
	for _, r := range l.templates {
		fmt.Fprintf(b, "- `%s`: %s\n", r.URITemplate, oneLine(r.Description))
	}
	b.WriteString("\n## Prompts\n\n")
	for _, p := range l.prompts {
		args := make([]string, 0, len(p.Arguments))
		for _, a := range p.Arguments {
			name := a.Name
			if a.Required {
				name += "*"
			}
			args = append(args, name)
		}
		fmt.Fprintf(b, "- `%s`(%s): %s\n", p.Name, strings.Join(args, ", "), oneLine(p.Description))
	}
}

// behavior is what a call of the action does, in a few words, as the
// reference's behavior line words it.
func behavior(s *toolutil.ActionSpec) string {
	parts := []string{"read-only"}
	if s.Mutating {
		parts = []string{"writes"}
	}
	if s.Idempotent {
		parts = append(parts, "idempotent")
	} else {
		parts = append(parts, "not idempotent")
	}
	switch {
	case s.ConditionallyDestructive():
		parts = append(parts, "destructive when "+s.DestructiveWhenText())
	case s.Destructive:
		parts = append(parts, "destructive")
	}
	return strings.Join(parts, ", ")
}

// paramNames are the action's top-level parameters, the required ones
// marked *.
func paramNames(s *toolutil.ActionSpec) string {
	required := toolutil.RequiredParams(s.InputSchema)
	var names []string
	for _, p := range toolutil.SchemaParams(s.InputSchema) {
		if p.Nested() {
			continue
		}
		if slices.Contains(required, p.Name) {
			names = append(names, p.Name+"*")
		} else {
			names = append(names, p.Name)
		}
	}
	return strings.Join(names, ", ")
}

// paramFacts are a parameter's type, whether its parent requires it, and
// its default and allowed values where its schema has them.
func paramFacts(p toolutil.SchemaParam) string {
	facts := []string{schemaType(p.Target)}
	if p.Required {
		facts = append(facts, "required")
	}
	for _, n := range []map[string]any{p.Target, p.Prop} {
		if d, ok := n["default"]; ok && d != nil {
			facts = append(facts, "default "+toolutil.JSONText(d, ""))
			break
		}
	}
	for _, n := range []map[string]any{p.Target, p.Prop} {
		if e, ok := n["enum"].([]any); ok {
			facts = append(facts, "one of "+toolutil.JSONText(e, ""))
			break
		}
	}
	return strings.Join(facts, ", ")
}

// schemaType names a schema's JSON type without null, "object" for one
// with properties but no type, "any" otherwise.
func schemaType(n map[string]any) string {
	var names []string
	switch t := n["type"].(type) {
	case string:
		names = []string{t}
	case []any:
		for _, x := range t {
			if s, ok := x.(string); ok && s != "null" {
				names = append(names, s)
			}
		}
	}
	switch {
	case len(names) > 0:
		return strings.Join(names, " or ")
	case n["properties"] != nil:
		return "object"
	default:
		return "any"
	}
}

// oneLine is text on one line, its runs of white space single spaces.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// sentence is text on one line, ending with a full stop.
func sentence(s string) string {
	s = oneLine(s)
	if s == "" || strings.HasSuffix(s, ".") || strings.HasSuffix(s, "?") || strings.HasSuffix(s, "!") {
		return s
	}
	return s + "."
}

// asciiProblem says where a generated file holds a byte that is not
// printable ASCII or a newline, or "": models fetch these files, and the
// served text they quote is held to printable ASCII (D47).
func asciiProblem(name, text string) string {
	line := 1
	for i := range len(text) {
		c := text[i]
		switch {
		case c == '\n':
			line++
		case c < 0x20 || c > 0x7e:
			return fmt.Sprintf("%s line %d holds the byte 0x%02x: the references are printable ASCII", name, line, c)
		}
	}
	return ""
}
