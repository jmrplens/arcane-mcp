// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

// Scenarios of the oidc domain for Arcane v3.2.1 on manager a: the
// group-claim role mappings with their partial update and refusals, and the
// browser and device logins against a fake OpenID provider that runs inside
// the estate (static discovery and JWKS, CGI token and device endpoints, ES256
// ID tokens minted here), on every surface.
//
// The OIDC settings, the role mappings and the users are manager-wide: the
// login scenario runs only while the OIDC settings are blank (or a leftover
// of its own), restores every key it changes in one call, never touches
// authLocalEnabled, and every role, mapping claim and user it creates is
// named mcpe2e-oidc-<run>-<surface>-<label>. Each surface's provider has a
// port, so an issuer, of its own: Arcane caches a discovered provider and
// its JWKS per URL.

// oidcClientID is the client ID the login scenario configures. A stored
// client ID equal to it is a leftover of an interrupted run of this
// scenario, which it may overwrite and blank.
const oidcClientID = "mcpe2e-oidc-client"

// oidcMobileRedirect is the default entry of Arcane's mobile redirect
// allowlist (setting oidcMobileRedirectUris).
const oidcMobileRedirect = "arcane-mobile://oidc-callback"

// oidcKeys are the authentication settings the login scenario changes and
// restores.
var oidcKeys = []string{
	"oidcEnabled", "oidcClientId", "oidcClientSecret", "oidcIssuerUrl", "oidcScopes", "oidcGroupsClaim",
	"oidcProviderName", "oidcMergeAccounts",
}

// oidcName is a resource name of this domain's scenarios, unique to the run
// and surface: mcpe2e-oidc-<run>-<surface>-<label>.
func oidcName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-oidc-%s-%s-%s", runID, t.Surface[:3], label)
}

// oidcFail runs an action that must fail and checks the error says every
// want (case-insensitive).
func oidcFail(t *T, id string, params map[string]any, confirm bool, want ...string) {
	t.Helper()
	msg := t.MustFail(id, params, confirm)
	for _, w := range want {
		if !strings.Contains(strings.ToLower(msg), strings.ToLower(w)) {
			t.Fatalf("%s(%v) = %s, want it to say %q", id, params, msg, w)
		}
	}
}

// oidcRole creates a role of the scenario's own and deletes it at the end
// (its mappings and assignments go with it).
func oidcRole(t *T, label string) string {
	t.Helper()
	r := t.Must("role.create", map[string]any{"name": oidcName(t, label), "permissions": []any{"settings:read", "users:list"}})
	id := Str(r, "id")
	if id == "" {
		t.Fatalf("role.create = %v", r)
	}
	t.Cleanup("role.delete", map[string]any{"id": id})
	return id
}

// oidcHas reports whether items (role.user_assignments_get) hold a global
// assignment of roleID with source.
func oidcHas(items []map[string]any, roleID, source string) bool {
	return slices.ContainsFunc(items, func(it map[string]any) bool {
		return Str(it, "roleId") == roleID && Str(it, "source") == source && Str(it, "environmentId") == ""
	})
}

// TestOIDCV3_RoleMappings manages group-claim role mappings: a create trims
// the claim and keeps duplicates, a scoped mapping echoes its environment,
// the list is sorted by claim then role, an update changes only the fields
// it is sent (and a null environmentId makes the mapping global), and the
// delete needs confirmation. Every refusal leaves the mappings as they were.
func TestOIDCV3_RoleMappings(t *testing.T) {
	EachSurface(t, func(t *T) {
		m := &oidcMappings{t: t, roleID: oidcRole(t, "map-role"), claim: oidcName(t, "group"), env: t.EnvID()}
		gid, sid, did := m.creates()
		if got := m.ours(); len(got) != 3 || got[gid] == nil || got[sid] == nil || got[did] == nil {
			t.Fatalf("oidc.role_mapping_list holds %v of this scenario, want %s, %s and %s", got, gid, sid, did)
		}
		m.updates(sid)

		// Delete: refused without confirmation (with the ConfirmNote), then gone.
		oidcFail(t, "oidc.role_mapping_delete", map[string]any{"id": did}, false, "is destructive", "deleted at once")
		if m.ours()[did] == nil {
			t.Fatal("a refused delete took the mapping away")
		}
		t.MustConfirm("oidc.role_mapping_delete", map[string]any{"id": did})
		if got := m.ours(); got[did] != nil || got[gid] == nil {
			t.Fatalf("after deleting %s the list holds %v", did, got)
		}
		oidcFail(t, "oidc.role_mapping_delete", map[string]any{"id": did}, true, "not found")
	})
}

