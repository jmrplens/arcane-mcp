// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package modeleval

import (
	"context"
	"slices"
	"testing"
)

// A removal that answers any of the three not-found wordings is a resource
// already gone; anything else is a problem.
func TestNotFound_EachWording(t *testing.T) {
	for text, want := range map[string]bool{
		"Container Not Found":            true,
		"Error: No such image: x":        true,
		"arcane answered 404":            true,
		"conflict: the volume is in use": false,
		"":                               false,
	} {
		if got := notFound(text); got != want {
			t.Errorf("notFound(%q) = %v, want %v", text, got, want)
		}
	}
}

// The networks Docker makes for a Swarm are spared by name or by their
// swarm scope; a local network of another name is not.
func TestSwarmNetwork_ByNameOrScope(t *testing.T) {
	tests := []struct {
		item map[string]any
		want bool
	}{
		{map[string]any{"name": "ingress"}, true},
		{map[string]any{"name": "docker_gwbridge", "scope": "local"}, true},
		{map[string]any{"name": "me-ab12cd-overlay", "scope": "swarm"}, true},
		{map[string]any{"name": "me-ab12cd-net", "scope": "local"}, false},
	}
	for _, tt := range tests {
		if got := swarmNetwork(tt.item); got != tt.want {
			t.Errorf("swarmNetwork(%v) = %v, want %v", tt.item, got, tt.want)
		}
	}
}

// The image sweep deletes, by tag, what the run made or pulled and what
// was not there before it; a tag that predates the run and is neither stays.
// Without a snapshot only the run's own tags go.
func TestSweep_ImagesByTag(t *testing.T) {
	token := "ab12cd"
	item := map[string]any{"repoTags": []any{"kept:1", "me-" + token + "/old:1", pulledByCases + ":latest", "new:1"}}
	var deleted []string
	r := &recorder{lists: map[string][]any{imagesKey: {item}}}
	exec := func(ctx context.Context, id string, params map[string]any, confirm bool) (map[string]any, bool, string, error) {
		if id == "image.delete" {
			ref, _ := params["imageId"].(string)
			deleted = append(deleted, ref)
		}
		return r.exec(ctx, id, params, confirm)
	}
	before := map[string]map[string]bool{imagesKey: {"kept:1": true, "me-" + token + "/old:1": true, pulledByCases + ":latest": true}}
	if problems := sweep(context.Background(), exec, token, before); len(problems) != 0 {
		t.Fatalf("problems %v", problems)
	}
	if want := []string{"me-" + token + "/old:1", pulledByCases + ":latest", "new:1"}; !slices.Equal(deleted, want) {
		t.Errorf("deleted %v, want %v", deleted, want)
	}
	deleted = nil
	if problems := sweep(context.Background(), exec, token, nil); len(problems) != 0 {
		t.Fatalf("problems %v", problems)
	}
	if want := []string{"me-" + token + "/old:1", pulledByCases + ":latest"}; !slices.Equal(deleted, want) {
		t.Errorf("deleted without a snapshot %v, want %v", deleted, want)
	}
}

// A list that answers an error lists nothing, whatever data came with it.
func TestListItems_ErrorAnswerListsNothing(t *testing.T) {
	exec := func(context.Context, string, map[string]any, bool) (map[string]any, bool, string, error) {
		return map[string]any{"items": []any{map[string]any{"id": "x"}}}, true, "boom", nil
	}
	if got := listItems(context.Background(), exec, "network.list", nil); got != nil {
		t.Errorf("listItems of an error answer = %v, want nil", got)
	}
}
