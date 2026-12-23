// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// Scenarios of the diagnostics domain on Arcane v3.2.1. Nothing here
// changes state: the actions read the manager's own process (actors,
// goroutines, the diagnostics, actors and log WebSocket streams, the leak
// scan) or, for the pprof routes and the per-environment reports, the
// process of the environment asked for (the manager for 0, a remote
// environment's agent otherwise). CPU profiles and traces stay at one
// second, and no scenario prints a whole log, snapshot or stack dump: they
// can carry client addresses and user IDs.

// dgName is a resource name of this domain's v3 scenarios, unique to the
// run and surface: mcpe2e-diagnostics-<run>-<surface>-<label>.
func dgName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-diagnostics-%s-%s-%s", runID, t.Surface[:3], label)
}

// dgRemotes are manager a's remote environments: the agent over WebSocket,
// the edge, Swarm and Podman agents over gRPC.
var dgRemotes = []string{"agent", "edge", "swarm", "podman"}

// dgManagerCmdline is a manager's command line: the manager image's CMD.
// dgAgentCmdline is an agent container's, the agent image's CMD, and
// dgPodmanAgentCmdline the Podman host's agent, the ExecStart of
// test/e2e/podman/arcane-agent.service.
const (
	dgManagerCmdline     = "./arcane"
	dgAgentCmdline       = "./arcane-agent"
	dgPodmanAgentCmdline = "/usr/local/bin/arcane-agent"
)

// dgEnv is the ID of one of manager a's environments.
func dgEnv(role string) string { return estate.Managers["a"].Environments[role] }

// dgWant fails unless msg contains every one of want.
func dgWant(t *T, what, msg string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(msg, w) {
			t.Fatalf("%s = %.400q, want it to contain %q", what, msg, w)
		}
	}
}

// dgGzip reports whether b starts with the gzip magic (pprof protobufs are
// gzipped).
func dgGzip(b []byte) bool { return len(b) > 2 && b[0] == 0x1f && b[1] == 0x8b }

// TestDiagnosticsV3_Runtime covers the reports that need diagnostics:read:
// the actor report of the manager and of every remote environment (each
// answered by its agent, which names itself environment 0), the goroutine
// report (groups largest first that add up to the total), the actors
// stream (one entry per environment, each named), the snapshot stream
// (runtime figures, the call's own WebSocket listed, samples 2 s apart),
// the leak scan with its 30 s cache and the refusal of the commands Arcane
// v3.2.0 dropped, and the server logs, which Arcane v3.2.1 drops at the
// first request line (the result says so).
func TestDiagnosticsV3_Runtime(t *testing.T) {
	EachSurface(t, func(t *T) {
		dgActors(t)
		dgGoroutines(t, "")
		dgGoroutines(t, dgEnv("edge"))
		dgActorsStream(t)
		dgSnapshot(t)
		dgLeakScan(t)
		dgServerLogs(t)
	})
}

// dgActors checks diagnostics.actors on environment 0 (the default) and on
// every remote environment.
func dgActors(t *T) {
	t.Helper()
	check := func(what string, a map[string]any) {
		t.Helper()
		if Str(a, "ready") != "true" || len(platformList(a, "actorTypes")) == 0 || Str(a, "checkedAt") == "" {
			t.Fatalf("%s: ready %q, %d actor types, checkedAt %q", what, Str(a, "ready"), len(platformList(a, "actorTypes")), Str(a, "checkedAt"))
		}
		// Every process reports on itself as environment 0, unnamed.
		if Str(a, "environmentId") != "0" || Str(a, "environmentName") != "" {
			t.Fatalf("%s: environmentId %q environmentName %q, want 0 and empty", what, Str(a, "environmentId"), Str(a, "environmentName"))
		}
		hosts := platformList(a, "hosts")
		if len(hosts) == 0 || Str(hosts[0], "hostId") == "" || Str(hosts[0], "address") == "" {
			t.Fatalf("%s: hosts = %v", what, a["hosts"])
		}
		if _, ok := a["runs"].(map[string]any); !ok {
			t.Fatalf("%s: runs is not a map of counts: %T", what, a["runs"])
		}
		at := platformList(a, "actorTypes")[0]
		if Str(at, "actorType") == "" {
			t.Fatalf("%s: actor type without a name: %.300v", what, at)
		}
	}
	check("diagnostics.actors (default environment)", t.Must("diagnostics.actors", nil))
	for _, role := range dgRemotes {
		check("diagnostics.actors on "+role, t.Must("diagnostics.actors", map[string]any{"environmentId": dgEnv(role)}))
	}
}

