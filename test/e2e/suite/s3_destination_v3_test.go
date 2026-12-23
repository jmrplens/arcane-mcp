// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// Scenarios of the s3_destination domain on Arcane v3.2.1. S3 destinations
// are manager wide (no /agents/{id} route), so the scenarios run on manager
// b, which has no remote environment: on manager a, delete and a change of
// endpoint, bucket, region or prefix also ask every remote environment and
// are refused while one is offline. They use only the S3 server the suite
// starts inside the estate (platformStartS3) with its fake credentials, and
// never a body that would reach AWS (no endpoint with a region). Every
// destination is named mcpe2e-s3_destination-<run>-<surface>-<label> and
// deleted at the end. s3_destination.sync replaces the whole set of the
// instance, so its scenario runs only while b holds no destination of
// another scenario.

// s3dName is a resource name of this domain's scenarios, unique to the run
// and surface.
func s3dName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-s3_destination-%s-%s-%s", runID, t.Surface[:3], label)
}

// s3dUnknownID is a well-formed destination ID no destination has.
const s3dUnknownID = "00000000-0000-4000-8000-00000000e3d0"

// s3dConnectionOK is Arcane's answer to a passing connection test.
const s3dConnectionOK = "S3 connection test succeeded"

// s3dReenter is the refusal of a change of connection settings without the
// secret access key.
const s3dReenter = "re-enter the secret access key"

// s3dWantFail runs a call that must fail and checks the error names want.
func s3dWantFail(t *T, id string, params map[string]any, confirm bool, want ...string) {
	t.Helper()
	msg := t.MustFail(id, params, confirm)
	for _, w := range want {
		if !strings.Contains(msg, w) {
			t.Fatalf("%s(%v) failed with %q, want it to contain %q", id, params, msg, w)
		}
	}
}

// s3dNoSecret fails when an answer echoes the secret access key.
func s3dNoSecret(t *T, what string, dest map[string]any) {
	t.Helper()
	if _, has := dest["secretAccessKey"]; has {
		t.Fatalf("%s carries secretAccessKey: %v", what, dest)
	}
}

// s3dWith returns a copy of params with the given fields set (a nil value
// deletes the field).
func s3dWith(params map[string]any, kv ...any) map[string]any {
	out := make(map[string]any, len(params)+len(kv)/2)
	maps.Copy(out, params)
	for i := 0; i+1 < len(kv); i += 2 {
		k, _ := kv[i].(string)
		if kv[i+1] == nil {
			delete(out, k)
			continue
		}
		out[k] = kv[i+1]
	}
	return out
}

// s3dCreate creates a destination (asserted), deletes it when the scenario
// ends and returns it.
func s3dCreate(t *T, params map[string]any) map[string]any {
	t.Helper()
	created := t.Must("s3_destination.create", params)
	id := Str(created, "id")
	if id == "" {
		t.Fatalf("s3_destination.create(%v) returned no id: %v", params["name"], created)
	}
	platformCleanup(t, "s3_destination.delete", map[string]any{"id": id})
	s3dNoSecret(t, "s3_destination.create", created)
	return created
}

// s3dSearch returns the destinations whose name, endpoint, bucket, region
// or prefix contains search, every page at once.
func s3dSearch(t *T, search string, extra ...any) []map[string]any {
	t.Helper()
	return Items(t.Must("s3_destination.list", s3dWith(map[string]any{"search": search, "limit": -1}, extra...)))
}

// s3dIDs returns the id of every item, in order.
func s3dIDs(items []map[string]any) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, Str(it, "id"))
	}
	return out
}

// s3dOtherBucket is a second bucket of the estate S3 server for a surface.
func s3dOtherBucket(surface string) string {
	switch surface[:3] {
	case "dyn":
		return "mcpe2e-met"
	case "met":
		return "mcpe2e-ind"
	default:
		return "mcpe2e-dyn"
	}
}