// oidcMappings is what one surface's mapping scenario shares: a role of its
// own, the claim prefix of its mappings and the default environment.
type oidcMappings struct {
	t                  *T
	roleID, claim, env string
}

// create creates a mapping, checks it is a manual one and deletes it at
// the end of the scenario.
func (m *oidcMappings) create(params map[string]any) map[string]any {
	t := m.t
	t.Helper()
	r := t.Must("oidc.role_mapping_create", params)
	if Str(r, "id") == "" || Str(r, "source") != "manual" || Str(r, "createdAt") == "" {
		t.Fatalf("oidc.role_mapping_create(%v) = %s", params, coreJSON(r))
	}
	t.Cleanup("oidc.role_mapping_delete", map[string]any{"id": Str(r, "id")})
	return r
}

// creates creates a global mapping (claim trimmed), a scoped one and a
// duplicate of the global one, checks the create refusals, and returns the
// three IDs.
func (m *oidcMappings) creates() (gid, sid, did string) {
	t := m.t
	t.Helper()
	g := m.create(map[string]any{"claimValue": "  " + m.claim + " ", "roleId": m.roleID})
	if Str(g, "claimValue") != m.claim || Str(g, "roleId") != m.roleID || Str(g, "environmentId") != "" {
		t.Fatalf("global mapping = %s, want claim %q trimmed, role %s, no environment", coreJSON(g), m.claim, m.roleID)
	}
	s := m.create(map[string]any{"claimValue": m.claim + "-env", "roleId": m.roleID, "environmentId": m.env})
	if Str(s, "environmentId") != m.env {
		t.Fatalf("scoped mapping = %s, want environmentId %s", coreJSON(s), m.env)
	}
	// The duplicate is deleted by the scenario; should it stop first,
	// role.delete takes it with the role.
	d := t.Must("oidc.role_mapping_create", map[string]any{"claimValue": m.claim, "roleId": m.roleID})
	gid, sid, did = Str(g, "id"), Str(s, "id"), Str(d, "id")
	if Str(d, "claimValue") != m.claim || Str(d, "source") != "manual" || did == gid {
		t.Fatalf("duplicate mapping = %s, want a second mapping beside %s", coreJSON(d), gid)
	}

	oidcFail(t, "oidc.role_mapping_create", map[string]any{"claimValue": "   ", "roleId": m.roleID}, false, "claim value is required")
	oidcFail(t, "oidc.role_mapping_create", map[string]any{"claimValue": m.claim, "roleId": oidcName(t, "norole")}, false, "does not exist")
	oidcFail(t, "oidc.role_mapping_create", map[string]any{
		"claimValue": m.claim, "roleId": m.roleID, "environmentId": oidcName(t, "noenv"),
	}, false, "does not exist")
	return gid, sid, did
}

// ours reads oidc.role_mapping_list, checks it is sorted by claimValue then
// roleId, and returns this scenario's mappings by ID.
func (m *oidcMappings) ours() map[string]map[string]any {
	t := m.t
	t.Helper()
	items := Items(t.Must("oidc.role_mapping_list", nil))
	out := map[string]map[string]any{}
	for i, it := range items {
		if i > 0 && oidcMappingLess(it, items[i-1]) {
			t.Fatalf("oidc.role_mapping_list is not sorted by claimValue then roleId at %d: %s, %s", i, coreJSON(items[i-1]), coreJSON(it))
		}
		if strings.HasPrefix(Str(it, "claimValue"), m.claim) {
			out[Str(it, "id")] = it
		}
	}
	return out
}

// oidcMappingLess orders mappings as Arcane lists them: by claimValue, then
// roleId.
func oidcMappingLess(a, b map[string]any) bool {
	if Str(a, "claimValue") != Str(b, "claimValue") {
		return Str(a, "claimValue") < Str(b, "claimValue")
	}
	return Str(a, "roleId") < Str(b, "roleId")
}

