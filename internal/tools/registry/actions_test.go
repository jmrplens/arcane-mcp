// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package registry_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/registry"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range registry.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

const exampleID = "3f6d2a8e-5b1c-4e7a-9d2f-8c4b6a1e0f37"

// delete, tag_delete and sync always ask for confirmation. update asks
// when it passes a token or an AWS credential field, which replace or drop
// a stored secret no action reads back (Arcane v3.2.1 service.go:481-510),
// and not for the fields a get shows again.
func TestDestructive_RegistryActions(t *testing.T) {
	cases := []struct {
		id                    string
		mutating, destructive bool
		args                  map[string]any
	}{
		{registry.ActionList, false, false, map[string]any{"search": "example.com"}},
		{registry.ActionGet, false, false, map[string]any{"id": exampleID}},
		{registry.ActionPullUsage, false, false, map[string]any{}},
		{registry.ActionRepositories, false, false, map[string]any{"id": exampleID}},
		{registry.ActionTags, false, false, map[string]any{"id": exampleID, "repository": "acme/web"}},
		{registry.ActionCreate, true, false, map[string]any{"url": "registry.example.com", "username": "ci-bot", "token": "Zp7Qe2xL9vKc4RwTn8Hs"}},
		{registry.ActionTest, true, false, map[string]any{"id": exampleID}},
		{registry.ActionDelete, true, true, map[string]any{"id": exampleID}},
		{registry.ActionTagDelete, true, true, map[string]any{"id": exampleID, "repository": "acme/web", "tag": "1.4.2"}},
		{registry.ActionSync, true, true, map[string]any{"registries": []any{}}},
	}
	for _, c := range cases {
		s := spec(t, c.id)
		if s.Mutating != c.mutating || s.Destructive != c.destructive {
			t.Errorf("%s Mutating=%v Destructive=%v, want %v %v", c.id, s.Mutating, s.Destructive, c.mutating, c.destructive)
		}
		if s.DestructiveWhen != nil {
			t.Errorf("%s DestructiveWhen = %v, want none", c.id, s.DestructiveWhen)
		}
		for _, args := range []map[string]any{{}, c.args} {
			if got := s.DestructiveFor(args); got != c.destructive {
				t.Errorf("%s DestructiveFor(%v) = %v, want %v", c.id, args, got, c.destructive)
			}
		}
	}

	upd := spec(t, registry.ActionUpdate)
	if !upd.Mutating || !upd.Destructive || !upd.ConditionallyDestructive() {
		t.Fatalf("update Mutating=%v Destructive=%v conditional=%v, want all true", upd.Mutating, upd.Destructive, upd.ConditionallyDestructive())
	}
	updCases := []struct {
		args map[string]any
		want bool
	}{
		{map[string]any{"id": exampleID}, false},
		{map[string]any{"id": exampleID, "description": "x", "enabled": false, "repositoryNames": []any{}, "url": "registry.example.com"}, false},
		{map[string]any{"id": exampleID, "username": "ci-bot", "awsRegion": "eu-west-1", "insecure": true}, false},
		{map[string]any{"id": exampleID, "token": "Zp7Qe2xL9vKc4RwTn8Hs"}, true},
		{map[string]any{"id": exampleID, "token": ""}, true},
		{map[string]any{"id": exampleID, "awsSecretAccessKey": "s"}, true},
		{map[string]any{"id": exampleID, "awsAccessKeyId": ""}, true},
		{map[string]any{"id": exampleID, "awsAccessKeyId": "AKIAIOSFODNN7EXAMPLE"}, true},
	}
	for _, c := range updCases {
		if got := upd.DestructiveFor(c.args); got != c.want {
			t.Errorf("update DestructiveFor(%v) = %v, want %v", c.args, got, c.want)
		}
	}
	if got := upd.DestructiveWhenText(); got != "token is passed or awsSecretAccessKey is passed or awsAccessKeyId is passed" {
		t.Errorf("update DestructiveWhenText = %q", got)
	}
}