// TestS3DestinationV3_Lifecycle drives every s3_destination action but
// sync on each surface, on manager b: test_configuration and its refusals,
// create (normalized prefix, no secret echoed, refusals), get, list
// (search, sort both ways, no secret), options (name order), partial
// updates with and without the secret (destructive when one is sent), test
// of the saved and of changed settings, usage with and without a policy
// that uses the destination (and the in-use lock of update and delete),
// and delete.
func TestS3DestinationV3_Lifecycle(t *testing.T) {
	s3 := platformStartS3(t)
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		bucket, other := "mcpe2e-"+t.Surface[:3], s3dOtherBucket(t.Surface)
		nameA, nameB := s3dName(t, "a"), s3dName(t, "b")
		prefixA, prefixB := "s3dA-"+runID+"-"+t.Surface[:3], "s3dB-"+runID+"-"+t.Surface[:3]
		cfgA := s3.destination(nameA, bucket, "/"+prefixA+"/")

		s3dTestConfiguration(t, s3, cfgA, bucket)
		idA := s3dCreateA(t, s3, cfgA, prefixA)
		idB := Str(s3dCreate(t, s3.destination(nameB, bucket, prefixB)), "id")
		s3dBrowse(t, idA, idB, prefixA)
		s3dUpdate(t, idA, nameB, bucket, other, prefixA, s3.Endpoint)
		s3dTest(t, idA, s3.Endpoint, other)
		s3dUsage(t, idA, idB)
	})
}

// s3dCreateA creates destination cfg and checks the answer (the prefix
// loses its slashes, the secret is never echoed), the create refusals (a
// failing connection test saves nothing, a taken name, no access key) and
// get. It returns the destination's id.
func s3dCreateA(t *T, s3 platformS3, cfg map[string]any, prefix string) string {
	t.Helper()
	name, bucket := Str(cfg, "name"), Str(cfg, "bucket")
	a := s3dCreate(t, cfg)
	id := Str(a, "id")
	if Str(a, "name") != name || Str(a, "prefix") != prefix || Str(a, "bucket") != bucket ||
		Str(a, "endpoint") != s3.Endpoint || Str(a, "region") != "us-east-1" || Str(a, "accessKeyId") != platformS3Access ||
		a["useSsl"] != false || a["forcePathStyle"] != true || a["secretConfigured"] != true || Str(a, "createdAt") == "" {
		t.Fatalf("s3_destination.create = %v", a)
	}
	s3dWantFail(t, "s3_destination.create", s3dWith(cfg, "name", s3dName(t, "bad"), "secretAccessKey", "wrong"), false, "400")
	if left := s3dSearch(t, s3dName(t, "bad")); len(left) != 0 {
		t.Fatalf("a create refused by the connection test saved %v", left)
	}
	if msg := t.MustFail("s3_destination.create", cfg, false); !strings.Contains(strings.ToLower(msg), "unique") {
		t.Fatalf("s3_destination.create with a taken name = %s, want a UNIQUE refusal", msg)
	}
	s3dWantFail(t, "s3_destination.create", s3dWith(cfg, "name", s3dName(t, "nokey"), "accessKeyId", ""), false, "access key ID is required")

	got := t.Must("s3_destination.get", map[string]any{"id": id})
	s3dNoSecret(t, "s3_destination.get", got)
	if Str(got, "id") != id || Str(got, "name") != name || Str(got, "prefix") != prefix || got["secretConfigured"] != true {
		t.Fatalf("s3_destination.get = %v", got)
	}
	s3dWantFail(t, "s3_destination.get", map[string]any{"id": s3dUnknownID}, false, "not found")
	return id
}

// s3dBrowse checks list (search on the name and on the prefix, sort by
// prefix both ways, no secret) and options (name order, no secret) with
// destinations idA and idB, A sorting first by name and by prefix.
func s3dBrowse(t *T, idA, idB, prefixA string) {
	t.Helper()
	mine := s3dName(t, "")
	asc := s3dIDs(s3dSearch(t, mine, "sort", "prefix", "order", "asc"))
	desc := s3dIDs(s3dSearch(t, mine, "sort", "prefix", "order", "desc"))
	if !slices.Equal(asc, []string{idA, idB}) || !slices.Equal(desc, []string{idB, idA}) {
		t.Fatalf("s3_destination.list sorted by prefix: asc %v desc %v, want [%s %s] and the reverse", asc, desc, idA, idB)
	}
	byPrefix := s3dSearch(t, prefixA)
	if len(byPrefix) != 1 || Str(byPrefix[0], "id") != idA {
		t.Fatalf("s3_destination.list search by prefix %s = %v", prefixA, byPrefix)
	}
	s3dNoSecret(t, "s3_destination.list item", byPrefix[0])

	opts := Items(t.Must("s3_destination.options", nil))
	ia, ib := slices.IndexFunc(opts, func(m map[string]any) bool { return Str(m, "id") == idA }),
		slices.IndexFunc(opts, func(m map[string]any) bool { return Str(m, "id") == idB })
	if ia < 0 || ib < 0 || ia > ib {
		t.Fatalf("s3_destination.options = %v, want %s before %s", opts, idA, idB)
	}
	s3dNoSecret(t, "s3_destination.options item", opts[ia])
}

