// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package gitrepository_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/gitrepository"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// spec returns the git_repository action id from the domain's own declarations.
func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range gitrepository.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// d47 reports the first rune of s outside D47 text (printable ASCII, no
// semicolon), or -1.
func d47(s string) rune {
	for _, r := range s {
		if r < 0x20 || r > 0x7e || r == ';' {
			return r
		}
	}
	return -1
}

// TestDestructive_GitRepositoryActions: delete and sync need confirmation
// on every call (delete drops the stored credentials, sync deletes every
// repository it does not list), and an update when it sends something that
// replaces or erases a stored secret. The others never ask: create adds,
// test and the reads leave the configuration as it is.
func TestDestructive_GitRepositoryActions(t *testing.T) {
	id := map[string]any{"id": "r"}
	cases := []struct {
		id   string
		args map[string]any
		want bool
	}{
		{gitrepository.ActionDelete, id, true},
		{gitrepository.ActionSync, map[string]any{"repositories": []any{}}, true},
		{gitrepository.ActionCreate, map[string]any{"name": "n", "url": "https://git.example.com/a.git", "authType": "none"}, false},
		{gitrepository.ActionUpdate, map[string]any{"id": "r", "enabled": false, "name": "n", "url": "https://git.example.com/b.git", "username": "u"}, false},
		{gitrepository.ActionUpdate, map[string]any{"id": "r", "token": "t"}, true},
		{gitrepository.ActionUpdate, map[string]any{"id": "r", "token": ""}, true},
		{gitrepository.ActionUpdate, map[string]any{"id": "r", "sshKey": "k"}, true},
		{gitrepository.ActionUpdate, map[string]any{"id": "r", "signingKey": ""}, true},
		{gitrepository.ActionUpdate, map[string]any{"id": "r", "signingKeyPassphrase": "p"}, true},
		{gitrepository.ActionUpdate, map[string]any{"id": "r", "credentialId": "c"}, true},
		{gitrepository.ActionUpdate, map[string]any{"id": "r", "credentialId": nil}, true},
		{gitrepository.ActionTest, id, false},
		{gitrepository.ActionGet, id, false},
		{gitrepository.ActionList, map[string]any{}, false},
		{gitrepository.ActionBranches, id, false},
		{gitrepository.ActionBrowseFiles, map[string]any{"id": "r", "branch": "main"}, false},
		// Saved credentials (Arcane v3.4.0): an update asks when it sends
		// a secret, which replaces one nobody can read back.
		{gitrepository.ActionCredentialDelete, map[string]any{"id": "c"}, true},
		{gitrepository.ActionCredentialUpdate, map[string]any{"id": "c", "token": "t"}, true},
		{gitrepository.ActionCredentialUpdate, map[string]any{"id": "c", "token": ""}, true},
		{gitrepository.ActionCredentialUpdate, map[string]any{"id": "c", "username": "u"}, true},
		{gitrepository.ActionCredentialUpdate, map[string]any{"id": "c", "sshKey": "k"}, true},
		{gitrepository.ActionCredentialUpdate, map[string]any{"id": "c", "sshKeyPassphrase": "p"}, true},
		{gitrepository.ActionCredentialUpdate, map[string]any{"id": "c", "name": "n"}, false},
		{gitrepository.ActionCredentialCreate, map[string]any{"name": "n", "host": "git.example.com", "authType": "http", "token": "t"}, false},
		{gitrepository.ActionCredentialList, map[string]any{}, false},
		{gitrepository.ActionCredentialPublicKey, map[string]any{"id": "c"}, false},
	}
	for _, c := range cases {
		if got := spec(t, c.id).DestructiveFor(c.args); got != c.want {
			t.Errorf("%s %v destructive = %v, want %v", c.id, c.args, got, c.want)
		}
	}
	for _, id := range []string{gitrepository.ActionDelete, gitrepository.ActionSync} {
		if spec(t, id).ConditionallyDestructive() {
			t.Errorf("%s should be destructive on every call", id)
		}
	}
}

