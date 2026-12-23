// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package modelrecord

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecord_WriteThenRead(t *testing.T) {
	dir := t.TempDir()
	s := Shard{
		Provenance: Provenance{Spec: "fake:perfect", Surface: "meta", Provider: "fake", Model: "perfect"},
		Attempts: []Attempt{{
			Case: "R-01", EndedBy: EndedAnswered,
			Turns: []Turn{{InputTokens: 10, OutputTokens: 3}, {InputTokens: 5, OutputTokens: 2}},
			Calls: []Call{{Tool: "arcane_container", Arguments: json.RawMessage(`{"action":"list"}`), Outcome: OutcomeOK}},
		}},
	}
	path, err := Write(dir, s)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(path) != "shard-fake_perfect--meta.json" {
		t.Errorf("file name %s", filepath.Base(path))
	}
	got, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].SchemaVersion != SchemaVersion || got[0].Attempts[0].Calls[0].Tool != "arcane_container" {
		t.Fatalf("read back %+v", got)
	}
	in, out := got[0].Attempts[0].Tokens()
	if in != 15 || out != 5 {
		t.Errorf("Tokens = %d, %d", in, out)
	}
}

func TestRecord_ReadRefusals(t *testing.T) {
	dir := t.TempDir()
	if _, err := Read(dir); !errors.Is(err, ErrNoShards) {
		t.Errorf("empty dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "shard-a.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(dir); err == nil {
		t.Error("a broken shard was read")
	}
	if err := os.WriteFile(filepath.Join(dir, "shard-a.json"), []byte(`{"schemaVersion":99}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(dir); err == nil || !strings.Contains(err.Error(), "schema version 99") {
		t.Errorf("wrong version: %v", err)
	}
	if _, err := Read("[bad"); err == nil {
		t.Error("a bad glob pattern was accepted")
	}
	if err := os.WriteFile(filepath.Join(dir, "shard-b.json"), nil, 0o000); err != nil {
		t.Fatal(err)
	}
	if os.Getuid() != 0 {
		if _, err := Read(dir); err == nil {
			t.Error("an unreadable shard was read")
		}
	}
}

func TestRecord_WriteRefusals(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Write(filepath.Join(file, "sub"), Shard{}); err == nil {
		t.Error("wrote under a file")
	}
	bad := Shard{Attempts: []Attempt{{Calls: []Call{{Params: map[string]any{"x": make(chan int)}}}}}}
	if _, err := Write(t.TempDir(), bad); err == nil {
		t.Error("encoded a channel")
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, FileName("", "")), 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := Write(dir, Shard{}); err == nil {
		t.Error("wrote over a directory")
	}
}

func TestRecord_Cap(t *testing.T) {
	if Cap("short", 10) != "short" {
		t.Error("Cap shortened a short string")
	}
	got := Cap("héllo", 2)
	if got != "h…(truncated)" {
		t.Errorf("Cap cut inside a rune: %q", got)
	}
	// A cut inside the first rune keeps nothing of it.
	if got = Cap("éa", 1); got != "…(truncated)" {
		t.Errorf("Cap inside the first rune: %q", got)
	}
	// Bytes that are not UTF-8 (a provider may return any) are cut too.
	if got = Cap("\x80\x80abc", 1); got != "…(truncated)" {
		t.Errorf("Cap of continuation bytes: %q", got)
	}
	if got = Cap("abc", 3); got != "abc" {
		t.Errorf("Cap at the length: %q", got)
	}
}
