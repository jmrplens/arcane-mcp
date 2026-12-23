// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Scenarios of the variable providers (variable.provider_*, Arcane v3.4.0).
// Arcane reads a provider from the manager's process and refuses loopback
// addresses, so the HTTP source is a busybox container of the scenario's
// own on the estate's primary daemon, which the managers reach as
// http://docker:<port> (vpStart). The container kind runs busybox on that
// daemon.
//
// A provider that Arcane could not read blocks every project and stack
// deploy of the environments in its scope, other scenarios' included, so a
// scenario leaves one unreadable only for the refused deploy it asserts:
// TestVariableProviderV3 twice on manager b, repairing it at once, and
// TestVariableProviderV3_Stack on manager a's Swarm environment, from its
// broken update until it deletes the provider. That one waits for the push
// in between (seconds, at most the 60 s of vpWaitSynced), so it must not run
// beside other scenarios that deploy to the Swarm environment.
//
// Providers are named mcpe2e-varprov-<run>-<surface>-<label>, every variable
// starts with the prefix vpPrefix and every one is deleted by the scenario
// or a Cleanup. Every secret value is made up.

// vpName names a provider or project of this file's scenarios.
func vpName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-varprov-%s-%s-%s", runID, t.Surface[:3], label)
}

// vpPrefix is the keyPrefix of this run and surface's providers.
func vpPrefix(t *T) string {
	return strings.ToUpper(fmt.Sprintf("mcpe2e_varprov_%s_%s_", runID, t.Surface[:3]))
}

// vpSourceScript answers one HTTP request on stdin and stdout (nc -e, so it
// reads the request's headers itself, the credentials among them). It logs
// each request to hits.log and serves, under any base path:
// GET /v1/secrets (the file secrets.json, for the bearer token in the file
// token), POST /v1/auth/approle/login and GET /v1/kv/data/apps/web (Vault's
// AppRole login and KV v2 read) and GET /moved (a redirect to another host).
// The file fail makes every answer a 500.
const vpSourceScript = `#!/bin/sh
cr=$(printf '\r')
read -r method target _
auth=""; vault=""; len=0
while IFS= read -r line; do
  line=${line%"$cr"}
  [ -z "$line" ] && break
  value=${line#*: }
  case "$(printf '%s' "${line%%:*}" | tr 'A-Z' 'a-z')" in
    authorization) auth=$value ;;
    x-vault-token) vault=$value ;;
    content-length) len=$value ;;
  esac
done
body=""
[ "$len" -gt 0 ] 2>/dev/null && body=$(head -c "$len")
printf '%s %s auth=[%s] vault=[%s] %s\n' "$method" "$target" "$auth" "$vault" "$body" >> /www/hits.log
answer() {
  printf 'HTTP/1.1 %s\r\nContent-Type: application/json\r\nConnection: close\r\n\r\n%s' "$1" "$2"
}
if [ -f /www/fail ]; then answer "500 Internal Server Error" '{}'; exit 0; fi
case "$method $target" in
  "GET "*/v1/secrets)
    if [ "$auth" = "Bearer $(cat /www/token)" ]; then answer "200 OK" "$(cat /www/secrets.json)"
    else answer "401 Unauthorized" '{}'; fi ;;
  "POST "*/v1/auth/approle/login)
    # Arcane writes the two fields in any order.
    case "$body" in
      *vp-role-id*vp-secret-id* | *vp-secret-id*vp-role-id*) answer "200 OK" '{"auth":{"client_token":"vp-login-token","lease_duration":3600}}' ;;
      *) answer "400 Bad Request" '{}' ;;
    esac ;;
  "GET "*/v1/kv/data/apps/web)
    if [ "$vault" = "vp-login-token" ]; then answer "200 OK" '{"data":{"data":{"API_TOKEN":"vp-kv-value"}}}'
    else answer "403 Forbidden" '{}'; fi ;;
  "GET /moved") printf 'HTTP/1.1 302 Found\r\nLocation: http://mirror.example.com/v1/secrets\r\nConnection: close\r\n\r\n' ;;
  *) answer "404 Not Found" '{}' ;;
esac
`

// vpToken is the made-up bearer token the source of TestVariableProviderV3
// asks for.
const vpToken = "vp-bearer-token-5d1c"

// vpSource is the scenario's HTTP secret source.
type vpSource struct{ *identityWeb }

// vpStart starts the source on a free port and waits until it listens.
func vpStart(t *T) vpSource {
	t.Helper()
	w := identityStartHelper(t, "varprov-src", "",
		"mkdir -p /www; while [ ! -x /www/source.sh ]; do sleep 0.2; done; exec nc -lk -p 8080 -e /www/source.sh")
	w.Put("source.sh", []byte(vpSourceScript), true)
	t.Eventually(15*time.Second, "the secret source to listen", func() bool {
		return strings.Contains(w.Exec("netstat -ltn 2>/dev/null; true"), ":8080")
	})
	return vpSource{w}
}

// hits is the number of requests the source logged that contain part.
func (s vpSource) hits(part string) int {
	n := 0
	for l := range strings.SplitSeq(s.Read("hits.log"), "\n") {
		if strings.Contains(l, part) {
			n++
		}
	}
	return n
}

// serve makes the source answer vpToken with a document whose DB_PASSWORD
// is password: text, a number and a boolean become variables, 1ST only
// because the key prefix makes it a name, bad-key is skipped and counted,
// and an object, a list and null are no values.
func (s vpSource) serve(password string) {
	s.t.Helper()
	s.Put("token", []byte(vpToken), false)
	s.PutJSON("secrets.json", map[string]any{
		"DB_PASSWORD": password, "PORT": 5432, "FEATURE": true, "1ST": "digit", "bad-key": "x",
		"NESTED": map[string]any{"A": "b"}, "LIST": []any{1}, "GONE": nil,
	})
}