// TestConfirmNotes: delete says the credentials go and the agents' copies
// follow with their syncs, sync says unlisted repositories go with the
// syncs that use them (the gitops_syncs foreign key cascades, Arcane
// v3.2.1 migrations/baseline/sqlite.sql:749), the two updates that the
// stored secrets cannot be read back, and no other action carries a note.
func TestConfirmNotes(t *testing.T) {
	cases := []struct {
		id   string
		args map[string]any
		want []string
	}{
		{gitrepository.ActionDelete, map[string]any{"id": "r"}, []string{"Arcane keeps no copy", "a saved credential it used stays", "deletes the agent's copy too"}},
		{gitrepository.ActionSync, map[string]any{"repositories": []any{}}, []string{"whose id is not listed is deleted", "but one a GitOps sync of this instance uses", "leaves out"}},
		{gitrepository.ActionCredentialUpdate, map[string]any{"id": "c", "token": "t"}, []string{"replace the stored ones", "nobody can read back", "every repository that uses this credential"}},
		{gitrepository.ActionUpdate, map[string]any{"id": "r", "credentialId": "c"}, []string{"cannot be read back", "binding a saved credential erases the repository's own username, token and SSH key"}},
	}
	for _, c := range cases {
		note := spec(t, c.id).ConfirmNoteFor(c.args)
		for _, w := range c.want {
			if !strings.Contains(note, w) {
				t.Errorf("%s note lacks %q: %q", c.id, w, note)
			}
		}
	}
	if note := spec(t, gitrepository.ActionUpdate).ConfirmNoteFor(map[string]any{"id": "r", "enabled": false}); note != "" {
		t.Errorf("an update without a secret shows a confirm note: %q", note)
	}
	for _, id := range []string{gitrepository.ActionCreate, gitrepository.ActionTest, gitrepository.ActionGet, gitrepository.ActionList, gitrepository.ActionBranches, gitrepository.ActionBrowseFiles} {
		if s := spec(t, id); s.ConfirmNote != nil {
			t.Errorf("%s has a confirm note: %q", id, s.ConfirmNote.Text)
		}
	}
}

// TestUsage_ArcaneV321 holds the usage notes to what Arcane v3.2.1 does
// (backend/internal/gitrepo/handler.go and service.go, pkg/gitutil/git.go,
// pkg/pagination/reflect.go, gitops/service.go:141 errRepositoryDisabled),
// checked live on the estate, and away from what earlier releases or
// earlier text said: a disabled repository still used by syncs, no limit
// cap, no provider.
func TestUsage_ArcaneV321(t *testing.T) {
	cases := []struct {
		id   string
		want []string
		not  []string
	}{
		{gitrepository.ActionList, []string{"manager-wide", "at most 100", "limit -1 for all", "provider", "hasSigningKey"}, nil},
		{gitrepository.ActionGet, []string{"provider", "unknown id fails with 404"}, nil},
		{gitrepository.ActionCreate, []string{"manager-wide", "fails with 400 naming the field", "a url that embeds a password", "never in the url", "provider tunes the web UI", "Nothing is contacted on save"}, nil},
		{gitrepository.ActionUpdate, []string{"Changing repository URL requires re-entering the token, or the sshKey", "a url that embeds a password fails with 400", "out of GitOps syncs (refused or skipped)", "unknown id fails with 404", "erases the stored username, token and SSH key", "needs confirm=true"}, []string{"either way"}},
		// Arcane v3.3.0 (#5249) asks every remote environment and keeps
		// a repository a sync uses, each refusal a 409 with its own text.
		{gitrepository.ActionDelete, []string{"409", "repository is used by sync configuration(s)", "still referenced by environment", "cannot verify git repository references", "404 Failed to delete git repository", "signing key"}, []string{"404 with the same message"}},
		{gitrepository.ActionTest, []string{"shallow clone", "gitOperationTimeout", "Each run on a known id records", "known_hosts", "an unknown id a 404 (400 on an Arcane older than v3.5.0)", "disabled repository too"}, nil},
		{gitrepository.ActionBranches, []string{"cut after 60 s", "remote HEAD points to", "by name", "404 when the id is unknown (400 on an Arcane older than v3.5.0)"}, nil},
		{gitrepository.ActionBrowseFiles, []string{"shallow clone", "gitOperationTimeout", "answers 400 without it", "does not exist", "unknown id with 404 (400 on an Arcane older than v3.5.0)", "disabled repository too"}, nil},
		{gitrepository.ActionSync, []string{"deleting every repository not listed", "are used by sync configuration(s) and were not deleted", "foreign key cascades", "provider or description clears", "a url with a password is not refused", "no event is recorded", "environment.sync"}, nil},
	}
	for _, c := range cases {
		s := spec(t, c.id)
		for _, w := range c.want {
			if !strings.Contains(s.Usage, w) {
				t.Errorf("%s usage lacks %q: %s", c.id, w, s.Usage)
			}
		}
		for _, n := range c.not {
			if strings.Contains(s.Usage, n) {
				t.Errorf("%s usage still says %q", c.id, n)
			}
		}
	}
}

