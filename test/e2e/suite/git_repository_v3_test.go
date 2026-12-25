// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestGitRepository_V3 holds the git_repository domain to what the overlay
// says of Arcane v3.2.1 (backend/internal/gitrepo, backend/pkg/gitutil):
// the checks on save (#5090's password in the url, required fields, the
// provider enum, the signing key), the reads that never show a secret, the
// partial update that clears what an empty string names, the reads that
// work on a disabled repository (#5172 refuses only GitOps syncs, which
// gitops_v3_test.go asserts), the 400 the remote reads answer for any
// failure, and the manager-to-agent sync that overwrites field by field.
// Its own git server keeps the repositories apart from TestProjects_Git.
func TestGitRepository_V3(t *testing.T) {
	g := projGitServer(t)
	t.Run("create", func(t *testing.T) {
		EachSurface(t, func(t *T) { gitrepoCreateChecks(t, g) })
	})
	t.Run("reads", func(t *testing.T) {
		EachSurface(t, func(t *T) { gitrepoReads(t, g) })
	})
	t.Run("update_delete", func(t *testing.T) {
		EachSurface(t, func(t *T) { gitrepoUpdateDelete(t, g) })
	})
	t.Run("sync", func(t *testing.T) {
		// git_repository.sync replaces the whole repository set of the
		// instance it runs on, so it runs on manager b only, whose
		// repositories it reads first and sends back.
		EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) { gitrepoSync(t, g) })
	})
	t.Run("agent_cascade", func(t *testing.T) {
		EachSurfaceWith(t, Options{Env: Agent}, func(t *T) { gitrepoAgentCascade(t, g) })
	})
}

// gitrepoAgentCascade checks what the delete's usage says of remote
// environments: since Arcane v3.3.0 (#5249) the manager refuses with 409 to
// delete a repository that a GitOps sync of an agent uses, naming the
// environment, and deletes it once that sync is gone; the next push to the
// agent then deletes the agent's copy.
func gitrepoAgentCascade(t *T, g *projGit) {
	// Runs last: whatever the scenario left, the push drops it on the agent.
	t.Cleanup("environment.sync", nil)
	name := t.Name("git_repository-cascade")
	pname := name + "-p"
	gitopsDestroyProject(t, pname)
	repo := gitrepoCreate(t, g, "cascade", nil)
	id := Str(repo, "id")
	t.Must("environment.sync", nil)

	created := t.Must("gitops.create", map[string]any{
		"name": name, "repositoryId": id, "branch": "main", "composePath": "stack/compose.yaml",
		"projectName": pname, "autoSync": false, "targetType": "project",
	})
	syncID := Str(created, "id")
	if syncID == "" || Str(created, "repositoryId") != id {
		t.Fatalf("gitops.create on the agent = %v", created)
	}
	if FindItem(Items(t.Must("gitops.list", map[string]any{"search": name})), "id", syncID) == nil {
		t.Fatalf("gitops.list on the agent misses the new sync %s", syncID)
	}
	t.Cleanup("gitops.delete", map[string]any{"syncId": syncID})
	// The sync lives on the agent: the manager asks every remote
	// environment and refuses while one uses the repository.
	if msg := t.MustFail("git_repository.delete", map[string]any{"id": id}, true); statusOf(msg) != 409 || !strings.Contains(msg, "still referenced by environment") {
		t.Fatalf("git_repository.delete of a repository an agent's sync uses = %s, want 409 still referenced by environment", msg)
	}
	if Str(t.Must("git_repository.get", map[string]any{"id": id}), "id") != id {
		t.Fatalf("a refused git_repository.delete removed %s", id)
	}

	t.MustConfirm("gitops.delete", map[string]any{"syncId": syncID})
	t.MustConfirm("git_repository.delete", map[string]any{"id": id})
	mustFailWithStatus(t, "git_repository.get", map[string]any{"id": id}, false, 404)
	t.Must("environment.sync", nil)
}

// gitrepoSecrets are the fields Arcane stores encrypted and never returns.
var gitrepoSecrets = []string{"token", "sshKey", "signingKey", "signingKeyPassphrase"}

