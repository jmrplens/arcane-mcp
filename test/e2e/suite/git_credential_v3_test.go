// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"
)

// TestGitCredential_V3 covers the saved Git credentials of Arcane v3.4.0
// (backend/internal/gitrepo/credentials.go): what a save refuses, what a
// repository bound to one may and may not send, the rename that asks nothing
// and the new secret that asks, the delete refused while a repository uses
// it, and the set a manager pushes. Authentication is checked live with an
// SSH git server: Arcane sends an http credential only over https://, and
// the estate's managers trust no certificate the suite could make.
func TestGitCredential_V3(t *testing.T) {
	t.Run("rules", func(t *testing.T) {
		EachSurface(t, gitcredRules)
	})
	g := gitcredServer(t)
	t.Run("ssh", func(t *testing.T) {
		EachSurfaceWith(t, Options{Env: Agent}, func(t *T) { gitcredSSH(t, g) })
	})
	t.Run("sync", func(t *testing.T) {
		// git_repository.sync replaces the whole set of the instance it runs
		// on: manager b only, as TestGitRepository_V3/sync.
		EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) { gitcredSync(t, g) })
	})
}

// gitcredSSHServer is a git server reached over SSH.
type gitcredSSHServer struct {
	ContainerID string
	// Host is the host and port Arcane and the agents reach it at, and URL
	// the repository there.
	Host, URL string
}

// gitcredServerScript seeds a repository and serves it with sshd on :22 for
// root, whose key scenarios set with gitcredAuthorize. The host key comes
// from the environment.
const gitcredServerScript = `set -e
command -v sshd >/dev/null || apk add -q --no-cache openssh-server
git config --global user.email e2e@example.com
git config --global user.name e2e
git config --global init.defaultBranch main
mkdir -p /srv/git /w/stack /root/.ssh /run/sshd /var/empty
chmod 700 /root/.ssh
git init -q --bare /srv/git/repo.git
cd /w && git init -q
printf 'services:\n  app:\n    image: busybox:1.37\n    command: ["sleep","3600"]\n' > stack/compose.yaml
git add -A && git commit -qm init && git push -q /srv/git/repo.git main
printf '%s\n' "$HOST_KEY" > /srv/host_key && chmod 600 /srv/host_key
echo ssh ready
exec "$(command -v sshd)" -D -e -f /dev/null -h /srv/host_key -p 22 -o PermitRootLogin=prohibit-password -o PasswordAuthentication=no -o AuthorizedKeysFile=/root/.ssh/authorized_keys
`

// gitcredServer starts the SSH git server on manager a's local daemon and
// removes it when t ends. Its host key is always the same: accept_new writes
// the key of a host and port to Arcane's known_hosts, which outlives the
// run, and a later server given the same port must not look like another.
func gitcredServer(t *testing.T) *gitcredSSHServer {
	t.Helper()
	h := newT(t, "dynamic", Options{Env: Local})
	mustPull(h, map[string]any{"imageName": projGitImage, "tag": projGitImageTag})
	hostKey, _ := gitcredKey(t, "host")
	res := h.Call("container.create", map[string]any{
		"name":         fmt.Sprintf("mcpe2e-%s-u3-gitssh", runID),
		"image":        projGitImage + ":" + projGitImageTag,
		"entrypoint":   []any{"sh", "-c"},
		"cmd":          []any{gitcredServerScript},
		"env":          []any{"HOST_KEY=" + hostKey},
		"labels":       map[string]any{"arcane-mcp-e2e": runID},
		"exposedPorts": map[string]any{"22/tcp": map[string]any{}},
		"hostConfig": map[string]any{
			"portBindings": map[string]any{"22/tcp": []any{map[string]any{"hostPort": ""}}},
		},
	}, false)
	id := Str(res.Data, "id")
	if res.IsError || id == "" {
		t.Fatalf("create the SSH git server: %s", res.Text)
	}
	t.Cleanup(func() {
		h.Call("container.delete", map[string]any{"containerId": id, "force": true, "volumes": true}, true)
	})
	var port string
	h.Eventually(60*time.Second, "the SSH git server to listen", func() bool {
		got := h.Call("container.get", map[string]any{"containerId": id}, false)
		logs := h.Call("container.logs", map[string]any{"containerId": id, "tail": "20", "seconds": 1}, false)
		if Str(got.Data, "state.status") == "exited" {
			t.Fatalf("the SSH git server exited: %s", logs.Text)
		}
		port = projHostPort(got.Data, "22")
		return port != "" && strings.Contains(logs.Text, "Server listening")
	})
	host := "docker:" + port
	return &gitcredSSHServer{ContainerID: id, Host: host, URL: "ssh://root@" + host + "/srv/git/repo.git"}
}

