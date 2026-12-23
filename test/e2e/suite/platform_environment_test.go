// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"strings"
	"testing"
	"time"
)

// TestPlatform_EnvironmentAgent drives an agent environment end to end
// against an agent of the test's own (ev3Agent), enrolled with a bound
// token and connected through the tunnel, as every remote environment is in
// Arcane v3: get (host and tunnel fields), list by transport, test,
// version, sync (an activity, then this environment's history cleared),
// tunnel_restart (a new session, recorded as restarted by user) and update
// enabled=false, which disconnects the agent until enabled=true lets it
// back in.
func TestPlatform_EnvironmentAgent(t *testing.T) {
	envID := ev3Agent(t)
	if envID == "" {
		return
	}
	EachSurface(t, func(t *T) {
		got := ev3Online(t, envID, 90*time.Second)
		if Str(got, "enabled") != "true" || Str(got, "agentHost.hostname") == "" || platformNum(got, "agentTunnelStats.sessions") < 1 ||
			ev3Version(Str(got, "agentHost.agentVersion")) != ev3Version(estate.ArcaneVersion) {
			t.Fatalf("environment.get of a connected agent = %s", coreJSON(got))
		}
		name := Str(got, "name")
		// A connected agent matches its transport, not type agent.
		if FindItem(Items(t.Must("environment.list", map[string]any{"search": name, "type": "websocket,grpc"})), "id", envID) == nil {
			t.Fatalf("environment.list type=websocket,grpc does not find the connected agent %s", envID)
		}
		if FindItem(Items(t.Must("environment.list", map[string]any{"search": name, "type": "agent"})), "id", envID) != nil {
			t.Fatalf("environment.list type=agent lists the connected agent %s", envID)
		}
		if res := t.Must("environment.test", map[string]any{"environmentId": envID}); Str(res, "status") != "online" {
			t.Fatalf("environment.test of a connected agent = %s", coreJSON(res))
		}
		if v := t.Must("environment.version", map[string]any{"environmentId": envID}); ev3Version(Str(v, "currentVersion")) != ev3Version(estate.ArcaneVersion) {
			t.Fatalf("environment.version = %s, want %s", coreJSON(v), estate.ArcaneVersion)
		}

		ev3SyncAndClear(t, envID)
		ev3TunnelRestart(t, envID, Str(got, "agentSessionId"))
		ev3DisableEnable(t, envID)
	})
}

// ev3SyncAndClear syncs the agent environment envID (the manager's
// registries, S3 destinations and git repositories, pushed as an activity
// of the environment), then clears this environment's (and only this
// environment's) activity history.
func ev3SyncAndClear(t *T, envID string) {
	t.Helper()
	synced := t.Must("environment.sync", map[string]any{"environmentId": envID})
	actID := Str(synced, "activityId")
	if actID == "" || !strings.Contains(Str(synced, "message"), "synced") {
		t.Fatalf("environment.sync = %s", coreJSON(synced))
	}
	t.Eventually(30*time.Second, "the sync activity to complete", func() bool {
		a := t.Must("activity.get", map[string]any{"environmentId": envID, "activityId": actID})
		return Str(a, "activity.status") == "success"
	})
	cleared := t.MustConfirm("activity.clear_history", map[string]any{"environmentId": envID})
	if platformNum(cleared, "deleted") < 1 {
		t.Fatalf("activity.clear_history deleted nothing: %v", cleared)
	}
	for _, it := range Items(t.Must("activity.list", map[string]any{"environmentId": envID, "limit": 100})) {
		if Str(it, "id") == actID {
			t.Fatalf("activity %s still listed after activity.clear_history", actID)
		}
	}
}

