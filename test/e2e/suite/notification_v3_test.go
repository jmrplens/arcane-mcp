// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"fmt"
	"maps"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Scenarios of the notification domain on Arcane v3.5.0. Providers are
// manager wide (one record per provider name, no environment) and send to
// the outside world, so the scenarios use only manager a's generic webhook
// provider (and, when nobody saved them, googlechat, email and ntfy with
// enabled false, the email one with an SMTP host that does not exist and
// the ntfy one never tested),
// pointed at a receiver of their own in the estate's daemon: a busybox
// httpd whose CGI scripts log every request. They read the providers first
// and refuse to run over a generic provider that is not theirs, and delete
// what they saved. notification.dispatch takes an environment's agent
// token: the scenario enrolls a pending environment of its own through its
// bound token and deletes it at the end. Nothing runs on manager b, whose
// push relay is the real one.

// ntName is a name of this domain's scenarios, unique to the run and
// surface: mcpe2e-notification-<run>-<surface>-<label>.
func ntName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-notification-%s-%s-%s", runID, t.Surface[:3], label)
}

// ntConfirmUpsert and ntConfirmDelete are the confirmation notes of the
// two destructive actions, as the refusals without confirm carry them.
const (
	ntConfirmUpsert = "Saving over a provider replaces its stored settings"
	ntConfirmDelete = "The provider's settings and its stored credentials are deleted"
)

// ntContainerID is the container ID the auto_heal dispatches report.
const ntContainerID = "0123456789ab"

// ntRun is what the surfaces share: the receiver, the environment whose
// agent token dispatches, and what the setup read of the manager.
type ntRun struct {
	web            *identityWeb
	envID, envName string
	token          string
	pushOff        bool   // mobile push is off on manager a: no dispatch queues a push
	emailFree      bool   // no email provider is saved: the email refusal may run
	chatFree       bool   // no googlechat provider is saved: the credential round trip may run
	ntfyFree       bool   // no ntfy provider is saved: its password and host rules may run
	repoID         string // the Git repository gitStack deploys from
	swarmEnv       string // the estate's swarm environment, where gitStack deploys
}

// ntEventKeys are the events a provider subscribes to
// (AllNotificationEventTypes), the two deployment ones off by default.
var ntEventKeys = []string{
	"image_update", "container_update", "vulnerability_found", "prune_report", "auto_heal", "metrics_alert",
	"container_oom", "container_died", "container_unhealthy", "deployment_successful", "deployment_failed",
}

// ntEvents subscribes a provider to every event, or to none.
func ntEvents(on bool) map[string]any {
	events := make(map[string]any, len(ntEventKeys))
	for _, key := range ntEventKeys {
		events[key] = on
	}
	return events
}

// ntAllEvents subscribes a provider to every event.
func ntAllEvents() map[string]any { return ntEvents(true) }

// ntStartReceiver starts the receiver: busybox httpd on a published port
// of the estate's daemon, which Arcane reaches as docker:<port>.
func ntStartReceiver(h *T) *identityWeb {
	h.Helper()
	pullTestImage(h)
	name := ntName(h, "hook")
	id := Str(h.Must("container.create", map[string]any{
		"name": name, "image": testImage,
		"cmd":    []any{"sh", "-c", "mkdir -p /www/cgi-bin && exec httpd -f -p 8080 -h /www"},
		"ports":  map[string]any{"8080": ""},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
	}), "id")
	if id == "" {
		h.Fatal("container.create returned no id")
	}
	platformCleanup(h, "container.delete", map[string]any{"containerId": id, "force": true})
	h.Must("container.lifecycle", map[string]any{"action": "start", "containerId": id})
	w := &identityWeb{t: h, ID: id}
	h.Eventually(30*time.Second, "the receiver's published port", func() bool {
		it := FindItem(Items(h.Must("container.list", map[string]any{"search": name})), "names", name)
		ports, _ := it["ports"].([]any)
		for _, p := range ports {
			pm, _ := p.(map[string]any)
			if Str(pm, "privatePort") == "8080" && Str(pm, "publicPort") != "" && Str(pm, "publicPort") != "0" {
				w.Port = Str(pm, "publicPort")
				return true
			}
		}
		return false
	})
	w.Base = "http://docker:" + w.Port
	return w
}

// ntSetup reads the providers and the push status of manager a, refusing
// to go on over a provider that is not the scenario's or over any enabled
// provider (it would get the scenario's dispatches), then starts the
// receiver and enrolls the environment whose agent token dispatches.
func ntSetup(t *testing.T) *ntRun {
	t.Helper()
	h := newT(t, "dynamic", Options{Env: Local})
	saved := Items(h.Must("notification.settings_list", nil))
	if g := FindItem(saved, "provider", "generic"); g != nil {
		t.Fatalf("manager a already has a generic notification provider (webhook %q): refusing to change a provider this scenario did not save", Str(g, "config.webhookUrl"))
	}
	// Every dispatch goes to every enabled provider subscribed to the event
	// (service.go notifyEnabledProviders): another enabled provider would get
	// the scenario's sends.
	for _, p := range saved {
		if Str(p, "enabled") == "true" {
			t.Fatalf("manager a has the %s notification provider enabled: refusing to dispatch the scenario's events to a provider it did not save", Str(p, "provider"))
		}
	}
	run := &ntRun{
		emailFree: FindItem(saved, "provider", "email") == nil,
		chatFree:  FindItem(saved, "provider", "googlechat") == nil,
		ntfyFree:  FindItem(saved, "provider", "ntfy") == nil,
	}
	// Registered first, so they run last: nothing the scenario saved stays.
	platformCleanup(h, "notification.settings_delete", map[string]any{"provider": "generic"})
	if run.chatFree {
		platformCleanup(h, "notification.settings_delete", map[string]any{"provider": "googlechat"})
	}
	if run.emailFree {
		platformCleanup(h, "notification.settings_delete", map[string]any{"provider": "email"})
	}
	if run.ntfyFree {
		platformCleanup(h, "notification.settings_delete", map[string]any{"provider": "ntfy"})
	}
	st := h.Must("mobile_push.status", nil)
	if !strings.HasSuffix(Str(st, "relayUrl"), ":"+identityRelayPort) {
		t.Fatalf("manager a's push relay is %q, not the estate's fake relay: a dispatch could reach a real one", Str(st, "relayUrl"))
	}
	run.pushOff = Str(st, "enabled") != "true"
	run.web = ntStartReceiver(h)
	for _, s := range []string{"dyn", "met", "ind"} {
		run.web.Put("cgi-bin/"+s, identityCGI(s+".log", "200 OK", "none"), true)
	}
	run.web.Put("cgi-bin/fail", identityCGI("fail.log", "500 Internal Server Error", "none"), true)

	run.ntGitRepo(t, h)
	run.envName = ntName(h, "env")
	run.envID = Str(h.Must("environment.create", map[string]any{"name": run.envName}), "id")
	if run.envID == "" {
		t.Fatal("environment.create returned no id")
	}
	platformCleanup(h, "environment.delete", map[string]any{"environmentId": run.envID})
	enroll := Str(h.Must("environment.deployment_snippets", map[string]any{"environmentId": run.envID}), "enrollmentToken")
	var gotEnv string
	gotEnv, run.token = ev3MustEnroll(h, map[string]any{"arcaneEnrollmentToken": enroll, "hostname": run.envName + "-host"})
	if gotEnv != run.envID {
		t.Fatalf("enrolling with the bound token of %s gave environment %s", run.envID, gotEnv)
	}
	return run
}

