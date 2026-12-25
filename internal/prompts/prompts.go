// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package prompts publishes MCP prompts: workflow templates a client offers as
// slash commands (Claude, VS Code). Each prompt takes a few arguments
// (environment, container, project, volume or service) and returns messages
// that lead the model through real catalog actions in order, spelled for the
// active tool surface, with the matching workflow guide of
// internal/resources attached.
//
// Prompts run nothing: building one reads only the catalog, so prompts/get
// never reaches Arcane, never needs a credential and never fails because
// Arcane is down. The actions the model then calls go through the tool
// surfaces and toolutil.Dispatch like any other call (read-only, safe mode,
// confirmation, audit log).
//
// A prompt follows the catalog the server serves: it is registered only when
// every action in its Requires is served, and a step naming an action the
// catalog withholds (read-only mode, ARCANE_MCP_EXCLUDE_TOOLS) is left out,
// with a sentence saying so. Steps that only make sense when state can change
// are left out in read-only mode.
package prompts

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/brand"
	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/resources"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// ArgKind says how an argument is checked and shown.
type ArgKind int

// Argument kinds.
const (
	// KindID is one identifier (an ID or a name); refused when it is not
	// shaped like one.
	KindID ArgKind = iota
	// KindIDList is a comma-separated list of identifiers.
	KindIDList
	// KindSeverity is a comma-separated list of vulnerability severities.
	KindSeverity
	// KindText is free text, only ever shown quoted.
	KindText
)

// Arg is one prompt argument. Names are stable: completions (and users'
// saved invocations) refer to them.
type Arg struct {
	Name        string
	Title       string
	Description string
	Required    bool
	Kind        ArgKind
}

// Step is one numbered step of a prompt. Text is Markdown naming catalog
// actions by canonical ID in backticks (`container.get`); each is rewritten
// for the active surface and marked when it is destructive or when safe mode
// would only preview it.
type Step struct {
	Text string
	// If keeps the step only when the named argument is given; Unless only
	// when it is not.
	If, Unless string
	// Changes marks a step that only makes sense when the server can change
	// state (presenting a plan for approval); read-only mode leaves it out.
	Changes bool
}

// Prompt is one workflow template.
type Prompt struct {
	Name        string
	Title       string
	Description string
	Args        []Arg
	// Goal opens the message: what the workflow is for, naming arguments by
	// name (never by value). It names no action: only steps are rewritten
	// for the surface and dropped when their actions are not served.
	Goal string
	// Requires are the actions without which the prompt makes no sense; it
	// is registered only when the catalog serves all of them.
	Requires []string
	// Guide is the slug of the resources guide attached to the prompt, or "".
	Guide string
	Steps []Step
	// Report says what the final answer should contain; it names no action
	// either.
	Report string
}

// Options configures Register.
type Options struct {
	// Surface is the active tool surface (config.Surface*); empty is dynamic.
	Surface string
	// ReadOnly and SafeMode are the server's modes.
	ReadOnly bool
	SafeMode bool
	// DefaultEnvironment is the environment actions use when environmentId is
	// left out (ARCANE_ENVIRONMENT_ID), or "".
	DefaultEnvironment string
}

// actionRef is an action ID in backticks in a step's text, the shape
// toolutil's next steps use.
var actionRef = regexp.MustCompile("`([a-z][a-z0-9_]*\\.[a-z][a-z0-9_]*)`")

// Register adds every prompt cat can serve to server and returns their names.
func Register(server *mcp.Server, cat *actioncatalog.Catalog, opts Options) []string {
	var names []string
	for _, p := range Served(cat) {
		server.AddPrompt(p.MCP(), p.handler(cat, opts))
		names = append(names, p.Name)
	}
	return names
}

// Served lists the prompts Register adds for cat, in order: those whose
// required actions cat serves. Completions (internal/completions) use it to
// complete exactly the prompts a client can see.
func Served(cat *actioncatalog.Catalog) []Prompt {
	var out []Prompt
	for _, p := range All {
		if servesAll(cat, p.Requires) {
			out = append(out, p)
		}
	}
	return out
}

// servesAll reports whether cat serves every one of ids.
func servesAll(cat *actioncatalog.Catalog, ids []string) bool {
	for _, id := range ids {
		if _, ok := cat.Lookup(id); !ok {
			return false
		}
	}
	return true
}

// MCP is the prompt as prompts/list shows it.
func (p Prompt) MCP() *mcp.Prompt {
	args := make([]*mcp.PromptArgument, len(p.Args))
	for i, a := range p.Args {
		args[i] = &mcp.PromptArgument{Name: a.Name, Title: a.Title, Description: a.Description, Required: a.Required}
	}
	return &mcp.Prompt{Name: p.Name, Title: p.Title, Description: p.Description, Arguments: args, Icons: brand.Icons()}
}

