// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// Scenarios of the metrics history and the host readings of Arcane v3.4.0:
// container.metrics, system.metrics, system.temperatures, and the disks
// system.stats sums.

// metricsPoints are the points of a metrics answer.
func metricsPoints(data map[string]any) []map[string]any {
	raw, _ := data["points"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, p := range raw {
		if m, ok := p.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// metricsShape fails t unless data is a history of the last hour recorded
// at the estate's interval, its points in order and inside the window.
func metricsShape(t *T, what string, data map[string]any) []map[string]any {
	t.Helper()
	from, fromErr := time.Parse(time.RFC3339, Str(data, "from"))
	to, toErr := time.Parse(time.RFC3339, Str(data, "to"))
	if fromErr != nil || toErr != nil || to.Sub(from).Round(time.Minute) != time.Hour ||
		data["enabled"] != true || coreNum(data, "sampleIntervalSeconds") <= 0 ||
		coreNum(data, "bucketSeconds") < coreNum(data, "sampleIntervalSeconds") {
		t.Fatalf("%s = %s", what, coreJSON(data))
	}
	points := metricsPoints(data)
	last := time.Time{}
	for _, p := range points {
		at, err := time.Parse(time.RFC3339, Str(p, "timestamp"))
		if err != nil || !at.After(last) || at.Before(from.Add(-time.Minute)) || at.After(to.Add(time.Minute)) {
			t.Fatalf("%s: point out of order or window: %s", what, coreJSON(p))
		}
		last = at
	}
	return points
}

// TestContainerMetrics_V3 follows a new container's history, in the local
// environment and in the agent's, which samples the same daemon into a
// database of its own. Arcane samples every 30 seconds, so one container is
// shared by the surfaces and waited for once.
func TestContainerMetrics_V3(t *testing.T) {
	h := newT(t, "dynamic", Options{Env: Local})
	pullTestImage(h)
	name := ctrName(h, "metrics")
	id := ctrStart(h, name, nil)
	envs := []Env{Local, Agent}
	for _, e := range envs {
		envID := sysEnvID(h, e)
		h.Eventually(3*time.Minute, "two recorded points of the container on "+e.Role, func() bool {
			return len(metricsPoints(h.Must("container.metrics", map[string]any{"environmentId": envID, "containerId": id}))) >= 2
		})
	}
	EachSurface(t, func(t *T) {
		for _, e := range envs {
			envID := sysEnvID(t, e)
			points := metricsShape(t, "container.metrics on "+e.Role,
				t.Must("container.metrics", map[string]any{"environmentId": envID, "containerId": id, "range": "1h"}))
			if len(points) < 2 {
				t.Fatalf("container.metrics on %s has %d points", e.Role, len(points))
			}
			// No rate can be measured for the first sample.
			if first := points[0]; first["networkRxBytesPerSecond"] != nil || coreNum(first, "memoryUsedBytes") <= 0 || coreNum(first, "memoryLimitBytes") <= 0 {
				t.Fatalf("first point on %s = %s", e.Role, coreJSON(first))
			}
			if last := points[len(points)-1]; last["networkRxBytesPerSecond"] == nil || coreNum(last, "containers") != 1 {
				t.Fatalf("last point on %s = %s", e.Role, coreJSON(last))
			}
			// Only the full ID matches, and nothing else is an error.
			for _, other := range []string{name, id[:12]} {
				if got := metricsPoints(t.Must("container.metrics", map[string]any{"environmentId": envID, "containerId": other})); len(got) != 0 {
					t.Fatalf("container.metrics of %s on %s has %d points", other, e.Role, len(got))
				}
			}
		}
		t.MustFail("container.metrics", map[string]any{"containerId": id, "range": "2h"}, false)
	})
}

// TestSystemMetrics_V3 reads the recorded history and the sensors of every
// environment of manager a, and compares the live disk figures with the sum
// of the disks listed. While an environment sees one filesystem, as all of
// the estate do, that sum is also the figure of the one holding
// diskUsagePath, so a pass does not tell the two meanings apart: the log
// says how many disks there were.
func TestSystemMetrics_V3(t *testing.T) {
	EachSurface(t, func(t *T) {
		for _, e := range []Env{Local, Agent, Edge, Swarm, Podman} {
			envID := sysEnvID(t, e)
			data := t.Must("system.metrics", map[string]any{"environmentId": envID})
			points := metricsShape(t, "system.metrics on "+e.Role, data)
			if len(points) == 0 {
				t.Fatalf("system.metrics on %s has no points: %s", e.Role, coreJSON(data))
			}
			p := points[len(points)-1]
			if coreNum(p, "memoryPercent") <= 0 || coreNum(p, "memoryTotalBytes") <= 0 || coreNum(p, "diskTotalBytes") <= 0 || coreNum(p, "diskPercent") > 100 {
				t.Fatalf("last point of system.metrics on %s = %s", e.Role, coreJSON(p))
			}
			metricsDisks(t, "system.metrics on "+e.Role, data)

			sample, _ := t.Must("system.stats", map[string]any{"environmentId": envID})["sample"].(map[string]any)
			used, total := metricsDisks(t, "system.stats on "+e.Role, sample)
			if coreNum(sample, "diskUsage") != used || coreNum(sample, "diskTotal") != total {
				t.Fatalf("system.stats on %s: diskUsage and diskTotal are not the sums %v and %v of disks: %s", e.Role, used, total, coreJSON(sample))
			}
			disks, _ := sample["disks"].([]any)
			t.Logf("%s reports %d disk(s), the sum is told apart only from 2 on", e.Role, len(disks))
			// Arcane's own container always has some traffic by now: the
			// call that asks is part of it.
			if coreNum(sample, "networkRxBytes") <= 0 || coreNum(sample, "networkTxBytes") <= 0 {
				t.Fatalf("system.stats on %s has no network totals: %s", e.Role, coreJSON(sample))
			}
			metricsSensors(t, e.Role, t.Must("system.temperatures", map[string]any{"environmentId": envID}))
		}
		week := t.Must("system.metrics", map[string]any{"range": "7d"})
		if coreNum(week, "bucketSeconds") < 1800 {
			t.Fatalf("system.metrics over 7d has buckets of %v seconds", coreNum(week, "bucketSeconds"))
		}
		t.MustFail("system.metrics", map[string]any{"range": "2h"}, false)
	})
}

// metricsDisks checks the disks of data and returns their sums.
func metricsDisks(t *T, what string, data map[string]any) (used, total float64) {
	t.Helper()
	disks, _ := data["disks"].([]any)
	if len(disks) == 0 {
		t.Fatalf("%s lists no disks: %s", what, coreJSON(data))
	}
	for _, d := range disks {
		m, _ := d.(map[string]any)
		if Str(m, "mountpoint") == "" || Str(m, "fstype") == "" || coreNum(m, "totalBytes") <= 0 || coreNum(m, "usedBytes") > coreNum(m, "totalBytes") {
			t.Fatalf("%s: disk %s", what, coreJSON(m))
		}
		used += coreNum(m, "usedBytes")
		total += coreNum(m, "totalBytes")
	}
	return used, total
}

// metricsSensors checks the shape only: what sensors a host has, if any, is
// the machine's own.
func metricsSensors(t *T, role string, data map[string]any) {
	t.Helper()
	sensors, _ := data["sensors"].([]any)
	for _, s := range sensors {
		m, _ := s.(map[string]any)
		if c := coreNum(m, "temperature"); Str(m, "key") == "" || c <= 0 || c > 150 {
			t.Fatalf("system.temperatures on %s: sensor %s", role, coreJSON(m))
		}
	}
	for _, k := range []string{"cpuTemperature", "memoryTemperature", "diskTemperature"} {
		if v, ok := data[k]; ok && v != nil && len(sensors) == 0 {
			t.Fatalf("system.temperatures on %s has %s without sensors: %s", role, k, coreJSON(data))
		}
	}
}

// TestSystemStats_V3AgentLimit opens the five stats streams an agent allows,
// all users together, and checks that the sixth, which Arcane closes with
// 1014 and no reason, is an error that names the limit. It uses the Podman
// environment, which the fewest scenarios read, and holds the five only for
// that one call.
func TestSystemStats_V3AgentLimit(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Podman}, func(t *T) {
		mgr, err := estate.Manager(Podman.Manager)
		if err != nil {
			t.Fatal(err)
		}
		client, err := arcane.New(arcane.Options{BaseURL: mgr.BaseURL, APIKey: mgr.APIKey, UserAgent: "arcane-mcp-e2e"})
		if err != nil {
			t.Fatal(err)
		}
		held := make([]*websocket.Conn, 0, 5)
		release := func() {
			for _, c := range held {
				_ = c.CloseNow()
			}
			held = nil
		}
		t.T.Cleanup(release)
		for range 5 {
			c, dialErr := client.DialWebSocket(t.Ctx(), "/agents/"+t.EnvID()+"/ws/system/stats", nil, false)
			if dialErr != nil {
				t.Fatalf("open a stats stream: %v", dialErr)
			}
			held = append(held, c)
			// The first sample says the agent accepted it. One refused
			// means that five are open already, another scenario's among
			// them.
			if _, _, readErr := c.Read(t.Ctx()); readErr != nil {
				t.Logf("a held stream was refused: %v", readErr)
			}
		}
		msg := t.MustFail("system.stats", map[string]any{}, false)
		release()
		sysWant(t, "a sixth stats stream", msg, "could not open the stream on this environment", "five stats streams")
		t.Eventually(30*time.Second, "the agent to release the streams", func() bool {
			return !t.Attempt("system.stats", map[string]any{}, false).IsError
		})
	})
}
