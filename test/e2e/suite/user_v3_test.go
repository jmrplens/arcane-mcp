// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// Scenarios of the user domain on Arcane v3.2.1. Users belong to a manager,
// not to an environment, and the suite itself acts as the estate's
// administrator: these scenarios never touch that account (on manager a or
// b), its password or its API keys. Every user they create is named
// mcpe2e-user-<run>-<surface>-<label>, with an email at example.com, and
// deleted at the end. Logins go through identityAs, so each one has a
// random X-Forwarded-For (Arcane's per-IP login limit), and stay few.
//
// user.ldap_sync runs on manager b against an OpenLDAP server the scenario
// starts on the estate's primary daemon (bitnamilegacy/openldap from
// mirror.gcr.io, users made from its environment), with manager b's LDAP
// settings read first and restored afterwards.

// usrUnknownID is a version 4 UUID no user has.
const usrUnknownID = "5d1e7c3a-2b4f-4a8e-9c61-7f0a3b2d9e14"

// usrNewPassword is a second password meeting the default policy.
const usrNewPassword = "Mcp-E2e-Reset-2026?"

// usrUUID is the shape of the IDs Arcane gives users.
var usrUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// usrPrefix is the name prefix of this domain's users on one surface.
func usrPrefix(t *T) string {
	return fmt.Sprintf("mcpe2e-user-%s-%s-", runID, t.Surface[:3])
}

// usrWant fails t unless msg holds every one of wants, ignoring case.
func usrWant(t *T, what, msg string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(strings.ToLower(msg), strings.ToLower(w)) {
			t.Fatalf("%s: %q lacks %q", what, msg, w)
		}
	}
}

// usrCreate creates user prefix+label with identityPassword and an email
// at example.com, checks the answer and registers its delete.
func usrCreate(t *T, label string) identityUser {
	t.Helper()
	name := usrPrefix(t) + label
	got := t.Must("user.create", map[string]any{
		"username": name, "password": identityPassword, "displayName": "E2E " + label, "email": name + "@example.com",
	})
	id := Str(got, "id")
	if !usrUUID.MatchString(id) || Str(got, "username") != name || Str(got, "email") != name+"@example.com" {
		t.Fatalf("user.create %s = %s", name, coreJSON(got))
	}
	t.Cleanup("user.delete", map[string]any{"userId": id})
	return identityUser{ID: id, Username: name, Password: identityPassword}
}

// usrNames is the usernames of a list answer's items, in order.
func usrNames(data map[string]any) []string {
	out := []string{}
	for _, it := range Items(data) {
		out = append(out, Str(it, "username"))
	}
	return out
}

// TestUserV3_Lifecycle creates, lists, reads, edits and deletes users of
// its own, with Arcane's refusals: conflicts, the password policy, the
// closed create and update schemas, the confirmation a password needs, the
// 403s a caller who is not a global admin meets, and the cascade of a
// delete to the user's API keys.
func TestUserV3_Lifecycle(t *testing.T) {
	EachSurface(t, func(t *T) {
		alpha, bravoID := usrLifeCreate(t)
		usrLifeList(t, alpha, bravoID)
		alpha = usrLifeUpdate(t, alpha, bravoID)
		keyed := usrLifeAvatarReset(t, alpha, bravoID)
		asC := usrLifeDelegated(t, bravoID)
		usrLifeDelete(t, alpha, bravoID, keyed, asC)
	})
}

