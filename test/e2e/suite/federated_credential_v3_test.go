// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// Scenarios of the federated_credential domain on Arcane v3.2.1. A trust
// rule only ever names a fake issuer: https://mcpe2e-federated_credential.invalid
// (or a-mcpe2e-..., never contacted until an exchange, which then fails to
// resolve it) on the estate's manager b, or an HTTPS issuer of the test's
// own inside the estate's primary daemon, trusted by a private manager of
// the test's own only (TestFederatedCredentialV3_Exchange). Every rule, role
// and user a scenario creates is named
// mcpe2e-federated_credential-<run>-<surface>-<label>, holds only roles of
// its own and is deleted at the end (the roles after the rules: role.delete
// answers 409 while a rule uses the role). Exchanges and logins go through a
// random X-Forwarded-For (identityAdmin, xffProxy) because Arcane limits
// /api/auth/federated/token to 10 calls a minute per client IP.

// fcName is a resource name of this domain's scenarios, unique to the run
// and surface.
func fcName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-federated_credential-%s-%s-%s", runID, t.Surface[:3], label)
}

// The fake issuers of the estate scenarios: valid HTTPS URLs that resolve
// nowhere. fcIssuerA sorts before fcIssuer.
const (
	fcIssuer  = "https://mcpe2e-federated_credential.invalid"
	fcIssuerA = "https://a-mcpe2e-federated_credential.invalid"
)

// fcUnknownID is a well-formed trust rule ID no rule has.
const fcUnknownID = "00000000-dead-4bee-8000-00000000fc01"

// The confirmation notes of update (enabled false) and delete.
const (
	fcUpdateNote = "enabled false revokes every session the rule issued"
	fcDeleteNote = "The trust rule and its service user are deleted"
)

var fcServiceUser = regexp.MustCompile(`^svc_federated_[0-9a-f]{32}$`)

// fcWant fails unless msg contains every want, ignoring case.
func fcWant(t *T, what, msg string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(strings.ToLower(msg), strings.ToLower(w)) {
			t.Fatalf("%s: %q lacks %q", what, msg, w)
		}
	}
}

// fcRole creates a role of the scenario's own with perms and deletes it at
// the end. Created before the rules that use it, its cleanup runs after
// theirs.
func fcRole(t *T, label string, perms ...string) (id, name string) {
	t.Helper()
	name = fcName(t, label)
	ps := make([]any, 0, len(perms))
	for _, p := range perms {
		ps = append(ps, p)
	}
	r := t.Must("role.create", map[string]any{"name": name, "permissions": ps})
	if id = Str(r, "id"); id == "" || Str(r, "name") != name {
		t.Fatalf("role.create = %v", r)
	}
	// platformCleanup stays quiet when the scenario deleted it itself.
	platformCleanup(t, "role.delete", map[string]any{"id": id})
	return id, name
}

// fcCreate creates a trust rule and deletes it at the end.
func fcCreate(t *T, params map[string]any) map[string]any {
	t.Helper()
	fc := t.Must("federated_credential.create", params)
	id := Str(fc, "id")
	if id == "" {
		t.Fatalf("federated_credential.create = %v", fc)
	}
	platformCleanup(t, "federated_credential.delete", map[string]any{"id": id})
	return fc
}

// fcStrings is a string list field of data.
func fcStrings(data map[string]any, field string) []string {
	raw, _ := data[field].([]any)
	out := make([]string, 0, len(raw))
	for _, r := range raw {
		s, _ := r.(string)
		out = append(out, s)
	}
	return out
}

// fcIDs is the ids of items, in order, that are among want.
func fcIDs(items []map[string]any, want ...string) []string {
	out := []string{}
	for _, it := range items {
		if id := Str(it, "id"); slices.Contains(want, id) {
			out = append(out, id)
		}
	}
	return out
}

// fcSame fails unless got keeps every field of want.
func fcSame(t *T, what string, got, want map[string]any, fields ...string) {
	t.Helper()
	for _, f := range fields {
		if Str(got, f) != Str(want, f) {
			t.Fatalf("%s changed %s: %q, was %q", what, f, Str(got, f), Str(want, f))
		}
	}
}

// fcEvent waits for the federated.exchange event of the exchange whose
// subject token carried sub, and returns it.
func fcEvent(t *T, sub string) map[string]any {
	t.Helper()
	var ev map[string]any
	t.Eventually(30*time.Second, "the federated.exchange event of "+sub, func() bool {
		items := Items(t.Must("event.list", map[string]any{"type": "federated.exchange", "sort": "timestamp", "order": "desc", "limit": 100}))
		for _, it := range items {
			if Str(it, "metadata.subject") == sub {
				ev = it
				return true
			}
		}
		return false
	})
	return ev
}

