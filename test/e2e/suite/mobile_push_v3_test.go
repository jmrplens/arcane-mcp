// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Scenarios of the mobile_push domain on Arcane v3.4.1. Every route is
// manager wide (/api/apns, no environment) and talks to the push relay at
// ARCANE_APNS_RELAY_URL: on manager a that is the estate's fake relay
// (http://docker:18990, identityRelayPort), on manager b the real one, so
// the scenarios run on manager a only and read mobile_push.status first,
// refusing to go on unless relayUrl is the fake relay. They start a relay
// of their own on that port (one at a time: never alongside
// TestIdentity_MobilePush), turn apnsEnabled on and off with settings.update
// and leave it as they found it. Devices are registered under recipient IDs
// named mcpe2e-mobile_push-<run>-<surface>-<label> and deleted at the end:
// turning push off deletes every device of every user of manager a, which
// only this domain registers.

// mpName is a resource name of this domain's scenarios, unique to the run
// and surface.
func mpName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-mobile_push-%s-%s-%s", runID, t.Surface[:3], label)
}

// mpUnknownID is a well-formed device ID no device has.
const mpUnknownID = "00000000-dead-4bee-8000-00000000a9b5"

// mpChannel is the channel ID the fake relay hands out.
const mpChannel = "mcp-e2e-channel"

// mpAllEvents is the event map Arcane stores when a registration leaves
// events out: every event but the two deployment ones (Arcane v3.4.0).
const mpAllEvents = `{"auto_heal":true,"container_died":true,"container_oom":true,"container_unhealthy":true,"container_update":true,"deployment_failed":false,"deployment_successful":false,"image_update":true,"metrics_alert":true,"prune_report":true,"vulnerability_found":true}`

// mpRelayScript is identityRelayScript with switches: while /www/refuse
// exists a channel revocation (DELETE) answers 500, while /www/down exists a
// test push answers 500, and while /www/unknown exists an event delivery
// answers 202 with the file's content as the one unknown recipient ID.
const mpRelayScript = `#!/bin/sh
read -r method path _
len=0
while read -r line; do
  line=$(printf '%s' "$line" | tr -d '\r')
  [ -z "$line" ] && break
  case "$line" in [Cc]ontent-[Ll]ength:*) len=${line#*: } ;; esac
done
body=""
[ "$len" -gt 0 ] 2>/dev/null && body=$(head -c "$len")
printf '%s %s %s\n' "$method" "$path" "$body" >> /www/relay.log
fail='HTTP/1.0 500 Internal Server Error\r\nContent-Type: application/json\r\n\r\n{"error":"refused"}'
ok='HTTP/1.0 202 Accepted\r\nContent-Type: application/json\r\n\r\n{}'
case "$method $path" in
  "POST /v1/channels") printf 'HTTP/1.0 201 Created\r\nContent-Type: application/json\r\n\r\n{"channelId":"mcp-e2e-channel"}' ;;
  DELETE*) if [ -f /www/refuse ]; then printf "$fail"; else printf 'HTTP/1.0 204 No Content\r\n\r\n'; fi ;;
  "POST /v1/test") if [ -f /www/down ]; then printf "$fail"; else printf "$ok"; fi ;;
  "POST /v1/events")
    if [ -f /www/unknown ]; then
      printf 'HTTP/1.0 202 Accepted\r\nContent-Type: application/json\r\n\r\n{"unknownRecipientIds":["%s"]}' "$(cat /www/unknown)"
    else printf "$ok"; fi ;;
  *) printf "$ok" ;;
esac
`

// mpRelay is the scenario's fake push relay.
type mpRelay struct{ *identityWeb }

// mpStartRelay starts the relay on identityRelayPort, where manager a's
// ARCANE_APNS_RELAY_URL points.
func mpStartRelay(t *T) mpRelay {
	t.Helper()
	w := identityStartHelper(t, "mp-relay", identityRelayPort,
		"mkdir -p /www; while [ ! -x /www/relay.sh ]; do sleep 0.2; done; exec nc -lk -p 8080 -e /www/relay.sh")
	w.Put("relay.sh", []byte(mpRelayScript), true)
	t.Eventually(15*time.Second, "the fake relay to listen", func() bool {
		return strings.Contains(w.Exec("netstat -ltn 2>/dev/null; true"), ":8080")
	})
	return mpRelay{w}
}

