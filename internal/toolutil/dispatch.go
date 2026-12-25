// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// Policy is the server-wide execution policy shared by every surface. Its
// zero value is the default: elicitation on, audit log on, the default
// deadlines.
type Policy struct {
	// SafeMode answers mutating calls with a preview instead of running them.
	SafeMode bool
	// DisableElicitation never asks the user through MCP elicitation: a
	// destructive call without confirm is refused even when the client could
	// ask (ARCANE_MCP_ELICITATION=off).
	DisableElicitation bool
	// ElicitTimeout bounds the wait for the user's answer to a confirmation
	// question; zero means DefaultElicitTimeout.
	ElicitTimeout time.Duration
	// ActionTimeout bounds one action's execution, streams and downloads
	// included; zero means DefaultActionTimeout (ARCANE_MCP_ACTION_TIMEOUT).
	ActionTimeout time.Duration
	// Audit configures the per-call audit log.
	Audit AuditOptions
	// NoOutputSchemas declares no output schema on any tool,
	// arcane_find_action's own included, and leaves results as Arcane
	// sent them (ARCANE_MCP_OUTPUT_SCHEMAS=off). By
	// default every tool declares one and every result is made to fit it
	// (D33, D59).
	NoOutputSchemas bool
}

// DefaultActionTimeout bounds an action when Policy.ActionTimeout is zero.
// Non-streaming Arcane requests have their own, shorter per-request timeout
// (ARCANE_MCP_TIMEOUT); this one catches what that does not cover: streamed
// progress (image pulls, builds, project up/redeploy), downloads and
// handlers that make several requests.
const DefaultActionTimeout = 30 * time.Minute

func (p Policy) actionTimeout() time.Duration {
	if p.ActionTimeout > 0 {
		return p.ActionTimeout
	}
	return DefaultActionTimeout
}

// Call is one invocation of an action, whatever surface it arrived through.
type Call struct {
	Spec    *ActionSpec
	Args    map[string]any
	Confirm bool
	// ListActionFor suggests a list action for not-found hints; optional.
	ListActionFor func(domain string) string
	// Render says how the calling surface spells actions in the result
	// text; its Surface is also the one the audit log records.
	Render RenderOptions
	// Request is the MCP request, used to ask the user to confirm a
	// destructive action (elicitation) and to name the tool in the audit
	// log; nil disables both.
	Request *mcp.CallToolRequest
}

// Dispatch runs a call with the shared rules, in this order: refusal of an
// action newer than the instance's known Arcane release (ActionSpec.Since,
// D49; an unknown version passes), argument validation (the input schema,
// then no dot segment in a path argument, D51, then, for an action that
// changes something, no marker this server writes in place of a hidden value,
// see markedArgument), the judgement of whether the call is destructive (its
// arguments, and for an action with a ConfirmCheck a read of Arcane, see
// judge, which fails the call when that read fails as the action would),
// confirmation of a destructive call (asking the user through
// elicitation when the client can and safe mode is off), safe-mode preview,
// execution under the action deadline, and a successful result made to fit
// the action's output schema (conformResult).
// Every call leaves one audit record. Failures, and safe-mode previews, are
// returned as tool results with IsError set, never as protocol errors, so
// the model sees the reason and can correct its call.
func Dispatch(ctx context.Context, deps *Deps, policy Policy, call Call) *mcp.CallToolResult {
	rec := &auditRecord{start: time.Now(), call: &call}
	finished := false
	defer func() {
		// A panic (in a handler, possibly after Arcane already acted) still
		// leaves its record, and goes on to the server's recovery.
		if !finished {
			rec.outcome = OutcomePanic
		}
		policy.Audit.record(ctx, rec)
	}()
	res := dispatch(ctx, deps, policy, call, rec)
	finished = true
	return res
}