// vpDrop deletes the provider id at the end of the scenario. The scenario
// deletes its providers itself, so a 404 is not logged.
func vpDrop(t *T, id string) {
	params := map[string]any{"id": id}
	t.T.Cleanup(func() {
		res, err := t.caller.Call(context.Background(), "variable.provider_delete", params, true)
		switch {
		case err != nil:
			t.Logf("cleanup variable.provider_delete(%s): %v", id, err)
		case !res.IsError:
			ledger.cleanup(t, "variable.provider_delete", t.Surface)
		case !strings.Contains(res.Text, "provider not found"):
			t.Logf("cleanup variable.provider_delete(%s) failed: %s", id, res.Text)
		}
	})
}

// vpNoSecret fails when an answer's text holds one of the secrets.
func vpNoSecret(t *T, what, text string, secrets ...string) {
	t.Helper()
	for _, s := range secrets {
		if strings.Contains(text, s) {
			t.Fatalf("%s returns the secret %q: %s", what, s, text)
		}
	}
}

// vpCreate saves a provider, deletes it in a Cleanup and returns it.
func vpCreate(t *T, params map[string]any, secrets ...string) map[string]any {
	t.Helper()
	res := t.MustResult("variable.provider_create", params, false)
	vpNoSecret(t, "variable.provider_create", res.Text+coreRaw(res.Data), secrets...)
	p, _ := res.Data["provider"].(map[string]any)
	id := Str(p, "id")
	if id == "" {
		t.Fatalf("variable.provider_create = %s", coreRaw(res.Data))
	}
	vpDrop(t, id)
	vrCheckStatuses(t, "variable.provider_create syncResults", vrStatuses(res.Data["syncResults"]))
	return p
}

// vpUpdate changes a provider, with confirm unless only its name is sent or
// injectIntoContainers turned on, and returns it.
func vpUpdate(t *T, params map[string]any) map[string]any {
	t.Helper()
	confirm := params["injectIntoContainers"] == false
	for k := range params {
		confirm = confirm || !slices.Contains([]string{"id", "name", "injectIntoContainers"}, k)
	}
	res := t.MustResult("variable.provider_update", params, confirm)
	p, _ := res.Data["provider"].(map[string]any)
	if Str(p, "id") != params["id"] {
		t.Fatalf("variable.provider_update(%v) = %s", params, coreRaw(res.Data))
	}
	vrCheckStatuses(t, "variable.provider_update syncResults", vrStatuses(res.Data["syncResults"]))
	return p
}

// vpGet reads a provider.
func vpGet(t *T, id string) map[string]any {
	t.Helper()
	return t.Must("variable.provider_get", map[string]any{"id": id})
}

// vpWant checks fields of a provider (or of a test's answer), each as Str
// reads it.
func vpWant(t *T, what string, p map[string]any, want map[string]string) {
	t.Helper()
	for k, v := range want {
		if got := Str(p, k); got != v {
			t.Fatalf("%s: %s = %q, want %q in %s", what, k, got, v, coreRaw(p))
		}
	}
}

// vpFetchedAt is the time of the provider's last successful read.
func vpFetchedAt(t *T, p map[string]any) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339Nano, Str(p, "lastFetchedAt"))
	if err != nil {
		t.Fatalf("lastFetchedAt of %s: %v", coreRaw(p), err)
	}
	return at
}

// vpKeys is the JSON list of names under the scenario's prefix.
func vpKeys(t *T, names ...string) string {
	full := make([]string, len(names))
	for i, n := range names {
		full[i] = vpPrefix(t) + n
	}
	return coreRaw(full)
}

// vpTestFails runs variable.provider_test on settings whose source cannot
// be read: the call succeeds with success false and the reason.
func vpTestFails(t *T, params map[string]any, want string) {
	t.Helper()
	got := t.Must("variable.provider_test", params)
	if Str(got, "success") != "false" || !strings.Contains(Str(got, "error"), want) || Str(got, "keyCount") != "0" {
		t.Fatalf("variable.provider_test(%v) = %s, want success false and %q", params, coreRaw(got), want)
	}
}

// vpProject is a project whose one service prints KEY as Compose
// substitutes it and as its own environment holds it.
type vpProject struct {
	t        *T
	id, name string
}

func vpNewProject(t *T, label, key string) vpProject {
	t.Helper()
	pullTestImage(t)
	name := vpName(t, label)
	compose := "services:\n  web:\n    image: " + testImage + "\n    command: [\"sh\", \"-c\", \"echo sub-${" + key + ":-unset} inj-[$$" + key +
		"]; trap 'exit 0' TERM; while true; do sleep 1; done\"]\n"
	p := vpProject{t: t, id: Str(projCreate(t, name, compose, "", nil, nil), "id"), name: name}
	t.Cleanup("project.lifecycle", map[string]any{"action": "down", "projectId": p.id})
	return p
}

// deploy brings the project up and waits for the value it prints.
func (p vpProject) deploy(value, injected string) {
	p.t.Helper()
	p.t.Must("project.deploy", map[string]any{"action": "up", "projectId": p.id})
	projWaitLogs(p.t, p.id, "sub-"+value+" inj-["+injected+"]")
}

// vpCheckEnvFile checks an Arcane process's .env.global, read in a one-shot
// container of the primary daemon: it defines the keys of defined, none of
// absent, and holds none of those values. With written, the file must exist
// and start with the header Arcane writes (variable/service.go
// WriteLocalEnvFile), which proves the bind reaches the real file when
// defined is empty.
func vpCheckEnvFile(t *T, service string, written bool, defined, absent []string) {
	t.Helper()
	var b strings.Builder
	b.WriteString("f=/p/.env.global; touch /tmp/none; ")
	if written {
		b.WriteString("head -n 1 $f | grep -qx '# Global Environment Variables' || { echo no header; exit 6; }; ")
	} else {
		b.WriteString("[ -f $f ] || f=/tmp/none; ")
	}
	for _, d := range defined {
		fmt.Fprintf(&b, "grep -q '^%s=' $f || { echo missing %s; exit 4; }; ", d, d)
	}
	for _, a := range absent {
		fmt.Fprintf(&b, "if grep -q '%s' $f; then echo holds %s; exit 5; fi; ", a, a)
	}
	b.WriteString("echo checked")
	code, out := pbRunOnce(t, fmt.Sprintf("%s-env%d", vpName(t, service), pbSeq.Add(1)),
		map[string]any{"binds": []any{pbProjectsRoot + "/" + service + ":/p:ro"}}, b.String())
	if code != "0" || !strings.Contains(out, "checked") {
		t.Fatalf(".env.global of %s: exit %s: %s", service, code, out)
	}
}

