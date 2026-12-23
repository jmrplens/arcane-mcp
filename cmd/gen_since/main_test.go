// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testSpec = `{"openapi":"3.1.0","paths":{
  "/containers": {"get": {"operationId": "list-containers"}},
  "/podman/status": {"get": {"operationId": "get-podman-status"}},
  "/health": {"head": {"operationId": "health-check-head"}}
}}`

const testExtra = `routes:
  - {id: ws-logs, method: GET, path: /ws/logs, kind: websocket, domain: container, action: logs}
  - {id: tunnel, method: GET, path: /tunnel, kind: http}
`

// testAllow allowlists the tunnel route and the HEAD twin by operationId:
// neither is an action, so neither has an entry.
const testAllow = `allow:
  - {id: tunnel, reason: wire protocol}
  - {id: health-check-head, reason: HEAD twin}
`

// apiDir writes a repository root with the five files gen_since reads.
func apiDir(t *testing.T, since, version string) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "api")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"arcane.openapi.json": testSpec, "extra-routes.yaml": testExtra, "coverage-allowlist.yaml": testAllow,
		"ARCANE_VERSION": version + "\n", "since.yaml": since,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func readSince(t *testing.T, root string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "api", "since.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRun_AddsNewRoutesAtTheVendoredRelease(t *testing.T) {
	root := apiDir(t, "floor: v2.10.0\nroutes:\n  list-containers: v2.10.0\n  removed-op: v2.11.0\n", "v2.17.0")
	var out, errb bytes.Buffer
	if code := realMain([]string{"-root", root}, &out, &errb); code != 0 {
		t.Fatalf("code %d: %s", code, errb.String())
	}
	got := readSince(t, root)
	for _, want := range []string{"  list-containers: v2.10.0\n", "  ws-logs: v2.17.0\n", "  get-podman-status: v2.17.0\n", "# --- v2.17.0 ---"} {
		if !strings.Contains(got, want) {
			t.Fatalf("since.yaml lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "removed-op") || strings.Contains(got, "tunnel") || strings.Contains(got, "health-check-head") {
		t.Fatalf("since.yaml keeps a route that is none:\n%s", got)
	}
	if !strings.Contains(out.String(), "get-podman-status = v2.17.0 (new)") || !strings.Contains(out.String(), "removed-op dropped") {
		t.Fatalf("stdout: %s", out.String())
	}
	// Now current: -check passes and a second run writes nothing new.
	if code := realMain([]string{"-root", root, "-check"}, &out, &errb); code != 0 {
		t.Fatalf("check after write: %d %s", code, errb.String())
	}
}

func TestRun_CheckReportsAStaleFile(t *testing.T) {
	root := apiDir(t, "floor: v2.10.0\nroutes:\n  list-containers: v2.10.0\n", "v2.17.0")
	var out, errb bytes.Buffer
	if code := realMain([]string{"-root", root, "-check"}, &out, &errb); code != 1 || !strings.Contains(errb.String(), "stale (run go run ./cmd/gen_since): 2 to add, 0 to drop") {
		t.Fatalf("code %d: %s", code, errb.String())
	}
	if got := readSince(t, root); got != "floor: v2.10.0\nroutes:\n  list-containers: v2.10.0\n" {
		t.Fatalf("check mode wrote:\n%s", got)
	}
}

func TestRun_Errors(t *testing.T) {
	tests := []struct {
		name, since, version, want string
		remove                     string
		// replace, when set, is a file of api/ written with content.
		replace, content string
	}{
		{name: "missing spec", since: "floor: v2.10.0\n", version: "v2.17.0", want: "read arcane.openapi.json", remove: "arcane.openapi.json"},
		{name: "spec that is not JSON", since: "floor: v2.10.0\n", version: "v2.17.0", want: "gen_since: ", replace: "arcane.openapi.json", content: "{"},
		{name: "missing extra routes", since: "floor: v2.10.0\n", version: "v2.17.0", want: "read extra-routes.yaml", remove: "extra-routes.yaml"},
		{name: "bad extra routes", since: "floor: v2.10.0\n", version: "v2.17.0", want: "gen_since: extra-routes.yaml:", replace: "extra-routes.yaml", content: "routes: ["},
		{name: "missing since.yaml", since: "", version: "v2.17.0", want: "read since.yaml", remove: "since.yaml"},
		{name: "bad since.yaml", since: "routes: [", version: "v2.17.0", want: "since.yaml"},
		{name: "missing allowlist", since: "floor: v2.10.0\n", version: "v2.17.0", want: "read coverage-allowlist.yaml", remove: "coverage-allowlist.yaml"},
		{name: "missing release", since: "floor: v2.10.0\n", version: "v2.17.0", want: "read ARCANE_VERSION", remove: "ARCANE_VERSION"},
		{name: "a kept value newer than the release", since: "floor: v2.10.0\nroutes:\n  list-containers: v2.18.0\n", version: "v2.17.0", want: "newer than the vendored release"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := apiDir(t, tt.since, tt.version)
			if tt.remove != "" {
				if err := os.Remove(filepath.Join(root, "api", tt.remove)); err != nil {
					t.Fatal(err)
				}
			}
			if tt.replace != "" {
				if err := os.WriteFile(filepath.Join(root, "api", tt.replace), []byte(tt.content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var out, errb bytes.Buffer
			if code := realMain([]string{"-root", root}, &out, &errb); code != 1 || !strings.Contains(errb.String(), tt.want) {
				t.Fatalf("code %d: %s", code, errb.String())
			}
		})
	}
	var out, errb bytes.Buffer
	if code := realMain([]string{"-nope"}, &out, &errb); code != 2 {
		t.Fatalf("bad flag: code %d", code)
	}
}

func TestRun_BadAllowlist(t *testing.T) {
	root := apiDir(t, "floor: v2.10.0\n", "v2.17.0")
	if err := os.WriteFile(filepath.Join(root, "api", "coverage-allowlist.yaml"), []byte("allow: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := realMain([]string{"-root", root}, &out, &errb); code != 1 || !strings.Contains(errb.String(), "gen_since: coverage-allowlist.yaml:") {
		t.Fatalf("code %d: %s", code, errb.String())
	}
}

func TestRun_ResetStartsTheHistoryOver(t *testing.T) {
	root := apiDir(t, "floor: v2.10.0\nroutes:\n  list-containers: v2.10.0\n  get-podman-status: v2.17.0\n  removed-op: v2.11.0\n", "v3.0.1")
	var out, errb bytes.Buffer
	if code := realMain([]string{"-root", root, "-reset", "v3.0.0"}, &out, &errb); code != 0 {
		t.Fatalf("code %d: %s", code, errb.String())
	}
	got := readSince(t, root)
	want := "floor: v3.0.0\nroutes:\n  # --- at or before the floor (3) ---\n  get-podman-status: v3.0.0\n  list-containers: v3.0.0\n  ws-logs: v3.0.0\n"
	if !strings.HasSuffix(got, want) {
		t.Fatalf("since.yaml after reset:\n%s\nwant suffix:\n%s", got, want)
	}
	if !strings.Contains(out.String(), "history reset, floor v3.0.0, 3 routes at it") {
		t.Fatalf("stdout: %s", out.String())
	}
	// The reset file is current: -check passes and a plain run changes nothing.
	if code := realMain([]string{"-root", root, "-check"}, &out, &errb); code != 0 {
		t.Fatalf("check after reset: %d %s", code, errb.String())
	}
	out.Reset()
	if code := realMain([]string{"-root", root}, &out, &errb); code != 0 || out.String() != "" {
		t.Fatalf("plain run after reset: %d, stdout %q, stderr %s", code, out.String(), errb.String())
	}
	if again := readSince(t, root); again != got {
		t.Fatalf("a plain run changed the reset file:\n%s", again)
	}
}

func TestRun_ResetRefusals(t *testing.T) {
	tests := []struct{ name, reset, want string }{
		{"newer than the vendored release", "v3.1.0", "newer than the vendored release"},
		{"not a release", "next", `floor "next" is not a release`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			old := "floor: v2.10.0\nroutes:\n  list-containers: v2.10.0\n"
			root := apiDir(t, old, "v3.0.1")
			var out, errb bytes.Buffer
			if code := realMain([]string{"-root", root, "-reset", tt.reset}, &out, &errb); code != 1 || !strings.Contains(errb.String(), tt.want) {
				t.Fatalf("code %d: %s", code, errb.String())
			}
			if got := readSince(t, root); got != old {
				t.Fatalf("a refused reset wrote:\n%s", got)
			}
		})
	}
	var out, errb bytes.Buffer
	if code := realMain([]string{"-check", "-reset", "v3.0.0"}, &out, &errb); code != 2 || !strings.Contains(errb.String(), "exclude each other") {
		t.Fatalf("check with reset: code %d %s", code, errb.String())
	}
}