func dispatch(ctx context.Context, deps *Deps, policy Policy, call Call, rec *auditRecord) *mcp.CallToolResult {
	spec := call.Spec
	args := call.Args
	if args == nil {
		args = map[string]any{}
	}
	rec.args = args
	if msg := sinceRefusal(ctx, deps, spec); msg != "" {
		rec.refuse(ReasonOlderArcane)
		return ErrorResult(msg)
	}
	if msg := argsRefusal(spec, args); msg != "" {
		rec.refuse(ReasonInvalidArgs)
		return ErrorResult(msg)
	}
	j, judged := judge(ctx, deps, policy, call, args)
	if j.err != nil {
		rec.fail(j.err, false)
		return ErrorResult(describeFailure(ctx, deps, call, args, fmt.Errorf(readFirst, j.err)))
	}
	if judged && spec.ConditionallyDestructive() {
		rec.destructive = &j.destructive
	}
	if j.destructive || !judged {
		// An unjudged call always comes with confirm: true.
		if call.Confirm {
			rec.confirmation = ConfirmedByFlag
		} else if res, proceed := confirm(ctx, deps, policy, call, args, j, rec); !proceed {
			return res
		}
	}
	if policy.SafeMode && spec.Mutating {
		rec.outcome = OutcomePreviewed
		rec.confirmation = "" // nothing ran
		return previewResult(deps, spec, args, j)
	}
	return run(ctx, deps, policy, call, args, rec)
}

// argsRefusal validates the arguments of a call, in the order Dispatch
// gives: it is why they are refused, or "".
func argsRefusal(spec *ActionSpec, args map[string]any) string {
	if err := spec.ValidateArgs(args); err != nil {
		return err.Error()
	}
	if err := spec.PathArgsError(args); err != nil {
		return fmt.Sprintf("invalid params for %s: %v. %s", spec.ID, err, spec.ParamsHint())
	}
	if err := EnvironmentArgError(args); err != nil {
		return fmt.Sprintf("invalid params for %s: %v.", spec.ID, err)
	}
	if spec.ArgsCheck != nil {
		if err := spec.ArgsCheck(args); err != nil {
			return fmt.Sprintf("invalid params for %s: %v.", spec.ID, err)
		}
	}
	if spec.Mutating {
		if name := markedArgument(args); name != "" {
			return "invalid params for " + spec.ID + ": " + name + markedArgumentRefusal
		}
	}
	return ""
}

// confirm decides a destructive call that came without confirm: true. It
// returns the answer to send and false, or nil and true when the user
// accepted through elicitation.
func confirm(ctx context.Context, deps *Deps, policy Policy, call Call, args map[string]any, j judgement, rec *auditRecord) (*mcp.CallToolResult, bool) {
	spec := call.Spec
	// Safe mode never asks: it answers as it always has, and a preview is
	// not worth interrupting the user for.
	if policy.SafeMode || policy.DisableElicitation {
		rec.refuse(ReasonNeedsConfirmation)
		return confirmRequired(spec, args, j, ""), false
	}
	ans := askUser(ctx, deps, policy, call, args, j)
	switch ans.kind {
	case answerAccepted:
		rec.confirmation = ConfirmedByUser
		return nil, true
	case answerDeclined, answerCancelled:
		rec.outcome = OutcomeDeclined
		rec.reason = answerDecline
		if ans.kind == answerCancelled {
			rec.reason = answerCancel
		}
		return declinedResult(spec, rec.reason), false
	case answerPending:
		rec.outcome = OutcomePending
		return ans.pending, false
	case answerFailed:
		rec.refuse(ReasonElicitationFailed)
		rec.detail = ans.err.Error()
		return confirmRequired(spec, args, j, ans.failure()), false
	default: // answerUnsupported
		rec.refuse(ReasonNeedsConfirmation)
		return confirmRequired(spec, args, j, ""), false
	}
}

// confirmRequired is the refusal of a destructive call without confirm;
// note, when set, says why the user could not be asked.
func confirmRequired(spec *ActionSpec, args map[string]any, j judgement, note string) *mcp.CallToolResult {
	what := "is destructive"
	switch when := spec.metDestructiveWhenText(args); {
	case when != "":
		what = "is destructive when " + when + ", as in this call"
	case j.finding.Unsure:
		what = "may be destructive in this call"
	case j.finding.asks():
		what = "is destructive in this call"
	}
	msg := fmt.Sprintf(
		"%s %s (%s). Nothing was done. Repeat the call with confirm: true once the user has approved it.",
		spec.ID, what, spec.Title,
	)
	if cn := j.confirmNote(spec, args); cn != "" {
		msg += " " + cn
	}
	if note != "" {
		msg += " " + note
	}
	return ErrorResult(msg)
}