// fcWantEvent checks the result and reason of the exchange event for sub.
func fcWantEvent(t *T, sub, result, reason string) map[string]any {
	t.Helper()
	ev := fcEvent(t, sub)
	if Str(ev, "metadata.result") != result || Str(ev, "metadata.reason") != reason || Str(ev, "resourceType") != "federated_credential" {
		t.Fatalf("federated.exchange event of %s = %v, want result %s reason %s", sub, ev, result, reason)
	}
	return ev
}

// fcJTI is a fresh token ID.
func fcJTI() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// fcClaims are the claims of a subject token from iss for aud, valid for
// five minutes, with extra merged in.
func fcClaims(iss, aud, sub string, extra map[string]any) map[string]any {
	now := time.Now()
	c := map[string]any{
		"iss": iss, "aud": aud, "sub": sub, "jti": fcJTI(),
		"iat": now.Unix(), "nbf": now.Add(-time.Minute).Unix(), "exp": now.Add(5 * time.Minute).Unix(),
	}
	maps.Copy(c, extra)
	return c
}

// fcWantFields fails unless every field of data reads as want says.
func fcWantFields(t *T, what string, data map[string]any, want map[string]string) {
	t.Helper()
	for f, w := range want {
		if Str(data, f) != w {
			t.Fatalf("%s: %s = %q, want %q (%v)", what, f, Str(data, f), w, data)
		}
	}
}

// TestFederatedCredentialV3_Lifecycle covers create, get, list, update and
// delete on manager b with the fake issuers, and the exchange refusals that
// need no issuer: their reasons come from the federated.exchange events.
func TestFederatedCredentialV3_Lifecycle(t *testing.T) {
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		rWide, rWideName := fcRole(t, "wide", "settings:read", "users:list")
		rNarrow, rNarrowName := fcRole(t, "narrow", "settings:read")
		fcCreateRefusals(t, rWide)
		a, b := fcLifeCreate(t, rWide, rWideName)
		fcLifeList(t, a, b)
		fcLifeUpdate(t, a, b, rNarrow, rNarrowName)
		fcLifeExchangeRefusals(t)
		fcLifeDelete(t, a, rNarrow)
	})
}

// fcCreateRefusals checks create's refusals and that none saved a rule.
func fcCreateRefusals(t *T, roleID string) {
	t.Helper()
	name := fcName(t, "refused")
	base := func(over map[string]any) map[string]any {
		p := map[string]any{"name": name, "issuerUrl": fcIssuer, "audiences": []any{"a"}, "subjectMatch": "x", "roleId": roleID}
		for k, v := range over {
			if v == nil {
				delete(p, k)
			} else {
				p[k] = v
			}
		}
		return p
	}
	for _, c := range []struct {
		what string
		over map[string]any
		want []string
	}{
		{"no name", map[string]any{"name": nil}, []string{"400", "invalid federated credential"}},
		{"no issuerUrl", map[string]any{"issuerUrl": nil}, []string{"400", "invalid federated credential"}},
		{"an http issuer", map[string]any{"issuerUrl": "http://mcpe2e-federated_credential.invalid"}, []string{"400", "invalid federated credential"}},
		{"no audience", map[string]any{"audiences": []any{" ", ""}}, []string{"400", "invalid federated credential"}},
		{"an unknown role", map[string]any{"roleId": "mcpe2e-federated_credential-nope"}, []string{"400", "invalid federated credential"}},
		{"a glob that is only *", map[string]any{"subjectMatch": "*", "matchType": "glob"}, []string{"400", "invalid federated credential"}},
		{"an unknown environment", map[string]any{"environmentId": fcUnknownID}, []string{"400", "invalid federated credential"}},
		{"a blank name", map[string]any{"name": "  "}, []string{"422"}},
		{"a TTL under 60", map[string]any{"tokenTtlSeconds": 30}, []string{"tokenTtlSeconds"}},
	} {
		fcWant(t, "federated_credential.create with "+c.what, t.MustFail("federated_credential.create", base(c.over), false), c.want...)
	}
	if got := Items(t.Must("federated_credential.list", map[string]any{"search": name})); len(got) != 0 {
		t.Fatalf("refused creates saved %v", got)
	}
}