// ntGitRepo saves the Git repository gitStack deploys from and hands the
// estate's swarm agent its copy. It comes before the pending environment
// and so goes after it: Arcane refuses to delete a repository (409) while
// it cannot ask every environment whether it uses it.
func (run *ntRun) ntGitRepo(t *testing.T, h *T) {
	t.Helper()
	sw := newT(t, "dynamic", Options{Env: Swarm})
	swarmPull(sw, "busybox", "1.37")
	run.swarmEnv = sw.EnvID()
	platformCleanup(sw, "environment.sync", nil)
	run.repoID = Str(projRepoCreate(h, projGitServer(t), "ntf-repo"), "id")
	sw.Must("environment.sync", nil)
}

// ntSurface is one surface's view of the run: the receiver read through
// the surface's own T, its webhook and its log.
type ntSurface struct {
	*ntRun
	web  *identityWeb
	hook string // the surface's webhook URL
	log  string // the file the surface's webhook logs to
	fail string // a webhook that answers 500
}

func ntOn(t *T, run *ntRun) *ntSurface {
	s := t.Surface[:3]
	return &ntSurface{
		ntRun: run,
		web:   &identityWeb{t: t, ID: run.web.ID, Port: run.web.Port, Base: run.web.Base},
		hook:  run.web.Base + "/cgi-bin/" + s,
		log:   s + ".log",
		fail:  run.web.Base + "/cgi-bin/fail",
	}
}

// ntHas fails unless msg contains every one of want.
func ntHas(t *T, what, msg string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(msg, w) {
			t.Fatalf("%s = %q, want it to contain %q", what, msg, w)
		}
	}
}

// ntFail runs a call that must fail and checks the error names every one
// of want.
func ntFail(t *T, id string, params map[string]any, confirm bool, want ...string) string {
	t.Helper()
	msg := t.MustFail(id, params, confirm)
	ntHas(t, fmt.Sprintf("%s(%v)", id, params), msg, want...)
	return msg
}

// clear empties the surface's receiver log.
func (s *ntSurface) clear() { s.web.Exec("rm -f /www/" + s.log + " /www/fail.log") }

// line waits for a request in log whose line holds every one of want.
func (s *ntSurface) line(t *T, log string, want ...string) {
	t.Helper()
	var content string
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(time.Second) {
		content = s.web.Read(log)
		for l := range strings.SplitSeq(content, "\n") {
			ok := true
			for _, w := range want {
				ok = ok && strings.Contains(l, w)
			}
			if ok {
				return
			}
		}
	}
	t.Fatalf("no request at the receiver holds %q after 15s, %s has:\n%s", want, log, content)
}

// none fails if log holds a request with marker.
func (s *ntSurface) none(t *T, log, marker string) {
	t.Helper()
	if l := s.web.Read(log); strings.Contains(l, marker) {
		t.Fatalf("the receiver got a request holding %q: %s", marker, l)
	}
}

// upsert saves generic with confirm and checks the answer.
func (s *ntSurface) upsert(t *T, enabled bool, config map[string]any) {
	t.Helper()
	got := t.MustConfirm("notification.settings_upsert", map[string]any{"provider": "generic", "enabled": enabled, "config": config})
	if Str(got, "provider") != "generic" || Str(got, "enabled") != strconv.FormatBool(enabled) || Str(got, "config.webhookUrl") != Str(config, "webhookUrl") || Str(got, "id") == "" {
		t.Fatalf("notification.settings_upsert = %v, want generic, enabled %v, webhook %v", got, enabled, config["webhookUrl"])
	}
}

// ntConfig is a generic config pointing at url with events.
func ntConfig(url string, events map[string]any) map[string]any {
	c := map[string]any{"webhookUrl": url, "method": "POST", "contentType": "application/json", "titleKey": "title", "messageKey": "message"}
	if events != nil {
		c["events"] = events
	}
	return c
}

// dispatch dispatches kind with payload under its key, with the
// environment's token.
func (s *ntSurface) dispatch(t *T, kind, key string, payload any) map[string]any {
	t.Helper()
	return t.Must("notification.dispatch", map[string]any{"apiKey": s.token, "kind": kind, key: payload})
}

// ntHeal is an auto_heal payload for container.
func ntHeal(container string) map[string]any {
	return map[string]any{"containerName": container, "containerId": ntContainerID}
}

// ntDelivered is a dispatch answer's delivered count.
func ntDelivered(t *T, d map[string]any) int {
	t.Helper()
	n, err := strconv.Atoi(Str(d, "delivered"))
	if err != nil {
		t.Fatalf("notification.dispatch answer has no delivered count: %v", d)
	}
	return n
}