// updates changes the scoped mapping sid field by field (what is not sent
// keeps its value, a null environmentId makes it global) and checks the
// update refusals change nothing.
func (m *oidcMappings) updates(sid string) {
	t := m.t
	t.Helper()
	upd := m.claim + "-upd"
	u := t.Must("oidc.role_mapping_update", map[string]any{"id": sid, "roleId": grViewer})
	if Str(u, "roleId") != grViewer || Str(u, "claimValue") != m.claim+"-env" || Str(u, "environmentId") != m.env {
		t.Fatalf("update of roleId alone = %s, want claim and environment kept", coreJSON(u))
	}
	u = t.Must("oidc.role_mapping_update", map[string]any{"id": sid, "claimValue": " " + upd + " ", "roleId": m.roleID})
	if Str(u, "claimValue") != upd || Str(u, "roleId") != m.roleID || Str(u, "environmentId") != m.env {
		t.Fatalf("update of claimValue and roleId = %s, want the claim trimmed and the environment kept", coreJSON(u))
	}
	u = t.Must("oidc.role_mapping_update", map[string]any{"id": sid, "environmentId": nil})
	if Str(u, "environmentId") != "" || Str(u, "claimValue") != upd || Str(u, "roleId") != m.roleID {
		t.Fatalf("update with a null environmentId = %s, want a global mapping, claim and role kept", coreJSON(u))
	}
	if it := m.ours()[sid]; it == nil || Str(it, "environmentId") != "" || Str(it, "claimValue") != upd {
		t.Fatalf("oidc.role_mapping_list after the updates shows %v", it)
	}
	oidcFail(t, "oidc.role_mapping_update", map[string]any{"id": "7fd3870f-844a-45fc-8297-000000000000", "roleId": m.roleID}, false, "not found")
	oidcFail(t, "oidc.role_mapping_update", map[string]any{"id": sid, "claimValue": ""}, false, "claim value is required")
	oidcFail(t, "oidc.role_mapping_update", map[string]any{"id": sid, "roleId": oidcName(t, "norole")}, false, "does not exist")
	if it := m.ours()[sid]; Str(it, "claimValue") != upd || Str(it, "roleId") != m.roleID {
		t.Fatalf("a refused update changed the mapping: %v", it)
	}
}

// oidcProvider is the fake OpenID provider of one surface.
type oidcProvider struct {
	web    *identityWeb
	issuer string
	key    *identityKey
}

// oidcTokenCGI is the provider's token endpoint: it logs each request body
// to /www/token.log and answers a device_code grant with device_token.json,
// any other with token.json, under the status line in device_token.status
// or token.status (200 OK when missing).
const oidcTokenCGI = `#!/bin/sh
body=$(head -c "${CONTENT_LENGTH:-0}")
printf '%s\n' "$body" >> /www/token.log
case "$body" in *device_code*) f=device_token ;; *) f=token ;; esac
st="200 OK"
[ -f /www/$f.status ] && st=$(cat /www/$f.status)
printf 'Status: %s\r\nContent-Type: application/json\r\n\r\n' "$st"
cat /www/$f.json
`

// oidcDeviceCGI is the provider's device authorization endpoint, with the
// same logging and status file (device.log, device.json, device.status).
const oidcDeviceCGI = `#!/bin/sh
body=$(head -c "${CONTENT_LENGTH:-0}")
printf '%s\n' "$body" >> /www/device.log
st="200 OK"
[ -f /www/device.status ] && st=$(cat /www/device.status)
printf 'Status: %s\r\nContent-Type: application/json\r\n\r\n' "$st"
cat /www/device.json
`

