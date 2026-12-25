// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package livestream turns Arcane's WebSocket and SSE streams into bounded
// request/response actions: it connects, collects for a window or until a
// limit, and returns what it received. Domain packages use it for their
// hand-written stream actions (logs, stats, terminal, diagnostics).
package livestream

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// LogsInput is the input of every logs action. ResourceID is renamed per
// domain through LogsSpec.
type LogsInput struct {
	EnvironmentID string `json:"environmentId,omitempty" jsonschema:"Environment ID. Optional: defaults to the configured environment."`
	Tail          string `json:"tail,omitempty" jsonschema:"Number of lines to return from the end of the logs, or 'all'. Defaults to 100."`
	Since         string `json:"since,omitempty" jsonschema:"Only logs since this time: an RFC 3339 timestamp, a Unix timestamp or a relative duration such as 10m."`
	Timestamps    bool   `json:"timestamps,omitempty" jsonschema:"Prefix each line with its timestamp."`
	Follow        bool   `json:"follow,omitempty" jsonschema:"Keep listening for new lines for 'seconds' after the existing ones. Defaults to false: return the current tail and stop."`
	Seconds       int    `json:"seconds,omitempty" jsonschema:"Longest time to listen, in seconds. Defaults to 5, capped at 120."`
	MaxLines      int    `json:"maxLines,omitempty" jsonschema:"Stop after this many lines. Defaults to 1000."`
}

const defaultMaxLines = 1000

// LogsSchema returns the input schema of a logs action whose resource is
// identified by idProperty (containerId, projectId, serviceId).
func LogsSchema(idProperty, idDescription string) map[string]any {
	s := toolutil.SchemaFor[LogsInput]()
	props := toolutil.SchemaProperties(s)
	props[idProperty] = map[string]any{"type": "string", "description": idDescription}
	s["required"] = []any{idProperty}
	s["additionalProperties"] = false
	return s
}

// LogsHandler collects logs from pathTemplate, in which {env} and {res} are
// replaced by the environment and resource IDs.
func LogsHandler(idProperty, pathTemplate string) toolutil.Handler {
	return func(ctx context.Context, deps *toolutil.Deps, _ *toolutil.ActionSpec, args map[string]any) (*toolutil.Result, error) {
		in, err := toolutil.DecodeArgs[LogsInput](args)
		if err != nil {
			return nil, err
		}
		resID, _ := args[idProperty].(string)
		env, err := deps.Environment(in.EnvironmentID)
		if err != nil {
			return nil, err
		}
		path := expand(pathTemplate, env, resID)
		conn, err := deps.Client.DialWebSocket(ctx, path, logsQuery(in), false)
		if err != nil {
			return nil, err
		}
		maxLines := in.MaxLines
		if maxLines <= 0 {
			maxLines = defaultMaxLines
		}
		msgs, reason, err := toolutil.CollectWS(ctx, conn, toolutil.CollectOptions{
			Window:      toolutil.StreamWindow(in.Seconds),
			MaxMessages: maxLines,
			MaxBytes:    maxBytes(deps),
			Unit:        "log line",
			// Arcane ends a finished log stream with a bare EOF.
			EOFEndsStream: true,
		})
		lines, text, failure := decodeLog(msgs, in.Timestamps)
		if err != nil {
			return nil, StreamFailure(err, AgentRefused, text)
		}
		if failure != "" {
			return nil, fmt.Errorf("arcane answered with an error: %s%s", failure, receivedNote("Lines received before it", text))
		}
		data := map[string]any{"lines": lines, "count": len(lines), "stopped": string(reason)}
		return &toolutil.Result{Data: data, Text: logsHeader(len(lines), reason, in.Follow) + "\n\n```\n" + text + "```\n"}, nil
	}
}

// logsQuery is the query of a log stream: what of the log the call asked
// for, as JSON messages.
func logsQuery(in LogsInput) url.Values {
	q := url.Values{}
	q.Set("follow", strconv.FormatBool(in.Follow))
	q.Set("tail", firstNonEmpty(in.Tail, "100"))
	if in.Since != "" {
		q.Set("since", in.Since)
	}
	q.Set("timestamps", strconv.FormatBool(in.Timestamps))
	q.Set("format", "json")
	return q
}

// logsHeader opens the text of a log: how many lines came and why the read
// stopped, with what that may mean where it is not plain.
func logsHeader(lines int, reason toolutil.StopReason, follow bool) string {
	header := fmt.Sprintf("%d log line(s) (%s).", lines, reason)
	switch {
	case reason == toolutil.StopEOF:
		header += " Arcane ends a finished log that printed nothing this way, but a connection dropped by a proxy or a restart looks the same: if lines were expected, call again or read the container's state."
	case reason == toolutil.StopClosed && follow:
		header += " The log ended while the call was still listening: what writes it stopped, or a proxy or a restart dropped the connection, which looks the same. Read its state to tell."
	case reason == toolutil.StopWindow && lines == 0 && !follow:
		header += " Arcane had sent neither a line nor the end of the log by then: call again with more seconds."
	}
	return header
}

// decodeLog turns the messages of a log stream into its lines and their
// text. failure is the error Arcane sent in place of lines, left out of
// both: it accepts the connection before it opens the log, so a container
// it cannot find, say, arrives as a line of its own, the only kind with the
// level error (api/ws/log_streams.go broadcastLogStreamError, and stdout or
// stderr on every other line: pkg/ws/parse.go, Arcane v3.4.1).
func decodeLog(msgs []toolutil.WSMessage, timestamps bool) (lines []any, text, failure string) {
	lines = make([]any, 0, len(msgs))
	var out strings.Builder
	for _, m := range msgs {
		line := decodeLogLine(m.Data)
		msg, _ := line["message"].(string)
		svc, _ := line["service"].(string)
		if line["level"] == "error" && svc == "arcane" {
			failure = msg
			continue
		}
		lines = append(lines, line)
		if svc != "" {
			fmt.Fprintf(&out, "[%s] ", svc)
		}
		if ts, ok := line["timestamp"].(string); ok && timestamps {
			out.WriteString(ts)
			out.WriteString(" ")
		}
		msg = StripANSI(msg)
		line["message"] = msg
		out.WriteString(strings.TrimRight(msg, "\r\n"))
		out.WriteString("\n")
	}
	return lines, out.String(), failure
}

func decodeLogLine(data []byte) map[string]any {
	var m map[string]any
	if json.Unmarshal(data, &m) == nil {
		if _, ok := m["message"]; ok {
			delete(m, "seq")
			return m
		}
	}
	return map[string]any{"message": string(data)}
}

func expand(tmpl, env, res string) string {
	r := strings.NewReplacer("{env}", url.PathEscape(env), "{res}", url.PathEscape(res))
	return r.Replace(tmpl)
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func maxBytes(deps *toolutil.Deps) int64 {
	if deps.MaxDownloadBytes > 0 {
		return deps.MaxDownloadBytes
	}
	return toolutil.DefaultMaxDownloadBytes
}
