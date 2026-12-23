// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tools

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// An action's Description is Arcane's own text (or an overlay's
// replacement of it), served first in every surface's description, and
// Arcane writes the permissions it needs into some of them. Those
// sentences are not generated from where Arcane registers the route, so a
// release can leave one behind the code: v3.2.0 and v3.2.1 describe
// restore-project-backup-as-new with "Requires projects:read" while the
// route needs projects:create. These rules hold the served Description to
// api/permissions.yaml and api/permission-notes.yaml (Access, D59).
//
// Usage notes are left out on purpose: they are hand-written, the access
// line served after them is generated from the same tables, and they name
// the permissions of other actions (diagnostics:profile in the diagnostics
// reads, the permissions role.permissions explains) and alternatives
// chosen by an argument ("Needs gitops:backup or gitops:bidirectional by
// mode"), which these rules would refuse.

// permissionToken matches a permission name (group 1): Arcane's names may
// hold more than one colon (projects:jobs:run). A name starts at the start
// of the text or after a character that cannot be part of one, so no name
// is read from inside a longer word (Xprojects:read); Go's regexp has no
// lookbehind, so that character is part of the match. Tokens that are not
// in Arcane's vocabulary (an image reference such as nginx:latest) are
// ignored.
var permissionToken = regexp.MustCompile(`(?:^|[^A-Za-z0-9:-])([a-z][a-z0-9-]*(?::[a-z][a-z0-9-]*)+)`)

// requiresSentence matches "Requires", capitalised, and the permission it
// names first: the unconditional requirement of the call. A capital
// Requires opens a sentence or clause wherever it stands (after a full
// stop, a colon, a parenthesis, a comma); Arcane writes a conditional
// requirement in lower case ("and requires projects:deploy"), which only
// the first rule judges. Between Requires and the name it allows a colon,
// "the", "permission" and an opening backtick (\x60), so "Requires the
// projects:read permission", "Requires: projects:read" and "Requires
// `projects:read`" are judged like "Requires projects:read". Any other
// wording ("Requires both projects:read and ...") is judged by the first
// rule alone. openapi.Parse folds most of Arcane's punctuation into ". ",
// but the rule does not rely on it.
var requiresSentence = regexp.MustCompile(`\bRequires:?\s+(?:the\s+)?(?:permission\s+)?\x60?([a-z][a-z0-9-]*(?::[a-z][a-z0-9-]*)+)`)

// permissionNames returns the permission-shaped names text holds, in order.
func permissionNames(text string) []string {
	matches := permissionToken.FindAllStringSubmatch(text, -1)
	names := make([]string, 0, len(matches))
	for _, m := range matches {
		names = append(names, m[1])
	}
	return names
}

// descriptionAccessProblems reports, for one action, a permission of
// vocabulary its Description names that neither its route needs nor its
// access note names, and a sentence opening "Requires <permission>" whose
// permission is not one its route needs. A name counts as in the note only
// as a whole name: settings:read is not named by environment-settings:read.
func descriptionAccessProblems(s *toolutil.ActionSpec, vocabulary map[string]bool) []string {
	route := make([]string, 0, len(s.Access.Permissions))
	for _, p := range s.Access.Permissions {
		route = append(route, p.Name)
	}
	routeText := strings.Join(route, ", ")
	if len(route) == 0 {
		routeText = "no permission, access class " + s.Access.Class
	}
	note := permissionNames(s.Access.Note)
	var out []string
	for _, name := range permissionNames(s.Description) {
		if vocabulary[name] && !slices.Contains(route, name) && !slices.Contains(note, name) {
			out = append(out, fmt.Sprintf("%s: Description names %s, which neither its route (%s) nor its access note checks", s.ID, name, routeText))
		}
	}
	for _, m := range requiresSentence.FindAllStringSubmatch(s.Description, -1) {
		if vocabulary[m[1]] && !slices.Contains(route, m[1]) {
			out = append(out, fmt.Sprintf("%s: Description says Requires %s, but its route needs %s", s.ID, m[1], routeText))
		}
	}
	return out
}

func permissionVocabulary() map[string]bool {
	v := make(map[string]bool, len(generatedAccess.Permissions))
	for _, p := range generatedAccess.Permissions {
		v[p.Name] = true
	}
	return v
}

func TestDescriptionAccess_EveryAction(t *testing.T) {
	specs, err := AllSpecs()
	if err != nil {
		t.Fatalf("AllSpecs: %v", err)
	}
	vocabulary := permissionVocabulary()
	named := 0
	for i := range specs {
		if slices.ContainsFunc(permissionNames(specs[i].Description), func(n string) bool { return vocabulary[n] }) {
			named++
		}
		for _, p := range descriptionAccessProblems(&specs[i], vocabulary) {
			t.Error(p)
		}
	}
	// The rules have something to judge: some descriptions do name
	// permissions (ten at Arcane v3.2.1).
	if named == 0 {
		t.Error("no Description names a permission: the rules judge nothing")
	}
}