// oidcStartProvider runs the fake provider: static discovery and JWKS, CGI token
// and device endpoints, no userinfo endpoint (the ID token carries every
// claim).
func oidcStartProvider(t *T) *oidcProvider {
	t.Helper()
	w := identityStartWeb(t, "oidc-idp", "")
	p := &oidcProvider{web: w, issuer: w.Base, key: identityNewKey(t.T)}
	w.PutJSON(".well-known/openid-configuration", map[string]any{
		"issuer": p.issuer, "authorization_endpoint": p.issuer + "/authorize", "token_endpoint": p.issuer + "/cgi-bin/token",
		"jwks_uri": p.issuer + "/jwks.json", "device_authorization_endpoint": p.issuer + "/cgi-bin/device",
		"response_types_supported": []any{"code"}, "subject_types_supported": []any{"public"},
		"id_token_signing_alg_values_supported": []any{"ES256"},
	})
	w.PutJSON("jwks.json", p.key.JWKS())
	w.Put("cgi-bin/token", []byte(oidcTokenCGI), true)
	w.Put("cgi-bin/device", []byte(oidcDeviceCGI), true)
	return p
}

// oidcUser is a subject of the fake provider.
type oidcUser struct {
	sub, username, email string
	verified             bool
	groups               []any
}

// tokens serves file (token.json or device_token.json) with an ID token for
// u carrying nonce ("" for none), under status 200.
func (p *oidcProvider) tokens(t *T, file string, u oidcUser, nonce string) {
	t.Helper()
	c := map[string]any{
		"iss": p.issuer, "aud": oidcClientID, "sub": u.sub, "iat": time.Now().Unix(), "exp": time.Now().Add(10 * time.Minute).Unix(),
		"email": u.email, "email_verified": u.verified, "preferred_username": u.username, "name": "OIDC " + u.username,
	}
	if u.groups != nil {
		c["groups"] = u.groups
	}
	if nonce != "" {
		c["nonce"] = nonce
	}
	p.web.PutJSON(file, map[string]any{
		"access_token": "at-" + u.sub, "token_type": "Bearer", "expires_in": 600, "id_token": p.key.JWT(t.T, c),
	})
	p.status(strings.TrimSuffix(file, ".json"), "")
}

// status sets (or, with "", removes) the status line of an endpoint's
// answer (token, device_token or device).
func (p *oidcProvider) status(name, status string) {
	if status == "" {
		p.web.Exec("rm -f /www/" + name + ".status")
		return
	}
	p.web.Put(name+".status", []byte(status), false)
}

// oidcAuthURL calls oidc.auth_url and returns its authorization URL's query
// and the state cookie, after checking that the cookie is the signed login
// state of that URL.
func oidcAuthURL(t *T, p *oidcProvider, params map[string]any) (q url.Values, cookie string) {
	t.Helper()
	au := t.Must("oidc.auth_url", params)
	raw := Str(au, "authUrl")
	u, err := url.Parse(raw)
	if err != nil || !strings.HasPrefix(raw, p.issuer+"/authorize?") {
		t.Fatalf("oidc.auth_url = %s, want %s/authorize?...", coreJSON(au), p.issuer)
	}
	q = u.Query()
	if q.Get("client_id") != oidcClientID || q.Get("response_type") != "code" || !strings.Contains(" "+q.Get("scope")+" ", " openid ") ||
		len(q.Get("state")) != 32 || q.Get("nonce") == "" || q.Get("code_challenge") == "" || q.Get("code_challenge_method") != "S256" {
		t.Fatalf("authorization URL lacks the expected parameters: %s", raw)
	}
	cookie = Str(au, "cookies.oidc_state")
	payload, mac, ok := strings.Cut(cookie, ".")
	if !ok || mac == "" || strings.Contains(cookie, "=") {
		t.Fatalf("cookies.oidc_state = %q, want <base64url>.<base64url> unpadded", cookie)
	}
	js, err := base64.RawURLEncoding.DecodeString(payload)
	var st struct {
		State        string    `json:"state"`
		Nonce        string    `json:"nonce"`
		CodeVerifier string    `json:"code_verifier"`
		CreatedAt    time.Time `json:"created_at"`
	}
	if err != nil || json.Unmarshal(js, &st) != nil || st.State != q.Get("state") || st.Nonce != q.Get("nonce") ||
		len(st.CodeVerifier) != 128 || time.Since(st.CreatedAt) > 5*time.Minute {
		t.Fatalf("the state cookie's payload %s does not match the URL's state and nonce (%v)", js, err)
	}
	return q, cookie
}