// TestVariableProviderV3 drives a provider of the generic-http-json preset
// on manager b from presets to delete: validate, test, the refusals, what a
// project gets (substitution, then injection), an explicit variable winning,
// .env.global never holding the value, refresh with its 503, the
// credentials a new baseUrl drops and the deploy refused meanwhile, disable
// and enable, a source that was down and is back, and the confirmations.
func TestVariableProviderV3(t *testing.T) {
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		src := vpStart(t)
		src.serve("vp-first-value")
		inputs := map[string]any{"baseUrl": src.Base, "endpoint": "/v1/secrets"}
		creds := map[string]any{"token": vpToken}
		key := vpPrefix(t) + "DB_PASSWORD"

		vpCheckDefinitions(t)
		vpCheckTest(t, src, inputs, creds)
		vpCheckCreateRefusals(t, inputs)

		name := vpName(t, "http")
		p := vpCreate(t, map[string]any{
			"name": " " + name + " ", "presetId": "generic-http-json", "inputs": inputs, "credentials": creds,
			"keyPrefix": vpPrefix(t), "environmentIds": []any{"0"},
		}, vpToken, "vp-first-value")
		id := Str(p, "id")
		saved := map[string]string{
			"name": name, "kind": "http", "presetId": "generic-http-json", "credentialKeys": `["token"]`, "keyPrefix": vpPrefix(t),
			"environmentIds": `["0"]`, "allEnvironments": "false", "injectIntoContainers": "false", "enabled": "true", "lastError": "",
			"lastKeyCount": "4", "lastSkippedKeyCount": "1", "inputs.baseUrl": src.Base, "definition.id": "generic-http-json",
		}
		vpWant(t, "variable.provider_create", p, saved)
		vpWant(t, "variable.provider_get", vpGet(t, id), saved)
		list := t.MustResult("variable.provider_list", nil, false)
		vpNoSecret(t, "variable.provider_list", list.Text+coreRaw(list.Data), vpToken, "vp-first-value")
		vpWant(t, "variable.provider_list", FindItem(Items(list.Data), "id", id), saved)
		vrWantFail(t, "variable.provider_get", map[string]any{"id": "00000000-0000-4000-8000-000000000000"}, false, "404", "provider not found")
		vrWantFail(t, "variable.provider_create", map[string]any{
			"name": name, "presetId": "generic-http-json", "inputs": inputs, "environmentIds": []any{"0"}, "enabled": false,
		}, false, "409", "a provider with this name already exists")

		proj := vpNewProject(t, "proj", key)
		proj.deploy("vp-first-value", "")
		vpCheckPrecedence(t, proj, key)
		vpCheckRefresh(t, src, proj, id)
		vpCheckUpdate(t, src, proj, id, creds)
		vpCheckOutage(t, src, proj, id)
		vpCheckInject(t, proj, id, key)
		vpCheckDelete(t, id)
		proj.deploy("unset", "")
	})
}

// vpCheckDefinitions checks the presets Arcane ships, that the source of
// one validates to the same definition, and what validate refuses.
func vpCheckDefinitions(t *T) {
	t.Helper()
	presets := map[string]map[string]any{}
	for _, it := range Items(t.Must("variable.provider_presets", nil)) {
		presets[Str(it, "definition.id")] = it
	}
	for id, kind := range map[string]string{
		"vault-kv2": "http", "infisical": "http", "doppler": "http", "onepassword-connect": "http",
		"generic-http-json": "http", "generic-container": "container",
	} {
		if got := Str(presets[id], "definition.kind"); got != kind {
			t.Fatalf("variable.provider_presets: kind of %s = %q, want %q", id, got, kind)
		}
	}
	valid := t.Must("variable.provider_validate", map[string]any{"definition": Str(presets["vault-kv2"], "source")})
	vpWant(t, "variable.provider_validate", valid, map[string]string{"id": "vault-kv2", "kind": "http", "pathRequired": "true", "version": "1"})
	const head = "version: 1\nid: x\nname: X\nkind: "
	for _, c := range []struct{ definition, want string }{
		{"just text", "definition must be a YAML mapping"},
		{head + "http\ninputs:\n  baseUrl: URL\n", "http definitions need a fetch step"},
		{head + "http\nfetch:\n  path: /a\n", "baseUrl"},
		{head + "http\nsurprise: true\n", "invalid definition"},
		{head + "container\nimage: busybox:1.37\ninputs:\n  token: A\ncredentials:\n  token: B\n", "declared as both an input and a credential"},
		{head + "http\ninputs:\n  baseUrl: URL\nfetch:\n  path: /a\n  method: DELETE\n", "fetch.method must be one of GET, POST, PUT"},
	} {
		vrWantFail(t, "variable.provider_validate", map[string]any{"definition": c.definition}, false, "400", c.want)
	}
}