// run executes the action under the action deadline.
func run(ctx context.Context, deps *Deps, policy Policy, call Call, args map[string]any, rec *auditRecord) *mcp.CallToolResult {
	spec := call.Spec
	timeout := policy.actionTimeout()
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := spec.Run(runCtx, deps, args)
	if err != nil {
		actionDeadline := errors.Is(runCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil
		rec.fail(err, actionDeadline)
		if actionDeadline {
			return ErrorResult(fmt.Sprintf(
				"%s did not finish within the action deadline (%s, ARCANE_MCP_ACTION_TIMEOUT). It was cancelled. Arcane may still complete work it had already started: check its state before retrying. Cause: %v",
				spec.ID, timeout, err,
			))
		}
		return ErrorResult(describeFailure(ctx, deps, call, args, err))
	}
	rec.outcome = OutcomeOK
	opts := call.Render
	opts.SafeMode = policy.SafeMode
	out := Finish(spec, res, opts)
	conformResult(ctx, spec, policy, opts.Surface, out)
	return withResourceLink(out, spec, deps, args)
}

// describeFailure is the message of a call that failed with err, with the
// next steps the call's surface and credential allow.
func describeFailure(ctx context.Context, deps *Deps, call Call, args map[string]any, err error) string {
	spec := call.Spec
	return DescribeErrorWith(spec, err, ErrorHints{
		ListActionFor: call.ListActionFor, Render: call.Render, Credential: credentialOf(deps), Args: args,
	}) + sinceHint(ctx, deps, spec, err) + majorHint(ctx, deps, err)
}

// ToolResult converts a Result into an MCP tool result.
func ToolResult(spec *ActionSpec, res *Result) *mcp.CallToolResult {
	return Finish(spec, res, RenderOptions{})
}

// ErrorResult is a tool-level error the model can read and act on.
func ErrorResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}
}

// DescribeError turns an error into a message with a next step, for a
// server whose Arcane credential is the operator's (ARCANE_API_KEY or the
// configured login), naming actions by canonical ID.
func DescribeError(spec *ActionSpec, err error, listFor func(string) string) string {
	return DescribeErrorWith(spec, err, ErrorHints{ListActionFor: listFor})
}

// ErrorHints is what DescribeErrorWith knows about the caller beyond the
// error itself.
type ErrorHints struct {
	// ListActionFor suggests a list action for not-found hints; optional.
	ListActionFor func(domain string) string
	// Render spells the actions a hint suggests for the calling surface and
	// drops those the server does not serve; the zero value names every
	// action by canonical ID.
	Render RenderOptions
	// Credential is where the server's Arcane credential comes from: a 401
	// hint names the credential actually sent (D19).
	Credential CredentialSource
	// Args are the call's arguments: when an argument chooses the
	// permission Arcane checks (Access.Argument), a 403 hint names the
	// permission of the value passed.
	Args map[string]any
}

// destinationRefusedHint follows a request the destination guard of HTTP
// endpoint mode refused (D56): the Arcane URL resolved to an address the
// server does not connect to, so nothing reached it.
const destinationRefusedHint = "\nHint: this server declined to connect to the address your Arcane URL resolved to, so nothing was sent. The server's operator decides which networks a client's Arcane may be on (ARCANE_MCP_HTTP_ARCANE_NETWORKS)."

// DescribeErrorWith turns an error into a message with a next step.
func DescribeErrorWith(spec *ActionSpec, err error, h ErrorHints) string {
	var b strings.Builder
	text := err.Error()
	if arcane.StatusOf(err) != 0 {
		// Arcane's answer can quote the caller's URL. The error of a request
		// that got none stays whole: it names Arcane's own URL, whose port
		// and an "@" in the path would read as a login.
		text = hideURLLogins(text)
	}
	fmt.Fprintf(&b, "%s failed: %s", spec.ID, text)
	if errors.Is(err, arcane.ErrDotSegment) {
		b.WriteString("\nHint: correct the argument the request path is built from and repeat the call.")
		return b.String()
	}
	if errors.Is(err, arcane.ErrDestinationRefused) {
		b.WriteString(destinationRefusedHint)
		return b.String()
	}
	var ae *arcane.APIError
	if !errors.As(err, &ae) {
		b.WriteString(notReachedHint(err, h.Credential))
		return b.String()
	}
	if hint := unreachableHint(spec, ae, h.Render); hint != "" {
		// Arcane answers 404, 500, 502 or 503 when it cannot reach the
		// environment's Docker daemon or agent; on a 404 the resource may
		// well exist, so the not-found hint would mislead.
		b.WriteString(hint)
		return b.String()
	}
	switch ae.Status {
	case http.StatusUnauthorized:
		// A refusal of what the caller passed (ArgumentRefusals) is not a
		// credential failure: the credentials passed before Arcane judged it.
		hint := spec.argumentRefusalHint(ae)
		if hint == "" {
			hint = unauthorizedHint(spec, h.Credential)
		}
		b.WriteString(hint)
	case http.StatusForbidden:
		b.WriteString(forbiddenHint(spec, ae, h))
	case http.StatusNotFound:
		b.WriteString(notFoundHint(spec, ae, h))
	case http.StatusUnprocessableEntity, http.StatusBadRequest:
		b.WriteString(fieldErrorLines(spec, ae.Errors))
		b.WriteString("\n")
		b.WriteString(spec.ParamsHint())
	case http.StatusServiceUnavailable:
		b.WriteString(pluginCheckHint(ae, h.Render))
	}
	return b.String()
}