// oidcGuard reads the OIDC settings and returns the body that restores
// them. It fails unless they are blank (or a leftover of this scenario) and
// none is locked by an environment variable.
func oidcGuard(t *T) map[string]any {
	t.Helper()
	vals := map[string]string{}
	for _, it := range SettingsItems(t.Must("settings.authentication_get", nil)) {
		k := Str(it, "key")
		if !slices.Contains(oidcKeys, k) {
			continue
		}
		if Str(it, "locked") == "true" {
			t.Fatalf("setting %s is locked (%s): this scenario changes it", k, Str(it, "lockReason"))
		}
		vals[k] = Str(it, "value")
	}
	for _, k := range oidcKeys {
		if _, ok := vals[k]; !ok {
			t.Fatalf("settings.authentication_get has no %s", k)
		}
	}
	restore := map[string]any{}
	for _, k := range oidcKeys {
		restore[k] = vals[k]
	}
	if vals["oidcClientId"] == oidcClientID {
		t.Logf("the OIDC settings are a leftover of this scenario (client %s): they are blanked at the end", oidcClientID)
		restore["oidcEnabled"], restore["oidcClientId"], restore["oidcIssuerUrl"] = "false", "", ""
		restore["oidcProviderName"], restore["oidcMergeAccounts"] = "", "false"
	} else if vals["oidcEnabled"] == "true" || vals["oidcClientId"] != "" || vals["oidcIssuerUrl"] != "" || vals["oidcClientSecret"] != "" {
		t.Fatalf("manager a already has OIDC configured (enabled %q, client %q, issuer %q): this scenario restores only a blank configuration",
			vals["oidcEnabled"], vals["oidcClientId"], vals["oidcIssuerUrl"])
	}
	// A secret reads back masked: the restore sends it blank, as it was.
	restore["oidcClientSecret"] = ""
	return restore
}

// oidcLogin is what one surface's login scenario shares.
type oidcLogin struct {
	pub    *T // the estate admin with a random X-Forwarded-For per request
	idp    *oidcProvider
	secret string
	roleID string
	user   oidcUser
}

// TestOIDCV3_Login points manager a at a fake OpenID provider and signs a
// user in with the authorization code flow (state cookie, nonce, PKCE, the
// mapped role) and with the device flow (polling answers, the same user, a
// provider error), merges a second subject into a local
// account by verified email, and restores the settings.
func TestOIDCV3_Login(t *testing.T) {
	EachSurface(t, func(t *T) {
		restore := oidcGuard(t)
		o := &oidcLogin{pub: identityAdmin(t), secret: "mcpe2e-oidc-secret-" + runID}

		// OIDC off.
		st := t.Must("oidc.status", nil)
		if _, ok := st["envConfigured"]; ok || Str(st, "mergeAccounts") != "false" || Str(st, "providerName") != "" {
			t.Fatalf("oidc.status with OIDC off = %s, want mergeAccounts false and no providerName or envConfigured", coreJSON(st))
		}
		oidcFail(t, "oidc.config", nil, false, "OIDC authentication is disabled")
		oidcFail(t, "oidc.auth_url", map[string]any{"redirectUri": ""}, false, "OIDC authentication is disabled")
		oidcFail(o.pub, "oidc.device_auth_start", nil, false, "OIDC authentication is disabled")
		oidcFail(o.pub, "oidc.device_token_exchange", map[string]any{"deviceCode": "dc-off"}, false, "OIDC callback failed", "disabled")

		group := oidcName(t, "group")
		o.roleID = oidcRole(t, "login-role")
		m := t.Must("oidc.role_mapping_create", map[string]any{"claimValue": group, "roleId": o.roleID})
		t.Cleanup("oidc.role_mapping_delete", map[string]any{"id": Str(m, "id")})

		o.idp = oidcStartProvider(t)
		o.user = oidcUser{sub: oidcName(t, "sub"), username: oidcName(t, "user"), email: oidcName(t, "user") + "@example.test", verified: true, groups: []any{group}}
		provider := oidcName(t, "provider")
		t.Cleanup("settings.authentication_update", map[string]any{"body": restore})
		// oidcClientSecret replaces the stored secret: the update asks for
		// confirmation.
		t.MustConfirm("settings.authentication_update", map[string]any{"body": map[string]any{
			"oidcEnabled": "true", "oidcClientId": oidcClientID, "oidcClientSecret": o.secret, "oidcIssuerUrl": o.idp.issuer,
			"oidcScopes": "openid email profile", "oidcGroupsClaim": "groups", "oidcProviderName": provider, "oidcMergeAccounts": "false",
		}})

		st = t.Must("oidc.status", nil)
		if Str(st, "providerName") != provider || Str(st, "mergeAccounts") != "false" {
			t.Fatalf("oidc.status with OIDC on = %s, want providerName %s", coreJSON(st), provider)
		}
		cfg := t.Must("oidc.config", nil)
		redirect := Str(cfg, "redirectUri")
		_, hasSecret := cfg["clientSecret"]
		if Str(cfg, "clientId") != oidcClientID || Str(cfg, "issuerUrl") != o.idp.issuer || hasSecret ||
			!strings.HasPrefix(redirect, "http") || !strings.HasSuffix(redirect, "/auth/oidc/callback") || Str(cfg, "authorizationEndpoint") != "" {
			t.Fatalf("oidc.config = %s", coreJSON(cfg))
		}

		uid := o.codeFlow(t, redirect)
		o.deviceFlow(t, uid)
		o.merge(t)

		// Restore in one call (its blank oidcClientSecret clears the secret,
		// so it asks for confirmation), then OIDC is off again.
		t.MustConfirm("settings.authentication_update", map[string]any{"body": restore})
		after := usrAuthSettings(t)
		for _, k := range oidcKeys {
			if after[k] != restore[k] {
				t.Fatalf("setting %s = %q after the restore, want %q", k, after[k], restore[k])
			}
		}
		if st = t.Must("oidc.status", nil); Str(st, "providerName") != "" {
			t.Fatalf("oidc.status after the restore = %s", coreJSON(st))
		}
		oidcFail(t, "oidc.config", nil, false, "OIDC authentication is disabled")
	})
}