// usrLifeCreate creates alpha (usrCreate) and bravo (username with spaces
// around it, no email), with the refusals of user.create: conflicts, the
// password policy, an invalid email and the closed schema.
func usrLifeCreate(t *T) (alpha identityUser, bravoID string) {
	t.Helper()
	p := usrPrefix(t)
	alpha = usrCreate(t, "alpha")
	got := t.Must("user.get", map[string]any{"userId": alpha.ID})
	if Str(got, "timeFormat") != "auto" || Str(got, "displayName") != "E2E alpha" || Str(got, "isGlobalAdmin") != "false" ||
		Str(got, "disabled") == "true" || Str(got, "canDelete") != "true" || Str(got, "ldapId") != "" ||
		len(Items(map[string]any{"items": got["roleAssignments"]})) != 0 {
		t.Fatalf("user.get of a new user = %s", coreJSON(got))
	}
	bravo := t.Must("user.create", map[string]any{"username": "  " + p + "bravo  ", "password": identityPassword})
	bravoID = Str(bravo, "id")
	t.Cleanup("user.delete", map[string]any{"userId": bravoID})
	if Str(bravo, "username") != p+"bravo" || Str(bravo, "email") != "" {
		t.Fatalf("user.create with spaces around the username = %s", coreJSON(bravo))
	}
	usrWant(t, "duplicate username", t.MustFail("user.create", map[string]any{
		"username": alpha.Username, "password": identityPassword,
	}, false), "username already in use")
	usrWant(t, "duplicate username in capitals", t.MustFail("user.create", map[string]any{
		"username": strings.ToUpper(alpha.Username), "password": identityPassword,
	}, false), "username already in use")
	usrWant(t, "duplicate email", t.MustFail("user.create", map[string]any{
		"username": p + "dup", "password": identityPassword, "email": strings.ToUpper(alpha.Username) + "@EXAMPLE.COM",
	}, false), "email already in use")
	usrWant(t, "short password", t.MustFail("user.create", map[string]any{
		"username": p + "short", "password": "Short-Pas1!",
	}, false), "at least 12 characters")
	usrWant(t, "invalid email", t.MustFail("user.create", map[string]any{
		"username": p + "mail", "password": identityPassword, "email": "not-an-email",
	}, false), "valid email")
	usrWant(t, "create with preferences", t.MustFail("user.create", map[string]any{
		"username": p + "prefs", "password": identityPassword, "preferences": map[string]any{"themeMode": "dark"},
	}, false), "preferences")
	if FindItem(Items(t.Must("user.list", map[string]any{"search": p, "limit": -1})), "username", p+"prefs") != nil {
		t.Fatal("a refused user.create left a user behind")
	}
	return alpha, bravoID
}

// usrLifeList checks user.list's search, sort both ways, every page and an
// unknown sort field, and user.get of an unknown id.
func usrLifeList(t *T, alpha identityUser, bravoID string) {
	t.Helper()
	p := usrPrefix(t)
	asc := usrNames(t.Must("user.list", map[string]any{"search": p, "sort": "username", "order": "asc"}))
	if strings.Join(asc, ",") != alpha.Username+","+p+"bravo" {
		t.Fatalf("user.list search %s sort username asc = %v", p, asc)
	}
	desc := usrNames(t.Must("user.list", map[string]any{"search": p, "sort": "username", "order": "desc"}))
	if strings.Join(desc, ",") != p+"bravo,"+alpha.Username {
		t.Fatalf("user.list sort username desc = %v", desc)
	}
	all := t.Must("user.list", map[string]any{"limit": -1})
	if FindItem(Items(all), "id", alpha.ID) == nil || FindItem(Items(all), "id", bravoID) == nil {
		t.Fatalf("user.list limit -1 misses the new users: %v", usrNames(all))
	}
	if n := len(Items(t.Must("user.list", map[string]any{"search": p, "sort": "no-such-field"}))); n != 2 {
		t.Fatalf("user.list with an unknown sort field lists %d users, want 2", n)
	}
	usrWant(t, "user.get of an unknown id", t.MustFail("user.get", map[string]any{"userId": usrUnknownID}, false), "not found")
}