// event returns the notification event of the scenario's environment
// whose description starts with marker, waiting for it.
func (s *ntSurface) event(t *T, marker string) map[string]any {
	t.Helper()
	var ev map[string]any
	t.Eventually(15*time.Second, "the notification event of "+marker, func() bool {
		for _, it := range Items(t.Must("event.list_by_environment", map[string]any{"environmentId": s.envID, "search": marker, "limit": 20})) {
			if Str(it, "type") == "notification.send" && strings.HasPrefix(Str(it, "description"), marker) {
				ev = it
				return true
			}
		}
		return false
	})
	return ev
}

// absent checks a surface starts with no generic provider: listed,
// read and tested as never saved.
func (s *ntSurface) absent(t *T) {
	t.Helper()
	res := t.MustResult("notification.settings_list", nil, false)
	items := Items(res.Data)
	if g := FindItem(items, "provider", "generic"); g != nil {
		t.Fatalf("a generic provider this scenario did not save is listed: %v", g)
	}
	if len(items) == 0 {
		ntHas(t, "notification.settings_list with nothing saved", res.Text, "No notification provider is saved")
	}
	ntFail(t, "notification.settings_get", map[string]any{"provider": "generic"}, false, "404", "Settings not found")
	ntFail(t, "notification.test", map[string]any{"provider": "generic"}, false, "400", "please save your generic settings before testing")
}

// save checks the confirmation and the first save, then reads it back.
func (s *ntSurface) save(t *T) {
	t.Helper()
	ntFail(t, "notification.settings_upsert", map[string]any{"provider": "generic", "enabled": true, "config": ntConfig(s.hook, ntAllEvents())}, false,
		"destructive", ntConfirmUpsert)
	s.upsert(t, true, ntConfig(s.hook, ntAllEvents()))
	got := t.Must("notification.settings_get", map[string]any{"provider": "generic"})
	if Str(got, "config.webhookUrl") != s.hook || Str(got, "config.method") != "POST" || Str(got, "config.titleKey") != "title" ||
		Str(got, "config.events.auto_heal") != "true" || Str(got, "config.events.prune_report") != "true" {
		t.Fatalf("notification.settings_get after the save = %v", got)
	}
	listed := FindItem(Items(t.Must("notification.settings_list", nil)), "provider", "generic")
	if listed == nil || Str(listed, "enabled") != "true" || Str(listed, "config.webhookUrl") != s.hook {
		t.Fatalf("notification.settings_list after the save shows generic as %v", listed)
	}
}

// samples sends every test sample through generic and finds each at the
// receiver, then the refused type, and checks the test logs no event.
func (s *ntSurface) samples(t *T) {
	t.Helper()
	for _, c := range []struct {
		typ  string
		want []string
	}{
		{"simple", []string{"Container Image Update", "test/image:latest"}},
		{"image-update", []string{"Container Image Update", "nginx:latest"}},
		{"batch-image-update", []string{"Container Image Updates Available", "nginx:latest", "postgres:16-alpine", "redis:7.2-alpine"}},
		{"vulnerability-found", []string{"Daily Vulnerability Summary", "CVE-2026-0001"}},
		{"prune-report", []string{"System Prune Report", "Total Space Reclaimed: 3.6 GiB"}},
		{"auto-heal", []string{"Auto Heal", "test-container"}},
		{"metrics-alert", []string{"Metrics Alert", "94.2%"}},
		{"container-event", []string{"Container Crashed", "test-container", "Exited unexpectedly with code 1."}},
		{"deployment-successful", []string{"Deployment successful", "test-project", "Source: GitOps", "d4e5f6a"}},
		{"deployment-failed", []string{"Deployment failed", "test-project", "Failure: Web service failed its health check"}},
	} {
		s.clear()
		got := t.Must("notification.test", map[string]any{"provider": "generic", "type": c.typ})
		if Str(got, "message") != "Test notification sent successfully" || Str(got, "warning") != "" {
			t.Fatalf("notification.test %s = %v, want the success message and no warning", c.typ, got)
		}
		s.line(t, s.log, append([]string{"POST"}, c.want...)...)
	}
	ntFail(t, "notification.test", map[string]any{"provider": "generic", "type": "nope"}, false, "400", "unsupported notification test type: nope")
	for _, it := range Items(t.Must("event.list", map[string]any{"search": "test-container", "limit": 50})) {
		if Str(it, "type") == "notification.send" {
			t.Fatalf("notification.test wrote an event: %v", it)
		}
	}
}

