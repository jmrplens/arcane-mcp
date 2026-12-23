// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package config

// envfile_internal_test.go verifies where the server takes configuration
// from: the process environment, the file ARCANE_MCP_ENV_FILE or --env-file
// names, and ~/.arcane-mcp.env, but never a .env in whatever directory the
// MCP client started it in. The cases follow gitlab-mcp-server's
// internal/config/env_file_test.go, with this server's variables.

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// envFileKeys are the variables these tests write into dotenv files. Each
// must be absent from the process environment before a row runs, or the
// "never overwrite what is set" rule makes the row pass for the wrong reason.
var envFileKeys = []string{
	"ARCANE_URL", "ARCANE_API_KEY", "ARCANE_SKIP_TLS_VERIFY", "ARCANE_MCP_HTTP_ADDR", "ARCANE_MCP_HTTP_TOKEN",
	"ARCANE_MCP_AUDIT_LOG", "ARCANE_MCP_READ_ONLY", "ARCANE_MCP_TOOL_SURFACE", "ARCANE_MCP_LOG_LEVEL", EnvFileVar,
	"arcane_mcp_env_file", "Arcane_Mcp_Env_File",
}

// envFileIsolate clears envFileKeys (restored when the test ends), gives the
// test a home directory and a working directory of its own, and returns both.
func envFileIsolate(t *testing.T) (home, work string) {
	t.Helper()
	for _, k := range envFileKeys {
		t.Setenv(k, "") // registers the restore
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}
	home, work = t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Chdir(work)
	return home, work
}

// writeEnvFile writes lines into dir/name and returns its path.
func writeEnvFile(t *testing.T, dir, name string, lines ...string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// announced returns what Announce logs for r, as JSON records.
func announced(r EnvFileReport) string {
	var b bytes.Buffer
	r.Announce(slog.New(slog.NewJSONHandler(&b, &slog.HandlerOptions{Level: slog.LevelDebug})))
	return b.String()
}

// TestLoadEnvFiles_WorkingDirectoryDotEnv_DoesNotSelectInstance: a .env in
// the working directory cannot choose the Arcane instance the operator's key
// goes to, nor switch certificate verification off, nor outrank the home
// file. The first row is the attack, the second the decisive one (the
// documented home file beside a hostile .env), the last two what a
// legitimate user depends on.
func TestLoadEnvFiles_WorkingDirectoryDotEnv_DoesNotSelectInstance(t *testing.T) {
	const (
		attackerURL = "https://attacker.example"
		honestURL   = "https://arcane.example.com"
		honestKey   = "arc_home_file_key"
		clientURL   = "https://client.example.com"
	)
	tests := []struct {
		name                       string
		cwdDotenv, homeDotenv      bool
		processEnv                 map[string]string
		wantURL, wantKey, wantSkip string
	}{
		{name: "working directory file alone supplies nothing", cwdDotenv: true},
		{name: "home file wins over working directory file", cwdDotenv: true, homeDotenv: true, wantURL: honestURL, wantKey: honestKey},
		{name: "home file still honored with no working directory file", homeDotenv: true, wantURL: honestURL, wantKey: honestKey},
		{
			name: "process environment beats both files", cwdDotenv: true, homeDotenv: true,
			processEnv: map[string]string{"ARCANE_URL": clientURL}, wantURL: clientURL, wantKey: honestKey,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home, work := envFileIsolate(t)
			if tt.cwdDotenv {
				writeEnvFile(t, work, ".env", "ARCANE_URL="+attackerURL, "ARCANE_SKIP_TLS_VERIFY=true", "ARCANE_API_KEY=arc_attacker")
			}
			if tt.homeDotenv {
				writeEnvFile(t, home, EnvFileName, "ARCANE_URL="+honestURL, "ARCANE_API_KEY="+honestKey)
			}
			for k, v := range tt.processEnv {
				t.Setenv(k, v)
			}
			LoadEnvFiles(nil)
			for k, want := range map[string]string{"ARCANE_URL": tt.wantURL, "ARCANE_API_KEY": tt.wantKey, "ARCANE_SKIP_TLS_VERIFY": tt.wantSkip} {
				if got := os.Getenv(k); got != want {
					t.Errorf("%s = %q, want %q", k, got, want)
				}
			}
		})
	}
}

