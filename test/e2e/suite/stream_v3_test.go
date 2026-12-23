// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"fmt"
	"slices"
	"strconv"
	"testing"
	"time"
)

// Scenarios of the stream domain on Arcane v3.2.1 (stream.snapshot, the
// multiplexed GET /stream feed): the five default channels and their
// opening envelopes, the channel filter (case, spaces, unknown names), the
// version and environments payloads against server.app_version and
// environment.list, the events channel's change revisions moved by a
// container of the scenario's own, the activities snapshot limit, the
// message limit, the absent upgrade job, a user without grants and the
// heartbeat. Every call passes a short window and a message limit, so no
// stream outlives its call.

// streamChannels is every channel name Arcane v3.2.1 serves
// (types/stream.go:25-29), what the action requests when channels is left out.
var streamChannels = []string{"environments", "activities", "events", "version", "arcane-upgrade"}

// streamName is a resource name of this domain's scenarios, unique to the
// run and surface: mcpe2e-stream-<run>-<surface>-<label>.
func streamName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-stream-%s-%s-%s", runID, t.Surface[:3], label)
}

// streamFeed is one stream.snapshot result: the envelopes (each event's
// data) and why the collection stopped.
type streamFeed struct {
	envelopes []map[string]any
	stopped   string
	count     int
}

// streamRead calls stream.snapshot with params, checks the result's own
// shape (count matches the events, every event carries an object envelope
// and no SSE event name) and returns it.
func streamRead(t *T, params map[string]any) streamFeed {
	t.Helper()
	data := t.Must("stream.snapshot", params)
	events := platformList(data, "events")
	f := streamFeed{stopped: Str(data, "stopped"), count: int(platformNum(data, "count"))}
	if f.count != len(events) {
		t.Fatalf("stream.snapshot(%v) count %d for %d events", params, f.count, len(events))
	}
	for _, ev := range events {
		env, ok := ev["data"].(map[string]any)
		if !ok {
			t.Fatalf("stream.snapshot(%v) event without an object envelope: %.300v", params, ev)
		}
		if _, named := ev["event"]; named {
			t.Fatalf("stream.snapshot(%v) event carries an SSE event name: %.300v", params, ev)
		}
		f.envelopes = append(f.envelopes, env)
	}
	return f
}

// on is the envelopes of channel.
func (f streamFeed) on(channel string) []map[string]any {
	var out []map[string]any
	for _, e := range f.envelopes {
		if Str(e, "channel") == channel {
			out = append(out, e)
		}
	}
	return out
}

// channels is the set of channels the envelopes came on ("" for heartbeats).
func (f streamFeed) channels() []string {
	var out []string
	for _, e := range f.envelopes {
		if ch := Str(e, "channel"); !slices.Contains(out, ch) {
			out = append(out, ch)
		}
	}
	slices.Sort(out)
	return out
}

// streamObj is m[key] as an object.
func streamObj(m map[string]any, key string) map[string]any {
	o, _ := m[key].(map[string]any)
	return o
}

// streamEnvIDs is the IDs of an environment payload's environments.
func streamEnvIDs(payload map[string]any) []string {
	var ids []string
	for _, e := range platformList(payload, "environments") {
		ids = append(ids, Str(e, "id"))
	}
	return ids
}

// streamEstateEnvs is manager a's five environment IDs.
func streamEstateEnvs() []string {
	envs := estate.Managers["a"].Environments
	return []string{envs["local"], envs["agent"], envs["edge"], envs["swarm"], envs["podman"]}
}

// TestStream_Snapshot drives stream.snapshot on every surface.
func TestStream_Snapshot(t *testing.T) {
	EachSurface(t, func(t *T) {
		streamDefaults(t)
		streamFilter(t)
		streamEvents(t)
		streamActivities(t)
		streamLimits(t)
		streamNoGrants(t)
		streamHeartbeat(t)
	})
}