// pluginCheckFailed is the whole detail of Arcane's 503 when an installed
// plugin that checks calls before they run could not do so: the check failed
// or did not end in time, or it answered a request body Arcane cannot use
// (internal/plugin/actions.go registerActionHooks at v3.5.0). Its group is
// the plugin's ID, of the characters Arcane allows one (types/plugin
// ValidID).
var pluginCheckFailed = regexp.MustCompile(`^plugin (?:check failed|returned an invalid body): ([a-z0-9][a-z0-9_-]{0,63})$`)

// pluginCheckHint is the next step after a 503 that is a plugin's failed
// check (pluginCheckFailed), or "" when it is not one. Arcane runs the
// check before the action, so nothing was done.
func pluginCheckHint(ae *arcane.APIError, render RenderOptions) string {
	m := pluginCheckFailed.FindStringSubmatch(strings.TrimSpace(ae.Detail))
	if m == nil {
		return ""
	}
	hint := "\nHint: the Arcane plugin " + m[1] + " checks this action before it runs, and its check did not work, so Arcane ran nothing. The arguments and the credential are not the cause. Retry once in case the failure was temporary. If it goes on, an Arcane administrator has to look at the plugin"
	if list := render.Ref("plugin.list"); list != "" {
		hint += " (" + list + " shows it)"
	}
	return hint + "."
}

// environmentNotFound are Arcane v3.2.1's whole answers when the
// environment ID of a call matches no environment: the environment
// proxy's 404 envelope (internal/middleware/environment.go:151, on every
// /environments/{id}/... route) and the environment handlers' own 404
// (environment/handler.go:409, 602, 735, 848) say "Environment not found",
// and ErrEnvironmentNotFound (environment/service.go:200) and the proxy's
// target lookup (environment/children/proxy/service.go:88) "environment not
// found", wrapped by the latter as "failed to get environment: ...".
var environmentNotFound = []string{"environment not found", "failed to get environment: environment not found"}

// notFoundHint is the next step after a 404. When Arcane's answer says the
// environment does not exist, the IDs to look up are environment IDs
// (environment.list), whatever the action's domain: event.wait_changes
// must not send the caller to event.list. Otherwise it is the action's own
// domain's list. Only a whole title, detail, message or error message
// counts, so a value the caller passed and Arcane echoes back ("No such
// container: environment not found") is not taken for it.
func notFoundHint(spec *ActionSpec, ae *arcane.APIError, h ErrorHints) string {
	if environmentMissing(ae) {
		hint := "\nHint: the environment does not exist"
		if h.ListActionFor != nil {
			if l := h.ListActionFor("environment"); l != "" && l != spec.ID {
				hint += ". Use " + l + " to find valid environment IDs"
			}
		}
		return hint + "."
	}
	hint := "\nHint: the referenced resource does not exist"
	if h.ListActionFor != nil {
		if l := h.ListActionFor(spec.Domain); l != "" && l != spec.ID {
			hint += ". Use " + l + " to find valid IDs"
		}
	}
	return hint + "."
}

// environmentMissing reports a 404 whose answer is one of
// environmentNotFound (saysWhole).
func environmentMissing(ae *arcane.APIError) bool {
	return saysWhole(ae, environmentNotFound)
}