// vpCheckTest tries settings that are not saved: what they yield, the reads
// that fail, with success false, and the settings refused with 400.
func vpCheckTest(t *T, src vpSource, inputs, creds map[string]any) {
	t.Helper()
	with := func(baseURL, endpoint string, credentials map[string]any) map[string]any {
		return map[string]any{
			"presetId": "generic-http-json", "inputs": map[string]any{"baseUrl": baseURL, "endpoint": endpoint},
			"credentials": credentials, "keyPrefix": vpPrefix(t),
		}
	}
	res := t.MustResult("variable.provider_test", with(src.Base, "/v1/secrets", creds), false)
	vpNoSecret(t, "variable.provider_test", res.Text+coreRaw(res.Data), "vp-first-value", vpToken)
	vpWant(t, "variable.provider_test", res.Data, map[string]string{"success": "true", "error": "", "keyCount": "4", "skippedKeyCount": "1"})
	for _, n := range []string{"DB_PASSWORD", "PORT", "FEATURE", "1ST"} {
		if !strings.Contains(Str(res.Data, "keys"), `"`+vpPrefix(t)+n+`"`) {
			t.Fatalf("variable.provider_test keys = %s, want %s", Str(res.Data, "keys"), vpPrefix(t)+n)
		}
	}
	// Without the prefix 1ST is no variable name either.
	bare := t.Must("variable.provider_test", map[string]any{"presetId": "generic-http-json", "inputs": inputs, "credentials": creds})
	vpWant(t, "variable.provider_test without prefix", bare, map[string]string{"success": "true", "keyCount": "3", "skippedKeyCount": "2"})

	vpTestFails(t, with(src.Base, "/v1/secrets", map[string]any{"token": "vp-wrong"}), "returned HTTP 401")
	vpTestFails(t, with(src.Base, "/moved", creds), "redirect to a different host is not allowed")
	vpTestFails(t, with("http://127.0.0.1:3552", "/", creds), "not allowed: blocked IP address")
	vpTestFails(t, with("http://169.254.169.254", "/", creds), "not allowed: blocked IP address")
	vpTestFails(t, with("http://localhost:3552", "/", creds), "not allowed: blocked hostname")
	vpTestFails(t, with("ftp://docker", "/", creds), "unsupported scheme")

	for want, params := range map[string]map[string]any{
		"a presetId or definition is required": {"inputs": inputs},
		"unknown preset":                       {"presetId": "no-such-preset", "inputs": inputs},
		"is required":                          {"presetId": "generic-http-json"},
		"unknown input":                        {"presetId": "generic-http-json", "inputs": map[string]any{"baseUrl": src.Base, "mount": "kv"}},
		"unknown credential":                   {"presetId": "generic-http-json", "inputs": inputs, "credentials": map[string]any{"password": "vp-x"}},
		"invalid key prefix":                   {"presetId": "generic-http-json", "inputs": inputs, "credentials": creds, "keyPrefix": "a-"},
	} {
		vrWantFail(t, "variable.provider_test", params, false, "400", want)
	}
}

// vpCheckCreateRefusals checks what a create refuses beyond the settings
// vpCheckTest covers: the name and the scope.
func vpCheckCreateRefusals(t *T, inputs map[string]any) {
	t.Helper()
	with := func(more map[string]any) map[string]any {
		params := map[string]any{"presetId": "generic-http-json", "inputs": inputs, "enabled": false}
		maps.Copy(params, more)
		return params
	}
	vrWantFail(t, "variable.provider_create", with(map[string]any{"environmentIds": []any{"0"}}), false, "400", "name is required")
	vrWantFail(t, "variable.provider_create", with(map[string]any{"name": vpName(t, "bad")}), false, "400", "at least one environment is required")
	vrWantFail(t, "variable.provider_create", with(map[string]any{"name": vpName(t, "bad"), "environmentIds": []any{"no-such-env"}}), false,
		"400", "one or more environments do not exist")
}

// vpCheckPrecedence checks that a global variable, here an injected secret,
// wins over the provider's one of the same key, that variable.list shows the first and never the
// second, and that neither reaches .env.global: since Arcane v3.4.2 (#5573)
// a secret global variable is kept in memory like a provider's value
// (v3.4.1 wrote the secret's key and value to .env.global).
func vpCheckPrecedence(t *T, proj vpProject, key string) {
	t.Helper()
	if FindItem(Items(t.Must("variable.list", nil)), "key", key) != nil {
		t.Fatalf("variable.list lists %s, which a provider gives", key)
	}
	vpCheckEnvFile(t, "arcane-b", false, nil, []string{key, "vp-first-value"})
	id := vrCreate(t, map[string]any{
		"key": key, "value": "explicit", "isSecret": true, "environmentIds": []any{"0"}, "injectIntoContainers": true,
	}, "", true, `["0"]`, true)
	proj.deploy("explicit", "explicit")
	// Arcane creates no .env.global for in-memory variables alone
	// (variable/service.go WriteLocalEnvFile returns when the file is missing
	// and no variable goes to disk), so a fresh manager b has none: a plain
	// global variable makes it write the file, and the check reads the real
	// one and not a missing one.
	plain := vpPrefix(t) + "PLAIN"
	plainID := vrCreate(t, map[string]any{"key": plain, "value": "vp-plain", "environmentIds": []any{"0"}},
		"vp-plain", false, `["0"]`, false)
	vpCheckEnvFile(t, "arcane-b", true, []string{plain}, []string{key, "vp-first-value", "explicit"})
	t.MustConfirm("variable.delete", map[string]any{"id": plainID})
	t.MustConfirm("variable.delete", map[string]any{"id": id})
	proj.deploy("vp-first-value", "")
}

