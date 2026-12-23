// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package system

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// upgradeJobStartInput is the input of system.upgrade_job_start: since
// Arcane v3.2.0 the environments of an upgrade job are its path's {id},
// comma-separated, and the old body is ignored. Arcane v3.0.x and v3.1.x
// read them from the body only, and a missing list there upgrades every
// enabled environment, so the handler sends the list in both.
type upgradeJobStartInput struct {
	EnvironmentIDs []string `json:"environmentIds" jsonschema:"IDs of the environments to upgrade, at least one: 0 is the manager, upgraded last."`
}

// upgradeJobStartSchema is upgradeJobStartInput's schema: a list of at
// least one non-empty ID without a comma (so a list inside one ID is
// refused before the confirmation is asked), and nothing else.
func upgradeJobStartSchema() map[string]any {
	s := toolutil.SchemaFor[upgradeJobStartInput]()
	s["additionalProperties"] = false
	p, _ := toolutil.SchemaProperties(s)["environmentIds"].(map[string]any)
	p["minItems"] = 1
	p["items"] = map[string]any{"type": "string", "minLength": 1, "pattern": "^[^,]+$"}
	return s
}

// upgradeJobPath is the path of an upgrade job of ids: each ID checked as
// one path argument (no comma, no dot segment), then joined with commas,
// which url.PathEscape spells %2C and Arcane reads as the list.
func upgradeJobPath(ids []string) (string, error) {
	if len(ids) == 0 {
		return "", errors.New("environmentIds needs at least one environment ID")
	}
	escaped := make([]string, 0, len(ids))
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			return "", errors.New("environmentIds holds an empty ID")
		}
		if strings.Contains(id, ",") {
			return "", fmt.Errorf("environmentIds holds %q, which lists several environments: give each its own item", id)
		}
		if err := toolutil.RejectDotSegmentArg("environmentIds", id); err != nil {
			return "", err
		}
		escaped = append(escaped, url.PathEscape(id))
	}
	return "/agents/" + strings.Join(escaped, "%2C") + "/system/upgrade/jobs", nil
}

var upgradeJobStart = toolutil.RequestHandler(func(_ *toolutil.Deps, args map[string]any) (arcane.Request, error) {
	in, err := toolutil.DecodeArgs[upgradeJobStartInput](args)
	if err != nil {
		return arcane.Request{}, err
	}
	path, err := upgradeJobPath(in.EnvironmentIDs)
	if err != nil {
		return arcane.Request{}, err
	}
	// The body repeats the list for Arcane v3.0.x and v3.1.x, which read
	// it there and upgrade the whole fleet without it (v3.1.1
	// upgrade/helpers.go:212-215). v3.2.0 ignores it.
	body, _ := json.Marshal(map[string][]string{"environmentIds": in.EnvironmentIDs}) //nolint:errchkjson // a map of string lists always encodes
	return arcane.Request{Method: http.MethodPost, Path: path, Body: body, ContentType: "application/json"}, nil
})