// kinds dispatches every kind once and finds each at the receiver, with
// the environment's name; auto_heal also leaves its event.
func (s *ntSurface) kinds(t *T) {
	t.Helper()
	info := map[string]any{
		"checkTime": "2026-12-06T06:00:00Z", "updateType": "digest", "currentVersion": "1.0", "responseTimeMs": 5, "hasUpdate": true,
		"currentDigest": "sha256:9726b35dc793268066926a3453c08f078638757e21ec949e50981f9eb3eb1446",
		"latestDigest":  "sha256:6cb49dbfb4d3d40659b1f17066eccd964415d34f3a9793c843284a9a6de534e3",
	}
	healed := ntName(t, "healed")
	img, bimg, ctr, bctr := ntName(t, "img")+":1.0", ntName(t, "bimg")+":2.0", ntName(t, "ctr"), ntName(t, "bctr")
	cve, pruneErr := ntName(t, "cve"), ntName(t, "prune-error")
	died, oom, sick := ntName(t, "died"), ntName(t, "oom"), ntName(t, "sick")
	shipped, broken, mount := ntName(t, "shipped"), ntName(t, "broken"), "/"+ntName(t, "disk")
	for _, c := range []struct {
		kind, key string
		payload   any
		want      []string
	}{
		{"auto_heal", "autoHeal", ntHeal(healed), []string{healed}},
		{"image_update", "imageUpdate", map[string]any{"imageRef": img, "updateInfo": info}, []string{"Container Image Update", img}},
		{"batch_image_update", "batchImageUpdate", map[string]any{"updates": map[string]any{bimg: info}}, []string{"Container Image Updates Available", bimg}},
		{"container_update", "containerUpdate", map[string]any{"containerName": ctr, "imageRef": testImage}, []string{"Container Updated", ctr}},
		{"batch_container_update", "batchContainerUpdate", map[string]any{"updates": []any{map[string]any{"containerName": bctr, "imageRef": testImage}}}, []string{"Containers Updated", bctr}},
		{"vulnerability_found", "vulnerabilityFound", map[string]any{"cveId": cve, "cveLink": "", "severity": "Critical:0 High:1", "imageName": "1 image(s) scanned"}, []string{"Daily Vulnerability Summary", cve}},
		{"prune_report", "pruneReport", map[string]any{"result": map[string]any{"spaceReclaimed": 1024, "success": false, "errors": []any{pruneErr}}}, []string{"System Prune Report", pruneErr}},
		{"metrics_alert", "metricsAlert", map[string]any{"metric": "disk", "target": mount, "value": 97.5, "threshold": 90, "durationMinutes": 5, "resolved": false}, []string{"Metrics Alert", mount, "97.5%"}},
		{"metrics_alert", "metricsAlert", map[string]any{"metric": "disk", "target": mount, "value": 41.5, "threshold": 90, "durationMinutes": 5, "resolved": true}, []string{"Metrics Recovered", mount}},
		{"container_event", "containerEvent", map[string]any{"eventType": "container_died", "containerName": died, "containerId": ntContainerID, "exitCode": "3"}, []string{"Container Crashed", died, "Exited unexpectedly with code 3."}},
		{"container_event", "containerEvent", map[string]any{"eventType": "container_oom", "containerName": oom, "containerId": ntContainerID}, []string{"Container Out of Memory", oom}},
		{"container_event", "containerEvent", map[string]any{"eventType": "container_unhealthy", "containerName": sick, "containerId": ntContainerID}, []string{"Container Unhealthy", sick}},
		{"deployment", "deployment", map[string]any{
			"project": shipped, "source": "CI", "elapsed": "4s", "changedServices": []any{"web: 1.0 to 1.1"},
			"revision": map[string]any{"repository": "example/app", "branch": "main", "commit": "d4e5f6a"},
		}, []string{"Deployment successful", shipped, "Source: CI", "Repository: example/app", "Changed service: web: 1.0 to 1.1"}},
		{"deployment", "deployment", map[string]any{"project": broken, "source": "CI", "elapsed": "9s", "failure": "health check failed"}, []string{"Deployment failed", broken, "Failure: health check failed"}},
	} {
		d := s.dispatch(t, c.kind, c.key, c.payload)
		if Str(d, "message") != "Notification dispatched successfully" || ntDelivered(t, d) < 1 {
			t.Fatalf("notification.dispatch %s = %v, want it delivered", c.kind, d)
		}
		s.line(t, s.log, append([]string{"POST", s.envName}, c.want...)...)
	}
	ev := s.event(t, healed)
	if Str(ev, "title") != "Notification sent via generic" || Str(ev, "resourceName") != "generic" || Str(ev, "description") != healed ||
		Str(ev, "metadata.status") != "success" || Str(ev, "metadata.containerID") != ntContainerID {
		t.Fatalf("the event of the auto_heal dispatch = %v", ev)
	}
	ev = s.event(t, died)
	if Str(ev, "metadata.eventType") != "container_died" || Str(ev, "metadata.exitCode") != "3" || Str(ev, "metadata.containerID") != ntContainerID {
		t.Fatalf("the event of the container_died dispatch = %v", ev)
	}
	ev = s.event(t, broken)
	if Str(ev, "metadata.eventType") != "deployment_failed" || Str(ev, "metadata.source") != "CI" || Str(ev, "metadata.elapsed") != "9s" {
		t.Fatalf("the event of the failed deployment's dispatch = %v", ev)
	}
	// A batch with no entry whose hasUpdate is true sends nothing.
	noUpd := ntName(t, "noupdate") + ":1"
	stale := map[string]any{"checkTime": "2026-12-06T06:00:00Z", "updateType": "digest", "currentVersion": "1.0", "responseTimeMs": 5, "hasUpdate": false}
	d := s.dispatch(t, "batch_image_update", "batchImageUpdate", map[string]any{"updates": map[string]any{noUpd: stale}})
	if Str(d, "message") != "Notification dispatched successfully" || ntDelivered(t, d) != 0 {
		t.Fatalf("notification.dispatch of a batch without updates = %v, want delivered 0", d)
	}
	s.none(t, s.log, noUpd)
}

// refusals checks the dispatch refusals: tokens that are no agent token,
// a missing token, a missing payload and an unknown kind.
func (s *ntSurface) refusals(t *T) {
	t.Helper()
	heal := ntHeal(ntName(t, "refused"))
	ntFail(t, "notification.dispatch", map[string]any{"apiKey": "arc_not-a-token", "kind": "auto_heal", "autoHeal": heal}, false, "401")
	ntFail(t, "notification.dispatch", map[string]any{"apiKey": estate.Managers["a"].APIKey, "kind": "auto_heal", "autoHeal": heal}, false, "401")
	ntFail(t, "notification.dispatch", map[string]any{"kind": "auto_heal", "autoHeal": heal}, false, "401")
	ntFail(t, "notification.dispatch", map[string]any{"apiKey": s.token, "kind": "auto_heal"}, false, "400", "auto-heal payload is required")
	ntFail(t, "notification.dispatch", map[string]any{"apiKey": s.token, "kind": "metrics_alert"}, false, "400", "metrics alert payload is required")
	ntFail(t, "notification.dispatch", map[string]any{"apiKey": s.token, "kind": "container_event"}, false, "400", "container event payload is required")
	ntFail(t, "notification.dispatch", map[string]any{"apiKey": s.token, "kind": "container_event", "containerEvent": map[string]any{"eventType": "container_gone", "containerName": Str(heal, "containerName"), "containerId": ntContainerID}}, false,
		"400", "unsupported container event type")
	ntFail(t, "notification.dispatch", map[string]any{"apiKey": s.token, "kind": "deployment", "deployment": map[string]any{"project": Str(heal, "containerName"), "source": " ", "elapsed": "1s"}}, false,
		"400", "deployment project and source are required")
	ntFail(t, "notification.dispatch", map[string]any{"apiKey": s.token, "kind": "nope", "autoHeal": heal}, false, "400", "unsupported dispatch kind")
	s.none(t, s.log, Str(heal, "containerName"))
}

