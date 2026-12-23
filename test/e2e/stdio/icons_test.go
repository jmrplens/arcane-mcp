// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build stdioe2e

package stdioe2e

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image/png"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

// decodeIcon checks that ic is a base64 data: URI holding a valid PNG of
// the size it declares.
func decodeIcon(ic mcp.Icon) error {
	prefix := "data:" + ic.MIMEType + ";base64,"
	if !strings.HasPrefix(ic.Source, prefix) {
		return fmt.Errorf("src does not start with %q", prefix)
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(ic.Source, prefix))
	if err != nil {
		return fmt.Errorf("base64: %w", err)
	}
	if ic.MIMEType != "image/png" {
		return fmt.Errorf("unexpected type %q", ic.MIMEType)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("png: %w", err)
	}
	if got := fmt.Sprintf("%dx%d", cfg.Width, cfg.Height); len(ic.Sizes) != 1 || ic.Sizes[0] != got {
		return fmt.Errorf("png is %s, sizes %v", got, ic.Sizes)
	}
	return nil
}

// checkIcons requires a non-empty list of valid icons led by a PNG, the one
// format every client that shows icons must read (and the only one sent).
func checkIcons(t *testing.T, what string, icons []mcp.Icon) {
	t.Helper()
	if len(icons) == 0 {
		t.Errorf("%s has no icon", what)
		return
	}
	if icons[0].MIMEType != "image/png" {
		t.Errorf("%s: first icon is %s, want image/png", what, icons[0].MIMEType)
	}
	for i, ic := range icons {
		if err := decodeIcon(ic); err != nil {
			t.Errorf("%s icon %d: %v", what, i, err)
		}
	}
}

// listedIcons is the icon list of the server and of everything cs lists:
// every tool, prompt, resource and template.
func listedIcons(t *testing.T, cs *mcp.ClientSession) map[string][]mcp.Icon {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out := map[string][]mcp.Icon{"serverInfo": cs.InitializeResult().ServerInfo.Icons}
	for _, tool := range listTools(t, cs) {
		out["tool "+tool.Name] = tool.Icons
	}
	prompts, err := cs.ListPrompts(ctx, nil)
	if err != nil {
		t.Fatalf("prompts/list: %v", err)
	}
	for _, p := range prompts.Prompts {
		out["prompt "+p.Name] = p.Icons
	}
	res, err := cs.ListResources(ctx, nil)
	if err != nil {
		t.Fatalf("resources/list: %v", err)
	}
	for _, r := range res.Resources {
		out["resource "+r.URI] = r.Icons
	}
	tmpl, err := cs.ListResourceTemplates(ctx, nil)
	if err != nil {
		t.Fatalf("resources/templates/list: %v", err)
	}
	for _, r := range tmpl.ResourceTemplates {
		out["template "+r.URITemplate] = r.Icons
	}
	return out
}

// TestIcons_EverySurface starts the binary on each surface and checks the
// icons a client sees: the server's, every tool's, every prompt's and every
// resource's and template's.
func TestIcons_EverySurface(t *testing.T) {
	f := fake(t)
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(t *testing.T) {
			cfg := config(f)
			cfg.Surface = surface
			cs := connect(t, cfg).Session

			listed := listedIcons(t, cs)
			tools := 0
			for what, icons := range listed {
				checkIcons(t, what, icons)
				if strings.HasPrefix(what, "tool ") {
					tools++
				}
			}
			if want := len(wantTools(t, surface, actioncatalog.Options{})); tools != want {
				t.Fatalf("listed %d tools, want %d", tools, want)
			}
			for _, kind := range []string{"prompt ", "resource ", "template "} {
				if !slices.ContainsFunc(slices.Collect(maps.Keys(listed)), func(k string) bool { return strings.HasPrefix(k, kind) }) {
					t.Errorf("no %sis listed", kind)
				}
			}
		})
	}
}

// TestIcons_Off: with ARCANE_MCP_ICONS=off the binary sends no icon at all,
// on any surface.
func TestIcons_Off(t *testing.T) {
	f := fake(t)
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(t *testing.T) {
			cfg := config(f)
			cfg.Surface = surface
			cfg.Extra = map[string]string{"ARCANE_MCP_ICONS": "off"}
			listed := listedIcons(t, connect(t, cfg).Session)
			if len(listed) < 10 {
				t.Fatalf("listed only %d items", len(listed))
			}
			for what, icons := range listed {
				if len(icons) != 0 {
					t.Errorf("%s carries %d icons with ARCANE_MCP_ICONS=off", what, len(icons))
				}
			}
		})
	}
}
