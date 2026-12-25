// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// Scenarios of the scim domain on Arcane v3.5.0. There is one SCIM token
// and one scimEnabled setting per manager, so they run on a manager of
// their own inside the estate's primary daemon (its data on tmpfs, removed
// at the end), never on the estate's. The test plays the identity provider:
// it calls the SCIM routes with the token over plain HTTP. No message
// prints the token, or an answer that holds it.

// scimTokenName is the name Arcane gives the SCIM token's API key.
const scimTokenName = "SCIM Provisioning Token" // #nosec G101 -- a display name, not a credential.

// scimKey is the shape of the token.
var scimKey = regexp.MustCompile(`^arc_[0-9a-f]{64}$`)

// scimStartManager runs the private manager and returns its base URL as
// the test host reaches it, or "" when pulling its image was excused.
func scimStartManager(t *testing.T) string {
	t.Helper()
	h := newT(t, "dynamic", Options{Env: Local})
	if !pv3Pull(t, h, "", platformArcaneImage, estate.ArcaneVersion, true) {
		return ""
	}
	ip := platformDindIP(h)
	ctr := h.Call("container.create", map[string]any{
		"name":  fmt.Sprintf("mcpe2e-scim-%s-manager", runID),
		"image": platformArcaneImage + ":" + estate.ArcaneVersion,
		"env": []any{
			"ARCANE_ENCRYPTION_KEY=arcane-mcp-e2e-scim-manager-key32",
			"ARCANE_DEFAULT_ADMIN_PASSWORD=" + platformPrivatePassword,
			"ARCANE_APP_URL=http://localhost:3552",
			"ARCANE_LOCAL_DOCKER_ENABLED=false",
			"ARCANE_ANALYTICS_ENABLED=false", "ARCANE_UPDATE_CHECK_ENABLED=false",
		},
		"labels": map[string]any{platformLabel: runID},
		"ports":  map[string]any{"3552": ""},
		"hostConfig": map[string]any{
			"mounts": []any{map[string]any{"type": "tmpfs", "source": "", "target": "/app/data"}},
		},
	}, false)
	id := Str(ctr.Data, "id")
	if ctr.IsError || id == "" {
		t.Fatalf("container.create (SCIM manager): %s", ctr.Text)
	}
	h.Cleanup("container.delete", map[string]any{"containerId": id, "force": true, "volumes": true})
	base := "http://" + net.JoinHostPort(ip, strconv.Itoa(platformPublicPort(h, id, 3552)))
	platformAwaitHealth(h, base, 120*time.Second)
	return base
}

// scimServer is a caller of the private manager and what its server
// logged so far (empty in process, where only audit records are kept).
type scimServer struct {
	*T
	logs func() string
}

// scimConnect starts a server on surface for the private manager at base,
// logging at debug level, with the credentials of opts.
func scimConnect(ctx context.Context, t *testing.T, base, surface string, opts arcane.Options) scimServer {
	t.Helper()
	s := scimServer{logs: func() string { return "" }}
	var c *surfacecall.Caller
	var audit *harness.AuditLog
	if launcher != nil {
		rc := remoteCaller(ctx, t, harness.ServerConfig{
			ArcaneURL: base, APIKey: opts.APIKey, Username: opts.Username, Password: opts.Password,
			EnvironmentID: "0", Surface: surface, MaxDownloadBytes: 8 << 20, Timeout: 120 * time.Second,
			LogLevel: "debug", Extra: map[string]string{"ARCANE_MCP_AUDIT_LOG_ARG_NAMES": "on"},
		})
		c, audit, s.logs = rc.Caller, rc.Audit(), rc.Stderr
	} else {
		opts.BaseURL, opts.Timeout, opts.UserAgent = base, 120*time.Second, "arcane-mcp-e2e"
		client, err := arcane.New(opts)
		if err != nil {
			t.Fatal(err)
		}
		var policy toolutil.Policy
		audit = inProcAudit(&policy)
		deps := &toolutil.Deps{Client: client, EnvironmentID: "0", MaxDownloadBytes: 8 << 20}
		if c, err = surfacecall.Connect(ctx, surface, catalog, deps, policy); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
	}
	s.T = &T{T: t, Surface: surface, caller: c, audit: audit, env: Env{"private", "local"}, envID: "0", ctx: ctx}
	return s
}

// scimIDP is the identity provider: it sends SCIM requests to base.
type scimIDP struct {
	t    *T
	base string
}