// vpCheckRefresh changes the source: the new value arrives with a refresh,
// not with a sync, and a refresh that fails answers 503, records lastError and leaves the
// last values in use.
func vpCheckRefresh(t *T, src vpSource, proj vpProject, id string) {
	t.Helper()
	before := vpFetchedAt(t, vpGet(t, id))
	src.serve("vp-second-value")
	// variable.sync pushes the values Arcane holds and reads no source.
	reads := src.hits("/v1/secrets")
	t.Must("variable.sync", nil)
	if n := src.hits("/v1/secrets"); n != reads {
		t.Fatalf("variable.sync read the source: %d requests, then %d", reads, n)
	}
	res := t.MustResult("variable.provider_refresh", map[string]any{"id": id}, false)
	vpNoSecret(t, "variable.provider_refresh", res.Text+coreRaw(res.Data), vpToken, "vp-second-value")
	p, _ := res.Data["provider"].(map[string]any)
	if !vpFetchedAt(t, p).After(before) {
		t.Fatalf("variable.provider_refresh lastFetchedAt = %s, want after %s", Str(p, "lastFetchedAt"), before)
	}
	vrCheckStatuses(t, "variable.provider_refresh syncResults", vrStatuses(res.Data["syncResults"]))
	proj.deploy("vp-second-value", "")

	src.Put("fail", nil, false)
	vrWantFail(t, "variable.provider_refresh", map[string]any{"id": id}, false, "503", "failed to refresh provider", "returned HTTP 500")
	broken := vpGet(t, id)
	vpWant(t, "provider after a failed refresh", broken, map[string]string{"lastKeyCount": "4", "lastFetchedAt": Str(p, "lastFetchedAt")})
	if !strings.Contains(Str(broken, "lastError"), "returned HTTP 500") {
		t.Fatalf("lastError after a failed refresh = %q", Str(broken, "lastError"))
	}
	t.MustConfirm("project.deploy", map[string]any{"action": "redeploy", "projectId": proj.id})
	projWaitLogs(t, proj.id, "sub-vp-second-value")
	src.Exec("rm -f /www/fail")
	t.Must("variable.provider_refresh", map[string]any{"id": id})
	vpWant(t, "provider after the repair", vpGet(t, id), map[string]string{"lastError": ""})
	vrWantFail(t, "variable.provider_refresh", map[string]any{"id": "00000000-0000-4000-8000-000000000000"}, false, "404", "provider not found")
}

// vpCheckUpdate checks the confirmation, a rename that reads nothing, the
// credentials a new baseUrl drops, with the deploy refused while Arcane has
// no values, and that disabling takes the values away and enabling brings
// back the last ones read until a refresh.
func vpCheckUpdate(t *T, src vpSource, proj vpProject, id string, creds map[string]any) {
	t.Helper()
	vrWantFail(t, "variable.provider_update", map[string]any{"id": id, "credentials": creds}, false,
		"destructive when", "Stored credentials cannot be read back")
	vrWantFail(t, "variable.provider_update", map[string]any{"id": id, "enabled": false}, false, "destructive when")
	vrWantFail(t, "variable.provider_update", map[string]any{"id": id, "name": "  "}, false, "400", "name is required")
	fetched, reads := Str(vpGet(t, id), "lastFetchedAt"), src.hits("/v1/secrets")
	renamed := vpUpdate(t, map[string]any{"id": id, "name": vpName(t, "renamed")})
	vpWant(t, "a renamed provider", renamed, map[string]string{"name": vpName(t, "renamed"), "lastFetchedAt": fetched, "credentialKeys": `["token"]`})
	if n := src.hits("/v1/secrets"); n != reads {
		t.Fatalf("a rename read the source: %d requests, then %d", reads, n)
	}

	// The token of this preset is optional, so dropping it is no 400. The
	// source then refuses the read, and deploys in scope are refused.
	alt := map[string]any{"baseUrl": src.Base + "/alt", "endpoint": "/v1/secrets"}
	dropped := vpUpdate(t, map[string]any{"id": id, "inputs": alt})
	refused := t.MustFail("project.deploy", map[string]any{"action": "up", "projectId": proj.id}, false)
	repaired := vpUpdate(t, map[string]any{"id": id, "credentials": creds})
	vpWant(t, "a provider with a new baseUrl", dropped, map[string]string{"credentialKeys": "[]", "inputs.baseUrl": src.Base + "/alt", "lastKeyCount": "4"})
	if !strings.Contains(Str(dropped, "lastError"), "returned HTTP 401") {
		t.Fatalf("lastError after a new baseUrl = %q, want HTTP 401", Str(dropped, "lastError"))
	}
	if !strings.Contains(refused, "secret provider values are not loaded") || !strings.Contains(refused, vpName(t, "renamed")) {
		t.Fatalf("project.deploy while the provider has no values = %q", refused)
	}
	vpWant(t, "a repaired provider", repaired, map[string]string{"credentialKeys": `["token"]`, "lastError": ""})
	if src.hits("GET /alt/v1/secrets auth=[Bearer "+vpToken+"]") == 0 {
		t.Fatalf("the source never got the credential under the new baseUrl: %s", src.Read("hits.log"))
	}

	off := vpUpdate(t, map[string]any{"id": id, "enabled": false})
	vpWant(t, "a disabled provider", off, map[string]string{"enabled": "false", "credentialKeys": `["token"]`, "lastKeyCount": "4"})
	proj.deploy("unset", "")
	src.serve("vp-third-value")
	reads = src.hits("/v1/secrets")
	vpUpdate(t, map[string]any{"id": id, "enabled": true})
	proj.deploy("vp-second-value", "")
	if n := src.hits("/v1/secrets"); n != reads {
		t.Fatalf("enabling a provider whose values Arcane held read the source: %d requests, then %d", reads, n)
	}
	t.Must("variable.provider_refresh", map[string]any{"id": id})
	proj.deploy("vp-third-value", "")
}

// vpCheckOutage saves the provider while its source is down and then brings
// the source back: neither an update without changes nor a sync reads it
// (Arcane keeps the failure for 2 minutes), so deploys stay refused, and a
// refresh lifts the refusal. The path is not used by the preset, so a new
// one only makes Arcane read the source again.
func vpCheckOutage(t *T, src vpSource, proj vpProject, id string) {
	t.Helper()
	src.serve("vp-fourth-value")
	src.Put("fail", nil, false)
	down := vpUpdate(t, map[string]any{"id": id, "path": "apps/web"})
	src.Exec("rm -f /www/fail")
	reads := src.hits("/v1/secrets")
	vpUpdate(t, map[string]any{"id": id, "name": vpName(t, "renamed")})
	t.Must("variable.sync", nil)
	untouched := src.hits("/v1/secrets")
	refused := t.MustFail("project.deploy", map[string]any{"action": "up", "projectId": proj.id}, false)
	t.Must("variable.provider_refresh", map[string]any{"id": id})
	if !strings.Contains(Str(down, "lastError"), "returned HTTP 500") {
		t.Fatalf("lastError of a provider saved while its source is down = %q, want HTTP 500", Str(down, "lastError"))
	}
	if untouched != reads {
		t.Fatalf("an update without changes or a sync read the source just after a failed read: %d requests, then %d", reads, untouched)
	}
	if !strings.Contains(refused, "secret provider values are not loaded") {
		t.Fatalf("project.deploy before the refresh = %q", refused)
	}
	proj.deploy("vp-fourth-value", "")
}

