// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// ev3Name names a resource of the environment scenarios:
// mcpe2e-environment-<run>-<surface>-<label>. The run ID is hex, so the name
// is its own agent:// slug.
func ev3Name(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-environment-%s-%s-%s", runID, t.Surface[:3], label)
}

// ev3Has fails t unless msg contains every one of subs.
func ev3Has(t *T, what, msg string, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if !strings.Contains(msg, s) {
			t.Fatalf("%s: %q does not contain %q", what, msg, s)
		}
	}
}

// ev3Version strips the leading v of a version, which Arcane reports
// either way.
func ev3Version(v string) string { return strings.TrimPrefix(v, "v") }

// ev3Token returns the enrollment token record of the list whose field
// equals value, or nil.
func ev3Token(t *T, field, value string) map[string]any {
	t.Helper()
	return FindItem(Items(t.Must("environment.enrollment_token_list", nil)), field, value)
}

// ev3Enroll runs environment.enroll with confirm and returns its result.
// Arcane allows 30 enrollments a minute per client IP (burst 10), and every
// scenario of the suite enrolls from this host's address: a 429 is retried.
func ev3Enroll(t *T, args map[string]any) *surfacecall.Result {
	t.Helper()
	for attempt := 1; ; attempt++ {
		res := t.Attempt("environment.enroll", args, true)
		if !res.IsError || attempt == 5 || !strings.Contains(res.Text, "429") {
			return res
		}
		t.Logf("environment.enroll rate limited, retrying: %s", res.Text)
		time.Sleep(10 * time.Second)
	}
}

// ev3EnrollRefused runs environment.enroll with confirm, which must fail
// with Arcane's refusal of the token (a 429 is retried as in ev3Enroll).
func ev3EnrollRefused(t *T, args map[string]any) {
	t.Helper()
	for attempt := 1; ; attempt++ {
		msg := t.MustFail("environment.enroll", args, true)
		if attempt < 5 && strings.Contains(msg, "429") {
			t.Logf("environment.enroll rate limited, retrying: %s", msg)
			time.Sleep(10 * time.Second)
			continue
		}
		ev3Has(t, "environment.enroll with a used or revoked token", msg, "invalid enrollment token")
		return
	}
}

// ev3MustEnroll is ev3Enroll that must succeed, returning the environment
// ID and the agent token.
func ev3MustEnroll(t *T, args map[string]any) (envID, token string) {
	t.Helper()
	res := ev3Enroll(t, args)
	if res.IsError {
		t.Fatalf("environment.enroll(%v): %s", args, res.Text)
	}
	envID, token = Str(res.Data, "environmentId"), Str(res.Data, "token")
	if envID == "" || !strings.HasPrefix(token, "arc_") {
		t.Fatalf("environment.enroll = %v", res.Data)
	}
	return envID, token
}