// lines returns the logged requests starting with prefix ("POST /v1/test").
func (r mpRelay) lines(prefix string) []string {
	var out []string
	for l := range strings.SplitSeq(r.Read("relay.log"), "\n") {
		if strings.HasPrefix(l, prefix) {
			out = append(out, l)
		}
	}
	return out
}

// count is the number of logged requests starting with prefix.
func (r mpRelay) count(prefix string) int { return len(r.lines(prefix)) }

// set turns a switch of mpRelayScript on, with content (refuse, down,
// unknown).
func (r mpRelay) set(name, content string) { r.Put(name, []byte(content), false) }

// clear turns a switch off.
func (r mpRelay) clear(name string) { r.Exec("rm -f /www/" + name) }

// mpRevocation is the request the relay logs when Arcane revokes the
// channel.
const mpRevocation = "DELETE /v1/channels/" + mpChannel

// mpStatus is mobile_push.status. Its repairRequired (Arcane v3.4.0) is
// always false here: only a channel kept from an earlier Arcane release,
// with a key of the old kind, needs the repair.
func mpStatus(t *T) map[string]any {
	t.Helper()
	st := t.Must("mobile_push.status", nil)
	if st["repairRequired"] != false {
		t.Fatalf("mobile_push.status = %v, want repairRequired false", st)
	}
	return st
}

// mpDevices is the caller's devices in mobile_push.status, in its order.
func mpDevices(t *T) []map[string]any {
	t.Helper()
	return Items(map[string]any{"items": mpStatus(t)["devices"]})
}

// mpDevice is the caller's device id in mobile_push.status, or nil.
func mpDevice(t *T, id string) map[string]any {
	t.Helper()
	return FindItem(mpDevices(t), "id", id)
}

// mpWantFail runs a call that must fail and checks the error names every
// one of want.
func mpWantFail(t *T, id string, params map[string]any, confirm bool, want ...string) {
	t.Helper()
	msg := t.MustFail(id, params, confirm)
	for _, w := range want {
		if !strings.Contains(msg, w) {
			t.Fatalf("%s(%v) failed with %q, want it to contain %q", id, params, msg, w)
		}
	}
}

// mpWantMessage fails unless a call's answer has the message want.
func mpWantMessage(t *T, what string, got map[string]any, want string) {
	t.Helper()
	if Str(got, "message") != want {
		t.Fatalf("%s = %v, want the message %q", what, got, want)
	}
}

// mpWantDevice fails unless dev has the label, events and environmentIds
// given (events and environmentIds as JSON, keys sorted) and no recipientId
// or userId field.
func mpWantDevice(t *T, what string, dev map[string]any, label, events, envs string) {
	t.Helper()
	if dev == nil {
		t.Fatalf("%s: no device", what)
	}
	if Str(dev, "id") == "" || Str(dev, "label") != label || Str(dev, "events") != events || Str(dev, "environmentIds") != envs {
		t.Fatalf("%s = %v, want label %q, events %s, environmentIds %s", what, dev, label, events, envs)
	}
	for _, k := range []string{"recipientId", "userId"} {
		if _, ok := dev[k]; ok {
			t.Fatalf("%s shows %s: %v", what, k, dev)
		}
	}
}

// mpEnvs is an environmentIds list as mpWantDevice compares it.
func mpEnvs(ids ...string) string {
	quoted := make([]string, len(ids))
	for i, id := range ids {
		quoted[i] = strconv.Quote(id)
	}
	return "[" + strings.Join(quoted, ",") + "]"
}

// mpRegister registers a device that must be created (or re-registered)
// and deletes it at the end of the scenario.
func mpRegister(t *T, args map[string]any) map[string]any {
	t.Helper()
	dev := t.Must("mobile_push.device_register", args)
	if Str(dev, "id") == "" {
		t.Fatalf("mobile_push.device_register(%v) = %v", args, dev)
	}
	platformCleanup(t, "mobile_push.device_delete", map[string]any{"id": Str(dev, "id")})
	return dev
}