// gitcredKey is the Ed25519 key of label, the same in every run, as a PKCS #8
// PEM private key and the line of its public key in authorized_keys. It opens
// nothing but the suite's own throwaway server.
func gitcredKey(t *testing.T, label string) (private, authorized string) {
	t.Helper()
	seed := sha256.Sum256([]byte("arcane-mcp e2e git credential " + label))
	key := ed25519.NewKeyFromSeed(seed[:])
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	const kind = "ssh-ed25519"
	var blob bytes.Buffer
	for _, part := range [][]byte{[]byte(kind), key[ed25519.SeedSize:]} {
		_ = binary.Write(&blob, binary.BigEndian, uint32(len(part)))
		blob.Write(part)
	}
	private = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	return private, kind + " " + base64.StdEncoding.EncodeToString(blob.Bytes()) + " " + label
}

// gitcredExec runs script in the SSH git server and returns its output.
func gitcredExec(t *T, g *gitcredSSHServer, script string) string {
	t.Helper()
	res := t.Attempt("container.exec", map[string]any{"environmentId": "0", "containerId": g.ContainerID, "command": "set -e; " + script + "; echo exec-done"}, false)
	out := Str(res.Data, "output")
	if res.IsError || !strings.Contains(out, "exec-done") {
		t.Fatalf("%s in the SSH git server: %s", script, res.Text)
	}
	return strings.ReplaceAll(out, "exec-done", "")
}

// gitcredAuthorize makes authorized the only key the server takes.
func gitcredAuthorize(t *T, g *gitcredSSHServer, authorized string) {
	t.Helper()
	gitcredExec(t, g, "echo '"+authorized+"' > /root/.ssh/authorized_keys; chmod 600 /root/.ssh/authorized_keys")
}

// gitcredDropLater deletes credential id when the scenario ends unless it is
// gone already.
func gitcredDropLater(t *T, id string) {
	t.T.Cleanup(func() {
		ctx := context.Background()
		list, err := t.caller.Call(ctx, "git_repository.credential_list", nil, false)
		if err != nil || list.IsError || FindItem(Items(list.Data), "id", id) == nil {
			return
		}
		if res, delErr := t.caller.Call(ctx, "git_repository.credential_delete", map[string]any{"id": id}, true); delErr != nil || res.IsError {
			t.Logf("cleanup git_repository.credential_delete(%s): %v %v", id, delErr, res)
			return
		}
		ledger.cleanup(t, "git_repository.credential_delete", t.Surface)
	})
}

// gitcredCreate saves a credential and checks that the answer shows no
// secret and that no repository uses it.
func gitcredCreate(t *T, params map[string]any) string {
	t.Helper()
	c := t.Must("git_repository.credential_create", params)
	id := Str(c, "id")
	if id == "" || Str(c, "name") != params["name"] || Str(c, "host") != params["host"] || Str(c, "authType") != params["authType"] || Str(c, "repositoryCount") != "0" {
		t.Fatalf("git_repository.credential_create = %v", c)
	}
	gitcredNoSecrets(t, "git_repository.credential_create", c)
	gitcredDropLater(t, id)
	return id
}

// gitcredNoSecrets fails when a credential carries anything but its public
// fields.
func gitcredNoSecrets(t *T, what string, c map[string]any) {
	t.Helper()
	for k := range c {
		switch k {
		case "id", "name", "host", "authType", "repositoryCount", "updatedAt":
		default:
			t.Fatalf("%s returns the field %s: %v", what, k, c)
		}
	}
}

// gitcredGet is credential id as the list shows it, nil when it is gone.
func gitcredGet(t *T, id string) map[string]any {
	t.Helper()
	c := FindItem(Items(t.Must("git_repository.credential_list", nil)), "id", id)
	if c != nil {
		gitcredNoSecrets(t, "git_repository.credential_list", c)
	}
	return c
}