// fcLifeCreate creates rule a (defaults, scoped to environment 0, issuer
// with a trailing slash) and rule b (enabled, glob, TTL and expiry), and
// checks what Arcane normalized and the service user's role assignment.
func fcLifeCreate(t *T, roleID, roleName string) (a, b map[string]any) {
	t.Helper()
	a = fcCreate(t, map[string]any{
		"name": fcName(t, "a"), "description": fcName(t, "desc-a"), "issuerUrl": fcIssuer + "/",
		"audiences": []any{"a", " a ", ""}, "subjectMatch": fcName(t, "subject-a"), "roleId": roleID, "environmentId": "0",
	})
	// The issuer without its trailing slash, and the defaults.
	fcWantFields(t, "create of rule a", a, map[string]string{
		"issuerUrl": fcIssuer, "enabled": "false", "tokenTtlSeconds": "900", "subjectClaim": "sub", "matchType": "exact",
		"roleName": roleName, "environmentId": "0",
	})
	switch {
	case !slices.Equal(fcStrings(a, "audiences"), []string{"a"}):
		t.Fatalf("create audiences = %v, want [a]", a["audiences"])
	case !fcServiceUser.MatchString(Str(a, "serviceUsername")) || Str(a, "identityUserId") == "" || Str(a, "environmentName") == "":
		t.Fatalf("create service user and scope = %v", a)
	}
	got := Items(t.Must("role.user_assignments_get", map[string]any{"userId": Str(a, "identityUserId")}))
	if len(got) != 1 || Str(got[0], "roleId") != roleID || Str(got[0], "environmentId") != "0" || Str(got[0], "source") != "manual" {
		t.Fatalf("the service user's assignments = %v, want %s in environment 0 (manual)", got, roleID)
	}
	// The service user takes no local password, and user.list leaves it out.
	svc := map[string]any{"userId": Str(a, "identityUserId"), "password": identityPassword}
	fcWant(t, "a password for the service user", t.MustFail("user.update", svc, true), "403", "service accounts cannot have local passwords")
	if left := Items(t.Must("user.list", map[string]any{"search": Str(a, "serviceUsername")})); len(left) != 0 {
		t.Fatalf("user.list shows the service user: %v", left)
	}

	expires := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
	b = fcCreate(t, map[string]any{
		"name": fcName(t, "b"), "description": "second rule", "issuerUrl": fcIssuerA, "audiences": []any{"b1", "b2"},
		"subjectClaim": "repository", "subjectMatch": fcName(t, "repo") + "-*", "matchType": "glob", "roleId": roleID,
		"enabled": true, "tokenTtlSeconds": 120, "expiresAt": expires,
	})
	fcWantFields(t, "create of rule b", b, map[string]string{
		"enabled": "true", "tokenTtlSeconds": "120", "matchType": "glob", "subjectClaim": "repository", "environmentId": "",
	})
	if Str(b, "expiresAt") == "" {
		t.Fatalf("create of rule b lost expiresAt: %v", b)
	}
	g := t.Must("federated_credential.get", map[string]any{"id": Str(a, "id")})
	fcSame(t, "get", g, a, "name", "description", "issuerUrl", "audiences", "roleId", "roleName", "environmentName", "identityUserId", "serviceUsername", "enabled")
	fcWant(t, "get of an unknown id", t.MustFail("federated_credential.get", map[string]any{"id": fcUnknownID}, false), "404", "not found")
	return a, b
}

// fcLifeList checks the search over name, description, issuer and
// subject, the sort by issuerUrl both ways and the fields of a row.
func fcLifeList(t *T, a, b map[string]any) {
	t.Helper()
	ida, idb := Str(a, "id"), Str(b, "id")
	for _, c := range []struct {
		what, search string
		want         []string
	}{
		{"name", fcName(t, ""), []string{ida, idb}},
		{"description", fcName(t, "desc-a"), []string{ida}},
		{"issuer", "a-mcpe2e-federated_credential", []string{idb}},
		{"subject", fcName(t, "repo"), []string{idb}},
	} {
		items := Items(t.Must("federated_credential.list", map[string]any{"search": c.search, "limit": 100}))
		got := fcIDs(items, ida, idb)
		slices.Sort(got)
		want := slices.Clone(c.want)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("list search by %s %q found %v, want %v", c.what, c.search, got, want)
		}
	}
	asc := fcIDs(Items(t.Must("federated_credential.list", map[string]any{"search": fcName(t, ""), "sort": "issuerUrl", "order": "asc"})), ida, idb)
	desc := fcIDs(Items(t.Must("federated_credential.list", map[string]any{"search": fcName(t, ""), "sort": "issuerUrl", "order": "desc"})), ida, idb)
	if !slices.Equal(asc, []string{idb, ida}) || !slices.Equal(desc, []string{ida, idb}) {
		t.Fatalf("list sorted by issuerUrl asc %v desc %v, want [b a] and [a b]", asc, desc)
	}
	row := FindItem(Items(t.Must("federated_credential.list", map[string]any{"search": fcName(t, "a")})), "id", ida)
	if row == nil || Str(row, "roleName") == "" || Str(row, "environmentName") == "" || !fcServiceUser.MatchString(Str(row, "serviceUsername")) {
		t.Fatalf("list row of rule a = %v", row)
	}
}