// mpWantToken checks a pairing token: arcane-pair-v1.<payload>.<signature>,
// the payload naming the channel and valid for 5 minutes.
func mpWantToken(t *T, tok map[string]any) {
	t.Helper()
	parts := strings.Split(Str(tok, "token"), ".")
	if len(parts) != 3 || parts[0] != "arcane-pair-v1" || parts[2] == "" || Str(tok, "channelId") != mpChannel {
		t.Fatalf("mobile_push.pairing_token_create = %v", tok)
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("pairing token payload %q: %v", parts[1], err)
	}
	var p struct {
		ChannelID string `json:"channelId"`
		Sub       string `json:"sub"`
		Nonce     string `json:"nonce"`
		Iat       int64  `json:"iat"`
		Exp       int64  `json:"exp"`
	}
	if jsonErr := json.Unmarshal(raw, &p); jsonErr != nil {
		t.Fatalf("pairing token payload %s: %v", raw, jsonErr)
	}
	if p.ChannelID != mpChannel || p.Sub == "" || p.Nonce == "" || p.Exp-p.Iat != 300 {
		t.Fatalf("pairing token payload = %s, want channel %s and 300 s of validity", raw, mpChannel)
	}
	exp, err := time.Parse(time.RFC3339Nano, Str(tok, "expiresAt"))
	if err != nil || exp.Unix() != p.Exp {
		t.Fatalf("pairing token expiresAt %q, payload exp %d: %v", Str(tok, "expiresAt"), p.Exp, err)
	}
	if left := time.Until(exp); left < 4*time.Minute || left > 6*time.Minute {
		t.Fatalf("pairing token expires in %s, want about 5 minutes", left)
	}
}

// mpPushOn tracks whether the scenario left apnsEnabled on, for the wait in
// mpWaitRevocation.
var mpPushOn bool

// mpSetEnabled turns apnsEnabled on or off and waits for the effect Arcane
// applies in the background: on, the channel at the relay (registered once
// or reused, so channelId is the relay's); off, the revocation at the relay
// (one more DELETE request). Turning it off asks for confirmation
// (D10): without confirm the call is refused with the
// condition and the confirmation note and push stays on, and only the
// confirmed call turns it off.
func mpSetEnabled(t *T, relay mpRelay, on bool) {
	t.Helper()
	revocations := relay.count(mpRevocation)
	if on {
		t.Must("settings.update", settingUpdate("apnsEnabled", "true"))
	} else {
		params := settingUpdate("apnsEnabled", "false")
		refused := t.MustFail("settings.update", params, false)
		for _, want := range []string{"body.apnsEnabled is false", "deletes every registered device of every user"} {
			if !strings.Contains(refused, want) {
				t.Fatalf("settings.update turning push off without confirm: %q, want %q", refused, want)
			}
		}
		if st := mpStatus(t); Str(st, "enabled") != strconv.FormatBool(mpPushOn) || relay.count(mpRevocation) != revocations {
			t.Fatalf("a refused push off changed mobile_push.status to %v or reached the relay", st)
		}
		t.MustConfirm("settings.update", params)
	}
	mpPushOn = on
	if on {
		t.Eventually(30*time.Second, "push on with the relay's channel", func() bool {
			st := mpStatus(t)
			return Str(st, "enabled") == "true" && Str(st, "channelId") == mpChannel
		})
		return
	}
	t.Eventually(30*time.Second, "the channel revocation at the relay", func() bool {
		return relay.count(mpRevocation) > revocations
	})
	if st := mpStatus(t); Str(st, "enabled") != "false" || Str(st, "channelId") != "" {
		t.Fatalf("mobile_push.status with push off = %v", st)
	}
}

// mpWaitRevocation is a cleanup: when a failure left push on, the restore
// of apnsEnabled (run before it) turns push off and Arcane revokes the
// channel in the background, which must reach the relay before the relay
// goes (its cleanup runs after this one).
func mpWaitRevocation(h *T, relay mpRelay, revocations int) {
	if !mpPushOn {
		return
	}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(time.Second) {
		res, err := h.caller.Call(context.Background(), "container.exec",
			map[string]any{"containerId": relay.ID, "command": "cat /www/relay.log"}, false)
		if err == nil && !res.IsError && strings.Count(Str(res.Data, "output"), mpRevocation) > revocations {
			return
		}
	}
	h.Log("the channel revocation never reached the relay: apnsEnabled is off but a channel may stay stored")
}

