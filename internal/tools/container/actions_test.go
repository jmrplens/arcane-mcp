// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package container_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/netfixture"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/outputfit"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/container"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range container.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// fakeArcane serves the container list and the batched stats stream. It
// records the subscription the client sends.
type fakeArcane struct {
	list    string // body of the container list; "" answers 500
	batches []string
	close   bool // close the stream after the batches instead of waiting

	mu  sync.Mutex
	sub []string
}

func (f *fakeArcane) deps(t *testing.T) *toolutil.Deps {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/agents/0/containers":
			f.serveList(t, w, r)
		case "/api/agents/0/ws/containers/stats":
			f.serveStats(w, r)
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	return &toolutil.Deps{Client: c, EnvironmentID: "0"}
}

// serveList answers the container list.
func (f *fakeArcane) serveList(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	if f.list == "" {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if r.URL.Query().Get("includeInternal") != "true" {
		t.Errorf("list query = %v", r.URL.Query())
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, f.list)
}

// serveStats records the subscription, sends the batches, then closes or
// waits for the client to go.
func (f *fakeArcane) serveStats(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = c.CloseNow() }()
	_, data, err := c.Read(r.Context())
	if err != nil {
		return
	}
	var sub struct {
		ContainerIDs []string `json:"containerIds"`
	}
	_ = json.Unmarshal(data, &sub)
	f.mu.Lock()
	f.sub = sub.ContainerIDs
	f.mu.Unlock()
	for _, b := range f.batches {
		_ = c.Write(r.Context(), websocket.MessageText, []byte(b))
	}
	if f.close {
		_ = c.Close(websocket.StatusNormalClosure, "")
		return
	}
	for {
		if _, _, err = c.Read(r.Context()); err != nil {
			return
		}
	}
}

func (f *fakeArcane) subscription() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sub
}

const running = `{"success":true,"data":[{"id":"aaa","state":"running"},{"id":"bbb","state":"exited"},{"id":"ccc","state":"running"}]}`

