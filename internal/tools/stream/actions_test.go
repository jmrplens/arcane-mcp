// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package stream_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/stream"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func snapshotSpec(t *testing.T) *toolutil.ActionSpec {
	t.Helper()
	specs := stream.Specs()
	if len(specs) != 1 || specs[0].ID != stream.ActionSnapshot {
		t.Fatalf("stream specs = %v, want only %s", specs, stream.ActionSnapshot)
	}
	return &specs[0]
}

// stream.snapshot only listens: whatever the arguments, it needs no
// confirmation.
func TestSnapshot_NeverDestructive(t *testing.T) {
	s := snapshotSpec(t)
	if s.Mutating || s.Destructive || !s.Idempotent {
		t.Fatalf("Mutating=%v Destructive=%v Idempotent=%v, want false, false, true", s.Mutating, s.Destructive, s.Idempotent)
	}
	for _, args := range []map[string]any{
		{},
		{"channels": "activities,events,arcane-upgrade", "limit": 100, "seconds": 120, "maxEvents": 1},
	} {
		if s.DestructiveFor(args) {
			t.Errorf("DestructiveFor(%v) = true, want false", args)
		}
		if note := s.ConfirmNoteFor(args); note != "" {
			t.Errorf("ConfirmNoteFor(%v) = %q, want none", args, note)
		}
	}
}

// The sentences that hold what Arcane v3.2.1's /stream sends
// (api/handlers/stream.go and the producers it starts), and none of the
// claims they replaced.
func TestSnapshot_V321Notes(t *testing.T) {
	s := snapshotSpec(t)
	for _, want := range []string{
		// types.StreamEvent sets a top-level type only on the heartbeat.
		"Only heartbeats carry a top-level type ('heartbeat'), with no channel, every 15 seconds",
		// types.UpgradeJob, wrapped as is, has no type field.
		"one payload named after its channel: environment, activity, eventLog, version or upgrade, each with its own type except upgrade (an upgrade job with no type, read its status)",
		// event/service.go keeps only ps.AccessibleEnvironmentIDs().
		"They are the manager's counters for every environment the caller can see, remote ones included",
		// environment/handler.go: runtime publish every 5 s, refresh floor 30 s.
		"on connect, again when one changes (checked every 5 seconds), and unchanged once 30 seconds have passed since the last one",
		// activity/handler.go: live updates only for environment 0.
		"then live activity and message updates for 0, a new snapshot of a remote environment when its list changes, and type error when a list fails",
		// event/service.go RunStreamProducer: revisions, not log entries.
		"sends no event entries but the change revisions of each environment (environmentId, epoch and kinds",
		"once on connect and at most once a second after that",
		// changeKinds is never pruned.
		"environments deleted since Arcane started stay listed",
		// upgrade/service.go RunStreamProducer publishes only a stored job.
		"arcane-upgrade sends the latest upgrade job, as system.upgrade_job_get shows it, on connect when one exists and on each change",
		// stream.go lowercases and trims the names.
		"Channel names are case-insensitive and unknown ones are dropped without an error",
	} {
		if !strings.Contains(s.Usage, want) {
			t.Errorf("usage lacks %q", want)
		}
	}
	for _, stale := range []string{
		"only signals that the event log changed",
		"envelope with channel, type, timestamp",
	} {
		if strings.Contains(s.Usage, stale) {
			t.Errorf("usage still says %q", stale)
		}
	}
	for param, want := range map[string]string{
		"channels":  "in any case. Left out or blank, all five are requested",
		"limit":     "Left out, 0 or negative, Arcane uses 50, and it caps the value at 100",
		"seconds":   "a value over 120 is cut to 120",
		"maxEvents": "heartbeats included",
	} {
		if got := s.ParamNotes[param].Description; !strings.Contains(got, want) {
			t.Errorf("%s description %q lacks %q", param, got, want)
		}
	}
	if !strings.Contains(s.NextSteps[0], "read a kind whose revision rose with its list action, such as `container.list`") ||
		strings.Contains(s.NextSteps[0], "sorted by timestamp") {
		t.Errorf("events next step = %q", s.NextSteps[0])
	}
	if !slices.Contains(s.RelatedActions, "event.wait_changes") {
		t.Errorf("related actions %v lack event.wait_changes", s.RelatedActions)
	}
}

// Served text (D47): printable ASCII without a semicolon.
func TestSnapshot_ServedTextPrintableASCII(t *testing.T) {
	s := snapshotSpec(t)
	texts := append([]string{s.Title, s.Description, s.Usage}, s.NextSteps...)
	texts = append(texts, s.Aliases...)
	for _, p := range s.ParamNotes {
		texts = append(texts, p.Description)
	}
	for _, text := range texts {
		for _, r := range text {
			if r < 0x20 || r > 0x7e || r == ';' {
				t.Errorf("served text has %q: %q", r, text)
				break
			}
		}
	}
}

// v321Envelopes are two envelopes as Arcane v3.2.1 writes them (captured
// from the estate and trimmed): huma's sse writes data lines only.
const v321Envelopes = `data: {"timestamp":"2026-12-06T19:17:13.37Z","eventLog":{"type":"changed","timestamp":"2026-12-06T19:17:13.37Z","changes":[{"kinds":{"container":104368},"environmentId":"0","epoch":"28371661-3c11-4858-8722-03c63d64a14a"}]},"channel":"events"}

data: {"type":"heartbeat","timestamp":"2026-12-06T19:17:28.37Z"}

`

// The overlay wires the hand handler to GET /api/stream: all five
// channels when none is named, limit only when set, and each envelope
// decoded under data.
func TestSnapshot_HandlerReadsStream(t *testing.T) {
	var (
		mu    sync.Mutex
		paths []string
		query []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		query = append(query, r.URL.RawQuery)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, v321Envelopes)
	}))
	t.Cleanup(srv.Close)
	c, err := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	deps := &toolutil.Deps{Client: c, EnvironmentID: "0"}
	s := snapshotSpec(t)

	res, err := s.Handler(context.Background(), deps, s, map[string]any{"seconds": 1})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	if res.Data["count"] != 2 || res.Data["stopped"] != string(toolutil.StopClosed) {
		t.Fatalf("data = %v", res.Data)
	}
	events, _ := res.Data["events"].([]any)
	first, _ := events[0].(map[string]any)
	envelope, _ := first["data"].(map[string]any)
	if envelope["channel"] != "events" || first["event"] != nil {
		t.Fatalf("first event = %v", first)
	}
	if log, _ := envelope["eventLog"].(map[string]any); log["type"] != "changed" {
		t.Fatalf("eventLog = %v", envelope["eventLog"])
	}

	if _, err = s.Handler(context.Background(), deps, s, map[string]any{"channels": "Events", "limit": 7, "seconds": 1}); err != nil {
		t.Fatalf("handler: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{
		"channels=environments%2Cactivities%2Cevents%2Cversion%2Carcane-upgrade",
		"channels=Events&limit=7",
	}
	if !slices.Equal(paths, []string{"/api/stream", "/api/stream"}) || !slices.Equal(query, want) {
		t.Fatalf("requests = %v %v, want /api/stream with %v", paths, query, want)
	}
}