// TestParamNotes_ArcaneV321 holds the parameter notes v3.2.1 needs: the
// disabled repository refused by GitOps (#5172), the provider and its
// enum, sort by url (json-name lookup in PaginateAndSortDB), the
// password check of url on create and update (#5090) but not on sync.
func TestParamNotes_ArcaneV321(t *testing.T) {
	cases := []struct {
		id, param string
		want      []string
		not       []string
	}{
		{gitrepository.ActionCreate, "enabled", []string{"Defaults to true", "400 repository is disabled", "`gitops.import` fails that item only (failedCount and errors)", "scheduled runs of its syncs are skipped", "work on a disabled repository"}, []string{"either way", "`gitops.import` and `gitops.sync` refuse"}},
		{gitrepository.ActionUpdate, "enabled", []string{"400 repository is disabled", "`gitops.sync`", "Leaving it out keeps"}, []string{"either way"}},
		{gitrepository.ActionCreate, "provider", []string{"web UI", "Forgejo", "neutral host", "never checked against the remote", "gitRepositoryProvider", "Left out, it is empty"}, nil},
		{gitrepository.ActionUpdate, "provider", []string{"web UI", "An empty string clears it"}, nil},
		{gitrepository.ActionSync, "repositories[].provider", []string{"Not checked against that list here", "Left out, the stored one is emptied"}, nil},
		{gitrepository.ActionSync, "repositories[].url", []string{"not refused here"}, nil},
		{gitrepository.ActionSync, "repositories", []string{"or null", "nothing is deleted"}, nil},
		{gitrepository.ActionCreate, "url", []string{"Since Arcane v3.2.1", "refused with 400"}, nil},
		{gitrepository.ActionUpdate, "url", []string{"an empty string counts, and clears it"}, nil},
		{gitrepository.ActionCreate, "commitAuthorName", []string{"backup or bidirectional mode"}, nil},
		{gitrepository.ActionList, "sort", []string{"name, url, provider", "Another value is ignored"}, []string{"url included", "500"}},
	}
	for _, c := range cases {
		note := spec(t, c.id).ParamNotes[c.param].Description
		for _, w := range c.want {
			if !strings.Contains(note, w) {
				t.Errorf("%s %s note lacks %q: %s", c.id, c.param, w, note)
			}
		}
		for _, n := range c.not {
			if strings.Contains(note, n) {
				t.Errorf("%s %s note still says %q", c.id, c.param, n)
			}
		}
	}
}