// Each destructive call's refusal carries its note, a harmless update has
// none, and the read and create actions have no note at all.
func TestConfirmNotes(t *testing.T) {
	notes := map[string]struct {
		args map[string]any
		want string
	}{
		registry.ActionDelete:    {map[string]any{"id": exampleID}, "No action reads the secret back, so creating it again needs the credentials from their source"},
		registry.ActionTagDelete: {map[string]any{"id": exampleID, "repository": "acme/web", "tag": "1.4.2"}, "every tag on the same digest goes with it, and the image can only come back by pushing it again"},
		registry.ActionSync:      {map[string]any{"registries": []any{}}, "Every registry of this instance missing from the list is deleted with its stored secret"},
		registry.ActionUpdate:    {map[string]any{"id": exampleID, "token": "t"}, `awsAccessKeyId "" drops the stored AWS secret`},
	}
	for id, c := range notes {
		if got := spec(t, id).ConfirmNoteFor(c.args); !strings.Contains(got, c.want) {
			t.Errorf("%s confirm note = %q, want it to hold %q", id, got, c.want)
		}
	}
	if got := spec(t, registry.ActionUpdate).ConfirmNoteFor(map[string]any{"id": exampleID, "enabled": false}); got != "" {
		t.Errorf("update without a credential field has confirm note %q", got)
	}
	for _, id := range []string{registry.ActionList, registry.ActionGet, registry.ActionCreate, registry.ActionTest, registry.ActionPullUsage, registry.ActionRepositories, registry.ActionTags} {
		if n := spec(t, id).ConfirmNote; n != nil {
			t.Errorf("%s has a confirm note %q", id, n.Text)
		}
	}
}

// The sentences that hold what Arcane v3.2.1 does, and none of the claims
// they replaced.
func TestUsage_ArcaneV321(t *testing.T) {
	want := map[string][]string{
		registry.ActionList: {
			"host and namespace (the url split into its host and namespace path)",
			"Tokens and AWS secrets are never returned. Needs registries:list.",
		},
		registry.ActionGet: {
			"An unknown id answers 404 Container registry not found.",
			"Needs registries:read.",
		},
		registry.ActionCreate: {
			"pulls, project deploys and builds, Swarm service deploys, image update checks and vulnerability scans",
			"pulls and update checks try the one whose namespace path best matches the image first, then the others, then anonymously",
			"Swarm service deploys use only that best match, and project builds and vulnerability scans one login per host",
			"Arcane does not refuse a second registry for the same url.",
			"pulls follow the Docker daemon's own insecure-registries setting",
			"pushes the manager's whole registry set to every remote environment in the background",
			"Needs registries:create.",
		},
		registry.ActionUpdate: {
			"while a new namespace path on the same host does not",
			"(an empty string, [] or null clears it)",
			"A failure there is only logged: environment.sync pushes again.",
			"Needs registries:update.",
		},
		registry.ActionDelete: {
			"Arcane then tries the other stored registries of that host, if any, and otherwise pulls from it anonymously.",
			"Needs registries:delete.",
		},
		registry.ActionTest: {
			"Arcane manager's local Docker daemon (not a remote environment's)",
			"Registry saved (no credentials to test)",
			"400 Registry test failed: registry login failed",
			"Needs registries:test.",
		},
		registry.ActionPullUsage: {
			"provider (dockerhub, ecr or generic)",
			"Pulls on a remote environment are counted by that agent, not here.",
			"cached for 30 minutes",
			"Needs registries:read.",
		},
		registry.ActionRepositories: {
			"even while the registry is disabled",
			"The names are cached for 30 seconds",
			"answers 400 (the registry denied access with the configured credentials)",
			"Needs registries:browse.",
		},
		registry.ActionTags: {
			"attestation entries left out",
			"except that registry.tag_delete refreshes them",
			"registryTagTimeout setting (120 seconds by default)",
			"Needs registries:browse.",
		},
		// ListToolsImageVersions and IsToolsVersion at v3.4.1.
		registry.ActionToolsVersions: {
			"versions holds the stable releases (such as 1.4.0, no v, no pre-releases), newest first",
			"ghcr.io (the default) or docker.io",
			"one that cannot be reached or refuses fails with 502",
			"It does not say which version is in use",
		},
		registry.ActionTagDelete: {
			"400 the registry does not allow this operation",
			"The blobs stay in the registry's storage until its own garbage collection runs.",
			"Needs registries:delete-tags.",
		},
		registry.ActionSync: {
			"an empty list or null deletes them all",
			"An item equal to the stored registry is left untouched.",
			"nothing checks that a generic item has credentials or that an ecr url is an ECR endpoint",
			"Needs registries:update.",
		},
	}
	// v2 wording: an unspecific "login failed", the instance instead of the
	// manager, and the v2.17.3 source citation.
	gone := []string{`fails with "login failed"`, "Arcane instance's local Docker daemon", "v2.17", "fails with 404"}
	for id, sentences := range want {
		s := spec(t, id)
		for _, w := range sentences {
			if !strings.Contains(s.Usage, w) {
				t.Errorf("%s usage lacks %q", id, w)
			}
		}
		for _, g := range gone {
			if strings.Contains(s.Usage, g) {
				t.Errorf("%s usage still says %q", id, g)
			}
		}
	}
}

