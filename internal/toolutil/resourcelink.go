// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
)

// ResourceLinkTemplate names the arcane:// data resource that serves the
// same object as an action (D25: arcane://environment/{environmentId}/
// container/{containerId} for container.get). A successful call ends with a
// resource_link to it, so a client can attach the object to the
// conversation or read it again later; the structured content and the text
// are unchanged.
type ResourceLinkTemplate struct {
	// URI is the resource's URI template: whole path segments named after
	// the action's parameters.
	URI string
	// Name and Title are the resource's, as resources/templates/list gives
	// them; its long description stays in that list, not in every result.
	Name, Title string
	// MIMEType is the resource's content type.
	MIMEType string
}

// resourceLinkFor is the resource_link of a successful call with args, or nil
// when the action has no template or a variable has no value. An absent
// environmentId falls back to the default the executor uses (the action's
// own, else the server's), so the link names the environment the call read.
// Values are percent-encoded as one path segment (linkSegment), which the
// resource reader decodes.
func resourceLinkFor(spec *ActionSpec, deps *Deps, args map[string]any) *mcp.ResourceLink {
	t := spec.ResourceLink
	if t == nil || t.URI == "" {
		return nil
	}
	segments := strings.Split(t.URI, "/")
	for i, seg := range segments {
		name, isVar := strings.CutPrefix(seg, "{")
		if !isVar {
			continue
		}
		name = strings.TrimSuffix(name, "}")
		value, present := args[name]
		var text string
		switch {
		case present && value != nil:
			text = scalarString(value)
		case !present && name == openapi.EnvironmentProperty:
			// The executor's order (bindingValue): an absent argument is
			// the server's default.
			if deps != nil {
				text = deps.EnvironmentID
			}
		}
		if text == "" {
			return nil
		}
		segments[i] = linkSegment(text)
	}
	return &mcp.ResourceLink{
		URI: strings.Join(segments, "/"), Name: t.Name, Title: t.Title, MIMEType: t.MIMEType,
	}
}

// linkSegment percent-encodes value as one path segment. "." and ".." are
// encoded too (url.PathEscape keeps them), so a client that removes dot
// segments from a URI (RFC 3986 section 5.2.4) cannot turn the link into
// another resource's.
func linkSegment(value string) string {
	switch value {
	case ".":
		return "%2E"
	case "..":
		return "%2E%2E"
	}
	return url.PathEscape(value)
}

// withResourceLink appends the call's resource_link, if any, to res.
func withResourceLink(res *mcp.CallToolResult, spec *ActionSpec, deps *Deps, args map[string]any) *mcp.CallToolResult {
	if link := resourceLinkFor(spec, deps, args); link != nil && res != nil && !res.IsError {
		res.Content = append(res.Content, link)
	}
	return res
}
