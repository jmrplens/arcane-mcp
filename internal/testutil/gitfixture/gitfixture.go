// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package gitfixture keeps the git repositories that tests make apart from
// every other repository and configuration of the machine.
package gitfixture

import (
	"os"
	"path/filepath"
	"testing"
)

// located are the variables that tell git which repository, index and object
// store to use instead of the ones of the directory it runs in.
var located = []string{
	"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR",
	"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE", "GIT_PREFIX",
}

// OwnRepository makes every git the test runs, the command under test's
// included, find its repository from the directory it is given: git hooks,
// and whoever exports them, name another one in these variables, and the
// fixtures would be added and committed to that one.
func OwnRepository(t *testing.T) {
	t.Helper()
	for _, name := range located {
		t.Setenv(name, "") // restores the value when the test ends
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
}

// Isolate is OwnRepository, and points every git the test runs at an empty
// global configuration, no system one and an empty user configuration
// directory, so no ignore file, attributes file, hook, signing key or
// template of the machine's or the user's reaches a fixture. The directory is
// needed beside the empty configuration because git reads the ignore and
// attributes files in it by default, without any configuration naming them.
func Isolate(t *testing.T) {
	t.Helper()
	OwnRepository(t)
	dir := t.TempDir()
	global := filepath.Join(dir, "gitconfig")
	if err := os.WriteFile(global, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("XDG_CONFIG_HOME", dir)
}