// vpCheckInject turns injectIntoContainers on, which asks for nothing: the
// service gets the variable in its environment, and container.get names it
// in secretEnvKeys and hides its value unless includeSecretValues asks for
// it. Turning it off is refused without confirm, and once
// confirmed the next deploy takes the variable out of the environment.
func vpCheckInject(t *T, proj vpProject, id, key string) {
	t.Helper()
	vpWant(t, "an injecting provider", vpUpdate(t, map[string]any{"id": id, "injectIntoContainers": true}), map[string]string{"injectIntoContainers": "true"})
	proj.deploy("vp-fourth-value", "vp-fourth-value")
	items := Items(t.Must("container.list", map[string]any{"search": proj.name}))
	if len(items) != 1 {
		t.Fatalf("container.list search %s = %s, want one container", proj.name, coreRaw(items))
	}
	c := t.Must("container.get", map[string]any{"containerId": Str(items[0], "id")})
	if !strings.Contains(Str(c, "secretEnvKeys"), `"`+key+`"`) {
		t.Fatalf("container.get secretEnvKeys = %s, want %s", Str(c, "secretEnvKeys"), key)
	}
	wantEnv(t, "container.get", c, key+"="+toolutil.HiddenSecretValue)
	wantEnv(t, "container.get includeSecretValues",
		t.Must("container.get", map[string]any{"containerId": Str(items[0], "id"), "includeSecretValues": true}), key+"=vp-fourth-value")
	off := map[string]any{"id": id, "injectIntoContainers": false}
	vrWantFail(t, "variable.provider_update", off, false, "is destructive when injectIntoContainers is false, as in this call", "Nothing was done")
	if got := Str(vpGet(t, id), "injectIntoContainers"); got != "true" {
		t.Fatalf("injectIntoContainers after a refused update = %q, want true", got)
	}
	vpWant(t, "a provider that no longer injects", vpUpdate(t, off), map[string]string{"injectIntoContainers": "false"})
	proj.deploy("vp-fourth-value", "")
}

// vpCheckDelete deletes a provider: refused without confirm, the answer
// holds syncResults only, and a second delete is a 404.
func vpCheckDelete(t *T, id string) {
	t.Helper()
	if msg := t.MustFail("variable.provider_delete", map[string]any{"id": id}, false); !strings.Contains(strings.ToLower(msg), "confirm") {
		t.Fatalf("variable.provider_delete without confirm = %q, want a confirmation refusal", msg)
	}
	res := t.MustConfirm("variable.provider_delete", map[string]any{"id": id})
	if _, has := res["provider"]; has {
		t.Fatalf("variable.provider_delete answers a provider: %s", coreRaw(res))
	}
	vrCheckStatuses(t, "variable.provider_delete syncResults", vrStatuses(res["syncResults"]))
	if FindItem(Items(t.Must("variable.provider_list", nil)), "id", id) != nil {
		t.Fatalf("provider %s still listed after delete", id)
	}
	vrWantFail(t, "variable.provider_delete", map[string]any{"id": id}, true, "404", "provider not found")
}

// TestVariableProviderV3_AppRole drives the vault-kv2 preset with its login
// step, on a provider saved disabled, which Arcane does not read and which
// gives no values: the path and the credentials its inputs ask for, the two
// requests, the saved settings a test overrides without storing, the
// credentials kept and refused on update, and a refresh that reads it all
// the same.
func TestVariableProviderV3_AppRole(t *testing.T) {
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		src := vpStart(t)
		inputs := map[string]any{"baseUrl": src.Base, "mount": "kv", "authMethod": "approle"}
		creds := map[string]any{"roleId": "vp-role-id", "secretId": "vp-secret-id"}
		keys := vpKeys(t, "API_TOKEN")
		settings := func(more map[string]any) map[string]any {
			params := map[string]any{"presetId": "vault-kv2", "inputs": inputs, "credentials": creds, "path": "apps/web", "keyPrefix": vpPrefix(t)}
			maps.Copy(params, more)
			return params
		}
		vrWantFail(t, "variable.provider_test", settings(map[string]any{"path": ""}), false, "400", "path is required")
		vrWantFail(t, "variable.provider_test", settings(map[string]any{"credentials": map[string]any{"roleId": "vp-role-id"}}), false, "400", "Secret ID", "is required")
		vpWant(t, "variable.provider_test approle", t.Must("variable.provider_test", settings(nil)), map[string]string{"success": "true", "keys": keys})
		if src.hits("POST /v1/auth/approle/login") != 1 || src.hits("GET /v1/kv/data/apps/web auth=[] vault=[vp-login-token]") != 1 {
			t.Fatalf("the source got %s, want one login and one read with its token", src.Read("hits.log"))
		}

		p := vpCreate(t, settings(map[string]any{"name": vpName(t, "vault"), "environmentIds": []any{"0"}, "enabled": false}), "vp-secret-id", "vp-role-id")
		id := Str(p, "id")
		vpWant(t, "a provider saved disabled", p, map[string]string{
			"enabled": "false", "lastFetchedAt": "", "lastKeys": "[]", "lastError": "", "credentialKeys": `["roleId","secretId"]`, "path": "apps/web",
		})
		if n := src.hits("GET /v1/kv/data"); n != 1 {
			t.Fatalf("saving a disabled provider read the source: %d reads, want 1", n)
		}

		vpWant(t, "variable.provider_test by id", t.Must("variable.provider_test", map[string]any{"id": id}), map[string]string{"success": "true", "keys": keys})
		vpTestFails(t, map[string]any{"id": id, "path": "apps/other"}, "returned HTTP 404")
		vrWantFail(t, "variable.provider_test", map[string]any{"id": "00000000-0000-4000-8000-000000000000"}, false, "404", "provider not found")
		moved := map[string]any{"baseUrl": src.Base + "/alt", "mount": "kv", "authMethod": "approle"}
		vrWantFail(t, "variable.provider_update", map[string]any{"id": id, "inputs": moved}, true, "400", "is required")
		vrWantFail(t, "variable.provider_update", map[string]any{"id": id, "credentials": map[string]any{"secretId": ""}}, true, "400", "Secret ID", "is required")
		vpWant(t, "a provider after refused updates", vpGet(t, id), map[string]string{
			"inputs.baseUrl": src.Base, "path": "apps/web", "credentialKeys": `["roleId","secretId"]`,
		})

		// One credential sent replaces that one and keeps the other.
		vpWant(t, "a provider with one new credential", vpUpdate(t, map[string]any{"id": id, "credentials": map[string]any{"secretId": "vp-wrong"}}),
			map[string]string{"credentialKeys": `["roleId","secretId"]`, "lastFetchedAt": ""})
		vpTestFails(t, map[string]any{"id": id}, "login failed")
		vpUpdate(t, map[string]any{"id": id, "credentials": map[string]any{"secretId": "vp-secret-id"}})

		refreshed, _ := t.Must("variable.provider_refresh", map[string]any{"id": id})["provider"].(map[string]any)
		vpWant(t, "a refreshed disabled provider", refreshed, map[string]string{"enabled": "false", "lastKeys": keys})
		vpCheckDelete(t, id)
	})
}