// streamDefaults: without channels the feed opens with one environments
// snapshot, one version snapshot, one eventLog of type changed and one
// activities snapshot per environment, all on the five known channels and
// with no upgrade job (the estate has none). The version payload is
// server.app_version's, the environments payload lists what
// environment.list lists.
func streamDefaults(t *T) {
	t.Helper()
	f := streamRead(t, map[string]any{"seconds": 3, "maxEvents": 100})
	if f.stopped != "collection window elapsed" {
		t.Fatalf("default channels stopped = %q, want the window to elapse (%d events)", f.stopped, f.count)
	}
	streamKnownChannels(t, f)
	streamVersionEnvs(t, f)

	// events: one opening eventLog of type changed with the change
	// revisions, environment 0 among them.
	logs := f.on("events")
	if len(logs) == 0 {
		t.Fatalf("events channel sent nothing in 3 s")
	}
	lp := streamObj(logs[0], "eventLog")
	if Str(lp, "type") != "changed" || streamRevision(lp, "0", "") == nil {
		t.Fatalf("eventLog payload %.300v, want type changed listing environment 0", lp)
	}

	// activities: one snapshot for environment 0 and one per connected
	// remote environment.
	got := map[string]bool{}
	for _, a := range f.on("activities") {
		ap := streamObj(a, "activity")
		if Str(ap, "type") == "snapshot" {
			got[Str(ap, "environmentId")] = true
		}
	}
	for _, id := range streamEstateEnvs() {
		if !got[id] {
			t.Fatalf("activities channel sent no snapshot for environment %s (got %v)", id, got)
		}
	}
}

// streamKnownChannels: every envelope but a heartbeat comes on one of the
// five channels with a timestamp, and none on arcane-upgrade.
func streamKnownChannels(t *T, f streamFeed) {
	t.Helper()
	for _, e := range f.envelopes {
		ch := Str(e, "channel")
		if ch == "" && Str(e, "type") == "heartbeat" {
			continue
		}
		if !slices.Contains(streamChannels, ch) {
			t.Fatalf("default channels delivered channel %q: %.300v", ch, e)
		}
		if Str(e, "timestamp") == "" {
			t.Fatalf("envelope on %s without a timestamp: %.300v", ch, e)
		}
	}
	if n := len(f.on("arcane-upgrade")); n != 0 {
		t.Fatalf("arcane-upgrade sent %d envelopes on an estate with no upgrade job", n)
	}
}

// streamVersionEnvs: the version payload is server.app_version's, the
// environments payload lists the estate's environments as environment.list
// does.
func streamVersionEnvs(t *T, f streamFeed) {
	t.Helper()
	// version: the same info as server.app_version.
	vers := f.on("version")
	if len(vers) != 1 {
		t.Fatalf("version channel sent %d envelopes in 3 s, want the one opening snapshot", len(vers))
	}
	vp := streamObj(vers[0], "version")
	app := t.Must("server.app_version", nil)
	if Str(vp, "type") != "snapshot" || Str(vp, "info.currentVersion") == "" || Str(vp, "info.currentVersion") != Str(app, "currentVersion") {
		t.Fatalf("version payload %.300v, server.app_version currentVersion %q", vp, Str(app, "currentVersion"))
	}

	// environments: a snapshot holding the estate's environments, each with
	// a status, also listed by environment.list. A second snapshot may follow
	// when another environment of the shared estate changes in the window.
	envs := f.on("environments")
	if len(envs) == 0 {
		t.Fatalf("environments channel sent nothing in 3 s, want the opening snapshot")
	}
	ep := streamObj(envs[0], "environment")
	if Str(ep, "type") != "snapshot" {
		t.Fatalf("environment payload type %q, want snapshot", Str(ep, "type"))
	}
	listed := Items(t.Must("environment.list", map[string]any{"limit": -1}))
	streamed := platformList(ep, "environments")
	for _, id := range streamEstateEnvs() {
		row := FindItem(streamed, "id", id)
		if row == nil || Str(row, "status") == "" {
			t.Fatalf("environment snapshot lacks estate environment %s or its status: %v", id, streamEnvIDs(ep))
		}
		if FindItem(listed, "id", id) == nil {
			t.Fatalf("environment.list lacks estate environment %s", id)
		}
	}
}