// subscriptions checks the warnings of the test and what a disabled or
// unsubscribed provider sends, and that a save without events keeps them
// while a key left out is dropped.
func (s *ntSurface) subscriptions(t *T) {
	t.Helper()
	muted := ntAllEvents()
	muted["auto_heal"] = false
	s.upsert(t, true, ntConfig(s.hook, muted))
	s.clear()
	got := t.Must("notification.test", map[string]any{"provider": "generic", "type": "auto-heal"})
	ntHas(t, "notification.test auto-heal while auto_heal is off", Str(got, "warning"), "auto_heal events are disabled for generic")
	s.line(t, s.log, "POST", "test-container")
	if s.pushOff {
		quiet := ntName(t, "muted")
		if d := s.dispatch(t, "auto_heal", "autoHeal", ntHeal(quiet)); ntDelivered(t, d) != 0 {
			t.Fatalf("notification.dispatch auto_heal while generic is not subscribed = %v, want delivered 0", d)
		}
		s.none(t, s.log, quiet)
	}

	// Saved without events and without titleKey: the events stay, the key goes.
	cfg := ntConfig(s.hook, nil)
	delete(cfg, "titleKey")
	s.upsert(t, true, cfg)
	kept := t.Must("notification.settings_get", map[string]any{"provider": "generic"})
	if Str(kept, "config.events.auto_heal") != "false" || Str(kept, "config.events.image_update") != "true" {
		t.Fatalf("notification.settings_get after a save without events = %v, want the stored events", kept)
	}
	keptConfig, _ := kept["config"].(map[string]any)
	if _, ok := keptConfig["titleKey"]; ok || keptConfig == nil {
		t.Fatalf("notification.settings_get after a save without titleKey still has it: %v", kept)
	}

	s.defaults(t)

	s.upsert(t, true, ntConfig(s.hook, ntEvents(false)))
	got = t.Must("notification.test", map[string]any{"provider": "generic", "type": "simple"})
	ntHas(t, "notification.test with no event subscribed", Str(got, "warning"), "no events are subscribed for generic")

	s.upsert(t, false, ntConfig(s.hook, ntAllEvents()))
	s.clear()
	got = t.Must("notification.test", map[string]any{"provider": "generic"})
	ntHas(t, "notification.test while generic is disabled", Str(got, "warning"), "generic is disabled, so real notifications will not send")
	s.line(t, s.log, "POST", "test/image:latest")
	if s.pushOff {
		quiet := ntName(t, "disabled")
		if d := s.dispatch(t, "auto_heal", "autoHeal", ntHeal(quiet)); ntDelivered(t, d) != 0 {
			t.Fatalf("notification.dispatch auto_heal while generic is disabled = %v, want delivered 0", d)
		}
		s.none(t, s.log, quiet)
	}
}

// defaults checks what a provider gets when its events leave some out:
// every event but the two deployment ones, which are off until set to true
// (notifications.EnabledByDefault, Arcane v3.4.0).
func (s *ntSurface) defaults(t *T) {
	t.Helper()
	s.upsert(t, true, ntConfig(s.hook, map[string]any{"prune_report": false}))
	for typ, warning := range map[string]string{
		"deployment-successful": "deployment_successful events are disabled for generic",
		"deployment-failed":     "deployment_failed events are disabled for generic",
		"prune-report":          "prune_report events are disabled for generic",
		"metrics-alert":         "",
		"container-event":       "",
		"auto-heal":             "",
		"simple":                "",
	} {
		got := t.Must("notification.test", map[string]any{"provider": "generic", "type": typ})
		if w := Str(got, "warning"); (warning == "") != (w == "") || !strings.Contains(w, warning) {
			t.Fatalf("notification.test %s with only prune_report set = %v, want the warning %q", typ, got, warning)
		}
	}
	on := ntName(t, "default-on")
	if d := s.dispatch(t, "container_event", "containerEvent", map[string]any{"eventType": "container_oom", "containerName": on, "containerId": ntContainerID}); ntDelivered(t, d) < 1 {
		t.Fatalf("notification.dispatch of a container_oom event nobody set = %v, want it delivered", d)
	}
	s.line(t, s.log, "POST", on)
	if s.pushOff {
		off := ntName(t, "default-off")
		for _, failure := range []string{"", "broken"} {
			if d := s.dispatch(t, "deployment", "deployment", map[string]any{"project": off, "source": "CI", "elapsed": "1s", "failure": failure}); ntDelivered(t, d) != 0 {
				t.Fatalf("notification.dispatch of a deployment (failure %q) nobody switched on = %v, want delivered 0", failure, d)
			}
		}
		s.none(t, s.log, off)
	}
}

// real checks two events Arcane raises by itself on the local environment
// reach the receiver: a container that exits with an error, and a project
// redeployed once deployment_successful is switched on. Bringing the
// project up raises none (only RedeployProject publishes one).
func (s *ntSurface) real(t *T) {
	t.Helper()
	events := ntEvents(false)
	events["container_died"], events["deployment_successful"] = true, true
	s.upsert(t, true, ntConfig(s.hook, events))
	crash := ntName(t, "crash")
	id := Str(t.Must("container.create", map[string]any{
		"name": crash, "image": testImage, "cmd": []any{"sh", "-c", "exit 7"}, "labels": map[string]any{"arcane-mcp-e2e": runID},
	}), "id")
	t.Cleanup("container.delete", map[string]any{"containerId": id, "force": true})
	t.Must("container.lifecycle", map[string]any{"action": "start", "containerId": id})
	s.line(t, s.log, "POST", "Container Crashed", crash, "Exited unexpectedly with code 7.")

	project := ntName(t, "deployed")
	compose := "services:\n  web:\n    image: " + testImage + "\n    command: [\"sleep\", \"300\"]\n    stop_grace_period: 1s\n    labels:\n      arcane-mcp-e2e: \"" + runID + "\"\n"
	pid := Str(t.Must("project.create", map[string]any{
		"project":  projJSON(t, map[string]any{"name": project, "composeContent": compose}),
		"manifest": projJSON(t, map[string]any{"fileChanges": []any{}}),
	}), "id")
	t.Cleanup("project.destroy", map[string]any{"projectId": pid, "removeFiles": true, "removeVolumes": true})
	t.Must("project.deploy", map[string]any{"projectId": pid, "action": "up"})
	t.MustConfirm("project.deploy", map[string]any{"projectId": pid, "action": "redeploy", "pullPolicy": "missing"})
	s.line(t, s.log, "POST", "Deployment successful", "Project: "+project, "Source: Manual")
	if n := strings.Count(s.web.Read(s.log), "Project: "+project); n != 1 {
		t.Fatalf("the receiver got %d deployments of %s, want the redeploy's alone", n, project)
	}
}