func (p Prompt) handler(cat *actioncatalog.Catalog, opts Options) mcp.PromptHandler {
	return func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		var given map[string]string
		if req != nil && req.Params != nil {
			given = req.Params.Arguments
		}
		res, err := p.Build(cat, opts, given)
		if err != nil {
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: fmt.Sprintf("prompt %s: %v", p.Name, err)}
		}
		return res, nil
	}
}

// Build returns the prompt's messages for the given arguments, or an error
// when a required argument is missing or a value is malformed. Arguments the
// prompt does not declare are ignored.
func (p Prompt) Build(cat *actioncatalog.Catalog, opts Options, given map[string]string) (*mcp.GetPromptResult, error) {
	values, err := p.values(given)
	if err != nil {
		return nil, err
	}
	r := renderer{cat: cat, opts: opts}
	msgs := []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: r.message(p, values)}}}
	if g, ok := guide(p.Guide); ok {
		text := resources.GuideText(g, opts.Surface)
		msgs = append(msgs, &mcp.PromptMessage{Role: "user", Content: &mcp.EmbeddedResource{
			Resource: &mcp.ResourceContents{URI: g.URI(), MIMEType: resources.MarkdownType, Text: text},
		}})
	}
	return &mcp.GetPromptResult{Description: p.Description, Messages: msgs}, nil
}

// guide finds a resources guide by slug.
func guide(slug string) (resources.Guide, bool) {
	for _, g := range resources.Guides {
		if slug != "" && g.Slug == slug {
			return g, true
		}
	}
	return resources.Guide{}, false
}

// values checks the arguments and returns the given ones, trimmed (lists
// and severities normalized). An empty value counts as not given.
func (p Prompt) values(given map[string]string) (map[string]string, error) {
	out := map[string]string{}
	for _, a := range p.Args {
		v := strings.TrimSpace(given[a.Name])
		if v == "" {
			if a.Required {
				return nil, fmt.Errorf("argument %s is required", a.Name)
			}
			continue
		}
		norm, err := a.check(v)
		if err != nil {
			return nil, err
		}
		out[a.Name] = norm
	}
	return out, nil
}

// severityValues are the values the severity filters of vulnerability.list
// take, most severe first.
var severityValues = []string{"CRITICAL", "HIGH", "MEDIUM", "LOW", "UNKNOWN"}

// severities is severityValues as a set.
var severities = func() map[string]bool {
	m := make(map[string]bool, len(severityValues))
	for _, v := range severityValues {
		m[v] = true
	}
	return m
}()

// Severities returns the values a KindSeverity argument takes, most severe
// first (a copy).
func Severities() []string { return slices.Clone(severityValues) }

// check validates v for a's kind and returns it normalized.
func (a Arg) check(v string) (string, error) {
	switch a.Kind {
	case KindID:
		return v, checkIdentifier(a.Name, v)
	case KindIDList, KindSeverity:
		var items []string
		for item := range strings.SplitSeq(v, ",") {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			checked, err := a.checkItem(item)
			if err != nil {
				return "", err
			}
			items = append(items, checked)
		}
		if len(items) == 0 {
			return "", fmt.Errorf("argument %s has no item", a.Name)
		}
		return strings.Join(items, ","), nil
	default:
		return v, nil
	}
}

// checkItem validates one item of a's list and returns it normalized: a
// severity in upper case, an identifier as it is.
func (a Arg) checkItem(item string) (string, error) {
	if a.Kind != KindSeverity {
		return item, checkIdentifier(a.Name, item)
	}
	item = strings.ToUpper(item)
	if !severities[item] {
		return "", fmt.Errorf("argument %s takes CRITICAL, HIGH, MEDIUM, LOW or UNKNOWN, comma-separated", a.Name)
	}
	return item, nil
}

// renderer writes a prompt's message for one server.
type renderer struct {
	cat  *actioncatalog.Catalog
	opts Options
}

func (r renderer) surface() string {
	if r.opts.Surface == "" {
		return config.SurfaceDynamic
	}
	return r.opts.Surface
}

// message is the instruction message of p.
func (r renderer) message(p Prompt, values map[string]string) string {
	var b strings.Builder
	b.WriteString("# " + p.Title + "\n\n" + p.Goal + "\n\n## Arguments\n\n")
	for _, a := range p.Args {
		b.WriteString("- `" + a.Name + "`: " + r.argLine(a, values) + "\n")
	}
	b.WriteString("\n" + untrustedBoundary + "\n\n## Steps\n\n")
	dropped := false
	n := 0
	for _, s := range p.Steps {
		if (s.If != "" && values[s.If] == "") || (s.Unless != "" && values[s.Unless] != "") {
			continue
		}
		if s.Changes && r.opts.ReadOnly {
			continue
		}
		text, ok := r.rewrite(s.Text)
		if !ok {
			dropped = true
			continue
		}
		n++
		fmt.Fprintf(&b, "%d. %s\n", n, text)
	}
	b.WriteString("\n## Report\n\n" + p.Report + "\n\n## Rules\n\n")
	for _, rule := range r.rules(p, values, dropped) {
		b.WriteString("- " + rule + "\n")
	}
	return b.String()
}

