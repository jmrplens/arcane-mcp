// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// pullBurst is one group of x-json-stream lines Arcane writes at once.
type pullBurst struct {
	lines []string
	pause time.Duration // before the next burst
}

// fakePull is an Arcane whose image pull streams bursts of progress lines,
// flushing after each burst.
func fakePull(t *testing.T, bursts []pullBurst) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/agents/0/images/pull" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/x-json-stream")
		for _, b := range bursts {
			for _, l := range b.lines {
				_, _ = fmt.Fprintln(w, l)
			}
			_ = http.NewResponseController(w).Flush()
			time.Sleep(b.pause)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// progressLog collects the progress notifications a client receives.
type progressLog struct {
	mu  sync.Mutex
	got []*mcp.ProgressNotificationParams
}

func (l *progressLog) handle(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.got = append(l.got, req.Params)
}

func (l *progressLog) all() []*mcp.ProgressNotificationParams {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]*mcp.ProgressNotificationParams(nil), l.got...)
}

// connectWithProgress serves surface over an in-memory transport to a client
// that records progress notifications.
func connectWithProgress(t *testing.T, surface string, cat *actioncatalog.Catalog, d *toolutil.Deps) (*mcp.ClientSession, *progressLog) {
	t.Helper()
	server, err := wiring.NewServer(cat, d, wiring.Options{Surface: surface})
	if err != nil {
		t.Fatal(err)
	}
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(context.Background(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	log := &progressLog{}
	client := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "c"}, &mcp.ClientOptions{ProgressNotificationHandler: log.handle})
	cs, err := client.Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close(); _ = ss.Wait() })
	return cs, log
}

// pullCall is image.pull on surface, with a progress token unless token is
// nil.
func pullCall(surface string, token any) *mcp.CallToolParams {
	args := map[string]any{"imageName": "nginx"}
	p := &mcp.CallToolParams{}
	switch surface {
	case config.SurfaceDynamic:
		p.Name, p.Arguments = "arcane_execute_action", map[string]any{"action": "image.pull", "params": args}
	case config.SurfaceMeta:
		p.Name, p.Arguments = actioncatalog.MetaToolName("image"), map[string]any{"action": "pull", "params": args}
	default:
		p.Name, p.Arguments = actioncatalog.IndividualToolName("image.pull"), args
	}
	if token != nil {
		p.SetProgressToken(token)
	}
	return p
}

func resultText(r *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range r.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func TestProgress_ImagePull_NotifiesRateLimited_OnEverySurface(t *testing.T) {
	t.Parallel()
	cat := catalog(t)
	// 3 bursts of 40 lines 700 ms apart: rate limiting keeps one
	// notification per burst (the first line of each, 700 ms > 500 ms after
	// the previous one) plus the final one, out of 121 lines.
	var bursts []pullBurst
	for b := range 3 {
		var lines []string
		for i := range 40 {
			lines = append(lines, fmt.Sprintf(`{"id":"layer%d","status":"Downloading","progressDetail":{"current":%d,"total":40}}`, b, i+1))
		}
		bursts = append(bursts, pullBurst{lines: lines, pause: 700 * time.Millisecond})
	}
	bursts[2].lines = append(bursts[2].lines, `{"done":true}`)
	bursts[2].pause = 0
	url := fakePull(t, bursts)

	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(t *testing.T) {
			t.Parallel()
			cs, log := connectWithProgress(t, surface, cat, deps(t, url))
			res, err := cs.CallTool(context.Background(), pullCall(surface, "pull-1"))
			if err != nil || res.IsError {
				t.Fatalf("pull: %v %s", err, resultText(res))
			}
			checkPullProgress(t, waitFinal(t, log))
		})
	}
}