// ev3TunnelRestart restarts the tunnel of envID, whose session was before:
// the agent reconnects with a new session, and the disconnect is recorded
// with the reason given (v3.2.1, #5130).
func ev3TunnelRestart(t *T, envID, before string) {
	t.Helper()
	restarted := t.Must("environment.tunnel_restart", map[string]any{"environmentId": envID})
	if restarted["reconnected"] != true || Str(restarted, "sessionId") == "" || Str(restarted, "sessionId") == before {
		t.Fatalf("environment.tunnel_restart = %s (session before %q)", coreJSON(restarted), before)
	}
	after := ev3Online(t, envID, 60*time.Second)
	if r := Str(after, "agentTunnelStats.lastDisconnectReason"); r != "restarted by user" {
		t.Fatalf("lastDisconnectReason after tunnel_restart = %q: %s", r, coreJSON(after))
	}
}

// ev3DisableEnable disables envID, which closes the tunnel and refuses the
// agent's token, and enables it again, which lets the agent (it keeps
// retrying) back in.
func ev3DisableEnable(t *T, envID string) {
	t.Helper()
	if off := t.Must("environment.update", map[string]any{"environmentId": envID, "enabled": false}); Str(off, "enabled") != "false" {
		t.Fatalf("environment.update enabled=false = %s", coreJSON(off))
	}
	t.Eventually(30*time.Second, "the disabled environment's agent to be disconnected", func() bool {
		return Str(t.Must("environment.get", map[string]any{"environmentId": envID}), "connected") != "true"
	})
	if on := t.Must("environment.update", map[string]any{"environmentId": envID, "enabled": true}); Str(on, "enabled") != "true" {
		t.Fatalf("environment.update enabled=true = %s", coreJSON(on))
	}
	ev3Online(t, envID, 90*time.Second)
}

// TestPlatform_EnvironmentEdge covers how an agent joins in Arcane v3,
// where enrollment replaced v2's edge pairing: a bound token from
// environment.deployment_snippets enrolls into its environment (the call
// needs confirm, a requestId retry gets the same answer, the used token is
// then refused), the agent token completes pairing as an older agent would,
// and an unbound token (enrollment_token_create, list, secret_get) creates
// a new environment named after the hostname, gives an agent re-enrolling
// with its own token its environment back without spending a use, and
// stops working once revoked (enrollment_token_delete).
func TestPlatform_EnvironmentEdge(t *testing.T) {
	EachSurface(t, func(t *T) {
		name := ev3Name(t, "enroll")
		created := t.Must("environment.create", map[string]any{"name": name})
		envID := Str(created, "id")
		if envID == "" {
			t.Fatalf("environment.create = %v", created)
		}
		t.Cleanup("environment.delete", map[string]any{"environmentId": envID})
		token := Str(t.Must("environment.deployment_snippets", map[string]any{"environmentId": envID}), "enrollmentToken")
		bound := map[string]any{"arcaneEnrollmentToken": token, "hostname": name + "-host", "requestId": name + "-request"}

		// Always destructive: refused without confirm, with its note.
		msg := t.MustFail("environment.enroll", bound, false)
		ev3Has(t, "environment.enroll without confirm", msg, "confirm", "issues that environment a new agent token")
		gotID, agentToken := ev3MustEnroll(t, bound)
		if gotID != envID {
			t.Fatalf("enrolling with the bound token of %s gave environment %s", envID, gotID)
		}
		// A retry with the same requestId gets the same answer.
		if againID, againToken := ev3MustEnroll(t, bound); againID != envID || againToken != agentToken {
			t.Fatalf("enroll retry with the same requestId = %s %q, want %s and the first token", againID, againToken, envID)
		}
		ev3EnrollRefused(t, map[string]any{"arcaneEnrollmentToken": token, "hostname": name + "-host"})
		if tok := ev3Token(t, "environmentId", envID); tok == nil || Str(tok, "useCount") != "1" || Str(tok, "environmentName") != name {
			t.Fatalf("bound token after its use = %v", tok)
		}

		// Pairing with the agent token, as an agent older than enrollment
		// does: the environment leaves pending, offline with no tunnel.
		paired := t.Must("environment.pair", map[string]any{"apiKey": agentToken})
		ev3Has(t, "environment.pair", Str(paired, "message"), "pairing completed")
		if got := t.Must("environment.get", map[string]any{"environmentId": envID}); Str(got, "status") != "offline" || Str(got, "connected") == "true" {
			t.Fatalf("environment after pairing = %s", coreJSON(got))
		}
		ev3Has(t, "a second environment.pair", t.MustFail("environment.pair", map[string]any{"apiKey": agentToken}, false), "not in pending status")
		ev3Has(t, "environment.pair with an unknown key", t.MustFail("environment.pair", map[string]any{"apiKey": "arc_" + strings.Repeat("0", 64)}, false), "401")

		ev3UnboundToken(t, name)
	})
}