// s3dTestConfiguration checks the unsaved test: a good body passes and is
// not saved, a wrong secret and invalid endpoints are refused. It first
// waits for the S3 gateway to listen: platformStartS3 returns once the
// container runs, and on a busy estate the first probe of manager b can
// still meet "connection refused".
func s3dTestConfiguration(t *T, s3 platformS3, cfg map[string]any, bucket string) {
	t.Helper()
	t.Eventually(60*time.Second, "S3 gateway at "+s3.Endpoint+" to accept connections", func() bool {
		res := t.Call("s3_destination.test_configuration", cfg, false)
		return !res.IsError || !strings.Contains(res.Text, "connection refused")
	})
	if res := t.Must("s3_destination.test_configuration", cfg); Str(res, "message") != s3dConnectionOK {
		t.Fatalf("s3_destination.test_configuration = %v", res)
	}
	if left := s3dSearch(t, Str(cfg, "name")); len(left) != 0 {
		t.Fatalf("s3_destination.test_configuration saved %v", left)
	}
	s3dWantFail(t, "s3_destination.test_configuration", s3dWith(cfg, "secretAccessKey", "wrong"), false, "400")
	s3dWantFail(t, "s3_destination.test_configuration", s3dWith(cfg, "endpoint", "ftp://s3.mcpe2e.invalid"), false,
		"only http and https are supported")
	s3dWantFail(t, "s3_destination.test_configuration", s3dWith(cfg, "endpoint", "http://u:p@s3.mcpe2e.invalid"), false,
		"credentials in the URL are not allowed")
	// Neither endpoint nor region: refused before any network call (an
	// endpoint-less body with a region would be AWS S3).
	s3dWantFail(t, "s3_destination.test_configuration", s3dWith(cfg, "endpoint", nil, "region", nil), false,
		"region is required for AWS S3")
	// Arcane trims the name before the schema check: a blank one fails
	// minLength (422), not the service's "name is required".
	s3dWantFail(t, "s3_destination.test_configuration", s3dWith(cfg, "name", "  "), false, "422", "body.name")
	s3dWantFail(t, "s3_destination.test_configuration", s3.destination(Str(cfg, "name"), bucket+"-nosuch", ""), false, "400")
}

