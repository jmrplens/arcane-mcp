// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package swarmstack_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/swarmstack"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range swarmstack.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// Every action that updates, removes or replaces a stack needs
// confirmation, each with a note saying what goes: deploy and source_update
// rewrite services, configs, secrets and the saved source, up redeploys the
// saved source with prune and resolveImage always (Arcane v3.2.1
// stacks/service.go UpStack), force_update replaces every task of every
// service (Arcane v3.3.0 ForceUpdateStack), down and delete remove the
// running stack.
// The reads and render_config (a POST that saves nothing) need none.
func TestDestructive_Classification(t *testing.T) {
	destructive := map[string]string{
		swarmstack.ActionDeploy:       "updated in place",
		swarmstack.ActionSourceUpdate: "redeployed from the changed source",
		swarmstack.ActionUp:           "not in the saved source are removed",
		swarmstack.ActionForceUpdate:  "The old containers stop and stay as task history",
		swarmstack.ActionDown:         "until the stack is brought up again",
		swarmstack.ActionDelete:       "cannot be brought up again",
	}
	args := map[string]any{"name": "shop", "composeContent": "services: {}"}
	for _, s := range swarmstack.Specs() {
		want, isDestructive := destructive[s.ID]
		if got := s.DestructiveFor(args); got != isDestructive {
			t.Errorf("%s DestructiveFor = %v, want %v", s.ID, got, isDestructive)
		}
		note := s.ConfirmNoteFor(args)
		if isDestructive && !strings.Contains(note, want) {
			t.Errorf("%s ConfirmNoteFor = %q, want %q", s.ID, note, want)
		}
		if !isDestructive && note != "" {
			t.Errorf("%s has a confirm note but needs no confirmation: %q", s.ID, note)
		}
	}
}