// TestVariableProviderV3_Container drives two providers of the container
// kind with the same key on manager b: the output formats and the failures
// of a run, the credential in its environment, the provider scoped to the
// environment winning over the one for all of them, and the token dropped
// when any input changes.
func TestVariableProviderV3_Container(t *testing.T) {
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		pullTestImage(t)
		run := func(command, format string) map[string]any {
			return map[string]any{"image": testImage, "command": command, "format": format}
		}
		preset := func(label, command string, more map[string]any) map[string]any {
			params := map[string]any{
				"presetId": "generic-container", "inputs": run(command, "dotenv"), "keyPrefix": vpPrefix(t),
				"credentials": map[string]any{"token": "vp-" + label + "-token"},
			}
			maps.Copy(params, more)
			return params
		}
		const command = `echo "KEY=${SECRET_TOKEN:-none}"`
		got := t.Must("variable.provider_test", preset("wide", `printf 'KEY=%s\nAT=%s\n' "$SECRET_TOKEN" "$SECRET_PATH"`, map[string]any{"path": "apps/web"}))
		vpWant(t, "variable.provider_test dotenv", got, map[string]string{"success": "true", "keys": vpKeys(t, "AT", "KEY")})
		got = t.Must("variable.provider_test", map[string]any{
			"presetId": "generic-container", "keyPrefix": vpPrefix(t), "inputs": map[string]any{"image": testImage, "command": `echo '{"KEY":"v"}'`},
		})
		vpWant(t, "variable.provider_test json", got, map[string]string{"success": "true", "keys": vpKeys(t, "KEY")})
		vpTestFails(t, map[string]any{"presetId": "generic-container", "inputs": run("exit 3", "json")}, "provider container exited with code 3")
		vpTestFails(t, map[string]any{"presetId": "generic-container", "inputs": run("echo no", "json")}, "container output is not valid JSON")
		vpTestFails(t, map[string]any{"presetId": "generic-container", "inputs": run("echo no", "xml")}, "format must be")

		narrow := vpCreate(t, preset("narrow", command, map[string]any{"name": vpName(t, "narrow"), "environmentIds": []any{"0"}}), "vp-narrow-token")
		wide := vpCreate(t, preset("wide", command, map[string]any{"name": vpName(t, "wide"), "allEnvironments": true}), "vp-wide-token")
		for _, p := range []map[string]any{narrow, wide} {
			vpWant(t, "a container provider", p, map[string]string{"kind": "container", "lastKeys": vpKeys(t, "KEY"), "lastError": "", "credentialKeys": `["token"]`})
		}
		vpWant(t, "a provider for all environments", wide, map[string]string{"allEnvironments": "true", "environmentIds": "[]"})

		proj := vpNewProject(t, "layers", vpPrefix(t)+"KEY")
		proj.deploy("vp-narrow-token", "")
		vpUpdate(t, map[string]any{"id": Str(narrow, "id"), "enabled": false})
		proj.deploy("vp-wide-token", "")

		changed := vpUpdate(t, map[string]any{"id": Str(wide, "id"), "inputs": run(command+" # changed", "dotenv")})
		vpWant(t, "a container provider with a new input", changed, map[string]string{"credentialKeys": "[]", "lastError": ""})
		proj.deploy("none", "")
		for _, p := range []map[string]any{narrow, wide} {
			vpCheckDelete(t, Str(p, "id"))
		}
	})
}