// send makes one SCIM request with token and returns the status and the
// decoded answer.
func (p scimIDP) send(token, method, path string, body any) (status int, answer map[string]any) {
	p.t.Helper()
	var payload io.Reader = http.NoBody
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			p.t.Fatal(err)
		}
		payload = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(p.t.Ctx(), method, p.base+"/api/scim/v2"+path, payload)
	if err != nil {
		p.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/scim+json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		p.t.Fatalf("SCIM %s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		p.t.Fatalf("SCIM %s %s: %v", method, path, err)
	}
	if len(raw) > 0 {
		if err = json.Unmarshal(raw, &answer); err != nil {
			p.t.Fatalf("SCIM %s %s answered %d with no JSON", method, path, resp.StatusCode)
		}
	}
	return resp.StatusCode, answer
}

// want fails unless a read with token answers status.
func (p scimIDP) want(what, token string, status int) {
	p.t.Helper()
	if got, _ := p.send(token, http.MethodGet, "/ServiceProviderConfig", nil); got != status {
		p.t.Fatalf("SCIM with %s = %d, want %d", what, got, status)
	}
}

// create provisions a resource and returns its ID.
func (p scimIDP) create(token, path string, body map[string]any) string {
	p.t.Helper()
	status, answer := p.send(token, http.MethodPost, path, body)
	if status != http.StatusCreated || Str(answer, "id") == "" {
		p.t.Fatalf("SCIM POST %s = %d %v", path, status, answer)
	}
	return Str(answer, "id")
}

// scimRotate makes a new token, checks the answer's shape and that
// scim.config describes that token without showing it, and returns the key
// and its API key ID.
func scimRotate(t *T) (key, id string) {
	t.Helper()
	made := t.MustConfirm("scim.token_rotate", nil)
	key, id = Str(made, "key"), Str(made, "id")
	if !scimKey.MatchString(key) || id == "" {
		t.Fatalf("scim.token_rotate answers no arc_ key of 64 hex digits (length %d) or no id (%q)", len(key), id)
	}
	if Str(made, "name") != scimTokenName || !strings.HasPrefix(key, Str(made, "keyPrefix")) || Str(made, "userId") != "" || Str(made, "expiresAt") != "" {
		t.Fatalf("scim.token_rotate: name %q, userId %q, expiresAt %q, or a prefix that is not the key's", Str(made, "name"), Str(made, "userId"), Str(made, "expiresAt"))
	}
	res := t.MustResult("scim.config", nil, false)
	if strings.Contains(res.Text+coreJSON(res.Data), key) {
		t.Fatal("scim.config shows the token")
	}
	if Str(res.Data, "token.id") != id || Str(res.Data, "token.keyPrefix") != Str(made, "keyPrefix") {
		t.Fatalf("scim.config token = %s, want %s", Str(res.Data, "token.id"), id)
	}
	return key, id
}

// scimNoToken checks that scim.config describes no token.
func scimNoToken(t *T, when string) {
	t.Helper()
	cfg := t.Must("scim.config", nil)
	if _, has := cfg["token"]; has {
		t.Fatalf("scim.config %s still has a token: %s", when, coreJSON(cfg["token"]))
	}
	if got := Str(cfg, "baseUrl"); got != "http://localhost:3552/api/scim/v2" {
		t.Fatalf("scim.config baseUrl = %q, want ARCANE_APP_URL's", got)
	}
}

// TestSCIMV350 covers the scim domain, and what other domains do with the
// SCIM token and the users and groups provisioned with it.
func TestSCIMV350(t *testing.T) {
	base := scimStartManager(t)
	if base == "" {
		return
	}
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(tt *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			tt.Cleanup(cancel)
			s := scimConnect(ctx, tt, base, surface, arcane.Options{Username: platformPrivateUser, Password: platformPrivatePassword})
			idp := scimIDP{s.T, base}
			// The next surface starts from a manager without a token, and
			// with SCIM off, even when this one fails halfway.
			s.Cleanup("settings.authentication_update", settingUpdate("scimEnabled", "false"))
			s.Cleanup("scim.token_revoke", nil)

			first := scimFirstToken(s.T, idp)
			scimProvision(s.T, idp, first)
			second, id := scimSecondToken(s.T, idp, first)
			scimAsAPIKey(s.T, idp, second, id)
			expired, revoked := scimRevoke(s.T, idp)
			scimKeyOnly(s.T, base)

			s.Must("settings.authentication_update", settingUpdate("scimEnabled", "false"))
			for i, key := range []string{first, second, expired, revoked} {
				if strings.Contains(s.logs(), key) {
					tt.Fatalf("token %d reached the server's log", i+1)
				}
			}
		})
	}
}