// usrLifeUpdate edits alpha without a password (no confirmation, only the
// fields sent), renames it and clears its email, with the refusals of
// user.update: conflicts, the closed schema, an unknown id and a password
// for your own user. It returns alpha renamed.
func usrLifeUpdate(t *T, alpha identityUser, bravoID string) identityUser {
	t.Helper()
	p := usrPrefix(t)
	upd := t.Must("user.update", map[string]any{
		"userId": alpha.ID, "displayName": "Alpha " + t.Surface, "locale": "de", "timeFormat": "12h",
	})
	if Str(upd, "displayName") != "Alpha "+t.Surface || Str(upd, "locale") != "de" || Str(upd, "timeFormat") != "12h" ||
		Str(upd, "email") != alpha.Username+"@example.com" {
		t.Fatalf("user.update = %s", coreJSON(upd))
	}
	renamed := p + "alpha2"
	upd = t.Must("user.update", map[string]any{"userId": alpha.ID, "username": renamed, "email": ""})
	if Str(upd, "username") != renamed || Str(upd, "email") != "" || Str(upd, "displayName") != "Alpha "+t.Surface {
		t.Fatalf("user.update username and empty email = %s", coreJSON(upd))
	}
	alpha.Username = renamed
	usrWant(t, "rename to a taken username", t.MustFail("user.update", map[string]any{
		"userId": bravoID, "username": renamed,
	}, false), "username already in use")
	usrWant(t, "rename to a taken username in capitals", t.MustFail("user.update", map[string]any{
		"userId": bravoID, "username": strings.ToUpper(renamed),
	}, false), "username already in use")
	t.Must("user.update", map[string]any{"userId": bravoID, "email": p + "bravo@example.com"})
	usrWant(t, "an email another user has", t.MustFail("user.update", map[string]any{
		"userId": alpha.ID, "email": p + "BRAVO@example.com",
	}, false), "email already in use")
	usrWant(t, "update with fontSize", t.MustFail("user.update", map[string]any{
		"userId": alpha.ID, "fontSize": "large",
	}, false), "fontSize")
	usrWant(t, "update of an unknown id", t.MustFail("user.update", map[string]any{
		"userId": usrUnknownID, "displayName": "nobody",
	}, false), "not found")
	me := t.Must("auth.me", nil)
	usrWant(t, "your own password", t.MustFail("user.update", map[string]any{
		"userId": Str(me, "id"), "password": "Arcane-e2e-admin1",
	}, true), "auth/password")
	return alpha
}

// usrLifeAvatarReset reads alpha's avatar as alpha, who holds no role
// (the route is public), gives alpha a personal key, then replaces alpha's
// password: the call needs confirm, ends alpha's session and leaves the
// key working. It returns a caller with that key.
func usrLifeAvatarReset(t *T, alpha identityUser, bravoID string) *T {
	t.Helper()
	p := usrPrefix(t)
	as := identitySession(t, alpha)
	if Str(as.Must("auth.me", nil), "id") != alpha.ID {
		t.Fatal("auth.me as the new user")
	}
	as.Must("auth.avatar_upload", map[string]any{"file": map[string]any{
		"filename": "avatar.png", "contentBase64": base64.StdEncoding.EncodeToString(identityPNG),
	}})
	av := as.Must("user.avatar", map[string]any{"userId": alpha.ID})
	if Str(av, "contentType") != "image/png" || Str(av, "bytes") != strconv.Itoa(len(identityPNG)) {
		t.Fatalf("user.avatar = %s, want image/png of %d bytes", coreJSON(av), len(identityPNG))
	}
	as.MustFail("user.list", nil, false) // no role: no users:list
	usrWant(t, "avatar of a user without one", t.MustFail("user.avatar", map[string]any{"userId": bravoID}, false), "no custom avatar")
	usrWant(t, "avatar of an unknown user", t.MustFail("user.avatar", map[string]any{"userId": usrUnknownID}, false), "not found")

	// A personal key, to watch the delete cascade.
	mine := as.Must("api_key.my_create", map[string]any{"name": p + "key"})
	keyed := identityAs(t, arcane.Options{APIKey: Str(mine, "key")})

	// update with a password: confirmation, then the session ends.
	msg := t.MustFail("user.update", map[string]any{"userId": alpha.ID, "password": usrNewPassword}, false)
	usrWant(t, "password without confirm", msg, "destructive when", "revokes every session")
	reset := t.MustConfirm("user.update", map[string]any{"userId": alpha.ID, "password": usrNewPassword})
	if Str(reset, "id") != alpha.ID || Str(reset, "requiresPasswordChange") == "true" {
		t.Fatalf("user.update with a password = %s", coreJSON(reset))
	}
	as.MustFail("auth.me", nil, false)
	if Str(identityAs(t, arcane.Options{Username: alpha.Username, Password: usrNewPassword}).Must("auth.me", nil), "id") != alpha.ID {
		t.Fatal("auth.me with the new password")
	}
	if Str(keyed.Must("auth.me", nil), "id") != alpha.ID {
		t.Fatal("the personal key stopped working after a password reset")
	}
	return keyed
}