func TestDescriptionAccess_Rules(t *testing.T) {
	vocabulary := map[string]bool{
		"projects:create": true, "projects:read": true, "projects:deploy": true, "projects:jobs:run": true, "jobs:run": true,
		"volumes:create": true, "settings:read": true, "environment-settings:read": true,
	}
	wrongRequires := []string{"x.y: Description says Requires projects:read, but its route needs projects:create"}
	restoreAsNew := toolutil.Access{
		Class:       toolutil.AccessPermission,
		Permissions: []toolutil.Permission{{Name: "projects:create"}},
		Note:        "Also needs projects:read on the source project, and start true also projects:deploy. Restoring volumes needs volumes:create.",
	}
	cases := map[string]struct {
		description string
		access      toolutil.Access
		want        []string
	}{
		// The attack: Arcane v3.2.1's own description of the action.
		"Arcane's restore-as-new description": {
			"Create a project from the backup's files. Requires projects:read, and volumes:create when volumes are restored. Start deploys the project and requires projects:deploy.",
			restoreAsNew,
			[]string{"x.y: Description says Requires projects:read, but its route needs projects:create"},
		},
		"the served restore-as-new description": {
			"Create a project. Requires projects:create, and projects:read on the backed up project, and volumes:create when volumes are restored. Start deploys the project and requires projects:deploy.",
			restoreAsNew, nil,
		},
		"Requires opening the description": {
			"Requires projects:read in every one",
			restoreAsNew,
			[]string{"x.y: Description says Requires projects:read, but its route needs projects:create"},
		},
		"Requires on a new line": {
			"Restores a project.\nRequires projects:read.",
			restoreAsNew,
			[]string{"x.y: Description says Requires projects:read, but its route needs projects:create"},
		},
		"Requires after a colon": {
			"Access: Requires projects:read.",
			restoreAsNew,
			[]string{"x.y: Description says Requires projects:read, but its route needs projects:create"},
		},
		"Requires in parentheses": {
			"Restores a project (Requires projects:read).",
			restoreAsNew,
			[]string{"x.y: Description says Requires projects:read, but its route needs projects:create"},
		},
		"a permission nothing checks": {
			"Lists projects. A list needs volumes:create.",
			toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{{Name: "projects:read"}}},
			[]string{"x.y: Description names volumes:create, which neither its route (projects:read) nor its access note checks"},
		},
		"a name with two colons": {
			"Runs a job. Requires projects:jobs:run.",
			toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{{Name: "projects:jobs:run"}}},
			nil,
		},
		"a two-colon name its route does not need": {
			"Runs a job. Requires projects:jobs:run.",
			toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{{Name: "projects:read"}}, Note: "Also projects:jobs:run."},
			[]string{"x.y: Description says Requires projects:jobs:run, but its route needs projects:read"},
		},
		"a token outside the vocabulary": {
			"Pulls nginx:latest. Requires images:pull.",
			toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{{Name: "projects:read"}}},
			nil,
		},
		"requires inside a sentence is conditional": {
			"Deploys it. A list requires projects:deploy in every one.",
			restoreAsNew, nil,
		},
		// Rewordings of Arcane's sentence that the rule still judges.
		"Requires the permission": {
			"Restores a project. Requires the projects:read permission.",
			restoreAsNew, wrongRequires,
		},
		"Requires a quoted permission": {
			"Restores a project. Requires `projects:read`.",
			restoreAsNew, wrongRequires,
		},
		"Requires and a colon": {
			"Restores a project. Requires: projects:read.",
			restoreAsNew, wrongRequires,
		},
		"Requires after a comma": {
			"Restores it, Requires projects:read.",
			restoreAsNew, wrongRequires,
		},
		"Requires after a word": {
			"Only Requires projects:read.",
			restoreAsNew, wrongRequires,
		},
		"Requires a permission the route needs, reworded": {
			"Restores a project. Requires the permission `projects:create`.",
			restoreAsNew, nil,
		},
		// A note names a permission only as a whole name.
		"a note naming a longer permission": {
			"Reads the settings. Needs settings:read.",
			toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{{Name: "projects:read"}}, Note: "Also environment-settings:read."},
			[]string{"x.y: Description names settings:read, which neither its route (projects:read) nor its access note checks"},
		},
		"a note naming the permission": {
			"Reads the settings. Needs settings:read.",
			toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{{Name: "projects:read"}}, Note: "Also settings:read."},
			nil,
		},
		"a route naming a longer permission": {
			"Runs a job. Needs jobs:run.",
			toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{{Name: "projects:jobs:run"}}},
			[]string{"x.y: Description names jobs:run, which neither its route (projects:jobs:run) nor its access note checks"},
		},
		// No name is read from inside a longer word.
		"a permission inside a word": {
			"Xprojects:read is here.",
			toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{{Name: "volumes:create"}}},
			nil,
		},
		"a route with no permission": {
			"Changes the settings. Requires settings:read.",
			toolutil.Access{Class: toolutil.AccessAdmin},
			[]string{
				"x.y: Description names settings:read, which neither its route (no permission, access class admin) nor its access note checks",
				"x.y: Description says Requires settings:read, but its route needs no permission, access class admin",
			},
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := toolutil.ActionSpec{ID: "x.y", Description: c.description, Access: c.access}
			got := descriptionAccessProblems(&s, vocabulary)
			if !slices.Equal(got, c.want) {
				t.Errorf("problems =\n%q\nwant\n%q", got, c.want)
			}
		})
	}
}