// streamFilter: names are trimmed and lowercased and unknown ones dropped,
// so "Environments, VERSION ,bogus" gives exactly those two channels: the
// one version snapshot and the environments snapshot.
func streamFilter(t *T) {
	t.Helper()
	f := streamRead(t, map[string]any{"channels": "Environments, VERSION ,bogus", "seconds": 2, "maxEvents": 10})
	if got := f.channels(); !slices.Equal(got, []string{"environments", "version"}) {
		t.Fatalf("channels 'Environments, VERSION ,bogus' delivered %v, want environments and version", got)
	}
	if len(f.on("version")) != 1 {
		t.Fatalf("channels 'Environments, VERSION ,bogus' sent %d version envelopes, want one", len(f.on("version")))
	}
	if !slices.Contains(streamEnvIDs(streamObj(f.on("environments")[0], "environment")), "0") {
		t.Fatalf("filtered environments snapshot lacks the local environment")
	}
}

// streamRevision is the kinds map of environmentID in an eventLog payload
// (nil when the environment is not listed); with kind set, it is a one-key
// map holding that kind's revision when present.
func streamRevision(payload map[string]any, environmentID, kind string) map[string]any {
	for _, c := range platformList(payload, "changes") {
		if Str(c, "environmentId") != environmentID {
			continue
		}
		kinds := streamObj(c, "kinds")
		if kinds == nil {
			kinds = map[string]any{}
		}
		if kind == "" {
			return kinds
		}
		if v, ok := kinds[kind]; ok {
			return map[string]any{kind: v}
		}
		return map[string]any{}
	}
	return nil
}

// streamChanges reads the events channel alone: its one opening envelope's
// payload.
func streamChanges(t *T) map[string]any {
	t.Helper()
	f := streamRead(t, map[string]any{"channels": "events", "seconds": 2, "maxEvents": 1})
	if f.stopped != "message limit reached" || len(f.on("events")) != 1 {
		t.Fatalf("events channel with maxEvents 1 stopped %q with channels %v", f.stopped, f.channels())
	}
	p := streamObj(f.on("events")[0], "eventLog")
	if Str(p, "type") != "changed" {
		t.Fatalf("eventLog payload type %q, want changed", Str(p, "type"))
	}
	return p
}

// streamContainerRev is environment 0's container revision (0 when absent)
// and the epoch every change entry shares.
func streamContainerRev(t *T, p map[string]any) (rev uint64, epoch string) {
	t.Helper()
	for _, c := range platformList(p, "changes") {
		e := Str(c, "epoch")
		if epoch == "" {
			epoch = e
		}
		if e != epoch {
			t.Fatalf("change entries carry different epochs %s and %s", epoch, e)
		}
	}
	if epoch == "" {
		t.Fatalf("eventLog lists no change entry: %.300v", p)
	}
	if k := streamRevision(p, "0", "container"); k != nil {
		rev, _ = strconv.ParseUint(Str(k, "container"), 10, 64)
	}
	return rev, epoch
}

// streamEvents: the events channel carries change revisions, not event
// entries. A container of the scenario's own on the local environment
// raises environment 0's container revision, under the same epoch.
func streamEvents(t *T) {
	t.Helper()
	before, epoch := streamContainerRev(t, streamChanges(t))
	if pv3ImageID(t, "", "busybox", "1.37") == "" {
		pullTestImage(t)
	}
	portContainer(t, streamName(t, "rev"), testImage, nil)
	t.Eventually(30*time.Second, "environment 0's container revision to rise past "+strconv.FormatUint(before, 10), func() bool {
		after, ep := streamContainerRev(t, streamChanges(t))
		if ep != epoch {
			t.Fatalf("change epoch moved from %s to %s while Arcane kept running", epoch, ep)
		}
		return after > before
	})
}