// usrLifeDelegated gives charlie a role with users:list, read, update and
// delete and makes delta a global admin: charlie edits bravo but meets 403
// on delta and on bravo's password. It returns charlie's session.
func usrLifeDelegated(t *T, bravoID string) *T {
	t.Helper()
	p := usrPrefix(t)
	role := t.Must("role.create", map[string]any{
		"name": p + "role", "description": "e2e user manager",
		"permissions": []any{"users:list", "users:read", "users:update", "users:delete"},
	})
	roleID := Str(role, "id")
	t.Cleanup("role.delete", map[string]any{"id": roleID})
	charlie := usrCreate(t, "charlie")
	t.MustConfirm("role.user_assignments_set", map[string]any{
		"userId": charlie.ID, "assignments": []any{map[string]any{"roleId": roleID}},
	})
	delta := usrCreate(t, "delta")
	t.MustConfirm("role.user_assignments_set", map[string]any{
		"userId": delta.ID, "assignments": []any{map[string]any{"roleId": "role_admin"}},
	})
	cg := t.Must("user.get", map[string]any{"userId": charlie.ID})
	if !strings.Contains(Str(cg, "roleAssignments"), roleID) || !strings.Contains(Str(cg, "roleAssignments"), `"manual"`) ||
		!strings.Contains(Str(cg, "permissionsByEnv"), "users:update") {
		t.Fatalf("user.get after a role assignment = %s", coreJSON(cg))
	}
	asC := identitySession(t, charlie)
	if Str(asC.Must("user.get", map[string]any{"userId": delta.ID}), "isGlobalAdmin") != "true" {
		t.Fatal("user.get of a global admin")
	}
	if Str(asC.Must("user.update", map[string]any{"userId": bravoID, "displayName": "By charlie"}), "displayName") != "By charlie" {
		t.Fatal("user.update by a users:update holder")
	}
	usrWant(t, "edit of a global admin", asC.MustFail("user.update", map[string]any{
		"userId": delta.ID, "displayName": "nope",
	}, false), "insufficient privilege")
	usrWant(t, "another user's password", asC.MustFail("user.update", map[string]any{
		"userId": bravoID, "password": usrNewPassword,
	}, true), "insufficient privilege")
	usrWant(t, "delete of a global admin", asC.MustFail("user.delete", map[string]any{"userId": delta.ID}, true), "insufficient privilege")
	if Str(t.Must("user.get", map[string]any{"userId": delta.ID}), "displayName") != "E2E delta" {
		t.Fatal("a refused user.update changed the global admin")
	}
	return asC
}

// usrLifeDelete deletes alpha (confirmation, gone, its key with it) and
// lets charlie delete bravo.
func usrLifeDelete(t *T, alpha identityUser, bravoID string, keyed, asC *T) {
	t.Helper()
	p := usrPrefix(t)
	usrWant(t, "delete without confirm", t.MustFail("user.delete", map[string]any{"userId": alpha.ID}, false), "deleted for good")
	del := t.MustConfirm("user.delete", map[string]any{"userId": alpha.ID})
	usrWant(t, "user.delete", Str(del, "message"), "deleted")
	usrWant(t, "user.get of a deleted user", t.MustFail("user.get", map[string]any{"userId": alpha.ID}, false), "not found")
	t.Eventually(15*time.Second, "the deleted user's key to stop working", func() bool {
		return keyed.Call("auth.me", nil, false).IsError
	})
	keyed.MustFail("auth.me", nil, false)
	usrWant(t, "delete of an unknown id", t.MustFail("user.delete", map[string]any{"userId": usrUnknownID}, true), "not found")
	asC.MustConfirm("user.delete", map[string]any{"userId": bravoID})
	if FindItem(Items(t.Must("user.list", map[string]any{"search": p})), "id", bravoID) != nil {
		t.Fatal("user.list still shows the user charlie deleted")
	}
}

