// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// streamFacts is what a progress stream says, read line by line here
// independently of readProgress: the non-blank lines, the first activity
// ID, the completion marker and whether an event reported an error.
type streamFacts struct {
	events     int
	activityID string
	done       bool
	failed     bool
}

func factsOf(body []byte) streamFacts {
	var f streamFacts
	for line := range bytes.SplitSeq(body, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		f.events++
		var ev map[string]any
		if json.Unmarshal(line, &ev) != nil {
			continue
		}
		if id, ok := ev["activityId"].(string); ok && f.activityID == "" {
			f.activityID = id
		}
		if d, _ := ev["done"].(bool); d {
			f.done = true
		}
		errObj, _ := ev["error"].(map[string]any)
		detail, _ := ev["errorDetail"].(map[string]any)
		for _, msg := range []any{ev["error"], errObj["message"], detail["message"]} {
			if s, _ := msg.(string); s != "" {
				f.failed = true
			}
		}
	}
	return f
}

// FuzzReadResponse_ProgressStream reads an arbitrary x-json-stream body
// (image pull, build, project up) and checks the summary against the stream
// read line by line: the event count, the activity ID, the status
// (completed, ended, ok, or failed as an error exactly when an event
// reported one) and a tail of at most 20 trimmed lines with no repeat in a
// row. With a progress token the result is the same, and the notifications
// carry strictly increasing values, one-line messages of at most 200 runes
// without control characters, and a closing one whose total covers its
// value.
func FuzzReadResponse_ProgressStream(f *testing.F) {
	for _, seed := range []string{
		"{\"type\":\"activity\",\"activityId\":\"act-1\"}\n{\"id\":\"abc\",\"status\":\"Downloading\",\"progressDetail\":{\"current\":45,\"total\":100}}\n{\"id\":\"abc\",\"status\":\"Downloading\",\"progressDetail\":{\"current\":250,\"total\":100}}\n{\"id\":\"abc\",\"status\":\"Waiting\",\"progressDetail\":{}}\nplain text\n{\"done\":true}\n",
		"{\"stream\":\"Step 1/2\"}\n{}\n",
		"\x1b[1mStep 1/2\x1b[0m\r  running\n{\"stream\":\"Step 2/2\\n\\u001b[32mok\\u001b[0m\"}\n",
		"{\"status\":\"Pulling\"}\n{\"error\":\"manifest unknown\"}\n",
		"{\"error\":{\"message\":\"compose up failed\"}}",
		"{\"errorDetail\":{\"message\":\"denied\"}}\r\n\r\n",
		"{\"error\":\"\",\"done\":true,\"activityId\":7}\n{\"activityId\":\"\"}\n{\"activityId\":\"second\"}\n",
		"{\"type\":\"activity\",\"phase\":\"x\"}\n{\"service\":\"web\",\"phase\":\"up\",\"progressDetail\":{\"current\":1e308,\"total\":1e-308}}\n",
		"",
		"\n \n\t\n",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		want := factsOf(body)
		ctx, n := progressCtx(time.Nanosecond)
		res, err := readStream(ctx, string(body))
		plainRes, plainErr := readStream(context.Background(), string(body))
		if (err == nil) != (plainErr == nil) || (err != nil && err.Error() != plainErr.Error()) {
			t.Fatalf("errors differ with and without progress: %v / %v", err, plainErr)
		}
		checkNotes(t, n, want.events)
		if err != nil {
			if !want.failed || !strings.HasPrefix(err.Error(), "operation failed: ") || !strings.Contains(err.Error(), `"status":"failed"`) {
				t.Fatalf("error %v for a stream with failed=%v", err, want.failed)
			}
			return
		}
		if want.failed {
			t.Fatalf("a stream reporting an error succeeded: %v", res.Data)
		}
		if toolutil.JSONText(res.Data, "") != toolutil.JSONText(plainRes.Data, "") {
			t.Fatalf("results differ with and without progress:\n%v\n%v", res.Data, plainRes.Data)
		}
		checkSummary(t, res.Data, want)
	})
}

// checkSummary checks a successful stream's summary against its facts.
func checkSummary(t *testing.T, data map[string]any, want streamFacts) {
	t.Helper()
	status := "ended"
	switch {
	case want.done:
		status = "completed"
	case want.events == 0:
		status = "ok"
	}
	if data["status"] != status || data["events"] != want.events {
		t.Fatalf("status %v events %v, want %s %d", data["status"], data["events"], status, want.events)
	}
	if got, _ := data["activityId"].(string); got != want.activityID {
		t.Fatalf("activityId %q, want %q", got, want.activityID)
	}
	tail, _ := data["tail"].([]string)
	if len(tail) > 20 || len(tail) > want.events {
		t.Fatalf("tail of %d lines for %d events", len(tail), want.events)
	}
	for i, line := range tail {
		if line == "" || line != strings.TrimSpace(line) || (i > 0 && tail[i-1] == line) {
			t.Fatalf("tail line %d %q in %q", i, line, tail)
		}
	}
}

// checkNotes checks the notifications of one stream of events lines.
func checkNotes(t *testing.T, n *notes, events int) {
	t.Helper()
	got := n.all()
	if len(got) == 0 || len(got) > events+1 {
		t.Fatalf("%d notifications for %d events", len(got), events)
	}
	for i, p := range got {
		if i > 0 && p.Progress <= got[i-1].Progress {
			t.Fatalf("progress %v after %v", p.Progress, got[i-1].Progress)
		}
		if !utf8.ValidString(p.Message) || utf8.RuneCountInString(p.Message) > 200 || strings.ContainsAny(p.Message, "\n\r") || rawProblem(p.Message) != "" {
			t.Fatalf("message %q", p.Message)
		}
	}
	if last := got[len(got)-1]; last.Total < last.Progress {
		t.Fatalf("closing notification %v of %v", last.Progress, last.Total)
	}
}
