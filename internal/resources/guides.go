// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package resources

import (
	"context"
	"embed"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/brand"
	"github.com/jmrplens/arcane-mcp/v3/internal/config"
)

// MarkdownType is the MIME type of the guides.
const MarkdownType = "text/markdown"

//go:embed guides/*.md
var guideFiles embed.FS

// Guide is one static workflow guide: a Markdown file under guides/ named
// after its slug, served at arcane://guides/<slug>. Guides name canonical
// action IDs (`project.deploy`), whatever the surface; Register appends how
// the active surface takes them.
type Guide struct {
	Slug        string
	Title       string
	Description string
}

// URI is the URI the guide is served at.
func (g Guide) URI() string { return "arcane://guides/" + g.Slug }

// Body is the guide's Markdown, without the surface note.
func (g Guide) Body() string {
	data, err := guideFiles.ReadFile("guides/" + g.Slug + ".md")
	if err != nil {
		// The table and the embedded files are checked against each other
		// by the unit tests; a mismatch is a build defect.
		panic(fmt.Sprintf("resources: guide %s has no file: %v", g.Slug, err))
	}
	return string(data)
}

// Guides lists every guide.
var Guides = []Guide{
	{
		Slug: "deploy-compose-project", Title: "Guide: deploy a Compose project",
		Description: "Steps and actions to create, deploy, verify and change a Docker Compose project (from compose text, a template or Git).",
	},
	{
		Slug: "update-images-safely", Title: "Guide: update images safely",
		Description: "Check for image updates without pulling, read the stored results, then apply them to one project, one container or the whole environment, and verify.",
	},
	{
		Slug: "back-up-and-restore-a-volume", Title: "Guide: back up and restore a volume",
		Description: "Back up a Docker volume, inspect the backup, restore it whole or in part, and schedule backups.",
	},
	{
		Slug: "diagnose-an-unhealthy-container", Title: "Guide: diagnose an unhealthy container",
		Description: "Read a container's state, health-check log, logs, processes and history to find why it is unhealthy, then fix it.",
	},
}

// surfaceNotes tells a model reading a guide how to call an action ID on
// the active surface.
var surfaceNotes = map[string]string{
	config.SurfaceDynamic:    "Action IDs such as `project.deploy` are run with arcane_execute_action: `{\"action\": \"project.deploy\", \"params\": {...}}`, and arcane_find_action describes an action's parameters.",
	config.SurfaceMeta:       "Action IDs such as `project.deploy` are run with the domain's tool and the action name: arcane_project `{\"action\": \"deploy\", \"params\": {...}}`. Parameters of every action are at arcane://tools/{id}.",
	config.SurfaceIndividual: "Action IDs such as `project.deploy` are tools named arcane_<domain>_<action>: arcane_project_deploy `{...params}`. Parameters of every action are at arcane://tools/{id}.",
}

// commonNote closes every guide.
const commonNote = "Destructive actions need `confirm: true` once the user has approved them. In read-only mode the actions that change state are not offered. In safe mode they answer with a preview of the request instead of running."

// GuideText is g's body with the notes for surface appended.
func GuideText(g Guide, surface string) string {
	note, ok := surfaceNotes[surface]
	if !ok {
		note = surfaceNotes[config.SurfaceDynamic]
	}
	return g.Body() + "\n---\n\n" + note + "\n\n" + commonNote + "\n"
}

func registerGuides(server *mcp.Server, surface string) {
	for _, g := range Guides {
		text := GuideText(g, surface)
		uri := g.URI()
		server.AddResource(&mcp.Resource{
			URI: uri, Name: "arcane-guide-" + g.Slug, Title: g.Title, Description: g.Description,
			MIMEType: MarkdownType, Size: int64(len(text)), Icons: brand.Icons(),
		}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: uri, MIMEType: MarkdownType, Text: text}}}, nil
		})
	}
}
