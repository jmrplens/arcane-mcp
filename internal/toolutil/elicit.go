// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// DefaultElicitTimeout bounds the wait for the user's answer when
// Policy.ElicitTimeout is zero. A question left unanswered for longer falls
// back to the confirm: true refusal, so nothing runs.
const DefaultElicitTimeout = 5 * time.Minute

// confirmInputID is the key of the confirmation question in a multi
// round-trip input request (SEP-2322).
const confirmInputID = "arcane_confirm"

// mrtrProtocolVersion is the first MCP protocol version that forbids
// server-initiated elicitation/create while serving a call and expects the
// question in the result instead (multi round-trip requests, SEP-2322).
// Protocol versions are ISO dates, so string order is chronological.
const mrtrProtocolVersion = "2026-07-28"

// confirmStatePrefix versions the request state echoed by the client.
const confirmStatePrefix = "arcane-confirm/v2:"

// maxTargetParams bounds the parameters named in a confirmation question.
const maxTargetParams = 6

// maxTargetValue bounds one parameter value shown in a question.
const maxTargetValue = 80

// maxTargetBytes is the longest string shown as a value; a longer one is
// shown as its size.
const maxTargetBytes = 200

// maxObjectFields bounds the fields of an object argument shown.
const maxObjectFields = 4

// The user's answers to an elicitation, as the protocol names them.
const (
	answerAccept  = "accept"
	answerDecline = "decline"
	answerCancel  = "cancel"
)

type answerKind int

const (
	answerUnsupported answerKind = iota
	answerAccepted
	answerDeclined
	answerCancelled
	answerPending
	answerFailed
)

// answer is the outcome of asking the user to confirm a destructive action.
type answer struct {
	kind answerKind
	// pending is the input-required result of a multi round-trip question.
	pending *mcp.CallToolResult
	// err says why the question failed (answerFailed).
	err error
	// timeout is set when the question ran out of time.
	timeout time.Duration
}

// failure is the note added to the confirm refusal after a failed question.
func (a answer) failure() string {
	if a.timeout > 0 {
		return fmt.Sprintf("The user was asked to confirm it but did not answer within %s.", a.timeout)
	}
	return "Asking the user to confirm it failed, so it was not run."
}

// askUser asks the user to confirm call through MCP elicitation, when the
// client declared it can answer a form. Clients on protocol 2026-07-28 or
// later get the question in an input-required result and retry the call
// with the answer (SEP-2322); older ones get an elicitation/create request
// while the call waits, bounded by the elicitation timeout. An error or a
// timeout is answerFailed: the caller refuses, as without elicitation.
func askUser(ctx context.Context, deps *Deps, policy Policy, call Call, args map[string]any, j judgement) answer {
	req := call.Request
	if !canElicit(req) {
		return answer{kind: answerUnsupported}
	}
	params := confirmParams(deps, call.Spec, args, j)
	if roundTrip(req) {
		return roundTripAnswer(req, confirmState(deps, call.Spec, args), params)
	}
	if req.Session == nil {
		return answer{kind: answerUnsupported}
	}
	timeout := policy.ElicitTimeout
	if timeout <= 0 {
		timeout = DefaultElicitTimeout
	}
	ectx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := req.Session.Elicit(ectx, params)
	if err != nil {
		a := answer{kind: answerFailed, err: err}
		if errors.Is(ectx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
			a.timeout = timeout
		}
		return a
	}
	return answerOf(res)
}