// saysWhole reports an answer whose title, detail, message or one of its
// errors' messages is one of whole (lower case), compared trimmed and
// case-folded, so that a value Arcane echoes inside a longer text does not
// count.
func saysWhole(ae *arcane.APIError, whole []string) bool {
	texts := []string{ae.Title, ae.Detail, ae.Message}
	for _, d := range ae.Errors {
		texts = append(texts, d.Message)
	}
	for _, t := range texts {
		if slices.Contains(whole, strings.ToLower(strings.TrimSpace(t))) {
			return true
		}
	}
	return false
}

// forbiddenHint is the next step after a 403: what the action needs in
// Arcane (Access.ForbiddenHint), or, for a spec built outside the
// catalog, the generic hint. Arcane also answers 403 for refusals that are
// not about access (a static API key, a built-in role, a path outside a
// build workspace), so the hint says the credential was refused only when
// Arcane's words say so (accessRefusal), and otherwise what the action
// needs should the reason be access. A 403 of the Docker daemon
// (dockerRefusal) is never about the credential's access.
func forbiddenHint(spec *ActionSpec, ae *arcane.APIError, h ErrorHints) string {
	if hint := dockerRefusal(ae); hint != "" {
		return hint
	}
	render := h.Render
	opening := "\nHint: Arcane gives its reason above. If the reason is access, "
	if accessRefusal(ae) {
		opening = "\nHint: Arcane refused this credential's access: "
	}
	// ForValue keeps an access without an argument, or a value that is
	// none of its values, as it is.
	access := spec.Access
	if v, ok := h.Args[access.Argument].(string); ok {
		access = access.ForValue(v)
	}
	if need := access.ForbiddenHint(spec.ID, render.Ref); need != "" {
		return opening + need
	}
	return opening + "the credential lacks the permission this action needs. An Arcane administrator can grant it through role assignments" + inParens(render.Ref(GrantAction)) + "."
}

// dockerRefusedHint follows a 403 that is the Docker daemon's (or that of a
// proxy in front of its socket, whose answers the Docker client words the
// same way) and gives a reason.
const dockerRefusedHint = "\nHint: Docker refused this, not Arcane: the reason above is the Docker daemon's own, or that of a proxy in front of its socket. This credential's Arcane permissions are not the cause, so change what the reason names before repeating the call."

// dockerSilentHint follows a 403 of the same origin whose reason the Docker
// client did not pass on: its own words, about the API version, are a guess.
const dockerSilentHint = "\nHint: Docker refused this, not Arcane, and the text above gives no reason: a proxy in front of the Docker socket that does not allow this call can answer so. This credential's Arcane permissions are not the cause, so have whoever runs that Docker host look at what its socket allows before repeating the call."

// The words the Docker client (github.com/moby/moby/client v0.6.4
// request.go, checkResponseErr) gives an answer that is an error, compared
// in lower case: dockerAnswer opens the error when the answer had a body it
// could read, and dockerSilent ends it, without that opening, when the body
// was empty (as for every HEAD request) or over 1 MiB.
const (
	dockerAnswer = "error response from daemon: "
	dockerSilent = "check if the server supports the requested api version"
)

// dockerRefusal is the hint of a 403 that relays the refusal of the Docker
// daemon or of a proxy in front of its socket (a network in use or
// predefined, a container already connected, a call a socket proxy does not
// allow), or "" for any other 403.
func dockerRefusal(ae *arcane.APIError) string {
	texts := answerTexts(ae)
	says := func(words string) bool {
		return slices.ContainsFunc(texts, func(text string) bool { return strings.Contains(text, words) })
	}
	switch {
	case says(dockerAnswer):
		return dockerRefusedHint
	case says(dockerSilent):
		return dockerSilentHint
	}
	return ""
}

// answerTexts are the texts Arcane wrote about a failure, trimmed and in
// lower case: the problem's title, detail and errors and the
// {success:false} envelope's message, or the raw body when none of those
// parsed, since a body can echo the caller's own values.
func answerTexts(ae *arcane.APIError) []string {
	texts := []string{ae.Title, ae.Detail, ae.Message}
	for _, d := range ae.Errors {
		texts = append(texts, d.Message)
	}
	if strings.TrimSpace(strings.Join(texts, "")) == "" {
		texts = []string{ae.Body}
	}
	for i, t := range texts {
		texts[i] = strings.ToLower(strings.TrimSpace(t))
	}
	return texts
}