// gitrepoNoSecrets fails when a repository object carries a secret field.
func gitrepoNoSecrets(t *T, what string, r map[string]any) {
	t.Helper()
	for _, k := range gitrepoSecrets {
		if _, ok := r[k]; ok {
			t.Fatalf("%s returns the secret field %s: %v", what, k, r)
		}
	}
}

// gitrepoHex returns n random bytes in hex, for markers no other
// repository carries.
func gitrepoHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// gitrepoDropLater deletes repository id when the scenario ends unless the
// scenario already did: a get first, so a repository the scenario deleted
// logs no failed cleanup. Neither call is credited, as Cleanup's are not.
// Arcane refuses the delete while any environment cannot be asked for its
// syncs, which a throwaway agent of another run on the same estate is while
// it starts or goes, so that refusal is tried again for a while.
func gitrepoDropLater(t *T, id string) {
	t.T.Cleanup(func() {
		ctx := context.Background()
		if res, err := t.caller.Call(ctx, "git_repository.get", map[string]any{"id": id}, false); err != nil || res.IsError {
			return
		}
		res, err := t.caller.Call(ctx, "git_repository.delete", map[string]any{"id": id}, true)
		for start := time.Now(); err == nil && res.IsError && strings.Contains(res.Text, "cannot verify git repository references") && time.Since(start) < time.Minute; {
			time.Sleep(2 * time.Second)
			res, err = t.caller.Call(ctx, "git_repository.delete", map[string]any{"id": id}, true)
		}
		switch {
		case err != nil:
			t.Logf("cleanup git_repository.delete(%s): %v", id, err)
		case res.IsError:
			t.Logf("cleanup git_repository.delete(%s) failed: %s", id, res.Text)
		default:
			ledger.cleanup(t, "git_repository.delete", t.Surface)
		}
	})
}

// gitrepoCreate registers the git server under a name of label with a
// description that carries a marker of its own, and returns the answer.
func gitrepoCreate(t *T, g *projGit, label string, extra map[string]any) map[string]any {
	t.Helper()
	params := map[string]any{
		"name": t.Name("git_repository-" + label), "url": g.URL, "authType": "http",
		"username": projGitUser, "token": projGitToken, "description": "e2e notes " + gitrepoHex(6),
	}
	maps.Copy(params, extra)
	repo := t.Must("git_repository.create", params)
	if Str(repo, "id") == "" || Str(repo, "name") != params["name"] {
		t.Fatalf("git_repository.create = %v", repo)
	}
	gitrepoDropLater(t, Str(repo, "id"))
	return repo
}

// gitrepoCreateChecks covers what git_repository.create refuses and what it
// stores without contacting the remote.
func gitrepoCreateChecks(t *T, g *projGit) {
	gitrepoCreateRefusals(t, g)

	// The defaults: enabled true, accept_new, no provider.
	plain := gitrepoCreate(t, g, "plain", nil)
	if Str(plain, "enabled") != "true" || Str(plain, "sshHostKeyVerification") != "accept_new" || Str(plain, "provider") != "" ||
		Str(plain, "hasToken") != "true" || Str(plain, "hasSshKey") != "false" || Str(plain, "hasSigningKey") != "false" {
		t.Fatalf("git_repository.create defaults = %v", plain)
	}
	gitrepoNoSecrets(t, "git_repository.create", plain)

	// A user without a password in the url is accepted, a made-up SSH key is
	// stored unchecked, provider and enabled false are kept. Nothing is
	// contacted on save: the key fails only at use.
	sshURL := "https://bob@git.example.com/acme/stacks.git"
	ssh := gitrepoCreate(t, g, "ssh", map[string]any{
		"url": sshURL, "authType": "ssh", "username": "", "token": "", "sshKey": "made-up-ssh-key",
		"provider": "gitea", "enabled": false, "sshHostKeyVerification": "strict",
	})
	got := gitrepoGet(t, Str(ssh, "id"))
	if Str(got, "url") != sshURL || Str(got, "authType") != "ssh" || Str(got, "hasSshKey") != "true" || Str(got, "hasToken") != "false" ||
		Str(got, "provider") != "gitea" || Str(got, "enabled") != "false" || Str(got, "sshHostKeyVerification") != "strict" {
		t.Fatalf("git_repository.get of the ssh repository = %v", got)
	}
	if msg := t.MustFail("git_repository.test", map[string]any{"id": Str(ssh, "id")}, false); statusOf(msg) != 400 || !strings.Contains(msg, "ssh") {
		t.Fatalf("git_repository.test with a made-up SSH key = %s", msg)
	}
}