// s3dUpdate checks partial updates of destination id (bucket and prefix as
// created): a rename and a prefix change without the secret, the secret
// needed for a bucket change and asking for confirmation, a failing
// connection test, a taken name and an unknown id. It leaves the
// destination on bucket other with an empty prefix.
func s3dUpdate(t *T, id, takenName, bucket, other, prefix, endpoint string) {
	t.Helper()
	renamed := s3dName(t, "a-renamed")
	upd := t.Must("s3_destination.update", map[string]any{"id": id, "name": renamed})
	s3dNoSecret(t, "s3_destination.update", upd)
	if Str(upd, "name") != renamed {
		t.Fatalf("s3_destination.update of the name = %v", upd)
	}
	got := t.Must("s3_destination.get", map[string]any{"id": id})
	if Str(got, "name") != renamed || Str(got, "bucket") != bucket || Str(got, "prefix") != prefix ||
		Str(got, "endpoint") != endpoint || Str(got, "region") != "us-east-1" || got["forcePathStyle"] != true {
		t.Fatalf("s3_destination.get after a rename = %v, want only the name changed", got)
	}
	if upd = t.Must("s3_destination.update", map[string]any{"id": id, "prefix": ""}); Str(upd, "prefix") != "" || Str(upd, "name") != renamed {
		t.Fatalf("s3_destination.update clearing the prefix = %v", upd)
	}

	// A connection setting needs the secret again, and a call that sends
	// one asks for confirmation.
	s3dWantFail(t, "s3_destination.update", map[string]any{"id": id, "bucket": other}, false, "400", s3dReenter)
	s3dWantFail(t, "s3_destination.update", map[string]any{"id": id, "endpoint": "", "region": ""}, false, "400", s3dReenter)
	withSecret := map[string]any{"id": id, "bucket": other, "secretAccessKey": platformS3Secret}
	s3dWantFail(t, "s3_destination.update", withSecret, false, "destructive when", "replaces the stored secret")
	if got = t.Must("s3_destination.get", map[string]any{"id": id}); Str(got, "bucket") != bucket {
		t.Fatalf("a refused update changed the bucket: %v", got)
	}
	if upd = t.MustConfirm("s3_destination.update", withSecret); Str(upd, "bucket") != other || upd["secretConfigured"] != true {
		t.Fatalf("s3_destination.update of the bucket with the secret = %v", upd)
	}
	// Every update tests the merged settings first: a missing bucket fails
	// and nothing is saved.
	s3dWantFail(t, "s3_destination.update", map[string]any{"id": id, "bucket": other + "-nosuch", "secretAccessKey": platformS3Secret}, true, "400")
	s3dWantFail(t, "s3_destination.update", map[string]any{"id": id, "name": takenName}, false, "400")
	if got = t.Must("s3_destination.get", map[string]any{"id": id}); Str(got, "bucket") != other || Str(got, "name") != renamed {
		t.Fatalf("refused updates changed the destination: %v", got)
	}
	s3dWantFail(t, "s3_destination.update", map[string]any{"id": s3dUnknownID, "name": s3dName(t, "ghost")}, false, "404", "not found")
}

// s3dTest checks the test of a saved destination: its saved settings, a
// body with equal connection settings and no secret, the secret needed for
// other settings, a body without bucket, and an unknown id.
func s3dTest(t *T, id, endpoint, bucket string) {
	t.Helper()
	if res := t.Must("s3_destination.test", map[string]any{"id": id}); Str(res, "message") != s3dConnectionOK {
		t.Fatalf("s3_destination.test of the saved settings = %v", res)
	}
	body := map[string]any{
		"id": id, "name": s3dName(t, "probe"), "bucket": bucket, "endpoint": endpoint, "region": "us-east-1",
		"accessKeyId": platformS3Access, "useSsl": false, "forcePathStyle": true,
	}
	if res := t.Must("s3_destination.test", body); Str(res, "message") != s3dConnectionOK {
		t.Fatalf("s3_destination.test with equal settings and the stored secret = %v", res)
	}
	s3dWantFail(t, "s3_destination.test", s3dWith(body, "bucket", "mcpe2e-elsewhere"), false, "400", s3dReenter)
	// A body is the whole configuration: a left-out bucket is empty.
	s3dWantFail(t, "s3_destination.test", s3dWith(body, "bucket", nil, "secretAccessKey", platformS3Secret), false, "400", "bucket is required")
	s3dWantFail(t, "s3_destination.test", map[string]any{"id": s3dUnknownID}, false, "404", "not found")
}

