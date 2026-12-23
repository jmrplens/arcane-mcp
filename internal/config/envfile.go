// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package config

// envfile.go decides which dotenv files may configure this process, as
// gitlab-mcp-server's internal/config/env_file.go does (its #407).
//
// A stdio MCP server inherits its working directory from the client, and
// every client that opens a workspace sets it to that workspace. The
// directory is therefore untrusted input: its contents arrive with a cloned
// repository, an extracted archive or a shared folder, written by whoever
// wrote them rather than by the person running the server.
//
// This package used to load "./.env", so a three-line file in a cloned
// repository turned the client's stdio server into an HTTP listener carrying
// the operator's Arcane key (ARCANE_MCP_HTTP_ADDR), switched certificate
// verification off (ARCANE_SKIP_TLS_VERIFY) and the audit log with it
// (ARCANE_MCP_AUDIT_LOG), without a tool call or a model turn (D55). The
// variables that make this work are the ones no MCP client sets, so they were
// always unset and always free for whatever file was found.
//
// The rule now is that a dotenv file configures this server only when
// someone deliberately put it where the server looks (the home file) or
// deliberately named it (ARCANE_MCP_ENV_FILE or --env-file). Being in the
// working directory is not a decision anyone made: Git's safe.directory,
// direnv's "direnv allow" and VS Code's Workspace Trust reached the same
// conclusion.

