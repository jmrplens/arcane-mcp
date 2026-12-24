// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command gen_lhm_manifest regenerates the tools, prompts and resources
// arrays of lhm.plugin.json, the manifest published to the LobeHub
// Marketplace (`lhm plugin publish`, site: development/directories).
//
// LobeHub draws a listing's capability badges from these arrays: its scanner
// cannot introspect a server that ships as a Go binary or an image, so a
// manifest without them lists the server with no tools. They are taken from
// a real tools/list, prompts/list and resources/list against an in-memory
// server on the default surface (dynamic, pinned rather than read from the
// environment, so the file does not depend on the machine that wrote it),
// never written by hand. Every other field is kept as it is, but the
// description must quote the catalog's size ("N actions in M domains") as it
// is now; `version` must equal VERSION (test/release holds it).
//
//	go run ./cmd/gen_lhm_manifest          # rewrite lhm.plugin.json
//	go run ./cmd/gen_lhm_manifest -check   # fail when it is stale (make check)
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

const manifestFile = "lhm.plugin.json"

// manifest is the LobeHub publish shape. Every documented field is listed and
// the file is decoded with DisallowUnknownFields, so a misspelled key fails
// here instead of being dropped by the endpoint.
type manifest struct {
	Identifier    string            `json:"identifier"`
	Name          string            `json:"name"`
	Version       string            `json:"version"`
	Description   string            `json:"description,omitempty"`
	Author        string            `json:"author,omitempty"`
	AuthorURL     string            `json:"authorUrl,omitempty"`
	Category      string            `json:"category,omitempty"`
	Homepage      string            `json:"homepage,omitempty"`
	CloudEndpoint string            `json:"cloudEndpoint,omitempty"`
	Icon          string            `json:"icon,omitempty"`
	Tags          []string          `json:"tags,omitempty"`
	Localizations []json.RawMessage `json:"localizations,omitempty"`

	Artifacts         *artifacts         `json:"artifacts,omitempty"`
	DeploymentOptions []deploymentOption `json:"deploymentOptions,omitempty"`

	Tools     []tool     `json:"tools,omitempty"`
	Prompts   []prompt   `json:"prompts,omitempty"`
	Resources []resource `json:"resources,omitempty"`
}

// artifacts names the published packages. No version or tag: the names stay
// true from one release to the next (test/release holds them to server.json).
type artifacts struct {
	Docker *installationDetails `json:"docker,omitempty"`
	NPM    *installationDetails `json:"npm,omitempty"`
	PyPI   *installationDetails `json:"pypi,omitempty"`
}

type installationDetails struct {
	ImageName   string `json:"imageName,omitempty"`
	PackageName string `json:"packageName,omitempty"`
}

// deploymentOption is one way to start the server, with the settings it asks
// for as a JSON Schema.
type deploymentOption struct {
	InstallationMethod  string              `json:"installationMethod"`
	Description         string              `json:"description,omitempty"`
	IsRecommended       bool                `json:"isRecommended,omitempty"`
	InstallationDetails installationDetails `json:"installationDetails"`
	Connection          struct {
		Type         string   `json:"type"`
		Command      string   `json:"command"`
		Args         []string `json:"args"`
		ConfigSchema any      `json:"configSchema"` // any: written with sorted keys
	} `json:"connection"`
}

// tool is one tools/list entry without its icons and output schema, which
// the marketplace shape does not carry.
type tool struct {
	Name        string               `json:"name"`
	Title       string               `json:"title,omitempty"`
	Description string               `json:"description,omitempty"`
	InputSchema any                  `json:"inputSchema,omitempty"`
	Annotations *mcp.ToolAnnotations `json:"annotations,omitempty"`
}

type prompt struct {
	Name        string                `json:"name"`
	Title       string                `json:"title,omitempty"`
	Description string                `json:"description,omitempty"`
	Arguments   []*mcp.PromptArgument `json:"arguments,omitempty"`
}

// resource is one static resource; templates have no place in the shape.
type resource struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	MIMEType    string `json:"mimeType,omitempty"`
}

func main() { os.Exit(cli(os.Args[1:], os.Stdout, os.Stderr)) }

func cli(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gen_lhm_manifest", flag.ContinueOnError)
	fs.SetOutput(stderr)
	check := fs.Bool("check", false, "fail when "+manifestFile+" is stale instead of writing it")
	root := fs.String("root", ".", "repository root")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := run(context.Background(), *root, *check, stdout); err != nil {
		_, _ = fmt.Fprintln(stderr, "gen_lhm_manifest:", err)
		return 1
	}
	return 0
}

