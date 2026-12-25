// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// notes records the progress notifications a reporter sends.
type notes struct {
	mu   sync.Mutex
	got  []*mcp.ProgressNotificationParams
	fail error
}

func (n *notes) NotifyProgress(_ context.Context, p *mcp.ProgressNotificationParams) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.got = append(n.got, p)
	return n.fail
}

func (n *notes) all() []*mcp.ProgressNotificationParams {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]*mcp.ProgressNotificationParams(nil), n.got...)
}

func (n *notes) messages() []string {
	var out []string
	for _, p := range n.all() {
		out = append(out, p.Message)
	}
	return out
}

// progressCtx returns a context whose reporter records into a fresh notes,
// sending every update (a negative interval) unless interval is given.
func progressCtx(interval time.Duration) (context.Context, *notes) {
	n := &notes{}
	if interval == 0 {
		interval = -1
	}
	return toolutil.WithProgress(context.Background(), toolutil.NewProgress(n, "tok", interval)), n
}

func TestNewProgress_NoTokenOrNotifier_Nil(t *testing.T) {
	tests := []struct {
		name     string
		notifier toolutil.ProgressNotifier
		token    any
	}{
		{"no token", &notes{}, nil},
		{"no notifier", nil, "tok"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := toolutil.NewProgress(tt.notifier, tt.token, 0)
			if p != nil || p.Active() {
				t.Fatalf("NewProgress = %v, want nil", p)
			}
			// A nil reporter is safe to use and leaves the context alone.
			p.Update(context.Background(), 1, 0, "x")
			p.Done(context.Background(), 1, 0, "x")
			ctx := context.Background()
			if toolutil.WithProgress(ctx, p) != ctx || toolutil.ProgressFrom(ctx) != nil {
				t.Fatal("a nil reporter changed the context")
			}
		})
	}
}

func TestProgress_RateLimitAndFinal(t *testing.T) {
	tests := []struct {
		name     string
		interval time.Duration
		run      func(ctx context.Context, p *toolutil.Progress)
		want     []float64 // progress values sent
		total    float64   // total of the last notification
		message  string    // message of the last notification
	}{
		{
			name: "updates within an interval collapse into the first", interval: time.Hour,
			run: func(ctx context.Context, p *toolutil.Progress) {
				for i := 1; i <= 5; i++ {
					p.Update(ctx, float64(i), 0, "step")
				}
				p.Done(ctx, 5, 0, "done")
			},
			want: []float64{1, 5}, total: 5, message: "done",
		},
		{
			name: "values that do not increase are dropped", interval: -1,
			run: func(ctx context.Context, p *toolutil.Progress) {
				p.Update(ctx, 2, 10, "a")
				time.Sleep(time.Millisecond)
				p.Update(ctx, 2, 10, "b")
				p.Update(ctx, 1, 10, "c")
				time.Sleep(time.Millisecond)
				p.Update(ctx, 3, 10, "d")
				p.Done(ctx, 4, 10, "done")
			},
			want: []float64{2, 3, 4}, total: 10, message: "done",
		},
		{
			name: "final after the same value still increases", interval: time.Hour,
			run: func(ctx context.Context, p *toolutil.Progress) {
				p.Update(ctx, 7, 0, "last line")
				p.Done(ctx, 7, 0, "completed")
			},
			want: []float64{7, 8}, total: 8, message: "completed",
		},
		{
			name: "a fractional last value is followed by the next integer", interval: time.Hour,
			run: func(ctx context.Context, p *toolutil.Progress) {
				p.Update(ctx, 2.5, 0, "half")
				p.Done(ctx, 2, 0, "completed")
			},
			want: []float64{2.5, 3}, total: 3, message: "completed",
		},
		{
			name: "a second stage continues above the first", interval: -1,
			run: func(ctx context.Context, p *toolutil.Progress) {
				p.Update(ctx, 1, 4, "first stage")
				p.Done(ctx, 3, 4, "first done")
				p.Update(ctx, 1, 10, "second stage")
				p.Done(ctx, 2, 0, "second done")
			},
			want: []float64{1, 3, 4, 5}, total: 5, message: "second done",
		},
		{
			// Generous margins: Windows' clock advances in steps of up to
			// 15.6 ms, and a loaded runner may pause a goroutine.
			name: "an update is sent once the interval has passed", interval: 100 * time.Millisecond,
			run: func(ctx context.Context, p *toolutil.Progress) {
				p.Update(ctx, 1, 0, "a")
				p.Update(ctx, 2, 0, "within the interval")
				time.Sleep(250 * time.Millisecond)
				p.Update(ctx, 3, 0, "after the interval")
			},
			want: []float64{1, 3}, total: 0, message: "after the interval",
		},
		{
			name: "default interval when none is given", interval: 0,
			run: func(ctx context.Context, p *toolutil.Progress) {
				p.Update(ctx, 1, 0, "a")
				p.Update(ctx, 2, 0, "b")
			},
			want: []float64{1}, total: 0, message: "a",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n := &notes{}
			p := toolutil.NewProgress(n, 42, tt.interval)
			ctx := toolutil.WithProgress(context.Background(), p)
			if toolutil.ProgressFrom(ctx) != p || !p.Active() {
				t.Fatal("the reporter is not in the context")
			}
			tt.run(ctx, p)
			got := n.all()
			checkSeries(t, got, tt.want)
			last := got[len(got)-1]
			if !near(last.Total, tt.total) || last.Message != tt.message {
				t.Errorf("last = %+v, want total %v message %q", last, tt.total, tt.message)
			}
		})
	}
}

