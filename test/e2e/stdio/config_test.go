// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build stdioe2e

package stdioe2e

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// TestConfig_RefusesToStart checks every configuration the server must
// refuse before serving: a non-zero exit, a message on stderr that names the
// problem, and nothing on stdout (a client would read it as protocol).
func TestConfig_RefusesToStart(t *testing.T) {
	f := fake(t)
	for _, tc := range []struct {
		name string
		cfg  harness.ServerConfig
		args []string
		code int
		want []string
	}{
		{"nothing set", harness.ServerConfig{}, nil, 2, []string{
			"ARCANE_URL is required",
			"ARCANE_API_KEY, or ARCANE_USERNAME and ARCANE_PASSWORD, are required in stdio mode",
		}},
		{"no credentials", harness.ServerConfig{ArcaneURL: f.URL}, nil, 2, []string{"ARCANE_API_KEY, or ARCANE_USERNAME and ARCANE_PASSWORD"}},
		{"username without password", harness.ServerConfig{ArcaneURL: f.URL, Username: "arcane"}, nil, 2, []string{"ARCANE_API_KEY, or ARCANE_USERNAME and ARCANE_PASSWORD"}},
		{"no URL", harness.ServerConfig{APIKey: testKey}, nil, 2, []string{"ARCANE_URL is required"}},
		{"unknown surface", harness.ServerConfig{ArcaneURL: f.URL, APIKey: testKey, Surface: "everything"}, nil, 2, []string{`tool surface "everything" must be dynamic, meta or individual`}},
		{"unknown surface flag", config(f), []string{"--tool-surface", "all"}, 2, []string{`tool surface "all"`}},
		{"download cap not positive", harness.ServerConfig{ArcaneURL: f.URL, APIKey: testKey, Extra: map[string]string{"ARCANE_MCP_MAX_DOWNLOAD_BYTES": "-1"}}, nil, 2, []string{"ARCANE_MCP_MAX_DOWNLOAD_BYTES must be positive"}},
		{"unknown flag", config(f), []string{"--no-such-flag"}, 2, []string{"flag provided but not defined: -no-such-flag"}},
		{"a stray argument", config(f), []string{"--read-only", "false"}, 2, []string{`unexpected argument "false"`}},
		{"unreadable numbers", harness.ServerConfig{ArcaneURL: f.URL, APIKey: testKey, Extra: map[string]string{"ARCANE_MCP_MAX_DOWNLOAD_BYTES": "4MB", "ARCANE_MCP_TIMEOUT": "60"}}, nil, 2, []string{
			`ARCANE_MCP_MAX_DOWNLOAD_BYTES="4MB" is not a whole number`, `ARCANE_MCP_TIMEOUT="60" is not a duration`,
		}},
		{"unreadable elicitation, deadline and audit settings", harness.ServerConfig{ArcaneURL: f.URL, APIKey: testKey, Extra: map[string]string{
			"ARCANE_MCP_ELICITATION": "ask", "ARCANE_MCP_AUDIT_LOG": "verbose", "ARCANE_MCP_ACTION_TIMEOUT": "30",
		}}, nil, 2, []string{`ARCANE_MCP_ELICITATION="ask"`, `ARCANE_MCP_AUDIT_LOG="verbose"`, `ARCANE_MCP_ACTION_TIMEOUT="30"`}},
		{"action deadline shorter than a request", config(f), []string{"--action-timeout", "1s"}, 2, []string{"ARCANE_MCP_ACTION_TIMEOUT (1s) must not be shorter than ARCANE_MCP_TIMEOUT"}},
		{"unreadable HTTP limits", harness.ServerConfig{ArcaneURL: f.URL, Extra: map[string]string{
			"ARCANE_MCP_HTTP_ADDR": "127.0.0.1:0", "ARCANE_MCP_HTTP_MAX_API_KEYS": "lots", "ARCANE_MCP_HTTP_SESSION_IDLE_TIMEOUT": "30",
		}}, nil, 2, []string{`ARCANE_MCP_HTTP_MAX_API_KEYS="lots"`, `ARCANE_MCP_HTTP_SESSION_IDLE_TIMEOUT="30"`}},
		{"HTTP limits out of range", harness.ServerConfig{ArcaneURL: f.URL}, []string{"--http", "127.0.0.1:0", "--http-max-sessions", "0", "--http-trusted-origins", "https://app.example/path"}, 2, []string{
			"ARCANE_MCP_HTTP_MAX_SESSIONS must be positive", "ARCANE_MCP_HTTP_TRUSTED_ORIGINS",
		}},
		{"URL not http", harness.ServerConfig{ArcaneURL: "ftp://arcane.example", APIKey: testKey}, nil, 2, []string{`ARCANE_URL: "ftp://arcane.example" is not an http or https URL`}},
		{"URL without a scheme", harness.ServerConfig{ArcaneURL: "arcane.example:3552", APIKey: testKey}, nil, 2, []string{`ARCANE_URL: "arcane.example:3552" has no scheme: write it as http://arcane.example:3552 or https://arcane.example:3552`}},
		{"URL with a query", harness.ServerConfig{ArcaneURL: "http://arcane.example/?k=v", APIKey: testKey}, nil, 1, []string{"a base URL has no query or fragment"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr, code := runOnce(t, t.TempDir(), tc.cfg, tc.args...)
			if code != tc.code {
				t.Errorf("exit code %d, want %d; stderr:\n%s", code, tc.code, stderr)
			}
			for _, w := range tc.want {
				if !strings.Contains(stderr, w) {
					t.Errorf("stderr lacks %q:\n%s", w, stderr)
				}
			}
			if stdout != "" {
				t.Errorf("a refused start wrote to stdout: %q", stdout)
			}
			// A configuration error is found before the catalog is built.
			if tc.code == 2 && strings.Contains(stderr, "catalog built") {
				t.Errorf("the catalog was built before the configuration error:\n%s", stderr)
			}
		})
	}
}

