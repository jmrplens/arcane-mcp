// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package harness

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/dynamic"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func TestUnit_ParseAuditLine(t *testing.T) {
	tests := []struct {
		name string
		line string
		want AuditRecord
		ok   bool
	}{
		{
			name: "a call that ran",
			line: `time=2026-11-13T23:40:01.123+00:00 level=INFO msg="tool call" surface=meta tool=arcane_container action=container.list outcome=ok duration=1.5ms` + "\n",
			want: AuditRecord{Surface: "meta", Tool: "arcane_container", Action: "container.list", Outcome: "ok"}, ok: true,
		},
		{
			name: "a refusal with a quoted reason and a key",
			line: `time=x level=INFO msg="tool call" surface=dynamic tool=arcane_execute_action action=container.delete outcome=refused reason="needs confirmation" duration=2µs key=0a1b2c3d4e5f`,
			want: AuditRecord{Surface: "dynamic", Tool: "arcane_execute_action", Action: "container.delete", Outcome: "refused", Reason: "needs confirmation"}, ok: true,
		},
		{
			name: "no action named",
			line: `time=x level=INFO msg="tool call" surface=dynamic tool=arcane_execute_action outcome=refused reason=unknown_action duration=1µs`,
			want: AuditRecord{Surface: "dynamic", Tool: "arcane_execute_action", Outcome: "refused", Reason: "unknown_action"}, ok: true,
		},
		{
			name: "a quoted value at the end of the line",
			line: `time=x level=INFO msg="tool call" surface=meta tool=t outcome=refused reason="needs confirmation"`,
			want: AuditRecord{Surface: "meta", Tool: "t", Outcome: "refused", Reason: "needs confirmation"}, ok: true,
		},
		{name: "another message", line: `time=x level=INFO msg="resource read" surface=dynamic tool=t outcome=ok`},
		{name: "another level", line: `time=x level=WARN msg="tool call" surface=dynamic tool=t outcome=ok`},
		{name: "no outcome", line: `time=x level=INFO msg="tool call" surface=dynamic tool=t`},
		{name: "no surface", line: `time=x level=INFO msg="tool call" tool=t outcome=ok`},
		{name: "no tool", line: `time=x level=INFO msg="tool call" surface=meta outcome=ok`},
		{name: "not pairs", line: "arcane-mcp: listening"},
		{name: "a key with a space", line: `level=INFO msg="tool call" bad key=v surface=m tool=t outcome=ok`},
		{name: "an empty key", line: `=v level=INFO msg="tool call" surface=m tool=t outcome=ok`},
		{name: "an open quote", line: `level=INFO msg="tool call surface=m tool=t outcome=ok`},
		{name: "a quote run into the next pair", line: `level=INFO msg="tool call"surface=m tool=t outcome=ok`},
		{name: "empty", line: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ParseAuditLine(tt.line)
			if ok != tt.ok || got != tt.want {
				t.Fatalf("ParseAuditLine = %+v, %v; want %+v, %v", got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestUnit_ParseAuditLog_SkipsTheUnfinishedLine(t *testing.T) {
	text := `level=INFO msg="tool call" surface=meta tool=a action=x.y outcome=ok` + "\n" +
		"some other line\n" +
		`level=INFO msg="tool call" surface=meta tool=a action=x.z outcome=error` + "\n" +
		`level=INFO msg="tool call" surface=meta tool=a action=x.w outc`
	got := ParseAuditLog(text)
	if len(got) != 2 || got[0].Action != "x.y" || got[1].Outcome != "error" {
		t.Fatalf("records = %+v", got)
	}
}

func TestUnit_AuditLog_Await(t *testing.T) {
	buf := &SyncBuffer{}
	log := NewAuditLog(buf)
	write := func(s string) { _, _ = buf.Write([]byte(s)) }
	write(`level=INFO msg="tool call" surface=meta tool=t action=a.b outcome=ok` + "\n")
	mark := log.Mark()
	ctx := context.Background()
	// The record before the mark is never this call's.
	if _, ok := log.Await(ctx, mark, "meta", "t", "a.b", 20*time.Millisecond); ok {
		t.Fatal("a record before the mark was taken")
	}
	go func() {
		time.Sleep(30 * time.Millisecond)
		write(`level=INFO msg="tool call" surface=dynamic tool=t action=a.b outcome=ok` + "\n")
		write(`level=INFO msg="tool call" surface=meta tool=other action=a.b outcome=ok` + "\n")
		write(`level=INFO msg="tool call" surface=meta tool=t action=a.c outcome=ok` + "\n")
		write(`level=INFO msg="tool call" surface=meta tool=t action=a.b outcome=previewed` + "\n")
	}()
	r, ok := log.Await(ctx, mark, "meta", "t", "a.b", 30*time.Second)
	if !ok || r.Outcome != "previewed" {
		t.Fatalf("Await = %+v, %v", r, ok)
	}
	// A mark inside a line starts at the next one.
	inside := log.Mark()
	write(`level=INFO msg="tool call" surface=individual tool=u action=c.d outc`)
	mid := log.Mark()
	if _, ok = log.Await(ctx, mid, "individual", "u", "c.d", time.Millisecond); ok {
		t.Fatal("an unfinished line was read")
	}
	write("ome=ok\n" + `level=INFO msg="tool call" surface=individual tool=u action=c.d outcome=error` + "\n")
	if r, ok = log.Await(ctx, mid, "individual", "u", "c.d", time.Second); !ok || r.Outcome != "error" {
		t.Fatalf("after a mark inside a line = %+v, %v", r, ok)
	}
	if r, ok = log.Await(ctx, inside, "individual", "u", "c.d", time.Second); !ok || r.Outcome != "ok" {
		t.Fatalf("after a mark at a line's start = %+v, %v", r, ok)
	}
	if _, ok = log.Await(ctx, mid+1000, "individual", "u", "c.d", time.Millisecond); ok {
		t.Fatal("a mark past the end found a record")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, ok = log.Await(cancelled, log.Mark(), "meta", "t", "a.b", 30*time.Second); ok {
		t.Fatal("a cancelled wait found a record")
	}
}

// TestContract_AuditRecordShape pins the audit format the live suite credits
// asserted calls by (D22): calls through the server's real wiring on
// every surface, the records written by toolutil with a TextHandler as the
// binary's logger, read back with ParseAuditLog. If the record's message,
// level or attributes change, this fails until the reader follows.
func TestContract_AuditRecordShape(t *testing.T) {
	if AuditMessage != toolutil.AuditMessageToolCall {
		t.Fatalf("AuditMessage = %q, toolutil writes %q", AuditMessage, toolutil.AuditMessageToolCall)
	}
	fake := NewFakeArcane("key-1")
	defer fake.Close()
	defer close(fake.Release)
	client, err := arcane.New(arcane.Options{BaseURL: fake.URL, APIKey: "key-1", Timeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, surface := range surfacecall.Surfaces {
		for _, safe := range []bool{false, true} {
			got, want, log := contractCalls(t, cat, client, surface, safe)
			if len(got) != len(want) {
				t.Fatalf("%s (safe %v): records = %+v, want %+v\nlog:\n%s", surface, safe, got, want, log)
			}
			for i := range want {
				if got[i] != want[i] {
					t.Errorf("%s (safe %v): record %d = %+v, want %+v\nlog:\n%s", surface, safe, i, got[i], want[i], log)
				}
			}
		}
	}
}

// contractCalls makes TestContract_AuditRecordShape's calls on surface (in
// safe mode or not) and returns the records read back, those it wants, and
// the log.
func contractCalls(t *testing.T, cat *actioncatalog.Catalog, client *arcane.Client, surface string, safe bool) (got, want []AuditRecord, log string) {
	t.Helper()
	buf := &SyncBuffer{}
	logger := slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	policy := toolutil.Policy{SafeMode: safe, Audit: toolutil.AuditOptions{Logger: logger, KeyFingerprint: "abc"}}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, err := surfacecall.Connect(ctx, surface, cat, &toolutil.Deps{Client: client, EnvironmentID: "0"}, policy)
	if err != nil {
		t.Fatal(err)
	}
	want = []AuditRecord{{Surface: surface, Tool: ToolName(surface, "container.list"), Action: "container.list", Outcome: toolutil.OutcomeOK}}
	mustCall(ctx, t, c, "container.list", nil, false)
	if safe {
		// The preview is an error result that says NOT EXECUTED.
		res, callErr := c.Call(ctx, "container.delete", map[string]any{"containerId": "c1"}, true)
		if callErr != nil || !res.IsError || !strings.Contains(res.Text, "NOT EXECUTED") {
			t.Fatalf("container.delete in safe mode = %+v, %v", res, callErr)
		}
		want = append(want, AuditRecord{Surface: surface, Tool: ToolName(surface, "container.delete"), Action: "container.delete", Outcome: toolutil.OutcomePreviewed})
	} else {
		// The fake answers 404 to every route it lacks.
		res, callErr := c.Call(ctx, "image.list", nil, false)
		if callErr != nil || !res.IsError {
			t.Fatalf("image.list = %+v, %v", res, callErr)
		}
		want = append(want, AuditRecord{Surface: surface, Tool: ToolName(surface, "image.list"), Action: "image.list", Outcome: toolutil.OutcomeError})
	}
	_ = c.Close()
	return ParseAuditLog(buf.String()), want, buf.String()
}

func TestUnit_ToolName(t *testing.T) {
	tests := []struct{ surface, id, want string }{
		{"dynamic", "container.list", dynamic.ExecuteToolName},
		{"meta", "container.list", "arcane_container"},
		{"meta", "volume_backup.delete", "arcane_volume_backup"},
		{"individual", "container.list", "arcane_container_list"},
		{"individual", "volume_backup.delete", "arcane_volume_backup_delete"},
		{"other", "container.list", ""},
		{"dynamic", "container", ""},
	}
	for _, tt := range tests {
		if got := ToolName(tt.surface, tt.id); got != tt.want {
			t.Errorf("ToolName(%q, %q) = %q, want %q", tt.surface, tt.id, got, tt.want)
		}
	}
}

// A nil AuditLog is a server whose log cannot be read: it confirms nothing,
// at once.
func TestUnit_AuditLog_Nil(t *testing.T) {
	var log *AuditLog
	if log.Mark() != 0 {
		t.Fatal("a nil log has a length")
	}
	start := time.Now()
	if _, ok := log.Await(context.Background(), 0, "meta", "t", "a.b", 30*time.Second); ok {
		t.Fatal("a nil log confirmed a call")
	}
	if time.Since(start) > 20*time.Second {
		t.Fatal("a nil log waited for a record")
	}
}

func mustCall(ctx context.Context, t *testing.T, c *surfacecall.Caller, id string, params map[string]any, confirm bool) {
	t.Helper()
	res, err := c.Call(ctx, id, params, confirm)
	if err != nil || res.IsError {
		t.Fatalf("%s = %+v, %v", id, res, err)
	}
}

// A mark at the very start finds the first line; a mark inside a line skips
// that line even when its tail reads as a record of its own (the record was
// being written when the mark was taken, so it is an earlier call's).
func TestUnit_AuditLog_MarkEdges(t *testing.T) {
	buf := &SyncBuffer{}
	log := NewAuditLog(buf)
	start := log.Mark()
	_, _ = buf.Write([]byte(`time=x level=INFO msg="tool call" surface=meta tool=t action=a.b outcome=ok` + "\n"))
	if r, ok := log.Await(context.Background(), start, "meta", "t", "a.b", time.Second); start != 0 || !ok || r.Outcome != "ok" {
		t.Fatalf("from the start = %+v, %v (mark %d)", r, ok, start)
	}
	_, _ = buf.Write([]byte("time=y "))
	inside := log.Mark()
	_, _ = buf.Write([]byte(`level=INFO msg="tool call" surface=meta tool=t action=a.c outcome=ok` + "\n"))
	if r, ok := log.Await(context.Background(), inside, "meta", "t", "a.c", 50*time.Millisecond); ok {
		t.Fatalf("the tail of a line written across the mark was taken: %+v", r)
	}
}