// codeFlow checks oidc.auth_url (browser and mobile redirect), the
// callback's refusals, signs the user in, checks its mapped role, and signs
// it in again without the group: the OIDC assignment goes, a manual one
// stays. It returns the user's ID.
func (o *oidcLogin) codeFlow(t *T, redirect string) string {
	t.Helper()
	q, cookie := oidcAuthURL(t, o.idp, map[string]any{"redirectUri": ""})
	if q.Get("redirect_uri") != redirect {
		t.Fatalf("redirect_uri %q, want oidc.config's %q", q.Get("redirect_uri"), redirect)
	}
	if mq, _ := oidcAuthURL(t, o.idp, map[string]any{"redirectUri": "", "mobileRedirectUri": oidcMobileRedirect}); mq.Get("redirect_uri") != oidcMobileRedirect {
		t.Fatalf("redirect_uri with a mobile redirect = %q", mq.Get("redirect_uri"))
	}
	oidcFail(t, "oidc.auth_url", map[string]any{"redirectUri": "", "mobileRedirectUri": "evil-app://callback"}, false, "not in the configured allowlist")

	code := "code-" + o.user.sub
	cb := map[string]any{"code": code, "state": q.Get("state"), "oidcState": cookie}
	with := func(k string, v any) map[string]any {
		c := map[string]any{"code": code, "state": q.Get("state"), "oidcState": cookie}
		if v == nil {
			delete(c, k)
		} else {
			c[k] = v
		}
		return c
	}
	// The MAC's first character changed (its last one may only change
	// padding bits, which the decoder ignores).
	payload, mac, _ := strings.Cut(cookie, ".")
	flipped := "A"
	if mac[0] == 'A' {
		flipped = "B"
	}
	oidcFail(o.pub, "oidc.callback", with("oidcState", nil), false, "Missing or invalid OIDC state cookie")
	oidcFail(o.pub, "oidc.callback", with("oidcState", payload+"."+flipped+mac[1:]), false, "state signature is invalid")
	oidcFail(o.pub, "oidc.callback", with("state", "tampered"), false, "state parameter mismatch")
	o.idp.tokens(t, "token.json", o.user, "not-the-nonce")
	oidcFail(o.pub, "oidc.callback", cb, false, "nonce verification failed")

	o.idp.tokens(t, "token.json", o.user, q.Get("nonce"))
	res := o.pub.Must("oidc.callback", cb)
	uid := Str(res, "user.id")
	cookies, _ := res["cookies"].(map[string]any)
	if Str(res, "status") != "authenticated" || Str(res, "token") == "" || Str(res, "refreshToken") == "" || Str(res, "expiresAt") == "" ||
		uid == "" || Str(res, "user.username") != o.user.username || len(cookies) == 0 {
		t.Fatalf("oidc.callback = %s", coreJSON(res))
	}
	t.Cleanup("user.delete", map[string]any{"userId": uid})
	verifier := map[string]any{}
	js, _ := base64.RawURLEncoding.DecodeString(payload)
	_ = json.Unmarshal(js, &verifier)
	if log := o.idp.web.Read("token.log"); !strings.Contains(log, "code="+code) || !strings.Contains(log, "code_verifier="+Str(verifier, "code_verifier")) {
		t.Fatalf("Arcane did not redeem the code with the PKCE verifier at the token endpoint: %s", log)
	}
	asg := Items(t.Must("role.user_assignments_get", map[string]any{"userId": uid}))
	if !oidcHas(asg, o.roleID, "oidc") {
		t.Fatalf("the OIDC group did not grant the mapped role: %v", asg)
	}

	// A manual assignment survives a login that drops the group.
	t.MustConfirm("role.user_assignments_set", map[string]any{"userId": uid, "assignments": []any{map[string]any{"roleId": grViewer}}})
	q2, cookie2 := oidcAuthURL(t, o.idp, map[string]any{"redirectUri": ""})
	nogroup := o.user
	nogroup.groups = nil
	o.idp.tokens(t, "token.json", nogroup, q2.Get("nonce"))
	res = o.pub.Must("oidc.callback", map[string]any{"code": code + "-2", "state": q2.Get("state"), "oidcState": cookie2})
	if Str(res, "status") != "authenticated" || Str(res, "user.id") != uid {
		t.Fatalf("second oidc.callback = %s, want the same user %s", coreJSON(res), uid)
	}
	asg = Items(t.Must("role.user_assignments_get", map[string]any{"userId": uid}))
	if oidcHas(asg, o.roleID, "oidc") || !oidcHas(asg, grViewer, "manual") {
		t.Fatalf("after a login without the group the assignments are %v, want the OIDC one gone and the manual one kept", asg)
	}
	return uid
}