// gitrepoGet reads repository id, which must carry no secret field.
func gitrepoGet(t *T, id string) map[string]any {
	t.Helper()
	r := t.Must("git_repository.get", map[string]any{"id": id})
	gitrepoNoSecrets(t, "git_repository.get", r)
	return r
}

// gitrepoCreateRefusals covers the calls git_repository.create refuses, and
// that none of them stores a repository.
func gitrepoCreateRefusals(t *T, g *projGit) {
	// The required fields, each refused with its own message (v3.2.1 relays
	// the field error, v3.2.0 answered a generic one). A name of blanks is
	// trimmed to nothing.
	name := t.Name("git_repository-refused")
	for _, c := range []struct {
		params map[string]any
		want   string
	}{
		{map[string]any{"url": g.URL, "authType": "none"}, "repository name is required"},
		{map[string]any{"name": "   ", "url": g.URL, "authType": "none"}, "repository name is required"},
		{map[string]any{"name": name, "authType": "none"}, "repository URL is required"},
		{map[string]any{"name": name, "url": g.URL}, "authentication type is required"},
		// #5090: a secret in the url, with or without a scheme.
		{map[string]any{"name": name, "url": "https://bob:secret@git.example.com/acme/stacks.git", "authType": "http"}, "must not contain a password"},
		{map[string]any{"name": name, "url": "bob:secret@git.example.com/acme/stacks.git", "authType": "http"}, "must not contain a password"},
		{map[string]any{"name": name, "url": g.URL, "authType": "http", "signingKey": "not a key"}, "not an armored OpenPGP key"},
	} {
		msg := t.MustFail("git_repository.create", c.params, false)
		if !strings.Contains(msg, c.want) || statusOf(msg) != 400 {
			t.Fatalf("git_repository.create(%v) = %s, want 400 %q", c.params, msg, c.want)
		}
	}
	// provider is an enum: this server's schema check refuses another value
	// before Arcane (which would answer 422) sees it.
	if msg := t.MustFail("git_repository.create", map[string]any{"name": name, "url": g.URL, "authType": "none", "provider": "forgejo"}, false); !strings.Contains(msg, "provider") {
		t.Fatalf("git_repository.create with provider forgejo = %s", msg)
	}
	if l := t.Must("git_repository.list", map[string]any{"search": name}); len(Items(l)) != 0 {
		t.Fatalf("a refused git_repository.create stored a repository: %v", l)
	}
}

// gitrepoReads covers list (search, sort, limit), get and the three remote
// reads with their failures.
func gitrepoReads(t *T, g *projGit) {
	repo := gitrepoCreate(t, g, "reads", map[string]any{"provider": "gitea"})
	id := Str(repo, "id")
	gitrepoListReads(t, g, repo)

	got := gitrepoGet(t, id)
	if Str(got, "description") != Str(repo, "description") || Str(got, "username") != projGitUser || Str(got, "provider") != "gitea" {
		t.Fatalf("git_repository.get = %v", got)
	}
	unknown := projUUID()
	mustFailWithStatus(t, "git_repository.get", map[string]any{"id": unknown}, false, 404)

	gitrepoRemoteReads(t, id)
	gitrepoBrowse(t, id)

	// An unknown id is a 404 on the three remote reads too since Arcane
	// v3.5.0 (#5853).
	mustFailWithStatus(t, "git_repository.test", map[string]any{"id": unknown}, false, 404)
	mustFailWithStatus(t, "git_repository.branches", map[string]any{"id": unknown}, false, 404)
	mustFailWithStatus(t, "git_repository.browse_files", map[string]any{"id": unknown, "branch": "main"}, false, 404)
}