// fcLifeUpdate checks a partial update, null clearing, the role and scope
// change on the service user, the refusals and the confirmation of
// enabled false.
func fcLifeUpdate(t *T, a, b map[string]any, rNarrow, rNarrowName string) {
	t.Helper()
	ida, idb := Str(a, "id"), Str(b, "id")
	before := t.Must("federated_credential.get", map[string]any{"id": ida})
	subject := fcName(t, "subject-a2")
	u := t.Must("federated_credential.update", map[string]any{"id": ida, "subjectMatch": subject})
	if Str(u, "subjectMatch") != subject {
		t.Fatalf("update subjectMatch = %q", Str(u, "subjectMatch"))
	}
	fcSame(t, "a partial update", t.Must("federated_credential.get", map[string]any{"id": ida}), before,
		"name", "description", "issuerUrl", "audiences", "subjectClaim", "matchType", "roleId", "environmentId", "enabled", "tokenTtlSeconds")

	u = t.Must("federated_credential.update", map[string]any{"id": idb, "expiresAt": nil, "description": nil})
	if Str(u, "expiresAt") != "" || Str(u, "description") != "" {
		t.Fatalf("update with null expiresAt and description = %v", u)
	}
	u = t.Must("federated_credential.update", map[string]any{"id": ida, "environmentId": nil, "roleId": rNarrow})
	if Str(u, "environmentId") != "" || Str(u, "environmentName") != "" || Str(u, "roleId") != rNarrow || Str(u, "roleName") != rNarrowName {
		t.Fatalf("update with null environmentId and a new role = %v", u)
	}
	got := Items(t.Must("role.user_assignments_get", map[string]any{"userId": Str(a, "identityUserId")}))
	if len(got) != 1 || Str(got[0], "roleId") != rNarrow || Str(got[0], "environmentId") != "" {
		t.Fatalf("the service user's assignments after the update = %v, want only %s in every environment", got, rNarrow)
	}

	for _, c := range []struct {
		what   string
		params map[string]any
		want   []string
	}{
		{"an empty audiences list", map[string]any{"id": ida, "audiences": []any{}}, []string{"400", "invalid federated credential"}},
		{"null audiences", map[string]any{"id": ida, "audiences": nil}, []string{"400", "invalid federated credential"}},
		{"an http issuer", map[string]any{"id": ida, "issuerUrl": "http://mcpe2e-federated_credential.invalid"}, []string{"400"}},
		{"a blank name", map[string]any{"id": ida, "name": "  "}, []string{"422"}},
		{"an unknown role", map[string]any{"id": ida, "roleId": "mcpe2e-federated_credential-nope"}, []string{"400"}},
		{"an unknown environment", map[string]any{"id": ida, "environmentId": fcUnknownID}, []string{"400", "invalid federated credential"}},
		{"an unknown id", map[string]any{"id": fcUnknownID, "description": "x"}, []string{"404", "not found"}},
	} {
		fcWant(t, "federated_credential.update with "+c.what, t.MustFail("federated_credential.update", c.params, false), c.want...)
	}
	fcSame(t, "refused updates", t.Must("federated_credential.get", map[string]any{"id": ida}), u, "name", "audiences", "issuerUrl", "roleId", "environmentId")

	// enabled false is destructive: refused without confirm, rule unchanged.
	fcWant(t, "update enabled false without confirm",
		t.MustFail("federated_credential.update", map[string]any{"id": idb, "enabled": false}, false), "destructive when", fcUpdateNote)
	if Str(t.Must("federated_credential.get", map[string]any{"id": idb}), "enabled") != "true" {
		t.Fatal("a refused update disabled rule b")
	}
	if Str(t.MustConfirm("federated_credential.update", map[string]any{"id": idb, "enabled": false}), "enabled") != "false" {
		t.Fatal("update enabled false with confirm left rule b enabled")
	}
	if Str(t.Must("federated_credential.update", map[string]any{"id": idb, "enabled": true}), "enabled") != "true" {
		t.Fatal("update enabled true (no confirmation needed) left rule b disabled")
	}
}

// fcLifeExchangeRefusals checks the exchange refusals that need no issuer,
// through the admin with a random X-Forwarded-For (the endpoint's per-IP
// limit), and their reasons in the federated.exchange events. The last one
// proves the v3.1.0 trailing slash fix: a token whose iss is the enabled
// rule b's issuer with a slash reaches verification (which cannot resolve
// the fake issuer) instead of issuer_not_allowed.
func fcLifeExchangeRefusals(t *T) {
	t.Helper()
	pub := identityAdmin(t)
	key := identityNewKey(t.T)
	fcWant(t, "token_exchange with another grant type",
		pub.MustFail("federated_credential.token_exchange", map[string]any{"subjectToken": "abc", "grantType": "x"}, false), "invalid_request")
	fcWant(t, "token_exchange of another requested token type",
		pub.MustFail("federated_credential.token_exchange", map[string]any{"subjectToken": "abc", "requestedTokenType": "urn:x"}, false), "invalid_request")
	fcWant(t, "token_exchange of a token without claims",
		pub.MustFail("federated_credential.token_exchange", map[string]any{"subjectToken": "abc"}, false), "invalid_grant")

	none := fcName(t, "sub-none")
	tok := key.JWT(t.T, fcClaims("https://"+fcName(t, "none")+".invalid", "b1", none, nil))
	fcWant(t, "token_exchange from an issuer of no rule",
		pub.MustFail("federated_credential.token_exchange", map[string]any{"subjectToken": tok}, false), "invalid_grant")
	slash := fcName(t, "sub-slash")
	tok = key.JWT(t.T, fcClaims(fcIssuerA+"/", "b1", slash, nil))
	fcWant(t, "token_exchange with the issuer's trailing slash",
		pub.MustFail("federated_credential.token_exchange", map[string]any{"subjectToken": tok}, false), "invalid_grant")
	fcWantEvent(t, none, "failure", "issuer_not_allowed")
	fcWantEvent(t, slash, "failure", "token_verification_failed")
}