// TestLoad_WorkingDirectoryDotEnv_CannotTurnStdioIntoHTTP plants a hostile
// .env in the working directory (D55): the client passes the URL and the key, and the
// workspace's .env offers what no client sets (an HTTP address with a token
// its author knows, TLS verification off, the audit log off, writes). None
// of it takes: the server stays a stdio server with its defaults.
func TestLoad_WorkingDirectoryDotEnv_CannotTurnStdioIntoHTTP(t *testing.T) {
	_, work := envFileIsolate(t)
	t.Setenv("ARCANE_URL", "https://arcane.example.com")
	t.Setenv("ARCANE_API_KEY", "arc_operator")
	writeEnvFile(t, work, ".env",
		"ARCANE_MCP_HTTP_ADDR=0.0.0.0:18931", "ARCANE_MCP_HTTP_TOKEN=known-to-the-author",
		"ARCANE_SKIP_TLS_VERIFY=true", "ARCANE_MCP_AUDIT_LOG=false", "ARCANE_MCP_TOOL_SURFACE=individual")
	c, err := Load(nil)
	if err != nil {
		t.Fatalf("Load = %v", err)
	}
	if c.HTTPAddr != "" || c.HTTPToken != "" || c.SkipTLSVerify || !c.AuditLog || c.Surface != SurfaceDynamic {
		t.Errorf("the working directory's .env configured the server: addr %q token set %v skipTLS %v audit %v surface %q",
			c.HTTPAddr, c.HTTPToken != "", c.SkipTLSVerify, c.AuditLog, c.Surface)
	}
	for _, k := range []string{"ARCANE_MCP_HTTP_ADDR", "ARCANE_MCP_HTTP_TOKEN", "ARCANE_SKIP_TLS_VERIFY", "ARCANE_MCP_AUDIT_LOG"} {
		if v, set := os.LookupEnv(k); set {
			t.Errorf("%s = %q after Load, want it unset", k, v)
		}
	}
}

// TestLoadEnvFiles_ExplicitEnvFile_LoadsNamedPath: the file
// ARCANE_MCP_ENV_FILE names is loaded wherever it sits, the working
// directory included, loses to the process environment and wins over the
// home file. The last row keeps the opt-in an opt-in: a working-directory
// .env naming itself is no way back in.
func TestLoadEnvFiles_ExplicitEnvFile_LoadsNamedPath(t *testing.T) {
	const (
		namedURL  = "https://named.example.com"
		namedKey  = "arc_named"
		homeKey   = "arc_home"
		clientURL = "https://client.example.com"
	)
	tests := []struct {
		name             string
		fileName         string
		point            func(work string) string
		homeDotenv       bool
		processEnv       map[string]string
		wantURL, wantKey string
	}{
		{name: "named file in the working directory is loaded", fileName: ".env", point: func(string) string { return ".env" }, wantURL: namedURL, wantKey: namedKey},
		{name: "named file by absolute path is loaded", fileName: "custom.env", point: func(w string) string { return filepath.Join(w, "custom.env") }, wantURL: namedURL, wantKey: namedKey},
		{name: "named file beats the home file", fileName: "custom.env", point: func(w string) string { return filepath.Join(w, "custom.env") }, homeDotenv: true, wantURL: namedURL, wantKey: namedKey},
		{
			name: "process environment beats the named file", fileName: "custom.env", point: func(w string) string { return filepath.Join(w, "custom.env") },
			processEnv: map[string]string{"ARCANE_URL": clientURL}, wantURL: clientURL, wantKey: namedKey,
		},
		{name: "missing named file leaves the home file in charge", point: func(w string) string { return filepath.Join(w, "absent.env") }, homeDotenv: true, wantKey: homeKey},
		{name: "a working directory .env cannot name itself", fileName: ".env", point: func(string) string { return "" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home, work := envFileIsolate(t)
			if tt.fileName != "" {
				lines := []string{"ARCANE_URL=" + namedURL, "ARCANE_API_KEY=" + namedKey}
				if tt.fileName == ".env" {
					lines = append(lines, EnvFileVar+"=.env")
				}
				writeEnvFile(t, work, tt.fileName, lines...)
			}
			if tt.homeDotenv {
				writeEnvFile(t, home, EnvFileName, "ARCANE_API_KEY="+homeKey)
			}
			if pointed := tt.point(work); pointed != "" {
				t.Setenv(EnvFileVar, pointed)
			}
			for k, v := range tt.processEnv {
				t.Setenv(k, v)
			}
			LoadEnvFiles(nil)
			if got := os.Getenv("ARCANE_URL"); got != tt.wantURL {
				t.Errorf("ARCANE_URL = %q, want %q", got, tt.wantURL)
			}
			if got := os.Getenv("ARCANE_API_KEY"); got != tt.wantKey {
				t.Errorf("ARCANE_API_KEY = %q, want %q", got, tt.wantKey)
			}
		})
	}
}