func TestStatsAll_SubscribesToRunningContainers(t *testing.T) {
	f := &fakeArcane{list: running, batches: []string{`{"aaa":{"cpuPercent":1}}`}}
	res, err := spec(t, container.ActionStatsAll).Run(context.Background(), f.deps(t), map[string]any{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := strings.Join(f.subscription(), ","); got != "aaa,ccc" {
		t.Fatalf("subscription = %q", got)
	}
	if res.Data["count"] != 1 || res.Data["containers"] != 2 || res.Data["sample"] == nil || res.Data["stopped"] != string(toolutil.StopMaxMessages) {
		t.Fatalf("data = %v", res.Data)
	}
	outputfit.Check(t, container.ActionStatsAll, res.Data)
}

func TestStatsAll_ExplicitIDsAndSeveralBatches(t *testing.T) {
	f := &fakeArcane{batches: []string{`{"x":1}`, `not json`}, close: true}
	res, err := spec(t, container.ActionStatsAll).Run(context.Background(), f.deps(t), map[string]any{"containerIds": []any{"x"}, "samples": 5})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	samples, _ := res.Data["samples"].([]any)
	if len(samples) != 2 || samples[1] != "not json" || res.Data["stopped"] != string(toolutil.StopClosed) {
		t.Fatalf("data = %v", res.Data)
	}
	if got := f.subscription(); len(got) != 1 || got[0] != "x" {
		t.Fatalf("subscription = %v", got)
	}
}

func TestStatsAll_NothingRunning_Note(t *testing.T) {
	f := &fakeArcane{list: `{"success":true,"data":[{"id":"a","state":"exited"}]}`}
	res, err := spec(t, container.ActionStatsAll).Run(context.Background(), f.deps(t), nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Data["count"] != 0 || !strings.Contains(jsontree.Str(t, res.Data, "note"), "No container is running") {
		t.Fatalf("data = %v", res.Data)
	}
	outputfit.Check(t, container.ActionStatsAll, res.Data)
}

func TestStatsAll_Failures(t *testing.T) {
	noEnv := (&fakeArcane{}).deps(t)
	noEnv.EnvironmentID = ""
	unauth := (&fakeArcane{}).deps(t)
	unauth.EnvironmentID = "9" // the fake rejects other environments
	tests := []struct {
		name string
		deps *toolutil.Deps
		args map[string]any
		want string
	}{
		{"bad args", (&fakeArcane{}).deps(t), map[string]any{"samples": "x"}, "decode params"},
		{"no environment", noEnv, map[string]any{}, "environmentId is required"},
		{"list fails", (&fakeArcane{}).deps(t), map[string]any{}, "list running containers"},
		{"stream refused", unauth, map[string]any{"containerIds": []any{"a"}}, "401"},
		{"no batch", (&fakeArcane{close: true}).deps(t), map[string]any{"containerIds": []any{"a"}, "seconds": 2}, "no sample received within 2s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := spec(t, container.ActionStatsAll).Run(context.Background(), tt.deps, tt.args)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
}

// A stream that accepts the upgrade but cannot take the subscription fails
// the call, naming the subscription, and reads nothing.
func TestStatsAll_SubscriptionNotSent_ReportsIt(t *testing.T) {
	requests := make(chan *http.Request, 1)
	c, err := arcane.New(arcane.Options{BaseURL: "http://arcane.invalid", APIKey: "k", HTTPClient: &http.Client{Transport: netfixture.FailingWebSocket{Requests: requests}}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = spec(t, container.ActionStatsAll).Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, map[string]any{"containerIds": []any{"a"}})
	if err == nil || !strings.HasPrefix(err.Error(), "subscribe to container stats: ") || !strings.Contains(err.Error(), netfixture.ErrPlantedWrite.Error()) {
		t.Fatalf("err = %v", err)
	}
	if r := <-requests; r.URL.Path != "/api/agents/0/ws/containers/stats" {
		t.Errorf("dialed %q", r.URL.Path)
	}
}

func TestStatsAll_DroppedStream_ReturnsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		_, _, _ = c.Read(r.Context())
		_ = c.CloseNow()
	}))
	defer srv.Close()
	c, _ := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
	_, err := spec(t, container.ActionStatsAll).Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, map[string]any{"containerIds": []any{"a"}})
	if err == nil || !strings.Contains(err.Error(), "no sample received within 10s (stream ended without a close frame") {
		t.Fatalf("err = %v", err)
	}
}

// TestStatsAll_AbnormalEnd: a stream the agent refuses (1014) and a batch
// that carries Arcane's error instead of samples are errors, not answers.
func TestStatsAll_AbnormalEnd(t *testing.T) {
	tests := []struct {
		name  string
		batch string
		code  websocket.StatusCode
		want  string
	}{
		{"refused by the agent", "", websocket.StatusBadGateway, "could not open the stream on this environment"},
		{"broken after a batch", `{"samples":{}}`, websocket.StatusInternalError, "the stream did not end normally"},
		{"error batch", `{"samples":{},"error":"Failed to sample container stats: boom"}`, websocket.StatusNormalClosure, "arcane sent an error instead of a sample: Failed to sample container stats: boom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				c, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				_, _, _ = c.Read(r.Context())
				if tt.batch != "" {
					_ = c.Write(r.Context(), websocket.MessageText, []byte(tt.batch))
				}
				_ = c.Close(tt.code, "")
			}))
			defer srv.Close()
			c, err := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
			if err != nil {
				t.Fatal(err)
			}
			res, err := spec(t, container.ActionStatsAll).Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"},
				map[string]any{"containerIds": []any{"a"}, "samples": 2})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("res = %v, err = %v, want containing %q", res, err, tt.want)
			}
		})
	}
}

