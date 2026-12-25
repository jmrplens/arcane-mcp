// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// Plugin scenarios (Arcane v3.5.0). The only plugin they install is this
// project's own, ../testdata/plugin, which writes each start, command and hook
// to a journal in its own directory. The journal is the evidence: a call
// that must not run anything is judged by it, not by what the call answered.
//
// A plugin with hooks affects a whole manager, so those scenarios run on a
// throwaway manager in the estate's daemon, whose data volume the estate's
// manager a reads. TestPluginV350_Agents installs on manager a, and its
// plugin has no hook, no permission and no background access.

// Commands of ../testdata/plugin: every one but journal and check echoes its
// parameters.
const (
	plugCheck  = "check"  // the command before list-roles, which always fails
	plugTick   = "tick"   // the command behind the schedule
	plugSlow   = "slow"   // declared as an activity
	plugEcho   = "echo"   // declared with a permission of the plugin's own
	plugSignIn = "signin" // the command behind auth.signIn
	plugRole   = "operator"
	plugPage   = "<!doctype html><title>mcpe2e plugin page</title><p>page of the test plugin</p>"
	// plugNever is a schedule that does not come due during a run.
	plugNever = "0 0 29 2 *"
)

// plugTarget is the platform of the estate's daemon, which runs on the test
// host.
var plugTarget = "linux-" + runtime.GOARCH