// TestTexts_SavedCredentials holds the texts to Arcane v3.4.1's saved
// credentials (backend/internal/gitrepo/credentials.go, gitutil.AuthConfig.
// ValidateTarget) and to the push queueSync starts after a change
// (gitrepo/handler.go), checked live on the estate.
func TestTexts_SavedCredentials(t *testing.T) {
	const pushed = "pushes the change to every remote environment right away in the background"
	for _, c := range []struct {
		id, param string // param "" is the usage
		want      []string
	}{
		{gitrepository.ActionCreate, "", []string{"either authType (none, http or ssh) or credentialId", pushed}},
		{gitrepository.ActionUpdate, "", []string{"refuses a token, username or sshKey of its own (400)", "git_repository.credential_update", pushed}},
		{gitrepository.ActionDelete, "", []string{"A saved credential the repository used stays", pushed}},
		{gitrepository.ActionGet, "", []string{"credentialId when it uses a saved credential", "hasToken and hasSshKey are false while it still authenticates"}},
		{gitrepository.ActionList, "", []string{"credentialId when it uses a saved credential"}},
		{gitrepository.ActionCreate, "credentialId", []string{"never with them (400)", "with the same port", "https:// without a user part", "http:// is refused", "refuses sshHostKeyVerification skip"}},
		{gitrepository.ActionUpdate, "credentialId", []string{"null or an empty string detaches", "leaves authType none unless authType is sent too"}},
		{gitrepository.ActionCreate, "authType", []string{"With credentialId leave it out"}},
		{gitrepository.ActionCredentialList, "", []string{"repositoryCount", "never returned", "pushed to this instance is listed too"}},
		{gitrepository.ActionCredentialCreate, "", []string{"only ever sent over https://", "a name already used with 409", "first repository that uses it"}},
		{gitrepository.ActionCredentialCreate, "host", []string{"host and port must both match the url's", "cannot change later"}},
		{gitrepository.ActionCredentialPublicKey, "", []string{"deploy key on the git host", "authorized_keys format", "the stored private key, which is never returned", "both fail with 404", "Needs Arcane v3.5.0 or later"}},
		{gitrepository.ActionCredentialPublicKey, "id", []string{"authType is ssh", "`git_repository.credential_list`"}},
		{gitrepository.ActionCredentialUpdate, "", []string{"applies at once to every repository", "host and authType cannot change (400", "to every remote environment in the background"}},
		{gitrepository.ActionCredentialDelete, "", []string{"refused with 409 while a repository uses it", "credentialId null"}},
		{gitrepository.ActionSync, "credentials", []string{"missing here is deleted unless", "conflicting credential"}},
		{gitrepository.ActionSync, "repositories[].credentialId", []string{"400 invalid credential binding, before anything is applied"}},
		{gitrepository.ActionSync, "repositories[].sshHostKeyVerification", []string{"Left out, accept_new is stored, for a new repository and an existing one alike"}},
	} {
		s := spec(t, c.id)
		text := s.Usage
		if c.param != "" {
			text = s.ParamNotes[c.param].Description
		}
		for _, w := range c.want {
			if !strings.Contains(text, w) {
				t.Errorf("%s %s lacks %q: %s", c.id, c.param, w, text)
			}
		}
	}
}

// TestServedText_D47: every text the overlay writes is printable ASCII
// without a semicolon.
func TestServedText_D47(t *testing.T) {
	for _, s := range gitrepository.Specs() {
		texts := []string{s.Usage, s.NoNextSteps}
		texts = append(texts, s.NextSteps...)
		texts = append(texts, s.Aliases...)
		for _, n := range s.ParamNotes {
			texts = append(texts, n.Description)
		}
		if s.ConfirmNote != nil {
			texts = append(texts, s.ConfirmNote.Text)
		}
		for _, text := range texts {
			if r := d47(text); r >= 0 {
				t.Errorf("%s has %q outside D47 text in %q", s.ID, r, text)
			}
		}
	}
}