// accessPhrases are what Arcane (v3.0.1, as v2.17.3 before it) writes
// when it refuses a credential for what it holds, besides "permission
// denied" (see accessRefusal): "You don't have permission to perform this
// action on this environment" (the remote environment proxy), "you do not
// have permission to run this webhook action", "swarm:join permission is
// required ...", "insufficient permissions", "insufficient privilege to
// modify this user". Matched without case.
var accessPhrases = []string{"have permission", "permission is required", "insufficient permission", "privilege"}

// requiresPermission matches "... requires the environments:pair
// permission for that environment" (v3's enrollment token reveal, as
// v2.17.3's GitOps handler wrote "requires the gitops:backup permission").
var requiresPermission = regexp.MustCompile(`requires the \S+ permission`)

// deniedPermission matches "permission denied" followed by ":" or ending
// the text (accessRefusal).
var deniedPermission = regexp.MustCompile(`permission denied(:|$)`)

// notAccess are Arcane's 403s that hold an access phrase without being an
// access refusal: "permission denied: unknown upload kind <kind>"
// (internal/upload/handler.go), a kind arcane-mcp never sends, and
// "permission denied: <kind> uploads cannot be downloaded"
// (internal/upload/handler.go:172 in v3.2.1), the download of a session
// whose kind is not project-archive, refused whatever the caller holds.
var notAccess = []string{"unknown upload kind", "uploads cannot be downloaded"}

// accessRefusal reports whether Arcane's words for a 403 say the
// credential lacks a permission: in the problem's title, detail and
// errors, or the {success:false} envelope's message, or the raw body when
// none of those parsed. "permission denied" counts only followed by ":" or
// ending its text, as Arcane's middleware writes it ("permission denied:
// <permission>", "permission denied: global admin required",
// internal/middleware/role.go) and its upload handler (a bare "permission
// denied"): the operating system's "permission denied" that Arcane relays
// as 403 when a host directory is not writable ("mkdir ...: permission
// denied (projects directory X must be writable by uid N)",
// pkg/projects/fs_util.go) is not about the credential.
func accessRefusal(ae *arcane.APIError) bool {
	for _, text := range answerTexts(ae) {
		if containsAny(text, notAccess) {
			return false
		}
		if containsAny(text, accessPhrases) || requiresPermission.MatchString(text) || deniedPermission.MatchString(text) {
			return true
		}
	}
	return false
}

// daemonUnreachable are the words Arcane v2.16.1 and its Docker client
// (github.com/moby/moby/client v0.6.2) use when the environment's Docker
// daemon cannot be reached. Arcane wraps a client it cannot get in "failed
// to connect to Docker" (internal/docker/service.go callAPI and every
// service; "Failed to connect to Docker" in internal/system/handler.go)
// around "failed to create Docker client" and "failed to negotiate Docker
// API version" (internal/docker/service.go GetClient and
// detectDockerAPIVersion). Once a client is cached, the client's own words
// come through: "Cannot connect to the Docker daemon" (client errors.go
// connectionFailed), "failed to connect to the docker API at" and
// "permission denied while trying to connect to the docker API at"
// (client request.go). environment.test on the local environment says
// "docker ping failed" (internal/environment/children/health/service.go),
// and since v3.4.2 (#5555), on an agent whose health check answers 503,
// 503 "agent reported that its Docker daemon is not responsive"
// (health/service.go:62-63). Matched without case.
var daemonUnreachable = []string{
	"failed to connect to docker",
	"cannot connect to the docker daemon",
	"failed to connect to the docker api",
	"permission denied while trying to connect to the docker api",
	"failed to create docker client",
	"failed to negotiate docker api version",
	"docker ping failed",
	"docker daemon is not responsive",
}

// agentUnreachable are Arcane v3's words when a remote environment's agent
// cannot be reached (v3.1.1): the environment proxy answers 503 "Agent is
// not connected" without a tunnel (internal/middleware/environment.go:162,
// and pkg/agent's ErrEnvironmentUnavailable elsewhere), 502 or 504 "Proxy
// request failed: ..." when the tunnel request fails (environment.go:251),
// environment.tunnel_restart 409 "Failed to restart agent tunnel: agent
// tunnel is not connected" (internal/environment/service.go:205 through
// handler.go RestartTunnel, see agentTunnelConflict), and environment.test
// "health check failed: ..." when the probe through an open tunnel gets no
// answer in time (environment/children/health/service.go:52, a prefix only
// that remote probe writes): 500 with it in errors up to v3.4.1, 503 with
// it in detail since v3.4.2 (#5555, environment/handler.go:519-524), where
// "agent is not connected" is the detail of a 503 too.
// agentNotResponding are the words of a tunnel that is up but whose agent
// stopped renewing its readiness lease, where asking the agent to reconnect
// may help: up to v3.2.0 the proxy's 503 said "Agent is not responding",
// pkg/agent's ErrAgentNotResponding still says it, and since v3.2.1 the
// proxy's 503 says "Agent is connected, but its readiness check is not
// responding (its Docker daemon may be down or slow)"
// (internal/middleware/environment.go:167).
var agentUnreachable = []string{
	"agent is not connected",
	"agent tunnel is not connected",
	"proxy request failed",
	"health check failed:",
}