// roundTrip reports whether the question goes in an input-required result
// (protocol 2026-07-28 and later) rather than an elicitation/create request.
// It follows the version the session negotiated, as the SDK does (go-sdk
// v1.9.0, #1266) when it decides whether to hand such a result to the client
// or fulfill it itself with elicitation/create: one the SDK fulfills would be
// asked outside the elicitation timeout, and outside ActionTimeout too
// (dispatch applies that inside the handler), so the call would wait until
// the client answered or cancelled. Following the same version, the server
// never leaves a question to the SDK: either the client gets the
// input-required result, or the server asks itself, within the timeout.
//
// The initialize handshake never negotiates 2026-07-28 (the new protocol
// deprecates it), whatever version the client asked for, so a session that
// ran it is asked here even when its calls claim 2026-07-28 in _meta
// (negotiatedVersion, RecordInitialize). The call must also declare 2026-07-28
// or later itself: a call that declares nothing on a session that speaks the
// new protocol is asked with elicitation/create, which the SDK refuses on
// such a session, so it fails into the confirm: true refusal. A request with
// no session (none comes from the SDK) follows what the call declares.
func roundTrip(req *mcp.CallToolRequest) bool {
	if declaredVersion(req) < mrtrProtocolVersion {
		return false
	}
	if req.Session == nil {
		return true
	}
	return negotiatedVersion(req.Session) >= mrtrProtocolVersion
}

// declaredVersion is the protocol version a call declares in its _meta
// (SEP-2575), or "" when it declares none.
func declaredVersion(req *mcp.CallToolRequest) string {
	if req.Params == nil {
		return ""
	}
	v, _ := req.Params.Meta[mcp.MetaKeyProtocolVersion].(string)
	return v
}

// canElicit reports whether the client declared form elicitation. A client
// declaring only URL elicitation cannot show a confirmation form; one
// declaring neither mode supports forms (the SDK's backward compatibility).
func canElicit(req *mcp.CallToolRequest) bool {
	if req == nil {
		return false
	}
	caps := req.ClientCapabilities()
	if caps == nil || caps.Elicitation == nil {
		return false
	}
	e := caps.Elicitation
	return e.Form != nil || e.URL == nil
}

// answersQuestion reports a call that brings the user's answer (accept,
// decline or cancel) to the question this server asked in a result about
// that very call (the request state says so). confirm then honors it: a
// ConfirmCheck that read again could find the call ordinary by now, and a
// call the user declined would run. An answer to another call, or one that
// is none of the three, does not count, so the check reads as if there were
// none, and a refusal says what it found.
func answersQuestion(deps *Deps, policy Policy, call Call, args map[string]any) bool {
	req := call.Request
	if policy.SafeMode || policy.DisableElicitation || !canElicit(req) || !roundTrip(req) {
		return false
	}
	res, _ := req.Params.InputResponses[confirmInputID].(*mcp.ElicitResult)
	return res != nil && answerOf(res).kind != answerFailed &&
		req.Params.RequestState == confirmState(deps, call.Spec, args)
}

// roundTripAnswer reads the answer a retried call carries, or returns the
// input-required result that asks the question. The answer counts only for
// the call it was asked for: the request state binds it to the action and
// its arguments. Forging an accept gains nothing over sending confirm: true,
// which a client can always do.
func roundTripAnswer(req *mcp.CallToolRequest, state string, params *mcp.ElicitParams) answer {
	raw, answered := req.Params.InputResponses[confirmInputID]
	if !answered {
		return answer{kind: answerPending, pending: &mcp.CallToolResult{
			InputRequests: mcp.InputRequestMap{confirmInputID: params},
			RequestState:  state,
		}}
	}
	if req.Params.RequestState != state {
		return answer{kind: answerFailed, err: errors.New("the confirmation answer belongs to another call, or another server process asked for it (request state mismatch)")}
	}
	res, ok := raw.(*mcp.ElicitResult)
	if !ok || res == nil {
		return answer{kind: answerFailed, err: fmt.Errorf("the confirmation answer is a %T, not an elicitation result", raw)}
	}
	return answerOf(res)
}

func answerOf(res *mcp.ElicitResult) answer {
	switch res.Action {
	case answerAccept:
		return answer{kind: answerAccepted}
	case answerDecline:
		return answer{kind: answerDeclined}
	case answerCancel:
		return answer{kind: answerCancelled}
	default:
		return answer{kind: answerFailed, err: fmt.Errorf("unknown elicitation action %q", res.Action)}
	}
}

