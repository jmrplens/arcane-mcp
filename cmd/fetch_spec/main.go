// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command fetch_spec downloads the OpenAPI document of a running Arcane and
// vendors it as api/arcane.openapi.json, normalised so diffs show only real
// contract changes: keys sorted, servers rewritten to "/api". It also records
// the server's version in api/ARCANE_VERSION.
//
//	ARCANE_URL=http://localhost:3552 go run ./cmd/fetch_spec
//
// After fetching, run `go run ./cmd/gen_actions`: it fails on any new
// operation that api/actions.yaml does not name yet.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func main() {
	base := flag.String("url", os.Getenv("ARCANE_URL"), "Arcane server URL")
	out := flag.String("out", "api", "directory to write into")
	flag.Parse()
	if err := run(context.Background(), os.Stdout, *base, *out); err != nil {
		fmt.Fprintln(os.Stderr, "fetch_spec:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, w io.Writer, base, out string) error {
	if base == "" {
		return errors.New("set ARCANE_URL or -url")
	}
	base = strings.TrimSuffix(strings.TrimRight(base, "/"), "/api")
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	raw, err := get(ctx, base+"/api/openapi.json")
	if err != nil {
		return err
	}
	var doc map[string]any
	if err = json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("decode spec: %w", err)
	}
	doc["servers"] = []any{map[string]any{"url": "/api"}}
	norm, err := json.MarshalIndent(doc, "", " ")
	if err != nil {
		return fmt.Errorf("encode spec: %w", err)
	}
	if err = os.WriteFile(filepath.Join(out, "arcane.openapi.json"), norm, 0o644); err != nil { //nolint:gosec // vendored source file, world-readable like the rest of the tree
		return fmt.Errorf("write spec: %w", err)
	}

	vraw, err := get(ctx, base+"/api/version")
	if err != nil {
		return err
	}
	var v struct {
		Data struct {
			CurrentVersion string `json:"currentVersion"`
		} `json:"data"`
		CurrentVersion string `json:"currentVersion"`
	}
	if err = json.Unmarshal(vraw, &v); err != nil {
		return fmt.Errorf("decode version: %w", err)
	}
	version := v.Data.CurrentVersion
	if version == "" {
		version = v.CurrentVersion
	}
	if version == "" {
		return fmt.Errorf("version not found in %s", string(vraw))
	}
	if err = os.WriteFile(filepath.Join(out, "ARCANE_VERSION"), []byte(version+"\n"), 0o644); err != nil { //nolint:gosec // vendored source file, world-readable like the rest of the tree
		return fmt.Errorf("write version: %w", err)
	}
	_, _ = fmt.Fprintf(w, "vendored Arcane %s spec (%d bytes)\n", version, len(norm))
	return nil
}

func get(ctx context.Context, url string) ([]byte, error) {
	// The URL is the operator's own Arcane server, given on the command line.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody) //nolint:gosec // G704: operator-supplied URL by design
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	resp, err := http.DefaultClient.Do(req) //nolint:gosec // G704: operator-supplied URL by design
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", url, err)
	}
	return raw, nil
}