// scimFirstToken makes the first token: refused without confirmation, and
// of no use until scimEnabled is on.
func scimFirstToken(t *T, idp scimIDP) string {
	t.Helper()
	scimNoToken(t, "of a manager without one")
	if msg := t.MustFail("scim.token_rotate", nil, false); !strings.Contains(msg, "stops working at once") {
		t.Fatalf("scim.token_rotate without confirm = %q", msg)
	}
	scimNoToken(t, "after a refused rotation")
	key, _ := scimRotate(t)
	idp.want("the token while SCIM is off", key, http.StatusForbidden)
	t.Must("settings.authentication_update", settingUpdate("scimEnabled", "true"))
	idp.want("the token", key, http.StatusOK)
	idp.want("another token", "arc_"+strings.Repeat("0", 64), http.StatusUnauthorized)
	return key
}

// scimProvision has the identity provider create a user and a group with
// that member, and reads both through the user and group domains. The
// membership's source is scim, and group.members_set leaves it alone.
func scimProvision(t *T, idp scimIDP, token string) {
	t.Helper()
	username, groupName := t.Name("scim-user"), t.Name("scim-group")
	userID := idp.create(token, "/Users", map[string]any{
		"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:User"}, "userName": username, "externalId": username + "-ext",
		"emails": []any{map[string]any{"value": username + "@example.com", "primary": true}},
	})
	t.Cleanup("user.delete", map[string]any{"userId": userID})
	groupID := idp.create(token, "/Groups", map[string]any{
		"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:Group"}, "displayName": groupName, "externalId": groupName + "-ext",
		"members": []any{map[string]any{"value": userID}},
	})
	t.Cleanup("group.delete", map[string]any{"id": groupID})

	if u := t.Must("user.get", map[string]any{"userId": userID}); Str(u, "username") != username || Str(u, "disabled") == "true" {
		t.Fatalf("user.get of a provisioned user = %s", coreJSON(u))
	}
	if g := t.Must("group.get", map[string]any{"id": groupID}); Str(g, "name") != groupName || coreNum(g, "memberCount") != 1 || coreNum(g, "roleAssignmentCount") != 0 {
		t.Fatalf("group.get of a provisioned group = %s", coreJSON(g))
	}
	sources := func(items []map[string]any) []string {
		var out []string
		for _, m := range items {
			if Str(m, "userId") != userID {
				t.Fatalf("unexpected member %s", coreJSON(m))
			}
			out = append(out, Str(m, "source"))
		}
		slices.Sort(out)
		return out
	}
	members := func() []string {
		return sources(Items(t.Must("group.members_get", map[string]any{"id": groupID})))
	}
	if got := members(); !slices.Equal(got, []string{"scim"}) {
		t.Fatalf("group.members_get sources = %v, want scim", got)
	}
	both := sources(Items(t.MustConfirm("group.members_set", map[string]any{"id": groupID, "userIds": []any{userID}})))
	if !slices.Equal(both, []string{"manual", "scim"}) {
		t.Fatalf("group.members_set with the provisioned member: sources %v, want manual and scim", both)
	}
	t.MustConfirm("group.members_set", map[string]any{"id": groupID, "userIds": []any{}})
	if got := members(); !slices.Equal(got, []string{"scim"}) {
		t.Fatalf("group.members_set [] left sources %v, want scim", got)
	}

	// The provider disables the user, which user.get shows.
	status, answer := idp.send(token, http.MethodPatch, "/Users/"+userID, map[string]any{
		"schemas":    []string{"urn:ietf:params:scim:api:messages:2.0:PatchOp"},
		"Operations": []any{map[string]any{"op": "replace", "path": "active", "value": false}},
	})
	if status != http.StatusOK {
		t.Fatalf("SCIM PATCH active false = %d %v", status, answer)
	}
	if u := t.Must("user.get", map[string]any{"userId": userID}); Str(u, "disabled") != "true" {
		t.Fatalf("user.get of a user the provider disabled = %s", coreJSON(u))
	}
}

