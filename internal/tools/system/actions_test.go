// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package system_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/coder/websocket"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/system"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func TestStats_IntervalQuery(t *testing.T) {
	var spec *toolutil.ActionSpec
	for _, s := range system.Specs() {
		if s.ID == system.ActionStats {
			spec = &s
		}
	}
	if spec == nil {
		t.Fatal("system.stats missing")
	}
	tests := []struct {
		name         string
		args         map[string]any
		wantInterval string
	}{
		{"interval", map[string]any{"intervalSeconds": float64(3)}, "3"},
		{"no interval", map[string]any{}, ""},
		{"zero interval", map[string]any{"intervalSeconds": float64(0)}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/agents/0/ws/system/stats" || r.URL.Query().Get("interval") != tt.wantInterval {
					t.Errorf("request = %s", r.URL)
				}
				c, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"cpuUsage":12.5}`))
				_ = c.Close(websocket.StatusNormalClosure, "")
			}))
			defer srv.Close()
			c, _ := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
			res, err := spec.Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, tt.args)
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if jsontree.Obj(t, res.Data, "sample")["cpuUsage"] != 12.5 {
				t.Fatalf("data = %v", res.Data)
			}
		})
	}
}

// spec returns the system action id from the domain's own declarations.
func spec(t *testing.T, id string) toolutil.ActionSpec {
	t.Helper()
	for _, s := range system.Specs() {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("%s missing", id)
	return toolutil.ActionSpec{}
}

// d47 reports the first rune of s outside D47 text (printable ASCII, no
// semicolon), or -1.
func d47(s string) rune {
	for _, r := range s {
		if r < 0x20 || r > 0x7e || r == ';' {
			return r
		}
	}
	return -1
}

// TestUsage_ArcaneV321 holds the usage notes to what Arcane v3.2.1 does
// (backend/internal/system handler.go and service.go, children/prune and
// children/upgrade, api/ws/system_stats.go at v3.2.1). Each note stays D47
// text.
// sentenceJoint finds a sentence end glued to the next sentence.
var sentenceJoint = regexp.MustCompile(`[a-z)]\.[A-Z]`)

func TestUsage_ArcaneV321(t *testing.T) {
	cases := []struct {
		id   string
		want []string
		not  []string
	}{
		{system.ActionPruneAll, []string{"one environment", "since Arcane v3.3.0 an unknown one is refused with 422", "an older Arcane does not refuse it", "refuses it before calling", "Containers go first", "returns its activityId instead", "Needs system:prune"}, nil},
		{system.ActionContainersLifecycle, []string{"up to five at a time", "exited or created", "already stopped ones included", "containers:start (startall, startstopped) or containers:stop (stopall)", "activityId", "500 when it cannot list", "whose PODMAN_SYSTEMD_UNIT label names a loaded systemd unit that owns it through that unit, a quadlet's or not, as container.lifecycle stop does: the unit of a .container quadlet removes its container and that container's anonymous volumes (named volumes stay)", "the unit of a .kube quadlet or of Podman's podman-kube@ template stops at the first of its containers stopped and runs podman kube down", "or whose ID starts with such a name"}, []string{"otherwise stops with its containers"}},
		{system.ActionConvertDockerRun, []string{"and serviceName. A command line", "400 Failed to parse docker run command", "cannot convert 500", "Needs containers:create"}, []string{"unterminated quote", "serviceName, A"}},
		{system.ActionDockerInfo, []string{"gitCommit, goVersion and buildTime", "cgroup limits", "500"}, nil},
		{system.ActionDiskUsage, []string{"unusedImagesBytes", "buildCacheBytes", "unusedVolumesBytes", "stoppedContainersBytes", "images all, volumes all, containers stopped and buildCache unused", "fails the call with 500"}, []string{"docker system df"}},
		{system.ActionHealth, []string{"503", "status ok"}, nil},
		{system.ActionUpgradeCheck, []string{"not that a newer version exists", "error true", "Podman Quadlet", "local Docker disabled", "since Arcane v3.5.0, Arcane run as a Docker Swarm service", "An older Arcane or agent run as a Swarm service answers canUpgrade true"}, nil},
		{system.ActionUpgrade, []string{"registry credentials", "over TCP", "alias arcane-upgrader", "label=disable", "targetVersion does not change it", "after the pull, before the upgrader starts", "409", "an Arcane run from a Podman Quadlet unit or, since Arcane v3.5.0, as a Docker Swarm service", "An older Arcane or agent does not refuse as a Swarm service and would replace the container of its task", "500"}, []string{"joins Arcane's user-defined network with the alias"}},
		{system.ActionUpgradeJobStart, []string{"up to 16 at a time", "skipped_offline", "v3.2.0 and later ignore. On those older releases", "400 naming it", "409", "no environments to upgrade"}, []string{"does not answer is skipped"}},
		{system.ActionUpgradeJobGet, []string{"pending_restart", "environmentName", "skipped_offline", "404 no upgrade job found", "system:read"}, []string{"an agent answers 400"}},
		{system.ActionUpgradeProgress, []string{"replay true", "without restarting the instance", "last 15 minutes", "percent 100"}, nil},
		{system.ActionStats, []string{"diskUsage and diskTotal are sums over every entry of disks", "diskUsagePath", "/app/data/projects", "boot partitions and read-only images left out", "at most 60", "429", "shared by every user", "the traffic of Arcane's own container, not the host's, unless it uses host networking or HOST_PROC points at"}, []string{"Disk figures are those of the filesystem holding"}},
		{system.ActionMetrics, []string{"sums over every disk Arcane can see", "metricsSampleInterval", "metricsEnabled", "bucketSeconds", "the traffic of Arcane's own container, not the host's, unless it uses host networking or HOST_PROC points at"}, []string{"load average, network"}},
		{system.ActionTemperatures, []string{"above 150", "an empty answer is not a failure"}, nil},
	}
	for _, c := range cases {
		s := spec(t, c.id)
		for _, w := range c.want {
			if !strings.Contains(s.Usage, w) {
				t.Errorf("%s usage lacks %q: %s", c.id, w, s.Usage)
			}
		}
		for _, n := range c.not {
			if strings.Contains(s.Usage, n) {
				t.Errorf("%s usage still says %q", c.id, n)
			}
		}
		if r := d47(s.Usage); r >= 0 {
			t.Errorf("%s usage has %q, outside D47 text", c.id, r)
		}
		// Joined fragments: a sentence that ends without the space before
		// the next one.
		if m := sentenceJoint.FindString(s.Usage); m != "" {
			t.Errorf("%s usage joins two sentences at %q", c.id, m)
		}
	}
	if d := spec(t, system.ActionPruneAll).Description; !strings.Contains(d, "build cache") || strings.Contains(d, "comma") {
		t.Errorf("prune_all description = %q", d)
	}
	for _, id := range []string{system.ActionStats, system.ActionMetrics} {
		if d := spec(t, id).Description; !strings.Contains(d, "its Arcane instance's own network traffic") {
			t.Errorf("%s description passes Arcane's network traffic off as the host's: %q", id, d)
		}
	}
}

// TestPruneAllParamNotes: what a prune keeps and what the cutoff of images
// compares (image/service.go PruneImages and children/prune/service.go
// pruneContainers at Arcane v3.5.0). Only images have an age that depends on
// the image store.
func TestPruneAllParamNotes(t *testing.T) {
	notes := spec(t, system.ActionPruneAll).ParamNotes
	for _, c := range []struct{ param, want string }{
		{"containers.mode", "since Arcane v3.5.0 a stopped container that a Podman quadlet manages is kept"},
		{"images", "a stopped one included, is kept"},
		{"images", "since Arcane v3.5.0 neither is its backup image"},
		{"images", "the base of an image that stays is not removed, but with two or more tags it loses them all"},
		{"images.until", "compares the date the image was built, so an old image pulled a moment ago goes too"},
		{"images.until", "when each tag was stored on the host"},
	} {
		note := notes[c.param].Description
		if !strings.Contains(strings.ToLower(note), strings.ToLower(c.want)) {
			t.Errorf("%s note lacks %q: %s", c.param, c.want, note)
		}
		if r := d47(note); r >= 0 {
			t.Errorf("%s note has %q, outside D47 text", c.param, r)
		}
	}
	for _, param := range []string{"containers.until", "networks.until", "buildCache.until"} {
		if note := notes[param].Description; note == "" || strings.Contains(note, "image") {
			t.Errorf("%s note = %q, want the cutoff without the image store", param, note)
		}
	}
}

// TestDestructive_SystemActions: a prune, a stop of every container and
// both upgrades ask for confirm, a start of every container and the reads
// never do.
func TestDestructive_SystemActions(t *testing.T) {
	cases := []struct {
		id   string
		args map[string]any
		want bool
	}{
		{system.ActionPruneAll, map[string]any{"volumes": map[string]any{"mode": "all"}}, true},
		{system.ActionContainersLifecycle, map[string]any{"action": "stopall"}, true},
		{system.ActionContainersLifecycle, map[string]any{"action": "startall"}, false},
		{system.ActionContainersLifecycle, map[string]any{"action": "startstopped"}, false},
		{system.ActionUpgrade, map[string]any{}, true},
		{system.ActionUpgradeJobStart, map[string]any{"environmentIds": []any{"0"}}, true},
		{system.ActionConvertDockerRun, map[string]any{"dockerRunCommand": "docker run nginx"}, false},
		{system.ActionDockerInfo, map[string]any{}, false},
		{system.ActionDiskUsage, map[string]any{}, false},
		{system.ActionHealth, map[string]any{}, false},
		{system.ActionStats, map[string]any{}, false},
		{system.ActionUpgradeCheck, map[string]any{}, false},
		{system.ActionUpgradeJobGet, map[string]any{}, false},
		{system.ActionUpgradeProgress, map[string]any{}, false},
	}
	for _, c := range cases {
		s := spec(t, c.id)
		if got := s.Destructive && s.DestructiveFor(c.args); got != c.want {
			t.Errorf("%s %v destructive = %v, want %v", c.id, c.args, got, c.want)
		}
	}
	if s := spec(t, system.ActionContainersLifecycle); !s.ConditionallyDestructive() {
		t.Error("containers_lifecycle should be destructive only for stopall")
	}
	for _, id := range []string{system.ActionUpgradeProgress, system.ActionStats} {
		if s := spec(t, id); s.Mutating || !s.Idempotent {
			t.Errorf("%s: mutating=%v idempotent=%v, want a read", id, s.Mutating, s.Idempotent)
		}
	}
}

// TestConfirmNotes: each destructive call carries the note the user reads
// before approving, a start of every container none, and every note is D47
// text.
func TestConfirmNotes(t *testing.T) {
	cases := []struct {
		id   string
		args map[string]any
		want string
	}{
		{system.ActionPruneAll, map[string]any{"volumes": map[string]any{"mode": "all"}}, "pruned volumes lose their data"},
		{system.ActionContainersLifecycle, map[string]any{"action": "stopall"}, "except Arcane's own and its internal helpers"},
		{system.ActionContainersLifecycle, map[string]any{"action": "stopall"}, "the units of .kube quadlets (and podman-kube@ units) stop too and run podman kube down"},
		// kube down reads volumes only from kind Pod documents and
		// PersistentVolumeClaims (Podman v5.8.0 play.go:1711-1767), and
		// removes a secret by name or ID prefix (SecretRm, :1813).
		{system.ActionContainersLifecycle, map[string]any{"action": "stopall"}, "Secrets, or whose ID starts with such a name, are deleted (for a .kube quadlet with KubeDownForce=true in [Kube], also the volumes named like its PersistentVolumeClaims and like the claims, ConfigMaps and Secrets its Pod documents mount, or the single volume whose name starts with such a name when no volume has that name)"},
		// A .container quadlet's ExecStop and ExecStopPost run podman rm -v
		// -f -i (Podman v5.8.0 quadlet.go:638-644).
		{system.ActionContainersLifecycle, map[string]any{"action": "stopall"}, "the units of .container quadlets stop and remove their containers with those containers' anonymous volumes (named volumes stay)"},
		{system.ActionContainersLifecycle, map[string]any{"action": "startall"}, ""},
		{system.ActionUpgrade, map[string]any{}, "drop until the new one is up"},
		{system.ActionUpgradeJobStart, map[string]any{"environmentIds": []any{"0"}}, "the manager itself last, which restarts"},
	}
	for _, c := range cases {
		s := spec(t, c.id)
		note := s.ConfirmNoteFor(c.args)
		if c.want == "" {
			if note != "" {
				t.Errorf("%s %v note = %q, want none", c.id, c.args, note)
			}
			continue
		}
		if !strings.Contains(note, c.want) {
			t.Errorf("%s %v note = %q, want %q", c.id, c.args, note, c.want)
		}
		if r := d47(note); r >= 0 {
			t.Errorf("%s note has %q, outside D47 text", c.id, r)
		}
	}
}

// TestContainersLifecycle_ConfirmOnlyForStopall: without confirm, stopall
// is refused before Arcane is called, the refusal saying when the action is
// destructive and carrying the note, and startall runs.
func TestContainersLifecycle_ConfirmOnlyForStopall(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != http.MethodPost || r.URL.Path != "/api/agents/0/system/containers" || r.URL.Query().Get("action") != "startall" {
			t.Errorf("request = %s %s", r.Method, r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"data":{"success":true,"started":["c1"],"activityId":"a1"}}`))
	}))
	defer srv.Close()
	c, _ := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
	deps := &toolutil.Deps{Client: c, EnvironmentID: "0"}
	s := catalogSpec(t, system.ActionContainersLifecycle)
	res := toolutil.Dispatch(context.Background(), deps, toolutil.Policy{}, toolutil.Call{Spec: s, Args: map[string]any{"action": "stopall"}})
	if text := resultText(res); !res.IsError || !strings.Contains(text, "destructive when") || !strings.Contains(text, "except Arcane's own") {
		t.Fatalf("stopall without confirm = %q", text)
	}
	if calls != 0 {
		t.Fatalf("stopall reached Arcane %d times", calls)
	}
	res = toolutil.Dispatch(context.Background(), deps, toolutil.Policy{}, toolutil.Call{Spec: s, Args: map[string]any{"action": "startall"}})
	if res.IsError || calls != 1 {
		t.Fatalf("startall without confirm = %q, calls %d", resultText(res), calls)
	}
}