// ev3Agent enrolls an agent environment of this test's own and returns its
// ID: the agent runs in the estate's primary daemon on the host network,
// with ports of its own (two agents on the host network otherwise collide on
// 3551 and 3552), its data and temporary directories on tmpfs, and manager
// a's compose name as its manager URL (the token embeds manager a's
// ARCANE_APP_URL, localhost:13552, which the daemon's network cannot reach).
// Everything is removed when t ends, the agent image too when the daemon
// did not have it. It returns "" when pulling the image was excused
// (pv3Pull): the test ends.
func ev3Agent(t *testing.T) string {
	t.Helper()
	h := newT(t, "dynamic", Options{Env: Local})
	const repo = "ghcr.io/getarcaneapp/agent"
	if !pv3Pull(t, h, "", repo, estate.ArcaneVersion, true) {
		return ""
	}
	name := fmt.Sprintf("mcpe2e-environment-%s-agent", runID)
	port := hostPorts.Take(2)
	env := h.Call("environment.create", map[string]any{"name": name}, false)
	envID := Str(env.Data, "id")
	if env.IsError || envID == "" {
		t.Fatalf("environment.create: %s", env.Text)
	}
	h.Cleanup("environment.delete", map[string]any{"environmentId": envID})
	snip := h.Call("environment.deployment_snippets", map[string]any{"environmentId": envID}, false)
	token := Str(snip.Data, "enrollmentToken")
	if snip.IsError || token == "" {
		t.Fatalf("environment.deployment_snippets: %s", snip.Text)
	}
	ctr := h.Call("container.create", map[string]any{
		"name":  name,
		"image": repo + ":" + estate.ArcaneVersion,
		"env": []any{
			"ARCANE_AGENT=true", "ARCANE_AGENT_TOKEN=" + token, "ARCANE_MANAGER_API_URL=http://arcane-a:3552",
			"ARCANE_ANALYTICS_ENABLED=false", "ARCANE_UPDATE_CHECK_ENABLED=false",
			fmt.Sprintf("ARCANE_PORT=%d", port), fmt.Sprintf("ARCANE_ACTOR_PORT=%d", port+1),
		},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
		"hostConfig": map[string]any{
			"networkMode": "host",
			"binds":       []any{"/var/run/docker.sock:/var/run/docker.sock"},
			"mounts": []any{
				map[string]any{"type": "tmpfs", "source": "", "target": "/app/data"},
				map[string]any{"type": "tmpfs", "source": "", "target": "/tmp"},
			},
		},
	}, false)
	ctrID := Str(ctr.Data, "id")
	if ctr.IsError || ctrID == "" {
		t.Fatalf("container.create (agent): %s", ctr.Text)
	}
	h.Cleanup("container.delete", map[string]any{"containerId": ctrID, "force": true, "volumes": true})
	deadline := time.Now().Add(90 * time.Second)
	for {
		got := h.Call("environment.get", map[string]any{"environmentId": envID}, false)
		if !got.IsError && Str(got.Data, "status") == "online" && Str(got.Data, "connected") == "true" {
			return envID
		}
		if time.Now().After(deadline) {
			logs := h.Call("container.logs", map[string]any{"containerId": ctrID, "tail": "30"}, false)
			t.Fatalf("the environment agent did not come online: %s\nagent logs: %s", got.Text, logs.Text)
		}
		time.Sleep(time.Second)
	}
}

// ev3Online waits until environment envID's agent is connected again.
func ev3Online(t *T, envID string, timeout time.Duration) map[string]any {
	t.Helper()
	var got map[string]any
	t.Eventually(timeout, "environment "+envID+" to be online and connected", func() bool {
		got = t.Must("environment.get", map[string]any{"environmentId": envID})
		return Str(got, "status") == "online" && Str(got, "connected") == "true"
	})
	return got
}