// dgGoroutines checks diagnostics.goroutines on env ("" for the default):
// groups largest first, whose counts add up to total, each with a label
// and frames.
func dgGoroutines(t *T, env string) {
	t.Helper()
	var params map[string]any
	if env != "" {
		params = map[string]any{"environmentId": env}
	}
	g := t.Must("diagnostics.goroutines", params)
	total := platformNum(g, "total")
	groups := platformList(g, "groups")
	if total < 1 || len(groups) == 0 || Str(g, "capturedAt") == "" {
		t.Fatalf("diagnostics.goroutines(%q): total %v, %d groups, capturedAt %q", env, total, len(groups), Str(g, "capturedAt"))
	}
	sum, prev, framed := 0.0, platformNum(groups[0], "count"), 0
	for i, gr := range groups {
		n := platformNum(gr, "count")
		if n < 1 || n > prev {
			t.Fatalf("diagnostics.goroutines(%q): group %d counts %v after %v, want largest first", env, i, n, prev)
		}
		prev, sum = n, sum+n
		// A goroutine record without symbolized frames (pprof prints only
		// "N @ 0x..." for it) gives a group with no frames and no label.
		frames := platformList(gr, "frames")
		if len(frames) == 0 {
			if Str(gr, "label") != "" {
				t.Fatalf("diagnostics.goroutines(%q): group %d has label %q but no frames", env, i, Str(gr, "label"))
			}
			continue
		}
		framed++
		if Str(gr, "label") == "" || Str(frames[0], "function") == "" || Str(frames[0], "file") == "" {
			t.Fatalf("diagnostics.goroutines(%q): group %d: label %q, first frame %v", env, i, Str(gr, "label"), frames[0])
		}
	}
	if framed == 0 {
		t.Fatalf("diagnostics.goroutines(%q): no group has frames", env)
	}
	if sum != total {
		t.Fatalf("diagnostics.goroutines(%q): groups add up to %v, total says %v", env, sum, total)
	}
}

// dgActorsStream checks one sample of diagnostics.actors_stream: the local
// environment first and named, then the remote ones by ID, the estate's
// four among them, each ready with its own ID and name.
func dgActorsStream(t *T) {
	t.Helper()
	s := t.Must("diagnostics.actors_stream", map[string]any{"samples": 1, "seconds": 15})
	entries, _ := s["sample"].([]any)
	if platformNum(s, "count") != 1 || len(entries) < 1+len(dgRemotes) {
		t.Fatalf("diagnostics.actors_stream: count %v, %d entries, want 1 and at least %d", s["count"], len(entries), 1+len(dgRemotes))
	}
	byID := map[string]map[string]any{}
	var ids []string
	for i, raw := range entries {
		e, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("diagnostics.actors_stream entry %d is not an object: %T", i, raw)
		}
		id := Str(e, "environmentId")
		byID[id] = e
		if i > 0 {
			ids = append(ids, id)
		}
	}
	first, _ := entries[0].(map[string]any)
	if Str(first, "environmentId") != "0" || Str(first, "environmentName") == "" || Str(first, "ready") != "true" {
		t.Fatalf("diagnostics.actors_stream first entry: environmentId %q name %q ready %q, want the named local environment", Str(first, "environmentId"), Str(first, "environmentName"), Str(first, "ready"))
	}
	if !slices.IsSorted(ids) {
		t.Fatalf("diagnostics.actors_stream remote entries are not sorted by ID: %v", ids)
	}
	for _, role := range dgRemotes {
		e := byID[dgEnv(role)]
		if e == nil {
			t.Fatalf("diagnostics.actors_stream has no entry for the %s environment %s: %v", role, dgEnv(role), ids)
		}
		if Str(e, "environmentName") == "" || Str(e, "ready") != "true" || Str(e, "error") != "" || len(platformList(e, "actorTypes")) == 0 {
			t.Fatalf("diagnostics.actors_stream %s entry: name %q ready %q error %q, %d actor types", role, Str(e, "environmentName"), Str(e, "ready"), Str(e, "error"), len(platformList(e, "actorTypes")))
		}
	}
}