// usrLDAP is an OpenLDAP server of the scenario's own on the estate's
// primary daemon.
type usrLDAP struct {
	t        *T
	id       string
	url      string
	root     string
	password string
}

// usrLDAPImage is the OpenLDAP image, from Google's Docker Hub mirror.
const (
	usrLDAPImage = "mirror.gcr.io/bitnamilegacy/openldap"
	usrLDAPTag   = "2.6"
)

// usrStartLDAP starts the server with the given users under
// ou=users,dc=example,dc=com (throwaway passwords: Arcane never binds as
// them here) and waits until its final slapd answers.
//
// The image's setup (entrypoint.sh running setup.sh) starts a first slapd
// on the same port, adds the users with it and stops it, and only then
// run.sh execs the slapd that serves: in between the port refuses
// connections for a second or two, so an answer alone does not mean the
// server is up. The wait also asks that PID 1 be slapd, which holds only
// after that exec.
func usrStartLDAP(t *T, users []string) *usrLDAP {
	t.Helper()
	pull := mustPull(t, map[string]any{"imageName": usrLDAPImage, "tag": usrLDAPTag})
	if s := Str(pull, "status"); s != "completed" {
		t.Fatalf("image.pull %s = %v", usrLDAPImage, pull)
	}
	if t.Surface == "individual" {
		// The last surface takes the image away after its container.
		t.Cleanup("image.delete", map[string]any{"imageId": usrLDAPImage + ":" + usrLDAPTag})
	}
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	l := &usrLDAP{t: t, root: "dc=example,dc=com", password: "Ldap-" + hex.EncodeToString(b)}
	passwords := make([]string, len(users))
	for i := range users {
		passwords[i] = l.password + strconv.Itoa(i)
	}
	name := usrPrefix(t) + "ldap"
	l.id = usrCreateStarted(t, name, map[string]any{
		"name":  name,
		"image": usrLDAPImage + ":" + usrLDAPTag,
		"env": []any{
			"LDAP_ROOT=" + l.root, "LDAP_ADMIN_USERNAME=admin", "LDAP_ADMIN_PASSWORD=" + l.password,
			"LDAP_USERS=" + strings.Join(users, ","), "LDAP_PASSWORDS=" + strings.Join(passwords, ","),
			"LDAP_PORT_NUMBER=1389",
		},
		"ports":  map[string]any{"1389": ""},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
	})
	var port string
	t.Eventually(60*time.Second, "the LDAP server's published port", func() bool {
		it := FindItem(Items(t.Must("container.list", map[string]any{"search": name})), "names", name)
		ports, _ := it["ports"].([]any)
		for _, p := range ports {
			pm, _ := p.(map[string]any)
			if Str(pm, "privatePort") == "1389" && Str(pm, "publicPort") != "" && Str(pm, "publicPort") != "0" {
				port = Str(pm, "publicPort")
				return true
			}
		}
		return false
	})
	l.url = "ldap://docker:" + port
	t.Eventually(90*time.Second, "the LDAP server's final slapd to answer", func() bool {
		cmd := `[ "$(cat /proc/1/comm)" = slapd ] && ` + l.search("(uid="+users[0]+")")
		out := t.Must("container.exec", map[string]any{"containerId": l.id, "command": cmd})
		return Str(out, "exitCode") == "0" && strings.Contains(Str(out, "output"), "uid: "+users[0])
	})
	return l
}

// usrStartTimedOut is the answer of a container.create whose start ran past
// Arcane's container operation timeout (60 s by default): a loaded Docker
// daemon (a GitHub runner, seen in CI) can take longer to start the
// OpenLDAP image, and Arcane's own clean-up of the created container may
// then time out too.
var usrStartTimedOut = regexp.MustCompile(`failed to start container: .*(context deadline exceeded|Client\.Timeout)`)