// The toolsImageVersion setting is checked for its syntax alone and latest
// is not pulled again by itself (Arcane v3.4.1), so the next step sends the
// model to a listed version and says what an unpublished one leads to.
func TestToolsVersions_SettingStep(t *testing.T) {
	steps := strings.Join(spec(t, registry.ActionToolsVersions).NextSteps, " ")
	for _, want := range []string{
		"Arcane does not check that the version is published, so use one this list holds",
		"Trivy scans fail, and volume and backup helpers run on Arcane's own image instead",
		"With latest, a copy already on the host is reused, however old, until the toolsImageAlwaysPull setting is on.",
	} {
		if !strings.Contains(steps, want) {
			t.Errorf("next steps lack %q: %s", want, steps)
		}
	}
	for _, gone := range []string{"refuses anything else", "follows the newest"} {
		if strings.Contains(steps, gone) {
			t.Errorf("next steps still say %q: %s", gone, steps)
		}
	}
}

func TestParamNotes_ArcaneV321(t *testing.T) {
	cases := []struct{ id, param, want string }{
		{registry.ActionList, "sort", "url, username, description, registryType, insecure, enabled, createdAt or updatedAt"},
		{registry.ActionList, "limit", "-1 returns every registry, and 0 or a value below -1 gives 20"},
		{registry.ActionList, "search", "url, username or description"},
		{registry.ActionCreate, "url", "dkr.ecr-fips and .amazonaws.com.cn"},
		{registry.ActionCreate, "url", "12-digit-account.dkr-ecr.region.on.aws"},
		{registry.ActionCreate, "url", "index.docker.io and registry-1.docker.io are the same host"},
		{registry.ActionCreate, "registryType", "another value answers 400"},
		{registry.ActionCreate, "repositoryNames", "Left out, null or an empty array stores none."},
		{registry.ActionUpdate, "repositoryNames", "an empty array or null clears it"},
		{registry.ActionUpdate, "awsAccessKeyId", "An empty string switches to the default AWS credential chain and drops the stored secret."},
		{registry.ActionRepositories, "limit", "A value above 100, 0 or -1 gives 100, and one below -1 gives 20."},
		{registry.ActionTags, "repository", "Arcane refuses it with 400"},
		{registry.ActionSync, "registries", "an empty array or null deletes them all"},
	}
	for _, c := range cases {
		if got := spec(t, c.id).ParamNotes[c.param].Description; !strings.Contains(got, c.want) {
			t.Errorf("%s %s note %q lacks %q", c.id, c.param, got, c.want)
		}
	}
}

func TestNextSteps(t *testing.T) {
	for _, id := range []string{registry.ActionList, registry.ActionGet, registry.ActionCreate, registry.ActionUpdate, registry.ActionPullUsage, registry.ActionRepositories, registry.ActionTags} {
		if s := spec(t, id); len(s.NextSteps) == 0 || s.NoNextSteps != "" {
			t.Errorf("%s NextSteps=%q NoNextSteps=%q, want next steps", id, s.NextSteps, s.NoNextSteps)
		}
	}
	for _, id := range []string{registry.ActionDelete, registry.ActionTest, registry.ActionTagDelete, registry.ActionSync} {
		if s := spec(t, id); len(s.NextSteps) != 0 || s.NoNextSteps == "" {
			t.Errorf("%s NextSteps=%q NoNextSteps=%q, want a reason for none", id, s.NextSteps, s.NoNextSteps)
		}
	}
	if !slices.Contains(spec(t, registry.ActionUpdate).RelatedActions, "environment.sync") {
		t.Errorf("update related actions lack environment.sync")
	}
}

// Served text (D47): printable ASCII without a semicolon.
func TestServedText_D47(t *testing.T) {
	for _, s := range registry.Specs() {
		texts := append([]string{s.Usage}, s.NextSteps...)
		texts = append(texts, s.Aliases...)
		if s.ConfirmNote != nil {
			texts = append(texts, s.ConfirmNote.Text)
		}
		for _, p := range s.ParamNotes {
			texts = append(texts, p.Description)
		}
		for _, text := range texts {
			for _, r := range text {
				if r < 0x20 || r > 0x7e || r == ';' {
					t.Errorf("%s served text has %q: %q", s.ID, r, text)
					break
				}
			}
		}
	}
}