// gitStack checks that a GitOps sync that deploys a swarm stack for the
// first time raises deployment_successful with the stack's name as project
// (gitops/children/sync/service.go sets sync.Deployment after DeployStack).
func (s *ntSurface) gitStack(t *T) {
	t.Helper()
	events := ntEvents(false)
	events["deployment_successful"] = true
	s.upsert(t, true, ntConfig(s.hook, events))
	stack := t.Name("ntstk")
	// Finds nothing unless the sync below failed after its deployment.
	platformCleanup(t, "swarm_stack.delete", map[string]any{"environmentId": s.swarmEnv, "name": stack})
	created := t.Must("gitops.create", map[string]any{
		"environmentId": s.swarmEnv, "name": stack, "repositoryId": s.repoID, "branch": "main",
		"composePath": "stack/compose.yaml", "targetType": "swarm_stack", "autoSync": false,
	})
	t.Cleanup("gitops.delete", map[string]any{"environmentId": s.swarmEnv, "syncId": Str(created, "id"), "removeStack": true})
	if Str(created, "lastSyncStatus") != "success" {
		t.Fatalf("gitops.create swarm_stack = %v", created)
	}
	s.line(t, s.log, "POST", "Deployment successful", "Project: "+stack, "Source: Git Sync")
}

// failures checks the delivery failures: a test is a 500 with the URL cut
// to its host, a dispatch with nothing delivered is a 500 and logs a
// failed event.
func (s *ntSurface) failures(t *T) {
	t.Helper()
	s.upsert(t, true, ntConfig(s.fail, ntAllEvents()))
	s.clear()
	msg := ntFail(t, "notification.test", map[string]any{"provider": "generic"}, false, "500", "Failed to send test notification")
	if strings.Contains(msg, "/cgi-bin/fail") {
		t.Fatalf("notification.test failure shows the webhook path: %q", msg)
	}
	s.line(t, "fail.log", "POST", "test/image:latest")
	if !s.pushOff {
		t.Logf("mobile push is on on manager a: the failed dispatch is not checked (a queued push would count as delivered)")
		return
	}
	failed := ntName(t, "failed")
	ntFail(t, "notification.dispatch", map[string]any{"apiKey": s.token, "kind": "auto_heal", "autoHeal": ntHeal(failed)}, false, "500", "dispatch failed")
	ev := s.event(t, failed)
	if Str(ev, "title") != "Notification failed via generic" || Str(ev, "metadata.status") != "failed" || !strings.HasPrefix(Str(ev, "description"), failed+": ") {
		t.Fatalf("the event of the failed dispatch = %v", ev)
	}
}

// checks checks what the save refuses, and that nothing is saved then.
func (s *ntSurface) checks(t *T) {
	t.Helper()
	s.upsert(t, true, ntConfig(s.hook, ntAllEvents()))
	ntFail(t, "notification.settings_upsert", map[string]any{"provider": "nope", "enabled": true, "config": ntConfig(s.hook, nil)}, true, "400", "invalid provider")
	bad := ntConfig(s.fail, nil)
	bad["payloadTemplate"] = "{{.title"
	ntFail(t, "notification.settings_upsert", map[string]any{"provider": "generic", "enabled": true, "config": bad}, true, "400", "payload template")
	bad = ntConfig(s.fail, nil)
	bad["payloadTemplate"] = "title={{.title}}"
	ntFail(t, "notification.settings_upsert", map[string]any{"provider": "generic", "enabled": true, "config": bad}, true, "400", "payload template")
	wrong := ntConfig(s.fail, nil)
	wrong["method"] = 5
	ntFail(t, "notification.settings_upsert", map[string]any{"provider": "generic", "enabled": true, "config": wrong}, true, "400", "failed to unmarshal Generic config", "method")
	if got := t.Must("notification.settings_get", map[string]any{"provider": "generic"}); Str(got, "config.webhookUrl") != s.hook || Str(got, "config.method") != "POST" {
		t.Fatalf("notification.settings_get after the refused saves = %v, want the stored config", got)
	}
	if s.emailFree {
		ntFail(t, "notification.settings_upsert", map[string]any{"provider": "email", "enabled": true, "config": map[string]any{
			"fromAddress": "not-an-address", "toAddresses": []any{"nobody@example.invalid"}, "events": ntAllEvents(),
		}}, true, "400")
		ntFail(t, "notification.settings_get", map[string]any{"provider": "email"}, false, "404")
	}

	// A payload template builds the body, from the event's own fields.
	tpl := ntConfig(s.hook, ntAllEvents())
	tpl["payloadTemplate"] = `{"t":"{{.title}}","m":"{{.message}}","env":"{{.environmentId}}","ev":"{{.event}}"}`
	s.upsert(t, true, tpl)
	marker := ntName(t, "templated")
	if d := s.dispatch(t, "auto_heal", "autoHeal", ntHeal(marker)); ntDelivered(t, d) < 1 {
		t.Fatalf("notification.dispatch through the payload template = %v", d)
	}
	s.line(t, s.log, "POST", marker, `"env":"`+s.envID+`"`, `"ev":"auto_heal"`)
}