// TestEnvironmentV3_Lifecycle drives a pending environment (one no agent
// ever connected to) through every action that works on it, and checks the
// refusals of those that need a connected agent or agent mTLS: create (the
// agent:// URL from the name, a second one with the same name, disabled),
// get, list with search, type and sort, update, test and version on it and
// on the local environment, deployment_snippets (a new bound token each
// time, replacing the previous one), the mTLS downloads (404 on a manager
// without agent mTLS), tunnel_restart and sync (refused), and delete (its
// refusal without confirm, then the environment and its token gone).
func TestEnvironmentV3_Lifecycle(t *testing.T) {
	EachSurface(t, func(t *T) {
		name := ev3Name(t, "life")
		id, dupID := ev3CreatePending(t, name)

		got := t.Must("environment.get", map[string]any{"environmentId": id})
		if Str(got, "name") != name || Str(got, "status") != "pending" || Str(got, "connected") == "true" {
			t.Fatalf("environment.get of a pending environment = %s", coreJSON(got))
		}
		ev3Has(t, "environment.get of an unknown ID", t.MustFail("environment.get", map[string]any{"environmentId": "00000000-0000-4000-8000-000000000000"}, false), "not found")

		ev3List(t, name, id, dupID)
		ev3UpdatePending(t, id, name)

		// test and version need the agent: on the pending environment they
		// fail and it stays pending; the local environment answers both.
		// Since v3.4.2 (#5555) a 503 with the reason as its detail (v3.4.1:
		// 500 unexpected error occurred, the reason in errors), with the
		// agent hint.
		ev3Has(t, "environment.test of a pending environment", t.MustFail("environment.test", map[string]any{"environmentId": id}, false),
			"503", "agent is not connected", "could not reach this environment's agent")
		if st := Str(t.Must("environment.get", map[string]any{"environmentId": id}), "status"); st != "pending" {
			t.Fatalf("status after a failed test = %q, want pending", st)
		}
		if res := t.Must("environment.test", map[string]any{"environmentId": "0"}); Str(res, "status") != "online" {
			t.Fatalf("environment.test of the local environment = %s", coreJSON(res))
		}
		ev3Has(t, "environment.version of a pending environment", t.MustFail("environment.version", map[string]any{"environmentId": id}, false), "not connected")
		if v := t.Must("environment.version", map[string]any{"environmentId": "0"}); ev3Version(Str(v, "currentVersion")) != ev3Version(estate.ArcaneVersion) {
			t.Fatalf("environment.version of the local environment = %s, want %s", coreJSON(v), estate.ArcaneVersion)
		}

		ev3Snippets(t, id)

		// No agent mTLS on the estate: the downloads say so.
		ev3Has(t, "environment.mtls_bundle_download", t.MustFail("environment.mtls_bundle_download", map[string]any{"environmentId": id}, false), "not available")
		ev3Has(t, "environment.mtls_file_download", t.MustFail("environment.mtls_file_download", map[string]any{"environmentId": id, "fileName": "ca.crt"}, false), "not available")
		ev3Has(t, "environment.mtls_ca_download", t.MustFail("environment.mtls_ca_download", nil, false), "not available")
		ev3Has(t, "environment.mtls_bundle_download of 0", t.MustFail("environment.mtls_bundle_download", map[string]any{"environmentId": "0"}, false), "not an agent")

		ev3Has(t, "environment.tunnel_restart of a pending environment", t.MustFail("environment.tunnel_restart", map[string]any{"environmentId": id}, false), "not connected")
		ev3Has(t, "environment.sync of a pending environment", t.MustFail("environment.sync", map[string]any{"environmentId": id}, false),
			"503", "failed to sync container registries", "agent is not connected", "could not reach this environment's agent")
		ev3Has(t, "environment.sync of the local environment", t.MustFail("environment.sync", map[string]any{"environmentId": "0"}, false),
			"500", "Failed to sync container registries", "Other resource groups may have synced")

		ev3DeletePending(t, id, name)
	})
}

// ev3CreatePending creates two pending environments named name and
// returns their IDs: the first enabled by default with the name as its
// agent:// slug, the second disabled, its URL with its ID appended.
func ev3CreatePending(t *T, name string) (id, dupID string) {
	t.Helper()
	created := t.Must("environment.create", map[string]any{"name": name})
	id = Str(created, "id")
	if id == "" || Str(created, "status") != "pending" || Str(created, "enabled") != "true" || Str(created, "apiUrl") != "agent://"+name {
		t.Fatalf("environment.create = %s", coreJSON(created))
	}
	t.Cleanup("environment.delete", map[string]any{"environmentId": id})
	dup := t.Must("environment.create", map[string]any{"name": name, "enabled": false})
	dupID = Str(dup, "id")
	t.Cleanup("environment.delete", map[string]any{"environmentId": dupID})
	if dupID == "" || dupID == id || Str(dup, "apiUrl") != "agent://"+name+"-"+dupID || Str(dup, "enabled") != "false" {
		t.Fatalf("second environment.create with name %s = %s", name, coreJSON(dup))
	}
	return id, dupID
}