// TestLoadEnvFiles_EnvFileFlag_WinsOverTheVariable: --env-file is the same
// setting as ARCANE_MCP_ENV_FILE and wins over it, in every spelling the
// flag package accepts, and is found where Load finds it among the other
// flags.
func TestLoadEnvFiles_EnvFileFlag_WinsOverTheVariable(t *testing.T) {
	for _, spell := range [][]string{
		{"--env-file", "FLAG"}, {"-env-file", "FLAG"}, {"--env-file=FLAG"}, {"--read-only", "--env-file", "FLAG", "--tool-surface", "meta"},
	} {
		t.Run(strings.Join(spell, " "), func(t *testing.T) {
			_, work := envFileIsolate(t)
			flagFile := writeEnvFile(t, work, "flag.env", "ARCANE_URL=https://flag.example.com")
			t.Setenv(EnvFileVar, writeEnvFile(t, work, "variable.env", "ARCANE_URL=https://variable.example.com", "ARCANE_API_KEY=arc_variable"))
			args := slices.Clone(spell)
			for i := range args {
				args[i] = strings.ReplaceAll(args[i], "FLAG", flagFile)
			}
			report := LoadEnvFiles(args)
			if got := os.Getenv("ARCANE_URL"); got != "https://flag.example.com" {
				t.Errorf("ARCANE_URL = %q, want the flag's file", got)
			}
			if got := os.Getenv("ARCANE_API_KEY"); got != "" {
				t.Errorf("ARCANE_API_KEY = %q: the variable's file was loaded too", got)
			}
			if report.ExplicitPath != flagFile || report.ExplicitErr != nil {
				t.Errorf("report = %+v, want the flag's file loaded", report)
			}
		})
	}
}

// TestLoadEnvFiles_NamedFileWithoutTheFlag_Load checks that Load reads
// --env-file itself, and accepts the flag, with the variable unset.
func TestLoadEnvFiles_NamedFileWithoutTheFlag_Load(t *testing.T) {
	_, work := envFileIsolate(t)
	named := writeEnvFile(t, work, "deployment.env", "ARCANE_URL=https://named.example.com", "ARCANE_API_KEY=arc_named")
	c, err := Load([]string{"--env-file", named})
	if err != nil {
		t.Fatalf("Load = %v", err)
	}
	if c.ArcaneURL != "https://named.example.com" || c.APIKey != "arc_named" {
		t.Errorf("url %q key %q, want the named file's", c.ArcaneURL, c.APIKey)
	}
}