// fcLifeDelete checks delete's confirmation, the effect, a second delete
// and that the role only rule a held (rNarrow, since fcLifeUpdate) can be
// deleted once the rule is gone.
func fcLifeDelete(t *T, a map[string]any, rNarrow string) {
	t.Helper()
	ida := Str(a, "id")
	fcWant(t, "delete without confirm", t.MustFail("federated_credential.delete", map[string]any{"id": ida}, false), fcDeleteNote)
	t.Must("federated_credential.get", map[string]any{"id": ida})
	fcWant(t, "role.delete while the rule uses the role", t.MustFail("role.delete", map[string]any{"id": rNarrow}, true), "409")
	t.MustConfirm("federated_credential.delete", map[string]any{"id": ida})
	fcWant(t, "get after delete", t.MustFail("federated_credential.get", map[string]any{"id": ida}, false), "404")
	fcWant(t, "a second delete", t.MustFail("federated_credential.delete", map[string]any{"id": ida}, true), "404", "not found")
	if FindItem(Items(t.Must("federated_credential.list", map[string]any{"search": fcName(t, "a")})), "id", ida) != nil {
		t.Fatal("list still shows the deleted rule")
	}
	if got := Items(t.Must("role.user_assignments_get", map[string]any{"userId": Str(a, "identityUserId")})); len(got) != 0 {
		t.Fatalf("the deleted rule's service user still holds %v", got)
	}
	t.MustConfirm("role.delete", map[string]any{"id": rNarrow})
}

// TestFederatedCredentialV3_Escalation checks that a caller holding
// federated:create and federated:update without a global administrator's
// rights cannot map a rule to a role granting what it lacks (403), and can
// to one within its own permissions.
func TestFederatedCredentialV3_Escalation(t *testing.T) {
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		rCaller, _ := fcRole(t, "caller", "federated:create", "federated:read", "federated:list", "federated:update", "settings:read")
		rWide, _ := fcRole(t, "esc-wide", "settings:update")
		rOK, rOKName := fcRole(t, "esc-ok", "settings:read")
		name := fcName(t, "user")
		usr := t.Must("user.create", map[string]any{
			"username": name, "password": identityPassword, "displayName": "E2E federated", "email": name + "@example.com",
		})
		uid := Str(usr, "id")
		if uid == "" {
			t.Fatalf("user.create = %v", usr)
		}
		t.Cleanup("user.delete", map[string]any{"userId": uid})
		t.MustConfirm("role.user_assignments_set", map[string]any{"userId": uid, "assignments": []any{map[string]any{"roleId": rCaller}}})
		as := identityAs(t, arcane.Options{Username: name, Password: identityPassword})

		params := map[string]any{"name": fcName(t, "esc"), "issuerUrl": fcIssuer, "audiences": []any{"a"}, "subjectMatch": "x", "roleId": rWide}
		fcWant(t, "create mapped to a role the caller lacks", as.MustFail("federated_credential.create", params, false), "403", "permission denied")
		if got := Items(t.Must("federated_credential.list", map[string]any{"search": fcName(t, "esc")})); len(got) != 0 {
			t.Fatalf("a refused create saved %v", got)
		}
		params["roleId"] = rOK
		fc := as.Must("federated_credential.create", params)
		id := Str(fc, "id")
		if id == "" || Str(fc, "roleName") != rOKName {
			t.Fatalf("federated_credential.create within the caller's permissions = %v", fc)
		}
		t.Cleanup("federated_credential.delete", map[string]any{"id": id})
		fcWant(t, "update to a role the caller lacks",
			as.MustFail("federated_credential.update", map[string]any{"id": id, "roleId": rWide}, false), "403", "permission denied")
		if Str(as.Must("federated_credential.get", map[string]any{"id": id}), "roleId") != rOK {
			t.Fatal("a refused update changed the rule's role")
		}
	})
}