// gitrepoListReads covers list's search (name, url and description), limit
// and sort on the repository repo.
func gitrepoListReads(t *T, g *projGit, repo map[string]any) {
	id := Str(repo, "id")
	marker := strings.TrimPrefix(Str(repo, "description"), "e2e notes ")

	// search matches name, url and description.
	for _, q := range []string{marker, strings.TrimPrefix(g.Base, "http://"), Str(repo, "name")} {
		l := t.Must("git_repository.list", map[string]any{"search": q, "limit": -1})
		item := FindItem(Items(l), "id", id)
		if item == nil {
			t.Fatalf("git_repository.list search=%s misses %s: %v", q, id, l)
		}
		if Str(item, "provider") != "gitea" || Str(item, "hasToken") != "true" || Str(item, "enabled") != "true" {
			t.Fatalf("git_repository.list item = %v", item)
		}
		gitrepoNoSecrets(t, "git_repository.list", item)
	}
	if l := t.Must("git_repository.list", map[string]any{"search": "no-such-" + gitrepoHex(6)}); len(Items(l)) != 0 {
		t.Fatalf("git_repository.list with a random search = %v", l)
	}
	if l := t.Must("git_repository.list", map[string]any{"limit": 1}); len(Items(l)) > 1 {
		t.Fatalf("git_repository.list limit=1 = %d items", len(Items(l)))
	}
	gitrepoListSort(t)
}

// gitrepoListSort checks list's sort by url: the json name (url) and the Go
// field name (URL), which answered 500 before Arcane v3.4.0 (#5376). Arcane
// ignores a field it does not know and answers in id order, so the three
// repositories get urls whose order, either way, is not that of their ids.
func gitrepoListSort(t *T) {
	base := "https://git.example.com/" + gitrepoHex(6) + "/"
	ids := make([]string, 0, 3)
	for _, label := range []string{"sort1", "sort2", "sort3"} {
		repo := t.Must("git_repository.create", map[string]any{
			"name": t.Name("git_repository-" + label), "url": base + label + ".git", "authType": "none",
		})
		gitrepoDropLater(t, Str(repo, "id"))
		ids = append(ids, Str(repo, "id"))
	}
	slices.Sort(ids)
	for i, n := range []string{"b", "c", "a"} {
		t.Must("git_repository.update", map[string]any{"id": ids[i], "url": base + n + ".git"})
	}
	a, b, c := base+"a.git", base+"b.git", base+"c.git"
	for _, by := range []string{"url", "URL"} {
		for order, want := range map[string][]string{"asc": {a, b, c}, "desc": {c, b, a}} {
			urls := []string{}
			for _, it := range Items(t.Must("git_repository.list", map[string]any{"search": base, "sort": by, "order": order})) {
				urls = append(urls, Str(it, "url"))
			}
			if !slices.Equal(urls, want) {
				t.Fatalf("git_repository.list sort=%s order=%s = %v, want %v", by, order, urls, want)
			}
		}
	}
}

// gitrepoRemoteReads covers test and branches on repository id.
func gitrepoRemoteReads(t *T, id string) {
	// test: a named branch, and one that does not exist.
	if res := t.Must("git_repository.test", map[string]any{"id": id, "branch": "dev"}); Str(res, "message") != "Connection successful" {
		t.Fatalf("git_repository.test branch=dev = %v", res)
	}
	if msg := t.MustFail("git_repository.test", map[string]any{"id": id, "branch": "no-such-branch"}, false); statusOf(msg) != 400 || !strings.Contains(msg, "Failed to test git repository connection") {
		t.Fatalf("git_repository.test with a missing branch = %s", msg)
	}

	// branches: the default branch first, then the others by name.
	branches := projItems(t.Must("git_repository.branches", map[string]any{"id": id}), "branches")
	if len(branches) != 2 || Str(branches[0], "name") != "main" || Str(branches[0], "isDefault") != "true" ||
		Str(branches[1], "name") != "dev" || Str(branches[1], "isDefault") == "true" {
		t.Fatalf("git_repository.branches = %v", branches)
	}
}