// TestUsage_V321Notes: the texts follow what Arcane v3.2.1 does. A
// source_update keeps every field it is not sent (types.Update and
// SubmittedFields), services and tasks answer an empty page for a stack
// with only a saved source, down needs running services and since v3.5.0
// answers its refusals with 400 and the reason (mapSwarmServiceError,
// #5628), down and delete wait for the tasks within swarmOperationTimeout
// plus the longest stop_grace_period (#5632) and a retry after that timeout is a 404 for a stack with no saved source
// (RemoveStack checks getPersistedStackSourceSummary once no service is
// left), source_update always sends registry credentials so an image that
// matches one is queried and keeps its platforms, a deploy that fails puts
// the previous source back or removes a new one (v3.5.0, #5685), and up
// pins every digest again.
func TestUsage_V321Notes(t *testing.T) {
	for id, wants := range map[string][]string{
		swarmstack.ActionList:         {"hasSource", "clusterId", "409 outside a swarm, 403 on a worker"},
		swarmstack.ActionSourceUpdate: {"a field left out keeps its saved value", "resolveImage changed", "restores the previous source", "matches no credentialed registry"},
		swarmstack.ActionServices:     {"An empty page when only a saved source is left", "404 when the stack has neither"},
		swarmstack.ActionTasks:        {"An empty page when only a saved source is left", "serviceId"},
		swarmstack.ActionDown:         {"Refused with 400 and the reason", "no service of the stack is running", "an Arcane older than v3.5.0 answers the first and the last with a bare 500", "the longest stop_grace_period"},
		swarmstack.ActionDelete:       {"swarmOperationTimeout", "since Arcane v3.5.0, the longest stop_grace_period", "call it again", "deployed outside Arcane the second call is a 404"},
		// Arcane v3.4.2 DeployStack (#5547) validates the name and
		// resolveImage before upsertStackSource.
		swarmstack.ActionDeploy:       {"An invalid name or resolveImage is refused with 400 before anything is saved (since Arcane v3.4.2)", "for an invalid compose (400) too, leaves the saved source as it was before the call", "What Docker had already created or updated stays", "An Arcane older than v3.5.0 keeps the source of the failed deploy instead", "<stack>_<key>_<hash>"},
		swarmstack.ActionUp:           {"resolveImage always", "prune", "404 when no source is saved"},
		swarmstack.ActionRenderConfig: {"<stack>_<key>_<hash>", "400"},
		// Arcane v3.5.0 ForceUpdateStack (stacks/service.go:670-672): a stack
		// that is down is refused with 400.
		swarmstack.ActionForceUpdate: {"Arcane v3.3.0", "drops the pinned digest", "stops at the first service Docker refuses", "fails with 400 is not running (an Arcane older than v3.5.0 answers 500 Failed to force update swarm stack)", "stop and stay, with their anonymous volumes, as task history"},
	} {
		u := spec(t, id).Usage
		for _, want := range wants {
			if !strings.Contains(u, want) {
				t.Errorf("%s usage lacks %q: %s", id, want, u)
			}
		}
	}
	// The sort keys Arcane v3.5.0 added (#5822).
	for id, want := range map[string]string{
		swarmstack.ActionList:     "createdAt and updatedAt",
		swarmstack.ActionServices: "since Arcane v3.5.0, stackName",
		swarmstack.ActionTasks:    "Since Arcane v3.5.0 also name, desiredState, and nodeName and currentState",
	} {
		if d := spec(t, id).ParamNotes["sort"].Description; !strings.Contains(d, want) {
			t.Errorf("%s sort note lacks %q: %q", id, want, d)
		}
	}
	notes := spec(t, swarmstack.ActionSourceUpdate).ParamNotes
	for _, p := range []string{"composeContent", "overrideContent", "envContent", "files"} {
		if d := notes[p].Description; !strings.Contains(d, "Left out, the saved") {
			t.Errorf("source_update %s note = %q, want the partial-update rule", p, d)
		}
	}
	if d := spec(t, swarmstack.ActionDeploy).ParamNotes["resolveImage"].Description; !strings.Contains(d, "Placement.Platforms") || !strings.Contains(d, "Since Arcane v3.3.0 an update that keeps a service's pinned digest also keeps the platform constraints") {
		t.Errorf("deploy resolveImage note lacks the platforms caveat of the releases before v3.3.0 (#5214): %q", d)
	}
	// The Swarm manager crash that drop causes for a service with no
	// placement, seen live on the e2e estate on Arcane v3.2.1 (dockerd 28,
	// swarmkit nodeMatches): both actions that update with a kept digest
	// warn of it, for an Arcane older than v3.3.0 only.
	for _, text := range []string{
		spec(t, swarmstack.ActionDeploy).ParamNotes["resolveImage"].Description,
		spec(t, swarmstack.ActionSourceUpdate).Usage,
	} {
		if !strings.Contains(text, "deploy.placement") || !strings.Contains(text, "Swarm manager") || !strings.Contains(text, "on such an Arcane") {
			t.Errorf("text lacks the Swarm manager crash caveat of older releases: %q", text)
		}
		if strings.Contains(text, "On Arcane v3.2.1") {
			t.Errorf("text states the v3.2.1 behavior as current: %q", text)
		}
	}
}

// No text keeps a v2 or v3.0 claim: the whole-source replacement of
// source_update, the 404 of services and tasks for a stack with a saved
// source, and the swarm:stacks permission of v2 (v3.2.1 reads the source
// with swarm-stacks:read).
func TestTexts_NoStaleClaims(t *testing.T) {
	stale := []string{"replaces the whole saved source", "send every extra file again", "404 when the stack has no services", "even if a saved source exists", "swarm:stacks", "swarm:read", "send it back whole", "even when the name itself is refused"}
	for _, s := range swarmstack.Specs() {
		texts := append([]string{s.Usage, s.NoNextSteps}, s.NextSteps...)
		for _, p := range s.ParamNotes {
			texts = append(texts, p.Description)
		}
		if s.ConfirmNote != nil {
			texts = append(texts, s.ConfirmNote.Text)
		}
		for _, text := range texts {
			for _, old := range stale {
				if strings.Contains(text, old) {
					t.Errorf("%s keeps %q: %s", s.ID, old, text)
				}
			}
		}
	}
}

// The source_update example changes one field only, as a partial update
// is meant to be called.
func TestSourceUpdate_ExampleIsPartial(t *testing.T) {
	ex := spec(t, swarmstack.ActionSourceUpdate).Example
	if len(ex) != 2 || ex["name"] == nil || ex["envContent"] == nil {
		t.Errorf("source_update example = %v, want name and envContent only", ex)
	}
}