// gitcredPublicKey checks that git_repository.credential_public_key gives,
// in the data and in the text a client shows, the key of authorized (a line
// of authorized_keys) without its comment.
func gitcredPublicKey(t *T, id, authorized string) {
	t.Helper()
	fields := strings.Fields(authorized)
	if len(fields) < 2 {
		t.Fatalf("no public key in %q", authorized)
	}
	want := fields[0] + " " + fields[1]
	res := t.MustResult("git_repository.credential_public_key", map[string]any{"id": id}, false)
	if got := Str(res.Data, "value"); strings.TrimSpace(got) != want || !strings.Contains(res.Text, want) {
		t.Fatalf("git_repository.credential_public_key = %v (text %q), want %q", res.Data, res.Text, want)
	}
}

// gitcredRefused calls id with each case's arguments, which Arcane must
// refuse with 400 and the case's message.
func gitcredRefused(t *T, id string, base map[string]any, confirm bool, cases []gitcredCase) {
	t.Helper()
	for _, c := range cases {
		args := maps.Clone(base)
		maps.Copy(args, c.change)
		if msg := t.MustFail(id, args, confirm); statusOf(msg) != 400 || !strings.Contains(msg, c.want) {
			t.Fatalf("%s(%v) = %s, want 400 %q", id, c.change, msg, c.want)
		}
	}
}

// gitcredCase is a change to a call's arguments and the refusal it gets.
type gitcredCase struct {
	change map[string]any
	want   string
}

// gitcredRules covers everything that contacts no server: the refusals on
// save, the binding rules on both sides, the changes that ask for
// confirmation and the delete.
func gitcredRules(t *T) {
	const host = "git.example.com:8443"
	name := t.Name("u3-cred")
	valid := map[string]any{"name": name, "host": host, "authType": "http", "username": "u3-user", "token": "u3-made-up"}
	private, _ := gitcredKey(t.T, "rules")
	const badHost = "enter an exact hostname with optional port"
	gitcredRefused(t, "git_repository.credential_create", valid, false, []gitcredCase{
		{map[string]any{"name": " "}, "credential name is required"},
		{map[string]any{"host": "https://git.example.com"}, badHost},
		{map[string]any{"host": "git.example.com/acme"}, badHost},
		{map[string]any{"host": "*.example.com"}, badHost},
		{map[string]any{"host": "git.example.com:0"}, "invalid port"},
		{map[string]any{"token": ""}, "HTTPS credentials require a token"},
		{map[string]any{"sshKey": private}, "cannot include an SSH key"},
		{map[string]any{"authType": "ssh", "sshKey": private}, "SSH credentials cannot include an HTTPS username or token"},
		{map[string]any{"authType": "ssh", "username": "", "token": "", "sshKey": "not a key"}, "invalid SSH private key or passphrase"},
		{map[string]any{"authType": "ssh", "username": "", "token": "", "sshKey": private, "sshKeyPassphrase": "u3"}, "invalid SSH private key or passphrase"},
	})
	if c := FindItem(Items(t.Must("git_repository.credential_list", nil)), "name", name); c != nil {
		t.Fatalf("a refused git_repository.credential_create saved %v", c)
	}

	id := gitcredCreate(t, valid)
	if c := gitcredGet(t, id); Str(c, "name") != name || Str(c, "host") != host {
		t.Fatalf("git_repository.credential_list item = %v", c)
	}
	mustFailWithStatus(t, "git_repository.credential_create", valid, false, 409)
	// An HTTPS credential has no public key, and neither has an unknown one.
	for _, noKey := range []string{id, projUUID()} {
		if msg := t.MustFail("git_repository.credential_public_key", map[string]any{"id": noKey}, false); statusOf(msg) != 404 || !strings.Contains(msg, "SSH credential not found") {
			t.Fatalf("git_repository.credential_public_key(%s) = %s, want 404", noKey, msg)
		}
	}

	repoID := gitcredBinding(t, id, host)
	gitcredChanges(t, id, name)

	// In use it stays; detached it goes, with its note in the refusal.
	del := map[string]any{"id": id}
	if msg := t.MustFail("git_repository.credential_delete", del, true); statusOf(msg) != 409 || !strings.Contains(msg, "still used by repositories") {
		t.Fatalf("git_repository.credential_delete in use = %s, want 409", msg)
	}
	gitcredDetach(t, repoID, id)
	if msg := t.MustFail("git_repository.credential_delete", del, false); !strings.Contains(msg, "confirm") {
		t.Fatalf("git_repository.credential_delete without confirm = %s", msg)
	}
	if gitcredGet(t, id) == nil {
		t.Fatalf("a refused git_repository.credential_delete removed %s", id)
	}
	if res := t.MustConfirm("git_repository.credential_delete", del); Str(res, "message") != "Credential deleted" {
		t.Fatalf("git_repository.credential_delete = %v", res)
	}
	if gitcredGet(t, id) != nil {
		t.Fatalf("git_repository.credential_list still shows the deleted %s", id)
	}
	mustFailWithStatus(t, "git_repository.credential_delete", del, true, 404)
	mustFailWithStatus(t, "git_repository.credential_update", map[string]any{"id": id, "name": name + "-x"}, false, 404)
}