// mpRun is what the surfaces of TestMobilePushV3 share: the relay, and an
// environment of the test's own with its access token, to which event
// pushes are attributed.
type mpRun struct {
	relay       mpRelay
	pushEnv     string
	accessToken string
}

// mpSetup checks the relay URL, enrolls the environment, starts the relay
// and turns push off (restored at the end).
func mpSetup(t *testing.T) *mpRun {
	t.Helper()
	h := newT(t, "dynamic", Options{Env: Local})
	if st := h.Must("mobile_push.status", nil); !strings.HasSuffix(Str(st, "relayUrl"), ":"+identityRelayPort) {
		h.Skipf("manager a's APNS relay URL is %q, not the estate's fake relay: refusing to talk to a real relay", Str(st, "relayUrl"))
	}
	// Event pushes are dispatched with an environment's access token: a
	// pending environment enrolled through its bound token gets one.
	envName := fmt.Sprintf("mcpe2e-mobile_push-%s-push-env", runID)
	run := &mpRun{pushEnv: Str(h.Must("environment.create", map[string]any{"name": envName}), "id")}
	if run.pushEnv == "" {
		t.Fatal("environment.create returned no id")
	}
	platformCleanup(h, "environment.delete", map[string]any{"environmentId": run.pushEnv})
	enroll := Str(h.Must("environment.deployment_snippets", map[string]any{"environmentId": run.pushEnv}), "enrollmentToken")
	var gotEnv string
	gotEnv, run.accessToken = ev3MustEnroll(h, map[string]any{"arcaneEnrollmentToken": enroll, "hostname": envName + "-host"})
	if gotEnv != run.pushEnv {
		t.Fatalf("enrolling with the bound token of %s gave environment %s", run.pushEnv, gotEnv)
	}
	run.relay = mpStartRelay(h)
	revocations := run.relay.count(mpRevocation)
	t.Cleanup(func() { mpWaitRevocation(h, run.relay, revocations) })
	identitySetSetting(h, "apnsEnabled", "false")
	mpPushOn = false
	return run
}

// mpOff checks the refusals while push is off: what needs it is 403,
// unknown devices are 404.
func mpOff(t *T) {
	t.Helper()
	if st := mpStatus(t); Str(st, "enabled") != "false" || Str(st, "channelId") != "" {
		t.Fatalf("mobile_push.status before enabling = %v", st)
	}
	mpWantFail(t, "mobile_push.pairing_token_create", nil, false, "403", "disabled")
	mpWantFail(t, "mobile_push.device_register", map[string]any{"recipientId": mpName(t, "off"), "label": "off"}, false, "403", "disabled")
	mpWantFail(t, "mobile_push.device_test", map[string]any{"id": mpUnknownID}, false, "404", "not found")
	mpWantFail(t, "mobile_push.device_update", map[string]any{"id": mpUnknownID, "label": "x"}, false, "404", "not found")
	mpWantFail(t, "mobile_push.device_delete", map[string]any{"id": mpUnknownID}, true, "404", "not found")
}

// mpPairing turns push on and checks two pairing tokens for the channel.
func (run *mpRun) mpPairing(t *T) {
	t.Helper()
	mpSetEnabled(t, run.relay, true)
	tok1 := t.Must("mobile_push.pairing_token_create", nil)
	mpWantToken(t, tok1)
	tok2 := t.Must("mobile_push.pairing_token_create", nil)
	mpWantToken(t, tok2)
	if Str(tok1, "token") == Str(tok2, "token") {
		t.Fatal("two pairing tokens are the same")
	}
}