// templates checks the email templates (Arcane v3.4.0): the built-in ones,
// the preview of them and of a custom one for each kind of sample, what a
// broken template answers, and the email provider keeping a custom pair.
func (s *ntSurface) templates(t *T) {
	t.Helper()
	def := t.Must("notification.email_template_default", nil)
	if Str(def, "subjectTemplate") != "{{.Subject}}" {
		t.Fatalf("notification.email_template_default = %v", def)
	}
	ntHas(t, "the default bodyTemplate", Str(def, "bodyTemplate"), "<!DOCTYPE html>", "{{.Title}}", "{{range .Rows}}", "{{.AppURL}}")

	plain := t.Must("notification.email_template_preview", nil)
	ntHas(t, "the default preview's subject", Str(plain, "subject"), "Test Email from Arcane")
	ntHas(t, "the default preview", Str(plain, "html"), "<!DOCTYPE html>", "Your email setup is working correctly!")
	same := t.Must("notification.email_template_preview", map[string]any{"subjectTemplate": Str(def, "subjectTemplate"), "bodyTemplate": Str(def, "bodyTemplate")})
	if Str(same, "subject") != Str(plain, "subject") || strings.TrimSpace(Str(same, "html")) != strings.TrimSpace(Str(plain, "html")) {
		t.Fatalf("the preview of the default templates = %v, want what no template gives: %v", same, plain)
	}

	subject := "{{.Event}} on {{.Environment}}: {{.Title}}"
	body := `<p class="mcpe2e">{{.Event}} {{.Title}}</p>{{range .Rows}}<i>{{.Label}}={{.Value}}</i>{{end}}`
	for typ, want := range map[string][]string{
		"simple":                {"test", "Environment="},
		"image-update":          {"image_update", "nginx:latest"},
		"metrics-alert":         {"metrics_alert", "Threshold=90%"},
		"container-event":       {"container_died", "test-container"},
		"deployment-successful": {"deployment_successful", "Project=test-project"},
		"deployment-failed":     {"deployment_failed", "Failure=Web service failed its health check"},
	} {
		got := t.Must("notification.email_template_preview", map[string]any{"type": typ, "subjectTemplate": subject, "bodyTemplate": body})
		if !strings.HasPrefix(Str(got, "subject"), want[0]+" on ") {
			t.Fatalf("the %s preview's subject = %q, want it to start with %q", typ, Str(got, "subject"), want[0]+" on ")
		}
		ntHas(t, "the "+typ+" preview", Str(got, "html"), `<p class="mcpe2e">`+want[0], want[1])
	}
	// A part that renders empty shows Arcane's own.
	part := t.Must("notification.email_template_preview", map[string]any{"subjectTemplate": `{{if eq .Event "image_update"}}x{{end}}`, "bodyTemplate": body})
	if Str(part, "subject") != Str(plain, "subject") {
		t.Fatalf("the subject of a template that renders empty = %q, want Arcane's %q", Str(part, "subject"), Str(plain, "subject"))
	}

	preview := "notification.email_template_preview"
	ntFail(t, preview, map[string]any{"subjectTemplate": "{{.Title"}, false, "400", "invalid subject template")
	ntFail(t, preview, map[string]any{"bodyTemplate": "{{.Nothing}}"}, false, "400", "body template failed", "Nothing")
	ntFail(t, preview, map[string]any{"subjectTemplate": strings.Repeat("x", 1025)}, false, "400", "subject template exceeds 1024 bytes")
	ntFail(t, preview, map[string]any{"type": "nope"}, false, "400", "unsupported notification test type: nope")

	if !s.emailFree {
		t.Logf("an email provider is saved on manager a: saving templates is not run")
		return
	}
	email := func(extra map[string]any) map[string]any {
		config := map[string]any{"smtpHost": "smtp.invalid", "smtpPort": 587, "fromAddress": "arcane@example.invalid", "toAddresses": []any{"nobody@example.invalid"}, "tlsMode": "starttls"}
		maps.Copy(config, extra)
		return map[string]any{"provider": "email", "enabled": false, "config": config}
	}
	t.Cleanup("notification.settings_delete", map[string]any{"provider": "email"})
	ntFail(t, "notification.settings_upsert", email(map[string]any{"bodyTemplate": "{{.Nothing}}"}), true, "400", "body template failed")
	ntFail(t, "notification.settings_get", map[string]any{"provider": "email"}, false, "404")
	t.MustConfirm("notification.settings_upsert", email(map[string]any{"subjectTemplate": subject, "bodyTemplate": body}))
	if got := t.Must("notification.settings_get", map[string]any{"provider": "email"}); Str(got, "enabled") != "false" ||
		Str(got, "config.subjectTemplate") != subject || Str(got, "config.bodyTemplate") != body {
		t.Fatalf("notification.settings_get email after saving its templates = %v", got)
	}
	// Left out of a save, the templates go: Arcane's own apply again.
	t.MustConfirm("notification.settings_upsert", email(nil))
	if got := t.Must("notification.settings_get", map[string]any{"provider": "email"}); Str(got, "config.subjectTemplate") != "" || Str(got, "config.bodyTemplate") != "" {
		t.Fatalf("notification.settings_get email after a save without templates = %v, want none", got)
	}
	t.MustConfirm("notification.settings_delete", map[string]any{"provider": "email"})
}