// TestVariableProviderV3_Agent gives a provider with a definition of its own
// to manager a's agent environment: the manager reads the source and pushes
// the value, a project on the agent gets it once the push is recorded as
// synced, the agent's .env.global holds a global variable and never that
// value, and after the delete the next deploy has no value.
func TestVariableProviderV3_Agent(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Agent}, func(t *T) {
		src := vpStart(t)
		src.Put("token", []byte("vp-agent-token"), false)
		src.PutJSON("secrets.json", map[string]any{"list": []any{
			map[string]any{"name": "KEY", "data": map[string]any{"value": "vp-agent-value"}},
			map[string]any{"name": "NO_VALUE"},
		}})
		definition := "version: 1\nid: " + vpName(t, "own") + "\nname: Own source\nkind: http\ninputs:\n  baseUrl: URL\n" +
			"credentials:\n  apiToken:\n    label: Token\n    required: true\n" +
			"fetch:\n  path: /v1/secrets\n  headers:\n    Authorization: \"Bearer {{ .credentials.apiToken }}\"\n" +
			"extract:\n  - from: list\n    list:\n      key: name\n      value: data.value\n"
		key := vpPrefix(t) + "KEY"
		start := time.Now().Add(-2 * time.Second)
		res := t.MustResult("variable.provider_create", map[string]any{
			"name": vpName(t, "agent"), "definition": definition, "inputs": map[string]any{"baseUrl": src.Base},
			"credentials": map[string]any{"apiToken": "vp-agent-token"}, "keyPrefix": vpPrefix(t), "environmentIds": []any{t.EnvID()},
		}, false)
		vpNoSecret(t, "variable.provider_create", res.Text+coreRaw(res.Data), "vp-agent-token", "vp-agent-value")
		p, _ := res.Data["provider"].(map[string]any)
		id := Str(p, "id")
		if id == "" {
			t.Fatalf("variable.provider_create = %s", coreRaw(res.Data))
		}
		vpDrop(t, id)
		vpWant(t, "a provider with a definition of its own", p, map[string]string{
			"presetId": "", "definition.id": vpName(t, "own"), "lastKeys": vpKeys(t, "KEY"), "lastSkippedKeyCount": "0", "lastError": "",
		})
		if FindItem(vrStatuses(res.Data["syncResults"]), "environmentId", t.EnvID()) == nil {
			t.Fatalf("variable.provider_create syncResults lack %s: %s", t.EnvID(), coreRaw(res.Data["syncResults"]))
		}
		vpWaitSynced(t, start)

		proj := vpNewProject(t, "agent-proj", key)
		proj.deploy("vp-agent-value", "")

		// A global variable of the agent makes its Arcane write .env.global,
		// so the check reads the real file and not a missing one.
		plain := vpPrefix(t) + "PLAIN"
		start = time.Now()
		plainID := vrCreate(t, map[string]any{"key": plain, "value": "vp-plain", "environmentIds": []any{t.EnvID()}},
			"vp-plain", false, coreRaw([]string{t.EnvID()}), false)
		vpWaitSynced(t, start)
		vpCheckEnvFile(t, "arcane-agent", true, []string{plain}, []string{key, "vp-agent-value"})
		start = time.Now()
		t.MustConfirm("variable.delete", map[string]any{"id": plainID})
		// Its push must end before the provider's delete, or it could be
		// taken for that one's.
		vpWaitSynced(t, start)

		start = time.Now()
		t.MustConfirm("variable.provider_delete", map[string]any{"id": id})
		vpWaitSynced(t, start)
		proj.deploy("unset", "")
	})
}

// TestVariableProviderV3_Stack gives a container provider to manager a's
// Swarm environment: manager a runs the image on its own Docker, the stack
// deployed there gets the value, and once the provider has none, the next
// stack deploy is refused until the provider is gone, and then gets the
// Compose default.
func TestVariableProviderV3_Stack(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Swarm}, func(t *T) {
		pullTestImage(newT(t.T, t.Surface, Options{Env: Local}))
		swarmPull(t, "mirror.gcr.io/library/busybox", "1.37")
		run := func(command string) map[string]any {
			return map[string]any{"image": testImage, "command": command, "format": "dotenv"}
		}
		start := time.Now()
		id := Str(vpCreate(t, map[string]any{
			"name": vpName(t, "stack"), "presetId": "generic-container", "inputs": run(`echo "KEY=$SECRET_TOKEN"`),
			"credentials": map[string]any{"token": "vp-stack-value"}, "keyPrefix": vpPrefix(t), "environmentIds": []any{t.EnvID()},
		}, "vp-stack-value"), "id")
		vpWaitSynced(t, start)

		stack := vpName(t, "stk")
		params := map[string]any{"name": stack, "composeContent": "services:\n  web:\n    image: " + swarmStackImage +
			"\n    command: [\"sh\", \"-c\", \"echo sub-${" + vpPrefix(t) + "KEY:-unset}; trap 'exit 0' TERM; while true; do sleep 1; done\"]\n"}
		t.MustConfirm("swarm_stack.deploy", params)
		t.Cleanup("swarm_stack.delete", map[string]any{"name": stack})
		waitLogs := func(line string) {
			t.Helper()
			t.Eventually(90*time.Second, "the stack's log line "+line, func() bool {
				logs := t.Must("swarm_service.logs", map[string]any{"serviceId": stack + "_web", "tail": "10", "seconds": 2})
				return strings.Contains(Str(logs, "lines"), line)
			})
		}
		waitLogs("sub-vp-stack-value")

		start = time.Now()
		broken := vpUpdate(t, map[string]any{"id": id, "inputs": run("exit 3")})
		vpWaitSynced(t, start)
		refused := t.MustFail("swarm_stack.deploy", params, true)
		start = time.Now()
		vpCheckDelete(t, id)
		if !strings.Contains(Str(broken, "lastError"), "exited with code 3") || Str(broken, "lastKeys") != vpKeys(t, "KEY") {
			t.Fatalf("a provider whose run fails = %s", coreRaw(broken))
		}
		if !strings.Contains(refused, "secret provider values are not loaded") || !strings.Contains(refused, vpName(t, "stack")) {
			t.Fatalf("swarm_stack.deploy while the provider has no values = %q", refused)
		}
		vpWaitSynced(t, start)
		t.MustConfirm("swarm_stack.deploy", params)
		waitLogs("sub-unset")
	})
}

// vpWaitSynced waits until the scenario's environment is recorded as synced
// after since.
func vpWaitSynced(t *T, since time.Time) {
	t.Helper()
	t.Eventually(60*time.Second, "the push to "+t.EnvID(), func() bool {
		st := FindItem(Items(t.Must("variable.sync_status", nil)), "environmentId", t.EnvID())
		at, err := time.Parse(time.RFC3339Nano, Str(st, "lastSyncedAt"))
		return err == nil && Str(st, "status") == "synced" && at.After(since)
	})
}
