// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package config_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
)

// stdioVariables are the variables a stdio server reads. Every variable is
// either here or HTTP-only (config.IsHTTPOnly), and the test below fails on
// one that is neither, so a new setting is classified when it is added.
var stdioVariables = []string{
	"ARCANE_URL", "ARCANE_API_KEY", "ARCANE_USERNAME", "ARCANE_PASSWORD", "ARCANE_ENVIRONMENT_ID",
	"ARCANE_SKIP_TLS_VERIFY", "ARCANE_MCP_TOOL_SURFACE", "ARCANE_MCP_READ_ONLY", "ARCANE_MCP_SAFE_MODE",
	"ARCANE_MCP_EXCLUDE_TOOLS", "ARCANE_MCP_MAX_DOWNLOAD_BYTES", "ARCANE_MCP_TIMEOUT", "ARCANE_MCP_ACTION_TIMEOUT",
	"ARCANE_MCP_ELICITATION", "ARCANE_MCP_ELICITATION_TIMEOUT", "ARCANE_MCP_AUDIT_LOG", "ARCANE_MCP_AUDIT_LOG_ARG_NAMES",
	"ARCANE_MCP_ICONS", "ARCANE_MCP_OUTPUT_SCHEMAS", "ARCANE_MCP_LOG_LEVEL", "LOG_LEVEL", "ARCANE_MCP_INSTANCE",
	// The switch to HTTP: on stdio it is unset by definition.
	"ARCANE_MCP_HTTP_ADDR",
	// Read by both transports, before any other setting.
	config.EnvFileVar,
}

func TestHTTPOnlyVariables_EveryVariableIsClassified(t *testing.T) {
	httpOnly := config.HTTPOnlyVariables()
	for _, v := range config.Variables {
		stdio := slices.Contains(stdioVariables, v.Name)
		switch {
		case stdio && config.IsHTTPOnly(v.Name):
			t.Errorf("%s is listed as read on stdio but is HTTP-only", v.Name)
		case !stdio && !config.IsHTTPOnly(v.Name):
			t.Errorf("%s is neither read on stdio (stdioVariables) nor HTTP-only (ARCANE_MCP_HTTP_*): classify it", v.Name)
		}
		if config.IsHTTPOnly(v.Name) != slices.Contains(httpOnly, v.Name) {
			t.Errorf("HTTPOnlyVariables and IsHTTPOnly disagree on %s", v.Name)
		}
	}
	for _, name := range []string{"ARCANE_MCP_HTTP_TOKEN", "ARCANE_MCP_HTTP_RATE_LIMIT_RPS", "ARCANE_MCP_HTTP_TLS_CERT", "ARCANE_MCP_HTTP_SOCKET_MODE", "ARCANE_MCP_HTTP_TRUSTED_PROXIES"} {
		if !slices.Contains(httpOnly, name) {
			t.Errorf("%s is not HTTP-only", name)
		}
	}
}

func TestLoad_Stdio_WarnsAboutHTTPOnlySettings(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		args []string
		want string // "" for no warning
	}{
		{name: "none", want: ""},
		{
			name: "environment and flags, by name only",
			env:  map[string]string{"ARCANE_MCP_HTTP_TOKEN": "s3cret-token", "ARCANE_MCP_HTTP_RATE_LIMIT_RPS": "5"},
			args: []string{"--http-drain-delay", "5s", "--http-rate-limit-rps", "2"},
			want: "stdio mode ignores HTTP-only settings, which apply only with ARCANE_MCP_HTTP_ADDR (--http): ARCANE_MCP_HTTP_DRAIN_DELAY, ARCANE_MCP_HTTP_RATE_LIMIT_RPS, ARCANE_MCP_HTTP_TOKEN",
		},
		{name: "a blank value is unset", env: map[string]string{"ARCANE_MCP_HTTP_TOKEN": "  "}, want: ""},
		{name: "over HTTP nothing is ignored", env: map[string]string{"ARCANE_MCP_HTTP_ADDR": ":8080", "ARCANE_MCP_HTTP_TOKEN": "t"}, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k"}
			maps.Copy(env, tt.env)
			isolate(t, env, "")
			c, err := config.Load(tt.args)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			var got []string
			for _, w := range c.Warnings {
				if strings.Contains(w, "HTTP-only") {
					got = append(got, w)
				}
			}
			switch {
			case tt.want == "" && len(got) != 0:
				t.Fatalf("warnings %q", got)
			case tt.want != "" && (len(got) != 1 || got[0] != tt.want):
				t.Fatalf("warnings %q, want one %q", got, tt.want)
			}
			for _, w := range c.Warnings {
				if strings.Contains(w, "s3cret-token") {
					t.Fatalf("a warning carries a value: %q", w)
				}
			}
		})
	}
}