var agentNotResponding = []string{"agent is not responding", "readiness check is not responding"}

// agentTunnelConflict is environment.tunnel_restart's 409 when the
// environment has no agent tunnel to restart (Arcane v3.1.1
// internal/environment/handler.go RestartTunnel around service.go's
// ErrAgentTunnelNotConnected). It is the only 409 about reachability, and it
// counts only as the whole detail: any other conflict is about the request,
// and its detail can echo the caller's own values (a name taken).
const agentTunnelConflict = "failed to restart agent tunnel: agent tunnel is not connected"

// unreachableStatus are the statuses Arcane answers with when it cannot
// reach an environment's Docker daemon or agent: 404 (the get handlers
// answer it for any error), 500, 502 and 504 (the environment proxy) and 503
// (the proxy without a tunnel, internal/system/handler.go). Any other status
// is about the request (a 409 counts only as agentTunnelConflict), and each
// needs Arcane's words besides.
var unreachableStatus = map[int]bool{
	http.StatusNotFound: true, http.StatusInternalServerError: true,
	http.StatusBadGateway: true, http.StatusServiceUnavailable: true, http.StatusGatewayTimeout: true,
}

// unreachableHint is the next step when Arcane could not reach the
// environment's Docker daemon or agent (unreachableOf), or "" when the error
// is not that.
func unreachableHint(spec *ActionSpec, ae *arcane.APIError, render RenderOptions) string {
	var what string
	switch unreachableOf(ae) {
	case agentStuck:
		what = "\nHint: Arcane could not reach this environment's agent: its tunnel is up but the agent stopped answering its readiness check (its Docker daemon may be down or slow), so this error says nothing about the resource itself."
		if spec.ID != "environment.tunnel_restart" {
			if restart := render.Ref("environment.tunnel_restart"); restart != "" {
				what += " " + restart + " closes the stuck tunnel so that the agent dials a new one."
			}
		}
	case agentOffline:
		what = "\nHint: Arcane could not reach this environment's agent (a remote environment whose agent is offline or not connected), so this error says nothing about the resource itself."
	case daemonDown:
		what = "\nHint: Arcane could not reach the Docker daemon of this environment, so this error does not mean the resource is missing."
	default:
		return ""
	}
	var test, get string
	if spec.ID != "environment.test" {
		test = render.Ref("environment.test")
	}
	if spec.ID != "environment.get" {
		get = render.Ref("environment.get")
	}
	switch {
	case test != "" && get != "":
		return what + " Check the environment with " + test + " (it probes the connection) and " + get + " (its status), and retry once it is reachable."
	case test != "":
		return what + " Check the environment with " + test + " (it probes the connection), and retry once it is reachable."
	case get != "":
		return what + " Check the environment's status with " + get + ", and retry once it is reachable."
	}
	return what + " Retry once the environment is reachable."
}

// unreachable is what Arcane could not reach, by its answer (unreachableOf).
type unreachable int

const (
	// reached: the answer is about the request, not about reaching the
	// environment.
	reached unreachable = iota
	// agentStuck: the agent's tunnel is up, but the agent stopped answering
	// its readiness check (agentNotResponding).
	agentStuck
	// agentOffline: the remote environment's agent is not connected
	// (agentUnreachable).
	agentOffline
	// daemonDown: the environment's Docker daemon cannot be reached
	// (daemonUnreachable).
	daemonDown
)