// confirmState is the request state of a multi round-trip question: a keyed
// digest (HMAC) of the action and its arguments. The arguments can hold a
// password that the question hides, and with a plain digest whoever sees the
// result alone could test guesses of it.
func confirmState(deps *Deps, spec *ActionSpec, args map[string]any) string {
	// The arguments passed schema validation, which round-trips them
	// through JSON, so they marshal; map keys marshal sorted.
	data, _ := json.Marshal(args) //nolint:errchkjson // see above
	mac := hmac.New(sha256.New, confirmKey(deps))
	_, _ = mac.Write(append([]byte(spec.ID+"\x00"), data...))
	return confirmStatePrefix + hex.EncodeToString(mac.Sum(nil)[:16])
}

// confirmKey is the key of confirmState. Over stateless HTTP the retry may
// reach another replica, so it comes from the API key when Arcane generated
// that. A login or a static API key can be weak, and a state made from one
// would let clients test guesses of it: the key then also needs this
// process's random one, and the answer to a question another process asked is
// refused. It still differs by credential and instance, so an answer is good
// only for those it was asked for, and it is the same again when an idle
// client's server is reclaimed and rebuilt while its question is open.
func confirmKey(deps *Deps) []byte {
	if deps == nil || deps.Client == nil {
		return fingerprintKey
	}
	if key := deps.Client.ConfirmKey(); key != nil {
		return key
	}
	return deps.Client.ProcessConfirmKey(fingerprintKey)
}

// confirmParams is the confirmation question: the action, its target and
// what accepting means, with what the action's ConfirmCheck found. The form
// has no fields; the answer is accept, decline or cancel.
func confirmParams(deps *Deps, spec *ActionSpec, args map[string]any, j judgement) *mcp.ElicitParams {
	var b strings.Builder
	fmt.Fprintf(&b, "Run %s (%s)", spec.ID, strings.TrimSuffix(spec.Title, "."))
	if target := targetParams(deps, spec, args); target != "" {
		fmt.Fprintf(&b, " on %s", target)
	}
	if j.finding.Unsure {
		b.WriteString("? This may be destructive: it can delete or replace state in Arcane and may not be reversible.")
	} else {
		b.WriteString("? This is destructive: it deletes or replaces state in Arcane and may not be reversible.")
	}
	if note := j.confirmNote(spec, args); note != "" {
		b.WriteString(" " + note)
	}
	b.WriteString(" Accept to run it now, or decline to do nothing.")
	return &mcp.ElicitParams{
		Mode:            "form",
		Message:         b.String(),
		RequestedSchema: map[string]any{"type": "object", "properties": map[string]any{}},
	}
}

// targetParams names what a call acts on, so the user approves what will
// actually be sent: every argument, required ones first, then the
// environment (the default one when the call relies on it), then the rest,
// at most maxTargetParams with "+N more" for the others. Values are shown so
// they cannot rewrite the question or leak a credential: strings are folded
// onto one line, normalized, cut and quoted; file contents and other long
// strings are shown as their size; a URL loses its login and a webhook's its
// path and query too; values of credential-like arguments are hidden
// (booleans excepted: rotateManagerToken=true says what happens, not a
// secret), and so are those of environment variables, build arguments and
// request headers; objects list their fields and lists their length.
// An argument a met DestructiveWhen condition judges comes first, shown as
// null when it is null (an argument passed as null is otherwise left out,
// as one not passed), and an object's keys such a condition judges are
// always listed, first, so the user sees what made the call destructive.
func targetParams(deps *Deps, spec *ActionSpec, args map[string]any) string {
	required := RequiredParams(spec.InputSchema)
	met, metKeys := spec.metArguments(args)
	rank := func(name string) int {
		switch {
		case slices.Contains(met, name):
			return 0
		case slices.Contains(required, name):
			return 1
		case name == "environmentId":
			return 2
		}
		return 3
	}
	names := SortedKeys(args)
	if _, given := args["environmentId"]; !given {
		if env := defaultEnvironment(deps, spec); env != "" {
			names = append(names, "environmentId")
		}
	}
	slices.SortStableFunc(names, func(a, b string) int { return rank(a) - rank(b) })
	parts := make([]string, 0, len(names))
	for _, name := range names {
		v, given := args[name]
		switch {
		case !given: // the default environment
			parts = append(parts, "environmentId="+strconv.Quote(defaultEnvironment(deps, spec))+" (default)")
		case v == nil && slices.Contains(met, name):
			parts = append(parts, name+"=null")
		case v != nil:
			parts = append(parts, name+"="+describeArgument(name, v, metKeys[name]))
		}
	}
	if len(parts) > maxTargetParams {
		more := len(parts) - maxTargetParams
		parts = append(parts[:maxTargetParams], fmt.Sprintf("+%d more", more))
	}
	return strings.Join(parts, ", ")
}