// dgSnapshot checks diagnostics.snapshot: one sample with the runtime
// figures and the call's own WebSocket among the connections, then two
// samples about 2 s apart.
func dgSnapshot(t *T) {
	t.Helper()
	one := t.Must("diagnostics.snapshot", map[string]any{"samples": 1, "seconds": 10})
	if platformNum(one, "count") != 1 || Str(one, "sample.type") != "snapshot" {
		t.Fatalf("diagnostics.snapshot samples=1: count %v type %q", one["count"], Str(one, "sample.type"))
	}
	rt := "sample.snapshot.runtime."
	if platformNum(one, rt+"goroutines") < 1 || !strings.HasPrefix(Str(one, rt+"goVersion"), "go1.") || Str(one, rt+"os") != "linux" ||
		platformNum(one, rt+"numCpu") < 1 || Str(one, rt+"uptimeSeconds") == "" {
		t.Fatalf("diagnostics.snapshot runtime: goroutines %q goVersion %q os %q numCpu %q uptimeSeconds %q",
			Str(one, rt+"goroutines"), Str(one, rt+"goVersion"), Str(one, rt+"os"), Str(one, rt+"numCpu"), Str(one, rt+"uptimeSeconds"))
	}
	if platformNum(one, "sample.snapshot.memory.heapAlloc") <= 0 || Str(one, "sample.snapshot.gc.numGc") == "" {
		t.Fatalf("diagnostics.snapshot has no memory or gc figures: heapAlloc %q numGc %q", Str(one, "sample.snapshot.memory.heapAlloc"), Str(one, "sample.snapshot.gc.numGc"))
	}
	ws, _ := one["sample"].(map[string]any)["snapshot"].(map[string]any)["websocket"].(map[string]any)
	own := false
	for _, c := range platformList(ws, "connections") {
		if Str(c, "kind") == "diagnostics" && Str(c, "resourceId") == "/api/diagnostics/stream" {
			own = true
		}
	}
	if !own {
		t.Fatalf("diagnostics.snapshot lists %d WebSocket connections, none the call's own diagnostics stream", len(platformList(ws, "connections")))
	}

	two := t.Must("diagnostics.snapshot", map[string]any{"samples": 2, "seconds": 10})
	samples := platformList(two, "samples")
	if platformNum(two, "count") != 2 || len(samples) != 2 {
		t.Fatalf("diagnostics.snapshot samples=2: count %v, %d samples", two["count"], len(samples))
	}
	t0, err0 := time.Parse(time.RFC3339Nano, Str(samples[0], "snapshot.timestamp"))
	t1, err1 := time.Parse(time.RFC3339Nano, Str(samples[1], "snapshot.timestamp"))
	if err0 != nil || err1 != nil {
		t.Fatalf("diagnostics.snapshot samples carry no timestamps: %v %v", err0, err1)
	}
	if gap := t1.Sub(t0); gap < time.Second || gap > 5*time.Second {
		t.Fatalf("diagnostics.snapshot samples are %s apart, want about 2 s", gap)
	}
}

// dgLeakScan checks diagnostics.run_command: a leak report, the same one
// on a second scan right after (Arcane caches it for 30 s), and the
// refusal of any other command before Arcane is called. The first report
// can be one an earlier surface cached up to 30 s before, so a second
// scan may find the cache expired: a new scannedAt is accepted only when
// it is at least 30 s after the first (Arcane stamps a report after the
// scan that found the old one 30 s old or more).
func dgLeakScan(t *T) {
	t.Helper()
	first := t.Must("diagnostics.run_command", map[string]any{"command": "leakScan"})
	if !strings.HasPrefix(Str(first, "leakReport.profile"), "goroutineleak profile: total") || Str(first, "leakReport.count") == "" || Str(first, "leakReport.scannedAt") == "" {
		t.Fatalf("diagnostics.run_command leakScan: profile %.60q count %q scannedAt %q", Str(first, "leakReport.profile"), Str(first, "leakReport.count"), Str(first, "leakReport.scannedAt"))
	}
	again := t.Must("diagnostics.run_command", map[string]any{"command": "leakScan"})
	if got, want := Str(again, "leakReport.scannedAt"), Str(first, "leakReport.scannedAt"); got != want {
		t0, err0 := time.Parse(time.RFC3339Nano, want)
		t1, err1 := time.Parse(time.RFC3339Nano, got)
		if err0 != nil || err1 != nil {
			t.Fatalf("diagnostics.run_command leakScan scannedAt does not parse: %q %v, %q %v", want, err0, got, err1)
		}
		if t1.Sub(t0) < 30*time.Second {
			t.Fatalf("diagnostics.run_command leakScan twice: scannedAt %s then %s, want the cached report within 30 s", want, got)
		}
	}
	for _, cmd := range []string{"dump", "profile", "refresh"} {
		msg := t.MustFail("diagnostics.run_command", map[string]any{"command": cmd}, false)
		dgWant(t, "diagnostics.run_command "+cmd, msg, "leakScan")
	}
}