// mpRegistration checks the schema's limits, the defaults, the trimmed
// label, the order of status and the upsert by recipientId. It returns the
// IDs of devices a (re-registered with defaults) and b (empty label and
// event map) and a's last answer.
func mpRegistration(t *T) (aID, bID string, a map[string]any) {
	t.Helper()
	t.MustFail("mobile_push.device_register", map[string]any{"recipientId": "", "label": "x"}, false)
	t.MustFail("mobile_push.device_register", map[string]any{"recipientId": strings.Repeat("r", 129), "label": "x"}, false)
	t.MustFail("mobile_push.device_register", map[string]any{"recipientId": mpName(t, "null"), "label": "x", "events": nil}, false)

	ra := mpName(t, "a")
	a = mpRegister(t, map[string]any{"recipientId": ra, "label": "  Ops phone  "})
	aID = Str(a, "id")
	mpWantDevice(t, "device_register with defaults", a, "Ops phone", mpAllEvents, "[]")
	b := mpRegister(t, map[string]any{"recipientId": mpName(t, "b"), "label": "", "events": map[string]any{}, "environmentIds": []any{t.EnvID()}})
	bID = Str(b, "id")
	mpWantDevice(t, "device_register with an empty label and event map", b, "", "{}", mpEnvs(t.EnvID()))
	devs := mpDevices(t)
	ia := slices.IndexFunc(devs, func(d map[string]any) bool { return Str(d, "id") == aID })
	ib := slices.IndexFunc(devs, func(d map[string]any) bool { return Str(d, "id") == bID })
	if ia < 0 || ib < 0 || ia > ib {
		t.Fatalf("mobile_push.status devices = %v, want %s before %s", devs, aID, bID)
	}
	mpWantDevice(t, "status of device a", devs[ia], "Ops phone", mpAllEvents, "[]")

	// Registering a recipient again keeps the device and replaces its
	// choices, an omitted events and environmentIds back to all.
	a = t.Must("mobile_push.device_register", map[string]any{
		"recipientId": ra, "label": "Ops phone 2", "events": map[string]any{"auto_heal": true}, "environmentIds": []any{t.EnvID()},
	})
	if Str(a, "id") != aID {
		t.Fatalf("re-registering %s gave device %s, want %s", ra, Str(a, "id"), aID)
	}
	mpWantDevice(t, "re-registration", a, "Ops phone 2", `{"auto_heal":true}`, mpEnvs(t.EnvID()))
	a = t.Must("mobile_push.device_register", map[string]any{"recipientId": ra, "label": "Ops phone 3"})
	if Str(a, "id") != aID {
		t.Fatalf("re-registering %s again gave device %s, want %s", ra, Str(a, "id"), aID)
	}
	mpWantDevice(t, "re-registration with defaults", a, "Ops phone 3", mpAllEvents, "[]")
	return aID, bID, a
}

// mpUpdates checks that device_update changes only the fields sent, and
// leaves device a with the label Renamed, with no events and every environment.
func (run *mpRun) mpUpdates(t *T, aID string, last map[string]any) {
	t.Helper()
	before, _ := time.Parse(time.RFC3339Nano, Str(last, "lastSeenAt"))
	u := t.Must("mobile_push.device_update", map[string]any{"id": aID, "label": "Renamed"})
	mpWantDevice(t, "device_update of the label", u, "Renamed", mpAllEvents, "[]")
	if after, err := time.Parse(time.RFC3339Nano, Str(u, "lastSeenAt")); err != nil || !after.After(before) {
		t.Fatalf("lastSeenAt %q after the update, %s before: %v", Str(u, "lastSeenAt"), before, err)
	}
	steps := []struct {
		what         string
		args         map[string]any
		events, envs string
	}{
		{"events", map[string]any{"events": map[string]any{"auto_heal": true}}, `{"auto_heal":true}`, "[]"},
		{"environments", map[string]any{"environmentIds": []any{run.pushEnv}}, `{"auto_heal":true}`, mpEnvs(run.pushEnv)},
		{"environments to null", map[string]any{"environmentIds": nil}, `{"auto_heal":true}`, "[]"},
		{"events to none", map[string]any{"events": map[string]any{}}, "{}", "[]"},
	}
	for _, s := range steps {
		s.args["id"] = aID
		mpWantDevice(t, "device_update of the "+s.what, t.Must("mobile_push.device_update", s.args), "Renamed", s.events, s.envs)
	}
	t.MustFail("mobile_push.device_update", map[string]any{"id": aID, "events": nil}, false)
	mpWantDevice(t, "status of device a after the updates", mpDevice(t, aID), "Renamed", "{}", "[]")
}