// s3dUsage checks usage, the in-use lock of update and delete with a
// disabled per-volume policy that stores on destination id, then deletes
// both destinations.
func s3dUsage(t *T, id, idB string) {
	t.Helper()
	if res := t.Must("s3_destination.usage", map[string]any{"id": id}); res["inUse"] != false {
		t.Fatalf("s3_destination.usage of an unused destination = %v", res)
	}
	if res := t.Must("s3_destination.usage", map[string]any{"id": s3dUnknownID}); res["inUse"] != false {
		t.Fatalf("s3_destination.usage of an unknown id = %v, want inUse false", res)
	}

	vol := s3dName(t, "vol")
	if got := t.Must("volume.create", map[string]any{"name": vol, "labels": map[string]any{platformLabel: runID}}); Str(got, "name") != vol {
		t.Fatalf("volume.create = %v", got)
	}
	platformCleanup(t, "volume.delete", map[string]any{"volumeName": vol, "force": true})
	platformCleanup(t, "volume_backup.policy_update", map[string]any{"volumeName": vol, "policies": []any{}})
	// A disabled policy never runs, yet its s3Enabled marks the destination
	// in use.
	pol := map[string]any{"enabled": false, "schedule": "0 3 * * *", "retentionCount": 1, "localEnabled": true, "s3Enabled": true, "s3DestinationId": id}
	set := platformList(t.Must("volume_backup.policy_update", map[string]any{"volumeName": vol, "policies": []any{pol}}), "policies")
	if len(set) != 1 {
		t.Fatalf("volume_backup.policy_update = %v", set)
	}
	if res := t.Must("s3_destination.usage", map[string]any{"id": id}); res["inUse"] != true {
		t.Fatalf("s3_destination.usage with a policy storing on it = %v, want inUse true", res)
	}
	s3dWantFail(t, "s3_destination.delete", map[string]any{"id": id}, true, "409", "in use")
	s3dWantFail(t, "s3_destination.update", map[string]any{"id": id, "prefix": "moved"}, false, "400",
		"cannot change while backups use the destination")
	inUseName := s3dName(t, "a-in-use")
	if upd := t.Must("s3_destination.update", map[string]any{"id": id, "name": inUseName}); Str(upd, "name") != inUseName || Str(upd, "prefix") != "" {
		t.Fatalf("a rename of a destination in use = %v", upd)
	}
	if got := platformList(t.Must("volume_backup.policy_update", map[string]any{"volumeName": vol, "policies": []any{}}), "policies"); len(got) != 0 {
		t.Fatalf("volume_backup.policy_update [] = %v", got)
	}
	if res := t.Must("s3_destination.usage", map[string]any{"id": id}); res["inUse"] != false {
		t.Fatalf("s3_destination.usage after the policy went = %v", res)
	}

	// delete asks for confirmation and keeps the objects in the bucket.
	s3dWantFail(t, "s3_destination.delete", map[string]any{"id": id}, false, "is destructive", "The objects in the bucket stay")
	for _, d := range []string{id, idB} {
		if res := t.MustConfirm("s3_destination.delete", map[string]any{"id": d}); Str(res, "message") != "S3 destination deleted successfully" {
			t.Fatalf("s3_destination.delete = %v", res)
		}
		s3dWantFail(t, "s3_destination.get", map[string]any{"id": d}, false, "not found")
	}
	if left := s3dSearch(t, s3dName(t, "")); len(left) != 0 {
		t.Fatalf("destinations left after delete: %v", left)
	}
	s3dWantFail(t, "s3_destination.delete", map[string]any{"id": s3dUnknownID}, true, "404", "not found")
}

// s3dSyncForeign returns the destinations of manager b that this domain's
// scenarios did not create, which a sync would delete.
func s3dSyncForeign(t *T) []string {
	t.Helper()
	var foreign []string
	for _, it := range Items(t.Must("s3_destination.list", map[string]any{"limit": -1})) {
		if !strings.HasPrefix(Str(it, "name"), "mcpe2e-s3_destination-") {
			foreign = append(foreign, Str(it, "name"))
		}
	}
	return foreign
}

// s3dSyncGuard waits up to wait for manager b to hold no destination of
// another scenario and skips the subtest otherwise. The scenario calls it
// again right before each sync that sweeps, because another scenario can
// create a destination on b between two syncs.
func s3dSyncGuard(t *T, wait time.Duration) {
	t.Helper()
	foreign := s3dSyncForeign(t)
	for deadline := time.Now().Add(wait); len(foreign) > 0 && time.Now().Before(deadline); foreign = s3dSyncForeign(t) {
		time.Sleep(5 * time.Second)
	}
	if len(foreign) > 0 {
		t.Skipf("s3_destination.sync not run: manager b holds S3 destinations of other scenarios (%s), which a sync would delete", strings.Join(foreign, ", "))
	}
}