func TestSpecs_HandWrittenActionsHaveHandlers(t *testing.T) {
	for _, id := range []string{container.ActionLogs, container.ActionStats, container.ActionStatsAll, container.ActionExec} {
		s := spec(t, id)
		if s.Handler == nil || s.InputSchema == nil {
			t.Errorf("%s lacks a handler or schema", id)
		}
		if err := s.Validate(); err != nil {
			t.Errorf("%s: %v", id, err)
		}
	}
}

// TestStatsAll_ByteLimit stops at the server's download limit, and with none
// set at the default one.
func TestStatsAll_ByteLimit(t *testing.T) {
	big := `"` + strings.Repeat("x", 1<<20) + `"`
	tests := []struct {
		name      string
		limit     int64
		batches   []string
		wantCount int
		wantStop  toolutil.StopReason
	}{
		{"configured", 10, []string{`{"aaaaaaaaaa":1}`, `{"bbbbbbbbbb":2}`}, 1, toolutil.StopMaxBytes},
		{"default", 0, []string{big, big, big, big, big}, 4, toolutil.StopMaxBytes},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeArcane{batches: tt.batches, close: true}
			deps := f.deps(t)
			deps.MaxDownloadBytes = tt.limit
			res, err := spec(t, container.ActionStatsAll).Run(context.Background(), deps, map[string]any{"containerIds": []any{"a"}, "samples": 10})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if res.Data["count"] != tt.wantCount || res.Data["stopped"] != string(tt.wantStop) {
				t.Fatalf("count = %v, stopped = %v", res.Data["count"], res.Data["stopped"])
			}
		})
	}
}