// ev3UpdatePending renames environment id (the URL keeps the name it was
// made from), disables and enables it.
func ev3UpdatePending(t *T, id, name string) {
	t.Helper()
	renamed := t.Must("environment.update", map[string]any{"environmentId": id, "name": name + "-renamed"})
	if Str(renamed, "name") != name+"-renamed" || Str(renamed, "apiUrl") != "agent://"+name {
		t.Fatalf("environment.update name = %s", coreJSON(renamed))
	}
	if off := t.Must("environment.update", map[string]any{"environmentId": id, "enabled": false}); Str(off, "enabled") != "false" || Str(off, "name") != name+"-renamed" {
		t.Fatalf("environment.update enabled=false = %s", coreJSON(off))
	}
	if on := t.Must("environment.update", map[string]any{"environmentId": id, "enabled": true}); Str(on, "enabled") != "true" {
		t.Fatalf("environment.update enabled=true = %s", coreJSON(on))
	}
}

// ev3Provider creates a disabled variable provider given to the
// environments envIDs, which nothing reads, and returns its ID.
func ev3Provider(t *T, label string, envIDs ...any) string {
	t.Helper()
	res := t.MustResult("variable.provider_create", map[string]any{
		"name": ev3Name(t, label), "presetId": "generic-http-json", "enabled": false,
		"inputs":         map[string]any{"baseUrl": "http://source.mcpe2e.invalid", "endpoint": "/v1"},
		"environmentIds": envIDs,
	}, false)
	p, _ := res.Data["provider"].(map[string]any)
	id := Str(p, "id")
	if id == "" {
		t.Fatalf("variable.provider_create %s = %s", label, coreJSON(res.Data))
	}
	vpDrop(t, id)
	return id
}

// ev3DeletePending deletes environment id: refused without confirm (with
// its note), then gone with its bound enrollment token and the variable
// provider scoped to it alone, while one it shares with environment 0
// stays, on 0 only.
func ev3DeletePending(t *T, id, name string) {
	t.Helper()
	alone, shared := ev3Provider(t, "alone", id), ev3Provider(t, "shared", id, "0")
	ev3Has(t, "environment.delete without confirm", t.MustFail("environment.delete", map[string]any{"environmentId": id}, false),
		"confirm", "federated credentials", "variable providers scoped to it alone")
	if ev3Token(t, "environmentId", id) == nil {
		t.Fatalf("environment %s has no bound enrollment token before delete", id)
	}
	t.MustConfirm("environment.delete", map[string]any{"environmentId": id})
	ev3Has(t, "environment.get after delete", t.MustFail("environment.get", map[string]any{"environmentId": id}, false), "not found")
	if FindItem(Items(t.Must("environment.list", map[string]any{"search": name})), "id", id) != nil {
		t.Fatalf("environment %s still listed after delete", id)
	}
	if tok := ev3Token(t, "environmentId", id); tok != nil {
		t.Fatalf("the bound enrollment token outlived its environment: %v", tok)
	}
	ev3Has(t, "the provider scoped to the deleted environment alone", t.MustFail("variable.provider_get", map[string]any{"id": alone}, false), "provider not found")
	if p := t.Must("variable.provider_get", map[string]any{"id": shared}); coreRaw(p["environmentIds"]) != `["0"]` {
		t.Fatalf("the provider shared with environment 0 = %s", coreJSON(p))
	}
	ev3Has(t, "a second environment.delete", t.MustFail("environment.delete", map[string]any{"environmentId": id}, true), "not found")
}