// usrNameInUse is Docker's answer to a create whose name another container
// holds.
var usrNameInUse = regexp.MustCompile(`(?i)name .* is already in use`)

// usrFindByName looks the container up by name on a daemon that may still
// be too loaded to answer: a get that fails other than with not found is
// asked again for up to 90 seconds. It returns the container's ID, or gone
// when the daemon says there is none.
func usrFindByName(t *T, name string) (id string, gone bool) {
	t.Helper()
	usrWaitFor(t, 90*time.Second, "container.get "+name+" to answer", func() (bool, string) {
		got := t.Call("container.get", map[string]any{"containerId": name}, false)
		if !got.IsError {
			id = Str(got.Data, "id")
			return id != "", "container.get: no id in " + coreJSON(got.Data)
		}
		low := strings.ToLower(got.Text)
		gone = statusOf(got.Text) == 404 || strings.Contains(low, "no such container") || strings.Contains(low, "not found")
		return gone, "container.get: " + got.Text
	})
	return id, gone
}

// usrWaitFor asks fn once a second until it reports done, timeout passes or
// the surface's context ends, and fails with fn's last answer in the two
// latter cases: on a loaded daemon that answer says why, where a bare
// timeout or a context deadline in the next call would not.
func usrWaitFor(t *T, timeout time.Duration, what string, fn func() (done bool, last string)) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		done, last := fn()
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s, last answer: %s", timeout, what, last)
		}
		select {
		case <-t.Ctx().Done():
			t.Fatalf("the surface's context ended (%v) waiting for %s, last answer: %s", t.Ctx().Err(), what, last)
		case <-tick.C:
		}
	}
}

// usrRecoveryReserve is the time the surface's context must still have to
// create the container again: a create that runs into Arcane's start
// deadline (60 s), a lookup (up to 90 s) and the wait for it to run (up to
// 2 minutes).
const usrRecoveryReserve = 5 * time.Minute

// usrCreateStarted runs container.create (create and start) for name and
// returns the container's ID, registering its deletion. A start that timed
// out is not the scenario's subject: the container is then found by name
// and started (or created again if Arcane removed it), and must be running
// within two minutes.
func usrCreateStarted(t *T, name string, params map[string]any) string {
	t.Helper()
	for attempt := 1; ; attempt++ {
		res := t.Attempt("container.create", params, false)
		if !res.IsError {
			id := Str(res.Data, "id")
			if id == "" {
				t.Fatalf("container.create %s = %v", name, res.Data)
			}
			t.Cleanup("container.delete", map[string]any{"containerId": id, "force": true})
			return id
		}
		// After a timed-out start, a create again can meet the container the
		// lookup below did not see: its name is then in use.
		if !usrStartTimedOut.MatchString(res.Text) && (attempt == 1 || !usrNameInUse.MatchString(res.Text)) {
			t.Fatalf("container.create %s: %s", name, res.Text)
		}
		t.Logf("container.create %s: the start timed out or the name is taken (attempt %d), checking the container: %s", name, attempt, res.Text)
		id, gone := usrFindByName(t, name)
		if gone {
			if attempt == 3 {
				t.Fatalf("container.create %s timed out %d times and left no container", name, attempt)
			}
			if dl, ok := t.Ctx().Deadline(); ok && time.Until(dl) < usrRecoveryReserve {
				t.Fatalf("container.create %s timed out (attempt %d), left no container, and the surface has %s, too little to create it again: %s",
					name, attempt, time.Until(dl).Round(time.Second), res.Text)
			}
			continue
		}
		t.Cleanup("container.delete", map[string]any{"containerId": id, "force": true})
		usrStartSlow(t, name, id)
		return id
	}
}

// usrStartSlow starts the container id that a timed-out create left behind
// and waits for it to run. The daemon may still be too loaded to answer a
// get or a start: both are asked again until two minutes pass.
func usrStartSlow(t *T, name, id string) {
	t.Helper()
	usrWaitFor(t, 2*time.Minute, "the slow container "+name+" to run", func() (bool, string) {
		got := t.Attempt("container.get", map[string]any{"containerId": id}, false)
		if got.IsError {
			return false, "container.get: " + got.Text
		}
		if Str(got.Data, "state.running") == "true" {
			return true, ""
		}
		last := "container.get: state " + Str(got.Data, "state.status")
		if st := t.Attempt("container.lifecycle", map[string]any{"action": "start", "containerId": id}, false); st.IsError {
			last += ", start: " + st.Text
		}
		return false, last
	})
}