// dgServerLogs checks diagnostics.server_logs: it succeeds, keeps within
// maxLines and, since Arcane v3.3.0 (#5251) encodes a duration as
// nanoseconds, is never ended by Arcane: a request line's duration
// attribute arrives as a number. A larger window then reaches the request
// lines.
func dgServerLogs(t *T) {
	t.Helper()
	logs := t.Must("diagnostics.server_logs", map[string]any{"seconds": 1, "maxLines": 5})
	entries, _ := logs["entries"].([]any)
	stopped := Str(logs, "stopped")
	if float64(len(entries)) != platformNum(logs, "count") || len(entries) > 5 || stopped == "" {
		t.Fatalf("diagnostics.server_logs maxLines=5: %d entries, count %q, stopped %q", len(entries), Str(logs, "count"), stopped)
	}
	for i, raw := range entries {
		e, ok := raw.(map[string]any)
		if !ok || Str(e, "time") == "" || Str(e, "level") == "" || Str(e, "message") == "" {
			t.Fatalf("diagnostics.server_logs entry %d has no time, level or message", i)
		}
	}
	switch stopped {
	case "collection window elapsed", "message limit reached":
	default:
		t.Fatalf("diagnostics.server_logs stopped %q (note %q): Arcane v3.3.0 no longer ends the stream", stopped, Str(logs, "note"))
	}

	wide := t.Must("diagnostics.server_logs", map[string]any{"seconds": 2, "maxLines": 2000})
	if s := Str(wide, "stopped"); s != "collection window elapsed" && s != "message limit reached" {
		t.Fatalf("diagnostics.server_logs maxLines=2000 stopped %q (note %q)", s, Str(wide, "note"))
	}
	all, _ := wide["entries"].([]any)
	for _, raw := range all {
		e, _ := raw.(map[string]any)
		attrs, _ := e["attrs"].(map[string]any)
		if d, has := attrs["duration"]; has {
			if _, num := d.(float64); !num {
				t.Fatalf("diagnostics.server_logs duration attribute %v (%T), want nanoseconds", d, d)
			}
			return
		}
	}
	t.Logf("diagnostics.server_logs: no entry of %d carries a duration attribute", len(all))
}

// TestDiagnosticsV3_Pprof covers every pprof action on the manager and on
// remote environments, whose agents answer for themselves: the index, the
// command line (the manager's binary, then the agent's), named profiles as
// text, protobuf and delta, with the refusals Go and arcane-mcp give, a
// one second CPU profile and trace, and symbol lookups.
func TestDiagnosticsV3_Pprof(t *testing.T) {
	EachSurface(t, func(t *T) {
		dgPprofIndex(t)
		text := dgPprofProfiles(t)
		dgPprofCaptures(t)
		dgPprofSymbol(t, text)
	})
}

// dgPprofIndex checks the index and the command line on the manager and on
// every remote environment.
func dgPprofIndex(t *T) {
	t.Helper()
	profiles := []string{"allocs", "block", "cmdline", "goroutine", "goroutineleak", "heap", "mutex", "profile", "symbol", "threadcreate", "trace"}
	for _, env := range append([]string{"0"}, dgEnv("agent"), dgEnv("podman")) {
		idx := Str(t.Must("diagnostics.pprof_index", map[string]any{"environmentId": env}), "content")
		dgWant(t, "diagnostics.pprof_index("+env+")", idx, profiles...)
	}
	// The image's CMD ./arcane: since Arcane v3.3.0 (#5187) the manager
	// drops to its runtime identity in-process instead of re-executing
	// itself as /app/arcane.
	if cmd := Str(t.Must("diagnostics.pprof_cmdline", nil), "content"); cmd != dgManagerCmdline {
		t.Fatalf("diagnostics.pprof_cmdline on the manager = %q, want %s", cmd, dgManagerCmdline)
	}
	// The agents' command line, as each one is started: the agent image's
	// CMD (./arcane-agent, in its working directory /app) and, on the
	// estate's Podman host, the unit's ExecStart.
	for _, role := range dgRemotes {
		want := dgAgentCmdline
		if role == "podman" {
			want = dgPodmanAgentCmdline
		}
		if cmd := Str(t.Must("diagnostics.pprof_cmdline", map[string]any{"environmentId": dgEnv(role)}), "content"); cmd != want {
			t.Fatalf("diagnostics.pprof_cmdline on %s = %q, want the agent's command line %s", role, cmd, want)
		}
	}
}