// TestConfig_Version checks --version and the version subcommand: one line
// on stdout, status 0, no configuration needed.
func TestConfig_Version(t *testing.T) {
	for _, arg := range []string{"--version", "version"} {
		stdout, stderr, code := runOnce(t, t.TempDir(), harness.ServerConfig{}, arg)
		if code != 0 || !strings.HasPrefix(stdout, "arcane-mcp ") || strings.Count(stdout, "\n") != 1 || stderr != "" {
			t.Errorf("%s: code %d, stdout %q, stderr %q", arg, code, stdout, stderr)
		}
	}
}

// TestConfig_Help checks --help: the usage on stdout with every flag and
// variable, status 0, no configuration needed.
func TestConfig_Help(t *testing.T) {
	stdout, stderr, code := runOnce(t, t.TempDir(), harness.ServerConfig{}, "--help")
	if code != 0 || stderr != "" {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
	// Help wins over an environment the server would refuse.
	broken := harness.ServerConfig{Extra: map[string]string{"ARCANE_MCP_TIMEOUT": "60", "ARCANE_MCP_READ_ONLY": "maybe"}}
	if out, errOut, c := runOnce(t, t.TempDir(), broken, "-h"); c != 0 || !strings.Contains(out, "Usage: arcane-mcp") || errOut != "" {
		t.Errorf("-h with a broken environment: code %d, stderr %q", c, errOut)
	}
	for _, want := range []string{
		"-http-max-api-keys", "-http-api-key-idle-timeout", "-http-session-idle-timeout", "-http-max-sessions",
		"-http-max-concurrent-requests", "-http-max-body-bytes", "-http-trusted-origins",
		"ARCANE_MCP_HTTP_TOKEN", "ARCANE_MCP_HTTP_MAX_API_KEYS", "ARCANE_MCP_HTTP_TRUSTED_ORIGINS", "ARCANE_MCP_HTTP_ALLOWED_HOSTS", "-http-allowed-hosts", "trusted networks only",
		"-elicitation", "-elicitation-timeout", "-action-timeout", "-audit-log", "-audit-log-arg-names",
		"ARCANE_MCP_ELICITATION", "ARCANE_MCP_ELICITATION_TIMEOUT", "ARCANE_MCP_ACTION_TIMEOUT", "ARCANE_MCP_AUDIT_LOG", "ARCANE_MCP_AUDIT_LOG_ARG_NAMES",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("--help lacks %q", want)
		}
	}
}