// ev3List checks environment.list's search, type and sort on two pending
// environments named name.
func ev3List(t *T, name, id, dupID string) {
	t.Helper()
	found := Items(t.Must("environment.list", map[string]any{"search": name}))
	if FindItem(found, "id", id) == nil || FindItem(found, "id", dupID) == nil {
		t.Fatalf("environment.list search=%s = %v", name, found)
	}
	// Never connected: type agent matches, a transport does not.
	if FindItem(Items(t.Must("environment.list", map[string]any{"search": name, "type": "agent"})), "id", id) == nil {
		t.Fatalf("environment.list type=agent does not find the pending environment %s", id)
	}
	if got := Items(t.Must("environment.list", map[string]any{"search": name, "type": "websocket,grpc"})); len(got) != 0 {
		t.Fatalf("environment.list type=websocket,grpc lists environments never connected: %v", got)
	}
	// Any type leaves out the local environment.
	if FindItem(Items(t.Must("environment.list", map[string]any{"type": "agent", "limit": 100})), "id", "0") != nil {
		t.Fatalf("environment.list type=agent lists the local environment")
	}
	if FindItem(Items(t.Must("environment.list", map[string]any{"limit": 100})), "id", "0") == nil {
		t.Fatalf("environment.list without type does not list the local environment")
	}
	if got := Items(t.Must("environment.list", map[string]any{"search": name, "sort": "status", "order": "desc"})); len(got) != 2 {
		t.Fatalf("environment.list sort=status = %v", got)
	}
}

// ev3Snippets checks environment.deployment_snippets: the agent command
// with a bound single-use token that embeds the manager URL, listed under
// the environment, and replaced by the next call.
func ev3Snippets(t *T, id string) {
	t.Helper()
	snip := t.Must("environment.deployment_snippets", map[string]any{"environmentId": id})
	token := Str(snip, "enrollmentToken")
	if !strings.HasPrefix(token, "arc_etkn_") {
		t.Fatalf("environment.deployment_snippets enrollmentToken = %q", token)
	}
	ev3Has(t, "dockerRun", Str(snip, "dockerRun"), "ARCANE_AGENT=true", "ARCANE_AGENT_TRANSPORT=auto", "ARCANE_AGENT_TOKEN="+token, "ghcr.io/getarcaneapp/agent")
	ev3Has(t, "dockerCompose", Str(snip, "dockerCompose"), "ARCANE_AGENT_TOKEN="+token)
	// The token carries manager a's ARCANE_APP_URL: no manager URL needed.
	if strings.Contains(Str(snip, "dockerRun"), "ARCANE_MANAGER_API_URL") || snip["mtls"] != nil {
		t.Fatalf("snippets on a manager with ARCANE_APP_URL and no agent mTLS = %s", coreJSON(snip))
	}
	first := ev3Token(t, "environmentId", id)
	if first == nil || Str(first, "maxUses") != "1" || Str(first, "useCount") != "0" || first["token"] != nil {
		t.Fatalf("bound enrollment token of %s = %v", id, first)
	}
	again := Str(t.Must("environment.deployment_snippets", map[string]any{"environmentId": id}), "enrollmentToken")
	if again == "" || again == token {
		t.Fatalf("a second environment.deployment_snippets returned token %q (first %q)", again, token)
	}
	if ev3Token(t, "id", Str(first, "id")) != nil {
		t.Fatalf("the first bound token %s survived the second snippets call", Str(first, "id"))
	}
	if second := ev3Token(t, "environmentId", id); second == nil || Str(second, "id") == Str(first, "id") {
		t.Fatalf("bound token after the second snippets call = %v", second)
	}
	ev3Has(t, "environment.deployment_snippets of 0", t.MustFail("environment.deployment_snippets", map[string]any{"environmentId": "0"}, false), "400")
}

// ev3MTLSPassword is the private mTLS manager's administrator password
// (it must pass Arcane's default password policy).
const ev3MTLSPassword = "Arcane-e2e-mtls1" // #nosec G101 -- a throwaway manager's test password.