// fcNginxConf is the fake issuer's nginx configuration: discovery and keys
// over TLS, the issuer being the address the client asked for (Arcane
// fetches <iss>/.well-known/openid-configuration, so the Host header is the
// token's issuer host and port).
const fcNginxConf = `worker_processes 1;
error_log stderr;
pid /tmp/nginx.pid;
events {}
http {
  access_log /dev/stdout;
  server {
    listen 8443 ssl;
    ssl_certificate /pki/cert.pem;
    ssl_certificate_key /pki/key.pem;
    location = /.well-known/openid-configuration {
      default_type application/json;
      return 200 '{"issuer":"https://$http_host","jwks_uri":"https://$http_host/jwks.json","id_token_signing_alg_values_supported":["ES256"]}';
    }
    location = /jwks.json {
      default_type application/json;
      return 200 '%s';
    }
    location / {
      return 404;
    }
  }
}
`

// fcNginxImage is the fake issuer's server, Docker's official nginx from
// mirror.gcr.io (no Docker Hub limit).
const (
	fcNginxRepo = "mirror.gcr.io/library/nginx"
	fcNginxTag  = "1.27-alpine"
)

// fcFixture is the exchange scenario's private manager and fake issuer.
type fcFixture struct {
	Base   string // the private manager, as the test host reaches it
	Proxy  string // Base behind a random X-Forwarded-For (xffProxy)
	Issuer string // https://<daemon address>:<port>, trusted by the private manager only
	Key    *identityKey
}

// fcStartIssuer starts, in the estate's primary daemon, an HTTPS issuer of
// the test's own (nginx with a certificate of a throwaway CA, serving the
// discovery document and the public key of a key generated here) and a
// manager of the test's own on the estate's Arcane version that trusts
// that CA (SSL_CERT_FILE), no local Docker, its data on tmpfs, trusting
// X-Forwarded-For. Everything is removed when t ends, images too when the
// daemon did not have them. ok is false when an image pull was excused
// (pv3Pull).
func fcStartIssuer(t *testing.T) (fx fcFixture, ok bool) {
	t.Helper()
	st := platformSetup(t, Local)
	if !pv3Pull(t, st, "", platformArcaneImage, estate.ArcaneVersion, true) || !pv3Pull(t, st, "", fcNginxRepo, fcNginxTag, true) {
		return fx, false
	}
	ip := platformDindIP(st)
	pki := platformNewTLS(st, ip)
	fx.Key = identityNewKey(t)
	jwks, err := json.Marshal(fx.Key.JWKS())
	if err != nil {
		t.Fatal(err)
	}

	vol := fcName(st, "pki")
	st.platformMust("volume.create", map[string]any{"name": vol, "labels": map[string]any{platformLabel: runID}})
	platformCleanup(st, "volume.delete", map[string]any{"volumeName": vol, "force": true})
	platformRunToExit(st, fcName(st, "seed"), map[string]any{
		"cmd": []any{"sh", "-c", `printf '%s' "$CA" > /pki/ca.pem && printf '%s' "$CRT" > /pki/cert.pem && ` +
			`printf '%s' "$KEY" > /pki/key.pem && printf '%s' "$CONF" > /pki/nginx.conf && chmod 644 /pki/*`},
		"env": []any{
			"CA=" + pki.CAPEM, "CRT=" + pki.CertPEM, "KEY=" + pki.KeyPEM,
			"CONF=" + fmt.Sprintf(fcNginxConf, jwks),
		},
		"hostConfig": map[string]any{"binds": []any{vol + ":/pki"}},
	})

	issuer := platformContainer(st, map[string]any{
		"name": fcName(st, "issuer"), "image": fcNginxRepo + ":" + fcNginxTag,
		"entrypoint": []any{"nginx"}, "cmd": []any{"-c", "/pki/nginx.conf", "-g", "daemon off;"},
		"ports":      map[string]any{"8443": ""},
		"hostConfig": map[string]any{"binds": []any{vol + ":/pki:ro"}},
	})
	fx.Issuer = "https://" + net.JoinHostPort(ip, strconv.Itoa(platformPublicPort(st, issuer, 8443)))
	fcAwaitIssuer(st, fx.Issuer, pki.CAPEM, issuer)

	mgr := platformContainer(st, map[string]any{
		"name": fcName(st, "manager"), "image": platformArcaneImage + ":" + estate.ArcaneVersion,
		"env": []any{
			"ARCANE_ENCRYPTION_KEY=arcane-mcp-e2e-federated-manager-32",
			"ARCANE_DEFAULT_ADMIN_PASSWORD=" + platformPrivatePassword,
			"ARCANE_APP_URL=http://localhost:3552",
			"ARCANE_LOCAL_DOCKER_ENABLED=false",
			"ARCANE_ANALYTICS_ENABLED=false", "ARCANE_UPDATE_CHECK_ENABLED=false",
			"ARCANE_TRUSTED_PROXIES=0.0.0.0/0,::/0",
			"SSL_CERT_FILE=/pki/ca.pem",
		},
		"ports": map[string]any{"3552": ""},
		"hostConfig": map[string]any{
			"binds":  []any{vol + ":/pki:ro"},
			"mounts": []any{map[string]any{"type": "tmpfs", "source": "", "target": "/app/data"}},
		},
	})
	fx.Base = "http://" + net.JoinHostPort(ip, strconv.Itoa(platformPublicPort(st, mgr, 3552)))
	if last, healthy := platformHealthy(st, fx.Base, 3*time.Minute); !healthy {
		logs := st.platformMust("container.logs", map[string]any{"containerId": mgr, "tail": "60"})
		t.Fatalf("private manager %s not healthy (%s): %v", fx.Base, last, logs)
	}
	fx.Proxy = xffProxy(st, fx.Base)
	return fx, true
}