// unreachableOf tells an answer of Arcane that could not reach the
// environment's Docker daemon or agent by its status and words, looked for in
// what Arcane wrote about the failure: the problem's title, detail and errors
// (an unexpected error's cause), or the {success:false} envelope's message.
// The raw body counts only when none of those parsed, since a body can echo
// the caller's own values.
func unreachableOf(ae *arcane.APIError) unreachable {
	if ae.Status == http.StatusConflict {
		if !strings.EqualFold(strings.TrimSpace(ae.Detail), agentTunnelConflict) {
			return reached
		}
	} else if !unreachableStatus[ae.Status] {
		return reached
	}
	text := strings.Join(answerTexts(ae), " ")
	switch {
	case containsAny(text, agentNotResponding):
		return agentStuck
	case containsAny(text, agentUnreachable):
		return agentOffline
	case containsAny(text, daemonUnreachable):
		return daemonDown
	}
	return reached
}

func containsAny(text string, words []string) bool {
	for _, w := range words {
		if strings.Contains(text, w) {
			return true
		}
	}
	return false
}

// unauthorizedHint is the next step after a 401. It names the operator's
// credentials only when the request carried them: a route whose credential
// is a parameter (environment.pair, notification.dispatch) or a public route
// (auth.login, auth.refresh, oidc.*, passkey logins) was refused for what the
// caller passed, and checking ARCANE_API_KEY would lead nowhere.
func unauthorizedHint(spec *ActionSpec, source CredentialSource) string {
	op := spec.Operation
	rule := CredentialFor(op)
	if spec.Handler != nil && rule == PublicRoute {
		// A handler (auth.logout) decides itself what it sends.
		rule = OperatorCredential
	}
	switch rule {
	case ParameterCredential:
		params := strings.Join(credentialParams(op), ", ")
		return fmt.Sprintf("\nHint: Arcane refused the %s parameter (missing or not valid), which is this action's only credential: an environment's API key or access token, never ARCANE_API_KEY. Pass the key of the environment concerned.", params)
	case PublicRoute:
		if params := credentialParams(op); len(params) > 0 {
			return fmt.Sprintf("\nHint: this action does not send the server's credentials (ARCANE_API_KEY is not used). Arcane refused the %s parameter (missing, not valid or used up), the credential the caller passes. Check it, or obtain a fresh one.", strings.Join(params, ", "))
		}
		return "\nHint: this action does not send the server's credentials (ARCANE_API_KEY is not used). Arcane rejected the credentials passed in its parameters (username and password, token, code or challenge). Check them, or obtain fresh ones."
	}
	switch source {
	case CredentialClientHeader:
		return "\nHint: Arcane rejected the API key this client sent in its X-Arcane-API-Key header (the server's ARCANE_API_KEY is not used for it). Check that key: it may be revoked, expired, or from another Arcane."
	case CredentialClientBearer:
		return "\nHint: Arcane rejected the API key this client sent as its Authorization Bearer token (the server's ARCANE_API_KEY is not used for it). Check that key: it may be revoked, expired, or from another Arcane."
	case CredentialClientEndpoint:
		return "\nHint: Arcane rejected the API key this client sent with its Arcane URL (in X-Arcane-API-Key or as the Authorization Bearer). Check that key and the URL: the key may be revoked, expired, or from another Arcane."
	}
	return "\nHint: Arcane rejected the credentials. Check ARCANE_API_KEY (or ARCANE_USERNAME/ARCANE_PASSWORD)."
}

// CredentialSource says where the Arcane credential of a server's requests
// comes from, so a 401 hint names the credential actually sent (D19).
type CredentialSource string

// Credential sources.
const (
	// CredentialOperator is the server's own: ARCANE_API_KEY, or the
	// configured ARCANE_USERNAME/ARCANE_PASSWORD login (stdio, and HTTP
	// requests that carry no key of their own).
	CredentialOperator CredentialSource = ""
	// CredentialClientHeader is an HTTP client's own key, sent in its
	// X-Arcane-API-Key header.
	CredentialClientHeader CredentialSource = "header"
	// CredentialClientBearer is an HTTP client's own key, sent as its
	// Authorization Bearer token (ARCANE_MCP_HTTP_AUTH=apikey).
	CredentialClientBearer CredentialSource = "bearer"
	// CredentialClientEndpoint is an HTTP client's own key on the Arcane it
	// named, in HTTP endpoint mode (no ARCANE_URL, D56), sent in either
	// header.
	CredentialClientEndpoint CredentialSource = "endpoint"
)

// credentialOf is the credential source of deps (operator when unset).
func credentialOf(deps *Deps) CredentialSource {
	if deps == nil {
		return CredentialOperator
	}
	return deps.Credential
}