// near reports got equal to want, within float rounding.
func near(got, want float64) bool { return got >= want-1e-9 && got <= want+1e-9 }

// checkSeries checks the progress values sent: about want, under token 42,
// strictly increasing.
func checkSeries(t *testing.T, got []*mcp.ProgressNotificationParams, want []float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("sent %d notifications (%+v), want %d", len(got), got, len(want))
	}
	for i, w := range want {
		if got[i].ProgressToken != 42 {
			t.Errorf("token = %v", got[i].ProgressToken)
		}
		if i > 0 && got[i].Progress <= got[i-1].Progress {
			t.Errorf("progress not strictly increasing: %v then %v", got[i-1].Progress, got[i].Progress)
		}
		if !near(got[i].Progress, w) {
			t.Errorf("progress[%d] = %v, want %v", i, got[i].Progress, w)
		}
	}
}

func TestProgress_CancelledOrFailing_NeverFailsTheCall(t *testing.T) {
	n := &notes{fail: errors.New("session gone")}
	p := toolutil.NewProgress(n, "t", -1)
	p.Update(context.Background(), 1, 0, "sent, error ignored")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p.Update(ctx, 2, 0, "not sent")
	p.Done(ctx, 3, 0, "not sent")
	if msgs := n.messages(); len(msgs) != 1 || msgs[0] != "sent, error ignored" {
		t.Fatalf("messages = %q", msgs)
	}
}

// TestProgress_Log: a notification that fails is logged with its error, and
// one that is sent logs nothing.
func TestProgress_Log(t *testing.T) {
	var log bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	toolutil.NewProgress(&notes{}, "t", -1).Update(context.Background(), 1, 0, "sent")
	if log.Len() != 0 {
		t.Errorf("a notification that was sent logged %q", log.String())
	}
	toolutil.NewProgress(&notes{fail: errors.New("session gone")}, "t", -1).Update(context.Background(), 1, 0, "lost")
	if got := log.String(); !strings.Contains(got, "progress notification not sent") || !strings.Contains(got, "session gone") {
		t.Errorf("a notification that failed logged %q", got)
	}
}

func TestProgress_Message_NormalizedFoldedTruncated(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"plain", "pulling layer", "pulling layer"},
		{"ansi and control bytes", "\x1b[31mStep 1/2\x1b[0m\a done\x00", "Step 1/2 done"},
		{"line breaks and spaces folded", "line one\r\n  line two\n\tthree ", "line one line two three"},
		{"bidi controls", "safe\u202eexe.txt", "safeexe.txt"},
		{"long", strings.Repeat("é", 500), strings.Repeat("é", 197) + "..."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, n := progressCtx(0)
			toolutil.ProgressFrom(ctx).Update(ctx, 1, 0, tt.in)
			msg := n.messages()[0]
			if msg != tt.want {
				t.Fatalf("message = %q, want %q", msg, tt.want)
			}
			if utf8.RuneCountInString(msg) > 200 {
				t.Fatalf("message of %d runes", utf8.RuneCountInString(msg))
			}
		})
	}
}

// readStream reads an x-json-stream response in a call with ctx.
func readStream(ctx context.Context, body string) (*toolutil.Result, error) {
	resp := response(http.StatusOK, "application/x-json-stream", body)
	defer func() { _ = resp.Body.Close() }()
	return toolutil.ReadResponse(ctx, nil, resp)
}