// TestConfig_HomeEnvFile checks ~/.arcane-mcp.env: it configures the server
// on its own (comments, export, quotes), the environment wins over it, and a
// bad value in it is refused like one in the environment.
func TestConfig_HomeEnvFile(t *testing.T) {
	f := fake(t)
	t.Run("alone", func(t *testing.T) {
		home := homeWith(t, "# arcane-mcp\n\nexport ARCANE_URL=\""+f.URL+"\"\nARCANE_API_KEY='"+testKey+"'\nARCANE_ENVIRONMENT_ID = from-home-file\nnot a variable\n")
		rc := connect(t, harness.ServerConfig{Extra: map[string]string{"HOME": home}})
		if res := call(t, rc.Caller, "container.list", nil, false); res.IsError {
			t.Fatalf("configured from the home file only: %s", res.Text)
		}
		last := f.Requests()[len(f.Requests())-1]
		if last.APIKey != testKey || last.Path != "/api/agents/from-home-file/containers" {
			t.Errorf("Arcane saw %+v", last)
		}
	})
	t.Run("environment-wins", func(t *testing.T) {
		cfg := config(f)
		cfg.Surface = "meta"
		cfg.Extra = map[string]string{"HOME": homeWith(t, "ARCANE_URL=http://127.0.0.1:1\nARCANE_API_KEY=wrong\nARCANE_MCP_TOOL_SURFACE=individual\n")}
		rc := connect(t, cfg)
		if n := len(listTools(t, rc.Session)); n != len(wantTools(t, "meta", noOpts)) {
			t.Errorf("%d tools: the environment's surface did not win over the home file", n)
		}
		if res := call(t, rc.Caller, "container.list", nil, false); res.IsError {
			t.Errorf("the environment's URL and key did not win over the home file: %s", res.Text)
		}
	})
	t.Run("bad-value-in-the-home-file-is-refused", func(t *testing.T) {
		cfg := config(f)
		cfg.Extra = map[string]string{"HOME": homeWith(t, "ARCANE_MCP_TOOL_SURFACE=bogus\n")}
		_, stderr, code := runOnce(t, t.TempDir(), cfg)
		if code != 2 || !strings.Contains(stderr, `tool surface "bogus"`) {
			t.Errorf("a bad surface in the home file: code %d, stderr %s", code, stderr)
		}
	})
}

// TestConfig_FlagsWinOverEnvironment checks each flag against the variable
// it overrides.
func TestConfig_FlagsWinOverEnvironment(t *testing.T) {
	f := fake(t)
	t.Run("tool-surface", func(t *testing.T) {
		cfg := config(f)
		cfg.Surface = "meta"
		rc := connect(t, cfg, "--tool-surface", "individual")
		if n := len(listTools(t, rc.Session)); n != len(wantTools(t, "individual", noOpts)) {
			t.Errorf("%d tools with --tool-surface individual over meta", n)
		}
	})
	t.Run("arcane-url-and-environment", func(t *testing.T) {
		cfg := config(f)
		cfg.ArcaneURL, cfg.EnvironmentID = "http://127.0.0.1:1", "from-env"
		rc := connect(t, cfg, "--arcane-url", f.URL, "--environment", "from-flag")
		if res := call(t, rc.Caller, "container.list", nil, false); res.IsError {
			t.Fatalf("--arcane-url did not win: %s", res.Text)
		}
		if last := f.Requests()[len(f.Requests())-1]; last.Path != "/api/agents/from-flag/containers" {
			t.Errorf("--environment did not win: %s", last.Path)
		}
	})
	t.Run("exclude-tools", func(t *testing.T) {
		cfg := config(f)
		cfg.Surface, cfg.Exclude = "meta", []string{"image"}
		rc := connect(t, cfg, "--exclude-tools", "container,volume")
		names := toolNames(listTools(t, rc.Session))
		for _, n := range names {
			if n == "arcane_container" || n == "arcane_volume" {
				t.Errorf("%s listed despite --exclude-tools", n)
			}
		}
		if !slices.Contains(names, "arcane_image") {
			t.Error("the flag did not replace the variable: arcane_image is excluded")
		}
	})
	t.Run("log-level", func(t *testing.T) {
		cfg := config(f)
		cfg.LogLevel = "debug"
		rc := connect(t, cfg, "--log-level", "error")
		if res := call(t, rc.Caller, "container.list", nil, false); res.IsError {
			t.Fatal(res.Text)
		}
		if logs := rc.Stderr(); strings.Contains(logs, "catalog built") {
			t.Errorf("--log-level error still logged at info:\n%s", logs)
		}
	})
}

// TestConfig_TimeoutBoundsArcaneCalls checks ARCANE_MCP_TIMEOUT: a call
// Arcane does not answer fails with a tool error once it passes, and the
// session goes on.
func TestConfig_TimeoutBoundsArcaneCalls(t *testing.T) {
	f := fake(t)
	cfg := config(f)
	cfg.Timeout = time.Second
	rc := connect(t, cfg)
	start := time.Now()
	res := call(t, rc.Caller, "container.get", map[string]any{"containerId": "slow"}, false)
	if !res.IsError {
		t.Errorf("a call past the timeout succeeded: %s", res.Text)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("the call took %s with a 1s timeout", d)
	}
	if after := call(t, rc.Caller, "container.list", nil, false); after.IsError {
		t.Errorf("the session did not survive a timeout: %s", after.Text)
	}
}

// noOpts is the unfiltered catalog.
var noOpts = actioncatalog.Options{}