func TestLoad_Stdio_HTTPOnlyFromHomeFile(t *testing.T) {
	isolate(t, map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "arc_0123456789abcdef"}, "ARCANE_MCP_HTTP_MAX_SESSIONS=5\n")
	c, err := config.Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Warnings) != 1 || !strings.HasSuffix(c.Warnings[0], ": ARCANE_MCP_HTTP_MAX_SESSIONS") {
		t.Fatalf("warnings %q", c.Warnings)
	}
}

// TestLoad_Stdio_UnreadableHTTPOnlySettings_DoNotStopIt gives every HTTP-only
// setting a value an HTTP start refuses: a stdio server starts, names them in
// its warning and holds the defaults, and an HTTP server, by the variable or
// by the flag, still refuses.
func TestLoad_Stdio_UnreadableHTTPOnlySettings_DoNotStopIt(t *testing.T) {
	bad := map[string]string{}
	for _, name := range config.HTTPOnlyVariables() {
		bad[name] = "not-a-value!"
	}
	// Values that parse but an HTTP start refuses.
	bad["ARCANE_MCP_HTTP_SESSION_IDLE_TIMEOUT"] = "-5s"
	bad["ARCANE_MCP_HTTP_MAX_SESSIONS"] = "-1"
	base := map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k"}
	env := maps.Clone(base)
	maps.Copy(env, bad)
	isolate(t, env, "")
	c, err := config.Load(nil)
	if err != nil {
		t.Fatalf("stdio: %v", err)
	}
	want := httpOnlyWarningFor(config.HTTPOnlyVariables())
	if !slices.Contains(c.Warnings, want) {
		t.Fatalf("warnings %q, want %q", c.Warnings, want)
	}
	if c.HTTPRateLimitRPS != 0 || c.HTTPMaxBodyBytes != config.DefaultHTTPMaxBodyBytes || c.HTTPDrainDelay != 0 || c.HTTPSocketMode != config.DefaultHTTPSocketMode {
		t.Fatalf("an unreadable HTTP-only value did not leave its default: %+v", c)
	}
	unreadable := []string{
		`ARCANE_MCP_HTTP_RATE_LIMIT_RPS="not-a-value!" is not a number`,
		`ARCANE_MCP_HTTP_MAX_API_KEYS="not-a-value!" is not a whole number`,
		`ARCANE_MCP_HTTP_DRAIN_DELAY="not-a-value!" is not a duration`,
		`ARCANE_MCP_HTTP_STATELESS="not-a-value!" is not on or off`,
		`ARCANE_MCP_HTTP_SOCKET_MODE: "not-a-value!" is not an octal permission`,
		`ARCANE_MCP_HTTP_SERVER_CARD="not-a-value!" is not on or off`,
	}
	for _, args := range [][]string{nil, {"--http", ":8080"}} {
		isolate(t, env, "")
		if args == nil {
			t.Setenv("ARCANE_MCP_HTTP_ADDR", ":8080")
		}
		_, err = config.Load(args)
		for _, w := range unreadable {
			if err == nil || !strings.Contains(err.Error(), w) {
				t.Errorf("HTTP %v: err = %v, want containing %q", args, err, w)
			}
		}
	}
	// A setting both modes read still stops a stdio start, and the
	// HTTP-only ones are not added to its error.
	env["ARCANE_MCP_TIMEOUT"] = "soon"
	isolate(t, env, "")
	_, err = config.Load(nil)
	if err == nil || !strings.Contains(err.Error(), `ARCANE_MCP_TIMEOUT="soon"`) || strings.Contains(err.Error(), "ARCANE_MCP_HTTP_") {
		t.Fatalf("stdio with an unreadable shared setting: %v", err)
	}
}

// Each unreadable setting alone, on stdio, then over HTTP.
func TestLoad_HTTPOnlyProbe(t *testing.T) {
	for name, value := range map[string]string{
		"ARCANE_MCP_HTTP_RATE_LIMIT_RPS":       "abc",
		"ARCANE_MCP_HTTP_MAX_SESSIONS":         "x",
		"ARCANE_MCP_HTTP_SESSION_IDLE_TIMEOUT": "-5s",
	} {
		env := map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k", name: value}
		isolate(t, env, "")
		c, err := config.Load(nil)
		if err != nil || !slices.Contains(c.Warnings, httpOnlyWarningFor([]string{name})) {
			t.Errorf("stdio %s=%s: %v, warnings %v", name, value, err, c)
		}
		isolate(t, env, "")
		if _, err = config.Load([]string{"--http", "127.0.0.1:8080"}); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("HTTP %s=%s: err = %v", name, value, err)
		}
	}
}

func httpOnlyWarningFor(names []string) string {
	sorted := slices.Sorted(slices.Values(names))
	return "stdio mode ignores HTTP-only settings, which apply only with ARCANE_MCP_HTTP_ADDR (--http): " + strings.Join(sorted, ", ")
}