// dgPprofProfiles checks diagnostics.pprof_profile and returns the goroutine
// debug=1 text of the manager.
func dgPprofProfiles(t *T) string {
	t.Helper()
	text := Str(t.Must("diagnostics.pprof_profile", map[string]any{"name": "goroutine", "debug": 1}), "content")
	if !strings.HasPrefix(text, "goroutine profile: total") {
		t.Fatalf("diagnostics.pprof_profile goroutine debug=1 = %.120q", text)
	}
	full := Str(t.Must("diagnostics.pprof_profile", map[string]any{"name": "goroutine", "debug": 2, "environmentId": dgEnv("edge")}), "content")
	if !strings.HasPrefix(full, "goroutine ") || !strings.Contains(full, "[running]") {
		t.Fatalf("diagnostics.pprof_profile goroutine debug=2 on edge = %.120q", full)
	}
	if heap, meta := platformBlob(t, "diagnostics.pprof_profile", map[string]any{"name": "heap"}); !dgGzip(heap) {
		t.Fatalf("diagnostics.pprof_profile heap is not a gzipped profile (%d bytes, %v)", len(heap), meta)
	}
	// The heap and allocs text profiles run to tens of megabytes on the
	// manager (about 70 MB on the estate): read the heap after a collection
	// as protobuf, and a small profile as text.
	if heap, _ := platformBlob(t, "diagnostics.pprof_profile", map[string]any{"name": "heap", "gc": true, "environmentId": dgEnv("edge")}); !dgGzip(heap) {
		t.Fatalf("diagnostics.pprof_profile heap gc on edge is not a gzipped profile (%d bytes)", len(heap))
	}
	threads := Str(t.Must("diagnostics.pprof_profile", map[string]any{"name": "threadcreate", "debug": 1}), "content")
	if !strings.HasPrefix(threads, "threadcreate profile: total") {
		t.Fatalf("diagnostics.pprof_profile threadcreate debug=1 = %.120q", threads)
	}
	leak := Str(t.Must("diagnostics.pprof_profile", map[string]any{"name": "goroutineleak", "debug": 1, "environmentId": dgEnv("swarm")}), "content")
	if !strings.HasPrefix(leak, "goroutineleak profile: total") {
		t.Fatalf("diagnostics.pprof_profile goroutineleak debug=1 on swarm = %.120q", leak)
	}
	if delta, _ := platformBlob(t, "diagnostics.pprof_profile", map[string]any{"name": "goroutine", "seconds": 1, "environmentId": dgEnv("agent")}); !dgGzip(delta) {
		t.Fatalf("diagnostics.pprof_profile goroutine seconds=1 on agent is not a gzipped profile (%d bytes)", len(delta))
	}
	dgWant(t, "diagnostics.pprof_profile heap debug=1 seconds=1",
		t.MustFail("diagnostics.pprof_profile", map[string]any{"name": "heap", "debug": 1, "seconds": 1}, false), "400", "seconds and debug params are incompatible")
	dgWant(t, "diagnostics.pprof_profile nosuch",
		t.MustFail("diagnostics.pprof_profile", map[string]any{"name": "nosuch"}, false), "404", "Unknown profile")
	dgWant(t, "diagnostics.pprof_profile ..",
		t.MustFail("diagnostics.pprof_profile", map[string]any{"name": ".."}, false), "name")
	return text
}