// defaultEnvironment is the environment a call that leaves environmentId
// out runs against, or "" when the action has none to default: it takes no
// environmentId, or takes one that is only a filter or a body field
// (event.delete_all's query, which left out deletes every environment's
// events), which the server never fills in. Only an /agents/{id}/...
// binding marked EnvironmentDefault, or a hand-written action's optional
// environmentId, defaults (ServerDescribesEnvironment).
func defaultEnvironment(deps *Deps, spec *ActionSpec) string {
	if deps == nil || !spec.ServerDescribesEnvironment() {
		return ""
	}
	return deps.EnvironmentID
}

// describeArgument shows a top-level argument: an object lists its fields
// (one level only, first the keys in first), unless its name is a
// credential's, and without their values when they are variables or headers
// (contentName); any other value is shown by describeValue.
func describeArgument(name string, v any, first []string) string {
	if obj, ok := v.(map[string]any); ok && !secretName(name) {
		return describeObject(obj, first, contentName(name))
	}
	return describeValue(name, v)
}

// describeValue shows one value in a confirmation question: an object
// (inside an object) by its number of fields.
func describeValue(name string, v any) string {
	if b, ok := v.(bool); ok {
		return strconv.FormatBool(b)
	}
	if secretName(name) {
		return hiddenValue
	}
	switch t := v.(type) {
	case string:
		if contentName(name) || len(t) > maxTargetBytes {
			return sizeOf(t)
		}
		if webhookURLName(name) {
			t = hideWebhookURL(t)
		}
		return QuoteValue(t)
	case []any:
		return fmt.Sprintf("[%d items]", len(t))
	case map[string]any:
		return fmt.Sprintf("{%d fields}", len(t))
	case nil:
		return "null"
	case float64, int, int64:
		return scalarString(t)
	default:
		return QuoteValue(scalarString(t))
	}
}