func run(ctx context.Context, root string, check bool, stdout io.Writer) error {
	path := filepath.Join(root, manifestFile)
	current, err := os.ReadFile(path) //nolint:gosec // repository files
	if err != nil {
		return fmt.Errorf("read %s: %w", manifestFile, err)
	}
	want, counts, err := generate(ctx, current)
	if err != nil {
		return err
	}
	if check {
		if !bytes.Equal(current, want) {
			return fmt.Errorf("%s is stale (run go run ./cmd/gen_lhm_manifest)", manifestFile)
		}
		_, _ = fmt.Fprintf(stdout, "%s is current (%s)\n", manifestFile, counts)
		return nil
	}
	if writeErr := os.WriteFile(path, want, 0o644); writeErr != nil { //nolint:gosec // a committed, world-readable file
		return fmt.Errorf("write %s: %w", manifestFile, writeErr)
	}
	_, _ = fmt.Fprintf(stdout, "wrote %s (%s)\n", manifestFile, counts)
	return nil
}

// generate returns current with its capability arrays replaced by the
// registered surface.
func generate(ctx context.Context, current []byte) (out []byte, counts string, err error) {
	m, err := decode(current)
	if err != nil {
		return nil, "", err
	}
	cat, err := wiring.BuildCatalog(wiring.Options{})
	if err != nil {
		return nil, "", err
	}
	size := fmt.Sprintf("%d actions in %d domains", cat.Len(), len(cat.Domains()))
	if !strings.Contains(m.Description, size) {
		return nil, "", fmt.Errorf("the description of %s must say %q, the catalog's size", manifestFile, size)
	}
	if m.Tools, m.Prompts, m.Resources, err = listSurface(ctx, cat); err != nil {
		return nil, "", err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if encErr := enc.Encode(m); encErr != nil {
		return nil, "", fmt.Errorf("encode %s: %w", manifestFile, encErr)
	}
	return buf.Bytes(), fmt.Sprintf("%d tools, %d prompts, %d resources", len(m.Tools), len(m.Prompts), len(m.Resources)), nil
}

// decode parses the manifest, refusing unknown fields, trailing content and a
// missing identifier, name or version.
func decode(b []byte) (manifest, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var m manifest
	if err := dec.Decode(&m); err != nil {
		return manifest{}, fmt.Errorf("parse %s: %w", manifestFile, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return manifest{}, fmt.Errorf("parse %s: content after the manifest object", manifestFile)
	}
	var missing []string
	for name, v := range map[string]string{"identifier": m.Identifier, "name": m.Name, "version": m.Version} {
		if strings.TrimSpace(v) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return manifest{}, fmt.Errorf("%s lacks %s", manifestFile, strings.Join(missing, ", "))
	}
	return m, nil
}

// listSurface lists the default surface's tools, prompts and resources over
// an in-memory connection, sorted by name so the file does not churn with
// registration order.
func listSurface(ctx context.Context, cat *actioncatalog.Catalog) ([]tool, []prompt, []resource, error) {
	server, err := wiring.NewServer(cat, nil, wiring.Options{Surface: config.SurfaceDynamic, NoIcons: true})
	if err != nil {
		return nil, nil, nil, err
	}
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("connect the server: %w", err)
	}
	defer func() { _ = ss.Close() }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "gen_lhm_manifest", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("connect the client: %w", err)
	}
	defer func() { _ = cs.Close() }()

	var tools []tool
	for t, iterErr := range cs.Tools(ctx, nil) {
		if iterErr != nil {
			return nil, nil, nil, iterErr
		}
		tools = append(tools, tool{Name: t.Name, Title: t.Title, Description: t.Description, InputSchema: t.InputSchema, Annotations: t.Annotations})
	}
	var prompts []prompt
	for p, iterErr := range cs.Prompts(ctx, nil) {
		if iterErr != nil {
			return nil, nil, nil, iterErr
		}
		prompts = append(prompts, prompt{Name: p.Name, Title: p.Title, Description: p.Description, Arguments: p.Arguments})
	}
	var resources []resource
	for r, iterErr := range cs.Resources(ctx, nil) {
		if iterErr != nil {
			return nil, nil, nil, iterErr
		}
		resources = append(resources, resource{URI: r.URI, Name: r.Name, Title: r.Title, Description: r.Description, MIMEType: r.MIMEType})
	}
	sort.Slice(tools, func(i, j int) bool { return tools[i].Name < tools[j].Name })
	sort.Slice(prompts, func(i, j int) bool { return prompts[i].Name < prompts[j].Name })
	sort.Slice(resources, func(i, j int) bool { return resources[i].Name < resources[j].Name })
	return tools, prompts, resources, nil
}