// gitcredBinding covers what git_repository.create refuses with a
// credentialId and what a bound repository stores, and returns its id.
func gitcredBinding(t *T, id, host string) string {
	base := map[string]any{"name": t.Name("u3-bound"), "url": "https://" + host + "/acme/stacks.git", "credentialId": id}
	const mismatch, protocol = "repository host and port must match the saved credential", "repository URL must match the credential protocol"
	gitcredRefused(t, "git_repository.create", base, false, []gitcredCase{
		{map[string]any{"credentialId": projUUID()}, "git credential not found"},
		{map[string]any{"url": "https://git.example.com/acme/stacks.git"}, mismatch},
		{map[string]any{"url": "https://other.example.com:8443/acme/stacks.git"}, mismatch},
		{map[string]any{"url": "http://" + host + "/acme/stacks.git"}, protocol},
		{map[string]any{"url": "https://bob@" + host + "/acme/stacks.git"}, protocol},
		{map[string]any{"url": "ssh://git@" + host + "/acme/stacks.git"}, protocol},
		{map[string]any{"token": "u3"}, "choose a saved credential or inline authentication, not both"},
		{map[string]any{"authType": "ssh"}, "authentication type must match the saved credential"},
	})

	// No authType: it is the credential's.
	repo := t.Must("git_repository.create", base)
	repoID := Str(repo, "id")
	if repoID == "" || Str(repo, "credentialId") != id || Str(repo, "authType") != "http" || Str(repo, "hasToken") != "false" || Str(repo, "username") != "" {
		t.Fatalf("git_repository.create with a credentialId = %v", repo)
	}
	gitrepoDropLater(t, repoID)
	if c := gitcredGet(t, id); Str(c, "repositoryCount") != "1" {
		t.Fatalf("repositoryCount of a bound credential = %v", c)
	}
	if it := FindItem(Items(t.Must("git_repository.list", map[string]any{"search": Str(repo, "name")})), "id", repoID); Str(it, "credentialId") != id {
		t.Fatalf("git_repository.list item of the bound repository = %v", it)
	}

	// Bound, it takes no secret of its own and stays on the host. Its url
	// changes there without entering any secret again.
	bound := map[string]any{"id": repoID}
	gitcredRefused(t, "git_repository.update", bound, true, []gitcredCase{
		{map[string]any{"token": "u3"}, "choose a saved credential or inline authentication, not both"},
	})
	gitcredRefused(t, "git_repository.update", bound, false, []gitcredCase{
		{map[string]any{"url": "https://other.example.com/acme/stacks.git"}, mismatch},
	})
	moved := "https://" + host + "/acme/moved.git"
	if upd := t.Must("git_repository.update", map[string]any{"id": repoID, "url": moved}); Str(upd, "url") != moved || Str(upd, "credentialId") != id {
		t.Fatalf("git_repository.update of a bound repository's url = %v", upd)
	}
	return repoID
}