// ev3UnboundToken covers an enrollment token bound to no environment, from
// creation to revocation.
func ev3UnboundToken(t *T, name string) {
	t.Helper()
	created := t.Must("environment.enrollment_token_create", map[string]any{"name": "  " + name + "-token  ", "maxUses": 2})
	id, token := Str(created, "id"), Str(created, "token")
	if id == "" || !strings.HasPrefix(token, "arc_etkn_") || Str(created, "name") != name+"-token" || Str(created, "maxUses") != "2" {
		t.Fatalf("environment.enrollment_token_create = %s", coreJSON(created))
	}
	t.Cleanup("environment.enrollment_token_delete", map[string]any{"id": id})
	listed := ev3Token(t, "id", id)
	if listed == nil || Str(listed, "name") != name+"-token" || Str(listed, "useCount") != "0" || listed["token"] != nil || listed["environmentId"] != nil {
		t.Fatalf("environment.enrollment_token_list row of %s = %v", id, listed)
	}
	if secret := t.Must("environment.enrollment_token_secret_get", map[string]any{"id": id}); Str(secret, "token") != token {
		t.Fatalf("environment.enrollment_token_secret_get = %s, want the created token", coreJSON(secret))
	}
	ev3Has(t, "environment.enrollment_token_secret_get of an unknown ID", t.MustFail("environment.enrollment_token_secret_get", map[string]any{"id": "00000000-0000-4000-8000-000000000000"}, false), "not found")

	// An unbound token creates an environment named after the hostname.
	host := name + "-new"
	newID, newToken := ev3MustEnroll(t, map[string]any{"arcaneEnrollmentToken": token, "hostname": host})
	t.Cleanup("environment.delete", map[string]any{"environmentId": newID})
	if got := t.Must("environment.get", map[string]any{"environmentId": newID}); Str(got, "name") != host || Str(got, "apiUrl") != "agent://"+host || Str(got, "status") != "pending" {
		t.Fatalf("environment enrolled with an unbound token = %s", coreJSON(got))
	}
	// The agent re-enrolling with its own token gets its environment back,
	// and no use of the token is spent.
	if againID, _ := ev3MustEnroll(t, map[string]any{"arcaneEnrollmentToken": token, "arcaneAgentToken": newToken, "hostname": host + "-other"}); againID != newID {
		t.Fatalf("re-enrolling with the agent token gave environment %s, want %s", againID, newID)
	}
	if row := ev3Token(t, "id", id); row == nil || Str(row, "useCount") != "1" {
		t.Fatalf("unbound token after one enrollment and one re-enrollment = %v, want useCount 1", row)
	}

	// Revoke: refused without confirm (with its note), then gone.
	ev3Has(t, "environment.enrollment_token_delete without confirm", t.MustFail("environment.enrollment_token_delete", map[string]any{"id": id}, false), "confirm", "can no longer enroll")
	ev3Has(t, "environment.enrollment_token_delete", Str(t.MustConfirm("environment.enrollment_token_delete", map[string]any{"id": id}), "message"), "revoked")
	if ev3Token(t, "id", id) != nil {
		t.Fatalf("enrollment token %s still listed after delete", id)
	}
	ev3Has(t, "a second environment.enrollment_token_delete", t.MustFail("environment.enrollment_token_delete", map[string]any{"id": id}, true), "not found")
	ev3EnrollRefused(t, map[string]any{"arcaneEnrollmentToken": token, "hostname": host + "-late"})
}