// mpOtherUser checks with a second user that each sees and changes only
// its own devices and cannot take a recipientId the admin holds.
func mpOtherUser(t *T, aID string) {
	t.Helper()
	other := identitySession(t, identityNewUser(t, "mp-user"))
	mpWantFail(other, "mobile_push.device_register", map[string]any{"recipientId": mpName(t, "a"), "label": "taken"}, false, "409", "already registered")
	mpWantDevice(t, "device a after another user's registration", mpDevice(t, aID), "Renamed", "{}", "[]")
	if d := mpDevices(other); len(d) != 0 {
		t.Fatalf("a new user's mobile_push.status devices = %v", d)
	}
	cID := Str(mpRegister(other, map[string]any{"recipientId": mpName(t, "c"), "label": "Other phone"}), "id")
	if mpDevice(t, cID) != nil {
		t.Fatal("the admin's mobile_push.status shows another user's device")
	}
	if d := mpDevices(other); len(d) != 1 || Str(d[0], "id") != cID {
		t.Fatalf("the other user's mobile_push.status devices = %v, want only %s", d, cID)
	}
	mpWantFail(t, "mobile_push.device_update", map[string]any{"id": cID, "label": "x"}, false, "404")
	mpWantFail(t, "mobile_push.device_test", map[string]any{"id": cID}, false, "404")
	mpWantFail(t, "mobile_push.device_delete", map[string]any{"id": cID}, true, "404")
	mpWantFail(other, "mobile_push.device_delete", map[string]any{"id": aID}, true, "404")
	if mpDevice(t, aID) == nil || mpDevice(other, cID) == nil {
		t.Fatal("a device went after another user's delete")
	}
	mpWantMessage(t, "the other user's mobile_push.device_delete", other.MustConfirm("mobile_push.device_delete", map[string]any{"id": cID}), "Device removed")
}

// mpTestPush checks that the test push reaches the relay with the
// recipient, synchronously, and that a relay failing it gives 502.
func (run *mpRun) mpTestPush(t *T, aID string) {
	t.Helper()
	mpWantMessage(t, "mobile_push.device_test", t.Must("mobile_push.device_test", map[string]any{"id": aID}), "Test notification queued")
	recipient := `"recipientId":"` + mpName(t, "a") + `"`
	t.Eventually(10*time.Second, "the test push at the relay", func() bool {
		return slices.ContainsFunc(run.relay.lines("POST /v1/test"), func(l string) bool { return strings.Contains(l, recipient) })
	})
	run.relay.set("down", "1")
	mpWantFail(t, "mobile_push.device_test", map[string]any{"id": aID}, false, "502", "relay")
	run.relay.clear("down")
}

// mpDispatch dispatches an auto_heal event for the test's environment.
func (run *mpRun) mpDispatch(t *T, container string) map[string]any {
	t.Helper()
	return t.Must("notification.dispatch", map[string]any{
		"apiKey": run.accessToken, "kind": "auto_heal", "autoHeal": map[string]any{"containerName": container, "containerId": "0123456789ab"},
	})
}