// describeObject lists an object's fields: first the keys in first that it
// holds, all of them, then the others up to maxObjectFields in all. With
// namesOnly every value but null is hidden.
func describeObject(obj map[string]any, first []string, namesOnly bool) string {
	keys := SortedKeys(obj)
	slices.SortStableFunc(keys, func(a, b string) int {
		return boolRank(!slices.Contains(first, a)) - boolRank(!slices.Contains(first, b))
	})
	parts := make([]string, 0, min(len(keys), maxObjectFields)+1)
	for i, k := range keys {
		if i >= maxObjectFields && !slices.Contains(first, k) {
			parts = append(parts, fmt.Sprintf("+%d more", len(keys)-i))
			break
		}
		value := describeValue(k, obj[k])
		if namesOnly && obj[k] != nil {
			value = hiddenValue
		}
		parts = append(parts, quoteKey(k)+"="+value)
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

// boolRank orders false before true.
func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

// QuoteValue is a value folded onto one line, normalized, cut and quoted, so
// it reads as one value: no newline, terminal sequence, bidi override or
// invisible character can break out of it. A URL in it loses its login, and
// JSON in it what hideCredentials hides, before the cut, which could take
// the "@" that tells a login or the end of the JSON.
func QuoteValue(s string) string {
	s = hideInText(strings.Join(strings.Fields(NormalizeText(s)), " "))
	if r := []rune(s); len(r) > maxTargetValue {
		s = string(r[:maxTargetValue]) + "..."
	}
	return strconv.QuoteToGraphic(s)
}

// quoteKey shows an object key: as it is when it is a plain identifier,
// quoted otherwise (keys come from the caller too).
func quoteKey(k string) string {
	for _, r := range k {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' && r != '-' && r != '.' {
			return QuoteValue(k)
		}
	}
	if k == "" {
		return `""`
	}
	return k
}

// secretName reports an argument name that suggests a credential. A name
// ending in Id, Ids or Name identifies something (secretId, keyName) and is
// not one, nor is a Prefix (a variable provider's keyPrefix, which a
// confirmation must show) or a Verification (a Git repository's
// sshHostKeyVerification, a mode). Some names carry one without saying so: a
// bare "data" is a secret's value (podman_secret.create and update, a swarm
// secret's spec.Data), a "code" a recovery or sign-in code, "deviceCode" and
// "codeVerifier" what redeems a sign-in, encodedRegistryAuth a registry
// login, "refresh" and "secureRefresh" the refresh token of a browser's
// cookie, "oidcState" and "state" the two halves of a sign-in under way (no
// action takes a state to filter by). A schema's writeOnly mark is not read
// here: beside secrets, which these names cover, Arcane puts it on a group's
// members and an account's name, which the user must see.
func secretName(name string) bool {
	for _, suffix := range []string{"Id", "Ids", "ID", "Name", "Prefix", "Verification"} {
		if strings.HasSuffix(name, suffix) {
			return false
		}
	}
	n := strings.ToLower(name)
	if slices.Contains([]string{"data", "code", "devicecode", "codeverifier", "encodedregistryauth", "refresh", "securerefresh", "oidcstate", "state"}, n) {
		return true
	}
	for _, w := range []string{"password", "secret", "token", "key", "recovery", "credential", "passphrase"} {
		if strings.Contains(n, w) {
			return true
		}
	}
	return false
}

// contentName reports an argument that carries a file's contents
// (composeContent, envContent, overrideContent, a quadlet's content, a
// build's dockerfileInline) or a whole manifest (podman.kube_play and
// kube_down's yaml, a variable provider's definition) or named values that
// can hold credentials of their own: environment variables (a container's
// env and environment, a sync's preDeployEnv, a global variable's value), a
// build's buildArgs, request headers (a notification's customHeaders) and the
// Dockerfile instructions of container.commit (changes), whose ENV sets a
// variable.
func contentName(name string) bool {
	n := strings.ToLower(name)
	return strings.Contains(n, "content") || slices.Contains([]string{
		"yaml", "manifest", "definition", "env", "environment", "predeployenv", "value",
		"dockerfileinline", "buildargs", "headers", "customheaders", "changes",
	}, n)
}

// webhookURLName reports an argument that holds an incoming webhook's URL
// (a notification's webhookUrl). Whoever has the whole URL can post to it:
// its path or its query is the credential.
func webhookURLName(name string) bool {
	return strings.HasSuffix(strings.ToLower(name), "webhookurl")
}

// declinedResult tells the model the user said no. It is not an error: the
// call was handled as the user wanted.
func declinedResult(spec *ActionSpec, answer string) *mcp.CallToolResult {
	text := fmt.Sprintf("The user declined to run %s (%s) when asked to confirm it. Nothing was done. Do not retry it unless the user asks again.", spec.ID, spec.Title)
	if answer == answerCancel {
		text = fmt.Sprintf("The user dismissed the confirmation of %s (%s) without answering. Nothing was done. Ask the user before trying again.", spec.ID, spec.Title)
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
		StructuredContent: map[string]any{
			"action":       spec.ID,
			"executed":     false,
			"confirmation": answer,
		},
	}
}