// streamActivities: the activities channel alone, with limit 1, gives a
// snapshot per environment of at most one activity each; limit 500 is cut
// to 100.
func streamActivities(t *T) {
	t.Helper()
	for _, c := range []struct{ limit, most int }{{1, 1}, {500, 100}} {
		f := streamRead(t, map[string]any{"channels": "activities", "limit": c.limit, "seconds": 3, "maxEvents": 50})
		if got := f.channels(); !slices.Equal(got, []string{"activities"}) {
			t.Fatalf("channels activities delivered %v", got)
		}
		seen := map[string]bool{}
		for _, e := range f.on("activities") {
			ap := streamObj(e, "activity")
			if Str(ap, "type") != "snapshot" {
				continue
			}
			seen[Str(ap, "environmentId")] = true
			if n := len(platformList(ap, "activities")); n > c.most {
				t.Fatalf("activities snapshot of %s with limit %d holds %d activities", Str(ap, "environmentId"), c.limit, n)
			}
		}
		for _, id := range streamEstateEnvs() {
			if !seen[id] {
				t.Fatalf("activities with limit %d sent no snapshot for %s (got %v)", c.limit, id, seen)
			}
		}
		if c.limit == 1 {
			if n := len(platformList(streamLocalActivities(f), "activities")); n != 1 {
				t.Fatalf("environment 0's activities snapshot with limit 1 holds %d activities, want 1", n)
			}
		}
	}
}

// streamLocalActivities is environment 0's activities snapshot payload.
func streamLocalActivities(f streamFeed) map[string]any {
	for _, e := range f.on("activities") {
		if ap := streamObj(e, "activity"); Str(ap, "type") == "snapshot" && Str(ap, "environmentId") == "0" {
			return ap
		}
	}
	return nil
}

// streamLimits: maxEvents 1 stops after the first envelope; the
// arcane-upgrade channel alone sends nothing on an estate with no upgrade
// job, and the window ends the call.
func streamLimits(t *T) {
	t.Helper()
	one := streamRead(t, map[string]any{"seconds": 3, "maxEvents": 1})
	if one.count != 1 || one.stopped != "message limit reached" {
		t.Fatalf("maxEvents 1 gave %d events, stopped %q", one.count, one.stopped)
	}
	up := streamRead(t, map[string]any{"channels": "arcane-upgrade", "seconds": 2, "maxEvents": 5})
	if up.count != 0 || up.stopped != "collection window elapsed" {
		t.Fatalf("arcane-upgrade with no upgrade job gave %d events, stopped %q", up.count, up.stopped)
	}
}

// streamNoGrants: a user with no role is not refused. It gets the version
// snapshot, an environments snapshot and an eventLog with nothing it may
// not see (no environment, no change entry), and no activities or upgrade
// envelope (each needs its own permission).
func streamNoGrants(t *T) {
	t.Helper()
	u := identityNewUser(t, "stream-user")
	as := identitySession(t, u)
	f := streamRead(as, map[string]any{"seconds": 3, "maxEvents": 20})
	if n := len(f.on("activities")) + len(f.on("arcane-upgrade")); n != 0 {
		t.Fatalf("a user without grants got %d activities or upgrade envelopes (channels %v)", n, f.channels())
	}
	if len(f.on("version")) != 1 || Str(streamObj(f.on("version")[0], "version"), "info.currentVersion") == "" {
		t.Fatalf("a user without grants got no version snapshot (channels %v)", f.channels())
	}
	envs := f.on("environments")
	if len(envs) == 0 {
		t.Fatalf("a user without grants got no environments snapshot (channels %v)", f.channels())
	}
	if ids := streamEnvIDs(streamObj(envs[0], "environment")); len(ids) != 0 {
		t.Fatalf("a user without grants sees environments %v", ids)
	}
	logs := f.on("events")
	if len(logs) == 0 {
		t.Fatalf("a user without grants got no eventLog envelope (channels %v)", f.channels())
	}
	if n := len(platformList(streamObj(logs[0], "eventLog"), "changes")); n != 0 {
		t.Fatalf("a user without grants sees %d change entries", n)
	}
}

// streamHeartbeat: with only an unknown channel nothing but heartbeats
// arrive, the first 15 s after connecting, with a top-level type and no
// channel.
func streamHeartbeat(t *T) {
	t.Helper()
	f := streamRead(t, map[string]any{"channels": "bogus", "seconds": 17, "maxEvents": 5})
	if f.count == 0 || f.stopped != "collection window elapsed" {
		t.Fatalf("channels bogus for 17 s gave %d events, stopped %q, want a heartbeat", f.count, f.stopped)
	}
	for _, e := range f.envelopes {
		if Str(e, "type") != "heartbeat" || Str(e, "channel") != "" || Str(e, "timestamp") == "" {
			t.Fatalf("channels bogus delivered a non-heartbeat envelope: %.300v", e)
		}
	}
}
