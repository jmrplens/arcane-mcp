// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package webhook_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/outputfit"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/webhook"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func TestTrigger_PostsTokenAnonymously(t *testing.T) {
	var spec *toolutil.ActionSpec
	for _, s := range webhook.Specs() {
		if s.ID == webhook.ActionTrigger {
			spec = &s
		}
	}
	if spec == nil || spec.Handler == nil {
		t.Fatal("webhook.trigger has no handler")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.EscapedPath() != "/api/webhooks/trigger/tok%2Fen" || r.Header.Get("X-API-Key") != "" {
			t.Errorf("request = %s %s key=%q", r.Method, r.URL.EscapedPath(), r.Header.Get("X-API-Key"))
		}
		w.Header().Set("Content-Type", "application/json")
		// Arcane's answer (backend/api/webhooks_trigger.go): 202 with the
		// action left running in the background.
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"success":true,"data":{"status":"accepted"}}`)
	}))
	defer srv.Close()
	c, _ := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
	res, err := spec.Run(context.Background(), &toolutil.Deps{Client: c}, map[string]any{"token": "tok/en"})
	if err != nil || res.Data["status"] != "accepted" {
		t.Fatalf("res = %v, err = %v", res, err)
	}
	outputfit.Check(t, webhook.ActionTrigger, res.Data)
	if _, err = spec.Run(context.Background(), &toolutil.Deps{Client: c}, map[string]any{"token": 1}); err == nil {
		t.Fatal("bad args accepted")
	}
}

// spec returns the webhook action id from the domain's own declarations.
func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range webhook.Specs() {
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

// TestDestructive_WebhookActions: delete needs confirmation (the token
// stops working for every caller), and so does every trigger, whatever its
// token: the action it runs is the one stored with the webhook (a project
// down, a redeploy, an image update, an updater run or a GitOps sync,
// Arcane v3.2.1 webhook/service.go:858-1224), which the arguments do not
// show. create and update store the webhook, which asks only when its
// targetMode reaches every project or sync of an environment or a
// repository, or an update names the repository (Arcane v3.4.0, D10), and
// list reads.
func TestDestructive_WebhookActions(t *testing.T) {
	cases := []struct {
		id   string
		args map[string]any
		want bool
	}{
		{webhook.ActionTrigger, map[string]any{"token": "arc_wh_0123456789"}, true},
		{webhook.ActionTrigger, map[string]any{}, true},
		{webhook.ActionDelete, map[string]any{"webhookId": "w"}, true},
		{webhook.ActionUpdate, map[string]any{"webhookId": "w", "enabled": false}, false},
		{webhook.ActionUpdate, map[string]any{"webhookId": "w", "enabled": true}, false},
		{webhook.ActionUpdate, map[string]any{"webhookId": "w", "targetMode": "selected", "resourceIds": []any{"p", "q"}}, false},
		{webhook.ActionUpdate, map[string]any{"webhookId": "w", "targetMode": "all"}, true},
		{webhook.ActionUpdate, map[string]any{"webhookId": "w", "targetMode": "repository", "repositoryId": "r"}, true},
		// Alone, it repoints a webhook already in repository mode.
		{webhook.ActionUpdate, map[string]any{"webhookId": "w", "repositoryId": "r"}, true},
		{webhook.ActionUpdate, map[string]any{"webhookId": "w", "targetMode": "selected", "repositoryId": "r"}, true},
		// Dropping a filter stays within what the mode's confirmation named.
		{webhook.ActionUpdate, map[string]any{"webhookId": "w", "branch": "", "skipDisabled": false, "changedFilesOnly": false}, false},
		{webhook.ActionCreate, map[string]any{"name": "n", "targetType": "project", "actionType": "down", "targetId": "p"}, false},
		{webhook.ActionCreate, map[string]any{"name": "n", "targetType": "project", "targetMode": "selected", "resourceIds": []any{"p", "q"}}, false},
		{webhook.ActionCreate, map[string]any{"name": "n", "targetType": "project", "actionType": "down", "targetMode": "all"}, true},
		{webhook.ActionCreate, map[string]any{"name": "n", "targetType": "gitops", "targetMode": " Repository ", "repositoryId": "r"}, true},
		{webhook.ActionList, map[string]any{}, false},
	}
	for _, c := range cases {
		s := spec(t, c.id)
		if got := s.DestructiveFor(c.args); got != c.want {
			t.Errorf("%s %v destructive = %v, want %v", c.id, c.args, got, c.want)
		}
	}
	if s := spec(t, webhook.ActionTrigger); !s.Mutating || !s.Destructive || len(s.DestructiveWhen) != 0 {
		t.Errorf("webhook.trigger mutating = %v, destructive = %v, conditions = %v", s.Mutating, s.Destructive, s.DestructiveWhen)
	}
}

// TestConfirmNotes: the trigger's note says what the hidden action can do
// and how to find out which webhook a token fires, delete's that every
// caller of the token loses it, and the actions that never ask have none.
func TestConfirmNotes(t *testing.T) {
	cases := []struct {
		id   string
		args map[string]any
		want []string
	}{
		{webhook.ActionTrigger, map[string]any{"token": "arc_wh_0123456789"}, []string{"does not show", "project down removes its containers", "recreates containers", "every pending image update", "GitOps sync can redeploy", "tokenPrefix"}},
		{webhook.ActionDelete, map[string]any{"webhookId": "w"}, []string{"stops working at once", "404", "new token"}},
		{webhook.ActionCreate, map[string]any{"targetType": "project", "targetMode": "all"}, []string{"all the projects or GitOps syncs of the environment", "added later included", "no other credential"}},
		{webhook.ActionUpdate, map[string]any{"webhookId": "w", "targetMode": "repository"}, []string{"all the syncs of the repository", "added later included"}},
		{webhook.ActionUpdate, map[string]any{"webhookId": "w", "repositoryId": "r"}, []string{"all the syncs of the repository", "added later included"}},
	}
	for _, c := range cases {
		note := spec(t, c.id).ConfirmNoteFor(c.args)
		for _, w := range c.want {
			if !strings.Contains(note, w) {
				t.Errorf("%s note lacks %q: %q", c.id, w, note)
			}
		}
	}
	if s := spec(t, webhook.ActionList); s.ConfirmNote != nil {
		t.Errorf("%s has a confirm note: %q", s.ID, s.ConfirmNote.Text)
	}
	for _, id := range []string{webhook.ActionCreate, webhook.ActionUpdate} {
		if note := spec(t, id).ConfirmNoteFor(map[string]any{"targetId": "p"}); note != "" {
			t.Errorf("%s of one target shows a confirm note: %q", id, note)
		}
	}
}

// TestUsage_ArcaneV341 holds the usage notes to what Arcane v3.4.1 does
// (backend/internal/webhook/handler.go, service.go, targets.go and
// workflow.go) and away from what the earlier text said: a missing name is
// 400 (#5374), update changes the targets too (#5389), enabled is not
// required on update, a project update needs image-updates:check and apply
// (#5049), the trigger asks for confirmation.
func TestUsage_ArcaneV341(t *testing.T) {
	cases := []struct {
		id   string
		want []string
		not  []string
	}{
		{webhook.ActionCreate, []string{"a missing name fails with 400", "a blank one with 422", "400 invalid target type", "400 target container not found", "targetMode all or repository", "400 invalid webhook target mode, resource IDs or GitOps filters", "provider (refresh, targetId a provider id from variable.provider_list, local environment only)", "variables:providers:refresh globally", "Left out, actionType is update", "image-updates:check and image-updates:apply for a project update", "image-updates:apply for a container update", "gitops:bidirectional", "whatever enabled says", "returned only this once", "forwarded to its agent", "includes the archived projects: up, down, restart and redeploy fail for them, while update runs on the containers an archived project still has and fails when it has none", "stops working when that API key is deleted or expires"}, []string{"projects:update for", "image-updates:check for container", "fails with 500", "failed to load gitops sync"}},
		{webhook.ActionList, []string{"20 per page since Arcane v3.2.0", "tokenPrefix", "Environment updater", "never listed", "per environment", "A webhook of several targets, or of all of them, has no targetId or targetName"}, nil},
		{webhook.ActionUpdate, []string{"since Arcane v3.4.0, changes the targets", "name, targetType and actionType are accepted but ignored", "Fields left out keep their value", "a new targetMode starts targetId, resourceIds and repositoryId over", "becomes the webhook's owner", "403 webhook is disabled", "permission of the webhook's own action", "or any repositoryId, needs confirm=true", "fail once that key is deleted or expires", "enabled alone changes no owner", "whose GitOps sync was deleted fails with 404, or with 500 load remote sync when it names that single sync of a remote environment"}, []string{"required boolean", "Only toggles enabled"}},
		{webhook.ActionDelete, []string{"stops working at once", "404", "already accepted still runs", "enabled=false"}, nil},
		{webhook.ActionTrigger, []string{"without this server's API key", "status accepted at once", "403 webhook is disabled", "404", "Webhook trigger failed:", "blocked", "started by System (since Arcane v3.2.1)", "auto_update", "a project or gitops webhook, with one target or many, runs as a job_run activity", "2 succeeded, 1 failed, 0 skipped", "the refused ones included", "failed when any target failed", "success when all were skipped", "4 at a time", "unavailable or timed out is tried again, up to 3 attempts", "so is a failure of the action itself on a remote environment", "last changed its targets", "once that API key is deleted or expires", "or is a GitOps sync that no longer exists records no event", "On the local environment a container start", "a project up, down, restart or redeploy leaves only the job_run", "project ones included, as an activity of that environment started by agent", "Since Arcane v3.4.2 a project up or redeploy of a remote environment reads the agent's deploy stream", "succeeds when the agent's deploy did and fails with the agent's own error, such as project up failed: project is archived", "(before v3.4.2 it is reported as failed with failed to decode response body even when it worked", "Needs confirm=true"}, []string{"each is tried up to 3 times", "a project up, down, restart or redeploy run by a webhook", "On the local environment a target that failed", "cannot read the agent's progress stream", "cannot tell a failed redeploy"}},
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
	if d := spec(t, webhook.ActionCreate).Description; !strings.Contains(d, "GitOps sync") || !strings.Contains(d, "only returned once") {
		t.Errorf("webhook.create description = %q", d)
	}
	// Since v3.4.2 the remote deploy stream is read (webhook/service.go:953-963),
	// so no step tells a client to doubt a failed up or redeploy.
	if steps := strings.Join(spec(t, webhook.ActionTrigger).NextSteps, " "); strings.Contains(steps, "failed to decode response body") {
		t.Errorf("webhook.trigger next steps keep the v3.4.1 decode failure: %s", steps)
	}
}

// TestUsage_OwnerPermissions: every webhook runs with its creator's current
// permissions (TriggerByToken, service.go:789-792, and authorizeExecution,
// targets.go:155-188), and only a project or gitops one changes owner
// (UpdateWebhook, service.go:673-697).
func TestUsage_OwnerPermissions(t *testing.T) {
	for id, wants := range map[string][]string{
		webhook.ActionCreate: {
			"A webhook belongs to the user or API key that creates it and runs with its current permissions",
			"when that user is deleted or disabled, or when the owner loses the permission of the action",
			"although webhook.trigger still answers accepted",
		},
		webhook.ActionUpdate: {"one whose creator's key or user is gone has to be deleted and created again"},
		webhook.ActionTrigger: {
			"A container, updater or provider webhook runs with its creator's permissions too",
			"only as a webhook.trigger event with severity error in event.list",
			"delete it and create it again with a key that lasts",
			"A target of a project or gitops webhook that was skipped",
		},
	} {
		usage := spec(t, id).Usage
		for _, want := range wants {
			if !strings.Contains(usage, want) {
				t.Errorf("%s usage lacks %q", id, want)
			}
		}
		if strings.Contains(usage, "A project or gitops webhook belongs to") {
			t.Errorf("%s usage says only a project or gitops webhook has an owner", id)
		}
	}
}

// TestParamNotes_ArcaneV341 holds the parameter notes v3.4.1 needs: the
// permissions of each action (service.go:209-233), the action defaults
// (:344-369), the container target's re-pointing at each trigger, a moved
// project's webhooks, the targets and filters of #5389 (targets.go:24-96),
// the fields update ignores (:655-724), list's search and sort and the
// trigger's rate limit.
func TestParamNotes_ArcaneV341(t *testing.T) {
	cases := []struct {
		id, param string
		want      []string
		not       []string
	}{
		{webhook.ActionCreate, "actionType", []string{"image-updates:apply for a container update", "image-updates:check and image-updates:apply for a project update", "projects:deploy for a project up or redeploy", "opt-outs ignored", "honoring the auto-update opt-outs", "Left out, update for a container or project"}, []string{"image-updates:check for container update", "projects:update, projects:deploy"}},
		{webhook.ActionCreate, "targetId", []string{"400 target container not found", "current full ID", "`project.transfer`", "one with several resourceIds does not", "leave it out"}, []string{"Arcane does not check these at creation"}},
		{webhook.ActionCreate, "name", []string{"1 to 255", "left out, Arcane answers 400", "422 body.name: expected length >= 1"}, []string{"before the length is checked", "500"}},
		{webhook.ActionCreate, "targetMode", []string{"later ones included", "confirm=true", "Defaults to selected"}, nil},
		{webhook.ActionCreate, "resourceIds", []string{"Project IDs are not checked", "an unknown GitOps sync is refused"}, nil},
		{webhook.ActionCreate, "changedFilesOnly", []string{"changed none of the files it manages", "Only for targetType gitops"}, nil},
		{webhook.ActionCreate, "repositoryId", []string{"`git_repository.list`", "404 git repository not found", "Only for targetType gitops"}, nil},
		{webhook.ActionCreate, "targetType", []string{"400 invalid target type"}, nil},
		{webhook.ActionCreate, "enabled", []string{"always enabled"}, nil},
		{webhook.ActionUpdate, "enabled", []string{"403 webhook is disabled", "Left out, the state does not change"}, nil},
		{webhook.ActionUpdate, "name", []string{"Ignored on update"}, nil},
		{webhook.ActionUpdate, "targetType", []string{"Ignored on update"}, nil},
		{webhook.ActionUpdate, "actionType", []string{"Ignored on update"}, nil},
		{webhook.ActionUpdate, "targetId", []string{"New single target", "`webhook.create`", "targetMode selected"}, []string{"Ignored on update"}},
		{webhook.ActionUpdate, "targetMode", []string{"confirm=true", "Left out, the mode stays"}, nil},
		{webhook.ActionUpdate, "repositoryId", []string{"already in repository mode it is enough alone", "Needs confirm=true"}, nil},
		{webhook.ActionUpdate, "webhookId", []string{"`webhook.list`", "404 webhook not found"}, nil},
		{webhook.ActionDelete, "webhookId", []string{"`webhook.list`", "404 webhook not found"}, nil},
		{webhook.ActionList, "search", []string{"case-insensitive", "tokenPrefix"}, nil},
		{webhook.ActionList, "sort", []string{"lastTriggeredAt", "Any other value sorts by createdAt"}, nil},
		{webhook.ActionList, "limit", []string{"0 or -1"}, nil},
		{webhook.ActionTrigger, "token", []string{"184 hexadecimal", "60 times a minute", "bursts of up to 10", "429", "unknown tokens from one address"}, nil},
	}
	for _, c := range cases {
		note, ok := spec(t, c.id).ParamNotes[c.param]
		if !ok {
			t.Errorf("%s has no note on %s", c.id, c.param)
			continue
		}
		for _, w := range c.want {
			if !strings.Contains(note.Description, w) {
				t.Errorf("%s %s lacks %q: %s", c.id, c.param, w, note.Description)
			}
		}
		for _, n := range c.not {
			if strings.Contains(note.Description, n) {
				t.Errorf("%s %s still says %q", c.id, c.param, n)
			}
		}
	}
}

// TestRendering: the list shows a webhook's target, action, state and
// token prefix, and create's answer leads with the token shown only once.
func TestRendering(t *testing.T) {
	list := spec(t, webhook.ActionList).Rendering
	if !slices.Equal(list.Columns, []string{"id", "name", "targetType", "actionType", "targetName", "enabled", "lastTriggeredAt", "tokenPrefix"}) || !strings.Contains(list.Empty, "per environment") {
		t.Errorf("webhook.list rendering = %+v", list)
	}
	if kf := spec(t, webhook.ActionCreate).Rendering.KeyFields; len(kf) < 2 || kf[0] != "id" || kf[1] != "token" {
		t.Errorf("webhook.create key fields = %v", kf)
	}
}

// TestServedText_D47: everything the overlay serves is printable ASCII
// without a semicolon.
func TestServedText_D47(t *testing.T) {
	for _, s := range webhook.Specs() {
		texts := append([]string{s.Title, s.Description, s.Usage, s.NoNextSteps, s.Rendering.Empty}, s.Aliases...)
		texts = append(texts, s.NextSteps...)
		if s.ConfirmNote != nil {
			texts = append(texts, s.ConfirmNote.Text)
		}
		for _, n := range s.ParamNotes {
			texts = append(texts, n.Description, n.ExternalID)
		}
		for _, text := range texts {
			if r := d47(text); r != -1 {
				t.Errorf("%s serves %q outside D47 in %q", s.ID, r, text)
			}
		}
	}
}