// mpEventPushes checks that an event push reaches only the devices
// subscribed to the event and to its environment, and that a recipient the
// relay reports unknown is dropped.
func (run *mpRun) mpEventPushes(t *T) {
	t.Helper()
	rIn, rOff, rElse := mpName(t, "in"), mpName(t, "noevent"), mpName(t, "elsewhere")
	in := mpRegister(t, map[string]any{"recipientId": rIn, "label": "in", "events": map[string]any{"auto_heal": true}, "environmentIds": []any{run.pushEnv}})
	mpRegister(t, map[string]any{"recipientId": rOff, "label": "no event", "events": map[string]any{"auto_heal": false, "prune_report": true}, "environmentIds": []any{run.pushEnv}})
	mpRegister(t, map[string]any{"recipientId": rElse, "label": "elsewhere", "events": map[string]any{"auto_heal": true}, "environmentIds": []any{t.EnvID()}})
	healed := mpName(t, "healed")
	if d := run.mpDispatch(t, healed); Str(d, "delivered") == "" || Str(d, "delivered") == "0" {
		t.Fatalf("notification.dispatch with a subscribed device = %v, want a queued push", d)
	}
	var push string
	t.Eventually(30*time.Second, "the event push at the relay", func() bool {
		i := slices.IndexFunc(run.relay.lines("POST /v1/events"), func(l string) bool { return strings.Contains(l, healed+" was restarted") })
		if i >= 0 {
			push = run.relay.lines("POST /v1/events")[i]
		}
		return i >= 0
	})
	for _, r := range []string{rOff, rElse, mpName(t, "a")} {
		if strings.Contains(push, `"`+r+`"`) {
			t.Fatalf("event push %s reaches %s, which is not subscribed to it", push, r)
		}
	}
	if !strings.Contains(push, `"`+rIn+`"`) {
		t.Fatalf("event push %s does not reach %s", push, rIn)
	}
	run.mpNewEvents(t)
	run.relay.set("unknown", rIn)
	run.mpDispatch(t, healed+"-again")
	t.Eventually(30*time.Second, "the device the relay reported unknown to go", func() bool { return mpDevice(t, Str(in, "id")) == nil })
	run.relay.clear("unknown")
}

// mpNewEvents checks the pushes of the events of Arcane v3.4.0: a device
// registered without events gets a container crash and no deployment, one
// that switched deployment_failed on gets it.
func (run *mpRun) mpNewEvents(t *T) {
	t.Helper()
	rDef, rDeploy := mpName(t, "defaults"), mpName(t, "deploys")
	envs := []any{run.pushEnv}
	def := mpRegister(t, map[string]any{"recipientId": rDef, "label": "defaults", "environmentIds": envs})
	deploy := mpRegister(t, map[string]any{"recipientId": rDeploy, "label": "deploys", "events": map[string]any{"deployment_failed": true}, "environmentIds": envs})
	died, broken := mpName(t, "died"), mpName(t, "broken")
	t.Must("notification.dispatch", map[string]any{"apiKey": run.accessToken, "kind": "container_event", "containerEvent": map[string]any{
		"eventType": "container_died", "containerName": died, "containerId": "0123456789ab", "exitCode": "1",
	}})
	t.Must("notification.dispatch", map[string]any{"apiKey": run.accessToken, "kind": "deployment", "deployment": map[string]any{
		"project": broken, "source": "CI", "elapsed": "1s", "failure": "health check failed",
	}})
	for _, c := range []struct{ marker, in, out string }{{died, rDef, rDeploy}, {broken, rDeploy, rDef}} {
		t.Eventually(30*time.Second, "the push of "+c.marker+" at the relay", func() bool {
			return slices.ContainsFunc(run.relay.lines("POST /v1/events"), func(l string) bool {
				return strings.Contains(l, c.marker) && strings.Contains(l, `"`+c.in+`"`)
			})
		})
		if slices.ContainsFunc(run.relay.lines("POST /v1/events"), func(l string) bool {
			return strings.Contains(l, c.marker) && strings.Contains(l, `"`+c.out+`"`)
		}) {
			t.Fatalf("the push of %s reaches %s, which did not subscribe to it", c.marker, c.out)
		}
	}
	t.MustConfirm("mobile_push.device_delete", map[string]any{"id": Str(def, "id")})
	t.MustConfirm("mobile_push.device_delete", map[string]any{"id": Str(deploy, "id")})
}

// mpDelete checks the delete: refused without confirm, with the note, then
// only the record goes (no relay call).
func (run *mpRun) mpDelete(t *T, bID string) {
	t.Helper()
	msg := t.MustFail("mobile_push.device_delete", map[string]any{"id": bID}, false)
	if !strings.Contains(msg, "Only Arcane's record of the device goes") {
		t.Fatalf("mobile_push.device_delete without confirm = %q, want the confirmation note", msg)
	}
	deletes := run.relay.count("DELETE ")
	mpWantMessage(t, "mobile_push.device_delete", t.MustConfirm("mobile_push.device_delete", map[string]any{"id": bID}), "Device removed")
	if mpDevice(t, bID) != nil {
		t.Fatal("device b still listed after its delete")
	}
	if n := run.relay.count("DELETE "); n != deletes {
		t.Fatalf("the relay got %d DELETE requests during a device delete", n-deletes)
	}
	mpWantFail(t, "mobile_push.device_delete", map[string]any{"id": bID}, true, "404")
	mpWantFail(t, "mobile_push.device_test", map[string]any{"id": bID}, false, "404")
}