// deviceFlow starts device logins, checks the polling answers, signs the
// user (uid) in again with its group, and checks the 500 of a provider
// error at the device endpoint. (A disabled user's answer, 403 user
// account is disabled since Arcane v3.3.0, is not shown: no action
// disables a user but the LDAP sync.)
func (o *oidcLogin) deviceFlow(t *T, uid string) {
	t.Helper()
	dc := "dc-" + o.user.sub
	o.idp.web.PutJSON("device.json", map[string]any{
		"device_code": dc, "user_code": "MCPE-2E00", "verification_uri": o.idp.issuer + "/device", "expires_in": 600,
	})
	dev := o.pub.Must("oidc.device_auth_start", nil)
	if Str(dev, "deviceCode") != dc || Str(dev, "userCode") != "MCPE-2E00" || Str(dev, "verificationUri") != o.idp.issuer+"/device" ||
		Str(dev, "expiresIn") != "600" || Str(dev, "interval") != "5" {
		t.Fatalf("oidc.device_auth_start = %s, want the provider's answer with interval 5 filled in", coreJSON(dev))
	}
	if log := o.idp.web.Read("device.log"); !strings.Contains(log, "client_id="+oidcClientID) ||
		!strings.Contains(log, "client_secret="+o.secret) || !strings.Contains(log, "scope=openid") {
		t.Fatalf("the device authorization request = %s, want client ID, secret and scopes", log)
	}

	// Each polling answer of RFC 8628 is relayed by name (access_denied as 403).
	for _, answer := range []string{"authorization_pending", "slow_down", "expired_token", "access_denied"} {
		o.idp.web.PutJSON("device_token.json", map[string]any{"error": answer})
		o.idp.status("device_token", "400 Bad Request")
		status := "400 Bad Request"
		if answer == "access_denied" {
			status = "403 Forbidden"
		}
		oidcFail(o.pub, "oidc.device_token_exchange", map[string]any{"deviceCode": dc}, false, status+": "+answer)
	}
	oidcFail(o.pub, "oidc.device_token_exchange", map[string]any{"deviceCode": ""}, false, "device code")

	o.idp.tokens(t, "device_token.json", o.user, "")
	tok := o.pub.Must("oidc.device_token_exchange", map[string]any{"deviceCode": dc})
	if Str(tok, "status") != "authenticated" || Str(tok, "token") == "" || Str(tok, "refreshToken") == "" || Str(tok, "user.id") != uid {
		t.Fatalf("oidc.device_token_exchange = %s, want the user %s", coreJSON(tok), uid)
	}
	if !strings.Contains(o.idp.web.Read("token.log"), "device_code="+dc) {
		t.Fatal("the device token request did not reach the provider")
	}
	if asg := Items(t.Must("role.user_assignments_get", map[string]any{"userId": uid})); !oidcHas(asg, o.roleID, "oidc") || !oidcHas(asg, grViewer, "manual") {
		t.Fatalf("after a device login with the group the assignments are %v", asg)
	}

	// A provider error at the device endpoint answers 500 with the auth-URL wording.
	o.idp.web.PutJSON("device.json", map[string]any{"error": "invalid_client"})
	o.idp.status("device", "400 Bad Request")
	oidcFail(o.pub, "oidc.device_auth_start", nil, false, "Failed to generate OIDC auth URL", "device authorization failed: invalid_client")
}