// gitcredChanges covers git_repository.credential_update on the bound http
// credential id: a rename asks nothing, a secret asks and shows its note,
// and host and authType stay.
func gitcredChanges(t *T, id, name string) {
	if upd := t.Must("git_repository.credential_update", map[string]any{"id": id, "name": name + "-renamed"}); Str(upd, "name") != name+"-renamed" || Str(upd, "repositoryCount") != "1" {
		t.Fatalf("git_repository.credential_update name = %v", upd)
	}
	for _, secret := range []map[string]any{{"token": "u3-new"}, {"username": "u3-other"}} {
		args := maps.Clone(secret)
		args["id"] = id
		if msg := t.MustFail("git_repository.credential_update", args, false); !strings.Contains(msg, "destructive when") || !strings.Contains(msg, "nobody can read back") {
			t.Fatalf("git_repository.credential_update(%v) without confirm = %s", secret, msg)
		}
		gitcredNoSecrets(t, "git_repository.credential_update", t.MustConfirm("git_repository.credential_update", args))
	}
	base := map[string]any{"id": id}
	gitcredRefused(t, "git_repository.credential_update", base, false, []gitcredCase{
		{map[string]any{"host": "other.example.com"}, "create another credential to change host or protocol"},
		{map[string]any{"authType": "ssh"}, "create another credential to change host or protocol"},
		{map[string]any{"name": ""}, "credential name is required"},
	})
	gitcredRefused(t, "git_repository.credential_update", base, true, []gitcredCase{
		{map[string]any{"token": ""}, "HTTPS credentials require a token"},
	})
	if c := gitcredGet(t, id); Str(c, "name") != name+"-renamed" || Str(c, "authType") != "http" {
		t.Fatalf("credential after refused updates = %v", c)
	}
}

// gitcredDetach detaches credential id from repository repoID: confirmed
// like a binding, it leaves the repository anonymous, or with the token sent
// in the same call.
func gitcredDetach(t *T, repoID, id string) {
	detach := map[string]any{"id": repoID, "credentialId": nil}
	if msg := t.MustFail("git_repository.update", detach, false); !strings.Contains(msg, "destructive when") || !strings.Contains(msg, "binding a saved credential erases") {
		t.Fatalf("git_repository.update credentialId null without confirm = %s", msg)
	}
	if upd := t.MustConfirm("git_repository.update", detach); Str(upd, "credentialId") != "" || Str(upd, "authType") != "none" || Str(upd, "hasToken") != "false" {
		t.Fatalf("git_repository.update credentialId null = %v", upd)
	}
	// A token of its own, erased when the credential is bound again.
	if upd := t.MustConfirm("git_repository.update", map[string]any{"id": repoID, "authType": "http", "username": "bob", "token": "u3-own"}); Str(upd, "hasToken") != "true" {
		t.Fatalf("git_repository.update with a token of its own = %v", upd)
	}
	if upd := t.MustConfirm("git_repository.update", map[string]any{"id": repoID, "credentialId": id}); Str(upd, "credentialId") != id || Str(upd, "hasToken") != "false" || Str(upd, "username") != "" {
		t.Fatalf("git_repository.update binding a credential = %v", upd)
	}
	if upd := t.MustConfirm("git_repository.update", map[string]any{"id": repoID, "credentialId": "", "authType": "http", "token": "u3-own"}); Str(upd, "credentialId") != "" || Str(upd, "authType") != "http" || Str(upd, "hasToken") != "true" {
		t.Fatalf("git_repository.update detaching with a token in the same call = %v", upd)
	}
	if c := gitcredGet(t, id); Str(c, "repositoryCount") != "0" {
		t.Fatalf("repositoryCount of a detached credential = %v", c)
	}
}