// mpRefusedRevocation turns push off with a relay that refuses the
// revocation: devices and channel stay, updates and deletes work, the rest
// is 403, and enabling again reuses the channel. It deletes device a and
// returns the ID of a device that survived.
func (run *mpRun) mpRefusedRevocation(t *T, aID string) string {
	t.Helper()
	dID := Str(mpRegister(t, map[string]any{"recipientId": mpName(t, "d"), "label": "d", "events": map[string]any{"auto_heal": true}}), "id")
	run.relay.set("refuse", "1")
	mpSetEnabled(t, run.relay, false)
	mpWantFail(t, "mobile_push.pairing_token_create", nil, false, "403", "disabled")
	mpWantFail(t, "mobile_push.device_register", map[string]any{"recipientId": mpName(t, "off2"), "label": "off"}, false, "403", "disabled")
	mpWantFail(t, "mobile_push.device_test", map[string]any{"id": dID}, false, "403", "disabled")
	mpWantDevice(t, "device_update with push off", t.Must("mobile_push.device_update", map[string]any{"id": dID, "label": "while off"}),
		"while off", `{"auto_heal":true}`, "[]")
	mpWantMessage(t, "mobile_push.device_delete with push off", t.MustConfirm("mobile_push.device_delete", map[string]any{"id": aID}), "Device removed")
	if mpDevice(t, aID) != nil || mpDevice(t, dID) == nil {
		t.Fatalf("devices after a refused revocation = %v, want %s kept and %s deleted", mpDevices(t), dID, aID)
	}
	run.relay.clear("refuse")
	channels := run.relay.count("POST /v1/channels")
	mpSetEnabled(t, run.relay, true)
	mpWantToken(t, t.Must("mobile_push.pairing_token_create", nil))
	if n := run.relay.count("POST /v1/channels"); n != channels {
		t.Fatalf("re-enabling after a refused revocation registered %d new channels, want the stored one reused", n-channels)
	}
	return dID
}

// mpAcceptedRevocation turns push off with a relay that accepts: every
// device goes and the channel is forgotten (enabling again registers a new
// one). Push is off at the end.
func (run *mpRun) mpAcceptedRevocation(t *T, dID string) {
	t.Helper()
	mpSetEnabled(t, run.relay, false)
	t.Eventually(30*time.Second, "the devices to go after the revocation", func() bool { return mpDevice(t, dID) == nil })
	mpWantFail(t, "mobile_push.device_update", map[string]any{"id": dID, "label": "gone"}, false, "404")
	channels := run.relay.count("POST /v1/channels")
	mpSetEnabled(t, run.relay, true)
	if n := run.relay.count("POST /v1/channels"); n != channels+1 {
		t.Fatalf("re-enabling after a revocation registered %d channels, want 1", n-channels)
	}
	mpSetEnabled(t, run.relay, false)
}

// TestMobilePushV3 drives every mobile_push action against the fake relay:
// the refusals while push is off, the channel and pairing tokens, device
// registration (defaults, trim, upsert, the 409 of a recipient another user
// holds, the schema's limits), partial updates, the test push and a relay
// failure, event pushes through the outbox (who receives them, and the relay
// pruning an unknown recipient), the delete and its confirmation, and what
// turning push off does to devices and the channel when the relay refuses
// and when it accepts the revocation.
func TestMobilePushV3(t *testing.T) {
	run := mpSetup(t)
	EachSurface(t, func(t *T) {
		mpOff(t)
		run.mpPairing(t)
		aID, bID, a := mpRegistration(t)
		run.mpUpdates(t, aID, a)
		mpOtherUser(t, aID)
		run.mpTestPush(t, aID)
		run.mpEventPushes(t)
		run.mpDelete(t, bID)
		dID := run.mpRefusedRevocation(t, aID)
		run.mpAcceptedRevocation(t, dID)
	})
}
