// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package config_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"maps"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
)

// configKeys are every variable Load reads.
var configKeys = []string{
	"ARCANE_URL", "ARCANE_API_KEY", "ARCANE_USERNAME", "ARCANE_PASSWORD", "ARCANE_SKIP_TLS_VERIFY",
	"ARCANE_ENVIRONMENT_ID", "ARCANE_MCP_TOOL_SURFACE", "ARCANE_MCP_READ_ONLY", "ARCANE_MCP_SAFE_MODE",
	"ARCANE_MCP_EXCLUDE_TOOLS", "ARCANE_MCP_MAX_DOWNLOAD_BYTES", "ARCANE_MCP_TIMEOUT",
	"ARCANE_MCP_HTTP_ADDR", "ARCANE_MCP_HTTP_TOKEN", "LOG_LEVEL",
	"ARCANE_MCP_HTTP_MAX_API_KEYS", "ARCANE_MCP_HTTP_API_KEY_IDLE_TIMEOUT", "ARCANE_MCP_HTTP_SESSION_IDLE_TIMEOUT",
	"ARCANE_MCP_HTTP_MAX_BODY_BYTES", "ARCANE_MCP_HTTP_TRUSTED_ORIGINS",
	"ARCANE_MCP_HTTP_MAX_SESSIONS", "ARCANE_MCP_HTTP_MAX_CONCURRENT_REQUESTS", "ARCANE_MCP_HTTP_ALLOWED_HOSTS",
	"ARCANE_MCP_ACTION_TIMEOUT", "ARCANE_MCP_ELICITATION", "ARCANE_MCP_ELICITATION_TIMEOUT",
	"ARCANE_MCP_AUDIT_LOG", "ARCANE_MCP_AUDIT_LOG_ARG_NAMES",
	"ARCANE_MCP_HTTP_STATELESS", "ARCANE_MCP_LOG_LEVEL",
	"ARCANE_MCP_ICONS", "ARCANE_MCP_OUTPUT_SCHEMAS", config.EnvFileVar,
}

