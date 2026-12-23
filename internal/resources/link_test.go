// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package resources_test

import (
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/resources"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Exactly the get actions with a one-object template are linked, each to
// its own template; list resources and fixed ones are not.
func TestLinkGetActions(t *testing.T) {
	specs, err := tools.AllSpecs()
	if err != nil {
		t.Fatal(err)
	}
	resources.LinkGetActions(specs)
	want := map[string]string{
		"environment.get": "arcane://environment/{environmentId}",
		"container.get":   "arcane://environment/{environmentId}/container/{containerId}",
		"project.get":     "arcane://environment/{environmentId}/project/{projectId}",
	}
	for i := range specs {
		s := &specs[i]
		uri, linked := want[s.ID]
		switch {
		case linked && (s.ResourceLink == nil || s.ResourceLink.URI != uri || s.ResourceLink.MIMEType != resources.JSONType || s.ResourceLink.Name == ""):
			t.Errorf("%s: link %+v, want %s", s.ID, s.ResourceLink, uri)
		case !linked && s.ResourceLink != nil:
			t.Errorf("%s is linked to %s", s.ID, s.ResourceLink.URI)
		}
	}
}

// Only a get action is linked: specs that name every data resource's action
// but as another verb get no link, template or not.
func TestLinkGetActions_OnlyGetActions(t *testing.T) {
	var specs []toolutil.ActionSpec
	for _, r := range resources.Data {
		specs = append(specs, toolutil.ActionSpec{ID: r.Action, Action: "inspect"})
	}
	resources.LinkGetActions(specs)
	for _, s := range specs {
		if s.ResourceLink != nil {
			t.Errorf("%s (not a get action) is linked to %s", s.ID, s.ResourceLink.URI)
		}
	}
}
