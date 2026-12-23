// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package harness

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/dynamic"
)

// The audit log (D22) as the live suite reads it: arcane-mcp writes one info
// record per tool call to stderr with log/slog's TextHandler, message "tool
// call", and the attributes surface, tool, action (absent when the call never
// named a known action), outcome and, for a refusal or a failure, reason.
// The suite credits an asserted call only when such a record confirms
// it, so this reader is a contract with toolutil's audit.go: the
// contract test (audit_test.go) writes records through toolutil.Dispatch and
// fails when their shape changes without this reader.

// AuditMessage is the message of a tool call's record
// (toolutil.AuditMessageToolCall, pinned by the contract test).
const AuditMessage = "tool call"

// AuditRecord is one tool call's audit record.
type AuditRecord struct {
	Surface string
	Tool    string
	Action  string
	Outcome string
	Reason  string
}

// ParseAuditLine reads one log line; ok is false unless it is a tool call's
// record.
func ParseAuditLine(line string) (AuditRecord, bool) {
	attrs, ok := textAttrs(strings.TrimRight(line, "\r\n"))
	if !ok || attrs["msg"] != AuditMessage || attrs["level"] != "INFO" {
		return AuditRecord{}, false
	}
	r := AuditRecord{
		Surface: attrs["surface"], Tool: attrs["tool"], Action: attrs["action"],
		Outcome: attrs["outcome"], Reason: attrs["reason"],
	}
	if r.Surface == "" || r.Tool == "" || r.Outcome == "" {
		return AuditRecord{}, false
	}
	return r, true
}

// ParseAuditLog reads every tool call's record in text, in order. A last
// line without its newline is still being written and is left out.
func ParseAuditLog(text string) []AuditRecord {
	var out []AuditRecord
	for {
		line, rest, complete := strings.Cut(text, "\n")
		if !complete {
			return out
		}
		if r, ok := ParseAuditLine(line); ok {
			out = append(out, r)
		}
		text = rest
	}
}

// textAttrs splits a TextHandler line into its keys and values: key=value
// pairs separated by spaces, a value quoted (strconv.Quote) when it holds a
// space, a quote, '=' or a character that is not printable. ok is false for
// a line that is not such pairs.
func textAttrs(line string) (map[string]string, bool) {
	attrs := map[string]string{}
	for line != "" {
		key, rest, found := strings.Cut(line, "=")
		if !found || key == "" || strings.ContainsAny(key, " \"") {
			return nil, false
		}
		var value string
		if strings.HasPrefix(rest, `"`) {
			quoted, err := strconv.QuotedPrefix(rest)
			if err != nil {
				return nil, false
			}
			if value, err = strconv.Unquote(quoted); err != nil {
				return nil, false // unreachable: QuotedPrefix found a valid literal
			}
			rest = rest[len(quoted):]
			if rest != "" && !strings.HasPrefix(rest, " ") {
				return nil, false
			}
			rest = strings.TrimPrefix(rest, " ")
		} else {
			value, rest, _ = strings.Cut(rest, " ")
		}
		attrs[key] = value
		line = rest
	}
	return attrs, true
}

// ToolName is the tool a call of action id goes through on surface (as
// surfacecall.Caller names it), which its audit record's tool names; "" for
// an unknown surface or an id that is not domain.action.
func ToolName(surface, id string) string {
	domain, _, ok := strings.Cut(id, ".")
	if !ok {
		return ""
	}
	switch surface {
	case config.SurfaceDynamic:
		return dynamic.ExecuteToolName
	case config.SurfaceMeta:
		return actioncatalog.MetaToolName(domain)
	case config.SurfaceIndividual:
		return actioncatalog.IndividualToolName(id)
	default:
		return ""
	}
}

// AuditLog reads a server's audit records from its growing log. A nil
// AuditLog is a server whose log the suite cannot read: it confirms nothing.
type AuditLog struct {
	buf *SyncBuffer
}

// NewAuditLog reads the records from buf, where the server's log goes
// (RemoteCaller.Audit; an in-process server's audit logger).
func NewAuditLog(buf *SyncBuffer) *AuditLog { return &AuditLog{buf: buf} }

// Mark is the log's length now: Await reads only what is logged after it.
func (a *AuditLog) Mark() int {
	if a == nil {
		return 0
	}
	return a.buf.Len()
}

// auditPoll is how often Await looks at the log again.
const auditPoll = 10 * time.Millisecond

// Await waits until timeout (or ctx) for the first record logged after mark
// that names surface, tool and action, and returns it; ok is false when none
// came. The server writes a call's record before it answers, but a pipe's
// reader may copy it a moment after the answer arrives, hence the wait.
func (a *AuditLog) Await(ctx context.Context, mark int, surface, tool, action string, timeout time.Duration) (AuditRecord, bool) {
	return a.await(ctx, mark, surface, tool, action, timeout, false)
}

// OutcomePending is the outcome of a call whose confirmation question went
// out in its result (protocol 2026-07-28): the retried call, with the
// user's answer, leaves the record that says what happened.
const OutcomePending = "pending"

// AwaitSettled is Await for the record that settles a call: a pending
// record (a question sent in the result) is passed over for the record of
// the retried call that answered it.
func (a *AuditLog) AwaitSettled(ctx context.Context, mark int, surface, tool, action string, timeout time.Duration) (AuditRecord, bool) {
	return a.await(ctx, mark, surface, tool, action, timeout, true)
}

// await is Await, passing over pending records when settled.
func (a *AuditLog) await(ctx context.Context, mark int, surface, tool, action string, timeout time.Duration, settled bool) (AuditRecord, bool) {
	if a == nil {
		return AuditRecord{}, false
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		if r, ok := a.find(mark, surface, tool, action, settled); ok {
			return r, true
		}
		select {
		case <-ctx.Done():
			return AuditRecord{}, false
		case <-deadline.C:
			return a.find(mark, surface, tool, action, settled)
		case <-time.After(auditPoll):
		}
	}
}

// find looks for the record after mark. A mark inside a line (a record
// being written when it was taken) starts at the next line.
func (a *AuditLog) find(mark int, surface, tool, action string, settled bool) (AuditRecord, bool) {
	text := a.buf.From(max(mark-1, 0))
	if mark > 0 {
		if text == "" {
			return AuditRecord{}, false // nothing after mark, or a mark past the end
		}
		head := text[0]
		if text = text[1:]; head != '\n' {
			_, after, found := strings.Cut(text, "\n")
			if !found {
				return AuditRecord{}, false
			}
			text = after
		}
	}
	for _, r := range ParseAuditLog(text) {
		if r.Surface == surface && r.Tool == tool && r.Action == action && (!settled || r.Outcome != OutcomePending) {
			return r, true
		}
	}
	return AuditRecord{}, false
}