// isolate gives the test an empty working directory, a home directory of its
// own holding homeFile as ~/.arcane-mcp.env (none when empty), and an
// environment with none of the config variables set; everything is restored
// afterwards, even variables a dotenv file sets through os.Setenv.
func isolate(t *testing.T, env map[string]string, homeFile string) {
	t.Helper()
	for _, k := range configKeys {
		t.Setenv(k, "") // registers restoration of the original value
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for k, v := range env {
		t.Setenv(k, v)
	}
	if homeFile != "" {
		if err := os.WriteFile(filepath.Join(home, config.EnvFileName), []byte(homeFile), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(t.TempDir())
}

func TestLoad_Defaults(t *testing.T) {
	isolate(t, map[string]string{"ARCANE_URL": "http://arcane:3552", "ARCANE_API_KEY": "k"}, "")
	c, err := config.Load(nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := &config.Config{
		ArcaneURL: "http://arcane:3552", APIKey: "k", EnvironmentID: "0", Surface: config.SurfaceDynamic,
		MaxDownloadBytes: 4 << 20, Timeout: 60 * time.Second, StdioMaxLineBytes: 16 << 20, LogLevel: "info",
		Elicitation: true, ElicitationTimeout: 5 * time.Minute, ActionTimeout: 30 * time.Minute, AuditLog: true,
		HTTPMaxAPIKeys: 100, HTTPAPIKeyIdleTimeout: 10 * time.Minute, HTTPSessionIdleTimeout: 30 * time.Minute,
		HTTPMaxSessions: 1000, HTTPMaxConcurrentRequests: 64, HTTPMaxBodyBytes: 16 << 20,
		HTTPAuthConfig: defaultHTTPAuth(), DiscoveryConfig: defaultDiscovery(),
		Instances:      []config.Instance{{URL: "http://arcane:3552", APIKey: "k", EnvironmentID: "0"}},
		HTTPSocketMode: 0o660, HTTPMaxAPIKeysPerClient: config.DefaultHTTPMaxAPIKeysPerClient,
		// "k" is not shaped like an Arcane key: one informative line, no refusal.
		Warnings: []string{keyShapeWarning},
	}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("Load = %+v\nwant   %+v", c, want)
	}
}

func TestLoad_Precedence_HomeFileThenEnvironmentThenFlags(t *testing.T) {
	dotenv := `# comment line

export ARCANE_URL="http://from-dotenv"
ARCANE_API_KEY='dotenv-key'
ARCANE_ENVIRONMENT_ID = 1
ARCANE_MCP_TOOL_SURFACE=meta
LOG_LEVEL=debug
not a key value line
ARCANE_MCP_EXCLUDE_TOOLS=a, b
`
	isolate(t, map[string]string{
		"ARCANE_ENVIRONMENT_ID":   "2",
		"ARCANE_MCP_TOOL_SURFACE": "individual",
		"LOG_LEVEL":               "warn",
	}, dotenv)
	c, err := config.Load([]string{"--tool-surface", "dynamic", "-log-level=error", "--exclude-tools", " x ,, y "})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	checks := []struct {
		name, got, want string
	}{
		{"URL from the home file (export, double quotes)", c.ArcaneURL, "http://from-dotenv"},
		{"API key from the home file (single quotes)", c.APIKey, "dotenv-key"},
		{"environment beats the home file", c.EnvironmentID, "2"},
		{"flag beats environment", c.Surface, "dynamic"},
		{"flag beats environment and the home file", c.LogLevel, "error"},
	}
	for _, ch := range checks {
		if ch.got != ch.want {
			t.Errorf("%s: got %q, want %q", ch.name, ch.got, ch.want)
		}
	}
	if !reflect.DeepEqual(c.Exclude, []string{"x", "y"}) {
		t.Errorf("Exclude = %q, want flag value split and trimmed", c.Exclude)
	}
}

func TestLoad_ExcludeFromEnvironment_Split(t *testing.T) {
	isolate(t, map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k", "ARCANE_MCP_EXCLUDE_TOOLS": " container.delete , ,swarm,arcane_image "}, "")
	c, err := config.Load(nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !reflect.DeepEqual(c.Exclude, []string{"container.delete", "swarm", "arcane_image"}) {
		t.Fatalf("Exclude = %q", c.Exclude)
	}
}

func TestLoad_AllFlags_Applied(t *testing.T) {
	isolate(t, map[string]string{"ARCANE_URL": "http://env", "ARCANE_USERNAME": "u", "ARCANE_PASSWORD": "p", "ARCANE_MCP_READ_ONLY": "true"}, "")
	c, err := config.Load([]string{
		"-arcane-url", "https://flag", "-environment", "9", "-read-only=false", "-safe-mode",
		"-skip-tls-verify", "-http", ":8080", "-elicitation=false", "-elicitation-timeout", "1m", "-action-timeout", "2h",
		"-audit-log=false", "-audit-log-arg-names",
	})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Elicitation || c.ElicitationTimeout != time.Minute || c.ActionTimeout != 2*time.Hour || c.AuditLog || !c.AuditLogArgNames {
		t.Fatalf("elicitation, deadline and audit = %+v", c)
	}
	if c.ArcaneURL != "https://flag" || c.EnvironmentID != "9" || c.ReadOnly || !c.SafeMode || !c.SkipTLSVerify || c.HTTPAddr != ":8080" {
		t.Fatalf("config = %+v", c)
	}
	if c.Username != "u" || c.Password != "p" {
		t.Fatalf("session credentials = %q/%q", c.Username, c.Password)
	}
}

func TestLoad_TypedValues_ParsedOrDefaulted(t *testing.T) {
	tests := []struct {
		name  string
		env   map[string]string
		check func(t *testing.T, c *config.Config)
	}{
		{"valid values", map[string]string{
			"ARCANE_SKIP_TLS_VERIFY": " 1 ", "ARCANE_MCP_READ_ONLY": "TRUE", "ARCANE_MCP_SAFE_MODE": "t",
			"ARCANE_MCP_MAX_DOWNLOAD_BYTES": " 1024 ", "ARCANE_MCP_TIMEOUT": "90s",
			"ARCANE_MCP_HTTP_TOKEN": " tok ", "ARCANE_PASSWORD": "pw",
		}, func(t *testing.T, c *config.Config) {
			t.Helper()
			if !c.SkipTLSVerify || !c.ReadOnly || !c.SafeMode || c.MaxDownloadBytes != 1024 || c.Timeout != 90*time.Second || c.HTTPToken != "tok" || c.Password != "pw" {
				t.Fatalf("config = %+v", c)
			}
		}},
		{"yes/on read as on, empty as off", map[string]string{
			"ARCANE_SKIP_TLS_VERIFY": "off", "ARCANE_MCP_READ_ONLY": "yes", "ARCANE_MCP_SAFE_MODE": "",
		}, func(t *testing.T, c *config.Config) {
			t.Helper()
			if c.SkipTLSVerify || !c.ReadOnly || c.SafeMode {
				t.Fatalf("config = %+v", c)
			}
		}},
		{"empty numbers are the defaults", map[string]string{
			"ARCANE_MCP_MAX_DOWNLOAD_BYTES": " ", "ARCANE_MCP_TIMEOUT": "",
		}, func(t *testing.T, c *config.Config) {
			t.Helper()
			if c.MaxDownloadBytes != 4<<20 || c.Timeout != 60*time.Second {
				t.Fatalf("config = %+v", c)
			}
		}},
		{"set but empty string variables are the defaults", map[string]string{"ARCANE_ENVIRONMENT_ID": "  ", "ARCANE_MCP_TOOL_SURFACE": "", "ARCANE_MCP_HTTP_AUTH": " "}, func(t *testing.T, c *config.Config) {
			t.Helper()
			if c.EnvironmentID != "0" || c.Surface != config.SurfaceDynamic || c.HTTPAuth != config.HTTPAuthToken {
				t.Fatalf("EnvironmentID = %q, Surface = %q, HTTPAuth = %q", c.EnvironmentID, c.Surface, c.HTTPAuth)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k"}
			maps.Copy(env, tt.env)
			isolate(t, env, "")
			c, err := config.Load(nil)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			tt.check(t, c)
		})
	}
}

func TestLoad_ElicitationDeadlineAndAudit(t *testing.T) {
	tests := []struct {
		name  string
		env   map[string]string
		check func(t *testing.T, c *config.Config)
	}{
		{"elicitation, deadline and audit settings", map[string]string{
			"ARCANE_MCP_ELICITATION": "off", "ARCANE_MCP_ELICITATION_TIMEOUT": "90s", "ARCANE_MCP_ACTION_TIMEOUT": "1h",
			"ARCANE_MCP_AUDIT_LOG": "no", "ARCANE_MCP_AUDIT_LOG_ARG_NAMES": "on",
		}, func(t *testing.T, c *config.Config) {
			t.Helper()
			if c.Elicitation || c.ElicitationTimeout != 90*time.Second || c.ActionTimeout != time.Hour || c.AuditLog || !c.AuditLogArgNames {
				t.Fatalf("config = %+v", c)
			}
		}},
		{"the default deadline grows to a longer request timeout", map[string]string{"ARCANE_MCP_TIMEOUT": "45m"}, func(t *testing.T, c *config.Config) {
			t.Helper()
			if c.Timeout != 45*time.Minute || c.ActionTimeout != 45*time.Minute {
				t.Fatalf("config = %+v", c)
			}
		}},
		{"default-on switches set but empty stay on", map[string]string{"ARCANE_MCP_ELICITATION": " ", "ARCANE_MCP_AUDIT_LOG": ""}, func(t *testing.T, c *config.Config) {
			t.Helper()
			if !c.Elicitation || !c.AuditLog {
				t.Fatalf("config = %+v", c)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k"}
			maps.Copy(env, tt.env)
			isolate(t, env, "")
			c, err := config.Load(nil)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			tt.check(t, c)
		})
	}
}

func TestLoad_Errors(t *testing.T) {
	tests := []struct {
		name   string
		env    map[string]string
		args   []string
		dotenv string
		want   []string
	}{
		{"nothing configured", nil, nil, "", []string{"ARCANE_URL is required", "ARCANE_API_KEY, or ARCANE_USERNAME and ARCANE_PASSWORD"}},
		{"username without password", map[string]string{"ARCANE_URL": "http://a", "ARCANE_USERNAME": "u"}, nil, "", []string{"ARCANE_USERNAME and ARCANE_PASSWORD, are required in stdio mode"}},
		{"bad surface", map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k", "ARCANE_MCP_TOOL_SURFACE": "all"}, nil, "", []string{`tool surface "all" must be dynamic, meta or individual`}},
		{"non-positive download cap", map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k", "ARCANE_MCP_MAX_DOWNLOAD_BYTES": "0"}, nil, "", []string{"ARCANE_MCP_MAX_DOWNLOAD_BYTES must be positive"}},
		{"unknown flag", map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k"}, []string{"--nope"}, "", []string{"config: flag provided but not defined"}},
		{"unreadable safety switches", map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k", "ARCANE_MCP_READ_ONLY": "maybe", "ARCANE_MCP_SAFE_MODE": "enabled", "ARCANE_SKIP_TLS_VERIFY": "2"}, nil, "", []string{`ARCANE_MCP_READ_ONLY="maybe" is not on or off`, `ARCANE_MCP_SAFE_MODE="enabled"`, `ARCANE_SKIP_TLS_VERIFY="2"`}},
		{"unreadable numbers and durations", map[string]string{
			"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k", "ARCANE_MCP_MAX_DOWNLOAD_BYTES": "4MB", "ARCANE_MCP_TIMEOUT": "60",
			"ARCANE_MCP_HTTP_ADDR": ":8080", "ARCANE_MCP_HTTP_MAX_API_KEYS": "lots", "ARCANE_MCP_HTTP_API_KEY_IDLE_TIMEOUT": "1 hour", "ARCANE_MCP_HTTP_SESSION_IDLE_TIMEOUT": "30",
			"ARCANE_MCP_HTTP_MAX_SESSIONS": "1e3", "ARCANE_MCP_HTTP_MAX_CONCURRENT_REQUESTS": "64.0", "ARCANE_MCP_HTTP_MAX_BODY_BYTES": "16MiB",
		}, nil, "", []string{
			`ARCANE_MCP_MAX_DOWNLOAD_BYTES="4MB" is not a whole number`, `ARCANE_MCP_TIMEOUT="60" is not a duration`,
			`ARCANE_MCP_HTTP_MAX_API_KEYS="lots"`, `ARCANE_MCP_HTTP_API_KEY_IDLE_TIMEOUT="1 hour"`, `ARCANE_MCP_HTTP_SESSION_IDLE_TIMEOUT="30"`,
			`ARCANE_MCP_HTTP_MAX_SESSIONS="1e3"`, `ARCANE_MCP_HTTP_MAX_CONCURRENT_REQUESTS="64.0"`, `ARCANE_MCP_HTTP_MAX_BODY_BYTES="16MiB"`,
		}},
		{"non-positive timeout", map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k", "ARCANE_MCP_TIMEOUT": "0s"}, nil, "", []string{"ARCANE_MCP_TIMEOUT must be positive"}},
		{"non-positive action and elicitation timeouts", map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k", "ARCANE_MCP_ACTION_TIMEOUT": "0s", "ARCANE_MCP_ELICITATION_TIMEOUT": "-1s"}, nil, "", []string{"ARCANE_MCP_ACTION_TIMEOUT must be positive", "ARCANE_MCP_ELICITATION_TIMEOUT must be positive"}},
		{"action deadline flag shorter than a request", map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k", "ARCANE_MCP_TIMEOUT": "2m"}, []string{"--action-timeout", "1m"}, "", []string{"ARCANE_MCP_ACTION_TIMEOUT (1m0s) must not be shorter than ARCANE_MCP_TIMEOUT (2m0s)"}},
		{"action deadline variable shorter than a request", map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k", "ARCANE_MCP_TIMEOUT": "45m", "ARCANE_MCP_ACTION_TIMEOUT": "30m"}, nil, "", []string{"ARCANE_MCP_ACTION_TIMEOUT (30m0s) must not be shorter than ARCANE_MCP_TIMEOUT (45m0s)"}},
		{"unreadable elicitation and audit settings", map[string]string{
			"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k", "ARCANE_MCP_ELICITATION": "ask", "ARCANE_MCP_AUDIT_LOG": "verbose",
			"ARCANE_MCP_AUDIT_LOG_ARG_NAMES": "names", "ARCANE_MCP_ACTION_TIMEOUT": "30", "ARCANE_MCP_ELICITATION_TIMEOUT": "5 minutes",
		}, nil, "", []string{
			`ARCANE_MCP_ELICITATION="ask" is not on or off`, `ARCANE_MCP_AUDIT_LOG="verbose"`, `ARCANE_MCP_AUDIT_LOG_ARG_NAMES="names"`,
			`ARCANE_MCP_ACTION_TIMEOUT="30" is not a duration`, `ARCANE_MCP_ELICITATION_TIMEOUT="5 minutes"`,
		}},
		{"a stray argument", map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k"}, []string{"--read-only", "false", "--safe-mode"}, "", []string{`unexpected argument "false"`}},
		{"a bad HTTP flag", map[string]string{"ARCANE_URL": "http://a"}, []string{"--http", ":1", "--http-session-idle-timeout", "30"}, "", []string{"http-session-idle-timeout"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolate(t, tt.env, tt.dotenv)
			_, err := config.Load(tt.args)
			if err == nil {
				t.Fatal("Load succeeded")
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("err = %v, want containing %q", err, w)
				}
			}
		})
	}
}

// TestLoad_WorkingDirEnvFileThatCannotBeRead_StartsAnyway: the working
// directory's .env is never loaded, so a directory of that name or a file
// that cannot be opened (a self-referencing symlink fails with ELOOP, even
// for root) no longer stops the start, as they did when it was read.
func TestLoad_WorkingDirEnvFileThatCannotBeRead_StartsAnyway(t *testing.T) {
	for name, create := range map[string]func() error{
		"a directory": func() error { return os.Mkdir(".env", 0o700) },
		"a loop":      func() error { return os.Symlink(".env", ".env") },
	} {
		t.Run(name, func(t *testing.T) {
			isolate(t, map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k"}, "")
			if err := create(); err != nil {
				t.Skipf("cannot create it here: %v", err)
			}
			if _, err := config.Load(nil); err != nil {
				t.Fatalf("Load = %v", err)
			}
		})
	}
}

func TestLoad_HTTPModeWithoutCredentials_Valid(t *testing.T) {
	isolate(t, map[string]string{"ARCANE_URL": "http://a"}, "")
	c, err := config.Load([]string{"--http", "127.0.0.1:9000"})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.HTTPAddr != "127.0.0.1:9000" {
		t.Fatalf("HTTPAddr = %q", c.HTTPAddr)
	}
}

func TestValidate_Direct(t *testing.T) {
	c := &config.Config{
		ArcaneURL: "http://a", APIKey: "k", Surface: config.SurfaceMeta, MaxDownloadBytes: 1, Timeout: time.Second,
		ActionTimeout: time.Second, ElicitationTimeout: time.Second,
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	c.Surface = config.SurfaceIndividual
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate individual: %v", err)
	}
	c.MaxDownloadBytes = -1
	if err := c.Validate(); err == nil || !strings.HasPrefix(err.Error(), "config: ") {
		t.Fatalf("Validate = %v", err)
	}
}

func TestLoad_HTTPSettings_ParsedAndValidated(t *testing.T) {
	isolate(t, map[string]string{
		"ARCANE_URL": "http://a", "ARCANE_MCP_HTTP_MAX_API_KEYS": "5", "ARCANE_MCP_HTTP_API_KEY_IDLE_TIMEOUT": "0",
		"ARCANE_MCP_HTTP_SESSION_IDLE_TIMEOUT": "90s", "ARCANE_MCP_HTTP_MAX_BODY_BYTES": "1024",
		"ARCANE_MCP_HTTP_TRUSTED_ORIGINS": " https://app.example , http://localhost:3000,*",
	}, "")
	c, err := config.Load([]string{"--http", ":8080"})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.HTTPMaxAPIKeys != 5 || c.HTTPAPIKeyIdleTimeout != 0 || c.HTTPSessionIdleTimeout != 90*time.Second || c.HTTPMaxBodyBytes != 1024 {
		t.Fatalf("config = %+v", c)
	}
	if !reflect.DeepEqual(c.HTTPTrustedOrigins, []string{"https://app.example", "http://localhost:3000", "*"}) {
		t.Fatalf("HTTPTrustedOrigins = %q", c.HTTPTrustedOrigins)
	}
}

func TestLoad_HTTPSettings_FlagsWinOverEnvironment(t *testing.T) {
	isolate(t, map[string]string{
		"ARCANE_URL": "http://a", "ARCANE_MCP_HTTP_MAX_API_KEYS": "5", "ARCANE_MCP_HTTP_TRUSTED_ORIGINS": "https://env.example",
		"ARCANE_MCP_HTTP_MAX_SESSIONS": "7",
	}, "")
	c, err := config.Load([]string{
		"--http", ":8080", "--http-max-api-keys", "6", "--http-api-key-idle-timeout", "1m", "--http-session-idle-timeout", "0",
		"--http-max-sessions", "8", "--http-max-concurrent-requests", "9", "--http-max-body-bytes", "2048",
		"--http-trusted-origins", "https://a.example, https://b.example", "--http-allowed-hosts", "mcp.example.com,[::1]:8080",
	})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := &config.Config{
		ArcaneURL: "http://a", EnvironmentID: "0", Surface: config.SurfaceDynamic, MaxDownloadBytes: 4 << 20, Timeout: time.Minute,
		Elicitation: true, ElicitationTimeout: 5 * time.Minute, ActionTimeout: 30 * time.Minute, AuditLog: true, StdioMaxLineBytes: 16 << 20,
		HTTPAddr: ":8080", HTTPMaxAPIKeys: 6, HTTPAPIKeyIdleTimeout: time.Minute, HTTPSessionIdleTimeout: 0, HTTPMaxSessions: 8,
		HTTPMaxConcurrentRequests: 9, HTTPMaxBodyBytes: 2048, HTTPTrustedOrigins: []string{"https://a.example", "https://b.example"},
		HTTPAllowedHosts: []string{"mcp.example.com", "[::1]:8080"}, LogLevel: "info",
		HTTPAuthConfig: defaultHTTPAuth(), DiscoveryConfig: defaultDiscovery(),
		Instances:      []config.Instance{{URL: "http://a", EnvironmentID: "0"}},
		HTTPSocketMode: 0o660, HTTPMaxAPIKeysPerClient: config.DefaultHTTPMaxAPIKeysPerClient,
	}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("Load = %+v\nwant   %+v", c, want)
	}
}

func TestLoad_Help_ReturnsErrHelp(t *testing.T) {
	// A broken environment does not hide the help.
	isolate(t, map[string]string{"ARCANE_MCP_TIMEOUT": "60", "ARCANE_MCP_READ_ONLY": "maybe"}, "")
	for _, args := range [][]string{{"-h"}, {"--help"}, {"-help"}, {"--read-only", "--help"}} {
		if _, err := config.Load(args); !errors.Is(err, config.ErrHelp) {
			t.Errorf("Load(%q) = %v, want ErrHelp", args, err)
		}
	}
	if _, err := config.Load([]string{"--", "--help"}); errors.Is(err, config.ErrHelp) {
		t.Error("an argument after -- asked for help")
	}
	// A spelling only the flag package recognizes, with a clean environment.
	isolate(t, nil, "")
	if _, err := config.Load([]string{"-help=1"}); !errors.Is(err, config.ErrHelp) {
		t.Errorf("Load(-help=1) = %v, want ErrHelp", err)
	}
}

func TestUsage_ListsEveryFlagAndVariable(t *testing.T) {
	var b strings.Builder
	config.Usage(&b)
	out := b.String()
	for _, k := range configKeys {
		if !strings.Contains(out, "  "+k+"\n") {
			t.Errorf("--help lacks %s", k)
		}
	}
	if len(config.Variables) != len(configKeys) {
		t.Errorf("%d variables documented, %d read", len(config.Variables), len(configKeys))
	}
	for _, want := range []string{
		"-http-max-api-keys int", "(default 100)", "-http-api-key-idle-timeout duration", "(default 10m0s)",
		"-http-session-idle-timeout duration", "(default 30m0s)", "-http-max-sessions int", "(default 1000)",
		"-http-max-concurrent-requests int", "(default 64)", "-http-max-body-bytes int", "(default 16777216)",
		"-http-trusted-origins string", "-http-allowed-hosts string", "trusted networks only",
		"-elicitation\n", "-elicitation-timeout duration", "(default 5m0s)", "-action-timeout duration", "-audit-log\n",
		"-audit-log-arg-names\n", "ARCANE_MCP_ELICITATION\n    \task the user", "ARCANE_MCP_AUDIT_LOG\n    \tone info log record per tool call (on/off) (default true)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("--help lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "-http-token") {
		t.Error("the token has a flag: a command line is visible to every user of the host")
	}
}

func TestLoad_HTTPSettings_Errors(t *testing.T) {
	isolate(t, map[string]string{
		"ARCANE_URL": "http://a", "ARCANE_MCP_HTTP_MAX_API_KEYS": "0", "ARCANE_MCP_HTTP_API_KEY_IDLE_TIMEOUT": "-1s",
		"ARCANE_MCP_HTTP_SESSION_IDLE_TIMEOUT": "-1m", "ARCANE_MCP_HTTP_MAX_BODY_BYTES": "-5",
		"ARCANE_MCP_HTTP_MAX_SESSIONS": "0", "ARCANE_MCP_HTTP_MAX_CONCURRENT_REQUESTS": "-1",
		"ARCANE_MCP_HTTP_TRUSTED_ORIGINS": "https://app.example/path",
		"ARCANE_MCP_HTTP_ALLOWED_HOSTS":   "https://mcp.example.com, mcp:99999, :80, ok.example:8080",
	}, "")
	_, err := config.Load([]string{"--http", ":8080"})
	if err == nil {
		t.Fatal("Load succeeded")
	}
	for _, w := range []string{
		"ARCANE_MCP_HTTP_MAX_API_KEYS must be positive", "ARCANE_MCP_HTTP_API_KEY_IDLE_TIMEOUT must not be negative",
		"ARCANE_MCP_HTTP_SESSION_IDLE_TIMEOUT must not be negative", "ARCANE_MCP_HTTP_MAX_BODY_BYTES must be positive",
		"ARCANE_MCP_HTTP_MAX_SESSIONS must be positive", "ARCANE_MCP_HTTP_MAX_CONCURRENT_REQUESTS must be positive",
		"ARCANE_MCP_HTTP_TRUSTED_ORIGINS",
		`ARCANE_MCP_HTTP_ALLOWED_HOSTS entry 1: "https://mcp.example.com" is not a host name`,
		`ARCANE_MCP_HTTP_ALLOWED_HOSTS entry 2: "mcp:99999": the port`, `ARCANE_MCP_HTTP_ALLOWED_HOSTS entry 3: ":80" is not a host name`,
	} {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("err = %v, want containing %q", err, w)
		}
	}
}

// TestLoad_HTTPSettings_IgnoredInStdioMode checks that a stale HTTP setting
// does not stop a stdio server from starting.
func TestLoad_HTTPSettings_IgnoredInStdioMode(t *testing.T) {
	isolate(t, map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k", "ARCANE_MCP_HTTP_MAX_API_KEYS": "-1"}, "")
	if _, err := config.Load(nil); err != nil {
		t.Fatalf("Load: %v", err)
	}
}

func TestLoad_LogLevel_PrefixedVariableAndDeprecatedAlias(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		args    []string
		want    string
		warnHas string // "" when no warning is expected
		errHas  string
	}{
		{name: "default", want: "info"},
		{name: "ARCANE_MCP_LOG_LEVEL", env: map[string]string{"ARCANE_MCP_LOG_LEVEL": "debug"}, want: "debug"},
		{name: "LOG_LEVEL still works, with a warning", env: map[string]string{"LOG_LEVEL": "warn"}, want: "warn", warnHas: "rename it to ARCANE_MCP_LOG_LEVEL"},
		{name: "ARCANE_MCP_LOG_LEVEL wins over LOG_LEVEL", env: map[string]string{"ARCANE_MCP_LOG_LEVEL": "error", "LOG_LEVEL": "debug"}, want: "error", warnHas: "ignored because ARCANE_MCP_LOG_LEVEL is set"},
		{name: "a LOG_LEVEL that is not a level is ignored", env: map[string]string{"LOG_LEVEL": "trace"}, want: "info", warnHas: `LOG_LEVEL="trace" is not a log level`},
		{name: "the flag wins over both", env: map[string]string{"ARCANE_MCP_LOG_LEVEL": "error", "LOG_LEVEL": "trace"}, args: []string{"--log-level", "DEBUG"}, want: "DEBUG", warnHas: "ignored because"},
		{name: "a bad ARCANE_MCP_LOG_LEVEL is an error", env: map[string]string{"ARCANE_MCP_LOG_LEVEL": "loud"}, errHas: `ARCANE_MCP_LOG_LEVEL "loud" must be debug, info, warn or error`},
		{name: "a bad flag is an error", args: []string{"--log-level", "verbose"}, errHas: `"verbose" must be`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "arc_0123456789abcdef"}
			maps.Copy(env, tt.env)
			isolate(t, env, "")
			c, err := config.Load(tt.args)
			if tt.errHas != "" {
				if err == nil || !strings.Contains(err.Error(), tt.errHas) {
					t.Fatalf("err = %v, want %q", err, tt.errHas)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if c.LogLevel != tt.want {
				t.Errorf("LogLevel = %q, want %q", c.LogLevel, tt.want)
			}
			switch {
			case tt.warnHas == "" && len(c.Warnings) != 0:
				t.Errorf("warnings %q", c.Warnings)
			case tt.warnHas != "" && (len(c.Warnings) != 1 || !strings.Contains(c.Warnings[0], tt.warnHas)):
				t.Errorf("warnings %q, want one with %q", c.Warnings, tt.warnHas)
			}
		})
	}
}

func TestLoad_HTTPStateless(t *testing.T) {
	tests := []struct {
		name   string
		env    string
		args   []string
		want   bool
		errHas string
	}{
		{name: "off by default", want: false},
		{name: "on from the environment", env: "on", want: true},
		{name: "the flag", args: []string{"--http-stateless"}, want: true},
		{name: "the flag wins", env: "true", args: []string{"--http-stateless=false"}, want: false},
		{name: "not a switch", env: "sometimes", errHas: "ARCANE_MCP_HTTP_STATELESS"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolate(t, map[string]string{"ARCANE_URL": "http://a", "ARCANE_MCP_HTTP_STATELESS": tt.env}, "")
			c, err := config.Load(append([]string{"--http", ":8080"}, tt.args...))
			if tt.errHas != "" {
				if err == nil || !strings.Contains(err.Error(), tt.errHas) {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if c.HTTPStateless != tt.want {
				t.Fatalf("HTTPStateless = %v", c.HTTPStateless)
			}
		})
	}
}

// --- HTTP authentication, auth-failure budget and rate limit (D24) ---

func init() {
	configKeys = append(configKeys,
		"ARCANE_MCP_HTTP_AUTH", "ARCANE_MCP_HTTP_AUTH_CACHE_TTL", "ARCANE_MCP_HTTP_AUTH_MAX_FAILURES",
		"ARCANE_MCP_HTTP_AUTH_FAILURE_WINDOW", "ARCANE_MCP_HTTP_TRUSTED_PROXIES", "ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER",
		"ARCANE_MCP_HTTP_RATE_LIMIT_RPS", "ARCANE_MCP_HTTP_RATE_LIMIT_BURST", "ARCANE_MCP_HTTP_AUTH_NETWORK_FACTOR")
}

// defaultHTTPAuth is the HTTP authentication part of a configuration that
// sets none of it.
func defaultHTTPAuth() config.HTTPAuthConfig {
	return config.HTTPAuthConfig{
		HTTPAuth: "token", HTTPAuthCacheTTL: 5 * time.Minute, HTTPAuthMaxFailures: 10,
		HTTPAuthFailureWindow: time.Minute, HTTPAuthNetworkFactor: 10, HTTPRateLimitBurst: 40,
	}
}

func TestLoad_HTTPAuth_ParsedFromEnvironmentAndFlags(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		args []string
		want config.HTTPAuthConfig
	}{
		{name: "defaults", want: defaultHTTPAuth()},
		{name: "environment", env: map[string]string{
			"ARCANE_MCP_HTTP_AUTH": "apikey", "ARCANE_MCP_HTTP_AUTH_CACHE_TTL": "30s", "ARCANE_MCP_HTTP_AUTH_MAX_FAILURES": "3",
			"ARCANE_MCP_HTTP_AUTH_FAILURE_WINDOW": "5m", "ARCANE_MCP_HTTP_TRUSTED_PROXIES": " 10.0.0.0/8 , ::1 ",
			"ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER": "X-Forwarded-For", "ARCANE_MCP_HTTP_RATE_LIMIT_RPS": " 2.5 ",
			"ARCANE_MCP_HTTP_RATE_LIMIT_BURST": "5", "ARCANE_MCP_HTTP_AUTH_NETWORK_FACTOR": " 4 ",
		}, want: config.HTTPAuthConfig{
			HTTPAuth: "apikey", HTTPAuthCacheTTL: 30 * time.Second, HTTPAuthMaxFailures: 3, HTTPAuthFailureWindow: 5 * time.Minute, HTTPAuthNetworkFactor: 4,
			HTTPTrustedProxies: []string{"10.0.0.0/8", "::1"}, HTTPTrustedProxyHeader: "X-Forwarded-For",
			HTTPRateLimitRPS: 2.5, HTTPRateLimitBurst: 5,
		}},
		{name: "the /48 limit off", env: map[string]string{"ARCANE_MCP_HTTP_AUTH_NETWORK_FACTOR": "0"}, want: func() config.HTTPAuthConfig {
			c := defaultHTTPAuth()
			c.HTTPAuthNetworkFactor = 0
			return c
		}()},
		{name: "flags win", env: map[string]string{
			"ARCANE_MCP_HTTP_AUTH": "token", "ARCANE_MCP_HTTP_AUTH_NETWORK_FACTOR": "7", "ARCANE_MCP_HTTP_RATE_LIMIT_RPS": "9", "ARCANE_MCP_HTTP_TRUSTED_PROXIES": "10.0.0.1",
			"ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER": "X-Real-IP",
		}, args: []string{
			"--http-auth", "apikey", "--http-auth-cache-ttl", "1m", "--http-auth-max-failures", "3", "--http-auth-failure-window", "2m",
			"--http-trusted-proxies", "192.168.1.0/24,192.168.2.1", "--http-trusted-proxy-header", "X-Forwarded-For",
			"--http-rate-limit-rps", "0.5", "--http-rate-limit-burst", "1", "--http-auth-network-factor", "0",
		}, want: config.HTTPAuthConfig{
			HTTPAuth: "apikey", HTTPAuthCacheTTL: time.Minute, HTTPAuthMaxFailures: 3, HTTPAuthFailureWindow: 2 * time.Minute, HTTPAuthNetworkFactor: 0,
			HTTPTrustedProxies: []string{"192.168.1.0/24", "192.168.2.1"}, HTTPTrustedProxyHeader: "X-Forwarded-For",
			HTTPRateLimitRPS: 0.5, HTTPRateLimitBurst: 1,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{"ARCANE_URL": "http://a"}
			maps.Copy(env, tt.env)
			isolate(t, env, "")
			c, err := config.Load(append([]string{"--http", ":8080"}, tt.args...))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if !reflect.DeepEqual(c.HTTPAuthConfig, tt.want) {
				t.Fatalf("HTTPAuthConfig = %+v\nwant              %+v", c.HTTPAuthConfig, tt.want)
			}
		})
	}
}

func TestLoad_HTTPAuth_Errors(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want []string
	}{
		{"unknown mode", map[string]string{"ARCANE_MCP_HTTP_AUTH": "oauth"}, []string{`ARCANE_MCP_HTTP_AUTH "oauth" must be token or apikey`}},
		{"the mode is case-sensitive", map[string]string{"ARCANE_MCP_HTTP_AUTH": "APIKEY"}, []string{`"APIKEY" must be token or apikey`}},
		{"apikey with the shared token", map[string]string{"ARCANE_MCP_HTTP_AUTH": "apikey", "ARCANE_MCP_HTTP_TOKEN": "t"}, []string{"ARCANE_MCP_HTTP_TOKEN cannot be used with ARCANE_MCP_HTTP_AUTH=apikey"}},
		{"apikey with the server's key", map[string]string{"ARCANE_MCP_HTTP_AUTH": "apikey", "ARCANE_API_KEY": "k"}, []string{"ARCANE_API_KEY, ARCANE_USERNAME and ARCANE_PASSWORD cannot be used with ARCANE_MCP_HTTP_AUTH=apikey"}},
		{"apikey with a login", map[string]string{"ARCANE_MCP_HTTP_AUTH": "apikey", "ARCANE_USERNAME": "u", "ARCANE_PASSWORD": "p"}, []string{"cannot be used with ARCANE_MCP_HTTP_AUTH=apikey"}},
		{"apikey with half a login", map[string]string{"ARCANE_MCP_HTTP_AUTH": "apikey", "ARCANE_PASSWORD": "p"}, []string{"cannot be used with ARCANE_MCP_HTTP_AUTH=apikey"}},
		// Checked before the list is split per instance: a key for every
		// instance, or for one, is refused like a single key.
		{"apikey with per-instance keys", map[string]string{"ARCANE_MCP_HTTP_AUTH": "apikey", "ARCANE_URL": "a=http://a,b=http://b", "ARCANE_API_KEY": "a=k1,b=k2"}, []string{"ARCANE_API_KEY, ARCANE_USERNAME and ARCANE_PASSWORD cannot be used with ARCANE_MCP_HTTP_AUTH=apikey"}},
		{"apikey with one instance's key", map[string]string{"ARCANE_MCP_HTTP_AUTH": "apikey", "ARCANE_URL": "a=http://a,b=http://b", "ARCANE_API_KEY": "b=k2"}, []string{"cannot be used with ARCANE_MCP_HTTP_AUTH=apikey"}},
		{"unreadable values", map[string]string{
			"ARCANE_MCP_HTTP_AUTH_CACHE_TTL": "5", "ARCANE_MCP_HTTP_AUTH_MAX_FAILURES": "ten", "ARCANE_MCP_HTTP_AUTH_FAILURE_WINDOW": "1 minute",
			"ARCANE_MCP_HTTP_RATE_LIMIT_RPS": "fast", "ARCANE_MCP_HTTP_RATE_LIMIT_BURST": "1.5", "ARCANE_MCP_HTTP_AUTH_NETWORK_FACTOR": "ten",
		}, []string{
			`ARCANE_MCP_HTTP_AUTH_NETWORK_FACTOR="ten" is not a whole number`,
			`ARCANE_MCP_HTTP_AUTH_CACHE_TTL="5" is not a duration`, `ARCANE_MCP_HTTP_AUTH_MAX_FAILURES="ten"`,
			`ARCANE_MCP_HTTP_AUTH_FAILURE_WINDOW="1 minute"`, `ARCANE_MCP_HTTP_RATE_LIMIT_RPS="fast" is not a number`,
			`ARCANE_MCP_HTTP_RATE_LIMIT_BURST="1.5"`,
		}},
		{"not finite", map[string]string{"ARCANE_MCP_HTTP_RATE_LIMIT_RPS": "NaN"}, []string{`ARCANE_MCP_HTTP_RATE_LIMIT_RPS="NaN" is not a number`}},
		{"out of range", map[string]string{
			"ARCANE_MCP_HTTP_AUTH": "apikey", "ARCANE_MCP_HTTP_AUTH_CACHE_TTL": "0s", "ARCANE_MCP_HTTP_AUTH_MAX_FAILURES": "-1", "ARCANE_MCP_HTTP_AUTH_FAILURE_WINDOW": "0s",
			"ARCANE_MCP_HTTP_RATE_LIMIT_RPS": "-1", "ARCANE_MCP_HTTP_AUTH_NETWORK_FACTOR": "-1",
		}, []string{
			"ARCANE_MCP_HTTP_AUTH_NETWORK_FACTOR must not be negative",
			"ARCANE_MCP_HTTP_AUTH_CACHE_TTL must be positive", "ARCANE_MCP_HTTP_AUTH_MAX_FAILURES must not be negative",
			"ARCANE_MCP_HTTP_AUTH_FAILURE_WINDOW must be positive", "ARCANE_MCP_HTTP_RATE_LIMIT_RPS must be a number, 0 or more",
		}},
		{"a rate without a burst", map[string]string{"ARCANE_MCP_HTTP_RATE_LIMIT_RPS": "1", "ARCANE_MCP_HTTP_RATE_LIMIT_BURST": "0"}, []string{"ARCANE_MCP_HTTP_RATE_LIMIT_BURST must be at least 1"}},
		{"a negative burst", map[string]string{"ARCANE_MCP_HTTP_RATE_LIMIT_BURST": "-2"}, []string{"ARCANE_MCP_HTTP_RATE_LIMIT_BURST must be at least 1"}},
		{"proxies without a header", map[string]string{"ARCANE_MCP_HTTP_TRUSTED_PROXIES": "10.0.0.1"}, []string{"must be set together"}},
		{"a header without proxies", map[string]string{"ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER": "X-Forwarded-For"}, []string{"must be set together"}},
		{"bad proxies and header", map[string]string{"ARCANE_MCP_HTTP_TRUSTED_PROXIES": "10.0.0.0/33, proxy.local", "ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER": "X Forwarded"}, []string{
			`"10.0.0.0/33" is neither an IP address nor a CIDR range`, `"proxy.local" is neither`, `ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER "X Forwarded" is not a header name`,
		}},
		{"a non-ASCII header", map[string]string{"ARCANE_MCP_HTTP_TRUSTED_PROXIES": "10.0.0.1", "ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER": "X-Fórwarded"}, []string{"is not a header name"}},
		{"a cache TTL in token mode", map[string]string{"ARCANE_MCP_HTTP_AUTH_CACHE_TTL": "1m"}, []string{"ARCANE_MCP_HTTP_AUTH_CACHE_TTL applies only to ARCANE_MCP_HTTP_AUTH=apikey"}},
		{"trusted proxies without a budget", map[string]string{"ARCANE_MCP_HTTP_AUTH_MAX_FAILURES": "0", "ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_RPS": "0", "ARCANE_MCP_HTTP_TRUSTED_PROXIES": "10.0.0.1", "ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER": "X-Real-IP"}, []string{"ARCANE_MCP_HTTP_AUTH_MAX_FAILURES=0 turns off"}},
		{"a wide IPv4-mapped range", map[string]string{"ARCANE_MCP_HTTP_TRUSTED_PROXIES": "::ffff:0:0/90", "ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER": "X-Real-IP"}, []string{"IPv4-mapped range wider than /96"}},
		{"RFC 7239 Forwarded", map[string]string{"ARCANE_MCP_HTTP_TRUSTED_PROXIES": "10.0.0.1", "ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER": "forwarded"}, []string{"Forwarded (RFC 7239) is not supported"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{"ARCANE_URL": "http://a"}
			maps.Copy(env, tt.env)
			isolate(t, env, "")
			_, err := config.Load([]string{"--http", ":8080"})
			if err == nil {
				t.Fatal("Load succeeded")
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("err = %v, want containing %q", err, w)
				}
			}
		})
	}
}

// TestLoad_TrustedProxies_SuitTheListener: a unix socket listener needs
// the unix entry to believe a header (its callers have no address), and
// unix on a TCP listener trusts nobody; both are refused at startup.
func TestLoad_TrustedProxies_SuitTheListener(t *testing.T) {
	tests := []struct {
		name, addr, proxies string
		errHas              string // "" when accepted
	}{
		{"socket with unix", "unix:/run/a.sock", "unix", ""},
		{"socket with unix and addresses", "/run/a.sock", "10.0.0.1,unix", ""},
		{"TCP with addresses", ":8080", "10.0.0.0/8,::1", ""},
		{"socket without trusted proxies", "/run/a.sock", "", ""},
		{"socket with addresses only", "unix:/run/a.sock", "10.0.0.1", "lists addresses but not unix"},
		{"path socket with addresses only", "/run/a.sock", "127.0.0.1,::1", "lists addresses but not unix"},
		{"TCP with unix", ":8080", "unix", "lists unix, but ARCANE_MCP_HTTP_ADDR is a TCP address"},
		{"TCP with unix and addresses", "127.0.0.1:8080", "10.0.0.1,unix", "lists unix, but ARCANE_MCP_HTTP_ADDR is a TCP address"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{"ARCANE_URL": "http://a"}
			if tt.proxies != "" {
				env["ARCANE_MCP_HTTP_TRUSTED_PROXIES"] = tt.proxies
				env["ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER"] = "X-Forwarded-For"
			}
			isolate(t, env, "")
			_, err := config.Load([]string{"--http", tt.addr})
			if tt.errHas == "" {
				if err != nil {
					t.Fatalf("Load: %v", err)
				}
				return
			}
			checkErrors(t, err, []string{tt.errHas})
		})
	}
}

// TestLoad_HTTPAuth_IgnoredInStdioMode: like every HTTP setting, these do
// not stop a stdio server (which has no HTTP clients to authenticate).
func TestLoad_HTTPAuth_IgnoredInStdioMode(t *testing.T) {
	isolate(t, map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k", "ARCANE_MCP_HTTP_AUTH": "apikey", "ARCANE_MCP_HTTP_TRUSTED_PROXIES": "x"}, "")
	if _, err := config.Load(nil); err != nil {
		t.Fatalf("Load: %v", err)
	}
}

func TestUsage_ListsTheHTTPAuthSettingsBeforeTheLogLevel(t *testing.T) {
	var b strings.Builder
	config.Usage(&b)
	out := b.String()
	for _, want := range []string{
		"-http-auth string", "(default \"token\")", "-http-auth-cache-ttl duration", "-http-auth-max-failures int", "(default 10)",
		"-http-auth-failure-window duration", "-http-trusted-proxies value", "-http-trusted-proxy-header string",
		"-http-rate-limit-rps float", "-http-rate-limit-burst int", "(default 40)",
		"ARCANE_MCP_HTTP_AUTH\n    \ttoken: the Bearer is ARCANE_MCP_HTTP_TOKEN",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("--help lacks %q", want)
		}
	}
	names := make([]string, 0, len(config.Variables))
	for _, v := range config.Variables {
		names = append(names, v.Name)
	}
	at := slices.Index(names, "ARCANE_MCP_HTTP_AUTH")
	if at < 0 || at > slices.Index(names, "ARCANE_MCP_LOG_LEVEL") || at < slices.Index(names, "ARCANE_MCP_HTTP_STATELESS") {
		t.Errorf("variables in order %q", names)
	}
}

// --- Several Arcane instances (D28) ---

func init() {
	configKeys = append(configKeys, "ARCANE_MCP_INSTANCE")
}

func TestLoad_Instances(t *testing.T) {
	const two = "home=http://nas:3552, lab=https://lab.example.com/"
	tests := []struct {
		name   string
		env    map[string]string
		args   []string
		want   []config.Instance
		url    string // ArcaneURL after Load
		key    string // APIKey after Load
		envID  string // EnvironmentID after Load
		errHas []string
	}{
		{
			name: "a bare URL is one unnamed instance", env: map[string]string{"ARCANE_URL": "http://a:3552", "ARCANE_API_KEY": "k"},
			want: []config.Instance{{URL: "http://a:3552", APIKey: "k", EnvironmentID: "0"}}, url: "http://a:3552", key: "k", envID: "0",
		},
		{
			name: "a bare URL with = in its query", env: map[string]string{"ARCANE_URL": "http://a:3552/?x=1", "ARCANE_API_KEY": "k"},
			want: []config.Instance{{URL: "http://a:3552/?x=1", APIKey: "k", EnvironmentID: "0"}}, url: "http://a:3552/?x=1", key: "k", envID: "0",
		},
		{
			name: "one named instance", env: map[string]string{"ARCANE_URL": "home=http://nas:3552", "ARCANE_API_KEY": "home=k1", "ARCANE_ENVIRONMENT_ID": "e1"},
			want: []config.Instance{{Name: "home", URL: "http://nas:3552", APIKey: "k1", EnvironmentID: "e1"}}, url: "http://nas:3552", key: "k1", envID: "e1",
		},
		{
			name: "several over HTTP, per-instance keys and environments", args: []string{"--http", ":8080"},
			env:  map[string]string{"ARCANE_URL": two, "ARCANE_API_KEY": "lab=k2", "ARCANE_ENVIRONMENT_ID": "home=e1"},
			want: []config.Instance{{Name: "home", URL: "http://nas:3552", EnvironmentID: "e1"}, {Name: "lab", URL: "https://lab.example.com/", APIKey: "k2", EnvironmentID: "0"}},
		},
		{
			name: "several over HTTP, one environment for all", args: []string{"--http", ":8080"},
			env:  map[string]string{"ARCANE_URL": two, "ARCANE_ENVIRONMENT_ID": "7"},
			want: []config.Instance{{Name: "home", URL: "http://nas:3552", EnvironmentID: "7"}, {Name: "lab", URL: "https://lab.example.com/", EnvironmentID: "7"}},
		},
		{
			name: "stdio picks one", env: map[string]string{"ARCANE_URL": two, "ARCANE_API_KEY": "home=k1,lab=k2", "ARCANE_MCP_INSTANCE": "lab"},
			want: []config.Instance{{Name: "home", URL: "http://nas:3552", APIKey: "k1", EnvironmentID: "0"}, {Name: "lab", URL: "https://lab.example.com/", APIKey: "k2", EnvironmentID: "0"}},
			url:  "https://lab.example.com/", key: "k2", envID: "0",
		},
		{
			name: "the flag picks too and wins", args: []string{"--instance", "home"}, env: map[string]string{"ARCANE_URL": two, "ARCANE_API_KEY": "home=k1,lab=k2", "ARCANE_MCP_INSTANCE": "lab"},
			want: []config.Instance{{Name: "home", URL: "http://nas:3552", APIKey: "k1", EnvironmentID: "0"}, {Name: "lab", URL: "https://lab.example.com/", APIKey: "k2", EnvironmentID: "0"}},
			url:  "http://nas:3552", key: "k1", envID: "0",
		},
		{
			name: "stdio picks one with a login", env: map[string]string{"ARCANE_URL": two, "ARCANE_USERNAME": "u", "ARCANE_PASSWORD": "p", "ARCANE_MCP_INSTANCE": "lab"},
			want: []config.Instance{{Name: "home", URL: "http://nas:3552", EnvironmentID: "0"}, {Name: "lab", URL: "https://lab.example.com/", EnvironmentID: "0"}},
			url:  "https://lab.example.com/", envID: "0",
		},
		{name: "a dot-segment environment", env: map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k", "ARCANE_ENVIRONMENT_ID": ".."}, errHas: []string{`ARCANE_ENVIRONMENT_ID has the segment "..": an environment ID names one environment, so no part of it between "/" or "\" may be "." or ".."`}},
		{name: "an environment list", env: map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k", "ARCANE_ENVIRONMENT_ID": " 0 , 2 "}, errHas: []string{"ARCANE_ENVIRONMENT_ID has a comma: an environment ID names one environment"}},
		{
			name: "a dot-segment environment for one instance", args: []string{"--http", ":8080"},
			env:    map[string]string{"ARCANE_URL": two, "ARCANE_ENVIRONMENT_ID": "home=e1,lab=a%2F."},
			errHas: []string{`ARCANE_ENVIRONMENT_ID for the instance "lab" has the segment "." once percent-decoded: an environment ID names one environment`},
		},
		{name: "stdio without a choice", env: map[string]string{"ARCANE_URL": two, "ARCANE_API_KEY": "home=k1"}, errHas: []string{"set ARCANE_MCP_INSTANCE"}},
		{name: "a choice that is not listed", env: map[string]string{"ARCANE_URL": two, "ARCANE_API_KEY": "home=k1", "ARCANE_MCP_INSTANCE": "nope"}, errHas: []string{`ARCANE_MCP_INSTANCE "nope" is not a name`}},
		{name: "a choice with one unnamed instance", env: map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k", "ARCANE_MCP_INSTANCE": "a"}, errHas: []string{"is not a name in ARCANE_URL"}},
		{name: "a choice over HTTP", args: []string{"--http", ":8080"}, env: map[string]string{"ARCANE_URL": two, "ARCANE_MCP_INSTANCE": "home"}, errHas: []string{"over HTTP each client picks"}},
		{name: "the chosen instance has no key", env: map[string]string{"ARCANE_URL": two, "ARCANE_API_KEY": "home=k1", "ARCANE_MCP_INSTANCE": "lab"}, errHas: []string{`no key for the instance "lab"`}},
		{name: "one key for several", args: []string{"--http", ":8080"}, env: map[string]string{"ARCANE_URL": two, "ARCANE_API_KEY": "k"}, errHas: []string{"give each instance its key as name=key"}},
		{name: "a login for several over HTTP", args: []string{"--http", ":8080"}, env: map[string]string{"ARCANE_URL": two, "ARCANE_USERNAME": "u", "ARCANE_PASSWORD": "p"}, errHas: []string{"ARCANE_USERNAME and ARCANE_PASSWORD serve one instance"}},
		{name: "a key list naming no instance", args: []string{"--http", ":8080"}, env: map[string]string{"ARCANE_URL": two, "ARCANE_API_KEY": "home=k1,other=k3"}, errHas: []string{"ARCANE_API_KEY: an entry of a name=value list must name an instance"}},
		{name: "a key listed twice", args: []string{"--http", ":8080"}, env: map[string]string{"ARCANE_URL": two, "ARCANE_API_KEY": "home=k1,home=k3"}, errHas: []string{`ARCANE_API_KEY: the instance "home" is listed twice`}},
		{name: "unnamed entries in a list", args: []string{"--http", ":8080"}, env: map[string]string{"ARCANE_URL": "http://a,http://b"}, errHas: []string{"every entry is name=url"}},
		{name: "bad names and URLs", args: []string{"--http", ":8080"}, env: map[string]string{"ARCANE_URL": "Home=http://a,lab=ftp://b,x=http://"}, errHas: []string{`not "Home=http://a"`, `"ftp://b" is not an http or https URL`, `"http://" is not`}},
		{
			// A query or fragment in a bare URL is still the Arcane
			// client's to refuse, at start-up, as before.
			name: "a bare URL's query is left to the Arcane client", env: map[string]string{"ARCANE_URL": "http://arcane/?k=v", "ARCANE_API_KEY": "k"},
			want: []config.Instance{{URL: "http://arcane/?k=v", APIKey: "k", EnvironmentID: "0"}}, url: "http://arcane/?k=v", key: "k", envID: "0",
		},
		{name: "a bare URL that is not http or https", env: map[string]string{"ARCANE_URL": "ftp://arcane", "ARCANE_API_KEY": "k"}, errHas: []string{`ARCANE_URL: "ftp://arcane" is not an http or https URL`}},
		{name: "a bare URL without a host", env: map[string]string{"ARCANE_URL": "http:///api", "ARCANE_API_KEY": "k"}, errHas: []string{`ARCANE_URL: "http:///api" is not an http or https URL`}},
		{name: "a bare URL without a scheme", env: map[string]string{"ARCANE_URL": "arcane.example.com:3552", "ARCANE_API_KEY": "k"}, errHas: []string{`ARCANE_URL: "arcane.example.com:3552" has no scheme: write it as http://arcane.example.com:3552 or https://arcane.example.com:3552`}},
		{name: "a bare host name", env: map[string]string{"ARCANE_URL": " arcane.lan ", "ARCANE_API_KEY": "k"}, errHas: []string{`ARCANE_URL: "arcane.lan" has no scheme: write it as http://arcane.lan or https://arcane.lan`}},
		{name: "a bare address without a scheme", env: map[string]string{"ARCANE_URL": "127.0.0.1:3552", "ARCANE_API_KEY": "k"}, errHas: []string{`ARCANE_URL: "127.0.0.1:3552" has no scheme`}},
		{name: "a named URL that is not one", env: map[string]string{"ARCANE_URL": "a=arcane:3552", "ARCANE_API_KEY": "k"}, errHas: []string{`ARCANE_URL: "arcane:3552" has no scheme: write it as http://arcane:3552 or https://arcane:3552`}},
		{name: "a named URL of another scheme", env: map[string]string{"ARCANE_URL": "a=ftp://arcane", "ARCANE_API_KEY": "k"}, errHas: []string{`ARCANE_URL: "ftp://arcane" is not an http or https URL`}},
		{
			name: "a query or a fragment in a listed URL", args: []string{"--http", ":8080"},
			env:    map[string]string{"ARCANE_URL": "b=http://y/?k,c=http://z/#top"},
			errHas: []string{"ARCANE_URL entry 1: a listed URL has no query or fragment", "ARCANE_URL entry 2: a listed URL has no query or fragment"},
		},
		{name: "names and URLs listed twice", args: []string{"--http", ":8080"}, env: map[string]string{"ARCANE_URL": "a=http://x,a=http://y,b=http://x/"}, errHas: []string{`the name "a" is listed twice`, `"http://x/" is listed twice`}},
		{
			name: "apikey mode with several", args: []string{"--http", ":8080"}, env: map[string]string{"ARCANE_URL": two, "ARCANE_MCP_HTTP_AUTH": "apikey"},
			want: []config.Instance{{Name: "home", URL: "http://nas:3552", EnvironmentID: "0"}, {Name: "lab", URL: "https://lab.example.com/", EnvironmentID: "0"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolate(t, tt.env, "")
			c, err := config.Load(tt.args)
			if len(tt.errHas) > 0 {
				checkErrors(t, err, tt.errHas)
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if !reflect.DeepEqual(c.Instances, tt.want) {
				t.Errorf("Instances = %+v\nwant        %+v", c.Instances, tt.want)
			}
			if c.ArcaneURL != tt.url || c.APIKey != tt.key || c.EnvironmentID != tt.envID {
				t.Errorf("served: url %q key %q environment %q", c.ArcaneURL, c.APIKey, c.EnvironmentID)
			}
		})
	}
}

// TestLoad_RefusedURL_Suggestion holds the whole error of a refused
// ARCANE_URL: the forms it suggests are ones Load accepts, and where the
// value does not say what was meant, none is suggested.
func TestLoad_RefusedURL_Suggestion(t *testing.T) {
	const notURL = " is not an http or https URL"
	noScheme := func(rest string) string {
		return " has no scheme: write it as http://" + rest + " or https://" + rest
	}
	long := strings.Repeat("a", 80)
	for _, tt := range []struct{ raw, want string }{
		{"arcane:3552", noScheme("arcane:3552")},
		{"arcane.lan/base", noScheme("arcane.lan/base")},
		{"[::1]:3552", noScheme("[::1]:3552")},
		{"my_nas-2:3552", noScheme("my_nas-2:3552")},
		{"häuschen.lan", noScheme("häuschen.lan")},
		{"https-proxy.lan:3552", noScheme("https-proxy.lan:3552")},
		{"//arcane:3552", noScheme("arcane:3552")},
		{long, noScheme(long)},
		// The scheme is there, its slashes or colon are not.
		{"http:/arcane:3552", notURL + ": write it as http://arcane:3552"},
		{"https:/arcane:3552", notURL + ": write it as https://arcane:3552"},
		{"https:arcane.lan", notURL + ": write it as https://arcane.lan"},
		{"http:arcane", notURL + ": write it as http://arcane"},
		{"HTTPS:/arcane", notURL + ": write it as https://arcane"},
		{"http:arcane:3552/base", notURL + ": write it as http://arcane:3552/base"},
		{`http:\\arcane:3552`, notURL + ": write it as http://arcane:3552"},
		{"http//arcane:3552", notURL + ": write it as http://arcane:3552"},
		{"https///arcane", notURL + ": write it as https://arcane"},
		// Nothing right to suggest.
		{"http:", notURL},
		{"http:/", notURL},
		{"http", notURL},
		{"https:3552", notURL},
		{"3552", notURL},
		{"http/arcane", notURL},
		{"HTTPS/arcane", notURL},
		{"htp:/arcane:3552", notURL},
		{"htp://arcane:3552", notURL},
		{"http:/https:/arcane", notURL},
		{"htp//arcane", notURL},
		{"http:3552/base", notURL},
		{"http:///arcane", notURL},
		{"./arcane", notURL},
		{"[::1]x", notURL},
		{"arcane/%zz", notURL},
		{"/arcane", notURL},
		{"///arcane", notURL},
		{":3552", notURL},
		{"arcane:", notURL},
		{"arcane;3552", notURL},
		{"arcane lan", notURL},
		{"::1", notURL},
		{"arcane:35520", noScheme("arcane:35520")},
		{`arcane\a:b`, notURL},
		{"arcane/a:b;c", noScheme("arcane/a:b;c")},
		{"[::1]/a:b", noScheme("[::1]/a:b")},
		{"Home=http://a", notURL},
		{"Home=http:/a:3552", notURL},
		{`arcane:3552\base`, notURL},
		{long + "a", notURL},
		{"htp://arcane", notURL},
	} {
		t.Run(tt.raw, func(t *testing.T) {
			isolate(t, map[string]string{"ARCANE_URL": tt.raw, "ARCANE_API_KEY": "k"}, "")
			_, err := config.Load(nil)
			if err == nil {
				t.Fatal("Load succeeded")
			}
			quoted := tt.raw
			if len(quoted) > 80 {
				quoted = quoted[:80] + "..."
			}
			if want := "config: ARCANE_URL: " + strconv.Quote(quoted) + tt.want; err.Error() != want {
				t.Fatalf("err  = %s\nwant = %s", err, want)
			}
			_, suggested, ok := strings.Cut(err.Error(), ": write it as ")
			if !ok {
				return
			}
			for form := range strings.SplitSeq(suggested, " or ") {
				isolate(t, map[string]string{"ARCANE_URL": form, "ARCANE_API_KEY": "k"}, "")
				if _, err = config.Load(nil); err != nil {
					t.Errorf("the suggested %q is refused: %v", form, err)
				}
			}
		})
	}
}

// TestLoad_RefusedURL_WithPassword holds the whole error of an ARCANE_URL
// that may hold a password (an "@" in most cases): no part of it is quoted,
// in any message, a list says which entry is meant, and a value that does not
// start with http:// or https:// is told to. A password may have a comma,
// which splits it over two entries, and the first has no "@" of its own.
func TestLoad_RefusedURL_WithPassword(t *testing.T) {
	const (
		notHTTP = "the URL is not an http or https URL"
		start   = notHTTP + ": start it with http:// or https://"
		why     = " (not quoted: ARCANE_URL has "
		so      = ", so it may hold a password or a key)"
		apiKey  = why + "an arc_" + so
		frag    = why + "a #" + so
		hidden  = why + "an @" + so
		encoded = why + "a %40" + so
		query   = why + "a ?" + so
		colon   = why + "a colon that no port follows" + so
		notURL  = notHTTP + hidden
		unique  = "with several instances every entry is name=url (names: lowercase letters, digits, - and _), and this one is not" + hidden
		creds   = "a listed URL must not carry credentials (user:password@): give the instance's key in ARCANE_API_KEY"
	)
	for _, tt := range []struct {
		raw  string
		want []string
	}{
		{"admin:s3cret@arcane.lan:3552", []string{"ARCANE_URL: " + start + hidden}},
		{"ftp://admin:s3cret@arcane.lan", []string{"ARCANE_URL: " + start + hidden}},
		{"a=admin:s3cret@arcane.lan", []string{"ARCANE_URL: " + start + hidden}},
		{"a=admin:s3cret@arcane.lan,b=http://b", []string{"ARCANE_URL entry 1: " + start + hidden}},
		{"HTTPS://admin:s3cret@", []string{"ARCANE_URL: " + notURL}},
		// The @ percent-encoded, or cut off with what follows it.
		{"http:/u:s3cret%40arcane:3552", []string{"ARCANE_URL: " + start + encoded}},
		{"u:s3cret%40arcane", []string{"ARCANE_URL: " + start + encoded}},
		{"http://u:s3cret", []string{"ARCANE_URL: " + notHTTP + colon}},
		{"http://u:/s3cret/%zz", []string{"ARCANE_URL: " + notHTTP + colon}},
		{"http://u:12s3cret", []string{"ARCANE_URL: " + notHTTP + colon}},
		{"http:/u:s3cret", []string{"ARCANE_URL: " + start + colon}},
		{"https//u:s3cret", []string{"ARCANE_URL: " + start + colon}},
		{`http:\\u:s3cret`, []string{"ARCANE_URL: " + start + colon}},
		{"ftp://u:s3cret", []string{"ARCANE_URL: " + start + colon}},
		{"//u:s3cret", []string{"ARCANE_URL: " + start + colon}},
		{"/u:s3cret", []string{"ARCANE_URL: " + start + colon}},
		{`\\u:s3cret`, []string{"ARCANE_URL: " + start + colon}},
		{"u:s3cret", []string{"ARCANE_URL: " + start + colon}},
		{"u:123456s3c", []string{"ARCANE_URL: " + start + colon}},
		{"u:1234567890", []string{"ARCANE_URL: " + start + colon}},
		{"u:s3cret=x", []string{"ARCANE_URL: " + start + colon}},
		{"a=b=http://s3cret", []string{"ARCANE_URL: " + start + colon}},
		{"ht:s3cret", []string{"ARCANE_URL: " + start + colon}},
		{"u:/s3cret", []string{"ARCANE_URL: " + start + colon}},
		{"[u]:s3cret", []string{"ARCANE_URL: " + start + colon}},
		{"a:3552:s3cret", []string{"ARCANE_URL: " + start + colon}},
		{"Home=http:/u:s3cret", []string{"ARCANE_URL: " + start + colon}},
		{"a=http://u:s3cret,b=http://y", []string{"ARCANE_URL entry 1: " + notHTTP + colon}},
		// An API key where the URL belongs, or in it.
		{"arc_s3cret", []string{"ARCANE_URL: " + start + apiKey}},
		{"ARC_s3cret", []string{"ARCANE_URL: " + start + apiKey}},
		{"http:/arc_s3cret", []string{"ARCANE_URL: " + start + apiKey}},
		{"arcane/arc_s3cret", []string{"ARCANE_URL: " + start + apiKey}},
		{"a=arc_s3cret", []string{"ARCANE_URL: " + start + apiKey}},
		{"a=http://x,arc_s3cret", []string{"ARCANE_URL entry 2: with several instances every entry is name=url (names: lowercase letters, digits, - and _), and this one is not" + apiKey}},
		// A token in a fragment.
		{"arcane/#s3cret", []string{"ARCANE_URL: " + start + frag}},
		{"#s3cret:a", []string{"ARCANE_URL: " + start + frag}},
		{"a=http://x/#s3cret", []string{"ARCANE_URL: a listed URL has no query or fragment" + frag}},
		// A token in a query.
		{"http:/arcane?token=s3cret", []string{"ARCANE_URL: " + start + query}},
		{"a=http://x/?token=s3cret", []string{"ARCANE_URL: a listed URL has no query or fragment" + query}},
		{"a=http://x/?,b=http://y", []string{"ARCANE_URL entry 1: a listed URL has no query or fragment" + query}},
		{"http://u:s3cret@x,http://y", []string{"ARCANE_URL entry 1: " + unique, "ARCANE_URL entry 2: " + unique}},
		{"a=http://x,http://u:s3cret@y", []string{"ARCANE_URL entry 2: " + unique}},
		{"http://u:s3c,ret@arcane", []string{"ARCANE_URL entry 1: " + unique, "ARCANE_URL entry 2: " + unique}},
		{"a=http://u:s3c,ret@arcane", []string{"ARCANE_URL entry 1: " + notURL, "ARCANE_URL entry 2: " + unique}},
		{"a=http://x/?s3cret@,b=http://y", []string{"ARCANE_URL entry 1: a listed URL has no query or fragment" + hidden}},
		{"a=http://s3cret,b=http://s3cret,c=http://u:p@z", []string{"ARCANE_URL entry 2: the URL is listed twice" + hidden, "ARCANE_URL entry 3: " + creds}},
	} {
		t.Run(tt.raw, func(t *testing.T) {
			isolate(t, map[string]string{"ARCANE_URL": tt.raw}, "")
			_, err := config.Load([]string{"--http", ":8080"})
			if err == nil {
				t.Fatal("Load succeeded")
			}
			if want := "config: " + strings.Join(tt.want, "\n"); err.Error() != want {
				t.Errorf("err  = %s\nwant = %s", err, want)
			}
			if strings.Contains(err.Error(), "s3c") {
				t.Errorf("the error quotes the password: %v", err)
			}
		})
	}
}

// TestLoad_InstanceChoice_Secret checks that a URL with a password or an API
// key given for ARCANE_MCP_INSTANCE, which takes a name, is not quoted.
func TestLoad_InstanceChoice_Secret(t *testing.T) {
	for _, choice := range []string{"http://u:s3cret@a", "arc_s3cret0123456789abcdef0123456789", "arc_s3cret", "S3cret-s3cret"} {
		isolate(t, map[string]string{"ARCANE_URL": "a=http://a,b=http://b", "ARCANE_API_KEY": "a=k,b=k", "ARCANE_MCP_INSTANCE": choice}, "")
		_, err := config.Load(nil)
		checkErrors(t, err, []string{"ARCANE_MCP_INSTANCE is not a name in ARCANE_URL (not quoted: it may be a password or a key)"})
		if strings.Contains(err.Error(), "s3cret") {
			t.Errorf("the error quotes the secret: %v", err)
		}
	}
	// An instance may be named like a key: choosing it is no error.
	isolate(t, map[string]string{"ARCANE_URL": "arc_lab=http://a,b=http://b", "ARCANE_API_KEY": "arc_lab=k,b=k", "ARCANE_MCP_INSTANCE": "arc_lab"}, "")
	if c, err := config.Load(nil); err != nil || c.ArcaneURL != "http://a" {
		t.Errorf("an instance named arc_lab: %+v, %v", c, err)
	}
}

// TestLoad_SecretInAnotherSetting: a URL with credentials, or a key, given to
// a setting it does not belong to is not quoted in that setting's error.
func TestLoad_SecretInAnotherSetting(t *testing.T) {
	const (
		at   = "(not quoted: it has an @, so it may hold a password or a key)"
		key  = "(not quoted: it has an arc_, so it may hold a password or a key)"
		addr = "ARCANE_MCP_HTTP_ADDR is not an address to listen on: give a host and port, such as 127.0.0.1:8080, or the path of a unix socket (not quoted: it may hold a password or a key)"
	)
	values := map[string]string{"http://u:s3cret@h": at, "arc_s3cret": key}
	for value, hidden := range values {
		for _, tt := range []struct {
			env  string // the variable the value is given in, or
			args []string
			want string
		}{
			{"", []string{"--log-level", value}, "ARCANE_MCP_LOG_LEVEL " + hidden + " must be debug"},
			{"ARCANE_MCP_LOG_LEVEL", nil, "ARCANE_MCP_LOG_LEVEL " + hidden + " must be debug"},
			{"", []string{"--read-only=" + value}, "invalid boolean value " + hidden + " for -read-only: parse error"},
			{"ARCANE_MCP_READ_ONLY", nil, "ARCANE_MCP_READ_ONLY=" + hidden + " is not on or off"},
			{"", []string{"--tool-surface", value}, "tool surface " + hidden + " must be"},
			{"", []string{"--http-max-sessions", value}, "invalid value " + hidden + " for flag -http-max-sessions: parse error"},
			{"ARCANE_MCP_HTTP_MAX_SESSIONS", nil, "ARCANE_MCP_HTTP_MAX_SESSIONS=" + hidden + " is not a whole number"},
			{"ARCANE_MCP_TIMEOUT", nil, "ARCANE_MCP_TIMEOUT=" + hidden + " is not a duration"},
			{"ARCANE_MCP_HTTP_RATE_LIMIT_RPS", nil, "ARCANE_MCP_HTTP_RATE_LIMIT_RPS=" + hidden + " is not a number"},
			{"ARCANE_MCP_HTTP_AUTH", nil, "ARCANE_MCP_HTTP_AUTH " + hidden + " must be token or apikey"},
			{"ARCANE_MCP_HTTP_TRUSTED_PROXIES", nil, "ARCANE_MCP_HTTP_TRUSTED_PROXIES: " + hidden + " is neither"},
			{"", []string{"--http-allow-plaintext=" + value}, hidden + " is not on or off"},
			{"", []string{"--http-socket-mode", value}, hidden + " is not an octal permission"},
			{"", []string{"--http", value}, addr},
			{"ARCANE_MCP_HTTP_ADDR", nil, addr},
		} {
			env := map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k", "ARCANE_MCP_HTTP_ADDR": ":8080"}
			if tt.env != "" {
				env[tt.env] = value
			}
			isolate(t, env, "")
			_, err := config.Load(tt.args)
			if err == nil || !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), "s3cret") {
				t.Errorf("%s %q: err = %v\nwant %s", tt.env, tt.args, err, tt.want)
			}
		}
	}
	for _, env := range []map[string]string{
		{"ARCANE_MCP_HTTP_ALLOWED_HOSTS": "http://u:s3cret@h"},
		{"ARCANE_MCP_HTTP_ALLOWED_HOSTS": "u:s3cret"},
		{"ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER": "http://u:s3cret@h", "ARCANE_MCP_HTTP_TRUSTED_PROXIES": "10.0.0.1"},
	} {
		if err := httpLoad(t, env); err == nil || !strings.Contains(err.Error(), "not quoted") || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%v: err = %v", env, err)
		}
	}
	// The library's error for an origin quotes it: that one is kept only for an
	// origin without a sign of a secret.
	for origins, want := range map[string]string{
		"https://a.example,http://u:s3cret@h/": "ARCANE_MCP_HTTP_TRUSTED_ORIGINS entry 2: " + at + " is not an origin (give scheme://host or scheme://host:port, such as https://app.example.com)",
		"arc_s3cret":                           "ARCANE_MCP_HTTP_TRUSTED_ORIGINS entry 1: " + key + " is not an origin",
		"app.example":                          `ARCANE_MCP_HTTP_TRUSTED_ORIGINS: invalid origin "app.example": scheme is required`,
	} {
		if err := httpLoad(t, map[string]string{"ARCANE_MCP_HTTP_TRUSTED_ORIGINS": origins}); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s: err = %v\nwant %s", origins, err, want)
		}
	}
	// The deprecated LOG_LEVEL only warns.
	isolate(t, map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k", "LOG_LEVEL": "http://u:s3cret@h"}, "")
	c, err := config.Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(c.Warnings, "\n"); !strings.Contains(got, "LOG_LEVEL="+at+" is not a log level") || strings.Contains(got, "s3cret") {
		t.Errorf("warnings = %s", got)
	}
}

// TestLoad_ListenAddress_Refused: what can be no address is refused when the
// settings are read, by the server and by --probe, and every kind of address
// a listener can have is not.
func TestLoad_ListenAddress_Refused(t *testing.T) {
	for addr, refused := range map[string]bool{
		"http://127.0.0.1:8080": true, "HTTP://h": true, "unix+x://s3cret": true, "FTP://s3cret": true, "u:s3cret@h": true, "u:s3cret%40h": true,
		"h:80?s3cret": true, "h:80#s3cret": true, "arc_s3cret": true,
		":8080": false, "127.0.0.1:http": false, "[fe80::1%eth0]:8080": false, "arc_host:8080": false,
		// A URL or credentials cut or mistyped.
		"u:s3cret": true, "http:/u:s3cret@h": true, "HTTPS:/u:s3cret@h": true, "[::1]:s3cret": true, "u@h:80": true,
		"u#h:80": true, "u?h:80": true, "u%40h:80": true, "u@h": true, "u%40h": true, ":65536": true,
		// The zone of a link-local address may have any character.
		"[fe80::1%40]:8080": false, "[fe80::1%401]:8080": false, "[fe80::2%e@x]:8080": false, "[fe80::2%e#?x]:8080": false,
		"[fe80::1%40]:s3cret": true, "": false, "h": false, "h:": false, ":0": false, ":65535": false,
		"run/a:b": false, "httpd:/run/a.sock": false, "unix:http:/a": false,
		"/run/arc_mcp/a@b#c?.sock": false, "unix:///run/a.sock": false, "unix:@name": false, "a/b://c": false,
		// One letter before :// is a Windows drive, two are a scheme.
		"C://run/mcp.sock": false, "ws://s3cret": true,
	} {
		isolate(t, map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k"}, "")
		_, err := config.Load([]string{"--http", addr})
		_, _, perr := config.LoadProbeTarget([]string{"--http", addr})
		for _, e := range []error{err, perr} {
			if (e != nil) != refused || (refused && (strings.Contains(e.Error(), "s3cret") || !strings.Contains(e.Error(), "is not an address to listen on"))) {
				t.Errorf("%s: err = %v, want refused %v", addr, e, refused)
			}
		}
	}
}

// TestLoad_Arguments_Secret: a password or a key among the arguments, alone
// or cut at a space, is not quoted: the error gives the argument's place.
func TestLoad_Arguments_Secret(t *testing.T) {
	const (
		stray = " (not quoted: it may be part of a password or a key. A value with a space needs quotes)"
		dash  = "an argument that starts with a dash is not a flag of this server" + stray
	)
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"http://u:s3cret@h"}, "unexpected argument 1" + stray},
		{[]string{"--arcane-url", "http://u:a", "s3cret@h"}, "unexpected argument 3" + stray},
		{[]string{"--read-only", "arc_s3cret", "x"}, "unexpected argument 2" + stray},
		{[]string{"--read-only", "off"}, `unexpected argument "off" (a flag that is on or off takes its value after =, as in --read-only=false)`},
		{[]string{"--arcane-api-key", "s3cret", "s3cret"}, "flag provided but not defined: -arcane-api-key"},
		{[]string{"--arcane-api-key=s3cret"}, "flag provided but not defined: -arcane-api-key"},
		{[]string{"--arcane-url", "http://u:a", "-s3cret@h"}, dash},
		{[]string{"--arcane-url", "http://u:a", "---s3cret@h"}, dash},
	} {
		isolate(t, map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k"}, "")
		_, err := config.Load(tt.args)
		if err == nil || err.Error() != "config: "+tt.want {
			t.Errorf("%q: err = %v\nwant config: %s", tt.args, err, tt.want)
		}
		if _, _, err = config.LoadProbeTarget([]string{"-s3cret@h"}); err == nil || err.Error() != "probe: "+dash {
			t.Errorf("--probe: err = %v", err)
		}
	}
}

// checkErrors fails unless err holds every one of want.
func checkErrors(t *testing.T, err error, want []string) {
	t.Helper()
	if err == nil {
		t.Fatal("Load succeeded")
	}
	for _, w := range want {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("err = %v, want containing %q", err, w)
		}
	}
}

// --- HTTP listener: TLS, unix socket, drain delay (D32) ---

func init() {
	configKeys = append(configKeys, "ARCANE_MCP_HTTP_TLS_CERT", "ARCANE_MCP_HTTP_TLS_KEY", "ARCANE_MCP_HTTP_SOCKET_MODE", "ARCANE_MCP_HTTP_DRAIN_DELAY", "ARCANE_MCP_HTTP_ALLOW_PLAINTEXT")
}

// writeKeyPair writes a self-signed certificate and its key into dir.
func writeKeyPair(t *testing.T, dir string) (certFile, keyFile string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{"localhost"}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kder, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certFile, keyFile = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if err = os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder}), 0o600); err != nil {
		t.Fatal(err)
	}
	return certFile, keyFile
}

func TestLoad_Listener(t *testing.T) {
	cert, key := writeKeyPair(t, t.TempDir())
	tests := []struct {
		name   string
		env    map[string]string
		args   []string
		want   config.ListenerConfig
		errHas []string
	}{
		{name: "defaults", want: config.ListenerConfig{HTTPSocketMode: 0o660}},
		{name: "environment", env: map[string]string{
			"ARCANE_MCP_HTTP_TLS_CERT": cert, "ARCANE_MCP_HTTP_TLS_KEY": key, "ARCANE_MCP_HTTP_SOCKET_MODE": "0o600", "ARCANE_MCP_HTTP_DRAIN_DELAY": "15s",
		}, want: config.ListenerConfig{HTTPTLSCert: cert, HTTPTLSKey: key, HTTPSocketMode: 0o600, HTTPDrainDelay: 15 * time.Second}},
		{
			name: "flags", args: []string{"--http-tls-cert", cert, "--http-tls-key", key, "--http-socket-mode", "640", "--http-drain-delay", "1m"},
			want: config.ListenerConfig{HTTPTLSCert: cert, HTTPTLSKey: key, HTTPSocketMode: 0o640, HTTPDrainDelay: time.Minute},
		},
		{
			name: "a unix trusted proxy", env: map[string]string{"ARCANE_MCP_HTTP_TRUSTED_PROXIES": "unix,10.0.0.1", "ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER": "X-Forwarded-For"},
			args: []string{"--http", "unix:/run/arcane-mcp.sock"},
			want: config.ListenerConfig{HTTPSocketMode: 0o660},
		},
		{name: "half a pair", env: map[string]string{"ARCANE_MCP_HTTP_TLS_CERT": cert}, errHas: []string{"must be set together"}},
		{name: "missing files", env: map[string]string{"ARCANE_MCP_HTTP_TLS_CERT": cert + ".nope", "ARCANE_MCP_HTTP_TLS_KEY": key}, errHas: []string{"ARCANE_MCP_HTTP_TLS_CERT/_KEY: open"}},
		{name: "a key that is not the certificate's", env: map[string]string{"ARCANE_MCP_HTTP_TLS_CERT": cert, "ARCANE_MCP_HTTP_TLS_KEY": cert}, errHas: []string{"ARCANE_MCP_HTTP_TLS_CERT/_KEY"}},
		{name: "bad socket modes and delays", env: map[string]string{"ARCANE_MCP_HTTP_SOCKET_MODE": "rw-rw----", "ARCANE_MCP_HTTP_DRAIN_DELAY": "10"}, errHas: []string{`ARCANE_MCP_HTTP_SOCKET_MODE: "rw-rw----" is not an octal permission`, `ARCANE_MCP_HTTP_DRAIN_DELAY="10"`}},
		{name: "a mode out of range", env: map[string]string{"ARCANE_MCP_HTTP_SOCKET_MODE": "1777"}, errHas: []string{"from 0001 to 0777"}},
		{name: "a bad mode flag", args: []string{"--http-socket-mode", "0"}, errHas: []string{"http-socket-mode"}},
		{name: "a delay out of range", env: map[string]string{"ARCANE_MCP_HTTP_DRAIN_DELAY": "6m"}, errHas: []string{"ARCANE_MCP_HTTP_DRAIN_DELAY must be from 0 to 5m0s"}},
		{name: "unix: without a path", args: []string{"--http", "unix:"}, errHas: []string{"unix: needs a socket path"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{"ARCANE_URL": "http://a"}
			maps.Copy(env, tt.env)
			isolate(t, env, "")
			args := tt.args
			if !slices.Contains(args, "--http") {
				args = append([]string{"--http", ":8080"}, args...)
			}
			c, err := config.Load(args)
			if len(tt.errHas) > 0 {
				checkErrors(t, err, tt.errHas)
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if c.ListenerConfig != tt.want {
				t.Fatalf("%+v", c.ListenerConfig)
			}
		})
	}
}

func TestIsUnixSocket(t *testing.T) {
	cases := map[string]string{"/run/arcane-mcp.sock": "/run/arcane-mcp.sock", "unix:rel.sock": "rel.sock", "./a.sock": "./a.sock", ":8080": "", "127.0.0.1:8080": "", "[::1]:8080": "", `unix:C:\run\mcp.sock`: `C:\run\mcp.sock`}
	// A Windows path is a socket where '\' separates paths, and stays a
	// (bad) TCP address elsewhere, as before.
	if filepath.Separator == '\\' {
		cases[`C:\run\mcp.sock`] = `C:\run\mcp.sock`
	} else {
		cases[`C:\run\mcp.sock`] = ""
	}
	for addr, want := range cases {
		path, ok := config.IsUnixSocket(addr)
		if path != want || ok != (want != "") {
			t.Errorf("%q: %q %v", addr, path, ok)
		}
	}
}

func TestLoadProbeTarget(t *testing.T) {
	isolate(t, map[string]string{"ARCANE_MCP_HTTP_ADDR": ":9000", "ARCANE_MCP_HTTP_TLS_CERT": "/c.pem", "ARCANE_MCP_TIMEOUT": "nonsense"}, "")
	got, rest, err := config.LoadProbeTarget(nil)
	if err != nil || got != (config.ProbeTarget{Addr: ":9000", TLSCert: "/c.pem"}) || len(rest) != 0 {
		t.Fatalf("%+v %q %v", got, rest, err)
	}
	got, rest, err = config.LoadProbeTarget([]string{"--http", "/run/s.sock", "--ready", "--timeout", "2s"})
	if err != nil || got.Addr != "/run/s.sock" || !reflect.DeepEqual(rest, []string{"ready", "timeout=2s"}) {
		t.Fatalf("%+v %q %v", got, rest, err)
	}
	if _, _, err = config.LoadProbeTarget([]string{"--nope"}); err == nil {
		t.Fatal("an unknown flag")
	}
}

// TestLoad_EmptyValuesAreUnset: every variable set to "" or whitespace (what
// a desktop extension or registry client sends for a cleared field) reads as
// unset: the server starts with the defaults, and a dotenv file fills it.
func TestLoad_EmptyValuesAreUnset(t *testing.T) {
	env := map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "arc_0123456789abcdef"}
	for _, k := range configKeys {
		if _, set := env[k]; !set {
			env[k] = " \t"
		}
	}
	isolate(t, env, "")
	c, err := config.Load(nil)
	if err != nil {
		t.Fatalf("Load with every other variable empty: %v", err)
	}
	if c.Surface != config.SurfaceDynamic || c.EnvironmentID != "0" || c.LogLevel != "info" || c.HTTPAuth != "token" ||
		c.Timeout != time.Minute || c.HTTPToken != "" || len(c.Exclude) != 0 || c.ReadOnly || !c.Elicitation || c.HTTPSocketMode != 0o660 || len(c.Warnings) != 0 {
		t.Fatalf("config = %+v", c)
	}
	isolate(t, map[string]string{"ARCANE_URL": "", "ARCANE_API_KEY": "k", "ARCANE_ENVIRONMENT_ID": ""}, "ARCANE_URL=http://from-dotenv\nARCANE_ENVIRONMENT_ID=7\n")
	if c, err = config.Load(nil); err != nil || c.ArcaneURL != "http://from-dotenv" || c.EnvironmentID != "7" {
		t.Fatalf("the home file did not fill empty variables: %+v %v", c, err)
	}
}