func TestReadResponse_ProgressStream_ReportsProgress(t *testing.T) {
	pull := `{"type":"activity","activityId":"act-1"}
{"id":"abc","status":"Downloading","progressDetail":{"current":45,"total":100}}
{"id":"abc","status":"Downloading","progressDetail":{"current":250,"total":100}}
{"id":"abc","status":"Waiting","progressDetail":{}}
plain text
{"done":true}
`
	tests := []struct {
		name    string
		body    string
		want    []string
		wantErr bool
	}{
		{
			name: "pull with layer percentages",
			body: pull,
			want: []string{"working", "abc Downloading: 45%", "abc Downloading: 100%", "abc Waiting", "plain text", "done", "completed (6 event(s))"},
		},
		{
			name: "stream without completion marker",
			body: `{"stream":"Step 1/2"}` + "\n" + `{}` + "\n",
			want: []string{"Step 1/2", "working", "stream ended (2 event(s))"},
		},
		{
			name: "raw build output normalized",
			body: "\x1b[1mStep 1/2\x1b[0m\r  running\n" + `{"stream":"Step 2/2\n\u001b[32mok\u001b[0m"}` + "\n",
			want: []string{"Step 1/2 running", "Step 2/2 ok", "stream ended (2 event(s))"},
		},
		{
			name:    "failure",
			body:    `{"status":"Pulling"}` + "\n" + `{"error":"manifest unknown"}` + "\n",
			want:    []string{"Pulling", "error: manifest unknown", "failed after 2 event(s): manifest unknown"},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, n := progressCtx(0)
			withRes, withErr := readStream(ctx, tt.body)
			if got := n.messages(); strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Fatalf("messages = %q, want %q", got, tt.want)
			}
			// The result is the same with and without a progress token.
			plainRes, plainErr := readStream(context.Background(), tt.body)
			if (withErr != nil) != tt.wantErr || (plainErr != nil) != tt.wantErr {
				t.Fatalf("errors = %v / %v", withErr, plainErr)
			}
			if tt.wantErr {
				if withErr.Error() != plainErr.Error() {
					t.Fatalf("errors differ: %v / %v", withErr, plainErr)
				}
				return
			}
			if toJSON(t, withRes.Data) != toJSON(t, plainRes.Data) {
				t.Fatalf("results differ:\n%v\n%v", withRes.Data, plainRes.Data)
			}
		})
	}
}

// cutBody is a response body whose request ran out of time after data.
type cutBody struct{ data io.Reader }

func (b *cutBody) Read(p []byte) (int, error) {
	n, err := b.data.Read(p)
	if errors.Is(err, io.EOF) {
		err = context.DeadlineExceeded
	}
	return n, err
}

func (b *cutBody) Close() error { return nil }

// A stream cut by the timeout of its own request, whose context has ended,
// still tells the client: the last notification goes out with the context of
// the call, which goes on.
func TestReadResponse_ProgressStreamCutByRequestTimeout_ReportsTheEnd(t *testing.T) {
	ctx, n := progressCtx(0)
	reqCtx, cancel := context.WithCancel(ctx)
	cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, "http://127.0.0.1/", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp := response(http.StatusOK, "application/x-json-stream", "")
	resp.Request, resp.Body = req, &cutBody{strings.NewReader(`{"status":"Pulling"}` + "\n")}
	defer func() { _ = resp.Body.Close() }()
	if _, err = toolutil.ReadResponse(ctx, nil, resp); err == nil || !strings.Contains(err.Error(), "stream interrupted: context deadline exceeded") {
		t.Fatalf("err = %v, want the interruption", err)
	}
	want := []string{"Pulling", "failed after 1 event(s): stream interrupted: context deadline exceeded"}
	if got := n.messages(); !slices.Equal(got, want) {
		t.Errorf("messages = %q, want %q", got, want)
	}
}

func TestCollectWS_Progress(t *testing.T) {
	tests := []struct {
		name     string
		opts     toolutil.CollectOptions
		want     []string
		lastTot  float64
		lastProg float64
	}{
		{
			name:     "unit and expected count",
			opts:     toolutil.CollectOptions{MaxMessages: 2, Unit: "sample", ExpectedMessages: 2},
			want:     []string{"received 1 sample(s)", "received 2 sample(s)", "collected 2 sample(s): message limit reached"},
			lastTot:  3,
			lastProg: 3,
		},
		{
			name: "no unit sends nothing",
			opts: toolutil.CollectOptions{MaxMessages: 2},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn := wsDial(t, func(ctx context.Context, c *websocket.Conn) {
				send(ctx, c, websocket.MessageText, "a", "b", "c")
				waitClientClose(ctx, c)
			})
			ctx, n := progressCtx(0)
			msgs, _, err := toolutil.CollectWS(ctx, conn, tt.opts)
			if err != nil || len(msgs) != 2 {
				t.Fatalf("CollectWS = %d messages, %v", len(msgs), err)
			}
			if got := n.messages(); strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Fatalf("messages = %q, want %q", got, tt.want)
			}
			if all := n.all(); len(all) > 0 {
				last := all[len(all)-1]
				if !near(last.Total, tt.lastTot) || last.Progress < tt.lastProg {
					t.Fatalf("last = %+v", last)
				}
			}
		})
	}
}