// gitrepoBrowse covers browse_files on repository id: directories and files
// with their type and size, no .git, and the paths it refuses.
func gitrepoBrowse(t *T, id string) {
	root := projItems(t.Must("git_repository.browse_files", map[string]any{"id": id, "branch": "main"}), "files")
	if d := FindItem(root, "name", "stack"); d == nil || Str(d, "type") != "directory" || FindItem(root, "name", ".git") != nil {
		t.Fatalf("git_repository.browse_files main root = %v", root)
	}
	stack := t.Must("git_repository.browse_files", map[string]any{"id": id, "branch": "dev", "path": "stack"})
	files := projItems(stack, "files")
	if Str(stack, "path") != "stack" || len(files) != 3 {
		t.Fatalf("git_repository.browse_files dev/stack = %v", stack)
	}
	for _, p := range []string{"stack/DEV", "stack/compose.yaml", "stack/.env"} {
		if f := FindItem(files, "path", p); f == nil || Str(f, "type") != "file" || Str(f, "size") == "0" || Str(f, "size") == "" {
			t.Fatalf("git_repository.browse_files dev/stack misses the file %s: %v", p, files)
		}
	}
	for _, c := range []struct {
		params map[string]any
		want   string
	}{
		{map[string]any{"id": id}, "branch parameter is required"},
		{map[string]any{"id": id, "branch": "main", "path": "stack/compose.yaml"}, "path is not a directory"},
		{map[string]any{"id": id, "branch": "main", "path": "no-such-dir"}, "path not found"},
	} {
		if msg := t.MustFail("git_repository.browse_files", c.params, false); statusOf(msg) != 400 || !strings.Contains(msg, c.want) {
			t.Fatalf("git_repository.browse_files(%v) = %s, want 400 %q", c.params, msg, c.want)
		}
	}
}

// gitrepoUpdateDelete covers the partial update, the url change that needs
// the credential again, the reads on a disabled repository and the delete.
func gitrepoUpdateDelete(t *T, g *projGit) {
	repo := gitrepoCreate(t, g, "update", nil)
	id, name := Str(repo, "id"), Str(repo, "name")
	gitrepoUpdateFields(t, g, id, name)
	gitrepoUpdateURL(t, g, id)
	gitrepoDisabledReads(t, g, id)
	unknown := projUUID()
	mustFailWithStatus(t, "git_repository.update", map[string]any{"id": unknown, "description": "x"}, false, 404)
	gitrepoDelete(t, id, name)
}

// gitrepoUpdateFields checks that only the fields sent change, and that an
// empty string clears provider and description.
func gitrepoUpdateFields(t *T, g *projGit, id, name string) {
	upd := t.Must("git_repository.update", map[string]any{"id": id, "description": "changed", "provider": "github"})
	if Str(upd, "description") != "changed" || Str(upd, "provider") != "github" {
		t.Fatalf("git_repository.update = %v", upd)
	}
	if r := gitrepoGet(t, id); Str(r, "name") != name || Str(r, "url") != g.URL || Str(r, "hasToken") != "true" || Str(r, "username") != projGitUser {
		t.Fatalf("git_repository.update changed fields it was not sent: %v", r)
	}
	// An empty string clears provider and description.
	t.Must("git_repository.update", map[string]any{"id": id, "description": "", "provider": ""})
	if r := gitrepoGet(t, id); Str(r, "description") != "" || Str(r, "provider") != "" || Str(r, "hasToken") != "true" {
		t.Fatalf("git_repository.get after clearing description and provider = %v", r)
	}
}

// gitrepoUpdateURL checks that a new url needs the stored token again and
// never carries a password, then puts the git server's url back.
func gitrepoUpdateURL(t *T, g *projGit, id string) {
	other := "https://bob@git.example.com/acme/stacks.git"
	if msg := t.MustFail("git_repository.update", map[string]any{"id": id, "url": other}, false); statusOf(msg) != 400 || !strings.Contains(msg, "requires re-entering the token") {
		t.Fatalf("git_repository.update of the url without the token = %s", msg)
	}
	if msg := t.MustFail("git_repository.update", map[string]any{"id": id, "url": "https://bob:secret@git.example.com/acme/stacks.git", "token": projGitToken}, true); statusOf(msg) != 400 || !strings.Contains(msg, "must not contain a password") {
		t.Fatalf("git_repository.update with a password in the url = %s", msg)
	}
	if r := gitrepoGet(t, id); Str(r, "url") != g.URL {
		t.Fatalf("a refused git_repository.update changed the url: %v", r)
	}
	// token "" in the same call counts as re-entering it, and clears it.
	t.MustConfirm("git_repository.update", map[string]any{"id": id, "url": other, "token": ""})
	if r := gitrepoGet(t, id); Str(r, "url") != other || Str(r, "hasToken") != "false" {
		t.Fatalf("git_repository.get after the url change with token \"\" = %v", r)
	}
	t.MustConfirm("git_repository.update", map[string]any{"id": id, "url": g.URL, "token": projGitToken})
}