// plugBuild compiles a command of ../testdata for the estate's daemon.
func plugBuild(t *testing.T, name string) []byte {
	t.Helper()
	out := filepath.Join(t.TempDir(), name)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-ldflags=-s -w", "-o", out, "../testdata/"+name)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+runtime.GOARCH)
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build testdata/%s: %v\n%s", name, err, msg)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// plugManifest is the manifest of the test plugin under id, with the fields
// of more over the least it needs.
func plugManifest(id, version string, more map[string]any) map[string]any {
	m := map[string]any{
		"id": id, "name": "MCP e2e " + id, "version": version, "author": "arcane-mcp e2e",
		"description": "The test plugin of the arcane-mcp live suite",
		"apiVersion":  1, "backend": "native", "targets": []any{plugTarget},
	}
	maps.Copy(m, more)
	return m
}

// plugFull is what the lifecycle's plugin declares: permissions, a public
// route, a schedule, a sign-in hook, a check before role.list (which runs
// only once roles:list is a background permission, plugSettings), a command
// that runs as an activity, a command with a permission of its own, a role
// and a page.
func plugFull() map[string]any {
	return map[string]any{
		"permissions":  []any{"roles:list", "users:list"},
		"http":         true,
		"publicRoutes": []any{"/open"},
		"activities":   map[string]any{plugSlow: "Slow command"},
		"hooks":        map[string]any{"schedule." + plugTick: plugNever, "auth.signIn": plugSignIn, "action.before.list-roles": plugCheck},
		"rbac": map[string]any{
			"permissions": []any{plugEcho},
			"roles":       []any{map[string]any{"name": plugRole, "permissions": []any{plugEcho}}},
		},
		"frontend": map[string]any{"entry": "page.html"},
	}
}

// plugZIP packages the manifest (JSON is YAML too) with the executable.
func plugZIP(t *testing.T, manifest map[string]any, code []byte) []byte {
	t.Helper()
	head, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, f := range []struct {
		name string
		data []byte
	}{{"plugin.yaml", head}, {"page.html", []byte(plugPage)}, {"bin/" + plugTarget, code}} {
		part, createErr := w.Create(f.name)
		if createErr != nil {
			t.Fatal(createErr)
		}
		if _, writeErr := part.Write(f.data); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// plugManager is a throwaway manager of the plugin scenarios.
type plugManager struct {
	base   string
	volume string // its /app/data, on manager a's daemon
}

// plugStartManager starts a manager in the estate's daemon with its data on
// a volume of its own, with env and mounts besides, on network when one is
// named. It returns nil when pulling the image was excused (pv3Pull).
func plugStartManager(t *testing.T, h *T, label, network string, env []any, mounts ...any) *plugManager {
	t.Helper()
	const repo = "ghcr.io/getarcaneapp/manager"
	if !pv3Pull(t, h, "", repo, estate.ArcaneVersion, true) {
		return nil
	}
	volume := h.Name(label + "-data")
	h.Must("volume.create", map[string]any{"name": volume, "labels": map[string]any{"arcane-mcp-e2e": runID}})
	platformCleanup(h, "volume.delete", map[string]any{"volumeName": volume, "force": true})
	host := map[string]any{"mounts": append([]any{map[string]any{"type": "volume", "source": volume, "target": "/app/data"}}, mounts...)}
	if network != "" {
		host["networkMode"] = network
	}
	id := platformContainer(h, map[string]any{
		"name":  h.Name(label),
		"image": repo + ":" + estate.ArcaneVersion,
		"env": append([]any{
			"ARCANE_ENCRYPTION_KEY=arcane-mcp-e2e-plugin-managerkey",
			"ARCANE_DEFAULT_ADMIN_PASSWORD=" + ev3MTLSPassword,
			"ARCANE_APP_URL=http://localhost:3552",
			"ARCANE_LOCAL_DOCKER_ENABLED=false",
			"ARCANE_ANALYTICS_ENABLED=false", "ARCANE_UPDATE_CHECK_ENABLED=false",
		}, env...),
		"ports":      map[string]any{"3552": ""},
		"hostConfig": host,
	})
	base := "http://" + net.JoinHostPort(platformDindIP(h), strconv.Itoa(platformPublicPort(h, id, 3552)))
	platformAwaitHealth(h, base, 120*time.Second)
	return &plugManager{base: base, volume: volume}
}

// client is a direct client of the throwaway manager, for the controls the
// server under test refuses to run.
func (m *plugManager) client(t *T) *arcane.Client {
	t.Helper()
	c, err := arcane.New(arcane.Options{
		BaseURL: m.base, Username: platformPrivateUser, Password: ev3MTLSPassword,
		Timeout: 60 * time.Second, UserAgent: "arcane-mcp-e2e",
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// journal is what the plugin really ran on m, read from its directory
// through manager a (h). It is nil while the plugin never started, and any
// failure but a missing file fails the test: an unreadable journal must not
// pass for an empty one.
func (m *plugManager) journal(h *T, id string) []string {
	h.Helper()
	res := h.Call("volume.workspace_file_get", map[string]any{"volumeName": m.volume, "relativePath": "plugins/" + id + "/journal"}, false)
	if res.IsError {
		if !strings.Contains(res.Text, "404") && !strings.Contains(res.Text, "not found") && !strings.Contains(res.Text, "no such file") {
			h.Fatalf("read the journal of %s: %s", id, res.Text)
		}
		return nil
	}
	return strings.Split(strings.TrimSpace(Str(res.Data, "content")), "\n")
}

// wantJournal fails unless the journal of id is exactly want.
func (m *plugManager) wantJournal(h *T, when, id string, want ...string) {
	h.Helper()
	if got := m.journal(h, id); !slices.Equal(got, want) {
		h.Fatalf("%s: the plugin's journal is %q, want %q", when, got, want)
	}
}

// plugFind returns the entry of id in plugin.list, or nil.
func plugFind(t *T, envID, id string) map[string]any {
	t.Helper()
	args := map[string]any{}
	if envID != "" {
		args["environmentId"] = envID
	}
	return FindItem(Items(t.Must("plugin.list", args)), "id", id)
}

// plugHasRole reports whether the manager has the role plugin id declares,
// which Arcane names after both (syncRoles, internal/plugin/hooks.go:322).
func plugHasRole(t *T, id string) bool {
	t.Helper()
	return FindItem(Items(t.Must("role.list", map[string]any{"search": id, "limit": -1})), "name", id+" / "+plugRole) != nil
}

// plugRefused calls a destructive action without confirm and checks the
// refusal and that it says each of wants.
func plugRefused(t *T, id string, args map[string]any, wants ...string) {
	t.Helper()
	msg := t.MustFail(id, args, false)
	ev3Has(t, id+" without confirm", msg, append([]string{"Nothing was done. Repeat the call with confirm: true"}, wants...)...)
}

// plugSynced fails unless rows has the environments envIDs, each synced.
func plugSynced(t *T, what string, rows []map[string]any, envIDs ...string) {
	t.Helper()
	for _, envID := range envIDs {
		if row := FindItem(rows, "environmentId", envID); row == nil || Str(row, "status") != "synced" {
			t.Fatalf("%s: environment %s = %v in %s, want synced", what, envID, row, coreJSON(rows))
		}
	}
}

func plugImport(t *T, archive []byte) map[string]any {
	t.Helper()
	return t.Must("plugin.import", map[string]any{"contentBase64": base64.StdEncoding.EncodeToString(archive)})
}

// TestPluginV350_Lifecycle takes the test plugin through every plugin action
// but the registry's on a throwaway manager, and its schedule through
// job.run, on every surface: nothing of it runs before the call that says so
// is confirmed.
func TestPluginV350_Lifecycle(t *testing.T) {
	code := plugBuild(t, "plugin")
	m := plugStartManager(t, platformSetup(t, Local), "plugin", "", nil)
	if m == nil {
		return
	}
	ev3EachManagerSurface(t, m.base, func(t *T) {
		h := platformSetup(t.T, Local)
		id := "mcpe2e-life-" + t.Surface[:3]
		manifest := plugManifest(id, "1.0.0", plugFull())
		plugInstall(t, h, m, id, plugZIP(t.T, manifest, code))
		plugCalls(t, h, m, id)
		plugJob(t, h, m, id)
		plugProvider(t, h, m, id)
		manifest["version"] = "1.1.0"
		plugUpdate(t, h, m, id, plugZIP(t.T, manifest, code))
		plugSignInAlone(t, h, m, id)
		manifest["version"] = "1.2.0"
		plugSync(t, h, m, id, plugZIP(t.T, manifest, code))
		plugSettings(t, h, m, id)
		plugUninstall(t, h, m, id)
	})
}

// plugInstall imports the package and installs it. Neither the import nor
// the unconfirmed or declined install starts it.
func plugInstall(t, h *T, m *plugManager, id string, archive []byte) {
	t.Helper()
	plugImportOnly(t, h, m, id, archive)
	args := map[string]any{
		"pluginId": id, "version": "1.0.0", "permissions": []any{"roles:list", "users:list"}, "allowRoles": true,
		"backgroundPermissions": []any{}, "publicRoutes": []any{"/open"},
	}
	plugRefused(t, "plugin.install", args, "third-party native code", "inside the Arcane container",
		`permissions: "roles:list", "users:list". backgroundPermissions: (empty list). publicRoutes: "/open".`)
	plugDeclined(t, m, args)
	if item := plugFind(t, "", id); item == nil || item["enabled"] != false {
		t.Fatalf("plugin.list after the refused installs = %s, want it not enabled", coreJSON(item))
	}
	m.wantJournal(h, "after the refused installs", id)

	for name, value := range map[string]any{"version": "9.9.9", "permissions": []any{"roles:list"}} {
		wrong := maps.Clone(args)
		wrong[name] = value
		if msg := t.MustFail("plugin.install", wrong, true); !strings.Contains(msg, "409") {
			t.Fatalf("plugin.install with another %s: %q, want 409", name, msg)
		}
	}
	m.wantJournal(h, "after the installs Arcane refused", id)

	plugSynced(t, "plugin.install", Items(t.MustConfirm("plugin.install", args)), "0")
	m.wantJournal(h, "after the confirmed install", id, "start")
	item := plugFind(t, "", id)
	for _, field := range []string{"enabled", "available", "distributed", "frontend"} {
		if item[field] != true {
			t.Fatalf("plugin.list after the install = %s, want %s", coreJSON(item), field)
		}
	}
	if !strings.Contains(coreJSON(item["approvedRoutes"]), "/open") || item["backgroundPermissions"] == nil || Str(item, "activities."+plugSlow) == "" {
		t.Fatalf("plugin.list after the install = %s, want its route, background access and activity", coreJSON(item))
	}
	if !plugHasRole(t, id) {
		t.Fatalf("allowRoles did not create the role of %s", id)
	}
	if FindItem(platformList(t.Must("plugin.store_list", nil), "plugins"), "id", id) == nil {
		t.Fatalf("plugin.store_list lacks the installed plugin %s", id)
	}
}

// plugImportOnly imports the package, which stores it and starts nothing.
func plugImportOnly(t, h *T, m *plugManager, id string, archive []byte) {
	t.Helper()
	if msg := t.MustFail("plugin.import", map[string]any{"contentBase64": base64.StdEncoding.EncodeToString([]byte("not a ZIP"))}, false); !strings.Contains(msg, "400") {
		t.Fatalf("plugin.import of something else: %q", msg)
	}
	t.T.Cleanup(func() {
		// The next surface uses the same manager: a scenario that failed
		// midway must leave it neither a sign-in provider nor a plugin whose
		// check refuses role.list.
		if t.Failed() {
			t.Logf("journal of %s: %q", id, m.journal(h, id))
			plugClearProvider(t)
			plugSweep(t, id)
		}
	})
	got := plugImport(t, archive)
	if Str(got, "id") != id || got["enabled"] != false || Str(got, "sha256") != "" {
		t.Fatalf("plugin.import = %s", coreJSON(got))
	}
	// available is true although nothing runs, as the usage of plugin.list says.
	if item := plugFind(t, "", id); item == nil || item["enabled"] != false || item["available"] != true {
		t.Fatalf("plugin.list after the import = %s, want it listed, available and not enabled", coreJSON(item))
	}
	m.wantJournal(h, "after plugin.import", id)
}

// plugDeclined asks for the install through a client that shows the question
// and answers no: the user reads what is granted, and nothing is installed.
// With a registry too the call has more arguments than the question names,
// so the note must show the registry's real host, behind a login that looks
// like another one and before a path longer than the note shows, and the
// whole sha256. The refusal without a question says the same.
func plugDeclined(t *T, m *plugManager, args map[string]any) {
	t.Helper()
	const source = `registryUrl: "https://registry.example.com:8443/`
	args = maps.Clone(args)
	args["sha256"] = strings.Repeat("0123456789abcdef", 4)
	args["registryUrl"] = "https://github.com@registry.example.com:8443/" + strings.Repeat("x", 400)
	digest := `sha256: "` + Str(args, "sha256") + `"`
	plugRefused(t, "plugin.install", args, source, digest)
	if launcher == nil {
		return
	}
	var question string
	opts := &mcp.ClientOptions{ElicitationHandler: func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		question = req.Params.Message
		return &mcp.ElicitResult{Action: "decline"}, nil
	}}
	s, err := launcher.ConnectWith(t.ctx, harness.ServerConfig{
		ArcaneURL: m.base, Username: platformPrivateUser, Password: ev3MTLSPassword,
		EnvironmentID: "0", Surface: t.Surface, MaxDownloadBytes: 8 << 20, Timeout: 120 * time.Second,
	}, opts, &mcp.ClientSessionOptions{ProtocolVersion: harness.ProtocolServerRequest})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := s.Close(); closeErr != nil {
			t.Errorf("elicitation session: %v", closeErr)
		}
	}()
	res, err := s.Caller.Call(t.ctx, "plugin.install", args, false)
	if err != nil || !strings.Contains(res.Text, "The user declined to run plugin.install") {
		t.Fatalf("declined plugin.install: %v %+v", err, res)
	}
	ev3Has(t, "the question", question, "plugin.install", Str(args, "pluginId"), "third-party native code",
		"more?", source, digest, `backgroundPermissions: (empty list)`, `publicRoutes: "/open"`)
	if strings.Contains(question, "github.com") {
		t.Fatalf("the question names the login of the registry's address: %q", question)
	}
}

// plugCalls runs the plugin's commands: refused without confirm, echoed with
// it, as an activity, and the ones that are not commands to call.
func plugCalls(t, h *T, m *plugManager, id string) {
	t.Helper()
	page := t.MustResult("plugin.page_get", map[string]any{"pluginId": id}, false)
	if !strings.Contains(page.Text, "page of the test plugin") {
		t.Fatalf("plugin.page_get = %q", page.Text)
	}
	echo := map[string]any{"pluginId": id, "method": plugEcho, "body": map[string]any{"zone": "example.com"}}
	plugRefused(t, "plugin.call", echo, "Arcane does not say what the command does")
	m.wantJournal(h, "after plugin.call without confirm", id, "start")
	if got := t.MustConfirm("plugin.call", echo); Str(got, "method") != plugEcho || Str(got, "params.zone") != "example.com" {
		t.Fatalf("plugin.call = %s", coreJSON(got))
	}
	m.wantJournal(h, "after the confirmed plugin.call", id, "start", "command "+plugEcho)

	slow := t.MustConfirm("plugin.call", map[string]any{"pluginId": id, "method": plugSlow, "body": map[string]any{}})
	actID := Str(slow, "activityId")
	if actID == "" {
		t.Fatalf("plugin.call of an activity command = %s, want activityId", coreJSON(slow))
	}
	t.Eventually(60*time.Second, "the plugin's activity to succeed", func() bool {
		return Str(t.Must("activity.get", map[string]any{"activityId": actID}), "activity.status") == "success"
	})
	ran := []string{"start", "command " + plugEcho, "command " + plugSlow}
	m.wantJournal(h, "after the activity", id, ran...)

	// Commands that back a hook or a schedule, and a plugin nobody has.
	for _, method := range []string{plugTick, plugSignIn} {
		if msg := t.MustFail("plugin.call", map[string]any{"pluginId": id, "method": method, "body": map[string]any{}}, true); !strings.Contains(msg, "plugin is unavailable") {
			t.Fatalf("plugin.call %s: %q, want 404", method, msg)
		}
	}
	if msg := t.MustFail("plugin.call", map[string]any{"pluginId": id + "-no", "method": plugEcho, "body": map[string]any{}}, true); !strings.Contains(msg, "plugin is unavailable") {
		t.Fatalf("plugin.call of an absent plugin: %q", msg)
	}
	plugOperation(t, m, id)
	m.wantJournal(h, "after the refused calls", id, ran...)
}

// plugOperation checks that $api never leaves the server, in any spelling
// and even confirmed, and that Arcane would have run it: the direct call
// lists the roles, which is what the refusal prevents.
func plugOperation(t *T, m *plugManager, id string) {
	t.Helper()
	operation := map[string]any{"operation": "list-roles"}
	for _, method := range []string{"$api", " $api", "%24api", "$API", "%2524api"} {
		msg := t.MustFail("plugin.call", map[string]any{"pluginId": id, "method": method, "body": operation}, true)
		ev3Has(t, "plugin.call "+method, msg, "is not a command of the plugin", "Find the action for the operation")
	}
	body, err := json.Marshal(operation)
	if err != nil {
		t.Fatal(err)
	}
	var direct any
	if err = m.client(t).JSON(t.ctx, arcane.Request{
		Method: http.MethodPost, Path: "/agents/0/plugins/" + url.PathEscape(id) + "/api/$api", Body: body, ContentType: "application/json",
	}, &direct); err != nil {
		t.Fatalf("the direct $api call, the control of the refusal: %v", err)
	}
	if !strings.Contains(coreJSON(direct), "role_admin") {
		t.Fatalf("the direct $api call = %s, want the roles", coreJSON(direct))
	}
}

// plugJob runs the plugin's schedule as the job plugin-<id>.tick: job.list
// does not show it, and job.run asks before it runs.
func plugJob(t, h *T, m *plugManager, id string) {
	t.Helper()
	jobID := "plugin-" + id + "." + plugTick
	if strings.Contains(coreJSON(t.Must("job.list", nil)), jobID) {
		t.Fatalf("job.list shows %s, the usage says it does not", jobID)
	}
	before := m.journal(h, id)
	const note = "A plugin-<pluginId>.<command> job runs a scheduled command of an installed plugin"
	plugRefused(t, "job.run", map[string]any{"jobId": jobID, "action": "run"}, note)
	// Spellings the condition does not match must not reach the job either.
	for _, spelling := range []string{"%70lugin-" + id + "." + plugTick, "Plugin-" + id + "." + plugTick, " " + jobID} {
		t.MustFail("job.run", map[string]any{"jobId": spelling, "action": "run"}, false)
	}
	m.wantJournal(h, "after job.run without confirm", id, before...)

	acc := t.MustConfirm("job.run", map[string]any{"jobId": jobID, "action": "run"})
	run := platformRunTerminal(t, "0", jobID, Str(acc, "runId"))
	if Str(run, "status") != "succeeded" {
		t.Fatalf("the run of %s = %s", jobID, coreJSON(run))
	}
	m.wantJournal(h, "after the confirmed job.run", id, append(before, "hook schedule."+plugTick)...)
	plugRefused(t, "job.run_lifecycle", map[string]any{"jobId": jobID, "runId": Str(acc, "runId"), "action": "retry"}, note)
	if runs := t.Must("job.list_runs", map[string]any{"jobId": jobID}); len(platformList(runs, "runs")) != 1 {
		t.Fatalf("job.list_runs of %s = %s, want its one run", jobID, coreJSON(runs))
	}
}

// plugProvider chooses the plugin as sign-in provider and clears it.
func plugProvider(t, h *T, m *plugManager, id string) {
	t.Helper()
	provider := func() string { return Str(t.Must("server.app_version", nil), "signInProvider") }
	plugRefused(t, "plugin.sign_in_provider_set", map[string]any{"id": id}, "decides who enters Arcane without typing a password")
	if got := provider(); got != "" {
		t.Fatalf("signInProvider after the refusal = %q", got)
	}
	if msg := t.MustFail("plugin.sign_in_provider_set", map[string]any{"id": id + "-no"}, true); !strings.Contains(msg, "plugin is unavailable") {
		t.Fatalf("plugin.sign_in_provider_set of an absent plugin: %q", msg)
	}
	before := m.journal(h, id)
	t.MustConfirm("plugin.sign_in_provider_set", map[string]any{"id": id})
	if got := provider(); got != id {
		t.Fatalf("signInProvider = %q, want %q", got, id)
	}
	plugVisitor(t, m)
	m.wantJournal(h, "after a visitor", id, append(before, "hook auth.signIn")...)
	t.MustConfirm("plugin.sign_in_provider_set", map[string]any{"id": ""})
	if got := provider(); got != "" {
		t.Fatalf("signInProvider after clearing = %q", got)
	}
}

// plugVisitor is a visitor without a session: Arcane asks the sign-in
// provider, and the empty answer of the test plugin signs nobody in. Arcane
// takes five such requests a minute from one address, so a 429, which asks
// no plugin, is tried again.
func plugVisitor(t *T, m *plugManager) {
	t.Helper()
	status := http.StatusTooManyRequests
	t.Eventually(90*time.Second, "the sign-in rate limit to let a visitor in", func() bool {
		req, err := http.NewRequestWithContext(t.ctx, http.MethodPost, m.base+"/api/auth/plugins", http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		status = resp.StatusCode
		return status != http.StatusTooManyRequests
	})
	if status < 400 {
		t.Fatalf("a visitor the plugin gave no login for was answered %d", status)
	}
}

// plugSignInAlone checks that the sign-in hook of a plugin without
// background access stays off until the plugin is the provider, and then
// runs all the same.
func plugSignInAlone(t, h *T, m *plugManager, id string) {
	t.Helper()
	if item := plugFind(t, "", id); item == nil || item["backgroundPermissions"] != nil {
		t.Fatalf("plugin.list = %s, want no background access", coreJSON(item))
	}
	before := m.journal(h, id)
	plugVisitor(t, m)
	m.wantJournal(h, "after a visitor without a provider", id, before...)
	t.MustConfirm("plugin.sign_in_provider_set", map[string]any{"id": id})
	plugVisitor(t, m)
	m.wantJournal(h, "after a visitor, without background access", id, append(before, "hook auth.signIn")...)
	t.MustConfirm("plugin.sign_in_provider_set", map[string]any{"id": ""})
}

// plugSync checks that sync true does not hold an install back: with sha256
// it still needs confirm, and then installs that version with the call's
// grants.
func plugSync(t, h *T, m *plugManager, id string, archive []byte) {
	t.Helper()
	before := m.journal(h, id)
	args := map[string]any{
		"pluginId": id, "version": "1.2.0", "permissions": []any{"roles:list", "users:list"}, "allowRoles": false,
		"backgroundPermissions": []any{}, "sync": true, "sha256": Str(plugImport(t, archive), "sha256"),
	}
	plugRefused(t, "plugin.install", args, "third-party native code")
	m.wantJournal(h, "before the install with sync is confirmed", id, before...)
	plugSynced(t, "the install with sync", Items(t.MustConfirm("plugin.install", args)), "0")
	item := plugFind(t, "", id)
	if Str(item, "version") != "1.2.0" || item["backgroundPermissions"] == nil {
		t.Fatalf("plugin.list after the install with sync = %s, want 1.2.0 with background access", coreJSON(item))
	}
}

// plugSettings edits the plugin's grants in Arcane's settings file and calls
// plugin.install without sha256: the file's grants apply, not the call's.
// Arcane also reads the file every minute, which ends in the same state.
func plugSettings(t, h *T, m *plugManager, id string) {
	t.Helper()
	const file, was, now = "plugins.yaml", "backgroundPermissions: []", `backgroundPermissions: ["roles:list"]`
	text := volFileContent(h, m.volume, file)
	if strings.Count(text, was) != 1 {
		t.Fatalf("%s = %q, want one %q", file, text, was)
	}
	volUpdate(h, m.volume, volManifest(h, map[string]any{"operation": "update_file", "relativePath": file, "uploadIndex": 0}),
		[]any{map[string]any{"filename": file, "contentBase64": base64.StdEncoding.EncodeToString([]byte(strings.Replace(text, was, now, 1)))}})
	plugSynced(t, "the install without sha256", Items(t.MustConfirm("plugin.install", map[string]any{
		"pluginId": id, "version": "1.2.0", "permissions": []any{"roles:list", "users:list"}, "allowRoles": false,
		"backgroundPermissions": []any{"users:list"}, "publicRoutes": []any{"/open"},
	})), "0")
	item := plugFind(t, "", id)
	if got := coreJSON(item["backgroundPermissions"]); got != `["roles:list"]` || strings.Contains(coreJSON(item["approvedRoutes"]), "/open") {
		t.Fatalf("plugin.list after the edit = %s, want the grants of %s", coreJSON(item), file)
	}
	// roles:list in the background turns the plugin's check before role.list
	// on, and that check fails.
	ev3Has(t, "role.list behind a failing check", t.MustFail("role.list", nil, false),
		"503", "plugin check failed: "+id, "the Arcane plugin "+id+" checks this action before it runs", "Arcane ran nothing")
	if ran := m.journal(h, id); !slices.Contains(ran, "hook action.before.list-roles") {
		t.Fatalf("the journal after role.list = %q, want the check", ran)
	}
}

// plugUpdate imports another version, which keeps the installed one running
// until a confirmed install with the answer's sha256, and checks that an
// install that leaves the grants out turns them off.
func plugUpdate(t, h *T, m *plugManager, id string, archive []byte) {
	t.Helper()
	before := m.journal(h, id)
	got := plugImport(t, archive)
	digest := Str(got, "sha256")
	if Str(got, "version") != "1.1.0" || len(digest) != 64 {
		t.Fatalf("plugin.import of an update = %s", coreJSON(got))
	}
	args := map[string]any{"pluginId": id, "version": "1.1.0", "permissions": []any{"roles:list", "users:list"}, "allowRoles": false, "sha256": digest}
	plugRefused(t, "plugin.install", args)
	if item := plugFind(t, "", id); Str(item, "version") != "1.0.0" {
		t.Fatalf("plugin.list before the update = %s", coreJSON(item))
	}
	m.wantJournal(h, "before the update is confirmed", id, before...)

	plugSynced(t, "the update", Items(t.MustConfirm("plugin.install", args)), "0")
	item := plugFind(t, "", id)
	if Str(item, "version") != "1.1.0" || item["available"] != true || item["backgroundPermissions"] != nil || strings.Contains(coreJSON(item["approvedRoutes"]), "/open") {
		t.Fatalf("plugin.list after the update = %s, want 1.1.0 without background access or public routes", coreJSON(item))
	}
	m.wantJournal(h, "after the update", id, "start")
	if msg := t.MustFail("job.run", map[string]any{"jobId": "plugin-" + id + "." + plugTick, "action": "run"}, true); !strings.Contains(msg, "job is not registered") {
		t.Fatalf("job.run of the schedule that was turned off: %q", msg)
	}
}

// plugUninstall removes the plugin with everything it left.
func plugUninstall(t, h *T, m *plugManager, id string) {
	t.Helper()
	args := map[string]any{"pluginId": id, "environmentId": "0", "distributed": true}
	plugRefused(t, "plugin.uninstall", args, "are deleted and cannot be restored")
	if msg := t.MustFail("plugin.uninstall", map[string]any{"pluginId": id, "environmentId": "0"}, true); !strings.Contains(msg, "distribution changed") {
		t.Fatalf("plugin.uninstall without distributed: %q", msg)
	}
	if item := plugFind(t, "", id); item == nil || item["available"] != true {
		t.Fatalf("plugin.list after the refused uninstalls = %s", coreJSON(item))
	}
	plugSynced(t, "plugin.uninstall", Items(t.MustConfirm("plugin.uninstall", args)), "0")
	if item := plugFind(t, "", id); item != nil {
		t.Fatalf("plugin.list after the uninstall = %s", coreJSON(item))
	}
	m.wantJournal(h, "after the uninstall", id)
	if plugHasRole(t, id) {
		t.Fatalf("the role of %s outlived it", id)
	}
}

// TestPluginV350_Agents installs a plugin with no hook and no permission on
// manager a, checks that it reached the agents of the estate, runs its
// command on one of them, and removes it from all.
func TestPluginV350_Agents(t *testing.T) {
	code := plugBuild(t, "plugin")
	EachSurface(t, func(t *T) {
		mgr, err := estate.Manager(harness.ManagerA)
		if err != nil {
			t.Fatal(err)
		}
		envIDs := []string{"0"}
		for _, role := range []string{harness.RoleAgent, harness.RoleEdge} {
			envID, idErr := mgr.EnvironmentID(role)
			if idErr != nil {
				t.Fatal(idErr)
			}
			envIDs = append(envIDs, envID)
		}
		id := t.Name("plugin")
		plugImport(t, plugZIP(t.T, plugManifest(id, "1.0.0", nil), code))
		t.T.Cleanup(func() { plugSweep(t, id) })
		args := map[string]any{"pluginId": id, "version": "1.0.0", "permissions": []any{}, "allowRoles": false}
		plugRefused(t, "plugin.install", args, "of every enabled agent")
		plugAbsent(t, "before the install is confirmed", id, envIDs[1:])
		plugSynced(t, "plugin.install", Items(t.MustConfirm("plugin.install", args)), envIDs...)
		plugOnAgent(t, envIDs[1], id)
		gone := map[string]any{"pluginId": id, "environmentId": "0", "distributed": true}
		plugRefused(t, "plugin.uninstall", gone, "on the manager and on every agent")
		plugSynced(t, "plugin.uninstall", Items(t.MustConfirm("plugin.uninstall", gone)), envIDs...)
		plugAbsent(t, "after the uninstall", id, envIDs)
	})
}

// plugClearProvider leaves the manager without a sign-in provider.
func plugClearProvider(t *T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	res, err := t.caller.Call(ctx, "plugin.sign_in_provider_set", map[string]any{"id": ""}, true)
	if err != nil {
		t.Errorf("cleanup plugin.sign_in_provider_set: %v", err)
	} else if res.IsError {
		t.Errorf("cleanup plugin.sign_in_provider_set: %s", res.Text)
	}
}

// plugSweep removes what a scenario that stopped midway left on its manager:
// a distributed plugin when it was installed, a local one when it was only
// imported. At least one of the two calls finds nothing to do, which Arcane
// says in two ways. Any other refusal, or an environment that kept its copy,
// fails the scenario: the plugin is still there.
func plugSweep(t *T, id string) {
	t.Helper()
	for _, distributed := range []bool{true, false} {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		res, err := t.caller.Call(ctx, "plugin.uninstall", map[string]any{"pluginId": id, "environmentId": "0", "distributed": distributed}, true)
		cancel()
		switch {
		case err != nil:
			t.Errorf("cleanup plugin.uninstall %s: %v", id, err)
		case !res.IsError:
			rows := Items(res.Data)
			kept := slices.ContainsFunc(rows, func(row map[string]any) bool { return Str(row, "status") != "synced" })
			if kept || len(rows) == 0 {
				t.Errorf("cleanup plugin.uninstall %s left it on an environment: %s", id, coreJSON(res.Data))
				continue
			}
			t.Logf("cleanup plugin.uninstall %s: removed", id)
		case !strings.Contains(res.Text, "distribution changed") && !strings.Contains(res.Text, "plugin is unavailable"):
			t.Errorf("cleanup plugin.uninstall %s: %s", id, res.Text)
		}
	}
}

// plugAbsent fails if one of the environments lists the plugin.
func plugAbsent(t *T, when, id string, envIDs []string) {
	t.Helper()
	for _, envID := range envIDs {
		if item := plugFind(t, envID, id); item != nil {
			t.Fatalf("%s: plugin.list on %s = %s, want no such plugin", when, envID, coreJSON(item))
		}
	}
}

// plugOnAgent runs the plugin's commands on an agent, where $api would cross
// the manager's proxy, and reads its journal through its own command.
func plugOnAgent(t *T, agent, id string) {
	t.Helper()
	if item := plugFind(t, agent, id); item == nil || item["available"] != true || item["enabled"] != true {
		t.Fatalf("plugin.list on the agent = %s", coreJSON(item))
	}
	call := func(method string, body map[string]any) map[string]any {
		return map[string]any{"environmentId": agent, "pluginId": id, "method": method, "body": body}
	}
	wantLines := func(when, want string) {
		t.Helper()
		if got := coreJSON(t.MustConfirm("plugin.call", call("journal", map[string]any{}))["lines"]); got != want {
			t.Fatalf("%s: the agent's journal is %s, want %s", when, got, want)
		}
	}
	wantLines("after the install", `["start"]`)
	echo := call(plugEcho, map[string]any{"n": "1"})
	plugRefused(t, "plugin.call", echo)
	for _, method := range []string{"$api", "%24api"} {
		msg := t.MustFail("plugin.call", call(method, map[string]any{"operation": "list-roles"}), true)
		ev3Has(t, "plugin.call "+method+" on the agent", msg, "is not a command of the plugin")
	}
	wantLines("after the refused calls", `["start"]`)
	if got := t.MustConfirm("plugin.call", echo); Str(got, "params.n") != "1" {
		t.Fatalf("plugin.call on the agent = %s", coreJSON(got))
	}
	wantLines("after the confirmed call", `["start","command:echo"]`)
	if msg := t.MustFail("plugin.page_get", map[string]any{"environmentId": agent, "pluginId": id}, false); !strings.Contains(msg, "plugin is unavailable") {
		t.Fatalf("plugin.page_get of a plugin without a page: %q", msg)
	}
}

// plugRegistry is the HTTPS registry of the scenario: a server of our own on
// a network of the estate's daemon with public addresses, as a plugin
// registry needs.
type plugRegistry struct {
	network, ip string
	ca          string
}

// plugStartRegistry serves index.json and the packages at files (path to
// content) at https://<ip>/.
func plugStartRegistry(t *testing.T, h *T, files map[string][]byte) plugRegistry {
	t.Helper()
	// A registry needs a public address, so the network uses part of
	// 11.0.0.0/8. It exists only inside the estate's daemon, and nothing here
	// goes out.
	n, err := strconv.ParseUint(runID[:4], 16, 16)
	if err != nil {
		t.Fatalf("run ID %q: %v", runID, err)
	}
	prefix := fmt.Sprintf("11.%d.%d.", n>>8, n&0xff)
	r := plugRegistry{network: h.Name("plugin-net"), ip: prefix + "10"}
	created := h.Must("network.create", map[string]any{"name": r.network, "options": map[string]any{
		"driver": "bridge", "labels": map[string]any{"arcane-mcp-e2e": runID},
		"ipam": map[string]any{"config": []any{map[string]any{"subnet": prefix + "0/24", "gateway": prefix + "1"}}},
	}})
	platformCleanup(h, "network.delete", map[string]any{"networkId": Str(created, "id")})

	tls := platformNewTLS(h, r.ip)
	r.ca = tls.CAPEM
	all := map[string][]byte{
		"pluginregistry": plugBuild(t, "pluginregistry"),
		"cert.pem":       []byte(tls.CertPEM), "key.pem": []byte(tls.KeyPEM),
	}
	maps.Copy(all, files)
	volume := h.Name("plugin-registry")
	h.Must("volume.create", map[string]any{"name": volume, "labels": map[string]any{"arcane-mcp-e2e": runID}})
	platformCleanup(h, "volume.delete", map[string]any{"volumeName": volume, "force": true})
	plugWriteVolume(h, volume, all)
	platformPull(h, "busybox", "1.37")
	platformContainer(h, map[string]any{
		"name": h.Name("plugin-registry"), "image": platformBusybox,
		"cmd":              []any{"sh", "-c", "cp /srv/pluginregistry /bin/pluginregistry && chmod +x /bin/pluginregistry && exec pluginregistry /srv /srv/cert.pem /srv/key.pem"},
		"hostConfig":       map[string]any{"networkMode": r.network, "mounts": []any{map[string]any{"type": "volume", "source": volume, "target": "/srv", "readOnly": true}}},
		"networkingConfig": map[string]any{"endpointsConfig": map[string]any{r.network: map[string]any{"ipv4Address": r.ip}}},
	})
	return r
}

// plugWriteVolume creates files at the root of a volume.
func plugWriteVolume(h *T, volume string, files map[string][]byte) {
	h.Helper()
	changes := make([]map[string]any, 0, len(files))
	parts := make([]any, 0, len(files))
	for _, name := range slices.Sorted(maps.Keys(files)) {
		changes = append(changes, map[string]any{"operation": "create_file", "relativePath": name, "uploadIndex": len(parts)})
		parts = append(parts, map[string]any{"filename": name, "contentBase64": base64.StdEncoding.EncodeToString(files[name])})
	}
	volUpdate(h, volume, volManifest(h, changes...), parts)
}

// TestPluginV350_Registry takes a registry of our own through every
// plugin.registry_change on every surface, and installs the test plugin from
// it: the store alone downloads nothing that runs, and a registry on a
// private address or over plain HTTP is refused.
func TestPluginV350_Registry(t *testing.T) {
	code := plugBuild(t, "plugin")
	h := platformSetup(t, Local)
	// One plugin per surface: the manager keeps what an earlier one did.
	files := map[string][]byte{}
	entries := make([]any, 0, 3)
	sums := map[string]string{}
	for _, surface := range []string{"dyn", "met", "ind"} {
		id := "mcpe2e-reg-" + surface
		manifest := plugManifest(id, "1.0.0", map[string]any{"permissions": []any{"roles:list"}})
		archive := plugZIP(t, manifest, code)
		sum := sha256.Sum256(archive)
		sums[id] = hex.EncodeToString(sum[:])
		files[id+".zip"] = archive
		entry := maps.Clone(manifest)
		entry["packageUrl"], entry["sha256"] = id+".zip", sums[id]
		entries = append(entries, entry)
	}
	index, err := json.Marshal(map[string]any{"name": "MCP e2e registry", "description": "Our own", "version": "1", "plugins": entries})
	if err != nil {
		t.Fatal(err)
	}
	files["index.json"] = index
	registry := plugStartRegistry(t, h, files)
	certs := h.Name("plugin-ca")
	h.Must("volume.create", map[string]any{"name": certs, "labels": map[string]any{"arcane-mcp-e2e": runID}})
	platformCleanup(h, "volume.delete", map[string]any{"volumeName": certs, "force": true})
	plugWriteVolume(h, certs, map[string][]byte{"ca.pem": []byte(registry.ca)})
	m := plugStartManager(t, h, "plugin-reg", registry.network, []any{"SSL_CERT_FILE=/certs/ca.pem"},
		map[string]any{"type": "volume", "source": certs, "target": "/certs", "readOnly": true})
	if m == nil {
		return
	}
	ev3EachManagerSurface(t, m.base, func(t *T) {
		id := "mcpe2e-reg-" + t.Surface[:3]
		plugRegistryFlow(t, platformSetup(t.T, Local), m, "https://"+registry.ip+"/index.json", id, sums[id])
	})
}

// plugRegistryFlow is one surface of TestPluginV350_Registry.
func plugRegistryFlow(t, h *T, m *plugManager, address, id, sum string) {
	t.Helper()
	change := func(action string) map[string]any { return map[string]any{"action": action, "url": address} }
	store := func() (registry, plugin map[string]any) {
		got := t.Must("plugin.store_list", nil)
		return FindItem(platformList(got, "registries"), "url", address), FindItem(platformList(got, "plugins"), "id", id)
	}
	for bad, want := range map[string]string{
		"https://10.255.255.1/index.json":                   "Remote URL is not allowed",
		strings.Replace(address, "https://", "http://", 1):  "require HTTPS",
		strings.Replace(address, "index.json", "nope", 1):   "404",
		"https://127.0.0.1:3552/api/agents/0/plugins?raw=1": "Remote URL is not allowed",
	} {
		msg := t.MustFail("plugin.registry_change", map[string]any{"action": "add", "url": bad}, false)
		ev3Has(t, "plugin.registry_change add "+bad, msg, "400", want)
	}
	if msg := t.MustFail("plugin.registry_change", change("enable"), false); !strings.Contains(msg, "registry not found") {
		t.Fatalf("plugin.registry_change enable of an unknown registry: %q", msg)
	}

	t.Must("plugin.registry_change", change("add"))
	if registry, plugin := store(); registry == nil || registry["enabled"] != false || Str(registry, "name") != "MCP e2e registry" || plugin != nil {
		t.Fatalf("after add: registry %s, plugin %s, want it saved disabled and offering nothing", coreJSON(registry), coreJSON(plugin))
	}
	if msg := t.MustFail("plugin.registry_change", change("add"), false); !strings.Contains(msg, "registry already exists") {
		t.Fatalf("plugin.registry_change add twice: %q", msg)
	}
	t.Must("plugin.registry_change", change("enable"))
	registry, plugin := store()
	if registry["enabled"] != true || Str(registry, "lastFetchError") != "" || Str(plugin, "sha256") != sum || Str(plugin, "registryUrl") != address || Str(plugin, "version") != "1.0.0" {
		t.Fatalf("after enable: registry %s, plugin %s", coreJSON(registry), coreJSON(plugin))
	}

	args := map[string]any{
		"pluginId": id, "version": "1.0.0", "permissions": []any{"roles:list"}, "allowRoles": false,
		"sha256": strings.Repeat("0", 64), "registryUrl": address,
	}
	if msg := t.MustFail("plugin.install", args, true); !strings.Contains(msg, "registry release changed") {
		t.Fatalf("plugin.install with another sha256: %q", msg)
	}
	args["sha256"] = sum
	plugRefused(t, "plugin.install", args, `permissions: "roles:list".`)
	m.wantJournal(h, "before the install is confirmed", id)
	if item := plugFind(t, "", id); item != nil {
		t.Fatalf("plugin.list before the install = %s, want nothing on the manager", coreJSON(item))
	}
	plugSynced(t, "plugin.install", Items(t.MustConfirm("plugin.install", args)), "0")
	m.wantJournal(h, "after the install", id, "start")

	t.Must("plugin.registry_change", change("disable"))
	if registry, _ = store(); registry["enabled"] != false {
		t.Fatalf("after disable: registry %s", coreJSON(registry))
	}
	plugRefused(t, "plugin.registry_change", change("remove"), "stay installed and keep running")
	if registry, _ = store(); registry == nil {
		t.Fatal("the refused remove took the registry")
	}
	t.MustConfirm("plugin.registry_change", change("remove"))
	if registry, _ = store(); registry != nil {
		t.Fatalf("after remove: registry %s", coreJSON(registry))
	}
	if item := plugFind(t, "", id); item == nil || item["available"] != true {
		t.Fatalf("plugin.list after the registry was removed = %s, want the plugin running", coreJSON(item))
	}
	t.MustConfirm("plugin.uninstall", map[string]any{"pluginId": id, "environmentId": "0", "distributed": true})
}