// TestLoad_AllowPlaintext: ARCANE_MCP_HTTP_ALLOW_PLAINTEXT and
// --http-allow-plaintext keep which value the operator gave (D52): unset,
// true or false, the flag alone meaning true and winning over the variable.
func TestLoad_AllowPlaintext(t *testing.T) {
	tests := []struct {
		name    string
		env     string
		args    []string
		want    config.PlaintextHTTP
		wantErr string
	}{
		{name: "unset", want: config.PlaintextUnset},
		{name: "variable true", env: "true", want: config.PlaintextAllowed},
		{name: "variable on", env: "on", want: config.PlaintextAllowed},
		{name: "variable false", env: "false", want: config.PlaintextRefused},
		{name: "variable no", env: "no", want: config.PlaintextRefused},
		{name: "variable blank is unset", env: "  ", want: config.PlaintextUnset},
		{name: "flag alone", args: []string{"--http-allow-plaintext"}, want: config.PlaintextAllowed},
		{name: "flag false", args: []string{"--http-allow-plaintext=false"}, want: config.PlaintextRefused},
		{name: "flag off", args: []string{"--http-allow-plaintext=off"}, want: config.PlaintextRefused},
		{name: "flag over variable, true", env: "false", args: []string{"--http-allow-plaintext"}, want: config.PlaintextAllowed},
		{name: "flag over variable, false", env: "true", args: []string{"--http-allow-plaintext=false"}, want: config.PlaintextRefused},
		{name: "unreadable variable", env: "maybe", wantErr: `ARCANE_MCP_HTTP_ALLOW_PLAINTEXT="maybe" is not on or off`},
		{name: "unreadable flag", args: []string{"--http-allow-plaintext=maybe"}, wantErr: `invalid boolean value "maybe" for -http-allow-plaintext`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k", "ARCANE_MCP_HTTP_ADDR": "127.0.0.1:8080"}
			if tt.env != "" {
				env["ARCANE_MCP_HTTP_ALLOW_PLAINTEXT"] = tt.env
			}
			isolate(t, env, "")
			c, err := config.Load(tt.args)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || c.HTTPAllowPlaintext != tt.want {
				t.Fatalf("Load: %v, setting %d, want %d", err, c.HTTPAllowPlaintext, tt.want)
			}
		})
	}
	// On stdio it is an HTTP-only setting like the others: named, not read.
	isolate(t, map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k", "ARCANE_MCP_HTTP_ALLOW_PLAINTEXT": "maybe"}, "")
	c, err := config.Load(nil)
	if err != nil || !slices.Contains(c.Warnings, httpOnlyWarningFor([]string{"ARCANE_MCP_HTTP_ALLOW_PLAINTEXT"})) {
		t.Fatalf("stdio: %v", err)
	}
	var b strings.Builder
	config.Usage(&b)
	if !strings.Contains(b.String(), "-http-allow-plaintext\n") || strings.Contains(b.String(), "-http-allow-plaintext value") {
		t.Errorf("--help does not show a boolean flag:\n%s", b.String())
	}
}

// With --http on the command line, one run lists the errors of the shared
// settings and of the HTTP-only ones together, as with ARCANE_MCP_HTTP_ADDR
// in the environment.
func TestLoad_HTTP_ListsBothKindsOfErrors(t *testing.T) {
	env := map[string]string{
		"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k", "ARCANE_MCP_TIMEOUT": "soon",
		"ARCANE_MCP_HTTP_MAX_SESSIONS": "x", "ARCANE_MCP_HTTP_RATE_LIMIT_RPS": "abc",
	}
	// Over HTTP, by the variable or by the flag, one run lists both kinds;
	// a flag error or a stray argument joins them.
	for _, tc := range []struct {
		args  []string
		extra string
	}{
		{nil, ""},
		{[]string{"--http", ":8080"}, ""},
		{[]string{"--http", ":8080", "--nope"}, "flag provided but not defined"},
		{[]string{"--http", ":8080", "stray"}, "unexpected argument 3 (not quoted"},
	} {
		isolate(t, env, "")
		if tc.args == nil {
			t.Setenv("ARCANE_MCP_HTTP_ADDR", ":8080")
		}
		_, err := config.Load(tc.args)
		for _, w := range []string{`ARCANE_MCP_TIMEOUT="soon"`, `ARCANE_MCP_HTTP_MAX_SESSIONS="x"`, `ARCANE_MCP_HTTP_RATE_LIMIT_RPS="abc"`, tc.extra} {
			if err == nil || !strings.Contains(err.Error(), w) {
				t.Errorf("HTTP %v with both kinds: err = %v, want containing %q", tc.args, err, w)
			}
		}
	}
	// On stdio a flag error lists the shared settings' errors, not the
	// HTTP-only ones.
	isolate(t, env, "")
	_, err := config.Load([]string{"stray"})
	if err == nil || !strings.Contains(err.Error(), `ARCANE_MCP_TIMEOUT="soon"`) || !strings.Contains(err.Error(), "unexpected argument 1") || strings.Contains(err.Error(), "ARCANE_MCP_HTTP_") {
		t.Fatalf("stdio with a stray argument: %v", err)
	}
}