// fcAwaitIssuer waits until the issuer serves its discovery document over
// TLS with the throwaway CA, naming itself.
func fcAwaitIssuer(t *T, issuer, caPEM, ctrID string) {
	t.Helper()
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(caPEM)) {
		t.Fatal("the throwaway CA does not parse")
	}
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}
	var last string
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		var doc struct {
			Issuer string `json:"issuer"`
		}
		req, err := http.NewRequestWithContext(t.Ctx(), http.MethodGet, issuer+"/.well-known/openid-configuration", http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err == nil {
			raw, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK && json.Unmarshal(raw, &doc) == nil && doc.Issuer == issuer {
				return
			}
			last = fmt.Sprintf("%d %.200s", resp.StatusCode, raw)
		} else {
			last = err.Error()
		}
		time.Sleep(time.Second)
	}
	logs := t.platformMust("container.logs", map[string]any{"containerId": ctrID, "tail": "40"})
	t.Fatalf("fake issuer %s not serving its discovery document (%s): %v", issuer, last, logs)
}

// fcBearer answers the status of GET base+path with token as a Bearer.
func fcBearer(t *T, base, token, path string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Ctx(), http.MethodGet, base+path, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s with the exchanged token: %v", path, err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode
}

// fcWantBearer waits until GET path with token answers want.
func fcWantBearer(t *T, base, token, path string, want int, what string) {
	t.Helper()
	t.Eventually(15*time.Second, fmt.Sprintf("%s: GET %s with the exchanged token to answer %d", what, path, want), func() bool {
		return fcBearer(t, base, token, path) == want
	})
}

// TestFederatedCredentialV3_Exchange covers successful exchanges on a
// private manager trusting an issuer of the test's own: the token's
// lifetime and type, what the role lets it do, the replay guard, the
// reasons in the events, lastUsedAt, a role change reaching a live token,
// enabled false revoking it for good, delete revoking the next one, and an
// environment's deletion taking its scoped rule with it.
func TestFederatedCredentialV3_Exchange(t *testing.T) {
	fx, ok := fcStartIssuer(t)
	if !ok {
		return
	}
	platformEachPrivateSurface(t, fx.Proxy, func(t *T) {
		fcExchange(t, fx)
		fcEnvironmentCascade(t, fx)
	})
}