// waitFinal waits for the final notification: it precedes the result on
// the wire, but the client handles notifications asynchronously.
func waitFinal(t *testing.T, log *progressLog) []*mcp.ProgressNotificationParams {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		got := log.all()
		if n := len(got); n > 0 && strings.HasPrefix(got[n-1].Message, "completed") {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("no final notification: %+v", got)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// checkPullProgress checks the notifications of the three-burst pull.
func checkPullProgress(t *testing.T, got []*mcp.ProgressNotificationParams) {
	t.Helper()
	if len(got) < 3 || len(got) > 5 {
		t.Fatalf("%d notifications for 121 lines, want about one per burst plus the final one: %+v", len(got), got)
	}
	for i, p := range got {
		if p.ProgressToken != "pull-1" {
			t.Errorf("token = %v", p.ProgressToken)
		}
		if i > 0 && p.Progress <= got[i-1].Progress {
			t.Errorf("progress not increasing: %v then %v", got[i-1].Progress, p.Progress)
		}
	}
	if got[0].Message != "layer0 Downloading: 2%" {
		t.Errorf("first message = %q", got[0].Message)
	}
	if last := got[len(got)-1]; last.Message != "completed (121 event(s))" || last.Progress != 121 || last.Total != 121 {
		t.Errorf("final = %+v", last)
	}
}

func TestProgress_NoToken_NoNotificationsSameResult(t *testing.T) {
	cat := catalog(t)
	url := fakePull(t, []pullBurst{{lines: []string{`{"status":"Pulling"}`, `{"done":true}`}}})
	cs, log := connectWithProgress(t, config.SurfaceDynamic, cat, deps(t, url))
	plain, err := cs.CallTool(context.Background(), pullCall(config.SurfaceDynamic, nil))
	if err != nil || plain.IsError {
		t.Fatalf("pull: %v", err)
	}
	if got := log.all(); len(got) != 0 {
		t.Fatalf("notifications without a token: %+v", got)
	}
	tracked, err := cs.CallTool(context.Background(), pullCall(config.SurfaceDynamic, 7))
	if err != nil || tracked.IsError {
		t.Fatalf("pull: %v", err)
	}
	if resultText(plain) != resultText(tracked) {
		t.Fatalf("results differ:\n%s\n%s", resultText(plain), resultText(tracked))
	}
}

func TestNewServer_Implementation_AndInstructions(t *testing.T) {
	cat := catalog(t)
	srv, _ := fakeArcane(t)
	c, err := surfacecall.Connect(context.Background(), config.SurfaceMeta, cat, deps(t, srv.URL), toolutil.Policy{SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	init := c.Session.InitializeResult()
	info := init.ServerInfo
	if info.Name != "arcane-mcp" || info.Title != "Arcane MCP Server" || info.WebsiteURL != wiring.WebsiteURL || info.Description == "" {
		t.Fatalf("serverInfo = %+v", info)
	}
	for _, want := range []string{"arcane_<domain>", "Safe mode is on", "configured environment (0)", "arcane://tools/{id}"} {
		if !strings.Contains(init.Instructions, want) {
			t.Errorf("instructions lack %q: %s", want, init.Instructions)
		}
	}
}

func TestInstructions_FromOptions(t *testing.T) {
	tests := []struct {
		name    string
		opts    wiring.Options
		env     string
		want    []string
		notWant []string
	}{
		{
			name:    "default surface is dynamic",
			opts:    wiring.Options{},
			want:    []string{"arcane_find_action", "arcane_execute_action", "arcane://tools.", "confirm=true", "defaults to the configured environment."},
			notWant: []string{"Read-only", "Safe mode", "arcane_<domain>"},
		},
		{
			name:    "meta",
			opts:    wiring.Options{Surface: config.SurfaceMeta},
			want:    []string{"arcane_<domain>", "action", "params", "arcane://tools/{id}"},
			notWant: []string{"arcane_find_action"},
		},
		{
			name: "individual, read-only and safe mode",
			opts: wiring.Options{
				Surface: config.SurfaceIndividual,
				Catalog: actioncatalog.Options{ReadOnly: true},
				Policy:  toolutil.Policy{SafeMode: true},
			},
			env:     "3",
			want:    []string{"arcane_<domain>_<action>", "Read-only mode is on", "Safe mode is on", "environment (3)"},
			notWant: []string{"confirm=true"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := wiring.Instructions(tt.opts, tt.env)
			for _, w := range tt.want {
				if !strings.Contains(got, w) {
					t.Errorf("instructions lack %q: %s", w, got)
				}
			}
			for _, w := range tt.notWant {
				if strings.Contains(got, w) {
					t.Errorf("instructions contain %q: %s", w, got)
				}
			}
		})
	}
}

func TestNewServer_WithoutDeps_UnknownSurfaceRefused(t *testing.T) {
	cat := catalog(t)
	if _, err := wiring.NewServer(cat, nil, wiring.Options{Surface: "bogus"}); err == nil || !strings.Contains(err.Error(), `unknown tool surface "bogus"`) {
		t.Fatalf("err = %v", err)
	}
}