// dgPprofCaptures takes a one second CPU profile and trace, on the manager
// and on one remote environment each.
func dgPprofCaptures(t *T) {
	t.Helper()
	for _, env := range []string{"0", dgEnv("edge")} {
		cpu, _ := platformBlob(t, "diagnostics.pprof_cpu_profile", map[string]any{"environmentId": env, "seconds": 1})
		if !dgGzip(cpu) {
			t.Fatalf("diagnostics.pprof_cpu_profile(%s) is not a gzipped profile (%d bytes)", env, len(cpu))
		}
	}
	for _, env := range []string{"0", dgEnv("agent")} {
		trace, _ := platformBlob(t, "diagnostics.pprof_trace", map[string]any{"environmentId": env, "seconds": 1})
		if !strings.HasPrefix(string(trace), "go 1.") {
			t.Fatalf("diagnostics.pprof_trace(%s) does not start with the trace header: %q", env, trace[:min(16, len(trace))])
		}
	}
}

// dgPprofSymbol checks diagnostics.pprof_symbol: the symbol count alone, a
// program counter from the manager's goroutine profile resolved to a
// function, and an address outside the binary left out.
func dgPprofSymbol(t *T, text string) {
	t.Helper()
	if got := strings.TrimSpace(Str(t.Must("diagnostics.pprof_symbol", nil), "content")); got != "num_symbols: 1" {
		t.Fatalf("diagnostics.pprof_symbol without addresses = %q, want num_symbols: 1", got)
	}
	pc := ""
	for f := range strings.FieldsSeq(text) {
		if strings.HasPrefix(f, "0x") {
			pc = f
			break
		}
	}
	if pc == "" {
		t.Fatalf("the goroutine profile has no program counter: %.200q", text)
	}
	sym := Str(t.Must("diagnostics.pprof_symbol", map[string]any{"addresses": pc}), "content")
	lines := strings.Split(strings.TrimSpace(sym), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[1], pc+" ") || len(strings.Fields(lines[1])) != 2 {
		t.Fatalf("diagnostics.pprof_symbol(%s) = %q, want num_symbols and the address with its function", pc, sym)
	}
	if got := strings.TrimSpace(Str(t.Must("diagnostics.pprof_symbol", map[string]any{"addresses": "0x1"}), "content")); got != "num_symbols: 1" {
		t.Fatalf("diagnostics.pprof_symbol(0x1) = %q, want only num_symbols: 1", got)
	}
}

// TestDiagnosticsV3_ManagerB reads manager b's own process: its server
// logs (the same break as on manager a) and its command line.
func TestDiagnosticsV3_ManagerB(t *testing.T) {
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		dgServerLogs(t)
		if cmd := Str(t.Must("diagnostics.pprof_cmdline", nil), "content"); cmd != dgManagerCmdline {
			t.Fatalf("diagnostics.pprof_cmdline on manager b = %q, want %s", cmd, dgManagerCmdline)
		}
	})
}

// TestDiagnosticsV3_ReadOnlyKey shows the split between the two
// permissions with an API key of the scenario's own that holds only
// diagnostics:read: the goroutine report, the snapshot and the leak scan
// answer, and two pprof actions are refused with 403 (every pprof route
// checks the same permission).
func TestDiagnosticsV3_ReadOnlyKey(t *testing.T) {
	EachSurface(t, func(t *T) {
		key := akCreate(t, map[string]any{"name": dgName(t, "read"), "permissions": []any{akGrant("diagnostics:read")}})
		as := identityAs(t, arcane.Options{APIKey: Str(key, "key")})
		dgGoroutines(as, "")
		if snap := as.Must("diagnostics.snapshot", map[string]any{"samples": 1, "seconds": 10}); Str(snap, "sample.type") != "snapshot" {
			t.Fatalf("diagnostics.snapshot with diagnostics:read: type %q", Str(snap, "sample.type"))
		}
		if leak := as.Must("diagnostics.run_command", map[string]any{"command": "leakScan"}); Str(leak, "leakReport.scannedAt") == "" {
			t.Fatalf("diagnostics.run_command leakScan with diagnostics:read has no report")
		}
		dgWant(t, "diagnostics.pprof_index with diagnostics:read only", as.MustFail("diagnostics.pprof_index", nil, false), "403", "diagnostics:profile")
		dgWant(t, "diagnostics.pprof_cmdline with diagnostics:read only", as.MustFail("diagnostics.pprof_cmdline", nil, false), "403", "diagnostics:profile")
	})
}
