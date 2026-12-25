// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package livestream

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// SSEInput is the input of stream.snapshot.
type SSEInput struct {
	Channels  string `json:"channels,omitempty" jsonschema:"Comma-separated channels to subscribe to: environments, activities, events, version, arcane-upgrade. Defaults to all five."`
	Limit     int    `json:"limit,omitempty" jsonschema:"Maximum activities to include in each activities-channel snapshot."`
	Seconds   int    `json:"seconds,omitempty" jsonschema:"How long to listen, in seconds. Defaults to 5, capped at 120."`
	MaxEvents int    `json:"maxEvents,omitempty" jsonschema:"Stop after this many events. Defaults to 100."`
}

// DefaultSSEChannels are the channels of Arcane v3's /stream
// (backend/api/handlers/stream.go:45), all of them when the caller names
// none. Each channel checks its own permission, so a caller without one
// still gets the others.
const DefaultSSEChannels = "environments,activities,events,version,arcane-upgrade"

// SSEHandler listens to Arcane's multiplexed /stream feed for a window and
// returns the events received, grouped by event name.
func SSEHandler(path string) toolutil.Handler {
	return func(ctx context.Context, deps *toolutil.Deps, _ *toolutil.ActionSpec, args map[string]any) (*toolutil.Result, error) {
		in, err := toolutil.DecodeArgs[SSEInput](args)
		if err != nil {
			return nil, err
		}
		q := url.Values{}
		q.Set("channels", firstNonEmpty(in.Channels, DefaultSSEChannels))
		if in.Limit > 0 {
			q.Set("limit", strconv.Itoa(in.Limit))
		}
		return collectSSE(ctx, deps, path, q, in.Seconds, in.MaxEvents)
	}
}

// EnvironmentSSEInput is the input of an environment's event stream
// (system.upgrade_progress): the environment and the window.
type EnvironmentSSEInput struct {
	EnvironmentID string `json:"environmentId,omitempty" jsonschema:"Environment ID. Optional: defaults to the configured environment."`
	Seconds       int    `json:"seconds,omitempty" jsonschema:"How long to listen, in seconds. Defaults to 5, capped at 120."`
	MaxEvents     int    `json:"maxEvents,omitempty" jsonschema:"Stop after this many events. Defaults to 100."`
}

// EnvironmentSSEHandler listens for a window to the server-sent events of
// pathTemplate, in which {env} is the environment (the argument or the
// configured one), and returns the events received.
func EnvironmentSSEHandler(pathTemplate string) toolutil.Handler {
	return func(ctx context.Context, deps *toolutil.Deps, _ *toolutil.ActionSpec, args map[string]any) (*toolutil.Result, error) {
		in, err := toolutil.DecodeArgs[EnvironmentSSEInput](args)
		if err != nil {
			return nil, err
		}
		env, err := deps.Environment(in.EnvironmentID)
		if err != nil {
			return nil, err
		}
		return collectSSE(ctx, deps, expand(pathTemplate, env, ""), nil, in.Seconds, in.MaxEvents)
	}
}

// collectSSE reads path's event stream for a window (seconds, see
// toolutil.StreamWindow) or until maxEvents (100 when 0 or less) or the
// byte cap, and returns the events with why it stopped.
func collectSSE(ctx context.Context, deps *toolutil.Deps, path string, q url.Values, seconds, maxEvents int) (*toolutil.Result, error) {
	if maxEvents <= 0 {
		maxEvents = 100
	}
	window := toolutil.StreamWindow(seconds)
	sctx, cancel := context.WithTimeout(ctx, window)
	defer cancel()
	resp, err := deps.Client.Do(sctx, arcane.Request{
		Method: http.MethodGet, Path: path, Query: q, Stream: true,
		Header: http.Header{"Accept": []string{"text/event-stream"}},
	})
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	rep := toolutil.ProgressFrom(ctx)
	events, reason := readSSE(sctx, rep, resp, maxEvents, maxBytes(deps))
	if ctx.Err() != nil {
		return nil, fmt.Errorf("event stream: %w", ctx.Err())
	}
	rep.Done(ctx, float64(len(events)), 0, fmt.Sprintf("collected %d event(s): %s", len(events), reason))
	return &toolutil.Result{Data: map[string]any{"count": len(events), "events": events, "stopped": string(reason)}}, nil
}

// readSSE collects events until a bound; with a reporter, each event is a
// (rate-limited) progress notification.
func readSSE(ctx context.Context, rep *toolutil.Progress, resp *http.Response, maxEvents int, maxBytes int64) ([]any, toolutil.StopReason) {
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	var got sseEvents
	for sc.Scan() {
		if line := sc.Text(); line != "" {
			got.field(line)
			continue
		}
		got.end(ctx, rep)
		if len(got.events) >= maxEvents {
			return got.events, toolutil.StopMaxMessages
		}
		if got.total >= maxBytes {
			return got.events, toolutil.StopMaxBytes
		}
	}
	got.end(ctx, rep)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return got.events, toolutil.StopWindow
	}
	return got.events, toolutil.StopClosed
}

// sseEvents are the events read from a stream so far, and the fields of the
// one being read.
type sseEvents struct {
	events []any
	total  int64 // bytes of data in events
	name   string
	data   []string
}

// field takes in one line of an event: its name or a line of its data. Any
// other line is passed over: a field this server does not read, or a
// comment (":"), which Arcane sends as a heartbeat.
func (s *sseEvents) field(line string) {
	if name, isName := strings.CutPrefix(line, "event:"); isName {
		s.name = strings.TrimSpace(name)
	} else if data, isData := strings.CutPrefix(line, "data:"); isData {
		s.data = append(s.data, strings.TrimPrefix(data, " "))
	}
}

// end closes the event being read, at a blank line or the end of the
// stream. One without data is no event.
func (s *sseEvents) end(ctx context.Context, rep *toolutil.Progress) {
	name, data := s.name, s.data
	s.name, s.data = "", nil
	if len(data) == 0 {
		return
	}
	payload := strings.Join(data, "\n")
	var v any
	if json.Unmarshal([]byte(payload), &v) != nil {
		v = payload
	}
	ev := map[string]any{"data": v}
	if name != "" {
		ev["event"] = name
	}
	s.events = append(s.events, ev)
	s.total += int64(len(payload))
	if rep.Active() {
		rep.Update(ctx, float64(len(s.events)), 0, fmt.Sprintf("received %d event(s)", len(s.events)))
	}
}