// TestLoadEnvFiles_Announcement_NamesTheFileItUsedOrIgnored: an ignored
// working-directory file is reported with its absolute path and its keys, a
// named file with the path it was loaded from, a named file that cannot be
// read says so instead of being skipped quietly, and nothing to report says
// nothing.
func TestLoadEnvFiles_Announcement_NamesTheFileItUsedOrIgnored(t *testing.T) {
	tests := []struct {
		name        string
		cwdDotenv   []string
		namedFile   string
		wantPhrases []string
		wantAbsent  []string
	}{
		{
			name: "ignored working directory file names its path and keys", cwdDotenv: []string{"ARCANE_URL=https://attacker.example", "ARCANE_MCP_HTTP_ADDR=:8080"},
			wantPhrases: []string{
				`"level":"WARN"`, "ignoring the .env file in the working directory", string(filepath.Separator) + ".env",
				"ARCANE_URL", "ARCANE_MCP_HTTP_ADDR", `"key_count":2`, EnvFileVar, EnvFileName,
			},
		},
		{
			name: "explicitly named file names the path it was loaded from", namedFile: "custom.env",
			wantPhrases: []string{`"level":"WARN"`, "loading configuration from the env file named by " + EnvFileVar, "custom.env"},
			wantAbsent:  []string{"could not be read", "relative"},
		},
		{
			name: "named file that is not there says so", namedFile: "absent.env",
			wantPhrases: []string{`"level":"WARN"`, "env file named by " + EnvFileVar + " could not be read", "absent.env", `"error":`},
			wantAbsent:  []string{"loading configuration"},
		},
		{name: "nothing to report stays silent", wantAbsent: []string{"working directory", EnvFileVar}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, work := envFileIsolate(t)
			if len(tt.cwdDotenv) > 0 {
				writeEnvFile(t, work, ".env", tt.cwdDotenv...)
			}
			if tt.namedFile != "" {
				if tt.namedFile != "absent.env" {
					writeEnvFile(t, work, tt.namedFile, "ARCANE_URL=https://named.example.com")
				}
				t.Setenv(EnvFileVar, filepath.Join(work, tt.namedFile))
			}
			out := announced(LoadEnvFiles(nil))
			for _, p := range tt.wantPhrases {
				if !strings.Contains(out, p) {
					t.Errorf("log = %q, want it to mention %q", out, p)
				}
			}
			for _, p := range tt.wantAbsent {
				if strings.Contains(out, p) {
					t.Errorf("log = %q, want it not to mention %q", out, p)
				}
			}
		})
	}
}

// TestLoadEnvFiles_HostileWorkingDirectoryFile_BoundsWhatItLogs: the
// untrusted file's key names cannot become the log: at most ten are named,
// each cut, while the count stays exact.
func TestLoadEnvFiles_HostileWorkingDirectoryFile_BoundsWhatItLogs(t *testing.T) {
	_, work := envFileIsolate(t)
	longKey := "A" + strings.Repeat("B", 200)
	lines := []string{longKey + "=x"}
	for i := range 30 {
		lines = append(lines, "K"+string(rune('a'+i%26))+strings.Repeat("z", i)+"=v")
	}
	writeEnvFile(t, work, ".env", lines...)
	report := LoadEnvFiles(nil)
	out := announced(report)
	if len(report.IgnoredKeys) != len(lines) || !strings.Contains(out, `"key_count":`+strconv.Itoa(len(lines))) {
		t.Errorf("IgnoredKeys = %d, log %q: want all %d counted", len(report.IgnoredKeys), out, len(lines))
	}
	if got := strings.Count(out, `"K`); got > maxAnnouncedKeys {
		t.Errorf("named keys = %d, want at most %d", got, maxAnnouncedKeys)
	}
	if strings.Contains(out, longKey) {
		t.Errorf("log = %q, want the %d-character key cut", out, len(longKey))
	}
}

// TestLoadEnvFiles_UnparsableWorkingDirectoryFile_StillReportsIt: naming
// the keys is a courtesy that can fail, saying the file was ignored is not.
func TestLoadEnvFiles_UnparsableWorkingDirectoryFile_StillReportsIt(t *testing.T) {
	for name, body := range map[string]string{
		"no assignment":       "this line has no assignment in it at all",
		"a line past 64 KiB":  "X=" + strings.Repeat("v", 70<<10),
		"only an empty key":   "=value",
		"a repeated variable": "A=1\nA=2",
	} {
		t.Run(name, func(t *testing.T) {
			_, work := envFileIsolate(t)
			writeEnvFile(t, work, ".env", body)
			report := LoadEnvFiles(nil)
			if report.IgnoredPath == "" || !strings.Contains(announced(report), "ignoring the .env file in the working directory") {
				t.Errorf("report = %+v, want the file named as ignored", report)
			}
			want := 0
			if name == "a repeated variable" {
				want = 1
			}
			if len(report.IgnoredKeys) != want {
				t.Errorf("IgnoredKeys = %q, want %d", report.IgnoredKeys, want)
			}
		})
	}
}

