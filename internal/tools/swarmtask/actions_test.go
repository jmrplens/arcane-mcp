// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package swarmtask_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/swarmtask"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range swarmtask.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// swarm_task.list only reads: whatever the arguments, it needs no
// confirmation.
func TestList_NeverDestructive(t *testing.T) {
	s := spec(t, swarmtask.ActionList)
	if s.Mutating || s.Destructive || !s.Idempotent {
		t.Fatalf("swarm_task.list Mutating=%v Destructive=%v Idempotent=%v, want a read", s.Mutating, s.Destructive, s.Idempotent)
	}
	if s.DestructiveWhen != nil || s.ConfirmNote != nil {
		t.Fatalf("swarm_task.list has DestructiveWhen=%v ConfirmNote=%v, want none", s.DestructiveWhen, s.ConfirmNote)
	}
	for _, args := range []map[string]any{
		{},
		{"environmentId": "0", "search": "failed", "sort": "updated", "order": "desc", "start": 20, "limit": -1},
	} {
		if s.DestructiveFor(args) {
			t.Errorf("DestructiveFor(%v) = true, want false", args)
		}
		if note := s.ConfirmNoteFor(args); note != "" {
			t.Errorf("ConfirmNoteFor(%v) = %q, want none", args, note)
		}
	}
}

// The sentences that hold what Arcane v3.2.1 does, with the task name and
// error of v3.4.2 (internal/swarm
// handler.go, service.go, types/swarm.go and pkg/pagination), and none of
// the claims they replaced.
func TestUsage_V321Notes(t *testing.T) {
	s := spec(t, swarmtask.ActionList)
	for _, want := range []string{
		// listTasksPaginatedWithFilters passes no filter to TaskList.
		"Every task the swarm keeps, of every service on every node, including tasks that have stopped, failed, been rejected or been shut down",
		"the swarm's Orchestration.TaskHistoryRetentionLimit, 5 by default",
		// SwarmTaskSummary fields, with their omitempty ones.
		"slot (left out for a global service)",
		"containerId (left out until the task has a container), image, createdAt and updatedAt",
		// Arcane v3.4.2 NewSwarmTaskSummary (#5549): task.Name, which Docker
		// leaves empty, else <service>.<slot> or <service>.<nodeId>, and
		// error is Status.Err alone.
		"Each item has id, name, serviceId",
		"Since Arcane v3.4.2 name is <service>.<slot> as docker service ps shows it (such as shop_web.1), or <service>.<nodeId> for a global service",
		"error holds only Docker's error, empty for a task that has not failed (such as a running one)",
		"The past tasks of one slot share its name, so tell them apart by id",
		"search matches task name, service name, node hostname, task ID or current state",
		// Arcane v3.5.0 taskPagination (#5822).
		"sort accepts service, node, state, created or updated, and since Arcane v3.5.0 name, nodeName, currentState and desiredState",
		// ensureSwarmManager through mapSwarmServiceError.
		"an engine outside a swarm fails with 409 Swarm mode is not enabled, and a worker node with 403 Swarm manager access required",
		"On a remote environment its agent answers from its own engine",
		// pagination.BuildResponse: TotalItems after search, GrandTotalItems before.
		"pagination.totalItems counts the tasks search matched, grandTotalItems every task",
		"use swarm_service.tasks, swarm_node.tasks or swarm_stack.tasks instead",
	} {
		if !strings.Contains(s.Usage, want) {
			t.Errorf("usage lacks %q", want)
		}
	}
	// The v2 text's bare failure, and the v3.4.1 claims of an empty name and
	// of the status message in error (#5549).
	for _, gone := range []string{"The environment must be a swarm manager. Otherwise the call fails.", "name is always empty", "status message", "Docker leaves it empty"} {
		if strings.Contains(s.Usage, gone) {
			t.Errorf("usage still says %q", gone)
		}
	}
	for param, want := range map[string]string{
		"search": "matched within each task's name (such as shop_web.1, since Arcane v3.4.2), service name",
		"sort":   "Ties are broken by service name, ascending whatever the order",
		"order":  "any other value, DESC included, sorts ascending",
		"start":  "it is ignored when limit is 0 or -1",
		"limit":  "0 or -1 returns every task, and a value below -1 falls back to 20",
	} {
		if got := s.ParamNotes[param].Description; !strings.Contains(got, want) {
			t.Errorf("%s description %q lacks %q", param, got, want)
		}
	}
	for _, id := range []string{"swarm_service.tasks", "swarm_node.tasks", "swarm_stack.tasks", "swarm_service.logs"} {
		if !slices.Contains(s.RelatedActions, id) {
			t.Errorf("related actions %v lack %s", s.RelatedActions, id)
		}
	}
	if len(s.NextSteps) != 1 || !strings.Contains(s.NextSteps[0], "`swarm_service.logs`, passing the task's serviceId") {
		t.Errorf("next steps = %q, want the swarm_service.logs step for a failed task", s.NextSteps)
	}
}

// Served text (D47): printable ASCII without a semicolon.
func TestServedText_PrintableASCII(t *testing.T) {
	s := spec(t, swarmtask.ActionList)
	texts := append([]string{s.Usage}, s.NextSteps...)
	texts = append(texts, s.Aliases...)
	for _, p := range s.ParamNotes {
		texts = append(texts, p.Description)
	}
	for _, text := range texts {
		for _, r := range text {
			if r < 0x20 || r > 0x7e || r == ';' {
				t.Errorf("served text has %q: %q", r, text)
				break
			}
		}
	}
}