// TestHealth_HeadPing runs system.health from the catalog: a HEAD of the
// environment's system/health with the operator's key, its status as the
// result, and Arcane's 503 (Docker not responding) as an error.
func TestHealth_HeadPing(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	spec, ok := cat.Lookup(system.ActionHealth)
	if !ok {
		t.Fatal("system.health missing")
	}
	if spec.Mutating || spec.Destructive || !spec.Idempotent {
		t.Fatalf("system.health: mutating=%v destructive=%v idempotent=%v, want a read", spec.Mutating, spec.Destructive, spec.Idempotent)
	}
	tests := []struct {
		name    string
		args    map[string]any
		env     string
		status  int
		wantErr string
	}{
		{"configured environment", map[string]any{}, "0", http.StatusOK, ""},
		{"named environment", map[string]any{"environmentId": "7"}, "7", http.StatusOK, ""},
		{"docker not responding", map[string]any{}, "0", http.StatusServiceUnavailable, "503 Service Unavailable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodHead || r.URL.Path != "/api/agents/"+tt.env+"/system/health" || r.Header.Get("X-API-Key") != "k" {
					t.Errorf("request = %s %s key=%q", r.Method, r.URL, r.Header.Get("X-API-Key"))
				}
				w.WriteHeader(tt.status)
			}))
			defer srv.Close()
			c, _ := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
			res, runErr := spec.Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, tt.args)
			if tt.wantErr != "" {
				if runErr == nil || !strings.Contains(runErr.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", runErr, tt.wantErr)
				}
				return
			}
			if runErr != nil {
				t.Fatalf("Run: %v", runErr)
			}
			if res.Data["status"] != "ok" || res.Data["httpStatus"] != http.StatusOK {
				t.Fatalf("data = %v", res.Data)
			}
		})
	}
}