// gitrepoDisabledReads disables repository id: GitOps refuses it
// (gitops_v3_test.go), its own reads do not.
func gitrepoDisabledReads(t *T, g *projGit, id string) {
	if upd := t.Must("git_repository.update", map[string]any{"id": id, "enabled": false}); Str(upd, "enabled") != "false" {
		t.Fatalf("git_repository.update enabled=false = %v", upd)
	}
	if r := gitrepoGet(t, id); Str(r, "enabled") != "false" || Str(r, "hasToken") != "true" || Str(r, "url") != g.URL {
		t.Fatalf("git_repository.get of the disabled repository = %v", r)
	}
	if res := t.Must("git_repository.test", map[string]any{"id": id}); Str(res, "message") != "Connection successful" {
		t.Fatalf("git_repository.test on a disabled repository = %v", res)
	}
	if b := projItems(t.Must("git_repository.branches", map[string]any{"id": id}), "branches"); FindItem(b, "name", "dev") == nil {
		t.Fatalf("git_repository.branches on a disabled repository = %v", b)
	}
	if f := projItems(t.Must("git_repository.browse_files", map[string]any{"id": id, "branch": "main", "path": "stack"}), "files"); FindItem(f, "path", "stack/compose.yaml") == nil {
		t.Fatalf("git_repository.browse_files on a disabled repository = %v", f)
	}
}

// gitrepoDelete deletes repository id: destructive on every call, with the
// note in the refusal, and gone afterwards.
func gitrepoDelete(t *T, id, name string) {
	if msg := t.MustFail("git_repository.delete", map[string]any{"id": id}, false); !strings.Contains(msg, "confirm") || !strings.Contains(msg, "Arcane keeps no copy") {
		t.Fatalf("git_repository.delete without confirm = %s", msg)
	}
	gitrepoGet(t, id)
	t.MustConfirm("git_repository.delete", map[string]any{"id": id})
	mustFailWithStatus(t, "git_repository.get", map[string]any{"id": id}, false, 404)
	if msg := t.MustFail("git_repository.delete", map[string]any{"id": id}, true); statusOf(msg) != 404 || !strings.Contains(msg, "Failed to delete git repository") {
		t.Fatalf("git_repository.delete of a deleted repository = %s", msg)
	}
	if l := t.Must("git_repository.list", map[string]any{"search": name}); FindItem(Items(l), "id", id) != nil {
		t.Fatalf("git_repository.list still shows the deleted repository: %v", l)
	}
}

// gitrepoSyncKeep returns manager b's repositories as sync items, with every
// field list shows. The secrets are never shown, so a sync that sends them
// back clears them: b holds only what the suite creates.
func gitrepoSyncKeep(t *T) []map[string]any {
	t.Helper()
	items := []map[string]any{}
	for _, r := range Items(t.Must("git_repository.list", map[string]any{"limit": -1})) {
		item := map[string]any{"enabled": r["enabled"]}
		for _, k := range []string{"id", "name", "url", "authType", "username", "provider", "description", "sshHostKeyVerification", "commitAuthorName", "commitAuthorEmail", "createdAt", "updatedAt"} {
			if v, ok := r[k]; ok {
				item[k] = v
			}
		}
		items = append(items, item)
	}
	return items
}