// ev3StartMTLSManager runs a manager of this test's own in the estate's
// primary daemon with agent mTLS optional (Arcane generates the CA and the
// agents' certificates), no local Docker and its data on tmpfs, and returns
// its base URL as the test host reaches it. Everything is removed when t
// ends, the image too when the daemon did not have it. It returns "" when
// pulling the image was excused (pv3Pull).
func ev3StartMTLSManager(t *testing.T) string {
	t.Helper()
	h := newT(t, "dynamic", Options{Env: Local})
	const repo = "ghcr.io/getarcaneapp/manager"
	if !pv3Pull(t, h, "", repo, estate.ArcaneVersion, true) {
		return ""
	}
	ip := platformDindIP(h)
	ctr := h.Call("container.create", map[string]any{
		"name":  fmt.Sprintf("mcpe2e-environment-%s-mtls", runID),
		"image": repo + ":" + estate.ArcaneVersion,
		"env": []any{
			"ARCANE_ENCRYPTION_KEY=arcane-mcp-e2e-mtls-manager-key32",
			"ARCANE_DEFAULT_ADMIN_PASSWORD=" + ev3MTLSPassword,
			"ARCANE_APP_URL=http://localhost:3552",
			"ARCANE_AGENT_MTLS_MODE=optional",
			"ARCANE_LOCAL_DOCKER_ENABLED=false",
			"ARCANE_ANALYTICS_ENABLED=false", "ARCANE_UPDATE_CHECK_ENABLED=false",
		},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
		"ports":  map[string]any{"3552": ""},
		"hostConfig": map[string]any{
			"mounts": []any{map[string]any{"type": "tmpfs", "source": "", "target": "/app/data"}},
		},
	}, false)
	ctrID := Str(ctr.Data, "id")
	if ctr.IsError || ctrID == "" {
		t.Fatalf("container.create (mTLS manager): %s", ctr.Text)
	}
	h.Cleanup("container.delete", map[string]any{"containerId": ctrID, "force": true, "volumes": true})
	base := "http://" + net.JoinHostPort(ip, strconv.Itoa(platformPublicPort(h, ctrID, 3552)))
	platformAwaitHealth(h, base, 120*time.Second)
	return base
}

// ev3EachManagerSurface is EachSurface against the manager at base, logged
// in as its default administrator, through the selected transport.
func ev3EachManagerSurface(t *testing.T, base string, fn func(t *T)) {
	t.Helper()
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(tt *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			tt.Cleanup(cancel)
			var c *surfacecall.Caller
			var audit *harness.AuditLog
			if launcher != nil {
				rc := remoteCaller(ctx, tt, harness.ServerConfig{
					ArcaneURL: base, Username: platformPrivateUser, Password: ev3MTLSPassword,
					EnvironmentID: "0", Surface: surface, MaxDownloadBytes: 8 << 20, Timeout: 120 * time.Second,
				})
				c, audit = rc.Caller, rc.Audit()
			} else {
				client, err := arcane.New(arcane.Options{
					BaseURL: base, Username: platformPrivateUser, Password: ev3MTLSPassword,
					Timeout: 120 * time.Second, UserAgent: "arcane-mcp-e2e",
				})
				if err != nil {
					tt.Fatal(err)
				}
				var policy toolutil.Policy
				audit = inProcAudit(&policy)
				deps := &toolutil.Deps{Client: client, EnvironmentID: "0", MaxDownloadBytes: 8 << 20}
				if c, err = surfacecall.Connect(ctx, surface, catalog, deps, policy); err != nil {
					tt.Fatal(err)
				}
				tt.Cleanup(func() { _ = c.Close() })
			}
			fn(&T{T: tt, Surface: surface, caller: c, audit: audit, env: Env{"mtls", "local"}, envID: "0", ctx: ctx})
		})
	}
}

// TestEnvironmentV3_MTLS covers the agent mTLS downloads on a manager of
// its own with ARCANE_AGENT_MTLS_MODE=optional (the estate's managers run
// with agent mTLS disabled, where they answer 404, as
// TestEnvironmentV3_Lifecycle checks): the deployment snippets of a new
// environment list the generated ca.crt, and the CA, the environment's zip
// bundle and its ca.crt download as PEM and zip.
func TestEnvironmentV3_MTLS(t *testing.T) {
	base := ev3StartMTLSManager(t)
	if base == "" {
		return
	}
	ev3EachManagerSurface(t, base, platformPrivateEdgeMTLS)
}