// gitcredSSH authenticates with a saved SSH credential, on the manager and
// through the copy the manager pushes to an agent, then rotates its key to
// one with a passphrase: the old key stops working at the server, the new
// one works for the repository at once, and the agent gets it without an
// environment.sync.
func gitcredSSH(t *T, g *gitcredSSHServer) {
	private, authorized := gitcredKey(t.T, "first")
	gitcredAuthorize(t, g, authorized)
	id := gitcredCreate(t, map[string]any{"name": t.Name("u3-ssh"), "host": g.Host, "authType": "ssh", "sshKey": private})
	gitcredPublicKey(t, id, authorized)

	gitcredRefused(t, "git_repository.create", map[string]any{"name": t.Name("u3-ssh-repo"), "url": g.URL, "credentialId": id}, false, []gitcredCase{
		{map[string]any{"sshHostKeyVerification": "skip"}, "saved SSH credentials require host key verification"},
		{map[string]any{"sshKey": private}, "choose a saved credential or inline authentication, not both"},
	})
	repo := t.Must("git_repository.create", map[string]any{"name": t.Name("u3-ssh-repo"), "url": g.URL, "credentialId": id})
	repoID := Str(repo, "id")
	if repoID == "" || Str(repo, "authType") != "ssh" || Str(repo, "hasSshKey") != "false" || Str(repo, "sshHostKeyVerification") != "accept_new" {
		t.Fatalf("git_repository.create with an ssh credential = %v", repo)
	}
	gitrepoDropLater(t, repoID)
	test := map[string]any{"id": repoID}
	if res := t.Must("git_repository.test", test); Str(res, "message") != "Connection successful" {
		t.Fatalf("git_repository.test with an ssh credential = %v", res)
	}
	if b := projItems(t.Must("git_repository.branches", test), "branches"); FindItem(b, "name", "main") == nil {
		t.Fatalf("git_repository.branches with an ssh credential = %v", b)
	}

	// The agent's copy authenticates too. The manager pushes the repository
	// in the background as soon as it is saved, so the sync only waits.
	name := t.Name("u3-ssh-sync")
	gitopsDestroyProject(t, name+"-p")
	params := map[string]any{
		"name": name, "repositoryId": repoID, "branch": "main", "composePath": "stack/compose.yaml",
		"projectName": name + "-p", "autoSync": false, "targetType": "project",
	}
	var created map[string]any
	t.Eventually(60*time.Second, "the agent to get the repository", func() bool {
		res := t.Attempt("gitops.create", params, false)
		created = res.Data
		return !res.IsError
	})
	syncID := Str(created, "id")
	if syncID == "" {
		t.Fatalf("gitops.create on the agent = %v", created)
	}
	t.Cleanup("gitops.delete", map[string]any{"syncId": syncID})
	if Str(created, "lastSyncStatus") != "success" {
		t.Fatalf("the agent could not clone with the pushed credential: %v", created)
	}

	// Rotation: the server takes only a new key, with a passphrase.
	const pass = "u3-passphrase"
	out := gitcredExec(t, g, "rm -f /srv/new /srv/new.pub; ssh-keygen -q -t ed25519 -N "+pass+" -f /srv/new; cp /srv/new.pub /root/.ssh/authorized_keys; cat /srv/new")
	begin, end := strings.Index(out, "-----BEGIN"), strings.LastIndex(out, "KEY-----")
	if begin < 0 || end < begin {
		t.Fatal("the SSH git server made no new key")
	}
	newKey := strings.ReplaceAll(out[begin:end+len("KEY-----")], "\r", "") + "\n"
	if msg := t.MustFail("git_repository.test", test, false); statusOf(msg) != 400 {
		t.Fatalf("git_repository.test with the key the server dropped = %s", msg)
	}
	gitcredRefused(t, "git_repository.credential_update", map[string]any{"id": id, "sshKey": newKey}, true, []gitcredCase{
		{nil, "invalid SSH private key or passphrase"},
		{map[string]any{"sshKeyPassphrase": "wrong"}, "invalid SSH private key or passphrase"},
	})
	rotate := map[string]any{"id": id, "sshKey": newKey, "sshKeyPassphrase": pass}
	if msg := t.MustFail("git_repository.credential_update", rotate, false); strings.Contains(msg, pass) || strings.Contains(msg, "BEGIN OPENSSH") {
		t.Fatal("the refusal of git_repository.credential_update repeats a secret")
	}
	if upd := t.MustConfirm("git_repository.credential_update", rotate); Str(upd, "repositoryCount") != "1" {
		t.Fatalf("git_repository.credential_update with a new key = %v", upd)
	}
	gitcredPublicKey(t, id, gitcredExec(t, g, "cat /srv/new.pub"))
	if res := t.Must("git_repository.test", test); Str(res, "message") != "Connection successful" {
		t.Fatalf("git_repository.test after the rotation = %v", res)
	}
	t.Eventually(60*time.Second, "the agent to get the new key", func() bool {
		return !t.Attempt("gitops.sync", map[string]any{"syncId": syncID}, true).IsError
	})
	t.MustConfirm("gitops.delete", map[string]any{"syncId": syncID})
	t.MustConfirm("git_repository.delete", map[string]any{"id": repoID})
	t.MustConfirm("git_repository.credential_delete", map[string]any{"id": id})
}