// search is an ldapsearch command line run inside the server.
func (l *usrLDAP) search(filter string) string {
	return fmt.Sprintf("ldapsearch -x -LLL -H ldap://127.0.0.1:1389 -D cn=admin,%s -w %s -b %s '%s' uid entryUUID",
		l.root, l.password, l.root, filter)
}

// remove deletes the entry of user from the directory.
func (l *usrLDAP) remove(user string) {
	l.t.Helper()
	cmd := fmt.Sprintf("ldapdelete -x -H ldap://127.0.0.1:1389 -D cn=admin,%[1]s -w %[2]s cn=%[3]s,ou=users,%[1]s",
		l.root, l.password, user)
	out := l.t.Must("container.exec", map[string]any{"containerId": l.id, "command": cmd})
	if Str(out, "exitCode") != "0" {
		l.t.Fatalf("ldapdelete %s = %v", user, out)
	}
}

// usrAuthSettings is manager b's authentication settings, key to value.
func usrAuthSettings(t *T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, it := range SettingsItems(t.Must("settings.authentication_get", nil)) {
		out[Str(it, "key")] = Str(it, "value")
	}
	return out
}

// usrLDAPKeys are the settings the LDAP scenario changes.
var usrLDAPKeys = []string{
	"ldapEnabled", "ldapUrl", "ldapStartTls", "ldapBindDn", "ldapBindPassword", "ldapBase", "ldapUserSearchFilter",
	"ldapAttributeUserUniqueIdentifier", "ldapAttributeUserUsername", "ldapAttributeUserEmail",
	"ldapAttributeUserDisplayName", "ldapSoftDeleteUsers",
}

// usrByName is the users of a list answer by username.
func usrByName(t *T, search string) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, it := range Items(t.Must("user.list", map[string]any{"search": search, "limit": -1})) {
		out[Str(it, "username")] = it
	}
	return out
}

// usrLDAPConfigure points manager b at l, registers the restore of every
// key it changes to orig and returns that restore body.
func usrLDAPConfigure(t *T, l *usrLDAP, orig map[string]string) map[string]any {
	t.Helper()
	restore := map[string]any{}
	for _, k := range usrLDAPKeys {
		restore[k] = orig[k]
	}
	t.Cleanup("settings.authentication_update", map[string]any{"body": restore})
	// ldapBindPassword replaces the stored secret: the update asks for
	// confirmation.
	t.MustConfirm("settings.authentication_update", map[string]any{"body": map[string]any{
		"ldapEnabled": "true", "ldapUrl": l.url, "ldapStartTls": "false",
		"ldapBindDn": "cn=admin," + l.root, "ldapBindPassword": l.password, "ldapBase": l.root,
		"ldapUserSearchFilter": "(objectClass=inetOrgPerson)", "ldapAttributeUserUniqueIdentifier": "entryUUID",
		"ldapAttributeUserUsername": "uid", "ldapAttributeUserEmail": "mail", "ldapAttributeUserDisplayName": "uid",
		"ldapSoftDeleteUsers": "true",
	}})
	if s := usrAuthSettings(t); s["ldapEnabled"] != "true" || s["ldapUrl"] != l.url {
		t.Fatalf("LDAP settings after the update: ldapEnabled %q ldapUrl %q", s["ldapEnabled"], s["ldapUrl"])
	}
	return restore
}