// credentials saves googlechat (disabled, its webhook the receiver's) and
// checks that its webhook URL, a credential, reads back blank and that a
// blank one sent back keeps it: the test then reaches the stored URL
// (over https, which the receiver does not speak) instead of failing as
// not configured. A save that leaves the URL out keeps it as well.
func (s *ntSurface) credentials(t *T) {
	t.Helper()
	if !s.chatFree {
		t.Logf("a googlechat provider is saved on manager a: the credential round trip is not run")
		return
	}
	t.Cleanup("notification.settings_delete", map[string]any{"provider": "googlechat"})
	url := s.hook + "?key=mcpe2e&token=mcpe2e"
	up := t.MustConfirm("notification.settings_upsert", map[string]any{"provider": "googlechat", "enabled": false, "config": map[string]any{"webhookUrl": url}})
	if Str(up, "provider") != "googlechat" || Str(up, "config.webhookUrl") != "" {
		t.Fatalf("notification.settings_upsert googlechat = %v, want the webhook blanked", up)
	}
	if got := t.Must("notification.settings_get", map[string]any{"provider": "googlechat"}); Str(got, "config.webhookUrl") != "" {
		t.Fatalf("notification.settings_get googlechat = %v, want the webhook blanked", got)
	}
	t.MustConfirm("notification.settings_upsert", map[string]any{"provider": "googlechat", "enabled": false, "config": map[string]any{"webhookUrl": ""}})
	msg := ntFail(t, "notification.test", map[string]any{"provider": "googlechat"}, false, "Failed to send test notification")
	if strings.Contains(msg, "not configured") {
		t.Fatalf("notification.test googlechat after a blank save = %q: the stored webhook was dropped", msg)
	}
	// Left out, the credential is kept too (service.go encryptNotificationConfigCredentials):
	// a stored non-empty credential reads back as "", one stored empty is left out.
	t.MustConfirm("notification.settings_upsert", map[string]any{"provider": "googlechat", "enabled": false, "config": map[string]any{}})
	got := t.Must("notification.settings_get", map[string]any{"provider": "googlechat"})
	cfg, _ := got["config"].(map[string]any)
	if v, ok := cfg["webhookUrl"]; !ok || v != "" {
		t.Fatalf("notification.settings_get googlechat after a save without webhookUrl = %v, want the stored webhook kept (read back as \"\")", got)
	}
	t.MustConfirm("notification.settings_delete", map[string]any{"provider": "googlechat"})
	ntFail(t, "notification.settings_get", map[string]any{"provider": "googlechat"}, false, "404")
}

// ntfy saves an ntfy provider with enabled false, never tested, so nothing
// is sent, and checks what Arcane v3.5.0 does with its password and host
// (service.go encryptNotificationConfigCredentials): a blank password keeps
// the stored one, a host left out stays, a blank host is ntfy.sh, which
// while a password is stored is a change of host that needs it again, and a
// null password clears it.
func (s *ntSurface) ntfy(t *T) {
	t.Helper()
	if !s.ntfyFree {
		t.Logf("an ntfy provider is saved on manager a: its password and host rules are not run")
		return
	}
	t.Cleanup("notification.settings_delete", map[string]any{"provider": "ntfy"})
	const host = "ntfy.mcpe2e.invalid"
	args := func(extra map[string]any) map[string]any {
		config := map[string]any{"topic": "mcpe2e", "username": "mcpe2e", "autoPriority": true}
		maps.Copy(config, extra)
		return map[string]any{"provider": "ntfy", "enabled": false, "config": config}
	}
	// stored checks the host and whether a password is stored: one that is
	// reads back as "", and without one the key is left out.
	stored := func(after, wantHost string, wantPassword bool) {
		t.Helper()
		got := t.Must("notification.settings_get", map[string]any{"provider": "ntfy"})
		config, _ := got["config"].(map[string]any)
		password, has := config["password"]
		if Str(got, "config.host") != wantHost || has != wantPassword || (has && password != "") || config["autoPriority"] != true {
			t.Fatalf("notification.settings_get ntfy after %s = %v, want host %s, a stored password %t (blanked) and autoPriority", after, got, wantHost, wantPassword)
		}
	}
	t.MustConfirm("notification.settings_upsert", args(map[string]any{"host": host, "password": "mcpe2e-ntfy"}))
	stored("the first save", host, true)
	for what, changed := range map[string]string{"another host": "other.mcpe2e.invalid", "a blank host": ""} {
		msg := ntFail(t, "notification.settings_upsert", args(map[string]any{"host": changed, "password": ""}), true, "400", "re-entering the password")
		stored(what+" refused with "+msg, host, true)
	}
	t.MustConfirm("notification.settings_upsert", args(map[string]any{"password": ""}))
	stored("a blank password and no host", host, true)
	t.MustConfirm("notification.settings_upsert", args(map[string]any{"password": nil}))
	stored("a null password and no host", host, false)
	t.MustConfirm("notification.settings_upsert", args(map[string]any{"host": ""}))
	stored("a blank host with no password stored", "ntfy.sh", false)
	t.MustConfirm("notification.settings_delete", map[string]any{"provider": "ntfy"})
}

// remove checks the delete: refused without confirm, with the note, then
// gone; a name never saved still reports success.
func (s *ntSurface) remove(t *T) {
	t.Helper()
	ntFail(t, "notification.settings_delete", map[string]any{"provider": "generic"}, false, ntConfirmDelete)
	t.MustConfirm("notification.settings_delete", map[string]any{"provider": "generic"})
	if FindItem(Items(t.Must("notification.settings_list", nil)), "provider", "generic") != nil {
		t.Fatal("notification.settings_list still shows generic after its delete")
	}
	ntFail(t, "notification.settings_get", map[string]any{"provider": "generic"}, false, "404")
	ntFail(t, "notification.test", map[string]any{"provider": "generic"}, false, "400", "please save your generic settings")
	t.MustConfirm("notification.settings_delete", map[string]any{"provider": ntName(t, "never-saved")})
}

// TestNotificationV3 drives every notification action on every surface
// against a receiver of the scenario's own. It supersedes
// TestIdentity_Notifications (identity_settings_test.go), whose
// environment.create with useApiKey v3 refuses.
func TestNotificationV3(t *testing.T) {
	run := ntSetup(t)
	EachSurface(t, func(t *T) {
		s := ntOn(t, run)
		s.absent(t)
		t.Cleanup("notification.settings_delete", map[string]any{"provider": "generic"})
		s.save(t)
		s.samples(t)
		s.kinds(t)
		s.refusals(t)
		s.subscriptions(t)
		s.real(t)
		s.gitStack(t)
		s.failures(t)
		s.checks(t)
		s.templates(t)
		s.credentials(t)
		s.ntfy(t)
		s.remove(t)
	})
}