// scimSecondToken rotates again: the first token stops, the new one works
// and there is still only one.
func scimSecondToken(t *T, idp scimIDP, first string) (key, id string) {
	t.Helper()
	key, id = scimRotate(t)
	if key == first {
		t.Fatal("scim.token_rotate returned the same token")
	}
	idp.want("the rotated token", first, http.StatusUnauthorized)
	idp.want("the second token", key, http.StatusOK)
	return key, id
}

// scimAsAPIKey covers the token as the api_key domain sees it: listed
// without its secret or owner, no grants to change, and deleted by
// api_key.delete like any key, which cuts the identity provider off.
func scimAsAPIKey(t *T, idp scimIDP, token, id string) {
	t.Helper()
	res := t.MustResult("api_key.list", map[string]any{"limit": -1}, false)
	var ids []string
	for _, k := range Items(res.Data) {
		if Str(k, "name") == scimTokenName {
			ids = append(ids, Str(k, "id"))
		}
	}
	if !slices.Equal(ids, []string{id}) {
		t.Fatalf("api_key.list has the SCIM tokens %v, want only %s", ids, id)
	}
	got := t.Must("api_key.get", map[string]any{"id": id})
	akNoSecret(t, "api_key.get", got)
	if Str(got, "userId") != "" || Str(got, "isStatic") != "false" || Str(got, "isBootstrap") != "false" {
		t.Fatalf("api_key.get of the SCIM token = %s", coreJSON(got))
	}
	akWantGrants(t, "the SCIM token's", got, "users:create@", "users:delete@", "users:list@", "users:read@", "users:update@")
	if strings.Contains(res.Text+coreJSON(res.Data)+coreJSON(got), token) {
		t.Fatal("api_key.list or get shows the SCIM token")
	}
	akWantFail(t, "api_key.update", map[string]any{"id": id, "permissions": []any{akGrant("users:list")}}, true, "403")
	t.Must("api_key.update", map[string]any{"id": id, "description": "e2e " + t.Surface})
	idp.want("the token after api_key.update", token, http.StatusOK)

	if msg := t.MustFail("api_key.delete", map[string]any{"id": id}, false); !strings.Contains(msg, "SCIM token") {
		t.Fatalf("api_key.delete without confirm does not name the SCIM token: %q", msg)
	}
	t.MustConfirm("api_key.delete", map[string]any{"id": id})
	idp.want("the token api_key.delete deleted", token, http.StatusUnauthorized)
	scimNoToken(t, "after api_key.delete")
}

// scimRevoke makes a token and expires it through api_key.update, then
// makes another and revokes it, twice: with no token left the call succeeds
// too. It returns both.
func scimRevoke(t *T, idp scimIDP) (expired, revoked string) {
	t.Helper()
	expired, id := scimRotate(t)
	idp.want("the third token", expired, http.StatusOK)
	t.Must("api_key.update", map[string]any{"id": id, "expiresAt": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)})
	idp.want("the expired token", expired, http.StatusUnauthorized)
	revoked, _ = scimRotate(t)
	if msg := t.MustFail("scim.token_revoke", nil, false); !strings.Contains(msg, "provisioned stays") {
		t.Fatalf("scim.token_revoke without confirm = %q", msg)
	}
	idp.want("the token after a refused revoke", revoked, http.StatusOK)
	for range 2 {
		if got := t.MustConfirm("scim.token_revoke", nil); !strings.Contains(coreJSON(got), "revoked") {
			t.Fatalf("scim.token_revoke = %s", coreJSON(got))
		}
	}
	idp.want("the revoked token", revoked, http.StatusUnauthorized)
	scimNoToken(t, "after scim.token_revoke")
	return expired, revoked
}

// scimKeyOnly: a server with only an administrator's API key reads the
// configuration, but cannot rotate the token, which takes a session.
func scimKeyOnly(t *T, base string) {
	t.Helper()
	made := t.Must("api_key.my_create", map[string]any{"name": t.Name("scim-key")})
	t.Cleanup("api_key.my_delete", map[string]any{"id": Str(made, "id")})
	k := scimConnect(t.Ctx(), t.T, base, t.Surface, arcane.Options{APIKey: Str(made, "key")})
	scimNoToken(k.T, "with an API key")
	if msg := k.MustFail("scim.token_rotate", nil, true); !strings.Contains(msg, "ARCANE_USERNAME") {
		t.Fatalf("scim.token_rotate with an API key = %q", msg)
	}
	scimNoToken(k.T, "after a rotation refused for the API key")
	k.MustConfirm("scim.token_revoke", nil)
}
