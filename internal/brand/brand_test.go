// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package brand_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/png"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/brand"
	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// decode checks that ic is a base64 PNG data: URI of the size it declares.
func decode(ic mcp.Icon) error {
	const prefix = "data:image/png;base64,"
	if ic.MIMEType != "image/png" || !strings.HasPrefix(ic.Source, prefix) {
		return fmt.Errorf("type %q, src not a %q URI", ic.MIMEType, prefix)
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(ic.Source, prefix))
	if err != nil {
		return fmt.Errorf("base64: %w", err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("png: %w", err)
	}
	if got := fmt.Sprintf("%dx%d", cfg.Width, cfg.Height); len(ic.Sizes) != 1 || ic.Sizes[0] != got {
		return fmt.Errorf("png is %s, sizes %v", got, ic.Sizes)
	}
	if ic.Theme != "" {
		return fmt.Errorf("theme %q: the plated mark serves every theme", ic.Theme)
	}
	return nil
}

// TestIcons_OnePNG holds the list to its contract: one entry (it is
// repeated with every tool and, at protocol 2026-07-28, in every result),
// a PNG (the one format every client that shows icons must read) of the
// size it declares.
func TestIcons_OnePNG(t *testing.T) {
	icons := brand.Icons()
	if len(icons) != 1 {
		t.Fatalf("%d icons, want 1", len(icons))
	}
	if err := decode(icons[0]); err != nil {
		t.Fatal(err)
	}
}

// TestIcons_CopiesAreIndependent: a caller that edits its list does not
// change what the next one gets.
func TestIcons_CopiesAreIndependent(t *testing.T) {
	a := brand.Icons()
	a[0].Source = "changed"
	if brand.Icons()[0].Source == "changed" {
		t.Fatal("Icons hands out a shared slice")
	}
}

// listed is everything one session lists, with the bytes of tools/list.
type listed struct {
	server    *mcp.Implementation
	tools     []*mcp.Tool
	prompts   []*mcp.Prompt
	resources []*mcp.Resource
	templates []*mcp.ResourceTemplate
	toolBytes int
}

func list(t *testing.T, opts wiring.Options) listed {
	t.Helper()
	ctx := context.Background()
	cat, err := wiring.BuildCatalog(opts)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := wiring.NewServer(cat, nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	ct, st := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "brand-test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	var out listed
	out.server = cs.InitializeResult().ServerInfo
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	out.tools = tools.Tools
	b, err := json.Marshal(tools)
	if err != nil {
		t.Fatal(err)
	}
	out.toolBytes = len(b)
	prompts, err := cs.ListPrompts(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	out.prompts = prompts.Prompts
	resources, err := cs.ListResources(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	out.resources = resources.Resources
	templates, err := cs.ListResourceTemplates(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	out.templates = templates.ResourceTemplates
	return out
}

// listedItem is one listed thing with its icons.
type listedItem struct {
	what  string
	icons []mcp.Icon
}

// items is the server and every tool, prompt, resource and template of got.
func (got listed) items() []listedItem {
	out := []listedItem{{"serverInfo", got.server.Icons}}
	for _, tl := range got.tools {
		out = append(out, listedItem{"tool " + tl.Name, tl.Icons})
	}
	for _, p := range got.prompts {
		out = append(out, listedItem{"prompt " + p.Name, p.Icons})
	}
	for _, r := range got.resources {
		out = append(out, listedItem{"resource " + r.URI, r.Icons})
	}
	for _, r := range got.templates {
		out = append(out, listedItem{"template " + r.URITemplate, r.Icons})
	}
	return out
}

var surfaces = []string{config.SurfaceDynamic, config.SurfaceMeta, config.SurfaceIndividual}

// TestEverySurface_ListsIconsEverywhere is the surface-parity check for
// icons: the server and every tool on every surface, every prompt, resource
// and resource template carry the brand icon, which adds at most a
// kilobyte per tool to tools/list.
func TestEverySurface_ListsIconsEverywhere(t *testing.T) {
	want, err := json.Marshal(brand.Icons())
	if err != nil {
		t.Fatal(err)
	}
	perTool := len(want) + len(`,"icons":`)
	if perTool > 1024 {
		t.Errorf("icons add %d bytes per tool, budget 1024", perTool)
	}
	for _, surface := range surfaces {
		t.Run(surface, func(t *testing.T) {
			got := list(t, wiring.Options{Surface: surface})
			if len(got.tools) == 0 || len(got.prompts) == 0 || len(got.resources) == 0 || len(got.templates) == 0 {
				t.Fatalf("listed %d tools, %d prompts, %d resources, %d templates", len(got.tools), len(got.prompts), len(got.resources), len(got.templates))
			}
			for _, it := range got.items() {
				if b, encErr := json.Marshal(it.icons); encErr != nil || !bytes.Equal(b, want) {
					t.Errorf("%s: %d icons, not brand.Icons()", it.what, len(it.icons))
				}
			}
			t.Logf("%s: %d tools, tools/list result %d bytes, of which tool icons %d (%d per tool)",
				surface, len(got.tools), got.toolBytes, perTool*len(got.tools), perTool)
		})
	}
}

// TestNoIcons_RemovesEveryIcon: ARCANE_MCP_ICONS=off (Options.NoIcons)
// leaves no icon on the server or anything listed, on every surface, and
// the next listing is no different (the registered items are not edited).
func TestNoIcons_RemovesEveryIcon(t *testing.T) {
	for _, surface := range surfaces {
		t.Run(surface, func(t *testing.T) {
			got := list(t, wiring.Options{Surface: surface, NoIcons: true})
			if len(got.tools) == 0 || len(got.prompts) == 0 || len(got.resources) == 0 || len(got.templates) == 0 {
				t.Fatal("listed nothing")
			}
			for _, it := range got.items() {
				if len(it.icons) != 0 {
					t.Errorf("%s carries %d icons with NoIcons", it.what, len(it.icons))
				}
			}
			if on := list(t, wiring.Options{Surface: surface}); len(on.tools[0].Icons) != 1 {
				t.Error("a server with icons lost them after a NoIcons server listed")
			}
		})
	}
}