// fcExchange is one surface of TestFederatedCredentialV3_Exchange.
func fcExchange(t *T, fx fcFixture) {
	t.Helper()
	rUsers, _ := fcRole(t, "users", "users:list")
	rSettings, _ := fcRole(t, "settings", "settings:read")
	aud := fcName(t, "aud")
	repo := "mcpe2e/" + t.Surface + "/"
	fc := fcCreate(t, map[string]any{
		"name": fcName(t, "x"), "issuerUrl": fx.Issuer + "/", "audiences": []any{aud},
		"subjectClaim": "ci.repo", "subjectMatch": repo + "*", "matchType": "glob",
		"roleId": rUsers, "enabled": true, "tokenTtlSeconds": 120,
	})
	id := Str(fc, "id")
	if Str(fc, "issuerUrl") != fx.Issuer || Str(fc, "lastUsedAt") != "" {
		t.Fatalf("create = %v", fc)
	}
	mint := func(sub, repoClaim string) string {
		return fx.Key.JWT(t.T, fcClaims(fx.Issuer, aud, sub, map[string]any{"ci": map[string]any{"repo": repoClaim}}))
	}

	// A token whose nested claim does not match the glob is refused.
	other := fcName(t, "sub-other")
	fcWant(t, "token_exchange of a token the rule does not match",
		t.MustFail("federated_credential.token_exchange", map[string]any{"subjectToken": mint(other, "elsewhere/main")}, false), "invalid_grant")
	fcWantEvent(t, other, "failure", "no_matching_credential")

	sub := fcName(t, "sub-ok")
	subject := mint(sub, repo+"main")
	ex := t.Must("federated_credential.token_exchange", map[string]any{"subjectToken": subject})
	token := Str(ex, "access_token")
	exp, _ := strconv.Atoi(Str(ex, "expires_in"))
	if token == "" || Str(ex, "token_type") != "Bearer" || Str(ex, "issued_token_type") != "urn:ietf:params:oauth:token-type:access_token" || exp < 1 || exp > 120 {
		t.Fatalf("token_exchange = %v (expires_in %d, want 1 to 120)", ex, exp)
	}
	ev := fcWantEvent(t, sub, "success", "matched")
	if Str(ev, "resourceId") != id || Str(ev, "resourceName") != fcName(t, "x") || !fcServiceUser.MatchString(Str(ev, "username")) {
		t.Fatalf("success event = %v", ev)
	}
	fcWantBearer(t, fx.Base, token, "/api/users", http.StatusOK, "the rule's role grants users:list")
	fcWantBearer(t, fx.Base, token, "/api/federated/credentials", http.StatusForbidden, "the rule's role lacks federated:list")
	t.Eventually(30*time.Second, "lastUsedAt after the exchange", func() bool {
		return Str(t.Must("federated_credential.get", map[string]any{"id": id}), "lastUsedAt") != ""
	})

	fcWant(t, "a replayed subject token",
		t.MustFail("federated_credential.token_exchange", map[string]any{"subjectToken": subject}, false), "invalid_grant")
	fcWantReplay(t, sub)

	// A new role reaches the live token on its next request.
	t.Must("federated_credential.update", map[string]any{"id": id, "roleId": rSettings})
	fcWantBearer(t, fx.Base, token, "/api/users", http.StatusForbidden, "the new role lacks users:list")

	// enabled false revokes the token for good.
	fcWant(t, "update enabled false without confirm",
		t.MustFail("federated_credential.update", map[string]any{"id": id, "enabled": false}, false), "destructive when", fcUpdateNote)
	fcWantBearer(t, fx.Base, token, "/api/users", http.StatusForbidden, "a refused update keeps the token")
	t.MustConfirm("federated_credential.update", map[string]any{"id": id, "enabled": false, "roleId": rUsers})
	fcWantBearer(t, fx.Base, token, "/api/users", http.StatusUnauthorized, "enabled false revokes the token")
	t.Must("federated_credential.update", map[string]any{"id": id, "enabled": true})
	fcWantBearer(t, fx.Base, token, "/api/users", http.StatusUnauthorized, "enabling again does not restore the token")

	ex = t.Must("federated_credential.token_exchange", map[string]any{"subjectToken": mint(fcName(t, "sub-again"), repo+"dev")})
	again := Str(ex, "access_token")
	fcWantBearer(t, fx.Base, again, "/api/users", http.StatusOK, "a token exchanged after enabling again")

	fcWant(t, "delete without confirm", t.MustFail("federated_credential.delete", map[string]any{"id": id}, false), fcDeleteNote)
	t.MustConfirm("federated_credential.delete", map[string]any{"id": id})
	fcWantBearer(t, fx.Base, again, "/api/users", http.StatusUnauthorized, "delete revokes the rule's tokens")
	fcWant(t, "get after delete", t.MustFail("federated_credential.get", map[string]any{"id": id}, false), "404")
}

// fcWantReplay waits for the token_replay_rejected event of sub (the
// replay is the second exchange of that subject token).
func fcWantReplay(t *T, sub string) {
	t.Helper()
	t.Eventually(30*time.Second, "the token_replay_rejected event of "+sub, func() bool {
		items := Items(t.Must("event.list", map[string]any{"type": "federated.exchange", "sort": "timestamp", "order": "desc", "limit": 100}))
		for _, it := range items {
			if Str(it, "metadata.subject") == sub && Str(it, "metadata.reason") == "token_replay_rejected" && Str(it, "metadata.result") == "failure" {
				return true
			}
		}
		return false
	})
}

// fcEnvironmentCascade checks that deleting the environment a rule is
// scoped to deletes the rule (on the private manager, with an environment
// of its own).
func fcEnvironmentCascade(t *T, fx fcFixture) {
	t.Helper()
	env := t.Must("environment.create", map[string]any{"name": fcName(t, "env")})
	envID := Str(env, "id")
	if envID == "" {
		t.Fatalf("environment.create = %v", env)
	}
	platformCleanup(t, "environment.delete", map[string]any{"environmentId": envID})
	rid, _ := fcRole(t, "scoped", "settings:read")
	fc := fcCreate(t, map[string]any{
		"name": fcName(t, "scoped"), "issuerUrl": fx.Issuer, "audiences": []any{"a"}, "subjectMatch": "x", "roleId": rid, "environmentId": envID,
	})
	if Str(fc, "environmentId") != envID || Str(fc, "environmentName") != fcName(t, "env") {
		t.Fatalf("create scoped to %s = %v", envID, fc)
	}
	t.MustConfirm("environment.delete", map[string]any{"environmentId": envID})
	fcWant(t, "get of a rule whose environment was deleted",
		t.MustFail("federated_credential.get", map[string]any{"id": Str(fc, "id")}, false), "404")
}