// gitcredSync pushes a repository with its credential to manager b as a
// manager does to an agent: refused whole when the binding does not hold,
// then usable and listed there but not to be changed, and gone once a push
// leaves both out.
func gitcredSync(t *T, g *gitcredSSHServer) {
	private, authorized := gitcredKey(t.T, "first")
	gitcredAuthorize(t, g, authorized)
	keep := []any{}
	for _, k := range gitrepoSyncKeep(t) {
		keep = append(keep, k)
	}
	repoID, credID := projUUID(), projUUID()
	gitrepoDropLater(t, repoID)
	now := time.Now().UTC().Format(time.RFC3339)
	item := map[string]any{
		"id": repoID, "name": t.Name("u3-pushed"), "url": g.URL, "authType": "ssh", "credentialId": credID, "enabled": true,
		"createdAt": now, "updatedAt": now,
	}
	credential := map[string]any{"name": t.Name("u3-pushed"), "host": g.Host, "authType": "ssh", "sshKey": private}
	call := func(item, credential map[string]any) map[string]any {
		repos := append([]any{}, keep...)
		if item != nil {
			repos = append(repos, item)
		}
		args := map[string]any{"repositories": repos}
		if credential != nil {
			args["credentials"] = map[string]any{credID: credential}
		}
		return args
	}
	with := func(m map[string]any, key string, value any) map[string]any {
		out := maps.Clone(m)
		out[key] = value
		return out
	}
	const binding = "invalid credential binding"
	for _, c := range []struct {
		what, want string
		args       map[string]any
	}{
		{"no credential", binding, call(item, nil)},
		{"another authType", binding, call(with(item, "authType", "http"), credential)},
		{"a key of its own too", binding, call(with(item, "sshKey", private), credential)},
		{"no host key check", binding, call(with(item, "sshHostKeyVerification", "skip"), credential)},
		{"a credential of another host", "repository host and port must match the saved credential", call(item, with(credential, "host", "git.example.com"))},
	} {
		msg := t.MustFail("git_repository.sync", c.args, true)
		if !strings.Contains(msg, c.want) || c.want == binding && statusOf(msg) != 400 || strings.Contains(msg, "PRIVATE KEY") {
			t.Fatalf("git_repository.sync with %s = %s, want %q", c.what, msg, c.want)
		}
	}
	mustFailWithStatus(t, "git_repository.get", map[string]any{"id": repoID}, false, 404)
	if gitcredGet(t, credID) != nil {
		t.Fatalf("a refused git_repository.sync saved the credential")
	}

	t.MustConfirm("git_repository.sync", call(item, credential))
	if got := gitrepoGet(t, repoID); Str(got, "credentialId") != credID || Str(got, "sshHostKeyVerification") != "accept_new" || Str(got, "hasSshKey") != "false" {
		t.Fatalf("git_repository.get of the pushed repository = %v", got)
	}
	if c := gitcredGet(t, credID); Str(c, "host") != g.Host || Str(c, "repositoryCount") != "1" {
		t.Fatalf("git_repository.credential_list item of the pushed credential = %v", c)
	}
	gitcredPublicKey(t, credID, authorized)
	if res := t.Must("git_repository.test", map[string]any{"id": repoID}); Str(res, "message") != "Connection successful" {
		t.Fatalf("git_repository.test with the pushed credential = %v", res)
	}
	mustFailWithStatus(t, "git_repository.credential_update", map[string]any{"id": credID, "name": t.Name("u3-taken")}, false, 404)
	mustFailWithStatus(t, "git_repository.credential_delete", map[string]any{"id": credID}, true, 409)

	// A kept repository pushed again without the field keeps accept_new.
	strict := with(item, "sshHostKeyVerification", "strict")
	t.MustConfirm("git_repository.sync", call(strict, credential))
	t.MustConfirm("git_repository.sync", call(item, credential))
	if got := gitrepoGet(t, repoID); Str(got, "sshHostKeyVerification") != "accept_new" {
		t.Fatalf("sshHostKeyVerification left out of a second sync = %v", got)
	}

	t.MustConfirm("git_repository.sync", call(nil, nil))
	mustFailWithStatus(t, "git_repository.get", map[string]any{"id": repoID}, false, 404)
	if gitcredGet(t, credID) != nil {
		t.Fatalf("a sync that leaves the credential out kept it")
	}
}
