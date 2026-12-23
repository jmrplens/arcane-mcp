// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// AuditOptions configures the per-call audit log: one info record per tool
// call, with what was called and how it ended, never argument values.
type AuditOptions struct {
	// Disabled turns the audit log off (ARCANE_MCP_AUDIT_LOG=off).
	Disabled bool
	// ArgNames adds the names (never the values) of the arguments passed
	// (ARCANE_MCP_AUDIT_LOG_ARG_NAMES=on).
	ArgNames bool
	// KeyFingerprint identifies the Arcane API key the server acts with, in
	// HTTP mode where each client may bring its own (see KeyFingerprint).
	KeyFingerprint string
	// Logger receives the records; nil means slog.Default().
	Logger *slog.Logger
}

// Audit outcomes: how a call ended.
const (
	OutcomeOK        = "ok"
	OutcomeError     = "error"
	OutcomeRefused   = "refused"
	OutcomeDeclined  = "declined"
	OutcomePreviewed = "previewed"
	// OutcomePanic is a call whose execution panicked; the server's
	// recovery answers it.
	OutcomePanic = "panic"
	// OutcomePending is a confirmation question sent back in an
	// input-required result; the retried call leaves its own record.
	OutcomePending = "pending"
)

// Refusal reasons, a closed set so an operator can group by them.
const (
	ReasonInvalidArgs       = "invalid_args"
	ReasonNeedsConfirmation = "needs_confirmation"
	ReasonElicitationFailed = "elicitation_failed"
	ReasonUnknownAction     = "unknown_action"
	// ReasonReadOnly and ReasonExcluded refuse a call that names an action
	// the server knows but withholds: read-only mode, or
	// ARCANE_MCP_EXCLUDE_TOOLS.
	ReasonReadOnly     = "read_only"
	ReasonExcluded     = "excluded"
	ReasonBadArguments = "bad_arguments"
	// ReasonOlderArcane refuses a call to an action newer than the
	// release the instance runs (ActionSpec.Since, D49).
	ReasonOlderArcane = "older_arcane"
	// ReasonActionDeadline is an action ended by ARCANE_MCP_ACTION_TIMEOUT.
	ReasonActionDeadline = "action_deadline"
	// ReasonRequestTimeout is an Arcane request ended by its own timeout
	// (ARCANE_MCP_TIMEOUT) or another deadline inside the action.
	ReasonRequestTimeout = "request_timeout"
	// ReasonCancelled is a call the client cancelled.
	ReasonCancelled = "cancelled"
)

// How a destructive call that ran was confirmed.
const (
	ConfirmedByFlag = "flag"
	ConfirmedByUser = "user"
)

// fingerprintKey is the HMAC key of KeyFingerprint, drawn once per
// process.
var fingerprintKey = func() []byte {
	k := make([]byte, 32)
	_, _ = rand.Read(k) // crypto/rand.Read never fails (it aborts the process instead)
	return k
}()

// KeyFingerprint is a short identifier of an Arcane API key for logs: the
// first 12 hex digits of its HMAC-SHA-256 under a key drawn per process, as
// gitlab-mcp-server's CredentialHash. A plain hash would let whoever reads
// the log confirm a guessed key, and in HTTP endpoint mode the log holds the
// fingerprints of every client's key, some possibly short static ones (D56).
// The same key has the same fingerprint for the life of the process, and
// another one after a restart or on another replica. Empty for no key.
func KeyFingerprint(key string) string {
	if key == "" {
		return ""
	}
	mac := hmac.New(sha256.New, fingerprintKey)
	_, _ = mac.Write([]byte(key))
	return hex.EncodeToString(mac.Sum(nil)[:6])
}

// Audit record messages.
const (
	// AuditMessageToolCall is the message of a tool call's record.
	AuditMessageToolCall = "tool call"
	// AuditMessageResourceRead is the message of a data resource read's
	// record (internal/resources).
	AuditMessageResourceRead = "resource read"
)