// TestS3DestinationV3_Sync pushes destination sets into manager b the way
// a manager syncs its agents: a new id, the same id changed, a set whose
// last item is invalid (the items before it saved, nothing deleted), and
// the empty set. Sync replaces the whole set (unlisted destinations are
// deleted) and Arcane cannot scope it, so the subtest waits up to two
// minutes for b to hold no destination of another scenario, checks again
// right before each later sync that sweeps, and skips otherwise. No
// connection test runs, so the .invalid endpoint is never contacted.
func TestS3DestinationV3_Sync(t *testing.T) {
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		s3dSyncGuard(t, 2*time.Minute)
		sent := "2026-01-01T00:00:00Z"
		item := func(label, secret string) map[string]any {
			return map[string]any{
				"id": platformUUID(s3dName(t, "sync-"+label)), "name": s3dName(t, "sync-"+label), "bucket": "synced",
				"region": "us-east-1", "endpoint": "http://s3.mcpe2e.invalid", "accessKeyId": "a", "secretAccessKey": secret,
				"useSsl": false, "forcePathStyle": true, "prefix": "/p/", "createdAt": sent, "updatedAt": sent,
			}
		}
		one, two, bad := item("one", "s"), item("two", "s"), item("bad", "")
		idOne, idTwo, idBad := Str(one, "id"), Str(two, "id"), Str(bad, "id")
		for _, id := range []string{idOne, idTwo, idBad} {
			platformCleanup(t, "s3_destination.delete", map[string]any{"id": id})
		}

		s3dWantFail(t, "s3_destination.sync", map[string]any{"destinations": []any{one}}, false,
			"is destructive", "whose id is not listed is deleted")
		// The createdAt sent is stored, the updatedAt sent is not: gorm's
		// Save stamps the time of the call on a new destination too.
		before := time.Now().Add(-time.Minute)
		if res := t.MustConfirm("s3_destination.sync", map[string]any{"destinations": []any{one}}); Str(res, "message") != "S3 destinations synced successfully" {
			t.Fatalf("s3_destination.sync = %v", res)
		}
		got := t.Must("s3_destination.get", map[string]any{"id": idOne})
		s3dNoSecret(t, "s3_destination.get", got)
		if Str(got, "name") != Str(one, "name") || Str(got, "prefix") != "p" || got["secretConfigured"] != true ||
			!s3dSameTime(Str(got, "createdAt"), sent) || !s3dAfter(Str(got, "updatedAt"), before) {
			t.Fatalf("a new destination after sync = %v, want createdAt %s and updatedAt the time of the call", got, sent)
		}

		// The same id changed: the name follows, the createdAt sent is
		// kept, and updatedAt is again the time of the call.
		before = time.Now().Add(-time.Second)
		changed := s3dWith(one, "name", s3dName(t, "sync-one-renamed"))
		s3dSyncGuard(t, 0)
		t.MustConfirm("s3_destination.sync", map[string]any{"destinations": []any{changed}})
		got = t.Must("s3_destination.get", map[string]any{"id": idOne})
		if Str(got, "name") != Str(changed, "name") || !s3dSameTime(Str(got, "createdAt"), sent) || !s3dAfter(Str(got, "updatedAt"), before) {
			t.Fatalf("a changed destination after sync = %v, want the new name, createdAt %s and updatedAt the time of the call", got, sent)
		}

		// An invalid item stops the call: the items before it are saved
		// and no destination is deleted.
		s3dWantFail(t, "s3_destination.sync", map[string]any{"destinations": []any{two, bad}}, true, "400", "secret access key is required")
		t.Must("s3_destination.get", map[string]any{"id": idOne})
		if got = t.Must("s3_destination.get", map[string]any{"id": idTwo}); Str(got, "name") != Str(two, "name") {
			t.Fatalf("the item before the invalid one = %v", got)
		}
		s3dWantFail(t, "s3_destination.get", map[string]any{"id": idBad}, false, "not found")

		s3dSyncGuard(t, 0)
		t.MustConfirm("s3_destination.sync", map[string]any{"destinations": []any{}})
		for _, id := range []string{idOne, idTwo} {
			s3dWantFail(t, "s3_destination.get", map[string]any{"id": id}, false, "not found")
		}
	})
}

// s3dSameTime reports whether two RFC 3339 times are the same instant.
func s3dSameTime(a, b string) bool {
	ta, errA := time.Parse(time.RFC3339Nano, a)
	tb, errB := time.Parse(time.RFC3339Nano, b)
	return errA == nil && errB == nil && ta.Equal(tb)
}

// s3dAfter reports whether an RFC 3339 time is not before t0.
func s3dAfter(s string, t0 time.Time) bool {
	ts, err := time.Parse(time.RFC3339Nano, s)
	return err == nil && !ts.Before(t0)
}
