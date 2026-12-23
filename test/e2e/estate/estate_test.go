// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package estate

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func validEstate() *Estate {
	return &Estate{
		Version:       SchemaVersion,
		ArcaneVersion: "v3.0.1",
		Managers: map[string]Manager{
			ManagerA: {
				BaseURL: "http://127.0.0.1:13552", Username: "arcane", Password: "pw",
				APIKey: "arc_a", APIKeyID: "id-a",
				Environments: map[string]string{RoleLocal: "0", RoleAgent: "env-agent", RoleEdge: "env-edge", RoleSwarm: "env-swarm"},
			},
			ManagerB: {
				BaseURL: "http://127.0.0.1:13553", Username: "arcane", Password: "pw",
				APIKey: "arc_b", APIKeyID: "id-b",
				Environments: map[string]string{RoleLocal: "0"},
			},
		},
	}
}

func TestEstateSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".estate.json")
	want := validEstate()
	if err := want.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 && runtime.GOOS != "windows" { // Windows keeps no POSIX permission bits
		t.Errorf("estate file mode = %o, want 600 (it carries credentials)", perm)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	m, err := got.Manager(ManagerA)
	if err != nil {
		t.Fatal(err)
	}
	if id, envErr := m.EnvironmentID(RoleSwarm); envErr != nil || id != "env-swarm" {
		t.Errorf("EnvironmentID(swarm) = %q, %v", id, envErr)
	}
	if got.ArcaneVersion != "v3.0.1" {
		t.Errorf("ArcaneVersion = %q", got.ArcaneVersion)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("Save left temporary files behind: %v", entries)
	}
}

func TestParseRejects(t *testing.T) {
	tests := []struct {
		name    string
		json    string
		wantErr string
	}{
		{"not json", "{", "decode estate"},
		{"unknown field", `{"version":1,"managers":{},"extra":1}`, "unknown field"},
		{"old version", `{"version":0,"managers":{"a":{}}}`, "schema version 0"},
		{"no managers", `{"version":1,"managers":{}}`, "no managers"},
		{"no url", `{"version":1,"managers":{"a":{"apiKey":"k","environments":{"local":"0"}}}}`, "empty baseUrl"},
		{"no key", `{"version":1,"managers":{"a":{"baseUrl":"u","environments":{"local":"0"}}}}`, "empty apiKey"},
		{"no local", `{"version":1,"managers":{"a":{"baseUrl":"u","apiKey":"k","environments":{}}}}`, `no "local"`},
		{"empty id", `{"version":1,"managers":{"a":{"baseUrl":"u","apiKey":"k","environments":{"local":"0","edge":""}}}}`, `role "edge"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.json))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Parse error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestEstateLookupErrorsNameWhatExists(t *testing.T) {
	e := validEstate()
	if _, err := e.Manager("c"); err == nil || !strings.Contains(err.Error(), "[a b]") {
		t.Errorf("Manager(c) error = %v, want the known managers listed", err)
	}
	if _, err := e.Managers[ManagerB].EnvironmentID(RoleEdge); err == nil || !strings.Contains(err.Error(), "[local]") {
		t.Errorf("EnvironmentID(edge) on b error = %v, want the known roles listed", err)
	}
}

func TestDefaultPath(t *testing.T) {
	t.Setenv(EnvVar, "")
	dir := t.TempDir()
	if got, want := DefaultPath(dir), filepath.Join(dir, ".estate.json"); got != want {
		t.Errorf("DefaultPath = %q", got)
	}
	t.Setenv(EnvVar, "/elsewhere/e.json")
	if got := DefaultPath(dir); got != "/elsewhere/e.json" {
		t.Errorf("DefaultPath with override = %q", got)
	}
}