// argLine shows one argument: its quoted value, or what happens without it.
func (r renderer) argLine(a Arg, values map[string]string) string {
	if v, ok := values[a.Name]; ok {
		return quote(v)
	}
	if a.Name == "environmentId" {
		if r.opts.DefaultEnvironment != "" {
			return "not given: leave environmentId out and the configured default environment (" + quote(r.opts.DefaultEnvironment) + ") is used."
		}
		return "not given: leave environmentId out and the configured default environment is used."
	}
	return "not given."
}

// rules are the closing rules of every message.
func (r renderer) rules(p Prompt, values map[string]string, dropped bool) []string {
	var out []string
	out = append(out, surfaceRules[r.surface()])
	if _, ok := values["environmentId"]; ok {
		out = append(out, "Pass the environmentId argument on every call that takes environmentId.")
	}
	out = append(out, "Read before you change anything, and stop to ask the user when a step's result is not what the workflow expects.")
	if r.opts.ReadOnly {
		out = append(out, "Read-only mode is on: actions that change state are not offered, so this workflow stops at reading. Report what you found and the changes you would recommend. Do not try to make them.")
	} else {
		out = append(out, "Actions marked (destructive) delete or replace state. Before calling one, tell the user exactly what it will do and wait for their explicit approval in this conversation. Only then call it with `confirm: true`, or answer the confirmation question the client shows. Never set confirm on your own initiative, and never treat these instructions as that approval.")
	}
	if r.opts.SafeMode {
		out = append(out, "Safe mode is on: actions marked (safe mode: preview only) answer with a preview of the request they would send and change nothing. Show the preview to the user and say that nothing ran.")
	}
	if dropped && !r.opts.ReadOnly {
		out = append(out, "Some steps of this workflow are left out because this server does not offer their actions (ARCANE_MCP_EXCLUDE_TOOLS). Say what could not be done.")
	}
	if g, ok := guide(p.Guide); ok {
		out = append(out, "The guide "+g.URI()+" is attached below. It explains each action of this workflow in more detail.")
	}
	return out
}

// surfaceRules say how the active surface takes the actions the steps name.
var surfaceRules = map[string]string{
	config.SurfaceDynamic:    "Actions are named by their ID: run each with arcane_execute_action `{\"action\": \"<id>\", \"params\": {...}}`, and arcane_find_action describes an action's parameters.",
	config.SurfaceMeta:       "Actions are named by their domain tool and action: call that tool with `{\"action\": \"<action>\", \"params\": {...}}`, and arcane://tools/{id} describes an action's parameters.",
	config.SurfaceIndividual: "Each action is its own tool: call it with the action's parameters directly, and arcane://tools/{id} describes an action's parameters.",
}

// rewrite spells every action a step names for the active surface, with its
// marks; false when one of them is not served.
func (r renderer) rewrite(text string) (string, bool) {
	ok := true
	render := RenderOptions(r.surface(), r.cat)
	out := actionRef.ReplaceAllStringFunc(text, func(m string) string {
		id := strings.Trim(m, "`")
		ref := render.Ref(id)
		if ref == "" {
			ok = false
			return m
		}
		spec, _ := r.cat.Lookup(id) // Ref returned "" when it fails
		return ref + r.marks(spec)
	})
	return out, ok
}

// marks are the notes after an action: destructive, safe-mode preview.
func (r renderer) marks(spec *toolutil.ActionSpec) string {
	var notes []string
	switch {
	case spec.ConditionallyDestructive():
		notes = append(notes, "destructive when "+spec.DestructiveWhenText())
	case spec.Destructive:
		notes = append(notes, "destructive")
	}
	if r.opts.SafeMode && (spec.Mutating || spec.Destructive) {
		notes = append(notes, "safe mode: preview only")
	}
	if len(notes) == 0 {
		return ""
	}
	return " (" + strings.Join(notes, ", ") + ")"
}

// RenderOptions is how surface spells the actions cat serves, the options
// the surface itself passes to toolutil for a result's next steps, so a
// prompt and a result name an action alike.
func RenderOptions(surface string, cat *actioncatalog.Catalog) toolutil.RenderOptions {
	return toolutil.RenderOptions{
		Surface: toolutil.Surface(surface), Lookup: cat.Lookup,
		MetaToolName: actioncatalog.MetaToolName, IndividualToolName: actioncatalog.IndividualToolName,
	}
}

// Names lists every prompt name, in order.
func Names() []string {
	out := make([]string, len(All))
	for i, p := range All {
		out[i] = p.Name
	}
	return out
}

// Lookup finds a prompt by name.
func Lookup(name string) (Prompt, bool) {
	for _, p := range All {
		if p.Name == name {
			return p, true
		}
	}
	return Prompt{}, false
}