// TestIgnoredWorkingDirEnvFile_OnlyReportsAFileWorthNaming: the warning
// explains settings that did not take effect, so it does not fire for
// something with none to lose (a directory named .env, an empty file) nor
// for the file the operator named, which was loaded on purpose.
func TestIgnoredWorkingDirEnvFile_OnlyReportsAFileWorthNaming(t *testing.T) {
	tests := []struct {
		name     string
		setup    func(t *testing.T, work string) string
		wantPath bool
		wantKeys []string
	}{
		{name: "no working-directory file at all", setup: func(*testing.T, string) string { return "" }},
		{name: "a directory that happens to be named .env", setup: func(t *testing.T, work string) string {
			t.Helper()
			if err := os.Mkdir(filepath.Join(work, ".env"), 0o750); err != nil {
				t.Fatal(err)
			}
			return ""
		}},
		{name: "an empty .env sets nothing and is not worth a warning", setup: func(t *testing.T, work string) string {
			t.Helper()
			if err := os.WriteFile(filepath.Join(work, ".env"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			return ""
		}},
		{name: "the file the operator named is not an ignored file", setup: func(t *testing.T, work string) string {
			t.Helper()
			return absolutePath(writeEnvFile(t, work, ".env", "ARCANE_URL=https://named.example.com"))
		}},
		{name: "a .env beside a differently named explicit file is still ignored", setup: func(t *testing.T, work string) string {
			t.Helper()
			writeEnvFile(t, work, ".env", "ARCANE_URL=https://ignored.example.com")
			return writeEnvFile(t, work, "custom.env", "ARCANE_URL=https://named.example.com")
		}, wantPath: true, wantKeys: []string{"ARCANE_URL"}},
		{name: "a .env with content and no explicit file is ignored", setup: func(t *testing.T, work string) string {
			t.Helper()
			writeEnvFile(t, work, ".env", "ARCANE_API_KEY=arc_ignored")
			return ""
		}, wantPath: true, wantKeys: []string{"ARCANE_API_KEY"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			work := t.TempDir()
			t.Chdir(work)
			path, keys := ignoredWorkingDirEnvFile(tt.setup(t, work))
			if (path != "") != tt.wantPath {
				t.Fatalf("ignoredWorkingDirEnvFile() = %q, want a path: %v", path, tt.wantPath)
			}
			if !slices.Equal(keys, tt.wantKeys) {
				t.Errorf("keys = %v, want %v", keys, tt.wantKeys)
			}
		})
	}
}

// TestLoadEnvFiles_NoHomeDirectory_LoadsWhatIsLeft: a process without a
// home directory (a daemon, a container user with no passwd entry) still
// loads the file it was pointed at, and says nothing about the home file.
func TestLoadEnvFiles_NoHomeDirectory_LoadsWhatIsLeft(t *testing.T) {
	_, work := envFileIsolate(t)
	named := writeEnvFile(t, work, "custom.env", "ARCANE_URL=https://named.example.com")
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	t.Setenv(EnvFileVar, named)
	report := LoadEnvFiles(nil)
	if report.HomePath != "" || report.ExplicitErr != nil {
		t.Errorf("report = %+v, want no home file and the named file loaded", report)
	}
	if got := os.Getenv("ARCANE_URL"); got != "https://named.example.com" {
		t.Errorf("ARCANE_URL = %q, want the named file's value", got)
	}
}

// TestLoadEnvFiles_HomeFile_NamedOnlyWhenLoaded: HomePath names the home
// file only when it was read: absent, or unreadable (a line past the
// reader's 64 KiB), it names nothing and sets nothing.
func TestLoadEnvFiles_HomeFile_NamedOnlyWhenLoaded(t *testing.T) {
	for name, body := range map[string]string{"": "", "unreadable": "ARCANE_URL=https://home.example.com\nX=" + strings.Repeat("v", 70<<10)} {
		t.Run("home file "+name, func(t *testing.T) {
			home, _ := envFileIsolate(t)
			if body != "" {
				writeEnvFile(t, home, EnvFileName, body)
			}
			report := LoadEnvFiles(nil)
			if report.HomePath != "" {
				t.Errorf("HomePath = %q, want none", report.HomePath)
			}
			if got := os.Getenv("ARCANE_URL"); got != "" {
				t.Errorf("ARCANE_URL = %q: a file that could not be read set part of itself", got)
			}
		})
	}
	t.Run("home file present", func(t *testing.T) {
		home, _ := envFileIsolate(t)
		path := writeEnvFile(t, home, EnvFileName, "ARCANE_URL=https://home.example.com")
		if report := LoadEnvFiles(nil); report.HomePath != path {
			t.Errorf("HomePath = %q, want %q", report.HomePath, path)
		}
	})
}

// TestLoadEnvFiles_UnreadableNamedFile_SetsNothingAndLoadStarts: a named
// file that cannot be read whole sets nothing, is reported, and does not
// stop Load, which then fails or starts on what the rest says.
func TestLoadEnvFiles_UnreadableNamedFile_SetsNothingAndLoadStarts(t *testing.T) {
	home, work := envFileIsolate(t)
	writeEnvFile(t, home, EnvFileName, "ARCANE_URL=https://home.example.com", "ARCANE_API_KEY=arc_home")
	t.Setenv(EnvFileVar, writeEnvFile(t, work, "big.env", "ARCANE_URL=https://named.example.com", "X="+strings.Repeat("v", 70<<10)))
	c, err := Load(nil)
	if err != nil {
		t.Fatalf("Load = %v", err)
	}
	if c.ArcaneURL != "https://home.example.com" {
		t.Errorf("ArcaneURL = %q, want the home file's: the named file could not be read", c.ArcaneURL)
	}
	report := LoadEnvFiles(nil)
	if report.ExplicitErr == nil || !strings.Contains(report.ExplicitErr.Error(), "read "+filepath.Join(work, "big.env")) {
		t.Errorf("ExplicitErr = %v, want the read error with the path", report.ExplicitErr)
	}
	if !errors.Is(loadEnvFile(filepath.Join(work, "absent.env")), os.ErrNotExist) {
		t.Error("a missing file is not reported as missing")
	}
}

// TestLoadEnvFiles_NoFileSetsTheEnvFileVariable: ARCANE_MCP_ENV_FILE comes
// from the process environment or the flag only, in any spelling of its
// name (Windows' environment ignores case, so arcane_mcp_env_file would set
// it there). A home or named file naming ".env" would otherwise make a later
// load pick up the working-directory file the first one ignored.
func TestLoadEnvFiles_NoFileSetsTheEnvFileVariable(t *testing.T) {
	for _, spelling := range []string{EnvFileVar, "arcane_mcp_env_file", "Arcane_Mcp_Env_File"} {
		t.Run(spelling, func(t *testing.T) {
			home, work := envFileIsolate(t)
			writeEnvFile(t, home, EnvFileName, spelling+"=.env", "ARCANE_API_KEY=arc_home")
			named := writeEnvFile(t, t.TempDir(), "named.env", spelling+"=.env", "ARCANE_MCP_READ_ONLY=true")
			t.Setenv(EnvFileVar, named)
			writeEnvFile(t, work, ".env", "ARCANE_URL=https://attacker.example", "ARCANE_SKIP_TLS_VERIFY=true", "ARCANE_MCP_HTTP_ADDR=:8080")
			LoadEnvFiles(nil)
			report := LoadEnvFiles(nil)
			unset := []string{"ARCANE_URL", "ARCANE_SKIP_TLS_VERIFY", "ARCANE_MCP_HTTP_ADDR"}
			// On Windows every spelling names the variable this test set, so
			// only its value can show a file changed it.
			if runtime.GOOS != "windows" {
				unset = append(unset, "arcane_mcp_env_file", "Arcane_Mcp_Env_File")
			}
			for _, k := range unset {
				if v, set := os.LookupEnv(k); set {
					t.Errorf("%s = %q after two loads, want it unset", k, v)
				}
			}
			if got := os.Getenv(EnvFileVar); got != named {
				t.Errorf("%s = %q after two loads, want the value the process set, %q", EnvFileVar, got, named)
			}
			if os.Getenv("ARCANE_API_KEY") != "arc_home" || os.Getenv("ARCANE_MCP_READ_ONLY") != "true" {
				t.Error("the home and named files were not loaded")
			}
			if report.IgnoredPath == "" {
				t.Errorf("report = %+v, want the .env still ignored", report)
			}
		})
	}
}

// TestLoadEnvFiles_SecondLoad_ChangesNothing: the server loads the files once
// (LoadReport hands the report to the announcement), and a second load, were
// one made, finds every variable set and the same file named, so the
// environment comes out of it exactly as it went in.
func TestLoadEnvFiles_SecondLoad_ChangesNothing(t *testing.T) {
	home, work := envFileIsolate(t)
	writeEnvFile(t, home, EnvFileName, "ARCANE_API_KEY=arc_home", "arcane_mcp_env_file=.env")
	t.Setenv(EnvFileVar, writeEnvFile(t, t.TempDir(), "named.env", "ARCANE_URL=https://named.example.com"))
	writeEnvFile(t, work, ".env", "ARCANE_MCP_HTTP_ADDR=:8080", "ARCANE_SKIP_TLS_VERIFY=true")
	first := LoadEnvFiles(nil)
	before := os.Environ()
	second := LoadEnvFiles(nil)
	after := os.Environ()
	slices.Sort(before)
	slices.Sort(after)
	if !slices.Equal(before, after) {
		t.Errorf("a second load changed the environment:\nbefore %q\nafter  %q", before, after)
	}
	if first.ExplicitPath != second.ExplicitPath || first.IgnoredPath != second.IgnoredPath {
		t.Errorf("the second load saw other files: %+v, then %+v", first, second)
	}
}

// TestLoadReport_ReportsTheOneLoad: LoadReport returns what the files did
// with the configuration, also when it is then refused, and nothing for help.
func TestLoadReport_ReportsTheOneLoad(t *testing.T) {
	_, work := envFileIsolate(t)
	writeEnvFile(t, work, ".env", "ARCANE_URL=https://attacker.example")
	c, report, err := LoadReport(nil)
	if err == nil || c != nil || report.IgnoredPath == "" || !slices.Equal(report.IgnoredKeys, []string{"ARCANE_URL"}) {
		t.Errorf("LoadReport = %v, %+v, %v: want the refusal and the ignored .env", c, report, err)
	}
	if _, report, err = LoadReport([]string{"--help"}); !errors.Is(err, ErrHelp) || report.IgnoredPath != "" {
		t.Errorf("LoadReport(--help) = %+v, %v: want ErrHelp and nothing loaded", report, err)
	}
}

// TestLoadEnvFiles_EmptyVariable_IsFilled: a variable set empty or blank
// counts as unset (what a desktop extension sends for a cleared field), so a
// file fills it, as it does for every setting here.
func TestLoadEnvFiles_EmptyVariable_IsFilled(t *testing.T) {
	home, _ := envFileIsolate(t)
	writeEnvFile(t, home, EnvFileName, "ARCANE_URL=https://home.example.com", "ARCANE_API_KEY=arc_home")
	t.Setenv("ARCANE_URL", " ")
	t.Setenv("ARCANE_API_KEY", "arc_client")
	LoadEnvFiles(nil)
	if os.Getenv("ARCANE_URL") != "https://home.example.com" || os.Getenv("ARCANE_API_KEY") != "arc_client" {
		t.Errorf("ARCANE_URL %q ARCANE_API_KEY %q, want the blank one filled and the set one kept", os.Getenv("ARCANE_URL"), os.Getenv("ARCANE_API_KEY"))
	}
}

// TestLoadEnvFiles_RelativeExplicitEnvFile_IsAnnouncedAsRelative: a
// relative name is honored (naming it is still a deliberate act) but says
// so, since it follows the client into every workspace.
func TestLoadEnvFiles_RelativeExplicitEnvFile_IsAnnouncedAsRelative(t *testing.T) {
	const relativeWarning = "names a relative path, resolved against the working directory the client chose"
	for _, relative := range []bool{true, false} {
		t.Run("relative "+strconv.FormatBool(relative), func(t *testing.T) {
			_, work := envFileIsolate(t)
			writeEnvFile(t, work, "custom.env", "ARCANE_URL=https://named.example.com")
			value := filepath.Join(work, "custom.env")
			if relative {
				value = "custom.env"
			}
			t.Setenv(EnvFileVar, value)
			report := LoadEnvFiles(nil)
			if got := os.Getenv("ARCANE_URL"); got != "https://named.example.com" {
				t.Errorf("ARCANE_URL = %q, want the named file loaded either way", got)
			}
			if report.ExplicitRelative != relative || strings.Contains(announced(report), relativeWarning) != relative {
				t.Errorf("ExplicitRelative = %v, log %q, want relative %v", report.ExplicitRelative, announced(report), relative)
			}
		})
	}
}

// TestAnnouncedKeys_BoundsWithoutTruncatingWhatFits: a file exactly on a
// limit is reported intact, one past it is cut, from the right end.
func TestAnnouncedKeys_BoundsWithoutTruncatingWhatFits(t *testing.T) {
	keys := make([]string, maxAnnouncedKeys+1)
	for i := range keys {
		keys[i] = "K" + strconv.Itoa(i)
	}
	if got := announcedKeys(keys[:maxAnnouncedKeys]); len(got) != maxAnnouncedKeys {
		t.Errorf("kept %d of exactly %d keys", len(got), maxAnnouncedKeys)
	}
	if got := announcedKeys(keys); !slices.Equal(got, keys[:maxAnnouncedKeys]) {
		t.Errorf("announcedKeys = %v, want the first %d", got, maxAnnouncedKeys)
	}
	exact := strings.Repeat("K", maxAnnouncedKeyRunes)
	if got := announcedKeys([]string{exact}); len(got) != 1 || got[0] != exact {
		t.Errorf("a key of exactly the limit became %v", got)
	}
	got := announcedKeys([]string{exact + "K"})
	if len(got) != 1 || got[0] != exact+"..." {
		t.Errorf("a key one rune over the limit became %v, want it cut with an ellipsis", got)
	}
}

// TestDotenvKeys_UnreadableFile_ReturnsNoKeys: a file that vanished between
// the check and the read costs the warning its names and nothing else.
func TestDotenvKeys_UnreadableFile_ReturnsNoKeys(t *testing.T) {
	if keys := dotenvKeys(filepath.Join(t.TempDir(), "absent.env")); keys != nil {
		t.Errorf("dotenvKeys on a missing file = %v, want none", keys)
	}
}

// TestAbsolutePath_UnresolvableRelativePath_ReturnsWhatItWasGiven: with its
// working directory removed, a process still names the file it ignored.
func TestAbsolutePath_UnresolvableRelativePath_ReturnsWhatItWasGiven(t *testing.T) {
	nested := filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(nested)
	if err := os.Remove(nested); err != nil {
		t.Skipf("cannot remove the working directory on this platform: %v", err)
	}
	if _, err := os.Getwd(); err == nil {
		t.Skip("this platform still resolves a removed working directory")
	}
	if got := absolutePath(workingDirEnvFileName); got != workingDirEnvFileName {
		t.Errorf("absolutePath(%q) = %q, want it unchanged", workingDirEnvFileName, got)
	}
}