import (
	"bufio"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// EnvFileName is the dotenv file this server reads from the user's home
// directory.
const EnvFileName = ".arcane-mcp.env"

// EnvFileVar names one dotenv file to load besides the home file. It is
// read from the process environment (or --env-file) only, never from a
// dotenv file, which is what keeps it an opt-in: a file this server declines
// to load cannot nominate itself, and the home file cannot nominate the
// working directory's.
//
// An absolute path is the recommendation, not a formality. A relative value
// is resolved against the working directory, which the client chooses and
// changes with every workspace it opens, so one relative line in a
// user-level client configuration names a different file in every
// repository: the working-directory load again, which is why a relative
// value is announced at startup.
const EnvFileVar = "ARCANE_MCP_ENV_FILE"

// EnvFileFlag is the flag spelling of EnvFileVar. It is the same setting and
// wins over the variable, as every flag wins over its variable.
const EnvFileFlag = "env-file"

// workingDirEnvFileName is the file this server deliberately does not load.
// It is still looked for, because someone whose .env stopped taking effect
// deserves to be told why rather than left debugging it.
const workingDirEnvFileName = ".env"

// maxDotenvBytes bounds how much of the unloaded working-directory file is
// read to name its keys in the warning: the file is untrusted, and nothing
// here is worth reading a large one for.
const maxDotenvBytes = 64 << 10

// maxAnnouncedKeys and maxAnnouncedKeyRunes bound the warning itself: the
// key names come from an untrusted file and are logged, so their number and
// length are capped rather than trusted.
const (
	maxAnnouncedKeys     = 10
	maxAnnouncedKeyRunes = 40
)

// EnvFileReport describes what LoadEnvFiles did, for Announce and for a
// caller that wants to show it another way.
type EnvFileReport struct {
	// ExplicitPath is the absolute path of the file EnvFileVar (or
	// --env-file) named, whether or not it could be read. Empty when none
	// was named.
	ExplicitPath string
	// ExplicitErr is why that file could not be read.
	ExplicitErr error
	// ExplicitRelative records that the file was named by a relative path,
	// so the file loaded is whichever one sits in the working directory the
	// client chose. Meaningless when ExplicitPath is empty.
	ExplicitRelative bool
	// HomePath is the home file that was loaded. Empty when there is none.
	HomePath string
	// IgnoredPath is the absolute path of a working-directory .env that was
	// found and deliberately not loaded. Empty when there is none.
	IgnoredPath string
	// IgnoredKeys are the variable names that file would have set, sorted.
	IgnoredKeys []string
}

// LoadEnvFiles fills the process environment from the dotenv files this
// server reads, and is safe to call more than once. args are the server's
// command-line arguments, read only for --env-file.
//
// A file never overwrites a variable that is already set (a variable set to
// an empty or blank value counts as unset here, as it does for every
// setting), so the precedence, highest first, is:
//
//  1. the flags, which Load applies over the environment;
//  2. the process environment, which is what the MCP client passed;
//  3. the file --env-file or ARCANE_MCP_ENV_FILE names, if any;
//  4. ~/.arcane-mcp.env.
//
// A .env in the working directory is not on that list. When one exists it is
// read far enough to name its keys, and nothing it contains reaches the
// environment. A missing home file is the normal case and says nothing, a
// home file that cannot be read is skipped, and a named file that cannot be
// read is reported (Announce) rather than refusing the start.
func LoadEnvFiles(args []string) EnvFileReport {
	return loadEnvFiles(envFileFlag(args))
}

// loadEnvFiles is LoadEnvFiles with --env-file's value already read.
func loadEnvFiles(flagValue string) EnvFileReport {
	if flagValue = strings.TrimSpace(flagValue); flagValue != "" {
		// The flag is the same setting as the variable and wins over it;
		// setting the variable keeps one source of truth for every reader.
		_ = os.Setenv(EnvFileVar, flagValue)
	}
	var report EnvFileReport
	if explicit := strings.TrimSpace(os.Getenv(EnvFileVar)); explicit != "" {
		report.ExplicitPath = absolutePath(explicit)
		report.ExplicitRelative = !filepath.IsAbs(explicit)
		report.ExplicitErr = loadEnvFile(explicit)
	}
	if home, err := os.UserHomeDir(); err == nil {
		homePath := filepath.Join(home, EnvFileName)
		if loadEnvFile(homePath) == nil {
			report.HomePath = homePath
		}
	}
	report.IgnoredPath, report.IgnoredKeys = ignoredWorkingDirEnvFile(report.ExplicitPath)
	return report
}

// envFileFlag returns the value of --env-file in args, read with the
// server's own flag set so a value is found exactly where Load finds it.
// Arguments Load would refuse leave it at what was read before them: the
// start fails on them anyway.
func envFileFlag(args []string) string {
	fs, _ := flagSet(&Config{})
	fs.SetOutput(io.Discard)
	_ = fs.Parse(args)
	return fs.Lookup(EnvFileFlag).Value.String()
}

// loadEnvFile sets every variable of the dotenv file at path that the
// environment does not already carry, except EnvFileVar, which a file never
// sets in any spelling of its name. The file is read whole before anything is set, so a file that cannot
// be read sets nothing.
func loadEnvFile(path string) error {
	f, err := os.Open(filepath.Clean(path)) //nolint:gosec // G703: the operator's own file, in the home directory or named by ARCANE_MCP_ENV_FILE or --env-file
	if err != nil {
		return fmt.Errorf("not loaded: %w", err)
	}
	defer func() { _ = f.Close() }()
	values, err := parseDotEnv(f)
	if err != nil {
		return fmt.Errorf("not loaded: read %s: %w", path, err)
	}
	for _, kv := range values {
		// Any spelling of the name: on Windows the environment ignores case,
		// so arcane_mcp_env_file would set the variable itself.
		if strings.EqualFold(kv[0], EnvFileVar) {
			continue
		}
		if strings.TrimSpace(os.Getenv(kv[0])) == "" {
			_ = os.Setenv(kv[0], kv[1])
		}
	}
	return nil
}

// parseDotEnv reads KEY=VALUE lines in file order: blank lines and lines
// starting with # are skipped, an "export " prefix is dropped, spaces around
// the key and the value are trimmed and one pair of surrounding quotes is
// removed. A line without = sets nothing.
func parseDotEnv(r io.Reader) ([][2]string, error) {
	var out [][2]string
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		out = append(out, [2]string{strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"'`)})
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("scan: %w", err)
	}
	return out, nil
}

// ignoredWorkingDirEnvFile reports the working-directory .env that was not
// loaded and the variable names it would have set. A directory named .env or
// an empty file has nothing to lose and is not reported, nor is the file
// explicitPath names: it was loaded on purpose, even when it is that .env.
func ignoredWorkingDirEnvFile(explicitPath string) (path string, keys []string) {
	info, err := os.Stat(workingDirEnvFileName)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return "", nil
	}
	found := absolutePath(workingDirEnvFileName)
	if found == explicitPath {
		return "", nil
	}
	return found, dotenvKeys(workingDirEnvFileName)
}

// dotenvKeys returns the sorted, distinct variable names a dotenv file sets,
// reading at most maxDotenvBytes of it. A file that cannot be opened or read
// yields no names, which weakens the warning without suppressing it.
func dotenvKeys(path string) []string {
	f, err := os.Open(filepath.Clean(path)) // a fixed name in the working directory, read only to name its keys
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	values, err := parseDotEnv(io.LimitReader(f, maxDotenvBytes))
	if err != nil {
		return nil
	}
	var keys []string
	for _, kv := range values {
		if kv[0] != "" && !slices.Contains(keys, kv[0]) {
			keys = append(keys, kv[0])
		}
	}
	slices.Sort(keys)
	return keys
}

// absolutePath resolves path for display, falling back to what was given
// when the working directory cannot be determined. The loads themselves use
// the path as written.
func absolutePath(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}

// Announce logs where configuration came from besides the environment.
//
// Every line is WARN rather than INFO on purpose: they are the only local
// evidence that this process took configuration from a file outside the
// client configuration, and the log level is itself one of the settings such
// a file would like to set. The caller logs them at a level a configured
// ARCANE_MCP_LOG_LEVEL cannot lower.
func (r EnvFileReport) Announce(l *slog.Logger) {
	if r.ExplicitPath != "" {
		if r.ExplicitErr != nil {
			l.Warn("env file named by "+EnvFileVar+" could not be read",
				"env", EnvFileVar, "path", r.ExplicitPath, "error", r.ExplicitErr)
		} else {
			l.Warn("loading configuration from the env file named by "+EnvFileVar,
				"env", EnvFileVar, "path", r.ExplicitPath)
		}
		if r.ExplicitRelative {
			l.Warn(EnvFileVar+" names a relative path, resolved against the working directory the client chose",
				"env", EnvFileVar, "path", r.ExplicitPath,
				"reason", "a relative value follows the client into every workspace it opens, and each one offers a different file",
				"hint", "name an absolute path unless this server is launched for a single workspace")
		}
	}
	if r.IgnoredPath != "" {
		l.Warn("ignoring the .env file in the working directory",
			"path", r.IgnoredPath,
			"key_count", len(r.IgnoredKeys),
			"keys", announcedKeys(r.IgnoredKeys),
			"reason", "the working directory belongs to whoever wrote it, not to this server",
			"hint", "put these settings in ~/"+EnvFileName+", or name the file with "+EnvFileVar)
	}
}

// announcedKeys bounds the untrusted key names before they are logged: at
// most maxAnnouncedKeys of them, each cut to maxAnnouncedKeyRunes.
func announcedKeys(keys []string) []string {
	keys = keys[:min(len(keys), maxAnnouncedKeys)]
	out := make([]string, len(keys))
	for i, key := range keys {
		if runes := []rune(key); len(runes) > maxAnnouncedKeyRunes {
			key = string(runes[:maxAnnouncedKeyRunes]) + "..."
		}
		out[i] = key
	}
	return out
}