// gitrepoSync covers the manager-to-agent push on manager b: a repository
// created with the caller's id, overwritten field by field, then deleted by
// leaving it out.
func gitrepoSync(t *T, g *projGit) {
	keep := gitrepoSyncKeep(t)
	with := func(extra map[string]any) []any {
		out := []any{}
		for _, k := range keep {
			out = append(out, k)
		}
		if extra != nil {
			out = append(out, extra)
		}
		return out
	}
	id := projUUID()
	gitrepoDropLater(t, id)
	now := time.Now().UTC().Format(time.RFC3339)
	item := map[string]any{
		"id": id, "name": t.Name("git_repository-synced"), "url": g.URL, "authType": "http", "username": projGitUser,
		"token": projGitToken, "provider": "gitea", "description": "synced " + gitrepoHex(4), "enabled": true,
		"createdAt": now, "updatedAt": now,
	}

	if msg := t.MustFail("git_repository.sync", map[string]any{"repositories": with(item)}, false); !strings.Contains(msg, "confirm") || !strings.Contains(msg, "whose id is not listed is deleted") {
		t.Fatalf("git_repository.sync without confirm = %s", msg)
	}
	mustFailWithStatus(t, "git_repository.get", map[string]any{"id": id}, false, 404)

	if res := t.MustConfirm("git_repository.sync", map[string]any{"repositories": with(item)}); Str(res, "message") != "Repositories synced successfully" {
		t.Fatalf("git_repository.sync = %v", res)
	}
	gitrepoSynced(t, item, keep)

	// The same item without token, provider and description clears them.
	bare := maps.Clone(item)
	delete(bare, "token")
	delete(bare, "provider")
	delete(bare, "description")
	t.MustConfirm("git_repository.sync", map[string]any{"repositories": with(bare)})
	if got := gitrepoGet(t, id); Str(got, "hasToken") != "false" || Str(got, "provider") != "" || Str(got, "description") != "" || Str(got, "username") != projGitUser {
		t.Fatalf("git_repository.get after a sync without token, provider and description = %v", got)
	}

	// Left out while a GitOps sync of this instance uses it, it stays and
	// the sync answers 409 (Arcane v3.3.0, #5249).
	name := t.Name("git_repository-used")
	pname := name + "-p"
	gitopsDestroyProject(t, pname)
	used := t.Must("gitops.create", map[string]any{
		"name": name, "repositoryId": id, "branch": "main", "composePath": "stack/compose.yaml",
		"projectName": pname, "autoSync": false, "targetType": "project",
	})
	syncID := Str(used, "id")
	if syncID == "" {
		t.Fatalf("gitops.create on manager b = %v", used)
	}
	t.Cleanup("gitops.delete", map[string]any{"syncId": syncID})
	if msg := t.MustFail("git_repository.sync", map[string]any{"repositories": with(nil)}, true); statusOf(msg) != 409 || !strings.Contains(msg, "were not deleted") {
		t.Fatalf("git_repository.sync leaving out a used repository = %s, want 409 ... were not deleted", msg)
	}
	if Str(gitrepoGet(t, id), "id") != id {
		t.Fatalf("git_repository.sync deleted the used repository %s", id)
	}
	t.MustConfirm("gitops.delete", map[string]any{"syncId": syncID})

	// Left out, it is deleted.
	t.MustConfirm("git_repository.sync", map[string]any{"repositories": with(nil)})
	mustFailWithStatus(t, "git_repository.get", map[string]any{"id": id}, false, 404)
}

// gitrepoSynced checks the repository a sync created from item, with exactly
// its id, and that the repositories listed with it (keep) are all there.
func gitrepoSynced(t *T, item map[string]any, keep []map[string]any) {
	t.Helper()
	id := Str(item, "id")
	got := gitrepoGet(t, id)
	if Str(got, "id") != id || Str(got, "name") != Str(item, "name") || Str(got, "hasToken") != "true" || Str(got, "provider") != "gitea" ||
		Str(got, "description") != Str(item, "description") || Str(got, "sshHostKeyVerification") != "accept_new" {
		t.Fatalf("git_repository.get of the synced repository = %v", got)
	}
	if res := t.Must("git_repository.test", map[string]any{"id": id}); Str(res, "message") != "Connection successful" {
		t.Fatalf("git_repository.test of the synced repository = %v", res)
	}
	for _, k := range keep {
		gitrepoGet(t, Str(k, "id"))
	}
}