// usrLDAPFirstSync runs the first sync, checks that it created every one of
// users (enabled, with an ldapId, the uid as display name), registers their
// deletes after turning LDAP off, and returns their IDs in order.
func usrLDAPFirstSync(t *T, users []string) []string {
	t.Helper()
	usrWant(t, "ldap_sync", Str(t.MustConfirm("user.ldap_sync", nil), "message"), "LDAP sync completed")
	synced := usrByName(t, usrPrefix(t)+"l")
	ids := make([]string, 0, len(users))
	for _, u := range users {
		it := synced[u]
		if it == nil {
			t.Fatalf("user.list after ldap_sync misses %s: %v", u, synced)
		}
		ids = append(ids, Str(it, "id"))
		t.Cleanup("user.delete", map[string]any{"userId": Str(it, "id")})
		if Str(it, "ldapId") == "" || Str(it, "disabled") == "true" || Str(it, "displayName") != u {
			t.Fatalf("synced user %s = %s", u, coreJSON(it))
		}
	}
	// Run first: LDAP off before the synced users' deletes.
	t.Cleanup("settings.authentication_update", map[string]any{"body": map[string]any{"ldapEnabled": "false"}})
	return ids
}

// TestUserV3_LdapSync synchronizes manager b's users with an OpenLDAP
// server of its own: the sync creates the directory's users with their
// ldapId, LDAP users refuse a profile change and a delete while enabled,
// a user removed from the directory is disabled while ldapSoftDeleteUsers
// is on and deleted when it is off.
func TestUserV3_LdapSync(t *testing.T) {
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		p := usrPrefix(t)
		orig := usrAuthSettings(t)
		if orig["ldapEnabled"] == "true" || orig["ldapBindPassword"] != "" {
			t.Fatalf("manager b already has LDAP configured (ldapEnabled %q): this scenario restores only a blank configuration", orig["ldapEnabled"])
		}

		msg := t.MustFail("user.ldap_sync", nil, false)
		usrWant(t, "ldap_sync without confirm", msg, "no longer in the directory")
		usrWant(t, "ldap_sync with LDAP off", t.MustFail("user.ldap_sync", nil, true), "LDAP is not enabled")

		users := []string{p + "l1", p + "l2", p + "l3"}
		l := usrStartLDAP(t, users)
		restore := usrLDAPConfigure(t, l, orig)
		ids := usrLDAPFirstSync(t, users)
		id1, id2, id3 := ids[0], ids[1], ids[2]

		usrWant(t, "update of an LDAP user", t.MustFail("user.update", map[string]any{
			"userId": id1, "displayName": "local edit",
		}, false), "managed by LDAP")
		usrWant(t, "delete of an enabled LDAP user", t.MustFail("user.delete", map[string]any{"userId": id1}, true), "must be disabled")

		// Soft delete: the removed user is disabled, then deletable.
		l.remove(users[1])
		t.MustConfirm("user.ldap_sync", nil)
		g2 := t.Must("user.get", map[string]any{"userId": id2})
		if Str(g2, "disabled") != "true" {
			t.Fatalf("user removed from the directory after a soft-delete sync = %s", coreJSON(g2))
		}
		if Str(t.Must("user.get", map[string]any{"userId": id1}), "disabled") == "true" {
			t.Fatal("a user still in the directory was disabled")
		}
		t.MustConfirm("user.delete", map[string]any{"userId": id2})

		// Hard delete: with ldapSoftDeleteUsers off the user goes.
		t.Must("settings.authentication_update", map[string]any{"body": map[string]any{"ldapSoftDeleteUsers": "false"}})
		l.remove(users[2])
		t.MustConfirm("user.ldap_sync", nil)
		usrWant(t, "user removed with soft delete off", t.MustFail("user.get", map[string]any{"userId": id3}, false), "not found")

		// LDAP off: the remaining user can be deleted, the settings go back.
		t.Must("settings.authentication_update", map[string]any{"body": map[string]any{"ldapEnabled": "false"}})
		t.MustConfirm("user.delete", map[string]any{"userId": id1})
		// The restore carries ldapBindPassword (blank), so it asks.
		t.MustConfirm("settings.authentication_update", map[string]any{"body": restore})
		after := usrAuthSettings(t)
		for _, k := range usrLDAPKeys {
			if after[k] != orig[k] {
				t.Fatalf("setting %s = %q after the restore, was %q", k, after[k], orig[k])
			}
		}
	})
}