// merge turns oidcMergeAccounts on and signs a new subject in with the
// email of a local user: refused while the email is not verified, linked
// to that user once it is (through the mobile redirect, so without browser
// session cookies).
func (o *oidcLogin) merge(t *T) {
	t.Helper()
	t.Must("settings.authentication_update", map[string]any{"body": map[string]any{"oidcMergeAccounts": "true"}})
	if st := t.Must("oidc.status", nil); Str(st, "mergeAccounts") != "true" {
		t.Fatalf("oidc.status with merging on = %s", coreJSON(st))
	}
	name := oidcName(t, "local")
	local := t.Must("user.create", map[string]any{
		"username": name, "password": identityPassword, "displayName": "E2E oidc local", "email": name + "@example.test",
	})
	lid := Str(local, "id")
	if lid == "" {
		t.Fatalf("user.create = %v", local)
	}
	t.Cleanup("user.delete", map[string]any{"userId": lid})
	u := oidcUser{sub: oidcName(t, "sub2"), username: oidcName(t, "user2"), email: name + "@example.test"}

	q, cookie := oidcAuthURL(t, o.idp, map[string]any{"redirectUri": ""})
	o.idp.tokens(t, "token.json", u, q.Get("nonce"))
	oidcFail(o.pub, "oidc.callback", map[string]any{"code": "code-" + u.sub, "state": q.Get("state"), "oidcState": cookie}, false, "email not verified")

	u.verified = true
	mq, mcookie := oidcAuthURL(t, o.idp, map[string]any{"redirectUri": "", "mobileRedirectUri": oidcMobileRedirect})
	o.idp.tokens(t, "token.json", u, mq.Get("nonce"))
	res := o.pub.Must("oidc.callback", map[string]any{
		"code": "code-" + u.sub + "-2", "state": mq.Get("state"), "oidcState": mcookie, "mobileRedirectUri": oidcMobileRedirect,
	})
	if _, ok := res["cookies"]; ok || Str(res, "status") != "authenticated" || Str(res, "user.id") != lid || Str(res, "user.username") != name {
		t.Fatalf("merging oidc.callback = %s, want the local user %s and no session cookies", coreJSON(res), lid)
	}
	if !strings.Contains(o.idp.web.Read("token.log"), "redirect_uri="+url.QueryEscape(oidcMobileRedirect)) {
		t.Fatal("the code exchange did not send the mobile redirect URI")
	}
}