// TestStatsAll_DefaultWindow_IsTenSeconds waits for a batch that comes after
// a stream's default window (toolutil.DefaultStreamSeconds) with no seconds
// given: stats_all waits 10 seconds by default, so the batch arrives.
func TestStatsAll_DefaultWindow_IsTenSeconds(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		if _, _, err = c.Read(r.Context()); err != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(time.Duration(toolutil.DefaultStreamSeconds)*time.Second + 500*time.Millisecond):
		}
		_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"a":1}`))
		_ = c.Close(websocket.StatusNormalClosure, "")
	}))
	defer srv.Close()
	c, _ := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
	res, err := spec(t, container.ActionStatsAll).Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, map[string]any{"containerIds": []any{"a"}})
	if err != nil || res.Data["count"] != 1 {
		t.Fatalf("res = %v, err = %v", res, err)
	}
}

// TestDelete_ConfirmNote_OnlyWithVolumes: the note on named volumes is shown
// only when the call removes them (volumes=true), never for a plain delete.
func TestDelete_ConfirmNote_OnlyWithVolumes(t *testing.T) {
	s := spec(t, container.ActionDelete)
	for _, tc := range []struct {
		args map[string]any
		want bool
	}{
		{map[string]any{"containerId": "web", "volumes": true}, true},
		{map[string]any{"containerId": "web", "volumes": false}, false},
		{map[string]any{"containerId": "web"}, false},
	} {
		note := s.ConfirmNoteFor(tc.args)
		if got := strings.Contains(note, "named volumes"); got != tc.want {
			t.Errorf("ConfirmNoteFor(%v) = %q, want the note: %v", tc.args, note, tc.want)
		}
		if got := strings.Contains(note, "backup policies of the named volumes removed go too"); got != tc.want {
			t.Errorf("ConfirmNoteFor(%v) = %q, want the backup policies named: %v", tc.args, note, tc.want)
		}
	}
	// Docker removes the anonymous volumes with the container, before
	// Arcane's own volume delete, the one that clears policies, reaches them
	// (container/service.go DeleteContainer at Arcane v3.5.0).
	if !strings.Contains(s.Usage, "the backup policies of the named volumes removed go too, while those of the anonymous ones and every existing backup stay") {
		t.Errorf("container.delete usage does not say what happens to backup policies and backups: %s", s.Usage)
	}
}

// TestGenerateCompose_References: names and short IDs name a container too
// (container/handler.go GenerateCompose at Arcane v3.5.0).
func TestGenerateCompose_References(t *testing.T) {
	s := spec(t, container.ActionGenerateCompose)
	if want := "since Arcane v3.5.0 takes names and short IDs too and answers 404"; !strings.Contains(s.Usage, want) {
		t.Errorf("usage lacks %q: %s", want, s.Usage)
	}
	if note := s.ParamNotes["containerIds"].Description; !strings.Contains(note, "a name or a short ID works too") {
		t.Errorf("containerIds note = %q", note)
	}
}

// TestUsage_V321Notes: the usage notes carry what Arcane v3.2.1 changed for
// the domain (session end on streams, containerOperationTimeout, list
// narrowing for resource-scoped grants), and what switches the metrics
// history off in v3.4.1, and stay D47 text.
func TestUsage_V321Notes(t *testing.T) {
	for id, want := range map[string]string{
		container.ActionMetrics:   "the containerStatsEnabled setting, or ARCANE_CONTAINER_STATS_ENABLED",
		container.ActionLogs:      "session ends",
		container.ActionExec:      "session ends",
		container.ActionLifecycle: "containerOperationTimeout",
		container.ActionList:      "grant covers only some containers",
		// secretEnvKeys is filled by projects.RuntimeGlobalEnvKeys
		// (container/service.go:1689 at Arcane v3.4.2), whose runtime layer
		// holds secret global variables too since #5573. The field came with
		// v3.4.1 (types/container.go:343).
		container.ActionGet: "a secret provider's (marked since Arcane v3.4.1) or a secret global variable's (since v3.4.2), recently replaced ones included. Their values are hidden in config.env, and secretEnvNote says how many: includeSecretValues=true returns them. Only what Arcane marks is hidden.",
		// container.edit replaces the list whole, so its source keeps the
		// values container.get hides.
		container.ActionEditConfig:      "environment holds every value in the clear, those container.get hides included",
		container.ActionEdit:            "with the values of the variables secretEnvKeys names hidden, as in container.get",
		container.ActionRedeploy:        "with the values of the variables secretEnvKeys names hidden, as in container.get",
		container.ActionGenerateCompose: "with the environment of each container in the clear",
	} {
		u := spec(t, id).Usage
		if !strings.Contains(u, want) {
			t.Errorf("%s usage lacks %q: %s", id, want, u)
		}
		for _, r := range u {
			if r < 0x20 || r > 0x7e || r == ';' {
				t.Errorf("%s usage has %q, outside D47 text", id, r)
				break
			}
		}
	}
}

// A redeploy and an edit remove the old image when pruneAfterUpdating is on
// (container/service.go:1200 at Arcane v3.4.1), so both say it, and what
// keeps the image.
func TestPruneAfterUpdating_Help(t *testing.T) {
	for _, id := range []string{container.ActionRedeploy, container.ActionEdit} {
		u := spec(t, id).Usage
		for _, want := range []string{"pruneAfterUpdating setting on (off by default, since Arcane v3.4.0)", "its only tag included", "unless another container uses it"} {
			if !strings.Contains(u, want) {
				t.Errorf("%s usage lacks %q: %s", id, want, u)
			}
		}
	}
}

// The live batches and the recorded history give cpuPercent on the scale
// project.metrics states: BuildSample (kit.getarcane.app/docker v0.4.1)
// divides the container's CPU time by the whole host's, without Docker
// CLI's per-core multiplier, and clamps it to 0-100.
func TestCPUPercent_Scale(t *testing.T) {
	const scale = "cpuPercent (the share of all the host's CPU time, 100 is every core busy, not Docker CLI's 100 per core)"
	for _, id := range []string{container.ActionStatsAll, container.ActionMetrics} {
		if u := spec(t, id).Usage; !strings.Contains(u, scale) {
			t.Errorf("%s usage lacks %q: %s", id, scale, u)
		}
	}
}

// Arcane routes stop and restart of a running container to the unit its
// PODMAN_SYSTEMD_UNIT label names, a quadlet's or not, which for a .kube
// quadlet or a podman-kube@ unit is podman kube down and a replay of the
// manifest: the usage says so, that both ask, and what is read to know it
// (kubeunit_test.go tests the reads), while kill asks by its arguments.
func TestLifecycle_KubeQuadletContainer(t *testing.T) {
	s := spec(t, container.ActionLifecycle)
	for _, want := range []string{
		"whose PODMAN_SYSTEMD_UNIT label names a loaded systemd unit that owns its conmon process go through that unit, a quadlet's or not",
		"For a container of a .kube quadlet, or of a unit of Podman's podman-kube@ template (which labels every container it plays the same way), that unit is the whole manifest's",
		"stop runs podman kube down", "deletes the Podman secrets named like the Secrets it declares, or whose ID starts with such a name",
		"the volumes named like its PersistentVolumeClaims and like the claims, ConfigMaps and Secrets its Pod documents mount",
		// VolumeRm resolves each name with LookupVolume, which falls back
		// to the only volume whose name starts with it (Podman v5.8.0
		// sqlite_state.go:2219-2243).
		"its Pod documents mount, or the single volume whose name starts with such a name when no volume has that name)",
		"restart then plays the manifest again", "and both need confirm=true: stop runs",
		"this server reads the container before a stop or restart without confirm (containers:read) and, only when it has that label, the quadlet list (podman-quadlets:list), or the pod list (podman-pods:list)",
		"It asks too when it cannot tell", "Other containers do not ask, not even one of a systemd unit outside the quadlet list that plays a manifest",
	} {
		if !strings.Contains(s.Usage, want) {
			t.Errorf("usage lacks %q: %s", want, s.Usage)
		}
	}
	if s.DestructiveFor(map[string]any{"containerId": "web-app", "action": "stop"}) || !s.DestructiveFor(map[string]any{"containerId": "web-app", "action": "kill"}) {
		t.Error("stop asks by its arguments, or kill does not")
	}
	if got, want := s.DestructiveWhenText(), "action is kill, or action is stop or restart and the container belongs to a .kube quadlet or a podman-kube@ unit of a Podman host, or this server cannot tell"; got != want {
		t.Errorf("DestructiveWhenText = %q, want %q", got, want)
	}
	// A kill reaches the unit through the pod's exit policy, or at once
	// through the service container the unit waits on: the usage and the
	// kill's question name both, and no other action carries the note.
	for _, want := range []string{"kill goes to Podman, not to the unit", "waits on the manifest's service container (named by a 12-character hash and -service, listed like any container)", "stops that service container once none of its pods runs", "killing the service container, or that last container in the last running pod, ends the unit the same way"} {
		if !strings.Contains(s.Usage, want) {
			t.Errorf("usage lacks %q: %s", want, s.Usage)
		}
	}
	for _, want := range []string{"the Podman secrets named like its Secrets, or whose ID starts with such a name, are deleted", "its Pod documents mount, or the single volume whose name starts with such a name when no volume has that name)", "killing the service container of a .kube quadlet (named by a 12-character hash and -service)", "or the last container (other than the infra one) of the last running pod a .kube quadlet or a podman-kube@ unit played, ends the unit, which runs podman kube down", "Killing the service container of a podman-kube@ unit ends that unit too, and systemd runs its podman kube down only if it counts the exit as clean"} {
		if note := s.ConfirmNoteFor(map[string]any{"containerId": "web-app", "action": "kill"}); !strings.Contains(note, want) {
			t.Errorf("the kill's note = %q, want %q", note, want)
		}
	}
	if note := s.ConfirmNoteFor(map[string]any{"containerId": "web-app", "action": "stop"}); note != "" {
		t.Errorf("the stop's note = %q, want none", note)
	}
}