// AuditEntry is a tool call answered before it reached Dispatch (an unknown
// action, arguments that are not an object) or that is not an action at all
// (arcane_find_action), or a read of a data resource.
type AuditEntry struct {
	// Message is the record's message; empty means AuditMessageToolCall.
	Message string
	Surface Surface
	Tool    string
	Action  string
	Outcome string
	Reason  string
	Start   time.Time
}

// Log writes e, unless the audit log is off.
func (o AuditOptions) Log(ctx context.Context, e AuditEntry) {
	if o.Disabled {
		return
	}
	attrs := []slog.Attr{
		slog.String("surface", string(e.Surface)),
		slog.String("tool", e.Tool),
	}
	if e.Action != "" {
		attrs = append(attrs, slog.String("action", e.Action))
	}
	attrs = append(attrs, slog.String("outcome", e.Outcome))
	if e.Reason != "" {
		attrs = append(attrs, slog.String("reason", e.Reason))
	}
	attrs = append(attrs, slog.Duration("duration", time.Since(e.Start)))
	msg := e.Message
	if msg == "" {
		msg = AuditMessageToolCall
	}
	o.write(ctx, msg, attrs)
}

func (o AuditOptions) write(ctx context.Context, msg string, attrs []slog.Attr) {
	if o.KeyFingerprint != "" {
		attrs = append(attrs, slog.String("key", o.KeyFingerprint))
	}
	logger := o.Logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.LogAttrs(ctx, slog.LevelInfo, msg, attrs...)
}

// auditRecord collects what Dispatch learns about one call.
type auditRecord struct {
	start        time.Time
	call         *Call
	args         map[string]any
	outcome      string
	reason       string
	detail       string
	confirmation string
	// destructive is whether the call counted as destructive, recorded for
	// a conditionally destructive action only (ActionSpec.DestructiveWhen),
	// and not for a confirmed call its ConfirmCheck did not read (see judge).
	destructive *bool
	status      int
}

func (r *auditRecord) refuse(reason string) {
	r.outcome = OutcomeRefused
	r.reason = reason
}

// fail records a failed execution and, for an Arcane answer, its status;
// actionDeadline says the action deadline (ARCANE_MCP_ACTION_TIMEOUT) ended
// it, as opposed to one request's timeout (ARCANE_MCP_TIMEOUT).
func (r *auditRecord) fail(err error, actionDeadline bool) {
	r.outcome = OutcomeError
	if ae, ok := errors.AsType[*arcane.APIError](err); ok {
		r.status = ae.Status
	}
	switch {
	case errors.Is(err, arcane.ErrDotSegment):
		// Refused before anything was sent (D51): an argument to correct.
		r.refuse(ReasonInvalidArgs)
	case actionDeadline:
		r.reason = ReasonActionDeadline
	case errors.Is(err, context.DeadlineExceeded):
		r.reason = ReasonRequestTimeout
	case errors.Is(err, context.Canceled):
		r.reason = ReasonCancelled
	}
}

// record writes r, unless the audit log is off.
func (o AuditOptions) record(ctx context.Context, r *auditRecord) {
	if o.Disabled {
		return
	}
	call := r.call
	tool := ""
	if call.Request != nil && call.Request.Params != nil {
		tool = call.Request.Params.Name
	}
	attrs := []slog.Attr{
		slog.String("surface", string(call.Render.Surface)),
		slog.String("tool", tool),
		slog.String("action", call.Spec.ID),
		slog.String("outcome", r.outcome),
	}
	if r.reason != "" {
		attrs = append(attrs, slog.String("reason", r.reason))
	}
	if r.detail != "" {
		attrs = append(attrs, slog.String("detail", r.detail))
	}
	if r.destructive != nil {
		attrs = append(attrs, slog.Bool("destructive", *r.destructive))
	}
	if r.confirmation != "" {
		attrs = append(attrs, slog.String("confirmed", r.confirmation))
	}
	attrs = append(attrs, slog.Duration("duration", time.Since(r.start)))
	if r.status != 0 {
		attrs = append(attrs, slog.Int("status", r.status))
	}
	if o.ArgNames {
		attrs = append(attrs, slog.String("args", strings.Join(SortedKeys(r.args), ",")))
	}
	o.write(ctx, AuditMessageToolCall, attrs)
}
